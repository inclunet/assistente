package plugins

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"assistente/internal/authorization"
	"assistente/internal/database"
	"assistente/internal/mcp"
	"assistente/internal/pluginpackage"
	"assistente/internal/tools"
	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
	"gorm.io/gorm"
)

func TestLocalMCPHelper(t *testing.T) {
	if os.Getenv("ASSISTENTE_TEST_PLUGIN_MCP") != "fixture" {
		return
	}
	data, err := os.ReadFile("message.txt")
	if err != nil || string(data) != "from the installed revision" {
		os.Exit(2)
	}
	server := sdk.NewServer(&sdk.Implementation{Name: "fixture", Version: "1"}, nil)
	sdk.AddTool(server, &sdk.Tool{Name: "read_asset"}, func(context.Context, *sdk.CallToolRequest, struct{}) (*sdk.CallToolResult, any, error) {
		return &sdk.CallToolResult{Content: []sdk.Content{&sdk.TextContent{Text: string(data)}}}, nil, nil
	})
	if err := server.Run(context.Background(), &sdk.StdioTransport{}); err != nil {
		os.Exit(3)
	}
	if err := os.WriteFile(os.Getenv("ASSISTENTE_TEST_MCP_CLOSED"), []byte("closed"), 0600); err != nil {
		os.Exit(4)
	}
	os.Exit(0)
}

