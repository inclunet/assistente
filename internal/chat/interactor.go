package chat

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"

	"assistente/internal/contextprovider"
	"assistente/internal/contextrules"
	"assistente/internal/core/ports"
	"assistente/internal/database"
	"assistente/internal/events"
	"assistente/internal/llm"
	"assistente/internal/logging"
	"assistente/internal/profiles"
	"assistente/internal/providers"
	"assistente/internal/skills"
	"assistente/internal/tools"
	"assistente/internal/tools/invocationctx"
	"assistente/internal/workspace"
	"gorm.io/gorm"
)

// DefaultMaxContextMessages é o limite padrão de mensagens carregadas no contexto.
const DefaultMaxContextMessages = 50

const (
	// MaxMessageContentSize protege IPC, serialização e memória em bytes UTF-8.
	// O espelho frontend é MAX_MESSAGE_CONTENT_BYTES em messageContentLimit.ts.
	MaxMessageContentSize = 512 * 1024       // 512 KiB
	MaxMediaSize          = 20 * 1024 * 1024 // 20 MB
)

// ChatParams is an alias for llm.ChatParams — single source of truth.
type ChatParams = llm.ChatParams

// SystemPromptBuilder builds the full system prompt for the chat pipeline.
// Implemented by *prompt.Builder. Defined as an interface here so that internal/chat
// does not need to import internal/prompt (which already imports internal/chat).
type SystemPromptBuilder interface {
	BuildWithContextBlocks(messages []llm.Message, enabledSkills []string, disableSkills bool, disableOnDemand bool, tplData any, contextBlocks []contextprovider.Block) []llm.Message
	BuildTemplateData(ctx context.Context, activeProfile *profiles.Profile, params llm.ChatParams, conversationID string) TemplateData
	// ApplySkillToolScope reprojeta os campos de seleção de tools do TemplateData
	// sob a allowlist/denylist do skill invocado, para o system prompt refletir o
	// MESMO conjunto de tools que vai nas definitions do turno.
	ApplySkillToolScope(ctx context.Context, data TemplateData, skillAllowed, skillDenied []string) TemplateData
}

type WorkspaceProvider interface {
	Active() *workspace.Workspace
}

type SkillRuntimeManager interface {
	skills.InvokerManager
	GetAllSkillsFull() ([]skills.Skill, error)
}

// InteractorConfig groups all dependencies for Interactor.
type InteractorConfig struct {
	SkillCommands skills.SkillCommandRunner
	Emitter       events.Emitter
	Repo          MessageRepository
	ConvRepo      ConversationRepository
	ProviderSvc   *providers.Service
	ProfileMgr    *profiles.Manager
	Workspace     WorkspaceProvider
	SkillMgr      SkillRuntimeManager // optional during startup; safe to be nil
	PromptBuilder SystemPromptBuilder // optional during startup; safe to be nil
	// ContextProviders monta blocos dinâmicos de prompt (memory, workspace,
	// tasklists). Opcional em testes/startup; nil desabilita esses blocos.
	ContextProviders *contextprovider.Registry
	// LinkedTaskLists resolve as task lists vinculadas a uma conversa para o
	// Context Provider tasklist. Opcional: nil produz contexto vazio.
	LinkedTaskLists func(ctx context.Context, conversationID string) []contextprovider.LinkedTaskList
	MutateProfiles  func(func() error) error
}

// Interactor orchestrates the core chat use cases, free of Wails dependencies.
type Interactor struct {
	skillCommands    skills.SkillCommandRunner
	emitter          events.Emitter
	repo             MessageRepository
	convRepo         ConversationRepository
	providerSvc      *providers.Service
	profileMgr       *profiles.Manager
	workspace        WorkspaceProvider
	skillMgr         SkillRuntimeManager
	promptBuilder    SystemPromptBuilder
	contextProviders *contextprovider.Registry
	linkedTaskLists  func(ctx context.Context, conversationID string) []contextprovider.LinkedTaskList
	mutateProfiles   func(func() error) error

	// nativeMCPAdjustMu serializa o read-modify-write do auto-ajuste de MCP nativo
	// do perfil (nil→false), garantindo idempotência sob concorrência (vários runs
	// do mesmo perfil falhando ao mesmo tempo). Ver HandleNativeMCPUnsupported.
	nativeMCPAdjustMu sync.Mutex
	// promptCacheAdjustMu serializa o auto-ajuste de provider_hints=false quando
	// um provider rejeita explicitamente prompt_cache_key.
	promptCacheAdjustMu sync.Mutex
	// agentTitles registra títulos que o ACP gerou nesta execução. A identidade
	// permite limpar uma sugestão do agente sem confundi-la com uma edição manual.
	agentTitlesMu        sync.Mutex
	agentTitles          map[string]string
	agentTitleMutationMu sync.Mutex
}

// NewInteractor creates an Interactor with its required dependencies.
func NewInteractor(cfg InteractorConfig) *Interactor {
	return &Interactor{
		skillCommands:    cfg.SkillCommands,
		emitter:          cfg.Emitter,
		repo:             cfg.Repo,
		convRepo:         cfg.ConvRepo,
		providerSvc:      cfg.ProviderSvc,
		profileMgr:       cfg.ProfileMgr,
		workspace:        cfg.Workspace,
		skillMgr:         cfg.SkillMgr,
		promptBuilder:    cfg.PromptBuilder,
		contextProviders: cfg.ContextProviders,
		linkedTaskLists:  cfg.LinkedTaskLists,
		mutateProfiles:   cfg.MutateProfiles,
		agentTitles:      make(map[string]string),
	}
}

// ForgetAgentTitle invalida a origem ACP quando alguém escolhe outro título.
func (i *Interactor) ForgetAgentTitle(conversationID string) {
	i.agentTitlesMu.Lock()
	delete(i.agentTitles, conversationID)
	i.agentTitlesMu.Unlock()
}

// UpdateConversationTitle aplica uma edição manual serializada com atualizações
// ACP para que um título gerado com snapshot antigo não sobrescreva a escolha.
func (i *Interactor) UpdateConversationTitle(ctx context.Context, conversationID, title, model string) error {
	i.agentTitleMutationMu.Lock()
	defer i.agentTitleMutationMu.Unlock()
	if err := i.convRepo.UpdateConversation(ctx, conversationID, title, model); err != nil {
		return err
	}
	if title != "" {
		i.ForgetAgentTitle(conversationID)
	}
	return nil
}

func (i *Interactor) rememberAgentTitle(conversationID, title string) {
	i.agentTitlesMu.Lock()
	i.agentTitles[conversationID] = title
	i.agentTitlesMu.Unlock()
}

func (i *Interactor) isAgentTitle(conversationID, title string) bool {
	i.agentTitlesMu.Lock()
	defer i.agentTitlesMu.Unlock()
	return i.agentTitles[conversationID] == title
}

func (i *Interactor) resolveWorkspaceTabModel(conversationID, source string, params ChatParams, profile *profiles.Profile) string {
	if source != "wails" || i.workspace == nil || strings.TrimSpace(params.SurfaceTabID) == "" {
		return ""
	}
	ws := i.workspace.Active()
	if ws == nil {
		return ""
	}
	tab := ws.FindTab(strings.TrimSpace(params.SurfaceTabID))
	if tab == nil || strings.TrimSpace(tab.ConversationID) != strings.TrimSpace(conversationID) {
		return ""
	}
	if tab.ModelProvider == "" || profile == nil || profile.Chat.LLMProvider != tab.ModelProvider {
		return ""
	}
	model := tab.ModelOverride
	if strings.TrimSpace(model) == "" {
		return ""
	}
	return model
}

