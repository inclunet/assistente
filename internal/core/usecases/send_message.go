package usecases

import (
	"assistente/internal/agent"
	"assistente/internal/chat"
	"assistente/internal/contextrules"
	"assistente/internal/core/ports"
	"assistente/internal/database"
	"assistente/internal/llm"
	"assistente/internal/llmcapabilities"
	"assistente/internal/logging"
	mcpmgr "assistente/internal/mcp"

	"assistente/internal/plugins"
	"assistente/internal/profiles"
	"assistente/internal/providers"
	"assistente/internal/skills"
	"assistente/internal/speech"
	"assistente/internal/toolcatalog"
	"assistente/internal/tools"
	"assistente/internal/tools/invocationctx"
	"context"
	"errors"
	"fmt"
	"gorm.io/gorm"
	"strings"
	"sync"
)

type deferredMediaContextKey struct{}

func isDeferredMediaContext(ctx context.Context) bool {
	deferred, _ := ctx.Value(deferredMediaContextKey{}).(bool)
	return deferred
}

// profileWithToolsDisabled devolve o perfil do turno com o interruptor de tools
// desligado, em cópia rasa: o perfil salvo continua como o usuário o configurou,
// e a decisão vale só para este turno.
func profileWithToolsDisabled(activeProfile *profiles.Profile) *profiles.Profile {
	if activeProfile == nil || activeProfile.Chat.DisableTools {
		return activeProfile
	}
	turnProfile := *activeProfile
	turnProfile.Chat.DisableTools = true
	return &turnProfile
}

func agentTurnForDelegation(provider *llm.ProviderConfig, scope invocationctx.DelegatedTools) (bool, error) {
	if !provider.IsACP() {
		return false, nil
	}
	if scope.Restricted() {
		return false, errors.New("o provedor de agente não permite restringir as ferramentas desta delegação")
	}
	return true, nil
}

func restartMessages(messages []llm.Message, turnID string, evidence database.ContinuationEvidence, params llm.ChatParams, streamer llm.ChatProvider, agentDriven bool) ([]llm.Message, error) {
	if agentDriven {
		// O histórico pertence à sessão do agente. Reenviar a pergunta original
		// poderia ser interpretado como uma nova ordem de execução.
		return []llm.Message{{Role: "user", Content: "Continue a resposta interrompida nesta sessão. Considere as ações que já executou."}}, nil
	}
	return messages, agent.AddRestartResults(messages, turnID, evidence, params, llm.ReplaysReasoningContent(streamer))
}

func resolveStreamingRecoverySettings(activeProfile *profiles.Profile) (enabled bool, maxAttempts int) {
	// Defaults (AEP-0064): enabled + 3 tentativas
	enabled = true
	maxAttempts = 3
	if activeProfile == nil {
		return enabled, maxAttempts
	}
	if activeProfile.Chat.StreamingRecoveryEnabled != nil {
		enabled = *activeProfile.Chat.StreamingRecoveryEnabled
	}
	if activeProfile.Chat.StreamingRecoveryMaxAttempts != nil {
		maxAttempts = *activeProfile.Chat.StreamingRecoveryMaxAttempts
	}
	if maxAttempts < 1 {
		maxAttempts = 1
	}
	if maxAttempts > 10 {
		maxAttempts = 10
	}
	return enabled, maxAttempts
}

// SendMessageConfig agrupa as dependências do SendMessageUseCase.
type SendMessageConfig struct {
	ChatInteractor    *chat.Interactor
	ToolRegistry      *tools.Registry
	LoadedToolStore   *tools.LoadedToolStore
	ProviderSvc       *providers.Service
	ModelCapabilities *database.LLMModelCapabilitiesRepository
	MCPMgr            *mcpmgr.Manager
	AgentSvc          *agent.Service
	StreamMgr         *chat.StreamingManager
	SpeechSvc         *speech.Service
	// Transcribe permite substituir STT em testes; produção usa SpeechSvc.
	Transcribe chat.TranscribeFunc
	Emitter    ports.Emitter
	// OnSpeechRequest é chamado após salvar a mensagem do usuário para disparar TTS proativo.
	OnSpeechRequest func(ctx context.Context, conversationID string, messageID string, role, text, origin, profileSlug string, interrupt bool)
	// OpenEditorPaths retorna os caminhos de arquivos abertos em abas de editor.
	// Filesystem tools podem ler/editar esses arquivos mesmo fora do workDir.
	OpenEditorPaths func() []string
}

// SendMessageUseCase orquestra o pipeline completo de envio de mensagem ao LLM.
// É agnóstico de framework: zero imports de Wails, CLI ou HTTP.
type SendMessageUseCase struct {
	chatInteractor    *chat.Interactor
	toolRegistry      *tools.Registry
	loadedToolStore   *tools.LoadedToolStore
	providerSvc       *providers.Service
	modelCapabilities *database.LLMModelCapabilitiesRepository
	mcpMgr            *mcpmgr.Manager
	agentSvc          *agent.Service
	streamMgr         *chat.StreamingManager
	speechSvc         *speech.Service
	transcribe        chat.TranscribeFunc
	emitter           ports.Emitter
	onSpeechRequest   func(ctx context.Context, conversationID string, messageID string, role, text, origin, profileSlug string, interrupt bool)
	openEditorPaths   func() []string
}

// NewSendMessageUseCase cria um SendMessageUseCase com todas as dependências.
func NewSendMessageUseCase(cfg SendMessageConfig) *SendMessageUseCase {
	loadedToolStore := cfg.LoadedToolStore
	if loadedToolStore == nil {
		loadedToolStore = tools.NewLoadedToolStore()
	}
	streamMgr := cfg.StreamMgr
	if streamMgr == nil {
		streamMgr = chat.NewStreamingManager(nil)
	}
	return &SendMessageUseCase{
		chatInteractor:    cfg.ChatInteractor,
		toolRegistry:      cfg.ToolRegistry,
		loadedToolStore:   loadedToolStore,
		providerSvc:       cfg.ProviderSvc,
		modelCapabilities: cfg.ModelCapabilities,
		mcpMgr:            cfg.MCPMgr,
		agentSvc:          cfg.AgentSvc,
		streamMgr:         streamMgr,
		speechSvc:         cfg.SpeechSvc,
		transcribe:        cfg.Transcribe,
		emitter:           cfg.Emitter,
		onSpeechRequest:   cfg.OnSpeechRequest,
		openEditorPaths:   cfg.OpenEditorPaths,
	}
}

// DelegatedBatch contém o aviso destinado ao modelo e os runs que ele incorpora.
type DelegatedBatch struct {
	Notice string
	RunIDs []string
}
type LoadDelegatedBatch func(context.Context) (DelegatedBatch, error)

