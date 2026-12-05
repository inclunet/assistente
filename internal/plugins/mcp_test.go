package plugins

import (
	"assistente/internal/profiles"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"assistente/internal/commandsecurity"
	"assistente/internal/database"
	"assistente/internal/mcp"
	"assistente/internal/pluginpackage"
	"assistente/internal/sqlite"
	"gorm.io/gorm"
)

func TestPackagedMCPLifecycle(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "servers.db")), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = sqlDB.Close() })
	if err := db.AutoMigrate(&database.PluginInstallation{}, &database.PluginRevision{}, &database.ContextRule{}, &database.PluginSkillActivation{}, &database.PluginAgentActivation{}, &database.AuthorizationRule{}, &database.PluginTemplateBinding{}, &database.PluginJobBinding{}, &database.PluginProfileActivation{}, &database.Job{}, &database.PluginProviderBinding{}, &database.LLMProvider{}, &database.PluginMCPData{}, &database.PluginMCPBinding{}, &database.MCPServer{}, &database.MCPServerLog{}, &database.ToolCatalog{}); err != nil {
		t.Fatal(err)
	}
	pkg := t.TempDir()
	write := func(name, contents string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(pkg, name), []byte(contents), 0600); err != nil {
			t.Fatal(err)
		}
	}
	write("plugin.json", `{"$schema":"`+pluginpackage.ManifestSchema+`","name":"example"}`)
	write("mcp.json", `{"$schema":"https://agent-plugins.org/schemas/1.0.0/mcp.schema.json","mcpServers":{"sample":{"type":"streamable-http","url":"https://example.org/mcp"}}}`)
	snap, err := pluginpackage.InspectLocal(pkg)
	if err != nil {
		t.Fatal(err)
	}
	alice := database.WithUserID(context.Background(), "alice")
	bob := database.WithUserID(context.Background(), "bob")
	repo := mcp.NewDBRepository(db)
	runtime := mcp.NewManager(nil, nil, nil)
	runtime.SetRepository(repo)
	runtime.SetAuthContextProvider(func() context.Context { return alice })
	t.Cleanup(runtime.CloseAll)
	failSync := true
	store := NewInventory(db).WithMCPSync(func(ctx context.Context) error {
		if failSync {
			return errors.New("simulated reload failure")
		}
		return runtime.ReloadPackagedConfigs(ctx)
	})
	row, err := store.InstallLocal(alice, pkg, snap.Digest, "")
	if err != nil {
		t.Fatal(err)
	}
	allow := func(_ *gorm.DB, commit func() error) error { return commit() }
	denied := errors.New("expired session")
	rejectCommit := func(tx *gorm.DB, commit func() error) error {
		if tx == nil {
			return commit()
		}
		return denied
	}
	key := "mcp/sample"
	if err := store.RegisterMCP(alice, row.ID, row.Digest, key, rejectCommit); !errors.Is(err, denied) {
		t.Fatalf("register after expiry: %v", err)
	}
	if rows, err := repo.ListServers(alice); err != nil || len(rows) != 0 {
		t.Fatal(rows, err)
	}
	if err := store.RegisterMCP(bob, row.ID, row.Digest, key, allow); err == nil {
		t.Fatal("foreign registration")
	}
	register := func() string {
		t.Helper()
		if err := store.RegisterMCP(alice, row.ID, row.Digest, key, allow); err != nil {
			t.Fatal(err)
		}
		components, err := store.InstalledComponents(alice, row.ID, row.Digest)
		if err != nil || len(components) != 1 || !components[0].Active {
			t.Fatal(components, err)
		}
		return components[0].Slug
	}
	if err := store.RegisterMCP(alice, row.ID, row.Digest, key, allow); !errors.Is(err, ErrMCPSyncPending) {
		t.Fatal(err)
	}
	stored, err := store.InstalledComponents(alice, row.ID, row.Digest)
	if err != nil || len(stored) != 1 || !stored[0].Active || len(runtime.List()) != 0 {
		t.Fatal(stored, err)
	}
	failSync = false
	if err := store.SyncMCP(alice, allow); err != nil {
		t.Fatal(err)
	}
	if servers := runtime.List(); len(servers) != 1 || servers[0].Slug != stored[0].Slug || servers[0].Status != mcp.StatusDisconnected {
		t.Fatal(servers)
	}
	slug := register()
	t.Run("diferenças e plugins vinculados por conta", func(t *testing.T) {
		var server database.MCPServer
		if err := db.Where("user_id=? AND slug=?", "alice", slug).Take(&server).Error; err != nil {
			t.Fatal(err)
		}
		tool := database.ToolCatalog{MCPServerID: &server.ID, Name: "consulta", DisplayName: "Consulta", Origin: "mcp"}
		if err := db.Create(&tool).Error; err != nil {
			t.Fatal(err)
		}
		job := database.Job{UserID: "alice", Name: "Resumo", Slug: "resumo", ToolCatalogID: tool.ID, ToolName: tool.Name}
		if err := db.Create(&job).Error; err != nil {
			t.Fatal(err)
		}
		defer db.Delete(&tool)
		defer db.Delete(&job)
		admin := database.ToolCatalog{Name: "mcp_server", DisplayName: "MCP", Origin: "builtin"}
		if err := db.Create(&admin).Error; err != nil {
			t.Fatal(err)
		}
		defer db.Delete(&admin)
		input, _ := json.Marshal(map[string]string{"action": "connect", "slug": slug})
		connect := database.Job{UserID: "alice", Name: "Conectar", Slug: "conectar", ToolCatalogID: admin.ID, ToolName: admin.Name, Inputs: string(input)}
		if err := db.Create(&connect).Error; err != nil {
			t.Fatal(err)
		}
		defer db.Delete(&connect)
		reload := database.Job{UserID: "alice", Name: "Recarregar", Slug: "recarregar", ToolCatalogID: admin.ID, ToolName: admin.Name, Inputs: `{"action":"reload","slug":"{{.server}}"}`}
		if err := db.Create(&reload).Error; err != nil {
			t.Fatal(err)
		}
		defer db.Delete(&reload)
		review := store.WithToolConsumers(nil, func(_ profiles.ConsumerIndexer, use func(map[string][]string, bool) error) error {
			return use(map[string][]string{mcp.BuildToolName(slug, tool.Name): {"assistente"}, "mcp_server": {"geral"}}, true)
		})
		proposed := &pluginpackage.LocalSnapshot{Manifest: snap.Manifest, Files: map[string][]byte{
			"mcp.json": []byte(`{"$schema":"` + mcpPackageSchema + `","mcpServers":{"sample":{"type":"sse","url":"https://novo.example.org/mcp"}}}`),
		}}
		for _, who := range []context.Context{alice, bob} {
			items := DiscoverComponents(proposed)
			if err := review.DescribeExistingMCP(who, items, proposed, "", nil); err != nil || len(items) != 1 {
				t.Fatal(items, err)
			}
			item := items[0]
			if who == bob {
				if item.Reason != "" || len(item.MCPPluginConsumers) != 0 || len(item.MCPChangedFields) != 0 {
					t.Fatal("comparação de outra conta", item)
				}
			} else if item.Reason != "mcpConflict" || item.MCPRevision != "" || item.MCPExistingSlug != slug ||
				item.MCPReviewIncomplete || !slices.Equal(item.MCPJobConsumers, []string{"resumo", "conectar"}) ||
				!slices.Equal(item.MCPProfileConsumers, []string{"assistente"}) ||
				!slices.Equal(item.MCPChangedFields, []string{"transport", "url"}) ||
				!slices.Equal(item.MCPPluginConsumers, []string{snap.Manifest.Name + " (" + snap.Origin + ")"}) {
				t.Fatal(item)
			}
		}
		action, _ := json.Marshal(map[string]string{"action": `{{ "list" }}`, "slug": slug})
		dynamic := database.Job{UserID: "alice", Name: "Dinâmico", Slug: "dinamico", ToolCatalogID: admin.ID, ToolName: admin.Name, Inputs: string(action)}
		if err := db.Create(&dynamic).Error; err != nil {
			t.Fatal(err)
		}
		defer db.Delete(&dynamic)
		items := DiscoverComponents(proposed)
		if err := review.DescribeExistingMCP(alice, items, proposed, "", nil); err != nil || !items[0].MCPReviewIncomplete || slices.Contains(items[0].MCPJobConsumers, dynamic.Slug) {
			t.Fatal("ação dinâmica com destino literal", items, err)
		}
	})
	t.Run("compartilhamento por revisão", func(t *testing.T) {
		pkg2 := t.TempDir()
		if err := os.WriteFile(filepath.Join(pkg2, "plugin.json"), []byte(`{"$schema":"`+pluginpackage.ManifestSchema+`","name":"segundo"}`), 0600); err != nil {
			t.Fatal(err)
		}
		declaration, err := os.ReadFile(filepath.Join(pkg, "mcp.json"))
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(pkg2, "mcp.json"), declaration, 0600); err != nil {
			t.Fatal(err)
		}
		second, err := pluginpackage.InspectLocal(pkg2)
		if err != nil {
			t.Fatal(err)
		}
		other, err := store.InstallLocal(alice, pkg2, second.Digest, "")
		if err != nil {
			t.Fatal(err)
		}
		items, err := store.InstalledComponents(alice, other.ID, other.Digest)
		if err != nil || len(items) != 1 || items[0].Reason != "mcpAlreadyAvailable" || items[0].MCPRevision == "" {
			t.Fatal(items, err)
		}
		if err := store.RegisterMCP(alice, other.ID, other.Digest, key, allow); !errors.Is(err, ErrInstallationChanged) {
			t.Fatal(err)
		}
		if err := store.ReuseMCP(alice, other.ID, other.Digest, key, "obsoleta", allow); !errors.Is(err, ErrInstallationChanged) {
			t.Fatal(err)
		}
		for range 2 {
			if err := store.ReuseMCP(alice, other.ID, other.Digest, key, items[0].MCPRevision, allow); err != nil {
				t.Fatal(err)
			}
		}
		for _, id := range []string{row.ID, other.ID} {
			digest := row.Digest
			if id == other.ID {
				digest = other.Digest
			}
			bindings, err := store.BoundMCPServers(alice, id, digest)
			if err != nil || len(bindings) != 1 || !bindings[0].Preserved || bindings[0].Slug != slug {
				t.Fatal(bindings, err)
			}
		}
		// Retirar a fonte antes do consumidor mantém o cadastro no gerenciador.
		bSource, err := store.InstallLocal(bob, pkg, snap.Digest, "")
		if err != nil {
			t.Fatal(err)
		}
		if err := store.RegisterMCP(bob, bSource.ID, snap.Digest, key, allow); err != nil && !errors.Is(err, ErrMCPSyncPending) {
			t.Fatal(err)
		}
		bConsumer, err := store.InstallLocal(bob, pkg2, second.Digest, "")
		if err != nil {
			t.Fatal(err)
		}
		bItems, err := store.InstalledComponents(bob, bConsumer.ID, second.Digest)
		if err != nil || len(bItems) != 1 || bItems[0].MCPRevision == "" {
			t.Fatal(bItems, err)
		}
		if err := store.ReuseMCP(bob, bConsumer.ID, second.Digest, key, items[0].MCPRevision, allow); !errors.Is(err, ErrInstallationChanged) {
			t.Fatal("recibo de outra conta", err)
		}
		if err := store.ReuseMCP(bob, bConsumer.ID, second.Digest, key, bItems[0].MCPRevision, allow); err != nil {
			t.Fatal(err)
		}
		for _, removed := range []database.PluginInstallation{bSource, bConsumer} {
			if err := store.ChangeInstallation(bob, removed.ID, removed.Digest, "uninstall", allow); err != nil && !errors.Is(err, ErrMCPSyncPending) {
				t.Fatal(err)
			}
			if servers, err := repo.ListServers(bob); err != nil || len(servers) != 1 {
				t.Fatal(servers, err)
			}
		}
		if err := store.ChangeInstallation(alice, other.ID, other.Digest, "uninstall", allow); err != nil {
			t.Fatal(err)
		}
		if _, err := repo.GetServer(alice, slug); err != nil {
			t.Fatal(err)
		}
	})
	if register() != slug {
		t.Fatal("duplicate registration")
	}
	cfg, err := repo.GetServer(alice, slug)
	if err != nil || cfg.URL != "https://example.org/mcp" || cfg.AutoConnect || !cfg.Enabled {
		t.Fatal(cfg, err)
	}
	if err := store.RemoveMCP(bob, row.ID, row.Digest, key, false, allow); err == nil {
		t.Fatal("foreign removal")
	}
	if err := store.RemoveMCP(alice, row.ID, row.Digest, key, false, rejectCommit); !errors.Is(err, denied) {
		t.Fatalf("remove after expiry: %v", err)
	}
	if _, err := repo.GetServer(alice, slug); err != nil {
		t.Fatal(err)
	}
	if err := repo.DeleteServer(alice, slug); err != nil {
		t.Fatal(err)
	}
	components, err := store.InstalledComponents(alice, row.ID, row.Digest)
	if err != nil || components[0].Active {
		t.Fatal(components, err)
	}
	slug = register()
	if err := db.Model(&database.MCPServer{}).Where("slug=?", slug).Updates(map[string]any{"name": "Edited", "url": "https://example.org/edited"}).Error; err != nil {
		t.Fatal(err)
	}
	write("README.md", "upgrade")
	upgrade, err := pluginpackage.InspectLocal(pkg)
	if err != nil {
		t.Fatal(err)
	}
	bound, err := store.BoundMCPServers(alice, row.ID, snap.Digest)
	if err != nil {
		t.Fatal(err)
	}
	if len(bound) != 1 || !bound[0].Edited || bound[0].Name != "Edited" {
		t.Fatalf("edited registration: %+v", bound)
	}
	components, err = store.InstalledComponents(alice, row.ID, snap.Digest)
	if err != nil || len(components) != 1 || components[0].EditedServer != "Edited" {
		t.Fatal(components, err)
	}
	if err := store.ChangeInstallation(alice, row.ID, row.Digest, "disable", allow); !errors.Is(err, ErrComponentEdited) {
		t.Fatal(err)
	}
	if _, err := store.InstallReviewed(alice, pkg, upgrade.Digest, snap.Digest, &InstallationBindings{Servers: bound}, allow); !errors.Is(err, ErrComponentEdited) {
		t.Fatal(err)
	}
	if err := store.RemoveMCP(alice, row.ID, row.Digest, key, true, allow); err != nil {
		t.Fatal(err)
	}
	independent := runtime.List()
	if len(independent) != 1 || independent[0].Slug != slug || independent[0].URL != "https://example.org/edited" || independent[0].Name != "Edited" {
		t.Fatalf("runtime after preserving independent server: %+v", independent)
	}

	managed := register()
	if managed == slug {
		t.Fatal("replaced independent server")
	}
	bound, err = store.BoundMCPServers(alice, row.ID, snap.Digest)
	if err != nil {
		t.Fatal(err)
	}
	preview := DiscoverComponents(upgrade)
	if err := store.DescribeExistingMCP(alice, preview, upgrade, row.ID, []string{bound[0].ID}); err != nil || len(preview) != 1 || preview[0].Reason != "" {
		t.Fatal(preview, err)
	}
	if _, err := store.InstallReviewed(alice, pkg, upgrade.Digest, snap.Digest, &InstallationBindings{Servers: bound}, allow); err != nil {
		t.Fatal(err)
	}
	if _, err := repo.GetServer(alice, managed); !errors.Is(err, gorm.ErrRecordNotFound) {
		t.Fatal(err)
	}
	if saved, err := repo.GetServer(alice, slug); err != nil || saved.Name != "Edited" {
		t.Fatal(saved, err)
	}
}

