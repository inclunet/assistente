package mcp

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"reflect"
	"strings"
	"testing"
	"time"

	"assistente/internal/database"
	"assistente/internal/userctx"
	mcpsdk "github.com/modelcontextprotocol/go-sdk/mcp"
	"gorm.io/gorm"
)

type packagedListRepo struct {
	Repository
	list func(context.Context) ([]ServerConfig, error)
	log  func(*MCPServerLog)
}

func (r packagedListRepo) LogEvent(_ context.Context, entry *MCPServerLog) error {
	r.log(entry)
	return nil
}

func (r packagedListRepo) ListServers(ctx context.Context) ([]ServerConfig, error) {
	return r.list(ctx)
}

func TestPackagedReloadDiscardsSnapshotAfterSessionChange(t *testing.T) {
	alice := userctx.WithSessionID(database.WithUserID(context.Background(), "alice"), "first")
	for _, tc := range []struct {
		name string
		next context.Context
	}{
		{"other account", userctx.WithSessionID(database.WithUserID(context.Background(), "bob"), "second")},
		{"different session of same account", userctx.WithSessionID(alice, "second")},
		{"signed out", context.Background()},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var events int
			m := NewManager(nil, nil, func(event string, _ any) {
				if event == "mcp:config_changed" {
					events++
				}
			})
			t.Cleanup(m.CloseAll)
			current := alice
			m.SetAuthContextProvider(func() context.Context { return current })
			const old = "plugin-retiring"
			m.servers[old] = &ServerStatus{ID: "installed", Slug: old, Status: StatusDisconnected, Config: ServerConfig{UserID: "alice", Slug: old}}
			m.SetRepository(packagedListRepo{list: func(context.Context) ([]ServerConfig, error) {
				current = tc.next
				return []ServerConfig{{UserID: "alice", Slug: "plugin-new", ID: "new"}}, nil
			}})
			if err := m.ReloadPackagedConfigs(alice); !errors.Is(err, database.ErrUserScopeRequired) {
				t.Fatalf("expected expired scope, got %v", err)
			}
			if len(m.servers) != 1 || m.servers[old] == nil || events != 0 {
				t.Fatalf("stale reload modified runtime: servers=%v, events=%d", m.servers, events)
			}
		})
	}
}

func TestPackagedRetirementBlocksWaitingConnect(t *testing.T) {
	const slug = "plugin-retiring"
	const id = "first"
	alice := database.WithUserID(context.Background(), "alice")
	inCleanup, release := make(chan struct{}), make(chan struct{})
	m := NewManager(nil, nil, func(event string, _ any) {
		if event == "mcp:server_disconnected" {
			close(inCleanup)
			<-release
		}
	})
	t.Cleanup(m.CloseAll)
	m.SetAuthContextProvider(func() context.Context { return alice })
	m.servers[slug] = &ServerStatus{ID: id, Slug: slug, Status: StatusConnected, Config: ServerConfig{ID: id, UserID: "alice", Slug: slug, Enabled: true}}
	m.connections[slug] = &serverConnection{}
	original := m.observeReloadLocked(slug, m.servers[slug])
	retired := make(chan error, 1)
	go func() {
		_, err := m.disconnectWithRecoveryForAttemptAndOwner(slug, false, true, 0, nil, nil, &original)
		retired <- err
	}()
	<-inCleanup
	wait := &contextDoneObserved{Context: alice, observed: make(chan struct{})}
	connected := make(chan error, 1)
	go func() { connected <- m.connectWithContextForRetry(wait, slug, 0, false) }()
	select {
	case <-wait.observed:
	case <-time.After(time.Second):
		close(release)
		t.Fatal("a conexão não aguardou a limpeza do servidor")
	}
	close(release)
	if err := <-retired; err != nil {
		t.Fatal(err)
	}
	if err := <-connected; err == nil || !strings.Contains(err.Error(), "não encontrado") {
		t.Fatalf("a conexão pendente reencontrou o servidor retirado: %v", err)
	}
}

