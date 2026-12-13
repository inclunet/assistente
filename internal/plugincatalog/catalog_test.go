package plugincatalog

import (
	"archive/zip"
	"assistente/internal/pluginpackage"
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCatalogAdaptersReadLocalIndices(t *testing.T) {
	dir := t.TempDir()
	for _, index := range indices {
		source := any("./plugins/sample")
		if index.format == Cursor {
			source = "plugins/sample"
		}
		if index.format == Codex {
			source = map[string]string{"source": "local", "path": "./plugins/sample"}
		}
		raw, err := json.Marshal(map[string]any{"name": "example", "owner": map[string]string{"name": "Publisher"}, "plugins": []any{map[string]any{"name": "sample", "source": source, "policy": map[string]string{"installation": "AVAILABLE", "authentication": "ON_INSTALL"}, "category": "Utility"}}})
		if err != nil {
			t.Fatal(err)
		}
		name := filepath.Join(dir, index.file)
		if err := os.MkdirAll(filepath.Dir(name), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(name, raw, 0600); err != nil {
			t.Fatal(err)
		}
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := root.Close(); err != nil {
			t.Error(err)
		}
	})
	got, err := ReadSelectedRoot(root, "", nil)
	if err != nil || len(got) != 4 {
		t.Fatal(got, err)
	}
	for n, index := range got {
		if index.Format != Codex && (index.Entries[0].Authentication != "" || index.Entries[0].Installation != "") {
			t.Fatal(index)
		}
		if index.Format != indices[n].format || len(index.Entries) != 1 || index.Entries[0].Path != "plugins/sample" || index.Entries[0].Diagnostic != "" {
			t.Fatal(index)
		}
	}
}
func TestCatalogRejectsEscapeAndRetainsUnavailableEntries(t *testing.T) {
	for _, source := range []string{"./../other", "./x/.GiT/p", "https://example.com", "C:/outside", "dir\\other"} {
		data, _ := json.Marshal(map[string]any{"name": "store", "owner": map[string]string{"name": "a"}, "plugins": []any{map[string]string{"name": "p", "source": source}}})
		if _, err := Decode(Claude, data); err == nil {
			t.Fatal(source)
		}
	}
	index, err := Decode(Codex, []byte(`{"name":"store","plugins":[{"name":"restricted","category":"Utility","source":{"source":"local","path":"./a"},"policy":{"installation":"NOT_AVAILABLE","authentication":"ON_INSTALL"}},{"name":"external","category":"Utility","source":{"source":"npm","package":"pkg"},"policy":{"installation":"AVAILABLE","authentication":"ON_INSTALL"}}]}`))
	if err != nil || index.Entries[0].Diagnostic != "policy" || index.Entries[1].Diagnostic != "source" {
		t.Fatal(index, err)
	}
}

func TestUnknownAuthenticationRequiresConfiguration(t *testing.T) {
	for _, auth := range []string{"", "UNKNOWN"} {
		raw, _ := json.Marshal(map[string]any{"name": "store", "plugins": []any{map[string]any{"name": "one", "source": "./one", "category": "Utility", "policy": map[string]string{"installation": "AVAILABLE", "authentication": auth}}}})
		index, err := Decode(Codex, raw)
		if err != nil || len(index.Entries) != 1 || index.Entries[0].Diagnostic != "policy" || index.Entries[0].Authentication != auth || index.Entries[0].Category != "Utility" {
			t.Fatal(index, err)
		}
	}
}

func TestCatalogDoesNotDropInlineHooks(t *testing.T) {
	idx, err := Decode(Claude, []byte(`{"name":"store","owner":{"name":"publisher"},"plugins":[{"name":"sample","source":"./sample","hooks":{"PostToolUse":[]}}]}`))
	if err != nil || idx.Entries[0].Diagnostic != "configuration" {
		t.Fatal(idx, err)
	}
}

func TestClaudeRelativeAndBareSources(t *testing.T) {
	index, err := Decode(Claude, []byte(`{"name":"market","owner":{"name":"alice"},"metadata":{"pluginRoot":"./plugins"},"plugins":[{"name":"root","source":"."},{"name":"nested","source":"./tools/nested","strict":true},{"name":"bare","source":"bare"}]}`))
	if err != nil {
		t.Fatal(err)
	}
	root, nested, bare := index.Entries[0], index.Entries[1], index.Entries[2]
	if root.Diagnostic != "source" || nested.Path != "tools/nested" || nested.Diagnostic != "" || bare.Path != "plugins/bare" {
		t.Fatal(index)
	}
}

func TestCodexProductRestrictionAndDeferredAuthentication(t *testing.T) {
	index, err := Decode(Codex, []byte(`{"name":"catalog","plugins":[{"name":"allowed","source":"./allowed","category":"Utility","policy":{"installation":"AVAILABLE","authentication":"ON_USE"}},{"name":"limited","source":"./limited","category":"Utility","policy":{"installation":"AVAILABLE","authentication":"ON_USE","products":["CODEX"]}}]}`))
	if err != nil || len(index.Entries) != 2 {
		t.Fatal(index, err)
	}
	if index.Entries[0].Diagnostic != "" || index.Entries[1].Diagnostic != "policy" || len(index.Entries[1].Products) != 1 {
		t.Fatal(index)
	}
}

func TestArchivePrefixExcludesGitMetadata(t *testing.T) {
	var data bytes.Buffer
	writer := zip.NewWriter(&data)
	if _, err := writer.Create(".Git/.claude-plugin/marketplace.json"); err != nil {
		t.Fatal(err)
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	archive, err := pluginpackage.OpenArchive(data.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	if prefix := ArchivePrefix(archive); prefix != "" {
		t.Fatal(prefix)
	}
}

func TestIndexDirectoryUsesKnownMarketplaceLocations(t *testing.T) {
	root := t.TempDir()
	for _, i := range indices {
		file := filepath.Join(root, filepath.FromSlash(i.file))
		if err := os.MkdirAll(filepath.Dir(file), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, nil, 0600); err != nil {
			t.Fatal(err)
		}
		got, err := IndexDirectory(file)
		upper := filepath.Join(root, strings.ToUpper(filepath.FromSlash(i.file)))
		if _, err := os.Stat(upper); err == nil {
			alias, e := IndexDirectory(upper)
			if e != nil || alias != root {
				t.Fatal(alias, e)
			}
		}
		if err != nil || got != root {
			t.Fatal(got, err)
		}
	}
	unknown := filepath.Join(root, "catalog.json")
	if err := os.WriteFile(unknown, nil, 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := IndexDirectory(unknown); err == nil {
		t.Fatal("accepted unknown index location")
	}
}

func TestCopilotCatalogUsesFirstPublishedLocation(t *testing.T) {
	paths := []string{"marketplace.json", ".plugin/marketplace.json", ".github/plugin/marketplace.json"}
	for pos, location := range paths {
		t.Run(location, func(t *testing.T) {
			got, err := ReadIndices(func(name string) ([]byte, error) {
				if name == location {
					return []byte(`{"name":"tools","owner":{"name":"team"},"plugins":[{"name":"helper","source":"plugins/helper"}]}`), nil
				}
				for _, later := range paths[pos+1:] {
					if name == later {
						t.Fatalf("consultou alias posterior %s", name)
					}
				}
				return nil, os.ErrNotExist
			})
			if err != nil || len(got) != 1 || got[0].Format != Copilot || got[0].Entries[0].Path != "plugins/helper" {
				t.Fatal(got, err)
			}
		})
	}
}

func TestCopilotSelectedIndexAndSiblings(t *testing.T) {
	root, err := os.OpenRoot(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := root.Close(); err != nil {
			t.Errorf("closing catalog root: %v", err)
		}
	})
	if err := root.Mkdir(".plugin", 0700); err != nil {
		t.Fatal(err)
	}
	const doc = `{"name":"primary","owner":{"name":"team"},"plugins":[{"name":"self","source":"."},{"name":"self2","source":"./"},{"name":"ok","strict":true,"source":"./sub"},{"name":"relaxed","strict":false,"source":"./sub"}]}`
	for name, data := range map[string]string{"marketplace.json": doc, ".plugin/marketplace.json": strings.Replace(doc, "primary", "secondary", 1)} {
		if err := root.WriteFile(name, []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := ReadSelectedRoot(root, ".plugin/marketplace.json", nil); err == nil || err.Error() != "PLUGIN_REPOSITORY_INDEX_SUPERSEDED" {
		t.Fatal(err)
	}
	got, err := ReadSelectedRoot(root, "marketplace.json", nil)
	if err != nil || len(got) != 1 || got[0].Name != "primary" || len(got[0].Entries) != 4 {
		t.Fatal(got, err)
	}
	for n, want := range []string{"source", "source", "", "configuration"} {
		if got[0].Entries[n].Diagnostic != want {
			t.Fatal(got)
		}
	}
}

func TestExternalGitRootSources(t *testing.T) {
	for _, tc := range []struct {
		source string
		path   string
	}{
		{`{"source":"github","repo":"Team/sample"}`, "https://github.com/Team/sample.git"},
		{`{"source":"url","url":"https://GitHub.com/Team/sample.git"}`, "https://github.com/Team/sample.git"},
		{`{"source":"url","url":"https://git.example.org/repo.git"}`, "https://git.example.org/repo.git"},
		{`{"source":"github","repo":"Team/sample","ref":"next"}`, "https://github.com/Team/sample.git"},
		{`{"source":"github","repo":"Team/.github"}`, "https://github.com/Team/.github.git"},
		{`{"source":"url","url":"https://example.org:65536/repo.git"}`, ""},
		{`{"source":"github","repo":"Team/../sample"}`, ""},
		{`{"source":"url","url":"https://user:password@git.example.org/sample"}`, ""},
	} {
		for _, format := range []Format{Claude, Copilot} {
			index, err := Decode(format, []byte(`{"name":"store","owner":{"name":"team"},"plugins":[{"name":"sample","source":`+tc.source+`}]}`))
			if err != nil {
				t.Fatal(err)
			}
			entry := index.Entries[0]
			if entry.Path != tc.path || (entry.Diagnostic == "") != (tc.path != "") {
				t.Errorf("%s %s: %+v", format, tc.source, entry)
			}
		}
	}
}

func TestExternalIdentityPreservesRequestAuthority(t *testing.T) {
	for _, raw := range []string{"https://github.com/Team/Sample.git", "https://github.com:443/team/sample", "https://GITHUB.COM/team/sample.git/"} {
		entry := Entry{SourceKind: "url", Path: raw}
		if got := entry.PackageIdentity(); got != "https://github.com/team/sample.git" || entry.Path != raw {
			t.Fatalf("%s: identity %s, transfer %s", raw, got, entry.Path)
		}
	}
	for _, tc := range []struct{ url, want string }{
		{"https://example.org/Team/Sample.git/", "https://example.org/Team/Sample.git"},
		{"https://example.org/Team/Sample%2F/", "https://example.org/Team/Sample%2F"},
	} {
		if got := (Entry{SourceKind: "url", Path: tc.url}).PackageIdentity(); got != tc.want {
			t.Errorf("identity %s = %s", tc.url, got)
		}
	}
	entry := Entry{SourceKind: "url", Path: "https://example.org:8443/Team/Sample"}
	if got := entry.PackageIdentity(); got != entry.Path {
		t.Fatal(got)
	}
}

func TestCatalogGitSubdirectoryFormats(t *testing.T) {
	for _, tc := range []struct {
		format Format
		spec   string
		valid  bool
	}{
		{Claude, `{"source":"git-subdir","url":"team/sample","path":"./plugins/a","ref":"next"}`, true},
		{Copilot, `{"source":"github","repo":"team/sample","path":"plugins/a","ref":"next"}`, true},
		{Claude, `{"source":"github","repo":"team/sample","path":"plugins/a"}`, false},
		{Copilot, `{"source":"git-subdir","url":"team/sample","path":"plugins/a"}`, false},
		{Claude, `{"source":"git-subdir","url":"team/sample","path":"../a"}`, false},
		{Claude, `{"source":"git-subdir","url":"team/sample","path":"` + strings.Repeat("a/", GitMaxDirectoryDepth) + `b"}`, false},
		{Claude, `{"source":"git-subdir","url":"team/sample","path":"` + strings.Repeat("a", GitMaxPathBytes+1) + `"}`, false},
		{Claude, `{"source":"github","repo":"team/sample","sha":"abc"}`, false},
	} {
		idx, err := Decode(tc.format, []byte(`{"name":"store","owner":{"name":"team"},"plugins":[{"name":"sample","source":`+tc.spec+`}]}`))
		if err != nil {
			t.Fatal(err)
		}
		e := idx.Entries[0]
		if (e.Diagnostic == "") != tc.valid || tc.valid && (e.GitRef != "next" || e.GitSubdir != "plugins/a" || e.PackageIdentity() != "https://github.com/team/sample.git#plugins%2Fa") {
			t.Error(tc, e)
		}
	}
}

func TestExternalGitSourcesPreservePinnedCommit(t *testing.T) {
	const pin = "1234567890abcdef1234567890abcdef12345678"
	for _, format := range []Format{Claude, Copilot} {
		idx, err := Decode(format, []byte(`{"name":"store","owner":{"name":"team"},"plugins":[{"name":"sample","source":{"source":"github","repo":"team/sample","ref":"release","sha":"`+pin+`"}}]}`))
		if err != nil {
			t.Fatal(err)
		}
		entry := idx.Entries[0]
		if entry.Diagnostic != "" || entry.GitRef != "release" || entry.GitSHA != pin {
			t.Errorf("%s: %+v", format, entry)
		}
	}
}
