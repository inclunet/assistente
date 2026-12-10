package llm

import (
	"assistente/internal/llmcapabilities"
	"assistente/internal/logging"
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/openai/openai-go"
	"github.com/openai/openai-go/packages/param"
	"github.com/openai/openai-go/shared"
)

// sendChatCompletions envia uma mensagem (não-streaming) via Chat Completions API.
func (p *OpenAIProvider) sendChatCompletions(ctx context.Context, model string, messages []Message, params ChatParams) (string, error) {
	if !params.AllowAssistantPrefill {
		messages = removeTrailingAssistantPrefill(messages)
	}
	sdkParams := openai.ChatCompletionNewParams{
		Model:    shared.ChatModel(model),
		Messages: convertMessages(messages),
	}
	applyChatCompletionsParameters(&sdkParams, params)

	completion, err := p.client.Chat.Completions.New(ctx, sdkParams)
	if err != nil {
		if effectivePromptCacheKey(params) != "" && looksLikePromptCacheHintUnsupported(err.Error()) {
			params.PromptCacheHintFallback.Disable()
			if params.OnPromptCacheHintUnsupported != nil {
				params.OnPromptCacheHintUnsupported()
			}
			params.PromptCacheKey = ""
			return p.sendChatCompletions(ctx, model, messages, params)
		}
		providerError, recognized := RecognizeProviderError(p.provider, err)
		if !recognized {
			providerError = ProviderErrorDiagnostic(p.provider, err)
		}
		diagnosticError := providerError.SanitizedForSentField(openAIChatProviderErrorParamWasSent(&sdkParams, providerError))
		logging.Errorf(ctx, "llm.openai-chat-completions", "provider API error signature=%s category=%s status=%d code=%s type=%s param=%s", diagnosticError.Recognizer, diagnosticError.Category, diagnosticError.StatusCode, diagnosticError.Code, diagnosticError.Type, diagnosticError.Param)
		if recognized && providerError.Category == ProviderErrorUnsupportedParameter && providerError.Field != "" &&
			params.Compatibility != nil && openAIChatCompatibilityFieldWasSent(&sdkParams, providerError) &&
			params.Compatibility.LearnAndClaimRetry(ctx, llmcapabilities.CapabilityChatCompletions, providerError.Field, providerError.Recognizer) {
			clearOpenAIChatField(&sdkParams, providerError.Field)
			return p.sendChatCompletions(ctx, model, messages, params)
		}
		return "", fmt.Errorf("erro ao enviar mensagem: %s", providerError.DisplayMessage())
	}
	if len(completion.Choices) == 0 {
		return "", fmt.Errorf("nenhuma resposta recebida")
	}
	return completion.Choices[0].Message.Content, nil
}

