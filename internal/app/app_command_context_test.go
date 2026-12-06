package app

import (
	"assistente/internal/testutil/workspacefixture"
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"assistente/controllers"
	"assistente/internal/auth"
	"assistente/internal/commandcatalog"
	"assistente/internal/commandcontext"
	"assistente/internal/commandforeground"
	"assistente/internal/configdir"
	"assistente/internal/core/ports"
	"assistente/internal/database"
	"assistente/internal/profiles"
	"assistente/internal/workspace"
	"github.com/google/uuid"
	"slices"
)

func bindTestConversationProfile(t *testing.T, manager *workspace.Manager, owner, tabID, slug string) string {
	t.Helper()
	if err := database.DB().AutoMigrate(&database.Conversation{}); err != nil {
		t.Fatal(err)
	}
	conversation := database.Conversation{UserID: owner, Channel: "wails", ProfileSlug: slug}
	if err := database.DB().Create(&conversation).Error; err != nil {
		t.Fatal(err)
	}
	if err := manager.UpdateTab(tabID, map[string]any{"conversation_id": conversation.ID}); err != nil {
		t.Fatal(err)
	}
	return conversation.ID
}

func newCommandWorkspaceProviderFixture(t *testing.T) (*App, auth.LocalSessionPrincipal, *workspace.Manager, string) {
	t.Helper()

	root := t.TempDir()
	t.Setenv("HOME", root)
	t.Setenv("USERPROFILE", root)
	t.Chdir(root)
	configdir.ResetForTests()
	t.Cleanup(configdir.ResetForTests)

	manager := workspacefixture.New(t, filepath.Join(root, "assistente-home"))
	if err := manager.Initialize(filepath.Join(root, "workspace")); err != nil {
		t.Fatalf("Initialize workspace fixture: %v", err)
	}
	manager.SetDefaultProfile("workspace-profile")
	if err := manager.AddTab(workspace.Tab{
		ID:   "tab-real",
		Type: workspace.TabTypeEditor,
		State: map[string]any{
			"version": float64(1),
		},
	}); err != nil {
		t.Fatalf("AddTab fixture: %v", err)
	}
	managerSnapshot, err := manager.CommandSnapshot()
	if err != nil {
		t.Fatalf("CommandSnapshot fixture: %v", err)
	}

	principal := auth.LocalSessionPrincipal{
		UserID:    uuid.Must(uuid.NewV7()).String(),
		SessionID: uuid.Must(uuid.NewV7()).String(),
	}
	setupAuthAppTestDB(t)
	bindTestConversationProfile(t, manager, principal.UserID, "tab-real", "tab-profile")
	app := &App{workspaceMgr: manager}
	app.setCurrentUserID(principal.UserID)
	app.setCurrentAuthUser(&AuthUser{UserID: principal.UserID, SessionID: principal.SessionID})
	return app, principal, manager, managerSnapshot.WorkspaceID
}

func commandWorkspaceScope(principal auth.LocalSessionPrincipal, workspaceID string) commandcontext.Scope {
	return commandcontext.Scope{
		UserID:        principal.UserID,
		AuthContextID: principal.SessionID,
		WorkspaceID:   &workspaceID,
	}
}

func commandFactPolicy(provider, fact string) commandcatalog.ContextPolicy {
	return commandcatalog.ContextPolicy{Facts: []commandcatalog.ContextFact{{
		Provider: provider,
		Fact:     fact,
		Mode:     commandcatalog.ExactVersion,
	}}}
}

type commandForegroundReaderFixture struct {
	snapshot commandforeground.Snapshot
	err      error
}

func (r commandForegroundReaderFixture) Capture(context.Context) (commandforeground.Snapshot, error) {
	return r.snapshot, r.err
}

