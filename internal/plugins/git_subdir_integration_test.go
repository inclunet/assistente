package plugins

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"math/rand"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"assistente/internal/plugincatalog"
	"assistente/internal/pluginpackage"
	"github.com/go-git/go-git/v5/plumbing"
	"github.com/go-git/go-git/v5/plumbing/format/packfile"
	"github.com/go-git/go-git/v5/storage/memory"
)

// Exercita o upload-pack do Git instalado no runner. O transporte da aplicação continua em Go.
func TestGitSubdirTransferFromLargeRepository(t *testing.T) {
	if os.Getenv("GITHUB_ACTIONS") != "true" {
		t.Skip("Git externo é exercitado no CI")
	}
	dir := t.TempDir()
	run := func(args ...string) string {
		t.Helper()
		cmd := exec.CommandContext(t.Context(), "git", args...)
		cmd.Dir = dir
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v: %s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	run("init", "-b", "main")
	run("config", "uploadpack.allowFilter", "true")
	run("config", "uploadpack.allowAnySHA1InWant", "true")
	run("config", "user.name", "fixture")
	run("config", "user.email", "fixture@example.invalid")
	f, err := os.Create(filepath.Join(dir, "unrelated.bin"))
	if err != nil {
		t.Fatal(err)
	}
	_, err = io.CopyN(f, rand.New(rand.NewSource(1)), gitPackedLimit+1)
	closeErr := f.Close()
	if err != nil || closeErr != nil {
		t.Fatal(err, closeErr)
	}
	pluginDir := filepath.Join(dir, "packages", "sample")
	if err := os.MkdirAll(pluginDir, 0700); err != nil {
		t.Fatal(err)
	}
	write := func(version string) {
		t.Helper()
		body := fmt.Sprintf(`{"$schema":%q,"name":"sample","version":%q}`, pluginpackage.ManifestSchema, version)
		if err := os.WriteFile(filepath.Join(pluginDir, "plugin.json"), []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
		run("add", "packages")
		run("commit", "-m", version)
	}
	write("0")
	small := run("rev-parse", "HEAD")
	intermediate := run("rev-parse", "HEAD:packages")
	run("add", "unrelated.bin")
	write("1")
	pin := run("rev-parse", "HEAD")
	write("2")
	tip := run("rev-parse", "HEAD")
	run("tag", "-a", "release", "-m", "release", tip)
	tagObject := run("rev-parse", "refs/tags/release")
	for _, tc := range []struct {
		name, sha, version, deniedObject, config, ref string
	}{
		{name: "subpasta", sha: tip, version: "2"},
		{name: "pin anterior à ponta", sha: pin, version: "1", deniedObject: pin},
		{name: "pin anterior à tag anotada", sha: pin, version: "1", deniedObject: pin, ref: "release"},
		{name: "pin ausente", sha: strings.Repeat("a", 40), deniedObject: strings.Repeat("a", 40)},
		{name: "servidor recusa filtros de árvore", sha: small, version: "0", config: "uploadpackfilter.tree.allow=false"},
		{name: "servidor limita profundidade do filtro", sha: tip, version: "2", config: "uploadpackfilter.tree.maxDepth=0"},
		{name: "servidor recusa árvore intermediária", sha: small, version: "0", deniedObject: intermediate},
	} {
		t.Run(tc.name, func(t *testing.T) {
			seen := memory.NewStorage()
			var mu sync.Mutex
			var requestedTag atomic.Bool
			pkt := func(s string) string { return fmt.Sprintf("%04x%s", len(s)+4, s) }
			srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				args := []string{"upload-pack", "--stateless-rpc"}
				if r.Method == http.MethodGet {
					args = append(args, "--advertise-refs")
				}
				if tc.config != "" {
					args = append([]string{"-c", tc.config}, args...)
				}
				cmd := exec.CommandContext(r.Context(), "git", append(args, dir)...)
				request, err := io.ReadAll(r.Body)
				if err != nil {
					t.Error(err)
					return
				}
				cmd.Stdin = bytes.NewReader(request)
				if r.Method == http.MethodGet {
					w.Header().Set("Content-Type", "application/x-git-upload-pack-advertisement")
					_, _ = io.WriteString(w, pkt("# service=git-upload-pack\n")+"0000")
				} else {
					w.Header().Set("Content-Type", "application/x-git-upload-pack-result")
					if bytes.Contains(request, []byte("want "+tagObject)) {
						requestedTag.Store(true)
					}
					if tc.deniedObject != "" && bytes.Contains(request, []byte("want "+tc.deniedObject)) {
						_, _ = io.WriteString(w, pkt("ERR upload-pack: not our ref "+tc.deniedObject+"\n"))
						return
					}
				}
				out, err := cmd.Output()
				if err != nil {
					// upload-pack encerra com erro depois de escrever a recusa protocolar.
					if tc.config != "" && bytes.Contains(out, []byte("ERR ")) {
						_, _ = w.Write(out)
						return
					}
					t.Errorf("upload-pack: %v", err)
					return
				}
				if r.Method == http.MethodPost {
					start := bytes.Index(out, []byte("PACK"))
					if start < 0 || len(out) > 1<<20 {
						t.Errorf("resposta inesperada com %d bytes", len(out))
						return
					}
					mu.Lock()
					err = packfile.UpdateObjectStorage(seen, bytes.NewReader(out[start:]))
					mu.Unlock()
					if err != nil {
						t.Error(err)
						return
					}
				}
				_, _ = w.Write(out)
			}))
			defer srv.Close()
			client := RepositoryHTTPClient(nil, "", nil)
			client.GetBaseClient().Transport = srv.Client().Transport
			ref := tc.ref
			if ref == "" {
				ref = "main"
			}
			archive, rev, err := readGitRepository(context.Background(), client, srv.URL+"/repo.git", "", plugincatalog.Entry{GitSubdir: "packages/sample", GitSHA: tc.sha, GitRef: ref})
			if tc.version == "" {
				if gitFailure(err) != errGitSelection || archive != nil {
					t.Fatalf("pin ausente: %v", err)
				}
				mu.Lock()
				defer mu.Unlock()
				if err := seen.HasEncodedObject(plumbing.NewHash(tip)); err != nil {
					t.Fatalf("a ponta da referência não foi recebida após a recusa do SHA: %v", err)
				}
				return
			}
			if err != nil || rev != gitRevisionPrefix+tc.sha {
				t.Fatalf("revisão %s: %v", rev, err)
			}
			if tc.ref == "release" && !requestedTag.Load() {
				t.Fatal("não buscou o objeto anunciado da tag anotada")
			}
			snap, err := archive.Package(srv.URL, ".")
			if err != nil || snap.Manifest.Version != tc.version {
				t.Fatalf("pacote %v: %v", snap, err)
			}
			mu.Lock()
			defer mu.Unlock()
			for _, spec := range []string{tc.sha, tc.sha + "^{tree}", tc.sha + ":packages", tc.sha + ":packages/sample", tc.sha + ":packages/sample/plugin.json"} {
				h := plumbing.NewHash(run("rev-parse", spec))
				if err := seen.HasEncodedObject(h); err != nil {
					t.Errorf("objeto necessário ausente %s: %v", spec, err)
				}
			}
			if err := seen.HasEncodedObject(plumbing.NewHash(run("rev-parse", "HEAD:unrelated.bin"))); !errors.Is(err, plumbing.ErrObjectNotFound) {
				t.Fatalf("esperada ausência do arquivo externo de 32 MiB, obtido: %v", err)
			}
		})
	}
}