// streamChatCompletions faz streaming via Chat Completions API (path
// OpenAI-compatible legado: OpenRouter, Ollama, Groq, Together, etc.).
func (p *OpenAIProvider) streamChatCompletions(ctx context.Context, model string, messages []Message, params ChatParams, handler StreamHandler, tools ...ToolDefinition) {
	if !params.AllowAssistantPrefill {
		messages = removeTrailingAssistantPrefill(messages)
	}
	// AEP-0097: uma continuação sem tools não pode reenviar reasoning_content.
	// Se a sequência atual depende dele, preservar o parcial para ação explícita.
	if params.OnTextInterrupted != nil && p.ReplaysReasoningContent() && len(tools) > 0 {
		for _, message := range messages {
			if message.Role == "assistant" && message.ReasoningContent != "" {
				params.OnTextInterrupted = nil
				break
			}
		}
	}
	sdkParams := openai.ChatCompletionNewParams{
		Model:    shared.ChatModel(model),
		Messages: convertMessagesWithReasoningContent(messages, p.ReplaysReasoningContent() && len(tools) > 0),
		StreamOptions: openai.ChatCompletionStreamOptionsParam{
			IncludeUsage: param.NewOpt(true),
		},
	}

	applyChatCompletionsParameters(&sdkParams, params)

	if len(tools) > 0 {
		sdkParams.Tools = convertTools(tools)
		toolChoice := "auto"
		if choice, ok := toolChoiceFromContext(ctx); ok {
			if s, ok := choice.(string); ok {
				toolChoice = s
			}
		}
		sdkParams.ToolChoice = makeToolChoice(toolChoice)
	}

	bk := 500 * time.Millisecond
	maxBk := 8 * time.Second

	budget := params.streamBudget()
	for {
		attempt := budget.Current()
		if !budget.CanRetry() {
			markErrorNotRetryable(handler)
		}
		select {
		case <-ctx.Done():
			handler.OnError("Streaming cancelado: " + ctx.Err().Error())
			return
		default:
		}

		res := p.doStream(ctx, sdkParams, handler, &sdkParams, params, params.OnPromptCacheHintUnsupported, params.PromptCacheHintFallback)
		if res.done {
			return
		}
		if res.compatibilityRetry {
			if !budget.Retry() {
				discardStreamReasoning(handler)
				handler.OnError(res.compatibilityError)
				return
			}
			resetStreamAttempt(handler)
			continue
		}

		if budget.Retry() {
			if res.plainRetry {
				// Visibilidade: nunca deixar a pessoa no silêncio do backoff.
				// Só para falha transitória real; auto-ajustes de parâmetro
				// (tool_choice, prompt_cache_key) não são "conexão falhou".
				notifyTurnNotice(handler, TurnNotice{Kind: TurnNoticeStreamRetry, Count: attempt})
			}
			resetStreamAttempt(handler)
			sleepWithJitter(ctx, max(bk, res.retryAfter))
			bk = nextBackoff(bk, maxBk)
			continue
		}

		discardStreamReasoning(handler)
		handler.OnError(streamRetriesExhaustedError)
		return
	}
}

// chatStreamAttempt classifica o desfecho de uma tentativa de streaming
// Chat Completions. done=true encerra o turno (sucesso ou erro terminal).
// plainRetry marca falha transitória de rede/servidor: retenta com backoff
// e avisa quem assiste. Nem done nem plainRetry = auto-ajuste de parâmetros,
// que retenta sem aviso de falha.
type chatStreamAttempt struct {
	retryAfter         time.Duration
	done               bool
	plainRetry         bool
	compatibilityRetry bool
	compatibilityError string
}

