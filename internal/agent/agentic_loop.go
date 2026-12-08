package agent

import (
	"assistente/internal/contextprovider"
	"assistente/internal/contextrules"
	"assistente/internal/logging"
	"assistente/internal/prompt"
	"context"
	"errors"
	"sort"
	"strings"
	"time"

	"assistente/internal/chat"
	"assistente/internal/core/ports"
	"assistente/internal/database"
	"assistente/internal/events"
	"assistente/internal/llm"
	"assistente/internal/toolinvocations"
	"assistente/internal/tools"
	"assistente/internal/tools/invocationctx"
)

// agenticLoopRunner mantém o estado de uma execução de RunAgenticLoop.
//
// A decomposição (AEP-0077 Fase 0, #245) extrai as responsabilidades do loop
// agêntico em métodos coesos e testáveis isoladamente, sem alterar comportamento:
//   - streamIteration: streaming do LLM com auto-retry e fallback MCP nativo→adapter.
//   - finishFinalResult: caminho finish_reason="stop".
//   - executeToolIteration: caminho finish_reason="tool_calls".
//   - finishLimitReached: encerramento ao atingir o teto de iterações.
//
// O estado mutável compartilhado entre iterações (mensagens, streamer/tools
// ativos e acumuladores de estatísticas) fica nos campos do runner.
type agenticLoopRunner struct {
	svc        *Service
	compaction *TurnCompaction

	// Configuração imutável do turno.
	conversationID     string
	turnID             string
	assistantMessageID string
	params             llm.ChatParams
	surfaceOrigin      *ports.ChatSurfaceOrigin
	newHandler         func(conversationID string, iteration int) IterationHandler

	maxIterations            int
	streamingRecoveryEnabled bool
	maxRecoveryAttempts      int

	// Estado ativo: pode ser trocado em runtime pelo fallback nativo→adapter
	// (AEP-0021). Quando o modelo rejeita MCP nativo, re-tentamos o MESMO turno
	// com as bridge tools (modo adapter), preservando as tools.
	messages       []llm.Message
	activeStreamer llm.Streamer
	activeToolDefs []llm.ToolDefinition
	activeResolve  func(active []llm.ToolDefinition, names []string) []llm.ToolDefinition

	// Acumuladores de estatísticas do loop (AEP-0039 Fase 2).
	totalToolCallCount          int
	toolsUsedSet                map[string]struct{}
	lastUsage                   llm.Usage
	lastDiagnosticUsage         llm.Usage
	lastFinish                  llm.FinishInfo
	outputLimitRepairUsed       bool
	continuationPrefixCommitted bool
}

// run orquestra o loop de iterações preservando a ordem/semântica original:
//  1. Chama o LLM com streaming (texto aparece em tempo real via newHandler)
//  2. Se finish_reason="stop" → salva resposta final, emite chat:done
//  3. Se finish_reason="tool_calls" → emite segment_done, executa tools, salva, repete
func (r *agenticLoopRunner) run(ctx context.Context) {
	// Algumas entradas legadas não marcam o pedido original. Fixe a âncora
	// antes que um reparo por limite de saída acrescente um usuário sintético.
	r.messages = markCompactionTarget(r.messages)
	for iteration := 0; iteration < r.maxIterations; iteration++ {
		// Verifica cancelamento
		if ctx.Err() != nil {
			logging.Infof(ctx, "agent.agentic-loop", "[Agent] loop cancelado na iteração %d", iteration)
			r.svc.emitAgenticContextDone(ctx, r.conversationID, r.turnID, r.assistantMessageID, r.surfaceOrigin, iteration-1, r.totalToolCallCount, r.toolsUsedSet)
			return
		}

		// 1. Streaming do LLM (com auto-retry e fallback MCP nativo→adapter).
		result, streamErr, stop := r.streamIteration(ctx, iteration)
		if stop {
			return
		}
		r.lastFinish = result.Finish
		r.lastDiagnosticUsage = result.Usage

		// Acumula usage da última iteração (AEP-0039)
		// Usage parcial só de cache/reasoning continua no diagnóstico acima, mas
		// não apaga os contadores legados de input/output da última chamada que
		// efetivamente os informou.
		if hasLegacyTokenCounters(result.Usage) {
			r.lastUsage = result.Usage
		}

		// 2. Erro?
		if streamErr != "" {
			logging.Errorf(ctx, "agent.agentic-loop", "[Agent] erro na iteração %d: %s", iteration, result.Error)
			if _, err := r.persistAndAccountNativeMCP(ctx, result, iteration); err != nil {
				r.svc.finishToolPersistenceFailure(ctx, r.conversationID, r.turnID, r.assistantMessageID, result, r.surfaceOrigin)
				return
			}
			// chat:done é o evento terminal canônico — inclui ErrorMessage para que
			// adapters (CLI, frontend) exibam o erro sem depender de chat:stream terminal.
			event := r.buildErrorDoneEventWithContext(ctx, streamErr, iteration)
			if r.svc.persistTerminal(ctx, &event, database.TurnFailed, "provider_error") {
				r.svc.emitter.Emit("chat:done", event)
			}
			return
		}

		// 3. Limite de saída: tool calls locais são descartadas antes de qualquer
		// efeito e podem receber uma única reformulação em chamadas menores.
		if result.Finish.Reason == llm.FinishReasonMaxTokens {
			r.logOutputLimit(ctx, result, iteration)
			if r.recoverOutputLimitedToolCalls(ctx, result, iteration) {
				continue
			}
			r.finishOutputLimit(ctx, result, iteration)
			return
		}

		// 4. finish_reason="stop" → resposta final
		if result.IsDone {
			r.finishFinalResult(ctx, result, iteration)
			return
		}

		// TTS proativo: verbaliza segmentos intermediários (não interrompe áudio anterior).
		if r.svc.onSpeechRequest != nil && result.FullResponse != "" {
			r.svc.onSpeechRequest(ctx, r.conversationID, "", "assistant", result.FullResponse, "segment", r.params.ProfileSlug, false)
		}

		// 5. finish_reason="tool_calls" → executar ferramentas
		nextCtx, stopTools := r.executeToolIteration(ctx, result, iteration)
		if stopTools {
			return
		}
		ctx = nextCtx
	}

	// Atingiu limite de iterações
	r.finishLimitReached(ctx)
}

