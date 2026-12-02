package toolinvocations

import (
	"assistente/internal/tools/filesystem"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"assistente/internal/database"
	"assistente/internal/tools"

	"gorm.io/gorm"
)

type unboundedOrphanChatRepository struct {
	Repository
	cleanCalled bool
}

func (r *unboundedOrphanChatRepository) CleanOrphanChat(context.Context) (int, error) {
	r.cleanCalled = true
	return 5, nil
}

func TestCleanOrphanChatBatchRejectsUnboundedRepository(t *testing.T) {
	repo := &unboundedOrphanChatRepository{}
	service := NewService(repo, nil)

	deleted, more, err := service.CleanOrphanChatBatch(context.Background(), 1)
	if !errors.Is(err, ErrOrphanChatBatchUnsupported) {
		t.Fatalf("batch error = %v, want %v", err, ErrOrphanChatBatchUnsupported)
	}
	if deleted != 0 || more {
		t.Fatalf("batch result = (%d, %v), want (0, false)", deleted, more)
	}
	if repo.cleanCalled {
		t.Fatal("batch path fell back to unbounded cleanup")
	}
}

func TestOutputForPersistence_CapsLargeOutputAndDropsLargeMetadata(t *testing.T) {
	max := 256
	svc := &Service{persistMaxResultSize: max}

	result := tools.ToolResult{
		Content: strings.Repeat("x", 4096),
		Metadata: map[string]any{
			"huge": strings.Repeat("m", 4096),
		},
	}

	out := svc.outputForPersistence(result)
	if len(out) == 0 {
		t.Fatal("expected non-empty output")
	}
	if len(out) > max {
		t.Fatalf("persisted output size = %d, want <= %d", len(out), max)
	}
	var payload map[string]any
	if err := json.Unmarshal(out, &payload); err != nil {
		t.Fatalf("persisted output is not valid JSON: %v (out=%q)", err, string(out))
	}
	if _, ok := payload["content"].(string); !ok {
		t.Fatalf("expected content string, got=%T", payload["content"])
	}
	if _, ok := payload["is_error"].(bool); !ok {
		t.Fatalf("expected is_error bool, got=%T", payload["is_error"])
	}
	// Metadata arbitrária é removida, mas o marcador compacto de omissão fica.
	metadata, _ := payload["metadata"].(map[string]any)
	if metadata["omitted_for_persistence"] != true {
		t.Fatalf("expected compact omission marker, got=%v", payload["metadata"])
	}
}

func TestBuildInvocationMetadataPersistsOnlyNativeSearchPresentation(t *testing.T) {
	svc := &Service{}
	call := tools.ToolCall{Function: tools.FunctionCall{Name: "search_files", Arguments: `{}`}}
	presentation := tools.SearchResultPresentation{Version: 1, Total: 1, Items: []tools.SearchResultItem{{Kind: "file", Title: "main.go"}}}
	metadata := svc.buildInvocationMetadata(call, 1, 2, false, tools.ToolResult{Metadata: map[string]any{
		tools.SearchResultPresentationMetadataKey: presentation,
	}}, tools.MCPToolIdentity{})
	var payload map[string]json.RawMessage
	if err := json.Unmarshal(metadata, &payload); err != nil {
		t.Fatal(err)
	}
	if _, ok := payload[tools.SearchResultPresentationMetadataKey]; !ok {
		t.Fatalf("contrato de busca não persistido: %s", metadata)
	}

	mcp := svc.buildInvocationMetadata(call, 1, 2, true, tools.ToolResult{Metadata: map[string]any{
		tools.SearchResultPresentationMetadataKey: presentation,
	}}, tools.MCPToolIdentity{})
	if strings.Contains(string(mcp), tools.SearchResultPresentationMetadataKey) {
		t.Fatalf("metadata de integração externa não deveria virar apresentação: %s", mcp)
	}
}

func TestOutputForPersistence_DropsNonSerializableMetadataAndStillCapsSize(t *testing.T) {
	max := 256
	svc := &Service{persistMaxResultSize: max}

	result := tools.ToolResult{
		Content:  strings.Repeat("y", 4096),
		IsError:  true,
		Metadata: map[string]any{"bad": func() {}},
	}

	out := svc.outputForPersistence(result)
	if len(out) == 0 {
		t.Fatal("expected non-empty output")
	}
	if len(out) > max {
		t.Fatalf("persisted output size = %d, want <= %d", len(out), max)
	}
	var payload map[string]any
	if err := json.Unmarshal(out, &payload); err != nil {
		t.Fatalf("persisted output is not valid JSON: %v (out=%q)", err, string(out))
	}
	if payload["is_error"] != true {
		t.Fatalf("expected is_error=true, got=%v", payload["is_error"])
	}
	metadata, _ := payload["metadata"].(map[string]any)
	if metadata["omitted_for_persistence"] != true {
		t.Fatalf("expected compact omission marker, got=%v", payload["metadata"])
	}
}

func TestOutputForPersistenceTinyLimitHydratesAsExplicitOmission(t *testing.T) {
	for _, max := range []int{1, len(`{"content":"","is_error":true}`)} {
		svc := &Service{persistMaxResultSize: max}
		out := svc.outputForPersistence(tools.ToolResult{Content: strings.Repeat("x", 4096)})
		if string(out) != persistenceOmissionSentinel || len(out) > svc.persistMaxResultSize {
			t.Fatalf("max=%d: sentinela inválido: %q", max, out)
		}
		persisted := ExtractToolInvocationResult(string(out))
		if !persisted.IsError || persisted.Failure == nil ||
			persisted.Failure.Code != "result_omitted_for_persistence" ||
			persisted.Metadata["omitted_for_persistence"] != true {
			t.Fatalf("max=%d: omissão reidratada como sucesso: %+v", max, persisted)
		}
	}
}

func TestOutputForPersistenceMarksMetadataReductionWhenContentFits(t *testing.T) {
	svc := &Service{persistMaxResultSize: 256}
	result := tools.ToolResult{
		Content:  "conteúdo íntegro",
		Metadata: map[string]any{"http": strings.Repeat("x", 4096)},
	}
	persisted := ExtractToolInvocationResult(string(svc.outputForPersistence(result)))
	if persisted.Content != result.Content {
		t.Fatalf("conteúdo que cabia foi alterado: %+v", persisted)
	}
	if persisted.Metadata["omitted_for_persistence"] != true {
		t.Fatalf("redução de metadata não foi sinalizada: %+v", persisted.Metadata)
	}
}

