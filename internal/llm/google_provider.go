package llm

import (
	"assistente/internal/logging"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"sort"
	"strings"
	"time"

	"assistente/internal/credentials"

	"google.golang.org/genai"
)

// GoogleProvider implementa ChatProvider usando a SDK google.golang.org/genai.
type GoogleProvider struct {
	provider *ProviderConfig
	credMgr  *credentials.Manager
}

// NewGoogleProvider cria um provider Google Gemini com a SDK oficial.
// O client ÃƒÆ’Ã‚Â© criado sob demanda em cada chamada de StreamChat porque
// genai.NewClient requer context e pode falhar.
func NewGoogleProvider(provider *ProviderConfig, credMgr *credentials.Manager) *GoogleProvider {
	return &GoogleProvider{
		provider: provider,
		credMgr:  credMgr,
	}
}

// NativeMCPCapable: o SDK Gemini nÃƒÆ’Ã‚Â£o implementa passthrough de MCP nativo, entÃƒÆ’Ã‚Â£o
// nÃƒÆ’Ã‚Â£o ÃƒÆ’Ã‚Â© fisicamente capaz de emitir type:"mcp" ÃƒÂ¢Ã¢â€šÂ¬Ã¢â‚¬Â um override de perfil "true"
// nÃƒÆ’Ã‚Â£o tem como ser honrado e os MCP servers continuam via modo adapter.
func (p *GoogleProvider) NativeMCPCapable() bool {
	return false
}

func (p *GoogleProvider) WithMCPServers(_ []MCPServerConfig) ChatProvider {
	return p
}

// newStreamingClient cria o client Gemini para streaming: http.Client sem
// Timeout global (que cortava streams longos no meio), com timeouts
// granulares de conexÃƒÂ£o/cabeÃƒÂ§alho. O teto ÃƒÂ© o contexto da request.
func (p *GoogleProvider) newStreamingClient(ctx context.Context) (*genai.Client, *googleUsagePresenceTracker, error) {
	apiKey := ""
	if p.credMgr != nil && p.provider.CredentialPattern != "" {
		if auth, err := p.credMgr.GetByPatternWithContext(ctx, p.provider.CredentialPattern); err == nil && auth != nil && auth.Token != "" {
			apiKey = auth.Token
		}
	}

	tracker := &googleUsagePresenceTracker{}
	httpClient := newStreamingHTTPClientForProvider(p.provider, p.credMgr)
	// Gemini captura X-Goog-Api-Key na construção do SDK. Não cachear uma
	// segunda credencial bearer que não controla esse header.
	if ct, ok := httpClient.Transport.(*credentials.CredentialTransport); ok {
		ct.DisableCommandCache = true
	}
	transport := httpClient.Transport
	if transport == nil {
		transport = http.DefaultTransport
	}
	httpClient.Transport = googleUsagePresenceTransport{base: transport, tracker: tracker}
	cc := &genai.ClientConfig{
		APIKey:     apiKey,
		Backend:    genai.BackendGeminiAPI,
		HTTPClient: httpClient,
	}
	if u := strings.TrimSpace(p.provider.BaseURL); u != "" {
		cc.HTTPOptions.BaseURL = strings.TrimSuffix(u, "/")
	}

	client, err := genai.NewClient(ctx, cc)
	return client, tracker, err
}

type googleUsagePresenceTracker struct {
	line              []byte
	reasoningReported bool
	outputReported    bool
}

func (t *googleUsagePresenceTracker) reset() {
	t.line = t.line[:0]
	t.reasoningReported = false
	t.outputReported = false
}

func (t *googleUsagePresenceTracker) observe(chunk []byte) {
	for _, b := range chunk {
		if b != '\n' {
			t.line = append(t.line, b)
			continue
		}
		line := bytes.TrimSpace(t.line)
		t.line = t.line[:0]
		if !bytes.HasPrefix(line, []byte("data:")) {
			continue
		}
		rawBytes := bytes.TrimSpace(bytes.TrimPrefix(line, []byte("data:")))
		if !bytes.Contains(rawBytes, []byte(`"usageMetadata"`)) &&
			!bytes.Contains(rawBytes, []byte(`"usage_metadata"`)) {
			continue
		}
		raw := string(rawBytes)
		if jsonUsageHasAnyKey(raw, "thoughtsTokenCount", "thoughts_token_count") {
			t.reasoningReported = true
		}
		if jsonUsageHasAnyKey(raw, "candidatesTokenCount", "candidates_token_count") {
			t.outputReported = true
		}
	}
}