func TestPackagedReloadReconcilesReusedSlugByServerID(t *testing.T) {
	const slug = "plugin-same-slug"
	alice := database.WithUserID(context.Background(), "alice")
	for _, tc := range []struct {
		name, concurrentID, wantID string
	}{
		{"replaces the old database identity", "", "B"},
		{"keeps the new native identity", "C", "C"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := NewManager(nil, nil, nil)
			t.Cleanup(m.CloseAll)
			m.SetAuthContextProvider(func() context.Context { return alice })
			config := func(id string) ServerConfig {
				return ServerConfig{ID: id, UserID: "alice", Slug: slug, URL: "https://example.org/" + id}
			}
			setRuntime := func(id string) {
				m.mu.Lock()
				defer m.mu.Unlock()
				m.servers[slug] = &ServerStatus{ID: id, Slug: slug, Status: StatusDisconnected, Config: config(id)}
			}
			setRuntime("A")
			m.SetRepository(packagedListRepo{list: func(context.Context) ([]ServerConfig, error) {
				if tc.concurrentID != "" {
					setRuntime(tc.concurrentID)
				}
				return []ServerConfig{config("B")}, nil
			}})
			if err := m.ReloadPackagedConfigs(alice); err != nil {
				t.Fatal(err)
			}
			got := m.servers[slug]
			if got == nil || got.ID != tc.wantID || got.Config.URL != config(tc.wantID).URL {
				t.Fatalf("expected identity %s with its own endpoint; got %+v", tc.wantID, got)
			}
		})
	}
}

func TestPackagedReloadDiscardsReplacementDeletedDuringCleanup(t *testing.T) {
	const slug = "plugin-shared"
	alice := database.WithUserID(context.Background(), "alice")
	replacementExists := true
	m := NewManager(nil, nil, func(event string, _ any) {
		if event == "mcp:server_disconnected" {
			replacementExists = false
		}
	})
	t.Cleanup(m.CloseAll)
	m.SetAuthContextProvider(func() context.Context { return alice })
	a := ServerConfig{Slug: slug, ID: "A", UserID: "alice", Enabled: true}
	m.servers[slug] = &ServerStatus{ID: a.ID, Slug: slug, Config: a, Status: StatusConnected}
	m.connections[slug] = &serverConnection{}
	m.SetRepository(packagedListRepo{
		list: func(context.Context) ([]ServerConfig, error) {
			if replacementExists {
				return []ServerConfig{{Slug: slug, ID: "B", UserID: "alice"}}, nil
			}
			return nil, nil
		},
		log: func(entry *MCPServerLog) { t.Errorf("retirement attributed an event by slug: %+v", entry) },
	})
	if err := m.ReloadPackagedConfigs(alice); err != nil {
		t.Fatal(err)
	}
	if replacementExists || len(m.servers) != 0 {
		t.Fatalf("replacement resurrected: %+v", m.servers)
	}
}

func TestPackagedReloadPreservesConcurrentEditOfSameServer(t *testing.T) {
	const slug = "plugin-edited"
	alice := database.WithUserID(context.Background(), "alice")
	m := NewManager(nil, nil, nil)
	t.Cleanup(m.CloseAll)
	m.SetAuthContextProvider(func() context.Context { return alice })
	original := ServerConfig{Slug: slug, ID: "A", UserID: "alice", URL: "https://example.org/original"}
	m.servers[slug] = &ServerStatus{ID: original.ID, Slug: slug, Config: original, Status: StatusDisconnected}
	const newerURL = "https://example.org/current"
	m.SetRepository(packagedListRepo{list: func(context.Context) ([]ServerConfig, error) {
		stale := original
		stale.URL = "https://example.org/stale"
		m.mu.Lock()
		m.servers[slug].Config.URL = newerURL
		m.mu.Unlock()
		return []ServerConfig{stale}, nil
	}})
	if err := m.ReloadPackagedConfigs(alice); err != nil {
		t.Fatal(err)
	}
	if got := m.servers[slug]; got == nil || got.Config.URL != newerURL {
		t.Fatalf("concurrent edit lost: %+v", got)
	}
}

type missingRegistrationCatalog struct{ recordingUnavailableCatalog }

func (*missingRegistrationCatalog) MarkServerToolsUnavailable(context.Context, string, []string, string) (int, error) {
	return 0, gorm.ErrRecordNotFound
}

