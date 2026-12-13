package plugin

import (
	"archive/zip"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"assistente/internal/commandsecurity"
	"assistente/internal/database"
	"assistente/internal/plugincatalog"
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
	if err := os.WriteFile(filepath.Join(dir, ".claude-plugin", "marketplace.json"), []byte(`{"name":"market","owner":{"name":"Equipe"},"plugins":[{"name":"example","source":"./plugins/example"}]}`), 0600); err != nil {
		t.Fatal(err)
	}
	i := plugins.NewInventory(database.DB())
	allow := false
	tool := NewRepository(func() *plugins.Inventory { return i }, func(context.Context) (commandsecurity.Admission, error) {
		return func(_ *gorm.DB, f func() error) error { return f() }, nil
	}, func(context.Context, RepositoryChange) error {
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

func TestStoreSummaryDistinguishesMirrors(t *testing.T) {
	row := plugins.Repository{Indices: []plugincatalog.Index{{Name: "Equipe"}}}
	for _, origin := range []string{"https://one.test/store", "https://two.test/store"} {
		row.Origin = origin
		got := summarizeStore(row)
		if got.Origin != origin || got.Name != "Equipe" {
			t.Fatal(got)
		}
	}
}

func TestCatalogRejectsChangedFileDuringAuthorization(t *testing.T) {
	dbfixture.Open(t)
	dir := t.TempDir()
	filename := filepath.Join(dir, "marketplace.json")
	if err := os.WriteFile(filename, []byte(`{"name":"old","plugins":[]}`), 0600); err != nil {
		t.Fatal(err)
	}
	changed := false
	inventory := plugins.NewInventory(database.DB()).WithRepositoryRead(func(_ context.Context, path string) (string, error) {
		if path == filename && !changed {
			changed = true
			// Point the permission at a different existing file from the open handle.
			other := filepath.Join(dir, "other.json")
			if err := os.WriteFile(other, []byte("{}"), 0600); err != nil {
				return "", err
			}
			return other, nil
		}
		return path, nil
	})
	ctx := database.WithUserID(t.Context(), "author")
	err := inventory.SaveRepository(ctx, dir, "", "", func(_ *gorm.DB, fn func() error) error { return fn() })
	if !changed || !errors.Is(err, plugins.ErrInstallationChanged) {
		t.Fatal(changed, err)
	}
	rows, err := inventory.Repositories(ctx)
	if err != nil || len(rows) != 0 {
		t.Fatal(rows, err)
	}
}

func TestStoreZIPRequestsReadOnce(t *testing.T) {
	dbfixture.Open(t)
	file := filepath.Join(t.TempDir(), "store.zip")
	out, err := os.Create(file)
	if err != nil {
		t.Fatal(err)
	}
	z := zip.NewWriter(out)
	w, err := z.Create(".claude-plugin/marketplace.json")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = w.Write([]byte(`{"name":"store","owner":{"name":"Equipe"},"plugins":[{"name":"example","source":"./example"}]}`)); err != nil {
		t.Fatal(err)
	}
	if err = z.Close(); err != nil {
		t.Fatal(err)
	}
	if err = out.Close(); err != nil {
		t.Fatal(err)
	}
	reads := 0
	i := plugins.NewInventory(database.DB()).WithRepositoryRead(func(_ context.Context, path string) (string, error) { reads++; return path, nil })
	err = i.AddRepositoryZIP(database.WithUserID(t.Context(), "author"), file, "", func(_ *gorm.DB, f func() error) error { return f() })
	if err != nil || reads != 1 {
		t.Fatal(err, reads)
	}
}

func TestCatalogPagesReachEveryEntry(t *testing.T) {
	entries := make([]string, 10000)
	for n := range entries {
		entries[n] = strings.Repeat("p", 80)
	}
	for offset := 0; offset < len(entries); {
		result := catalogPage(entries, offset, 0)
		if len(result.Items) != 20 || result.Total != len(entries) {
			t.Fatal(offset, result)
		}
		offset += len(result.Items)
		if (offset < len(entries) && result.NextOffset != offset) || (offset == len(entries) && result.NextOffset != 0) {
			t.Fatal(offset, result.NextOffset)
		}
	}
}

func TestEmptyCatalogReturnsArray(t *testing.T) {
	b, err := json.Marshal(catalogPage[string](nil, 0, 0))
	if err != nil || string(b) != `{"items":[],"total":0}` {
		t.Fatal(string(b), err)
	}
}

func TestSelectedIndexNeedsOnlyFileRead(t *testing.T) {
	dbfixture.Open(t)
	dir := t.TempDir()
	path := filepath.Join(dir, ".claude-plugin", "marketplace.json")
	if err := os.Mkdir(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(`{"name":"market","owner":{"name":"Equipe"},"plugins":[]}`), 0600); err != nil {
		t.Fatal(err)
	}
	i := plugins.NewInventory(database.DB()).WithRepositoryRead(func(_ context.Context, p string) (string, error) {
		if p != path {
			return "", os.ErrPermission
		}
		return p, nil
	})
	ctx := database.WithUserID(t.Context(), "owner")
	allow := func(_ *gorm.DB, commit func() error) error { return commit() }
	if err := i.AddRepositoryIndex(ctx, path, allow); err != nil {
		t.Fatal(err)
	}
	rows, err := i.Repositories(ctx)
	if err != nil || len(rows) != 1 {
		t.Fatal(rows, err)
	}
	if err := i.SaveRepository(ctx, "", rows[0].ID, rows[0].Revision, allow); err != nil {
		t.Fatal(err)
	}
}