func TestOutputForPersistence_PreservesResultAnnotations(t *testing.T) {
	svc := &Service{persistMaxResultSize: 4096}
	result := tools.ToolResult{
		Content: "# Manual",
		Annotations: &tools.ResultAnnotations{
			DocumentProjection: &tools.DocumentProjectionAnnotation{
				Source:   "manual.docx",
				Format:   "docx",
				ReadOnly: true,
			},
		},
	}

	out := svc.outputForPersistence(result)
	var payload struct {
		Annotations tools.ResultAnnotations `json:"annotations"`
	}
	if err := json.Unmarshal(out, &payload); err != nil {
		t.Fatal(err)
	}
	projection := payload.Annotations.DocumentProjection
	if projection == nil || projection.Source != "manual.docx" || !projection.ReadOnly {
		t.Fatalf("annotations=%+v", payload.Annotations)
	}
}

func TestOutputForPersistenceRemovesWindowWhenContentIsReduced(t *testing.T) {
	svc := &Service{persistMaxResultSize: 256}
	result := tools.ToolResult{
		Content: strings.Repeat("x", 4096),
		Annotations: &tools.ResultAnnotations{
			DocumentProjection: &tools.DocumentProjectionAnnotation{
				Source: "manual.pdf", Format: "pdf", ReadOnly: true,
			},
			OutputWindow: &tools.OutputWindowAnnotation{
				HasMore: true, Unit: "bytes", Returned: 4096, Total: 8192,
				NextOffset: 4096, ResultID: "tool-result-efemero",
			},
		},
	}
	persisted := ExtractToolInvocationResult(string(svc.outputForPersistence(result)))
	if persisted.Annotations != nil {
		t.Fatalf("contrato parcial sobreviveu à omissão: %+v", persisted.Annotations)
	}
	if !strings.Contains(persisted.Content, "omitted") {
		t.Fatalf("omissão explícita ausente: %+v", persisted)
	}
}

func TestOutputForPersistenceOmitsEphemeralPreviewEvenWhenItFits(t *testing.T) {
	svc := &Service{persistMaxResultSize: 4096}
	result := tools.ToolResult{
		Content:  "prefixo",
		Metadata: map[string]any{"result_id": "tool-result-efemero"},
		Annotations: &tools.ResultAnnotations{OutputWindow: &tools.OutputWindowAnnotation{
			HasMore: true, Unit: "bytes", Returned: 7, Total: 1000,
			NextOffset: 7, ResultID: "tool-result-efemero", OriginalBytes: 1000,
		}},
	}
	persisted := ExtractToolInvocationResult(string(svc.outputForPersistence(result)))
	if persisted.Annotations != nil || strings.Contains(persisted.Content, result.Content) {
		t.Fatalf("prévia efêmera foi persistida como completa: %+v", persisted)
	}
	if !strings.Contains(persisted.Content, "omitted") {
		t.Fatalf("omissão explícita ausente: %+v", persisted)
	}
}

func TestOutputForPersistenceOmitsEphemeralPreviewWithoutSizeLimit(t *testing.T) {
	svc := &Service{persistMaxResultSize: 0}
	result := tools.ToolResult{
		Content:  "prefixo",
		Metadata: map[string]any{"result_id": "tool-result-efemero"},
		Annotations: &tools.ResultAnnotations{OutputWindow: &tools.OutputWindowAnnotation{
			HasMore: true, Unit: "bytes", Returned: 7, Total: 1000,
			NextOffset: 7, ResultID: "tool-result-efemero", OriginalBytes: 1000,
		}},
	}
	persisted := ExtractToolInvocationResult(string(svc.outputForPersistence(result)))
	if persisted.Annotations != nil || strings.Contains(persisted.Content, result.Content) ||
		strings.Contains(string(svc.outputForPersistence(result)), "tool-result-efemero") {
		t.Fatalf("budget ilimitado persistiu ID efêmero: %+v", persisted)
	}
	if !strings.Contains(persisted.Content, "omitted") {
		t.Fatalf("omissão não foi explícita: %+v", persisted)
	}
}

func TestOutputForPersistenceKeepsCompleteFinalPageWithoutEphemeralID(t *testing.T) {
	svc := &Service{persistMaxResultSize: 4096}
	result := tools.ToolResult{
		Content:  "página final exata",
		RawExact: true,
		Metadata: map[string]any{"result_id": "tool-result-efemero", "source": "read_tool_result"},
		Annotations: &tools.ResultAnnotations{OutputWindow: &tools.OutputWindowAnnotation{
			HasMore: false, Unit: "bytes", Offset: 100, Returned: 18, Total: 118,
			ResultID: "tool-result-efemero", OriginalBytes: 118,
		}},
	}
	persisted := ExtractToolInvocationResult(string(svc.outputForPersistence(result)))
	if persisted.Content != result.Content || !persisted.RawExact {
		t.Fatalf("página final completa foi omitida: %+v", persisted)
	}
	if persisted.Annotations.OutputWindow.ResultID != "" {
		t.Fatalf("result_id efêmero sobreviveu: %+v", persisted.Annotations.OutputWindow)
	}
	if _, ok := persisted.Metadata["result_id"]; ok {
		t.Fatalf("result_id efêmero sobreviveu na metadata: %+v", persisted.Metadata)
	}
}

func TestOutputForPersistenceOmitsExactContentInsteadOfCutting(t *testing.T) {
	svc := &Service{persistMaxResultSize: 256}
	for _, result := range []tools.ToolResult{
		{Content: `{"value":"` + strings.Repeat("x", 4096) + `"}`, Structured: true},
		{Content: strings.Repeat("raw-", 4096), RawExact: true},
		{Content: `"` + strings.Repeat("x", 4096) + `"`},
	} {
		persisted := ExtractToolInvocationResult(string(svc.outputForPersistence(result)))
		if strings.Contains(persisted.Content, result.Content[:100]) {
			t.Fatalf("resultado exato foi persistido parcialmente: %q", persisted.Content)
		}
		if !strings.Contains(persisted.Content, "omitted") {
			t.Fatalf("omissão explícita ausente: %+v", persisted)
		}
	}
}

func TestOutputForPersistenceRestoresRawExactSemModelEnvelope(t *testing.T) {
	svc := &Service{persistMaxResultSize: 4096}
	result := tools.ToolResult{
		Content:  "texto projetado",
		RawExact: true,
		Annotations: &tools.ResultAnnotations{DocumentProjection: &tools.DocumentProjectionAnnotation{
			Source: "manual.pdf", Format: "pdf", ReadOnly: true,
		}},
	}
	persisted := ExtractToolInvocationResult(string(svc.outputForPersistence(result)))
	if !persisted.RawExact || persisted.Annotations == nil {
		t.Fatalf("contrato raw/proveniência não foi reidratado: %+v", persisted)
	}
	if got := tools.ContentForModel(persisted); got != result.Content {
		t.Fatalf("raw reidratado recebeu envelope: %q", got)
	}
}