func TestPackagedRetirementAlreadyDetachedCatalog(t *testing.T) {
	var logs bytes.Buffer
	previous := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logs, nil)))
	t.Cleanup(func() { slog.SetDefault(previous) })
	m := NewManager(nil, nil, nil)
	m.SetCatalog(&missingRegistrationCatalog{})
	ctx := database.WithUserID(context.Background(), "owner")
	m.markServerToolsUnavailableByID(ctx, "removed", "server disconnected", true)
	if logs.Len() != 0 {
		t.Fatalf("unexpected diagnostic after removal: %s", logs.String())
	}
	m.markServerToolsUnavailableByID(ctx, "live", "server disconnected", false)
	if !strings.Contains(logs.String(), "level=ERROR") {
		t.Fatalf("missing diagnostic for live registration: %s", logs.String())
	}
}

func TestLoadConfigsRetiresOnlyChangedConnections(t *testing.T) {
	alice := database.WithUserID(context.Background(), "alice")
	m := NewManager(nil, nil, nil)
	t.Cleanup(m.CloseAll)
	m.SetAuthContextProvider(func() context.Context { return alice })
	active := make(map[string]context.Context)
	var persisted []ServerConfig
	for _, slug := range []string{"plugin-replaced", "native-updated", "unchanged"} {
		cfg := ServerConfig{ID: slug, UserID: "alice", Slug: slug, URL: "https://example.org/old", Name: slug, AuthType: AuthNone, Enabled: true}
		cfg.applyDefaults(slug)
		m.servers[slug] = &ServerStatus{ID: cfg.ID, Slug: slug, Config: cfg, Status: StatusConnected}
		ctx, cancel := context.WithCancel(alice)
		active[slug] = ctx
		m.connections[slug] = &serverConnection{cancelSession: cancel}
		switch slug {
		case "plugin-replaced":
			cfg.ID = "replacement"
		case "native-updated":
			cfg.URL = "https://example.org/new"
		}
		persisted = append(persisted, cfg)
	}
	m.SetRepository(packagedListRepo{
		list: func(context.Context) ([]ServerConfig, error) { return persisted, nil },
		log:  func(*MCPServerLog) {},
	})
	if err := m.LoadConfigs(); err != nil {
		t.Fatal(err)
	}
	for _, cfg := range persisted {
		status := m.servers[cfg.Slug]
		if status == nil || status.ID != cfg.ID || status.Config.URL != cfg.URL {
			t.Fatalf("configuration not loaded: %+v", status)
		}
		preserved := cfg.Slug == "unchanged"
		if (m.connections[cfg.Slug] != nil) != preserved || (active[cfg.Slug].Err() == nil) != preserved || (status.Status == StatusConnected) != preserved {
			t.Errorf("%s: connection=%v, context=%v, status=%v", cfg.Slug, m.connections[cfg.Slug] != nil, active[cfg.Slug].Err(), status.Status)
		}
	}
}

func TestPackagedReloadPublishesOtherChangesAfterSessionCleanupFailure(t *testing.T) {
	ctx := database.WithUserID(context.Background(), "alice")
	var publications int
	m := NewManager(nil, nil, func(event string, _ any) {
		if event == "mcp:config_changed" {
			publications++
		}
	})
	t.Cleanup(m.CloseAll)
	m.SetAuthContextProvider(func() context.Context { return ctx })
	factory := newInMemoryMCPFactory(t, ctx)
	t.Cleanup(factory.close)
	wantErr := errors.New("session ended with a transport failure")
	for _, slug := range []string{"plugin-first", "plugin-second"} {
		cfg := ServerConfig{ID: slug, Slug: slug, UserID: "alice", Enabled: true}
		m.servers[slug] = &ServerStatus{ID: slug, Slug: slug, Config: cfg, Status: StatusConnected}
		conn := &serverConnection{}
		if slug == "plugin-first" {
			transport, err := factory.transport(ctx, slug, cfg)
			if err != nil {
				t.Fatal(err)
			}
			client := mcpsdk.NewClient(&mcpsdk.Implementation{Name: "test", Version: "1"}, nil)
			conn.session, err = client.Connect(ctx, transport, nil)
			if err != nil {
				t.Fatal(err)
			}
			// O watcher já entregou a falha da sessão ao cleanup da conexão.
			done := make(chan error, 1)
			done <- wantErr
			close(done)
			conn.sessionDone = done
		}
		m.connections[slug] = conn
	}
	const added = "plugin-new"
	m.SetRepository(packagedListRepo{list: func(context.Context) ([]ServerConfig, error) {
		return []ServerConfig{{ID: added, Slug: added, UserID: "alice"}}, nil
	}})
	if err := m.ReloadPackagedConfigs(ctx); !errors.Is(err, wantErr) || !strings.Contains(err.Error(), "plugin-first") {
		t.Fatalf("cleanup diagnosis: %v", err)
	}
	if len(m.servers) != 1 || m.servers[added] == nil || len(m.connections) != 0 || publications != 1 {
		t.Fatalf("servers=%v connections=%v publications=%d", m.servers, m.connections, publications)
	}

	published := m.servers[added]
	if err := m.ReloadPackagedConfigs(ctx); err != nil {
		t.Fatalf("repeat reload: %v", err)
	}
	if m.servers[added] != published || len(m.servers) != 1 || publications != 2 {
		t.Fatalf("retry did not preserve the new server: servers=%v publications=%d", m.servers, publications)
	}
}

