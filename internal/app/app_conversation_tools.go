package app

import (
	"context"

	"assistente/internal/database"
	"assistente/internal/tools/invocationctx"
	"assistente/internal/workspace"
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

type toolTabClosedEvent struct {
	Workspace *workspace.Workspace `json:"workspace"`
	TabID     string               `json:"tabId"`
	UserID    string               `json:"userId"`
	SessionID string               `json:"sessionId"`
}
