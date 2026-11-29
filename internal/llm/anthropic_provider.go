package llm

import (
	"assistente/internal/logging"
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"time"

	"assistente/internal/credentials"
	"assistente/internal/llmcatalog"

	"github.com/anthropics/anthropic-sdk-go"
	anthropicoption "github.com/anthropics/anthropic-sdk-go/option"
	anthropicparam "github.com/anthropics/anthropic-sdk-go/packages/param"
)

func validAnthropicBetaToolParameters(raw []byte) bool {
	var schema anthropic.BetaToolInputSchemaParam
	return json.Unmarshal(raw, &schema) == nil
}

// AnthropicProvider implementa ChatProvider usando a SDK anthropic-sdk-go.
type AnthropicProvider struct {
	client *anthropic.Client
	// streamClient usa http.Client sem Timeout global, com timeouts
	// granulares de conexÃ£o/cabeÃ§alho (ver PR #585). O teto do stream Ã© o
	// contexto (cancelamento do usuÃ¡rio + watchdog de ociosidade).
	streamClient  *anthropic.Client
	provider      *ProviderConfig
	mcpServers    []MCPServerConfig // MCP servers HTTP para native connector
	betaAttemptFn func(context.Context, anthropic.BetaMessageNewParams, StreamHandler, []MCPServerConfig, int) mcpStreamAttemptResult
}

// NewAnthropicProvider cria um provider Anthropic com a SDK oficial.
func NewAnthropicProvider(provider *ProviderConfig, credMgr *credentials.Manager) *AnthropicProvider {
	httpClient := newHTTPClientForProvider(provider, credMgr)
	streamHTTPClient := newStreamingHTTPClientForProvider(provider, credMgr)

	opts := []anthropicoption.RequestOption{
		anthropicoption.WithHTTPClient(httpClient),
	}
	streamOpts := []anthropicoption.RequestOption{
		anthropicoption.WithMaxRetries(0),
		anthropicoption.WithHTTPClient(streamHTTPClient),
	}
	if providerUsesPlaceholderAPIKey(provider) {
		opts = append(opts, anthropicoption.WithAPIKey("managed-by-credential-transport"))
	} else {
		opts = append(opts, anthropicoption.WithAPIKey(""))
	}
	if providerUsesPlaceholderAPIKey(provider) {
		streamOpts = append(streamOpts, anthropicoption.WithAPIKey("managed-by-credential-transport"))
	} else {
		streamOpts = append(streamOpts, anthropicoption.WithAPIKey(""))
	}

	if provider.BaseURL != "" {
		baseURL := strings.TrimSuffix(provider.BaseURL, "/") + "/"
		opts = append(opts, anthropicoption.WithBaseURL(baseURL))
		streamOpts = append(streamOpts, anthropicoption.WithBaseURL(baseURL))
	}

	client := anthropic.NewClient(opts...)
	streamClient := anthropic.NewClient(streamOpts...)

	return &AnthropicProvider{
		client:       &client,
		streamClient: &streamClient,
		provider:     provider,
	}
}

// NativeMCPCapable: a Anthropic suporta MCP nativo via Beta Messages API.
func (p *AnthropicProvider) NativeMCPCapable() bool {
	return true
}

func (p *AnthropicProvider) WithMCPServers(servers []MCPServerConfig) ChatProvider {
	if len(servers) == 0 {
		return p
	}
	return &AnthropicProvider{
		client:        p.client,
		streamClient:  p.streamClient,
		provider:      p.provider,
		mcpServers:    servers,
		betaAttemptFn: p.betaAttemptFn,
	}
}

func (p *AnthropicProvider) SendChat(ctx context.Context, messages []Message, params ChatParams) (string, error) {
	if params.MaxTokens == nil || *params.MaxTokens < 1 {
		return "", &llmcatalog.ParameterValueError{Field: "max_output_tokens", Code: "required"}
	}
	model := ResolveModel(p.provider, params.Model)
	if model == "" {
		return "", fmt.Errorf("nenhum modelo especificado e nenhum modelo padrÃ£o configurado")
	}
	params.ExplicitCacheControl = params.ExplicitCacheControl && SupportsExplicitCacheControl(p.provider)

	maxTokens := int64(params.OutputTokenLimit())

	system, anthropicMsgs := convertToAnthropicMessages(messages, params.ExplicitCacheControl)

	sdkParams := anthropic.MessageNewParams{
		Model:     anthropic.Model(model),
		Messages:  anthropicMsgs,
		MaxTokens: maxTokens,
	}
	if len(system) > 0 {
		sdkParams.System = system
	}
	if params.Temperature != nil {
		sdkParams.Temperature = anthropicparam.NewOpt(*params.Temperature)
	}

	if params.TopP != nil {
		sdkParams.TopP = anthropicparam.NewOpt(*params.TopP)
	}

	msg, err := p.client.Messages.New(ctx, sdkParams)
	if err != nil {
		providerError, recognized := RecognizeProviderError(p.provider, err)
		if !recognized {
			providerError = ProviderErrorDiagnostic(p.provider, err)
		}
		logging.Errorf(ctx, "llm.anthropic-provider", "provider API error signature=%s category=%s status=%d type=%s", providerError.Recognizer, providerError.Category, providerError.StatusCode, providerError.Type)
		return "", fmt.Errorf("erro ao enviar mensagem: %s", providerError.DisplayMessage())
	}

	var sb strings.Builder
	for _, block := range msg.Content {
		if block.Type == "text" {
			sb.WriteString(block.Text)
		}
	}
	return sb.String(), nil
}