func TestRegisterMCPRefusesPreviewOnlyEndpoints(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "test.db")), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	conn, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	if err := db.AutoMigrate(&database.PluginInstallation{}, &database.PluginRevision{}, &database.PluginProviderBinding{}, &database.LLMProvider{}, &database.PluginMCPData{}, &database.PluginMCPBinding{}, &database.MCPServer{}); err != nil {
		t.Fatal(err)
	}
	pkg := t.TempDir()
	if err := os.WriteFile(filepath.Join(pkg, "plugin.json"), []byte(`{"$schema":"`+pluginpackage.ManifestSchema+`","name":"preview"}`), 0600); err != nil {
		t.Fatal(err)
	}
	const config = `{"$schema":"https://agent-plugins.org/schemas/1.0.0/mcp.schema.json","mcpServers":{"query":{"type":"sse","url":"https://example.org/mcp?q=test"},"headers":{"type":"streamable-http","url":"https://example.org/mcp","headers":{"X-Example":"test"}}}}`
	if err := os.WriteFile(filepath.Join(pkg, "mcp.json"), []byte(config), 0600); err != nil {
		t.Fatal(err)
	}
	snap, err := pluginpackage.InspectLocal(pkg)
	if err != nil {
		t.Fatal(err)
	}
	ctx := database.WithUserID(context.Background(), "owner")
	inventory := NewInventory(db)
	row, err := inventory.InstallLocal(ctx, snap.Origin, snap.Digest, "")
	if err != nil {
		t.Fatal(err)
	}
	allow := func(_ *gorm.DB, commit func() error) error { return commit() }
	for _, key := range []string{"mcp/query", "mcp/headers"} {
		if err := inventory.RegisterMCP(ctx, row.ID, row.Digest, key, allow); !errors.Is(err, ErrComponentUnavailable) {
			t.Errorf("register %s: %v", key, err)
		}
	}
	for _, model := range []any{&database.PluginProviderBinding{}, &database.LLMProvider{}, &database.PluginMCPBinding{}, &database.MCPServer{}} {
		var count int64
		if err := db.Model(model).Count(&count).Error; err != nil || count != 0 {
			t.Errorf("%T: %d, %v", model, count, err)
		}
	}
}