func TestReloadReviewedTransportPreservesOtherLiveConnection(t *testing.T) {
	ctx := database.WithUserID(t.Context(), "alice")
	m := NewManager(nil, nil, nil)
	t.Cleanup(m.CloseAll)
	m.SetAuthContextProvider(func() context.Context { return ctx })
	old := ServerConfig{ID: "a", Slug: "a", UserID: "alice", Transport: TransportStreamable}
	other := ServerConfig{ID: "b", Slug: "b", UserID: "alice", Transport: TransportStreamable}
	m.servers["a"] = &ServerStatus{ID: "a", Slug: "a", Config: old, Status: StatusDisconnected}
	live := &ServerStatus{ID: "b", Slug: "b", Config: other, Status: StatusConnected}
	m.servers["b"] = live
	old.Transport = TransportSSE
	other.URL = "https://another.example/mcp"
	m.SetRepository(packagedListRepo{list: func(context.Context) ([]ServerConfig, error) { return []ServerConfig{old, other}, nil }, log: func(*MCPServerLog) {}})
	if err := m.ReloadAccountConfigs(ctx, "a"); err != nil {
		t.Fatal(err)
	}
	if m.servers["a"].Config.Transport != TransportSSE || m.servers["b"] != live || live.Status != StatusConnected {
		t.Fatal(m.servers)
	}
}

func TestTargetedReloadReportsOccupiedSlugForRecovery(t *testing.T) {
	ctx := database.WithUserID(t.Context(), "alice")
	m := NewManager(nil, nil, nil)
	t.Cleanup(m.CloseAll)
	m.SetAuthContextProvider(func() context.Context { return ctx })
	old := ServerConfig{ID: "old", UserID: "alice", Slug: "shared", Transport: TransportStreamable}
	next := old
	next.ID = "new"
	next.Transport = TransportSSE
	m.servers[old.Slug] = &ServerStatus{ID: old.ID, Slug: old.Slug, Config: old, Status: StatusDisconnected}
	m.SetRepository(packagedListRepo{list: func(context.Context) ([]ServerConfig, error) { return []ServerConfig{next}, nil }, log: func(*MCPServerLog) {}})
	if err := m.ReloadAccountConfigs(ctx, next.ID); err == nil {
		t.Fatal("colisão de identidade sem aviso")
	}
	if err := m.ReloadAccountConfigs(ctx, ""); err != nil || m.servers[next.Slug].ID != next.ID {
		t.Fatal(m.servers, err)
	}
}

func TestTargetedReloadDetectsReplacementDuringRead(t *testing.T) {
	ctx := database.WithUserID(t.Context(), "alice")
	m := NewManager(nil, nil, nil)
	t.Cleanup(m.CloseAll)
	m.SetAuthContextProvider(func() context.Context { return ctx })
	old := ServerConfig{ID: "first", Slug: "shared", UserID: "alice", Transport: TransportStreamable}
	m.servers[old.Slug] = &ServerStatus{ID: old.ID, Config: old}
	wanted := old
	wanted.Transport = TransportSSE
	concurrent := old
	concurrent.ID = "second"
	m.SetRepository(packagedListRepo{list: func(context.Context) ([]ServerConfig, error) {
		m.mu.Lock()
		m.servers[old.Slug] = &ServerStatus{ID: concurrent.ID, Config: concurrent}
		m.mu.Unlock()
		return []ServerConfig{wanted}, nil
	}, log: func(*MCPServerLog) {}})
	if err := m.ReloadAccountConfigs(ctx, old.ID); err == nil || m.servers[old.Slug].ID != concurrent.ID {
		t.Fatalf("identidade após colisão: %s, erro: %v", m.servers[old.Slug].ID, err)
	}
}

