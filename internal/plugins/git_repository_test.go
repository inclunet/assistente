package plugins

import (
	"archive/zip"
	"assistente/internal/commandsecurity"
	"assistente/internal/database"
	"assistente/internal/sqlite"
	httpclient "assistente/internal/tools/http"
	"bytes"
	"compress/zlib"
	"context"
	"crypto/sha1"
	"encoding/binary"
	"errors"
	"fmt"
	"gorm.io/gorm"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"assistente/internal/plugincatalog"
	"assistente/internal/pluginpackage"
	"github.com/go-git/go-git/v5/plumbing"
	"github.com/go-git/go-git/v5/plumbing/filemode"
	"github.com/go-git/go-git/v5/plumbing/format/packfile"
	"github.com/go-git/go-git/v5/plumbing/object"
	"github.com/go-git/go-git/v5/storage/memory"
)

func gitStoreFixture(t *testing.T, version string) (plumbing.Hash, []byte) {
	t.Helper()
	storage := memory.NewStorage()
	var hashes []plumbing.Hash
	store := func(o *plumbing.MemoryObject) plumbing.Hash {
		t.Helper()
		h, err := storage.SetEncodedObject(o)
		if err != nil {
			t.Fatal(err)
		}
		hashes = append(hashes, h)
		return h
	}
	blob := new(plumbing.MemoryObject)
	blob.SetType(plumbing.BlobObject)
	if _, err := blob.Write([]byte(`{"$schema":"` + pluginpackage.ManifestSchema + `","name":"sample","version":"` + version + `"}`)); err != nil {
		t.Fatal(err)
	}
	index := new(plumbing.MemoryObject)
	index.SetType(plumbing.BlobObject)
	if _, err := index.Write([]byte(`{"name":"store","owner":{"name":"team"},"plugins":[]}`)); err != nil {
		t.Fatal(err)
	}
	manifest := store(blob)
	child := object.Tree{Entries: []object.TreeEntry{{Name: "plugin.json", Mode: filemode.Regular, Hash: manifest}}}
	childObj := new(plumbing.MemoryObject)
	if err := child.Encode(childObj); err != nil {
		t.Fatal(err)
	}
	childHash := store(childObj)
	asset := new(plumbing.MemoryObject)
	asset.SetType(plumbing.BlobObject)
	if _, err := asset.Write([]byte("alternate")); err != nil {
		t.Fatal(err)
	}
	alternateTree := object.Tree{Entries: []object.TreeEntry{{Name: "origin.txt", Mode: filemode.Regular, Hash: store(asset)}, {Name: "plugin.json", Mode: filemode.Regular, Hash: manifest}}}
	alternateObj := new(plumbing.MemoryObject)
	if err := alternateTree.Encode(alternateObj); err != nil {
		t.Fatal(err)
	}
	tree := object.Tree{Entries: []object.TreeEntry{{Name: "alternate", Mode: filemode.Dir, Hash: store(alternateObj)}, {Name: "kit", Mode: filemode.Dir, Hash: childHash}, {Name: "marketplace.json", Mode: filemode.Regular, Hash: store(index)}, {Name: "plugin.json", Mode: filemode.Regular, Hash: manifest}}}
	treeObj := new(plumbing.MemoryObject)
	if err := tree.Encode(treeObj); err != nil {
		t.Fatal(err)
	}
	author := object.Signature{Name: "test", Email: "test@example.com", When: time.Unix(1, 0)}
	commit := object.Commit{TreeHash: store(treeObj), Author: author, Committer: author, Message: "fixture"}
	commitObj := new(plumbing.MemoryObject)
	if err := commit.Encode(commitObj); err != nil {
		t.Fatal(err)
	}
	head := store(commitObj)
	var pack bytes.Buffer
	if _, err := packfile.NewEncoder(&pack, storage, false).Encode(hashes, 0); err != nil {
		t.Fatal(err)
	}
	return head, pack.Bytes()
}

