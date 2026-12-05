package plugins

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"assistente/internal/contextprovider"
	"assistente/internal/contextrules"
	"assistente/internal/database"
	"gorm.io/gorm"

	"assistente/internal/pluginpackage"
)

func TestCursorFileRuleAndSkillSharePackage(t *testing.T) {
	snapshot := &pluginpackage.LocalSnapshot{Manifest: pluginpackage.Manifest{Format: pluginpackage.Cursor}, Files: map[string][]byte{
		"rules/ui.mdc":         []byte("---\nglobs: '**/*.tsx'\n---\nUse componentes nativos."),
		"skills/note/SKILL.md": []byte("---\ndescription: Read a note\n---\nRead"),
	}}
	found := map[string]bool{}
	for _, c := range DiscoverComponents(snapshot) {
		if c.Reason != "" {
			t.Fatalf("componente indisponível: %+v", c)
		}
		found[c.Kind] = true
	}
	if !found["contextRule"] || !found["skill"] {
		t.Fatal(found)
	}
}

func TestContextRuleActivationFollowsInstalledRevision(t *testing.T) {
	for _, action := range []string{"disable", "uninstall", "update"} {
		t.Run(action, func(t *testing.T) {
			db := managedJobTestDB(t)
			inventory := NewInventory(db)
			catalog := contextrules.Catalog{DB: func() *gorm.DB { return db }, PluginRules: inventory.ContextRules}
			alice := database.WithUserID(t.Context(), "alice")
			bob := database.WithUserID(t.Context(), "bob")
			admit := func(_ *gorm.DB, commit func() error) error { return commit() }
			dir := t.TempDir()
			for name, data := range map[string]string{".cursor-plugin/plugin.json": `{"name":"shared"}`, "rules/docs.mdc": "---\nglobs: '**/*.md'\n---\nInstruções da revisão."} {
				path := filepath.Join(dir, name)
				if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(path, []byte(data), 0600); err != nil {
					t.Fatal(err)
				}
			}
			install := func(ctx context.Context, previous string) database.PluginInstallation {
				t.Helper()
				preview, err := pluginpackage.InspectLocal(dir)
				if err != nil {
					t.Fatal(err)
				}
				row, err := inventory.InstallLocal(ctx, preview.Origin, preview.Digest, previous)
				if err != nil {
					t.Fatal(err)
				}
				return row
			}
			row := install(alice, "")
			id := contextrules.PluginRuleID(row.ID, "rules/docs.mdc", row.HookGeneration)
			check := func(ctx context.Context, want int) {
				t.Helper()
				blocks, err := (contextrules.Provider{Catalog: catalog}).Build(ctx, contextprovider.BuildRequest{AttachmentNames: []string{"README.md"}})
				if err != nil || len(blocks) != want {
					t.Fatalf("blocos=%+v, erro=%v, esperado=%d", blocks, err, want)
				}
			}
			if err := catalog.SetActive(alice, "", id, "outra-revisao", true, admit); err == nil {
				t.Fatal("revisão divergente aceita")
			}
			if err := catalog.SetActive(bob, "", id, row.Digest, true, admit); err == nil {
				t.Fatal("instalação de outra conta aceita")
			}
			denied := errors.New("sessão encerrada")
			if err := catalog.SetActive(alice, "", id, row.Digest, true, func(*gorm.DB, func() error) error { return denied }); !errors.Is(err, denied) {
				t.Fatal(err)
			}
			check(alice, 0)
			for _, active := range []bool{true, false, true} {
				if err := catalog.SetActive(alice, "", id, row.Digest, active, admit); err != nil {
					t.Fatal(err)
				}
				if active {
					check(alice, 1)
				} else {
					check(alice, 0)
				}
			}
			check(bob, 0)
			if action == "update" {
				if err := os.WriteFile(filepath.Join(dir, "rules/docs.mdc"), []byte("---\nglobs: '**/*.md'\n---\nNova revisão."), 0600); err != nil {
					t.Fatal(err)
				}
				install(alice, row.Digest)
			} else if err := inventory.ChangeInstallation(alice, row.ID, row.Digest, action, admit); err != nil {
				t.Fatal(err)
			}
			check(alice, 0)
			if action == "disable" {
				if err := inventory.ChangeInstallation(alice, row.ID, row.Digest, "enable", admit); err != nil {
					t.Fatal(err)
				}
			}
			if err := catalog.SetActive(alice, "", id, row.Digest, true, admit); err == nil {
				t.Fatal("ativação obsoleta aceita")
			}
		})
	}
}