// DeliverSubagentResult aguarda a tentativa que incorporou o aviso. A mera
// admissão da goroutine não confirma a entrega ao manager.
func DeliverSubagentResult(execute func(SendMessageRequest) (string, error), ctx context.Context, conversationID string, load LoadDelegatedBatch) (string, error) {
	// A entrega conserva autenticação, cancelamento e proveniência, mas não
	// transporta a raiz de arquivos nem a skill da pergunta que delegou.
	if load == nil {
		return "", errors.New("leitura do lote de resultados indisponível")
	}
	ctx = tools.WithExecutionContext(invocationctx.Without(ctx), tools.ExecutionContext{})
	var executionID string
	done := make(chan struct{})
	messageID, err := execute(SendMessageRequest{Ctx: ctx, ConversationID: conversationID, Source: chat.DelegatedResultSource, loadDelegatedBatch: load,
		onDelegatedAttempt: func(id string) { executionID = id }, OnFinished: func() { close(done) },
	})
	if err != nil {
		return "", err
	}
	select {
	case <-ctx.Done():
		return "", ctx.Err()
	case <-done:
	}
	if executionID == "" && messageID == "" {
		return "", nil
	}
	if err := database.NewChatTurnRepository(database.DB()).ConfirmDelegatedAttempt(ctx, conversationID, executionID); err != nil {
		return "", err
	}
	return messageID, nil
}

// SendMessageRequest encapsula os parâmetros de entrada do Use Case.
type SendMessageRequest struct {
	onDelegatedAttempt func(string)
	loadDelegatedBatch LoadDelegatedBatch
	ClearPluginHistory bool
	DelegatedRunID     string
	Ctx                context.Context
	ConversationID     string
	RetryMessageID     string
	UserContent        string
	UserMedia          string
	Params             llm.ChatParams
	Source             string
	prepared           *chat.PrepareContextResponse
	finishExecution    func()
	// OnFinished limpa recursos do chamador após a última persistência/evento.
	OnFinished func()
}