func TestExtractToolInvocationResultRestoresProjectionAnnotations(t *testing.T) {
	raw := `{"content":"# Manual","is_error":false,"annotations":{"document_projection":{"source":"manual.docx","format":"docx","read_only":true}}}`
	result := ExtractToolInvocationResult(raw)
	if result.Annotations == nil || result.Annotations.DocumentProjection == nil {
		t.Fatalf("annotations=%+v", result.Annotations)
	}
	modelResult := tools.ContentForModel(result)
	if !strings.Contains(modelResult, `"format":"docx"`) || !strings.HasSuffix(modelResult, "# Manual") {
		t.Fatalf("model result=%q", modelResult)
	}
}

type echoTool struct{}
type disconnectingMCPTool struct {
	echoTool
	registry *tools.Registry
}

func (disconnectingMCPTool) MCPIdentity() tools.MCPToolIdentity {
	return tools.MCPToolIdentity{ServerSlug: "original", ToolName: "search"}
}

func (t disconnectingMCPTool) Execute(context.Context, json.RawMessage) (tools.ToolResult, error) {
	t.registry.Unregister("echo")
	t.registry.MustRegister(echoTool{})
	return tools.ToolResult{Content: "ok"}, nil
}

func TestServicePreservesExecutedIdentityAfterRegistryReplacement(t *testing.T) {
	repo, user, _ := setupRepositoryTest(t)
	registry := tools.NewRegistry()
	registry.MustRegister(disconnectingMCPTool{registry: registry})
	svc := NewService(repo, tools.NewExecutor(registry, tools.DefaultExecutorConfig()))
	result := svc.Execute(user, ExecuteRequest{
		Call:   tools.ToolCall{ID: "identity", Function: tools.FunctionCall{Name: "echo", Arguments: `{}`}},
		Origin: Origin{Type: OriginChat, ID: "turn-1"},
	})
	if !result.Persisted || result.Execution.Result.IsError {
		t.Fatalf("execution failed: %+v", result)
	}
	stored, err := repo.Get(user, result.Invocation.ID)
	if err != nil {
		t.Fatal(err)
	}
	var payload struct {
		Display struct {
			Name   string `json:"name"`
			Origin string `json:"origin"`
			Server string `json:"server_label"`
		} `json:"display"`
	}
	if err := json.Unmarshal(stored.Metadata, &payload); err != nil {
		t.Fatal(err)
	}
	if payload.Display.Name != "search" || payload.Display.Server != "original" || payload.Display.Origin != "mcp_bridge" {
		t.Fatalf("identity replaced by current registry: %s", stored.Metadata)
	}
}

type countingTool struct{ calls *int }

func TestServiceUsesBuiltinIdentityWhenBridgeIsReplacedBeforeExecution(t *testing.T) {
	repo, user, _ := setupRepositoryTest(t)
	registry := tools.NewRegistry()
	registry.MustRegister(disconnectingMCPTool{registry: registry})
	svc := NewService(repo, tools.NewExecutor(registry, tools.DefaultExecutorConfig()))
	result := svc.Execute(user, ExecuteRequest{
		Call:   tools.ToolCall{ID: "replaced", Function: tools.FunctionCall{Name: "echo", Arguments: `{}`}},
		Origin: Origin{Type: OriginChat, ID: "turn-1"},
		BeforeExecute: func(context.Context) error {
			registry.Unregister("echo")
			registry.MustRegister(echoTool{})
			return nil
		},
	})
	if !result.Persisted || result.Execution.Result.IsError || result.Execution.MCPIdentity != nil {
		t.Fatalf("unexpected execution: %+v", result)
	}
	stored, err := repo.Get(user, result.Invocation.ID)
	if err != nil {
		t.Fatal(err)
	}
	var payload struct {
		Display struct {
			Origin string `json:"origin"`
		} `json:"display"`
	}
	if err := json.Unmarshal(stored.Metadata, &payload); err != nil {
		t.Fatal(err)
	}
	if payload.Display.Origin != "builtin" {
		t.Fatalf("stale identity: %s", stored.Metadata)
	}
}

func (echoTool) Name() string { return "echo" }
func (echoTool) Description() string {
	return "echo"
}

type createFailRepository struct {
	Repository
	err error
}

func (r createFailRepository) Create(context.Context, *Invocation, ...CreateOptions) error {
	return r.err
}
func (echoTool) Parameters() json.RawMessage {
	return json.RawMessage(`{"type":"object","properties":{"value":{"type":"string"}}}`)
}
func (echoTool) Execute(_ context.Context, args json.RawMessage) (tools.ToolResult, error) {
	return tools.ToolResult{Content: string(args)}, nil
}
func (countingTool) Name() string        { return "echo" }
func (countingTool) Description() string { return "counting" }
func (countingTool) Parameters() json.RawMessage {
	return json.RawMessage(`{"type":"object"}`)
}
func (t countingTool) Execute(context.Context, json.RawMessage) (tools.ToolResult, error) {
	*t.calls++
	return tools.ToolResult{Content: "executed"}, nil
}

func TestServiceSemRepositorioNaoExecutaTool(t *testing.T) {
	calls := 0
	registry := tools.NewRegistry()
	registry.MustRegister(countingTool{calls: &calls})
	service := NewService(nil, tools.NewExecutor(registry, tools.DefaultExecutorConfig()))
	result := service.Execute(context.Background(), ExecuteRequest{
		Call:   tools.ToolCall{ID: "closed", Function: tools.FunctionCall{Name: "echo", Arguments: `{}`}},
		Origin: Origin{Type: OriginToolCatalog, ID: "catalog"},
	})
	if calls != 0 {
		t.Fatalf("tool executou sem ledger: %d", calls)
	}
	if !result.Execution.Result.IsError || result.Persisted {
		t.Fatalf("falha fechada inválida: %+v", result)
	}
}

func TestServiceExecutesAndPersistsInvocation(t *testing.T) {
	repo, userA, _ := setupRepositoryTest(t)
	registry := tools.NewRegistry()
	registry.MustRegister(echoTool{})
	svc := NewService(repo, tools.NewExecutor(registry, tools.DefaultExecutorConfig()))

	result := svc.Execute(userA, ExecuteRequest{
		Call: tools.ToolCall{
			ID:   "call-1",
			Type: "function",
			Function: tools.FunctionCall{
				Name:      "echo",
				Arguments: `{"value":"ok"}`,
			},
		},
		Origin:    Origin{Type: OriginChat, ID: "turn-1"},
		Iteration: 4,
	})
	if result.Execution.Result.IsError {
		t.Fatalf("execution returned error: %s", result.Execution.Result.Content)
	}
	if result.Invocation.ID == "" {
		t.Fatal("expected invocation id")
	}
	got, err := repo.Get(userA, result.Invocation.ID)
	if err != nil {
		t.Fatalf("get invocation: %v", err)
	}
	if got.Status != StatusSucceeded || got.ToolCallID != "call-1" || got.OriginID != "turn-1" ||
		got.ConversationID != "conv-a" || got.TurnID != "turn-1" || got.Attempt != 1 ||
		got.ModelIteration != 4 || got.External ||
		got.InputHash == "" || got.OutputHash == "" || got.ResultAvailability != "available" {
		t.Fatalf("unexpected invocation: %#v", got)
	}
	if len(got.Output) == 0 {
		t.Fatal("expected persisted output")
	}
}