// PrepareContextRequest carries the raw inputs for a message send request.
type PrepareContextRequest struct {
	ConversationID string
	UserContent    string
	UserMedia      string
	Params         ChatParams
	Source         string
	DefaultModel   string // fallback model when profile doesn't specify one
}

// PrepareContextResponse holds the resolved profile and hydrated params for the chat pipeline.
type PrepareContextResponse struct {
	SubagentConversation                                           bool
	PluginAgentProvider, PluginAgentModel, PluginAgentInstructions string
	PluginAgentGeneration                                          string
	ActiveProfile                                                  *profiles.Profile
	Params                                                         ChatParams
	UserContent                                                    string
}

// PrepareContext validates limits, checks credentials, applies auto-rename, resolves
// the profile and applies all profile-level chat defaults onto Params.
// This replaces lines 38-160 of the legacy sendMessageInternal in app_chat.go.
func (i *Interactor) PrepareContext(ctx context.Context, req PrepareContextRequest) (*PrepareContextResponse, error) {
	// 1. Validate content / media size
	if len(req.UserContent) > MaxMessageContentSize {
		errMsg := fmt.Sprintf("Mensagem muito grande (%d bytes). Máximo permitido: %d bytes", len(req.UserContent), MaxMessageContentSize)
		i.emitter.Emit("chat:error", ports.ErrorEvent{ConversationID: req.ConversationID, Error: errMsg})
		return nil, errors.New(errMsg)
	}
	if len(req.UserMedia) > MaxMediaSize {
		errMsg := fmt.Sprintf("Mídia muito grande (%d bytes). Máximo permitido: %d bytes", len(req.UserMedia), MaxMediaSize)
		i.emitter.Emit("chat:error", ports.ErrorEvent{ConversationID: req.ConversationID, Error: errMsg})
		return nil, errors.New(errMsg)
	}

	// As leituras de provider e conversa não dependem entre si. Disparamos
	// ambas, mas consumimos os resultados na ordem histórica para preservar
	// precedência de erros e efeitos observáveis.
	ioCtx, cancelIO := context.WithCancel(ctx)
	var reads sync.WaitGroup
	defer func() {
		cancelIO()
		reads.Wait()
	}()
	providerCountCh := make(chan int, 1)
	if i.providerSvc != nil {
		reads.Add(1)
		go func() {
			defer reads.Done()
			count, _ := i.providerSvc.Count(ioCtx)
			providerCountCh <- count
		}()
	}
	type conversationResult struct {
		conversation *Conversation
		err          error
	}
	var conversationCh chan conversationResult
	if req.ConversationID != "" && i.convRepo != nil {
		conversationCh = make(chan conversationResult, 1)
		reads.Add(1)
		go func() {
			defer reads.Done()
			conv, err := i.convRepo.GetConversationInfo(ioCtx, req.ConversationID)
			conversationCh <- conversationResult{conversation: conv, err: err}
		}()
	}

	// 2. Verify that at least one LLM provider is configured
	if i.providerSvc != nil {
		providerCount := <-providerCountCh
		if providerCount == 0 {
			msg := "Nenhum provedor LLM configurado. Configure um provedor nas configurações."
			i.emitter.Emit("chat:error", ports.ErrorEvent{ConversationID: req.ConversationID, Error: msg})
			return nil, fmt.Errorf("nenhum provedor LLM configurado")
		}
	}

	// 3. Validate conversation ID
	if req.ConversationID == "" {
		const errMsg = "conversationID é obrigatório — conversas devem ser criadas ao criar/resetar a tab"
		return nil, errors.New(errMsg)
	}

	// 4. Auto-rename conversation if it still has the generic default title
	var subagentConversation bool
	var agentGeneration, agentProvider, agentModel, agentInstructions, conversationProfile string
	if conversationCh != nil {
		result := <-conversationCh
		conv, convErr := result.conversation, result.err
		if convErr != nil {
			return nil, convErr
		}
		if conv != nil {
			conversationProfile = conv.ProfileSlug
			subagentConversation = conv.Kind == "subagent"
			agentGeneration = conv.PluginAgentGeneration
			agentInstructions = conv.PluginAgentInstructions
			agentProvider, agentModel = conv.PluginAgentProvider, conv.PluginAgentModel
		}
		if req.UserContent != "" && conv != nil && conv.Title == DefaultConversationTitle {
			title := automaticTitle(req.UserContent)
			if err := i.convRepo.UpdateConversation(ctx, req.ConversationID, title, ""); err == nil {
				i.emitter.Emit("conversation:renamed", ports.ConversationRenamedEvent{
					ConversationID: req.ConversationID,
					NewTitle:       title,
				})
			}
		}
	}

	// 5. Resolve active profile
	var err error
	var activeProfile *profiles.Profile
	resolvedProfileSlug := strings.TrimSpace(req.Params.ProfileSlug)
	profileIsAuthoritative := resolvedProfileSlug != "" &&
		(req.Source == "wails" || req.Source == "subagent")
	useInvocationProfile := resolvedProfileSlug != "" && (subagentConversation || req.Params.InvocationProfileOverride)
	if (req.Source == "wails" || req.Source == DelegatedResultSource) && !useInvocationProfile {
		resolvedProfileSlug = conversationProfile
		req.Params.ProfileSlug = resolvedProfileSlug
		profileIsAuthoritative = resolvedProfileSlug != ""
	}
	if i.profileMgr == nil {
		logging.Errorf(ctx, "chat.interactor", "[PrepareContext] profileManager não inicializado — continuando sem perfil")
	} else if resolvedProfileSlug != "" {
		activeProfile, err = i.profileMgr.GetForContext(ctx, resolvedProfileSlug)
		if err != nil {
			// Subagentes e conversas recebem um perfil já
			// escolhido (e, quando necessário, autorizado). Fazer fallback
			// para o global executaria com configuração diferente da decisão
			// caso o profile fosse removido entre o diálogo e o turno
			// (AEP-0101).
			if profileIsAuthoritative || profiles.IsPluginProfile(resolvedProfileSlug) {
				return nil, fmt.Errorf("profile solicitado indisponível %q: %w", resolvedProfileSlug, err)
			}
			logging.Warnf(ctx, "chat.interactor", "[PrepareContext] Erro ao obter perfil '%s': %v — usando perfil ativo global", resolvedProfileSlug, err)
			var active *profiles.ActiveProfile
			active, err = i.profileMgr.GetActiveAndSlug()
			if err == nil && active != nil {
				activeProfile = active.Profile
				resolvedProfileSlug = active.Slug
				req.Params.ProfileSlug = resolvedProfileSlug
			}
		}
	} else {
		var active *profiles.ActiveProfile
		active, err = i.profileMgr.GetActiveAndSlug()
		if err == nil && active != nil {
			activeProfile = active.Profile
			resolvedProfileSlug = active.Slug
			req.Params.ProfileSlug = resolvedProfileSlug
		}
	}
	if err != nil {
		logging.Errorf(ctx, "chat.interactor", "[PrepareContext] Erro ao obter perfil: %v", err)
	}

	// 6. Resolve $default sentinels (provider/model)
	if activeProfile != nil && i.providerSvc != nil {
		activeProfile = i.providerSvc.ResolveProfileDefaults(ctx, activeProfile)
	}

	// 7. Apply profile-level chat defaults onto Params
	params := req.Params
	if params.Model == "" &&
		(i.providerSvc == nil || !i.providerSvc.UsesAgentTurn(ctx, activeProfile)) {
		params.Model = i.resolveWorkspaceTabModel(req.ConversationID, req.Source, params, activeProfile)
	}
	if activeProfile != nil {
		params.ProfileSlug = strings.TrimSpace(resolvedProfileSlug)
		logging.Infof(ctx, "chat.interactor", "[PrepareContext] Usando perfil: %s", activeProfile.Name)
		if params.Model == "" && activeProfile.Chat.Model != "" {
			params.Model = activeProfile.Chat.Model
		}
		if activeProfile.Chat.Temperature != nil {
			params.Temperature = activeProfile.Chat.Temperature
		}
		if activeProfile.Chat.MaxTokens != nil {
			params.MaxTokens = activeProfile.Chat.MaxTokens
		}
		if activeProfile.Chat.TopP != nil {
			params.TopP = activeProfile.Chat.TopP
		}
		if activeProfile.Chat.MaxTokensMode != "" {
			params.MaxTokensMode = activeProfile.Chat.MaxTokensMode
		}
		params.ReasoningEffort = activeProfile.Chat.ReasoningEffort
		if activeProfile.Chat.MaxAgenticIterations > 0 {
			params.MaxAgenticIterations = activeProfile.Chat.MaxAgenticIterations
		}
		params.ResponseTimeout = activeProfile.Chat.ResponseTimeout
		params.RateLimitEnabled = activeProfile.Chat.RateLimitEnabled
		params.RateLimitRPM = activeProfile.GetLLMRateLimitRPM()
		params.RateLimitBurst = activeProfile.GetLLMRateLimitBurst()
		if activeProfile.Chat.ContextWindow > 0 {
			params.ContextWindow = activeProfile.Chat.ContextWindow
		}
		params.ExplicitCacheControl = activeProfile.Chat.PromptCache.Enabled &&
			activeProfile.Chat.PromptCache.ExplicitCacheControl &&
			i.providerSvc != nil &&
			i.providerSvc.SupportsExplicitCacheControl(ctx, activeProfile)
		debug := activeProfile.Chat.EffectiveDebug()
		params.DebugDump = llm.DebugDumpConfig{
			Enabled:        debug.Enabled,
			DumpRequests:   debug.DumpRequests,
			DumpResponses:  debug.DumpResponses,
			MaxFiles:       debug.MaxFiles,
			ProfileSlug:    strings.TrimSpace(params.ProfileSlug),
			ConversationID: req.ConversationID,
		}
	}

	// 8. Fall back to config default model if still empty
	if params.Model == "" && req.DefaultModel != "" {
		params.Model = req.DefaultModel
		logging.Debugf(ctx, "chat.interactor", "[PrepareContext] Usando modelo padrão: %s", params.Model)
	}
	if activeProfile != nil {
		cacheProfileSlug := strings.TrimSpace(params.ProfileSlug)
		if cacheProfileSlug == "" && i.profileMgr != nil {
			cacheProfileSlug = i.profileMgr.GetActiveSlug()
		}
		if params.DebugDump.ProfileSlug == "" {
			params.DebugDump.ProfileSlug = cacheProfileSlug
		}
		params.PromptCacheKey = ResolvePromptCacheHintKey(activeProfile, cacheProfileSlug, req.ConversationID, params.Model)
	}

	return &PrepareContextResponse{
		SubagentConversation:  subagentConversation,
		PluginAgentGeneration: agentGeneration, PluginAgentInstructions: agentInstructions,
		PluginAgentProvider: agentProvider, PluginAgentModel: agentModel,
		ActiveProfile: activeProfile,
		Params:        params,
		UserContent:   req.UserContent,
	}, nil
}