func TestPackagedMCPRejectsUnmappedEnvelope(t *testing.T) {
	for _, raw := range []string{
		`{"$schema":"https://agent-plugins.org/schemas/1.0.0/mcp.schema.json","McpServers":{}}`,
		`{"$schema":"https://agent-plugins.org/schemas/1.0.0/mcp.schema.json","mcpServers":{},"other":true}`,
	} {
		components := DiscoverComponents(&pluginpackage.LocalSnapshot{Files: map[string][]byte{"mcp.json": []byte(raw)}})
		if len(components) != 1 || components[0].Kind != "invalidMcp" {
			t.Fatal(components)
		}
	}
}

func TestAuthenticatedRemotePackageReusesDestinationConnection(t *testing.T) {
	if _, reason := portableMCP(json.RawMessage(`{"type":"streamable-http","url":"https://*.example/mcp"}`)); reason == "" {
		t.Fatal("servidor com host curinga foi aceito")
	}

	for _, scheme := range []string{"basic", "bearer"} {
		t.Run(scheme, func(t *testing.T) {
			row := database.MCPServer{UserID: "source", Name: "Source", Slug: "source", URL: "https://example.org/mcp", Transport: "streamable", AuthType: scheme}
			declaration, ok := builderMCPDeclaration(row)
			if !ok {
				t.Fatal("servidor indisponível")
			}
			if _, valid := mcpTransport(declaration, ""); !valid {
				t.Fatal("declaração inválida", string(declaration))
			}
			cfg, reason := portableMCP(declaration)
			if reason != "" || string(cfg.AuthType) != scheme || cfg.AutoConnect {
				t.Fatalf("configuração importada: %+v %s", cfg, reason)
			}
			db := managedJobTestDB(t)
			row.UserID, row.Slug, row.Name = "destination", "outro-slug", "Outro nome"
			if err := db.Create(&row).Error; err != nil {
				t.Fatal(err)
			}
			got, _, err := mcpCandidates(t.Context(), db, row.UserID, []string{"source"}, map[string]mcp.ServerConfig{"source": cfg}, nil, "", "")
			if err != nil || len(got["source"]) != 1 || got["source"][row.ID].ID != row.ID {
				t.Fatalf("candidatos=%v erro=%v", got, err)
			}
			token, err := matchPackagedMCP(t.Context(), db, got["source"][row.ID], cfg, nil, "mcp/source", nil)
			if err != nil || token == "" {
				t.Fatalf("alias com autenticação %s equivalente: revisão=%q erro=%v", scheme, token, err)
			}
		})
	}
}

