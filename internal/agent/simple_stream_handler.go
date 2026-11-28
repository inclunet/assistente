package agent

import (
	"assistente/internal/acp"
	"assistente/internal/chat"
	"assistente/internal/core/ports"
	"assistente/internal/events"
	"assistente/internal/llm"
	"assistente/internal/logging"
	"context"
	"errors"
	"strings"
)

// SimpleStreamHandler implements llm.StreamHandler for the non-agentic (no-tool) path.
// It embeds BaseStreamHandler for throttled chunk emission and delegates save / notify /
// event emission to the owning Service — eliminating any *App reference in the main package.
type SimpleStreamHandler struct {
	BaseStreamHandler
	svc                   *Service
	ctx                   context.Context
	userMessageID         string // ID of the user message (root of this response thread)
	assistantMessageID    string // ID estável do assistant (placeholder) para este turno
	profileSlug           string // Profile slug for TTS resolution
	lastError             string
	suppressTerminalError bool
	terminalEmitted       bool
	deferAgentTerminal    bool // orquestrador entrega o patch após persistir o parcial
	finish                llm.FinishInfo
	usage                 llm.Usage
	// activity acompanha um turno conduzido por agente externo (AEP-0084):
	// ferramentas que o agente rodou e os segmentos já fechados.
	activity        agentActivity
	nativeMCPEvents []llm.MCPToolEvent
}

// SimpleStreamHandler também recebe a atividade de agentes externos e a marca
// de erro que a auto-recuperação não pode repetir.
var (
	_ llm.AgentActivitySink     = (*SimpleStreamHandler)(nil)
	_ llm.NonRetryableErrorSink = (*SimpleStreamHandler)(nil)
	_ llm.TurnNoticeSink        = (*SimpleStreamHandler)(nil)
	_ llm.AgentTitleSink        = (*SimpleStreamHandler)(nil)
	_ llm.UsageSink             = (*SimpleStreamHandler)(nil)
	_ llm.ACPUsageSink          = (*SimpleStreamHandler)(nil)
)

// NewSimpleStreamHandler constructs a SimpleStreamHandler bound to a conversation.
// It is created by the owning Service so it can close over its dependencies.
func (s *Service) NewSimpleStreamHandler(ctx context.Context, conversationID, userMessageID string, profileSlug string, surfaceOrigin *ports.ChatSurfaceOrigin) (*SimpleStreamHandler, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	assistantMsgID, err := s.EnsureTurnResponse(ctx, conversationID, userMessageID)
	if errors.Is(err, chat.ErrConversationGone) {
		return nil, err
	}
	if err != nil {
		return nil, err
	}
	return &SimpleStreamHandler{
		BaseStreamHandler: BaseStreamHandler{
			Emitter:            s.emitter,
			projection:         streamProjection(ctx, 0),
			ConversationID:     conversationID,
			TurnID:             userMessageID,
			AssistantMessageID: assistantMsgID,
			SurfaceOrigin:      surfaceOrigin,
		},
		svc:                s,
		ctx:                ctx,
		userMessageID:      userMessageID,
		assistantMessageID: assistantMsgID,
		profileSlug:        profileSlug,
	}, nil
}

func (h *SimpleStreamHandler) OnError(err string) {
	h.lastError = err
	if h.deferAgentTerminal {
		// O orquestrador emitirá um único terminal após salvar parcial e ledger.
		if h.hasAgentActivity() {
			h.MarkErrorNotRetryable()
		}
		h.FlushStream()
		h.FinishThinkingIfActive()
		h.closePendingAgentTools(h.pendingToolErrorKind())
		return
	}
	// A supressão existe para não finalizar o streaming enquanto ainda há
	// tentativa pela frente. Um erro que não pode ser repetido encerra o turno
	// agora, e calá-lo deixaria a tela esperando por uma tentativa que não vem.
	if h.suppressTerminalError && !h.ErrorNotRetryable() {
		h.DiscardStreamReasoning()
		_, _ = h.Finalize()
		h.closePendingAgentTools(h.pendingToolErrorKind())
		return
	}
	h.FlushStream()
	h.FinishThinkingIfActive()
	_, _ = h.Finalize()
	h.closePendingAgentTools(h.pendingToolErrorKind())
	streamEvent := events.StreamEvent{
		MessageID:            h.AssistantMessageID,
		Done:                 true,
		Error:                err,
		ConversationId:       h.ConversationID,
		ItemID:               ports.ResponseItemID(h.TurnID),
		TurnID:               h.TurnID,
		FinishReason:         string(h.finish.Reason),
		RawReason:            h.finish.RawReason,
		Provider:             h.finish.Provider,
		Model:                h.finish.Model,
		EffectiveOutputLimit: h.finish.OutputLimit,
		SurfaceOrigin:        h.SurfaceOrigin,
	}
	if h.finish.Provider != "" || h.finish.Model != "" ||
		h.finish.OutputLimit != 0 || h.finish.RawReason != "" ||
		h.finish.Reason != "" || h.finish.ResponseBytes != 0 {
		responseBytes := h.finish.ResponseBytes
		streamEvent.ResponseBytes = &responseBytes
	}
	if h.usage.OutputTokensReported {
		outputTokens := h.usage.CompletionTokens
		streamEvent.OutputTokens = &outputTokens
	}
	if h.usage.ReasoningTokensReported {
		reasoningTokens := h.usage.ReasoningTokens
		streamEvent.ReasoningTokens = &reasoningTokens
	}
	h.Emitter.Emit("chat:stream", streamEvent)
}

func (h *SimpleStreamHandler) LastError() string {
	return h.lastError
}

func (h *SimpleStreamHandler) OnFinishReason(info llm.FinishInfo) {
	h.finish = info
}