func TestServiceDoesNotExecuteWhenChatOriginDisappearsDuringCreate(t *testing.T) {
	repo, userA, _ := setupRepositoryTest(t)
	for _, createErr := range []error{
		gorm.ErrRecordNotFound,
		ErrChatOriginIDRequired,
		errors.New("database is locked (5) (SQLITE_BUSY)"),
	} {
		calls := 0
		registry := tools.NewRegistry()
		registry.MustRegister(countingTool{calls: &calls})
		svc := NewService(
			createFailRepository{Repository: repo, err: createErr},
			tools.NewExecutor(registry, tools.DefaultExecutorConfig()),
		)

		result := svc.Execute(userA, ExecuteRequest{
			Call: tools.ToolCall{
				ID:   "call-race",
				Type: "function",
				Function: tools.FunctionCall{
					Name:      "echo",
					Arguments: `{"value":"não executar"}`,
				},
			},
			Origin: Origin{Type: OriginChat, ID: "turn-1"},
		})
		if !result.Execution.Result.IsError || !strings.Contains(result.Execution.Result.Content, "validar o item do chat") {
			t.Fatalf("erro %v deveria falhar sem executar tool: %+v", createErr, result.Execution.Result)
		}
		if result.Execution.ErrorKind != tools.ErrorKindUnavailable || result.Execution.ErrorCode != "invocation_ledger_unavailable" || result.Persisted || result.Execution.Retryable {
			t.Fatalf("falha de persistência classificada incorretamente: %+v", result)
		}
		if calls != 0 {
			t.Fatalf("erro %v executou a tool %d vez(es)", createErr, calls)
		}
	}
}

func TestServiceDoesNotExecuteNonChatWhenCreateFails(t *testing.T) {
	repo, userA, _ := setupRepositoryTest(t)
	calls := 0
	var metrics Metrics
	registry := tools.NewRegistry()
	registry.MustRegister(countingTool{calls: &calls})
	service := NewService(
		createFailRepository{Repository: repo, err: errors.New("db unavailable")},
		tools.NewExecutor(registry, tools.DefaultExecutorConfig()),
		&metrics,
	)
	result := service.Execute(userA, ExecuteRequest{
		Call:   tools.ToolCall{ID: "job-call", Function: tools.FunctionCall{Name: "echo", Arguments: `{}`}},
		Origin: Origin{Type: OriginJobRun, ID: "run-1"},
	})
	if calls != 0 || !result.Execution.Result.IsError || result.Persisted {
		t.Fatalf("execução não-chat não fechou na falha do ledger: calls=%d result=%+v", calls, result)
	}
	if got := metrics.Snapshot().PersistenceFailures; got != 1 {
		t.Fatalf("falhas de persistência=%d, esperado 1", got)
	}
}

func TestServiceDoesNotExecuteWhenChatOriginValidationFails(t *testing.T) {
	repo, _, _ := setupRepositoryTest(t)
	calls := 0
	registry := tools.NewRegistry()
	registry.MustRegister(countingTool{calls: &calls})
	svc := NewService(repo, tools.NewExecutor(registry, tools.DefaultExecutorConfig()))

	result := svc.Execute(context.Background(), ExecuteRequest{
		Call: tools.ToolCall{
			ID:   "call-validation-error",
			Type: "function",
			Function: tools.FunctionCall{
				Name:      "echo",
				Arguments: `{"value":"não executar"}`,
			},
		},
		Origin: Origin{Type: OriginChat, ID: "turn-1"},
	})
	if !result.Execution.Result.IsError || !strings.Contains(result.Execution.Result.Content, "validar o item do chat") {
		t.Fatalf("falha de validação deveria cancelar sem executar tool: %+v", result.Execution.Result)
	}
	if calls != 0 {
		t.Fatalf("falha de validação executou a tool %d vez(es)", calls)
	}
}

func TestServiceDoesNotExecuteWhenChatSchemaIsUnavailable(t *testing.T) {
	repo, userA, _ := setupRepositoryTest(t)
	if err := database.DB().Migrator().DropTable(&database.ChatMessage{}); err != nil {
		t.Fatal(err)
	}
	calls := 0
	registry := tools.NewRegistry()
	registry.MustRegister(countingTool{calls: &calls})
	svc := NewService(repo, tools.NewExecutor(registry, tools.DefaultExecutorConfig()))

	result := svc.Execute(userA, ExecuteRequest{
		Call: tools.ToolCall{
			ID:   "call-schema-error",
			Type: "function",
			Function: tools.FunctionCall{
				Name:      "echo",
				Arguments: `{}`,
			},
		},
		Origin: Origin{Type: " chat ", ID: " turn-1 "},
	})
	if !result.Execution.Result.IsError || !strings.Contains(result.Execution.Result.Content, "validar o item do chat") {
		t.Fatalf("schema ausente deveria cancelar: %+v", result.Execution.Result)
	}
	if calls != 0 {
		t.Fatalf("schema ausente executou a tool %d vez(es)", calls)
	}
}

