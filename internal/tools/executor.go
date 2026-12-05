package tools

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"assistente/internal/logging"
	"assistente/internal/tools/invocationctx"
)

type pendingConfirmationKey struct{}

type confirmationStatus uint8

const (
	confirmationPending confirmationStatus = iota
	confirmationFailed
	confirmationRefused
	confirmationApproved
	confirmationApprovedByPolicy
)

type confirmationState struct {
	result  ToolResult
	status  confirmationStatus
	receipt *invocationctx.ConfirmationReceipt
	refusal ToolResult
}

// PendingConfirmation registra a falha que o executor deve devolver se o
// próprio prazo acabar durante a decisão. O callback publica a recusa definitiva
// somente para o código de recusa esperado. nil encerra a espera por aprovação.
// O recibo arbitra o aceite da superfície e o encerramento da espera.
// Outras falhas mantêm a confirmação pendente.
func PendingConfirmation(ctx context.Context, failureCode, refusalCode, refusalMessage string) (func(*ToolResult), *invocationctx.ConfirmationReceipt) {
	state, _ := ctx.Value(pendingConfirmationKey{}).(*atomic.Pointer[confirmationState])
	if state == nil {
		return func(*ToolResult) {}, nil
	}
	receipt := new(invocationctx.ConfirmationReceipt)
	refusal := ToolResult{IsError: true, Content: refusalMessage, Failure: &ToolFailure{Code: refusalCode, Kind: ErrorKindAuthorization}}
	pending := ToolResult{IsError: true, Content: "Prazo encerrado durante a confirmação.", Failure: &ToolFailure{Code: failureCode, Kind: ErrorKindAuthorization}}
	state.Store(&confirmationState{receipt: receipt, refusal: refusal, result: pending})
	return func(decision *ToolResult) {
		if decision == nil {
			state.Store(&confirmationState{status: confirmationApproved})
			return
		}
		PublishAuthorizationRefusal(ctx, refusalCode, *decision)
	}, receipt
}

// PublishAuthorizationApproval registra a liberação pela política, sem
// aprovação pontual. A ferramenta pode atestar uma falha anterior ao despacho.
func PublishAuthorizationApproval(ctx context.Context) {
	if state, ok := ctx.Value(pendingConfirmationKey{}).(*atomic.Pointer[confirmationState]); ok {
		state.Store(&confirmationState{status: confirmationApprovedByPolicy})
	}
}

// PublishAuthorizationRefusal registra uma negativa definitiva, inclusive quando
// a política decide sem abrir uma confirmação. O executor pode recebê-la mesmo
// que o prazo expire antes de a ferramenta terminar de entregar o diagnóstico.
func PublishAuthorizationRefusal(ctx context.Context, refusalCode string, decision ToolResult) {
	if !decision.IsError || decision.Failure == nil || decision.Failure.Kind != ErrorKindAuthorization || refusalCode == "" || decision.Failure.Code != refusalCode {
		return
	}
	publishConfirmation(ctx, decision, confirmationRefused)
}

// PublishAuthorizationPrerequisiteFailure preserva uma falha já conhecida no
// prazo da ferramenta. O cancelamento do chamador continua tendo precedência.
func PublishAuthorizationPrerequisiteFailure(ctx context.Context, failure ToolResult) {
	publishConfirmation(ctx, failure, confirmationFailed)
}

func publishConfirmation(ctx context.Context, decision ToolResult, status confirmationStatus) {
	if ctx == nil || decision.Failure == nil {
		return
	}
	state, _ := ctx.Value(pendingConfirmationKey{}).(*atomic.Pointer[confirmationState])
	if state != nil {
		state.Store(&confirmationState{result: decision, status: status})
	}
}

// Limites padrão do executor
const (
	// DefaultToolTimeout é o timeout padrão para execução de uma única tool.
	// Ferramentas como run_command podem ter seus próprios timeouts internos
	// maiores — por isso este valor deve acomodar o timeout máximo permitido
	// (maxTimeout de run_command = 5 min) + margem.
	DefaultToolTimeout = 6 * time.Minute

	// DefaultMaxResultSize é o tamanho máximo do resultado de uma tool (512 KiB)
	DefaultMaxResultSize  = 512 * 1024
	defaultProducerBudget = 100 * 1024

	// DefaultMaxIterations é o número máximo de iterações do agentic loop
	DefaultMaxIterations = 100
)

