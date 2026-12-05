package plugins

import (
	"assistente/internal/database"
	"assistente/internal/pluginpackage"
	"assistente/internal/skills"
	"assistente/internal/sqlite"
	"context"
	"encoding/json"
	"errors"
	"gorm.io/gorm"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestInstalledSkillActivationAndSlashIsolation(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "components.db")), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = sqlDB.Close() })
	if err := db.AutoMigrate(&database.PluginInstallation{}, &database.PluginRevision{}, &database.ContextRule{}, &database.PluginSkillActivation{}, &database.PluginAgentActivation{}, &database.AuthorizationRule{}, &database.PluginTemplateBinding{}, &database.PluginJobBinding{}, &database.PluginProfileActivation{}, &database.Job{}, &database.PluginProviderBinding{}, &database.LLMProvider{}, &database.PluginMCPData{}, &database.PluginMCPBinding{}, &database.MCPServer{}); err != nil {
		t.Fatal(err)
	}
	root, err := os.OpenRoot(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = root.Close() }()
	store := NewInventory(db)
	if err := root.WriteFile("plugin.json", []byte(`{"name":"tools","$schema":"`+pluginpackage.ManifestSchema+`"}`), 0600); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"note", "restricted", "with-shell"} {
		if err := root.MkdirAll("skills/"+name, 0700); err != nil {
			t.Fatal(err)
		}
		settings := ""
		if name == "restricted" {
			settings = "allowed-tools: Read\n"
		}
		raw := "---\nname: " + name + "\ndescription: Example instruction skill\n" + settings + "---\nReviewed instructions."
		if name == "note" {
			raw += "\n![diagrama](fig.png)\n\n~~~text\n!exemplo\n~~~"
		}
		if name == "with-shell" {
			raw += "\n!echo checked"
		}
		if err := root.WriteFile("skills/"+name+"/SKILL.md", []byte(raw), 0600); err != nil {
			t.Fatal(err)
		}
	}
	snap, err := pluginpackage.InspectLocal(root.Name())
	if err != nil {
		t.Fatal(err)
	}
	alice := database.WithUserID(context.Background(), "alice")
	bob := database.WithUserID(context.Background(), "bob")
	row, err := store.InstallLocal(alice, snap.Origin, snap.Digest, "")
	if err != nil {
		t.Fatal(err)
	}
	allow := func(_ *gorm.DB, commit func() error) error { return commit() }
	deny := func(_ *gorm.DB, _ func() error) error { return database.ErrUserScopeRequired }
	if err := store.SetSkillActive(alice, row.ID, row.Digest, "skills/note", true, deny); err != database.ErrUserScopeRequired {
		t.Fatal(err)
	}
	if rows, err := store.ActiveSkills(alice, nil); err != nil || len(rows) != 0 {
		t.Fatal(rows, err)
	}
	if err := store.SetSkillActive(bob, row.ID, row.Digest, "skills/note", true, allow); err == nil {
		t.Fatal("foreign activation")
	}
	if err := store.SetSkillActive(alice, row.ID, row.Digest, "skills/with-shell", true, allow); err == nil {
		t.Fatal("activated inline shell as plain instructions")
	}
	if err := store.SetSkillActive(alice, row.ID, row.Digest, "skills/restricted", true, allow); err == nil {
		t.Fatal("ignored a tool restriction")
	}
	if err := store.SetSkillActive(alice, row.ID, row.Digest, "skills/note", true, allow); err != nil {
		t.Fatal(err)
	}
	t.Run("concessões independentes para uma definição", func(t *testing.T) {
		another := t.TempDir()
		if err := os.CopyFS(another, root.FS()); err != nil {
			t.Fatal(err)
		}
		dup, err := pluginpackage.InspectLocal(another)
		if err != nil {
			t.Fatal(err)
		}
		second, err := store.InstallLocal(alice, another, dup.Digest, "")
		if err != nil {
			t.Fatal(err)
		}
		details, err := store.InstalledComponents(alice, second.ID, second.Digest)
		if err != nil {
			t.Fatal(err)
		}
		var token string
		for _, c := range details {
			if c.Key == "skills/note" && c.Reason == "skillAlreadyAvailable" {
				token = c.SkillReuseToken
			}
		}
		if token == "" {
			t.Fatal(details)
		}
		if err := store.SetSkillActive(alice, second.ID, second.Digest, "skills/note", true, allow); !errors.Is(err, ErrInstallationChanged) {
			t.Fatal(err)
		}
		if err := store.SetSkillActive(alice, row.ID, row.Digest, "skills/note", false, allow); err != nil {
			t.Fatal(err)
		}
		if err := store.SetSkillActive(alice, row.ID, row.Digest, "skills/note", true, allow); err != nil {
			t.Fatal(err)
		}
		if err := store.ReuseSkill(alice, second.ID, second.Digest, "skills/note", token, allow); !errors.Is(err, ErrInstallationChanged) {
			t.Fatal(err)
		}
		updated, err := store.InstalledComponents(alice, second.ID, second.Digest)
		if err != nil {
			t.Fatal(err)
		}
		for _, c := range updated {
			if c.Key == "skills/note" {
				token = c.SkillReuseToken
			}
		}
		if err := store.ReuseSkill(alice, second.ID, second.Digest, "skills/note", token, allow); err != nil {
			t.Fatal(err)
		}
		live, err := store.ActiveSkills(alice, nil)
		if err != nil || len(live) != 1 {
			t.Fatal(live, err)
		}
		var source, consumer database.PluginSkillActivation
		for id, target := range map[string]*database.PluginSkillActivation{row.ID: &source, second.ID: &consumer} {
			if err := db.Where("installation_id=?", id).Take(target).Error; err != nil {
				t.Fatal(err)
			}
		}
		prepared := func(grant database.PluginSkillActivation) skills.Skill {
			selected := skills.ResolveSelectionPolicy(live, []string{profileSkillSelector(grant)}, false, false)
			if len(selected.Base) != 1 || selected.Base[0].Slug != live[0].Slug {
				t.Fatal(selected)
			}
			return selected.Base[0]
		}
		sourceSkill, consumerSkill := prepared(source), prepared(consumer)
		missing := skills.ResolveSelectionPolicy(live, []string{skills.PluginGrantPrefix + "revogado", live[0].Slug}, false, false)
		if missing.Err == nil || len(missing.Base) > 0 || len(missing.OnDemand) > 0 {
			t.Fatal("concessão ausente promoveu a skill posterior", missing)
		}
		if err := store.SetSkillActive(alice, row.ID, row.Digest, "skills/note", false, allow); err != nil {
			t.Fatal(err)
		}
		if err := sourceSkill.CheckCommandActivation(alice); !errors.Is(err, ErrComponentUnavailable) {
			t.Fatalf("concessão revogada ainda válida: %v", err)
		}
		if err := consumerSkill.CheckCommandActivation(alice); err != nil {
			t.Fatalf("concessão independente: %v", err)
		}
		remaining, err := store.ActiveSkills(alice, nil)
		if err != nil || len(remaining) != 1 || remaining[0].Slug != live[0].Slug {
			t.Fatal(remaining, err)
		}
		if err := store.ChangeInstallation(alice, second.ID, second.Digest, "uninstall", allow); err != nil {
			t.Fatal(err)
		}
		if err := store.SetSkillActive(alice, row.ID, row.Digest, "skills/note", true, allow); err != nil {
			t.Fatal(err)
		}
	})
	manager := skills.NewManagerWithInstalledSkills(store.ActiveSkills)
	live, err := store.ActiveSkills(alice, nil)
	if err != nil || len(live) != 1 {
		t.Fatal(live, err)
	}
	catalog, err := skills.ListForContext(alice, manager)
	if err != nil {
		t.Fatal(err)
	}
	policy := skills.ResolveSelectionPolicy(catalog, nil, false, false)
	result, found, err := skills.InvokeContext(alice, "/"+live[0].Slug, manager, "conv", policy)
	if err != nil || !found || !strings.Contains(result.Content, "Reviewed instructions") {
		t.Fatal(result, found, err)
	}
	foreign, err := store.ActiveSkills(bob, nil)
	if err != nil || len(foreign) != 0 {
		t.Fatal(foreign, err)
	}
	if err := store.SetSkillActive(alice, row.ID, row.Digest, "skills/note", false, allow); err != nil {
		t.Fatal(err)
	}
	if active, err := store.ActiveSkills(alice, nil); err != nil || len(active) != 0 {
		t.Fatal(active, err)
	}
	if err := store.SetSkillActive(alice, row.ID, row.Digest, "skills/note", true, allow); err != nil {
		t.Fatal(err)
	}
	if err := root.WriteFile("README.md", []byte("change"), 0600); err != nil {
		t.Fatal(err)
	}
	changed, err := pluginpackage.InspectLocal(root.Name())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.InstallLocal(alice, changed.Origin, changed.Digest, row.Digest); err != nil {
		t.Fatal(err)
	}
	if active, err := store.ActiveSkills(alice, nil); err != nil || len(active) != 0 {
		t.Fatal(active, err)
	}

	if err := store.ChangeInstallation(bob, row.ID, changed.Digest, "disable", allow); err == nil {
		t.Fatal("foreign account disabled package")
	}
	if err := store.ChangeInstallation(alice, row.ID, row.Digest, "uninstall", allow); !errors.Is(err, ErrInstallationChanged) {
		t.Fatal(err)
	}
	if err := store.SetSkillActive(alice, row.ID, changed.Digest, "skills/note", true, allow); err != nil {
		t.Fatal(err)
	}
	revoked := errors.New("revoked")
	if err := store.ChangeInstallation(alice, row.ID, changed.Digest, "disable", func(*gorm.DB, func() error) error { return revoked }); !errors.Is(err, revoked) {
		t.Fatal(err)
	}
	if active, err := store.ActiveSkills(alice, nil); err != nil || len(active) != 1 {
		t.Fatal(active, err)
	}
	if err := store.ChangeInstallation(alice, row.ID, changed.Digest, "disable", allow); err != nil {
		t.Fatal(err)
	}
	if active, err := store.ActiveSkills(alice, nil); err != nil || len(active) != 0 {
		t.Fatal(active, err)
	}
	if err := store.SetSkillActive(alice, row.ID, changed.Digest, "skills/note", true, allow); !errors.Is(err, ErrInstallationDisabled) {
		t.Fatal(err)
	}
	if err := store.ChangeInstallation(alice, row.ID, changed.Digest, "enable", allow); err != nil {
		t.Fatal(err)
	}
	if active, err := store.ActiveSkills(alice, nil); err != nil || len(active) != 0 {
		t.Fatal(active, err)
	}
	if err := store.SetSkillActive(alice, row.ID, changed.Digest, "skills/note", true, allow); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := store.ChangeInstallation(alice, row.ID, changed.Digest, "uninstall", allow); err != nil {
			t.Fatal(err)
		}
	}
	if rows, err := store.List(alice); err != nil || len(rows) != 0 {
		t.Fatal(rows, err)
	}
	var count int64
	if err := db.Model(&database.PluginRevision{}).Where("installation_id=?", row.ID).Count(&count).Error; err != nil || count != 0 {
		t.Fatal(count, err)
	}
	if _, err := root.Stat("plugin.json"); err != nil {
		t.Fatal(err)
	}
}

