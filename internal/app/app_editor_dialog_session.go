package app

import (
	"context"
	"errors"
	"time"

	"assistente/internal/auth"
	"assistente/internal/commandsecurity"
	"assistente/internal/database"
	"assistente/internal/userctx"
	"gorm.io/gorm"
)

var errEditorDialogSessionStale = errors.New("sessão do diálogo do editor ficou obsoleta")

// captureEditorDialogSession captura a identidade e o epoch antes de abrir um
// diálogo nativo. A validação devolvida não mantém authMu nem o gate durante
// o diálogo; a mesma validação é usada antes e depois dele.
func (a *App) captureEditorDialogSession(ctx context.Context) (func() error, error) {
	admit, err := a.captureDialogAdmission(ctx)
	if err != nil {
		return nil, err
	}
	return admit.Check, nil
}

func (a *App) captureDialogAdmission(ctx context.Context) (commandsecurity.Admission, error) {
	epochs, snapshot, err := a.captureDialogEpoch(ctx)
	if err != nil {
		return nil, err
	}
	admit := a.dialogAdmissionForEpoch(epochs, snapshot)
	if err := admit.Check(); err != nil {
		return nil, err
	}
	return admit, nil
}

func (a *App) captureDialogEpoch(ctx context.Context) (*commandsecurity.EpochService, commandsecurity.EpochSnapshot, error) {
	if a == nil || ctx == nil {
		return nil, commandsecurity.EpochSnapshot{}, database.ErrUserScopeRequired
	}
	requestedUserID, ok := database.UserIDFromContext(ctx)
	if !ok || requestedUserID == "" {
		return nil, commandsecurity.EpochSnapshot{}, database.ErrUserScopeRequired
	}
	epochs, err := a.commandSecurityService()
	if err != nil {
		return nil, commandsecurity.EpochSnapshot{}, err
	}
	requestedSession, hasSession := userctx.SessionIDFromContext(ctx)
	snapshot, err := epochs.CaptureAuthenticated(ctx, func(context.Context) (string, string, error) {
		a.authMu.RLock()
		defer a.authMu.RUnlock()
		if a.currentAuthUser == nil || a.currentUserID == "" ||
			a.currentAuthUser.UserID != a.currentUserID || a.currentAuthUser.SessionID == "" ||
			a.currentAuthUser.UserID != requestedUserID || (hasSession && a.currentAuthUser.SessionID != requestedSession) {
			return "", "", database.ErrUserScopeRequired
		}
		return a.currentAuthUser.UserID, a.currentAuthUser.SessionID, nil
	})
	return epochs, snapshot, err
}

func (a *App) dialogAdmissionForEpoch(epochs *commandsecurity.EpochService, snapshot commandsecurity.EpochSnapshot) commandsecurity.Admission {
	return func(tx *gorm.DB, handoff func() error) error {
		validationCtx, cancel := context.WithTimeout(a.appContext(), 5*time.Second)
		defer cancel()
		admitEpoch := epochs.Admit
		if tx != nil {
			admitEpoch = epochs.TryAdmit
		}
		return admitEpoch(validationCtx, snapshot, func(ctx context.Context) error {
			a.authMu.RLock()
			current := a.currentAuthUser
			currentUserID := a.currentUserID
			sessions := a.sessionSvc
			a.authMu.RUnlock()
			if current == nil || currentUserID != snapshot.UserID ||
				current.UserID != snapshot.UserID || current.SessionID != snapshot.SessionID {
				return errEditorDialogSessionStale
			}
			if sessions == nil {
				return database.ErrUserScopeRequired
			}
			principal := auth.LocalSessionPrincipal{UserID: snapshot.UserID, SessionID: snapshot.SessionID}
			var validated auth.LocalSessionPrincipal
			var err error
			if tx == nil {
				validated, err = sessions.RevalidateLocalSession(ctx, principal)
			} else {
				validated, err = sessions.RevalidateLocalSessionTx(ctx, tx, principal)
			}
			if err != nil {
				return err
			}
			if validated != principal {
				return errEditorDialogSessionStale
			}
			return nil
		}, handoff)
	}
}