// ExecutorConfig contém configurações do executor de ferramentas.
type ExecutorConfig struct {
	// BeforeTool avalia hooks anteriores no workspace verificado. Um erro impede o despacho.
	// O adaptador revalida as concessões e observa o contexto durante a execução.
	BeforeTool func(context.Context, ToolCall) (string, error)
	AfterTool  func(context.Context, ToolCall, ToolResult, int64) error

	// ExpectedToolGeneration, quando diferente de zero, fixa a identidade da
	// tool capturada pelo chamador. Zero preserva o comportamento legado.
	ExpectedToolGeneration uint64

	// ToolTimeout é o timeout para execução de cada ferramenta individual
	ToolTimeout time.Duration

	// MaxResultSize é o teto model-facing em bytes: texto recebe prévia
	// retomável; Structured/RawExact falham explicitamente sem corte.
	MaxResultSize int
	// ProducerBudget controla as ferramentas que ajustam sua própria saída.
	// Zero usa o orçamento interativo histórico.
	ProducerBudget int

	// RequireCompleteResult atende consumidores machine-facing (jobs), que não
	// conseguem seguir read_tool_result. Acima do teto, qualquer saída falha.
	RequireCompleteResult bool

	// PersistedResultRedactor redige somente a cópia colocada no store de
	// resultados grandes. O resultado retornado ao chamador continua íntegro em
	// memória; isso permite que o chamador faça seu próprio adapter sem gravar
	// segredos no armazenamento retomável.
	PersistedResultRedactor func(ToolResult) ToolResult

	// MaxIterations é o número máximo de iterações do agentic loop
	MaxIterations int
}

// DefaultExecutorConfig retorna a configuração padrão do executor.
func DefaultExecutorConfig() ExecutorConfig {
	return ExecutorConfig{
		ToolTimeout:   DefaultToolTimeout,
		MaxResultSize: DefaultMaxResultSize,
		MaxIterations: DefaultMaxIterations,
	}
}

// Executor orquestra a execução de ferramentas.
// Suporta execução paralela de múltiplas tools com timeout individual.
type Executor struct {
	registry *Registry
	config   ExecutorConfig
}

// NewExecutor cria um novo executor com o registry e configuração fornecidos.
func NewExecutor(registry *Registry, config ExecutorConfig) *Executor {
	return &Executor{
		registry: registry,
		config:   config,
	}
}

// ExecuteAll executa uma lista de tool calls em paralelo.
// Cada tool é executada com seu próprio timeout, respeitando o ctx pai.
// Os resultados são retornados na mesma ordem dos calls recebidos.
func (e *Executor) ExecuteAll(ctx context.Context, calls []ToolCall) []ToolExecutionResult {
	results := make([]ToolExecutionResult, len(calls))
	var wg sync.WaitGroup

	for i, call := range calls {
		wg.Add(1)
		go func(idx int, tc ToolCall) {
			defer wg.Done()
			results[idx] = e.executeSingle(ctx, tc)
		}(i, call)
	}

	wg.Wait()
	return results
}

// ExecuteOne executa uma única tool call.
func (e *Executor) ExecuteOne(ctx context.Context, call ToolCall) ToolExecutionResult {
	return e.executeSingle(ctx, call)
}

