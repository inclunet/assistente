package llm

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"sort"
	"strings"
	"time"

	"assistente/internal/llmcapabilities"
	"assistente/internal/logging"

	"github.com/openai/openai-go"
	"github.com/openai/openai-go/option"
	"github.com/openai/openai-go/packages/param"
	"github.com/openai/openai-go/packages/ssestream"
	"github.com/openai/openai-go/responses"
	"github.com/openai/openai-go/shared"
)

func validOpenAIResponsesToolParameters(raw []byte) bool {
	var parameters map[string]any
	return json.Unmarshal(raw, &parameters) == nil
}

// sendChatResponses envia uma mensagem (não-streaming) via Responses API.
func (p *OpenAIProvider) sendChatResponses(ctx context.Context, model string, messages []Message, params ChatParams) (string, error) {
	if p.provider.Type == ProviderChatGPT {
		h := &chatGPTCollector{}
		p.streamChatResponses(ctx, model, messages, params, h)
		return h.result(ctx)
	}
	if !params.AllowAssistantPrefill {
		messages = removeTrailingAssistantPrefill(messages)
	}
	respParams := responses.ResponseNewParams{
		Model: shared.ResponsesModel(model),
		Input: responses.ResponseNewParamsInputUnion{
			OfInputItemList: convertToResponsesInput(messages),
		},
	}
	applyResponsesParameters(&respParams, params)
	dumpHandle := dumpLLMRequest(p.provider, model, params, respParams)
	defer pruneDebugDumpHandle(dumpHandle)

	resp, err := p.client.Responses.New(ctx, respParams)
	if err != nil {
		if effectivePromptCacheKey(params) != "" && looksLikePromptCacheHintUnsupported(err.Error()) {
			params.PromptCacheHintFallback.Disable()
			if params.OnPromptCacheHintUnsupported != nil {
				params.OnPromptCacheHintUnsupported()
			}
			params.PromptCacheKey = ""
			return p.sendChatResponses(ctx, model, messages, params)
		}
		providerError, recognized := RecognizeProviderError(p.provider, err)
		if !recognized {
			providerError = ProviderErrorDiagnostic(p.provider, err)
		}
		diagnosticError := providerError.SanitizedForSentField(openAIResponsesProviderErrorParamWasSent(respParams, providerError))
		logging.Errorf(ctx, "llm.openai-responses", "provider API error signature=%s category=%s status=%d code=%s type=%s param=%s", diagnosticError.Recognizer, diagnosticError.Category, diagnosticError.StatusCode, diagnosticError.Code, diagnosticError.Type, diagnosticError.Param)
		if recognized && providerError.Category == ProviderErrorUnsupportedParameter && providerError.Field != "" &&
			params.Compatibility != nil && openAIResponsesCompatibilityFieldWasSent(respParams, providerError) &&
			params.Compatibility.LearnAndClaimRetry(ctx, llmcapabilities.CapabilityResponses, providerError.Field, providerError.Recognizer) {
			return p.sendChatResponses(ctx, model, messages, params)
		}
		return "", fmt.Errorf("erro ao enviar mensagem: %s", providerError.DisplayMessage())
	}
	dumpLLMResponse(dumpHandle, params, map[string]any{
		"content":   resp.OutputText(),
		"model":     string(resp.Model),
		"usage":     resp.Usage,
		"usage_raw": rawJSONDump(resp.Usage.RawJSON()),
	})
	return resp.OutputText(), nil
}

func applyPromptCacheKeyToResponses(respParams *responses.ResponseNewParams, params ChatParams) {
	key := effectivePromptCacheKey(params)
	if respParams == nil || key == "" {
		return
	}
	respParams.PromptCacheKey = param.NewOpt(key)
}

// streamChatResponses usa a Responses API como caminho padrão.
// Se há MCP servers configurados, eles são incluídos como tools type:mcp.
// Function tools locais coexistem normalmente.
//
// Limitações conhecidas vs Chat Completions:
//   - Multimodalidade (imagens): user messages com image_url são convertidas como texto puro.
//     A Responses API suporta imagens mas com formato diferente (não image_url parts).
//     TODO: implementar conversão de imagens para o formato Responses quando necessário.
func (p *OpenAIProvider) streamChatResponses(
	ctx context.Context,
	model string,
	messages []Message,
	params ChatParams,
	handler StreamHandler,
	tools ...ToolDefinition,
) {
	params.Model = model
	currentServers := cloneMCPServers(p.mcpServers)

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
			if p.provider.Type == ProviderChatGPT {
				markErrorNotRetryable(handler)
				handler.OnError("chatgpt_request_cancelled")
			} else {
				handler.OnError("Streaming cancelado: " + ctx.Err().Error())
			}
			return
		default:
		}

		respParams := p.buildResponsesParams(ctx, model, messages, params, currentServers, tools...)
		dumpHandle := dumpLLMRequest(p.provider, model, params, respParams)
		attemptFn := p.responsesAttemptFn
		if attemptFn == nil {
			attemptFn = p.doStreamResponses
		}
		logging.Debugf(ctx, "llm.openai-responses", "[OpenAIProvider] tools da tentativa %d: locais=%v MCP=%v", attempt, toolDefinitionNames(tools, validOpenAIResponsesToolParameters), mcpServerToolNames(currentServers))
		attemptCtx := logging.WithAttrs(ctx, slog.Int("stream_attempt", attempt),
			slog.String("provider_id", diagnosticRouteLabel(p.provider.ID)),
			slog.String("requested_model", diagnosticRouteLabel(string(respParams.Model))))
		logging.Infof(attemptCtx, "llm.openai-responses", "[OpenAIProvider] Responses API: %d MCP servers, %d tools locais", len(currentServers), len(tools))
		result := attemptFn(attemptCtx, respParams, handler, currentServers, params, dumpHandle)
		pruneDebugDumpHandle(dumpHandle)
		if result.done {
			return
		}
		if result.compatibilityRetry {
			if !budget.Retry() {
				discardStreamReasoning(handler)
				handler.OnError(result.compatibilityError)
				return
			}
			resetStreamAttempt(handler)
			continue
		}
		if result.nativeMCPUnsupported {
			// O modelo/endpoint rejeitou type:"mcp". Dispara o auto-ajuste persistido
			// do perfil (nil→false) e degrada nativo→adapter.
			logging.Infof(ctx, "llm.openai-responses", "[MCP-DEGRADE] attempt=%d provider=openai action=native_to_adapter reason=model_rejects_type_mcp servers=%d", attempt, len(currentServers))
			if params.OnNativeMCPUnsupported != nil {
				params.OnNativeMCPUnsupported()
			}
			if params.NativeMCPFallback != nil {
				// O caller (loop agêntico) re-tenta o MESMO turno em modo adapter, com
				// as bridge tools presentes. Aborta sem emitir done/erro.
				resetStreamAttempt(handler)
				params.NativeMCPFallback.Trigger()
				return
			}
			markErrorNotRetryable(handler)
			handler.OnError(formatMCPFailureUserMessage("MCP", MCPFailureStageHandshake))
			return
		}
		if result.promptCacheHintUnsupported {
			if effectivePromptCacheKey(params) != "" {
				logging.Infof(ctx, "llm.openai-responses", "[PromptCache] provider=openai action=disable_provider_hint reason=prompt_cache_key_rejected")
				params.PromptCacheHintFallback.Disable()
				if params.OnPromptCacheHintUnsupported != nil {
					params.OnPromptCacheHintUnsupported()
				}
				params.PromptCacheKey = ""
				if budget.Retry() {
					resetStreamAttempt(handler)
					continue
				}
			}
			discardStreamReasoning(handler)
			handler.OnError(streamPromptCacheHintRejectedError)
			return
		}
		if result.mcpFailure != nil {
			discardStreamReasoning(handler)
			markErrorNotRetryable(handler)
			handler.OnError(strings.TrimSpace(result.mcpFailure.Message))
			return
		}
		if result.retry {
			if budget.Retry() {
				// Visibilidade: nunca deixar a pessoa no silêncio do backoff.
				notifyTurnNotice(handler, TurnNotice{Kind: TurnNoticeStreamRetry, Count: attempt})
				resetStreamAttempt(handler)
				sleepWithJitter(ctx, max(bk, result.retryAfter))
				bk = nextBackoff(bk, maxBk)
				continue
			}
			discardStreamReasoning(handler)
			handler.OnError(streamRetriesExhaustedError)
			return
		}
		return

	}
}