func TestServicePersistsDisplayMetadataBeforeExecutionCompletes(t *testing.T) {
	repo, userA, _ := setupRepositoryTest(t)
	started := make(chan struct{}, 1)
	registry := tools.NewRegistry()
	registry.MustRegister(ctxBlockTool{started: started})
	if err := database.DB().Create(&database.ToolCatalog{
		Name:               "ctx_block",
		DisplayName:        "ctx_block",
		Origin:             tools.ToolOriginBuiltin,
		AvailabilityStatus: tools.ToolAvailabilityAvailable,
	}).Error; err != nil {
		t.Fatalf("seed tool catalog: %v", err)
	}
	svc := NewService(repo, tools.NewExecutor(registry, tools.DefaultExecutorConfig()))

	ctx, cancel := context.WithCancel(userA)
	done := make(chan ExecuteResult, 1)
	go func() {
		done <- svc.Execute(ctx, ExecuteRequest{
			Call: tools.ToolCall{
				ID:   "call-running-metadata",
				Type: "function",
				Function: tools.FunctionCall{
					Name:      "ctx_block",
					Arguments: `{"value":"running"}`,
				},
			},
			Origin:    Origin{Type: OriginChat, ID: "turn-running"},
			Iteration: 7,
		})
	}()
	t.Cleanup(cancel)

	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("tool did not start")
	}

	var inv database.ToolInvocation
	if err := database.DB().First(&inv, "tool_call_id = ?", "call-running-metadata").Error; err != nil {
		t.Fatalf("load running invocation: %v", err)
	}
	if inv.Status != StatusRunning {
		t.Fatalf("expected invocation to be running, got %s", inv.Status)
	}
	var metadata struct {
		Display struct {
			Name       string `json:"name"`
			Arguments  string `json:"arguments"`
			Iteration  int    `json:"iteration"`
			DurationMs int64  `json:"duration_ms"`
		} `json:"display"`
	}
	if err := json.Unmarshal([]byte(inv.Metadata), &metadata); err != nil {
		t.Fatalf("unmarshal running metadata: %v (metadata=%q)", err, inv.Metadata)
	}
	if metadata.Display.Name != "ctx_block" || metadata.Display.Iteration != 7 || metadata.Display.DurationMs != 0 {
		t.Fatalf("unexpected running metadata: %#v", metadata.Display)
	}
	var args map[string]any
	if err := json.Unmarshal([]byte(metadata.Display.Arguments), &args); err != nil {
		t.Fatalf("running display arguments should remain JSON parseable: %v", err)
	}
	if args["value"] != "running" {
		t.Fatalf("unexpected running display arguments: %#v", args)
	}

	cancel()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("execution did not finish after cancel")
	}
}

// captureInvocationTool registra o ID da invocação corrente visto via ctx
// (AEP-0068): permite verificar que o Service carimba WithCurrentInvocationID.
type captureInvocationTool struct {
	seen *string
}

func (captureInvocationTool) Name() string        { return "echo" }
func (captureInvocationTool) Description() string { return "echo" }
func (captureInvocationTool) Parameters() json.RawMessage {
	return json.RawMessage(`{"type":"object"}`)
}
func (t captureInvocationTool) Execute(ctx context.Context, _ json.RawMessage) (tools.ToolResult, error) {
	if t.seen != nil {
		*t.seen = CurrentInvocationID(ctx)
	}
	return tools.ToolResult{Content: "ok"}, nil
}

func TestServiceInheritsParentInvocationFromContext(t *testing.T) {
	repo, userA, _ := setupRepositoryTest(t)
	var seenCurrent string
	registry := tools.NewRegistry()
	registry.MustRegister(captureInvocationTool{seen: &seenCurrent})
	svc := NewService(repo, tools.NewExecutor(registry, tools.DefaultExecutorConfig()))

	// Sem ParentInvocationID explícito no request, mas carimbado no ctx:
	// deve ser herdado e persistido na invocação.
	ctx := WithParentInvocationID(userA, "parent-inv-1")
	result := svc.Execute(ctx, ExecuteRequest{
		Call:   tools.ToolCall{ID: "call-1", Type: "function", Function: tools.FunctionCall{Name: "echo", Arguments: `{}`}},
		Origin: Origin{Type: OriginChat, ID: "turn-1"},
	})
	if result.Invocation.ID == "" {
		t.Fatal("expected invocation id")
	}
	got, err := repo.Get(userA, result.Invocation.ID)
	if err != nil {
		t.Fatalf("get invocation: %v", err)
	}
	if got.ParentInvocationID != "parent-inv-1" {
		t.Fatalf("ParentInvocationID herdado do ctx esperado parent-inv-1, veio %q", got.ParentInvocationID)
	}
	// A tool deve enxergar o ID da própria invocação no ctx.
	if seenCurrent != result.Invocation.ID {
		t.Fatalf("CurrentInvocationID esperado %q, veio %q", result.Invocation.ID, seenCurrent)
	}
}

func TestServiceExplicitParentInvocationWins(t *testing.T) {
	repo, userA, _ := setupRepositoryTest(t)
	registry := tools.NewRegistry()
	registry.MustRegister(echoTool{})
	svc := NewService(repo, tools.NewExecutor(registry, tools.DefaultExecutorConfig()))

	ctx := WithParentInvocationID(userA, "from-ctx")
	result := svc.Execute(ctx, ExecuteRequest{
		Call:               tools.ToolCall{ID: "call-1", Type: "function", Function: tools.FunctionCall{Name: "echo", Arguments: `{}`}},
		Origin:             Origin{Type: OriginChat, ID: "turn-1"},
		ParentInvocationID: "explicit",
	})
	got, err := repo.Get(userA, result.Invocation.ID)
	if err != nil {
		t.Fatalf("get invocation: %v", err)
	}
	if got.ParentInvocationID != "explicit" {
		t.Fatalf("ParentInvocationID explícito deve vencer; veio %q", got.ParentInvocationID)
	}
}

type resultErrorTool struct{}

func (resultErrorTool) Name() string { return "result_error" }
func (resultErrorTool) Description() string {
	return "returns ToolResult.IsError without returning a Go error"
}
func (resultErrorTool) Parameters() json.RawMessage { return json.RawMessage(`{"type":"object"}`) }
func (resultErrorTool) Execute(_ context.Context, _ json.RawMessage) (tools.ToolResult, error) {
	return tools.ToolResult{Content: "boom", IsError: true}, nil
}

type ctxWaitTool struct{}

func (ctxWaitTool) Name() string                { return "ctx_wait" }
func (ctxWaitTool) Description() string         { return "waits for ctx.Done and returns ctx.Err" }
func (ctxWaitTool) Parameters() json.RawMessage { return json.RawMessage(`{"type":"object"}`) }
func (ctxWaitTool) Execute(ctx context.Context, _ json.RawMessage) (tools.ToolResult, error) {
	<-ctx.Done()
	return tools.ToolResult{}, ctx.Err()
}

type ctxBlockTool struct {
	started chan<- struct{}
}

func (t ctxBlockTool) Name() string                { return "ctx_block" }
func (t ctxBlockTool) Description() string         { return "signals start then waits for ctx.Done" }
func (t ctxBlockTool) Parameters() json.RawMessage { return json.RawMessage(`{"type":"object"}`) }
func (t ctxBlockTool) Execute(ctx context.Context, _ json.RawMessage) (tools.ToolResult, error) {
	if t.started != nil {
		select {
		case t.started <- struct{}{}:
		default:
		}
	}
	<-ctx.Done()
	return tools.ToolResult{}, ctx.Err()
}