// executeSingle executa uma única tool com timeout e tratamento de erro.
func (e *Executor) executeSingle(ctx context.Context, call ToolCall) (execution ToolExecutionResult) {
	toolName := call.Function.Name
	start := time.Now()
	// Captura a implementação também para recusas de autorização, sem executá-la.
	tool, generation, ok := e.registry.GetWithGeneration(toolName)
	identity, mcpBridge := MCPIdentityOf(tool)
	var storePolicy *resultStorePolicy
	defer func() {
		if mcpBridge {
			execution.MCPIdentity = &identity
		}
		if storePolicy != nil {
			execution.Result.storePolicy = storePolicy
		}
	}()

	if err := ValidateExecutionContextToolAccess(ctx, toolName); err != nil {
		return ToolExecutionResult{
			CallID:   call.ID,
			ToolName: toolName,
			Result: ToolResult{
				Content: err.Error(),
				IsError: true,
			},
			Error:             err,
			ErrorKind:         ErrorKindInvalidArgs,
			Retryable:         false,
			RetryabilityKnown: true,
			DurationMs:        time.Since(start).Milliseconds(),
		}
	}

	if !ok {
		return ToolExecutionResult{
			CallID:   call.ID,
			ToolName: toolName,
			Result: ToolResult{
				Content: fmt.Sprintf("Ferramenta '%s' não encontrada", toolName),
				IsError: true,
			},
			Error:             fmt.Errorf("ferramenta '%s' não encontrada", toolName),
			ErrorKind:         ErrorKindNotFound,
			Retryable:         false,
			RetryabilityKnown: true,
			DurationMs:        time.Since(start).Milliseconds(),
		}
	}
	if e.config.ExpectedToolGeneration != 0 && generation != e.config.ExpectedToolGeneration {
		err := fmt.Errorf("geração da ferramenta '%s' mudou: esperada %d, atual %d", toolName, e.config.ExpectedToolGeneration, generation)
		return ToolExecutionResult{
			CallID:   call.ID,
			ToolName: toolName,
			Result: ToolResult{
				Content: err.Error(),
				IsError: true,
				Failure: &ToolFailure{Code: "tool_generation_mismatch", Kind: ErrorKindAuthorization, Retryable: false},
			},
			Error:             err,
			ErrorKind:         ErrorKindAuthorization,
			Retryable:         false,
			RetryabilityKnown: true,
			DurationMs:        time.Since(start).Milliseconds(),
		}
	}

	// Valida que os argumentos são JSON válido
	args := json.RawMessage(call.Function.Arguments)
	if !json.Valid(args) {
		return ToolExecutionResult{
			CallID:   call.ID,
			ToolName: toolName,
			Result: ToolResult{
				Content: fmt.Sprintf("Argumentos inválidos para '%s': JSON malformado", toolName),
				IsError: true,
			},
			Error:             fmt.Errorf("argumentos inválidos para '%s': JSON malformado", toolName),
			ErrorKind:         ErrorKindInvalidArgs,
			Retryable:         false,
			RetryabilityKnown: true,
			DurationMs:        time.Since(start).Milliseconds(),
		}
	}

	toolCtx, cancel := context.WithTimeout(ctx, e.config.ToolTimeout)
	defer cancel()
	if before := e.config.BeforeTool; before != nil && invocationctx.VerifiedWorkspaceID(ctx) != "" {
		// Somente uma resposta concluída pode alterar os argumentos do despacho.
		var updated string
		err := awaitToolHook(toolCtx, func() error {
			var err error
			updated, err = before(toolCtx, call)
			return err
		})
		if err == nil && updated != "" {
			args = json.RawMessage(updated)
			if !json.Valid(args) {
				err = errors.New("argumentos inválidos após o hook")
			} else {
				call.Function.Arguments = updated
			}
		}
		if err == nil {
			err = ValidateExecutionContextToolAccess(toolCtx, toolName)
		}
		if err == nil {
			err = toolCtx.Err()
		}
		if err == nil {
			if _, current, found := e.registry.GetWithGeneration(toolName); !found || current != generation {
				err = errors.New("a ferramenta mudou durante a verificação do hook")
			}
		}
		if err != nil {
			const message = "A verificação anterior do plugin impediu a execução da ferramenta."
			failure := &ToolFailure{Code: "plugin_hook_blocked", Kind: ErrorKindAuthorization, NotDispatched: true}
			return ToolExecutionResult{CallID: call.ID, ToolName: toolName, Error: errors.New("despacho bloqueado na verificação anterior do plugin"),
				Result:    ToolResult{Content: message, IsError: true, Failure: failure},
				ErrorCode: failure.Code, ErrorKind: failure.Kind, RetryabilityKnown: true, DurationMs: time.Since(start).Milliseconds()}
		}
	}
	// Executa com recover para capturar panics
	// O coletor pertence à execução, e não à goroutine: assim sinais emitidos
	// antes de timeout/cancelamento também podem ser anexados ao resultado que
	// o executor devolve imediatamente.
	collector := &securitySignalCollector{}
	producerBudget := e.config.ProducerBudget
	if producerBudget <= 0 {
		producerBudget = defaultProducerBudget
	}
	producerBudget = min(producerBudget, e.config.MaxResultSize)
	execCtx := withSecuritySignalCollector(WithMaxResultSize(toolCtx, producerBudget), collector)
	if e.config.PersistedResultRedactor != nil {
		storePolicy = &resultStorePolicy{redact: e.config.PersistedResultRedactor}
		execCtx = context.WithValue(execCtx, storeRedactorKey{}, storePolicy)
	}
	execCtx = logging.WithAttrScope(execCtx, []string{"tool_call_id"}, slog.String("tool_call_id", call.ID))
	var pending atomic.Pointer[confirmationState]
	execCtx = context.WithValue(execCtx, pendingConfirmationKey{}, &pending)
	resultCh := make(chan ToolExecutionResult, 1)
	go func() {
		defer func() {
			if r := recover(); r != nil {
				panicResult := ToolExecutionResult{
					CallID:   call.ID,
					ToolName: toolName,
					Result: ToolResult{
						Content: fmt.Sprintf("Erro interno em '%s': %v", toolName, r),
						IsError: true,
					},
					Error:             fmt.Errorf("panic: %v", r),
					ErrorKind:         ErrorKindPanic,
					Retryable:         false,
					RetryabilityKnown: true,
					DurationMs:        time.Since(start).Milliseconds(),
				}
				attachSecuritySignals(&panicResult.Result, collector)
				resultCh <- panicResult
			}
		}()

		// Expõe à tool o limite efetivo de resultado deste executor, para que
		// tools com saída estruturada possam falhar de forma controlada em vez de
		// serem truncadas (o que invalidaria, p.ex., um JSON canônico).
		if execCtx.Err() != nil {
			// finishExecution já observa o prazo. Uma autorização tardia não despacha a ferramenta.
			return
		}
		result, err := tool.Execute(execCtx, args)
		attachSecuritySignals(&result, collector)
		if err != nil {
			errKind := ErrorKindUnknown
			retryable := false
			retryabilityKnown := false
			switch {
			case errors.Is(err, context.Canceled):
				errKind = ErrorKindCancelled
				retryabilityKnown = true
			case errors.Is(err, context.DeadlineExceeded) && toolCtx.Err() != nil:
				errKind = ErrorKindTimeout
				retryable = true
				retryabilityKnown = true
			case result.Failure != nil:
				errKind = result.Failure.Kind
				retryable = result.Failure.Retryable
				retryabilityKnown = true
			}
			if result.Content == "" {
				result.Content = fmt.Sprintf("Erro ao executar '%s': %v", toolName, err)
			}
			result.IsError = true
			result = protectErroredToolResult(
				execCtx, result, e.config.MaxResultSize, mcpBridge, e.config.RequireCompleteResult, e.config.PersistedResultRedactor,
			)
			resultCh <- ToolExecutionResult{
				CallID:            call.ID,
				ToolName:          toolName,
				Result:            result,
				Error:             err,
				ErrorKind:         errKind,
				ErrorCode:         failureCode(result),
				Retryable:         retryable,
				RetryabilityKnown: retryabilityKnown,
				DurationMs:        time.Since(start).Milliseconds(),
			}
			return
		}
		if result.Failure != nil {
			result.IsError = true
		}

		// Última barreira de tamanho. Structured e RawExact são integrais ou
		// falham; texto comum é preservado no store controlado e recebe apenas uma
		// prévia, com continuação estruturada nas anotações.
		var execErr error
		execKind := ErrorKindNone
		var pageRetry *ReadPageRetry
		if _, isReadPage := tool.(*ReadToolResult); isReadPage && !e.config.RequireCompleteResult {
			pageRetry = newReadPageRetry(result, e.config.MaxResultSize)
		}
		modelBytes := len(ContentForModel(result))
		outputWindow := outputWindowOf(result)
		incompleteMachineResult := e.config.RequireCompleteResult && outputWindow != nil && outputWindow.HasMore
		oversized := modelBytes > e.config.MaxResultSize || incompleteMachineResult
		if oversized && e.config.RequireCompleteResult && result.Failure != nil {
			// A recusa já é o resultado definitivo. Limite apenas seu diagnóstico.
			result = boundFailureResult(ToolResult{Content: result.Content, Failure: result.Failure, IsError: true,
				Metadata: metadataForFailure(result.Metadata), Annotations: annotationsForFailure(result.Annotations)}, e.config.MaxResultSize)
		} else if oversized {
			// json.Valid varre o payload inteiro; só precisamos inferir JSON
			// canônico quando a barreira realmente precisaria cortá-lo.
			structured := result.Structured
			hasWindow := outputWindow != nil
			if !structured && !result.RawExact && !hasWindow {
				structured = IsCanonicalJSON(result.Content)
			}
			if e.config.RequireCompleteResult || ((structured || result.RawExact) && !mcpBridge) {
				// Falha classificada do executor (AEP-0039): preenche Error/ErrorKind
				// para que agent/service.go emita tool_failure e persista o error_kind.
				code := "result_too_large"
				label := "estruturado"
				guidance := result.SizeGuidance
				if result.RawExact {
					code = "raw_result_too_large"
					label = "raw"
				}
				if e.config.RequireCompleteResult {
					label = "machine-facing"
					guidance = "Este consumidor exige o resultado integral."
				}
				message := fmt.Sprintf("Resultado %s: %d bytes, teto do executor %d bytes. Sem retomada deste resultado. %s", label, modelBytes, e.config.MaxResultSize, guidance)
				if pageRetry != nil {
					message = pageRetry.Guidance(0, nil)
				}
				if incompleteMachineResult {
					message = fmt.Sprintf("Resultado machine-facing incompleto (%d bytes recebidos; teto do executor %d bytes). %s", modelBytes, e.config.MaxResultSize, guidance)
				}
				result = boundFailureResult(ToolResult{
					Content:     message,
					IsError:     true,
					Metadata:    metadataForFailure(result.Metadata),
					Annotations: annotationsForFailure(result.Annotations),
					Failure: &ToolFailure{
						Code:      code,
						Kind:      ErrorKindUnknown,
						Retryable: false,
					},
				}, e.config.MaxResultSize)
				if incompleteMachineResult {
					execErr = fmt.Errorf("saída machine-facing incompleta de '%s'", toolName)
				} else {
					execErr = fmt.Errorf("saída %s de '%s' tem %d bytes model-facing, acima do limite de %d", label, toolName, modelBytes, e.config.MaxResultSize)
				}
				execKind = ErrorKindUnknown
			} else {
				var protected ToolResult
				var stored bool
				if mcpBridge {
					protected, stored = ProtectExternalModelResultWithRedactor(execCtx, result, e.config.MaxResultSize, e.config.PersistedResultRedactor)
				} else {
					protected, stored = ProtectModelResultWithRedactor(execCtx, result, e.config.MaxResultSize, e.config.PersistedResultRedactor)
				}
				if !stored {
					message := fmt.Sprintf(
						"Resultado tem %d bytes, teto do executor %d bytes. Sem retomada disponível.",
						modelBytes, e.config.MaxResultSize,
					)
					result = boundFailureResult(ToolResult{
						Content:     message,
						IsError:     true,
						Metadata:    metadataForFailure(result.Metadata),
						Annotations: annotationsForFailure(result.Annotations),
						Failure:     &ToolFailure{Code: "result_storage_limit", Kind: ErrorKindUnknown, Retryable: false},
					}, e.config.MaxResultSize)
					execErr = fmt.Errorf("saída de '%s' excede armazenamento seguro: %d bytes model-facing", toolName, modelBytes)
					execKind = ErrorKindUnknown
				} else {
					result = protected
				}
			}
		}

		resultCh <- ToolExecutionResult{
			ReadPageRetry:     pageRetry,
			CallID:            call.ID,
			ToolName:          toolName,
			Result:            result,
			Error:             execErr,
			ErrorKind:         firstFailureKind(execKind, result),
			ErrorCode:         failureCode(result),
			Retryable:         failureRetryable(result),
			RetryabilityKnown: result.Failure != nil,
			DurationMs:        time.Since(start).Milliseconds(),
		}
	}()

	var completed *ToolExecutionResult
	select {
	case result := <-resultCh:
		completed = &result
	case <-toolCtx.Done():
	}
	outcome := e.finishExecution(ctx, toolCtx, call, start, completed, pending.Load(), collector)
	if after := e.config.AfterTool; after != nil && completed != nil && outcome.Error == nil && !outcome.Result.IsError && invocationctx.VerifiedWorkspaceID(ctx) != "" {
		err := callToolHook(func() error { return after(ctx, call, outcome.Result, outcome.DurationMs) })
		if err != nil {
			// O aviso é independente do conteúdo e da classificação da ferramenta.
			outcome.PostToolHookFailed = true
			logging.Warnf(ctx, "plugin_hook", "tool_call_id=%s reason=post_tool_hook_failed", call.ID)
		}
	}
	return outcome
}

