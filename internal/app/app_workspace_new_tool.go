package app

import (
	"assistente/internal/terminal"
	"assistente/internal/tools"
	"assistente/internal/workspace"
	"context"
	"encoding/json"
	"errors"
	"github.com/google/uuid"
)

type workspaceNewTabTool struct{ app *App }

func (workspaceNewTabTool) Name() string { return "workspace_new_tab" }
func (workspaceNewTabTool) Description() string {
	return "Create and activate a new chat, editor draft, tasklist tab, or terminal in the originating desktop workspace. The terminal starts its normal session without running a supplied command."
}
func (workspaceNewTabTool) Parameters() json.RawMessage {
	return json.RawMessage(`{"type":"object","required":["type"],"properties":{"type":{"type":"string","enum":["chat","editor","terminal","tasklist"]}},"additionalProperties":false}`)
}
func (workspaceNewTabTool) CatalogMetadata() tools.CatalogMetadata {
	return tools.CatalogMetadata{Category: "workspace", Class: "app_tool", Package: "workspace", Risk: "write"}
}
func (t workspaceNewTabTool) Execute(ctx context.Context, raw json.RawMessage) (tools.ToolResult, error) {
	var fields map[string]json.RawMessage
	var kind workspace.TabType
	if json.Unmarshal(raw, &fields) != nil || len(fields) != 1 || json.Unmarshal(fields["type"], &kind) != nil {
		return tools.ToolResult{IsError: true, Content: "Expected a single tab type."}, nil
	}
	switch kind {
	case workspace.TabTypeChat, workspace.TabTypeEditor, workspace.TabTypeTasklist, workspace.TabTypeTerminal:
	default:
		return tools.ToolResult{IsError: true, Content: "Unsupported tab type."}, nil
	}
	ws, err := t.app.workspaceForAdmittedTool(ctx)
	if err != nil {
		return tools.ToolResult{IsError: true, Content: err.Error()}, nil
	}
	id, err := uuid.NewV7()
	if err != nil {
		return tools.ToolResult{}, err
	}
	a := t.app
	origin := ctx.Value(chatToolOriginKey{}).(chatToolOrigin)
	a.authMu.RLock()
	defer a.authMu.RUnlock()
	if a.currentAuthUser == nil || a.currentUserID != a.currentAuthUser.UserID || a.currentAuthUser.SessionID != origin.sessionID || a.workspaceMgr == nil {
		return tools.ToolResult{IsError: true, Content: "desktop session changed"}, nil
	}
	snapshot, workDir, err := a.workspaceMgr.CommandSnapshotWithPath()
	if err != nil || snapshot.WorkspaceID != ws.ID {
		return tools.ToolResult{IsError: true, Content: "workspace changed"}, nil
	}
	tab := workspace.Tab{ID: id.String(), Type: kind}
	var created *workspace.Workspace
	if kind == workspace.TabTypeTerminal {
		if a.terminalMgr == nil {
			return tools.ToolResult{IsError: true, Content: "terminal unavailable"}, nil
		}
		created, err = createWorkspaceToolTerminal(ctx, a.workspaceMgr, snapshot, workDir, tab, a.terminalMgr)
	} else {
		created, err = a.workspaceMgr.AddTabForCommand(ctx, snapshot, tab)
	}
	if err != nil {
		return tools.ToolResult{IsError: true, Content: err.Error()}, nil
	}
	if created == nil {
		return tools.ToolResult{}, errors.New("workspace snapshot unavailable")
	}
	if a.emitter != nil {
		a.emitter.Emit("workspace:tab_added", created)
	}
	data, err := json.Marshal(map[string]any{"tab_id": created.Tabs.Active, "type": kind})
	return tools.ToolResult{Content: string(data)}, err
}

func createWorkspaceToolTerminal(ctx context.Context, manager *workspace.Manager, snapshot workspace.CommandSnapshot, workDir string, tab workspace.Tab, sessions terminalSessionCreator) (*workspace.Workspace, error) {
	return createTerminalSessionAndCommit(ctx, tab.ID, sessions, workDir, func(commitCtx context.Context, info terminal.SessionInfo, _ string) (*workspace.Workspace, error) {
		tab.Title = "Terminal"
		tab.State = map[string]any{"sessionId": info.ID}
		return manager.AddTerminalTabForCommand(commitCtx, snapshot, tab, sessions)
	})
}
