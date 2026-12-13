package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"assistente/controllers"
	"assistente/internal/commandsecurity"
	"assistente/internal/database"
	"assistente/internal/questionnaire"
	"assistente/internal/tools"
	"assistente/internal/userctx"
	"assistente/internal/workspace"
)

type workspaceManagementTool struct {
	app                             *App
	name, description, risk, schema string
}

const workspaceSelector = `"workspace_id":{"type":"string","description":"Exact workspace ID from workspace_list. Ask the user to choose if multiple workspaces match the requested name."}`

func (a *App) registerWorkspaceManagementTools() {
	for _, tool := range []workspaceManagementTool{
		{a, "workspace_list", "List known desktop workspaces with their IDs, names, directories, tab counts and active status. Optionally filter by name. To resolve duplicate names, ask the user to choose by directory.", "read", `"properties":{"query":{"type":"string"}}`},
		{a, "workspace_get", "Get one desktop workspace's name, directory, tab count and active status. Omit workspace_id for the workspace that originated this turn.", "read", `"properties":{` + workspaceSelector + `}`},
		{a, "workspace_switch", "Activate a known desktop workspace by exact workspace_id. The turn stays in its originating conversation. Ask the user to choose by directory when the name is ambiguous.", "write", `"properties":{` + workspaceSelector + `},"required":["workspace_id"]`},
		{a, "workspace_rename", "Rename a workspace. Omit workspace_id only when the user means the workspace that originated this turn. Otherwise resolve the exact ID with workspace_list.", "write", `"properties":{` + workspaceSelector + `,"name":{"type":"string"}},"required":["name"]`},
		{a, "workspace_create", "Create a workspace without switching. Opens the desktop directory picker and name form before writing. Optionally supply the user's requested name as the form default.", "write", `"properties":{"name":{"type":"string"}}`},
		{a, "workspace_delete", "Remove an inactive workspace after explicit desktop confirmation. Removes its workspace configuration and registration while preserving its directory and other files.", "destructive", `"properties":{` + workspaceSelector + `},"required":["workspace_id"]`},
	} {
		if tool.risk == "read" {
			a.toolRegistry.MustRegister(tool)
		} else {
			a.toolRegistry.MustRegisterDiscoverableOptIn(tool)
		}
	}
}

func (t workspaceManagementTool) Name() string        { return t.name }
func (t workspaceManagementTool) Description() string { return t.description }
func (t workspaceManagementTool) Parameters() json.RawMessage {
	return json.RawMessage(`{"type":"object","additionalProperties":false,` + t.schema + `}`)
}
func (t workspaceManagementTool) CatalogMetadata() tools.CatalogMetadata {
	class := "app_tool"
	if t.risk == "read" {
		class = "read_context"
	}
	return tools.CatalogMetadata{Category: "workspace", Package: "workspace", Class: class, Risk: t.risk}
}

type workspaceToolSession struct {
	manager                      *workspace.Manager
	controller                   *controllers.WorkspaceController
	admission                    commandsecurity.Admission
	originID, ownerID, sessionID string
	runtime                      context.Context
}

func (a *App) admitWorkspaceManagement(ctx context.Context) (workspaceToolSession, error) {
	ws, err := a.workspaceForAdmittedTool(ctx)
	if err != nil {
		return workspaceToolSession{}, err
	}
	origin := ctx.Value(chatToolOriginKey{}).(chatToolOrigin)
	owner, _ := database.RequireUserID(ctx)
	admission, err := a.captureDialogAdmission(userctx.WithSessionID(ctx, origin.sessionID))
	if err != nil {
		return workspaceToolSession{}, err
	}
	a.authMu.RLock()
	defer a.authMu.RUnlock()
	a.userRuntimeMu.Lock()
	runtime := a.userRuntimeCtx
	a.userRuntimeMu.Unlock()
	if a.workspaceMgr == nil || a.workspaceCtrl == nil || a.currentAuthUser == nil ||
		a.currentUserID != owner || a.currentAuthUser.UserID != owner || a.currentAuthUser.SessionID != origin.sessionID {
		return workspaceToolSession{}, errChatConversationUnavailable
	}
	return workspaceToolSession{
		manager: a.workspaceMgr, controller: a.workspaceCtrl, admission: admission,
		originID: ws.ID, ownerID: owner, sessionID: origin.sessionID, runtime: runtime,
	}, nil
}