func (p *OpenAIProvider) buildResponsesParams(
	ctx context.Context,
	model string,
	messages []Message,
	params ChatParams,
	mcpServers []MCPServerConfig,
	tools ...ToolDefinition,
) responses.ResponseNewParams {
	if !params.AllowAssistantPrefill {
		messages = removeTrailingAssistantPrefill(messages)
	}
	respParams := responses.ResponseNewParams{
		Model: shared.ResponsesModel(model),
		Input: responses.ResponseNewParamsInputUnion{
			OfInputItemList: convertToResponsesInput(messages),
		},
	}

	applyResponsesParameters(&respParams, params)

	var respTools []responses.ToolUnionParam
	respTools = append(respTools, buildNativeMCPTools(mcpServers)...)

	for _, tool := range tools {
		var fnParams map[string]any
		if len(tool.Function.Parameters) > 0 {
			if err := json.Unmarshal(tool.Function.Parameters, &fnParams); err != nil {
				logging.Errorf(ctx, "llm.openai-responses", "[OpenAIProvider] Erro ao parsear parameters de %s: %v", tool.Function.Name, err)
				continue
			}
		}
		ft := responses.ToolParamOfFunction(tool.Function.Name, fnParams, false)
		if ft.OfFunction != nil {
			ft.OfFunction.Description = param.NewOpt(tool.Function.Description)
		}
		respTools = append(respTools, ft)
	}

	if len(respTools) > 0 {
		respParams.Tools = respTools
		toolChoice := responses.ToolChoiceOptionsAuto
		if choice, ok := toolChoiceFromContext(ctx); ok {
			if s, ok := choice.(string); ok {
				switch s {
				case "required":
					toolChoice = responses.ToolChoiceOptionsRequired
				case "none":
					toolChoice = responses.ToolChoiceOptionsNone
				default:
					toolChoice = responses.ToolChoiceOptionsAuto
				}
			}
		}
		respParams.ToolChoice = responses.ResponseNewParamsToolChoiceUnion{
			OfToolChoiceMode: param.NewOpt(toolChoice),
		}
	}

	if p.provider.Type == ProviderChatGPT {
		applyChatGPTParams(&respParams, messages)
	}
	return respParams
}

// O decoder SSE do SDK entrega blocos de comentário como eventos sem dados.
// Filtrar antes do Unmarshal mantém o mesmo stream e preserva erros em data:.
type responsesDataDecoder struct{ ssestream.Decoder }

func (d responsesDataDecoder) Next() bool {
	for d.Decoder.Next() {
		if len(d.Event().Data) > 0 {
			return true
		}
	}
	return false
}

