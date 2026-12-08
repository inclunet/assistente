package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"assistente/internal/allowlist"
	"assistente/internal/contextprovider"
	"assistente/internal/contextrules"
	"assistente/internal/core/ports"
	"assistente/internal/database"
	"assistente/internal/events"
	"assistente/internal/llm"
	"assistente/internal/llmcapabilities"
	"assistente/internal/terminal"
	"assistente/internal/toolinvocations"
	"assistente/internal/tools"
	"assistente/internal/tools/filesystem"
	"assistente/internal/tools/invocationctx"
	"assistente/internal/tools/shell"
)

// newSeamRunner cria um runner mínimo para testar seams isoladamente.
func newSeamRunner(svc *Service, conversationID, turnID string) *agenticLoopRunner {
	return &agenticLoopRunner{
		svc:            svc,
		conversationID: conversationID,
		turnID:         turnID,
		toolsUsedSet:   map[string]struct{}{},
	}
}

// --- Helpers puros ---

type plainStreamer struct{}

func (plainStreamer) StreamChat(_ context.Context, _ []llm.Message, _ llm.ChatParams, _ llm.StreamHandler, _ ...llm.ToolDefinition) {
}

type replayingStreamer struct {
	plainStreamer
	replays bool
}

func (s replayingStreamer) ReplaysReasoningContent() bool { return s.replays }

// decoratedStreamer imita um embrulho como o rateLimitedProvider: ele não herda
// os métodos do inner, precisa repassar cada capacidade explicitamente.
type decoratedStreamer struct {
	plainStreamer
	inner llm.Streamer
}

func (s decoratedStreamer) ReplaysReasoningContent() bool {
	return llm.ReplaysReasoningContent(s.inner)
}

