package agent

import (
	"assistente/internal/acp"
	"assistente/internal/logging"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"assistente/internal/chat"
	"assistente/internal/core/ports"
	"assistente/internal/database"
	"assistente/internal/events"
	"assistente/internal/llm"
	"assistente/internal/mcp"
	"assistente/internal/messaging"
	"assistente/internal/toolinvocations"
	"assistente/internal/tools"
)

// AgenticResult captura o resultado de uma iteração do streaming LLM.
// Preenchido pelos callbacks OnDone/OnToolCalls/OnError do IterationHandler.
type AgenticResult struct {
	ReplayReasoningContent string `json:"-"`
	FullResponse           string
	Reasoning              string
	ToolCalls              []llm.ToolCall
	NativeMCPEvents        []llm.MCPToolEvent
	Usage                  llm.Usage
	Model                  string
	Error                  string
	IsDone                 bool
	Finish                 llm.FinishInfo

	// ReadInSegments diz que a resposta já foi lida em voz alta em blocos ao
	// longo do turno (AEP-0084 D13). A leitura final passa a ser só
	// RemainingSpeech: sem isso, quem ouve receberia o turno inteiro de novo no
	// fim, depois de já ter acompanhado cada bloco.
	ReadInSegments bool
	// RemainingSpeech é o trecho que ainda não foi lido. Vazio com
	// ReadInSegments significa que não sobrou nada para ler.
	RemainingSpeech string
}

// IterationHandler é implementado pelo agenticStreamHandler (package main) para cada iteração.
type IterationHandler interface {
	llm.StreamHandler
	Result() AgenticResult
	BindProjection(*chat.StreamProjection)
}

// ServiceConfig contém todas as dependências injetadas do AgentService.
type ServiceConfig struct {
	Projection       *chat.LiveProjection
	Turns            TurnStore
	Timeline         chat.TimelineSnapshotReader
	Emitter          events.Emitter
	MsgRepo          chat.MessageRepository
	ToolExecutor     *tools.Executor
	ToolInvocations  *toolinvocations.Service
	ResponseNotifier *messaging.ResponseNotifier
	GetTokenStats    func(string) (*chat.TokenStats, error)
	// TriggerSummarize dispara a verificação/sumarização da conversa. Recebe o
	// conversationID e o profileSlug DA CONVERSA (o mesmo resolvido no envio),
	// para que o resumo use o provider/modelo do perfil da conversa e não o do
	// perfil ativo global (Issue #203).
	TriggerSummarize func(context.Context, string, string, int)
	// OnSpeechRequest é chamado após chat:done e chat:segment_done para disparar TTS proativo.
	// Parâmetros: conversationID, messageID, role, text, origin, profileSlug, interrupt.
	OnSpeechRequest func(ctx context.Context, conversationID string, messageID string, role, text, origin, profileSlug string, interrupt bool)
	// RenameFromAgent aplica o título que um agente de código gerou para a
	// conversa (AEP-0084 D8). Recebe conversationID, a mensagem do turno e o
	// título; a regra de quando o nome novo pode valer é de quem implementa.
	// Nulo apenas ignora o título.
	RenameFromAgent func(ctx context.Context, conversationID, turnMessageID, title string) error
}

// Service encapsula a lógica do agentic loop sem dependências do Wails.
type Service struct {
	pendingTerminals sync.Map // pendingTurnKey -> executionId; apenas transações terminais que falharam
	turns            TurnStore
	projection       *chat.LiveProjection
	timeline         chat.TimelineSnapshotReader
	emitter          events.Emitter
	msgRepo          chat.MessageRepository
	toolExecutor     *tools.Executor
	toolInvocations  *toolinvocations.Service
	responseNotifier *messaging.ResponseNotifier
	getTokenStats    func(string) (*chat.TokenStats, error)
	triggerSummarize func(context.Context, string, string, int)
	onSpeechRequest  func(ctx context.Context, conversationID string, messageID string, role, text, origin, profileSlug string, interrupt bool)
	renameFromAgent  func(ctx context.Context, conversationID, turnMessageID, title string) error

	// Somente seams unitários internos podem habilitar execução sem ledger.
	// NewService nunca expõe esta opção ao runtime.
}