func (r *agenticLoopRunner) recoverOutputLimitedToolCalls(ctx context.Context, result AgenticResult, iteration int) bool {
	if len(result.ToolCalls) == 0 || len(result.NativeMCPEvents) > 0 ||
		r.outputLimitRepairUsed || iteration+1 >= r.maxIterations {
		return false
	}

	names := make(map[string]struct{}, len(result.ToolCalls))
	for _, call := range result.ToolCalls {
		if name := strings.TrimSpace(call.Function.Name); name != "" {
			names[name] = struct{}{}
		}
	}
	toolNames := sortedToolNames(names)
	r.outputLimitRepairUsed = true
	r.messages = append(r.messages, llm.Message{
		Role: "user",
		Content: "A geração anterior atingiu o limite de saída enquanto construía chamadas locais de ferramenta. " +
			"Nenhuma chamada desse lote foi executada. Preserve as ações concluídas nas iterações anteriores. " +
			"Use chamadas menores com JSON completo somente se preservarem o resultado pedido. Para editar conteúdo, prefira operações incrementais oferecidas pela ferramenta ou pelo conector. " +
			"Não divida uma substituição integral em gravações que se sobrescrevam, nem repita uma criação para acrescentar partes. " +
			"Se nenhuma sequência suportada preservar o pedido, inclusive quando a operação precisar ser atômica, explique a limitação. Não reenvie o mesmo conteúdo grande. Ferramentas interrompidas: " + strings.Join(toolNames, ", "),
	})
	logging.Infof(ctx, "agent.agentic-loop",
		"tool calls bloqueadas por limite de saída; solicitando reformulação (iteração=%d, tools=%s)",
		iteration, strings.Join(toolNames, ","))
	return true
}

func (r *agenticLoopRunner) logOutputLimit(ctx context.Context, result AgenticResult, iteration int) {
	logging.Infof(ctx, "agent.agentic-loop",
		"provider sinalizou limite de geração (iteração=%d, finish_reason=%s, raw_reason=%q, provider=%q, model=%q, output_limit=%d, output_tokens=%v, reasoning_tokens=%v, response_bytes=%d, tool_calls=%d)",
		iteration, result.Finish.Reason, result.Finish.RawReason, result.Finish.Provider,
		result.Finish.Model, result.Finish.OutputLimit,
		optionalUsageTokenCount(result.Usage.OutputTokensReported, result.Usage.CompletionTokens),
		optionalUsageTokenCount(result.Usage.ReasoningTokensReported, result.Usage.ReasoningTokens),
		result.Finish.ResponseBytes, len(result.ToolCalls))
}

func (r *agenticLoopRunner) finishOutputLimit(ctx context.Context, result AgenticResult, iteration int) {
	r.finishFinalResult(ctx, result, iteration)
}

func optionalUsageTokenCount(reported bool, value int) any {
	if !reported {
		return "unavailable"
	}
	return value
}

func hasLegacyTokenCounters(usage llm.Usage) bool {
	return usage.PromptTokens != 0 || usage.CompletionTokens != 0 ||
		usage.TotalTokens != 0 || usage.OutputTokensReported
}

