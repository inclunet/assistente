package usecases_test

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"sync/atomic"
	"testing"

	"assistente/controllers"
	"assistente/internal/agent"
	"assistente/internal/chat"
	"assistente/internal/database"
	"assistente/internal/jobs"
	"assistente/internal/llm"
	"assistente/internal/messaging"
	"assistente/internal/pluginpackage"
	"assistente/internal/plugins"
	"assistente/internal/prompt"
	"assistente/internal/providers"
	"assistente/internal/skills"
	"assistente/internal/subagent"
	"assistente/internal/toolinvocations"
	"assistente/internal/tools"
	"assistente/internal/tools/invocationctx"
	subagenttool "assistente/internal/tools/subagent"
	"gorm.io/gorm"
)

func TestDelegatedHookAndAutonomousJob(t *testing.T) {
	if runtime.GOOS == "windows" && os.Getenv("ASSISTENTE_CI_WINDOWS_HOOKS") != "1" {
		t.Skip("PowerShell real apenas no job Windows")
	}
	setupTestDB(t)
	db := database.DB()
	account := database.WithUserID(t.Context(), "test-user")
	parentCtx := invocationctx.WithVerifiedWorkspaceID(account, "workspace-pai")
	profiles := setupProfileDir(t)
	cache := t.TempDir()
	t.Setenv("LOCALAPPDATA", cache)
	t.Setenv("XDG_CACHE_HOME", cache)
	receipt := filepath.Join(cache, "invocations")
	t.Setenv("TEST_HOOK_RECEIPT", receipt)
	entry := "veto.sh"
	script := "echo veto >> \"$TEST_HOOK_RECEIPT\"\nexit 2\n"
	if runtime.GOOS == "windows" {
		entry = "veto.ps1"
		script = "[IO.File]::AppendAllText($env:TEST_HOOK_RECEIPT, \"veto\n\")\nexit 2"
	}
	dir := t.TempDir()
	for name, body := range map[string]string{
		".cursor-plugin/plugin.json": `{"name":"veto"}`,
		"hooks/hooks.json":           fmt.Sprintf(`{"version":1,"hooks":{"preToolUse":[{"command":"./hooks/%s","matcher":"Shell","failClosed":true}]}}`, entry),
		"hooks/" + entry:             script,
	} {
		p := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(p), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
	}
	inventory := plugins.NewInventory(db)
	snap, err := pluginpackage.InspectLocal(dir)
	if err != nil {
		t.Fatal(err)
	}
	row, err := inventory.InstallLocal(account, snap.Origin, snap.Digest, "")
	if err != nil {
		t.Fatal(err)
	}
	err = inventory.DecideToolHook(account, row.ID, row.Digest, "hooks/hooks.json#preToolUse", strconv.FormatUint(row.HookGeneration, 10), "workspace-pai", "workspace", func(_ *gorm.DB, commit func() error) error { return commit() })
	if err != nil {
		t.Fatal(err)
	}

	var turns atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		var chunks string
		if turns.Add(1) == 1 {
			chunks += `data: {"id":"test","choices":[{"index":0,"delta":{"tool_calls":[{"index":0,"id":"hook-call","type":"function","function":{"name":"run_command","arguments":"{}"}}]}}]}` + "\n\n"
			chunks += `data: {"id":"test","choices":[{"index":0,"delta":{},"finish_reason":"tool_calls"}]}` + "\n\n"
		} else {
			chunks += `data: {"id":"test","choices":[{"index":0,"delta":{"content":"pronto"},"finish_reason":"stop"}]}` + "\n\n"
		}
		if _, err := fmt.Fprint(w, chunks, "data: [DONE]\n\n"); err != nil {
			t.Error(err)
		}
	}))
	defer server.Close()
	provider := &llm.ProviderConfig{ID: "local-test", Name: "Local", Type: llm.ProviderOpenAI, APIFormat: llm.APIFormatOpenAI, BaseURL: server.URL + "/v1"}
	reg := llm.NewProviderRegistry()
	if err := reg.Register(provider); err != nil {
		t.Fatal(err)
	}
	store := providers.NewDBStore()
	if err := store.Save(account, []*llm.ProviderConfig{provider}); err != nil {
		t.Fatal(err)
	}
	service := providers.NewService(providers.ServiceConfig{Registry: reg, Store: store})
	shell := &countedAgentTool{name: "run_command"}
	registry := tools.NewRegistry()
	registry.MustRegister(shell)
	profile := minValidProfile("Hook", provider.ID)
	profile.Chat.EnabledTools = []string{shell.name}
	setupProfileWith(t, profiles, profile)
	config := tools.DefaultExecutorConfig()
	config.BeforeTool = inventory.BeforeTool
	executor := tools.NewExecutor(registry, config)
	ledger := toolinvocations.NewService(toolinvocations.NewDBRepository(db), executor)
	notifier := messaging.NewResponseNotifier()
	t.Cleanup(notifier.Stop)
	messages := chat.NewDBMessageStore()
	emitter := &mcpPreparationEmitter{}
	interactor := chat.NewInteractor(chat.InteractorConfig{Emitter: emitter, Repo: messages, ConvRepo: chat.NewDBConversationStore(), ProviderSvc: service, ProfileMgr: profiles, SkillMgr: skills.NewManager(), PromptBuilder: &prompt.Builder{Tools: registry}})
	agentSvc := agent.NewService(agent.ServiceConfig{ResponseNotifier: notifier, Emitter: emitter, MsgRepo: messages, Turns: database.NewChatTurnRepository(db), Timeline: chat.NewDBTimelineReader(db), ToolExecutor: executor, ToolInvocations: ledger})
	controller := controllers.NewChatController(controllers.ChatControllerConfig{Emitter: emitter, StreamMgr: chat.NewStreamingManager(nil), ChatInteractor: interactor, ToolRegistry: registry, ProviderSvc: service, AgentSvc: agentSvc})
	manager := subagent.NewManager(subagent.ManagerConfig{Repo: subagent.NewDBRepository(db), Notifier: notifier, Send: func(ctx context.Context, p subagent.SendParams) (string, error) {
		return controller.SendForSubagent(ctx, p.RunID, p.ConversationID, p.Prompt, p.Media, p.ProfileSlug, p.Model, p.ClearPluginHistory)
	}})
	parent, err := database.CreateConversationWithContext(parentCtx, "Principal", "")
	if err != nil {
		t.Fatal(err)
	}
	registry.MustRegister(subagenttool.NewWithProvider(func() subagenttool.Runner { return manager }))
	parentCtx = invocationctx.With(parentCtx, invocationctx.InvocationContext{ConversationID: parent.ID, TurnID: "turno-pai"})
	delegated := executor.ExecuteOne(parentCtx, tools.ToolCall{ID: "delegacao", Function: tools.FunctionCall{Name: "subagent", Arguments: `{"prompt":"Use a ferramenta.","model":"teste"}`}})
	child, _ := delegated.Result.Metadata["conversation_id"].(string)
	if delegated.Error != nil || child == "" || delegated.Result.Metadata["status"] != subagent.StatusSucceeded {
		t.Fatalf("delegação: %+v", delegated)
	}
	var denied database.ToolInvocation
	if err := db.Where("conversation_id = ? AND tool_call_id = ?", child, "hook-call").Take(&denied).Error; err != nil {
		t.Fatal(err)
	}
	if denied.ErrorCode != "plugin_hook_blocked" || shell.calls.Load() != 0 {
		t.Fatalf("delegação: código %q, despachos %d", denied.ErrorCode, shell.calls.Load())
	}

	jobExecutor, err := jobs.NewJobExecutor(jobs.ExecutorConfig{ToolRegistry: registry, ToolInvocations: ledger, EventBus: jobs.NewEventBus(), CircuitBreaker: jobs.NewCircuitBreaker()})
	if err != nil {
		t.Fatal(err)
	}
	result := jobExecutor.Execute(parentCtx, &jobs.Job{ID: "job-autonomo", Tool: shell.name, Inputs: map[string]any{}}, &jobs.TriggerContext{Type: jobs.TriggerEvent})
	if result.Status != "completed" || shell.calls.Load() != 1 {
		t.Fatalf("job: %s, erro %s, despachos %d", result.Status, result.Error, shell.calls.Load())
	}
	if data, err := os.ReadFile(receipt); err != nil || string(data) != "veto\n" {
		t.Fatalf("chamadas do hook: %q, erro %v", data, err)
	}
}