type googleUsagePresenceTransport struct {
	base    http.RoundTripper
	tracker *googleUsagePresenceTracker
}

func (t googleUsagePresenceTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	resp, err := t.base.RoundTrip(req)
	if err == nil && resp != nil && resp.Body != nil {
		resp.Body = &observingReadCloser{ReadCloser: resp.Body, observe: t.tracker.observe}
	}
	return resp, err
}

type observingReadCloser struct {
	io.ReadCloser
	observe func([]byte)
}

func (r *observingReadCloser) Read(p []byte) (int, error) {
	n, err := r.ReadCloser.Read(p)
	if n > 0 {
		r.observe(p[:n])
	}
	return n, err
}

func (p *GoogleProvider) newClient(ctx context.Context) (*genai.Client, error) {
	apiKey := ""
	if p.credMgr != nil && p.provider.CredentialPattern != "" {
		if auth, err := p.credMgr.GetByPatternWithContext(ctx, p.provider.CredentialPattern); err == nil && auth != nil && auth.Token != "" {
			apiKey = auth.Token
		}
	}

	cc := &genai.ClientConfig{
		APIKey:  apiKey,
		Backend: genai.BackendGeminiAPI,
		HTTPClient: &http.Client{
			CheckRedirect: credentials.SameOriginRedirect,
			Timeout:       providerTimeout(p.provider),
		},
	}
	if u := strings.TrimSpace(p.provider.BaseURL); u != "" {
		cc.HTTPOptions.BaseURL = strings.TrimSuffix(u, "/")
	}

	return genai.NewClient(ctx, cc)
}

func (p *GoogleProvider) SendChat(ctx context.Context, messages []Message, params ChatParams) (string, error) {
	model := ResolveModel(p.provider, params.Model)
	if model == "" {
		return "", fmt.Errorf("nenhum modelo especificado e nenhum modelo padrÃƒÆ’Ã‚Â£o configurado")
	}

	client, err := p.newClient(ctx)
	if err != nil {
		return "", fmt.Errorf("erro ao criar cliente Google: %w", err)
	}

	system, contents := convertToGoogleContents(messages)

	config := &genai.GenerateContentConfig{}
	if system != nil {
		config.SystemInstruction = system
	}
	if params.Temperature != nil {
		t := float32(*params.Temperature)
		config.Temperature = &t
	}
	if params.MaxTokens != nil {
		config.MaxOutputTokens = int32(*params.MaxTokens)
	}

	if params.TopP != nil {
		topP := float32(*params.TopP)
		config.TopP = &topP
	}

	resp, err := client.Models.GenerateContent(ctx, model, contents, config)
	if err != nil {
		providerError, recognized := RecognizeProviderError(p.provider, err)
		if !recognized {
			providerError = ProviderErrorDiagnostic(p.provider, err)
		}
		logging.Errorf(ctx, "llm.google-provider", "provider API error signature=%s category=%s status=%d", providerError.Recognizer, providerError.Category, providerError.StatusCode)
		return "", fmt.Errorf("erro ao enviar mensagem: %s", providerError.DisplayMessage())
	}
	if len(resp.Candidates) == 0 || resp.Candidates[0].Content == nil {
		return "", fmt.Errorf("nenhuma resposta recebida")
	}

	var sb strings.Builder
	for _, part := range resp.Candidates[0].Content.Parts {
		if part.Text != "" {
			sb.WriteString(part.Text)
		}
	}
	return sb.String(), nil
}