// doStream executa uma tentativa de streaming.
func (p *OpenAIProvider) doStream(ctx context.Context, params openai.ChatCompletionNewParams, handler StreamHandler, origParams *openai.ChatCompletionNewParams, chatParams ChatParams, onPromptCacheHintUnsupported func(), promptCacheFallback *PromptCacheHintFallback) chatStreamAttempt {
	// Watchdog de ociosidade: se o servidor parar de enviar sem fechar a
	// conexão, cancela a leitura e transforma em erro retryable (quando nada
	// visível foi emitido). Cada evento recebido reinicia a contagem.
	watchCtx, wd := startStreamWatchdog(ctx, streamIdleTimeout(chatParams.ResponseTimeout, p.provider), nil)
	defer wd.Stop()

	stream := p.streamClient.Chat.Completions.NewStreaming(watchCtx, params)
	acc := openai.ChatCompletionAccumulator{}
	var promptTokensDetails openai.CompletionUsagePromptTokensDetails
	var usageRawJSON string

	var fullResponse strings.Builder
	var fullReasoning strings.Builder
	var isThinking bool
	var thinkingBuffer strings.Builder
	plainText := true
	var emittedVisibleContent bool
	var emittedNonRetryableEffect bool
	captureReasoningContent := p.ReplaysReasoningContent()
	var replayContent strings.Builder
	emitThinking := func(text string) {
		fullReasoning.WriteString(text)
		if text != "" {
			emittedNonRetryableEffect = true
			chatParams.Compatibility.MarkNonRetryableEffect()
		}
		handler.OnThinking(text)
	}
	thinkingFinished := false
	finishThinking := func() {
		if thinkingFinished || fullReasoning.Len() == 0 {
			return
		}
		handler.OnThinkingDone(fullReasoning.String())
		thinkingFinished = true
		isThinking = false
		thinkingBuffer.Reset()
	}
	discardThinking := func() {
		if thinkingFinished || fullReasoning.Len() == 0 {
			return
		}
		discardStreamReasoning(handler)
		thinkingFinished = true
		isThinking = false
		thinkingBuffer.Reset()
	}

	// Coletar tool calls finalizadas durante streaming
	var finishedToolCalls []ToolCall
	currentDiagnostics := func() (Usage, FinishInfo, string) {
		usage := Usage{}
		if openAIUsageReported(usageRawJSON,
			int(acc.Usage.PromptTokens), int(acc.Usage.CompletionTokens), int(acc.Usage.TotalTokens)) {
			cachedTokens := acc.Usage.PromptTokensDetails.CachedTokens
			if cachedTokens == 0 {
				cachedTokens = promptTokensDetails.CachedTokens
			}
			usage = UsageFromOpenAICompletion(
				int(acc.Usage.PromptTokens),
				int(acc.Usage.CompletionTokens),
				int(acc.Usage.TotalTokens),
				int(cachedTokens),
				usageRawJSON,
			)
		}
		model := acc.Model
		if model == "" {
			model = string(params.Model)
		}
		finish := FinishInfo{}
		if len(acc.Choices) > 0 {
			finish = normalizeOpenAIChatFinishReason(string(acc.Choices[0].FinishReason))
		}
		outputLimit := 0
		if params.MaxCompletionTokens.Valid() {
			outputLimit = int(params.MaxCompletionTokens.Value)
		} else if params.MaxTokens.Valid() {
			outputLimit = int(params.MaxTokens.Value)
		}
		finish = finishInfoWithDiagnostics(finish, p.provider, model, outputLimit, fullResponse.Len())
		return usage, finish, model
	}
	offerContinuation := func() bool {
		return chatParams.OnTextInterrupted != nil && ctx.Err() == nil && fullResponse.Len() > 0 && fullReasoning.Len() == 0 && plainText && !isThinking && thinkingBuffer.Len() == 0 && (len(acc.Choices) == 0 || acc.Choices[0].FinishReason == "") && chatParams.OnTextInterrupted()
	}
	reportCurrentDiagnostics := func() {
		usage, finish, _ := currentDiagnostics()
		reportUsage(handler, usage)
		ReportFinishReason(handler, finish)
	}

	for stream.Next() {
		wd.Kick()
		if ctx.Err() != nil {
			finishThinking()
			return chatStreamAttempt{done: true}
		}
		if wd.TimedOut() {
			if offerContinuation() {
				return chatStreamAttempt{done: true}
			}
			if !emittedNonRetryableEffect {
				reportCurrentDiagnostics()
				return chatStreamAttempt{plainRetry: true}
			}
			finishThinking()
			reportCurrentDiagnostics()
			markErrorNotRetryable(handler)
			handler.OnError(streamIdleErrorMessage)
			return chatStreamAttempt{done: true}
		}
		chunk := stream.Current()
		acc.AddChunk(chunk)
		for _, c := range chunk.Choices {
			if len(c.Delta.ToolCalls) > 0 || c.Delta.JSON.FunctionCall.Valid() || c.Delta.Refusal != "" || len(c.Delta.JSON.ExtraFields) != 0 {
				plainText = false
			}
		}
		accumulateChatCompletionStreamUsageExtras(&promptTokensDetails, chunk, &usageRawJSON)

		if tool, ok := acc.JustFinishedToolCall(); ok {
			finishedToolCalls = append(finishedToolCalls, ToolCall{
				ID:   tool.ID,
				Type: "function",
				Function: FunctionCall{
					Name:      tool.Name,
					Arguments: tool.Arguments,
				},
			})
		}

		if len(chunk.Choices) == 0 {
			continue
		}

		delta := chunk.Choices[0].Delta

		thinking, replay := chatCompletionReasoningContent(delta, captureReasoningContent)
		replayContent.WriteString(replay)
		if thinking != "" {
			emitThinking(thinking)
			if ctx.Err() != nil {
				finishThinking()
				return chatStreamAttempt{done: true}
			}
		}

		if delta.Content != "" {
			content := delta.Content

			content = processThinkingTags(content, &isThinking, &thinkingBuffer, func(tagged string) {
				if thinking == "" {
					emitThinking(tagged)
				}
			})

			if content != "" {
				select {
				case <-ctx.Done():
					finishThinking()
					return chatStreamAttempt{done: true}
				default:
				}
				if wd.TimedOut() {
					if offerContinuation() {
						return chatStreamAttempt{done: true}
					}
					if !emittedNonRetryableEffect {
						reportCurrentDiagnostics()
						return chatStreamAttempt{plainRetry: true}
					}
					finishThinking()
					reportCurrentDiagnostics()
					markErrorNotRetryable(handler)
					handler.OnError(streamIdleErrorMessage)
					return chatStreamAttempt{done: true}
				}
				fullResponse.WriteString(content)
				emittedVisibleContent = true
				emittedNonRetryableEffect = true
				chatParams.Compatibility.MarkNonRetryableEffect()
				handler.OnChunk(content)
			}
		}
	}

	wd.Stop()
	if err := stream.Err(); err != nil {
		if partialReadFailure(err) && offerContinuation() {
			return chatStreamAttempt{done: true}
		}
		errStr := err.Error()
		providerError, recognizedProviderError := RecognizeProviderError(p.provider, err)
		if !recognizedProviderError {
			providerError = ProviderErrorDiagnostic(p.provider, err)
		}
		diagnosticError := providerError.SanitizedForSentField(openAIChatProviderErrorParamWasSent(origParams, providerError))
		if recognizedProviderError {
			logging.Errorf(ctx, "llm.openai-chat-completions", "provider API error signature=%s category=%s status=%d code=%s type=%s param=%s", diagnosticError.Recognizer, diagnosticError.Category, diagnosticError.StatusCode, diagnosticError.Code, diagnosticError.Type, diagnosticError.Param)
		} else {
			logging.Errorf(ctx, "llm.openai-chat-completions", "provider stream error signature=%s category=%s", diagnosticError.Recognizer, diagnosticError.Category)
		}

		// Cancelamento do usuário (contexto pai): nunca retentar.
		if ctx.Err() != nil {
			finishThinking()
			reportCurrentDiagnostics()
			handler.OnError("Streaming cancelado: " + ctx.Err().Error())
			return chatStreamAttempt{done: true}
		}

		// Watchdog de ociosidade estourou. Sem efeito exposto, a tentativa pode
		// ser repetida; após conteúdo ou reasoning, isso duplicaria a resposta.
		if wd.TimedOut() {
			if offerContinuation() {
				return chatStreamAttempt{done: true}
			}
			if !emittedNonRetryableEffect {
				reportCurrentDiagnostics()
				return chatStreamAttempt{plainRetry: true}
			}
			finishThinking()
			reportCurrentDiagnostics()
			markErrorNotRetryable(handler)
			handler.OnError(streamIdleErrorMessage)
			return chatStreamAttempt{done: true}
		}

		if !emittedNonRetryableEffect {
			if recognizedProviderError && providerError.Category == ProviderErrorInvalidValue {
				finishThinking()
				reportCurrentDiagnostics()
				markErrorNotRetryable(handler)
				handler.OnError(providerError.DisplayMessage())
				return chatStreamAttempt{done: true}
			}

			if recognizedProviderError && providerError.Category == ProviderErrorUnsupportedParameter && providerError.Field != "" {
				if len(finishedToolCalls) == 0 && fullReasoning.Len() == 0 && chatParams.Compatibility != nil &&
					openAIChatCompatibilityFieldWasSent(origParams, providerError) &&
					chatParams.Compatibility.LearnAndClaimRetry(ctx, llmcapabilities.CapabilityChatCompletions, providerError.Field, providerError.Recognizer) {
					clearOpenAIChatField(origParams, providerError.Field)
					return chatStreamAttempt{compatibilityRetry: true, compatibilityError: providerError.DisplayMessage()}
				}
				markErrorNotRetryable(handler)
				finishThinking()
				reportCurrentDiagnostics()
				handler.OnError(providerError.DisplayMessage())
				return chatStreamAttempt{done: true}
			}

			// tool_choice downgrade
			if origParams.ToolChoice.OfAuto.Valid() && origParams.ToolChoice.OfAuto.Value == "required" {
				if strings.Contains(strings.ToLower(errStr), "tool_choice") || strings.Contains(strings.ToLower(errStr), "tool choice") {
					origParams.ToolChoice = makeToolChoice("auto")
					return chatStreamAttempt{}
				}
			}

			if origParams.PromptCacheKey.Valid() && looksLikePromptCacheHintUnsupported(errStr) {
				promptCacheFallback.Disable()
				if onPromptCacheHintUnsupported != nil {
					onPromptCacheHintUnsupported()
				}
				origParams.PromptCacheKey = param.Opt[string]{}
				return chatStreamAttempt{}
			}

			if looksLikeTokenRateLimit(errStr) {
				finishThinking()
				reportCurrentDiagnostics()
				markErrorNotRetryable(handler)
				handler.OnError(streamTokenRateLimitError)
				return chatStreamAttempt{done: true}
			}

			if retrySDKStreamHTTPError(p.provider, err, providerError, handler) {
				reportCurrentDiagnostics()
				return chatStreamAttempt{plainRetry: true, retryAfter: streamRetryAfter(err)}
			}
		}

		finishThinking()
		reportCurrentDiagnostics()
		if emittedNonRetryableEffect {
			markErrorNotRetryable(handler)
		}
		handler.OnError(providerError.DisplayMessage())
		return chatStreamAttempt{done: true}
	}

	// Guarda de corrida: o watchdog pode estourar exatamente quando o
	// servidor fecha a conexão, deixando stream.Err() == nil com resposta
	// truncada. Parar e aguardar o watchdog fecha a janela entre consultar
	// TimedOut e entregar OnDone.
	if wd.TimedOut() {
		if offerContinuation() {
			return chatStreamAttempt{done: true}
		}
		logging.Logger(ctx, "llm.openai-chat-completions").ErrorContext(
			ctx,
			"stream encerrou junto com timeout de inatividade",
			"partial_bytes", fullResponse.Len(),
		)
		if !emittedNonRetryableEffect {
			reportCurrentDiagnostics()
			return chatStreamAttempt{plainRetry: true}
		}
		finishThinking()
		reportCurrentDiagnostics()
		markErrorNotRetryable(handler)
		handler.OnError(streamIdleErrorMessage)
		return chatStreamAttempt{done: true}
	}

	if isThinking && thinkingBuffer.Len() > 0 {
		select {
		case <-ctx.Done():
			finishThinking()
			return chatStreamAttempt{done: true}
		default:
		}
		thinkingBuffer.Reset()
		isThinking = false
	}
	usage, finish, model := currentDiagnostics()
	reportUsage(handler, usage)
	if finish.Reason == FinishReasonMaxTokens {
		// O perfil admite valores livres. Registre somente níveis conhecidos.
		effort := string(params.ReasoningEffort)
		switch effort {
		case "":
			effort = "omitted"
		case "none", "minimal", "low", "medium", "high", "xhigh", "max":
		default:
			effort = "custom"
		}
		limit := "omitted"
		if params.MaxCompletionTokens.Valid() || params.MaxTokens.Valid() {
			limit = fmt.Sprint(finish.OutputLimit)
		}
		budget := "omitted"
		if reasoning, ok := params.ExtraFields()["reasoning"].(map[string]any); ok {
			if n, ok := reasoning["max_tokens"].(int); ok {
				budget = fmt.Sprint(n)
			}
		}
		logging.Infof(ctx, "llm.openai-chat-completions", "limite de geração na requisição: output_limit=%s reasoning_effort_sent=%s reasoning_budget_sent=%s", limit, effort, budget)
	}

	if finish.Reason == FinishReasonMaxTokens && len(acc.Choices) > 0 && len(acc.Choices[0].Message.ToolCalls) > 0 {
		// JustFinishedToolCall só entrega blocos fechados. Em "length", o
		// acumulador ainda preserva a chamada parcial; ela precisa chegar ao loop
		// para ser bloqueada e reformulada, nunca executada como JSON completo.
		finishedToolCalls = make([]ToolCall, 0, len(acc.Choices[0].Message.ToolCalls))
		for _, call := range acc.Choices[0].Message.ToolCalls {
			finishedToolCalls = append(finishedToolCalls, ToolCall{
				ID:   call.ID,
				Type: "function",
				Function: FunctionCall{
					Name:      call.Function.Name,
					Arguments: call.Function.Arguments,
				},
			})
		}
	}
	finish = finishInfoWithToolCalls(finish, len(finishedToolCalls))
	if finish.Reason == "" && len(finishedToolCalls) == 0 && !emittedVisibleContent {
		discardThinking()
	} else {
		finishThinking()
	}
	select {
	case <-ctx.Done():
		finishThinking()
		return chatStreamAttempt{done: true}
	default:
	}
	ReportFinishReason(handler, finish)

	if finish.Reason == "" && len(finishedToolCalls) == 0 {
		if offerContinuation() {
			return chatStreamAttempt{done: true}
		}
		if emittedNonRetryableEffect {
			markErrorNotRetryable(handler)
		}
		handler.OnError("streaming_interrupted")
		return chatStreamAttempt{done: true}
	}

	if len(finishedToolCalls) > 0 {
		chatParams.Compatibility.MarkNonRetryableEffect()
		if sink, ok := handler.(ToolCallsWithReasoningSink); ok {
			sink.OnToolCallsWithReasoning(finishedToolCalls, fullResponse.String(), usage, model, replayContent.String())
		} else {
			handler.OnToolCalls(finishedToolCalls, fullResponse.String(), usage, model)
		}
		return chatStreamAttempt{done: true}
	}

	handler.OnDone(fullResponse.String(), usage, model)
	return chatStreamAttempt{done: true}
}