// Execute executa o pipeline de mensagem: prepara contexto → persiste → monta prompt
// → resolve LLM → lança goroutine de streaming (agêntico ou simples).
// Retorna o conversationID ou erro síncrono (problemas de configuração, banco, etc.).
//
// SECURITY (B14 / AEP-0052): rejeita ctx sem userID antes de tocar qualquer
// camada de dados. O ctx aqui propaga para chat repository, agent loop,
// summarization em background e tools — todos os caminhos que dependem do
// escopo. Quem chama do controller Wails recebe ctx de
// requireAuthenticatedContext; quem chama do gateway de canais recebe ctx
// carimbado com OwnerUserID. Qualquer ctx puro chegando aqui é bug de
// wiring, não input legítimo.
func (uc *SendMessageUseCase) Execute(req SendMessageRequest) (string, error) {
	ctx := req.Ctx
	if ctx == nil {
		ctx = context.Background()
	}
	if _, err := database.RequireUserID(ctx); err != nil {
		return "", err
	}
	if req.Source == "wails" {
		ctx = mcpmgr.WithInteractiveOAuth(ctx)
	} else {
		ctx = mcpmgr.WithoutInteractiveOAuth(ctx)
	}
	releaseConversation, reserved := uc.streamMgr.ReserveConversation(req.ConversationID)
	if !reserved {
		return "", database.ErrConversationDeleted
	}
	defer releaseConversation()
	ownsExecution := req.finishExecution == nil
	if ownsExecution {
		var err error
		executionID := req.Params.SurfaceExecutionID
		if req.DelegatedRunID != "" {
			executionID = req.DelegatedRunID
		}
		ctx, _, req.finishExecution, err = uc.streamMgr.Begin(ctx, req.ConversationID, executionID)
		if err != nil {
			return "", err
		}
		releaseExecution := req.finishExecution
		req.finishExecution = sync.OnceFunc(func() {
			defer releaseExecution()
			if req.OnFinished != nil {
				req.OnFinished()
			}
		})
		req.Ctx = ctx
	}
	handedOff := false
	defer func() {
		if !handedOff && ownsExecution {
			req.finishExecution()
		}
	}()
	if err := ctx.Err(); err != nil {
		return "", err
	}
	if req.Params.AllowAssistantPrefill && req.RetryMessageID == "" {
		errMsg := "continuação explícita requer RetryMessage (mensagem para retry)"
		uc.emitter.Emit("chat:error", ports.ErrorEvent{ConversationID: req.ConversationID, Error: errMsg})
		return "", fmt.Errorf("%s", errMsg)
	}

	if err := uc.agentSvc.CheckTurnStorageReady(ctx); err != nil {
		return "", err
	}

	// Keep the action origin on req for the asynchronous media continuation.
	messageSource := req.Source
	var retryUserMsg *chat.Message
	if req.RetryMessageID != "" {
		reused, err := uc.chatInteractor.GetRetryableUserMessage(ctx, req.ConversationID, req.RetryMessageID)
		if err != nil {
			uc.emitter.Emit("chat:error", ports.ErrorEvent{ConversationID: req.ConversationID, Error: "Erro ao carregar mensagem para retry: " + err.Error()})
			return "", err
		}
		retryUserMsg = reused
		req.UserContent, req.UserMedia = reused.Content, reused.Media
		if reused.Source != "" {
			messageSource = reused.Source
		}
	}
	// Delega validação, renaming e resolução de perfil para o ChatInteractor.
	pctx := req.prepared
	prepare := func() error {
		if pctx != nil {
			return nil
		}
		var err error
		pctx, err = uc.chatInteractor.PrepareContext(ctx, chat.PrepareContextRequest{
			ConversationID: req.ConversationID,
			UserContent:    req.UserContent,
			UserMedia:      req.UserMedia,
			Params:         req.Params,
			Source:         messageSource,
		})
		return err
	}
	if ownsExecution {
		writer, err := database.NewChatTurnRepository(database.DB()).AcquireConversationWriter(ctx, req.ConversationID)
		if errors.Is(err, gorm.ErrRecordNotFound) {
			// Preserva a precedência histórica da falta de provedor na validação.
			// A sondagem é somente leitura e não contém texto para renomear a conversa.
			_, validationErr := uc.chatInteractor.PrepareContext(ctx, chat.PrepareContextRequest{ConversationID: req.ConversationID, Params: req.Params, Source: messageSource})
			if validationErr != nil {
				return "", validationErr
			}
		}
		if err != nil {
			return "", err
		}
		release := req.finishExecution
		req.finishExecution = sync.OnceFunc(func() {
			defer release()
			if err := writer.Close(); err != nil {
				logging.Errorf(ctx, "core.usecases.send-message", "falha ao liberar a escrita da conversa: %v", err)
			}
		})
	}

	var batch DelegatedBatch
	if req.loadDelegatedBatch != nil {
		var err error
		batch, err = req.loadDelegatedBatch(ctx)
		if err != nil {
			return "", err
		}
		if (batch.Notice == "") != (len(batch.RunIDs) == 0) {
			return "", errors.New("lote de resultados sem conteúdo ou identificadores")
		}
		if batch.Notice == "" {
			return "", nil
		}
	}
	if batch.Notice == "" {
		if err := prepare(); err != nil {
			return "", err
		}
	}
	if batch.Notice != "" {
		// Begin já aguardou o worker anterior. Escolher aqui inclui qualquer
		// mensagem do usuário admitida enquanto o filho aguardava o pai.
		target, err := database.NewChatTurnRepository(database.DB()).LatestDelegationTarget(ctx, req.ConversationID)
		if err != nil {
			return "", err
		}
		req.RetryMessageID = target

		retryUserMsg, err = uc.chatInteractor.GetRetryableUserMessage(ctx, req.ConversationID, target)
		if err != nil {
			return "", err
		}
		if err := prepare(); err != nil {
			return "", err
		}
		// A política efetiva (inclusive load_skill) da tentativa de destino não
		// é persistida. A notificação automática só pode continuar em texto.
		ctx = invocationctx.WithDelegatedTools(ctx, []string{})
	}
	var agentInstructions string
	var inheritParentModel, inactiveAgent bool
	if generation := pctx.PluginAgentGeneration; generation != "" {
		inventory := plugins.NewInventory(database.DB())
		def, err := inventory.ResolveAgent(ctx, generation)
		switch {
		case errors.Is(err, plugins.ErrAgentInactive):
			inactiveAgent = true
			agentInstructions = pctx.PluginAgentInstructions
			inheritParentModel = pctx.PluginAgentProvider != ""
			// A conversa preserva as instruções originais. A revisão nova não concede ferramentas à conversa antiga.
			ctx = invocationctx.WithDelegatedTools(ctx, []string{})
		case err != nil:
			return "", fmt.Errorf("agente de plugin indisponível: %w", err)
		default:
			ctx = invocationctx.WithDelegatedTools(ctx, def.Tools)
			ctx = invocationctx.WithAgentCheck(ctx, func(ctx context.Context) error { return inventory.CheckAgent(ctx, generation) })
			agentInstructions = def.AgentInstructions
			inheritParentModel = def.Model == "inherit"
		}
	}
	activeProfile := pctx.ActiveProfile
	var sttProvider string
	var sttLanguage string
	if activeProfile != nil {
		sttProvider = activeProfile.Input.STTProvider
		sttLanguage = activeProfile.Input.Language
	}
	mediaRequest := chat.ResolveUserContentRequest{
		Content:     pctx.UserContent,
		Media:       req.UserMedia,
		Source:      messageSource,
		STTProvider: sttProvider,
		STTLanguage: sttLanguage,
	}
	if batch.Notice == "" && retryUserMsg != nil && retryUserMsg.AudioOrigin == database.AttachmentReceived {
		mediaRequest.AudioBase64 = retryUserMsg.Audio
		mediaRequest.AudioMimeType = retryUserMsg.AudioMimeType
	}
	mediaResolution := uc.chatInteractor.ResolveUserContent(ctx, mediaRequest)
	if mediaResolution.NeedsSTT && !isDeferredMediaContext(ctx) {
		asyncCtx := context.WithValue(ctx, deferredMediaContextKey{}, true)
		surfaceOrigin := ports.NewChatSurfaceOrigin(
			req.ConversationID,
			pctx.Params.SurfaceSessionKey,
			pctx.Params.SurfaceID,
			pctx.Params.SurfaceType,
			pctx.Params.SurfaceTabID,
			pctx.Params.SurfaceExecutionID,
		)
		uc.emitter.Emit("chat:media_processing", ports.MediaProcessingEvent{
			ConversationID: req.ConversationID,
			Status:         "started",
			SurfaceOrigin:  surfaceOrigin,
		})
		req.Ctx = asyncCtx
		req.prepared = pctx
		handedOff = true
		go func() {
			defer func() {
				if recovered := recover(); recovered != nil {
					defer req.finishExecution()
					logging.Errorf(asyncCtx, "usecases.send-message", "[STT] panic recuperado no processamento assíncrono da conversa %s: %v", req.ConversationID, recovered)
					func() {
						defer func() { _ = recover() }()
						uc.emitter.Emit("chat:media_processing", ports.MediaProcessingEvent{
							ConversationID: req.ConversationID,
							Status:         "failed",
							Error:          ports.ChatErrorInternal,
							SurfaceOrigin:  surfaceOrigin,
						})
						uc.emitter.Emit("chat:error", ports.ErrorEvent{
							ConversationID: req.ConversationID,
							Error:          ports.ChatErrorInternal,
							SurfaceOrigin:  surfaceOrigin,
						})
					}()
				}
			}()
			if _, asyncErr := uc.Execute(req); asyncErr != nil {
				// O wrapper ainda precisa publicar o terminal antes de liberar o próximo envio.
				defer req.finishExecution()
				if errors.Is(asyncErr, context.Canceled) || errors.Is(asyncCtx.Err(), context.Canceled) {
					logging.Infof(asyncCtx, "usecases.send-message", "[STT] processamento assíncrono cancelado para a conversa %s", req.ConversationID)
					uc.emitter.Emit("chat:media_processing", ports.MediaProcessingEvent{
						ConversationID: req.ConversationID,
						Status:         "cancelled",
						SurfaceOrigin:  surfaceOrigin,
					})
					uc.emitter.Emit("chat:done", ports.DoneEvent{
						ConversationID: req.ConversationID,
						Reason:         "cancelled",
						SurfaceOrigin:  surfaceOrigin,
					})
					return
				}
				logging.Errorf(asyncCtx, "usecases.send-message", "[STT] falha no processamento assíncrono da conversa %s: %v", req.ConversationID, asyncErr)
				uc.emitter.Emit("chat:media_processing", ports.MediaProcessingEvent{
					ConversationID: req.ConversationID,
					Status:         "failed",
					Error:          ports.ChatErrorInternal,
					SurfaceOrigin:  surfaceOrigin,
				})
				uc.emitter.Emit("chat:error", ports.ErrorEvent{
					ConversationID: req.ConversationID,
					Error:          ports.ChatErrorInternal,
					SurfaceOrigin:  surfaceOrigin,
				})
			}
		}()
		return req.ConversationID, nil
	}
	params := pctx.Params
	params.Source = strings.TrimSpace(messageSource)
	surfaceOrigin := ports.NewChatSurfaceOrigin(
		req.ConversationID,
		params.SurfaceSessionKey,
		params.SurfaceID,
		params.SurfaceType,
		params.SurfaceTabID,
		params.SurfaceExecutionID,
	)

	// Resolve o ChatProvider para o provedor do perfil ativo.
	if activeProfile == nil || activeProfile.Chat.LLMProvider == "" {
		errMsg := "Nenhum provedor LLM configurado no perfil ativo."
		uc.emitter.Emit("chat:error", ports.ErrorEvent{ConversationID: req.ConversationID, Error: errMsg})
		return "", fmt.Errorf("%s", errMsg)
	}

	requestStreamer, providerConfig, err := uc.providerSvc.GetChatProviderWithConfigSnapshot(ctx, activeProfile.Chat.LLMProvider)
	if err == nil && mcpmgr.AllowsInteractiveOAuth(ctx) && providerConfig.Type == llm.ProviderChatGPT {
		err = uc.providerSvc.PrepareChatGPTForTurn(ctx, providerConfig)
		if err == nil {
			// Reconnecting an imported provider can replace its local credential reference.
			requestStreamer, providerConfig, err = uc.providerSvc.GetChatProviderWithConfigSnapshot(ctx, activeProfile.Chat.LLMProvider)
		}
	}
	if err != nil {
		errMsg := fmt.Sprintf("Provedor LLM não disponível: %v", err)
		logging.Errorf(ctx, "core.usecases.send-message", "[SendMessage] ERRO: %s", errMsg)
		uc.emitter.Emit("chat:error", ports.ErrorEvent{ConversationID: req.ConversationID, Error: errMsg})
		return "", fmt.Errorf("%s", errMsg)
	}
	// Turno conduzido por agente externo (AEP-0084 D7): as ferramentas são do
	// agente, e o app planeja o turno com as suas desligadas — pelo mesmo
	// interruptor que o perfil oferece, para que prompt e roteamento enxerguem a
	// mesma decisão. Oferecer tools levaria a conversa ao loop agêntico, que
	// tentaria executar aqui o que não é dele.
	//
	// A marca também diz ao preparo do turno que nada do app acompanha a
	// mensagem (Fase 8): persona, skills, memória e contexto ficam de fora, e a
	// skill invocada por barra deixa de ser processada — num perfil de agente,
	// quem responde por `/` é ele.
	if providerConfig.IsACP() && invocationctx.HasAgentCheck(ctx) {
		return "", errors.New("provedor externo sem controle das ferramentas do agente de plugin")
	}
	agentDrivenTurn, err := agentTurnForDelegation(providerConfig, invocationctx.DelegatedToolsFrom(ctx))
	if err != nil {
		return "", err
	}
	if agentDrivenTurn {
		activeProfile = profileWithToolsDisabled(activeProfile)
	}
	if inheritParentModel {
		params.Model, err = delegatedModel(pctx.PluginAgentProvider, pctx.PluginAgentModel, activeProfile.Chat.LLMProvider, req.Params.Model)
		if err != nil {
			return "", err
		}
	}
	params.Compatibility = uc.loadCompatibilityState(ctx, providerConfig, params.Model)
	params, err = uc.providerSvc.ApplyChatParameterContract(ctx, requestStreamer, providerConfig, params)
	if err != nil {
		uc.emitter.Emit("chat:error", ports.ErrorEvent{ConversationID: req.ConversationID, SurfaceOrigin: surfaceOrigin, Error: err.Error()})
		return "", err
	}
	logging.Infof(ctx, "core.usecases.send-message", "[SendMessage] ChatProvider resolvido para provedor: %s", activeProfile.Chat.LLMProvider)

	resolvedProfile := *activeProfile
	resolvedProfile.Chat.MaxTokens = params.MaxTokens
	activeProfile = &resolvedProfile

	if batch.Notice != "" {
		params.ContinueViaUserMessage = true
	}
	if params.AllowAssistantPrefill {
		// Gating pelo perfil: se o usuário desabilitou a ação manual, o backend deve falhar fechado.
		if activeProfile.Chat.StreamingRecoveryShowContinue != nil && !*activeProfile.Chat.StreamingRecoveryShowContinue {
			errMsg := "ação 'Continuar resposta' desabilitada no perfil ativo"
			uc.emitter.Emit("chat:error", ports.ErrorEvent{ConversationID: req.ConversationID, Error: errMsg})
			return "", fmt.Errorf("%s", errMsg)
		}
		// Capacidades por provider/modelo (Issue #124): quando o provider/modelo
		// não suporta assistant prefill (ex.: Qwen/LocalAI), NÃO falhamos — fazemos
		// fallback de continuação por mensagem de usuário ("continue a partir deste
		// texto: ..."). O prompt volta a terminar em user e prossegue normalmente.
		if uc.providerSvc == nil || !uc.providerSvc.SupportsAssistantPrefill(ctx, activeProfile) {
			params.AllowAssistantPrefill = false
			params.ContinueViaUserMessage = true
			logging.Infof(ctx, "core.usecases.send-message", "[SendMessage] provider/modelo sem suporte a assistant prefill — usando fallback de continuação por mensagem de usuário (conversa %s)", req.ConversationID)
		}
	}
	userContent := mediaResolution.Content

	var userMsg *chat.Message
	defer func() {
		if !handedOff && userMsg != nil {
			uc.agentSvc.EndUnfinishedTurn(ctx, req.ConversationID, userMsg.ID, surfaceOrigin)
		}
	}()
	var messages []llm.Message
	var conversationSummary string
	if mediaResolution.NeedsSTT {
		text, transcribeErr := uc.whisperTranscribeFunc()(ctx, mediaResolution.AudioBase64, mediaResolution.STTFilename)
		if transcribeErr != nil {
			status := "failed"
			eventError := ports.ChatErrorInternal
			if errors.Is(transcribeErr, context.Canceled) || errors.Is(ctx.Err(), context.Canceled) {
				status = "cancelled"
				eventError = ""
				logging.Infof(ctx, "usecases.send-message", "[STT] transcrição cancelada para a conversa %s", req.ConversationID)
			} else {
				logging.Errorf(ctx, "usecases.send-message", "[STT] falha ao transcrever a conversa %s: %v", req.ConversationID, transcribeErr)
			}
			uc.emitter.Emit("chat:media_processing", ports.MediaProcessingEvent{
				ConversationID: req.ConversationID,
				Status:         status,
				Error:          eventError,
				SurfaceOrigin:  surfaceOrigin,
			})
			if status == "cancelled" {
				uc.emitter.Emit("chat:done", ports.DoneEvent{
					ConversationID: req.ConversationID,
					Reason:         "cancelled",
					SurfaceOrigin:  surfaceOrigin,
				})
				req.finishExecution()
				return req.ConversationID, nil
			}
			userContent = chat.AudioTranscriptionFallback(sttLanguage, mediaResolution.AudioMimeType)
		} else if strings.TrimSpace(text) == "" {
			userContent = chat.AudioTranscriptionFallback(sttLanguage, mediaResolution.AudioMimeType)
			logging.Warnf(ctx, "usecases.send-message", "[STT] transcrição vazia para a conversa %s", req.ConversationID)
			uc.emitter.Emit("chat:media_processing", ports.MediaProcessingEvent{
				ConversationID: req.ConversationID,
				Status:         "failed",
				Error:          ports.ChatErrorInternal,
				SurfaceOrigin:  surfaceOrigin,
			})
		} else {
			userContent = text
			uc.emitter.Emit("chat:media_processing", ports.MediaProcessingEvent{
				ConversationID: req.ConversationID,
				Status:         "completed",
				SurfaceOrigin:  surfaceOrigin,
			})
		}
	}
	if req.RetryMessageID != "" {
		userMsg = retryUserMsg
		mode := database.TurnModeRetry
		if params.AllowAssistantPrefill || params.ContinueViaUserMessage {
			mode = database.TurnModeContinue
		}
		if batch.Notice != "" {
			mode = database.TurnModeDelegatedResult
		}
		ctx, err = uc.agentSvc.BeginTurn(ctx, req.ConversationID, userMsg.ID, mode)
		if err != nil {
			return "", err
		}
		if req.onDelegatedAttempt != nil {
			executionID := agent.TurnExecutionID(ctx)
			if err := database.ReserveSubagentDelivery(ctx, database.DB(), req.ConversationID, executionID, batch.RunIDs); err != nil {
				return "", err
			}
			ctx = database.WithSubagentDelivery(ctx, executionID, batch.RunIDs)
			req.onDelegatedAttempt(executionID)
		}
		responseID := ""
		if mode == database.TurnModeContinue || mode == database.TurnModeDelegatedResult {
			responseID, err = uc.agentSvc.EnsureTurnResponse(ctx, req.ConversationID, userMsg.ID)
			if err != nil {
				return "", err
			}
		}
		if batch.Notice == "" && (mediaResolution.NeedsSTT || (retryUserMsg.Content == "" && userContent != "")) {
			if err := uc.chatInteractor.PersistUserTranscription(ctx, retryUserMsg.ID, userContent); err != nil {
				return "", err
			}
			retryUserMsg.Content = userContent
		}
		rmsg, err := uc.chatInteractor.ReuseLoadedUserMessage(ctx, chat.RecordUserMessageRequest{
			ConversationID:       req.ConversationID,
			Source:               messageSource,
			ActiveProfile:        activeProfile,
			MaxContextMessages:   params.MaxContextMessages,
			ExplicitContinuation: params.AllowAssistantPrefill || params.ContinueViaUserMessage,
			ResponseMessageID:    responseID,
		}, retryUserMsg)
		if err != nil {
			return "", err
		}
		userMsg = rmsg.UserMsg
		messages = rmsg.Messages
		conversationSummary = rmsg.ConversationSummary
		userContent = userMsg.Content
		evidence := agent.ContinuationRecovery(ctx)
		if evidence != nil {
			_, _, slash := skills.ParseSlashCommand(userContent)
			if retryUserMsg.Source == "subagent" || evidence.LoadedSkill || (slash && !agentDrivenTurn) {
				// O escopo anterior da skill não é um contrato durável de execução.
				ctx = invocationctx.WithDelegatedTools(ctx, []string{})
				if _, err := agentTurnForDelegation(providerConfig, invocationctx.DelegatedToolsFrom(ctx)); err != nil {
					return "", err
				}
			}
		}
		if batch.Notice != "" || evidence != nil {
			// A pergunta já está no histórico. Reapresentá-la como entrada nova
			// faria a preparação invocar novamente uma skill por barra.
			userContent = ""
		}
		if evidence != nil && evidence.Reason == "restart" {
			if agentDrivenTurn {
				uc.emitter.Emit("chat:notice", ports.ChatNoticeEvent{ConversationID: req.ConversationID, Kind: ports.ChatNoticeKindAgentRestart})
			} else {
				// O executor aplica a mesma restrição que a seleção de schemas.
				ctx = invocationctx.WithDelegatedTools(ctx, []string{"get_messages", "read_file"})
			}
		}
		if !agentDrivenTurn {
			if err := uc.chatInteractor.ValidateSkillInvocation(ctx, activeProfile, userContent, req.ConversationID, surfaceOrigin); err != nil {
				return "", err
			}
		}
	} else {
		if !agentDrivenTurn {
			if err := uc.chatInteractor.ValidateSkillInvocation(ctx, activeProfile, userContent, req.ConversationID, surfaceOrigin); err != nil {
				return "", err
			}
		}

		if req.ClearPluginHistory {
			if messageSource != "subagent" || pctx.PluginAgentGeneration == "" || req.RetryMessageID != "" {
				return "", errors.New("limpeza fora de uma delegação de plugin")
			}
			var admit func(*gorm.DB) error
			if !inactiveAgent {
				admit = func(tx *gorm.DB) error { return plugins.NewInventory(tx).CheckAgent(ctx, pctx.PluginAgentGeneration) }
			}
			if err := database.NewMessageRepository(database.DB()).ClearAdmittedConversation(ctx, req.ConversationID, admit); err != nil {
				return "", err
			}
		}
		// Persiste mensagem do usuário, emite ready e carrega histórico.
		rmsg, err := uc.chatInteractor.RecordUserMessage(ctx, chat.RecordUserMessageRequest{
			ConversationID:     req.ConversationID,
			Content:            userContent,
			Media:              req.UserMedia,
			AudioBase64:        mediaResolution.AudioBase64,
			AudioMimeType:      mediaResolution.AudioMimeType,
			Source:             messageSource,
			SurfaceOrigin:      surfaceOrigin,
			ActiveProfile:      activeProfile,
			MaxContextMessages: params.MaxContextMessages,
		})
		if rmsg != nil && rmsg.UserMsg != nil {
			userMsg = rmsg.UserMsg
			var beginErr error
			ctx, beginErr = uc.agentSvc.BeginTurn(ctx, req.ConversationID, userMsg.ID, database.TurnModeNew)
			if beginErr != nil {
				return "", beginErr
			}
		}
		if err != nil {
			return "", err
		}
		userMsg = rmsg.UserMsg
		messages = rmsg.Messages
		conversationSummary = rmsg.ConversationSummary

		// TTS proativo: verbaliza a mensagem do usuário (síncrono para garantir ordem dos eventos)
		if uc.onSpeechRequest != nil && userContent != "" {
			uc.onSpeechRequest(ctx, req.ConversationID, userMsg.ID, "user", userContent, "user_message", params.ProfileSlug, true)
		}
	}

	// Detecta slash skill, compõe system prompt e pré-processa mídia.
	disableTools := activeProfile.Chat.DisableTools
	preferredToolPackages := activeProfile.Chat.PreferredToolPackages
	toolPolicy := chat.NewToolSelectionPolicy(uc.toolRegistry)
	toolCfg := chat.ProfileToolConfig{
		DelegatedTools:    invocationctx.DelegatedToolsFrom(ctx),
		EnabledTools:      activeProfile.Chat.EnabledTools,
		ToolPolicy:        activeProfile.Chat.ToolPolicy,
		ToolPolicyDefault: activeProfile.Chat.ToolPolicyDefault,
		DisableTools:      disableTools,
		SchemaBytesBudget: activeProfile.Chat.ToolSchemaBudgetBytes,
		PreferredPackages: preferredToolPackages,
	}
	prepResult := uc.chatInteractor.PrepareMessages(ctx, chat.PrepareMessagesRequest{
		UserMedia:           req.UserMedia,
		AllowSkillShell:     batch.Notice == "" && agent.ContinuationRecovery(ctx) == nil && toolPolicy.ResolveEffectiveToolPolicy(toolCfg).AllowsRuntimeLoad("run_command"),
		Messages:            messages,
		UserContent:         userContent,
		ConversationSummary: conversationSummary,
		ConversationID:      req.ConversationID,
		TurnID:              userMsg.ID,
		Params:              params,
		ActiveProfile:       activeProfile,
		SurfaceOrigin:       surfaceOrigin,
		AgentInstructions:   agentInstructions,
		AgentTurn:           agentDrivenTurn,
	})
	if prepResult.Err != nil {
		return "", prepResult.Err
	}
	messages = prepResult.Messages
	if evidence := agent.ContinuationRecovery(ctx); evidence != nil {
		messages, err = restartMessages(messages, userMsg.ID, *evidence, params, requestStreamer, agentDrivenTurn)
		if err != nil {
			return "", err
		}
	}
	if batch.Notice != "" {
		// O histórico já contém a pergunta e a resposta atual. Este aviso é
		// transitório e segue as mesmas proteções dos dados no ledger do filho.
		messages = agent.AppendDelegatedContinuation(messages, batch.Notice)
	}
	// A conversa acompanha o turno até o provider: o agente de código guarda o
	// histórico na sessão dela, e é assim que ele sabe qual sessão usar
	// (AEP-0084 D4).
	params.ConversationID = req.ConversationID
	params.DebugDump.ConversationID = req.ConversationID
	params.DebugDump.TurnID = userMsg.ID
	if params.DebugDump.ProfileSlug == "" {
		params.DebugDump.ProfileSlug = params.ProfileSlug
	}
	invokedSkillSlug := prepResult.InvokedSkillSlug
	invokedFilesystemScope := prepResult.InvokedScope
	invokedExecutionContext := prepResult.InvokedExecutionContext

	// Constrói tool definitions para o LLM.
	var runtimeTools []string
	if prepResult.ModelOnDemandSkillAvailable {
		runtimeTools = append(runtimeTools, tools.LoadSkillName)
	}
	// Política única de seleção de tools por perfil/superfície (AEP-0077 F3, #119).
	// O override de MCP nativo (toolCfg.NativeMCP) é preenchido abaixo, após
	// resolver o provider/override do perfil; a montagem final dos conjuntos
	// native/adapter (com ToolPlanner) é feita por PlanTurnToolDefs.
	toolCfg.RuntimeTools = runtimeTools
	recoverableNames := []string(nil)
	if !disableTools && uc.mcpMgr != nil {
		entries, err := uc.mcpMgr.DiscoverableTools(ctx)
		if err != nil {
			logging.Warnf(ctx, "core.usecases.send-message", "Não foi possível consultar metadados MCP; mantendo ferramentas registradas: %v", err)
		}
		toolCfg.CatalogTools = entries
		for _, entry := range entries {
			recoverableNames = append(recoverableNames, entry.Name)
		}
	}
	// Escopo do skill invocado (AEP-0072 D5): reaproveita a MESMA allowlist/denylist
	// do gate do executor para NÃO anunciar ao modelo tools que o skill bloqueia.
	// Sem isso, a tool era oferecida, o modelo tentava usá-la e só era barrada na
	// execução — gerando falhas repetidas com invalid_args.
	if invokedExecutionContext != nil {
		toolCfg.SkillAllowedTools = invokedExecutionContext.AllowedTools
		toolCfg.SkillDeniedTools = invokedExecutionContext.DeniedTools
	}
	loadedStore := uc.loadedToolStore
	if toolCfg.DelegatedTools.Restricted() && loadedStore != nil {
		loadedStore = loadedStore.ForDelegation(req.ConversationID, params.ProfileSlug)
	}
	if disableTools && loadedStore != nil {
		loadedStore.ResetConversation(req.ConversationID)
	}
	baseEffectiveToolPolicy := toolPolicy.ResolveEffectiveToolPolicy(toolCfg)
	basePreloadedToolNames := baseEffectiveToolPolicy.PreloadedNames()
	toolCatalogVisibleNames := baseEffectiveToolPolicy.CatalogVisibleNames()
	controlPlaneToolNames := controlPlaneNamesFromPolicy(baseEffectiveToolPolicy)
	// Primeiro turno: busca interna limitada e observável, seguida de preload
	// somente de candidatas on_demand com risco "read". A autorização continua
	// vindo da policy e o ToolPlanner ainda aplica o budget ao conjunto final.
	if !disableTools && req.RetryMessageID == "" && isFirstConversationTurn(messages) &&
		loadedStore != nil && database.DB() != nil &&
		loadedStore.ClaimAutoSearch(req.ConversationID, params.ProfileSlug) {
		recentNames := loadedStore.RecentNames(req.ConversationID, params.ProfileSlug)
		autoNames, autoErr := autoDiscoverReadOnlyTools(
			ctx,
			toolcatalog.NewDBRepository(database.DB()),
			baseEffectiveToolPolicy,
			userContent,
			preferredToolPackages,
			recentNames,
		)
		if autoErr != nil {
			logging.Warnf(ctx, "core.usecases.send-message", "[SendMessage] auto-search do tool_catalog falhou sem bloquear o turno: %v", autoErr)
		} else if len(autoNames) > 0 {
			candidates := append([]string(nil), autoNames...)
			loaded, rejected := loadedStore.Load(
				req.ConversationID,
				params.ProfileSlug,
				autoNames,
				toolCatalogVisibleNames,
				basePreloadedToolNames,
				controlPlaneToolNames,
			)
			autoNames = loadedToolChangeNames(loaded)
			logging.Infof(ctx, "core.usecases.send-message", "[SendMessage] tool_catalog auto-search: candidatas=%v preload=%v rejeitadas=%d", candidates, autoNames, len(rejected))
		}
	}
	if loadedStore != nil && !disableTools {
		loadedRuntimeTools := loadedStore.Loaded(req.ConversationID, params.ProfileSlug, toolCatalogVisibleNames)
		available, unavailable, availabilityErr := loadedRuntimeToolAvailability(ctx, loadedRuntimeTools, recoverableNames...)
		if availabilityErr != nil {
			// A falha transitória ao consultar o catálogo não deve apagar do payload
			// tools já autorizadas e carregadas nesta conversa. Mantemos as definições
			// e deixamos o executor informar a falha real, se o servidor estiver fora.
			logging.Warnf(ctx, "core.usecases.send-message", "[SendMessage] não foi possível revalidar tools carregadas; mantendo o conjunto da conversa: %v", availabilityErr)
		} else {
			loadedRuntimeTools = available
			loadedStore.Forget(req.ConversationID, params.ProfileSlug, unavailable)
		}
		if len(loadedRuntimeTools) > 0 {
			runtimeTools = append(runtimeTools, loadedRuntimeTools...)
			toolCfg.RuntimeTools = runtimeTools
		}
	}

	// Só a seleção efetiva pode abrir uma conexão/OAuth; descobrir não prepara.
	initialPolicy := toolPolicy.ResolveEffectiveToolPolicy(toolCfg)
	for _, entry := range toolCfg.CatalogTools {
		if initialPolicy.State(entry.Name) == chat.ToolPolicyPreloaded {
			if err := uc.mcpMgr.PrepareCatalogTool(ctx, entry); err != nil {
				if errors.Is(ctx.Err(), context.Canceled) {
					return "", ctx.Err()
				}
				uc.emitter.Emit("chat:error", ports.ErrorEvent{
					ConversationID: req.ConversationID,
					SurfaceOrigin:  surfaceOrigin,
					Error:          ports.ChatErrorMCPPreparation,
				})
				return "", err
			}
		}
	}

	// MCP nativo: configura servidores MCP HTTP no provider e remove suas tools da lista padrão.
	// O override é por PERFIL (AEP-0021) e vale igualmente para chat e sub-agentes,
	// já que ambos resolvem o mesmo activeProfile neste pipeline. Aqui activeProfile
	// já é não-nil (validado acima, onde LLMProvider vazio/nil retorna erro).
	nativeMCPOverride := activeProfile.Chat.NativeMCP
	if invocationctx.HasAgentCheck(ctx) || toolCfg.DelegatedTools.Restricted() || batch.Notice != "" {
		adapterOnly := false
		nativeMCPOverride = &adapterOnly
	}
	toolCfg.NativeMCP = nativeMCPOverride

	// Resolução coesa native/adapter + ToolPlanner (AEP-0077 F4, #121). O budget
	// é aplicado ao conjunto FINAL de cada caminho: o nativo só conta os schemas
	// realmente enviados como função (bridges nativas vão por passthrough e são
	// removidas ANTES de orçar), evitando que bridges descartadas desloquem
	// builtins fixadas pelo perfil. As alternativas em modo ADAPTER:
	//   - adapterStreamer: provider BASE, sem MCP servers nativos;
	//   - adapterToolDefs: tools COM as bridges MCP (não removidas), já orçadas.
	// Usadas pelo fallback nativo→adapter no MESMO turno (ver NativeMCPFallback).
	adapterStreamer := requestStreamer
	toolPlan := toolPolicy.PlanTurnToolDefs(ctx, requestStreamer, uc.mcpMgr, toolCfg)
	requestStreamer = toolPlan.Streamer
	llmToolDefs, adapterToolDefs := toolPlan.Definitions, toolPlan.AdapterDefinitions

	// O critério do D7 é o conjunto FINAL que chega ao roteamento: uma tool
	// sobrevivente basta para mandar o turno do agente para o loop errado. O
	// interruptor acima já deveria ter zerado tudo; se algum caminho de runtime
	// escapar, o turno segue sem tools e a divergência aparece no log.
	if agentDrivenTurn && (len(llmToolDefs) > 0 || len(adapterToolDefs) > 0) {
		logging.Warnf(ctx, "core.usecases.send-message", "[SendMessage] turno de agente externo chegou ao roteamento com tools (%d nativas, %d adapter) — descartadas", len(llmToolDefs), len(adapterToolDefs))
		llmToolDefs = nil
		adapterToolDefs = nil
	}

	// Auto-degradação otimista (AEP-0021): no modo AUTO tentamos MCP nativo; se o
	// modelo/endpoint rejeitar type:"mcp", o provider dispara este hook (auto-ajusta e
	// PERSISTE o perfil nil→false para os próximos turnos) e, quando há
	// NativeMCPFallback, o loop agêntico re-tenta o MESMO turno em modo adapter com as
	// bridge tools presentes. Override explícito (true/false) não é sobrescrito.
	resolvedProfileSlug := params.ProfileSlug
	resolvedModel := params.Model
	params.OnNativeMCPUnsupported = func() {
		uc.chatInteractor.HandleNativeMCPUnsupported(resolvedProfileSlug, resolvedModel, nativeMCPOverride)
	}
	params.OnPromptCacheHintUnsupported = func() {
		uc.chatInteractor.HandlePromptCacheHintUnsupported(resolvedProfileSlug, resolvedModel)
	}
	if params.PromptCacheKey != "" {
		params.PromptCacheHintFallback = &llm.PromptCacheHintFallback{}
	}

	// Só há o que degradar quando ApplyNativeMCP de fato anexou MCP servers nativos
	// (requestStreamer trocado). Prepara o fallback adapter para o mesmo turno.
	if requestStreamer != adapterStreamer {
		// Fallback adapter: mesma política de expansão, porém forçando MCP nativo
		// desligado (as bridges voltam a ser function tools neste turno).
		adapterFalse := false
		adapterToolCfg := toolCfg
		adapterToolCfg.NativeMCP = &adapterFalse
		params.NativeMCPFallback = &llm.NativeMCPAdapterFallback{
			Streamer: adapterStreamer,
			RestoreToolDefs: func(active []llm.ToolDefinition) []llm.ToolDefinition {
				return toolPolicy.PlanAccumulatedToolDefs(active, adapterToolDefs, adapterToolCfg)
			},
			ResolveToolDefs: func(active []llm.ToolDefinition, names []string) []llm.ToolDefinition {
				return toolPolicy.ResolveExpandedToolDefs(nil, active, names, adapterToolCfg)
			},
		}
	}

	// O contexto registrado no início também cobre toda a preparação.
	if err := ctx.Err(); err != nil {
		return "", err
	}
	convCtx := contextrules.WithTurn(ctx, prepResult.FileRules)

	// Roteia para o loop agêntico sempre que houver tools em modo adapter (inclui o
	// caso em que o caminho nativo removeu todas as bridges): assim o fallback
	// nativo→adapter consegue restaurar as tools no mesmo turno.
	if len(llmToolDefs) > 0 || len(adapterToolDefs) > 0 {
		recoveryEnabled, recoveryMaxAttempts := resolveStreamingRecoverySettings(activeProfile)
		agentCtx := invocationctx.WithTurnModel(convCtx, providerConfig.ID, llm.ResolveModel(providerConfig, resolvedModel), providerConfig.BaseURL)
		if invokedExecutionContext != nil {
			agentCtx = tools.WithExecutionContext(agentCtx, *invokedExecutionContext)
		} else if invokedSkillSlug != "" {
			agentCtx = tools.WithExecutionContext(agentCtx, tools.ExecutionContext{
				InvokedSkillSlug: invokedSkillSlug,
				Filesystem:       invokedFilesystemScope,
			})
		}
		effectiveToolPolicy := toolPolicy.ResolveEffectiveToolPolicy(toolCfg)
		agentCtx = tools.WithToolCatalogVisibleNames(agentCtx, effectiveToolPolicy.CatalogVisibleNames())
		agentCtx = tools.WithToolCatalogRuntime(agentCtx, tools.ToolCatalogRuntime{
			Store:             loadedStore,
			RecoverableNames:  recoverableNames,
			Prepare:           uc.prepareCatalogTool,
			ConversationID:    req.ConversationID,
			ProfileSlug:       params.ProfileSlug,
			VisibleNames:      effectiveToolPolicy.CatalogVisibleNames(),
			PreloadedNames:    basePreloadedToolNames,
			ControlPlane:      controlPlaneToolNames,
			PreferredPackages: preferredToolPackages,
			MatchSelector:     canonicalToolSelectorMatcher,
		})
		// Injeta caminhos de arquivos abertos em abas de editor para que
		// filesystem tools possam ler/editar esses arquivos fora do workDir.
		if uc.openEditorPaths != nil {
			if paths := uc.openEditorPaths(); len(paths) > 0 {
				agentCtx = tools.WithOpenEditorPaths(agentCtx, paths)
			}
		}
		handedOff = true
		go func() {
			// Registrado antes do recover para executar por último (LIFO): a
			// recuperação também pode persistir e deve permanecer sob o gate.
			defer req.finishExecution()
			defer uc.agentSvc.EndUnfinishedTurn(agentCtx, req.ConversationID, userMsg.ID, surfaceOrigin)
			defer func() {
				r := recover()
				uc.agentSvc.HandleRecoveredPanic(agentCtx, req.ConversationID, userMsg.ID, "runAgenticLoop", r, surfaceOrigin)
			}()
			compaction := &agent.TurnCompaction{MinKeep: activeProfile.GetMinContextMessages(), Summarize: adapterStreamer.SimpleChat}
			uc.agentSvc.RunAgenticLoop(agentCtx, compaction, messages, params, req.ConversationID, userMsg.ID, llmToolDefs, requestStreamer, surfaceOrigin,
				func(convID string, iter int) agent.IterationHandler {
					return agent.NewAgenticStreamHandler(uc.emitter, convID, iter, surfaceOrigin, userMsg.ID)
				},
				func(active []llm.ToolDefinition, names []string) []llm.ToolDefinition {
					return toolPolicy.ResolveExpandedToolDefs(toolPlan.NativeNames, active, names, toolCfg)
				},
				recoveryEnabled,
				recoveryMaxAttempts,
			)
		}()
	} else {
		recoveryEnabled, recoveryMaxAttempts := resolveStreamingRecoverySettings(activeProfile)
		handedOff = true
		go func() {
			// Mantém o contexto registrado até o handler de panic concluir eventuais writes.
			defer req.finishExecution()
			defer uc.agentSvc.EndUnfinishedTurn(convCtx, req.ConversationID, userMsg.ID, surfaceOrigin)
			defer func() {
				r := recover()
				uc.agentSvc.HandleRecoveredPanic(convCtx, req.ConversationID, userMsg.ID, "StreamChat", r, surfaceOrigin)
			}()
			uc.agentSvc.StreamSimpleWithRecovery(convCtx, requestStreamer, messages, params, req.ConversationID, userMsg.ID, params.ProfileSlug, surfaceOrigin, recoveryEnabled, recoveryMaxAttempts)
		}()
	}
	return req.ConversationID, nil
}