// doStreamResponses executa streaming via Responses API.
// Trata eventos de texto, function calls locais e MCP (transparente/server-side).
func (p *OpenAIProvider) doStreamResponses(ctx context.Context, params responses.ResponseNewParams, handler StreamHandler, mcpServers []MCPServerConfig, chatParams ChatParams, dumpHandle *DebugDumpHandle) mcpStreamAttemptResult {
	// Watchdog de ociosidade: se o servidor parar de enviar sem fechar a
	// conexão, cancela a leitura e transforma em erro retryable (quando nada
	// foi emitido). Cada evento recebido reinicia a contagem.
	diagnostics := newStreamDiagnostics()
	watchCtx, wd := startStreamWatchdog(ctx, streamIdleTimeout(chatParams.ResponseTimeout, p.provider), func() { diagnostics.logTimeout(ctx) })
	watchCtx = context.WithValue(watchCtx, streamDiagnosticsKey{}, diagnostics)
	defer wd.Stop()

	var raw *http.Response
	// Mesma composição de opções de Responses.NewStreaming, em um slice da
	// tentativa. Client.Post não deve acrescentar opções ao cliente compartilhado.
	client := openai.Client{Options: append([]option.RequestOption{option.WithJSONSet("stream", true)}, p.streamClient.Responses.Options...)}
	requestErr := client.Post(watchCtx, "responses", params, &raw)
	decoder := ssestream.NewDecoder(raw)
	if decoder != nil {
		decoder = responsesDataDecoder{decoder}
	}
	stream := ssestream.NewStream[responses.ResponseStreamEventUnion](decoder, requestErr)
	defer func() { _ = stream.Close() }()

	completed := false
	var fullResponse strings.Builder
	var fullReasoning strings.Builder
	// Conteúdo visível, reasoning e eventos MCP impedem retries automáticos
	// posteriores porque já foram expostos ou executados nesta conversa.
	plainText := len(mcpServers) == 0
	var emittedNonRetryableEffect bool
	var nativeContractMismatch bool
	checkNativeContract := func(name string) string {
		if !nativeMCPLocalToolMismatch(params.Tools, mcpServers, name) {
			return ""
		}
		errText := fmt.Sprintf("MCP nativo incompatível: o provedor tentou executar a função local %q como MCP remoto", name)
		if !nativeContractMismatch {
			nativeContractMismatch = true
			chatParams.NativeMCPFallback.TriggerAfterResponse()
			if chatParams.OnNativeMCPUnsupported != nil {
				chatParams.OnNativeMCPUnsupported()
			}
			logging.Warnf(ctx, "llm.openai-responses", "%s; adapter solicitado sem repetir a resposta", errText)
		}
		return errText
	}
	var lastUsage Usage
	var lastUsageRaw any
	var lastModel string
	var finish FinishInfo
	var isThinking bool
	var thinkingBuffer strings.Builder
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
	offerContinuation := func() bool {
		return chatParams.OnTextInterrupted != nil && ctx.Err() == nil && fullResponse.Len() > 0 && fullReasoning.Len() == 0 && plainText && !isThinking && thinkingBuffer.Len() == 0 && !completed && finish.Reason == "" && chatParams.OnTextInterrupted()
	}
	reportCurrentDiagnostics := func() {
		model := lastModel
		if model == "" {
			model = chatParams.Model
		}
		currentFinish := finishInfoWithDiagnostics(
			finish, p.provider, model, int(params.MaxOutputTokens.Value), fullResponse.Len(),
		)
		reportUsage(handler, lastUsage)
		ReportFinishReason(handler, currentFinish)
	}

	activeMCPCalls := make(map[string]*pendingMCPCall) // keyed by item_id
	reportError := func(message string) {
		// OnError captura o resultado do handler. Conclusões já observadas
		// precisam entrar nesse snapshot antes do erro terminal.
		flushPendingCompletedMCPCalls(activeMCPCalls, handler)
		handler.OnError(message)
	}
	failChatGPT := func(code string) {
		finishThinking()
		reportCurrentDiagnostics()
		markErrorNotRetryable(handler)
		reportError(code)
	}

	cancelStream := func() {
		if p.provider.Type == ProviderChatGPT {
			failChatGPT("chatgpt_request_cancelled")
		} else {
			finishThinking()
		}
	}

	type pendingFuncCall struct {
		ID   string
		Name string
		Args strings.Builder
	}
	activeFuncCalls := make(map[string]*pendingFuncCall) // keyed by item_id
	var finishedToolCalls []ToolCall

	// mcpFailureLogged garante ERRO único por falha de mcp_call, keyed por
	// item_id. Uma falha nativa chega por dois eventos (response.mcp_call.failed
	// + response.output_item.done, em ordem que varia entre proxies); sem essa
	// guarda, cada falha rendia dois ERROs no provider.
	mcpFailureLogged := make(map[string]bool)

	var eventCount int

responseEvents:
	for {
		diagnostics.setPhase("waiting_event", "", wd)
		if !stream.Next() {
			break
		}
		wd.Kick()
		if ctx.Err() != nil {
			cancelStream()
			return mcpStreamAttemptResult{done: true}
		}
		if wd.TimedOut() {
			if offerContinuation() {
				return mcpStreamAttemptResult{done: true}
			}
			if !emittedNonRetryableEffect {
				reportCurrentDiagnostics()
				return mcpStreamAttemptResult{retry: true}
			}
			finishThinking()
			reportCurrentDiagnostics()
			markErrorNotRetryable(handler)
			reportError(streamIdleErrorMessage)
			return mcpStreamAttemptResult{done: true}
		}
		event := stream.Current()
		diagnostics.setPhase("processing_event", event.Type, wd)
		eventCount++
		if plainText {
			switch event.Type {
			case "response.created", "response.in_progress", "response.output_text.delta", "response.output_text.done":
			case "response.output_item.added":
				plainText = event.AsResponseOutputItemAdded().Item.Type == "message"
			case "response.output_item.done":
				plainText = event.AsResponseOutputItemDone().Item.Type == "message"
			case "response.content_part.added":
				plainText = event.AsResponseContentPartAdded().Part.Type == "output_text"
			case "response.content_part.done":
				plainText = event.AsResponseContentPartDone().Part.Type == "output_text"
			default:
				plainText = false
			}
		}

		switch event.Type {
		case "response.created":
			ev := event.AsResponseCreated()
			if string(ev.Response.Model) != "" {
				lastModel = string(ev.Response.Model)
			}

		case "response.in_progress":
			// Response is being processed, nothing to do

		case "response.output_text.delta":
			ev := event.AsResponseOutputTextDelta()
			if ev.Delta != "" {
				reasoningLength := fullReasoning.Len()
				content := processThinkingTags(ev.Delta, &isThinking, &thinkingBuffer, func(text string) {
					fullReasoning.WriteString(text)
					handler.OnThinking(text)
				})
				if fullReasoning.Len() > reasoningLength {
					chatParams.Compatibility.MarkNonRetryableEffect()
					emittedNonRetryableEffect = true
				}
				if content != "" {
					select {
					case <-ctx.Done():
						cancelStream()
						return mcpStreamAttemptResult{done: true}
					default:
					}
					if wd.TimedOut() {
						if offerContinuation() {
							return mcpStreamAttemptResult{done: true}
						}
						if !emittedNonRetryableEffect {
							reportCurrentDiagnostics()
							return mcpStreamAttemptResult{retry: true}
						}
						finishThinking()
						reportCurrentDiagnostics()
						markErrorNotRetryable(handler)
						reportError(streamIdleErrorMessage)
						return mcpStreamAttemptResult{done: true}
					}
					fullResponse.WriteString(content)
					emittedNonRetryableEffect = true
					chatParams.Compatibility.MarkNonRetryableEffect()
					handler.OnChunk(content)
				}
			}

		case "response.output_text.done":
			// Final text for an output item, already accumulated via deltas

		case "response.reasoning_summary_text.delta":
			ev := event.AsResponseReasoningSummaryTextDelta()
			if ev.Delta != "" {
				if ctx.Err() != nil {
					cancelStream()
					return mcpStreamAttemptResult{done: true}
				}
				if wd.TimedOut() {
					if offerContinuation() {
						return mcpStreamAttemptResult{done: true}
					}
					if !emittedNonRetryableEffect {
						reportCurrentDiagnostics()
						return mcpStreamAttemptResult{retry: true}
					}
					finishThinking()
					reportCurrentDiagnostics()
					markErrorNotRetryable(handler)
					reportError(streamIdleErrorMessage)
					return mcpStreamAttemptResult{done: true}
				}
				fullReasoning.WriteString(ev.Delta)
				chatParams.Compatibility.MarkNonRetryableEffect()
				emittedNonRetryableEffect = true
				handler.OnThinking(ev.Delta)
				if ctx.Err() != nil {
					cancelStream()
					return mcpStreamAttemptResult{done: true}
				}
			}

		case "response.reasoning_summary_text.done",
			"response.reasoning_summary_part.added",
			"response.reasoning_summary_part.done":
			// Reasoning summary lifecycle events, content already handled via deltas

		case "response.output_item.added":
			ev := event.AsResponseOutputItemAdded()
			switch ev.Item.Type {
			case "function_call":
				activeFuncCalls[ev.Item.ID] = &pendingFuncCall{
					ID:   ev.Item.CallID,
					Name: ev.Item.Name,
				}
			case "mcp_call":
				mc := &pendingMCPCall{
					ID:            ev.Item.ID,
					Name:          ev.Item.Name,
					ServerLabel:   ev.Item.ServerLabel,
					ContractError: checkNativeContract(ev.Item.Name),
				}
				activeMCPCalls[ev.Item.ID] = mc
				emittedNonRetryableEffect = true
				chatParams.Compatibility.MarkNonRetryableEffect()
				handler.OnMCPToolEvent(MCPToolEvent{
					ID:          mc.ID,
					Name:        mc.Name,
					ServerLabel: mc.ServerLabel,
					IsCompleted: false,
				})
			}

		case "response.output_item.done":
			ev := event.AsResponseOutputItemDone()
			if ev.Item.Type == "mcp_call" {
				contractError := checkNativeContract(ev.Item.Name)
				if ev.Item.Error == "" {
					ev.Item.Error = contractError
				}
				mc, ok := activeMCPCalls[ev.Item.ID]
				if ev.Item.Error == "" && ok {
					ev.Item.Error = mc.ContractError
				}
				args := ""
				if ok {
					args = mc.Args.String()
				}
				if args == "" {
					args = ev.Item.Arguments
				}
				emittedNonRetryableEffect = true
				chatParams.Compatibility.MarkNonRetryableEffect()
				// O output item de um mcp_call carrega o motivo real da falha em
				// Error (além de server_label/name/output). Este é o ERRO único e
				// correlacionado (conv/turn/user) da falha; response.mcp_call.failed
				// apenas a sinaliza sem texto. Se aquele evento chegou antes mas o
				// output item veio sem texto de erro, emitimos aqui o fallback.
				if strings.TrimSpace(ev.Item.Error) != "" {
					logging.Errorf(ctx, "llm.openai-responses", "[OpenAIProvider] MCP native call FAILED: %s",
						mcpFailureLogFields(ev.Item.ServerLabel, ev.Item.Name, ev.Item.Error))
					mcpFailureLogged[ev.Item.ID] = true
				} else if ok && mc.Failed && !mcpFailureLogged[ev.Item.ID] {
					logging.Errorf(ctx, "llm.openai-responses", "[OpenAIProvider] MCP call FAILED: itemID=%s server=%q tool=%q",
						ev.Item.ID, ev.Item.ServerLabel, ev.Item.Name)
					mcpFailureLogged[ev.Item.ID] = true
				}
				handler.OnMCPToolEvent(MCPToolEvent{
					ID:          ev.Item.ID,
					Name:        ev.Item.Name,
					ServerLabel: ev.Item.ServerLabel,
					Arguments:   args,
					Output:      ev.Item.Output,
					Error:       ev.Item.Error,
					IsCompleted: true,
				})
				delete(activeMCPCalls, ev.Item.ID)
			}

		case "response.content_part.added",
			"response.content_part.done":
			// Content part lifecycle events

		case "response.function_call_arguments.delta":
			ev := event.AsResponseFunctionCallArgumentsDelta()
			if fc, ok := activeFuncCalls[ev.ItemID]; ok {
				fc.Args.WriteString(ev.Delta)
			}

		case "response.function_call_arguments.done":
			ev := event.AsResponseFunctionCallArgumentsDone()
			if fc, ok := activeFuncCalls[ev.ItemID]; ok {
				finishedToolCalls = append(finishedToolCalls, ToolCall{
					ID:   fc.ID,
					Type: "function",
					Function: FunctionCall{
						Name: fc.Name,
						// The done event carries the finalized arguments, not another delta.
						Arguments: ev.Arguments,
					},
				})
				delete(activeFuncCalls, ev.ItemID)
			}

		case "response.mcp_call_arguments.delta":
			ev := event.AsResponseMcpCallArgumentsDelta()
			if mc, ok := activeMCPCalls[ev.ItemID]; ok {
				mc.Args.WriteString(ev.Delta)
			}

		case "response.mcp_call_arguments.done":
			ev := event.AsResponseMcpCallArgumentsDone()
			if mc, ok := activeMCPCalls[ev.ItemID]; ok {
				mc.Args.Reset()
				mc.Args.WriteString(ev.Arguments)
			}

		case "response.mcp_call.in_progress":
			// Server-side execution in progress, tracking handled via output_item events

		case "response.mcp_call.completed":
			// A finalização canônica (com output/args) ocorre em
			// response.output_item.done. Porém alguns endpoints/proxies não emitem
			// esse output_item.done para itens mcp_call — só este evento, que NÃO
			// carrega output nem arguments. Marcamos o item como concluído e, ao
			// fim do stream, um fallback emite a conclusão para itens que nunca
			// receberam output_item.done (senão a tool sumiria do histórico).
			if ev := event.AsResponseMcpCallCompleted(); ev.ItemID != "" {
				if mc, ok := activeMCPCalls[ev.ItemID]; ok {
					mc.Completed = true
				}
			}

		case "response.mcp_call.failed":
			ev := event.AsResponseMcpCallFailed()
			// O evento .failed traz só o itemID; server_label/name vivem no item
			// pendente. NÃO logamos ERRO aqui para evitar a duplicidade que
			// aparecia junto de "MCP native call FAILED": marcamos a falha e o ERRO
			// único e correlacionado sai em response.output_item.done (com o texto
			// do erro). Se o item já foi finalizado/removido (output_item.done com
			// erro já logou), o log foi feito; caso contrário, emitimos o fallback.
			fallbackServer := ""
			toolName := ""
			if mc, ok := activeMCPCalls[ev.ItemID]; ok {
				fallbackServer = mc.ServerLabel
				toolName = mc.Name
				mc.Failed = true
				logging.Debugf(ctx, "llm.openai-responses", "[OpenAIProvider] MCP call failed (aguardando detalhe): itemID=%s server=%q tool=%q",
					ev.ItemID, fallbackServer, toolName)
			} else if !mcpFailureLogged[ev.ItemID] {
				logging.Errorf(ctx, "llm.openai-responses", "[OpenAIProvider] MCP call FAILED: itemID=%s server=%q tool=%q",
					ev.ItemID, fallbackServer, toolName)
				mcpFailureLogged[ev.ItemID] = true
			}
			if failure := inferMCPFailure(MCPFailureStageCall, "", ev.RawJSON(), fallbackServer, mcpServers); failure != nil && !emittedNonRetryableEffect {
				reportCurrentDiagnostics()
				return mcpStreamAttemptResult{mcpFailure: failure}
			}

		case "response.mcp_list_tools.in_progress":
			logging.Debugf(ctx, "llm.openai-responses", "[OpenAIProvider] MCP listing tools (server-side)")
		case "response.mcp_list_tools.completed":
			logging.Debugf(ctx, "llm.openai-responses", "[OpenAIProvider] MCP tool listing done (server-side)")
		case "response.mcp_list_tools.failed":
			ev := event.AsResponseMcpListToolsFailed()
			failure := inferMCPFailure(MCPFailureStageListTools, "", ev.RawJSON(), "", mcpServers)
			logging.Errorf(ctx, "llm.openai-responses", "[OpenAIProvider] MCP tool listing FAILED (server-side)")
			if failure != nil && !emittedNonRetryableEffect {
				reportCurrentDiagnostics()
				return mcpStreamAttemptResult{mcpFailure: failure}
			}

		case "response.completed":
			completed = true
			ev := event.AsResponseCompleted()
			// "response.completed" é o tipo do evento, não um finish_reason
			// informado pelo provider. Preserve a ausência no motivo bruto.
			finish = FinishInfo{Reason: FinishReasonStop}
			usageRaw := ev.Response.Usage.RawJSON()
			if openAIUsageReported(usageRaw,
				int(ev.Response.Usage.InputTokens), int(ev.Response.Usage.OutputTokens), int(ev.Response.Usage.TotalTokens)) {
				lastUsageRaw = rawJSONDump(usageRaw)
				lastUsage = UsageFromOpenAIResponses(
					int(ev.Response.Usage.InputTokens),
					int(ev.Response.Usage.OutputTokens),
					int(ev.Response.Usage.TotalTokens),
					int(ev.Response.Usage.InputTokensDetails.CachedTokens),
					ev.Response.Usage.RawJSON(),
				)
			}
			if string(ev.Response.Model) != "" {
				lastModel = string(ev.Response.Model)
			}
			logging.Debugf(ctx, "llm.openai-responses", "[OpenAIProvider] Stream completed: %d events, response=%d bytes, toolCalls=%d, model=%s",
				eventCount, fullResponse.Len(), len(finishedToolCalls), lastModel)

			if p.provider.Type == ProviderChatGPT {
				break responseEvents
			}

		case "response.incomplete":
			if p.provider.Type == ProviderChatGPT {
				failChatGPT("chatgpt_response_incomplete")
				return mcpStreamAttemptResult{done: true}
			}
			ev := event.AsResponseIncomplete()
			finish = normalizeOpenAIResponsesFinishReason(ev.Response.IncompleteDetails.Reason)
			usageRaw := ev.Response.Usage.RawJSON()
			if openAIUsageReported(usageRaw,
				int(ev.Response.Usage.InputTokens), int(ev.Response.Usage.OutputTokens), int(ev.Response.Usage.TotalTokens)) {
				lastUsageRaw = rawJSONDump(usageRaw)
				lastUsage = UsageFromOpenAIResponses(
					int(ev.Response.Usage.InputTokens),
					int(ev.Response.Usage.OutputTokens),
					int(ev.Response.Usage.TotalTokens),
					int(ev.Response.Usage.InputTokensDetails.CachedTokens),
					ev.Response.Usage.RawJSON(),
				)
			}
			if string(ev.Response.Model) != "" {
				lastModel = string(ev.Response.Model)
			}
			logging.Infof(ctx, "llm.openai-responses", "[OpenAIProvider] Stream incompleto: reason=%s, events=%d, toolCalls=%d",
				ev.Response.IncompleteDetails.Reason, eventCount, len(finishedToolCalls))

		case "response.failed":
			ev := event.AsResponseFailed()
			if p.provider.Type == ProviderChatGPT {
				code := chatGPTFailure(ctx, string(ev.Response.Error.Code))
				diagnosticProvider := &ProviderConfig{APIFormat: APIFormatOpenAIResponses, ErrorFamily: ProviderErrorFamilyOpenAI}
				diagnostic := recognizeResponsesFailure(diagnosticProvider, ev.Response.Error.RawJSON())
				if diagnostic == nil {
					diagnostic = &ProviderError{Category: ProviderErrorUnrecognized}
				}
				logging.Warnf(ctx, "llm.chatgpt", "chatgpt_diagnostic stage=response_failed class=%s category=%s code=%s type=%s events=%d response_bytes=%d finished_tool_calls=%d", code, diagnostic.Category, diagnostic.Code, diagnostic.Type, eventCount, fullResponse.Len(), len(finishedToolCalls))
				failChatGPT(code)
				return mcpStreamAttemptResult{done: true}
			}
			errMsg := "erro na Responses API"
			if ev.Response.Error.Message != "" {
				errMsg = ev.Response.Error.Message
			}
			providerError := recognizeResponsesFailure(p.provider, ev.Response.Error.RawJSON())
			if providerError == nil {
				providerError = &ProviderError{Category: ProviderErrorUnrecognized, Recognizer: "provider-error:openai:responses:v1"}
			}
			diagnosticError := providerError.SanitizedForSentField(openAIResponsesProviderErrorParamWasSent(params, *providerError))
			logging.Errorf(ctx, "llm.openai-responses", "provider API error signature=%s category=%s status=%d code=%s type=%s param=%s", diagnosticError.Recognizer, diagnosticError.Category, diagnosticError.StatusCode, diagnosticError.Code, diagnosticError.Type, diagnosticError.Param)
			if len(mcpServers) > 0 && !emittedNonRetryableEffect && looksLikeNativeMCPUnsupported(errMsg) {
				return mcpStreamAttemptResult{nativeMCPUnsupported: true}
			}
			if !emittedNonRetryableEffect && looksLikePromptCacheHintUnsupported(errMsg) {
				return mcpStreamAttemptResult{promptCacheHintUnsupported: true}
			}
			if failure := inferMCPFailure(MCPFailureStageHandshake, errMsg, ev.RawJSON(), "", mcpServers); failure != nil && !emittedNonRetryableEffect {
				reportCurrentDiagnostics()
				return mcpStreamAttemptResult{mcpFailure: failure}
			}
			if providerError != nil && providerError.Category == ProviderErrorUnsupportedParameter && providerError.Field != "" {
				if !emittedNonRetryableEffect && fullReasoning.Len() == 0 && len(activeFuncCalls) == 0 && len(finishedToolCalls) == 0 && chatParams.Compatibility != nil &&
					openAIResponsesFieldWasSent(params, providerError.Field) &&
					chatParams.Compatibility.LearnAndClaimRetry(ctx, llmcapabilities.CapabilityResponses, providerError.Field, providerError.Recognizer) {
					return mcpStreamAttemptResult{compatibilityRetry: true, compatibilityError: providerError.DisplayMessage()}
				}
				markErrorNotRetryable(handler)
				reportCurrentDiagnostics()
				reportError(providerError.DisplayMessage())
				return mcpStreamAttemptResult{done: true}
			}
			if !emittedNonRetryableEffect && looksLikeTokenRateLimit(errMsg) {
				finishThinking()
				reportCurrentDiagnostics()
				markErrorNotRetryable(handler)
				reportError(streamTokenRateLimitError)
				return mcpStreamAttemptResult{done: true}
			}
			if !emittedNonRetryableEffect && providerError != nil && providerError.Category == ProviderErrorInvalidValue {
				finishThinking()
				reportCurrentDiagnostics()
				markErrorNotRetryable(handler)
				reportError(providerError.DisplayMessage())
				return mcpStreamAttemptResult{done: true}
			}
			if !emittedNonRetryableEffect && isRetryableError(errMsg, *providerError) {
				reportCurrentDiagnostics()
				return mcpStreamAttemptResult{retry: true}
			}
			finishThinking()
			reportCurrentDiagnostics()
			if emittedNonRetryableEffect {
				markErrorNotRetryable(handler)
			}
			if providerError != nil {
				reportError(providerError.DisplayMessage())
			} else {
				reportError(errMsg)
			}
			return mcpStreamAttemptResult{done: true}

		default:
			logging.Errorf(ctx, "llm.openai-responses", "[OpenAIProvider] Unhandled event type: %s", diagnosticEventType(event.Type))
		}
	}

	wd.Stop()
	if err := stream.Err(); err != nil && (p.provider.Type != ProviderChatGPT || !completed) {
		if partialReadFailure(err) && offerContinuation() {
			return mcpStreamAttemptResult{done: true}
		}
		if p.provider.Type == ProviderChatGPT {
			if ctx.Err() == nil && wd.TimedOut() {
				if offerContinuation() {
					return mcpStreamAttemptResult{done: true}
				}
				failChatGPT(streamIdleErrorMessage)
				return mcpStreamAttemptResult{done: true}
			}
			failChatGPT(chatGPTTransportFailure(ctx, err))
			return mcpStreamAttemptResult{done: true}
		}
		errStr := err.Error()
		providerError, recognizedProviderError := RecognizeProviderError(p.provider, err)
		if !recognizedProviderError {
			providerError = ProviderErrorDiagnostic(p.provider, err)
		}
		diagnosticError := providerError.SanitizedForSentField(openAIResponsesFieldWasSent(params, providerError.Field))

		// Classifica o diagnóstico sem remover servidores da requisição.
		mcpHandshakeFailure := inferMCPFailure(MCPFailureStageHandshake, errStr, "", "", mcpServers)
		if recognizedProviderError {
			logging.Errorf(ctx, "llm.openai-responses", "provider API error signature=%s category=%s status=%d code=%s type=%s param=%s", diagnosticError.Recognizer, diagnosticError.Category, diagnosticError.StatusCode, diagnosticError.Code, diagnosticError.Type, diagnosticError.Param)
		} else {
			logging.Errorf(ctx, "llm.openai-responses", "provider Responses stream error signature=%s category=%s", diagnosticError.Recognizer, diagnosticError.Category)
		}

		// Cancelamento do usuário (contexto pai): nunca retentar.
		if ctx.Err() != nil {
			cancelStream()
			reportCurrentDiagnostics()
			reportError("Streaming cancelado: " + ctx.Err().Error())
			return mcpStreamAttemptResult{done: true}
		}

		// Watchdog de ociosidade estourou. Sem conteúdo emitido, a tentativa
		// é descartável; com conteúdo já entregue, repetir duplicaria a resposta.
		if wd.TimedOut() {
			if offerContinuation() {
				return mcpStreamAttemptResult{done: true}
			}
			if !emittedNonRetryableEffect {
				reportCurrentDiagnostics()
				return mcpStreamAttemptResult{retry: true}
			}
			finishThinking()
			reportCurrentDiagnostics()
			markErrorNotRetryable(handler)
			reportError(streamIdleErrorMessage)
			return mcpStreamAttemptResult{done: true}
		}

		if len(mcpServers) > 0 && !emittedNonRetryableEffect && looksLikeNativeMCPUnsupported(errStr) {
			return mcpStreamAttemptResult{nativeMCPUnsupported: true}
		}
		if !emittedNonRetryableEffect && looksLikePromptCacheHintUnsupported(errStr) {
			return mcpStreamAttemptResult{promptCacheHintUnsupported: true}
		}
		if mcpHandshakeFailure != nil && !emittedNonRetryableEffect {
			reportCurrentDiagnostics()
			return mcpStreamAttemptResult{mcpFailure: mcpHandshakeFailure}
		}
		if !emittedNonRetryableEffect && looksLikeTokenRateLimit(errStr) {
			finishThinking()
			reportCurrentDiagnostics()
			markErrorNotRetryable(handler)
			reportError(streamTokenRateLimitError)
			return mcpStreamAttemptResult{done: true}
		}
		if !emittedNonRetryableEffect && recognizedProviderError && providerError.Category == ProviderErrorInvalidValue {
			finishThinking()
			reportCurrentDiagnostics()
			markErrorNotRetryable(handler)
			reportError(providerError.DisplayMessage())
			return mcpStreamAttemptResult{done: true}
		}
		if !emittedNonRetryableEffect && retrySDKStreamHTTPError(p.provider, err, providerError, handler) {
			reportCurrentDiagnostics()
			return mcpStreamAttemptResult{retry: true, retryAfter: streamRetryAfter(err)}
		}
		if recognizedProviderError && providerError.Category == ProviderErrorUnsupportedParameter && providerError.Field != "" {
			if !emittedNonRetryableEffect && fullReasoning.Len() == 0 && len(activeFuncCalls) == 0 && len(finishedToolCalls) == 0 && chatParams.Compatibility != nil &&
				openAIResponsesCompatibilityFieldWasSent(params, providerError) &&
				chatParams.Compatibility.LearnAndClaimRetry(ctx, llmcapabilities.CapabilityResponses, providerError.Field, providerError.Recognizer) {
				return mcpStreamAttemptResult{compatibilityRetry: true, compatibilityError: providerError.DisplayMessage()}
			}
			markErrorNotRetryable(handler)
		}
		finishThinking()
		reportCurrentDiagnostics()
		if emittedNonRetryableEffect || (recognizedProviderError && providerError.Category == ProviderErrorUnsupportedParameter) {
			markErrorNotRetryable(handler)
		}
		reportError(providerError.DisplayMessage())
		return mcpStreamAttemptResult{done: true}
	}

	if p.provider.Type == ProviderChatGPT && !completed {
		if offerContinuation() {
			return mcpStreamAttemptResult{done: true}
		}
		failChatGPT("chatgpt_stream_interrupted")
		return mcpStreamAttemptResult{done: true}
	}

	// Guarda de corrida: o watchdog pode estourar exatamente quando o
	// servidor fecha a conexão, deixando stream.Err() == nil com resposta
	// truncada. Parar e aguardar o watchdog fecha a janela entre consultar
	// TimedOut e entregar OnDone.
	if wd.TimedOut() && (p.provider.Type != ProviderChatGPT || !completed) {
		if offerContinuation() {
			return mcpStreamAttemptResult{done: true}
		}
		logging.Logger(ctx, "llm.openai-responses").ErrorContext(
			ctx,
			"stream encerrou junto com timeout de inatividade",
			"partial_bytes", fullResponse.Len(),
		)
		if !emittedNonRetryableEffect {
			reportCurrentDiagnostics()
			return mcpStreamAttemptResult{retry: true}
		}
		finishThinking()
		reportCurrentDiagnostics()
		markErrorNotRetryable(handler)
		reportError(streamIdleErrorMessage)
		return mcpStreamAttemptResult{done: true}
	}

	logging.Infof(ctx, "llm.openai-responses", "[OpenAIProvider] Stream loop ended: %d events, response=%d bytes, reasoning=%d bytes, toolCalls=%d",
		eventCount, fullResponse.Len(), fullReasoning.Len(), len(finishedToolCalls))

	// Fallback de conclusão de MCP nativo para itens que receberam
	// response.mcp_call.completed mas não response.output_item.done. Após o loop,
	// emittedNonRetryableEffect já não é mais lido (servia para gatear
	// fallback/falha durante o stream), então não o reatribuímos aqui.
	emittedNonRetryableEffect = flushPendingCompletedMCPCalls(activeMCPCalls, handler) ||
		emittedNonRetryableEffect

	// Fallback de log para falhas cujo response.output_item.done nunca chegou
	// (só houve response.mcp_call.failed). Sem ele, o ERRO — que deixamos de
	// emitir no evento .failed para não duplicar — se perderia. Ordenado para
	// tornar o log determinístico.
	if len(activeMCPCalls) > 0 {
		failedItemIDs := make([]string, 0, len(activeMCPCalls))
		for itemID, mc := range activeMCPCalls {
			if mc != nil && mc.Failed && !mcpFailureLogged[itemID] {
				failedItemIDs = append(failedItemIDs, itemID)
			}
		}
		sort.Strings(failedItemIDs)
		for _, itemID := range failedItemIDs {
			mc := activeMCPCalls[itemID]
			logging.Errorf(ctx, "llm.openai-responses", "[OpenAIProvider] MCP call FAILED: itemID=%s server=%q tool=%q",
				mc.ID, mc.ServerLabel, mc.Name)
			mcpFailureLogged[itemID] = true
		}
	}

	if isThinking && thinkingBuffer.Len() > 0 {
		select {
		case <-ctx.Done():
			cancelStream()
			return mcpStreamAttemptResult{done: true}
		default:
		}
		thinkingBuffer.Reset()
		isThinking = false
	}
	if finish.Reason == FinishReasonMaxTokens && len(activeFuncCalls) > 0 {
		itemIDs := make([]string, 0, len(activeFuncCalls))
		for itemID := range activeFuncCalls {
			itemIDs = append(itemIDs, itemID)
		}
		sort.Strings(itemIDs)
		for _, itemID := range itemIDs {
			call := activeFuncCalls[itemID]
			finishedToolCalls = append(finishedToolCalls, ToolCall{
				ID:   call.ID,
				Type: "function",
				Function: FunctionCall{
					Name:      call.Name,
					Arguments: call.Args.String(),
				},
			})
		}
	}
	finish = finishInfoWithToolCalls(finish, len(finishedToolCalls))
	diagnosticModel := lastModel
	if diagnosticModel == "" {
		diagnosticModel = chatParams.Model
	}
	lastModel = diagnosticModel
	finish = finishInfoWithDiagnostics(finish, p.provider, diagnosticModel, int(params.MaxOutputTokens.Value), fullResponse.Len())
	reportUsage(handler, lastUsage)
	if finish.Reason == "" && len(finishedToolCalls) == 0 && (fullResponse.Len() > 0 || len(activeMCPCalls) > 0) {
		finishThinking()
	} else if finish.Reason == "" && len(finishedToolCalls) == 0 {
		discardThinking()
	} else {
		finishThinking()
	}
	select {
	case <-ctx.Done():
		cancelStream()
		return mcpStreamAttemptResult{done: true}
	default:
	}
	ReportFinishReason(handler, finish)
	if p.provider.Type == ProviderChatGPT && ctx.Err() != nil {
		cancelStream()
		return mcpStreamAttemptResult{done: true}
	}

	if finish.Reason == "" && len(finishedToolCalls) == 0 {
		if offerContinuation() {
			return mcpStreamAttemptResult{done: true}
		}
		if emittedNonRetryableEffect {
			markErrorNotRetryable(handler)
		}
		reportError("streaming_interrupted")
		return mcpStreamAttemptResult{done: true}
	}

	if len(finishedToolCalls) > 0 {
		chatParams.Compatibility.MarkNonRetryableEffect()
		dumpLLMResponse(dumpHandle, chatParams, map[string]any{
			"content":    fullResponse.String(),
			"reasoning":  fullReasoning.String(),
			"tool_calls": finishedToolCalls,
			"usage":      lastUsage,
			"usage_raw":  lastUsageRaw,
			"model":      lastModel,
		})
		handler.OnToolCalls(finishedToolCalls, fullResponse.String(), lastUsage, lastModel)
		return mcpStreamAttemptResult{done: true}
	}

	dumpLLMResponse(dumpHandle, chatParams, map[string]any{
		"content":   fullResponse.String(),
		"reasoning": fullReasoning.String(),
		"usage":     lastUsage,
		"usage_raw": lastUsageRaw,
		"model":     lastModel,
	})
	handler.OnDone(fullResponse.String(), lastUsage, lastModel)
	return mcpStreamAttemptResult{done: true}
}