func (e *Executor) finishExecution(ctx, toolCtx context.Context, call ToolCall, start time.Time, result *ToolExecutionResult, confirmation *confirmationState, collector *securitySignalCollector) ToolExecutionResult {
	byPolicy := confirmation != nil && confirmation.status == confirmationApprovedByPolicy
	approved := byPolicy || confirmation != nil && confirmation.status == confirmationApproved
	if approved {
		// A espera pela decisão terminou. O diagnóstico passa a ser operacional.
		confirmation = nil
	}
	if confirmation != nil && confirmation.receipt != nil && confirmation.receipt.Close() {
		confirmation = &confirmationState{status: confirmationRefused, result: confirmation.refusal}
		// A negativa já foi aceita, mesmo que o transporte devolva erro antes do
		// prazo. Use o resultado da recusa registrada; o callback pode ter visto
		// apenas a falha de entrega.
		result = nil
	}
	toolName := call.Function.Name
	// O callback pode terminar antes de o select observar o cancelamento.
	// Sua resposta de confirmação indisponível e um erro de contexto puro
	// descrevem a mesma interrupção que toolCtx.Done.
	interrupted := result == nil
	if byPolicy && result != nil && result.Result.Failure != nil && result.Result.Failure.Retryable && result.Result.Failure.NotDispatched && toolCtx.Err() != nil {
		interrupted = true
	}
	if result != nil && confirmation != nil && toolCtx.Err() != nil {
		interrupted = result.Result.IsError && result.Result.Failure == nil || errors.Is(result.Error, toolCtx.Err()) ||
			confirmation.status != confirmationPending || result.ErrorCode == confirmation.result.Failure.Code
	}
	if !interrupted {
		// Reclassifica: se a goroutine retornou um erro genérico mas o contexto
		// já foi cancelado/expirado, normaliza o ErrorKind e Result.Content para consistência.
		if result.Result.IsError && result.ErrorKind == ErrorKindUnknown && result.Result.Failure == nil {
			if ctx.Err() != nil {
				// Contexto pai cancelado — não é retryable
				result.ErrorKind = ErrorKindCancelled
				result.Retryable = false
				result.RetryabilityKnown = true
				result.Result.Content = fmt.Sprintf("Execução de '%s' cancelada pelo usuário", toolName)
				result.Error = ctx.Err()
			} else if toolCtx.Err() != nil {
				// Timeout da tool
				result.ErrorKind = ErrorKindTimeout
				result.Retryable = true
				result.RetryabilityKnown = true
				result.Result.Content = fmt.Sprintf("Timeout ao executar '%s' (limite: %s)", toolName, e.config.ToolTimeout)
				result.Error = context.DeadlineExceeded
			}
		}
		if approved && result.Result.IsError {
			// Só a política sem diálogo admite uma falha que a própria
			// ferramenta classificou como segura antes do despacho.
			result.Retryable = byPolicy && result.Result.Failure != nil && result.Result.Failure.Retryable && result.Result.Failure.NotDispatched
			result.RetryabilityKnown = true
		}
		return *result
	}
	elapsed := time.Since(start).Milliseconds()
	if ctx.Err() != nil && (confirmation == nil || confirmation.status != confirmationRefused) {
		// Contexto pai cancelado (usuário cancelou) — não é timeout
		cancelled := ToolExecutionResult{
			CallID:   call.ID,
			ToolName: toolName,
			Result: ToolResult{
				Content: fmt.Sprintf("Execução de '%s' cancelada pelo usuário", toolName),
				IsError: true,
			},
			Error:             ctx.Err(),
			ErrorKind:         ErrorKindCancelled,
			Retryable:         false,
			RetryabilityKnown: true,
			DurationMs:        elapsed,
		}
		attachSecuritySignals(&cancelled.Result, collector)
		return cancelled
	}
	// A decisão já publicada pode ser definitiva mesmo que a entrega termine no prazo do executor.
	outcome := ToolExecutionResult{
		CallID:   call.ID,
		ToolName: toolName,
		Result: ToolResult{
			Content: fmt.Sprintf("Timeout ao executar '%s' (limite: %s)", toolName, e.config.ToolTimeout),
			IsError: true,
		},
		Error:             context.DeadlineExceeded,
		ErrorKind:         ErrorKindTimeout,
		Retryable:         !approved,
		RetryabilityKnown: true,
		DurationMs:        elapsed,
	}
	if confirmation != nil {
		outcome.Result = boundFailureResult(confirmation.result, e.config.MaxResultSize)
		outcome.ErrorKind = confirmation.result.Failure.Kind
		outcome.ErrorCode = confirmation.result.Failure.Code
		outcome.Retryable = false
		if confirmation.status != confirmationPending {
			outcome.Error = nil
		}
	}
	attachSecuritySignals(&outcome.Result, collector)
	return outcome
}