func TestGitStoreReadsAdvertisedCommitOverApplicationHTTP(t *testing.T) {
	head, first := gitStoreFixture(t, "1")
	next, second := gitStoreFixture(t, "2")
	var changed atomic.Bool
	pkt := func(s string) string { return fmt.Sprintf("%04x%s", len(s)+4, s) }
	missingSHA := strings.Repeat("a", 40)
	var packs atomic.Int32
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		current, pack := head, first
		if changed.Load() {
			current, pack = next, second
		}
		switch r.URL.Path {
		case "/team/moved.git/info/refs":
			http.Redirect(w, r, "/team/release%23v2.git/info/refs?service=git-upload-pack", http.StatusFound)
		case "/team/store.git/info/refs", "/team/release#v2.git/info/refs":
			if r.Method != "GET" || r.URL.Query().Get("service") != "git-upload-pack" {
				t.Error(r.Method, r.URL)
			}
			w.Header().Set("Content-Type", "application/x-git-upload-pack-advertisement")
			_, _ = io.WriteString(w, pkt("# service=git-upload-pack\n")+"0000"+pkt(current.String()+" HEAD\x00shallow symref=HEAD:refs/heads/main\n")+pkt(current.String()+" refs/heads/main\n")+pkt(next.String()+" refs/heads/next\n")+pkt(next.String()+" refs/heads/refs/releases/v1\n")+pkt(next.String()+" refs/tags/release\n")+pkt(head.String()+" refs/tags/annotated\n")+pkt(next.String()+" refs/tags/annotated^{}\n")+"0000")
		case "/team/store.git/git-upload-pack", "/team/release#v2.git/git-upload-pack":
			packs.Add(1)
			data, err := io.ReadAll(r.Body)
			if strings.Contains(string(data), "want "+missingSHA) {
				w.Header().Set("Content-Type", "application/x-git-upload-pack-result")
				_, _ = io.WriteString(w, pkt("ERR upload-pack: not our ref "+missingSHA+"\n"))
				return
			}
			if strings.Contains(string(data), "want "+next.String()) {
				current, pack = next, second
			} else if strings.Contains(string(data), "want "+head.String()) {
				current, pack = head, first
			}
			if err != nil || r.Method != "POST" || !strings.Contains(string(data), "want "+current.String()) || !strings.Contains(string(data), "deepen 1") {
				t.Error(r.Method, string(data), err)
			}
			w.Header().Set("Content-Type", "application/x-git-upload-pack-result")
			_, _ = io.WriteString(w, pkt("shallow "+current.String()+"\n")+"0000"+pkt("NAK\n"))
			_, _ = w.Write(pack)
		default:
			t.Error(r.URL)
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	client := RepositoryHTTPClient(nil, "", nil)
	client.GetBaseClient().Transport = server.Client().Transport
	archive, revision, err := readGitRepository(context.Background(), client, server.URL+"/team/store.git", "", plugincatalog.Entry{})
	if err != nil {
		t.Fatal(err)
	}
	if revision != gitRevisionPrefix+head.String() {
		t.Fatal(revision)
	}
	unchanged, hash, err := readGitRepository(context.Background(), client, server.URL+"/team/store.git", revision, plugincatalog.Entry{})
	if err != nil || unchanged != nil || hash != revision || packs.Load() != 1 {
		t.Fatal(hash, err, packs.Load())
	}
	snap, err := archive.Package(server.URL, ".")
	if err != nil || snap.Manifest.Name != "sample" {
		t.Fatal(snap, err)
	}
	t.Run("branch tag and pinned commit use the selected subtree", func(t *testing.T) {
		for _, source := range []plugincatalog.Entry{{GitRef: "next"}, {GitRef: "refs/heads/next"}, {GitRef: "refs/releases/v1"}, {GitRef: "release"}, {GitRef: "refs/tags/release"}, {GitRef: "refs/tags/annotated"}, {GitRef: "deleted", GitSHA: next.String()}} {
			source.GitSubdir = "kit"
			archive, rev, err := readGitRepository(t.Context(), client, server.URL+"/team/store.git", "", source)
			if err != nil || rev != gitRevisionPrefix+next.String() {
				t.Fatal(rev, err)
			}
			snap, err := archive.Package(server.URL, ".")
			if err != nil || snap.Manifest.Version != "2" {
				t.Fatal(snap, err)
			}
			if _, err := archive.Read("marketplace.json", 1024); err == nil {
				t.Error("included file outside selected directory")
			}
		}
		for _, source := range []plugincatalog.Entry{{GitRef: "missing"}, {GitSubdir: "missing"}, {GitSHA: missingSHA}} {
			if _, _, err := readGitRepository(t.Context(), client, server.URL+"/team/store.git", "", source); !errors.Is(gitFailure(err), errGitSelection) {
				t.Error(source, err)
			}
		}
	})
	t.Run("pinned transport failure remains distinct from an unavailable revision", func(t *testing.T) {
		failed := RepositoryHTTPClient(nil, "", nil)
		failed.GetBaseClient().Transport = storeRoundTripFunc(func(req *http.Request) (*http.Response, error) {
			if req.Method == http.MethodPost {
				return nil, errors.New("connection interrupted")
			}
			return server.Client().Transport.RoundTrip(req)
		})
		_, _, err := readGitRepository(t.Context(), failed, server.URL+"/team/store.git", "", plugincatalog.Entry{GitSHA: next.String()})
		if err == nil || !errors.Is(gitFailure(err), errGitFormat) {
			t.Fatal(err)
		}
	})
	t.Run("fallback shares the transfer budget and keeps transport errors distinct", func(t *testing.T) {
		for _, tc := range []struct {
			name   string
			length int64
			want   string
		}{
			{"oversized after refusal", gitPackedLimit, "PLUGIN_REPOSITORY_TOO_LARGE"},
			{"connection interrupted", 0, errGitFormat.Error()},
		} {
			t.Run(tc.name, func(t *testing.T) {
				var calls int
				client := RepositoryHTTPClient(nil, "", nil)
				client.GetBaseClient().Transport = storeRoundTripFunc(func(req *http.Request) (*http.Response, error) {
					if req.Method != http.MethodPost {
						return server.Client().Transport.RoundTrip(req)
					}
					calls++
					if calls == 1 {
						return server.Client().Transport.RoundTrip(req)
					}
					if tc.length == 0 {
						return nil, errors.New("connection interrupted")
					}
					return &http.Response{StatusCode: http.StatusOK, Header: make(http.Header), Body: io.NopCloser(strings.NewReader("")), ContentLength: tc.length, Request: req}, nil
				})
				archive, _, err := readGitRepository(t.Context(), client, server.URL+"/team/store.git", "", plugincatalog.Entry{GitSHA: missingSHA, GitRef: "main"})
				if err == nil || gitFailure(err).Error() != tc.want || calls != 2 || archive != nil {
					t.Fatalf("calls=%d, err=%v", calls, err)
				}
			})
		}
	})
	t.Run("escaped repository path", func(t *testing.T) {
		archive, rev, err := readGitRepository(t.Context(), client, server.URL+"/team/release%23v2.git/", "", plugincatalog.Entry{})
		if err != nil || archive == nil || rev != revision {
			t.Fatal(rev, err)
		}
	})
	t.Run("redirect discovery preserves escaped path and explicit port", func(t *testing.T) {
		target, err := url.Parse(server.URL)
		if err != nil {
			t.Fatal(err)
		}
		var requests []string
		redirected := RepositoryHTTPClient(nil, "", nil)
		redirected.GetBaseClient().Transport = storeRoundTripFunc(func(req *http.Request) (*http.Response, error) {
			requests = append(requests, req.Method+" "+req.URL.Host+req.URL.EscapedPath())
			clone := req.Clone(req.Context())
			clone.URL.Host = target.Host
			clone.Host = target.Host
			res, err := server.Client().Transport.RoundTrip(clone)
			if res != nil {
				res.Request = req
			}
			return res, err
		})
		_, _, err = readGitRepository(t.Context(), redirected, "https://store.example:443/team/moved.git", "", plugincatalog.Entry{})
		want := []string{"GET store.example:443/team/moved.git/info/refs", "GET store.example:443/team/release%23v2.git/info/refs", "POST store.example:443/team/release%23v2.git/git-upload-pack"}
		if err != nil || !slices.Equal(requests, want) {
			t.Fatal(requests, err)
		}
	})
	t.Run("external package reads anonymously", func(t *testing.T) {
		inventory := NewInventory(nil).WithRemoteClient(func(ref string) *httpclient.Client {
			if ref != "" {
				t.Fatalf("forwarded store credential %q", ref)
			}
			return client
		}, nil)
		origin := server.URL + "/team/store.git"
		dir := t.TempDir()
		root, err := os.OpenRoot(dir)
		if err != nil {
			t.Fatal(err)
		}
		identity, err := pluginpackage.RootIdentity(root)
		_ = root.Close()
		if err != nil {
			t.Fatal(err)
		}
		ctx := database.WithUserID(context.Background(), "owner")
		row := database.PluginRepository{Origin: dir, RootID: identity, CredentialRef: "store.example.org"}
		entry := plugincatalog.Entry{Path: origin, SourceKind: "url"}
		packageSnapshot, err := inventory.repositoryPackage(ctx, row, entry)
		if err != nil || packageSnapshot.Manifest.Name != "sample" || packageSnapshot.Origin != origin {
			t.Fatalf("snapshot %v error %v", packageSnapshot, err)
		}
		for _, status := range []int{http.StatusUnauthorized, http.StatusForbidden} {
			private := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(status) }))
			t.Cleanup(private.Close)
			privateInventory := inventory.WithRemoteClient(func(ref string) *httpclient.Client {
				if ref != "" {
					t.Fatalf("forwarded store credential %q", ref)
				}
				c := RepositoryHTTPClient(nil, "", nil)
				c.GetBaseClient().Transport = private.Client().Transport
				return c
			}, nil)
			entry.Path = private.URL + "/private.git"
			if _, err := privateInventory.repositoryPackage(ctx, row, entry); err == nil || err.Error() != "PLUGIN_EXTERNAL_PRIVATE" {
				t.Fatalf("status %d: %v", status, err)
			}
		}
	})
	t.Run("install reviewed external revision", func(t *testing.T) {
		ctx := database.WithUserID(t.Context(), "owner")
		db := managedJobTestDB(t)
		if err := db.AutoMigrate(&database.PluginRepository{}); err != nil {
			t.Fatal(err)
		}
		target, err := url.Parse(server.URL)
		if err != nil {
			t.Fatal(err)
		}
		var requests []string
		inventory := NewInventory(db).WithRemoteClient(func(ref string) *httpclient.Client {
			if ref != "" {
				t.Fatalf("unexpected credential %q", ref)
			}
			c := RepositoryHTTPClient(nil, "", nil)
			c.GetBaseClient().Transport = storeRoundTripFunc(func(req *http.Request) (*http.Response, error) {
				requests = append(requests, req.URL.Host)
				clone := req.Clone(req.Context())
				clone.URL.Host = target.Host
				clone.Host = target.Host
				res, err := server.Client().Transport.RoundTrip(clone)
				if res != nil {
					res.Request = req
				}
				return res, err
			})
			return c
		}, nil)
		dir := t.TempDir()
		for location, src := range map[string]string{".claude-plugin/marketplace.json": `{"source":"github","repo":"team/store"}`, "marketplace.json": `{"source":"url","url":"https://github.com:443/team/store.git"}`} {
			file := filepath.Join(dir, filepath.FromSlash(location))
			if err := os.MkdirAll(filepath.Dir(file), 0700); err != nil {
				t.Fatal(err)
			}
			doc := `{"name":"store","owner":{"name":"team"},"plugins":[{"name":"sample","source":` + src + `}]}`
			if err := os.WriteFile(file, []byte(doc), 0600); err != nil {
				t.Fatal(err)
			}
		}
		admit := commandsecurity.Admission(func(_ *gorm.DB, f func() error) error { return f() })
		if err := inventory.SaveRepository(ctx, dir, "", "", admit); err != nil {
			t.Fatal(err)
		}
		rows, err := inventory.Repositories(ctx)
		if err != nil || len(rows) != 1 || len(rows[0].Indices) != 2 {
			t.Fatal(rows, err)
		}
		row := rows[0]
		for _, index := range row.Indices {
			if len(index.Entries) != 1 || index.Entries[0].Path != "https://github.com/team/store.git" {
				t.Fatal(index)
			}
		}
		inspect := func() (*pluginpackage.LocalSnapshot, error) {
			return inventory.InspectRepositoryEntry(ctx, row.ID, row.Revision, plugincatalog.Copilot, "sample")
		}
		preview, err := inspect()
		if err != nil {
			t.Fatal(err)
		}
		changed.Store(true)
		t.Cleanup(func() { changed.Store(false) })
		if _, err := inventory.InstallSource(ctx, preview.Origin, preview.Digest, "", nil, admit, inspect); !errors.Is(err, ErrPackageChanged) {
			t.Fatalf("changed source: %v", err)
		}
		var count int64
		if err := db.Model(&database.PluginInstallation{}).Count(&count).Error; err != nil || count != 0 {
			t.Fatal(count, err)
		}
		changed.Store(false)
		installed, err := inventory.InstallSource(ctx, preview.Origin, preview.Digest, "", nil, admit, inspect)
		if err != nil || installed.Digest != preview.Digest || installed.Origin != "https://github.com/team/store.git" {
			t.Fatal(installed, err)
		}
		if len(requests) < 6 {
			t.Fatal(requests)
		}
		for _, host := range requests {
			if host != "github.com:443" {
				t.Fatalf("request lost selected authority: %v", requests)
			}
		}
		t.Run("persisted subdirectories keep their origin and pinned snapshot across a HEAD change", func(t *testing.T) {
			pinnedStore := t.TempDir()
			for file, entry := range map[string]string{
				".claude-plugin/marketplace.json": `{"source":"git-subdir","url":"team/store","path":"kit","ref":"main","sha":"` + head.String() + `"}`,
				"marketplace.json":                `{"source":"url","url":"https://github.com/team/store.git","path":"alternate","sha":"` + head.String() + `"}`,
			} {
				filepathName := filepath.Join(pinnedStore, filepath.FromSlash(file))
				if err := os.MkdirAll(filepath.Dir(filepathName), 0700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepathName, []byte(`{"name":"store","owner":{"name":"team"},"plugins":[{"name":"sample","source":`+entry+`}]}`), 0600); err != nil {
					t.Fatal(err)
				}
			}
			if err := inventory.SaveRepository(ctx, pinnedStore, "", "", admit); err != nil {
				t.Fatal(err)
			}
			all, err := inventory.Repositories(ctx)
			if err != nil {
				t.Fatal(err)
			}
			var storeID, storeRevision string
			for _, r := range all {
				if r.Origin == pinnedStore {
					storeID, storeRevision = r.ID, r.Revision
				}
			}
			if storeID == "" {
				t.Fatal("missing persisted store")
			}
			wantInstalled := map[string]string{}
			for format, subdir := range map[plugincatalog.Format]string{plugincatalog.Claude: "kit", plugincatalog.Copilot: "alternate"} {
				changed.Store(false)
				read := func() (*pluginpackage.LocalSnapshot, error) {
					return inventory.InspectRepositoryEntry(ctx, storeID, storeRevision, format, "sample")
				}
				before, err := read()
				if err != nil {
					t.Fatal(err)
				}
				asset, present := before.Files["origin.txt"]
				if present != (subdir == "alternate") || (present && string(asset) != "alternate") {
					t.Fatalf("unexpected asset for %s: %q", subdir, asset)
				}
				changed.Store(true)
				wantOrigin := "https://github.com/team/store.git#" + subdir
				inst, err := inventory.InstallSource(ctx, before.Origin, before.Digest, "", nil, admit, read)
				if err != nil || inst.Origin != wantOrigin || before.Manifest.Version != "1" || inst.Digest != before.Digest {
					t.Fatal(inst, err)
				}
				wantInstalled[wantOrigin] = before.Digest
			}
			for origin, digest := range wantInstalled {
				var saved database.PluginInstallation
				if err := db.Where("origin = ? AND name = ?", origin, "sample").Take(&saved).Error; err != nil || saved.Digest != digest {
					t.Fatal(saved, err)
				}
			}
		})
	})
	t.Run("refresh after catalog upgrade", func(t *testing.T) {
		db, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "git.db")), &gorm.Config{})
		if err != nil {
			t.Fatal(err)
		}
		conn, err := db.DB()
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			if err := conn.Close(); err != nil {
				t.Error(err)
			}
		})
		if err := db.AutoMigrate(&database.PluginRepository{}); err != nil {
			t.Fatal(err)
		}
		inventory := NewInventory(db).WithRemoteClient(func(string) *httpclient.Client { return client }, nil)
		ctx := database.WithUserID(context.Background(), "owner")
		admit := commandsecurity.Admission(func(_ *gorm.DB, fn func() error) error { return fn() })
		if err := inventory.SaveGitRepository(ctx, server.URL+"/team/store.git", false, admit); err != nil {
			t.Fatal(err)
		}
		rows, err := inventory.Repositories(ctx)
		if err != nil || len(rows) != 1 {
			t.Fatal(rows, err)
		}
		before := packs.Load()
		exerciseLegacyCatalogRefresh(t, inventory, ctx, rows[0], admit)
		if err := inventory.SaveRepository(ctx, "", rows[0].ID, rows[0].Revision, admit); err != nil {
			t.Fatal(err)
		}
		if packs.Load() != before+1 {
			t.Fatalf("expected one new pack, got %d", packs.Load()-before)
		}
	})
}