func rawJSONDump(raw string) any {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil
	}
	if !json.Valid([]byte(raw)) {
		return raw
	}
	return json.RawMessage(raw)
}

func recognizeResponsesFailure(provider *ProviderConfig, raw string) *ProviderError {
	var envelope struct {
		Code    string `json:"code"`
		Type    string `json:"type"`
		Param   string `json:"param"`
		Message string `json:"message"`
		Status  int    `json:"status"`
	}
	if json.Unmarshal([]byte(raw), &envelope) != nil || provider == nil {
		return nil
	}
	result, ok := recognizeOpenAIError(provider, envelope.Status, envelope.Code, envelope.Type, envelope.Param, envelope.Message)
	if !ok {
		return nil
	}
	return &result
}

func openAIResponsesFieldWasSent(params responses.ResponseNewParams, field llmcapabilities.FieldKey) bool {
	switch field {
	case llmcapabilities.FieldMaxOutputTokens:
		return params.MaxOutputTokens.Valid()
	case llmcapabilities.FieldTemperature:
		return params.Temperature.Valid()
	case llmcapabilities.FieldTopP:
		return params.TopP.Valid()
	case llmcapabilities.FieldReasoningEffort:
		return params.Reasoning.Effort != ""
	default:
		return false
	}
}

func openAIResponsesProviderErrorParamWasSent(params responses.ResponseNewParams, providerError ProviderError) bool {
	if providerError.Field == llmcapabilities.FieldMaxOutputTokens && providerError.Param != "max_output_tokens" {
		return false
	}
	return openAIResponsesFieldWasSent(params, providerError.Field)
}