func TestBuildInvocationInputRedactsSecrets(t *testing.T) {
	repo, userA, _ := setupRepositoryTest(t)
	registry := tools.NewRegistry()
	registry.MustRegister(echoTool{})
	svc := NewService(repo, tools.NewExecutor(registry, tools.DefaultExecutorConfig()))

	result := svc.Execute(userA, ExecuteRequest{
		Call: tools.ToolCall{
			ID:   "call-redact",
			Type: "function",
			Function: tools.FunctionCall{
				Name: "echo",
				Arguments: `{
					"password":"123",
					"authorization":"Bearer abc.def.ghi",
					"nested":{"api_key":"sk-secret"},
					"note":"hello"
				}`,
			},
		},
		Origin: Origin{Type: OriginChat, ID: "turn-redact"},
	})
	if result.Invocation.ID == "" {
		t.Fatal("expected invocation id")
	}
	inv, err := repo.Get(userA, result.Invocation.ID)
	if err != nil {
		t.Fatalf("get invocation: %v", err)
	}

	var input struct {
		ToolCall struct {
			Function struct {
				Arguments string `json:"arguments"`
			} `json:"function"`
		} `json:"tool_call"`
	}
	if err := json.Unmarshal(inv.Input, &input); err != nil {
		t.Fatalf("unmarshal input: %v", err)
	}
	args := strings.TrimSpace(input.ToolCall.Function.Arguments)
	if args == "" {
		t.Fatal("expected redacted arguments to be persisted")
	}
	var redacted map[string]any
	if err := json.Unmarshal([]byte(args), &redacted); err != nil {
		t.Fatalf("unmarshal redacted args JSON: %v (args=%q)", err, args)
	}
	if redacted["password"] != "[redacted]" {
		t.Fatalf("expected password redacted, got=%v", redacted["password"])
	}
	if redacted["authorization"] != "[redacted]" {
		t.Fatalf("expected authorization redacted, got=%v", redacted["authorization"])
	}
	nested, _ := redacted["nested"].(map[string]any)
	if nested["api_key"] != "[redacted]" {
		t.Fatalf("expected nested api_key redacted, got=%v", nested["api_key"])
	}
	if redacted["note"] != "hello" {
		t.Fatalf("expected non-secret preserved, got=%v", redacted["note"])
	}
}

func TestBuildInvocationInputRedactsInvalidJSON(t *testing.T) {
	call := tools.ToolCall{
		ID:   "call-invalid-json",
		Type: "function",
		Function: tools.FunctionCall{
			Name:      "echo",
			Arguments: "{not-json",
		},
	}
	input := buildInvocationInput(call)
	var payload map[string]any
	if err := json.Unmarshal(input, &payload); err != nil {
		t.Fatalf("unmarshal buildInvocationInput payload: %v", err)
	}
	toolCall, _ := payload["tool_call"].(map[string]any)
	fn, _ := toolCall["function"].(map[string]any)
	args, _ := fn["arguments"].(string)
	if strings.TrimSpace(args) != `{"_redacted":true}` {
		t.Fatalf("expected invalid JSON args to be replaced with redaction marker, got=%q", args)
	}
}

func TestBuildInvocationDisplayMetadataRedactsArguments(t *testing.T) {
	svc := &Service{persistMaxInputSize: defaultPersistInputBytes}
	metadata := svc.buildInvocationDisplayMetadata(tools.ToolCall{
		ID:   "call-display-redact",
		Type: "function",
		Function: tools.FunctionCall{
			Name: "echo",
			Arguments: `{
				"password":"123",
				"authorization":"Bearer abc.def.ghi",
				"note":"hello"
			}`,
		},
	}, 1, 12, false, tools.MCPToolIdentity{})
	raw := string(metadata)
	if strings.Contains(raw, "123") || strings.Contains(raw, "Bearer abc.def.ghi") {
		t.Fatalf("display metadata leaked sensitive arguments: %s", raw)
	}
	var payload struct {
		Display struct {
			Arguments string `json:"arguments"`
		} `json:"display"`
	}
	if err := json.Unmarshal(metadata, &payload); err != nil {
		t.Fatalf("unmarshal metadata: %v", err)
	}
	var args map[string]any
	if err := json.Unmarshal([]byte(payload.Display.Arguments), &args); err != nil {
		t.Fatalf("unmarshal redacted display args: %v", err)
	}
	if args["password"] != "[redacted]" || args["authorization"] != "[redacted]" || args["note"] != "hello" {
		t.Fatalf("unexpected redacted display args: %#v", args)
	}
}

func TestBuildInvocationDisplayMetadataTruncatesArguments(t *testing.T) {
	max := maxDisplayMetadataBytes
	svc := &Service{persistMaxInputSize: defaultPersistInputBytes}
	metadata := svc.buildInvocationDisplayMetadata(tools.ToolCall{
		ID:   "call-display-truncate",
		Type: "function",
		Function: tools.FunctionCall{
			Name:      "echo",
			Arguments: `{"value":"` + strings.Repeat("a", max) + `"}`,
		},
	}, 2, 34, false, tools.MCPToolIdentity{})
	if len(metadata) > max {
		t.Fatalf("metadata size = %d, want <= %d", len(metadata), max)
	}
	var payload struct {
		Display struct {
			ArgumentsTruncated        bool `json:"_arguments_truncated"`
			ArgumentsOriginalSizeByte int  `json:"_arguments_original_size_bytes"`
		} `json:"display"`
	}
	if err := json.Unmarshal(metadata, &payload); err != nil {
		t.Fatalf("unmarshal metadata: %v", err)
	}
	if !payload.Display.ArgumentsTruncated || payload.Display.ArgumentsOriginalSizeByte == 0 {
		t.Fatalf("expected display arguments truncation metadata, got %#v", payload.Display)
	}
	var raw map[string]map[string]any
	if err := json.Unmarshal(metadata, &raw); err != nil {
		t.Fatalf("unmarshal raw metadata: %v", err)
	}
	if _, ok := raw["display"]["arguments"]; ok {
		t.Fatalf("expected truncated display arguments to be omitted, got %s", string(metadata))
	}
	if strings.Contains(string(metadata), "TRUNCADO") {
		t.Fatalf("metadata should not contain textual truncation suffix: %s", string(metadata))
	}
}

func TestBuildInvocationDisplayMetadataUsesCompactFallbackWithinLimit(t *testing.T) {
	max := 64
	metadata := buildInvocationDisplayMetadata(tools.ToolCall{
		ID:   "call-display-compact",
		Type: "function",
		Function: tools.FunctionCall{
			Name:      "mcp_" + strings.Repeat("server", 20) + "__" + strings.Repeat("tool", 20),
			Arguments: `{"value":"` + strings.Repeat("a", 1024) + `"}`,
		},
	}, strings.Repeat("a", 1024), 1, 12, false, max, tools.MCPToolIdentity{})
	if len(metadata) > max {
		t.Fatalf("metadata size = %d, want <= %d: %s", len(metadata), max, string(metadata))
	}
	if !json.Valid(metadata) {
		t.Fatalf("metadata should remain valid json: %s", string(metadata))
	}
}