func TestCommandWorkspaceProviderCapturaManagerRealEProfileSemSurfaceInferida(t *testing.T) {
	app, principal, manager, workspaceID := newCommandWorkspaceProviderFixture(t)
	provider, err := app.newCommandWorkspaceProvider(principal)
	if err != nil {
		t.Fatalf("newCommandWorkspaceProvider: %v", err)
	}
	scope := commandWorkspaceScope(principal, workspaceID)

	want, err := manager.CommandSnapshot()
	if err != nil {
		t.Fatalf("snapshot esperado: %v", err)
	}
	for _, fact := range []string{"workspace", "active_tab", "profile"} {
		owned, err := provider.Snapshot(context.Background(), scope, fact)
		if err != nil {
			t.Fatalf("Snapshot(%q): %v", fact, err)
		}
		if owned.Owner.UserID != principal.UserID || owned.Owner.AuthContextID != principal.SessionID || owned.Owner.WorkspaceID == nil || *owned.Owner.WorkspaceID != workspaceID {
			t.Fatalf("owner incorreto para %q: %#v", fact, owned.Owner)
		}
		if owned.Snapshot.Version != want.Version || owned.Snapshot.Version == "" || owned.Snapshot.CapturedAt.IsZero() {
			t.Fatalf("snapshot real incorreto para %q: %#v, want version %q", fact, owned.Snapshot, want.Version)
		}
	}

	encoded, err := json.Marshal(want)
	if err != nil {
		t.Fatalf("json do snapshot: %v", err)
	}
	if strings.Contains(string(encoded), "surface_id") || strings.Contains(string(encoded), "surface_snapshot_version") {
		t.Fatalf("snapshot do workspace inferiu identidade de surface: %s", encoded)
	}

	if err := manager.UpdateTab("tab-real", map[string]any{
		"state": map[string]any{"version": float64(2)},
	}); err != nil {
		t.Fatalf("UpdateTab fixture: %v", err)
	}
	updated, err := provider.Snapshot(context.Background(), scope, "active_tab")
	if err != nil {
		t.Fatalf("Snapshot após atualização da aba: %v", err)
	}
	if updated.Snapshot.Version == want.Version {
		t.Fatal("provider não observou a versão real atualizada da aba")
	}
	if err := manager.ChangeConversationProfile("tab-real", want.Tab.ConversationID, func() error {
		return database.NewConversationRepository(database.DB()).SetConversationProfile(database.WithUserID(context.Background(), principal.UserID), want.Tab.ConversationID, "updated")
	}); err != nil {
		t.Fatalf("UpdateTab profile fixture: %v", err)
	}
	profileUpdated, err := provider.Snapshot(context.Background(), scope, "profile")
	if err != nil {
		t.Fatalf("Snapshot após atualização do profile da aba: %v", err)
	}
	if profileUpdated.Snapshot.Version == updated.Snapshot.Version {
		t.Fatal("provider não observou a versão realizada do profile da aba")
	}
}