func openAIChatFieldWasSent(params *openai.ChatCompletionNewParams, field llmcapabilities.FieldKey) bool {
	if params == nil {
		return false
	}
	switch field {
	case llmcapabilities.FieldMaxOutputTokens:
		return params.MaxTokens.Valid() || params.MaxCompletionTokens.Valid()
	case llmcapabilities.FieldTemperature:
		return params.Temperature.Valid()
	case llmcapabilities.FieldTopP:
		return params.TopP.Valid()
	case llmcapabilities.FieldReasoningEffort:
		return params.ReasoningEffort != ""
	default:
		return false
	}
}

func openAIChatProviderErrorParamWasSent(params *openai.ChatCompletionNewParams, providerError ProviderError) bool {
	if providerError.Field == llmcapabilities.FieldMaxOutputTokens {
		if params == nil {
			return false
		}
		switch providerError.Param {
		case "max_tokens":
			return params.MaxTokens.Valid()
		case "max_completion_tokens":
			return params.MaxCompletionTokens.Valid()
		default:
			return false
		}
	}
	return openAIChatFieldWasSent(params, providerError.Field)
}

func openAIChatCompatibilityFieldWasSent(params *openai.ChatCompletionNewParams, providerError ProviderError) bool {
	if providerError.Field == llmcapabilities.FieldMaxOutputTokens {
		return false
	}
	return openAIChatProviderErrorParamWasSent(params, providerError)
}

