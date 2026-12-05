package plugins

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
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

func TestBuilderRuleReachesDestinationTurn(t *testing.T) {
	db := managedJobTestDB(t)
	dir := t.TempDir()
	inventory := NewInventory(db).WithBuilderProjectDirectory(func() string { return dir })
	catalog := contextrules.Catalog{DB: func() *gorm.DB { return db }, PluginRules: inventory.ContextRules}
	author := database.WithUserID(t.Context(), "author")
	reader := database.WithUserID(t.Context(), "reader")
	rule := database.ContextRule{UserID: "author", Origin: contextrules.Project, Source: dir, Name: "Arquivos Markdown", Patterns: []string{"**/*.md"}, Instructions: "Use a documentação local."}
	if err := db.Create(&rule).Error; err != nil {
		t.Fatal(err)
	}
	options, err := inventory.BuilderRules(author)
	if err != nil || len(options) != 1 || options[0].Slug != rule.ID || options[0].Type != contextrules.Project {
		t.Fatalf("catálogo do autor: %+v %v", options, err)
	}
	other, err := inventory.BuilderRules(reader)
	if err != nil || len(other) != 0 {
		t.Fatalf("catálogo de outra conta: %+v %v", other, err)
	}
	req := BuilderRequest{Name: "equipe", ContextRules: map[string]string{rule.ID: rule.Name}}
	if _, _, err := inventory.BuildPackage(reader, req); err == nil {
		t.Fatal("outra conta exportou a regra")
	}
	if _, _, err := inventory.WithBuilderProjectDirectory(func() string { return "" }).BuildPackage(author, req); err == nil {
		t.Fatal("regra fora do projeto exportada")
	}
	second := rule
	second.ID = ""
	second.Source = t.TempDir()
	if err := db.Create(&second).Error; err != nil {
		t.Fatal(err)
	}
	calls := 0
	alternating := inventory.WithBuilderProjectDirectory(func() string {
		calls++
		if calls == 1 {
			return dir
		}
		return second.Source
	})
	both := BuilderRequest{Name: "equipe", ContextRules: map[string]string{rule.ID: rule.Name, second.ID: second.Name}}
	if _, _, err := alternating.BuildPackage(author, both); err == nil || calls != 1 {
		t.Fatalf("seleção de dois projetos: chamadas=%d erro=%v", calls, err)
	}
	raw, snap, err := inventory.BuildPackage(author, req)
	if err != nil {
		t.Fatal(err)
	}
	const entry = "rules/arquivos-markdown.mdc"
	mdc := snap.Files[entry]
	if len(mdc) == 0 || bytes.Contains(mdc, []byte(rule.ID)) || bytes.Contains(mdc, []byte(dir)) || len(snap.Files[".cursor-plugin/plugin.json"]) == 0 {
		t.Fatal("definição portátil inesperada")
	}
	mixed := req
	mixed.Skills = []string{"notes"}
	skills := inventory.WithBuilderSkillFiles(func([]string, int) (map[string][]byte, error) {
		return map[string][]byte{"notes/SKILL.md": []byte("---\nname: notes\ndescription: Summarize\n---\nRead a note.")}, nil
	})
	mixedZIP, ms, err := skills.BuildPackage(author, mixed)
	if err != nil {
		t.Fatal(err)
	}
	if ms.Files[".cursor-plugin/plugin.json"] != nil || !bytes.Equal(ms.Files[entry], mdc) {
		t.Fatal("projeção mista inesperada")
	}
	for _, tc := range []struct {
		name   string
		data   []byte
		digest string
	}{
		{"regra", raw, snap.Digest}, {"misto", mixedZIP, ms.Digest},
	} {
		t.Run(tc.name, func(t *testing.T) {
			reader := database.WithUserID(t.Context(), "destino-"+tc.name)
			archive, err := pluginpackage.OpenArchive(tc.data)
			if err != nil {
				t.Fatal(err)
			}
			admit := func(_ *gorm.DB, commit func() error) error { return commit() }
			row, err := inventory.InstallSource(reader, "equipe", tc.digest, "", nil, admit, func() (*pluginpackage.LocalSnapshot, error) { return archive.Package("equipe", ".") })
			if err != nil {
				t.Fatal(err)
			}
			rules, err := catalog.List(reader, "")
			if err != nil || len(rules) != 1 || rules[0].Name != entry || rules[0].DisplayName != rule.Name || rules[0].Instructions != rule.Instructions || !slices.Equal(rules[0].Patterns, rule.Patterns) {
				t.Fatalf("definição no destino: %+v %v", rules, err)
			}
			if err := catalog.SetActive(reader, "", contextrules.PluginRuleID(row.ID, entry, row.HookGeneration), row.Digest, true, admit); err != nil {
				t.Fatal(err)
			}
			provider := contextrules.Provider{Catalog: catalog}
			for file, want := range map[string]int{"guia.md": 1, "guia.ts": 0} {
				blocks, err := provider.Build(reader, contextprovider.BuildRequest{AttachmentNames: []string{file}})
				if err != nil || len(blocks) != want {
					t.Fatalf("%s: blocos=%+v erro=%v", file, blocks, err)
				}
			}
		})
	}
}

func TestBuilderRuleFilesDistinguishHomonyms(t *testing.T) {
	names := map[string]string{"a": "Documentação", "b": "Documentação", "c": "CON", "d": "文", "e": "Segurança"}
	got := builderRuleFiles(names)
	seen := map[string]bool{}
	for id := range names {
		file := got[id]
		if file == "" || seen[file] || builderRuleFiles(names)[id] != file {
			t.Fatalf("arquivos instáveis ou duplicados: %+v", got)
		}
		seen[file] = true
	}
	if got["e"] != "rules/seguranca.mdc" {
		t.Fatal(got)
	}
}