func TestConversationProfileControllerCommitsBeforePublishing(t *testing.T) {
	_, principal, manager, _ := newCommandWorkspaceProviderFixture(t)
	ctx := database.WithUserID(t.Context(), principal.UserID)
	snapshot := func() workspace.CommandSnapshot {
		value, err := manager.CommandSnapshot()
		if err != nil {
			t.Fatal(err)
		}
		return value
	}
	id := snapshot().Tab.ConversationID
	profileMgr := profiles.NewManager()
	makeProfile := func(name string) string {
		profile := profiles.DefaultProfile()
		profile.Name = name
		slug, err := profileMgr.Create(profile)
		if err != nil {
			t.Fatal(err)
		}
		return slug
	}
	first, second := makeProfile("Primeiro"), makeProfile("Segundo")
	db := database.DB()
	if err := db.Exec("CREATE TABLE profile_test_writes (slug TEXT)").Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Exec("CREATE TRIGGER profile_test_write AFTER UPDATE OF profile_slug ON conversations BEGIN INSERT INTO profile_test_writes VALUES (NEW.profile_slug); END").Error; err != nil {
		t.Fatal(err)
	}
	events := make(chan ports.ConversationProfileChangedEvent, 8)
	publishing := make(chan struct{})
	release := make(chan struct{})
	controller := controllers.NewProfilesController(controllers.ProfilesControllerConfig{
		ProfileMgr: profileMgr, ChangeConversationProfile: manager.ChangeConversationProfile,
		Emitter: globalJobTestEmitter(func(name string, event any) {
			if name == "conversation:profile_changed" {
				changed := event.(ports.ConversationProfileChangedEvent)
				if changed.ProfileSlug == first {
					close(publishing)
					<-release
				}
				events <- changed
			}
		}),
	})
	done := make(chan error, 2)
	go func() { done <- controller.SetConversationProfile(ctx, "tab-real", id, first) }()
	select {
	case <-publishing:
	case err := <-done:
		t.Fatalf("primeira troca terminou sem publicar: %v", err)
	}
	started := make(chan struct{})
	go func() { close(started); done <- controller.SetConversationProfile(ctx, "tab-real", id, second) }()
	<-started
	select {
	case err := <-done:
		close(release)
		t.Fatalf("segunda troca ultrapassou a primeira publicação: %v", err)
	case <-time.After(100 * time.Millisecond):
	}
	close(release)
	for range 2 {
		if err := <-done; err != nil {
			t.Fatal(err)
		}
	}
	var writes []string
	if err := db.Table("profile_test_writes").Order("rowid").Pluck("slug", &writes).Error; err != nil {
		t.Fatal(err)
	}
	if len(writes) != 2 || len(events) != 2 {
		t.Fatalf("gravações=%v eventos=%d", writes, len(events))
	}
	for _, slug := range writes {
		if event := <-events; event.ProfileSlug != slug || event.ConversationID != id || !event.FromTool {
			t.Fatalf("ordem das gravações %v, evento %+v", writes, event)
		}
	}
	version := snapshot().Version
	if err := controller.SetConversationProfile(ctx, "tab-real", id, writes[1]); err != nil {
		t.Fatal(err)
	}
	if snapshot().Version != version || len(events) != 0 {
		t.Fatal("seleção repetida publicou mudança")
	}
	if err := db.Exec("CREATE TRIGGER profile_test_fail BEFORE UPDATE OF profile_slug ON conversations BEGIN SELECT RAISE(ABORT,'falha de teste'); END").Error; err != nil {
		t.Fatal(err)
	}
	if err := controller.SetConversationProfile(ctx, "tab-real", id, writes[0]); err == nil {
		t.Fatal("gravação deveria falhar")
	}
	if snapshot().Version != version || len(events) != 0 {
		t.Fatal("gravação recusada publicou mudança")
	}
	if err := db.Exec("DROP TRIGGER profile_test_fail").Error; err != nil {
		t.Fatal(err)
	}
	bindTestConversationProfile(t, manager, principal.UserID, "tab-real", "")
	version = snapshot().Version
	if err := controller.SetConversationProfile(ctx, "tab-real", id, writes[0]); err == nil {
		t.Fatal("aba já pertence a outra conversa")
	}
	if snapshot().Version != version || len(events) != 0 {
		t.Fatal("vínculo antigo publicou mudança")
	}
	var after []string
	if err := db.Table("profile_test_writes").Order("rowid").Pluck("slug", &after).Error; err != nil || !slices.Equal(writes, after) {
		t.Fatal(after, err)
	}
}

func TestCommandWorkspaceProviderRejeitaWorkspaceDivergenteEFatoDesconhecido(t *testing.T) {
	app, principal, manager, workspaceID := newCommandWorkspaceProviderFixture(t)
	provider, err := app.newCommandWorkspaceProvider(principal)
	if err != nil {
		t.Fatal(err)
	}

	otherWorkspaceID := "ws-outro-opaco"
	scope := commandWorkspaceScope(principal, otherWorkspaceID)
	if _, err := provider.Snapshot(context.Background(), scope, "workspace"); !errors.Is(err, commandcontext.ErrOwnerMismatch) {
		t.Fatalf("workspace divergente aceito: %v", err)
	}

	scope = commandWorkspaceScope(principal, workspaceID)
	if _, err := provider.Snapshot(context.Background(), scope, "surface"); !errors.Is(err, commandcontext.ErrProviderUnavailable) {
		t.Fatalf("fato desconhecido aceito: %v", err)
	}
	if _, err := provider.Snapshot(context.Background(), scope, "workspace"); err != nil {
		t.Fatalf("workspace correto rejeitado após mismatch: %v", err)
	}

	other, err := workspacefixture.Create(t, manager, "workspace alternativo", t.TempDir())
	if err != nil {
		t.Fatalf("Create workspace alternativo: %v", err)
	}
	if _, err := manager.Switch(other.ID); err != nil {
		t.Fatalf("Switch workspace alternativo: %v", err)
	}
	if _, err := provider.Snapshot(context.Background(), scope, "workspace"); !errors.Is(err, commandcontext.ErrOwnerMismatch) {
		t.Fatalf("workspace ativo divergente aceito: %v", err)
	}
	otherScope := commandWorkspaceScope(principal, other.ID)
	if _, err := provider.Snapshot(context.Background(), otherScope, "workspace"); err != nil {
		t.Fatalf("workspace ativo correto após Switch rejeitado: %v", err)
	}
}

