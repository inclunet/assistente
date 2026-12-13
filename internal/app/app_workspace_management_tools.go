package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"assistente/controllers"
	"assistente/internal/commandexecution"
	"assistente/internal/commandsecurity"
	"assistente/internal/questionnaire"
	"assistente/internal/tools"
	"assistente/internal/tools/invocationctx"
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
	manager    *workspace.Manager
	controller *controllers.WorkspaceController
	host       *commandexecution.HostState
	admission  commandsecurity.Admission
	epochs     *commandsecurity.EpochService
	epoch      commandsecurity.EpochSnapshot
	originID   string
	runtime    context.Context
}

func (a *App) admitWorkspaceManagement(ctx context.Context) (workspaceToolSession, error) {
	manager, err := a.admittedWorkspaceManager(ctx)
	if err != nil {
		return workspaceToolSession{}, err
	}
	origin := ctx.Value(chatToolOriginKey{}).(chatToolOrigin)
	epochs, epoch, err := a.captureDialogEpoch(userctx.WithSessionID(ctx, origin.sessionID))
	if err != nil {
		return workspaceToolSession{}, err
	}
	a.authMu.RLock()
	defer a.authMu.RUnlock()
	a.userRuntimeMu.Lock()
	runtime := a.userRuntimeCtx
	a.userRuntimeMu.Unlock()
	if a.workspaceMgr != manager || a.workspaceCtrl == nil || a.currentAuthUser == nil ||
		a.currentUserID != epoch.UserID || a.currentAuthUser.UserID != epoch.UserID || a.currentAuthUser.SessionID != epoch.SessionID {
		return workspaceToolSession{}, errChatConversationUnavailable
	}
	return workspaceToolSession{
		manager: manager, controller: a.workspaceCtrl, host: a.commandHost,
		admission: a.dialogAdmissionForEpoch(epochs, epoch),
		epochs:    epochs, epoch: epoch, originID: invocationctx.VerifiedWorkspaceID(ctx), runtime: runtime,
	}, nil
}

// checkWorkspaceManagement performs a short session handoff. The workspace
// manager rechecks the origin under its own lock before applying a mutation.
func (a *App) checkWorkspaceManagement(ctx context.Context, s workspaceToolSession) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if s.manager.ActiveID() != s.originID {
		return errors.New("originating desktop workspace unavailable")
	}
	return s.admission(nil, func() error {
		a.authMu.RLock()
		host := a.commandHost
		sameWorkspaceRuntime := a.workspaceMgr == s.manager && a.workspaceCtrl == s.controller
		a.authMu.RUnlock()
		if !sameWorkspaceRuntime {
			return errors.New("originating desktop workspace unavailable")
		}
		if host == nil || host != s.host {
			return errors.New("desktop workspace security is not ready")
		}
		ready, err := host.SourceSecurityReady(ctx)
		if err != nil {
			return err
		}
		if !ready {
			return errors.New("desktop workspace security is not ready")
		}
		return nil
	})
}