func TestBuildInvocationDisplayPayloadUsesExplicitMCPIdentity(t *testing.T) {
	tests := []struct {
		name            string
		identity        tools.MCPToolIdentity
		wantOrigin      string
		wantServerLabel string
		wantName        string
	}{
		{
			name: "external_alias", identity: tools.MCPToolIdentity{ServerSlug: "github", ToolName: "search_code"},
			wantOrigin:      "mcp_bridge",
			wantServerLabel: "github",
			wantName:        "search_code",
		},
		{
			name:            "builtin__with_separator",
			wantOrigin:      "builtin",
			wantServerLabel: "",
			wantName:        "builtin__with_separator",
		},
		{
			name:            "mcp_fake__builtin",
			wantOrigin:      "builtin",
			wantServerLabel: "",
			wantName:        "mcp_fake__builtin",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			payload := buildInvocationDisplayPayload(tools.ToolCall{
				Type: "function",
				Function: tools.FunctionCall{
					Name:      tt.name,
					Arguments: "{}",
				},
			}, "{}", 1, 12, false, false, 0, tt.identity)
			display, _ := payload["display"].(map[string]any)
			if display["origin"] != tt.wantOrigin || display["server_label"] != tt.wantServerLabel || display["name"] != tt.wantName {
				t.Fatalf("unexpected display payload: %#v", display)
			}
		})
	}
}

func TestServicePersistsStatusesAndRetryable(t *testing.T) {
	repo, userA, _ := setupRepositoryTest(t)
	registry := tools.NewRegistry()
	registry.MustRegister(resultErrorTool{})
	registry.MustRegister(ctxWaitTool{})
	started := make(chan struct{}, 1)
	registry.MustRegister(ctxBlockTool{started: started})

	// setupRepositoryTest semeia apenas "echo".
	for _, name := range []string{"result_error", "ctx_wait", "ctx_block"} {
		if err := database.DB().Create(&database.ToolCatalog{
			Name:               name,
			DisplayName:        name,
			Origin:             tools.ToolOriginBuiltin,
			AvailabilityStatus: tools.ToolAvailabilityAvailable,
		}).Error; err != nil {
			t.Fatalf("seed tool catalog (%s): %v", name, err)
		}
	}

	cfg := tools.DefaultExecutorConfig()
	exec := tools.NewExecutor(registry, cfg)
	svc := NewService(repo, exec)

	// Failed: ToolResult.IsError
	failed := svc.Execute(userA, ExecuteRequest{
		Call:   tools.ToolCall{ID: "call-failed", Type: "function", Function: tools.FunctionCall{Name: "result_error", Arguments: `{}`}},
		Origin: Origin{Type: OriginChat, ID: "turn-status"},
		DryRun: true,
	})
	if failed.Invocation.ID == "" {
		t.Fatal("expected failed invocation id")
	}
	failedInv, err := repo.Get(userA, failed.Invocation.ID)
	if err != nil {
		t.Fatalf("get failed invocation: %v", err)
	}
	if failedInv.Status != StatusFailed {
		t.Fatalf("expected status failed, got=%s", failedInv.Status)
	}
	if !failedInv.DryRun {
		t.Fatalf("expected dry-run persisted")
	}
	if failedInv.OriginType != OriginChat || failedInv.OriginID != "turn-status" {
		t.Fatalf("expected origin persisted, got type=%s id=%s", failedInv.OriginType, failedInv.OriginID)
	}

	// Cancelled (cancela DURANTE execução)
	cancelCtx, cancel := context.WithCancel(userA)
	defer cancel()
	go func() {
		<-started
		cancel()
	}()
	cancelled := svc.Execute(cancelCtx, ExecuteRequest{
		Call:   tools.ToolCall{ID: "call-cancel", Type: "function", Function: tools.FunctionCall{Name: "ctx_block", Arguments: `{}`}},
		Origin: Origin{Type: OriginChat, ID: "turn-cancel"},
	})
	cancelInv, err := repo.Get(userA, cancelled.Invocation.ID)
	if err != nil {
		t.Fatalf("get cancelled invocation: %v", err)
	}
	if cancelInv.Status != StatusCancelled {
		t.Fatalf("expected status cancelled, got=%s", cancelInv.Status)
	}
	if cancelInv.Retryable {
		t.Fatalf("expected cancelled not retryable")
	}

	// Só o cenário de timeout usa um prazo curto. Compartilhar 5 ms com o
	// cancelamento faz a asserção depender de o scheduler acordar a goroutine
	// antes do deadline, especialmente com -race.
	cfg.ToolTimeout = 5 * time.Millisecond
	timeoutService := NewService(repo, tools.NewExecutor(registry, cfg))
	timedOut := timeoutService.Execute(userA, ExecuteRequest{
		Call:   tools.ToolCall{ID: "call-timeout", Type: "function", Function: tools.FunctionCall{Name: "ctx_wait", Arguments: `{}`}},
		Origin: Origin{Type: OriginChat, ID: "turn-timeout"},
	})
	timeoutInv, err := repo.Get(userA, timedOut.Invocation.ID)
	if err != nil {
		t.Fatalf("get timeout invocation: %v", err)
	}
	if timeoutInv.Status != StatusTimedOut {
		t.Fatalf("expected status timed_out, got=%s", timeoutInv.Status)
	}
	if !timeoutInv.Retryable {
		t.Fatalf("expected timed_out retryable")
	}
}