func TestCommandWorkspaceProviderRejeitaLogoutETrocaDeSessao(t *testing.T) {
	app, principal, _, workspaceID := newCommandWorkspaceProviderFixture(t)
	provider, err := app.newCommandWorkspaceProvider(principal)
	if err != nil {
		t.Fatal(err)
	}
	scope := commandWorkspaceScope(principal, workspaceID)

	app.setCurrentAuthUser(nil)
	if _, err := provider.Snapshot(context.Background(), scope, "workspace"); !errors.Is(err, commandcontext.ErrOwnerMismatch) {
		t.Fatalf("provider continuou ativo após logout: %v", err)
	}

	app.setCurrentAuthUser(&AuthUser{UserID: principal.UserID, SessionID: uuid.Must(uuid.NewV7()).String()})
	if _, err := provider.Snapshot(context.Background(), scope, "workspace"); !errors.Is(err, commandcontext.ErrOwnerMismatch) {
		t.Fatalf("provider aceitou sessão trocada: %v", err)
	}

	app.setCurrentAuthUser(&AuthUser{UserID: principal.UserID, SessionID: principal.SessionID})
	foreignUser := uuid.Must(uuid.NewV7()).String()
	app.setCurrentUserID(foreignUser)
	if _, err := provider.Snapshot(context.Background(), scope, "workspace"); !errors.Is(err, commandcontext.ErrOwnerMismatch) {
		t.Fatalf("provider aceitou currentUserID divergente: %v", err)
	}
}

func TestCommandWorkspaceProviderValidaPrincipalEscopoEContexto(t *testing.T) {
	app, principal, _, workspaceID := newCommandWorkspaceProviderFixture(t)
	if _, err := app.newCommandWorkspaceProvider(auth.LocalSessionPrincipal{UserID: "user-opaco", SessionID: "session"}); !errors.Is(err, commandcontext.ErrOwnerMismatch) {
		t.Fatalf("principal inválido aceito: %v", err)
	}

	provider, err := app.newCommandWorkspaceProvider(principal)
	if err != nil {
		t.Fatal(err)
	}
	foreignUser := uuid.Must(uuid.NewV7()).String()
	foreignScope := commandcontext.Scope{UserID: foreignUser, AuthContextID: principal.SessionID, WorkspaceID: &workspaceID}
	if _, err := provider.Snapshot(context.Background(), foreignScope, "workspace"); !errors.Is(err, commandcontext.ErrOwnerMismatch) {
		t.Fatalf("usuário divergente aceito: %v", err)
	}
	if _, err := provider.Snapshot(context.Background(), commandWorkspaceScope(principal, workspaceID), "workspace"); err != nil {
		t.Fatalf("escopo correto rejeitado: %v", err)
	}
	if _, err := provider.Snapshot(nil, commandWorkspaceScope(principal, workspaceID), "workspace"); !errors.Is(err, commandcontext.ErrProviderUnavailable) { //nolint:staticcheck // nil é intencional: confirma rejeição fail-closed de contexto ausente.
		t.Fatalf("contexto nil não rejeitado: %v", err)
	}
}

