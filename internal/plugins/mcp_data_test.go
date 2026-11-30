package plugins

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"assistente/internal/database"
	"assistente/internal/mcp"
	"assistente/internal/pluginpackage"
	"github.com/google/uuid"
	"gorm.io/gorm"
)

func TestMCPDataSurvivesSharedConsumers(t *testing.T) {
	for _, first := range []int{0, 1} {
		t.Run([]string{"fornecedor primeiro", "consumidor primeiro"}[first], func(t *testing.T) {
			config := t.TempDir()
			t.Setenv("HOME", config)
			t.Setenv("APPDATA", config)
			t.Setenv("XDG_CONFIG_HOME", config)
			db := managedJobTestDB(t)
			if err := db.AutoMigrate(&database.MCPServerLog{}); err != nil {
				t.Fatal(err)
			}
			ctx := database.WithUserID(t.Context(), "alice")
			allow := func(_ *gorm.DB, commit func() error) error { return commit() }
			store := NewInventory(db).WithMCPSync(func(context.Context) error { return nil })
			makeInstall := func() (database.PluginInstallation, string) {
				dir := t.TempDir()
				for file, data := range map[string]string{"plugin.json": `{"$schema":"` + pluginpackage.ManifestSchema + `","name":"local"}`, "mcp.json": `{"$schema":"` + mcpPackageSchema + `","mcpServers":{"index":{"type":"stdio","command":"node","args":["${PLUGIN_DATA}"],"cwd":"${PLUGIN_DATA}"}}}`} {
					if err := os.WriteFile(filepath.Join(dir, file), []byte(data), 0600); err != nil {
						t.Fatal(err)
					}
				}
				snap, err := pluginpackage.InspectLocal(dir)
				if err != nil {
					t.Fatal(err)
				}
				row, err := store.InstallLocal(ctx, dir, snap.Digest, "")
				if err != nil {
					t.Fatal(err)
				}
				return row, dir
			}
			a, _ := makeInstall()
			b, bdir := makeInstall()
			const key = "mcp/index"
			if err := store.RegisterMCP(ctx, a.ID, a.Digest, key, allow); err != nil {
				t.Fatal(err)
			}
			share := func(row database.PluginInstallation) {
				items, err := store.InstalledComponents(ctx, row.ID, row.Digest)
				if err != nil || len(items) != 1 || items[0].MCPRevision == "" {
					t.Fatal(items, err)
				}
				if err := store.ReuseMCP(ctx, row.ID, row.Digest, key, items[0].MCPRevision, allow); err != nil {
					t.Fatal(err)
				}
			}
			share(b)
			servers, err := mcp.NewDBRepository(db).ListServers(ctx)
			if err != nil || len(servers) != 1 {
				t.Fatal(servers, err)
			}
			dir, err := mcpDataDirectory(servers[0].ID, true)
			if err != nil {
				t.Fatal(err)
			}
			index := filepath.Join(dir, "index.db")
			if err := os.WriteFile(index, []byte("my data"), 0600); err != nil {
				t.Fatal(err)
			}
			rows := []database.PluginInstallation{a, b}
			remove := func(i *Inventory, row database.PluginInstallation) error {
				return i.ChangeInstallation(ctx, row.ID, row.Digest, "uninstall", allow)
			}
			if err := remove(store, rows[first]); err != nil {
				t.Fatal(err)
			}
			last := rows[1-first]
			if _, err := os.Stat(index); err != nil {
				t.Fatal(err)
			}
			canceled := store.WithMCPDataDecision(func(context.Context, []string) (string, error) { return "cancel", nil })
			if err := remove(canceled, last); !errors.Is(err, ErrMCPDataCanceled) {
				t.Fatal(err)
			}
			// A new consumer arrives while the final deletion is being reviewed.
			extra, _ := makeInstall()
			changed := store.WithMCPDataDecision(func(context.Context, []string) (string, error) { share(extra); return "delete", nil })
			if err := remove(changed, last); !errors.Is(err, ErrInstallationChanged) {
				t.Fatal(err)
			}
			if err := remove(store, extra); err != nil {
				t.Fatal(err)
			}
			choice := "delete"
			if first == 0 {
				choice = "keep"
			}
			decided := store.WithMCPDataDecision(func(_ context.Context, names []string) (string, error) {
				if len(names) != 1 || names[0] != key {
					t.Fatal(names)
				}
				return choice, nil
			})
			if err := remove(decided, last); err != nil {
				t.Fatal(err)
			}
			data, err := os.ReadFile(index)
			if choice == "delete" {
				if !errors.Is(err, os.ErrNotExist) {
					t.Fatal("dados ainda existem", err)
				}
				return
			}
			if err != nil || string(data) != "my data" {
				t.Fatal(err)
			}
			back, err := store.InstallLocal(ctx, bdir, b.Digest, "")
			if err != nil {
				t.Fatal(err)
			}
			if err := store.RegisterMCP(ctx, back.ID, back.Digest, key, allow); err != nil {
				t.Fatal(err)
			}
			var volume database.PluginMCPData
			if err := db.Where("installation_id=?", back.ID).Take(&volume).Error; err != nil || volume.VolumeID != servers[0].ID {
				t.Fatal(volume, err)
			}
		})
	}
}