func TestRecordTreatsNonNoneErrorKindAsFailed(t *testing.T) {
	repo, userA, _ := setupRepositoryTest(t)
	registry := tools.NewRegistry()
	registry.MustRegister(echoTool{})
	svc := NewService(repo, tools.NewExecutor(registry, tools.DefaultExecutorConfig()))

	inv, err := svc.Record(userA, RecordRequest{
		Call: tools.ToolCall{
			ID:   "call-rec",
			Type: "function",
			Function: tools.FunctionCall{
				Name:      "echo",
				Arguments: `{"value":"ok"}`,
			},
		},
		Origin:            Origin{Type: OriginChat, ID: "turn-rec"},
		Result:            tools.ToolResult{Content: ""},
		ErrorKind:         tools.ErrorKindConfiguration,
		ErrorCode:         "invalid_configuration",
		ErrorMessage:      "",
		Retryable:         false,
		RetryabilityKnown: true,
		DurationMs:        1,
		Iteration:         6,
	})
	if err != nil {
		t.Fatalf("record: %v", err)
	}
	if inv.Status != StatusFailed {
		t.Fatalf("expected status failed, got=%s", inv.Status)
	}
	persisted, err := repo.Get(userA, inv.ID)
	if err != nil {
		t.Fatalf("get recorded invocation: %v", err)
	}
	if persisted.ErrorKind != string(tools.ErrorKindConfiguration) ||
		persisted.ErrorCode != "invalid_configuration" ||
		!persisted.RetryabilityKnown ||
		persisted.Retryable ||
		persisted.ConversationID != "conv-a" ||
		persisted.TurnID != "turn-rec" ||
		persisted.ModelIteration != 6 ||
		!persisted.External ||
		persisted.InputHash == "" ||
		persisted.OutputHash == "" {
		t.Fatalf("structured record fields were not preserved: %#v", persisted)
	}
}

func TestServiceTruncatesPersistedInputWhenTooLarge(t *testing.T) {
	repo, userA, _ := setupRepositoryTest(t)
	registry := tools.NewRegistry()
	registry.MustRegister(echoTool{})
	svc := NewService(repo, tools.NewExecutor(registry, tools.DefaultExecutorConfig()))

	// Cria um argumento grande o suficiente para exceder o limite da cópia de auditoria.
	big := strings.Repeat("a", defaultPersistInputBytes*2)
	args := `{"value":"` + big + `"}`

	result := svc.Execute(userA, ExecuteRequest{
		Call: tools.ToolCall{
			ID:   "call-big-input",
			Type: "function",
			Function: tools.FunctionCall{
				Name:      "echo",
				Arguments: args,
			},
		},
		Origin: Origin{Type: OriginChat, ID: "turn-big"},
	})
	if result.Invocation.ID == "" {
		t.Fatal("expected invocation id")
	}
	inv, err := repo.Get(userA, result.Invocation.ID)
	if err != nil {
		t.Fatalf("get invocation: %v", err)
	}
	if len(inv.Input) == 0 {
		t.Fatal("expected input persisted")
	}
	if len(inv.Input) > defaultPersistInputBytes {
		t.Fatalf("expected input capped, got=%d bytes", len(inv.Input))
	}
	var payload map[string]any
	if err := json.Unmarshal(inv.Input, &payload); err != nil {
		t.Fatalf("unmarshal input payload: %v", err)
	}
	trunc, _ := payload["_input_truncated"].(bool)
	if !trunc {
		t.Fatalf("expected _input_truncated=true, got=%v", payload["_input_truncated"])
	}
}

func TestLargeWriteExecutesWithoutCopyingContentToLedger(t *testing.T) {
	repo, user, _ := setupRepositoryTest(t)
	dir := t.TempDir()
	registry := tools.NewRegistry()
	registry.MustRegister(filesystem.NewWriteFile(dir))
	svc := NewService(repo, tools.NewExecutor(registry, tools.DefaultExecutorConfig()))
	content := strings.Repeat("private-file-text", 20*1024)
	args, _ := json.Marshal(map[string]string{"path": "large.txt", "content": content})
	res := svc.Execute(user, ExecuteRequest{Origin: Origin{Type: OriginChat, ID: "turn-1"}, Call: tools.ToolCall{ID: "write", Function: tools.FunctionCall{Name: "write_file", Arguments: string(args)}}})
	if res.Execution.Result.IsError {
		t.Fatal(res.Execution.Result.Content)
	}
	saved, err := os.ReadFile(filepath.Join(dir, "large.txt"))
	if err != nil || string(saved) != content {
		t.Fatalf("incomplete file: %d, %v", len(saved), err)
	}
	inv, err := repo.Get(user, res.Invocation.ID)
	if err != nil {
		t.Fatal(err)
	}
	var marker struct {
		Truncated bool `json:"_input_truncated"`
		Bytes     int  `json:"_arguments_original_size_bytes"`
	}
	var input struct {
		Call tools.ToolCall `json:"tool_call"`
	}
	if err := json.Unmarshal(inv.Input, &input); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal([]byte(input.Call.Function.Arguments), &marker); err != nil || !marker.Truncated || marker.Bytes != len(args) || inv.Status != StatusSucceeded || !strings.Contains(string(inv.Output), "large.txt") {
		t.Fatalf("missing write evidence: %s", inv.Input)
	}
	for _, audit := range []json.RawMessage{inv.Input, inv.Metadata, inv.Output} {
		if strings.Contains(string(audit), "private-file-text") {
			t.Fatal("file content duplicated")
		}
	}
}

func TestPersistedErrorBoundary(t *testing.T) {
	svc := NewService(nil, nil)
	exact := strings.Repeat("é", 4096)
	if svc.truncateErrorForPersistence(exact) != exact {
		t.Fatal("error at limit changed")
	}
	got := svc.truncateErrorForPersistence(exact + "é")
	if len(got) > 8192 || !utf8.ValidString(got) || !strings.Contains(got, "8194 bytes") {
		t.Fatal("invalid diagnostic truncation")
	}
}

type budgetProbe struct{ echoTool }

func (budgetProbe) Execute(ctx context.Context, _ json.RawMessage) (tools.ToolResult, error) {
	budget := tools.MaxResultSizeFromContext(ctx)
	return tools.ToolResult{RawExact: true, Content: strings.Repeat("x", min(budget, 600<<10)), Metadata: map[string]any{"budget": budget}}, nil
}

func TestExecutionBudgetOverrideIsPerRequest(t *testing.T) {
	repo, user, _ := setupRepositoryTest(t)
	registry := tools.NewRegistry()
	registry.MustRegister(budgetProbe{})
	svc := NewService(repo, tools.NewExecutor(registry, tools.DefaultExecutorConfig()))
	for _, tc := range []struct {
		id                   string
		override, want, body int
	}{{"job", 10 << 20, 10 << 20, 600 << 10}, {"chat", 0, 100 << 10, 100 << 10}} {
		got := svc.Execute(user, ExecuteRequest{Origin: Origin{Type: OriginChat, ID: "turn-1"}, ExecutionMaxResultSize: tc.override, RequireCompleteResult: tc.override != 0, Call: tools.ToolCall{ID: tc.id, Function: tools.FunctionCall{Name: "echo", Arguments: `{}`}}})
		result := got.Execution.Result
		if !got.Persisted || result.IsError || result.Metadata["budget"] != tc.want || len(result.Content) != tc.body {
			t.Fatalf("%s: budget=%v bytes=%d error=%v", tc.id, result.Metadata["budget"], len(result.Content), got.Execution.Error)
		}
	}
}