func TestPackageKeepsExistingConnectionAtSameURL(t *testing.T) {
	db := managedJobTestDB(t)
	inventory := NewInventory(db)
	ctx := database.WithUserID(t.Context(), "destino")
	root := t.TempDir()
	for name, contents := range map[string]string{
		"plugin.json": `{"$schema":"` + pluginpackage.ManifestSchema + `","name":"leitura"}`,
		"mcp.json":    `{"$schema":"` + mcpPackageSchema + `","mcpServers":{"novo":{"type":"sse","url":"https://example.org/mcp"}}}`,
	} {
		if err := os.WriteFile(filepath.Join(root, name), []byte(contents), 0600); err != nil {
			t.Fatal(err)
		}
	}
	snap, err := pluginpackage.InspectLocal(root)
	if err != nil {
		t.Fatal(err)
	}
	installation, err := inventory.InstallLocal(ctx, root, snap.Digest, "")
	if err != nil {
		t.Fatal(err)
	}
	native := database.MCPServer{UserID: "destino", Slug: "anterior", Name: "Existente", Transport: string(mcp.TransportStreamable), URL: "https://example.org/mcp", AuthType: "bearer"}
	if err := db.Create(&native).Error; err != nil {
		t.Fatal(err)
	}
	components, err := inventory.InstalledComponents(ctx, installation.ID, snap.Digest)
	if err != nil || len(components) != 1 || components[0].Reason != "mcpConflict" || components[0].MCPExistingSlug != "anterior" {
		t.Fatal(components, err)
	}
	admit := func(_ *gorm.DB, commit func() error) error { return commit() }
	if err := inventory.RegisterMCP(ctx, installation.ID, snap.Digest, "mcp/novo", admit); !errors.Is(err, ErrInstallationChanged) {
		t.Fatal(err)
	}
	rows, err := mcp.NewDBRepository(db).ListServers(ctx)
	if err != nil || len(rows) != 1 || rows[0].ID != native.ID || rows[0].AuthType != mcp.AuthBearer || rows[0].Transport != mcp.TransportStreamable {
		t.Fatal(rows, err)
	}
	t.Run("substitui somente o transporte revisto e conserva o cadastro manual", func(t *testing.T) {
		runtime := mcp.NewManager(nil, nil, nil)
		t.Cleanup(runtime.CloseAll)
		runtime.SetRepository(mcp.NewDBRepository(db))
		runtime.SetAuthContextProvider(func() context.Context { return ctx })
		refs := map[string][]string{}
		instance := inventory.WithToolConsumers(func(profiles.Profile, map[string][]string, string) {}, func(_ profiles.ConsumerIndexer, use func(map[string][]string, bool) error) error {
			return use(refs, true)
		}).WithMCPAccountSync(runtime.ReloadAccountConfigs)
		review := func() Component {
			t.Helper()
			rows, err := instance.InstalledComponents(ctx, installation.ID, snap.Digest)
			if err != nil || len(rows) != 1 {
				t.Fatal(rows, err)
			}
			return rows[0]
		}
		if c := review(); c.MCPTransportReview != "" {
			t.Fatal("autenticação divergente", c)
		}
		if err := db.Model(&native).Update("auth_type", "none").Error; err != nil {
			t.Fatal(err)
		}
		if err := runtime.LoadConfigs(); err != nil {
			t.Fatal(err)
		}
		token := review().MCPTransportReview
		if token == "" {
			t.Fatal("faltou revisão de transporte")
		}
		replace := func(admit commandsecurity.Admission) error {
			return instance.ReplaceMCPTransport(ctx, installation.ID, snap.Digest, "mcp/novo", token, admit)
		}
		tool := mcp.BuildToolName(native.Slug, "buscar")
		refs[tool] = []string{"leitura"}
		if err := replace(admit); !errors.Is(err, ErrMCPReviewChanged) {
			t.Fatal("dependência posterior à prévia", err)
		}
		delete(refs, tool)
		expired := errors.New("sessão expirada")
		if err := replace(func(_ *gorm.DB, _ func() error) error { return expired }); !errors.Is(err, expired) {
			t.Fatal(err)
		}
		if c := review(); c.MCPTransportReview != token || c.Active {
			t.Fatal("rollback", c)
		}
		instance = instance.WithMCPAccountSync(func(context.Context, string) error { return errors.New("runtime indisponível") })
		if err := replace(admit); !errors.Is(err, ErrMCPSyncPending) {
			t.Fatalf("publicação após commit: %v", err)
		}
		stored, err := mcp.NewDBRepository(db).GetServerByID(ctx, native.ID)
		if err != nil || stored.Transport != mcp.TransportSSE || !review().Active {
			t.Fatalf("troca não persistida antes da recuperação: %v", err)
		}
		instance = instance.WithMCPAccountSync(runtime.ReloadAccountConfigs)
		if err := instance.RecoverMCP(ctx, admit); err != nil {
			t.Fatal(err)
		}
		if c := review(); !c.Active || c.Slug != native.Slug || !c.PreserveServer {
			t.Fatal(c)
		}
		servers := runtime.List()
		if len(servers) != 1 || servers[0].ID != native.ID || servers[0].Transport != mcp.TransportSSE || servers[0].Status != mcp.StatusDisconnected {
			t.Fatal("registro nativo após a troca", servers)
		}
		if err := instance.RemoveMCP(ctx, installation.ID, snap.Digest, "mcp/novo", true, admit); err != nil {
			t.Fatal(err)
		}
		after, err := mcp.NewDBRepository(db).GetServerByID(ctx, native.ID)
		if err != nil || after.Transport != mcp.TransportSSE || after.Slug != native.Slug {
			t.Fatal(after, err)
		}
	})

}