// HandleNativeMCPUnsupported é o hook chamado pelo pipeline de streaming quando uma
// request com MCP nativo falha porque o modelo/endpoint rejeita type:"mcp" (AEP-0021).
//
// Semântica de "memória" = auto-ajuste PERSISTIDO do perfil (não cache em runtime):
//   - override == nil (AUTO otimista): grava Profile.Chat.NativeMCP=false e persiste,
//     para que os próximos turnos usem adapter diretamente, sem repetir o 400. O
//     perfil já fixa o modelo, então é a granularidade certa e fica visível/editável
//     na UI. Idempotente: relê do disco e só grava na transição nil→false.
//   - override == true (Forçar nativo): NÃO sobrescreve a escolha explícita do
//     usuário; apenas loga o aviso (a request já degradou para adapter neste turno).
//   - override == false: nada a fazer (já é adapter).
//
// profileSlug é o slug resolvido para o turno (params.ProfileSlug); quando vazio,
// recai sobre o perfil ativo global. Funciona igual para chat e sub-agentes, pois
// ambos carregam o slug efetivo do run.
func (i *Interactor) HandleNativeMCPUnsupported(profileSlug, model string, override *bool) {
	if override != nil {
		if *override {
			// Resolve o slug efetivo (trim + fallback para o perfil ativo) também aqui,
			// senão o log imprimiria perfil "" no caso comum do chat normal — justamente
			// o cenário em que esse aviso de incompatibilidade de MCP nativo é útil.
			slug := strings.TrimSpace(profileSlug)
			if slug == "" && i.profileMgr != nil {
				slug = i.profileMgr.GetActiveSlug()
			}
			logging.Infof(context.Background(), "chat.interactor", "[MCP] modelo %s do perfil %q não suporta MCP nativo; usando adapter neste turno (perfil em 'forçar nativo')", model, slug)
		}
		return
	}
	if i.profileMgr == nil {
		return
	}

	slug := strings.TrimSpace(profileSlug)
	if slug == "" {
		slug = i.profileMgr.GetActiveSlug()
	}
	if slug == "" {
		return
	}

	// Serializa o read-modify-write: dois runs simultâneos do mesmo perfil não
	// gravam em corrida e o segundo encontra o disco já em false (idempotente).
	i.nativeMCPAdjustMu.Lock()
	defer i.nativeMCPAdjustMu.Unlock()

	profile, err := i.profileMgr.Get(slug)
	if err != nil {
		logging.Errorf(context.Background(), "chat.interactor", "[MCP] auto-ajuste abortado: erro ao ler perfil %q: %v", slug, err)
		return
	}
	if profile.Chat.NativeMCP != nil {
		// Já ajustado (false) ou explicitamente definido entre o início do turno e
		// agora — não regrava (transição nil→false já ocorreu ou não se aplica).
		return
	}

	adapter := false
	profile.Chat.NativeMCP = &adapter
	if err := i.mutateProfileFiles(func() error { return i.profileMgr.Update(slug, profile) }); err != nil {
		logging.Errorf(context.Background(), "chat.interactor", "[MCP] auto-ajuste abortado: erro ao persistir perfil %q: %v", slug, err)
		return
	}
	logging.Warnf(context.Background(), "chat.interactor", "[MCP] perfil %q (modelo %s) ajustado para adapter automaticamente após erro de MCP nativo não suportado", slug, model)
}

