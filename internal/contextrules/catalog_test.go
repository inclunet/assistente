package contextrules

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"assistente/internal/commandsecurity"
	"assistente/internal/contextprovider"
	"assistente/internal/database"
	"assistente/internal/sqlite"
	"assistente/internal/tools/invocationctx"
	"gorm.io/gorm"
)

func TestCatalogKeepsAccountScopeAndIndependentSources(t *testing.T) {
	dir := t.TempDir()
	db, err := gorm.Open(sqlite.Open(filepath.Join(dir, "rules.db")), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	conn, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	if err = db.AutoMigrate(&database.ContextRule{}, &database.PluginInstallation{}); err != nil {
		t.Fatal(err)
	}
	alice := database.WithUserID(context.Background(), "alice")
	bob := database.WithUserID(context.Background(), "bob")
	admit := commandsecurity.Admission(func(_ *gorm.DB, commit func() error) error { return commit() })
	offline := errors.New("snapshot indisponível")
	c := Catalog{DB: func() *gorm.DB { return db }, PluginRules: func(context.Context) ([]Rule, error) { return nil, offline }}
	r := Rule{Name: "Docs", Origin: Personal, Patterns: []string{"**/*.md"}, Instructions: "Use linguagem simples."}
	if err := c.Save(alice, dir, r, admit); err != nil {
		t.Fatal(err)
	}
	items, err := c.List(alice, dir)
	if !errors.Is(err, offline) || len(items) != 1 {
		t.Fatalf("lista parcial=%+v, erro=%v", items, err)
	}
	missing := filepath.Join(dir, "indisponivel")
	partial, err := c.List(alice, missing)
	if !errors.Is(err, os.ErrNotExist) || len(partial) != 1 || partial[0].ID != items[0].ID {
		t.Fatalf("projeto indisponível: lista=%+v, erro=%v", partial, err)
	}
	blocks, err := c.projectBlocks(alice, missing, nil, 4000, nil, []string{"README.md"})
	if !errors.Is(err, os.ErrNotExist) || len(blocks) != 1 || blocks[0].Name != items[0].ID {
		t.Fatalf("anexo sem projeto acessível: blocos=%+v, erro=%v", blocks, err)
	}
	id := items[0].ID
	if err := c.SetActive(alice, dir, id, "", false, admit); err != nil {
		t.Fatal(err)
	}
	items, _ = c.List(alice, dir)
	if len(items) != 1 || !items[0].Disabled {
		t.Fatalf("regra pessoal não desativada: %+v", items)
	}
	if err := c.Delete(bob, dir, id, admit); !errors.Is(err, gorm.ErrRecordNotFound) {
		t.Fatalf("exclusão fora da conta: %v", err)
	}
	if err := os.MkdirAll(filepath.Join(dir, ".cursor", "rules"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, ".cursor", "rules", "large.mdc"), make([]byte, MaxDefinitionBytes+1), 0600); err != nil {
		t.Fatal(err)
	}
	items, _ = c.List(alice, dir)
	if len(items) != 1 || items[0].ID != id {
		t.Fatalf("MDC indisponível ocultou regra pessoal: %+v", items)
	}
	if err := os.WriteFile(filepath.Join(dir, ".cursor", "rules", "native.mdc"), []byte("---\nglobs: '**/*.md'\n---\nProjeto"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, state := range []bool{false, true} {
		if err := c.SetActive(alice, dir, "file:native.mdc", "", state, admit); err != nil {
			t.Fatal(err)
		}
		for _, subject := range []struct {
			ctx          context.Context
			wantDisabled bool
		}{{alice, !state}, {bob, false}} {
			list, _ := c.List(subject.ctx, dir)
			var found bool
			for _, item := range list {
				if item.ID == "file:native.mdc" {
					found = true
					if item.Disabled != subject.wantDisabled {
						t.Fatalf("regra de projeto: %+v", item)
					}
				}
			}
			if !found {
				t.Fatal("regra do projeto ausente")
			}
		}
	}

	if err := os.WriteFile(filepath.Join(dir, ".cursor", "rules", "all.mdc"), []byte("---\nalwaysApply: true\n---\nProjeto inteiro"), 0600); err != nil {
		t.Fatal(err)
	}
	p := Provider{Catalog: c}
	for _, active := range []bool{false, true} {
		if err := c.SetActive(alice, dir, "file:all.mdc", "", active, admit); err != nil {
			t.Fatal(err)
		}
		for _, tc := range []struct {
			ctx     context.Context
			enabled bool
		}{{alice, active}, {bob, true}} {
			blocks, err := p.Build(invocationctx.WithWorkspace(tc.ctx, dir), contextprovider.BuildRequest{})
			if err != nil || (len(blocks) == 1) != tc.enabled || len(blocks) > 1 {
				t.Fatalf("ativação %v: %+v %v", tc.enabled, blocks, err)
			}
		}
	}

}