func (s workspaceToolSession) watch(ctx context.Context) (context.Context, func(), error) {
	if s.runtime == nil || s.runtime.Err() != nil {
		return nil, nil, errChatConversationUnavailable
	}
	base, cancel := context.WithCancel(ctx)
	stop := context.AfterFunc(s.runtime, cancel)
	watched, release, err := s.epochs.WatchSecurityEpoch(base, s.epoch)
	if err != nil {
		stop()
		cancel()
		return nil, nil, err
	}
	return watched, func() { stop(); cancel(); release() }, nil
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
	ctx, release, err := s.watch(ctx)
	if err != nil {
		return cleanupError(err), nil
	}
	defer release()
	if err := t.app.checkWorkspaceManagement(ctx, s); err != nil {
		return cleanupError(err), nil
	}
	var result any
	switch t.name {
	case "workspace_list":
		query := ""
		if args["query"] != nil {
			query = strings.ToLower(*args["query"])
		}
		var infos []workspace.WorkspaceInfo
		infos, err = s.manager.ListContext(ctx)
		if err != nil {
			break
		}
		matches := make([]workspace.WorkspaceInfo, 0, len(infos))
		for _, info := range infos {
			if strings.Contains(strings.ToLower(info.Name), query) {
				info.IsActive = info.ID == s.originID
				matches = append(matches, info)
			}
		}
		result = map[string]any{"workspaces": matches}
		err = t.app.checkWorkspaceManagement(ctx, s)
	case "workspace_get":
		var info workspace.WorkspaceInfo
		info, err = s.manager.GetInfo(ctx, id)
		if err != nil {
			break
		}
		info.IsActive = info.ID == s.originID
		result = info
		err = t.app.checkWorkspaceManagement(ctx, s)
	case "workspace_switch":
		var ws *workspace.Workspace
		ws, err = t.app.switchWorkspaceFromTool(ctx, s, id)
		if err == nil {
			result = map[string]string{"workspace_id": ws.ID, "name": ws.Name}
		}
	case "workspace_rename":
		name := *args["name"]
		err = s.controller.RenameWorkspaceFrom(ctx, s.originID, id, name)
		result = map[string]string{"workspace_id": id, "name": name}
	case "workspace_create":
		defaultName := ""
		if args["name"] != nil {
			defaultName = *args["name"]
		}
		result, err = t.app.createWorkspaceFromTool(ctx, s, defaultName)
	case "workspace_delete":
		err = t.app.deleteWorkspaceFromTool(ctx, s, id)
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

func (a *App) switchWorkspaceFromTool(ctx context.Context, session workspaceToolSession, id string) (*workspace.Workspace, error) {
	source := session.manager.Active()
	if source == nil || source.ID != session.originID {
		return nil, errors.New("originating desktop workspace unavailable")
	}
	if id == source.ID {
		return source, ctx.Err()
	}
	prepared := make(map[string]bool)
	for _, tab := range source.Tabs.Items {
		if tab.Type != workspace.TabTypeEditor {
			continue
		}
		release, err := a.prepareEditorClose(ctx, source.ID, tab.ID, session.epoch.SessionID)
		if err != nil {
			return nil, err
		}
		defer release()
		prepared[tab.ID] = true
	}
	if err := a.checkWorkspaceManagement(ctx, session); err != nil {
		return nil, err
	}
	return session.controller.SwitchWorkspaceFrom(ctx, source.ID, id, prepared)
}

func (a *App) createWorkspaceFromTool(ctx context.Context, session workspaceToolSession, defaultName string) (any, error) {
	snapshot, err := session.manager.CommandSnapshot()
	if err != nil || snapshot.WorkspaceID != session.originID {
		return nil, errors.New("originating desktop workspace changed")
	}
	name, directory, err := a.requestWorkspaceDestinationWithName(userctx.WithSessionID(ctx, session.epoch.SessionID), defaultName)
	if err != nil {
		return nil, err
	}
	if err := a.checkWorkspaceManagement(ctx, session); err != nil {
		return nil, err
	}
	created, err := session.manager.CreateForCommand(ctx, snapshot, name, directory)
	if err != nil {
		var recovery *workspace.CreationRegistrationError
		if errors.As(err, &recovery) && a.emitter != nil {
			a.emitter.Emit("workspace:creation-recovery", workspace.CreationRecoveryEvent{UserID: session.epoch.UserID, SessionID: session.epoch.SessionID, Path: recovery.Path})
		}
		return nil, err
	}
	if a.emitter != nil {
		a.emitter.Emit("workspace:created", created)
	}
	return map[string]string{"workspace_id": created.ID, "name": created.Name}, nil
}

func (a *App) deleteWorkspaceFromTool(ctx context.Context, session workspaceToolSession, id string) error {
	if a.questionnaireMgr == nil {
		return errors.New("desktop confirmation unavailable")
	}
	selection, err := session.manager.CaptureDeletion(ctx, session.originID, id)
	if err != nil {
		return err
	}
	if err := a.checkWorkspaceManagement(ctx, session); err != nil {
		return err
	}
	response, err := a.questionnaireMgr.RequestQuestionnaire(ctx, questionnaire.RequestPayload{
		SessionID: session.epoch.SessionID, Kind: questionnaire.KindDecision, Severity: questionnaire.DecisionSeverityDestructive,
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
	if err := a.checkWorkspaceManagement(ctx, session); err != nil {
		return err
	}
	return session.controller.DeleteConfirmedWorkspace(ctx, session.originID, selection)
}