// HandlePromptCacheHintUnsupported é chamado quando um provider/gateway rejeita
// explicitamente o hint prompt_cache_key. Diferente de cache miss ou ausência de
// métricas, isso indica incompatibilidade de payload para o modelo/rota atual.
// O turno já degradou sem hint; aqui persistimos provider_hints=false para evitar
// repetir o erro.
func (i *Interactor) HandlePromptCacheHintUnsupported(profileSlug, model string) {
	if i.profileMgr == nil {
		return
	}

	slug := strings.TrimSpace(profileSlug)
	if slug == "" {
		slug = i.profileMgr.GetActiveSlug()
	}
	if slug == "" {
		return
	}

	i.promptCacheAdjustMu.Lock()
	defer i.promptCacheAdjustMu.Unlock()

	profile, err := i.profileMgr.Get(slug)
	if err != nil {
		logging.Errorf(context.Background(), "chat.interactor", "[PromptCache] auto-ajuste abortado: erro ao ler perfil %q: %v", slug, err)
		return
	}
	if !profile.Chat.PromptCache.ProviderHints {
		return
	}

	profile.Chat.PromptCache.ProviderHints = false
	if err := i.mutateProfileFiles(func() error { return i.profileMgr.Update(slug, profile) }); err != nil {
		logging.Errorf(context.Background(), "chat.interactor", "[PromptCache] auto-ajuste abortado: erro ao persistir perfil %q: %v", slug, err)
		return
	}
	logging.Infof(context.Background(), "chat.interactor", "[PromptCache] perfil %q (modelo %s) ajustado para provider_hints=false após rejeição explícita de prompt_cache_key", slug, model)
}

func (i *Interactor) mutateProfileFiles(mutate func() error) error {
	if i.mutateProfiles != nil {
		return i.mutateProfiles(mutate)
	}
	return mutate()
}

// RecordUserMessageRequest contém a entrada do usuário já processada (incluindo STT) pronta para ser persistida.
type RecordUserMessageRequest struct {
	ConversationID string
	Content        string
	Media          string
	AudioBase64    string
	AudioMimeType  string
	Source         string
	SurfaceOrigin  *ports.ChatSurfaceOrigin
	ActiveProfile  *profiles.Profile
	// MaxContextMessages, se > 0, sobrescreve o limite do perfil ao carregar histórico.
	MaxContextMessages int
	// ExplicitContinuation distingue a ação explícita "Continuar resposta" de
	// um retry normal. Só a continuação pode anexar o assistant canônico como
	// prefill/fonte do fallback por mensagem de usuário.
	ExplicitContinuation bool
	// Referência fornecida pelo lifecycle canônico antes de compor o prefill.
	ResponseMessageID string
}

// RecordUserMessageResponse contém a mensagem salva e o histórico da conversa carregado.
type RecordUserMessageResponse struct {
	UserMsg             *Message
	Messages            []llm.Message
	ConversationSummary string
}

// DelegatedResultSource identifica a continuação interna acionada por um filho.
const DelegatedResultSource = "subagent_result"

// GetRetryableUserMessage retorna uma mensagem existente validando que ela pode ser reenviada.
func (i *Interactor) GetRetryableUserMessage(ctx context.Context, conversationID string, messageID string) (*Message, error) {
	if i.repo == nil {
		return nil, errors.New("repositório de mensagens indisponível")
	}
	userMsg, err := i.repo.GetMessage(ctx, messageID)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, errors.New("mensagem não encontrada")
		}
		return nil, err
	}
	if userMsg == nil {
		return nil, errors.New("mensagem não encontrada")
	}
	if userMsg.ConversationID != conversationID {
		return nil, fmt.Errorf("mensagem %s não pertence à conversa %s", messageID, conversationID)
	}
	if userMsg.Role != "user" {
		return nil, fmt.Errorf("mensagem %s não é do usuário", messageID)
	}
	if userMsg.ParentID != nil {
		return nil, fmt.Errorf("mensagem %s não é uma pergunta raiz", messageID)
	}
	return userMsg, nil
}

// RecordUserMessage persiste a mensagem do usuário, emite o evento ready e carrega o histórico da conversa.
func (i *Interactor) RecordUserMessage(ctx context.Context, req RecordUserMessageRequest) (*RecordUserMessageResponse, error) {
	maxCtxMsgs := effectiveMaxContextMessages(req)
	opts := MessageOptions{
		ConversationID: req.ConversationID,
		Role:           "user",
		Content:        req.Content,
		Media:          req.Media,
		Audio:          req.AudioBase64,
		AudioOrigin:    database.AttachmentReceived,
		AudioMimeType:  req.AudioMimeType,
		Source:         req.Source,
	}

	var userMsg *Message
	var window *HistoryWindow
	var err error
	if batchRepo, ok := i.repo.(UserMessageBatchRepository); ok {
		userMsg, window, err = batchRepo.CreateUserMessageAndLoadHistory(ctx, opts, maxCtxMsgs)
	} else {
		userMsg, err = i.repo.CreateMessage(ctx, opts)
	}
	if err != nil {
		i.emitter.Emit("chat:error", ports.ErrorEvent{ConversationID: req.ConversationID, Error: "Erro ao salvar mensagem: " + err.Error()})
		return nil, err
	}

	i.emitter.Emit("chat:messages_ready", ports.MessagesReadyEvent{
		ItemID:         ports.MessageItemID(userMsg.ID),
		ConversationID: req.ConversationID,
		UserMessageID:  userMsg.ID,
		TurnID:         userMsg.ID,
		UserContent:    userMsg.Content,
		SurfaceOrigin:  req.SurfaceOrigin,
	})

	if window != nil {
		loader := MediaHistoryLoader{Repo: i.repo, MaxMsgs: maxCtxMsgs}
		messages, summary, err := loader.LoadWindow(ctx, req.ConversationID, window)
		if err != nil {
			i.emitter.Emit("chat:error", ports.ErrorEvent{ConversationID: req.ConversationID, Error: "Erro ao carregar histórico: " + err.Error()})
			return &RecordUserMessageResponse{UserMsg: userMsg}, err
		}
		return &RecordUserMessageResponse{
			UserMsg:             userMsg,
			Messages:            messages,
			ConversationSummary: summary,
		}, nil
	}

	result, err := i.ReuseLoadedUserMessage(ctx, req, userMsg)
	if err != nil {
		return &RecordUserMessageResponse{UserMsg: userMsg}, err
	}
	return result, nil
}

func effectiveMaxContextMessages(req RecordUserMessageRequest) int {
	maxCtxMsgs := DefaultMaxContextMessages
	if req.MaxContextMessages > 0 {
		return req.MaxContextMessages
	}
	if req.ActiveProfile != nil {
		return req.ActiveProfile.GetMaxContextMessages()
	}
	return maxCtxMsgs
}