func TestGitStoreRejectsOtherContainersBeforeDecoding(t *testing.T) {
	var data bytes.Buffer
	writer := zip.NewWriter(&data)
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	if err := new(gitObjectBudget).checkPack(context.Background(), data.Bytes()); err == nil {
		t.Fatal("accepted non-pack")
	}
}

func TestGitStoreBoundsZIPDirectory(t *testing.T) {
	var output bytes.Buffer
	writer := zip.NewWriter(&gitArchiveWriter{out: &output, remaining: 64})
	if _, err := writer.CreateHeader(&zip.FileHeader{Name: "directory/with/a/long/name/repeated-in-the-central-directory"}); err != nil {
		t.Fatal(err)
	}
	if err := writer.Close(); !errors.Is(err, pluginpackage.ErrTooLarge) {
		t.Fatal(err)
	}
	if output.Len() > 64 {
		t.Fatal(output.Len())
	}
}
func TestGitStoreClassifiesHTTPAuthenticationFailure(t *testing.T) {
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusUnauthorized) }))
	defer server.Close()
	i := NewInventory(nil).WithRemoteClient(func(string) *httpclient.Client {
		client := RepositoryHTTPClient(nil, "", nil)
		client.GetBaseClient().Transport = server.Client().Transport
		return client
	}, nil)
	_, _, err := i.download(database.WithUserID(context.Background(), "owner"), server.URL, "", true, &repositoryValidators{}, plugincatalog.Entry{})
	if err == nil || err.Error() != "PLUGIN_REPOSITORY_CREDENTIAL" {
		t.Fatal(err)
	}
}

