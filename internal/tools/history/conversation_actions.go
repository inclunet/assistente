package history

import (
	"context"
	"encoding/json"
	"errors"
	"strings"

	"assistente/internal/database"
	"assistente/internal/tools"
	"assistente/internal/tools/invocationctx"
)

type RenameConversation struct {
	Rename func(context.Context, string, string) error
}
type CloseConversation struct {
	Close func(context.Context, string) error
}

func (RenameConversation) Name() string { return "rename_conversation" }
func (CloseConversation) Name() string  { return "close_conversation" }
func (RenameConversation) Description() string {
	return "Set the persisted title of this turn's conversation. The only argument is title."
}
func (CloseConversation) Description() string {
	return "Close the desktop chat tab that originated this turn, even if another tab is active. Preserves the conversation and messages for reopening from history. Takes no arguments."
}

func (RenameConversation) Parameters() json.RawMessage {
	return json.RawMessage(`{"type":"object","properties":{"title":{"type":"string","minLength":1}},"required":["title"],"additionalProperties":false}`)
}
func (CloseConversation) Parameters() json.RawMessage {
	return json.RawMessage(`{"type":"object","properties":{},"additionalProperties":false}`)
}

func (RenameConversation) CatalogMetadata() tools.CatalogMetadata {
	return conversationActionMetadata()
}
func (CloseConversation) CatalogMetadata() tools.CatalogMetadata { return conversationActionMetadata() }
func conversationActionMetadata() tools.CatalogMetadata {
	return tools.CatalogMetadata{Category: "history", Class: "app_tool", Package: "history", Risk: "write"}
}

func currentConversation(ctx context.Context) (string, error) {
	inv, ok := invocationctx.Get(ctx)
	if !ok || inv.TurnID == "" || inv.ConversationID == "" {
		return "", errors.New("current conversation required")
	}
	if _, err := database.RequireUserID(ctx); err != nil {
		return "", err
	}
	return inv.ConversationID, nil
}

func (t RenameConversation) Execute(ctx context.Context, args json.RawMessage) (tools.ToolResult, error) {
	var fields map[string]json.RawMessage
	var title string
	if json.Unmarshal(args, &fields) != nil || len(fields) != 1 || json.Unmarshal(fields["title"], &title) != nil || strings.TrimSpace(title) == "" {
		return tools.ToolResult{IsError: true, Content: "Expected only a non-empty title."}, nil
	}
	id, err := currentConversation(ctx)
	if err == nil {
		err = t.Rename(ctx, id, strings.TrimSpace(title))
	}
	if err != nil {
		return tools.ToolResult{IsError: true, Content: err.Error()}, nil
	}
	return tools.ToolResult{Content: "Conversation renamed."}, nil
}

func (t CloseConversation) Execute(ctx context.Context, args json.RawMessage) (tools.ToolResult, error) {
	var fields map[string]json.RawMessage
	if json.Unmarshal(args, &fields) != nil || fields == nil || len(fields) != 0 {
		return tools.ToolResult{IsError: true, Content: "Expected an empty object."}, nil
	}
	id, err := currentConversation(ctx)
	if err == nil {
		err = t.Close(ctx, id)
	}
	if err != nil {
		return tools.ToolResult{IsError: true, Content: err.Error()}, nil
	}
	return tools.ToolResult{Content: "Chat tab closed. The conversation is available in history."}, nil
}