func TestSkillRevisionCoversOnlyItsTreeAndInterpreter(t *testing.T) {
	snap := &pluginpackage.LocalSnapshot{Files: map[string][]byte{"skills/tarefa/SKILL.md": []byte("body"), "skills/tarefa/apoio/a.txt": []byte("um")}}
	revision := func() string { return skillRevisions(snap, []string{"skills/tarefa"})["skills/tarefa"] }
	first := revision()
	snap.Files["skills/tarefa-extra/apoio/a.txt"] = []byte("outro")
	if revision() != first {
		t.Fatal("uma skill vizinha alterou a revisão")
	}
	snap.Files["skills/tarefa/apoio/a.txt"] = []byte("dois")
	second := revision()
	if second == first {
		t.Fatal("arquivo de apoio não alterou a revisão")
	}
	snap.Manifest.Format = pluginpackage.ClaudeCode
	if revision() == second {
		t.Fatal("mudança de interpretação não alterou a revisão")
	}
}

func TestNativeSkillLinkNeverPublishesAPackageFallback(t *testing.T) {
	ctx := database.WithUserID(t.Context(), "reader")
	raw := "---\nname: notes\ndescription: Notes\n---\nReviewed instructions."
	local := raw
	support := map[string][]byte{"references/notes.md": []byte("original")}
	var discoveryErr error
	available := true
	store := NewInventory(managedJobTestDB(t)).WithSkillDefinitions(func() (skills.PortableDefinitions, error) {
		files := skills.PortableDefinitions{}
		if available {
			files["notes"] = func() (map[string][]byte, error) {
				tree := maps.Clone(support)
				tree["SKILL.md"] = []byte(local)
				return tree, nil
			}
		}
		return files, discoveryErr
	})
	store = store.WithBuilderSkillFiles(func(_ []string, _ int) (map[string][]byte, error) {
		return map[string][]byte{"notes/SKILL.md": []byte(raw), "notes/references/notes.md": []byte("original")}, nil
	})
	_, snap, err := store.BuildPackage(ctx, BuilderRequest{Name: "example", Skills: []string{"notes"}})
	if err != nil {
		t.Fatal(err)
	}
	allow := func(_ *gorm.DB, commit func() error) error { return commit() }
	install, err := store.InstallSource(ctx, snap.Origin, snap.Digest, "", nil, allow, func() (*pluginpackage.LocalSnapshot, error) { return snap, nil })
	if err != nil {
		t.Fatal(err)
	}
	details := func() Component {
		t.Helper()
		items, err := store.InstalledComponents(ctx, install.ID, snap.Digest)
		if err != nil || len(items) != 1 {
			t.Fatal(items, err)
		}
		return items[0]
	}
	discoveryErr = errors.New("inaccessible directory")
	if c := details(); c.Reason != "localSkillDiscoveryUnavailable" || c.SkillReuseToken != "" {
		t.Fatal(c)
	}
	discoveryErr = nil
	c := details()
	if c.Reason != "nativeSkillAvailable" || c.SkillReuseToken == "" {
		t.Fatal(c)
	}
	for _, change := range []string{"edited", "removed", "added"} {
		switch change {
		case "edited":
			support["references/notes.md"] = []byte("changed")
		case "removed":
			delete(support, "references/notes.md")
		case "added":
			support["other.md"] = []byte("other")
		}
		if current := details(); current.Reason != "skillConflict" || current.SkillReuseToken != "" {
			t.Fatalf("%s: %+v", change, current)
		}
		if err := store.ReuseSkill(ctx, install.ID, snap.Digest, c.Key, c.SkillReuseToken, allow); !errors.Is(err, ErrInstallationChanged) {
			t.Fatalf("%s: %v", change, err)
		}
		support = map[string][]byte{"references/notes.md": []byte("original")}
	}
	local = raw + "changed"
	if err := store.ReuseSkill(ctx, install.ID, snap.Digest, c.Key, c.SkillReuseToken, allow); !errors.Is(err, ErrInstallationChanged) {
		t.Fatal(err)
	}
	local = raw
	if err := store.ReuseSkill(ctx, install.ID, snap.Digest, c.Key, c.SkillReuseToken, allow); err != nil {
		t.Fatal(err)
	}
	if c := details(); !c.Active || c.Slug != "notes" || c.Reason != "" {
		t.Fatal(c)
	}
	var grant database.PluginSkillActivation
	if err := store.db.Where("installation_id=?", install.ID).Take(&grant).Error; err != nil {
		t.Fatal(err)
	}
	requirement, err := json.Marshal(map[string]string{"notes": grant.SkillRevision})
	if err != nil {
		t.Fatal(err)
	}
	scans := 0
	catalog := store.WithLocalSkillReview(func(use func(skills.PortableDefinitions, error) error) error {
		scans++
		files, err := store.skillDefinitions()
		return use(files, err)
	})
	for _, key := range []string{"one", "two"} {
		profile := database.PluginProfileActivation{InstallationID: install.ID, Digest: snap.Digest, ComponentKey: "profiles/" + key, Slug: "plugin--" + key, Definition: []byte(`{"name":"Profile","chat":{"llm_provider":"$default","response_timeout":60,"enabled_skills":["notes"]}}`), SkillRequirements: requirement}
		if err := store.db.Create(&profile).Error; err != nil {
			t.Fatal(err)
		}
	}
	if rows, err := catalog.ListPluginProfiles(ctx); err != nil || len(rows) != 2 || scans != 1 {
		t.Fatalf("catálogo: perfis=%v scans=%d erro=%v", rows, scans, err)
	}
	p, err := catalog.GetPluginProfile(ctx, "plugin--one")
	if err != nil {
		t.Fatal(err)
	}
	meta, body, err := skills.Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	native := skills.Skill{SkillMetadata: *meta, Slug: "notes", Source: "home", Content: body, DefinitionDigest: pluginpackage.FilesDigest(map[string][]byte{"SKILL.md": []byte(raw)})}
	collection, err := catalog.ActiveSkills(ctx, []skills.Skill{native})
	if err != nil {
		t.Fatal(err)
	}
	policy := skills.ResolveSelectionPolicy(collection, p.Chat.EnabledSkills, false, false)
	if len(policy.Base) != 1 || policy.Base[0].CheckCommandActivation == nil {
		t.Fatal("vínculo local ausente")
	}
	onDemand := skills.SelectionPolicy{OnDemand: policy.Base}
	if invocation, found, err := skills.InvokeContext(ctx, "/notes", skills.NewManager(), "conv", onDemand); !found || err != nil || !strings.Contains(invocation.Content, skills.PackageFilePrefix+profileSkillSelector(grant)+"/references%2Fnotes.md") {
		t.Fatalf("definição revisada: found=%v err=%v", found, err)
	}
	delete(support, "references/notes.md")
	if _, found, err := skills.InvokeContext(ctx, "/notes", skills.NewManager(), "conv", policy); !found || !errors.Is(err, ErrComponentUnavailable) {
		t.Fatalf("arquivo removido após seleção: found=%v err=%v", found, err)
	}
	support["references/notes.md"] = []byte("original")
	local = raw + "\n!echo changed"
	if _, found, err := skills.InvokeContext(ctx, "/notes", skills.NewManager(), "conv", policy); !found || !errors.Is(err, ErrComponentUnavailable) {
		t.Fatalf("edição após selecionar o perfil: found=%v err=%v", found, err)
	}
	local = raw
	available = false
	if err := store.ReuseSkill(ctx, install.ID, snap.Digest, c.Key, c.SkillReuseToken, allow); !errors.Is(err, ErrInstallationChanged) {
		t.Fatal(err)
	}
	if c := details(); c.Reason != "localSkillUnavailable" || !c.Active {
		t.Fatal(c)
	}
	if rows, err := store.ActiveSkills(ctx, nil); err != nil || len(rows) != 0 {
		t.Fatal(rows, err)
	}
	if err := store.SetSkillActive(ctx, install.ID, snap.Digest, c.Key, false, allow); err != nil {
		t.Fatal(err)
	}
}