func (uc *SendMessageUseCase) loadCompatibilityState(ctx context.Context, provider *llm.ProviderConfig, requestedModel string) *llm.CompatibilityState {
	if uc.modelCapabilities == nil || provider == nil || provider.CompatibilityRevision < 1 {
		return nil
	}
	var capability llmcapabilities.Capability
	switch provider.GetAPIFormat() {
	case llm.APIFormatOpenAI:
		capability = llmcapabilities.CapabilityChatCompletions
	case llm.APIFormatOpenAIResponses:
		capability = llmcapabilities.CapabilityResponses
	default:
		return nil
	}
	modelID := llm.ResolveModel(provider, requestedModel)
	if modelID == "" {
		return nil
	}
	model, err := uc.modelCapabilities.GetOrCreateModel(ctx, provider.ID, modelID, modelID)
	if err != nil {
		logging.Warnf(ctx, "core.usecases.send-message", "não foi possível preparar o estado de compatibilidade do modelo")
		return nil
	}
	unsupported, err := uc.modelCapabilities.ListUnsupportedFieldsForRevision(ctx, model.ID, provider.CompatibilityRevision)
	if err != nil {
		logging.Warnf(ctx, "core.usecases.send-message", "não foi possível carregar o estado de compatibilidade do modelo")
		return nil
	}
	fields := make([]llm.CompatibilityField, 0, len(unsupported))
	for _, field := range unsupported {
		if llmcapabilities.Capability(field.CapabilityCode) == capability {
			fields = append(fields, llm.CompatibilityField{
				Capability: capability,
				Field:      llmcapabilities.FieldKey(field.FieldCode),
			})
		}
	}
	return llm.NewCompatibilityState(model.ID, provider.CompatibilityRevision, fields, func(ctx context.Context, op llmcapabilities.Capability, field llmcapabilities.FieldKey, recognizerID string) error {
		err := uc.modelCapabilities.RecordUnsupportedField(ctx, model.ID, op, field, provider.CompatibilityRevision, recognizerID)
		if err != nil {
			logging.Warnf(ctx, "core.usecases.send-message", "compatibility evidence persistence failed; compatibility retry suppressed")
		}
		return err
	})
}

