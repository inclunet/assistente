package app

import (
	"assistente/internal/database"
	"assistente/internal/questionnaire"
	"assistente/internal/tools"
	"assistente/internal/tools/invocationctx"
	"assistente/internal/userctx"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"gorm.io/gorm"
	"strings"
	"time"
)

type listConversationsTool struct{}

func (listConversationsTool) Name() string { return "list_conversations" }
func (listConversationsTool) Description() string {
	return "List your conversation history oldest activity first, including closed chats. Optionally filter strictly before an RFC3339 instant (millisecond precision). Page with next_cursor and the same before filter. Returns IDs, titles and last_activity for review."
}
func (listConversationsTool) Parameters() json.RawMessage {
	return json.RawMessage(`{"type":"object","properties":{"before":{"type":"string","format":"date-time"},"limit":{"type":"integer","minimum":1,"maximum":100},"cursor":{"type":"string"}},"additionalProperties":false}`)
}
func (listConversationsTool) CatalogMetadata() tools.CatalogMetadata {
	return tools.CatalogMetadata{Category: "history", Class: "read_context", Package: "history", Risk: "read"}
}
func (listConversationsTool) Execute(ctx context.Context, raw json.RawMessage) (tools.ToolResult, error) {
	var args struct {
		Before time.Time
		Limit  *int
		Cursor string
	}
	if err := decodeCleanupArgs(raw, &args); err != nil {
		return cleanupError(err), nil
	}
	limit := 20
	if args.Limit != nil {
		limit = *args.Limit
	}
	page, err := database.ListCleanupConversations(ctx, args.Before, limit, args.Cursor)
	if err != nil {
		return cleanupError(err), nil
	}
	data, err := json.Marshal(page)
	return tools.ToolResult{Content: string(data)}, err
}

type deleteConversationsTool struct{ app *App }

func (deleteConversationsTool) Name() string { return "delete_conversations" }
func (deleteConversationsTool) Description() string {
	return "Permanently delete selected conversations from your history after one desktop confirmation. Pass exact id and last_activity pairs returned by list_conversations. Open conversations in the current workspace, the originating conversation, and changed selections cannot be deleted."
}
func (deleteConversationsTool) Parameters() json.RawMessage {
	return json.RawMessage(`{"type":"object","properties":{"selection":{"type":"array","minItems":1,"maxItems":50,"items":{"type":"object","properties":{"id":{"type":"string"},"last_activity":{"type":"string"}},"required":["id","last_activity"],"additionalProperties":false}}},"required":["selection"],"additionalProperties":false}`)
}
func (deleteConversationsTool) CatalogMetadata() tools.CatalogMetadata {
	return tools.CatalogMetadata{Category: "history", Class: "app_tool", Package: "history", Risk: "destructive"}
}