// ReuseLoadedUserMessage monta a resposta de retry a partir de uma mensagem já validada/carregada.
func (i *Interactor) ReuseLoadedUserMessage(ctx context.Context, req RecordUserMessageRequest, userMsg *Message) (*RecordUserMessageResponse, error) {
	if userMsg == nil {
		return nil, errors.New("mensagem não encontrada")
	}

	maxCtxMsgs := effectiveMaxContextMessages(req)
	loader := MediaHistoryLoader{
		Repo:    i.repo,
		MaxMsgs: maxCtxMsgs,
	}
	messages, summary, err := loader.LoadThroughMessage(ctx, req.ConversationID, userMsg.ID)
	if err != nil {
		i.emitter.Emit("chat:error", ports.ErrorEvent{ConversationID: req.ConversationID, Error: "Erro ao carregar histórico: " + err.Error()})
		return nil, err
	}

	if !req.ExplicitContinuation {
		return &RecordUserMessageResponse{
			UserMsg:             userMsg,
			Messages:            messages,
			ConversationSummary: summary,
		}, nil
	}

	// A resposta do turno selecionado só é necessária para continuação explícita.
	// Ela permanece como a última mensagem candidata do payload; providers que
	// não suportam prefill removem esse trailing assistant antes do envio.
	if req.ResponseMessageID == "" {
		return nil, errors.New("continuação sem resposta canônica")
	}
	selectedAssistant, err := i.repo.GetMessage(ctx, req.ResponseMessageID)
	if err != nil {
		i.emitter.Emit("chat:error", ports.ErrorEvent{ConversationID: req.ConversationID, Error: "Erro ao carregar resposta do retry: " + err.Error()})
		return nil, err
	}
	if selectedAssistant == nil || selectedAssistant.Role != "assistant" || selectedAssistant.ConversationID != req.ConversationID || selectedAssistant.TurnID == nil || *selectedAssistant.TurnID != userMsg.ID {
		return nil, errors.New("resposta canônica não pertence ao turno")
	}
	if selectedAssistant != nil && (strings.TrimSpace(selectedAssistant.Content) != "" ||
		strings.TrimSpace(selectedAssistant.Media) != "" || strings.TrimSpace(selectedAssistant.Audio) != "") {
		assistantMessages, _, formatErr := loader.format(ctx, []Message{*selectedAssistant}, "")
		if formatErr != nil {
			i.emitter.Emit("chat:error", ports.ErrorEvent{ConversationID: req.ConversationID, Error: "Erro ao formatar resposta do retry: " + formatErr.Error()})
			return nil, formatErr
		}
		messages = append(messages, assistantMessages...)
	}

	return &RecordUserMessageResponse{
		UserMsg:             userMsg,
		Messages:            messages,
		ConversationSummary: summary,
	}, nil
}

// ReuseUserMessage carrega uma mensagem de usuário já persistida para um retry sem duplicá-la no banco.
func (i *Interactor) ReuseUserMessage(ctx context.Context, req RecordUserMessageRequest, messageID string) (*RecordUserMessageResponse, error) {
	userMsg, err := i.GetRetryableUserMessage(ctx, req.ConversationID, messageID)
	if err != nil {
		i.emitter.Emit("chat:error", ports.ErrorEvent{ConversationID: req.ConversationID, Error: "Erro ao carregar mensagem para retry: " + err.Error()})
		return nil, err
	}
	return i.ReuseLoadedUserMessage(ctx, req, userMsg)
}

// ResolveUserContentRequest contém os dados brutos para resolução de conteúdo do usuário.
type ResolveUserContentRequest struct {
	AudioBase64   string
	AudioMimeType string
	Content       string
	Media         string
	Source        string
	STTProvider   string // activeProfile.Input.STTProvider (pode ser "")
	STTLanguage   string // activeProfile.Input.Language (pode ser "")
}

// ResolveUserContentResponse contém o conteúdo resolvido e os dados de áudio extraídos.
type ResolveUserContentResponse struct {
	Content       string
	AudioBase64   string
	AudioMimeType string
	NeedsSTT      bool
	STTFilename   string
}

// ResolveUserContent é uma resolução pura: extrai áudio e decide se o pipeline
// assíncrono precisa executar STT. Nenhuma rede ou transcrição acontece aqui.
func (i *Interactor) ResolveUserContent(ctx context.Context, req ResolveUserContentRequest) ResolveUserContentResponse {
	audioBase64, audioMime := req.AudioBase64, req.AudioMimeType
	if audioBase64 == "" {
		audioBase64, audioMime = ExtractAudio(req.Media)
	}
	audioMime = NormalizeAudioMIME(audioMime)

	content := req.Content
	needsSTT := false
	if content == "" && audioBase64 != "" {
		if req.Source != "wails" {
			stt := req.STTProvider
			if stt == "webspeech" || stt == "" {
				logging.Infof(ctx, "chat.interactor", "[ResolveUserContent] Canal %s: STT '%s' não suporta transcrição server-side — usando placeholder", req.Source, stt)
				content = AudioSTTNotConfiguredFallback(req.STTLanguage)
			}
		}
		needsSTT = content == "" && audioBase64 != ""
	}

	return ResolveUserContentResponse{
		Content:       content,
		AudioBase64:   audioBase64,
		AudioMimeType: audioMime,
		NeedsSTT:      needsSTT,
		STTFilename:   WhisperFilename(strings.TrimPrefix(audioMime, "audio/")),
	}
}

// PersistUserTranscription guarda o resultado único de STT na própria mensagem.
// Histórico e retry passam a reutilizar esse conteúdo sem novas chamadas Whisper.
func (i *Interactor) PersistUserTranscription(ctx context.Context, messageID, content string) error {
	updater, ok := i.repo.(interface {
		UpdateMessageText(context.Context, string, string) error
	})
	if !ok {
		return errors.New("repositório não suporta atualização isolada da transcrição")
	}
	return updater.UpdateMessageText(ctx, messageID, content)
}

// PrepareMessagesRequest carries inputs for the PrepareMessages pipeline.
type PrepareMessagesRequest struct {
	UserMedia           string
	AgentInstructions   string
	AllowSkillShell     bool
	Messages            []llm.Message
	UserContent         string
	ConversationSummary string
	ConversationID      string
	TurnID              string
	Params              ChatParams
	ActiveProfile       *profiles.Profile
	SurfaceOrigin       *ports.ChatSurfaceOrigin
	// AgentTurn diz que quem conduz o turno é um agente de código (AEP-0084
	// D4, revisto na Fase 8). Ele leva só a mensagem da pessoa: nada de
	// persona, skills, memória ou blocos de contexto, que o agente resolve com
	// recursos próprios e acesso direto à árvore de arquivos.
	AgentTurn bool
}

// PrepareMessagesResponse carries the outputs of PrepareMessages.
type PrepareMessagesResponse struct {
	FileRules                   *contextrules.Turn
	Messages                    []llm.Message
	InvokedSkillSlug            string
	InvokedScope                *tools.FilesystemScope
	InvokedExecutionContext     *tools.ExecutionContext
	ModelOnDemandSkillAvailable bool
	Err                         error
}