func (t workspaceManagementTool) Execute(ctx context.Context, raw json.RawMessage) (tools.ToolResult, error) {
	var args map[string]*string
	if err := decodeCleanupArgs(raw, &args); err != nil {
		return cleanupError(err), nil
	}
	var schema struct {
		Properties map[string]json.RawMessage
		Required   []string
	}
	if err := json.Unmarshal(t.Parameters(), &schema); err != nil {
		return tools.ToolResult{}, err
	}
	for key, value := range args {
		if _, ok := schema.Properties[key]; !ok || value == nil || strings.TrimSpace(*value) == "" {
			return cleanupError(fmt.Errorf("invalid workspace argument: %s", key)), nil
		}
		*value = strings.TrimSpace(*value)
	}
	for _, key := range schema.Required {
		if args[key] == nil {
			return cleanupError(fmt.Errorf("missing workspace argument: %s", key)), nil
		}
	}
	s, err := t.app.admitWorkspaceManagement(ctx)
	if err != nil {
		return cleanupError(err), nil
	}
	id := s.originID
	if args["workspace_id"] != nil {
		id = *args["workspace_id"]
	}
	guard := func(commit func() error) error {
		return s.admission(nil, func() error {
			if err := ctx.Err(); err != nil {
				return err
			}
			t.app.authMu.RLock()
			defer t.app.authMu.RUnlock()
			if t.app.workspaceMgr != s.manager || t.app.workspaceCtrl != s.controller || s.manager.ActiveID() != s.originID {
				return errors.New("originating desktop workspace changed")
			}
			return commit()
		})
	}
	var result any
	switch t.name {
	case "workspace_list", "workspace_get":
		query := ""
		if args["query"] != nil {
			query = strings.ToLower(*args["query"])
		}
		// Do not hold the session gate while reading documents on other volumes.
		var infos []workspace.WorkspaceInfo
		infos, err = s.controller.ListWorkspaces()
		if err != nil {
			break
		}
		err = guard(func() error {
			for i := range infos {
				infos[i].IsActive = infos[i].ID == s.originID
			}
			if t.name == "workspace_get" {
				for _, info := range infos {
					if info.ID == id {
						result = info
						return nil
					}
				}
				return errors.New("workspace not found")
			}
			matches := make([]workspace.WorkspaceInfo, 0, len(infos))
			for _, info := range infos {
				if strings.Contains(strings.ToLower(info.Name), query) {
					matches = append(matches, info)
				}
			}
			result = map[string]any{"workspaces": matches}
			return nil
		})
	case "workspace_switch":
		var ws *workspace.Workspace
		ws, err = t.app.switchWorkspaceFromTool(ctx, s, id, guard)
		if err == nil {
			result = map[string]string{"workspace_id": ws.ID, "name": ws.Name}
		}
	case "workspace_rename":
		name := *args["name"]
		err = guard(func() error { return s.controller.RenameWorkspaceFrom(s.originID, id, name) })
		result = map[string]string{"workspace_id": id, "name": name}
	case "workspace_create":
		defaultName := ""
		if args["name"] != nil {
			defaultName = *args["name"]
		}
		result, err = t.app.createWorkspaceFromTool(ctx, s, defaultName, guard)
	case "workspace_delete":
		err = t.app.deleteWorkspaceFromTool(ctx, s, id, guard)
	}
	if err != nil {
		return cleanupError(err), nil
	}
	if result == nil {
		result = map[string]string{"workspace_id": id}
	}
	data, err := json.Marshal(result)
	return tools.ToolResult{Content: string(data)}, err
}

func (a *App) switchWorkspaceFromTool(ctx context.Context, session workspaceToolSession, id string, guard func(func() error) error) (*workspace.Workspace, error) {
	var source *workspace.Workspace
	if err := guard(func() error {
		source = session.manager.Active()
		if source == nil || source.ID != session.originID {
			return errors.New("originating desktop workspace changed")
		}
		return nil
	}); err != nil {
		return nil, err
	}
	if id == source.ID {
		return source, nil
	}
	prepareCtx, cancel, err := session.dialogContext(ctx)
	if err != nil {
		return nil, err
	}
	defer cancel()
	prepared := make(map[string]bool)
	for _, tab := range source.Tabs.Items {
		if tab.Type != workspace.TabTypeEditor {
			continue
		}
		release, err := a.prepareEditorClose(prepareCtx, source.ID, tab.ID, session.sessionID)
		if err != nil {
			return nil, err
		}
		defer release()
		prepared[tab.ID] = true
	}
	return session.controller.SwitchWorkspaceFrom(source.ID, id, prepared, func(commit func() error) error {
		return guard(func() error {
			if err := prepareCtx.Err(); err != nil {
				return err
			}
			return commit()
		})
	})
}