func openAIResponsesCompatibilityFieldWasSent(params responses.ResponseNewParams, providerError ProviderError) bool {
	return openAIResponsesProviderErrorParamWasSent(params, providerError)
}

func applyResponsesParameters(respParams *responses.ResponseNewParams, params ChatParams) {
	if params.Temperature != nil && !params.Compatibility.IsUnsupported(llmcapabilities.CapabilityResponses, llmcapabilities.FieldTemperature) {
		respParams.Temperature = param.NewOpt(*params.Temperature)
	}
	if params.MaxTokens != nil && !params.Compatibility.IsUnsupported(llmcapabilities.CapabilityResponses, llmcapabilities.FieldMaxOutputTokens) {
		respParams.MaxOutputTokens = param.NewOpt(int64(*params.MaxTokens))
	}
	if params.TopP != nil && !params.Compatibility.IsUnsupported(llmcapabilities.CapabilityResponses, llmcapabilities.FieldTopP) {
		respParams.TopP = param.NewOpt(*params.TopP)
	}
	applyPromptCacheKeyToResponses(respParams, params)

	if params.Reasoning() != "" && params.Reasoning() != "off" {
		if !params.Compatibility.IsUnsupported(llmcapabilities.CapabilityResponses, llmcapabilities.FieldReasoningEffort) {
			respParams.Reasoning = shared.ReasoningParam{
				Effort:  shared.ReasoningEffort(params.Reasoning()),
				Summary: shared.ReasoningSummaryAuto,
			}
		}
	}

}