func TestTargetedReloadPublishesLatestReadOfSameServer(t *testing.T) {
	ctx := database.WithUserID(t.Context(), "alice")
	m := NewManager(nil, nil, nil)
	t.Cleanup(m.CloseAll)
	m.SetAuthContextProvider(func() context.Context { return ctx })
	server := ServerConfig{ID: "first", Slug: "shared", UserID: "alice", Transport: TransportStreamable}
	m.servers[server.Slug] = &ServerStatus{ID: server.ID, Slug: server.Slug, Config: server}
	server.Transport = TransportSSE
	reads := 0
	m.SetRepository(packagedListRepo{list: func(context.Context) ([]ServerConfig, error) {
		reads++
		if reads == 2 {
			server.Name = "Atualizado"
		}
		return []ServerConfig{server}, nil
	}, log: func(*MCPServerLog) {}})
	if err := m.ReloadAccountConfigs(ctx, server.ID); err != nil || reads != 2 || m.servers[server.Slug].Config.Name != "Atualizado" {
		t.Fatalf("publicação após %d leituras: %v", reads, err)
	}
}

func TestTargetedReloadRetiresConnectedTransportAfterNativeSave(t *testing.T) {
	ctx := database.WithUserID(t.Context(), "alice")
	m := NewManager(nil, nil, nil)
	t.Cleanup(m.CloseAll)
	m.SetAuthContextProvider(func() context.Context { return ctx })
	old := ServerConfig{ID: "a", Slug: "shared", UserID: "alice", Transport: TransportStreamable}
	next := old
	next.Transport = TransportSSE
	m.servers[old.Slug] = &ServerStatus{ID: old.ID, Slug: old.Slug, Config: old, Status: StatusConnected}
	m.connections[old.Slug] = &serverConnection{origin: originOf(old)}
	reads := 0
	m.SetRepository(packagedListRepo{list: func(context.Context) ([]ServerConfig, error) {
		reads++
		if reads == 1 {
			m.mu.Lock()
			m.publishSavedConfigLocked(next)
			m.mu.Unlock()
		}
		return []ServerConfig{next}, nil
	}, log: func(*MCPServerLog) {}})
	if err := m.ReloadAccountConfigs(ctx, old.ID); err != nil {
		t.Fatal(err)
	}
	if conn := m.connections[old.Slug]; conn != nil || m.servers[old.Slug].Status != StatusDisconnected || m.servers[old.Slug].Config.Transport != TransportSSE {
		t.Fatal("transporte antigo ainda ativo")
	}
}

func TestTargetedReloadCorrectsNextConnectionWithMatchingOpenTransport(t *testing.T) {
	ctx := database.WithUserID(t.Context(), "alice")
	m := NewManager(nil, nil, nil)
	t.Cleanup(m.CloseAll)
	m.SetAuthContextProvider(func() context.Context { return ctx })
	wanted := ServerConfig{ID: "a", Slug: "shared", UserID: "alice", Transport: TransportStreamable}
	stale := wanted
	stale.Transport = TransportSSE
	m.servers[wanted.Slug] = &ServerStatus{ID: stale.ID, Slug: stale.Slug, Config: stale, Status: StatusConnected}
	m.connections[wanted.Slug] = &serverConnection{origin: originOf(wanted)}
	m.SetRepository(packagedListRepo{list: func(context.Context) ([]ServerConfig, error) { return []ServerConfig{wanted}, nil }, log: func(*MCPServerLog) {}})
	if err := m.ReloadAccountConfigs(ctx, wanted.ID); err != nil {
		t.Fatal(err)
	}
	next, err := m.GetConfig(wanted.Slug)
	if err != nil || next.Transport != wanted.Transport || m.connections[wanted.Slug] != nil || m.servers[wanted.Slug].Status != StatusDisconnected {
		t.Fatalf("próxima conexão: %#v, erro %v", next, err)
	}
}