func TestNewCommandFactBusRegistraSomenteProvidersBackend(t *testing.T) {
	app, principal, _, workspaceID := newCommandWorkspaceProviderFixture(t)
	bus, err := app.newCommandFactBus(principal)
	if err != nil {
		t.Fatalf("newCommandFactBus: %v", err)
	}

	workspaceScope := commandWorkspaceScope(principal, workspaceID)
	for _, tc := range []struct {
		provider string
		fact     string
	}{
		{provider: "workspace", fact: "workspace"},
		{provider: "workspace", fact: "active_tab"},
		{provider: "workspace", fact: "profile"},
		{provider: "profile", fact: "profile"},
	} {
		proof, err := bus.Capture(context.Background(), workspaceScope, commandFactPolicy(tc.provider, tc.fact))
		if err != nil {
			t.Fatalf("fact backend %s/%s indisponível: %v", tc.provider, tc.fact, err)
		}
		if proof.ContextVersion() == "" {
			t.Fatalf("fact backend %s/%s não devolveu versão", tc.provider, tc.fact)
		}
	}
	combined := commandcatalog.ContextPolicy{Facts: []commandcatalog.ContextFact{
		{Provider: "workspace", Fact: "active_tab", Mode: commandcatalog.ExactVersion},
		{Provider: "foreground", Fact: "foreground", Mode: commandcatalog.ExactVersion},
	}}
	if _, err := bus.Capture(context.Background(), workspaceScope, combined); err != nil && !errors.Is(err, commandcontext.ErrProviderUnavailable) {
		t.Fatalf("facts workspace + foreground não compuseram: %v", err)
	}

	foregroundScope := commandcontext.Scope{UserID: principal.UserID, AuthContextID: principal.SessionID}
	foregroundProof, err := bus.Capture(context.Background(), foregroundScope, commandFactPolicy("foreground", "foreground"))
	if err != nil && !errors.Is(err, commandcontext.ErrProviderUnavailable) {
		t.Fatalf("foreground retornou erro não relacionado à disponibilidade: %v", err)
	}
	if err == nil && foregroundProof.ContextVersion() == "" {
		t.Fatal("foreground real não devolveu versão")
	}

	for _, provider := range []string{"surface", "dialog", "focus", "window", "window_ui"} {
		_, err := bus.Capture(context.Background(), workspaceScope, commandFactPolicy(provider, provider))
		if !errors.Is(err, commandcontext.ErrMissingSnapshot) {
			t.Fatalf("fato visual %q foi exposto ao FactBus ou erro incorreto: %v", provider, err)
		}
	}
}

func TestNewCommandFactBusProfileRejeitaLogoutSessaoSubstituidaETrocaWorkspace(t *testing.T) {
	app, principal, manager, workspaceID := newCommandWorkspaceProviderFixture(t)
	bus, err := app.newCommandFactBus(principal)
	if err != nil {
		t.Fatalf("newCommandFactBus: %v", err)
	}
	scope := commandWorkspaceScope(principal, workspaceID)
	policy := commandFactPolicy("profile", "profile")
	if _, err := bus.Capture(context.Background(), scope, policy); err != nil {
		t.Fatalf("profile backend inicial indisponível: %v", err)
	}

	app.setCurrentAuthUser(nil)
	if _, err := bus.Capture(context.Background(), scope, policy); !errors.Is(err, commandcontext.ErrProviderUnavailable) {
		t.Fatalf("profile aceitou logout: %v", err)
	}

	app.setCurrentAuthUser(&AuthUser{UserID: principal.UserID, SessionID: uuid.Must(uuid.NewV7()).String()})
	if _, err := bus.Capture(context.Background(), scope, policy); !errors.Is(err, commandcontext.ErrProviderUnavailable) {
		t.Fatalf("profile aceitou sessão substituída: %v", err)
	}

	app.setCurrentAuthUser(&AuthUser{UserID: principal.UserID, SessionID: principal.SessionID})
	other, err := workspacefixture.Create(t, manager, "workspace alternativo", t.TempDir())
	if err != nil {
		t.Fatalf("Create workspace alternativo: %v", err)
	}
	if _, err := manager.Switch(other.ID); err != nil {
		t.Fatalf("Switch workspace alternativo: %v", err)
	}
	if _, err := bus.Capture(context.Background(), scope, policy); !errors.Is(err, commandcontext.ErrProviderUnavailable) {
		t.Fatalf("profile aceitou workspace substituído: %v", err)
	}
}

