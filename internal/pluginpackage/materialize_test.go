package pluginpackage

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestMaterializeCapturedRevision(t *testing.T) {
	cache := t.TempDir()
	t.Setenv("LOCALAPPDATA", cache)
	t.Setenv("XDG_CACHE_HOME", cache)
	t.Setenv("HOME", cache)
	// Use data fixtures only: no program is invoked by this test.
	payload := []byte{0, 255, 1, 10}
	snap := LocalSnapshot{Files: map[string][]byte{"bin/entry": {7}, "assets/data": payload}}
	dir, err := snap.Materialize(context.Background(), "test-runtime", "bin/entry")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(dir)
	got, err := os.ReadFile(filepath.Join(dir, "assets", "data"))
	if err != nil || !bytes.Equal(got, payload) {
		t.Fatalf("asset: %v %v", got, err)
	}
	if runtime.GOOS != "windows" {
		for path, want := range map[string]os.FileMode{"bin/entry": 0700, "assets/data": 0600} {
			stat, err := os.Stat(filepath.Join(dir, path))
			if err != nil || stat.Mode().Perm() != want {
				t.Fatalf("mode %s: %v %v", path, stat, err)
			}
		}
	}
	for _, tc := range []struct {
		files map[string][]byte
		entry string
	}{{map[string][]byte{"../outside": {1}}, ""}, {snap.Files, "missing"}} {
		invalid := LocalSnapshot{Files: tc.files}
		result, err := invalid.Materialize(context.Background(), "test-runtime", tc.entry)
		if err == nil || result != "" {
			t.Fatalf("invalid revision published: %q %v", result, err)
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := snap.Materialize(ctx, "test-runtime", ""); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	list, err := os.ReadDir(filepath.Dir(dir))
	if err != nil || len(list) != 1 {
		t.Fatalf("incomplete revision retained: %v %v", list, err)
	}
}