func loadedToolChangeNames(changes []tools.LoadedToolChange) []string {
	names := make([]string, 0, len(changes))
	for _, change := range changes {
		names = append(names, change.Name)
	}
	return names
}

// whisperTranscribeFunc cria o callback de transcrição STT para o pipeline.
func (uc *SendMessageUseCase) whisperTranscribeFunc() chat.TranscribeFunc {
	if uc.transcribe != nil {
		return uc.transcribe
	}
	return func(ctx context.Context, audioBase64, filename string) (string, error) {
		result, err := uc.speechSvc.Transcribe(ctx, audioBase64, filename)
		if err != nil {
			return "", err
		}
		if result == nil {
			return "", nil
		}
		return result.Text, nil
	}
}

func availableLoadedRuntimeTools(ctx context.Context, names []string) []string {
	available, _, err := loadedRuntimeToolAvailability(ctx, names)
	if err != nil {
		return append([]string(nil), names...)
	}
	return available
}

func loadedRuntimeToolAvailability(ctx context.Context, names []string, recoverable ...string) (available, unavailable []string, err error) {
	if len(names) == 0 {
		return nil, nil, nil
	}
	if database.DB() == nil {
		// O store de conversa já contém ferramentas autorizadas e carregadas. Sem
		// catálogo consultável, não as ocultamos silenciosamente do próximo turno.
		return append([]string(nil), names...), nil, nil
	}
	entries, err := toolcatalog.NewDBRepository(database.DB()).ListTools(ctx, tools.ToolCatalogFilter{
		NameIn:             names,
		IncludeUnavailable: true,
	})
	if err != nil {
		return nil, nil, err
	}
	recoverableSet := make(map[string]bool, len(recoverable))
	for _, name := range recoverable {
		recoverableSet[name] = true
	}
	unavailableNames := make(map[string]struct{}, len(entries))
	for _, entry := range entries {
		if entry.AvailabilityStatus == tools.ToolAvailabilityUnavailable && !recoverableSet[entry.Name] {
			unavailableNames[entry.Name] = struct{}{}
		}
	}
	filtered := make([]string, 0, len(names))
	filteredUnavailable := make([]string, 0)
	for _, name := range names {
		if _, ok := unavailableNames[name]; ok {
			filteredUnavailable = append(filteredUnavailable, name)
		} else {
			// Ausência de linha ou status desconhecido não é evidência de
			// indisponibilidade; preserve o carregamento anterior.
			filtered = append(filtered, name)
		}
	}
	return filtered, filteredUnavailable, nil
}

