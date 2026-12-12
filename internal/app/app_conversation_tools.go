package app

import (
	"context"
	"errors"

	"assistente/internal/database"
	"assistente/internal/tools/invocationctx"
	"assistente/internal/workspace"
	"github.com/google/uuid"
)

// Captured at desktop turn admission, independent of the tab focused at execution.
type chatToolOriginKey struct{}
type chatToolOrigin struct {
	sessionID, tabID, conversationID string
}

func (a *App) renameToolConversation(ctx context.Context, id, title string) error {
	owner, err := database.RequireUserID(ctx)
	if err != nil {
		return err
	}
	a.authMu.RLock()
	defer a.authMu.RUnlock()
	if owner != a.currentUserID {
		// A channel runs under its owner's identity, independently of the desktop login.
		// Persist through the same title service without notifying another user's window.
		inv, _ := invocationctx.Get(ctx)
		conv, err := database.GetConversationInfoWithContext(ctx, id)
		if err != nil || conv.Channel == "" || conv.Channel != inv.Source || a.chatInteractor == nil {
			return errChatConversationUnavailable
		}
		return a.chatInteractor.UpdateConversationTitle(ctx, id, title, "")
	}
	if a.conversationsCtrl == nil {
		return errChatConversationUnavailable
	}
	return a.conversationsCtrl.RenameConversation(ctx, id, title)
}

type conversationTabClosedEvent struct {
	Workspace *workspace.Workspace `json:"workspace"`
	TabID     string               `json:"tabId"`
	UserID    string               `json:"userId"`
	SessionID string               `json:"sessionId"`
}

func (a *App) closeToolConversation(ctx context.Context, id string) error {
	origin, ok := ctx.Value(chatToolOriginKey{}).(chatToolOrigin)
	wsID := invocationctx.VerifiedWorkspaceID(ctx)
	if !ok || wsID == "" || origin.conversationID != id {
		return errors.New("originating chat tab unavailable")
	}
	owner, err := database.RequireUserID(ctx)
	if err != nil {
		return err
	}
	a.authMu.RLock()
	defer a.authMu.RUnlock()
	if a.currentUserID != owner || a.currentAuthUser == nil || a.currentAuthUser.UserID != owner || a.currentAuthUser.SessionID != origin.sessionID || a.workspaceMgr == nil {
		return errChatConversationUnavailable
	}
	if _, err := database.GetConversationInfoWithContext(ctx, id); err != nil {
		return errChatConversationUnavailable
	}
	replacement, err := uuid.NewV7()
	if err != nil {
		return err
	}
	ws, err := a.workspaceMgr.CloseConversationTab(ctx, wsID, origin.tabID, id, replacement.String())
	if err != nil {
		return err
	}
	if a.emitter != nil {
		a.emitter.Emit("workspace:conversation_tab_closed", conversationTabClosedEvent{Workspace: ws, TabID: origin.tabID, UserID: owner, SessionID: origin.sessionID})
	}
	return nil
}