func clearOpenAIChatField(params *openai.ChatCompletionNewParams, field llmcapabilities.FieldKey) {
	if params == nil {
		return
	}
	switch field {
	case llmcapabilities.FieldMaxOutputTokens:
		params.MaxTokens = param.Opt[int64]{}
		params.MaxCompletionTokens = param.Opt[int64]{}
	case llmcapabilities.FieldTemperature:
		params.Temperature = param.Opt[float64]{}
	case llmcapabilities.FieldTopP:
		params.TopP = param.Opt[float64]{}
	case llmcapabilities.FieldReasoningEffort:
		params.ReasoningEffort = ""
	}
}

// Campos alternativos de apresentação podem espelhar o mesmo fragmento.
// Apenas reasoning_content explícito pode integrar a próxima chamada com tools.
func chatCompletionReasoningContent(delta openai.ChatCompletionChunkChoiceDelta, replayEnabled bool) (display, replay string) {
	fields := delta.JSON.ExtraFields
	if field, ok := fields["reasoning_content"]; ok && replayEnabled {
		_ = json.Unmarshal([]byte(field.Raw()), &replay)
	}
	if replay != "" {
		return replay, replay
	}
	if field, ok := fields["reasoning"]; ok {
		_ = json.Unmarshal([]byte(field.Raw()), &display)
		if display != "" {
			return display, ""
		}
	}
	field, ok := fields["reasoning_details"]
	if !ok {
		return "", ""
	}
	var details []struct {
		Type    string
		Text    string
		Summary string
	}
	if json.Unmarshal([]byte(field.Raw()), &details) != nil {
		return "", ""
	}
	var readable strings.Builder
	for _, detail := range details {
		switch detail.Type {
		case "reasoning.text":
			readable.WriteString(detail.Text)
		case "reasoning.summary":
			readable.WriteString(detail.Summary)
		}
	}
	return readable.String(), ""
}