func attachSecuritySignals(result *ToolResult, collector *securitySignalCollector) {
	if result == nil || collector == nil {
		return
	}
	signals := collector.snapshot()
	if len(signals) == 0 {
		return
	}
	if result.Metadata == nil {
		result.Metadata = make(map[string]any)
	}
	result.Metadata[SecuritySignalsMetadataKey] = signals
}

func outputWindowOf(result ToolResult) *OutputWindowAnnotation {
	if result.Annotations == nil {
		return nil
	}
	return result.Annotations.OutputWindow
}

func annotationsForFailure(annotations *ResultAnnotations) *ResultAnnotations {
	if annotations == nil {
		return nil
	}
	cloned := &ResultAnnotations{}
	if projection := annotations.DocumentProjection; projection != nil {
		projectionCopy := *projection
		projectionCopy.Source = truncateUTF8(projectionCopy.Source, failureAnnotationStringLimit)
		projectionCopy.Format = truncateUTF8(projectionCopy.Format, failureAnnotationStringLimit)
		if len(projectionCopy.Warnings) > failureAnnotationWarningsLimit {
			projectionCopy.Warnings = projectionCopy.Warnings[:failureAnnotationWarningsLimit]
		}
		projectionCopy.Warnings = append([]string(nil), projectionCopy.Warnings...)
		for index := range projectionCopy.Warnings {
			projectionCopy.Warnings[index] = truncateUTF8(
				projectionCopy.Warnings[index], failureAnnotationStringLimit,
			)
		}
		cloned.DocumentProjection = &projectionCopy
	}
	if response := annotations.HTTPResponse; response != nil {
		responseCopy := *response
		responseCopy.Method = truncateUTF8(responseCopy.Method, failureAnnotationStringLimit)
		responseCopy.URL = truncateUTF8(responseCopy.URL, failureAnnotationStringLimit)
		responseCopy.StatusText = truncateUTF8(responseCopy.StatusText, failureAnnotationStringLimit)
		responseCopy.ContentType = truncateUTF8(responseCopy.ContentType, failureAnnotationStringLimit)
		cloned.HTTPResponse = &responseCopy
	}
	if cloned.DocumentProjection == nil && cloned.HTTPResponse == nil {
		return nil
	}
	return cloned
}

