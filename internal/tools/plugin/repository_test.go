package plugin

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"assistente/internal/commandsecurity"
	"assistente/internal/database"
	"assistente/internal/plugins"
	"assistente/internal/testutil/dbfixture"
	"assistente/internal/tools/invocationctx"
	"gorm.io/gorm"
)

func TestRepositoryToolManagesReviewedCatalogInCallingAccount(t *testing.T) {
	dbfixture.Open(t)
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, ".claude-plugin"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, ".claude-plugin", "marketplace.json"), []byte(`{"name":"market","plugins":[{"name":"example","source":"./plugins/example"}]}`), 0600); err != nil {
		t.Fatal(err)
	}
	i := plugins.NewInventory(database.DB())
	allow := false
	tool := NewRepository(func() *plugins.Inventory { return i }, func(context.Context) (commandsecurity.Admission, error) {
		return func(_ *gorm.DB, f func() error) error { return f() }, nil
	}, func(context.Context, string, string) error {
		if !allow {
			return errors.New("recusado")
		}
		return nil
	})
	ctx := invocationctx.WithWorkspace(database.WithUserID(t.Context(), "owner"), dir)
	call := func(ctx context.Context, args map[string]string) (string, error) {
		b, err := json.Marshal(args)
		if err != nil {
			t.Fatal(err)
		}
		res, err := tool.Execute(ctx, b)
		return res.Content, err
	}
	add := map[string]string{"action": "add", "kind": "folder", "origin": dir}
	if _, err := call(ctx, add); err == nil {
		t.Fatal("adicionou sem aceite")
	}
	allow = true
	if _, err := call(ctx, add); err != nil {
		t.Fatal(err)
	}
	rows, err := i.Repositories(ctx)
	if err != nil || len(rows) != 1 {
		t.Fatal(rows, err)
	}
	q := map[string]string{"action": "get", "id": rows[0].ID}
	if out, err := call(ctx, q); err != nil || !strings.Contains(out, "example") {
		t.Fatal(out, err)
	}
	if _, err := call(database.WithUserID(t.Context(), "other"), q); err == nil {
		t.Fatal("loja de outra conta")
	}
	q["action"] = "refresh"
	q["revision"] = "obsoleta"
	if _, err := call(ctx, q); err == nil {
		t.Fatal("atualizou revisão obsoleta")
	}
	q["revision"] = rows[0].Revision
	if _, err := call(ctx, q); err != nil {
		t.Fatal(err)
	}
	q["action"] = "remove"
	allow = false
	if _, err := call(ctx, q); err == nil {
		t.Fatal("removeu sem confirmação")
	}
	allow = true
	if _, err := call(ctx, q); err != nil {
		t.Fatal(err)
	}
	if rows, err := i.Repositories(ctx); err != nil || len(rows) != 0 {
		t.Fatal(rows, err)
	}
}
