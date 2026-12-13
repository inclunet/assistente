package app

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"slices"
	"strings"

	"assistente/internal/database"
	"assistente/internal/tools"
	"assistente/internal/tools/invocationctx"
	"assistente/internal/workspace"
)

type workspaceTabsTool struct{ app *App }

func (workspaceTabsTool) Name() string { return "workspace_list_tabs" }
func (workspaceTabsTool) Description() string {
	return "Lists open tabs in the current desktop workspace in display order, marking the active tab. Filter by type for open editor files and drafts, chats, task lists, or terminal sessions. Returns references only."
}
func (workspaceTabsTool) Parameters() json.RawMessage {
	return json.RawMessage(`{"type":"object","properties":{"type":{"type":"string","enum":["chat","editor","tasklist","terminal"]}},"additionalProperties":false}`)
}
func (workspaceTabsTool) CatalogMetadata() tools.CatalogMetadata {
	return tools.CatalogMetadata{Category: "workspace", Package: "workspace", Class: "read_context", Risk: "read"}
}

func (t workspaceTabsTool) Execute(ctx context.Context, raw json.RawMessage) (tools.ToolResult, error) {
	var args map[string]json.RawMessage
	if json.Unmarshal(raw, &args) != nil || args == nil {
		return tools.ToolResult{IsError: true, Content: "Expected an object with an optional type filter."}, nil
	}
	var filter workspace.TabType
	for key, value := range args {
		if key != "type" || json.Unmarshal(value, &filter) != nil {
			return tools.ToolResult{IsError: true, Content: "Invalid tab filter."}, nil
		}
		switch filter {
		case workspace.TabTypeChat, workspace.TabTypeEditor, workspace.TabTypeTerminal, workspace.TabTypeTasklist:
		default:
			return tools.ToolResult{IsError: true, Content: "Invalid tab type."}, nil
		}
	}
	ws, err := t.app.workspaceForAdmittedTool(ctx)
	if err != nil {
		return tools.ToolResult{IsError: true, Content: err.Error()}, nil
	}
	tabs, err := visibleWorkspaceTabs(ctx, ws, filter)
	if err != nil {
		return tools.ToolResult{IsError: true, Content: err.Error()}, nil
	}
	data, err := json.Marshal(map[string]any{"tabs": tabs})
	return tools.ToolResult{Content: string(data)}, err
}

func visibleWorkspaceTabs(ctx context.Context, ws *workspace.Workspace, filter workspace.TabType) ([]map[string]any, error) {
	ownedConversations, ownedLists, err := ownedTabReferences(ctx, ws.Tabs.Items, filter)
	if err != nil {
		return nil, errors.New("unable to verify workspace references")
	}
	tabs := make([]map[string]any, 0)
	for index, tab := range ws.Tabs.Items {
		if filter != "" && filter != tab.Type {
			continue
		}
		if tab.ConversationID != "" && !ownedConversations[tab.ConversationID] {
			continue
		}
		if listID, _ := tab.State["tasklistId"].(string); tab.Type == workspace.TabTypeTasklist && listID != "" && !ownedLists[listID] {
			continue
		}
		row := map[string]any{"index": index, "tab_id": tab.ID, "type": tab.Type, "title": tab.Title, "active": tab.ID == ws.Tabs.Active}
		switch tab.Type {
		case workspace.TabTypeChat:
			if tab.ConversationID != "" {
				row["conversation_id"] = tab.ConversationID
			}
		case workspace.TabTypeEditor:
			path, _ := tab.State["filePath"].(string)
			if path == "" {
				row["draft"] = true
			} else if filepath.IsAbs(path) && !strings.ContainsAny(path, "<>`\r\n") {
				row["file_path"] = path
			}
		case workspace.TabTypeTasklist:
			if id, ok := tab.State["tasklistId"].(string); ok && id != "" {
				row["task_list_id"] = id
			}
		case workspace.TabTypeTerminal:
			if id, ok := tab.State["sessionId"].(string); ok && id != "" {
				row["session_id"] = id
			}
		}
		tabs = append(tabs, row)
	}
	return tabs, nil
}

func (a *App) workspaceForAdmittedTool(ctx context.Context) (*workspace.Workspace, error) {
	manager, err := a.admittedWorkspaceManager(ctx)
	if err != nil {
		return nil, err
	}
	ws := manager.Active()
	currentManager, err := a.admittedWorkspaceManager(ctx)
	if err != nil || currentManager != manager || ws == nil || ws.ID != invocationctx.VerifiedWorkspaceID(ctx) {
		return nil, errors.New("originating desktop workspace unavailable")
	}
	return ws, nil
}

// admittedWorkspaceManager captures the local owner without taking the manager lock.
func (a *App) admittedWorkspaceManager(ctx context.Context) (*workspace.Manager, error) {
	origin, ok := ctx.Value(chatToolOriginKey{}).(chatToolOrigin)
	owner, err := database.RequireUserID(ctx)
	inv, hasInvocation := invocationctx.Get(ctx)
	wsID := invocationctx.VerifiedWorkspaceID(ctx)
	unavailable := errors.New("originating desktop workspace unavailable")
	if !ok || !hasInvocation || err != nil || wsID == "" || origin.conversationID == "" || inv.ConversationID != origin.conversationID {
		return nil, unavailable
	}
	a.authMu.RLock()
	defer a.authMu.RUnlock()
	if a.currentUserID != owner || a.currentAuthUser == nil || a.currentAuthUser.UserID != owner || a.currentAuthUser.SessionID != origin.sessionID || a.workspaceMgr == nil {
		return nil, unavailable
	}
	return a.workspaceMgr, nil
}

func ownedTabReferences(ctx context.Context, tabs []workspace.Tab, filter workspace.TabType) (map[string]bool, map[string]bool, error) {
	var conversations, lists []string
	for _, tab := range tabs {
		if filter != "" && filter != tab.Type {
			continue
		}
		if tab.ConversationID != "" {
			conversations = append(conversations, tab.ConversationID)
		}
		if id, _ := tab.State["tasklistId"].(string); tab.Type == workspace.TabTypeTasklist && id != "" {
			lists = append(lists, id)
		}
	}
	lookup := func(model any, ids []string) (map[string]bool, error) {
		owned := make(map[string]bool)
		for batch := range slices.Chunk(ids, 500) {
			var found []string
			if err := database.ScopeByUser(ctx, database.DB().WithContext(ctx).Model(model), "user_id").Where("id IN ?", batch).Pluck("id", &found).Error; err != nil {
				return nil, err
			}
			for _, id := range found {
				owned[id] = true
			}
		}
		return owned, nil
	}
	cs, err := lookup(&database.Conversation{}, conversations)
	if err != nil {
		return nil, nil, err
	}
	ls, err := lookup(&database.TaskList{}, lists)
	return cs, ls, err
}
