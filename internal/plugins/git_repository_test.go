package plugins

import (
	"archive/zip"
	"assistente/internal/commandsecurity"
	"assistente/internal/database"
	"assistente/internal/sqlite"
	httpclient "assistente/internal/tools/http"
	"bytes"
	"context"
	"errors"
	"fmt"
	"gorm.io/gorm"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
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

func TestGitStoreReadsAdvertisedCommitOverApplicationHTTP(t *testing.T) {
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
	if _, err := blob.Write([]byte(`{"$schema":"` + pluginpackage.ManifestSchema + `","name":"sample"}`)); err != nil {
		t.Fatal(err)
	}
	index := new(plumbing.MemoryObject)
	index.SetType(plumbing.BlobObject)
	if _, err := index.Write([]byte(`{"name":"store","owner":{"name":"team"},"plugins":[]}`)); err != nil {
		t.Fatal(err)
	}
	tree := object.Tree{Entries: []object.TreeEntry{{Name: "marketplace.json", Mode: filemode.Regular, Hash: store(index)}, {Name: "plugin.json", Mode: filemode.Regular, Hash: store(blob)}}}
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
	pkt := func(s string) string { return fmt.Sprintf("%04x%s", len(s)+4, s) }
	var packs atomic.Int32
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/team/store.git/info/refs":
			if r.Method != "GET" || r.URL.Query().Get("service") != "git-upload-pack" {
				t.Error(r.Method, r.URL)
			}
			w.Header().Set("Content-Type", "application/x-git-upload-pack-advertisement")
			_, _ = io.WriteString(w, pkt("# service=git-upload-pack\n")+"0000"+pkt(head.String()+" HEAD\x00shallow symref=HEAD:refs/heads/main\n")+pkt(head.String()+" refs/heads/main\n")+"0000")
		case "/team/store.git/git-upload-pack":
			packs.Add(1)
			data, err := io.ReadAll(r.Body)
			if err != nil || r.Method != "POST" || !strings.Contains(string(data), "want "+head.String()) || !strings.Contains(string(data), "deepen 1") {
				t.Error(r.Method, string(data), err)
			}
			w.Header().Set("Content-Type", "application/x-git-upload-pack-result")
			_, _ = io.WriteString(w, pkt("shallow "+head.String()+"\n")+"0000"+pkt("NAK\n"))
			_, _ = w.Write(pack.Bytes())
		default:
			t.Error(r.URL)
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	client := RepositoryHTTPClient(nil, "", nil)
	client.GetBaseClient().Transport = server.Client().Transport
	archive, revision, err := readGitRepository(context.Background(), client, server.URL+"/team/store.git", "")
	if err != nil {
		t.Fatal(err)
	}
	if revision != gitRevisionPrefix+head.String() {
		t.Fatal(revision)
	}
	unchanged, hash, err := readGitRepository(context.Background(), client, server.URL+"/team/store.git", revision)
	if err != nil || unchanged != nil || hash != revision || packs.Load() != 1 {
		t.Fatal(hash, err, packs.Load())
	}
	snap, err := archive.Package(server.URL, ".")
	if err != nil || snap.Manifest.Name != "sample" {
		t.Fatal(snap, err)
	}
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
	if err := checkGitPack(context.Background(), data.Bytes()); err == nil {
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
	_, _, err := i.download(database.WithUserID(context.Background(), "owner"), server.URL, "", true, &repositoryValidators{})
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
