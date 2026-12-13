package app

import (
	"context"
	"encoding/json"
	"slices"
	"testing"

	"assistente/internal/chat"
	"assistente/internal/database"
	"assistente/internal/toolcatalog"
	"assistente/internal/tools"
	"assistente/internal/tools/filesystem"
	"assistente/internal/tools/invocationctx"
	"assistente/internal/workspace"
	"github.com/google/uuid"
)

func TestConversationToolsFromAdmittedTurn(t *testing.T) {
	a, cid, ctx := chatActionFixture(t)
	src := a.workspaceMgr.Active().Tabs.Active
	metadata, _ := chatActionMetadata(t, a, commandChatSendID)
	var turn context.Context
	if _, err := a.commitChatSubmission(ctx, metadata, cid, "", func(admitted context.Context) (string, error) {
		turn = invocationctx.With(admitted, invocationctx.InvocationContext{Source: "wails", ConversationID: cid, TurnID: "test-turn"})
		return cid, nil
	}); err != nil {
		t.Fatal(err)
	}
	a.msgRepo = chat.NewDBMessageStore()
	a.initToolRegistry()
	t.Cleanup(func() {
		filesystem.SetSandboxRootFunc(nil)
		if a.httpResponseArtifacts != nil {
			_ = a.httpResponseArtifacts.CleanupArtifacts()
		}
	})
	call := func(c context.Context, name, args string, wantError bool) tools.ToolResult {
		t.Helper()
		tool, ok := a.toolRegistry.Get(name)
		if !ok {
			t.Fatalf("missing %s", name)
		}
		result, err := tool.Execute(c, json.RawMessage(args))
		if err != nil || result.IsError != wantError {
			t.Fatalf("%s: %+v %v", name, result, err)
		}
		return result
	}
	db := database.DB()
	if err := db.AutoMigrate(&database.ToolCatalog{}, &database.SubAgentRun{}); err != nil {
		t.Fatal(err)
	}
	catalog := toolcatalog.NewService(toolcatalog.NewDBRepository(db))
	if err := catalog.SyncBuiltins(database.WithBootstrap(ctx), a.toolRegistry); err != nil {
		t.Fatal(err)
	}
	a.toolRegistry.MustRegister(tools.NewCatalogTool(catalog))
	names := []string{"rename_conversation", "close_conversation"}
	for _, state := range []string{"preloaded", "on_demand"} {
		policy := chat.NewToolSelectionPolicy(a.toolRegistry).ResolveEffectiveToolPolicy(chat.ProfileToolConfig{
			ToolPolicyDefault: "disabled", ToolPolicy: map[string]string{tools.ToolCatalogName: "preloaded", names[0]: state, names[1]: state},
		})
		runtime := tools.ToolCatalogRuntime{ConversationID: cid, ProfileSlug: "techsupport", Store: tools.NewLoadedToolStore(), VisibleNames: policy.CatalogVisibleNames(), PreloadedNames: policy.PreloadedNames(), ControlPlane: []string{tools.ToolCatalogName}}
		c := tools.WithToolCatalogRuntime(turn, runtime)
		for _, name := range names {
			if slices.Contains(runtime.PreloadedNames, name) != (state == "preloaded") {
				t.Fatalf("%s policy for %s", state, name)
			}
			result := call(c, tools.ToolCatalogName, `{"action":"search","query":"`+name+`"}`, false)
			var page struct {
				Tools []tools.ToolCatalogEntry `json:"tools"`
			}
			if err := json.Unmarshal([]byte(result.Content), &page); err != nil {
				t.Fatal(err)
			}
			if !slices.ContainsFunc(page.Tools, func(item tools.ToolCatalogEntry) bool {
				return item.Name == name
			}) {
				t.Fatalf("missing %s: %s", name, result.Content)
			}
			if state == "on_demand" {
				call(c, tools.ToolCatalogName, `{"action":"load","tools":["`+name+`"]}`, false)
				if !slices.ContainsFunc(runtime.Store.List(cid, "techsupport", runtime.PreloadedNames, runtime.ControlPlane, runtime.VisibleNames), func(item tools.LoadedToolRecord) bool { return item.Name == name }) {
					t.Fatalf("%s not loaded", name)
				}
			}
		}
	}
	foreign, err := database.CreateConversationWithContext(database.WithUserID(ctx, "another-user"), "foreign", "")
	if err != nil {
		t.Fatal(err)
	}
	channelCtx := database.WithUserID(ctx, "another-user")
	if err := database.UpdateConversationChannelWithContext(channelCtx, foreign.ID, "telegram", "test-contact"); err != nil {
		t.Fatal(err)
	}
	channelTurn := invocationctx.With(channelCtx, invocationctx.InvocationContext{ConversationID: foreign.ID, TurnID: "channel-turn", Source: "telegram"})
	a.chatInteractor = chat.NewInteractor(chat.InteractorConfig{ConvRepo: chat.NewDBConversationStore()})
	call(channelTurn, names[0], `{"title":"renamed by channel"}`, false)
	if got, err := database.GetConversationInfoWithContext(channelCtx, foreign.ID); err != nil || got.Title != "renamed by channel" {
		t.Fatalf("channel rename: %+v %v", got, err)
	}
	call(channelTurn, names[1], `{}`, true)
	other, err := database.CreateConversationWithContext(ctx, "other", "")
	if err != nil {
		t.Fatal(err)
	}
	msg := database.ChatMessage{ConversationID: cid, Role: "user", Content: "preserved"}
	if err := db.Create(&msg).Error; err != nil {
		t.Fatal(err)
	}
	otherTab := uuid.NewString()
	if err := a.workspaceMgr.AddTab(workspace.Tab{ID: otherTab, Type: workspace.TabTypeChat, ConversationID: other.ID}); err != nil {
		t.Fatal(err)
	}
	if err := a.workspaceMgr.SetActiveTab(otherTab); err != nil {
		t.Fatal(err)
	}
	call(turn, names[0], `{"title":"bad","conversation_id":"`+other.ID+`"}`, true)
	call(turn, names[1], `{"tab_id":"`+otherTab+`"}`, true)
	spoof := invocationctx.With(turn, invocationctx.InvocationContext{ConversationID: foreign.ID, TurnID: "test-turn"})
	call(spoof, names[0], `{"title":"bad"}`, true)
	call(database.WithUserID(turn, "another-user"), names[1], `{}`, true)
	owner := a.currentUserID
	a.setCurrentUserID("another-user")
	call(turn, names[1], `{}`, true)
	a.setCurrentUserID(owner)
	call(invocationctx.WithVerifiedWorkspaceID(turn, "stale"), names[1], `{}`, true)
	call(turn, names[0], `{"title":"renamed"}`, false)
	var removed *workspace.Workspace
	a.emitter = globalJobTestEmitter(func(event string, data any) {
		if event == "workspace:conversation_tab_closed" {
			closed := data.(conversationTabClosedEvent)
			if closed.UserID != owner || closed.SessionID != a.currentAuthUser.SessionID || closed.TabID != src {
				t.Fatalf("wrong event origin: %+v", closed)
			}
			removed = closed.Workspace
		}
	})
	call(turn, names[1], `{}`, false)
	if removed == nil || removed.Tabs.Active != otherTab || removed.FindTab(src) != nil {
		t.Fatalf("invalid UI snapshot: %+v", removed)
	}
	call(turn, names[1], `{}`, true)
	if ws := a.workspaceMgr.Active(); ws.Tabs.Active != otherTab || ws.FindTab(src) != nil {
		t.Fatalf("wrong tab closed: %+v", ws.Tabs)
	}
	saved, err := database.GetConversationInfoWithContext(ctx, cid)
	if err != nil || saved.Title != "renamed" {
		t.Fatalf("persisted title: %v %v", saved, err)
	}
	history, err := a.conversationsCtrl.GetConversations(ctx)
	if err != nil {
		t.Fatal(err)
	}
	index := slices.IndexFunc(history, func(c database.Conversation) bool { return c.ID == cid && c.Title == "renamed" && c.MessageCount == 1 })
	if index < 0 {
		t.Fatalf("missing renamed conversation in history: %+v", history)
	}
	content, err := database.GetMessageContentWithContext(ctx, msg.ID)
	if err != nil || content != msg.Content {
		t.Fatalf("message: %q %v", content, err)
	}
	if err := a.workspaceMgr.AddTab(workspace.Tab{ID: uuid.NewString(), Type: workspace.TabTypeChat, ConversationID: history[index].ID}); err != nil {
		t.Fatal(err)
	}
	call(turn, names[1], `{}`, true)
	if a.workspaceMgr.Active().FindTabByConversation(cid) == nil {
		t.Fatal("reopened tab lost")
	}
}