func (p *GoogleProvider) GetModels(ctx context.Context) (models []string, retErr error) {
	defer func() {
		if r := recover(); r != nil {
			logging.Errorf(ctx, "llm.google-provider", "[GoogleProvider] PANIC no SDK Models.List: %v", r)
			retErr = fmt.Errorf("panic no SDK: %v", r)
		}
	}()

	client, err := p.newClient(ctx)
	if err != nil {
		return nil, fmt.Errorf("erro ao criar cliente Google: %w", err)
	}

	page, err := client.Models.List(ctx, &genai.ListModelsConfig{})
	if err != nil {
		return nil, fmt.Errorf("erro ao listar modelos: %w", err)
	}

	for _, m := range page.Items {
		if m.Name != "" {
			models = append(models, strings.TrimPrefix(m.Name, "models/"))
		}
	}

	sort.Strings(models)
	return models, nil
}

func (p *GoogleProvider) SimpleChat(ctx context.Context, model, systemPrompt, userMessage string) (string, error) {
	msgs := []Message{
		{Role: "system", Content: systemPrompt},
		{Role: "user", Content: userMessage},
	}
	return p.SendChat(ctx, msgs, ChatParams{Model: model})
}

func (p *GoogleProvider) StreamChat(ctx context.Context, messages []Message, params ChatParams, handler StreamHandler, tools ...ToolDefinition) {
	model := ResolveModel(p.provider, params.Model)
	if model == "" {
		handler.OnError("Nenhum modelo especificado e nenhum modelo padrÃƒÆ’Ã‚Â£o configurado")
		return
	}

	client, usagePresence, err := p.newStreamingClient(ctx)
	if err != nil {
		handler.OnError("Erro ao criar cliente Google: " + err.Error())
		return
	}

	system, contents := convertToGoogleContents(messages)

	config := &genai.GenerateContentConfig{}

	if system != nil {
		config.SystemInstruction = system
	}

	if params.Temperature != nil {
		t := float32(*params.Temperature)
		config.Temperature = &t
	}

	if params.MaxTokens != nil {
		config.MaxOutputTokens = int32(*params.MaxTokens)
	}

	if params.TopP != nil {
		tp := float32(*params.TopP)
		config.TopP = &tp
	}

	if len(tools) > 0 {
		config.Tools = []*genai.Tool{convertGoogleTools(tools)}
		toolChoice := "auto"
		if choice, ok := toolChoiceFromContext(ctx); ok {
			if s, ok := choice.(string); ok {
				toolChoice = s
			}
		}
		config.ToolConfig = makeGoogleToolConfig(toolChoice)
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

		usagePresence.reset()
		done := p.doStream(ctx, client, usagePresence, model, contents, config, handler, params)
		if done {
			return
		}

		if budget.Retry() {
			// Visibilidade: nunca deixar a pessoa no silÃƒÂªncio do backoff.
			notifyTurnNotice(handler, TurnNotice{Kind: TurnNoticeStreamRetry, Count: attempt})
			resetStreamAttempt(handler)
			sleepWithJitter(ctx, bk)
			bk = nextBackoff(bk, maxBk)
			continue
		}

		discardStreamReasoning(handler)
		handler.OnError(streamRetriesExhaustedError)
		return
	}
}

