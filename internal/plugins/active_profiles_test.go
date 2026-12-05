package plugins

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/google/uuid"

	"assistente/internal/database"
	"assistente/internal/pluginpackage"
	"assistente/internal/profiles"
	"assistente/internal/sqlite"
	"gorm.io/gorm"
)

func TestInstalledProfileAccountAndRevision(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "profiles.db")), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	conn, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	if err := db.AutoMigrate(&database.PluginInstallation{}, &database.PluginRevision{}, &database.PluginTemplateBinding{}, &database.PluginJobBinding{}, &database.PluginProfileActivation{}, &database.ContextRule{}, &database.PluginSkillActivation{}, &database.PluginAgentActivation{}, &database.AuthorizationRule{}, &database.Job{}, &database.PluginProviderBinding{}, &database.LLMProvider{}, &database.PluginMCPData{}, &database.PluginMCPBinding{}, &database.MCPServer{}); err != nil {
		t.Fatal(err)
	}
	store := NewInventory(db)
	manager := profiles.NewManager()
	manager.SetPluginSource(store)
	owner := database.WithUserID(context.Background(), "alice")
	other := database.WithUserID(context.Background(), "bob")
	root := t.TempDir()
	dir := filepath.Join(root, nativeExtension, "profiles")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	write := func(path, body string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
	}
	write(filepath.Join(root, "plugin.json"), `{"$schema":"`+pluginpackage.ManifestSchema+`","name":"portable","extensions":{"br.com.inclunet.assistente":{"version":1,"profiles":["writer"]}}}`)
	install := func(previous string) database.PluginInstallation {
		t.Helper()
		snap, err := pluginpackage.InspectLocal(root)
		if err != nil {
			t.Fatal(err)
		}
		r, err := store.InstallLocal(owner, root, snap.Digest, previous)
		if err != nil {
			t.Fatal(err)
		}
		return r
	}
	write(filepath.Join(dir, "writer.json"), `{"name":"Writer","chat":{"llm_provider":"$default","response_timeout":60,"disable_tools":true,"max_tokens":123}}`)
	row := install("")
	admit := func(_ *gorm.DB, action func() error) error { return action() }
	set := func(ctx context.Context, active bool) error {
		return store.SetProfileActive(ctx, row.ID, row.Digest, "profiles/writer", active, admit)
	}
	if err := set(other, true); err == nil {
		t.Fatal("foreign activation")
	}
	denied := errors.New("session ended")
	if err := store.SetProfileActive(owner, row.ID, row.Digest, "profiles/writer", true, func(*gorm.DB, func() error) error { return denied }); !errors.Is(err, denied) {
		t.Fatal(err)
	}
	list := func(ctx context.Context) []profiles.ProfileInfo {
		t.Helper()
		r, err := store.ListPluginProfiles(ctx)
		if err != nil {
			t.Fatal(err)
		}
		return r
	}
	if len(list(owner)) != 0 {
		t.Fatal("activated before approval")
	}
	for range 2 {
		if err := set(owner, true); err != nil {
			t.Fatal(err)
		}
	}
	active := list(owner)
	if len(active) != 1 || len(list(other)) != 0 {
		t.Fatal(active)
	}
	slug := active[0].Slug
	p, err := manager.GetForContext(owner, slug)
	if err != nil || p.Name != "Writer" || *p.Chat.MaxTokens != 123 {
		t.Fatal(p, err)
	}
	if _, err := manager.GetForContext(other, slug); err == nil {
		t.Fatal("another account resolved profile")
	}
	write(filepath.Join(dir, "writer.json"), `{"name":"Writer","chat":{"llm_provider":"$default","response_timeout":60,"disable_tools":true,"max_tokens":256}}`)
	row = install(row.Digest)
	if _, err := manager.GetForContext(owner, slug); err == nil {
		t.Fatal("previous profile still available")
	}
	if err := set(owner, true); err != nil {
		t.Fatal(err)
	}
	if a := list(owner); len(a) != 1 || a[0].Slug == slug {
		t.Fatal("new grant reused revoked profile", a)
	}
	if err := store.ChangeInstallation(owner, row.ID, row.Digest, "disable", admit); err != nil {
		t.Fatal(err)
	}
	if err := store.ChangeInstallation(owner, row.ID, row.Digest, "enable", admit); err != nil {
		t.Fatal(err)
	}
	if len(list(owner)) != 0 {
		t.Fatal("revived profile after re-enable")
	}
	if err := set(owner, true); err != nil {
		t.Fatal(err)
	}
	if err := store.ChangeInstallation(owner, row.ID, row.Digest, "uninstall", admit); err != nil {
		t.Fatal(err)
	}
	if len(list(owner)) != 0 {
		t.Fatal("survived uninstall")
	}
}

