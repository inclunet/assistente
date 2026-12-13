package plugins

import (
	"assistente/internal/database"
	"assistente/internal/testutil/dbfixture"
	"context"
	"errors"
	"gorm.io/gorm"
	"os"
	"path/filepath"
	"testing"
)

func TestExportRefusesReplacedPickerDirectory(t *testing.T) {
	dbfixture.Open(t)
	parent := t.TempDir()
	dir := filepath.Join(parent, "target")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	picked := false
	inventory := NewInventory(database.DB()).WithBuilderSkillFiles(func([]string, int) (map[string][]byte, error) {
		if picked {
			picked = false
			if err := os.Rename(dir, filepath.Join(parent, "old")); err != nil {
				t.Skipf("filesystem disallows renaming open directory: %v", err)
			}
			if err := os.Mkdir(dir, 0700); err != nil {
				t.Fatal(err)
			}
		}
		return map[string][]byte{"docs/SKILL.md": []byte("---\nname: docs\ndescription: Help\n---\nHello.")}, nil
	})
	ctx := database.WithUserID(context.Background(), "author")
	p := BuilderProject{Selection: BuilderRequest{Name: "kit", Skills: []string{"docs"}}}
	_, snap, err := inventory.BuildPackage(ctx, p.Selection)
	if err != nil {
		t.Fatal(err)
	}
	result, err := inventory.ExportBuilder(ctx, p, snap.Digest, nil, func(string) (string, error) { picked = true; return filepath.Join(dir, "kit.zip"), nil }, nil, func(_ *gorm.DB, fn func() error) error { return fn() })
	if !errors.Is(err, ErrBuilderDestination) || result != "" {
		t.Fatal(result, err)
	}
	for _, name := range []string{"old", "target"} {
		files, err := os.ReadDir(filepath.Join(parent, name))
		if err != nil || len(files) != 0 {
			t.Fatal(files, err)
		}
	}
}