const (
	failureAnnotationStringLimit   = 256
	failureAnnotationWarningsLimit = 4
)

// boundFailureResult reaplica o orçamento depois de serializar as anotações.
// Campos de contexto são preservados em ordem de utilidade enquanto couberem;
// nenhum envelope de falha pode ultrapassar o limite model-facing.
func boundFailureResult(result ToolResult, maxBytes int) ToolResult {
	result.Annotations = annotationsForFailure(result.Annotations)
	if maxBytes <= 0 {
		result.Content = ""
		result.Annotations = nil
		return result
	}

	message := result.Content
	code := failureCode(result)
	for {
		overhead := ContentForModelSize(0, result.Annotations, false)
		if overhead < maxBytes {
			result.Content = boundedFailureContent(message, code, maxBytes-overhead)
			if len(ContentForModel(result)) <= maxBytes {
				return result
			}
		}

		switch {
		case result.Annotations != nil &&
			result.Annotations.DocumentProjection != nil &&
			len(result.Annotations.DocumentProjection.Warnings) > 0:
			result.Annotations.DocumentProjection.Warnings = nil
		case result.Annotations != nil && result.Annotations.DocumentProjection != nil:
			result.Annotations.DocumentProjection = nil
		case result.Annotations != nil && result.Annotations.HTTPResponse != nil:
			result.Annotations.HTTPResponse = nil
		default:
			result.Annotations = nil
			result.Content = boundedFailureContent(message, code, maxBytes)
			return result
		}
		if result.Annotations != nil &&
			result.Annotations.DocumentProjection == nil &&
			result.Annotations.HTTPResponse == nil {
			result.Annotations = nil
		}
	}
}