func TestLocalMCPFromInstalledRevision(t *testing.T) {
	for _, connect := range []bool{false, true} {
		name := "authorize"
		if connect {
			name = "native-stdio"
		}
		t.Run(name, func(t *testing.T) {
			db := managedJobTestDB(t)
			if err := db.AutoMigrate(&database.MCPServerLog{}); err != nil {
				t.Fatal(err)
			}
			ctx := database.WithUserID(t.Context(), "alice")
			dir := t.TempDir()
			cache := t.TempDir()
			t.Setenv("APPDATA", cache)
			t.Setenv("XDG_CONFIG_HOME", cache)
			t.Setenv("LOCALAPPDATA", cache)
			t.Setenv("XDG_CACHE_HOME", cache)
			t.Setenv("HOME", cache)
			self, err := os.Executable()
			if err != nil {
				t.Fatal(err)
			}
			t.Setenv("PATH", filepath.Dir(self)+string(os.PathListSeparator)+os.Getenv("PATH"))
			command, _ := json.Marshal(filepath.Base(self))
			files := map[string]string{"plugin.json": `{"$schema":"` + pluginpackage.ManifestSchema + `","name":"local"}`, "mcp.json": `{"$schema":"` + mcpPackageSchema + `","mcpServers":{"srv":{"type":"stdio","command":` + string(command) + `,"args":["-test.run=^TestLocalMCPHelper$"],"cwd":"./assets","env":{"ASSISTENTE_TEST_PLUGIN_MCP":"fixture"}}}}`, "assets/message.txt": "from the installed revision"}
			for path, data := range files {
				target := filepath.Join(dir, path)
				if err := os.MkdirAll(filepath.Dir(target), 0700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(target, []byte(data), 0600); err != nil {
					t.Fatal(err)
				}
			}
			registry := tools.NewRegistry()
			mgr := mcp.NewManager(registry, nil, nil)
			mgr.SetRepository(mcp.NewDBRepository(db))
			mgr.SetAuthContextProvider(func() context.Context { return ctx })
			t.Cleanup(mgr.CloseAll)
			store := NewInventory(db).WithMCPSync(mgr.ReloadPackagedConfigs)
			snap, err := pluginpackage.InspectLocal(dir)
			if err != nil {
				t.Fatal(err)
			}
			row, err := store.InstallLocal(ctx, dir, snap.Digest, "")
			if err != nil {
				t.Fatal(err)
			}
			allow := func(_ *gorm.DB, commit func() error) error { return commit() }
			const key = "mcp/srv"
			if err := store.RegisterMCP(ctx, row.ID, row.Digest, key, allow); err != nil {
				t.Fatal(err)
			}
			servers, err := mcp.NewDBRepository(db).ListServers(ctx)
			if err != nil || len(servers) != 1 {
				t.Fatal(servers, err)
			}
			cfg := servers[0]
			id := authorization.PluginMCP{InstallationID: row.ID, Digest: row.Digest, ServerID: cfg.ID, Component: key}
			grants := authorization.NewRepository(func() *gorm.DB { return db })
			if decision, err := grants.PackagedMCPDecision(ctx, id); err != nil || decision.Effect != "ask" {
				t.Fatal(decision, err)
			}
			if err := grants.RememberPackagedMCP(ctx, id, "allow", allow); err != nil {
				t.Fatal(err)
			}
			for _, other := range []authorization.PluginMCP{{InstallationID: row.ID, Digest: "new", ServerID: cfg.ID, Component: key}, {InstallationID: row.ID, Digest: row.Digest, ServerID: "another", Component: key}} {
				if _, err := grants.PackagedMCPDecision(ctx, other); !errors.Is(err, authorization.ErrNotFound) {
					t.Fatal(err)
				}
			}
			if _, err := grants.PackagedMCPDecision(database.WithUserID(ctx, "bob"), id); !errors.Is(err, authorization.ErrNotFound) {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(dir, "assets", "message.txt"), []byte("source changed"), 0600); err != nil {
				t.Fatal(err)
			}
			confirm := func(ctx context.Context, actual authorization.PluginMCP, plugin, cmd string, args []string) error {
				if actual != id || plugin != "local" || cmd != filepath.Base(self) {
					return ErrInstallationChanged
				}
				decision, err := grants.PackagedMCPDecision(ctx, actual)
				if err != nil {
					return err
				}
				if decision.Effect != "allow" {
					return ErrComponentUnavailable
				}
				return nil
			}
			var folder string
			if connect {
				closed := filepath.Join(cache, "closed")
				t.Setenv("ASSISTENTE_TEST_MCP_CLOSED", closed)
				mgr.SetPackagedLauncher(func(ctx context.Context, c mcp.ServerConfig, desktop bool) (mcp.LocalProcess, error) {
					p, err := store.PrepareLocalMCP(ctx, c, confirm)
					folder = p.Directory
					return p, err
				})
				if err := mgr.ConnectFromDesktop(ctx, cfg.Slug, false); err != nil {
					t.Fatal(err)
				}
				tools := mgr.GetTools(cfg.Slug)
				if len(tools) != 1 || tools[0].Name != "read_asset" {
					t.Fatalf("discovery: %+v", tools)
				}
				bridge, found := registry.Get(tools[0].FullName)
				if !found {
					t.Fatal("ferramenta MCP ausente do registro")
				}
				result, err := bridge.Execute(ctx, json.RawMessage(`{}`))
				if err != nil || result.IsError || result.Content != "from the installed revision" {
					t.Fatalf("leitura pelo MCP: %+v %v", result, err)
				}
				if err := mgr.Disconnect(cfg.Slug); err != nil {
					t.Fatal(err)
				}
				if data, err := os.ReadFile(closed); err != nil || string(data) != "closed" {
					t.Fatalf("servidor interrompido antes de concluir o encerramento: %q %v", data, err)
				}
			} else {
				proc, err := store.PrepareLocalMCP(ctx, cfg, confirm)
				if err != nil {
					t.Fatal(err)
				}
				folder = proc.Directory
				cfg.Enabled = false
				if err := mcp.NewDBRepository(db).SaveServer(ctx, &cfg); err != nil {
					t.Fatal(err)
				}
				if err := proc.Validate(ctx); err == nil {
					t.Fatal("servidor desabilitado aceitou nova execução")
				}
				cfg.Enabled = true
				if err := mcp.NewDBRepository(db).SaveServer(ctx, &cfg); err != nil {
					t.Fatal(err)
				}
				if err := grants.RememberPackagedMCP(ctx, id, "deny", allow); err != nil {
					t.Fatal(err)
				}
				if err := proc.Validate(ctx); err == nil {
					t.Fatal("revoked launch")
				}
				if err := proc.Cleanup(); err != nil {
					t.Fatal(err)
				}
			}
			if _, err := os.Stat(folder); !errors.Is(err, os.ErrNotExist) {
				t.Fatal("revision retained", err)
			}
			if err := store.RemoveMCP(ctx, row.ID, row.Digest, key, false, allow); err != nil {
				t.Fatal(err)
			}
			var count int64
			if err := db.Model(&database.AuthorizationRule{}).Where("domain=?", authorization.PluginMCPDomain).Count(&count).Error; err != nil || count != 0 {
				t.Fatal("orphan rule", count, err)
			}
		})
	}
}