func (a *App) createWorkspaceFromTool(ctx context.Context, session workspaceToolSession, defaultName string, guard func(func() error) error) (any, error) {
	snapshot, err := session.manager.CommandSnapshot()
	if err != nil || snapshot.WorkspaceID != session.originID {
		return nil, errors.New("originating desktop workspace changed")
	}
	dialogCtx, cancel, err := session.dialogContext(ctx)
	if err != nil {
		return nil, err
	}
	defer cancel()
	name, directory, err := a.requestWorkspaceDestinationWithName(userctx.WithSessionID(dialogCtx, session.sessionID), defaultName)
	if err != nil {
		return nil, err
	}
	var created *workspace.Workspace
	err = guard(func() error {
		var err error
		created, err = session.manager.CreateForCommand(dialogCtx, snapshot, name, directory)
		return err
	})
	if err != nil {
		var recovery *workspace.CreationRegistrationError
		if errors.As(err, &recovery) && a.emitter != nil {
			a.emitter.Emit("workspace:creation-recovery", workspace.CreationRecoveryEvent{UserID: session.ownerID, SessionID: session.sessionID, Path: recovery.Path})
		}
		return nil, err
	}
	if a.emitter != nil {
		a.emitter.Emit("workspace:created", created)
	}
	return map[string]string{"workspace_id": created.ID, "name": created.Name}, nil
}

func (a *App) deleteWorkspaceFromTool(ctx context.Context, session workspaceToolSession, id string, guard func(func() error) error) error {
	if a.questionnaireMgr == nil {
		return errors.New("desktop confirmation unavailable")
	}
	var selection workspace.WorkspaceDeletion
	if err := guard(func() error {
		var err error
		selection, err = session.manager.CaptureDeletion(session.originID, id)
		return err
	}); err != nil {
		return err
	}
	dialogCtx, cancel, err := session.dialogContext(ctx)
	if err != nil {
		return err
	}
	defer cancel()
	if err := dialogCtx.Err(); err != nil {
		return err
	}
	response, err := a.questionnaireMgr.RequestQuestionnaire(dialogCtx, questionnaire.RequestPayload{
		SessionID: session.sessionID, Kind: questionnaire.KindDecision, Severity: questionnaire.DecisionSeverityDestructive,
		Title:       questionnaire.Keyed("workspace.remove", "Remover workspace"),
		Description: questionnaire.Keyed("workspace.toolDeleteDescription", "Remover o registro e o arquivo de configuração deste workspace? A pasta e os demais arquivos serão preservados."),
		Body:        fmt.Sprintf("%q\n%s", selection.Name, selection.Path), AllowCancel: true,
		Actions: []questionnaire.DecisionAction{
			{ID: "delete", Label: questionnaire.Keyed("common.remove", "Remover"), Primary: true, Variant: "danger", Polarity: questionnaire.DecisionPolarityAffirmative, Scope: questionnaire.DecisionScopeCurrent},
			{ID: "cancel", Label: questionnaire.Keyed("common.cancel", "Cancelar"), Variant: "outline", Polarity: questionnaire.DecisionPolarityNegative, Scope: questionnaire.DecisionScopeCurrent},
		},
	})
	if err != nil {
		return err
	}
	if action, ok := questionnaire.DecisionActionID(response); !ok || action != "delete" {
		return errors.New("workspace deletion not confirmed")
	}
	return guard(func() error {
		if err := dialogCtx.Err(); err != nil {
			return err
		}
		return session.controller.DeleteConfirmedWorkspace(session.originID, selection)
	})
}

func (s workspaceToolSession) dialogContext(ctx context.Context) (context.Context, context.CancelFunc, error) {
	if s.runtime == nil || s.runtime.Err() != nil {
		return nil, nil, errChatConversationUnavailable
	}
	dialogCtx, cancel := context.WithCancel(ctx)
	stop := context.AfterFunc(s.runtime, cancel)
	return dialogCtx, func() { stop(); cancel() }, nil
}
