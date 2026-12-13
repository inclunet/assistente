package app

import (
	"assistente/internal/tools"
	"assistente/internal/workspace"
	"context"
	"encoding/json"
	"errors"
	"github.com/google/uuid"
)

type workspaceCloseTool struct{ app *App }

func (workspaceCloseTool) Name() string { return "workspace_close_tab" }
func (workspaceCloseTool) Description() string {
	return "Closes one open workspace tab, including a background tab. Use workspace_list_tabs to get its zero-based workspace index or exact reference. Prefer tab_id for a previously selected tab. Empty arguments close the originating tab only. Closing a tab preserves its resource and chat history."
}
func (workspaceCloseTool) Parameters() json.RawMessage {
	return json.RawMessage(`{"type":"object","maxProperties":1,"properties":{"index":{"type":"integer","minimum":0},"tab_id":{"type":"string","minLength":1},"conversation_id":{"type":"string","minLength":1},"session_id":{"type":"string","minLength":1},"task_list_id":{"type":"string","minLength":1},"file_path":{"type":"string","minLength":1}},"additionalProperties":false}`)
}
func (workspaceCloseTool) CatalogMetadata() tools.CatalogMetadata {
	return tools.CatalogMetadata{Category: "workspace", Class: "app_tool", Package: "workspace", Risk: "write"}
}

func selectWorkspaceTab(raw json.RawMessage, origin chatToolOrigin, ws *workspace.Workspace, tabs []map[string]any) (string, error) {
	var fields map[string]json.RawMessage
	invalid := errors.New("provide one exact tab reference or an empty object for the originating tab")
	if json.Unmarshal(raw, &fields) != nil || fields == nil || len(fields) > 1 {
		return "", invalid
	}
	key := "tab_id"
	var value any = origin.tabID
	for field, arg := range fields {
		key = field
		switch key {
		case "index":
			var index *int
			if json.Unmarshal(arg, &index) != nil || index == nil || *index < 0 {
				return "", invalid
			}
			value = *index
		case "tab_id", "conversation_id", "session_id", "task_list_id", "file_path":
			var id string
			if json.Unmarshal(arg, &id) != nil || id == "" {
				return "", invalid
			}
			value = id
		default:
			return "", invalid
		}
	}
	var matched string
	for _, row := range tabs {
		if row[key] != value {
			continue
		}
		id := row["tab_id"].(string)
		if len(fields) == 0 && ws.FindTab(id).ConversationID != origin.conversationID {
			continue
		}
		if matched != "" {
			return "", errors.New("ambiguous tab reference; use tab_id from workspace_list_tabs")
		}
		matched = id
	}
	if matched == "" {
		return "", errors.New("matching tab unavailable")
	}
	return matched, nil
}
func (a *App) prepareEditorClose(ctx context.Context, ws, tab, session string) (func(), error) {
	port, ok := a.emitter.(interface {
		PrepareEditorClose(context.Context, string, string, string) (func(), error)
	})
	if !ok {
		return nil, errors.New("editor persistence unavailable")
	}
	return port.PrepareEditorClose(ctx, ws, tab, session)
}

func (t workspaceCloseTool) Execute(ctx context.Context, raw json.RawMessage) (tools.ToolResult, error) {
	ws, err := t.app.workspaceForAdmittedTool(ctx)
	if err != nil {
		return tools.ToolResult{IsError: true, Content: err.Error()}, nil
	}
	origin := ctx.Value(chatToolOriginKey{}).(chatToolOrigin)
	tabs, err := visibleWorkspaceTabs(ctx, ws, "")
	if err != nil {
		return tools.ToolResult{IsError: true, Content: err.Error()}, nil
	}
	id, err := selectWorkspaceTab(raw, origin, ws, tabs)
	if err != nil {
		return tools.ToolResult{IsError: true, Content: err.Error()}, nil
	}
	replacement, err := uuid.NewV7()
	if err != nil {
		return tools.ToolResult{}, err
	}
	a := t.app
	if ws.FindTab(id).Type == workspace.TabTypeEditor {
		release, err := a.prepareEditorClose(ctx, ws.ID, id, origin.sessionID)
		if err != nil {
			return tools.ToolResult{IsError: true, Content: err.Error()}, nil
		}
		defer release()
	}
	a.authMu.RLock()
	defer a.authMu.RUnlock()
	if a.currentAuthUser == nil || a.currentUserID != a.currentAuthUser.UserID || a.currentAuthUser.SessionID != origin.sessionID || a.workspaceMgr == nil {
		return tools.ToolResult{IsError: true, Content: "desktop session changed"}, nil
	}
	closed, err := a.workspaceMgr.CloseListedTab(ctx, ws, id, replacement.String())
	if err != nil {
		return tools.ToolResult{IsError: true, Content: err.Error()}, nil
	}
	if a.emitter != nil {
		a.emitter.Emit("workspace:tool_tab_closed", toolTabClosedEvent{Workspace: closed, TabID: id, UserID: a.currentUserID, SessionID: origin.sessionID})
	}
	return tools.ToolResult{Content: "Tab closed."}, nil
}