func (p *AnthropicProvider) GetModels(ctx context.Context) (models []string, retErr error) {
	defer func() {
		if r := recover(); r != nil {
			logging.Errorf(ctx, "llm.anthropic-provider", "[AnthropicProvider] PANIC no SDK Models.List: %v", r)
			retErr = fmt.Errorf("panic no SDK: %v", r)
		}
	}()

	page, err := p.client.Models.List(ctx, anthropic.ModelListParams{})
	if err != nil {
		return nil, fmt.Errorf("erro ao listar modelos: %w", err)
	}
	if page == nil {
		return nil, fmt.Errorf("resposta vazia do servidor ao listar modelos")
	}

	for _, m := range page.Data {
		models = append(models, m.ID)
	}

	sort.Strings(models)
	return models, nil
}

func (p *AnthropicProvider) SimpleChat(ctx context.Context, model, systemPrompt, userMessage string) (string, error) {
	msgs := []Message{
		{Role: "system", Content: systemPrompt},
		{Role: "user", Content: userMessage},
	}
	// Internal short completions have their own explicit budget. This is not a
	// model default and is never applied to a user's profile or normal turn.
	budget := 4096
	return p.SendChat(ctx, msgs, ChatParams{Model: model, MaxTokens: &budget})
}

func (p *AnthropicProvider) StreamChat(ctx context.Context, messages []Message, params ChatParams, handler StreamHandler, tools ...ToolDefinition) {
	if params.MaxTokens == nil || *params.MaxTokens < 1 {
		handler.OnError((&llmcatalog.ParameterValueError{Field: "max_output_tokens", Code: "required"}).Error())
		return
	}
	model := ResolveModel(p.provider, params.Model)
	if model == "" {
		handler.OnError("Nenhum modelo especificado e nenhum modelo padrÃ£o configurado")
		return
	}
	params.ExplicitCacheControl = params.ExplicitCacheControl && SupportsExplicitCacheControl(p.provider)

	maxTokens := int64(params.OutputTokenLimit())

	system, anthropicMsgs := convertToAnthropicMessages(messages, params.ExplicitCacheControl)

	// Se hÃ¡ MCP servers configurados, usa Beta Messages API com MCP connector
	if len(p.mcpServers) > 0 {
		p.streamChatWithMCP(ctx, model, maxTokens, system, anthropicMsgs, params, handler, tools...)
		return
	}

	sdkParams := anthropic.MessageNewParams{
		Model:     anthropic.Model(model),
		Messages:  anthropicMsgs,
		MaxTokens: maxTokens,
	}

	if len(system) > 0 {
		sdkParams.System = system
	}

	if params.Temperature != nil {
		sdkParams.Temperature = anthropicparam.NewOpt(*params.Temperature)
	}

	if params.TopP != nil {
		sdkParams.TopP = anthropicparam.NewOpt(*params.TopP)
	}

	if len(tools) > 0 {
		sdkParams.Tools = convertAnthropicTools(tools, params.ExplicitCacheControl)
		toolChoice := "auto"
		if choice, ok := toolChoiceFromContext(ctx); ok {
			if s, ok := choice.(string); ok {
				toolChoice = s
			}
		}
		sdkParams.ToolChoice = makeAnthropicToolChoice(toolChoice)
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

		result := p.doStream(ctx, sdkParams, handler, params)
		if result.done {
			return
		}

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
}

// streamChatWithMCP usa a Beta Messages API com MCP connector nativo.
// MCP servers HTTP sÃ£o passados diretamente ao Anthropic, que faz a comunicaÃ§Ã£o server-side.
// Tools locais (function calling) continuam funcionando normalmente junto com MCP.
func (p *AnthropicProvider) streamChatWithMCP(
	ctx context.Context,
	model string,
	maxTokens int64,
	system []anthropic.TextBlockParam,
	msgs []anthropic.MessageParam,
	params ChatParams,
	handler StreamHandler,
	tools ...ToolDefinition,
) {
	currentServers := cloneMCPServers(p.mcpServers)
	logging.Infof(ctx, "llm.anthropic-provider", "[AnthropicProvider] MCP nativo: %d servers, %d tools locais", len(currentServers), len(tools))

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

		betaParams := p.buildBetaMCPParams(ctx, model, maxTokens, system, msgs, params, currentServers, tools...)
		attemptFn := p.betaAttemptFn
		if attemptFn == nil {
			attemptFn = p.doStreamBeta
		}
		logging.Debugf(ctx, "llm.anthropic-provider", "[AnthropicProvider] tools da tentativa %d: locais=%v MCP=%v", attempt, toolDefinitionNames(tools, validAnthropicBetaToolParameters), mcpServerToolNames(currentServers))
		result := attemptFn(ctx, betaParams, handler, currentServers, params.ResponseTimeout)
		if result.done {
			return
		}
		if result.nativeMCPUnsupported {
			// Modelo/endpoint rejeitou MCP nativo: dispara o auto-ajuste persistido do
			// perfil (nilâ†’false) e degrada nativoâ†’adapter.
			logging.Infof(ctx, "llm.anthropic-provider", "[MCP-DEGRADE] attempt=%d provider=anthropic action=native_to_adapter reason=model_rejects_native_mcp servers=%d", attempt, len(currentServers))
			if params.OnNativeMCPUnsupported != nil {
				params.OnNativeMCPUnsupported()
			}
			if params.NativeMCPFallback != nil {
				// O caller (loop agÃªntico) re-tenta o MESMO turno em modo adapter, com
				// as bridge tools presentes. Aborta sem emitir done/erro.
				resetStreamAttempt(handler)
				params.NativeMCPFallback.Trigger()
				return
			}
			markErrorNotRetryable(handler)
			handler.OnError(formatMCPFailureUserMessage("MCP", MCPFailureStageHandshake))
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

func (p *AnthropicProvider) buildBetaMCPParams(
	ctx context.Context,
	model string,
	maxTokens int64,
	system []anthropic.TextBlockParam,
	msgs []anthropic.MessageParam,
	params ChatParams,
	mcpServers []MCPServerConfig,
	tools ...ToolDefinition,
) anthropic.BetaMessageNewParams {
	betaParams := anthropic.BetaMessageNewParams{
		Model:     anthropic.Model(model),
		Messages:  convertToBetaMessages(msgs),
		MaxTokens: maxTokens,
		Betas:     []anthropic.AnthropicBeta{"mcp-client-2025-11-20"},
	}

	if len(system) > 0 {
		betaSystem := make([]anthropic.BetaTextBlockParam, len(system))
		for i, s := range system {
			betaSystem[i] = anthropic.BetaTextBlockParam{Text: s.Text}
			if s.CacheControl.Type != "" {
				betaSystem[i].CacheControl = anthropic.BetaCacheControlEphemeralParam{
					Type: "ephemeral",
					TTL:  anthropic.BetaCacheControlEphemeralTTL(s.CacheControl.TTL),
				}
			}
		}
		betaParams.System = betaSystem
	}
	if params.Temperature != nil {
		betaParams.Temperature = anthropicparam.NewOpt(*params.Temperature)
	}
	if params.TopP != nil {
		betaParams.TopP = anthropicparam.NewOpt(*params.TopP)
	}

	for _, srv := range mcpServers {
		mcpDef := anthropic.BetaRequestMCPServerURLDefinitionParam{
			Name: srv.Name,
			URL:  srv.URL,
		}
		if srv.AuthToken != "" {
			mcpDef.AuthorizationToken = anthropicparam.NewOpt(srv.AuthToken)
		}
		betaParams.MCPServers = append(betaParams.MCPServers, mcpDef)
		logging.Infof(ctx, "llm.anthropic-provider", "[AnthropicProvider] MCP native server: name=%q url=%q hasAuth=%v allowedTools=%d",
			srv.Name, srv.URL, srv.AuthToken != "", len(srv.AllowedTools))
	}

	var betaTools []anthropic.BetaToolUnionParam
	for _, srv := range mcpServers {
		toolset := anthropic.BetaMCPToolsetParam{
			MCPServerName: srv.Name,
		}
		if len(srv.AllowedTools) > 0 {
			toolset.DefaultConfig = anthropic.BetaMCPToolDefaultConfigParam{
				Enabled: anthropicparam.NewOpt(false),
			}
			toolset.Configs = make(map[string]anthropic.BetaMCPToolConfigParam, len(srv.AllowedTools))
			for _, name := range srv.AllowedTools {
				toolset.Configs[name] = anthropic.BetaMCPToolConfigParam{
					Enabled: anthropicparam.NewOpt(true),
				}
			}
		}
		betaTools = append(betaTools, anthropic.BetaToolUnionParam{OfMCPToolset: &toolset})
	}

	if len(tools) > 0 {
		for _, tool := range tools {
			var schema anthropic.BetaToolInputSchemaParam
			if len(tool.Function.Parameters) > 0 {
				if err := json.Unmarshal(tool.Function.Parameters, &schema); err != nil {
					logging.Errorf(ctx, "llm.anthropic-provider", "[AnthropicProvider] Erro ao parsear parameters de %s: %v", tool.Function.Name, err)
					continue
				}
			}
			betaTools = append(betaTools, anthropic.BetaToolUnionParam{
				OfTool: &anthropic.BetaToolParam{
					Name:        tool.Function.Name,
					Description: anthropicparam.NewOpt(tool.Function.Description),
					InputSchema: schema,
				},
			})
		}

		toolChoice := "auto"
		if choice, ok := toolChoiceFromContext(ctx); ok {
			if s, ok := choice.(string); ok {
				toolChoice = s
			}
		}
		betaParams.ToolChoice = makeBetaAnthropicToolChoice(toolChoice)
	}

	if params.ExplicitCacheControl {
		applyBetaAnthropicToolCacheControl(betaTools)
	}
	betaParams.Tools = betaTools
	return betaParams
}

// doStreamBeta executa streaming via Beta Messages API (MCP connector).
// Eventos de MCP (mcp_tool_use, mcp_tool_result) sÃ£o transparentes â€” o Anthropic
// executa as tool calls MCP server-side. Tool calls locais (tool_use) continuam
// sendo reportadas via OnToolCalls para execuÃ§Ã£o local.
func (p *AnthropicProvider) doStreamBeta(ctx context.Context, params anthropic.BetaMessageNewParams, handler StreamHandler, mcpServers []MCPServerConfig, profileTimeout int) mcpStreamAttemptResult {
	// Watchdog de ociosidade (ver stream_watchdog.go): servidor que para de
	// enviar sem fechar a conexão não pode prender a leitura até o timeout.
	watchCtx, wd := startStreamWatchdog(ctx, streamIdleTimeout(profileTimeout, p.provider), nil)
	defer wd.Stop()

	stream := p.streamClient.Beta.Messages.NewStreaming(watchCtx, params)

	var fullResponse strings.Builder
	var fullReasoning strings.Builder
	var emittedNonRetryableEffect bool
	var lastUsage Usage
	var lastModel string

	type pendingToolCall struct {
		ID       string
		Name     string
		ArgsJSON strings.Builder
	}
	activeToolCalls := make(map[int64]*pendingToolCall)
	var finishedToolCalls []ToolCall
	var stopReason string

	type mcpToolInfo struct {
		ID         string
		Name       string
		ServerName string
		ArgsJSON   string
	}
	activeMCPTools := make(map[string]*mcpToolInfo) // keyed by tool use ID
	reportCurrentDiagnostics := func() {
		model := lastModel
		if model == "" {
			model = string(params.Model)
		}
		currentFinish := finishInfoWithToolCalls(normalizeAnthropicFinishReason(stopReason), len(finishedToolCalls))
		currentFinish = finishInfoWithDiagnostics(
			currentFinish, p.provider, model, int(params.MaxTokens), fullResponse.Len(),
		)
		reportUsage(handler, lastUsage)
		ReportFinishReason(handler, currentFinish)
	}

	for stream.Next() {
		wd.Kick()
		if ctx.Err() != nil {
			if fullReasoning.Len() > 0 {
				handler.OnThinkingDone(fullReasoning.String())
			}
			return mcpStreamAttemptResult{done: true}
		}
		if wd.TimedOut() {
			if !emittedNonRetryableEffect {
				reportCurrentDiagnostics()
				return mcpStreamAttemptResult{retry: true}
			}
			reportCurrentDiagnostics()
			markErrorNotRetryable(handler)
			handler.OnError(streamIdleErrorMessage)
			return mcpStreamAttemptResult{done: true}
		}
		event := stream.Current()

		switch event.Type {
		case "message_start":
			if event.Message.Model != "" {
				lastModel = string(event.Message.Model)
			}
			if event.Message.Usage.InputTokens > 0 || event.Message.Usage.CacheCreationInputTokens > 0 || event.Message.Usage.CacheReadInputTokens > 0 {
				lastUsage = mergeAnthropicStreamingUsage(
					lastUsage,
					int(event.Message.Usage.InputTokens),
					0,
					int(event.Message.Usage.CacheCreationInputTokens),
					int(event.Message.Usage.CacheReadInputTokens),
					false,
				)
			}

		case "content_block_start":
			cb := event.ContentBlock
			switch cb.Type {
			case "text":
				// streamed via deltas
			case "thinking":
				// streamed via deltas
			case "tool_use":
				activeToolCalls[event.Index] = &pendingToolCall{
					ID:   cb.ID,
					Name: cb.Name,
				}
			case "mcp_tool_use":
				mcpBlock := cb.AsMCPToolUse()
				argsStr := ""
				if mcpBlock.Input != nil {
					if b, err := json.Marshal(mcpBlock.Input); err == nil {
						argsStr = string(b)
					}
				}
				activeMCPTools[mcpBlock.ID] = &mcpToolInfo{
					ID:         mcpBlock.ID,
					Name:       mcpBlock.Name,
					ServerName: mcpBlock.ServerName,
					ArgsJSON:   argsStr,
				}
				emittedNonRetryableEffect = true
				handler.OnMCPToolEvent(MCPToolEvent{
					ID:          mcpBlock.ID,
					Name:        mcpBlock.Name,
					ServerLabel: mcpBlock.ServerName,
					Arguments:   argsStr,
					IsCompleted: false,
				})
			case "mcp_tool_result":
				mcpResult := cb.AsMCPToolResult()
				output := mcpResult.Content.RawJSON()
				toolName := ""
				serverName := ""
				if info, ok := activeMCPTools[mcpResult.ToolUseID]; ok {
					toolName = info.Name
					serverName = info.ServerName
					delete(activeMCPTools, mcpResult.ToolUseID)
				}
				errMsg := ""
				if mcpResult.IsError {
					errMsg = output
					// ERRO único e correlacionado da falha MCP nativa (paridade
					// com o provider Responses). O handler do agent apenas emite
					// os eventos estruturados para o frontend e loga em Debug.
					logging.Errorf(ctx, "llm.anthropic-provider", "[AnthropicProvider] MCP native call FAILED: %s",
						mcpFailureLogFields(serverName, toolName, errMsg))
				}
				emittedNonRetryableEffect = true
				handler.OnMCPToolEvent(MCPToolEvent{
					ID:          mcpResult.ToolUseID,
					Name:        toolName,
					ServerLabel: serverName,
					Output:      output,
					Error:       errMsg,
					IsCompleted: true,
				})
			}

		case "content_block_delta":
			delta := event.Delta
			switch delta.Type {
			case "text_delta":
				if delta.Text != "" {
					if ctx.Err() != nil {
						if fullReasoning.Len() > 0 {
							handler.OnThinkingDone(fullReasoning.String())
						}
						return mcpStreamAttemptResult{done: true}
					}
					if wd.TimedOut() {
						if !emittedNonRetryableEffect {
							reportCurrentDiagnostics()
							return mcpStreamAttemptResult{retry: true}
						}
						reportCurrentDiagnostics()
						markErrorNotRetryable(handler)
						handler.OnError(streamIdleErrorMessage)
						return mcpStreamAttemptResult{done: true}
					}
					fullResponse.WriteString(delta.Text)
					emittedNonRetryableEffect = true
					handler.OnChunk(delta.Text)
				}
			case "thinking_delta":
				if delta.Thinking != "" {
					if ctx.Err() != nil {
						if fullReasoning.Len() > 0 {
							handler.OnThinkingDone(fullReasoning.String())
						}
						return mcpStreamAttemptResult{done: true}
					}
					if wd.TimedOut() {
						if !emittedNonRetryableEffect {
							reportCurrentDiagnostics()
							return mcpStreamAttemptResult{retry: true}
						}
						reportCurrentDiagnostics()
						markErrorNotRetryable(handler)
						handler.OnError(streamIdleErrorMessage)
						return mcpStreamAttemptResult{done: true}
					}
					fullReasoning.WriteString(delta.Thinking)
					handler.OnThinking(delta.Thinking)
					if ctx.Err() != nil {
						handler.OnThinkingDone(fullReasoning.String())
						return mcpStreamAttemptResult{done: true}
					}
				}
			case "input_json_delta":
				if tc, ok := activeToolCalls[event.Index]; ok {
					tc.ArgsJSON.WriteString(delta.PartialJSON)
				}
			}

		case "content_block_stop":
			if tc, ok := activeToolCalls[event.Index]; ok {
				finishedToolCalls = append(finishedToolCalls, ToolCall{
					ID:   tc.ID,
					Type: "function",
					Function: FunctionCall{
						Name:      tc.Name,
						Arguments: tc.ArgsJSON.String(),
					},
				})
				delete(activeToolCalls, event.Index)
			}

		case "message_delta":
			if string(event.Delta.StopReason) != "" {
				stopReason = string(event.Delta.StopReason)
			}
			outputReported := event.Usage.OutputTokens > 0 || event.Usage.JSON.OutputTokens.Valid()
			if outputReported {
				lastUsage = mergeAnthropicStreamingUsage(
					lastUsage,
					int(event.Usage.InputTokens),
					int(event.Usage.OutputTokens),
					int(event.Usage.CacheCreationInputTokens),
					int(event.Usage.CacheReadInputTokens),
					true,
				)
			}
		}
	}

	wd.Stop()
	if err := stream.Err(); err != nil {
		errStr := err.Error()
		providerError, recognizedProviderError := RecognizeProviderError(p.provider, err)
		if !recognizedProviderError {
			providerError = ProviderErrorDiagnostic(p.provider, err)
		}
		if recognizedProviderError {
			logging.Errorf(ctx, "llm.anthropic-provider", "provider API error signature=%s category=%s status=%d type=%s", providerError.Recognizer, providerError.Category, providerError.StatusCode, providerError.Type)
		} else {
			logging.Errorf(ctx, "llm.anthropic-provider", "provider beta stream error signature=%s category=%s", providerError.Recognizer, providerError.Category)
		}

		// Cancelamento do usuário (contexto pai): nunca retentar.
		if ctx.Err() != nil {
			if fullReasoning.Len() > 0 {
				handler.OnThinkingDone(fullReasoning.String())
			}
			reportCurrentDiagnostics()
			handler.OnError("Streaming cancelado: " + ctx.Err().Error())
			return mcpStreamAttemptResult{done: true}
		}

		// Watchdog de ociosidade estourou. Sem conteúdo emitido, a tentativa
		// é descartável; com conteúdo já entregue, repetir duplicaria a resposta.
		if wd.TimedOut() {
			if !emittedNonRetryableEffect {
				reportCurrentDiagnostics()
				return mcpStreamAttemptResult{retry: true}
			}
			reportCurrentDiagnostics()
			markErrorNotRetryable(handler)
			handler.OnError(streamIdleErrorMessage)
			return mcpStreamAttemptResult{done: true}
		}

		if len(mcpServers) > 0 && !emittedNonRetryableEffect && looksLikeNativeMCPUnsupported(errStr) {
			return mcpStreamAttemptResult{nativeMCPUnsupported: true}
		}
		if failure := inferMCPFailure(MCPFailureStageHandshake, errStr, "", "", mcpServers); failure != nil && !emittedNonRetryableEffect {
			reportCurrentDiagnostics()
			return mcpStreamAttemptResult{mcpFailure: failure}
		}
		if !emittedNonRetryableEffect && retrySDKStreamHTTPError(p.provider, err, providerError, handler) {
			reportCurrentDiagnostics()
			return mcpStreamAttemptResult{retry: true, retryAfter: streamRetryAfter(err)}
		}
		reportCurrentDiagnostics()
		if emittedNonRetryableEffect {
			markErrorNotRetryable(handler)
		}
		handler.OnError(providerError.DisplayMessage())
		return mcpStreamAttemptResult{done: true}
	}

	// Guarda de corrida: o watchdog pode estourar exatamente quando o
	// servidor fecha a conexão, deixando stream.Err() == nil com resposta
	// truncada. Nesse caso não há conclusão válida a entregar.
	if wd.TimedOut() {
		logging.Errorf(ctx, "llm.anthropic-provider", "[AnthropicProvider] Beta stream encerrou junto com timeout de inatividade: %d bytes parciais", fullResponse.Len())
		if !emittedNonRetryableEffect {
			reportCurrentDiagnostics()
			return mcpStreamAttemptResult{retry: true}
		}
		reportCurrentDiagnostics()
		markErrorNotRetryable(handler)
		handler.OnError(streamIdleErrorMessage)
		return mcpStreamAttemptResult{done: true}
	}
	if ctx.Err() != nil {
		if fullReasoning.Len() > 0 {
			handler.OnThinkingDone(fullReasoning.String())
		}
		return mcpStreamAttemptResult{done: true}
	}

	if fullReasoning.Len() > 0 {
		handler.OnThinkingDone(fullReasoning.String())
	}
	finish := normalizeAnthropicFinishReason(stopReason)
	if finish.Reason == FinishReasonMaxTokens && len(activeToolCalls) > 0 {
		indexes := make([]int64, 0, len(activeToolCalls))
		for index := range activeToolCalls {
			indexes = append(indexes, index)
		}
		sort.Slice(indexes, func(i, j int) bool { return indexes[i] < indexes[j] })
		for _, index := range indexes {
			call := activeToolCalls[index]
			finishedToolCalls = append(finishedToolCalls, ToolCall{
				ID:   call.ID,
				Type: "function",
				Function: FunctionCall{
					Name:      call.Name,
					Arguments: call.ArgsJSON.String(),
				},
			})
		}
	}
	finish = finishInfoWithToolCalls(finish, len(finishedToolCalls))
	diagnosticModel := lastModel
	if diagnosticModel == "" {
		diagnosticModel = string(params.Model)
	}
	lastModel = diagnosticModel
	finish = finishInfoWithDiagnostics(finish, p.provider, diagnosticModel, int(params.MaxTokens), fullResponse.Len())
	ReportFinishReason(handler, finish)

	if len(finishedToolCalls) > 0 {
		handler.OnToolCalls(finishedToolCalls, fullResponse.String(), lastUsage, lastModel)
		return mcpStreamAttemptResult{done: true}
	}

	handler.OnDone(fullResponse.String(), lastUsage, lastModel)
	return mcpStreamAttemptResult{done: true}
}

// convertToBetaMessages converte MessageParam regulares para BetaMessageParam.
func convertToBetaMessages(msgs []anthropic.MessageParam) []anthropic.BetaMessageParam {
	result := make([]anthropic.BetaMessageParam, len(msgs))
	for i, msg := range msgs {
		betaContent := make([]anthropic.BetaContentBlockParamUnion, len(msg.Content))
		for j, block := range msg.Content {
			data, _ := json.Marshal(block)
			var betaBlock anthropic.BetaContentBlockParamUnion
			_ = json.Unmarshal(data, &betaBlock)
			betaContent[j] = betaBlock
		}
		result[i] = anthropic.BetaMessageParam{
			Role:    anthropic.BetaMessageParamRole(msg.Role),
			Content: betaContent,
		}
	}
	return result
}

func makeBetaAnthropicToolChoice(choice string) anthropic.BetaToolChoiceUnionParam {
	switch choice {
	case "required":
		return anthropic.BetaToolChoiceUnionParam{
			OfAny: &anthropic.BetaToolChoiceAnyParam{},
		}
	case "none":
		return anthropic.BetaToolChoiceUnionParam{
			OfNone: &anthropic.BetaToolChoiceNoneParam{},
		}
	default:
		return anthropic.BetaToolChoiceUnionParam{
			OfAuto: &anthropic.BetaToolChoiceAutoParam{},
		}
	}
}

func (p *AnthropicProvider) doStream(ctx context.Context, params anthropic.MessageNewParams, handler StreamHandler, chatParams ChatParams) mcpStreamAttemptResult {
	// Watchdog de ociosidade (ver stream_watchdog.go): servidor que para de
	// enviar sem fechar a conexão não pode prender a leitura até o timeout.
	watchCtx, wd := startStreamWatchdog(ctx, streamIdleTimeout(chatParams.ResponseTimeout, p.provider), nil)
	defer wd.Stop()

	stream := p.streamClient.Messages.NewStreaming(watchCtx, params)

	var fullResponse strings.Builder
	var fullReasoning strings.Builder
	var emittedNonRetryableEffect bool
	var lastUsage Usage
	var lastModel string

	// Acumula tool calls por index (content_block_start â†’ content_block_delta â†’ content_block_stop)
	type pendingToolCall struct {
		ID       string
		Name     string
		ArgsJSON strings.Builder
	}
	activeToolCalls := make(map[int64]*pendingToolCall)
	var finishedToolCalls []ToolCall
	var stopReason string
	messageStopped := false
	plainText := true
	offerContinuation := func() bool {
		return chatParams.OnTextInterrupted != nil && ctx.Err() == nil && fullResponse.Len() > 0 && fullReasoning.Len() == 0 && plainText && !messageStopped && stopReason == "" && chatParams.OnTextInterrupted()
	}
	reportCurrentDiagnostics := func() {
		model := lastModel
		if model == "" {
			model = string(params.Model)
		}
		currentFinish := finishInfoWithToolCalls(normalizeAnthropicFinishReason(stopReason), len(finishedToolCalls))
		currentFinish = finishInfoWithDiagnostics(
			currentFinish, p.provider, model, int(params.MaxTokens), fullResponse.Len(),
		)
		reportUsage(handler, lastUsage)
		ReportFinishReason(handler, currentFinish)
	}

	for stream.Next() {
		wd.Kick()
		if ctx.Err() != nil {
			if fullReasoning.Len() > 0 {
				handler.OnThinkingDone(fullReasoning.String())
			}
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
			reportCurrentDiagnostics()
			markErrorNotRetryable(handler)
			handler.OnError(streamIdleErrorMessage)
			return mcpStreamAttemptResult{done: true}
		}
		event := stream.Current()

		switch event.Type {
		case "message_start":
			if event.Message.Model != "" {
				lastModel = string(event.Message.Model)
			}
			if event.Message.Usage.InputTokens > 0 || event.Message.Usage.CacheCreationInputTokens > 0 || event.Message.Usage.CacheReadInputTokens > 0 {
				lastUsage = mergeAnthropicStreamingUsage(
					lastUsage,
					int(event.Message.Usage.InputTokens),
					0,
					int(event.Message.Usage.CacheCreationInputTokens),
					int(event.Message.Usage.CacheReadInputTokens),
					false,
				)
			}

		case "content_block_start":
			cb := event.ContentBlock
			if cb.Type != "text" {
				plainText = false
			}
			switch cb.Type {
			case "text":
				// Texto vai ser streamed via deltas
			case "thinking":
				// Thinking vai ser streamed via deltas
			case "tool_use":
				activeToolCalls[event.Index] = &pendingToolCall{
					ID:   cb.ID,
					Name: cb.Name,
				}
			}

		case "content_block_delta":
			delta := event.Delta
			if delta.Type != "text_delta" {
				plainText = false
			}
			switch delta.Type {
			case "text_delta":
				if delta.Text != "" {
					if ctx.Err() != nil {
						if fullReasoning.Len() > 0 {
							handler.OnThinkingDone(fullReasoning.String())
						}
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
						reportCurrentDiagnostics()
						markErrorNotRetryable(handler)
						handler.OnError(streamIdleErrorMessage)
						return mcpStreamAttemptResult{done: true}
					}
					fullResponse.WriteString(delta.Text)
					emittedNonRetryableEffect = true
					handler.OnChunk(delta.Text)
				}
			case "thinking_delta":
				if delta.Thinking != "" {
					if ctx.Err() != nil {
						if fullReasoning.Len() > 0 {
							handler.OnThinkingDone(fullReasoning.String())
						}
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
						reportCurrentDiagnostics()
						markErrorNotRetryable(handler)
						handler.OnError(streamIdleErrorMessage)
						return mcpStreamAttemptResult{done: true}
					}
					fullReasoning.WriteString(delta.Thinking)
					handler.OnThinking(delta.Thinking)
					if ctx.Err() != nil {
						handler.OnThinkingDone(fullReasoning.String())
						return mcpStreamAttemptResult{done: true}
					}
				}
			case "input_json_delta":
				if tc, ok := activeToolCalls[event.Index]; ok {
					tc.ArgsJSON.WriteString(delta.PartialJSON)
				}
			}

		case "content_block_stop":
			if tc, ok := activeToolCalls[event.Index]; ok {
				finishedToolCalls = append(finishedToolCalls, ToolCall{
					ID:   tc.ID,
					Type: "function",
					Function: FunctionCall{
						Name:      tc.Name,
						Arguments: tc.ArgsJSON.String(),
					},
				})
				delete(activeToolCalls, event.Index)
			}

		case "message_stop":
			messageStopped = true
		case "message_delta":
			if string(event.Delta.StopReason) != "" {
				stopReason = string(event.Delta.StopReason)
			}
			outputReported := event.Usage.OutputTokens > 0 || event.Usage.JSON.OutputTokens.Valid()
			if outputReported {
				lastUsage = mergeAnthropicStreamingUsage(
					lastUsage,
					int(event.Usage.InputTokens),
					int(event.Usage.OutputTokens),
					int(event.Usage.CacheCreationInputTokens),
					int(event.Usage.CacheReadInputTokens),
					true,
				)
			}
		}
	}

	wd.Stop()
	if err := stream.Err(); err != nil {
		if partialReadFailure(err) && offerContinuation() {
			return mcpStreamAttemptResult{done: true}
		}
		providerError, recognizedProviderError := RecognizeProviderError(p.provider, err)
		if !recognizedProviderError {
			providerError = ProviderErrorDiagnostic(p.provider, err)
		}
		if recognizedProviderError {
			logging.Errorf(ctx, "llm.anthropic-provider", "provider API error signature=%s category=%s status=%d type=%s", providerError.Recognizer, providerError.Category, providerError.StatusCode, providerError.Type)
		} else {
			logging.Errorf(ctx, "llm.anthropic-provider", "provider stream error signature=%s category=%s", providerError.Recognizer, providerError.Category)
		}

		// Cancelamento do usuário (contexto pai): nunca retentar.
		if ctx.Err() != nil {
			if fullReasoning.Len() > 0 {
				handler.OnThinkingDone(fullReasoning.String())
			}
			reportCurrentDiagnostics()
			handler.OnError("Streaming cancelado: " + ctx.Err().Error())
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
			reportCurrentDiagnostics()
			markErrorNotRetryable(handler)
			handler.OnError(streamIdleErrorMessage)
			return mcpStreamAttemptResult{done: true}
		}

		if !emittedNonRetryableEffect && retrySDKStreamHTTPError(p.provider, err, providerError, handler) {
			reportCurrentDiagnostics()
			return mcpStreamAttemptResult{retry: true, retryAfter: streamRetryAfter(err)}
		}

		reportCurrentDiagnostics()
		if emittedNonRetryableEffect {
			markErrorNotRetryable(handler)
		}
		handler.OnError(providerError.DisplayMessage())
		return mcpStreamAttemptResult{done: true}
	}

	// Guarda de corrida: o watchdog pode estourar exatamente quando o
	// servidor fecha a conexão, deixando stream.Err() == nil com resposta
	// truncada. Nesse caso não há conclusão válida a entregar.
	if wd.TimedOut() {
		if offerContinuation() {
			return mcpStreamAttemptResult{done: true}
		}
		logging.Errorf(ctx, "llm.anthropic-provider", "[AnthropicProvider] Stream encerrou junto com timeout de inatividade: %d bytes parciais", fullResponse.Len())
		if !emittedNonRetryableEffect {
			reportCurrentDiagnostics()
			return mcpStreamAttemptResult{retry: true}
		}
		reportCurrentDiagnostics()
		markErrorNotRetryable(handler)
		handler.OnError(streamIdleErrorMessage)
		return mcpStreamAttemptResult{done: true}
	}
	if ctx.Err() != nil {
		if fullReasoning.Len() > 0 {
			handler.OnThinkingDone(fullReasoning.String())
		}
		return mcpStreamAttemptResult{done: true}
	}

	if fullReasoning.Len() > 0 {
		handler.OnThinkingDone(fullReasoning.String())
	}
	if !messageStopped && stopReason == "" && fullResponse.Len() > 0 {
		if !offerContinuation() {
			reportCurrentDiagnostics()
			markErrorNotRetryable(handler)
			handler.OnError("streaming_interrupted")
		}
		return mcpStreamAttemptResult{done: true}
	}
	finish := normalizeAnthropicFinishReason(stopReason)
	if finish.Reason == FinishReasonMaxTokens && len(activeToolCalls) > 0 {
		indexes := make([]int64, 0, len(activeToolCalls))
		for index := range activeToolCalls {
			indexes = append(indexes, index)
		}
		sort.Slice(indexes, func(i, j int) bool { return indexes[i] < indexes[j] })
		for _, index := range indexes {
			call := activeToolCalls[index]
			finishedToolCalls = append(finishedToolCalls, ToolCall{
				ID:   call.ID,
				Type: "function",
				Function: FunctionCall{
					Name:      call.Name,
					Arguments: call.ArgsJSON.String(),
				},
			})
		}
	}
	finish = finishInfoWithToolCalls(finish, len(finishedToolCalls))
	diagnosticModel := lastModel
	if diagnosticModel == "" {
		diagnosticModel = string(params.Model)
	}
	lastModel = diagnosticModel
	finish = finishInfoWithDiagnostics(finish, p.provider, diagnosticModel, int(params.MaxTokens), fullResponse.Len())
	ReportFinishReason(handler, finish)

	if len(finishedToolCalls) > 0 {
		handler.OnToolCalls(finishedToolCalls, fullResponse.String(), lastUsage, lastModel)
		return mcpStreamAttemptResult{done: true}
	}

	handler.OnDone(fullResponse.String(), lastUsage, lastModel)
	return mcpStreamAttemptResult{done: true}
}

// convertToAnthropicMessages converte mensagens internas para o formato Anthropic.
// Retorna o system prompt separado (Anthropic nÃ£o usa role "system" nas mensagens)
// e a lista de mensagens user/assistant com content blocks.
func convertToAnthropicMessages(msgs []Message, explicitCacheControl bool) ([]anthropic.TextBlockParam, []anthropic.MessageParam) {
	var system []anthropic.TextBlockParam
	var result []anthropic.MessageParam

	// Buffer para agrupar tool results consecutivos em uma Ãºnica mensagem user
	var pendingToolResults []anthropic.ContentBlockParamUnion

	flushToolResults := func() {
		if len(pendingToolResults) == 0 {
			return
		}
		result = append(result, anthropic.MessageParam{
			Role:    anthropic.MessageParamRoleUser,
			Content: pendingToolResults,
		})
		pendingToolResults = nil
	}

	for _, msg := range msgs {
		content := msg.GetContentAsString()

		switch msg.Role {
		case "system":
			system = append(system, anthropicSystemBlocks(msg, content, explicitCacheControl)...)

		case "user":
			flushToolResults()
			result = append(result, anthropic.NewUserMessage(
				anthropic.NewTextBlock(content),
			))

		case "assistant":
			flushToolResults()
			var blocks []anthropic.ContentBlockParamUnion
			if content != "" {
				blocks = append(blocks, anthropic.NewTextBlock(content))
			}
			for _, tc := range msg.ToolCalls {
				var input any
				if err := json.Unmarshal([]byte(tc.Function.Arguments), &input); err != nil {
					input = map[string]any{}
				}
				blocks = append(blocks, anthropic.NewToolUseBlock(tc.ID, input, tc.Function.Name))
			}
			if len(blocks) > 0 {
				result = append(result, anthropic.MessageParam{
					Role:    anthropic.MessageParamRoleAssistant,
					Content: blocks,
				})
			}

		case "tool":
			pendingToolResults = append(pendingToolResults,
				anthropic.NewToolResultBlock(msg.ToolCallID, content, false),
			)
		}
	}

	flushToolResults()

	return system, result
}

func anthropicSystemBlocks(msg Message, content string, explicitCacheControl bool) []anthropic.TextBlockParam {
	if content == "" {
		return nil
	}
	prefixLen := msg.SystemCacheControlPrefixLen
	if !explicitCacheControl || prefixLen <= 0 {
		return []anthropic.TextBlockParam{{Text: content}}
	}
	if prefixLen > len(content) {
		prefixLen = len(content)
	}
	prefix := content[:prefixLen]
	suffix := content[prefixLen:]
	if strings.TrimSpace(prefix) == "" {
		return []anthropic.TextBlockParam{{Text: content}}
	}
	block := anthropic.TextBlockParam{
		Text:         prefix,
		CacheControl: anthropic.NewCacheControlEphemeralParam(),
	}
	if suffix == "" {
		return []anthropic.TextBlockParam{block}
	}
	return []anthropic.TextBlockParam{block, anthropic.TextBlockParam{Text: suffix}}
}

// convertAnthropicTools converte definiÃ§Ãµes de ferramentas para o formato Anthropic.
func convertAnthropicTools(tools []ToolDefinition, explicitCacheControl bool) []anthropic.ToolUnionParam {
	result := make([]anthropic.ToolUnionParam, 0, len(tools))

	for _, tool := range tools {
		var schema anthropic.ToolInputSchemaParam
		if len(tool.Function.Parameters) > 0 {
			if err := json.Unmarshal(tool.Function.Parameters, &schema); err != nil {
				logging.Errorf(context.Background(), "llm.anthropic-provider", "[AnthropicProvider] Erro ao parsear parameters de %s: %v", tool.Function.Name, err)
				continue
			}
		}

		result = append(result, anthropic.ToolUnionParam{
			OfTool: &anthropic.ToolParam{
				Name:        tool.Function.Name,
				Description: anthropicparam.NewOpt(tool.Function.Description),
				InputSchema: schema,
			},
		})
	}
	if explicitCacheControl {
		applyAnthropicToolCacheControl(result)
	}

	return result
}

func applyAnthropicToolCacheControl(tools []anthropic.ToolUnionParam) {
	for i := len(tools) - 1; i >= 0; i-- {
		if cacheControl := tools[i].GetCacheControl(); cacheControl != nil {
			*cacheControl = anthropic.NewCacheControlEphemeralParam()
			return
		}
	}
}

func applyBetaAnthropicToolCacheControl(tools []anthropic.BetaToolUnionParam) {
	for i := len(tools) - 1; i >= 0; i-- {
		if cacheControl := tools[i].GetCacheControl(); cacheControl != nil {
			*cacheControl = anthropic.NewBetaCacheControlEphemeralParam()
			return
		}
	}
}

func makeAnthropicToolChoice(choice string) anthropic.ToolChoiceUnionParam {
	switch choice {
	case "required":
		return anthropic.ToolChoiceUnionParam{
			OfAny: &anthropic.ToolChoiceAnyParam{},
		}
	case "none":
		return anthropic.ToolChoiceUnionParam{
			OfNone: &anthropic.ToolChoiceNoneParam{},
		}
	default:
		return anthropic.ToolChoiceUnionParam{
			OfAuto: &anthropic.ToolChoiceAutoParam{},
		}
	}
}

var _ ChatProvider = (*AnthropicProvider)(nil)