func accumulateChatCompletionStreamUsageExtras(promptTokensDetails *openai.CompletionUsagePromptTokensDetails, chunk openai.ChatCompletionChunk, usageRawJSON *string) {
	// openai.ChatCompletionAccumulator.AddChunk currently accumulates only the
	// top-level usage counters. Preserve the detailed usage fields needed for
	// prompt-cache stats in the UI.
	if promptTokensDetails != nil {
		promptTokensDetails.AudioTokens += chunk.Usage.PromptTokensDetails.AudioTokens
		promptTokensDetails.CachedTokens += chunk.Usage.PromptTokensDetails.CachedTokens
	}

	if usageRawJSON == nil {
		return
	}
	raw := strings.TrimSpace(chunk.Usage.RawJSON())
	if raw == "" || raw == "null" {
		return
	}
	*usageRawJSON = raw
}

func makeToolChoice(choice string) openai.ChatCompletionToolChoiceOptionUnionParam {
	return openai.ChatCompletionToolChoiceOptionUnionParam{
		OfAuto: param.NewOpt(choice),
	}
}

func applyPromptCacheKeyToChatCompletions(sdkParams *openai.ChatCompletionNewParams, params ChatParams) {
	key := effectivePromptCacheKey(params)
	if sdkParams == nil || key == "" {
		return
	}
	sdkParams.PromptCacheKey = param.NewOpt(key)
}