func TestCommandForegroundProviderUsaCapturedAtNativoEGuardaSessao(t *testing.T) {
	app, principal, _, _ := newCommandWorkspaceProviderFixture(t)
	capturedAt := time.Date(2026, time.September, 14, 12, 34, 56, 789, time.UTC)
	provider := &commandForegroundProvider{
		app: app,
		reader: commandForegroundReaderFixture{snapshot: commandforeground.Snapshot{
			Version:    "foreground-version-real",
			CapturedAt: capturedAt,
		}},
		scopeBind: commandForegroundScopeBind(principal),
	}
	globalScope := commandcontext.Scope{UserID: principal.UserID, AuthContextID: principal.SessionID}

	owned, err := provider.Snapshot(context.Background(), globalScope, "foreground")
	if err != nil {
		t.Fatalf("foreground snapshot: %v", err)
	}
	if owned.Snapshot.Version != "foreground-version-real" || !owned.Snapshot.CapturedAt.Equal(capturedAt) {
		t.Fatalf("wrapper alterou observação nativa: %#v", owned.Snapshot)
	}
	if _, err := provider.Snapshot(context.Background(), globalScope, "surface"); !errors.Is(err, commandcontext.ErrProviderUnavailable) {
		t.Fatalf("fact foreground aceitou nome indevido: %v", err)
	}
	workspaceID := "ws-foreground-opaco"
	workspaceOwned, err := provider.Snapshot(context.Background(), commandWorkspaceScope(principal, workspaceID), "foreground")
	if err != nil {
		t.Fatalf("foreground não compôs com scope de workspace: %v", err)
	}
	if workspaceOwned.Owner.WorkspaceID == nil || *workspaceOwned.Owner.WorkspaceID != workspaceID {
		t.Fatalf("foreground não preservou ownership do escopo recebido: %#v", workspaceOwned.Owner)
	}

	app.setCurrentAuthUser(nil)
	if _, err := provider.Snapshot(context.Background(), globalScope, "foreground"); !errors.Is(err, commandcontext.ErrOwnerMismatch) {
		t.Fatalf("foreground continuou ativo após logout: %v", err)
	}
	app.setCurrentAuthUser(&AuthUser{UserID: principal.UserID, SessionID: uuid.Must(uuid.NewV7()).String()})
	if _, err := provider.Snapshot(context.Background(), globalScope, "foreground"); !errors.Is(err, commandcontext.ErrOwnerMismatch) {
		t.Fatalf("foreground aceitou sessão trocada: %v", err)
	}
}

func TestConversationProfileRetriesTransientWriterBeforePublishing(t *testing.T) {
	_, principal, manager, _ := newCommandWorkspaceProviderFixture(t)
	ctx := database.WithUserID(t.Context(), principal.UserID)
	snap, err := manager.CommandSnapshot()
	if err != nil {
		t.Fatal(err)
	}
	pm := profiles.NewManager()
	profile := profiles.DefaultProfile()
	profile.Name = "Perfil da rodada"
	slug, err := pm.Create(profile)
	if err != nil {
		t.Fatal(err)
	}
	pool, err := database.DB().DB()
	if err != nil {
		t.Fatal(err)
	}
	pool.SetMaxOpenConns(2)
	writer, err := pool.Conn(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = writer.Close() }()
	if _, err := writer.ExecContext(ctx, "BEGIN IMMEDIATE"); err != nil {
		t.Fatal(err)
	}
	defer func() { _, _ = writer.ExecContext(ctx, "ROLLBACK") }()
	attempts, events := 0, 0
	ctrl := controllers.NewProfilesController(controllers.ProfilesControllerConfig{
		ProfileMgr: pm, ChangeConversationProfile: func(tab, id string, persist func() error) error {
			attempts++
			err := manager.ChangeConversationProfile(tab, id, persist)
			if attempts == 1 {
				if !database.IsSQLiteBusyError(err) {
					t.Fatalf("primeira tentativa: %v", err)
				}
				if _, releaseErr := writer.ExecContext(ctx, "COMMIT"); releaseErr != nil {
					t.Fatal(releaseErr)
				}
			}
			return err
		},
		Emitter: globalJobTestEmitter(func(name string, event any) {
			if name == "conversation:profile_changed" {
				events++
			}
		}),
	})
	if err := ctrl.SetConversationProfile(ctx, "", snap.Tab.ConversationID, slug); err != nil {
		t.Fatal(err)
	}
	if attempts != 2 || events != 1 {
		t.Fatalf("tentativas=%d eventos=%d", attempts, events)
	}
}