// streamIteration executa o streaming do LLM para uma iteração, com auto-retry
// opcional e o fallback MCP nativo→adapter no mesmo turno (AEP-0021, AEP-0064).
//
// Retorna o resultado da iteração, a mensagem de erro terminal de streaming (vazia
// em sucesso) e stop=true quando o cancelamento já foi tratado (chat:done emitido)
// e o loop deve retornar imediatamente.
func (r *agenticLoopRunner) streamIteration(ctx context.Context, iteration int) (AgenticResult, string, bool) {
	var result AgenticResult
	var lastStreamErr string
	attempts := 1
	if r.streamingRecoveryEnabled {
		attempts = r.maxRecoveryAttempts
	}
	budget := llm.NewStreamAttemptBudget(attempts)
	for {
		if ctx.Err() != nil {
			r.svc.emitAgenticContextDone(ctx, r.conversationID, r.turnID, r.assistantMessageID, r.surfaceOrigin, iteration-1, r.totalToolCallCount, r.toolsUsedSet)
			return result, "", true
		}
		handler := r.newHandler(r.conversationID, iteration)
		projection := streamProjection(ctx, iteration)
		handler.BindProjection(projection)
		if setter, ok := handler.(interface{ SetAssistantMessageID(string) }); ok {
			setter.SetAssistantMessageID(r.assistantMessageID)
		}
		var setInitialResponse func(string, string)
		if prefillSetter, ok := handler.(interface{ SetInitialResponse(string, string) }); ok {
			setInitialResponse = prefillSetter.SetInitialResponse
		}
		params := r.params
		params.StreamAttempts = budget
		if r.continuationPrefixCommitted {
			params.AllowAssistantPrefill = false
			params.ContinueViaUserMessage = false
		}
		r.messages = r.svc.applyContinuationPrefill(ctx, r.messages, params, r.assistantMessageID, setInitialResponse)
		toolNames := make([]string, 0, len(r.activeToolDefs))
		for _, definition := range r.activeToolDefs {
			toolNames = append(toolNames, definition.Function.Name)
		}
		logging.Debugf(ctx, "agent.agentic-loop", "[Agent] definições locais enviadas ao provider (iteração %d): %v", iteration, toolNames)
		if err := r.svc.streamWithTextRecovery(ctx, r.activeStreamer, r.messages, params, handler, r.activeToolDefs); err != nil {
			r.svc.emitFinalizationErrorDone(ctx, r.conversationID, r.turnID, r.assistantMessageID, r.surfaceOrigin)
			return result, "", true
		}
		// Um callback rejeitado por perda do binding não é resultado vazio
		// nem falha repetível do provider. Encerrar sem avançar tools/iteração.
		if !projection.OwnsStream() {
			return result, "", true
		}
		// Fallback nativo→adapter no MESMO turno: se o provider sinalizou que o
		// modelo não suporta MCP nativo, troca para o streamer/tools em modo
		// adapter (bridges presentes) e re-tenta esta iteração SEM consumir uma
		// tentativa de recovery. Consume() garante que isso ocorre só uma vez.
		if fb := r.params.NativeMCPFallback; fb != nil && fb.Consume() {
			logging.Infof(ctx, "agent.agentic-loop", "[Agent] MCP nativo não suportado (iteração %d): re-tentando o mesmo turno em modo adapter com bridge tools", iteration)
			r.useMCPAdapter(fb)
			if resetter, ok := handler.(interface{ ResetStreamAttempt() }); ok {
				resetter.ResetStreamAttempt()
			}
			continue
		}
		result = handler.Result()
		if fb := r.params.NativeMCPFallback; fb != nil && fb.ConsumeAfterResponse() {
			// Não resetar o handler nem repetir a iteração: seus efeitos e
			// resultados continuam pelo fluxo normal de persistência/execução.
			r.useMCPAdapter(fb)
			logging.Warnf(ctx, "agent.agentic-loop", "contrato MCP nativo incompatível: próximas chamadas em adapter; resposta atual preservada (iteração %d)", iteration)
		}
		if compatibility := r.params.Compatibility; compatibility != nil &&
			(strings.TrimSpace(result.FullResponse) != "" || strings.TrimSpace(result.Reasoning) != "" ||
				len(result.ToolCalls) > 0 || len(result.NativeMCPEvents) > 0) {
			compatibility.MarkNonRetryableEffect()
		}
		if ctx.Err() != nil {
			if finisher, ok := handler.(interface{ FinishThinkingIfActive() }); ok {
				finisher.FinishThinkingIfActive()
			}
			if err := r.persistPartialFrom(ctx, handler); err != nil {
				r.svc.emitFinalizationErrorDone(ctx, r.conversationID, r.turnID, r.assistantMessageID, r.surfaceOrigin)
				return result, "", true
			}
			r.svc.emitAgenticContextDone(ctx, r.conversationID, r.turnID, r.assistantMessageID, r.surfaceOrigin, iteration, r.totalToolCallCount, r.toolsUsedSet)
			return result, "", true
		}
		if result.Error == "" {
			lastStreamErr = ""
			break
		}
		lastStreamErr = result.Error
		// Mesma regra do streaming simples: o que o provider marcou como não
		// repetível não volta ao agente por conta do app (AEP-0084 D4).
		if barrier, ok := handler.(interface{ ErrorNotRetryable() bool }); ok && barrier.ErrorNotRetryable() {
			if finisher, ok := handler.(interface{ FinishThinkingIfActive() }); ok {
				finisher.FinishThinkingIfActive()
			}
			if err := r.persistPartialFrom(ctx, handler); err != nil {
				r.svc.emitFinalizationErrorDone(ctx, r.conversationID, r.turnID, r.assistantMessageID, r.surfaceOrigin)
				return result, "", true
			}
			logging.Errorf(ctx, "agent.agentic-loop", "[Agent] streaming interrompido sem repetição possível (iteração %d): %s", iteration, result.Error)
			break
		}
		if !budget.CanRetry() {
			if finisher, ok := handler.(interface{ FinishThinkingIfActive() }); ok {
				finisher.FinishThinkingIfActive()
			}
			if err := r.persistPartialFrom(ctx, handler); err != nil {
				r.svc.emitFinalizationErrorDone(ctx, r.conversationID, r.turnID, r.assistantMessageID, r.surfaceOrigin)
				return result, "", true
			}
			break
		}
		logging.Errorf(ctx, "agent.agentic-loop", "[Agent] streaming interrompido (iteração %d, tentativa %d/%d): %s", iteration, budget.Current(), attempts, result.Error)
		if resetter, ok := handler.(interface{ ResetStreamAttempt() }); ok {
			resetter.ResetStreamAttempt()
		}
		budget.Retry()
	}
	return result, lastStreamErr, false
}

// useMCPAdapter preserva tools carregadas durante o turno nas duas transições.
func (r *agenticLoopRunner) useMCPAdapter(fb *llm.NativeMCPAdapterFallback) {
	if fb.Streamer != nil {
		r.activeStreamer = fb.Streamer
	}
	if fb.ResolveToolDefs != nil {
		r.activeResolve = fb.ResolveToolDefs
	}
	if fb.RestoreToolDefs != nil {
		r.activeToolDefs = fb.RestoreToolDefs(r.activeToolDefs)
	}
}

// persistPartialFrom salva o que a iteração alcançou a escrever antes de
// terminar sem resposta. Nem todo handler sabe finalizar um parcial.
func (r *agenticLoopRunner) persistPartialFrom(ctx context.Context, handler IterationHandler) error {
	partialHandler, ok := handler.(interface{ Finalize() (string, string) })
	if !ok {
		return nil
	}
	partialContent, partialReasoning := partialHandler.Finalize()
	return r.svc.persistAssistantPartial(ctx, r.assistantMessageID, partialContent, partialReasoning)
}

// finishFinalResult trata um desfecho terminal: contabiliza eventuais MCP calls
// nativas, emite chat:segment_done final e delega a SaveAndFinish.
func (r *agenticLoopRunner) finishFinalResult(ctx context.Context, result AgenticResult, iteration int) {
	// MCP nativo pode aparecer em uma resposta final (finish_reason="stop").
	// A persistência ocorre em SaveAndFinish; aqui só atualizamos stats.
	if len(result.NativeMCPEvents) > 0 {
		for _, ev := range result.NativeMCPEvents {
			if !ev.IsCompleted {
				continue
			}
			r.totalToolCallCount++
			r.toolsUsedSet[ev.Name] = struct{}{}
		}
	}

	if result.FullResponse != "" {
		r.svc.emitter.Emit("chat:segment_done", ports.SegmentDoneEvent{
			ConversationID:     r.conversationID,
			TurnID:             r.turnID,
			AssistantMessageID: r.assistantMessageID,
			Content:            result.FullResponse,
			Iteration:          iteration,
			HasMore:            false,
			SurfaceOrigin:      r.surfaceOrigin,
		})
	}

	r.svc.SaveAndFinish(ctx, r.conversationID, r.turnID, r.assistantMessageID, result, r.params.ProfileSlug, &LoopStats{
		IterationCount: iteration + 1,
		ToolCallCount:  r.totalToolCallCount,
		ToolsUsed:      r.toolsUsedSet,
		LastUsage:      r.lastUsage,
	}, r.surfaceOrigin)
}