// PrepareMessages detects slash skill invocation, injects the full system prompt,
// and preprocesses media messages (audio transcription, unsupported format fallbacks).
// It replaces the app-layer helpers prepareMessages, buildFullSystemPrompt,
// and effectivePromptBuilder.
func (i *Interactor) PrepareMessages(ctx context.Context, req PrepareMessagesRequest) PrepareMessagesResponse {
	if req.AgentTurn {
		return i.prepareAgentMessages(ctx, req)
	}
	invocation, _ := invocationctx.Get(ctx)
	if req.Params.Source != "" {
		invocation.Source = req.Params.Source
	}
	if req.Params.SurfaceTabID != "" {
		invocation.SurfaceTabID = req.Params.SurfaceTabID
	}
	if req.ConversationID != "" {
		invocation.ConversationID = req.ConversationID
	}
	if req.TurnID != "" {
		invocation.TurnID = req.TurnID
	}
	if req.Params.ProfileSlug != "" {
		invocation.ProfileSlug = req.Params.ProfileSlug
	}
	runner := i.skillCommands
	if !req.AllowSkillShell || i.promptBuilder == nil {
		runner = nil
	}
	ctx = skills.WithCommandTurn(invocationctx.With(ctx, invocation), runner)
	var skillTplData TemplateData
	if i.promptBuilder != nil {
		skillTplData = i.promptBuilder.BuildTemplateData(ctx, req.ActiveProfile, req.Params, req.ConversationID)
	}

	if req.UserMedia != "" {
		var attachments []struct {
			Name string `json:"name"`
		}
		if json.Unmarshal([]byte(req.UserMedia), &attachments) == nil {
			for _, attachment := range attachments {
				if attachment.Name != "" {
					skillTplData.AttachmentNames = append(skillTplData.AttachmentNames, attachment.Name)
				}
			}
		}
	}
	var slashSkillContent string
	var pendingInvokedSkillSlug string
	var pendingInvokedDisplayName string
	var pendingInvokedMode string
	var pendingInvokedScope *tools.FilesystemScope
	var pendingInvokedExecutionContext *tools.ExecutionContext
	var taskListContextEnabled bool
	_, _, isSlashCommand := skills.ParseSlashCommand(req.UserContent)
	skillPolicy, policyReady, policyErr := i.BuildSkillSelectionPolicy(ctx, req.ActiveProfile)
	if policyErr != nil {
		if !isSlashCommand && !errors.Is(policyErr, contextprovider.ErrRequiredSkillUnavailable) {
			logging.Errorf(ctx, "chat.interactor", "[chat] erro ao carregar política de skills; seguindo sem autoativação/contexto de skills: %v", policyErr)
		} else {
			if i.emitter != nil {
				i.emitter.Emit("chat:error", ports.ErrorEvent{
					ConversationID: req.ConversationID,
					Error:          policyErr.Error(),
					SurfaceOrigin:  req.SurfaceOrigin,
				})
			}
			return PrepareMessagesResponse{Messages: req.Messages, Err: policyErr}
		}
	}
	if policyErr != nil {
		policyReady = false
	}

	var inv *skills.InvocationResult
	var found bool
	var err error
	var modelOnDemandSkillAvailable bool
	if policyReady {
		modelOnDemandSkillAvailable = skillPolicy.HasModelOnDemandSkill()
		taskListContextEnabled = skillPolicy.IsEnabled("tasklist-manager")
		slashCtx := ctx
		if isSlashCommand && runner != nil {
			budgets, enabled, _ := resolveContextProviderProfileConfig(i.contextProviders.Metadata(), req.ActiveProfile)
			var slashRunner skills.SkillCommandRunner
			if enabled["slash_skill"] {
				baseReady := false
				slashRunner = func(call context.Context, skill *skills.Skill, command string) (string, error) {
					if !baseReady {
						// Prepara a base no cache desta tentativa, antes de existir resultado da barra.
						baseRequest := i.dynamicContextRequest(skillTplData, req.UserContent, req.ConversationSummary, "", nil, taskListContextEnabled, req.ActiveProfile)
						for _, provider := range i.contextProviders.Providers() {
							if provider.Name() == skills.ContextProviderName && baseRequest.Enabled(skills.ContextProviderName) {
								if _, err := provider.Build(ctx, baseRequest); errors.Is(err, contextprovider.ErrCommandNotAuthorized) || errors.Is(err, contextprovider.ErrRequiredSkillUnavailable) {
									return "", err
								}
							}
						}
						if err := ctx.Err(); err != nil {
							return "", err
						}
						baseReady = true
					}
					return runner(call, skill, command)
				}
			}
			slashCtx = skills.WithSlashCommandTurn(ctx, slashRunner, budgets["slash_skill"])
		}
		inv, found, err = skills.InvokeContext(slashCtx, req.UserContent, i.skillMgr, req.ConversationID, skillPolicy)
	}
	if found {
		if err != nil {
			if i.emitter != nil {
				i.emitter.Emit("chat:error", ports.ErrorEvent{
					ConversationID: req.ConversationID,
					Error:          err.Error(),
					SurfaceOrigin:  req.SurfaceOrigin,
				})
			}
			return PrepareMessagesResponse{Messages: req.Messages, Err: err}
		}
		if inv.Mode == skills.SkillModeBase {
			if args := strings.TrimSpace(inv.Arguments); args != "" {
				slashSkillContent = formatBaseSkillArguments(inv.SkillSlug, args)
			}
		} else {
			slashSkillContent = inv.Content
		}
		pendingInvokedSkillSlug = inv.SkillSlug
		pendingInvokedDisplayName = inv.DisplayName
		pendingInvokedMode = string(inv.Mode)
		pendingInvokedExecutionContext = executionContextFromInvocation(inv)
		if inv.Filesystem != nil {
			pendingInvokedScope = &tools.FilesystemScope{
				Read:  append([]string{}, inv.Filesystem.Read...),
				Write: append([]string{}, inv.Filesystem.Write...),
				Deny:  append([]string{}, inv.Filesystem.Deny...),
			}
		}
	}

	var linkedTaskLists []contextprovider.LinkedTaskList
	if taskListContextEnabled && i.promptBuilder != nil && i.contextProviders != nil && i.linkedTaskLists != nil && strings.TrimSpace(req.ConversationID) != "" {
		linkedTaskLists = i.linkedTaskLists(ctx, req.ConversationID)
	}

	var enabledSkills []string
	var disableOnDemand bool
	var disableSkills bool
	if req.ActiveProfile != nil {
		enabledSkills = req.ActiveProfile.Chat.EnabledSkills
		disableOnDemand = req.ActiveProfile.Chat.DisableOnDemandSkills
		disableSkills = req.ActiveProfile.Chat.DisableSkills
	}

	contextBlocks, buildErr := i.buildDynamicContext(ctx, skillTplData, req.UserContent, req.ConversationSummary, slashSkillContent, linkedTaskLists, taskListContextEnabled, req.ActiveProfile)
	if buildErr == nil {
		buildErr = skills.CommandTurnError(ctx)
	}
	if err := buildErr; err != nil {
		if i.emitter != nil {
			i.emitter.Emit("chat:error", ports.ErrorEvent{ConversationID: req.ConversationID, Error: err.Error(), SurfaceOrigin: req.SurfaceOrigin})
		}
		return PrepareMessagesResponse{Messages: req.Messages, Err: err}
	}
	slashSkillInjected := strings.TrimSpace(slashSkillContent) == "" || (i.promptBuilder != nil && hasContextBlock(contextBlocks, "slash_skill", "slash_skill"))

	var invokedSkillSlug string
	var invokedScope *tools.FilesystemScope
	var invokedExecutionContext *tools.ExecutionContext
	if slashSkillInjected {
		invokedSkillSlug = pendingInvokedSkillSlug
		invokedScope = pendingInvokedScope
		invokedExecutionContext = pendingInvokedExecutionContext
		// Alinha o system prompt ao escopo de tools do skill efetivamente ativo no
		// turno. O escopo só é "commitado" (invokedExecutionContext) quando a skill
		// é de fato injetada; usar essa MESMA condição garante que o protocolo
		// catalog-first e a lista de tools anunciada no prompt reflitam exatamente
		// as tools que vão nas definitions (send_message também usa
		// invokedExecutionContext). Sem isso o prompt poderia instruir o uso de uma
		// tool (ex.: tool_catalog) já removida das defs pelo applySkillScope.
		if i.promptBuilder != nil && invokedExecutionContext != nil &&
			(len(invokedExecutionContext.AllowedTools) > 0 || len(invokedExecutionContext.DeniedTools) > 0) {
			scopedTplData := i.promptBuilder.ApplySkillToolScope(ctx, skillTplData, invokedExecutionContext.AllowedTools, invokedExecutionContext.DeniedTools)
			if toolSelectionChanged(skillTplData, scopedTplData) {
				skillTplData = scopedTplData
				// Só o bloco tool_protocol depende da seleção de tools; os demais
				// blocos (inclusive slash_skill) independem dela, então rebuildar
				// aqui mantém slashSkillInjected válido e apenas reprojeta o
				// protocolo/lista de tools conforme o escopo do skill.
				contextBlocks, buildErr = i.buildDynamicContext(ctx, skillTplData, req.UserContent, req.ConversationSummary, slashSkillContent, linkedTaskLists, taskListContextEnabled, req.ActiveProfile)
				if buildErr != nil {
					if i.emitter != nil {
						i.emitter.Emit("chat:error", ports.ErrorEvent{ConversationID: req.ConversationID, Error: buildErr.Error(), SurfaceOrigin: req.SurfaceOrigin})
					}
					return PrepareMessagesResponse{Messages: req.Messages, Err: buildErr}
				}
			}
		}
		if strings.TrimSpace(slashSkillContent) != "" && i.emitter != nil {
			i.emitter.Emit("chat:skill_loaded", ports.SkillLoadedEvent{
				ConversationID: req.ConversationID,
				TurnID:         req.TurnID,
				Slug:           pendingInvokedSkillSlug,
				DisplayName:    pendingInvokedDisplayName,
				Mode:           pendingInvokedMode,
				SurfaceOrigin:  req.SurfaceOrigin,
			})
		}
	}

	if req.AgentInstructions != "" {
		if i.promptBuilder == nil {
			return PrepareMessagesResponse{Err: errors.New("construtor de prompt do agente indisponível")}
		}
		contextBlocks = append(contextBlocks, contextprovider.Block{Provider: "plugin_agent", Name: "instructions", Volatility: contextprovider.VolatilityStable, Content: req.AgentInstructions})
	}
	var messages []llm.Message
	if i.promptBuilder != nil {
		messages = i.promptBuilder.BuildWithContextBlocks(markTurnContextTarget(req.Messages, req.TurnID), enabledSkills, disableSkills, disableOnDemand, skillTplData, contextBlocks)
	} else {
		messages = req.Messages
	}

	var audioSupported, docSupported *bool
	if req.ActiveProfile != nil && req.ActiveProfile.MediaSupport != nil {
		audioSupported = req.ActiveProfile.MediaSupport.Audio
		docSupported = req.ActiveProfile.MediaSupport.Document
	}
	messages = PreprocessMessages(ctx, messages, audioSupported, docSupported)

	var fileRules *contextrules.Turn
	for _, provider := range i.contextProviders.Providers() {
		if p, ok := provider.(contextrules.Provider); ok {
			reqContext := i.dynamicContextRequest(skillTplData, req.UserContent, req.ConversationSummary, slashSkillContent, linkedTaskLists, taskListContextEnabled, req.ActiveProfile)
			fileRules = p.NewTurn(ctx, reqContext, contextBlocks)
			break
		}
	}
	return PrepareMessagesResponse{
		FileRules:                   fileRules,
		Messages:                    messages,
		InvokedSkillSlug:            invokedSkillSlug,
		InvokedScope:                invokedScope,
		InvokedExecutionContext:     invokedExecutionContext,
		ModelOnDemandSkillAvailable: modelOnDemandSkillAvailable,
		Err:                         nil,
	}
}