func TestAccountRecoveryKeepsWarningWhenConcurrentEditPreservesOldSocket(t *testing.T) {
	ctx := database.WithUserID(t.Context(), "alice")
	m := NewManager(nil, nil, nil)
	t.Cleanup(m.CloseAll)
	m.SetAuthContextProvider(func() context.Context { return ctx })
	old := ServerConfig{ID: "a", Slug: "shared", UserID: "alice", Transport: TransportStreamable, URL: "https://first.example/mcp"}
	wanted := old
	wanted.Transport = TransportSSE
	edited := wanted
	edited.URL = "https://latest.example/mcp"
	m.servers[old.Slug] = &ServerStatus{ID: old.ID, Slug: old.Slug, Config: old, Status: StatusConnected}
	m.connections[old.Slug] = &serverConnection{origin: originOf(old)}
	reads := 0
	m.SetRepository(packagedListRepo{list: func(context.Context) ([]ServerConfig, error) {
		reads++
		if reads == 1 {
			m.mu.Lock()
			m.publishSavedConfigLocked(edited)
			m.mu.Unlock()
			return []ServerConfig{wanted}, nil
		}
		return []ServerConfig{edited}, nil
	}, log: func(*MCPServerLog) {}})
	if err := m.ReloadAccountConfigs(ctx, ""); err == nil || m.servers[old.Slug].Config.URL != edited.URL {
		t.Fatal("edição concorrente perdida ou recuperação incompleta sem aviso", err)
	}
	if err := m.ReloadAccountConfigs(ctx, ""); err != nil || m.connections[old.Slug] != nil || m.servers[old.Slug].Config.URL != edited.URL {
		t.Fatal("nova leitura não publicou a edição", err)
	}
}

func TestAccountRecoveryChecksStdioLaunchConfiguration(t *testing.T) {
	for _, tc := range []struct {
		name    string
		edit    func(*ServerConfig)
		restart bool
	}{
		{"comando", func(c *ServerConfig) { c.Command = "outro" }, true},
		{"argumentos", func(c *ServerConfig) { c.Args[0], c.Args[1] = c.Args[1], c.Args[0] }, true},
		{"ambiente", func(c *ServerConfig) { c.Env["MODE"] = "novo" }, true},
		{"nome", func(c *ServerConfig) { c.Name = "Novo nome" }, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := database.WithUserID(t.Context(), "alice")
			m := NewManager(nil, nil, nil)
			t.Cleanup(m.CloseAll)
			m.SetAuthContextProvider(func() context.Context { return ctx })
			cfg := ServerConfig{ID: "server", UserID: "alice", Slug: "local", Name: "Local", Transport: TransportStdio, Command: "programa", Args: []string{"a", "b"}, Env: map[string]string{"MODE": "inicial"}}
			m.servers[cfg.Slug] = &ServerStatus{ID: cfg.ID, Slug: cfg.Slug, Config: cfg, Status: StatusConnected}
			live := &serverConnection{origin: originOf(cfg)}
			m.connections[cfg.Slug] = live
			tc.edit(&cfg)
			// Nas trocas de lançamento a edição nativa já foi publicada. A
			// renomeação chega pelo banco, antes da publicação em memória.
			if tc.restart {
				m.publishSavedConfig(cfg)
			}
			m.SetRepository(packagedListRepo{list: func(context.Context) ([]ServerConfig, error) { return []ServerConfig{cfg}, nil }, log: func(*MCPServerLog) {}})
			if err := m.ReloadAccountConfigs(ctx, ""); err != nil {
				t.Fatal(err)
			}
			if tc.restart {
				if m.connections[cfg.Slug] != nil || m.servers[cfg.Slug].Status != StatusDisconnected {
					t.Fatal("conexão anterior permaneceu ativa")
				}
			} else if m.connections[cfg.Slug] != live {
				t.Fatal("edição de nome encerrou a conexão")
			}
			next, err := m.GetConfig(cfg.Slug)
			if err != nil || !reflect.DeepEqual(canonicalReloadConfig(*next), canonicalReloadConfig(cfg)) {
				t.Fatal("configuração da próxima conexão incorreta", err)
			}
		})
	}
}