func (h *SimpleStreamHandler) OnUsage(usage llm.Usage) {
	h.usage = usage
}

func (h *SimpleStreamHandler) ResetStreamAttempt() {
	h.BaseStreamHandler.ResetStreamAttempt()
	h.lastError = ""
	h.finish = llm.FinishInfo{}
	h.usage = llm.Usage{}
}

// SuppressTerminalError evita emitir chat:stream terminal com Error.
// Usado pela auto-recuperação para não finalizar o streaming no frontend
// antes de esgotar as tentativas.
func (h *SimpleStreamHandler) SuppressTerminalError(v bool) {
	h.suppressTerminalError = v
}

// TerminalEmitted informa ao loop simples que OnDone já produziu o evento
// terminal. Isso evita um segundo chat:done de cancelamento quando a própria
// finalização detecta context.Canceled.
func (h *SimpleStreamHandler) TerminalEmitted() bool {
	return h != nil && h.terminalEmitted
}

// OnToolCalls is the safety fallback for when simple streaming unexpectedly receives tool calls.
// Delegates to OnDone to preserve any textual response.
func (h *SimpleStreamHandler) OnToolCalls(calls []llm.ToolCall, fullResponse string, usage llm.Usage, model string) {
	if h.textContinuation {
		h.OnError("streaming_interrupted")
		return
	}
	logging.Infof(context.Background(), "agent.simple-stream-handler", "[TOOL_CALLS] recebido %d tool calls no streaming simples — delegando para OnDone", len(calls))
	h.OnDone(fullResponse, usage, model)
}

func (h *SimpleStreamHandler) OnMCPToolEvent(event llm.MCPToolEvent) {
	h.nativeMCPEvents = append(h.nativeMCPEvents, event)
	h.MarkErrorNotRetryable()
	if event.IsCompleted {
		if event.Error != "" {
			// Falha já emitida ao frontend e logada em ERRO correlacionado pelo
			// provider (fonte única). Aqui só um Debug, sem duplicar o ERRO.
			logging.Debugf(context.Background(), "agent.simple-stream-handler", "[MCP Native] ❌ %s (server=%s, id=%s) FALHOU: %s",
				event.Name, event.ServerLabel, event.ID, truncateString(event.Error, MaxResultDisplaySize))
		} else {
			logging.Infof(context.Background(), "agent.simple-stream-handler", "[MCP Native] ✅ %s (server=%s, id=%s): %d bytes output",
				event.Name, event.ServerLabel, event.ID, len(event.Output))
		}
	} else {
		logging.Infof(context.Background(), "agent.simple-stream-handler", "[MCP Native] 🔧 %s (server=%s, id=%s)",
			event.Name, event.ServerLabel, event.ID)
	}
}

func (h *SimpleStreamHandler) finishNativePersistenceFailure(fullResponse string) bool {
	events := h.nativeMCPEvents
	h.nativeMCPEvents = nil
	if err := h.svc.persistNativeMCPCalls(h.ctx, h.ConversationID, h.userMessageID, events, 0); err != nil {
		content, reasoning := h.Finalize()
		content = h.finalResponse(fullResponse, content)
		h.svc.finishToolPersistenceFailure(h.ctx, h.ConversationID, h.userMessageID, h.assistantMessageID, AgenticResult{FullResponse: content, Reasoning: reasoning}, h.SurfaceOrigin)
		h.terminalEmitted = true
		return true
	}
	return false
}

func (h *SimpleStreamHandler) OnDone(fullResponse string, usage llm.Usage, model string) {
	if h.finishNativePersistenceFailure(fullResponse) {
		return
	}

	remainingSpeech, readInSegments := h.UnreadTail()
	accumulatedContent, accumulatedReasoning := h.Finalize()
	h.closePendingAgentTools(h.pendingToolErrorKind())
	if err := h.flushAgentTools(); err != nil {
		h.MarkErrorNotRetryable()
		h.OnError("Falha ao preservar atividades do agente: " + err.Error())
		return
	}

	finalContent := h.finalResponse(fullResponse, accumulatedContent)
	// AEP-0108 D4: turno que termina sem conteúdo e com erro não pode deixar o
	// placeholder assistant vazio no banco — o vazio apaga o rastro na UI. O
	// texto do erro (sanitizado, fronteira de dado não confiável) vira o
	// conteúdo, e a conclusão normal o anuncia/fala como qualquer resposta.
	if strings.TrimSpace(finalContent) == "" && strings.TrimSpace(h.lastError) != "" {
		finalContent = "Falha na resposta do agente: " + acp.SanitizeContent(h.lastError)
	}

	// Delegate save, notify, and event emission to the Service (same as agentic path).
	// The user message remains a standalone item; the assistant response carries the turn id.
	if !h.projection.Seal(finalContent, accumulatedReasoning) {
		return
	}
	h.terminalEmitted = h.svc.SaveAndFinish(h.ctx, h.ConversationID, h.userMessageID, h.assistantMessageID, AgenticResult{
		FullResponse: finalContent,
		Reasoning:    accumulatedReasoning,
		Usage:        usage,
		Model:        model,
		IsDone:       true,
		Finish:       h.finish,
		// A mensagem salva é o turno inteiro; a leitura final é só o que ainda
		// não foi falado nos segmentos.
		ReadInSegments:  readInSegments,
		RemainingSpeech: remainingSpeech,
	}, h.profileSlug, nil, h.SurfaceOrigin)
}

func (h *SimpleStreamHandler) pendingToolErrorKind() string {
	if h.ctx != nil && errors.Is(h.ctx.Err(), context.Canceled) {
		return "cancelled"
	}
	return "unknown"
}