func decodeCleanupArgs(raw json.RawMessage, v any) error {
	raw = bytes.TrimSpace(raw)
	if !json.Valid(raw) || len(raw) == 0 || raw[0] != '{' {
		return errors.New("expected a JSON object")
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	return decoder.Decode(v)
}
func cleanupError(err error) tools.ToolResult {
	return tools.ToolResult{IsError: true, Content: err.Error()}
}

func (t deleteConversationsTool) Execute(ctx context.Context, raw json.RawMessage) (tools.ToolResult, error) {
	var args struct{ Selection []database.CleanupSelection }
	if err := decodeCleanupArgs(raw, &args); err != nil {
		return cleanupError(err), nil
	}
	ws, err := t.app.workspaceForAdmittedTool(ctx)
	if err != nil {
		return cleanupError(err), nil
	}
	origin := ctx.Value(chatToolOriginKey{}).(chatToolOrigin)
	admission, err := t.app.captureDialogAdmission(userctx.WithSessionID(ctx, origin.sessionID))
	if err != nil {
		return cleanupError(err), nil
	}
	ids := make(map[string]bool, len(args.Selection))
	for _, pick := range args.Selection {
		ids[pick.ID] = true
	}
	if ids[origin.conversationID] {
		return cleanupError(errors.New("cannot delete the originating conversation")), nil
	}
	for _, tab := range ws.Tabs.Items {
		if ids[tab.ConversationID] {
			return cleanupError(errors.New("close the selected conversation first")), nil
		}
	}
	selected, err := database.CaptureConversationCleanup(ctx, args.Selection)
	if err != nil {
		return cleanupError(err), nil
	}
	a := t.app
	if a.questionnaireMgr == nil || a.conversationsCtrl == nil {
		return cleanupError(errors.New("desktop confirmation unavailable")), nil
	}
	body := strings.Builder{}
	for _, pick := range selected {
		fmt.Fprintf(&body, "%q · %s · %s\n", pick.Title, pick.LastActivity, pick.ID)
	}
	user, _ := database.RequireUserID(ctx)
	payload := questionnaire.RequestPayload{
		SessionID: origin.sessionID,
		Kind:      questionnaire.KindDecision, Severity: questionnaire.DecisionSeverityDestructive,
		Title:       questionnaire.Keyed("app.questionnaire.deleteConversations.title", "Excluir conversas"),
		Description: questionnaire.Keyed("app.questionnaire.deleteConversations.description", "Excluir as conversas selecionadas e suas mensagens? Esta ação não pode ser desfeita."),
		Body:        strings.TrimSpace(body.String()), AllowCancel: true,
		Actions: []questionnaire.DecisionAction{
			{ID: "delete", Label: questionnaire.Keyed("app.questionnaire.deleteMessage.submit", "Excluir"), Primary: true, Variant: "danger", Polarity: questionnaire.DecisionPolarityAffirmative, Scope: questionnaire.DecisionScopeCurrent},
			{ID: "cancel", Label: questionnaire.Keyed("app.questionnaire.deleteMessage.cancel", "Cancelar"), Variant: "outline", Polarity: questionnaire.DecisionPolarityNegative, Scope: questionnaire.DecisionScopeCurrent}},
	}
	a.authMu.RLock()
	a.userRuntimeMu.Lock()
	runtimeCtx := a.userRuntimeCtx
	valid := a.currentAuthUser != nil && a.currentUserID == user && a.currentAuthUser.SessionID == origin.sessionID && runtimeCtx != nil && runtimeCtx.Err() == nil
	a.userRuntimeMu.Unlock()
	a.authMu.RUnlock()
	if !valid {
		return cleanupError(errChatConversationUnavailable), nil
	}
	dialogCtx, cancel := context.WithCancel(ctx)
	stop := context.AfterFunc(runtimeCtx, cancel)
	defer stop()
	defer cancel()
	resp, err := a.questionnaireMgr.RequestQuestionnaire(dialogCtx, payload)
	if err != nil {
		return cleanupError(err), nil
	}
	if action, ok := questionnaire.DecisionActionID(resp); !ok || action != "delete" {
		return cleanupError(errors.New("deletion not confirmed")), nil
	}
	if err := admission.Check(); err != nil {
		return cleanupError(err), nil
	}
	deleted, err := a.conversationsCtrl.DeleteConfirmedConversations(ctx, selected, func(tx *gorm.DB, commit func() error) error {
		return admission(tx, func() error {
			a.authMu.RLock()
			defer a.authMu.RUnlock()
			if a.currentUserID != user || a.currentAuthUser == nil || a.currentAuthUser.UserID != user || a.currentAuthUser.SessionID != origin.sessionID || a.workspaceMgr == nil {
				return errChatConversationUnavailable
			}
			return a.workspaceMgr.WithClosedConversations(ctx, invocationctx.VerifiedWorkspaceID(ctx), ids, commit)
		})
	})
	if err != nil {
		return cleanupError(err), nil
	}
	data, err := json.Marshal(map[string]any{"deleted_ids": deleted})
	return tools.ToolResult{Content: string(data)}, err
}
