package plugins

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"assistente/internal/credentials"
	"assistente/internal/database"
	"assistente/internal/mcp"
	"assistente/internal/oauthflow"
	"assistente/internal/pluginpackage"
	"assistente/internal/portability"
	"assistente/internal/profiles"
	"assistente/internal/userctx"

	"gorm.io/gorm"
)

func TestPluginOAuthSharedConnectionRemoval(t *testing.T) {
	for _, tc := range []struct{ action, choice string }{{"uninstall", "keep"}, {"uninstall", "delete"}, {"disable", "keep"}, {"remove", "delete"}, {"update", "keep"}} {
		t.Run(tc.action+"-"+tc.choice, func(t *testing.T) {
			choice := tc.choice
			db := managedJobTestDB(t)
			if err := db.AutoMigrate(&database.CredentialEntry{}, &database.MCPServerLog{}); err != nil {
				t.Fatal(err)
			}
			previous := database.DB()
			database.SetDB(db)
			t.Cleanup(func() { database.SetDB(previous) })
			ctx := database.WithUserID(t.Context(), "owner")
			vault := credentials.NewManagerWithStore(bytes.Repeat([]byte{7}, 32), credentials.NewDBStore(), true)
			runtime := mcp.NewManager(nil, vault, nil)
			runtime.SetRepository(mcp.NewDBRepository(db))
			runtime.SetAuthContextProvider(func() context.Context { return ctx })
			t.Cleanup(runtime.CloseAll)
			answer := "cancel"
			questions := 0
			inventory := NewInventory(db).WithMCPSync(func(context.Context) error { return nil }).WithOAuthProjection(vault, runtime.PublicOAuthRegistration, func(_ context.Context, names []string) (string, error) {
				questions++
				if len(names) != 1 {
					t.Errorf("conexões para decidir: %v", names)
				}
				return answer, nil
			})
			allow := func(_ *gorm.DB, commit func() error) error { return commit() }
			install := func(name, slug string) (database.PluginInstallation, *pluginpackage.LocalSnapshot) {
				t.Helper()
				reg := portability.MCPServerExport{Slug: slug, Name: slug, URL: "https://calendar.example/mcp", Transport: "streamable", AuthType: "oauth2_pkce", OAuth2ClientID: "shared-public-client", Enabled: true}
				if tc.action == "remove" {
					reg.OAuth2ClientID = ""
				}
				if tc.action == "disable" {
					reg.OAuth2ClientID = ""
					reg.OAuth2CallbackHost = "localhost"
					reg.OAuth2CallbackPort = 8765
				}
				return installOAuthPackage(t, ctx, inventory, name, reg)
			}
			first, _ := install("first", "calendar")
			stale := errors.New("expired")
			if err := inventory.RegisterMCP(ctx, first.ID, first.Digest, "mcp/calendar", func(_ *gorm.DB, _ func() error) error { return stale }); !errors.Is(err, stale) {
				t.Fatalf("admissão: %v", err)
			}
			if err := inventory.RegisterMCP(ctx, first.ID, first.Digest, "mcp/calendar", allow); err != nil {
				t.Fatal(err)
			}
			if err := inventory.RegisterMCP(ctx, first.ID, first.Digest, "mcp/calendar", allow); err != nil {
				t.Fatal(err)
			}
			// Materialize the same public metadata as discovery after login.
			var native database.MCPServer
			if err := db.Where("user_id=?", "owner").Take(&native).Error; err != nil {
				t.Fatal(err)
			}
			store, err := vault.OAuthStore(ctx)
			if err != nil {
				t.Fatal(err)
			}
			r, err := store.Load(ctx, native.OAuthAuthorizationID)
			if err != nil {
				t.Fatal(err)
			}
			if tc.action == "remove" {
				r.Callback.Host = "localhost"
				r.Callback.Port = 54931
				r.Callback.PortPolicy = "fixed"
			}
			if tc.action == "disable" || tc.action == "remove" {
				r.Client.Method = "dcr"
				r.Client.ID = "destination-registration"
			}
			oldRevision := r.Revision
			r.Revision++
			r.State = "connected"
			r.Tokens.Access = "origin-only-test"
			r.Endpoints.Authorization = "https://identity.example/authorize"
			r.Endpoints.Token = "https://identity.example/token"
			r.RequestedScopes = []string{"calendar.read"}
			if err := store.CompareAndSwap(ctx, r, oldRevision); err != nil {
				t.Fatal(err)
			}
			claude := &pluginpackage.LocalSnapshot{Manifest: pluginpackage.Manifest{Format: pluginpackage.ClaudeCode}, Files: map[string][]byte{".mcp.json": []byte(`{"mcpServers":{"calendar":{"type":"http","url":"https://calendar.example/mcp","oauth":{"clientId":"different-public-client"}}}}`)}}
			review := DiscoverComponents(claude)
			if err := inventory.DescribeExistingMCP(ctx, review, claude, "", nil); err != nil || len(review) != 1 || review[0].Reason != "mcpConflict" || !slices.Equal(review[0].MCPChangedFields, []string{"authentication"}) {
				t.Fatal("comparação OAuth do manifesto Claude", review, err)
			}
			second, snap := install("second", "alias")
			components := DiscoverComponents(snap)
			if err := inventory.DescribeExistingMCP(ctx, components, snap, second.ID, nil); err != nil {
				t.Fatal(err)
			}
			if len(components) != 1 || components[0].Reason != "mcpAlreadyAvailable" {
				t.Fatalf("prévia: %+v", components)
			}
			if tc.action == "disable" {
				_, servers, _ := mcpEntries(snap)
				clients, ok := packagedOAuth(snap)
				want, _ := packagedConfig(snap, servers["alias"], "alias", clients, ok)
				current := clients["alias"]
				want.OAuth2CallbackPort++
				if samePackageOAuth(current, want) {
					t.Fatal("a prévia omitiu a diferença de autenticação")
				}
				projections, err := inventory.oauthCandidates(ctx, "owner", map[string]mcp.ServerConfig{"alias": want})
				if err != nil {
					t.Fatal(err)
				}
				if token, err := matchRemoteMCP(db, native, want, projections); err != nil || token != "" {
					t.Fatal("porta incompatível foi reutilizada", err)
				}
			}
			if err := inventory.ReuseMCP(ctx, second.ID, second.Digest, "mcp/alias", components[0].MCPRevision, allow); err != nil {
				t.Fatal(err)
			}
			readCounts := func(want int64) {
				t.Helper()
				for _, model := range []any{&database.MCPServer{}, &database.CredentialEntry{}} {
					var count int64
					if err := db.Model(model).Where("user_id=?", "owner").Count(&count).Error; err != nil || count != want {
						t.Fatalf("%T: %d, %v", model, count, err)
					}
				}
			}
			readCounts(1)
			opts, err := inventory.BuilderMCPServers(ctx)
			if err != nil || len(opts) != 1 || opts[0].UnavailableReason != "" || opts[0].Type != "oauth2_pkce" {
				t.Fatalf("builder: %+v %v", opts, err)
			}
			var local database.MCPServer
			if err := db.Where("user_id=?", "owner").Take(&local).Error; err != nil {
				t.Fatal(err)
			}
			raw, public, ok := inventory.remoteDeclaration(ctx, local)
			if !ok || public == nil || bytes.Contains(raw, []byte(local.OAuthAuthorizationID)) {
				t.Fatal("o builder perdeu a identidade pública ou publicou o vínculo local")
			}
			_, exported, err := inventory.BuildPackage(ctx, BuilderRequest{Name: "calendar-export", MCPServers: []string{local.Slug}})
			if err != nil {
				t.Fatal(err)
			}
			if exported.Manifest.Format != pluginpackage.AgentPlugins || exported.Files[".claude-plugin/plugin.json"] != nil || exported.Files[".mcp.json"] != nil {
				t.Fatal("a exportação da definição OAuth deve usar somente o formato nativo")
			}
			dest := DiscoverComponents(exported)
			if len(dest) != 1 || !dest[0].RequiresAuthentication || dest[0].Reason != "" {
				t.Fatalf("componentes reabertos: %+v", dest)
			}
			if tc.action == "disable" {
				if bytes.Contains(exported.Files["plugin.json"], []byte("destination-registration")) || public.OAuth2CallbackHost != "localhost" || public.OAuth2CallbackPort != 8765 {
					t.Fatal("registrou o ID dinâmico ou perdeu o callback fixo")
				}
			} else if tc.action == "remove" {
				if public.OAuth2ClientID != "" {
					t.Fatal("ID dinâmico exportado")
				}
			} else if !bytes.Contains(exported.Files["plugin.json"], []byte("shared-public-client")) {
				t.Fatal("ID público ausente do pacote")
			}
			for path, data := range exported.Files {
				for _, private := range []string{local.ID, local.OAuthAuthorizationID, r.Tokens.Access} {
					if bytes.Contains(data, []byte(private)) {
						t.Fatalf("vínculo ou credencial da origem presente em %s", path)
					}
				}
			}
			if err := inventory.ChangeInstallation(ctx, first.ID, first.Digest, "uninstall", allow); err != nil {
				t.Fatal(err)
			}
			if questions != 0 {
				t.Fatal("perguntou antes do último consumidor")
			}
			readCounts(1)
			retire := func() error {
				switch tc.action {
				case "remove":
					return inventory.RemoveMCP(ctx, second.ID, second.Digest, "mcp/alias", false, allow)
				case "update":
					file := filepath.Join(snap.Origin, "plugin.json")
					raw, err := os.ReadFile(file)
					if err != nil {
						return err
					}
					var manifest map[string]any
					if err = json.Unmarshal(raw, &manifest); err != nil {
						return err
					}
					manifest["version"] = "2.0.0"
					raw, err = json.Marshal(manifest)
					if err != nil {
						return err
					}
					if err = os.WriteFile(file, raw, 0600); err != nil {
						return err
					}
					next, err := pluginpackage.InspectLocal(snap.Origin)
					if err != nil {
						return err
					}
					servers, err := inventory.BoundMCPServers(ctx, second.ID, second.Digest)
					if err != nil {
						return err
					}
					_, err = inventory.InstallReviewed(ctx, next.Origin, next.Digest, second.Digest, &InstallationBindings{Servers: servers}, allow)
					return err
				default:
					return inventory.ChangeInstallation(ctx, second.ID, second.Digest, tc.action, allow)
				}
			}
			if err := retire(); !errors.Is(err, ErrMCPDataCanceled) {
				t.Fatalf("cancelamento: %v", err)
			}
			readCounts(1)
			answer = choice
			if err := retire(); err != nil {
				t.Fatal(err)
			}
			if questions != 2 {
				t.Fatalf("perguntas: %d", questions)
			}
			if choice == "keep" {
				readCounts(1)
				third, snap := install("third", "account-calendar")
				remaining := DiscoverComponents(snap)
				if err := inventory.DescribeExistingMCP(ctx, remaining, snap, third.ID, nil); err != nil {
					t.Fatal(err)
				}
				if err := inventory.ReuseMCP(ctx, third.ID, third.Digest, "mcp/account-calendar", remaining[0].MCPRevision, allow); err != nil {
					t.Fatal(err)
				}
				if err := inventory.ChangeInstallation(ctx, third.ID, third.Digest, "uninstall", allow); err != nil {
					t.Fatal(err)
				}
				if questions != 2 {
					t.Fatal("ofereceu apagar conexão pertencente à conta")
				}
				readCounts(1)
			} else {
				readCounts(0)
			}
		})
	}
}