func TestProfileAccessComparesAuthorizationsWithoutChangingSelectors(t *testing.T) {
	native := &profiles.Profile{}
	native.Chat.EnabledSkills = []string{"nota"}
	plugin := *native
	plugin.Chat.EnabledSkills = []string{"private-selector"}
	bindings := installationSkillBindings{required: map[string]string{"nota": "native:12345678"}, resolved: map[string]string{"nota": "private-selector"}, native: map[string]bool{"nota": true}}
	nativeSig, _, err := profileAccess(native, installationSkillBindings{})
	if err != nil {
		t.Fatal(err)
	}
	signature, labels, err := profileAccess(&plugin, bindings)
	if err != nil || signature != nativeSig || len(labels) != 1 || labels[0] != "nota" {
		t.Fatal(signature, labels, err)
	}
	delete(bindings.native, "nota")
	other, _, err := profileAccess(&plugin, bindings)
	if err != nil || other == nativeSig || plugin.Chat.EnabledSkills[0] != "private-selector" {
		t.Fatal(other, err)
	}
}

func TestProfileGroupsPreserveEachActivationAcrossUpgrade(t *testing.T) {
	for _, scenario := range []string{"ativação anterior aos grupos", "perfil nativo importado depois"} {
		t.Run(scenario, func(t *testing.T) {
			db := managedJobTestDB(t)
			inventory := NewInventory(db)
			ctx := database.WithUserID(t.Context(), "colleague")
			admit := func(_ *gorm.DB, commit func() error) error { return commit() }
			install := func(name string) database.PluginInstallation {
				t.Helper()
				root := t.TempDir()
				dir := filepath.Join(root, nativeExtension, "profiles")
				if err := os.MkdirAll(dir, 0700); err != nil {
					t.Fatal(err)
				}
				manifest := `{"$schema":"` + pluginpackage.ManifestSchema + `","name":"` + name + `","extensions":{"br.com.inclunet.assistente":{"version":1,"profiles":["writer"]}}}`
				if err := os.WriteFile(filepath.Join(root, "plugin.json"), []byte(manifest), 0600); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(dir, "writer.json"), []byte(`{"name":"Writer","chat":{"llm_provider":"$default","response_timeout":60,"disable_tools":true}}`), 0600); err != nil {
					t.Fatal(err)
				}
				snap, err := pluginpackage.InspectLocal(root)
				if err != nil {
					t.Fatal(err)
				}
				row, err := inventory.InstallLocal(ctx, root, snap.Digest, "")
				if err != nil {
					t.Fatal(err)
				}
				return row
			}
			first, second := install("first"), install("second")
			const key = "profiles/writer"
			if err := inventory.SetProfileActive(ctx, first.ID, first.Digest, key, true, admit); err != nil {
				t.Fatal(err)
			}
			var original database.PluginProfileActivation
			if err := db.Where("installation_id=?", first.ID).Take(&original).Error; err != nil {
				t.Fatal(err)
			}
			if scenario == "ativação anterior aos grupos" {
				if err := db.Model(&original).Update("group_slug", "").Error; err != nil {
					t.Fatal(err)
				}
			} else {
				inventory = inventory.WithLocalProfileReview(func(use func(profiles.PortableDefinitions, error) error) error {
					return use(profiles.PortableDefinitions{"writer": func() ([]byte, error) { return original.Definition, nil }}, nil)
				})
			}
			snap, err := inventory.installedSnapshot(ctx, second.ID, second.Digest)
			if err != nil {
				t.Fatal(err)
			}
			components := DiscoverComponents(snap)
			if err := inventory.DescribeProfileDependencies(ctx, components, snap, second.ID); err != nil {
				t.Fatal(err)
			}
			if len(components) != 1 || components[0].Reason != "profileAlreadyAvailable" {
				t.Fatalf("prévia: %+v", components)
			}
			if err := inventory.SetProfileActive(ctx, second.ID, second.Digest, key, true, admit); !errors.Is(err, errProfileReviewChanged) {
				t.Fatalf("ativação sem prévia atualizada: %v", err)
			}
			if err := inventory.ReuseProfile(ctx, second.ID, second.Digest, key, components[0].ProfileReuseToken, admit); err != nil {
				t.Fatal(err)
			}
			if err := inventory.SetProfileActive(ctx, second.ID, second.Digest, key, true, admit); !errors.Is(err, errProfileReviewChanged) {
				t.Fatalf("ativação já confirmada em outro diálogo: %v", err)
			}
			group, err := inventory.ListPluginProfiles(ctx)
			if err != nil || len(group) != 1 || group[0].Slug == original.Slug || len(group[0].Origins) != 0 || len(group[0].Aliases) != 2 {
				t.Fatal(group, err)
			}
			if _, err := inventory.GetPluginProfile(ctx, original.Slug); err != nil {
				t.Fatal(err)
			}
			if err := inventory.ChangeInstallation(ctx, first.ID, first.Digest, "disable", admit); err != nil {
				t.Fatal(err)
			}
			if _, err := inventory.GetPluginProfile(ctx, original.Slug); !errors.Is(err, gorm.ErrRecordNotFound) {
				t.Fatal(err)
			}
			selector := group[0].Slug
			if scenario == "perfil nativo importado depois" {
				if selector != "writer" {
					t.Fatalf("grupo não vinculado ao perfil importado: %s", selector)
				}
				selector = original.GroupSlug
			}
			if _, err := inventory.GetPluginProfile(ctx, selector); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestEditedNativeProfileStaysSeparate(t *testing.T) {
	db := managedJobTestDB(t)
	ctx := database.WithUserID(t.Context(), "reader")
	raw := []byte(`{"name":"Writer","chat":{"llm_provider":"$default","response_timeout":60}}`)
	pkg, err := readPackageProfile(raw)
	if err != nil {
		t.Fatal(err)
	}
	installed := database.PluginInstallation{UserID: "reader", Name: "team", Digest: "version", Origin: "origin"}
	if err := db.Create(&installed).Error; err != nil {
		t.Fatal(err)
	}
	private := "plugin--12345678-1234-4234-8234-123456789abc"
	row := database.PluginProfileActivation{InstallationID: installed.ID, ComponentKey: "profiles/writer", GroupSlug: "writer", Slug: private, Digest: installed.Digest, Definition: raw}
	if err := db.Create(&row).Error; err != nil {
		t.Fatal(err)
	}
	pkg.Chat.ResponseTimeout = 90
	edited, err := json.Marshal(pkg)
	if err != nil {
		t.Fatal(err)
	}
	source := NewInventory(db).WithLocalProfileReview(func(use func(profiles.PortableDefinitions, error) error) error {
		return use(profiles.PortableDefinitions{"writer": func() ([]byte, error) { return edited, nil }}, nil)
	})
	infos, err := source.ListPluginProfiles(ctx)
	if err != nil || len(infos) != 1 || infos[0].Slug != "plugin--12345678-1234-4234-8234-123456789abc" || len(infos[0].Origins) != 0 {
		t.Fatal(infos, err)
	}
	other := database.PluginProfileActivation{InstallationID: installed.ID, ComponentKey: "profiles/reviewer", Slug: profiles.PluginPrefix + "reviewer", GroupSlug: profiles.PluginPrefix + "reviewers", Digest: installed.Digest, Definition: raw}
	if err := db.Create(&other).Error; err != nil {
		t.Fatal(err)
	}
	reads := 0
	source = NewInventory(db).WithLocalProfileReview(func(use func(profiles.PortableDefinitions, error) error) error {
		reads++
		return use(profiles.PortableDefinitions{"writer": func() ([]byte, error) { return nil, os.ErrPermission }}, nil)
	})
	infos, err = source.ListPluginProfiles(ctx)
	if err != nil || len(infos) != 2 || reads != 1 {
		t.Fatal(infos, reads, err)
	}

}

func TestNativeProfileCombinesLegacyInstallationAliases(t *testing.T) {
	db := managedJobTestDB(t)
	ctx := database.WithUserID(t.Context(), "reader")
	raw := []byte(`{"name":"Writer","chat":{"llm_provider":"$default","response_timeout":60}}`)
	for _, name := range []string{"first", "second"} {
		row := database.PluginInstallation{UserID: "reader", Name: name, Digest: "v1", Origin: name}
		if err := db.Create(&row).Error; err != nil {
			t.Fatal(err)
		}
		activation := database.PluginProfileActivation{InstallationID: row.ID, ComponentKey: "profiles/writer", Slug: profiles.PluginPrefix + uuid.NewString(), Digest: "v1", Definition: raw}
		if err := db.Create(&activation).Error; err != nil {
			t.Fatal(err)
		}
	}
	store := NewInventory(db).WithLocalProfileReview(func(use func(profiles.PortableDefinitions, error) error) error {
		return use(profiles.PortableDefinitions{"writer": func() ([]byte, error) { return raw, nil }}, nil)
	})
	items, err := store.ListPluginProfiles(ctx)
	if err != nil || len(items) != 1 || items[0].Slug != "writer" || len(items[0].Aliases) != 2 || len(items[0].Origins) != 0 {
		t.Fatal(items, err)
	}
	if err := db.Model(&database.PluginProfileActivation{}).Where("component_key=?", "profiles/writer").Update("group_slug", "writer").Error; err != nil {
		t.Fatal(err)
	}
	store = NewInventory(db)
	items, err = store.ListPluginProfiles(ctx)
	if err != nil || len(items) != 1 || !profiles.IsPluginProfile(items[0].Slug) || len(items[0].Aliases) != 2 {
		t.Fatal(items, err)
	}

}
