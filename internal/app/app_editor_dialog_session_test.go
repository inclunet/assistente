package app

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"assistente/internal/auth"
	"assistente/internal/commandsecurity"
	"assistente/internal/database"
	"assistente/internal/pluginpackage"
	"assistente/internal/plugins"
	"assistente/internal/userctx"
)

const (
	editorDialogTestUser    = "01991f7c-1000-7000-8000-000000000101"
	editorDialogTestSession = "01991f7c-1000-7000-8000-000000000102"
)

func editorDialogSessionApp(t *testing.T) *App {
	t.Helper()
	db := setupAuthAppTestDB(t)
	if err := db.Create(&database.User{UUIDModel: database.UUIDModel{ID: editorDialogTestUser}, Username: "editor-dialog", PasswordHash: "hash", Role: database.UserRoleUser, IsActive: true}).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&database.Session{UUIDModel: database.UUIDModel{ID: editorDialogTestSession}, UserID: editorDialogTestUser, RefreshTokenHash: "editor-dialog-hash", ExpiresAt: time.Now().Add(time.Hour)}).Error; err != nil {
		t.Fatal(err)
	}
	sessions, err := auth.NewSessionService(db, auth.SessionConfig{})
	if err != nil {
		t.Fatal(err)
	}
	a := &App{
		currentUserID: editorDialogTestUser,
		sessionSvc:    sessions,
		currentAuthUser: &AuthUser{
			UserID:    editorDialogTestUser,
			SessionID: editorDialogTestSession,
		},
	}
	return a
}

func TestCaptureEditorDialogSessionRevalidaOwnerESessao(t *testing.T) {
	a := editorDialogSessionApp(t)
	validate, err := a.captureEditorDialogSession(database.WithUserID(context.Background(), editorDialogTestUser))
	if err != nil {
		t.Fatal(err)
	}
	if err := validate(); err != nil {
		t.Fatalf("sessão válida recusada: %v", err)
	}

	a.authMu.Lock()
	a.currentAuthUser = &AuthUser{UserID: editorDialogTestUser, SessionID: "01991f7c-1000-7000-8000-000000000103"}
	a.authMu.Unlock()
	if err := validate(); !errors.Is(err, errEditorDialogSessionStale) && !errors.Is(err, commandsecurity.ErrStaleEpoch) {
		t.Fatalf("troca de sessão aceita: %v", err)
	}
}

func TestCaptureEditorDialogSessionRejectsContextFromPreviousOwner(t *testing.T) {
	a := editorDialogSessionApp(t)
	if validate, err := a.captureEditorDialogSession(database.WithUserID(context.Background(), "previous-owner")); err == nil || validate != nil {
		t.Fatal("contexto de outro usuário aceito")
	}
}

func TestCaptureEditorDialogSessionRejeitaTrocaDeUsuarioELogoutMesmoUsuario(t *testing.T) {
	a := editorDialogSessionApp(t)
	validate, err := a.captureEditorDialogSession(database.WithUserID(context.Background(), editorDialogTestUser))
	if err != nil {
		t.Fatal(err)
	}
	a.authMu.Lock()
	a.currentUserID = "01991f7c-1000-7000-8000-000000000104"
	a.currentAuthUser = &AuthUser{UserID: a.currentUserID, SessionID: "01991f7c-1000-7000-8000-000000000105"}
	a.authMu.Unlock()
	if err := validate(); !errors.Is(err, errEditorDialogSessionStale) && !errors.Is(err, commandsecurity.ErrStaleEpoch) {
		t.Fatalf("troca de usuário aceita: %v", err)
	}

	a = editorDialogSessionApp(t)
	validate, err = a.captureEditorDialogSession(database.WithUserID(context.Background(), editorDialogTestUser))
	if err != nil {
		t.Fatal(err)
	}
	a.setCurrentUserID("")
	a.setCurrentAuthUser(nil)
	if err := validate(); !errors.Is(err, errEditorDialogSessionStale) && !errors.Is(err, commandsecurity.ErrStaleEpoch) {
		t.Fatalf("logout aceito: %v", err)
	}
}

func TestCaptureEditorDialogSessionRejeitaRevogacaoDoEpoch(t *testing.T) {
	a := editorDialogSessionApp(t)
	validate, err := a.captureEditorDialogSession(database.WithUserID(context.Background(), editorDialogTestUser))
	if err != nil {
		t.Fatal(err)
	}
	epochs, err := a.commandSecurityService()
	if err != nil {
		t.Fatal(err)
	}
	if err := epochs.InvalidateSession(context.Background(), editorDialogTestUser, editorDialogTestSession); err != nil {
		t.Fatal(err)
	}
	if err := validate(); !errors.Is(err, commandsecurity.ErrStaleEpoch) {
		t.Fatalf("epoch revogado aceito: %v", err)
	}
}

func TestPluginInstallWithSingleConnection(t *testing.T) {
	a := editorDialogSessionApp(t)
	db := database.DB()
	pool, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	pool.SetMaxOpenConns(1)
	ctx := database.WithUserID(t.Context(), editorDialogTestUser)
	admit, err := a.captureDialogAdmission(ctx)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "plugin.json"), []byte(`{"$schema":"`+pluginpackage.ManifestSchema+`","name":"single"}`), 0600); err != nil {
		t.Fatal(err)
	}
	snapshot, err := pluginpackage.InspectLocal(dir)
	if err != nil {
		t.Fatal(err)
	}
	inventory := plugins.NewInventory(db)
	if _, err := inventory.InstallReviewed(ctx, snapshot.Origin, snapshot.Digest, "", nil, admit); err != nil {
		t.Fatalf("commit with one connection: %v", err)
	}
	if err := db.Model(&database.Session{}).Where("id = ?", editorDialogTestSession).Update("revoked_at", time.Now()).Error; err != nil {
		t.Fatal(err)
	}
	if _, err := inventory.InstallReviewed(ctx, snapshot.Origin, snapshot.Digest, snapshot.Digest, nil, admit); err == nil {
		t.Fatal("published with a revoked session")
	}
}

func TestDialogAdmissionRejectsAnEarlierSessionOfTheSameUser(t *testing.T) {
	a := editorDialogSessionApp(t)
	ctx := database.WithUserID(t.Context(), editorDialogTestUser)
	if _, err := a.captureDialogAdmission(userctx.WithSessionID(ctx, "earlier-session")); !errors.Is(err, database.ErrUserScopeRequired) {
		t.Fatalf("admissão de sessão anterior: %v", err)
	}
}

func TestCleanupCommitRejectsBusyCommandGate(t *testing.T) {
	a := editorDialogSessionApp(t)
	ctx := database.WithUserID(t.Context(), editorDialogTestUser)
	admit, err := a.captureDialogAdmission(ctx)
	if err != nil {
		t.Fatal(err)
	}
	tx := database.DB().Begin()
	if tx.Error != nil {
		t.Fatal(tx.Error)
	}
	defer tx.Rollback()
	err = a.commandGate.WithMutation(ctx, func() error {
		return admit(tx, func() error { t.Fatal("commit durante mutação exclusiva"); return nil })
	})
	if !errors.Is(err, commandsecurity.ErrAdmissionBusy) {
		t.Fatalf("esperava admissão ocupada, obtive %v", err)
	}
}
