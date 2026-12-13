package app

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"assistente/internal/chat"
	"assistente/internal/database"
	"assistente/internal/questionnaire"
	"assistente/internal/tools"
	"assistente/internal/tools/invocationctx"
	"assistente/internal/workspace"
)

type workspaceSwitchToolEmitter struct {
	globalJobTestEmitter
	prepare func(string) (func(), error)
}

func (e workspaceSwitchToolEmitter) PrepareEditorClose(_ context.Context, _, tabID, _ string) (func(), error) {
	return e.prepare(tabID)
}

func TestWorkspaceManagementToolsFromAdmittedDesktopTurn(t *testing.T) {
	a, cid, ctx := chatActionFixture(t)
	a.userRuntimeCtx = t.Context()
	metadata, _ := chatActionMetadata(t, a, commandChatSendID)
	var turn context.Context
	_, err := a.commitChatSubmission(ctx, metadata, cid, "", func(admitted context.Context) (string, error) {
		turn = invocationctx.With(admitted, invocationctx.InvocationContext{Source: "wails", ConversationID: cid, TurnID: "workspace-test-turn"})
		return cid, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	var events []string
	prepareErr := errors.New("editor changes could not be saved")
	var editorID string
	var prepared, released []string
	a.emitter = workspaceSwitchToolEmitter{
		globalJobTestEmitter: func(event string, _ any) { events = append(events, event) },
		prepare: func(tabID string) (func(), error) {
			if prepareErr != nil {
				return nil, prepareErr
			}
			prepared = append(prepared, tabID)
			return func() { released = append(released, tabID) }, nil
		},
	}
	a.configureWorkspaceController()
	a.toolRegistry = tools.NewRegistry()
	a.toolRegistry.MustRegister(tools.NewCatalogTool(nil))
	a.registerWorkspaceManagementTools()
	workspaceID := a.workspaceMgr.ActiveID()

	call := func(c context.Context, name string, args any, wantError string) tools.ToolResult {
		t.Helper()
		tool, ok := a.toolRegistry.Get(name)
		if !ok {
			t.Fatalf("missing %s", name)
		}
		raw, err := json.Marshal(args)
		if err != nil {
			t.Fatal(err)
		}
		result, err := tool.Execute(c, raw)
		if err != nil || result.IsError != (wantError != "") || !strings.Contains(result.Content, wantError) {
			t.Fatalf("%s: %+v, %v; expected error %q", name, result, err, wantError)
		}
		return result
	}
	defaultPolicy := chat.NewToolSelectionPolicy(a.toolRegistry).ResolveEffectiveToolPolicy(chat.ProfileToolConfig{ToolPolicyDefault: "on_demand"})
	for _, name := range []string{"workspace_list", "workspace_get"} {
		if !slices.Contains(defaultPolicy.CatalogVisibleNames(), name) || slices.Contains(defaultPolicy.PreloadedNames(), name) {
			t.Fatalf("%s must be discoverable on demand", name)
		}
	}
	for _, name := range []string{"workspace_create", "workspace_delete", "workspace_switch", "workspace_rename"} {
		if slices.Contains(defaultPolicy.CatalogVisibleNames(), name) {
			t.Fatalf("%s must require explicit opt-in", name)
		}
		policy := chat.NewToolSelectionPolicy(a.toolRegistry).ResolveEffectiveToolPolicy(chat.ProfileToolConfig{ToolPolicyDefault: "on_demand", ToolPolicy: map[string]string{name: "on_demand"}})
		if !slices.Contains(policy.CatalogVisibleNames(), name) {
			t.Fatalf("explicit authorization did not expose %s", name)
		}
	}

	empty := map[string]string{}
	call(ctx, "workspace_list", empty, "originating desktop workspace unavailable")
	call(database.WithUserID(turn, "foreign"), "workspace_get", empty, "originating desktop workspace unavailable")
	call(turn, "workspace_switch", empty, "missing workspace argument")
	call(turn, "workspace_delete", map[string]any{"workspace_id": nil}, "invalid workspace argument")
	call(turn, "workspace_rename", map[string]string{"name": " ", "target": "elsewhere"}, "invalid workspace argument")
	if got := call(turn, "workspace_get", empty, ""); !strings.Contains(got.Content, workspaceID) {
		t.Fatal(got)
	}

	directory := t.TempDir()
	a.dialogPort = workspaceCreationDialog{directory: directory}
	a.questionnaireMgr = questionnaire.NewManager(func(event string, value any) {
		if event != questionnaire.EventQuestionnaire {
			return
		}
		data := value.(map[string]any)
		if data["sessionId"] != a.currentAuthUser.SessionID {
			t.Fatalf("unexpected form session: %+v", data)
		}
		if err := a.questionnaireMgr.Respond(data["id"].(string), map[string]any{"name": "Homônimo"}, false); err != nil {
			t.Fatal(err)
		}
	})
	var created struct {
		ID string `json:"workspace_id"`
	}
	got := call(turn, "workspace_create", map[string]string{"name": "Homônimo"}, "")
	if err := json.Unmarshal([]byte(got.Content), &created); err != nil || created.ID == "" || a.workspaceMgr.ActiveID() != workspaceID {
		t.Fatalf("creation must preserve the source workspace: %+v %v", got, err)
	}
	call(turn, "workspace_rename", map[string]string{"name": "Homônimo"}, "")
	document := filepath.Join(directory, ".assistente", "workspace.yaml")
	legacy, err := os.ReadFile(document)
	if err != nil {
		t.Fatal(err)
	}
	chatType := regexp.MustCompile(`(?m)^([ \t]+)type: chat$`)
	legacyYAML := chatType.ReplaceAllString(string(legacy), "${1}type: chat\n${1}content_id: legacy-reference")
	if legacyYAML == string(legacy) {
		t.Fatal("fixture has no chat tab")
	}
	legacy = []byte(legacyYAML)
	if err := os.WriteFile(document, legacy, 0600); err != nil {
		t.Fatal(err)
	}
	got = call(turn, "workspace_list", map[string]string{"query": "homônimo"}, "")
	var listed struct{ Workspaces []workspace.WorkspaceInfo }
	if err := json.Unmarshal([]byte(got.Content), &listed); err != nil || len(listed.Workspaces) != 2 ||
		!slices.ContainsFunc(listed.Workspaces, func(info workspace.WorkspaceInfo) bool {
			return info.ID == created.ID && info.Path == directory && !info.IsActive
		}) {
		t.Fatalf("homonyms should remain distinguishable: %+v %v", got, err)
	}

	if data, err := os.ReadFile(document); err != nil || string(data) != string(legacy) {
		t.Fatalf("workspace listing modified the document: %v", err)
	}
	projectFile := filepath.Join(directory, "project.txt")
	if err := os.WriteFile(projectFile, []byte("keep me"), 0600); err != nil {
		t.Fatal(err)
	}
	active := map[string]string{"workspace_id": workspaceID}
	call(turn, "workspace_delete", active, "cannot delete the active workspace")
	args := map[string]string{"workspace_id": created.ID}
	for _, condition := range []string{"cancel", "modified", "delete"} {
		shown := 0
		a.questionnaireMgr = questionnaire.NewManager(func(event string, value any) {
			if event != questionnaire.EventQuestionnaire {
				return
			}
			shown++
			data := value.(map[string]any)
			body, _ := data["body"].(string)
			if !strings.Contains(body, directory) || !strings.Contains(body, "Homônimo") || data["sessionId"] != a.currentAuthUser.SessionID {
				t.Fatalf("decision omits the target or session: %+v", data)
			}
			if condition == "modified" {
				current, err := os.ReadFile(document)
				if err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(document, append(current, []byte("\n# external edit\n")...), 0600); err != nil {
					t.Fatal(err)
				}
			}
			action := "delete"
			if condition == "cancel" {
				action = "cancel"
			}
			if err := a.questionnaireMgr.Respond(data["id"].(string), map[string]any{questionnaire.AnswerActionID: action}, false); err != nil {
				t.Fatal(err)
			}
		})
		wantError := map[string]string{"cancel": "not confirmed", "modified": "changed since confirmation"}[condition]
		call(turn, "workspace_delete", args, wantError)
		_, err := os.Stat(document)
		if shown != 1 || (condition == "delete" && !errors.Is(err, os.ErrNotExist)) || (condition != "delete" && err != nil) {
			t.Fatalf("unexpected deletion result for %q: prompts=%d, document=%v", condition, shown, err)
		}
	}
	if got, err := os.ReadFile(projectFile); err != nil || string(got) != "keep me" {
		t.Fatalf("project file was affected: %q %v", got, err)
	}

	snapshot, err := a.workspaceMgr.CommandSnapshot()
	if err != nil {
		t.Fatal(err)
	}
	destination, err := a.workspaceMgr.CreateForCommand(ctx, snapshot, "Destino", t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	editorID = "editor-to-save"
	if err := a.workspaceMgr.AddTab(workspace.Tab{ID: editorID, Type: workspace.TabTypeEditor}); err != nil {
		t.Fatal(err)
	}
	switchArgs := map[string]string{"workspace_id": destination.ID}
	call(turn, "workspace_switch", switchArgs, prepareErr.Error())
	if a.workspaceMgr.ActiveID() != workspaceID || slices.Contains(events, "workspace:switched") {
		t.Fatal("switch proceeded after editor save failure")
	}
	prepareErr = nil
	call(turn, "workspace_switch", switchArgs, "")
	if a.workspaceMgr.ActiveID() != destination.ID || len(prepared) < 2 ||
		len(released) != len(prepared) || !slices.Contains(released, editorID) {
		t.Fatal("workspace not switched after persisting its editor")
	}
	call(turn, "workspace_rename", map[string]string{"name": "stale"}, "originating desktop workspace unavailable")
	for _, event := range []string{"workspace:created", "workspace:renamed", "workspace:deleted", "workspace:switched"} {
		if !slices.Contains(events, event) {
			t.Fatalf("missing %s in %v", event, events)
		}
	}
}