func applyChatCompletionsParameters(sdkParams *openai.ChatCompletionNewParams, params ChatParams) {
	if params.Temperature != nil && !params.Compatibility.IsUnsupported(llmcapabilities.CapabilityChatCompletions, llmcapabilities.FieldTemperature) {
		sdkParams.Temperature = param.NewOpt(*params.Temperature)
	}

	if params.MaxTokensMode == "completion_tokens" && params.MaxTokens != nil && !params.Compatibility.IsUnsupported(llmcapabilities.CapabilityChatCompletions, llmcapabilities.FieldMaxOutputTokens) {
		sdkParams.MaxCompletionTokens = param.NewOpt(int64(*params.MaxTokens))
	} else if params.MaxTokens != nil && !params.Compatibility.IsUnsupported(llmcapabilities.CapabilityChatCompletions, llmcapabilities.FieldMaxOutputTokens) {
		sdkParams.MaxTokens = param.NewOpt(int64(*params.MaxTokens))
	}
	applyPromptCacheKeyToChatCompletions(sdkParams, params)

	if params.TopP != nil && !params.Compatibility.IsUnsupported(llmcapabilities.CapabilityChatCompletions, llmcapabilities.FieldTopP) {
		sdkParams.TopP = param.NewOpt(*params.TopP)
	}

	if budget := params.MaxReasoningTokens; budget != nil && !params.Compatibility.IsUnsupported(llmcapabilities.CapabilityChatCompletions, llmcapabilities.FieldMaxReasoningTokens) {
		sdkParams.SetExtraFields(map[string]any{"reasoning": map[string]any{"max_tokens": *budget}})
	} else if params.Reasoning() != "" && params.Reasoning() != "off" {
		if !params.Compatibility.IsUnsupported(llmcapabilities.CapabilityChatCompletions, llmcapabilities.FieldReasoningEffort) {
			sdkParams.ReasoningEffort = shared.ReasoningEffort(params.Reasoning())
		}
	}

}