func (p *GoogleProvider) doStream(ctx context.Context, client *genai.Client, usagePresence *googleUsagePresenceTracker, model string, contents []*genai.Content, config *genai.GenerateContentConfig, handler StreamHandler, chatParams ChatParams) bool {
	// Watchdog de ociosidade (ver stream_watchdog.go): servidor que para de
	// enviar sem fechar a conexÃƒÂ£o nÃƒÂ£o pode prender a leitura atÃƒÂ© o timeout.
	watchCtx, wd := startStreamWatchdog(ctx, streamIdleTimeout(chatParams.ResponseTimeout, p.provider), nil)
	defer wd.Stop()

	var fullResponse strings.Builder
	var fullReasoning strings.Builder
	var emittedNonRetryableEffect bool
	var lastUsage Usage
	var functionCalls []ToolCall
	var finish FinishInfo
	plainText := true
	offerContinuation := func() bool {
		return chatParams.OnTextInterrupted != nil && ctx.Err() == nil && fullResponse.Len() > 0 && fullReasoning.Len() == 0 && plainText && finish.Reason == "" && chatParams.OnTextInterrupted()
	}
	reportCurrentDiagnostics := func() {
		currentFinish := finishInfoWithToolCalls(finish, len(functionCalls))
		currentFinish = finishInfoWithDiagnostics(
			currentFinish, p.provider, model, int(config.MaxOutputTokens), fullResponse.Len(),
		)
		reportUsage(handler, lastUsage)
		ReportFinishReason(handler, currentFinish)
	}

	for resp, err := range client.Models.GenerateContentStream(watchCtx, model, contents, config) {
		wd.Kick()
		if ctx.Err() != nil {
			if fullReasoning.Len() > 0 {
				handler.OnThinkingDone(fullReasoning.String())
			}
			return true
		}
		if wd.TimedOut() {
			if offerContinuation() {
				return true
			}
			if !emittedNonRetryableEffect {
				reportCurrentDiagnostics()
				return false
			}
			reportCurrentDiagnostics()
			markErrorNotRetryable(handler)
			handler.OnError(streamIdleErrorMessage)
			return true
		}
		if err != nil {
			if partialReadFailure(err) && offerContinuation() {
				return true
			}
			wd.Stop()
			errStr := err.Error()
			providerError, recognizedProviderError := RecognizeProviderError(p.provider, err)
			if !recognizedProviderError {
				providerError = ProviderErrorDiagnostic(p.provider, err)
			}
			if recognizedProviderError {
				logging.Errorf(ctx, "llm.google-provider", "provider API error signature=%s category=%s status=%d", providerError.Recognizer, providerError.Category, providerError.StatusCode)
			} else {
				logging.Errorf(ctx, "llm.google-provider", "provider stream error signature=%s category=%s", providerError.Recognizer, providerError.Category)
			}

			// Cancelamento do usuÃƒÂ¡rio (contexto pai): nunca retentar.
			if ctx.Err() != nil {
				if fullReasoning.Len() > 0 {
					handler.OnThinkingDone(fullReasoning.String())
				}
				reportCurrentDiagnostics()
				handler.OnError("Streaming cancelado: " + ctx.Err().Error())
				return true
			}

			// Watchdog de ociosidade estourou. Sem conteÃƒÂºdo emitido, a tentativa
			// ÃƒÂ© descartÃƒÂ¡vel; com conteÃƒÂºdo jÃƒÂ¡ entregue, repetir duplicaria a resposta.
			if wd.TimedOut() {
				if offerContinuation() {
					return true
				}
				if !emittedNonRetryableEffect {
					reportCurrentDiagnostics()
					return false
				}
				reportCurrentDiagnostics()
				markErrorNotRetryable(handler)
				handler.OnError(streamIdleErrorMessage)
				return true
			}

			if !emittedNonRetryableEffect && isRetryableError(errStr, providerError) {
				reportCurrentDiagnostics()
				return false
			}

			reportCurrentDiagnostics()
			if emittedNonRetryableEffect {
				markErrorNotRetryable(handler)
			}
			handler.OnError(providerError.DisplayMessage())
			return true
		}

		if resp.UsageMetadata != nil {
			reasoningReported := resp.UsageMetadata.ThoughtsTokenCount > 0
			outputReported := resp.UsageMetadata.CandidatesTokenCount > 0
			if resp.SDKHTTPResponse != nil {
				reasoningReported = reasoningReported || jsonUsageHasAnyKey(
					resp.SDKHTTPResponse.Body, "thoughtsTokenCount", "thoughts_token_count")
				outputReported = outputReported || jsonUsageHasAnyKey(
					resp.SDKHTTPResponse.Body, "candidatesTokenCount", "candidates_token_count")
			}
			if usagePresence != nil {
				reasoningReported = reasoningReported || usagePresence.reasoningReported
				outputReported = outputReported || usagePresence.outputReported
			}
			lastUsage = usageFromGeminiWithPresence(
				int(resp.UsageMetadata.PromptTokenCount),
				int(resp.UsageMetadata.CandidatesTokenCount),
				int(resp.UsageMetadata.TotalTokenCount),
				int(resp.UsageMetadata.CachedContentTokenCount),
				int(resp.UsageMetadata.ThoughtsTokenCount),
				reasoningReported,
				outputReported,
			)
		}

		if len(resp.Candidates) == 0 {
			continue
		}

		candidate := resp.Candidates[0]
		if normalized := normalizeGoogleFinishReason(string(candidate.FinishReason)); normalized.Reason != "" {
			finish = normalized
		}
		if candidate.Content == nil {
			continue
		}

		for _, part := range candidate.Content.Parts {
			if part.Text == "" || part.Thought || len(part.ThoughtSignature) > 0 || part.FunctionCall != nil || part.FunctionResponse != nil ||
				part.ToolCall != nil || part.ToolResponse != nil || part.ExecutableCode != nil || part.CodeExecutionResult != nil || part.InlineData != nil || part.FileData != nil {
				plainText = false
			}
			if part.Thought && part.Text != "" {
				if ctx.Err() != nil {
					if fullReasoning.Len() > 0 {
						handler.OnThinkingDone(fullReasoning.String())
					}
					return true
				}
				if wd.TimedOut() {
					if offerContinuation() {
						return true
					}
					if !emittedNonRetryableEffect {
						reportCurrentDiagnostics()
						return false
					}
					reportCurrentDiagnostics()
					markErrorNotRetryable(handler)
					handler.OnError(streamIdleErrorMessage)
					return true
				}
				fullReasoning.WriteString(part.Text)
				handler.OnThinking(part.Text)
				if ctx.Err() != nil {
					handler.OnThinkingDone(fullReasoning.String())
					return true
				}
				continue
			}

			if part.Text != "" {
				if ctx.Err() != nil {
					if fullReasoning.Len() > 0 {
						handler.OnThinkingDone(fullReasoning.String())
					}
					return true
				}
				if wd.TimedOut() {
					if offerContinuation() {
						return true
					}
					if !emittedNonRetryableEffect {
						reportCurrentDiagnostics()
						return false
					}
					reportCurrentDiagnostics()
					markErrorNotRetryable(handler)
					handler.OnError(streamIdleErrorMessage)
					return true
				}
				fullResponse.WriteString(part.Text)
				emittedNonRetryableEffect = true
				handler.OnChunk(part.Text)
			}

			if part.FunctionCall != nil {
				argsJSON, _ := json.Marshal(part.FunctionCall.Args)
				callID := part.FunctionCall.ID
				if callID == "" {
					callID = fmt.Sprintf("call_%s_%d", part.FunctionCall.Name, len(functionCalls))
				}
				functionCalls = append(functionCalls, ToolCall{
					ID:   callID,
					Type: "function",
					Function: FunctionCall{
						Name:      part.FunctionCall.Name,
						Arguments: string(argsJSON),
					},
				})
			}
		}
	}

	// Guarda de corrida: o watchdog pode estourar exatamente quando o
	// servidor fecha a conexão, deixando o iterador terminar sem erro com
	// resposta truncada. Nesse caso não há conclusão válida a entregar.
	wd.Stop()
	if wd.TimedOut() {
		if offerContinuation() {
			return true
		}
		logging.Errorf(ctx, "llm.google-provider", "[GoogleProvider] Stream encerrou junto com timeout de inatividade: %d bytes parciais", fullResponse.Len())
		if !emittedNonRetryableEffect {
			reportCurrentDiagnostics()
			return false
		}
		reportCurrentDiagnostics()
		markErrorNotRetryable(handler)
		handler.OnError(streamIdleErrorMessage)
		return true
	}
	if ctx.Err() != nil {
		if fullReasoning.Len() > 0 {
			handler.OnThinkingDone(fullReasoning.String())
		}
		return true
	}

	if fullReasoning.Len() > 0 {
		handler.OnThinkingDone(fullReasoning.String())
	}
	if finish.Reason == "" && fullResponse.Len() > 0 {
		if !offerContinuation() {
			reportCurrentDiagnostics()
			markErrorNotRetryable(handler)
			handler.OnError("streaming_interrupted")
		}
		return true
	}
	finish = finishInfoWithToolCalls(finish, len(functionCalls))
	finish = finishInfoWithDiagnostics(finish, p.provider, model, int(config.MaxOutputTokens), fullResponse.Len())
	ReportFinishReason(handler, finish)

	if len(functionCalls) > 0 {
		handler.OnToolCalls(functionCalls, fullResponse.String(), lastUsage, model)
		return true
	}

	handler.OnDone(fullResponse.String(), lastUsage, model)
	return true
}