func TestRemoteCatalogPrefixUsesActualGitRoot(t *testing.T) {
	var data bytes.Buffer
	writer := zip.NewWriter(&data)
	if _, err := writer.Create("release/.cursor-plugin/marketplace.json"); err != nil {
		t.Fatal(err)
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	archive, err := pluginpackage.OpenArchive(data.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	if prefix := remoteCatalogPrefix(archive, "git:revision"); prefix != "" {
		t.Fatal(prefix)
	}
	if prefix := remoteCatalogPrefix(archive, "digest"); prefix != "release/" {
		t.Fatal(prefix)
	}
}

func TestGitPortReachesNetworkConsent(t *testing.T) {
	for _, tc := range []struct {
		suffix, port string
		explicit     bool
	}{
		{"", "443", false}, {":443", "443", true}, {":8443", "8443", true},
	} {
		decision := new(repositoryNetworkDecision)
		client := RepositoryHTTPClient(nil, "", decision)
		_, _, err := readGitRepository(t.Context(), client, "https://127.0.0.1"+tc.suffix+"/repo.git", "", plugincatalog.Entry{})
		if err == nil || decision.calls != 1 || decision.dest.Port != tc.port || decision.dest.PortExplicit != tc.explicit {
			t.Fatalf("suffix %q: decision %+v, error %v", tc.suffix, decision, err)
		}
	}
}

func TestGitObjectBudgetAcrossPacks(t *testing.T) {
	// Dois packs pequenos e válidos. Simula-se o saldo de respostas anteriores
	// para exercer o limite de produção sem alocar 128 MiB por caso.
	pack := func(withDelta bool) []byte {
		t.Helper()
		var data bytes.Buffer
		data.WriteString("PACK")
		count := uint32(1)
		if withDelta {
			count++
		}
		for _, n := range []uint32{2, count} {
			if err := binary.Write(&data, binary.BigEndian, n); err != nil {
				t.Fatal(err)
			}
		}
		objectData := func(kind plumbing.ObjectType, base []byte, raw []byte) {
			t.Helper()
			data.WriteByte(byte(kind)<<4 | byte(len(raw)))
			data.Write(base)
			z := zlib.NewWriter(&data)
			if _, err := z.Write(raw); err != nil {
				t.Fatal(err)
			}
			if err := z.Close(); err != nil {
				t.Fatal(err)
			}
		}
		base := []byte("hello")
		objectData(plumbing.BlobObject, nil, base)
		if withDelta {
			id := plumbing.ComputeHash(plumbing.BlobObject, base)
			// Copia os cinco bytes da base e acrescenta '!'.
			objectData(plumbing.REFDeltaObject, id[:], []byte{5, 6, 0x90, 5, 1, '!'})
		}
		sum := sha1.Sum(data.Bytes())
		data.Write(sum[:])
		return data.Bytes()
	}
	first, second := pack(false), pack(true)
	storage := memory.NewStorage()
	if err := packfile.UpdateObjectStorage(storage, bytes.NewReader(second)); err != nil {
		t.Fatal(err)
	}
	if err := storage.HasEncodedObject(plumbing.ComputeHash(plumbing.BlobObject, []byte("hello!"))); err != nil {
		t.Fatal(err)
	}
	// 3 objetos; 5 + (5 + 6 instruções + 6 reconstruídos) = 22 bytes.
	for _, tc := range []struct {
		name             string
		remainingObjects uint32
		remainingBytes   int64
		excess           bool
	}{
		{"limite exato", 3, 22, false}, {"um objeto a mais", 2, 22, true}, {"um byte reconstruído a mais", 3, 21, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			budget := gitObjectBudget{entries: gitEntryLimit - tc.remainingObjects, expanded: gitTreeLimit - tc.remainingBytes}
			if err := budget.checkPack(t.Context(), first); err != nil {
				t.Fatal(err)
			}
			err := budget.checkPack(t.Context(), second)
			if (tc.excess && !errors.Is(err, pluginpackage.ErrTooLarge)) || (!tc.excess && err != nil) {
				t.Fatalf("excesso esperado=%v: %v", tc.excess, err)
			}
		})
	}
}
