package workspace

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestConfirmedWorkspaceDeletionDocumentPresence(t *testing.T) {
	for _, scenario := range []string{"disappears", "reappears", "remains absent"} {
		t.Run(scenario, func(t *testing.T) {
			ctx := t.Context()
			m := newTestManager(t, t.TempDir())
			if err := m.Initialize(t.TempDir()); err != nil {
				t.Fatal(err)
			}
			source, err := m.CommandSnapshot()
			if err != nil {
				t.Fatal(err)
			}
			folder := t.TempDir()
			target, err := m.CreateForCommand(ctx, source, "Destino", folder)
			if err != nil {
				t.Fatal(err)
			}
			document := filepath.Join(folder, assistenteDir, workspaceFile)
			original, err := os.ReadFile(document)
			if err != nil {
				t.Fatal(err)
			}
			moveAside := func() {
				t.Helper()
				if err := os.Rename(document, document+".outside"); err != nil {
					t.Fatal(err)
				}
			}
			if scenario != "disappears" {
				moveAside()
			}
			selection, err := m.CaptureDeletion(ctx, source.WorkspaceID, target.ID)
			if err != nil {
				t.Fatal(err)
			}
			switch scenario {
			case "disappears":
				moveAside()
			case "reappears":
				if err := os.Rename(document+".outside", document); err != nil {
					t.Fatal(err)
				}
			}

			err = m.DeleteConfirmed(ctx, source.WorkspaceID, selection)
			if scenario == "remains absent" {
				if err != nil {
					t.Fatal(err)
				}
				if _, err := m.GetInfo(ctx, target.ID); err == nil {
					t.Fatal("preserved registration of confirmed absent document")
				}
				return
			}
			if !errors.Is(err, errWorkspaceDeletionChanged) {
				t.Fatalf("wanted refusal after presence changed: %v", err)
			}
			if _, err := m.GetInfo(ctx, target.ID); err != nil {
				t.Fatalf("registration was lost: %v", err)
			}
			untouched := document
			if scenario == "disappears" {
				untouched += ".outside"
				if _, err := os.Stat(document); !errors.Is(err, os.ErrNotExist) {
					t.Fatalf("unexpected document at the old path: %v", err)
				}
			}
			after, err := os.ReadFile(untouched)
			if err != nil || !bytes.Equal(after, original) {
				t.Fatalf("file was not preserved or restored byte-for-byte: %v", err)
			}
			leftovers, err := filepath.Glob(document + ".removing-*")
			if err != nil || len(leftovers) != 0 {
				t.Fatalf("temporary backups left behind: %v %v", leftovers, err)
			}
		})
	}
}