// convertToGoogleContents converte mensagens internas para o formato Google GenAI.
// Retorna system instruction separada e lista de contents.
func convertToGoogleContents(msgs []Message) (*genai.Content, []*genai.Content) {
	var system *genai.Content
	var contents []*genai.Content

	for _, msg := range msgs {
		content := msg.GetContentAsString()

		switch msg.Role {
		case "system":
			if system == nil {
				system = &genai.Content{Parts: []*genai.Part{}}
			}
			system.Parts = append(system.Parts, genai.NewPartFromText(content))

		case "user":
			contents = append(contents, genai.NewContentFromText(content, "user"))

		case "assistant":
			c := &genai.Content{Role: "model", Parts: []*genai.Part{}}
			if content != "" {
				c.Parts = append(c.Parts, genai.NewPartFromText(content))
			}
			for _, tc := range msg.ToolCalls {
				var args map[string]any
				if err := json.Unmarshal([]byte(tc.Function.Arguments), &args); err != nil {
					args = map[string]any{}
				}
				c.Parts = append(c.Parts, genai.NewPartFromFunctionCall(tc.Function.Name, args))
			}
			if len(c.Parts) > 0 {
				contents = append(contents, c)
			}

		case "tool":
			var resp map[string]any
			if err := json.Unmarshal([]byte(content), &resp); err != nil {
				resp = map[string]any{"result": content}
			}
			// Google usa FunctionResponse com o nome da funÃƒÆ’Ã‚Â§ÃƒÆ’Ã‚Â£o.
			// Precisamos extrair o nome do tool call correspondente.
			// O ToolCallID contÃƒÆ’Ã‚Â©m o ID, mas precisamos do nome.
			// ConvenÃƒÆ’Ã‚Â§ÃƒÆ’Ã‚Â£o: usar ToolCallID como nome se nÃƒÆ’Ã‚Â£o tivermos melhor info.
			name := msg.ToolCallID
			contents = append(contents, genai.NewContentFromFunctionResponse(name, resp, "user"))
		}
	}

	return system, contents
}