func TestPurgeRequiresReloadAfterTheRemovalCommit(t *testing.T) {
	config := t.TempDir()
	for _, key := range []string{"APPDATA", "XDG_CONFIG_HOME", "HOME"} {
		t.Setenv(key, config)
	}
	db := managedJobTestDB(t)
	ctx := database.WithUserID(t.Context(), "owner")
	allow := func(_ *gorm.DB, fn func() error) error { return fn() }
	a := database.PluginMCPData{InstallationID: "prior", ComponentKey: "mcp/server", UserID: "owner", VolumeID: uuid.NewString(), State: "purge"}
	b := a
	b.InstallationID = "concurrent"
	b.VolumeID = uuid.NewString()
	for _, row := range []database.PluginMCPData{a, b} {
		if _, err := mcpDataDirectory(row.VolumeID, true); err != nil {
			t.Fatal(err)
		}
	}
	if err := db.Create(&a).Error; err != nil {
		t.Fatal(err)
	}
	before := NewInventory(db).WithMCPSync(func(context.Context) error { return errors.New("offline") })
	if err := before.RecoverMCPData(ctx, allow); !errors.Is(err, ErrMCPSyncPending) {
		t.Fatal(err)
	}
	after := NewInventory(db).WithMCPSync(func(context.Context) error { return db.Create(&b).Error })
	if err := after.RecoverMCPData(ctx, allow); err != nil {
		t.Fatal(err)
	}
	for _, row := range []database.PluginMCPData{a, b} {
		dir, err := mcpDataDirectory(row.VolumeID, false)
		if err != nil {
			t.Fatal(err)
		}
		_, err = os.Stat(dir)
		if row.VolumeID == a.VolumeID && !errors.Is(err, os.ErrNotExist) || row.VolumeID == b.VolumeID && err != nil {
			t.Fatal(row, err)
		}
	}
}

func TestClaudeMCPReceivesPluginData(t *testing.T) {
	snap := &pluginpackage.LocalSnapshot{Manifest: pluginpackage.Manifest{Format: pluginpackage.ClaudeCode}}
	def, reason := localMCP(snap, []byte(`{"type":"stdio","command":"node","args":["${CLAUDE_PLUGIN_DATA}/index"],"env":{"INDEX":"${CLAUDE_PLUGIN_DATA}"},"cwd":"${CLAUDE_PLUGIN_DATA}"}`))
	if reason != "" {
		t.Fatal(reason)
	}
	data := t.TempDir()
	p, err := def.process(t.TempDir(), data, pluginpackage.ClaudeCode)
	if err != nil || p.Env["CLAUDE_PLUGIN_DATA"] != data || p.Env["INDEX"] != data || p.Directory != data || filepath.Clean(p.Args[0]) != filepath.Join(data, "index") {
		t.Fatal(p, err)
	}
}