func assistantMessageForToolIteration(result AgenticResult) llm.Message {
	return llm.Message{
		Role:             "assistant",
		Content:          result.FullResponse,
		ReasoningContent: result.ReplayReasoningContent,
		ToolCalls:        result.ToolCalls,
	}
}

type toolReductionStats struct {
	pages, pageBytes, diagnostics int
}

func reconcileToolContentsWithContracts(ctx context.Context, results []tools.ToolExecutionResult, contents []string) toolReductionStats {
	var stats toolReductionStats
	for i, execution := range results {
		if i >= len(contents) {
			break
		}
		original := tools.ContentForModel(execution.Result)
		if contents[i] == original {
			continue
		}
		if contents[i] == "" {
			// Budget zero: o pre-check removeu deliberadamente a mensagem.
			// Não recoloque nem mesmo um diagnóstico fora da contagem.
			continue
		}
		// O pre-check legado calcula a quota de cada resultado. Reaplicamos essa
		// quota ao contrato da tool para não cortar JSON/raw nem deixar
		// output_window apontar além dos bytes realmente enviados.
		content, window := tools.ContentForModelWithinLimit(ctx, execution.Result, len(contents[i]), execution.MCPIdentity != nil)
		contents[i] = content
		if window != nil {
			stats.pages++
			stats.pageBytes += window.Returned
		} else if content != "" && content != original {
			stats.diagnostics++
		}
	}
	return stats
}

// executeToolIteration trata o caminho finish_reason="tool_calls": persiste MCP
// nativo, executa as bridge tools (com retry), emite eventos, persiste resultados
// e emite o segment_done da iteração. Retorna o contexto atualizado (pode ser
// trocado por controles de runtime/skill) e stop=true quando o turno/conversa
// deixou de existir e o loop deve abortar.
func (r *agenticLoopRunner) executeToolIteration(ctx context.Context, result AgenticResult, iteration int) (context.Context, bool) {
	// 5a. Persiste MCP calls nativas desta iteração antes das bridge calls
	iterationNativeTools, nativeErr := r.persistAndAccountNativeMCP(ctx, result, iteration)
	if nativeErr != nil {
		r.svc.finishToolPersistenceFailure(ctx, r.conversationID, r.turnID, r.assistantMessageID, result, r.surfaceOrigin)
		return ctx, true
	}

	// 5b. Adiciona mensagem do assistant ao histórico para próxima iteração
	// (Persistência no DB movida para após execução — AEP-0039 Fase 5)
	r.messages = append(r.messages, assistantMessageForToolIteration(result))

	// 5d. Executa ferramentas em paralelo
	toolCalls := convertToolCalls(result.ToolCalls)
	// Defesa (repo-driven): evita iniciar execução/persistência de tools se o
	// turno já não existe (ou pertence a outra conversa).
	if !r.turnStillValid(ctx) {
		return ctx, true
	}
	execBatch := r.svc.executeToolCallsWithRuntimeControls(ctx, toolCalls, toolinvocations.Origin{ChatExecutionID: executionIDRef(ctx),
		Type:           toolinvocations.OriginChat,
		ID:             r.turnID,
		ConversationID: r.conversationID,
		TurnID:         r.turnID,
	}, r.conversationID, r.turnID, r.assistantMessageID, iteration, r.surfaceOrigin)
	ctx = execBatch.Context
	execResults := execBatch.Executions
	if r.stopOnToolPersistenceFailure(ctx, result, execBatch, nil, iteration) {
		return ctx, true
	}

	// 5e. Retry automático para erros retryable (AEP-0039 Fase 3)
	retriedCallIDs := r.retryRetryableTools(ctx, toolCalls, execResults, execBatch.PersistedByCallID, iteration)
	if r.stopOnToolPersistenceFailure(ctx, result, execBatch, retriedCallIDs, iteration) {
		return ctx, true
	}
	recordRecentToolUsage(ctx, execResults)

	// 5f. Emit tool_end/failure events e acumula stats
	iterationTools := r.emitToolEndsAndAccount(execResults, retriedCallIDs)
	r.activeToolDefs = expandToolDefsFromCatalogResults(r.activeToolDefs, execResults, r.activeResolve)

	// 5f-ii. AEP-0039 Fase 4: pre-check de context window — trunca resultados se necessário.
	// Usa cópia para truncamento; o conteúdo original é preservado para persistência no DB.
	toolContents := make([]string, len(execResults))
	for i, res := range execResults {
		toolContents[i] = tools.ContentForModel(res.Result)
	}

	// 5f-iii. Persiste o texto intermediário do assistant. AEP-0078 depreca o L3:
	// novas mensagens não gravam mais o JSON tool_calls; o snapshot exibível fica
	// em tool_invocations.metadata, associado por tool_call_id.
	// A identidade da chamada ao modelo vem de (turn_id, iteration) no ledger.
	// Só persista uma mensagem quando houver conteúdo conversacional.
	if err := r.persistToolIterationContent(ctx, result, iteration, execResults); err != nil {
		if errors.Is(err, chat.ErrConversationDeleted) {
			return ctx, true
		}
		logging.Errorf(ctx, "agent.agentic-loop", "erro ao salvar mensagem intermediária: %v", err)
		r.svc.emitFinalizationErrorDone(ctx, r.conversationID, r.turnID, r.assistantMessageID, r.surfaceOrigin)
		return ctx, true
	}

	if turn := contextrules.FromTurn(ctx); turn != nil && iteration+1 < r.maxIterations {
		var files []string
		for _, result := range execResults {
			if result.Error == nil && !result.Result.IsError && result.Result.ReadFilePath != "" {
				files = append(files, result.Result.ReadFilePath)
			}
		}
		blocks, err := turn.FilesRead(ctx, files)
		if err != nil {
			logging.Warnf(ctx, "agent.context", "Falha ao consultar regras dos arquivos lidos: %v", err)
		}
		if len(blocks) > 0 {
			r.messages = prompt.AddTurnContext(r.messages, contextprovider.RenderBlocks(blocks))
		}
	}
	if iteration+1 < r.maxIterations && !r.prepareToolContext(ctx, iteration, execResults, toolContents) {
		if ctx.Err() != nil {
			r.svc.emitAgenticContextDone(ctx, r.conversationID, r.turnID, r.assistantMessageID, r.surfaceOrigin, iteration, r.totalToolCallCount, r.toolsUsedSet)
			return ctx, true
		}
		event := r.buildErrorDoneEventWithContext(ctx, ports.ChatErrorToolContext, iteration)
		if r.svc.persistTerminal(ctx, &event, database.TurnFailed, "internal_error") {
			r.svc.emitter.Emit("chat:done", event)
		}
		return ctx, true
	}

	// 5f-iv. Resultados técnicos já foram persistidos exclusivamente no ledger.
	// O protocolo role=tool abaixo existe somente no slice em memória enviado ao
	// LLM durante este loop.
	for i, execResult := range execResults {
		// O histórico do LLM recebe o envelope já medido pelo pre-check: truncado
		// quando a janela apertou, íntegro quando coube.
		content := toolContents[i]
		r.messages = append(r.messages, llm.Message{
			Role:       "tool",
			Content:    content,
			ToolCallID: execResult.CallID,
		})
	}

	// 5g. Emite token stats atualizadas em tempo real
	r.emitTokenStatsUpdate()

	// 5g. Emite segment_done com resumo de tools da iteração (AEP-0039)
	allIterTools := append(iterationNativeTools, iterationTools...)
	r.svc.emitter.Emit("chat:segment_done", ports.SegmentDoneEvent{
		ConversationID:     r.conversationID,
		TurnID:             r.turnID,
		AssistantMessageID: r.assistantMessageID,
		Content:            result.FullResponse,
		Iteration:          iteration,
		HasMore:            true,
		ToolsInIteration:   allIterTools,
		SurfaceOrigin:      r.surfaceOrigin,
	})
	return ctx, false
}