// StreamSimpleWithRecovery executa um streaming simples (sem tool calling) com auto-retry opcional.
// Em tentativas intermediárias, suprime o erro terminal para não finalizar o streaming no frontend.
// Se o contexto for cancelado, emite chat:done como evento terminal canônico.
func (s *Service) StreamSimpleWithRecovery(
	ctx context.Context,
	streamer llm.Streamer,
	messages []llm.Message,
	params llm.ChatParams,
	conversationID string,
	turnID string,
	profileSlug string,
	surfaceOrigin *ports.ChatSurfaceOrigin,
	streamingRecoveryEnabled bool,
	streamingRecoveryMaxAttempts int,
) {
	if streamer == nil {
		return
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if !s.startTurnStreaming(ctx, conversationID, turnID, surfaceOrigin) {
		return
	}
	maxAttempts := normalizeRecoveryMaxAttempts(streamingRecoveryMaxAttempts)
	attempts := 1
	if streamingRecoveryEnabled {
		attempts = maxAttempts
	}

	budget := llm.NewStreamAttemptBudget(attempts)
	params.StreamAttempts = budget
	for {
		if ctx.Err() != nil {
			s.emitSimpleContextDone(ctx, conversationID, turnID, "", surfaceOrigin)
			return
		}
		h, err := s.NewSimpleStreamHandler(ctx, conversationID, turnID, profileSlug, surfaceOrigin)
		if errors.Is(err, chat.ErrConversationGone) {
			return
		}
		if err != nil {
			logging.Errorf(ctx, "agent.service", "[Chat] falha ao criar/reusar placeholder assistant (conversa %s, turno %s): %v", conversationID, turnID, err)
			s.emitPlaceholderErrorDone(ctx, conversationID, turnID, surfaceOrigin)
			return
		}
		h.deferAgentTerminal = true
		messages = s.applyContinuationPrefill(ctx, messages, params, h.AssistantMessageID, h.SetInitialResponse)
		// Só a última tentativa deve finalizar o streaming com erro.
		h.SuppressTerminalError(budget.CanRetry())
		if err := s.streamWithTextRecovery(ctx, streamer, messages, params, h, nil); err != nil {
			s.emitFinalizationErrorDone(ctx, conversationID, turnID, h.AssistantMessageID, surfaceOrigin)
			return
		}
		h.closePendingAgentTools(h.pendingToolErrorKind())
		if err := h.flushAgentTools(); err != nil {
			h.MarkErrorNotRetryable()
			h.OnError("Falha ao preservar atividades do agente: " + err.Error())
		}
		if h.TerminalEmitted() {
			return
		}
		if h.finishNativePersistenceFailure("") {
			return
		}
		if ctx.Err() != nil {
			partialContent, partialReasoning := h.Finalize()
			if err := s.persistAssistantPartial(ctx, h.AssistantMessageID, partialContent, partialReasoning); err != nil {
				s.emitFinalizationErrorDone(ctx, conversationID, turnID, h.AssistantMessageID, surfaceOrigin)
				return
			}
			s.emitSimpleContextDone(ctx, conversationID, turnID, h.AssistantMessageID, surfaceOrigin)
			return
		}
		if h.LastError() == "" {
			return
		}
		// Erro que o provider marcou como não repetível encerra aqui: tentar de
		// novo mandaria ao agente de código um pedido que ele já aceitou, e o
		// trabalho dele é arquivo editado e comando rodado (AEP-0084 D4).
		if h.ErrorNotRetryable() {
			partialContent, partialReasoning := h.Finalize()
			if err := s.persistAssistantPartial(ctx, h.AssistantMessageID, partialContent, partialReasoning); err != nil {
				s.emitFinalizationErrorDone(ctx, conversationID, turnID, h.AssistantMessageID, surfaceOrigin)
				return
			}
			if err := s.persistErrorWhenEmpty(ctx, h.AssistantMessageID, h.LastError()); err != nil {
				s.emitFinalizationErrorDone(ctx, conversationID, turnID, h.AssistantMessageID, surfaceOrigin)
				return
			}
			h.emitAgentErrorDone()
			logging.Errorf(ctx, "agent.service", "[Chat] streaming interrompido sem repetição possível (conversa %s): %s", conversationID, h.LastError())
			return
		}
		if !budget.CanRetry() {
			partialContent, partialReasoning := h.Finalize()
			if err := s.persistAssistantPartial(ctx, h.AssistantMessageID, partialContent, partialReasoning); err != nil {
				s.emitFinalizationErrorDone(ctx, conversationID, turnID, h.AssistantMessageID, surfaceOrigin)
				return
			}
			if err := s.persistErrorWhenEmpty(ctx, h.AssistantMessageID, h.LastError()); err != nil {
				s.emitFinalizationErrorDone(ctx, conversationID, turnID, h.AssistantMessageID, surfaceOrigin)
				return
			}
			h.emitAgentErrorDone()
			return
		}
		logging.Errorf(ctx, "agent.service", "[Chat] streaming interrompido (conversa %s, tentativa %d/%d): %s", conversationID, budget.Current(), attempts, h.LastError())
		budget.Retry()
	}
}

// NewService cria um novo Service com as dependências injetadas.
func NewService(cfg ServiceConfig) *Service {
	if cfg.Timeline == nil {
		panic("agent service: timeline snapshot reader not configured")
	}
	if cfg.Turns == nil {
		panic("agent service: chat turn store not configured")
	}
	if cfg.ToolExecutor != nil && cfg.ToolInvocations == nil {
		panic("agent service: tool invocation ledger not configured")
	}
	projection := cfg.Projection
	if projection == nil {
		projection = chat.NewLiveProjection(cfg.Timeline)
	}
	return &Service{
		turns:            cfg.Turns,
		projection:       projection,
		timeline:         cfg.Timeline,
		emitter:          cfg.Emitter,
		msgRepo:          cfg.MsgRepo,
		toolExecutor:     cfg.ToolExecutor,
		toolInvocations:  cfg.ToolInvocations,
		responseNotifier: cfg.ResponseNotifier,
		getTokenStats:    cfg.GetTokenStats,
		triggerSummarize: cfg.TriggerSummarize,
		onSpeechRequest:  cfg.OnSpeechRequest,
		renameFromAgent:  cfg.RenameFromAgent,
	}
}

// RunAgenticLoop executa o loop de tool calling.
// Em cada iteração:
//  1. Chama o LLM com streaming (texto aparece em tempo real via newHandler)
//  2. Se finish_reason="stop" → salva resposta final, emite chat:done
//  3. Se finish_reason="tool_calls" → emite segment_done, executa tools, salva no banco, repete
func (s *Service) RunAgenticLoop(
	ctx context.Context, compaction *TurnCompaction,
	messages []llm.Message,
	params llm.ChatParams,
	conversationID string,
	turnID string,
	toolDefs []llm.ToolDefinition,
	streamer llm.Streamer,
	surfaceOrigin *ports.ChatSurfaceOrigin,
	newHandler func(conversationID string, iteration int) IterationHandler,
	resolveToolDefs func(active []llm.ToolDefinition, names []string) []llm.ToolDefinition,
	streamingRecoveryEnabled bool,
	streamingRecoveryMaxAttempts int,
) {
	if !s.startTurnStreaming(ctx, conversationID, turnID, surfaceOrigin) {
		return
	}
	if streamer == nil {
		errMsg := "Cliente LLM não disponível para o agentic loop. Verifique a configuração do provedor."
		logging.Errorf(ctx, "agent.service", "🔴 [AGENT] streamer nil na conversa %s", conversationID)
		event := ports.DoneEvent{
			ConversationID: conversationID,
			ItemID:         ports.ResponseItemID(turnID),
			TurnID:         turnID,
			SurfaceOrigin:  surfaceOrigin,
			Reason:         "error",
			ErrorMessage:   errMsg,
		}
		if s.persistTerminal(ctx, &event, database.TurnFailed, "internal_error") {
			s.emitter.Emit("chat:done", event)
		}
		return
	}

	assistantMessageID, err := s.EnsureTurnResponse(ctx, conversationID, turnID)
	if errors.Is(err, chat.ErrConversationGone) {
		return
	}
	if err != nil {
		logging.Errorf(ctx, "agent.service", "[Agent] falha ao criar/reusar placeholder assistant (conversa %s, turno %s): %v", conversationID, turnID, err)
		s.emitPlaceholderErrorDone(ctx, conversationID, turnID, surfaceOrigin)
		return
	}

	// Propaga contexto de invocação para as tools (AEP-0068).
	ctx = buildAgenticInvocationContext(ctx, params, conversationID, turnID)

	runner := &agenticLoopRunner{
		compaction:               compaction,
		svc:                      s,
		conversationID:           conversationID,
		turnID:                   turnID,
		assistantMessageID:       assistantMessageID,
		params:                   params,
		surfaceOrigin:            surfaceOrigin,
		newHandler:               newHandler,
		maxIterations:            resolveAgenticMaxIterations(params, s.toolExecutor),
		streamingRecoveryEnabled: streamingRecoveryEnabled,
		maxRecoveryAttempts:      normalizeRecoveryMaxAttempts(streamingRecoveryMaxAttempts),
		messages:                 messages,
		activeStreamer:           streamer,
		activeToolDefs:           toolDefs,
		activeResolve:            resolveToolDefs,
		toolsUsedSet:             map[string]struct{}{},
	}
	runner.run(ctx)
}

// LoopStats acumula estatísticas do agentic loop para inclusão no chat:done (AEP-0039 Fase 2).
type LoopStats struct {
	IterationCount int
	ToolCallCount  int
	ToolsUsed      map[string]struct{}
	LastUsage      llm.Usage
}

// SaveAndFinish salva a resposta final do assistente e emite os eventos de conclusão.
// A persistência da mensagem final é um gate: sem ela, o turno termina em erro
// recuperável e nenhum efeito de sucesso (notificação, TTS, resumo ou replay de
// tools) é disparado.
// loopStats é opcional — se nil, apenas os campos enriquecidos derivados das estatísticas do loop ficam vazios.
func (s *Service) SaveAndFinish(
	ctx context.Context,
	conversationID, turnID string,
	assistantMessageID string,
	result AgenticResult,
	profileSlug string,
	loopStats *LoopStats,
	surfaceOrigin *ports.ChatSurfaceOrigin,
) bool {
	var savedMsgID, interruption string
	if result.Finish.Reason == llm.FinishReasonMaxTokens {
		interruption = "output_limit"
	}
	// MCP nativo é evidência de uma ação já executada pelo provider. Ele deve
	// ser registrado antes da finalização da mensagem: uma falha posterior no
	// update do assistant não pode apagar o ledger e induzir um retry a repetir
	// uma ação real.
	if conversationID != "" && turnID != "" && len(result.NativeMCPEvents) > 0 {
		finalIteration := 0
		if loopStats != nil && loopStats.IterationCount > 0 {
			finalIteration = loopStats.IterationCount - 1
		}
		if err := s.persistNativeMCPCalls(ctx, conversationID, turnID, result.NativeMCPEvents, finalIteration); err != nil {
			s.finishToolPersistenceFailure(ctx, conversationID, turnID, assistantMessageID, result, surfaceOrigin)
			return false
		}
	}
	if conversationID != "" {

		opts := chat.MessageOptions{
			ConversationID:   conversationID,
			Role:             "assistant",
			Content:          result.FullResponse,
			Reasoning:        result.Reasoning,
			PromptTokens:     result.Usage.PromptTokens,
			CompletionTokens: result.Usage.CompletionTokens,
			TotalTokens:      result.Usage.TotalTokens,
			CacheReadTokens:  result.Usage.CacheReadTokens,
			CacheWriteTokens: result.Usage.CacheWriteTokens,
			CacheMissTokens:  result.Usage.CacheMissTokens,
			Model:            result.Model,
		}
		if turnID != "" {
			opts.TurnID = &turnID
		}

		var err error
		savedMsgID = assistantMessageID
		state, reason := database.TurnCompleted, "completed"
		if interruption != "" {
			state, reason = database.TurnInterrupted, interruption
		}
		err = s.finishTurn(ctx, conversationID, turnID, state, reason, assistantMessageID, &opts)
		if errors.Is(err, database.ErrChatTurnStale) {
			return false
		}
		if errors.Is(err, chat.ErrConversationGone) {
			return false
		}
		if err != nil {
			logging.Errorf(ctx, "agent.service", "[Agent] erro ao salvar resposta final: %v", err)
			partialErr := s.persistAssistantPartial(ctx, assistantMessageID, result.FullResponse, result.Reasoning)
			if partialErr == nil && (errors.Is(err, context.Canceled) || errors.Is(ctx.Err(), context.Canceled)) {
				s.emitFinalizationCancelledDone(ctx, conversationID, turnID, assistantMessageID, surfaceOrigin)
				return true
			}
			s.emitFinalizationErrorDone(ctx, conversationID, turnID, assistantMessageID, surfaceOrigin)
			return true
		}
	}
	if savedMsgID == "" {
		savedMsgID = assistantMessageID
	}

	hadTools := false
	if loopStats != nil {
		hadTools = loopStats.ToolCallCount > 0 || len(result.NativeMCPEvents) > 0
	}
	responseBytes := result.Finish.ResponseBytes
	if responseBytes == 0 && result.FullResponse != "" {
		responseBytes = len(result.FullResponse)
	}
	doneEvent := ports.DoneEvent{
		ConversationID:       conversationID,
		ItemID:               ports.ResponseItemID(turnID),
		TurnID:               turnID,
		AssistantMessageID:   savedMsgID,
		HadToolCalls:         hadTools,
		Reason:               "completed",
		FinishReason:         string(result.Finish.Reason),
		RawReason:            result.Finish.RawReason,
		Provider:             result.Finish.Provider,
		Model:                result.Model,
		EffectiveOutputLimit: result.Finish.OutputLimit,
		ResponseBytes:        &responseBytes,
		SurfaceOrigin:        surfaceOrigin,
	}
	if doneEvent.Model == "" {
		doneEvent.Model = result.Finish.Model
	}
	if result.Usage.OutputTokensReported {
		outputTokens := result.Usage.CompletionTokens
		doneEvent.OutputTokens = &outputTokens
	}
	if result.Usage.ReasoningTokensReported {
		reasoningTokens := result.Usage.ReasoningTokens
		doneEvent.ReasoningTokens = &reasoningTokens
	}
	if interruption != "" {
		doneEvent.Reason = interruption
		logging.Infof(ctx, "agent.service",
			"provider informou limite de geração (finish_reason=%s, raw_reason=%q, provider=%q, model=%q, output_limit=%d, output_tokens=%v, reasoning_tokens=%v, response_bytes=%d)",
			doneEvent.FinishReason, doneEvent.RawReason, doneEvent.Provider, doneEvent.Model,
			doneEvent.EffectiveOutputLimit, optionalTokenCount(doneEvent.OutputTokens),
			optionalTokenCount(doneEvent.ReasoningTokens), optionalTokenCount(doneEvent.ResponseBytes))
	}
	if loopStats != nil {
		doneEvent.IterationCount = loopStats.IterationCount
		doneEvent.ToolCallCount = loopStats.ToolCallCount
		if len(loopStats.ToolsUsed) > 0 {
			list := make([]string, 0, len(loopStats.ToolsUsed))
			for name := range loopStats.ToolsUsed {
				list = append(list, name)
			}
			sort.Strings(list)
			doneEvent.ToolsUsed = list
		}
		if loopStats.LastUsage.PromptTokens > 0 {
			doneEvent.PromptTokens = loopStats.LastUsage.PromptTokens
		}
		if loopStats.LastUsage.CompletionTokens > 0 {
			doneEvent.CompletionTokens = loopStats.LastUsage.CompletionTokens
		}
		doneEvent.CacheReadTokens = loopStats.LastUsage.CacheReadTokens
		doneEvent.CacheWriteTokens = loopStats.LastUsage.CacheWriteTokens
		doneEvent.CacheMissTokens = loopStats.LastUsage.CacheMissTokens
	}
	if doneEvent.PromptTokens == 0 && result.Usage.PromptTokens > 0 {
		doneEvent.PromptTokens = result.Usage.PromptTokens
	}
	if doneEvent.CompletionTokens == 0 && result.Usage.CompletionTokens > 0 {
		doneEvent.CompletionTokens = result.Usage.CompletionTokens
	}
	if doneEvent.CacheReadTokens == 0 {
		doneEvent.CacheReadTokens = result.Usage.CacheReadTokens
	}
	if doneEvent.CacheWriteTokens == 0 {
		doneEvent.CacheWriteTokens = result.Usage.CacheWriteTokens
	}
	if doneEvent.CacheMissTokens == 0 {
		doneEvent.CacheMissTokens = result.Usage.CacheMissTokens
	}
	func() {
		// O commit já decidiu o resultado. Efeitos externos não podem impedir
		// seu terminal nem convertê-lo em falha durante a recuperação de panic.
		defer func() { s.emitter.Emit("chat:done", doneEvent) }()
		if patch, err := s.buildTurnPatch(ctx, conversationID, turnID); err == nil {
			doneEvent.TurnPatch = patch
		}
		if s.responseNotifier != nil {
			s.responseNotifier.NotifySavedContext(ctx, conversationID, result.FullResponse, savedMsgID, interruption)
		}

		s.emitter.Emit("chat:stream", events.StreamEvent{
			MessageID:      savedMsgID,
			Done:           true,
			ConversationId: conversationID,
			ItemID:         ports.ResponseItemID(turnID),
			TurnID:         turnID,
			SurfaceOrigin:  surfaceOrigin,
		})

		// TTS proativo: dispara ANTES de chat:done pois chat:done causa cleanup dos listeners no frontend
		speech := result.FullResponse
		if result.ReadInSegments {
			speech = result.RemainingSpeech
		}
		if s.onSpeechRequest != nil && strings.TrimSpace(speech) != "" {
			s.onSpeechRequest(ctx, conversationID, savedMsgID, "assistant", speech, "assistant_message", profileSlug, true)
		}

	}()

	if s.triggerSummarize != nil {
		go func() {
			defer s.recoverFromPanic(conversationID, "triggerSummarize")
			// O resumo é trabalho posterior à persistência, não parte do turno
			// cujo contexto será encerrado assim que o worker retornar.
			s.triggerSummarize(context.WithoutCancel(ctx), conversationID, profileSlug, result.Finish.OutputLimit)
		}()
	}

	s.emitTokenStats(conversationID)
	return true
}

func (s *Service) emitFinalizationCancelledDone(ctx context.Context, conversationID, turnID, assistantMessageID string, surfaceOrigin *ports.ChatSurfaceOrigin) {
	if s == nil || s.emitter == nil {
		return
	}
	patch, _ := s.buildTurnPatch(ctx, conversationID, turnID)
	event := ports.DoneEvent{
		TurnPatch:          patch,
		ConversationID:     conversationID,
		ItemID:             ports.ResponseItemID(turnID),
		TurnID:             turnID,
		AssistantMessageID: assistantMessageID,
		Reason:             "cancelled",
		SurfaceOrigin:      surfaceOrigin,
	}
	if s.persistTerminal(ctx, &event, database.TurnInterrupted, "cancelled") {
		s.emitter.Emit("chat:done", event)
	}
}

func (s *Service) emitFinalizationErrorDone(ctx context.Context, conversationID, turnID, assistantMessageID string, surfaceOrigin *ports.ChatSurfaceOrigin) {
	if s == nil || s.emitter == nil {
		return
	}
	// A failed write leaves the database snapshot older than the streamed text.
	// Do not replace that text with a stale terminal patch.
	event := ports.DoneEvent{
		ConversationID:     conversationID,
		ItemID:             ports.ResponseItemID(turnID),
		TurnID:             turnID,
		AssistantMessageID: assistantMessageID,
		Reason:             "error",
		ErrorMessage:       ports.ChatErrorPersistence,
		SurfaceOrigin:      surfaceOrigin,
	}
	if s.persistTerminal(ctx, &event, database.TurnFailed, "persistence_error") {
		s.emitter.Emit("chat:done", event)
	}
}

func optionalTokenCount(value *int) any {
	if value == nil {
		return "unavailable"
	}
	return *value
}

func (s *Service) buildTurnPatch(ctx context.Context, conversationID, turnID string) (*ports.TurnPatchEvent, error) {
	if s == nil || s.msgRepo == nil || strings.TrimSpace(conversationID) == "" || strings.TrimSpace(turnID) == "" {
		return nil, nil
	}
	if ctx == nil {
		ctx = context.Background()
	}
	patchCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
	defer cancel()

	recovery, err := s.ReadTurnRecovery(patchCtx, conversationID, turnID)
	if err != nil {
		return nil, err
	}
	if !recovery.CanUsePersistedPatch(executionID(ctx)) {
		return nil, chat.ErrProjectionRecoveryRequired
	}
	return recovery.Persisted.Response.TerminalPatch(), nil
}

// emitTokenStats queries token usage for a conversation and emits chat:token_stats
// plus a chat:context_warning if the context window is near or at capacity.
func (s *Service) emitTokenStats(conversationID string) {
	if conversationID == "" || s.getTokenStats == nil {
		return
	}
	stats, err := s.getTokenStats(conversationID)
	if err != nil || stats == nil || stats.ContextLimit == 0 {
		return
	}
	s.emitter.Emit("chat:token_stats", ports.TokenStatsEvent{
		ConversationID:      conversationID,
		TotalTokens:         stats.TotalTokens,
		ContextTokens:       stats.ContextTokens,
		ContextLimit:        stats.ContextLimit,
		ContextUsage:        stats.ContextUsage,
		IsNearLimit:         stats.IsNearLimit,
		IsCritical:          stats.IsCritical,
		PromptTokens:        stats.PromptTokens,
		CompletionTokens:    stats.CompletionTokens,
		CacheReadTokens:     stats.CacheReadTokens,
		CacheWriteTokens:    stats.CacheWriteTokens,
		CacheMissTokens:     stats.CacheMissTokens,
		CacheHitRate:        stats.CacheHitRate,
		CacheTokensReported: stats.CacheTokensReported,
		PromptCacheEnabled:  stats.PromptCacheEnabled,
		MessageCount:        stats.MessageCount,
		ModelCallCount:      stats.ModelCallCount,
	})
	if stats.IsCritical {
		logging.Warnf(context.Background(), "agent.service", "[Context] conversa %s em CRÍTICO: %0.1f%% (%d/%d tokens)",
			conversationID, stats.ContextUsage, stats.ContextTokens, stats.ContextLimit)
		s.emitter.Emit("chat:context_warning", ports.ContextWarningEvent{
			ConversationID: conversationID,
			Level:          "critical",
			Message: fmt.Sprintf("Atenção: Contexto em %0.1f%% (%d/%d tokens). Considere limpar a conversa ou resumir o histórico.",
				stats.ContextUsage, stats.ContextTokens, stats.ContextLimit),
			Percentage:    stats.ContextUsage,
			ContextTokens: stats.ContextTokens,
			ContextLimit:  stats.ContextLimit,
		})
	} else if stats.IsNearLimit {
		logging.Warnf(context.Background(), "agent.service", "[Context] conversa %s próxima do limite: %0.1f%% (%d/%d tokens)",
			conversationID, stats.ContextUsage, stats.ContextTokens, stats.ContextLimit)
		s.emitter.Emit("chat:context_warning", ports.ContextWarningEvent{
			ConversationID: conversationID,
			Level:          "warning",
			Message: fmt.Sprintf("Contexto em %0.1f%% (%d/%d tokens). Considere limpar a conversa em breve.",
				stats.ContextUsage, stats.ContextTokens, stats.ContextLimit),
			Percentage:    stats.ContextUsage,
			ContextTokens: stats.ContextTokens,
			ContextLimit:  stats.ContextLimit,
		})
	}
}

func (s *Service) emitToolStarts(conversationID string, turnID string, assistantMessageID string, calls []tools.ToolCall, surfaceOrigin *ports.ChatSurfaceOrigin) {
	for _, call := range calls {
		origin, serverLabel, name := s.toolPresentation(call.Function.Name)
		EmitToolStart(s.emitter, ports.ToolStartEvent{
			ConversationID:     conversationID,
			TurnID:             turnID,
			AssistantMessageID: assistantMessageID,
			Name:               name,
			CallID:             call.ID,
			Args:               call.Function.Arguments,
			Origin:             origin,
			ServerLabel:        serverLabel,
			SurfaceOrigin:      surfaceOrigin,
		})
	}
}

func (s *Service) toolPresentation(name string) (origin, server, logicalName string) {
	if s.toolExecutor != nil {
		if tool, ok := s.toolExecutor.Registry().Get(name); ok {
			if identity, ok := tools.MCPIdentityOf(tool); ok {
				return toolPresentation(name, &identity)
			}
		}
	}
	return toolPresentation(name, nil)
}

func toolPresentation(name string, identity *tools.MCPToolIdentity) (origin, server, logicalName string) {
	if identity != nil {
		return OriginMCPBridge, identity.ServerSlug, identity.ToolName
	}
	return OriginBuiltin, "", name
}

// persistNativeMCPCalls registra MCP nativo exclusivamente em tool_invocations.
// Nenhum marcador assistant vazio ou fallback role=tool é persistido.
func (s *Service) persistNativeMCPCalls(ctx context.Context, conversationID, turnID string, mcpEvents []llm.MCPToolEvent, iteration int) error {
	if len(mcpEvents) == 0 {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
	defer cancel()
	// Defesa (repo-driven): se o turno foi deletado enquanto o provider streamava,
	// não registrar tool_invocations para evitar registros órfãos.
	if s.msgRepo != nil {
		if turnMsg, err := s.msgRepo.GetMessage(ctx, turnID); err != nil {
			logging.Infof(ctx, "agent.service", "[MCP Native] turn message %s não existe mais; ignorando persistência de MCP events: %v", turnID, err)
			return err
		} else {
			turnConv := strings.TrimSpace(turnMsg.ConversationID)
			conv := strings.TrimSpace(conversationID)
			if turnConv != "" && conv != "" && turnConv != conv {
				logging.Infof(ctx, "agent.service", "[MCP Native] turn message %s pertence a outra conversa (%s); ignorando persistência de MCP events", turnID, turnMsg.ConversationID)
				return database.ErrChatTurnInvalid
			}
		}
	}

	argsByID := map[string]string{}
	for _, ev := range mcpEvents {
		if strings.TrimSpace(ev.ID) == "" {
			continue
		}
		if strings.TrimSpace(ev.Arguments) == "" {
			continue
		}
		if _, ok := argsByID[ev.ID]; ok {
			continue
		}
		argsByID[ev.ID] = ev.Arguments
	}

	// A partir da fase 3 da AEP-0104, não existe cópia role=tool. MCP nativo já
	// foi executado pelo provider, então uma falha de auditoria é terminal para
	// a persistência técnica e nunca cria uma fonte alternativa em mensagens.
	persistable := s.toolInvocations != nil && s.toolInvocations.CanPersist()
	if !persistable {
		logging.Errorf(ctx, "agent.service", "[MCP Native] ledger indisponível; resultados técnicos não serão copiados para chat_messages")
		return errors.New("native tool invocation ledger unavailable")
	}

	var recordError error
	slugCache := map[string]string{}
	for _, ev := range mcpEvents {
		if !ev.IsCompleted || strings.TrimSpace(ev.ID) == "" {
			continue
		}
		label := strings.TrimSpace(ev.ServerLabel)
		slug := strings.TrimSpace(slugCache[label])
		if slug == "" {
			if resolved, ok := resolveMCPServerSlug(ctx, label); ok {
				slug = resolved
			} else {
				slug = archivalMCPServerSlug(label)
			}
			slugCache[label] = slug
		}
		fullName := mcp.BuildToolName(slug, ev.Name)
		args := ev.Arguments
		if strings.TrimSpace(args) == "" {
			args = argsByID[ev.ID]
		}
		result := tools.ToolResult{Content: ev.Output}
		errKind := tools.ErrorKindNone
		errMsg := ""
		if ev.Error != "" {
			result.IsError = true
			errKind = tools.ErrorKindUnknown
			errMsg = ev.Error
		}
		_, recErr := s.toolInvocations.Record(ctx, toolinvocations.RecordRequest{
			MCPIdentity: tools.MCPToolIdentity{ServerSlug: slug, ToolName: ev.Name},
			Call: tools.ToolCall{
				ID:   ev.ID,
				Type: "function",
				Function: tools.FunctionCall{
					Name:      fullName,
					Arguments: args,
				},
			},
			Origin: toolinvocations.Origin{ChatExecutionID: executionIDRef(ctx),
				Type:           toolinvocations.OriginChat,
				ID:             turnID,
				ConversationID: conversationID,
				TurnID:         turnID,
			},
			DryRun:       false,
			Iteration:    iteration,
			Result:       result,
			ErrorKind:    errKind,
			ErrorMessage: errMsg,
			Retryable:    false,
			DurationMs:   0,
		})
		if recErr != nil {
			logging.Errorf(ctx, "agent.service", "[MCP Native] falha ao registrar tool invocation sem fallback em mensagens (id=%s): %v", ev.ID, recErr)
			recordError = errors.Join(recordError, recErr)
		}
	}
	return recordError
}

func archivalMCPServerSlug(serverLabel string) string {
	sum := sha256.Sum256([]byte(strings.TrimSpace(serverLabel)))
	return "archival-" + hex.EncodeToString(sum[:6])
}

func resolveMCPServerSlug(ctx context.Context, serverLabel string) (string, bool) {
	userID, err := database.RequireUserID(ctx)
	if err != nil {
		return "", false
	}
	label := strings.TrimSpace(serverLabel)
	if label == "" {
		return "", false
	}
	normalized := strings.ToLower(label)
	var server database.MCPServer

	// Caminho rápido: slug é único e indexado.
	err = database.DB().WithContext(ctx).
		Where("user_id = ? AND slug = ?", userID, normalized).
		First(&server).Error
	if err == nil {
		return server.Slug, true
	}

	// Segundo caminho: match exato por name, mas com desambiguação (name não é único).
	var servers []database.MCPServer
	err = database.DB().WithContext(ctx).
		Where("user_id = ? AND name = ?", userID, label).
		Limit(2).
		Find(&servers).Error
	if err == nil {
		if len(servers) == 1 {
			return servers[0].Slug, true
		}
		if len(servers) > 1 {
			logging.Infof(ctx, "agent.service", "[MCP Native] server label %q é ambíguo (name duplicado); não persistindo por slug", serverLabel)
			return "", false
		}
	}

	// Terceiro caminho: busca case-insensitive por name, também exige unicidade.
	servers = nil
	err = database.DB().WithContext(ctx).
		Where("user_id = ? AND LOWER(name) = ?", userID, normalized).
		Limit(2).
		Find(&servers).Error
	if err != nil {
		return "", false
	}
	if len(servers) == 1 {
		return servers[0].Slug, true
	}
	if len(servers) > 1 {
		logging.Errorf(ctx, "agent.service", "[MCP Native] server label %q é ambíguo (LOWER(name) duplicado); não persistindo por slug", serverLabel)
		return "", false
	}
	return "", false
}

// recoverFromPanic captura panic e delega o tratamento para events.HandlePanic.
// recover() deve ser chamado diretamente no corpo da função adiada — não pode ser delegado.
func (s *Service) recoverFromPanic(conversationID string, source string) {
	r := recover()
	events.HandlePanic(s.emitter, conversationID, source, r)
}

func (s *Service) HandleRecoveredPanic(
	ctx context.Context,
	conversationID string,
	turnID string,
	source string,
	r any,
	surfaceOrigin *ports.ChatSurfaceOrigin,
) {
	if r == nil {
		return
	}
	logging.Errorf(ctx, "agent.service", "🔴 [PANIC RECOVERED] %s (conversa %s): %v", source, conversationID, r)

	assistantMessageID := ""
	if s.msgRepo != nil && turnID != "" {
		if ctx == nil {
			ctx = context.Background()
		}
		msgID, err := s.EnsureTurnResponse(context.WithoutCancel(ctx), conversationID, turnID)
		if errors.Is(err, chat.ErrConversationGone) {
			return
		}
		if err != nil {
			logging.Errorf(ctx, "agent.service", "[Agent] falha ao criar/reusar placeholder assistant após panic (conversa %s, turno %s): %v", conversationID, turnID, err)
		} else {
			assistantMessageID = msgID
		}
	}

	if s.emitter != nil {
		event := ports.DoneEvent{
			ConversationID:     conversationID,
			ItemID:             ports.ResponseItemID(turnID),
			TurnID:             turnID,
			AssistantMessageID: assistantMessageID,
			SurfaceOrigin:      surfaceOrigin,
			Reason:             "error",
			ErrorMessage:       ports.ChatErrorInternal,
		}
		if s.persistTerminal(ctx, &event, database.TurnFailed, "internal_error") {
			s.emitter.Emit("chat:done", event)
		}
	}
}

func convertToolCalls(llmCalls []llm.ToolCall) []tools.ToolCall {
	result := make([]tools.ToolCall, len(llmCalls))
	for i, c := range llmCalls {
		result[i] = tools.ToolCall{
			ID:   c.ID,
			Type: c.Type,
			Function: tools.FunctionCall{
				Name:      c.Function.Name,
				Arguments: c.Function.Arguments,
			},
		}
	}
	return result
}

func selectedToolsFromCatalog(results []tools.ToolExecutionResult) []string {
	var selected []string
	seen := map[string]struct{}{}
	for _, result := range results {
		if result.ToolName != tools.ToolCatalogName || result.Result.IsError {
			continue
		}
		var payload struct {
			LoadedTools []string `json:"loaded_tools"`
		}
		if err := json.Unmarshal([]byte(result.Result.Content), &payload); err != nil {
			logging.Infof(context.Background(), "agent.service", "[Agent] resposta inválida de %s: %v", tools.ToolCatalogName, err)
			continue
		}
		for _, name := range payload.LoadedTools {
			name = strings.TrimSpace(name)
			if name == "" || name == tools.ToolCatalogName {
				continue
			}
			if _, ok := seen[name]; ok {
				continue
			}
			seen[name] = struct{}{}
			selected = append(selected, name)
		}
	}
	return selected
}

func unloadedToolsFromCatalog(results []tools.ToolExecutionResult) []string {
	var unloaded []string
	seen := map[string]struct{}{}
	for _, result := range results {
		if result.ToolName != tools.ToolCatalogName || result.Result.IsError {
			continue
		}
		var payload struct {
			UnloadedTools []string `json:"unloaded_tools"`
		}
		if err := json.Unmarshal([]byte(result.Result.Content), &payload); err != nil {
			logging.Infof(context.Background(), "agent.service", "[Agent] resposta inválida de %s: %v", tools.ToolCatalogName, err)
			continue
		}
		for _, name := range payload.UnloadedTools {
			name = strings.TrimSpace(name)
			if name == "" || name == tools.ToolCatalogName {
				continue
			}
			if _, ok := seen[name]; ok {
				continue
			}
			seen[name] = struct{}{}
			unloaded = append(unloaded, name)
		}
	}
	return unloaded
}

func removeToolDefs(existing []llm.ToolDefinition, names []string) []llm.ToolDefinition {
	if len(existing) == 0 || len(names) == 0 {
		return existing
	}
	remove := make(map[string]struct{}, len(names))
	for _, name := range names {
		name = strings.TrimSpace(name)
		if name != "" && name != tools.ToolCatalogName {
			remove[name] = struct{}{}
		}
	}
	if len(remove) == 0 {
		return existing
	}
	filtered := existing[:0]
	for _, def := range existing {
		if _, ok := remove[def.Function.Name]; ok {
			continue
		}
		filtered = append(filtered, def)
	}
	return filtered
}

func appendUniqueToolDefs(existing []llm.ToolDefinition, additions ...llm.ToolDefinition) []llm.ToolDefinition {
	if len(additions) == 0 {
		return existing
	}
	seen := make(map[string]struct{}, len(existing)+len(additions))
	for _, def := range existing {
		seen[def.Function.Name] = struct{}{}
	}
	for _, def := range additions {
		if def.Function.Name == "" {
			continue
		}
		if _, ok := seen[def.Function.Name]; ok {
			continue
		}
		existing = append(existing, def)
		seen[def.Function.Name] = struct{}{}
	}
	return existing
}

func expandToolDefsFromCatalogResults(
	existing []llm.ToolDefinition,
	results []tools.ToolExecutionResult,
	resolveToolDefs func(active []llm.ToolDefinition, names []string) []llm.ToolDefinition,
) []llm.ToolDefinition {
	existing = removeToolDefs(existing, unloadedToolsFromCatalog(results))
	if resolveToolDefs == nil {
		return existing
	}
	// resolveToolDefs orça o conjunto ACUMULADO (ativas + novas) via ToolPlanner e
	// já devolve o resultado final do turno — sem novo append/dedup aqui.
	return resolveToolDefs(existing, selectedToolsFromCatalog(results))
}

func applyLoadedSkillExecutionContext(ctx context.Context, results []tools.ToolExecutionResult, emitter events.Emitter, conversationID, turnID string, surfaceOrigin *ports.ChatSurfaceOrigin) context.Context {
	for _, result := range results {
		if result.ToolName != tools.LoadSkillName || result.Result.IsError || result.Result.Metadata == nil {
			continue
		}
		emitLoadedSkillEvent(emitter, result.Result.Metadata, conversationID, turnID, surfaceOrigin)
		read := metadataStringSlice(result.Result.Metadata, "filesystem_read")
		write := metadataStringSlice(result.Result.Metadata, "filesystem_write")
		deny := metadataStringSlice(result.Result.Metadata, "filesystem_deny")
		allowedTools := metadataStringSlice(result.Result.Metadata, "tools_allowed")
		deniedTools := metadataStringSlice(result.Result.Metadata, "tools_denied")
		allowedBash := metadataStringSlice(result.Result.Metadata, "bash_commands_allowed")
		deniedBash := metadataStringSlice(result.Result.Metadata, "bash_commands_denied")
		networkAllowed := metadataStringSlice(result.Result.Metadata, "network_allowed_hosts")
		networkDenied := metadataStringSlice(result.Result.Metadata, "network_denied_hosts")
		ec, _ := tools.GetExecutionContext(ctx)
		if len(read) > 0 || len(write) > 0 || len(deny) > 0 {
			ec.Filesystem = mergeFilesystemScope(ec.Filesystem, &tools.FilesystemScope{
				Read:  read,
				Write: write,
				Deny:  deny,
			})
		}
		ec.AllowedTools = appendUniqueStrings(ec.AllowedTools, allowedTools...)
		ec.DeniedTools = appendUniqueStrings(ec.DeniedTools, deniedTools...)
		ec.AllowedBash = appendUniqueStrings(ec.AllowedBash, allowedBash...)
		ec.DeniedBash = appendUniqueStrings(ec.DeniedBash, deniedBash...)
		ec.NetworkAllowedHost = appendUniqueStrings(ec.NetworkAllowedHost, networkAllowed...)
		ec.NetworkDeniedHost = appendUniqueStrings(ec.NetworkDeniedHost, networkDenied...)
		if ec.InvokedSkillSlug == "" {
			if slug, _ := result.Result.Metadata["skill_slug"].(string); strings.TrimSpace(slug) != "" {
				ec.InvokedSkillSlug = strings.TrimSpace(slug)
			}
		}
		ctx = tools.WithExecutionContext(ctx, ec)
	}
	return ctx
}

func emitLoadedSkillEvent(emitter events.Emitter, metadata map[string]any, conversationID, turnID string, surfaceOrigin *ports.ChatSurfaceOrigin) {
	if emitter == nil {
		return
	}
	slug, _ := metadata["skill_slug"].(string)
	name, _ := metadata["skill_name"].(string)
	slug = strings.TrimSpace(slug)
	name = strings.TrimSpace(name)
	if slug == "" {
		return
	}
	emitter.Emit("chat:skill_loaded", ports.SkillLoadedEvent{
		ConversationID: conversationID,
		TurnID:         turnID,
		Slug:           slug,
		DisplayName:    name,
		Mode:           "on_demand",
		SurfaceOrigin:  surfaceOrigin,
	})
}

func mergeFilesystemScope(existing, next *tools.FilesystemScope) *tools.FilesystemScope {
	if existing == nil {
		return &tools.FilesystemScope{
			Read:  append([]string{}, next.Read...),
			Write: append([]string{}, next.Write...),
			Deny:  append([]string{}, next.Deny...),
		}
	}
	return &tools.FilesystemScope{
		Read:  appendUniqueStrings(existing.Read, next.Read...),
		Write: appendUniqueStrings(existing.Write, next.Write...),
		Deny:  appendUniqueStrings(existing.Deny, next.Deny...),
	}
}

func metadataStringSlice(metadata map[string]any, key string) []string {
	raw, ok := metadata[key]
	if !ok || raw == nil {
		return nil
	}
	switch value := raw.(type) {
	case []string:
		return append([]string{}, value...)
	case []any:
		out := make([]string, 0, len(value))
		for _, item := range value {
			if s, ok := item.(string); ok && strings.TrimSpace(s) != "" {
				out = append(out, strings.TrimSpace(s))
			}
		}
		return out
	default:
		return nil
	}
}

func appendUniqueStrings(existing []string, additions ...string) []string {
	out := append([]string{}, existing...)
	seen := make(map[string]struct{}, len(out)+len(additions))
	for _, item := range out {
		seen[item] = struct{}{}
	}
	for _, item := range additions {
		item = strings.TrimSpace(item)
		if item == "" {
			continue
		}
		if _, ok := seen[item]; ok {
			continue
		}
		out = append(out, item)
		seen[item] = struct{}{}
	}
	return out
}

type toolExecutionBatch struct {
	Executions        []tools.ToolExecutionResult
	PersistedByCallID map[string]bool
	Context           context.Context
}

func (batch toolExecutionBatch) persistenceFailed() bool {
	for _, execution := range batch.Executions {
		if !batch.PersistedByCallID[execution.CallID] {
			return true
		}
	}
	return false
}

func (s *Service) finishToolPersistenceFailure(ctx context.Context, conversationID, turnID, assistantMessageID string, result AgenticResult, origin *ports.ChatSurfaceOrigin) {
	if err := s.persistAssistantPartial(ctx, assistantMessageID, result.FullResponse, result.Reasoning); err != nil {
		logging.Errorf(ctx, "agent.service", "falha ao preservar parcial após erro de persistência da ferramenta: %v", err)
	}
	s.emitFinalizationErrorDone(ctx, conversationID, turnID, assistantMessageID, origin)
}

func (s *Service) executeToolCallsWithRuntimeControls(ctx context.Context, calls []tools.ToolCall, origin toolinvocations.Origin, conversationID, turnID, assistantMessageID string, iteration int, surfaceOrigin *ports.ChatSurfaceOrigin) toolExecutionBatch {
	// Runtime control tools can change the execution context for the rest of the
	// batch. Run load_skill first even when the model emitted it after regular
	// tools, then place results back in the original order for persistence/history.
	loadSkillCalls := make([]tools.ToolCall, 0)
	loadSkillIndexes := make([]int, 0)
	regularCalls := make([]tools.ToolCall, 0, len(calls))
	regularIndexes := make([]int, 0, len(calls))
	for i, call := range calls {
		if call.Function.Name == tools.LoadSkillName {
			loadSkillCalls = append(loadSkillCalls, call)
			loadSkillIndexes = append(loadSkillIndexes, i)
			continue
		}
		regularCalls = append(regularCalls, call)
		regularIndexes = append(regularIndexes, i)
	}
	if len(loadSkillCalls) == 0 {
		s.emitToolStarts(conversationID, turnID, assistantMessageID, calls, surfaceOrigin)
		batch := s.executeToolCalls(ctx, calls, origin, iteration)
		batch.Context = ctx
		return batch
	}

	executions := make([]tools.ToolExecutionResult, len(calls))
	persisted := make(map[string]bool, len(calls))
	s.emitToolStarts(conversationID, turnID, assistantMessageID, loadSkillCalls, surfaceOrigin)
	loadBatch := s.executeToolCalls(ctx, loadSkillCalls, origin, iteration)
	if loadBatch.persistenceFailed() {
		return loadBatch
	}
	for i, result := range loadBatch.Executions {
		executions[loadSkillIndexes[i]] = result
		persisted[result.CallID] = loadBatch.PersistedByCallID[result.CallID]
	}
	ctx = applyLoadedSkillExecutionContext(ctx, loadBatch.Executions, s.emitter, conversationID, turnID, surfaceOrigin)

	if len(regularCalls) > 0 {
		s.emitToolStarts(conversationID, turnID, assistantMessageID, regularCalls, surfaceOrigin)
		regularBatch := s.executeToolCalls(ctx, regularCalls, origin, iteration)
		for i, result := range regularBatch.Executions {
			executions[regularIndexes[i]] = result
			persisted[result.CallID] = regularBatch.PersistedByCallID[result.CallID]
		}
	}
	return toolExecutionBatch{Executions: executions, PersistedByCallID: persisted, Context: ctx}
}

func (s *Service) executeToolCalls(ctx context.Context, calls []tools.ToolCall, origin toolinvocations.Origin, iteration int) toolExecutionBatch {
	if s.toolInvocations == nil {
		execs := make([]tools.ToolExecutionResult, len(calls))
		persisted := make(map[string]bool, len(execs))
		for index, call := range calls {
			execs[index] = tools.ToolExecutionResult{
				CallID:   call.ID,
				ToolName: call.Function.Name,
				Result: tools.ToolResult{
					Content: "tool invocation ledger is not configured",
					IsError: true,
				},
				ErrorKind: tools.ErrorKindUnknown,
				ErrorCode: "invocation_ledger_unavailable",
			}
			persisted[call.ID] = false
		}
		return toolExecutionBatch{Executions: execs, PersistedByCallID: persisted, Context: ctx}
	}
	results := s.toolInvocations.ExecuteAll(ctx, calls, origin, iteration)
	out := make([]tools.ToolExecutionResult, len(results))
	persisted := make(map[string]bool, len(results))
	for i, result := range results {
		out[i] = result.Execution
		persisted[result.Execution.CallID] = result.Persisted
	}
	return toolExecutionBatch{Executions: out, PersistedByCallID: persisted, Context: ctx}
}

func (s *Service) executeToolCall(ctx context.Context, call tools.ToolCall, origin toolinvocations.Origin, iteration int) (tools.ToolExecutionResult, bool) {
	if s.toolInvocations == nil {
		return tools.ToolExecutionResult{
			CallID:   call.ID,
			ToolName: call.Function.Name,
			Result: tools.ToolResult{
				Content: "tool invocation ledger is not configured",
				IsError: true,
			},
			ErrorKind: tools.ErrorKindUnknown,
			ErrorCode: "invocation_ledger_unavailable",
		}, false
	}
	res := s.toolInvocations.Execute(ctx, toolinvocations.ExecuteRequest{Call: call, Origin: origin, Iteration: iteration})
	return res.Execution, res.Persisted
}

func (s *Service) tagChatToolInvocationsWithAssistantMessage(ctx context.Context, conversationID, turnID string, execResults []tools.ToolExecutionResult, assistantMessageID string) {
	if err := s.projection.ApplyStorageMutation(ctx, conversationID, []string{"turn:" + turnID}, func() ([]string, error) {
		s.persistToolPresentationLinks(ctx, turnID, execResults, assistantMessageID)
		return nil, nil
	}); err != nil {
		logging.Warnf(ctx, "agent.service", "falha ao coordenar atualização da apresentação do ledger: %v", err)
	}
}

func (s *Service) persistToolPresentationLinks(ctx context.Context, turnID string, execResults []tools.ToolExecutionResult, assistantMessageID string) {
	if strings.TrimSpace(turnID) == "" || assistantMessageID == "" || len(execResults) == 0 {
		return
	}
	db := database.DB()
	if db == nil || !db.Migrator().HasTable(&database.ToolInvocation{}) {
		return
	}
	callIDs := make([]string, 0, len(execResults))
	seen := map[string]struct{}{}
	for _, result := range execResults {
		callID := result.CallID
		if strings.TrimSpace(callID) == "" {
			continue
		}
		if _, ok := seen[callID]; ok {
			continue
		}
		seen[callID] = struct{}{}
		callIDs = append(callIDs, callID)
	}
	if len(callIDs) == 0 {
		return
	}
	var rows []database.ToolInvocation
	if err := database.ScopeByUser(ctx, db.WithContext(ctx).Model(&database.ToolInvocation{}), "user_id").
		Select("id", "metadata").
		Where("origin_type = ? AND origin_id = ? AND tool_call_id IN ? AND chat_execution_id IS ?", toolinvocations.OriginChat, turnID, callIDs, executionIDRef(ctx)).
		Find(&rows).Error; err != nil {
		logging.Warnf(ctx, "agent.service", "[Agent] falha ao carregar tool_invocations para marcar assistant_message_id: %v", err)
		return
	}
	for _, row := range rows {
		var metadata map[string]any
		if strings.TrimSpace(row.Metadata) != "" {
			_ = json.Unmarshal([]byte(row.Metadata), &metadata)
		}
		if metadata == nil {
			metadata = map[string]any{}
		}
		display, _ := metadata["display"].(map[string]any)
		if display == nil {
			display = map[string]any{"version": 1}
		}
		if currentID, _ := display["assistant_message_id"].(string); strings.TrimSpace(currentID) == assistantMessageID {
			continue
		}
		display["assistant_message_id"] = assistantMessageID
		metadata["display"] = display
		encoded, err := json.Marshal(metadata)
		if err != nil {
			continue
		}
		if err := database.ScopeByUser(ctx, db.WithContext(ctx).Model(&database.ToolInvocation{}), "user_id").
			Where("id = ?", row.ID).
			Update("metadata", string(encoded)).Error; err != nil {
			logging.Warnf(ctx, "agent.service", "[Agent] falha ao marcar tool_invocation %s com assistant_message_id: %v", row.ID, err)
		}
	}
}

func truncateString(s string, maxLen int) string {
	if maxLen <= 0 {
		return ""
	}
	if len(s) <= maxLen {
		return s
	}

	const suffix = "..."
	if maxLen <= len(suffix) {
		return suffix[:maxLen]
	}

	cutoff := maxLen - len(suffix)
	// UTF-8 safe: recua até achar limite de rune válido
	for cutoff > 0 && !utf8.RuneStart(s[cutoff]) {
		cutoff--
	}
	return s[:cutoff] + suffix
}

func (s *Service) loadAssistantPrefill(ctx context.Context, assistantMessageID string) (string, string) {
	if assistantMessageID == "" || s.msgRepo == nil {
		return "", ""
	}
	msg, err := s.msgRepo.GetMessage(ctx, assistantMessageID)
	if err != nil || msg == nil {
		return "", ""
	}
	return msg.Content, msg.Reasoning
}

func (s *Service) persistAssistantPartial(ctx context.Context, assistantMessageID, content, reasoning string) error {
	if assistantMessageID == "" || (content == "" && reasoning == "") {
		return nil
	}
	return executionProjection(ctx).CommitContent(-1, content, reasoning, func() (string, error) {
		return assistantMessageID, s.turns.WritePartial(context.WithoutCancel(ctx), executionID(ctx), assistantMessageID, content, reasoning, false)
	})
}

// persistErrorWhenEmpty preserva o motivo sanitizado quando não houve resposta (AEP-0108).
func (s *Service) persistErrorWhenEmpty(ctx context.Context, assistantMessageID, errText string) error {
	if assistantMessageID == "" || strings.TrimSpace(errText) == "" {
		return nil
	}
	content := "Falha na resposta do agente: " + acp.SanitizeContent(errText)
	return s.turns.WritePartial(context.WithoutCancel(ctx), executionID(ctx), assistantMessageID, content, "", true)
}
func (s *Service) emitSimpleContextDone(
	ctx context.Context,
	conversationID string,
	turnID string,
	assistantMessageID string,
	surfaceOrigin *ports.ChatSurfaceOrigin,
) {
	err := ctx.Err()
	if err == nil || s.emitter == nil {
		return
	}
	errorMessage := "geração cancelada"
	if errors.Is(err, context.DeadlineExceeded) {
		errorMessage = "tempo limite da geração atingido"
	}
	patch, _ := s.buildTurnPatch(ctx, conversationID, turnID)
	event := ports.DoneEvent{
		TurnPatch:          patch,
		ConversationID:     conversationID,
		ItemID:             ports.ResponseItemID(turnID),
		TurnID:             turnID,
		AssistantMessageID: assistantMessageID,
		SurfaceOrigin:      surfaceOrigin,
		Reason:             "error",
		ErrorMessage:       errorMessage,
	}
	if s.persistTerminal(ctx, &event, database.TurnInterrupted, "cancelled") {
		s.emitter.Emit("chat:done", event)
	}
}

func (s *Service) emitPlaceholderErrorDone(
	ctx context.Context,
	conversationID string,
	turnID string,
	surfaceOrigin *ports.ChatSurfaceOrigin,
) {
	if s.emitter == nil {
		return
	}
	event := ports.DoneEvent{
		ConversationID: conversationID,
		ItemID:         ports.ResponseItemID(turnID),
		TurnID:         turnID,
		SurfaceOrigin:  surfaceOrigin,
		Reason:         "error",
		ErrorMessage:   ports.ChatErrorAssistantPlaceholder,
	}
	if s.persistTerminal(ctx, &event, database.TurnFailed, "persistence_error") {
		s.emitter.Emit("chat:done", event)
	}
}

func (s *Service) emitAgenticContextDone(
	ctx context.Context,
	conversationID string,
	turnID string,
	assistantMessageID string,
	surfaceOrigin *ports.ChatSurfaceOrigin,
	iteration int,
	toolCallCount int,
	toolsUsedSet map[string]struct{},
) {
	err := ctx.Err()
	if err == nil || s.emitter == nil {
		return
	}
	errorMessage := "geração cancelada"
	if errors.Is(err, context.DeadlineExceeded) {
		errorMessage = "tempo limite da geração atingido"
	}
	event := ports.DoneEvent{
		ConversationID:     conversationID,
		ItemID:             ports.ResponseItemID(turnID),
		TurnID:             turnID,
		AssistantMessageID: assistantMessageID,
		SurfaceOrigin:      surfaceOrigin,
		HadToolCalls:       toolCallCount > 0,
		Reason:             "error",
		ErrorMessage:       errorMessage,
		IterationCount:     iteration + 1,
		ToolCallCount:      toolCallCount,
		ToolsUsed:          sortedToolNames(toolsUsedSet),
	}
	if s.persistTerminal(ctx, &event, database.TurnInterrupted, "cancelled") {
		s.emitter.Emit("chat:done", event)
	}
}

// patchTrailingAssistantPrefill substitui o conteúdo do trailing assistant no prompt.
// Intencionalmente NÃO adiciona uma nova mensagem assistant: isso preserva a regra
// padrão de que o prompt termina em user, exceto quando o histórico já carrega um
// trailing assistant (caso de continuação explícita).
func patchTrailingAssistantPrefill(messages []llm.Message, prefill string) []llm.Message {
	if strings.TrimSpace(prefill) == "" || len(messages) == 0 {
		return messages
	}
	lastIdx := len(messages) - 1
	if strings.TrimSpace(messages[lastIdx].Role) != "assistant" {
		return messages
	}
	messages[lastIdx].Content = prefill
	messages[lastIdx].ContinuationBase = true
	return messages
}

// buildUserContinuationPrompt monta o conteúdo da mensagem de usuário usada no
// fallback de continuação para providers/modelos sem suporte a assistant prefill
// (Issue #124). O texto parcial é embutido na instrução para que o modelo
// continue exatamente de onde parou, sem repetir o que já foi escrito.
func buildUserContinuationPrompt(prefill string) string {
	return "Continue a resposta a partir deste texto, sem repetir o que já foi escrito e sem reintroduções:\n\n" + prefill
}

// AppendDelegatedContinuation inclui o resultado do filho na mesma instrução
// usada na continuação de um parcial. Sem parcial, apenas o aviso é necessário.
func AppendDelegatedContinuation(messages []llm.Message, notice string) []llm.Message {
	notice = "Use o histórico salvo e o resultado abaixo. Se faltar informação, explique o que falta.\n\n" + notice
	if n := len(messages); n > 0 && messages[n-1].Role == "assistant" {
		if prefill := messages[n-1].GetContentAsString(); strings.TrimSpace(prefill) != "" {
			messages = patchTrailingAssistantAsUserContinuation(messages, prefill)
			messages[n-1].ContinuationNotice = notice
			messages[n-1].Content = messages[n-1].GetContentAsString() + "\n\n" + notice
			return messages
		}
	}
	return append(messages, llm.Message{Role: "user", Content: notice})
}

// patchTrailingAssistantAsUserContinuation converte o trailing assistant (parcial)
// em uma mensagem de usuário "continue a partir deste texto: ...". É o fallback
// usado quando o provider/modelo não suporta assistant prefill: o prompt volta a
// terminar em user (compatível com qualquer provider, inclusive Qwen/LocalAI que
// rejeitam prefill com enable_thinking) e o texto parcial é preservado na instrução.
func patchTrailingAssistantAsUserContinuation(messages []llm.Message, prefill string) []llm.Message {
	if strings.TrimSpace(prefill) == "" || len(messages) == 0 {
		return messages
	}
	lastIdx := len(messages) - 1
	if strings.TrimSpace(messages[lastIdx].Role) != "assistant" {
		return messages
	}
	messages[lastIdx] = llm.Message{
		Role:             "user",
		Content:          buildUserContinuationPrompt(prefill),
		ContinuationBase: true,
	}
	return messages
}

// applyContinuationPrefill prepara o prompt e o handler para uma continuação
// explícita. Centraliza a regra dos dois modos: assistant prefill (suportado)
// vs. fallback por mensagem de usuário (provider não suporta prefill).
// Retorna as mensagens (possivelmente alteradas) e o prefill carregado.
func (s *Service) applyContinuationPrefill(
	ctx context.Context,
	messages []llm.Message,
	params llm.ChatParams,
	assistantMessageID string,
	setInitialResponse func(string, string),
) []llm.Message {
	if !params.AllowAssistantPrefill && !params.ContinueViaUserMessage {
		return messages
	}
	prefill, reasoning := s.loadAssistantPrefill(ctx, assistantMessageID)
	if prefill == "" && reasoning == "" {
		return messages
	}
	if params.ContinueViaUserMessage {
		messages = patchTrailingAssistantAsUserContinuation(messages, prefill)
	} else {
		messages = patchTrailingAssistantPrefill(messages, prefill)
	}
	if setInitialResponse != nil {
		setInitialResponse(prefill, reasoning)
	}
	return messages
}

// ReadTurnRecovery é a leitura interna coordenada. O adaptador visual continua
// usando o patch persistido; a exposição wire da recuperação é outro recorte.
func (s *Service) ReadTurnRecovery(ctx context.Context, conversationID, turnID string) (*chat.TurnRecovery, error) {
	return s.projection.ReadRecovery(ctx, conversationID, turnID, s.timeline)
}

func (s *Service) DiscardRetainedTurn(ctx context.Context, conversationID, turnID, executionID string) error {
	return s.projection.DiscardRetained(ctx, conversationID, turnID, executionID, s.timeline)
}

// ReadCanonicalTimelineWindow compartilha a projeção e a barreira com a CLI.
func (s *Service) ReadCanonicalTimelineWindow(ctx context.Context, query database.MessageWindowQuery) (*chat.TimelineWindowSnapshot, error) {
	reader, ok := s.timeline.(chat.CanonicalWindowSnapshotReader)
	if !ok {
		return nil, fmt.Errorf("leitor canônico indisponível")
	}
	return s.projection.ReadCanonicalWindow(ctx, query, reader)
}