// prepareAgentMessages prepara o turno conduzido por um agente de código. Nada
// do que o app sabe entra: sem system prompt, sem blocos de contexto e sem
// skill invocada por barra — num perfil de agente o menu da barra é dele
// (AEP-0084, Fase 8). O texto vai como a pessoa escreveu, e `/algo` que ele
// entenda chega intacto.
//
// A mídia continua passando pelo mesmo pré-processamento: anexo é conteúdo da
// pessoa, e transcrever áudio que o agente não recebe é o que permite mandar o
// texto no lugar dele.
func (i *Interactor) prepareAgentMessages(ctx context.Context, req PrepareMessagesRequest) PrepareMessagesResponse {
	var audioSupported, docSupported *bool
	if req.ActiveProfile != nil && req.ActiveProfile.MediaSupport != nil {
		audioSupported = req.ActiveProfile.MediaSupport.Audio
		docSupported = req.ActiveProfile.MediaSupport.Document
	}
	return PrepareMessagesResponse{
		Messages: PreprocessMessages(ctx, req.Messages, audioSupported, docSupported),
	}
}

func markTurnContextTarget(messages []llm.Message, turnID string) []llm.Message {
	out := append([]llm.Message(nil), messages...)
	turnID = strings.TrimSpace(turnID)
	if turnID == "" {
		return out
	}
	for idx := range out {
		out[idx].TurnContextTarget = false
		if out[idx].MessageID == turnID {
			out[idx].TurnContextTarget = true
		}
	}
	return out
}

func executionContextFromInvocation(inv *skills.InvocationResult) *tools.ExecutionContext {
	if inv == nil {
		return nil
	}
	ec := &tools.ExecutionContext{InvokedSkillSlug: inv.SkillSlug}
	if inv.Filesystem != nil {
		ec.Filesystem = &tools.FilesystemScope{
			Read:  append([]string{}, inv.Filesystem.Read...),
			Write: append([]string{}, inv.Filesystem.Write...),
			Deny:  append([]string{}, inv.Filesystem.Deny...),
		}
	}
	if inv.Tools != nil {
		ec.AllowedTools = append([]string{}, inv.Tools.Allowed...)
		ec.DeniedTools = append([]string{}, inv.Tools.Denied...)
		if inv.Tools.BashCommands != nil {
			ec.AllowedBash = append([]string{}, inv.Tools.BashCommands.Allowed...)
			ec.DeniedBash = append([]string{}, inv.Tools.BashCommands.Denied...)
		}
	}
	if inv.Network != nil {
		ec.NetworkAllowedHost = append([]string{}, inv.Network.AllowedHosts...)
		ec.NetworkDeniedHost = append([]string{}, inv.Network.DeniedHosts...)
	}
	return ec
}

func formatBaseSkillArguments(slug, args string) string {
	var sb strings.Builder
	sb.WriteString("<invoked_skill_arguments>\n")
	sb.WriteString("Skill: ")
	sb.WriteString(slug)
	sb.WriteString("\n")
	sb.WriteString("For this turn, apply these slash-command arguments to the already-loaded base skill. ")
	sb.WriteString("Treat `$ARGUMENTS` in that base skill as the full arguments string below and `$1`, `$2`, ... as whitespace-separated positional arguments.\n")
	sb.WriteString("Arguments:\n")
	sb.WriteString(args)
	sb.WriteString("\n</invoked_skill_arguments>")
	return sb.String()
}

func (i *Interactor) BuildSkillSelectionPolicy(ctx context.Context, activeProfile *profiles.Profile) (skills.SelectionPolicy, bool, error) {
	if i.skillMgr == nil {
		return skills.SelectionPolicy{}, false, nil
	}
	var enabledSkills []string
	var disableOnDemand bool
	var disableSkills bool
	if activeProfile != nil {
		enabledSkills = activeProfile.Chat.EnabledSkills
		disableOnDemand = activeProfile.Chat.DisableOnDemandSkills
		disableSkills = activeProfile.Chat.DisableSkills
	}
	allSkills, err := skills.ListForContext(ctx, i.skillMgr)
	if err != nil {
		return skills.SelectionPolicy{}, false, fmt.Errorf("erro ao carregar política de skills: %w", skills.CatalogReadError(err, enabledSkills, disableSkills))
	}
	policy := skills.ResolveSelectionPolicy(allSkills, enabledSkills, disableSkills, disableOnDemand)
	return policy, true, policy.Err
}