func metadataForFailure(metadata map[string]any) map[string]any {
	if metadata == nil {
		return nil
	}
	cloned := make(map[string]any, len(metadata))
	for key, value := range metadata {
		if key != "result_id" && key != "truncated" {
			cloned[key] = value
		}
	}
	return cloned
}

// protectErroredToolResult aplica a mesma barreira final quando a tool devolve
// simultaneamente ToolResult e erro Go. A classificação e retryability do erro
// original continuam sendo definidas pelo chamador.
func protectErroredToolResult(ctx context.Context, result ToolResult, maxBytes int, mcpBridge bool, requireComplete bool, redactor func(ToolResult) ToolResult) ToolResult {
	if window := outputWindowOf(result); requireComplete && window != nil && window.HasMore {
		return boundFailureResult(ToolResult{
			Content:     "Resultado machine-facing está incompleto. Reduza o escopo da chamada; este consumidor exige o resultado integral.",
			IsError:     true,
			Metadata:    metadataForFailure(result.Metadata),
			Annotations: annotationsForFailure(result.Annotations),
			Failure: &ToolFailure{
				Code: "result_too_large", Kind: ErrorKindUnknown, Retryable: false,
			},
		}, maxBytes)
	}
	if len(ContentForModel(result)) <= maxBytes && maxBytes > 0 {
		return result
	}
	hasWindow := outputWindowOf(result) != nil
	exact := result.RawExact || result.Structured ||
		(!hasWindow && IsCanonicalJSON(result.Content))
	if requireComplete || (exact && !mcpBridge) {
		code := failureCode(result)
		if code == "" {
			code = "tool_execution_error"
		}
		failure := result.Failure
		if failure == nil {
			failure = &ToolFailure{Code: code, Kind: ErrorKindUnknown, Retryable: false}
		}
		return boundFailureResult(ToolResult{
			Content:     fmt.Sprintf("Saída integral do erro: %d bytes, teto do executor %d bytes. Sem retomada.", len(ContentForModel(result)), maxBytes),
			IsError:     true,
			Metadata:    metadataForFailure(result.Metadata),
			Annotations: annotationsForFailure(result.Annotations),
			Failure:     failure,
		}, maxBytes)
	}
	var (
		protected ToolResult
		ok        bool
	)
	if mcpBridge {
		protected, ok = ProtectExternalModelResultWithRedactor(ctx, result, maxBytes, redactor)
	} else {
		protected, ok = ProtectModelResultWithRedactor(ctx, result, maxBytes, redactor)
	}
	if ok {
		protected.IsError = true
		protected.Failure = result.Failure
		return protected
	}
	code := failureCode(result)
	if code == "" {
		code = "tool_execution_error"
	}
	failure := result.Failure
	if failure == nil {
		failure = &ToolFailure{Code: code, Kind: ErrorKindUnknown, Retryable: false}
	}
	return boundFailureResult(ToolResult{
		Content:     fmt.Sprintf("Saída do erro: %d bytes, teto do executor %d bytes. Sem retomada.", len(ContentForModel(result)), maxBytes),
		IsError:     true,
		Metadata:    metadataForFailure(result.Metadata),
		Annotations: annotationsForFailure(result.Annotations),
		Failure:     failure,
	}, maxBytes)
}