func (r *agenticLoopRunner) persistToolIterationContent(ctx context.Context, result AgenticResult, iteration int, executions []tools.ToolExecutionResult) error {
	if strings.TrimSpace(result.FullResponse) == "" && strings.TrimSpace(result.Reasoning) == "" {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
	defer cancel()
	var message *chat.Message
	err := executionProjection(ctx).CommitContent(iteration, result.FullResponse, result.Reasoning, func() (string, error) {
		var saveErr error
		message, saveErr = r.svc.turns.SaveIntermediate(ctx, executionID(ctx), r.assistantMessageID, chat.MessageOptions{
			ChatExecutionID: executionIDRef(ctx), ConversationID: r.conversationID, TurnID: &r.turnID,
			Role: "assistant", Content: result.FullResponse, Reasoning: result.Reasoning, Model: result.Model,
		})
		if saveErr != nil {
			return "", saveErr
		}
		return message.ID, nil
	})
	if err != nil {
		return err
	}
	if message != nil {
		r.continuationPrefixCommitted = true
		r.svc.tagChatToolInvocationsWithAssistantMessage(ctx, r.conversationID, r.turnID, executions, message.ID)
	}
	return nil
}

// Uma chamada sem registro confirmado não alimenta outra iteração nem retry.
// O serviço do ledger já impede executar a ferramenta quando a admissão falha.
func (r *agenticLoopRunner) stopOnToolPersistenceFailure(ctx context.Context, result AgenticResult, batch toolExecutionBatch, retried map[string]struct{}, iteration int) bool {
	if !batch.persistenceFailed() {
		return false
	}
	r.emitToolEndsAndAccount(batch.Executions, retried)
	if err := r.persistToolIterationContent(ctx, result, iteration, batch.Executions); err != nil {
		logging.Errorf(ctx, "agent.agentic-loop", "falha ao preservar fonte intermediária após erro do ledger: %v", err)
	}
	r.svc.emitFinalizationErrorDone(ctx, r.conversationID, r.turnID, r.assistantMessageID, r.surfaceOrigin)
	return true
}

// persistAndAccountNativeMCP persiste as MCP calls nativas da iteração e
// contabiliza as completas nas estatísticas do loop, retornando o resumo para o
// segment_done (AEP-0039 Fase 1).
func (r *agenticLoopRunner) persistAndAccountNativeMCP(ctx context.Context, result AgenticResult, iteration int) ([]ports.ToolSummary, error) {
	if len(result.NativeMCPEvents) == 0 {
		return nil, nil
	}
	if err := r.svc.persistNativeMCPCalls(ctx, r.conversationID, r.turnID, result.NativeMCPEvents, iteration); err != nil {
		return nil, err
	}
	var iterationNativeTools []ports.ToolSummary
	for _, ev := range result.NativeMCPEvents {
		if ev.IsCompleted {
			status := "ok"
			if ev.Error != "" {
				status = "error"
			}
			iterationNativeTools = append(iterationNativeTools, ports.ToolSummary{
				Name:        ev.Name,
				Status:      status,
				Origin:      OriginMCPNative,
				ServerLabel: ev.ServerLabel,
			})
			r.totalToolCallCount++
			r.toolsUsedSet[ev.Name] = struct{}{}
			if ev.Error == "" {
				recordRecentToolNames(ctx, ev.Name)
			}
		}
	}
	return iterationNativeTools, nil
}

func recordRecentToolUsage(ctx context.Context, results []tools.ToolExecutionResult) {
	names := make([]string, 0, len(results))
	for _, result := range results {
		if !result.Result.IsError {
			names = append(names, result.ToolName)
		}
	}
	recordRecentToolNames(ctx, names...)
}

func recordRecentToolNames(ctx context.Context, names ...string) {
	runtime, ok := tools.ToolCatalogRuntimeFromContext(ctx)
	if !ok || runtime.Store == nil {
		return
	}
	runtime.Store.RecordUsage(runtime.ConversationID, runtime.ProfileSlug, names...)
}

// turnStillValid valida, de forma repo-driven, que a mensagem do turno ainda
// existe e pertence à conversa atual antes de executar/persistir tools. Não
// acessa o DB global diretamente para permitir repos alternativos/mocks.
func (r *agenticLoopRunner) turnStillValid(ctx context.Context) bool {
	if r.svc.msgRepo == nil {
		// Se o repo não está configurado, não temos como validar; segue o fluxo.
		return true
	}
	turnMsg, err := r.svc.msgRepo.GetMessage(ctx, r.turnID)
	if err != nil {
		logging.Errorf(ctx, "agent.agentic-loop", "[Agent] turn message %s não existe mais antes de executar tools: %v", r.turnID, err)
		return false
	}
	if turnMsg == nil {
		// Defesa: um repo/mock pode devolver (nil, nil). Tratamos como turno
		// inexistente e abortamos a execução de tools (mesmo efeito do erro),
		// evitando panic ao acessar turnMsg.ConversationID.
		logging.Errorf(ctx, "agent.agentic-loop", "[Agent] turn message %s retornou nil sem erro antes de executar tools; abortando", r.turnID)
		return false
	}
	turnConv := strings.TrimSpace(turnMsg.ConversationID)
	conv := strings.TrimSpace(r.conversationID)
	// Se o repo não popula ConversationID, não temos como validar; segue o fluxo.
	if turnConv != "" && conv != "" && turnConv != conv {
		logging.Errorf(ctx, "agent.agentic-loop", "[Agent] turn message %s pertence a outra conversa (%s); abortando execução de tools", r.turnID, turnMsg.ConversationID)
		return false
	}
	return true
}

// retryRetryableTools re-executa tools com erro retryable (AEP-0039 Fase 3),
// emitindo a sequência de eventos tool_end(falha)→tool_failure→tool_start(retry).
// Substitui os resultados re-tentados in-place em execResults e persistedByCallID,
// retornando o conjunto de CallIDs que foram re-tentados.
func (r *agenticLoopRunner) retryRetryableTools(ctx context.Context, toolCalls []tools.ToolCall, execResults []tools.ToolExecutionResult, persistedByCallID map[string]bool, iteration int) map[string]struct{} {
	retriedCallIDs := make(map[string]struct{})
	for i, execResult := range execResults {
		if execResult.Result.IsError && execResult.Retryable && iteration < r.maxIterations-1 {
			retriedCallIDs[execResult.CallID] = struct{}{}
			retryOrigin, retryServerLabel, retryName := toolPresentation(execResult.ToolName, execResult.MCPIdentity)
			// Emite tool_end para a tentativa que falhou (attempt=0)
			EmitToolEnd(r.svc.emitter, ports.ToolEndEvent{
				ConversationID:     r.conversationID,
				TurnID:             r.turnID,
				AssistantMessageID: r.assistantMessageID,
				Name:               retryName,
				CallID:             execResult.CallID,
				Status:             "error",
				ErrorKind:          string(execResult.ErrorKind),
				ErrorCode:          execResult.ErrorCode,
				Summary:            truncateString(execResult.Result.Content, MaxResultDisplaySize),
				Origin:             retryOrigin,
				ServerLabel:        retryServerLabel,
				DurationMs:         execResult.DurationMs,
				Attempt:            0,
				SurfaceOrigin:      r.surfaceOrigin,
			})
			// Emite tool_failure com willRetry=true
			EmitToolFailure(r.svc.emitter, ports.ToolFailureEvent{
				ConversationID:     r.conversationID,
				TurnID:             r.turnID,
				AssistantMessageID: r.assistantMessageID,
				Name:               retryName,
				CallID:             execResult.CallID,
				ErrorKind:          string(execResult.ErrorKind),
				Retryable:          true,
				Message:            truncateString(execResult.Result.Content, MaxResultDisplaySize),
				DurationMs:         execResult.DurationMs,
				Origin:             retryOrigin,
				WillRetry:          true,
				Attempt:            0,
				SurfaceOrigin:      r.surfaceOrigin,
			})
			logging.Errorf(ctx, "agent.agentic-loop", "[Agent] tool %s falhou (kind=%s), tentando retry...", retryName, execResult.ErrorKind)
			// Emite tool_start para a nova tentativa (attempt=1)
			EmitToolStart(r.svc.emitter, ports.ToolStartEvent{
				ConversationID:     r.conversationID,
				TurnID:             r.turnID,
				AssistantMessageID: r.assistantMessageID,
				Name:               retryName,
				CallID:             execResult.CallID,
				Args:               toolCalls[i].Function.Arguments,
				Origin:             retryOrigin,
				ServerLabel:        retryServerLabel,
				Attempt:            1,
				SurfaceOrigin:      r.surfaceOrigin,
			})
			retried, retriedPersisted := r.svc.executeToolCall(ctx, toolCalls[i], toolinvocations.Origin{ChatExecutionID: executionIDRef(ctx),
				Type:           toolinvocations.OriginChat,
				ID:             r.turnID,
				ConversationID: r.conversationID,
				TurnID:         r.turnID,
			}, iteration)
			execResults[i] = retried
			persistedByCallID[retried.CallID] = retriedPersisted
			if !retriedPersisted {
				break
			}
		}
	}
	return retriedCallIDs
}

// emitToolEndsAndAccount emite tool_end (e tool_failure quando aplicável) para
// cada execução e acumula as estatísticas do loop, retornando o resumo das tools
// da iteração (AEP-0039).
func (r *agenticLoopRunner) emitToolEndsAndAccount(execResults []tools.ToolExecutionResult, retriedCallIDs map[string]struct{}) []ports.ToolSummary {
	var iterationTools []ports.ToolSummary
	for _, execResult := range execResults {
		origin, serverLabel, logicalName := toolPresentation(execResult.ToolName, execResult.MCPIdentity)
		status := "ok"
		if execResult.Result.IsError {
			status = "error"
		}
		attempt := 0
		if _, wasRetried := retriedCallIDs[execResult.CallID]; wasRetried {
			attempt = 1
		}
		EmitToolEnd(r.svc.emitter, ports.ToolEndEvent{
			ConversationID:     r.conversationID,
			TurnID:             r.turnID,
			AssistantMessageID: r.assistantMessageID,
			Name:               logicalName,
			CallID:             execResult.CallID,
			Status:             status,
			ErrorKind:          string(execResult.ErrorKind),
			ErrorCode:          execResult.ErrorCode,
			PostToolHookFailed: execResult.PostToolHookFailed,
			Summary:            truncateString(execResult.Result.Content, MaxResultDisplaySize),
			Origin:             origin,
			ServerLabel:        serverLabel,
			DurationMs:         execResult.DurationMs,
			Attempt:            attempt,
			SurfaceOrigin:      r.surfaceOrigin,
		})

		// AEP-0039 Fase 3: emite tool_failure para erros classificados (sem retry)
		if execResult.Result.IsError && execResult.ErrorKind != "" {
			EmitToolFailure(r.svc.emitter, ports.ToolFailureEvent{
				ConversationID:     r.conversationID,
				TurnID:             r.turnID,
				AssistantMessageID: r.assistantMessageID,
				Name:               logicalName,
				CallID:             execResult.CallID,
				ErrorKind:          string(execResult.ErrorKind),
				Retryable:          execResult.Retryable,
				Message:            truncateString(execResult.Result.Content, MaxResultDisplaySize),
				DurationMs:         execResult.DurationMs,
				Origin:             origin,
				Attempt:            attempt,
				SurfaceOrigin:      r.surfaceOrigin,
			})
		}

		// AEP-0039: acumula stats
		iterationTools = append(iterationTools, ports.ToolSummary{
			Name:        logicalName,
			Status:      status,
			ErrorKind:   string(execResult.ErrorKind),
			DurationMs:  execResult.DurationMs,
			Origin:      origin,
			ServerLabel: serverLabel,
		})
		r.totalToolCallCount++
		r.toolsUsedSet[logicalName] = struct{}{}
	}
	return iterationTools
}

// emitTokenStatsUpdate consulta as estatísticas de tokens da conversa e emite
// chat:token_stats_update em tempo real (no-op se getTokenStats não estiver configurado).
func (r *agenticLoopRunner) emitTokenStatsUpdate() {
	if r.svc.getTokenStats == nil {
		return
	}
	stats, err := r.svc.getTokenStats(r.conversationID)
	if err != nil || stats == nil {
		return
	}
	r.svc.emitter.Emit("chat:token_stats_update", ports.TokenStatsUpdateEvent{
		ConversationID:              r.conversationID,
		PromptTokens:                stats.PromptTokens,
		CompletionTokens:            stats.CompletionTokens,
		TotalTokens:                 stats.TotalTokens,
		CacheReadTokens:             stats.CacheReadTokens,
		CacheWriteTokens:            stats.CacheWriteTokens,
		CacheMissTokens:             stats.CacheMissTokens,
		CacheHitRate:                stats.CacheHitRate,
		CacheTokensReported:         stats.CacheTokensReported,
		PromptCacheEnabled:          stats.PromptCacheEnabled,
		ContextTokens:               stats.ContextTokens,
		ContextUsage:                stats.ContextUsage,
		ContextLimit:                stats.ContextLimit,
		IsNearLimit:                 stats.IsNearLimit,
		IsCritical:                  stats.IsCritical,
		MessageCount:                stats.MessageCount,
		ModelCallCount:              stats.ModelCallCount,
		SystemPromptEstimatedTokens: stats.SystemPromptEstimatedTokens,
		SummaryTokens:               stats.SummaryTokens,
		MessagesInContextCount:      stats.MessagesInContextCount,
		MessagesInContextTokens:     stats.MessagesInContextTokens,
		MessagesOutOfContextCount:   stats.MessagesOutOfContextCount,
		MessagesOutOfContextTokens:  stats.MessagesOutOfContextTokens,
		ToolsUsedCount:              stats.ToolsUsedCount,
		ToolBreakdown:               stats.ToolBreakdown,
	})
}

// limitReachedNotice é o aviso mostrado e falado quando o loop agêntico esgota
// as iterações permitidas.
const limitReachedNotice = "Limite de iterações do agente atingido. A resposta pode estar incompleta."

// finishLimitReached emite os eventos terminais quando o loop atinge o teto de
// iterações (delta informativo, terminal, chat:speak e chat:done com
// Reason="limit_reached").
func (r *agenticLoopRunner) finishLimitReached(ctx context.Context) {
	responseBytes := r.lastFinish.ResponseBytes
	doneEvent := ports.DoneEvent{
		ConversationID:       r.conversationID,
		ItemID:               ports.ResponseItemID(r.turnID),
		TurnID:               r.turnID,
		AssistantMessageID:   r.assistantMessageID,
		HadToolCalls:         r.totalToolCallCount > 0,
		Reason:               "limit_reached",
		IterationCount:       r.maxIterations,
		ToolCallCount:        r.totalToolCallCount,
		ToolsUsed:            sortedToolNames(r.toolsUsedSet),
		PromptTokens:         r.lastUsage.PromptTokens,
		CompletionTokens:     r.lastUsage.CompletionTokens,
		CacheReadTokens:      r.lastUsage.CacheReadTokens,
		CacheWriteTokens:     r.lastUsage.CacheWriteTokens,
		CacheMissTokens:      r.lastUsage.CacheMissTokens,
		FinishReason:         string(r.lastFinish.Reason),
		RawReason:            r.lastFinish.RawReason,
		Provider:             r.lastFinish.Provider,
		Model:                r.lastFinish.Model,
		EffectiveOutputLimit: r.lastFinish.OutputLimit,
		ResponseBytes:        &responseBytes,
		SurfaceOrigin:        r.surfaceOrigin,
	}
	if r.lastDiagnosticUsage.OutputTokensReported {
		outputTokens := r.lastDiagnosticUsage.CompletionTokens
		doneEvent.OutputTokens = &outputTokens
	}
	if r.lastDiagnosticUsage.ReasoningTokensReported {
		reasoningTokens := r.lastDiagnosticUsage.ReasoningTokens
		doneEvent.ReasoningTokens = &reasoningTokens
	}
	if !r.svc.persistTerminal(ctx, &doneEvent, database.TurnInterrupted, "limit_reached") {
		return
	}
	func() {
		defer func() { r.svc.emitter.Emit("chat:done", doneEvent) }()
		if doneEvent.ErrorMessage != "" {
			return
		}
		doneEvent.TurnPatch, _ = r.svc.buildTurnPatch(ctx, r.conversationID, r.turnID)
		logging.Infof(ctx, "agent.agentic-loop", "[Agent] limite de %d iterações atingido para conversa %s", r.maxIterations, r.conversationID)
		r.svc.emitter.Emit("chat:stream", events.StreamEvent{
			Delta:          limitReachedNotice,
			Diagnostic:     true,
			Reset:          true,
			Sequence:       0,
			MessageID:      r.assistantMessageID,
			ConversationId: r.conversationID,
			ItemID:         ports.ResponseItemID(r.turnID),
			TurnID:         r.turnID,
			SurfaceOrigin:  r.surfaceOrigin,
		})
		r.svc.emitter.Emit("chat:stream", events.StreamEvent{
			Done:           true,
			MessageID:      r.assistantMessageID,
			ConversationId: r.conversationID,
			ItemID:         ports.ResponseItemID(r.turnID),
			TurnID:         r.turnID,
			SurfaceOrigin:  r.surfaceOrigin,
		})
		// O aviso de limite só existe neste chat:stream — sem chat:speak nada o
		// verbalizaria. Vai sem messageID: o aviso não é persistido, então a
		// strategy backend_audio falaria o conteúdo do banco no lugar dele.
		// Dispara antes de chat:done, que derruba os listeners.
		if r.svc.onSpeechRequest != nil {
			r.svc.onSpeechRequest(ctx, r.conversationID, "", "system", limitReachedNotice, "system_message", r.params.ProfileSlug, true)
		}
	}()

	if r.svc.triggerSummarize != nil {
		go func() {
			defer r.svc.recoverFromPanic(r.conversationID, "triggerSummarize")
			r.svc.triggerSummarize(context.WithoutCancel(ctx), r.conversationID, r.params.ProfileSlug, r.lastFinish.OutputLimit)
		}()
	}
}

// buildErrorDoneEvent monta o chat:done terminal de erro de streaming, incluindo
// as estatísticas acumuladas do loop até a iteração corrente.
func (r *agenticLoopRunner) buildErrorDoneEvent(errMessage string, iteration int) ports.DoneEvent {
	return r.buildErrorDoneEventWithContext(context.Background(), errMessage, iteration)
}

func (r *agenticLoopRunner) buildErrorDoneEventWithContext(ctx context.Context, errMessage string, iteration int) ports.DoneEvent {
	event := ports.DoneEvent{
		ConversationID:       r.conversationID,
		ItemID:               ports.ResponseItemID(r.turnID),
		TurnID:               r.turnID,
		AssistantMessageID:   r.assistantMessageID,
		SurfaceOrigin:        r.surfaceOrigin,
		HadToolCalls:         r.totalToolCallCount > 0,
		Reason:               "error",
		ErrorMessage:         errMessage,
		IterationCount:       iteration + 1,
		ToolCallCount:        r.totalToolCallCount,
		ToolsUsed:            sortedToolNames(r.toolsUsedSet),
		PromptTokens:         r.lastUsage.PromptTokens,
		CompletionTokens:     r.lastUsage.CompletionTokens,
		CacheReadTokens:      r.lastUsage.CacheReadTokens,
		CacheWriteTokens:     r.lastUsage.CacheWriteTokens,
		CacheMissTokens:      r.lastUsage.CacheMissTokens,
		FinishReason:         string(r.lastFinish.Reason),
		RawReason:            r.lastFinish.RawReason,
		Provider:             r.lastFinish.Provider,
		Model:                r.lastFinish.Model,
		EffectiveOutputLimit: r.lastFinish.OutputLimit,
	}
	if r.lastFinish.Provider != "" || r.lastFinish.Model != "" ||
		r.lastFinish.OutputLimit != 0 || r.lastFinish.RawReason != "" ||
		r.lastFinish.Reason != "" || r.lastFinish.ResponseBytes != 0 {
		responseBytes := r.lastFinish.ResponseBytes
		event.ResponseBytes = &responseBytes
	}
	if r.lastDiagnosticUsage.OutputTokensReported {
		outputTokens := r.lastDiagnosticUsage.CompletionTokens
		event.OutputTokens = &outputTokens
	}
	if r.lastDiagnosticUsage.ReasoningTokensReported {
		reasoningTokens := r.lastDiagnosticUsage.ReasoningTokens
		event.ReasoningTokens = &reasoningTokens
	}
	event.TurnPatch, _ = r.svc.buildTurnPatch(ctx, r.conversationID, r.turnID)
	return event
}

// resolveAgenticMaxIterations resolve o teto de iterações do loop: usa o valor do
// perfil (params) quando positivo, caindo no config do executor caso contrário.
// O executor só é consultado quando params não define o valor (lazy), preservando
// o comportamento de chamadores que rodam sem executor configurado.
// replaysReasoningContent diz se o histórico deste turno leva reasoning_content
// no wire. Quem não replica não gasta janela com ele.
func (r *agenticLoopRunner) replaysReasoningContent() bool {
	return llm.ReplaysReasoningContent(r.activeStreamer)
}

func resolveAgenticMaxIterations(params llm.ChatParams, executor *tools.Executor) int {
	if params.MaxAgenticIterations > 0 {
		return params.MaxAgenticIterations
	}
	return executor.Config().MaxIterations
}

// normalizeRecoveryMaxAttempts normaliza o número máximo de tentativas de recovery
// de streaming: default 3 quando não informado, com piso de 1.
func normalizeRecoveryMaxAttempts(maxAttempts int) int {
	if maxAttempts <= 0 {
		maxAttempts = 3
	}
	if maxAttempts < 1 {
		maxAttempts = 1
	}
	return maxAttempts
}

// buildAgenticInvocationContext propaga o contexto de invocação para as tools.
// Sempre carrega a identidade da conversa/turno/profile (AEP-0068, usado pela
// tool `subagent`); os campos de superfície (tab/arquivo) só quando presentes.
func buildAgenticInvocationContext(ctx context.Context, params llm.ChatParams, conversationID, turnID string) context.Context {
	return invocationctx.With(ctx, invocationctx.InvocationContext{
		TabType:        params.TabType,
		ActiveFilePath: params.ActiveFilePath,
		SurfaceState:   chat.DecodeSurfaceJSONMap(params.SurfaceStateJSON, "[agent] surface state payload"),
		SurfaceContext: chat.DecodeCanonicalSurfaceContextJSON(params.SurfaceContextJSON, "[agent] surface context payload"),
		ConversationID: conversationID,
		TurnID:         turnID,
		ProfileSlug:    params.ProfileSlug,
		Source:         params.Source,
		SurfaceTabID:   params.SurfaceTabID,
	})
}

func sortedToolNames(set map[string]struct{}) []string {
	names := make([]string, 0, len(set))
	for name := range set {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}