func TestReplaysReasoningContent(t *testing.T) {
	tests := []struct {
		name     string
		streamer llm.Streamer
		want     bool
	}{
		{"provider sem o contrato", plainStreamer{}, false},
		{"provider que não replica", replayingStreamer{replays: false}, false},
		{"provider que replica", replayingStreamer{replays: true}, true},
		{"sem streamer ativo", nil, false},
		{"decorator repassa quem replica", decoratedStreamer{inner: replayingStreamer{replays: true}}, true},
		{"decorator repassa quem não replica", decoratedStreamer{inner: plainStreamer{}}, false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := &agenticLoopRunner{activeStreamer: tt.streamer}
			if got := r.replaysReasoningContent(); got != tt.want {
				t.Fatalf("replaysReasoningContent() = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestNormalizeRecoveryMaxAttempts(t *testing.T) {
	cases := []struct{ in, want int }{
		{0, 3}, {-5, 3}, {1, 1}, {2, 2}, {10, 10},
	}
	for _, c := range cases {
		if got := normalizeRecoveryMaxAttempts(c.in); got != c.want {
			t.Errorf("normalizeRecoveryMaxAttempts(%d)=%d, want %d", c.in, got, c.want)
		}
	}
}

func TestResolveAgenticMaxIterations(t *testing.T) {
	// params positivo: não consulta o executor (pode ser nil sem panic).
	if got := resolveAgenticMaxIterations(llm.ChatParams{MaxAgenticIterations: 7}, nil); got != 7 {
		t.Fatalf("params positivo: got %d, want 7", got)
	}
	// params <= 0: cai no config do executor.
	exec := tools.NewExecutor(tools.NewRegistry(), tools.DefaultExecutorConfig())
	want := exec.Config().MaxIterations
	if got := resolveAgenticMaxIterations(llm.ChatParams{}, exec); got != want {
		t.Fatalf("fallback executor: got %d, want %d", got, want)
	}
}

func TestSortedToolNames(t *testing.T) {
	got := sortedToolNames(map[string]struct{}{"b": {}, "a": {}, "c": {}})
	if len(got) != 3 || got[0] != "a" || got[1] != "b" || got[2] != "c" {
		t.Fatalf("sortedToolNames=%v", got)
	}
	empty := sortedToolNames(map[string]struct{}{})
	if empty == nil {
		t.Fatal("esperava slice não-nil para set vazio")
	}
	if len(empty) != 0 {
		t.Fatalf("esperava slice vazia, got %#v", empty)
	}
}

func TestBuildAgenticInvocationContext(t *testing.T) {
	params := llm.ChatParams{TabType: "chat", ActiveFilePath: "a.go", ProfileSlug: "dev"}
	ctx := buildAgenticInvocationContext(context.Background(), params, "conv", "turn")
	ic, ok := invocationctx.Get(ctx)
	if !ok {
		t.Fatal("invocation context não propagado")
	}
	if ic.ConversationID != "conv" || ic.TurnID != "turn" || ic.ProfileSlug != "dev" || ic.TabType != "chat" || ic.ActiveFilePath != "a.go" {
		t.Fatalf("invocation context inesperado: %+v", ic)
	}
}

func TestAssistantMessageForToolIterationPreservesReasoningContent(t *testing.T) {
	calls := []llm.ToolCall{{ID: "call-1", Type: "function", Function: llm.FunctionCall{Name: "ok_tool", Arguments: "{}"}}}
	for _, replay := range []string{"", "estado de protocolo"} {
		t.Run("replay="+replay, func(t *testing.T) {
			handler := NewAgenticStreamHandler(&captureEmitter{}, "conversa", 0, nil, "turno")
			const displayed = "texto exibido"
			handler.OnThinking(displayed)
			handler.OnThinkingDone(displayed)
			if replay == "" {
				handler.OnToolCalls(calls, "vou consultar", llm.Usage{}, "modelo")
			} else {
				handler.OnToolCallsWithReasoning(calls, "vou consultar", llm.Usage{}, "modelo", replay)
			}
			result := handler.Result()
			if result.Reasoning != displayed || result.ReplayReasoningContent != replay {
				t.Fatalf("raciocínio exibido=%q, replay=%q", result.Reasoning, result.ReplayReasoningContent)
			}
			msg := assistantMessageForToolIteration(result)
			if msg.ReasoningContent != replay || msg.Content != "vou consultar" || len(msg.ToolCalls) != 1 || msg.ToolCalls[0].ID != "call-1" {
				t.Fatalf("mensagem da próxima iteração: %+v", msg)
			}
		})
	}
}

// --- Seams (métodos do runner) ---

func TestAgenticLoopRunner_TurnStillValid(t *testing.T) {
	// repo nil → segue o fluxo (não há como validar).
	svcNil := newTestAgentService(ServiceConfig{Emitter: events.NoopEmitter{}})
	if !newSeamRunner(svcNil, "c1", "t1").turnStillValid(context.Background()) {
		t.Fatal("repo nil deveria seguir o fluxo")
	}

	// conversa correspondente → válido.
	svcMatch := newTestAgentService(ServiceConfig{Emitter: events.NoopEmitter{}, MsgRepo: msgRepoStub{conversationID: "c1"}})
	if !newSeamRunner(svcMatch, "c1", "t1").turnStillValid(context.Background()) {
		t.Fatal("conversa correspondente deveria ser válida")
	}

	// conversa divergente → inválido (aborta).
	svcMismatch := newTestAgentService(ServiceConfig{Emitter: events.NoopEmitter{}, MsgRepo: msgRepoStub{conversationID: "outra"}})
	if newSeamRunner(svcMismatch, "c1", "t1").turnStillValid(context.Background()) {
		t.Fatal("conversa divergente deveria abortar")
	}

	// erro ao buscar a mensagem do turno → inválido (aborta).
	repoErr := &inMemoryMsgRepo{rejectCanceledCtx: true}
	svcErr := newTestAgentService(ServiceConfig{Emitter: events.NoopEmitter{}, MsgRepo: repoErr})
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if newSeamRunner(svcErr, "c1", "t1").turnStillValid(ctx) {
		t.Fatal("erro no repo deveria abortar")
	}
}

func TestAgenticLoopRunner_EmitsLedgerFailureCode(t *testing.T) {
	em := &captureEmitter{}
	svc := newTestAgentService(ServiceConfig{Emitter: em, MsgRepo: &mockMsgRepo{}})
	r := newSeamRunner(svc, "c1", "t1")
	r.emitToolEndsAndAccount([]tools.ToolExecutionResult{{CallID: "blocked", ToolName: "echo",
		Result: tools.ToolResult{Content: "diagnostic", IsError: true}, ErrorKind: tools.ErrorKindUnavailable,
		ErrorCode: "invocation_ledger_unavailable"}}, nil)
	ends := em.find("chat:tool_end")
	if len(ends) != 1 {
		t.Fatalf("tool_end=%d", len(ends))
	}
	event := ends[0].data.(ports.ToolEndEvent)
	if event.ErrorCode != "invocation_ledger_unavailable" || event.Status != "error" || event.ConversationID != "c1" {
		t.Fatalf("evento sem diagnóstico estruturado: %+v", event)
	}
}

func TestAgenticLoopRunner_EmitToolEndsAndAccount(t *testing.T) {
	em := &captureEmitter{}
	svc := newTestAgentService(ServiceConfig{Emitter: em, MsgRepo: &mockMsgRepo{}})
	r := newSeamRunner(svc, "c1", "t1")

	execResults := []tools.ToolExecutionResult{
		{CallID: "a", ToolName: "read_file", Result: tools.ToolResult{Content: "ok"}},
		{CallID: "b", ToolName: "external_alias", MCPIdentity: &tools.MCPToolIdentity{ServerSlug: "github", ToolName: "search"}, Result: tools.ToolResult{Content: "boom", IsError: true}, ErrorKind: tools.ErrorKindUnknown, DurationMs: 5},
	}
	retried := map[string]struct{}{"b": {}}

	summaries := r.emitToolEndsAndAccount(execResults, retried)

	ends := em.find("chat:tool_end")
	if len(ends) != 2 {
		t.Fatalf("tool_end=%d, want 2", len(ends))
	}
	e0 := ends[0].data.(ports.ToolEndEvent)
	if e0.Name != "read_file" || e0.Status != "ok" || e0.Origin != OriginBuiltin || e0.Attempt != 0 {
		t.Fatalf("tool_end[0] inesperado: %+v", e0)
	}
	e1 := ends[1].data.(ports.ToolEndEvent)
	if e1.Name != "search" || e1.Status != "error" || e1.Origin != OriginMCPBridge || e1.ServerLabel != "github" || e1.Attempt != 1 {
		t.Fatalf("tool_end[1] inesperado: %+v", e1)
	}

	fails := em.find("chat:tool_failure")
	if len(fails) != 1 {
		t.Fatalf("tool_failure=%d, want 1", len(fails))
	}
	f := fails[0].data.(ports.ToolFailureEvent)
	if f.Name != "search" || f.ErrorKind != "unknown" {
		t.Fatalf("tool_failure inesperado: %+v", f)
	}

	if r.totalToolCallCount != 2 {
		t.Fatalf("totalToolCallCount=%d, want 2", r.totalToolCallCount)
	}
	if _, ok := r.toolsUsedSet["read_file"]; !ok {
		t.Fatal("read_file deveria constar em toolsUsedSet")
	}
	if _, ok := r.toolsUsedSet["search"]; !ok {
		t.Fatal("search deveria constar em toolsUsedSet")
	}
	if len(summaries) != 2 {
		t.Fatalf("summaries=%d, want 2", len(summaries))
	}
}

func TestAgenticLoopRunner_RetryRetryableTools(t *testing.T) {
	em := &captureEmitter{}
	reg := tools.NewRegistry()
	reg.MustRegister(okTool{})
	exec := tools.NewExecutor(reg, tools.DefaultExecutorConfig())
	svc := newTestAgentService(ServiceConfig{
		Emitter: em, ToolExecutor: exec,
		ToolInvocations: newAgentTestToolInvocations(reg),
	})
	r := newSeamRunner(svc, "c1", "t1")
	r.maxIterations = 3

	toolCalls := []tools.ToolCall{
		{ID: "x", Type: "function", Function: tools.FunctionCall{Name: "ok_tool", Arguments: `{}`}},
	}
	execResults := []tools.ToolExecutionResult{
		{CallID: "x", ToolName: "ok_tool", Result: tools.ToolResult{Content: "boom", IsError: true}, Retryable: true, ErrorKind: tools.ErrorKindTimeout, DurationMs: 1},
	}
	persisted := map[string]bool{}

	retried := r.retryRetryableTools(context.Background(), toolCalls, execResults, persisted, 0)

	if _, ok := retried["x"]; !ok {
		t.Fatal("call x deveria ter sido re-tentada")
	}
	if execResults[0].Result.IsError {
		t.Fatalf("retry deveria substituir o resultado por sucesso: %#v", execResults[0])
	}
	// Sequência de eventos: tool_end(falha) → tool_failure(willRetry) → tool_start(attempt=1).
	if got := len(em.find("chat:tool_end")); got != 1 {
		t.Fatalf("tool_end=%d, want 1", got)
	}
	ff := em.find("chat:tool_failure")
	if len(ff) != 1 || !ff[0].data.(ports.ToolFailureEvent).WillRetry {
		t.Fatalf("tool_failure willRetry inesperado: %#v", ff)
	}
	ts := em.find("chat:tool_start")
	if len(ts) != 1 || ts[0].data.(ports.ToolStartEvent).Attempt != 1 {
		t.Fatalf("tool_start retry inesperado: %#v", ts)
	}
}

func TestAgenticLoopRunner_RetryRetryableTools_LastIterationNoRetry(t *testing.T) {
	em := &captureEmitter{}
	reg := tools.NewRegistry()
	reg.MustRegister(okTool{})
	exec := tools.NewExecutor(reg, tools.DefaultExecutorConfig())
	svc := newTestAgentService(ServiceConfig{
		Emitter: em, ToolExecutor: exec,
		ToolInvocations: newAgentTestToolInvocations(reg),
	})
	r := newSeamRunner(svc, "c1", "t1")
	r.maxIterations = 1 // iteração 0 é a última → sem retry.

	toolCalls := []tools.ToolCall{{ID: "x", Function: tools.FunctionCall{Name: "ok_tool", Arguments: `{}`}}}
	execResults := []tools.ToolExecutionResult{
		{CallID: "x", ToolName: "ok_tool", Result: tools.ToolResult{Content: "boom", IsError: true}, Retryable: true, ErrorKind: tools.ErrorKindTimeout},
	}
	retried := r.retryRetryableTools(context.Background(), toolCalls, execResults, map[string]bool{}, 0)

	if len(retried) != 0 {
		t.Fatalf("não deveria re-tentar na última iteração: %#v", retried)
	}
	if !execResults[0].Result.IsError {
		t.Fatal("resultado não deveria ser substituído sem retry")
	}
	if len(em.find("chat:tool_start")) != 0 {
		t.Fatal("não deveria emitir tool_start de retry na última iteração")
	}
}

func TestAgentRetriesShellCreationOnlyWithPolicyApproval(t *testing.T) {
	for _, byPolicy := range []bool{false, true} {
		t.Run(fmt.Sprintf("politica=%t", byPolicy), func(t *testing.T) {
			cfg := terminal.DefaultManagerConfig()
			cfg.MaxSessions = 1
			manager := terminal.NewManager(cfg, nil)
			occupied, err := manager.Create("ocupado", t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(manager.CloseAll)
			al := &allowlist.Allowlist{DefaultAction: "confirm"}
			if byPolicy {
				al.AutoApprove = []string{"echo"}
			}
			policies, prompts := 0, 0
			reg := tools.NewRegistry()
			confirm := func(context.Context, string, string) (bool, error) {
				prompts++
				return true, nil
			}
			policy := func(context.Context) (*allowlist.Allowlist, error) {
				policies++
				return al, nil
			}
			reg.MustRegister(shell.NewRunCommand(manager, confirm, policy, t.TempDir()))
			exec := tools.NewExecutor(reg, tools.DefaultExecutorConfig())
			r := newSeamRunner(newTestAgentService(ServiceConfig{Emitter: &captureEmitter{}, ToolExecutor: exec, ToolInvocations: newAgentTestToolInvocations(reg)}), "c1", "t1")
			r.maxIterations = 3
			calls := []tools.ToolCall{{ID: "shell", Type: "function", Function: tools.FunctionCall{Name: "run_command", Arguments: `{"command":"echo ok","persistent":true}`}}}
			results := []tools.ToolExecutionResult{exec.ExecuteOne(t.Context(), calls[0])}
			if err := manager.Close(occupied.ID()); err != nil {
				t.Fatal(err)
			}
			retried := r.retryRetryableTools(t.Context(), calls, results, map[string]bool{}, 0)
			_, again := retried["shell"]
			if again != byPolicy || byPolicy && (results[0].Result.IsError || policies != 2 || prompts != 0) || !byPolicy && (results[0].ErrorCode != shell.FailureSessionStart || policies != 1 || prompts != 1) {
				t.Fatalf("retry=%t leituras=%d diálogos=%d resultado=%+v", again, policies, prompts, results[0])
			}
		})
	}
}

func TestAgenticLoopRunner_PersistAndAccountNativeMCP(t *testing.T) {
	svc, ctx, conv, turn, _ := setupTurnRuntime(t)
	r := newSeamRunner(svc, conv, turn)

	svc.toolInvocations = newAgentTestToolInvocations(tools.NewRegistry())
	summaries, err := r.persistAndAccountNativeMCP(ctx, AgenticResult{NativeMCPEvents: []llm.MCPToolEvent{
		{ID: "n1", Name: "ping", ServerLabel: "Srv", Output: "ok", IsCompleted: true},
		{ID: "n2", Name: "boom", ServerLabel: "Srv", Error: "e", IsCompleted: true},
		{ID: "n3", Name: "pending", IsCompleted: false},
	}}, 0)

	if err != nil {
		t.Fatal(err)
	}
	if len(summaries) != 2 {
		t.Fatalf("summaries=%d, want 2 (só completas)", len(summaries))
	}
	if r.totalToolCallCount != 2 {
		t.Fatalf("totalToolCallCount=%d, want 2", r.totalToolCallCount)
	}
	if summaries[0].Status != "ok" || summaries[0].Origin != OriginMCPNative {
		t.Fatalf("summary[0] inesperado: %+v", summaries[0])
	}
	if summaries[1].Status != "error" {
		t.Fatalf("summary[1] inesperado: %+v", summaries[1])
	}
}

func TestAgenticLoopRunner_BuildErrorDoneEvent(t *testing.T) {
	svc := newTestAgentService(ServiceConfig{Emitter: events.NoopEmitter{}})
	r := newSeamRunner(svc, "c1", "t1")
	r.assistantMessageID = "am"
	r.surfaceOrigin = nil
	r.totalToolCallCount = 2
	r.toolsUsedSet = map[string]struct{}{"b": {}, "a": {}}
	r.lastUsage = llm.Usage{PromptTokens: 100, CompletionTokens: 20, CacheReadTokens: 5, CacheWriteTokens: 3, CacheMissTokens: 7}
	r.lastDiagnosticUsage = llm.Usage{
		CompletionTokens: 20, OutputTokensReported: true,
		ReasoningTokens: 4, ReasoningTokensReported: true,
	}
	r.lastFinish = llm.FinishInfo{
		Provider: "provider-1", Model: "model-1", OutputLimit: 4096, ResponseBytes: 0,
	}

	ev := r.buildErrorDoneEvent("boom", 1)
	if ev.Reason != "error" || ev.ErrorMessage != "boom" {
		t.Fatalf("reason/error inesperados: %+v", ev)
	}
	if ev.AssistantMessageID != "am" {
		t.Fatalf("assistantMessageID=%q", ev.AssistantMessageID)
	}
	if ev.IterationCount != 2 || ev.ToolCallCount != 2 || !ev.HadToolCalls {
		t.Fatalf("contadores inesperados: %+v", ev)
	}
	if len(ev.ToolsUsed) != 2 || ev.ToolsUsed[0] != "a" || ev.ToolsUsed[1] != "b" {
		t.Fatalf("toolsUsed não ordenado: %v", ev.ToolsUsed)
	}
	if ev.PromptTokens != 100 || ev.CompletionTokens != 20 || ev.CacheReadTokens != 5 || ev.CacheWriteTokens != 3 || ev.CacheMissTokens != 7 {
		t.Fatalf("tokens inesperados: %+v", ev)
	}
	if ev.Provider != "provider-1" || ev.Model != "model-1" || ev.EffectiveOutputLimit != 4096 ||
		ev.ResponseBytes == nil || *ev.ResponseBytes != 0 ||
		ev.OutputTokens == nil || *ev.OutputTokens != 20 ||
		ev.ReasoningTokens == nil || *ev.ReasoningTokens != 4 {
		t.Fatalf("diagnóstico terminal ausente: %+v", ev)
	}
}

func TestAgenticLoopRunner_FinishLimitReached(t *testing.T) {
	em := &captureEmitter{}
	svc := newTestAgentService(ServiceConfig{Emitter: em, MsgRepo: &mockMsgRepo{}})
	r := newSeamRunner(svc, "c1", "t1")
	r.maxIterations = 4
	r.totalToolCallCount = 1
	r.toolsUsedSet = map[string]struct{}{"x": {}}
	r.lastUsage = llm.Usage{
		CompletionTokens: 7, OutputTokensReported: true,
		ReasoningTokens: 5, ReasoningTokensReported: true,
	}
	r.lastDiagnosticUsage = r.lastUsage
	r.lastFinish = llm.FinishInfo{
		Reason: llm.FinishReasonToolCalls, RawReason: "tool_calls",
		Provider: "provider-1", Model: "modelo-1", OutputLimit: 20, ResponseBytes: 3,
	}

	r.finishLimitReached(context.Background())

	streamEvents := em.find("chat:stream")
	if len(streamEvents) != 2 {
		t.Fatalf("chat:stream=%d, want 2", len(streamEvents))
	}
	delta := streamEvents[0].data.(events.StreamEvent)
	if delta.Delta != limitReachedNotice || !delta.Diagnostic || !delta.Reset || delta.Done {
		t.Fatalf("delta de limite inesperado: %+v", delta)
	}
	if !streamEvents[1].data.(events.StreamEvent).Done {
		t.Fatal("chat:stream de limite deveria ser terminal (Done=true)")
	}
	done := em.find("chat:done")
	if len(done) != 1 {
		t.Fatalf("chat:done=%d, want 1", len(done))
	}
	d := done[0].data.(ports.DoneEvent)
	if d.Reason != "limit_reached" || d.IterationCount != 4 || d.ToolCallCount != 1 {
		t.Fatalf("chat:done de limite inesperado: %+v", d)
	}
	if d.FinishReason != "tool_calls" || d.RawReason != "tool_calls" ||
		d.Provider != "provider-1" || d.Model != "modelo-1" || d.EffectiveOutputLimit != 20 ||
		d.OutputTokens == nil || *d.OutputTokens != 7 ||
		d.ReasoningTokens == nil || *d.ReasoningTokens != 5 ||
		d.ResponseBytes == nil || *d.ResponseBytes != 3 {
		t.Fatalf("diagnóstico da última iteração ausente: %+v", d)
	}
}

func TestAgenticLoopRunner_FinishLimitReachedNaoReutilizaUsageAnterior(t *testing.T) {
	em := &captureEmitter{}
	svc := newTestAgentService(ServiceConfig{Emitter: em, MsgRepo: &mockMsgRepo{}})
	r := newSeamRunner(svc, "c1", "t1")
	r.maxIterations = 2
	r.lastUsage = llm.Usage{
		CompletionTokens: 7, Reported: true, OutputTokensReported: true,
		ReasoningTokens: 5, ReasoningTokensReported: true,
	}
	r.lastDiagnosticUsage = llm.Usage{}
	r.lastFinish = llm.FinishInfo{Reason: llm.FinishReasonToolCalls, RawReason: "tool_calls"}

	r.finishLimitReached(context.Background())

	done := em.find("chat:done")[0].data.(ports.DoneEvent)
	if done.CompletionTokens != 7 {
		t.Fatalf("contador legado deveria continuar disponível: %+v", done)
	}
	if done.OutputTokens != nil || done.ReasoningTokens != nil {
		t.Fatalf("usage anterior não pode vazar no diagnóstico da última iteração: %+v", done)
	}
}

func TestHasLegacyTokenCountersIgnoraUsageApenasDiagnostico(t *testing.T) {
	if hasLegacyTokenCounters(llm.Usage{
		Reported: true, CacheReadTokens: 4,
		ReasoningTokensReported: true,
	}) {
		t.Fatal("usage apenas de cache/reasoning não pode apagar contadores legados")
	}
	if !hasLegacyTokenCounters(llm.Usage{Reported: true, OutputTokensReported: true}) {
		t.Fatal("output zero explicitamente reportado é um contador legado válido")
	}
	if !hasLegacyTokenCounters(llm.Usage{Reported: true, CompletionTokens: 3}) {
		t.Fatal("contador de completion legado sem flag de presença deve ser preservado")
	}
}

func TestAgenticLoopRunner_FinishLimitReachedFalaOAviso(t *testing.T) {
	em := &captureEmitter{}
	var calls []speechCall
	speechAtEventCount := -1
	svc := newTestAgentService(ServiceConfig{
		Emitter: em,
		MsgRepo: &mockMsgRepo{},
		OnSpeechRequest: func(_ context.Context, convID, msgID string, role, text, origin, profileSlug string, interrupt bool) {
			speechAtEventCount = len(em.find("chat:done"))
			calls = append(calls, speechCall{convID, msgID, role, text, origin, profileSlug, interrupt})
		},
	})
	r := newSeamRunner(svc, "c1", "t1")
	r.maxIterations = 4

	r.finishLimitReached(context.Background())

	if len(calls) != 1 {
		t.Fatalf("OnSpeechRequest chamado %d vezes, want 1", len(calls))
	}
	got := calls[0]
	if got.text != limitReachedNotice {
		t.Fatalf("texto falado = %q, want %q", got.text, limitReachedNotice)
	}
	if got.role != "system" || got.origin != "system_message" {
		t.Fatalf("role/origin inesperados: role=%q origin=%q", got.role, got.origin)
	}
	// Com messageID a strategy backend_audio sintetizaria o texto do banco.
	if got.msgID != "" {
		t.Fatalf("aviso não persistido não pode carregar messageID, got=%q", got.msgID)
	}
	if !got.interrupt {
		t.Fatal("aviso terminal deveria interromper fala anterior")
	}
	// chat:done derruba os listeners do frontend: a fala precisa vir antes.
	if speechAtEventCount != 0 {
		t.Fatalf("OnSpeechRequest chamado depois de chat:done (done emitidos=%d)", speechAtEventCount)
	}
}

func TestAgenticLoopRunner_FinishLimitReachedSemCallbackNaoPanica(t *testing.T) {
	em := &captureEmitter{}
	svc := newTestAgentService(ServiceConfig{Emitter: em, MsgRepo: &mockMsgRepo{}})
	r := newSeamRunner(svc, "c1", "t1")
	r.maxIterations = 2

	r.finishLimitReached(context.Background())

	if len(em.find("chat:done")) != 1 {
		t.Fatal("chat:done não emitido com OnSpeechRequest nil")
	}
}

type compatibilityRetryProbeStreamer struct {
	state        *llm.CompatibilityState
	calls        int
	retryClaimed bool
}

func (s *compatibilityRetryProbeStreamer) StreamChat(_ context.Context, _ []llm.Message, _ llm.ChatParams, handler llm.StreamHandler, _ ...llm.ToolDefinition) {
	s.calls++
	if s.calls == 1 {
		handler.OnToolCalls([]llm.ToolCall{{ID: "call-1", Type: "function", Function: llm.FunctionCall{Name: "lookup", Arguments: `{}`}}}, "resultado intermediário", llm.Usage{}, "model")
		return
	}
	s.retryClaimed = s.state.LearnAndClaimRetry(context.Background(), llmcapabilities.CapabilityChatCompletions, llmcapabilities.FieldTemperature, "openai.chat.unsupported_parameter")
	handler.OnError("rejeição explícita")
}

func TestAgenticLoopBlocksCompatibilityRetryAfterEarlierIterationOutput(t *testing.T) {
	persistCalls := 0
	state := llm.NewCompatibilityState("model", 1, nil, func(context.Context, llmcapabilities.Capability, llmcapabilities.FieldKey, string) error {
		persistCalls++
		return nil
	})
	streamer := &compatibilityRetryProbeStreamer{state: state}
	runner := newSeamRunner(newTestAgentService(ServiceConfig{}), "conversation", "turn")
	runner.params.Compatibility = state
	runner.activeStreamer = streamer
	runner.newHandler = func(string, int) IterationHandler { return &testIterationHandler{} }

	first, firstErr, stop := runner.streamIteration(context.Background(), 0)
	if stop || firstErr != "" || len(first.ToolCalls) != 1 || first.FullResponse == "" {
		t.Fatalf("primeira iteração = %#v, err=%q, stop=%v", first, firstErr, stop)
	}
	_, secondErr, stop := runner.streamIteration(context.Background(), 1)
	if stop || secondErr == "" {
		t.Fatalf("segunda iteração deveria terminar com erro: err=%q stop=%v", secondErr, stop)
	}
	if streamer.retryClaimed || persistCalls != 0 {
		t.Fatalf("retry=%v persistCalls=%d após efeitos da iteração anterior", streamer.retryClaimed, persistCalls)
	}
}

// --- Cenários de loop completo ---

// multiIterToolStreamer emite tool_calls em toolIters iterações e depois conclui.
type multiIterToolStreamer struct {
	function     llm.FunctionCall
	toolIters    int
	beforeStream func(llm.ChatParams)
	calls        int
	lastMessages []llm.Message
}

func (s *multiIterToolStreamer) StreamChat(_ context.Context, messages []llm.Message, p llm.ChatParams, handler llm.StreamHandler, _ ...llm.ToolDefinition) {
	if s.beforeStream != nil {
		s.beforeStream(p)
	}
	s.lastMessages = messages
	if s.calls < s.toolIters {
		id := fmt.Sprintf("call-%d", s.calls)
		function := s.function
		if function.Name == "" {
			function = llm.FunctionCall{Name: "ok_tool", Arguments: `{}`}
		}
		handler.OnToolCalls([]llm.ToolCall{{ID: id, Type: "function", Function: function}}, "", llm.Usage{}, "m")
		s.calls++
		return
	}
	handler.OnDone("final", llm.Usage{}, "m")
	s.calls++
}

type outputLimitToolStreamer struct {
	calls          int
	repeatLimit    bool
	repairMessages []llm.Message
}

func (s *outputLimitToolStreamer) StreamChat(_ context.Context, messages []llm.Message, _ llm.ChatParams, handler llm.StreamHandler, _ ...llm.ToolDefinition) {
	if s.calls == 1 {
		s.repairMessages = append([]llm.Message(nil), messages...)
	}
	if s.calls == 0 || s.repeatLimit {
		llm.ReportFinishReason(handler, llm.FinishInfo{
			Reason:    llm.FinishReasonMaxTokens,
			RawReason: "length",
		})
		handler.OnToolCalls([]llm.ToolCall{{
			ID: "apparently-complete", Type: "function",
			Function: llm.FunctionCall{Name: "ok_tool", Arguments: `{"part":"discarded"}`},
		}, {
			ID:   fmt.Sprintf("truncated-%d", s.calls),
			Type: "function",
			Function: llm.FunctionCall{
				Name:      "ok_tool",
				Arguments: `{"path":"livro.md","content":"texto interrompido`,
			},
		}}, "", llm.Usage{}, "m")
		s.calls++
		return
	}
	if s.calls == 1 {
		llm.ReportFinishReason(handler, llm.FinishInfo{Reason: llm.FinishReasonToolCalls})
		handler.OnToolCalls([]llm.ToolCall{{ID: "repaired", Type: "function", Function: llm.FunctionCall{Name: "ok_tool", Arguments: `{"part":"requested"}`}}}, "", llm.Usage{}, "m")
		s.calls++
		return
	}
	llm.ReportFinishReason(handler, llm.FinishInfo{Reason: llm.FinishReasonStop, RawReason: "stop"})
	handler.OnDone("final", llm.Usage{}, "m")
	s.calls++
}

func newOutputLimitRunner(streamer llm.Streamer, svc *Service) *agenticLoopRunner {
	r := newSeamRunner(svc, "c1", "t1")
	r.assistantMessageID = "a1"
	r.messages = []llm.Message{{Role: "user", Content: "traduza o livro"}}
	r.activeStreamer = streamer
	r.newHandler = func(string, int) IterationHandler { return &testIterationHandler{} }
	r.maxIterations = 3
	return r
}

type recordingOutputLimitTool struct {
	okTool
	executed []string
}

func (t *recordingOutputLimitTool) Execute(_ context.Context, args json.RawMessage) (tools.ToolResult, error) {
	t.executed = append(t.executed, string(args))
	return tools.ToolResult{Content: "ok"}, nil
}

func TestRunAgenticLoop_MaxTokensBloqueiaToolEReformulaUmaVez(t *testing.T) {
	em := &captureEmitter{}
	streamer := &outputLimitToolStreamer{}
	tool := &recordingOutputLimitTool{}
	registry := tools.NewRegistry()
	registry.MustRegister(tool)
	executor := tools.NewExecutor(registry, tools.DefaultExecutorConfig())
	ledger := &agentTestLedger{rows: make(map[string]toolinvocations.Invocation)}
	svc := newTestAgentService(ServiceConfig{
		Emitter: em, MsgRepo: &toolMsgRepo{conversationID: "c1"},
		ToolExecutor: executor, ToolInvocations: toolinvocations.NewService(ledger, executor),
	})
	r := newOutputLimitRunner(streamer, svc)
	r.run(database.WithUserID(t.Context(), "user-1"))

	if streamer.calls != 3 {
		t.Fatalf("chamadas ao modelo=%d, want 3", streamer.calls)
	}
	if len(tool.executed) != 1 || tool.executed[0] != `{"part":"requested"}` {
		t.Fatalf("argumentos executados: %v", tool.executed)
	}
	if len(ledger.rows) != 1 {
		t.Fatalf("invocações persistidas: %d", len(ledger.rows))
	}
	for _, inv := range ledger.rows {
		if inv.ToolCallID != "repaired" || inv.Status != "succeeded" {
			t.Fatalf("invocação persistida: %s %s", inv.ToolCallID, inv.Status)
		}
	}
	if got := len(em.find("chat:tool_start")); got != 1 {
		t.Fatalf("tool_start=%d, want 1", got)
	}
	if len(streamer.repairMessages) < 2 {
		t.Fatal("mensagem de reformulação ausente")
	}
	control := streamer.repairMessages[len(streamer.repairMessages)-1]
	text := fmt.Sprint(control.Content)
	if control.Role != "user" || strings.Contains(text, "texto interrompido") {
		t.Fatalf("controle de reformulação inesperado: %#v", control)
	}
	for _, guidance := range []string{"operações incrementais", "gravações que se sobrescrevam", "nem repita uma criação", "nenhuma sequência suportada", "Não reenvie o mesmo conteúdo grande"} {
		if !strings.Contains(text, guidance) {
			t.Errorf("orientação ausente no controle: %q", guidance)
		}
	}
	done := em.find("chat:done")
	if len(done) != 1 || done[0].data.(ports.DoneEvent).Reason != "completed" {
		t.Fatalf("desfecho inesperado: %#v", done)
	}
	final := done[0].data.(ports.DoneEvent)
	if final.FinishReason != string(llm.FinishReasonStop) || final.RawReason != "stop" {
		t.Fatalf("finish reason anterior vazou para a iteração seguinte: %+v", final)
	}
}

func TestRunAgenticLoop_SegundoMaxTokensEncerraComoOutputLimit(t *testing.T) {
	em := &captureEmitter{}
	streamer := &outputLimitToolStreamer{repeatLimit: true}
	r := newOutputLimitRunner(streamer, newTestAgentService(ServiceConfig{Emitter: em, MsgRepo: &mockMsgRepo{}}))

	r.run(context.Background())

	if streamer.calls != 2 {
		t.Fatalf("chamadas ao modelo=%d, want 2", streamer.calls)
	}
	if got := len(em.find("chat:tool_start")); got != 0 {
		t.Fatalf("tool truncada foi executada: tool_start=%d", got)
	}
	done := em.find("chat:done")
	if len(done) != 1 {
		t.Fatalf("chat:done=%d, want 1", len(done))
	}
	if reason := done[0].data.(ports.DoneEvent).Reason; reason != "output_limit" {
		t.Fatalf("reason=%q, want output_limit", reason)
	}
	final := done[0].data.(ports.DoneEvent)
	if final.RawReason != "length" || final.FinishReason != string(llm.FinishReasonMaxTokens) {
		t.Fatalf("diagnóstico terminal perdido: %+v", final)
	}
	if final.OutputTokens != nil || final.ReasoningTokens != nil {
		t.Fatalf("usage ausente não pode virar zero reportado: %+v", final)
	}
}

func TestRunAgenticLoop_JSONInvalidoSemFinishReasonContinuaInvalidArgs(t *testing.T) {
	em := &captureEmitter{}
	registry := tools.NewRegistry()
	registry.MustRegister(okTool{})
	executor := tools.NewExecutor(registry, tools.DefaultExecutorConfig())
	svc := newTestAgentService(ServiceConfig{
		Emitter:         em,
		MsgRepo:         &toolMsgRepo{conversationID: "c1"},
		ToolExecutor:    executor,
		ToolInvocations: newAgentTestToolInvocations(registry),
	})
	streamer := &scriptedStreamer{call: llm.ToolCall{
		ID:   "malformed-1",
		Type: "function",
		Function: llm.FunctionCall{
			Name:      "ok_tool",
			Arguments: `{"incompleto":`,
		},
	}}
	r := newSeamRunner(svc, "c1", "t1")
	r.assistantMessageID = "a1"
	r.messages = []llm.Message{{Role: "user", Content: "use a ferramenta"}}
	r.activeStreamer = streamer
	r.newHandler = func(string, int) IterationHandler { return &testIterationHandler{} }
	r.maxIterations = 3

	r.run(context.Background())

	failures := em.find("chat:tool_failure")
	if len(failures) != 1 {
		t.Fatalf("tool_failure=%d, want 1", len(failures))
	}
	failure := failures[0].data.(ports.ToolFailureEvent)
	if failure.ErrorKind != string(tools.ErrorKindInvalidArgs) {
		t.Fatalf("erro=%q, want invalid_args", failure.ErrorKind)
	}
	done := em.find("chat:done")
	if len(done) != 1 || done[0].data.(ports.DoneEvent).Reason != "completed" {
		t.Fatalf("JSON inválido sem stop reason foi confundido com output_limit: %#v", done)
	}
}

func TestRunAgenticLoop_MultipleToolIterations_EmitsEventsInOrder(t *testing.T) {
	db, cleanup := setupAgenticToolCallDB(t)
	t.Cleanup(cleanup)

	ctx := database.WithUserID(context.Background(), "user-1")
	conv, err := database.CreateConversationWithContext(ctx, "t", "")
	if err != nil {
		t.Fatalf("create conv: %v", err)
	}
	turn, err := database.AddMessageWithContext(ctx, conv.ID, "user", "hi")
	if err != nil {
		t.Fatalf("create turn: %v", err)
	}
	if err := db.Create(&database.ToolCatalog{
		Name:               "ok_tool",
		DisplayName:        "ok_tool",
		Origin:             tools.ToolOriginBuiltin,
		AvailabilityStatus: tools.ToolAvailabilityAvailable,
	}).Error; err != nil {
		t.Fatalf("seed catalog: %v", err)
	}

	repo := toolinvocations.NewDBRepository(db)
	reg := tools.NewRegistry()
	reg.MustRegister(okTool{})
	exec := tools.NewExecutor(reg, tools.DefaultExecutorConfig())
	inv := toolinvocations.NewService(repo, exec)

	em := &captureEmitter{}
	msgRepo := &toolMsgRepo{conversationID: conv.ID}
	svc := newTestAgentService(ServiceConfig{Emitter: em, MsgRepo: msgRepo, ToolExecutor: exec, ToolInvocations: inv})

	streamer := &multiIterToolStreamer{toolIters: 2, beforeStream: func(p llm.ChatParams) {
		if p.StreamAttempts.Current() != 1 || !p.StreamAttempts.Retry() || p.StreamAttempts.Retry() {
			t.Fatal("cada chamada ao modelo deve receber as duas tentativas do perfil")
		}
	}}
	svc.RunAgenticLoop(ctx, nil, []llm.Message{{Role: "user", Content: "hi"}}, llm.ChatParams{MaxAgenticIterations: 5}, conv.ID, turn.ID, nil, streamer, nil, func(string, int) IterationHandler {
		return &testIterationHandler{}
	}, nil, true, 2)

	if got := len(em.find("chat:tool_start")); got != 2 {
		t.Fatalf("tool_start=%d, want 2", got)
	}
	if got := len(em.find("chat:tool_end")); got != 2 {
		t.Fatalf("tool_end=%d, want 2", got)
	}

	seg := em.find("chat:segment_done")
	if len(seg) != 3 {
		t.Fatalf("segment_done=%d, want 3", len(seg))
	}
	hasMore := 0
	for _, e := range seg {
		if e.data.(ports.SegmentDoneEvent).HasMore {
			hasMore++
		}
	}
	if hasMore != 2 {
		t.Fatalf("segment_done HasMore=%d, want 2", hasMore)
	}

	done := em.find("chat:done")
	if len(done) != 1 {
		t.Fatalf("chat:done=%d, want 1", len(done))
	}
	d := done[0].data.(ports.DoneEvent)
	if d.Reason != "completed" {
		t.Fatalf("reason=%q, want completed", d.Reason)
	}
	if d.IterationCount != 3 {
		t.Fatalf("IterationCount=%d, want 3", d.IterationCount)
	}
	if d.ToolCallCount != 2 {
		t.Fatalf("ToolCallCount=%d, want 2", d.ToolCallCount)
	}
	if len(d.ToolsUsed) != 1 || d.ToolsUsed[0] != "ok_tool" {
		t.Fatalf("ToolsUsed=%v", d.ToolsUsed)
	}

	// Trava a ordem/semântica dos eventos relevantes do protocolo (AEP-0040).
	var seq []string
	for _, e := range em.events {
		switch e.name {
		case "chat:tool_start", "chat:tool_end", "chat:segment_done", "chat:done":
			seq = append(seq, e.name)
		}
	}
	want := []string{
		"chat:tool_start", "chat:tool_end", "chat:segment_done",
		"chat:tool_start", "chat:tool_end", "chat:segment_done",
		"chat:segment_done", "chat:done",
	}
	if len(seq) != len(want) {
		t.Fatalf("sequência de eventos=%v, want %v", seq, want)
	}
	for i := range want {
		if seq[i] != want[i] {
			t.Fatalf("sequência de eventos[%d]=%q, want %q (seq=%v)", i, seq[i], want[i], seq)
		}
	}
}

// errTool retorna sempre um resultado de erro não classificado (sem ErrorKind).
type errTool struct{}

func (errTool) Name() string                { return "err_tool" }
func (errTool) Description() string         { return "always fails" }
func (errTool) Parameters() json.RawMessage { return json.RawMessage(`{"type":"object"}`) }
func (errTool) Execute(context.Context, json.RawMessage) (tools.ToolResult, error) {
	return tools.ToolResult{Content: "falhou", IsError: true}, nil
}

// twoToolsThenDoneStreamer emite duas tool calls (uma ok, uma com erro) na primeira
// iteração e conclui na segunda.
type twoToolsThenDoneStreamer struct{ calls int }

func (s *twoToolsThenDoneStreamer) StreamChat(_ context.Context, _ []llm.Message, _ llm.ChatParams, handler llm.StreamHandler, _ ...llm.ToolDefinition) {
	if s.calls == 0 {
		handler.OnToolCalls([]llm.ToolCall{
			{ID: "ok-1", Type: "function", Function: llm.FunctionCall{Name: "ok_tool", Arguments: `{}`}},
			{ID: "err-1", Type: "function", Function: llm.FunctionCall{Name: "err_tool", Arguments: `{}`}},
		}, "", llm.Usage{}, "m")
		s.calls++
		return
	}
	handler.OnDone("final", llm.Usage{}, "m")
	s.calls++
}

func TestRunAgenticLoop_PartialToolError_ContinuesAndCompletes(t *testing.T) {
	db, cleanup := setupAgenticToolCallDB(t)
	t.Cleanup(cleanup)

	ctx := database.WithUserID(context.Background(), "user-1")
	conv, err := database.CreateConversationWithContext(ctx, "t", "")
	if err != nil {
		t.Fatalf("create conv: %v", err)
	}
	turn, err := database.AddMessageWithContext(ctx, conv.ID, "user", "hi")
	if err != nil {
		t.Fatalf("create turn: %v", err)
	}
	for _, name := range []string{"ok_tool", "err_tool"} {
		if err := db.Create(&database.ToolCatalog{
			Name:               name,
			DisplayName:        name,
			Origin:             tools.ToolOriginBuiltin,
			AvailabilityStatus: tools.ToolAvailabilityAvailable,
		}).Error; err != nil {
			t.Fatalf("seed catalog %s: %v", name, err)
		}
	}

	repo := toolinvocations.NewDBRepository(db)
	reg := tools.NewRegistry()
	reg.MustRegister(okTool{})
	reg.MustRegister(errTool{})
	exec := tools.NewExecutor(reg, tools.DefaultExecutorConfig())
	inv := toolinvocations.NewService(repo, exec)

	em := &captureEmitter{}
	msgRepo := &toolMsgRepo{conversationID: conv.ID}
	svc := newTestAgentService(ServiceConfig{Emitter: em, MsgRepo: msgRepo, ToolExecutor: exec, ToolInvocations: inv})

	streamer := &twoToolsThenDoneStreamer{}
	svc.RunAgenticLoop(ctx, nil, []llm.Message{{Role: "user", Content: "hi"}}, llm.ChatParams{MaxAgenticIterations: 5}, conv.ID, turn.ID, nil, streamer, nil, func(string, int) IterationHandler {
		return &testIterationHandler{}
	}, nil, false, 0)

	ends := em.find("chat:tool_end")
	if len(ends) != 2 {
		t.Fatalf("tool_end=%d, want 2", len(ends))
	}
	statusByName := map[string]string{}
	for _, e := range ends {
		ev := e.data.(ports.ToolEndEvent)
		statusByName[ev.Name] = ev.Status
	}
	if statusByName["ok_tool"] != "ok" {
		t.Fatalf("ok_tool status=%q, want ok", statusByName["ok_tool"])
	}
	if statusByName["err_tool"] != "error" {
		t.Fatalf("err_tool status=%q, want error", statusByName["err_tool"])
	}

	done := em.find("chat:done")
	if len(done) != 1 {
		t.Fatalf("chat:done=%d, want 1", len(done))
	}
	d := done[0].data.(ports.DoneEvent)
	if d.Reason != "completed" {
		t.Fatalf("reason=%q, want completed (erro parcial não deve abortar)", d.Reason)
	}
	if d.ToolCallCount != 2 {
		t.Fatalf("ToolCallCount=%d, want 2", d.ToolCallCount)
	}
}

func TestAgentNaoRepeteLimiteDeTerminaisDesabilitado(t *testing.T) {
	cfg := terminal.DefaultManagerConfig()
	cfg.MaxSessions = 0
	manager := terminal.NewManager(cfg, nil)
	reads := 0
	reg := tools.NewRegistry()
	reg.MustRegister(shell.NewRunCommand(manager, nil, func(context.Context) (*allowlist.Allowlist, error) {
		reads++
		return &allowlist.Allowlist{AutoApprove: []string{"echo"}, DefaultAction: "confirm"}, nil
	}, t.TempDir()))
	executor := tools.NewExecutor(reg, tools.DefaultExecutorConfig())
	r := newSeamRunner(newTestAgentService(ServiceConfig{Emitter: &captureEmitter{}, ToolExecutor: executor, ToolInvocations: newAgentTestToolInvocations(reg)}), "c1", "t1")
	r.maxIterations = 3
	calls := []tools.ToolCall{{ID: "shell", Type: "function", Function: tools.FunctionCall{Name: "run_command", Arguments: `{"command":"echo ok","persistent":true}`}}}
	results := []tools.ToolExecutionResult{executor.ExecuteOne(t.Context(), calls[0])}
	retried := r.retryRetryableTools(t.Context(), calls, results, map[string]bool{}, 0)
	if len(retried) != 0 || reads != 1 || results[0].ErrorCode != shell.FailureSessionStart || results[0].Retryable {
		t.Fatalf("repetições=%v leituras=%d resultado=%+v", retried, reads, results[0])
	}
}

func TestToolContextCompactionContinuesWithoutReexecutingTool(t *testing.T) {
	for _, tc := range []struct {
		name                    string
		keep, calls, iterations int
		reason                  string
	}{
		{"resume o histórico anterior", 1, 2, 3, "completed"},
		{"última iteração", 1, 1, 1, "limit_reached"},
		{"preserva mínimo do perfil", 10, 1, 3, "error"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			em := &captureEmitter{}
			registry := tools.NewRegistry()
			registry.MustRegister(okTool{})
			svc := newTestAgentService(ServiceConfig{Emitter: em, MsgRepo: &toolMsgRepo{conversationID: "c1"},
				ToolExecutor: tools.NewExecutor(registry, tools.DefaultExecutorConfig()), ToolInvocations: newAgentTestToolInvocations(registry)})
			r := newSeamRunner(svc, "c1", "t1")
			r.assistantMessageID = "a1"
			r.params.ContextWindow = 120
			r.params.Model = "modelo-da-aba"
			r.messages = []llm.Message{{Role: "system", Content: "instrução"}, {Role: "user", Content: "pedido antigo"},
				{Role: "assistant", Content: strings.Repeat("x", 450)}, {Role: "user", Content: "pedido atual"}}
			summaries := 0
			r.compaction = &TurnCompaction{MinKeep: tc.keep, Summarize: func(_ context.Context, model, instructions, source string) (string, error) {
				summaries++
				if model != "modelo-da-aba" || !strings.Contains(source, "pedido antigo") || strings.Contains(source, "pedido atual") {
					t.Fatal("intervalo ou modelo incorreto")
				}
				for _, want := range []string{"same language as the conversation", "established findings from open questions", "finding together with the source reference"} {
					if !strings.Contains(instructions, want) {
						t.Errorf("instrução ausente no pedido de compactação do turno: %q", want)
					}
				}
				return "contexto anterior", nil
			}}
			streamer := &multiIterToolStreamer{toolIters: 1}
			r.activeStreamer = streamer
			r.newHandler = func(string, int) IterationHandler { return &testIterationHandler{} }
			r.maxIterations = tc.iterations
			r.run(context.Background())
			done := em.find("chat:done")
			if len(done) != 1 || done[0].data.(ports.DoneEvent).Reason != tc.reason || streamer.calls != tc.calls || len(em.find("chat:tool_start")) != 1 || len(em.find("chat:tool_end")) != 1 {
				t.Fatalf("eventos=%v chamadas=%d", done, streamer.calls)
			}
			if tc.calls == 2 {
				got := streamer.lastMessages
				last := got[len(got)-1]
				if summaries != 1 || last.Role != "tool" || last.Content != "ok" || last.ToolCallID != "call-0" || got[len(got)-3].Content != "pedido atual" {
					t.Fatalf("resumo ou resultado da tool perdido: %#v", got)
				}
			} else if summaries != 0 {
				t.Fatal("resumiu as mensagens protegidas")
			}
		})
	}
}

func TestCompactionPreservesRequestAndOutputRepair(t *testing.T) {
	r := &agenticLoopRunner{maxIterations: 4, messages: markCompactionTarget([]llm.Message{
		{Role: "user", Content: "pergunta antiga"}, {Role: "assistant", Content: "resposta antiga"}, {Role: "user", Content: "pedido original"},
	})}
	if !r.recoverOutputLimitedToolCalls(context.Background(), AgenticResult{ToolCalls: []llm.ToolCall{{Function: llm.FunctionCall{Name: "tool"}}}}, 0) {
		t.Fatal("faltou instrução de reparo")
	}
	r.messages = append(r.messages, llm.Message{Role: "assistant", ToolCalls: []llm.ToolCall{{ID: "reparada"}}})
	spans := compactableRanges(r.messages, 1, false)
	if len(spans) != 1 || spans[0] != (historySpan{0, 2}) {
		t.Fatalf("intervalos %v devem preservar pedido, reparo e chamada pendente", spans)
	}
}

func TestToolContextNeedsBothEligibleSpans(t *testing.T) {
	history := []llm.Message{{Role: "user", Content: strings.Repeat("a", 850)}, {Role: "assistant", Content: "anterior"},
		{Role: "user", Content: "pedido", TurnContextTarget: true}, {Role: "assistant", ToolCalls: []llm.ToolCall{{ID: "antiga"}}},
		{Role: "tool", ToolCallID: "antiga", Content: strings.Repeat("b", 800)}, {Role: "assistant", ToolCalls: []llm.ToolCall{{ID: "pendente"}}}}
	var sources []string
	r := &agenticLoopRunner{messages: history, params: llm.ChatParams{ContextWindow: 190}, compaction: &TurnCompaction{MinKeep: 1, Summarize: func(_ context.Context, _, _, source string) (string, error) {
		sources = append(sources, source)
		return "resumo", nil
	}}}
	results := []tools.ToolExecutionResult{{Result: tools.ToolResult{Content: "resultado integral"}}}
	contents := []string{"resultado integral"}
	if !r.prepareToolContext(context.Background(), 1, results, contents) || len(sources) != 2 || contents[0] != "resultado integral" || r.messages[len(r.messages)-1].ToolCalls[0].ID != "pendente" {
		t.Fatalf("chamadas=%d resultados=%v", len(sources), contents)
	}

	// O lote pendente cresceu. Ambas as faixas contêm apenas o que a primeira
	// compactação produziu (par user/assistant e resumo assistant isolado).
	raw := strings.Repeat("novo resultado ", 100)
	batch := []tools.ToolExecutionResult{{Result: tools.ToolResult{Content: raw, RawExact: true}}}
	contents = []string{raw}
	if !r.prepareToolContext(t.Context(), 2, batch, contents) || contents[0] == raw || contents[0] == "" {
		t.Fatal("esperava o diagnóstico do resultado exato que não coube")
	}
	if len(sources) != 2 || batch[0].Result.Content != raw {
		t.Fatalf("resumo isolado reprocessado ou resultado original alterado: chamadas=%d", len(sources))
	}

	// Um resultado consumido passa a integrar a faixa junto ao resumo anterior.
	r.messages = append(r.messages, llm.Message{Role: "tool", ToolCallID: "pendente", Content: contents[0]},
		llm.Message{Role: "assistant", ToolCalls: []llm.ToolCall{{ID: "atual"}}})
	// Escolhe um lote que só cabe depois de liberar as mensagens já consumidas.
	result := strings.Repeat("x", 360)
	results[0].Result.Content = result
	contents = []string{result}
	if !r.prepareToolContext(t.Context(), 3, results, contents) || len(sources) != 3 ||
		!strings.Contains(sources[2], "pendente") || !strings.Contains(sources[2], "Resumo do histórico anterior") ||
		strings.Contains(sources[2], "pedido") || strings.Contains(sources[2], "atual") ||
		contents[0] != result || r.messages[len(r.messages)-1].ToolCalls[0].ID != "atual" {
		t.Fatalf("faixa mista ou lote atual incorreto: chamadas=%d resultado=%v", len(sources), contents)
	}
}

// A mesma ferramenta produz resultados que cabem individualmente, mas pressionam
// a janela quando a rodada anterior ainda faz parte do mínimo protegido.
type compactionTool struct{ okTool }

func (compactionTool) Execute(context.Context, json.RawMessage) (tools.ToolResult, error) {
	return tools.ToolResult{Content: strings.Repeat("resultado ", 100)}, nil
}

func TestToolContextSkipsIsolatedSummaryAcrossToolIterations(t *testing.T) {
	em := &captureEmitter{}
	reg := tools.NewRegistry()
	reg.MustRegister(compactionTool{})
	svc := newTestAgentService(ServiceConfig{Emitter: em, MsgRepo: &toolMsgRepo{conversationID: "c1"},
		ToolExecutor: tools.NewExecutor(reg, tools.DefaultExecutorConfig()), ToolInvocations: newAgentTestToolInvocations(reg)})
	r := newSeamRunner(svc, "c1", "t1")
	r.assistantMessageID = "a1"
	r.maxIterations = 3
	r.params.ContextWindow = 450
	r.messages = []llm.Message{{Role: "user", Content: "antigo"}, {Role: "assistant", Content: strings.Repeat("x", 2000)},
		{Role: "user", Content: "intermediário"}, {Role: "assistant", Content: "entendido"}, {Role: "user", Content: "pedido atual"}}
	var calls int
	r.compaction = &TurnCompaction{MinKeep: 3, Summarize: func(context.Context, string, string, string) (string, error) { calls++; return "contexto", nil }}
	streamer := &multiIterToolStreamer{toolIters: 2}
	r.activeStreamer = streamer
	r.newHandler = func(string, int) IterationHandler { return &testIterationHandler{} }
	r.run(t.Context())
	done := em.find("chat:done")
	if len(done) != 1 || done[0].data.(ports.DoneEvent).Reason != "completed" || calls != 1 || streamer.calls != 3 || len(em.find("chat:tool_end")) != 2 {
		t.Fatalf("término=%v resumos=%d chamadas ao modelo=%d", done, calls, streamer.calls)
	}
	msgs := streamer.lastMessages
	last := len(msgs) - 1
	if last < 4 || msgs[last-4].Content != "pedido atual" || msgs[last-2].ToolCallID != "call-0" || msgs[last].ToolCallID != "call-1" ||
		msgs[last-2].Content != strings.Repeat("resultado ", 100) || msgs[last].Content == msgs[last-2].Content || msgs[last].Content == "" {
		t.Fatal("pedido, vínculos das ferramentas ou redução do segundo resultado incorretos")
	}
}

func TestToolContextGainChangesDeliveredResult(t *testing.T) {
	for _, tc := range []struct {
		name          string
		gain, missing int
		raw           bool
	}{
		{"um token completa o lote", 1, 1, true},
		{"ganho parcial amplia a página", 54, 2000, false},
		{"ganho parcial mantém diagnóstico raw", 54, 2000, true},
		{"grande ganho completa o lote", 69016, 65000, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := database.WithUserID(t.Context(), "teste")
			// O histórico original ocupa exatamente tc.gain tokens a mais que seu resumo.
			old := turnSummaryMessages("user", "x")
			old[0].TurnCompactionSummary, old[1].TurnCompactionSummary = false, false
			old[1].Content = old[1].Content.(string) + strings.Repeat("a", 4*tc.gain)
			r := &agenticLoopRunner{params: llm.ChatParams{ContextWindow: 2*tc.gain + 1000}, messages: append(old, llm.Message{Role: "user", TurnContextTarget: true, Content: "pedido"})}
			room := PreCheckContextWindow(r.params.ContextWindow, 0, r.messages, []string{""}, false).AvailableTokens
			raw := strings.Repeat("~", 4*(room+tc.missing))
			batch := []tools.ToolExecutionResult{{Result: tools.ToolResult{Content: raw, RawExact: tc.raw}}}
			without, with := []string{raw}, []string{raw}
			if !r.prepareToolContext(ctx, 1, batch, without) || without[0] == raw {
				t.Fatal("esperava lote reduzido antes da compactação")
			}
			calls := 0
			r.compaction = &TurnCompaction{MinKeep: 1, Summarize: func(context.Context, string, string, string) (string, error) { calls++; return "x", nil }}
			if !r.prepareToolContext(ctx, 2, batch, with) || calls != 1 || batch[0].Result.Content != raw {
				t.Fatal("compactação ou preservação do original incorreta")
			}
			switch {
			case tc.gain >= tc.missing:
				if with[0] != raw {
					t.Fatal("o lote deveria caber inteiro")
				}
			case tc.raw:
				if !strings.Contains(with[0], "raw_result_too_large") || !strings.Contains(without[0], "raw_result_too_large") || !strings.Contains(with[0], "budget de contexto") || strings.Contains(with[0], "~") {
					t.Fatal("diagnóstico integral inesperado")
				}
			default:
				if strings.Count(with[0], "~") <= strings.Count(without[0], "~") || with[0] == raw {
					t.Fatal("esperava uma página maior com o ganho parcial")
				}
			}
		})
	}
}

func TestReadFileAppliesMatchingRulesToNextModelRequest(t *testing.T) {
	dir := t.TempDir()
	rules := filepath.Join(dir, ".cursor", "rules")
	if err := os.MkdirAll(rules, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(rules, "docs.mdc"), []byte("---\nglobs: '**/*.md'\n---\nREGRA_DA_LEITURA"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "guia.md"), []byte("conteúdo"), 0600); err != nil {
		t.Fatal(err)
	}
	ctx := invocationctx.WithWorkspace(t.Context(), dir)
	ctx = contextrules.WithTurn(ctx, (contextrules.Provider{}).NewTurn(ctx, contextprovider.BuildRequest{}, nil))
	reg := tools.NewRegistry()
	reg.MustRegister(filesystem.NewReadFile(dir))
	r := newSeamRunner(newTestAgentService(ServiceConfig{Emitter: &captureEmitter{}, MsgRepo: &toolMsgRepo{conversationID: "c1"},
		ToolExecutor: tools.NewExecutor(reg, tools.DefaultExecutorConfig()), ToolInvocations: newAgentTestToolInvocations(reg)}), "c1", "t1")
	r.assistantMessageID = "a1"
	r.maxIterations = 2
	r.messages = []llm.Message{{Role: "user", Content: "Consulte o guia", TurnContextTarget: true}}
	stream := &multiIterToolStreamer{toolIters: 1, function: llm.FunctionCall{Name: "read_file", Arguments: `{"path":"guia.md"}`}}
	r.activeStreamer = stream
	r.newHandler = func(string, int) IterationHandler { return &testIterationHandler{} }
	r.run(ctx)
	for _, m := range stream.lastMessages {
		if content, ok := m.Content.(string); stream.calls == 2 && m.Role == "user" && ok && strings.Contains(content, "REGRA_DA_LEITURA") {
			return
		}
	}
	t.Fatalf("regra ausente na chamada seguinte: chamadas=%d mensagens=%+v", stream.calls, stream.lastMessages)
}
