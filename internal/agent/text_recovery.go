package agent

import (
	"assistente/internal/llm"
	"assistente/internal/logging"
	"context"
	"slices"
	"strings"
)

// Só o transporte consegue distinguir texto interrompido de uma chamada de
// ferramenta cujos argumentos ainda estão chegando. O agente controla a
// persistência, a projeção e o orçamento antes de pedir a parte seguinte.
func (s *Service) streamWithTextRecovery(ctx context.Context, streamer llm.Streamer, messages []llm.Message, params llm.ChatParams, handler llm.StreamHandler, tools []llm.ToolDefinition) error {
	owner, ok := handler.(interface{ streamBase() *BaseStreamHandler })
	if !ok || !params.StreamAttempts.CanRetry() {
		streamer.StreamChat(ctx, messages, params, handler, tools...)
		return nil
	}
	base := owner.streamBase()
	history := messages
	for {
		interrupted := false
		params.OnTextInterrupted = func() bool {
			interrupted = ctx.Err() == nil && params.StreamAttempts.CanRetry() && base.projection.Current()
			return interrupted
		}
		streamer.StreamChat(ctx, history, params, handler, tools...)
		if !interrupted || ctx.Err() != nil {
			return nil
		}
		partial, reasoning := base.Finalize()
		if strings.TrimSpace(partial) == "" || !base.projection.Current() || base.AssistantMessageID == "" {
			base.MarkErrorNotRetryable()
			handler.OnError("streaming_interrupted")
			return nil
		}
		if err := s.persistAssistantPartial(ctx, base.AssistantMessageID, partial, reasoning); err != nil {
			logging.Errorf(ctx, "agent.service", "falha ao preservar resposta antes da continuação: %v", err)
			return err
		}
		if ctx.Err() != nil {
			return nil
		}
		base.OnTurnNotice(llm.TurnNotice{Kind: llm.TurnNoticeStreamRetry, Count: params.StreamAttempts.Current()})
		params.StreamAttempts.Retry()
		base.completionBase = partial
		base.textContinuation = true
		source := messages
		instruction := "Continue a resposta anterior a partir de onde parou, sem repetir o texto já escrito."
		if n := len(source); n > 0 && source[n-1].ContinuationBase {
			if notice := source[n-1].ContinuationNotice; notice != "" {
				instruction += "\n\n" + notice
			}
			source = source[:n-1]
		}
		history = append(slices.Clone(source),
			llm.Message{Role: "assistant", Content: partial},
			llm.Message{Role: "user", Content: instruction},
		)
		params.AllowAssistantPrefill = false
		tools = nil
		logging.Infof(ctx, "agent.service", "retomando texto persistido: tentativa=%d bytes=%d", params.StreamAttempts.Current(), len(partial))
	}
}

func (h *BaseStreamHandler) streamBase() *BaseStreamHandler { return h }