func TestRejectedExtensionDoesNotEnableOAuth(t *testing.T) {
	snap := &pluginpackage.LocalSnapshot{Manifest: pluginpackage.Manifest{Extensions: map[string]json.RawMessage{nativeExtension: json.RawMessage(`{"version":2,"mcpOAuth":{"calendar":{"slug":"calendar","url":"https://calendar.example/mcp","authType":"oauth2_pkce","transport":"streamable"}}}`)}}}
	clients, valid := packagedOAuth(snap)
	raw := json.RawMessage(`{"type":"streamable-http","url":"https://calendar.example/mcp"}`)
	if _, reason := packagedConfig(snap, raw, "calendar", clients, valid); reason != "configuration" {
		t.Fatalf("OAuth desconhecido: %s", reason)
	}
	if _, reason := packagedConfig(snap, raw, "other", clients, valid); reason != "" {
		t.Fatalf("servidor independente: %s", reason)
	}
}

func TestClaudeRemotePublicClient(t *testing.T) {
	snap := &pluginpackage.LocalSnapshot{Manifest: pluginpackage.Manifest{Format: pluginpackage.ClaudeCode}, Files: map[string][]byte{".mcp.json": []byte(`{"mcpServers":{"calendar":{"type":"http","url":"https://calendar.example/mcp","oauth":{"clientId":"public","callbackPort":8765,"scopes":"calendar.read calendar.write"}}}}`)}}
	_, servers, _ := mcpEntries(snap)
	raw := servers["calendar"]
	if _, valid := mcpTransport(raw, snap.Manifest.Format); !valid {
		t.Fatal("declaração externa rejeitada")
	}
	cfg, reason := packagedConfig(snap, raw, "calendar", nil, true)
	if reason != "" || !cfg.OAuthManaged || cfg.OAuth2ClientID != "public" || cfg.OAuth2CallbackHost != "localhost" || cfg.OAuth2CallbackPort != 8765 || len(cfg.OAuth2Scopes) != 2 {
		t.Fatalf("cliente público: %+v %s", cfg, reason)
	}
}

