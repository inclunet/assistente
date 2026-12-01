package workspace

import (
	"assistente/internal/configdir"
	"errors"
	"os"
	"path/filepath"
	"syscall"
	"testing"

	"gopkg.in/yaml.v3"
)

func TestStartupFallbackPreservesMigrationRemap(t *testing.T) {
	root := t.TempDir()
	t.Setenv("HOME", root)
	t.Setenv("USERPROFILE", root)
	t.Chdir(root)
	configdir.ResetForTests()
	t.Cleanup(configdir.ResetForTests)
	m := newTestManager(t, filepath.Join(root, ".assistente"))
	if err := m.Initialize(filepath.Join(root, "project")); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(root, ".assistente", "uuid-migration-remap.json")
	if err := os.WriteFile(path, []byte(`{"conversations":{},"task_lists":{}}`), 0600); err != nil {
		t.Fatal(err)
	}
	m.checkStartupWritable = func(path string) error {
		if path == root {
			return nil
		}
		return os.ErrPermission
	}
	if err := m.Initialize(""); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("migration remap lost: %v", err)
	}
}

func TestStartupFallsBackFromUnwritableRestoredWorkspace(t *testing.T) {
	root := t.TempDir()
	m := newTestManager(t, filepath.Join(root, ".assistente"))
	project := filepath.Join(root, "project")
	if err := m.Initialize(project); err != nil {
		t.Fatal(err)
	}
	original := m.ActiveID()
	path := filepath.Join(project, assistenteDir, workspaceFile)
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	m.checkStartupWritable = func(path string) error {
		if path == root {
			return nil
		}
		return os.ErrPermission
	}
	if err := m.Initialize(""); err != nil {
		t.Fatal(err)
	}
	if m.ActivePath() != root || !m.Active().StartupFallback {
		t.Fatalf("fallback: %q %+v", m.ActivePath(), m.Active())
	}
	after, err := os.ReadFile(path)
	if err != nil || string(before) != string(after) {
		t.Fatalf("original changed: %v", err)
	}
	index, err := m.loadIndex()
	if err != nil || index.LastOpened != original {
		t.Fatalf("last workspace lost: %+v %v", index, err)
	}
	if _, err := m.Switch(original); !errors.Is(err, os.ErrPermission) {
		t.Fatalf("switch accepted blocked workspace: %v", err)
	}
	if m.ActivePath() != root {
		t.Fatal("failed switch changed active workspace")
	}
	index, err = m.loadIndex()
	if err != nil || index.LastOpened != original {
		t.Fatalf("failed switch changed last workspace: %+v %v", index, err)
	}
	m.checkStartupWritable = func(string) error { return nil }
	if _, err := m.Switch(original); err != nil {
		t.Fatal(err)
	}
	if m.ActiveID() != original || m.Active().StartupFallback {
		t.Fatal("original workspace not restored")
	}
}

func TestStartupWriteCheckDoesNotMaskOtherErrors(t *testing.T) {
	root := t.TempDir()
	m := newTestManager(t, filepath.Join(root, ".assistente"))
	if err := m.Initialize(filepath.Join(root, "project")); err != nil {
		t.Fatal(err)
	}
	want := errors.New("disk failure")
	m.checkStartupWritable = func(string) error { return want }
	if err := m.Initialize(""); !errors.Is(err, want) {
		t.Fatalf("got %v", err)
	}
}

func TestStartupFallbackRejectsUnwritableDefault(t *testing.T) {
	root := t.TempDir()
	m := newTestManager(t, filepath.Join(root, ".assistente"))
	if err := m.Initialize(root); err != nil {
		t.Fatal(err)
	}
	if err := m.Initialize(filepath.Join(root, "project")); err != nil {
		t.Fatal(err)
	}
	m.checkStartupWritable = func(string) error { return os.ErrPermission }
	if err := m.Initialize(""); !errors.Is(err, os.ErrPermission) {
		t.Fatalf("got %v", err)
	}
}

func TestStartupFallbackRejectsNewUnwritableDefault(t *testing.T) {
	root := t.TempDir()
	m := newTestManager(t, filepath.Join(root, ".assistente"))
	if err := m.Initialize(filepath.Join(root, "project")); err != nil {
		t.Fatal(err)
	}
	m.checkStartupWritable = func(string) error { return os.ErrPermission }
	if err := m.Initialize(""); !errors.Is(err, os.ErrPermission) {
		t.Fatalf("got %v", err)
	}
	if _, err := os.Stat(filepath.Join(root, ".assistente", "workspace.yaml")); err != nil {
		t.Fatalf("created document lost: %v", err)
	}
}

func TestExplicitWorkspaceRefusesUnwritablePath(t *testing.T) {
	for _, existing := range []bool{false, true} {
		t.Run(map[bool]string{false: "novo", true: "existente"}[existing], func(t *testing.T) {
			root := t.TempDir()
			m := newTestManager(t, filepath.Join(root, ".assistente"))
			project := filepath.Join(root, "project")
			if existing {
				if err := m.Initialize(project); err != nil {
					t.Fatal(err)
				}
			}
			m.checkStartupWritable = func(string) error { return os.ErrPermission }
			if err := m.Initialize(project); !errors.Is(err, os.ErrPermission) {
				t.Fatalf("got %v", err)
			}
			if _, err := os.Stat(filepath.Join(project, assistenteDir, workspaceFile)); err != nil {
				t.Fatalf("document lost: %v", err)
			}
		})
	}
}

func TestReadOnlyFilesystemIsPermissionFailure(t *testing.T) {
	if !isWorkspacePermissionError(&os.PathError{Op: "create", Err: syscall.EROFS}) {
		t.Fatal("read-only volume not recognized")
	}
}

func TestFallbackListDoesNotMigrateBlockedWorkspace(t *testing.T) {
	root := t.TempDir()
	m := newTestManager(t, filepath.Join(root, ".assistente"))
	project := filepath.Join(root, "project")
	if err := m.Initialize(project); err != nil {
		t.Fatal(err)
	}
	legacy := m.Active()
	legacy.Tabs.Items[0].ContentID = "42"
	data, err := yaml.Marshal(legacy)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(project, assistenteDir, workspaceFile)
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	m.checkStartupWritable = func(path string) error {
		if path == root {
			return nil
		}
		return os.ErrPermission
	}
	if err := m.Initialize(""); err != nil {
		t.Fatal(err)
	}
	if _, err := m.List(); err != nil {
		t.Fatal(err)
	}
	after, err := os.ReadFile(path)
	if err != nil || string(after) != string(data) {
		t.Fatalf("blocked workspace was modified: %v", err)
	}
}

func TestCheckWorkspaceWritablePreservesDocument(t *testing.T) {
	root := t.TempDir()
	m := newTestManager(t, filepath.Join(root, ".assistente"))
	if err := m.Initialize(root); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(root, assistenteDir, workspaceFile)
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := checkWorkspaceWritable(root); err != nil {
		t.Fatal(err)
	}
	after, err := os.ReadFile(path)
	if err != nil || string(before) != string(after) {
		t.Fatalf("document changed: %v", err)
	}
}