func controlPlaneNamesFromPolicy(policy chat.EffectiveToolPolicy) []string {
	names := make([]string, 0, 2)
	if policy.State(tools.ToolCatalogName) == chat.ToolPolicyPreloaded {
		names = append(names, tools.ToolCatalogName)
	}
	if policy.State(tools.LoadSkillName) == chat.ToolPolicyPreloaded {
		names = append(names, tools.LoadSkillName)
	}
	return names
}

func (uc *SendMessageUseCase) prepareCatalogTool(ctx context.Context, entry tools.ToolCatalogEntry) error {
	if entry.Origin == tools.ToolOriginMCPBridge {
		if uc.mcpMgr == nil {
			return fmt.Errorf("gerenciador MCP indisponível")
		}
		return uc.mcpMgr.PrepareCatalogTool(ctx, entry)
	}
	return nil
}

// An inherited model is bound to its provider. A model identifier on another
// endpoint may identify an entirely different model.
func delegatedModel(parentProvider, parentModel, provider, requested string) (string, error) {
	if parentModel == "" || parentProvider != provider {
		return "", errors.New("não foi possível herdar o modelo do turno de origem")
	}
	if requested != "" && requested != parentModel {
		return "", errors.New("a definição do agente exige o modelo do turno de origem")
	}
	return parentModel, nil
}