// IsCanonicalJSON valida um único valor JSON sem criar uma cópia []byte
// inicial do resultado potencialmente grande.
func IsCanonicalJSON(content string) bool {
	trimmed := strings.TrimSpace(content)
	if trimmed == "" {
		return false
	}
	switch trimmed[0] {
	case '{', '[', '"', '-', '0', '1', '2', '3', '4', '5', '6', '7', '8', '9', 't', 'f', 'n':
	default:
		return false
	}
	decoder := json.NewDecoder(strings.NewReader(trimmed))
	var value json.RawMessage
	if err := decoder.Decode(&value); err != nil {
		return false
	}
	var extra json.RawMessage
	return errors.Is(decoder.Decode(&extra), io.EOF)
}

func boundedFailureContent(message, code string, maxBytes int) string {
	if maxBytes <= 0 {
		return ""
	}
	if len(message) <= maxBytes {
		return message
	}
	compact := "[" + code + "]"
	if len(compact) <= maxBytes {
		return compact
	}
	return truncateUTF8(compact, maxBytes)
}

func failureCode(result ToolResult) string {
	if result.Failure != nil {
		return result.Failure.Code
	}
	if code, ok := result.Metadata["error_code"].(string); ok {
		return code
	}
	return ""
}

func firstFailureKind(executorKind ErrorKind, result ToolResult) ErrorKind {
	if executorKind != ErrorKindNone {
		return executorKind
	}
	if result.Failure != nil {
		return result.Failure.Kind
	}
	if result.IsError {
		return ErrorKindUnknown
	}
	return ErrorKindNone
}

func failureRetryable(result ToolResult) bool {
	return result.Failure != nil && result.Failure.Retryable
}

// ValidateExecutionContextToolAccess checks the caller's narrowing without invoking the tool.
func ValidateExecutionContextToolAccess(ctx context.Context, toolName string) error {
	if err := invocationctx.CheckAgent(ctx); err != nil {
		return err
	}
	if !invocationctx.DelegatedToolsFrom(ctx).Allows(toolName) {
		return fmt.Errorf("ferramenta %q fora do escopo da delegação", toolName)
	}
	ec, ok := GetExecutionContext(ctx)
	if !ok {
		return nil
	}
	// Deny explícito vence tudo, inclusive o conjunto base protegido: se o dono
	// da skill negou a tool por nome, respeitamos.
	if containsString(ec.DeniedTools, toolName) {
		return fmt.Errorf("tool '%s' bloqueada pela denylist do skill '%s'", toolName, ec.InvokedSkillSlug)
	}
	// O conjunto base protegido (control-plane + base de runtime) é isento do
	// narrowing IMPLÍCITO da allowlist da skill. Sem isso, uma skill com
	// allowlist focada no seu domínio amputaria o runtime (perderia memory,
	// tool_catalog, load_skill, etc.) no restante do turno.
	if IsProtectedBaseTool(toolName) {
		return nil
	}
	if len(ec.AllowedTools) > 0 && !containsString(ec.AllowedTools, toolName) {
		return fmt.Errorf("skill '%s' não permite uso da tool '%s'", ec.InvokedSkillSlug, toolName)
	}
	return nil
}

func containsString(values []string, target string) bool {
	for _, value := range values {
		if value == target {
			return true
		}
	}
	return false
}

// truncateUTF8 trunca uma string até maxBytes sem cortar runes no meio.
func truncateUTF8(s string, maxBytes int) string {
	if len(s) <= maxBytes {
		return s
	}
	// Recua até achar um limite de rune válido
	for maxBytes > 0 && !utf8.RuneStart(s[maxBytes]) {
		maxBytes--
	}
	return s[:maxBytes]
}

// Config retorna a configuração atual do executor.
func (e *Executor) Config() ExecutorConfig {
	return e.config
}

// Registry expõe o registry associado ao executor.
// Útil para criar um executor derivado com configuração diferente, mantendo
// o mesmo conjunto de tools registradas.
func (e *Executor) Registry() *Registry {
	return e.registry
}