// convertGoogleTools converte definiÃƒÆ’Ã‚Â§ÃƒÆ’Ã‚Âµes de ferramentas para o formato Google GenAI.
func convertGoogleTools(tools []ToolDefinition) *genai.Tool {
	decls := make([]*genai.FunctionDeclaration, 0, len(tools))

	for _, tool := range tools {
		decl := &genai.FunctionDeclaration{
			Name:        tool.Function.Name,
			Description: tool.Function.Description,
		}

		if len(tool.Function.Parameters) > 0 {
			var schema any
			if err := json.Unmarshal(tool.Function.Parameters, &schema); err == nil {
				decl.ParametersJsonSchema = schema
			}
		}

		decls = append(decls, decl)
	}

	return &genai.Tool{FunctionDeclarations: decls}
}

func makeGoogleToolConfig(choice string) *genai.ToolConfig {
	switch choice {
	case "required":
		return &genai.ToolConfig{
			FunctionCallingConfig: &genai.FunctionCallingConfig{
				Mode: genai.FunctionCallingConfigModeAny,
			},
		}
	case "none":
		return &genai.ToolConfig{
			FunctionCallingConfig: &genai.FunctionCallingConfig{
				Mode: genai.FunctionCallingConfigModeNone,
			},
		}
	default:
		return &genai.ToolConfig{
			FunctionCallingConfig: &genai.FunctionCallingConfig{
				Mode: genai.FunctionCallingConfigModeAuto,
			},
		}
	}
}

var _ ChatProvider = (*GoogleProvider)(nil)