func installOAuthPackage(t *testing.T, ctx context.Context, inventory *Inventory, name string, reg portability.MCPServerExport) (database.PluginInstallation, *pluginpackage.LocalSnapshot) {
	t.Helper()
	dir := t.TempDir()
	slug := reg.Slug
	files := map[string]any{"plugin.json": map[string]any{"$schema": pluginpackage.ManifestSchema, "name": name, "extensions": map[string]any{nativeExtension: nativeResources{Version: nativeVersion, MCPOAuth: map[string]portability.MCPServerExport{slug: reg}}}}, "mcp.json": map[string]any{"$schema": mcpPackageSchema, "mcpServers": map[string]any{slug: map[string]string{"type": "streamable-http", "url": reg.URL}}}}
	for path, file := range files {
		raw, err := json.Marshal(file)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, path), raw, 0600); err != nil {
			t.Fatal(err)
		}
	}
	snap, err := pluginpackage.InspectLocal(dir)
	if err != nil {
		t.Fatal(err)
	}
	plugin, err := inventory.InstallLocal(ctx, dir, snap.Digest, "")
	if err != nil {
		t.Fatal(err)
	}
	return plugin, snap
}

func TestReplaceMCPOAuthKeepsOriginalUntilNewConsent(t *testing.T) {
	for _, newURL := range []string{"https://old.example/mcp", "https://new.example/mcp"} {
		t.Run(newURL, func(t *testing.T) {
			db := managedJobTestDB(t)
			if err := db.AutoMigrate(&database.CredentialEntry{}, &database.MCPServerLog{}); err != nil {
				t.Fatal(err)
			}
			previous := database.DB()
			database.SetDB(db)
			t.Cleanup(func() { database.SetDB(previous) })
			ctx := database.WithUserID(t.Context(), "owner")
			vault := credentials.NewManagerWithStore(bytes.Repeat([]byte{7}, 32), credentials.NewDBStore(), true)
			runtime := mcp.NewManager(nil, vault, nil)
			runtime.SetRepository(mcp.NewDBRepository(db))
			runtime.SetAuthContextProvider(func() context.Context { return ctx })
			t.Cleanup(runtime.CloseAll)
			reg := portability.MCPServerExport{Slug: "calendar", Name: "calendar", URL: "https://old.example/mcp", Transport: "streamable", AuthType: "oauth2_pkce", OAuth2ClientID: "old-client", Enabled: true}
			inventory := NewInventory(db).WithMCPSync(func(context.Context) error { return nil }).WithOAuthProjection(vault, runtime.PublicOAuthRegistration, nil).WithMCPAccountSync(runtime.ReloadAccountConfigs).WithToolConsumers(func(profiles.Profile, map[string][]string, string) {}, func(_ profiles.ConsumerIndexer, use func(map[string][]string, bool) error) error {
				return use(map[string][]string{}, true)
			})
			first, _ := installOAuthPackage(t, ctx, inventory, "previous", reg)
			allow := func(_ *gorm.DB, commit func() error) error { return commit() }
			key := "mcp/calendar"
			if err := inventory.RegisterMCP(ctx, first.ID, first.Digest, key, allow); err != nil {
				t.Fatal(err)
			}
			if err := inventory.RemoveMCP(ctx, first.ID, first.Digest, key, true, allow); err != nil {
				t.Fatal(err)
			}
			var original database.MCPServer
			if err := db.Where("user_id=?", "owner").Take(&original).Error; err != nil {
				t.Fatal(err)
			}
			store, err := vault.OAuthStore(ctx)
			if err != nil {
				t.Fatal(err)
			}
			old, err := store.Load(ctx, original.OAuthAuthorizationID)
			if err != nil {
				t.Fatal(err)
			}
			old.Revision++
			old.State = "connected"
			old.Tokens = oauthflow.Tokens{Access: "old-secret", Type: "Bearer"}
			if err := store.CompareAndSwap(ctx, old, old.Revision-1); err != nil {
				t.Fatal(err)
			}
			reg.URL, reg.OAuth2ClientID = newURL, "new-client"
			second, _ := installOAuthPackage(t, ctx, inventory, "next", reg)
			loginCalls := 0
			cancelLogin := true
			var request string
			var token string
			inventory = inventory.WithMCPReplacementLogin(func(ctx context.Context, cfg mcp.ServerConfig, r oauthflow.Record) (oauthflow.Record, error) {
				loginCalls++
				still, err := store.Load(ctx, original.OAuthAuthorizationID)
				if err != nil || still.Tokens.Access != "old-secret" || r.Tokens.Access != "" || r.ID == old.ID || r.Client.ID != "new-client" || r.Resource != newURL || cfg.ID != original.ID {
					t.Fatalf("isolamento durante o login: %v", err)
				}
				if cancelLogin {
					if _, err := inventory.PrepareMCPOAuth(ctx, original.Slug, token); !errors.Is(err, oauthflow.ErrConflict) {
						t.Fatalf("tentativa concorrente: %v", err)
					}
					if err := inventory.CancelMCPOAuth(ctx, request); err != nil {
						t.Fatal(err)
					}
					<-ctx.Done()
					return oauthflow.Record{}, ctx.Err()
				}
				r.Tokens = oauthflow.Tokens{Access: "new-secret", Type: "Bearer"}
				r.State = "connected"
				return r, nil
			})
			components, err := inventory.InstalledComponents(ctx, second.ID, second.Digest)
			if err != nil || len(components) != 1 || components[0].MCPOAuthReview == "" {
				t.Fatalf("revisão ausente: %v %v", components, err)
			}
			token = components[0].MCPOAuthReview
			book := func() string {
				t.Helper()
				r, err := inventory.PrepareMCPOAuth(ctx, original.Slug, token)
				if err != nil {
					t.Fatal(err)
				}
				return r
			}
			request = book()
			if err := inventory.ReplaceMCPOAuth(userctx.WithSessionID(ctx, "outra"), second.ID, second.Digest, key, token, request, allow); !errors.Is(err, ErrMCPReviewChanged) || loginCalls != 0 {
				t.Fatalf("outra sessão retomou reserva: %v", err)
			}
			if err := inventory.CancelMCPOAuth(ctx, request); err != nil {
				t.Fatal(err)
			}
			request = book()
			if err := inventory.CancelMCPOAuth(ctx, request); err != nil {
				t.Fatal(err)
			}
			if err := inventory.ReplaceMCPOAuth(ctx, second.ID, second.Digest, key, token, request, allow); !errors.Is(err, ErrMCPLoginCanceled) || loginCalls != 0 {
				t.Fatalf("cancelamento anterior à chamada: %v", err)
			}

			if err := db.Model(&second).Update("disabled", true).Error; err != nil {
				t.Fatal(err)
			}
			if err := inventory.ReplaceMCPOAuth(ctx, second.ID, second.Digest, key, token, book(), allow); !errors.Is(err, ErrMCPReviewChanged) || loginCalls != 0 {
				t.Fatalf("instalação desativada abriu o login: chamadas=%d, erro=%v", loginCalls, err)
			}
			if err := db.Model(&second).Update("disabled", false).Error; err != nil {
				t.Fatal(err)
			}

			request = book()
			if err := inventory.ReplaceMCPOAuth(ctx, second.ID, second.Digest, key, token, request, allow); !errors.Is(err, context.Canceled) {
				t.Fatal(err)
			}
			cancelLogin = false
			// A autenticação pode terminar depois da expiração da admissão. O cofre e
			// o cadastro anterior continuam utilizáveis se o commit for recusado.
			expired := errors.New("admissão expirada")
			if err := inventory.ReplaceMCPOAuth(ctx, second.ID, second.Digest, key, token, book(), func(tx *gorm.DB, commit func() error) error {
				if tx == nil {
					return commit()
				}
				return expired
			}); !errors.Is(err, expired) {
				t.Fatal(err)
			}

			if err := inventory.ReplaceMCPOAuth(ctx, second.ID, second.Digest, key, token, book(), allow); err != nil {
				t.Fatal(err)
			}
			all, err := mcp.NewDBRepository(db).ListServers(ctx)
			if err != nil || len(all) != 1 || all[0].ID != original.ID || all[0].URL != newURL || all[0].OAuthAuthorizationID == old.ID {
				t.Fatalf("cadastro após troca: %v %v", all, err)
			}
			if _, err := store.Load(ctx, old.ID); err == nil {
				t.Fatal("autorização anterior ainda disponível")
			}
			newGrant, err := store.Load(ctx, all[0].OAuthAuthorizationID)
			if err != nil || newGrant.Tokens.Access != "new-secret" {
				t.Fatalf("nova autorização indisponível: %v", err)
			}
		})
	}
}