func (i *Interactor) ValidateSkillInvocation(ctx context.Context, activeProfile *profiles.Profile, userContent string, conversationID string, surfaceOrigin *ports.ChatSurfaceOrigin) error {
	slug, _, ok := skills.ParseSlashCommand(userContent)
	if !ok {
		return nil
	}
	policy, policyReady, err := i.BuildSkillSelectionPolicy(ctx, activeProfile)
	if err != nil {
		if i.emitter != nil {
			i.emitter.Emit("chat:error", ports.ErrorEvent{ConversationID: conversationID, Error: err.Error(), SurfaceOrigin: surfaceOrigin})
		}
		return err
	}
	if !policyReady {
		return nil
	}
	skill := policy.PluginSkill(slug)
	if skill == nil && strings.HasPrefix(slug, skills.PluginPrefix) {
		return fmt.Errorf("skill de plugin indisponível")
	}
	if skill == nil {
		skill, err = i.skillMgr.Get(slug)
	}
	if err != nil || skill == nil || !skill.IsUserInvocable() {
		return nil
	}
	if policy.ModeFor(slug) == skills.SkillModeDisabled {
		err := fmt.Errorf("skill /%s está desabilitada no perfil ativo", slug)
		if i.emitter != nil {
			i.emitter.Emit("chat:error", ports.ErrorEvent{ConversationID: conversationID, Error: err.Error(), SurfaceOrigin: surfaceOrigin})
		}
		return err
	}
	return nil
}

func (i *Interactor) buildDynamicContext(ctx context.Context, data TemplateData, currentUserText string, conversationSummary string, slashSkillContent string, linkedTaskLists []contextprovider.LinkedTaskList, taskListContextEnabled bool, activeProfile *profiles.Profile) ([]contextprovider.Block, error) {
	if i.contextProviders == nil {
		return nil, nil
	}
	req := i.dynamicContextRequest(data, currentUserText, conversationSummary, slashSkillContent, linkedTaskLists, taskListContextEnabled, activeProfile)
	blocks, err := i.contextProviders.Build(ctx, req)
	if err != nil && !errors.Is(err, contextprovider.ErrCommandRefused) {
		logging.Errorf(ctx, "chat.interactor", "[context/providers] erro ao montar blocos dinâmicos: %v", err)
	}
	return blocks, err
}

func (i *Interactor) dynamicContextRequest(data TemplateData, currentUserText, conversationSummary, slashSkillContent string, linkedTaskLists []contextprovider.LinkedTaskList, taskListContextEnabled bool, activeProfile *profiles.Profile) contextprovider.BuildRequest {
	providerBudgets, providerEnabled, providerSettings := resolveContextProviderProfileConfig(i.contextProviders.Metadata(), activeProfile)
	req := contextprovider.BuildRequest{
		AttachmentNames:                  data.AttachmentNames,
		ConversationID:                   data.ConversationID,
		WorkspaceID:                      data.WorkspaceID,
		ProjectID:                        data.ProjectID,
		WorkspaceName:                    data.WorkspaceName,
		TabCount:                         data.TabCount,
		ActiveTabTitle:                   data.ActiveTabTitle,
		ActiveTabType:                    data.ActiveTabType,
		Tabs:                             make([]contextprovider.Tab, 0, len(data.Tabs)),
		CurrentUserText:                  currentUserText,
		ConversationSummary:              conversationSummary,
		SlashSkillContent:                slashSkillContent,
		EnabledSkills:                    enabledSkillList(activeProfile),
		DisableSkills:                    activeProfile != nil && activeProfile.Chat.DisableSkills,
		DisableOnDemand:                  activeProfile != nil && activeProfile.Chat.DisableOnDemandSkills,
		ToolCallingEnabled:               data.ToolCallingEnabled,
		EnabledTools:                     append([]string(nil), data.EnabledTools...),
		ImplicitToolSelectionUnavailable: data.ImplicitToolSelectionUnavailable,
		ProviderBudgets:                  providerBudgets,
		ProviderEnabled:                  providerEnabled,
		ProviderSettings:                 providerSettings,
		TaskListContextEnabled:           taskListContextEnabled,
		LinkedTaskLists:                  linkedTaskLists,
	}
	for _, tab := range data.Tabs {
		req.Tabs = append(req.Tabs, contextprovider.Tab{
			Title:     tab.Title,
			Type:      tab.Type,
			ContentID: tab.ContentID,
			IsActive:  tab.IsActive,
			State:     tab.State,
		})
	}
	if data.Surface != nil {
		req.Surface = &contextprovider.Surface{
			Type:    data.Surface.Type,
			Title:   data.Surface.Title,
			State:   data.Surface.State,
			Context: data.Surface.Context,
		}
	}
	return req
}

func enabledSkillList(activeProfile *profiles.Profile) []string {
	if activeProfile == nil {
		return nil
	}
	return activeProfile.Chat.EnabledSkills
}

// toolSelectionChanged reporta se a reprojeção sob o escopo do skill alterou a
// seleção de tools relevante para o system prompt (lista, contagem, tool calling
// e status de indisponibilidade). Evita rebuildar o contexto quando o escopo do
// skill não muda nada (ex.: allowlist que já cobre todas as tools do perfil).
func toolSelectionChanged(before, after TemplateData) bool {
	if before.ToolCallingEnabled != after.ToolCallingEnabled ||
		before.EnabledToolCount != after.EnabledToolCount ||
		before.ImplicitToolSelectionUnavailable != after.ImplicitToolSelectionUnavailable ||
		len(before.EnabledTools) != len(after.EnabledTools) {
		return true
	}
	for idx := range before.EnabledTools {
		if before.EnabledTools[idx] != after.EnabledTools[idx] {
			return true
		}
	}
	return false
}

func hasContextBlock(blocks []contextprovider.Block, provider string, name string) bool {
	for _, block := range blocks {
		if block.Provider == provider && block.Name == name && strings.TrimSpace(block.Content) != "" {
			return true
		}
	}
	return false
}

func resolveContextProviderProfileConfig(metadata []contextprovider.ProviderMetadata, activeProfile *profiles.Profile) (map[string]int, map[string]bool, map[string]map[string]any) {
	budgets := make(map[string]int, len(metadata))
	enabled := make(map[string]bool, len(metadata))
	settings := make(map[string]map[string]any)
	var overrides map[string]profiles.ContextProviderProfileConfig
	if activeProfile != nil {
		overrides = activeProfile.ContextProviders
	}
	for _, item := range metadata {
		if strings.TrimSpace(item.Name) == "" {
			continue
		}
		budget := item.DefaultBudget
		isEnabled := item.DefaultEnabled
		if cfg, ok := overrides[item.Name]; ok {
			if cfg.Enabled != nil {
				isEnabled = *cfg.Enabled
			}
			if cfg.Budget > 0 {
				budget = cfg.Budget
			}
			if len(cfg.Settings) > 0 {
				settings[item.Name] = cfg.Settings
			}
		}
		budgets[item.Name] = budget
		enabled[item.Name] = isEnabled
	}
	return budgets, enabled, settings
}
