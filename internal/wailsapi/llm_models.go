package wailsapi

import (
	"context"
	"sync"

	"assistente/internal/database"
	"assistente/internal/llm"
	"assistente/internal/llmcapabilities"
	"assistente/internal/llmcatalog"
	"assistente/internal/logging"
	"assistente/internal/profiles"
	"assistente/internal/providers"
)

// LLMModelsHooks agrupa side effects do App que o bind não deve conhecer
// diretamente (AEP-0088). O mapa de streaming permanece no *App — o bind só
// dispara cancel via hook (sem duplicar estado).
type LLMModelsHooks struct {
	// CancelStreaming cancela o streaming LLM em andamento para a conversa
	// (streamMgr.Cancel). Semântica fire-and-forget no App; o bind só propaga
	// erro de auth/wire.
	CancelStreaming func(conversationID string)
	// CancelExecution cancela somente a execução identificada, inclusive em espera.
	CancelExecution func(conversationID, executionID string)
}

// LLMModels é o bind Wails do domínio llm_models (AEP-0088): catálogo/lista de
// modelos, refresh e cancel de streaming. CRUD de provedores fica em LLMProviders.
// Auth só via WithUser.
type LLMModels struct {
	mu           sync.RWMutex
	session      Session
	providerSvc  *providers.Service
	profileMgr   *profiles.Manager
	capabilities *database.LLMModelCapabilitiesRepository
	hooks        LLMModelsHooks
}

// NewLLMModels cria o bind vazio; AttachLLMModels preenche deps no startup.
func NewLLMModels() *LLMModels {
	return &LLMModels{}
}

// AttachLLMModels associa Session, provider service, profile manager e hooks.
// Função de pacote (não método) para não entrar no Bind do Wails.
func AttachLLMModels(
	api *LLMModels,
	session Session,
	providerSvc *providers.Service,
	profileMgr *profiles.Manager,
	hooks LLMModelsHooks,
	capabilities *database.LLMModelCapabilitiesRepository,
) {
	if api == nil {
		return
	}
	api.mu.Lock()
	defer api.mu.Unlock()
	api.session = session
	api.providerSvc = providerSvc
	api.profileMgr = profileMgr
	api.capabilities = capabilities
	api.hooks = hooks
}

func (m *LLMModels) deps() (Session, *providers.Service, *profiles.Manager, LLMModelsHooks, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	if m.session == nil || m.providerSvc == nil || m.profileMgr == nil {
		return nil, nil, nil, LLMModelsHooks{}, ErrLLMModelsNotWired
	}
	return m.session, m.providerSvc, m.profileMgr, m.hooks, nil
}

// GetModels retorna a lista de modelos do provedor do perfil ativo.
func (m *LLMModels) GetModels() ([]string, error) {
	session, providerSvc, profileMgr, _, err := m.deps()
	if err != nil {
		return nil, err
	}
	return WithUser(session, func(ctx context.Context) ([]string, error) {
		activeProfile, _ := profileMgr.GetActive()
		return providerSvc.GetModels(ctx, activeProfile)
	})
}

// GetModelsByProvider retorna a lista de modelos de um provedor específico.
func (m *LLMModels) GetModelsByProvider(providerID string) ([]string, error) {
	session, providerSvc, _, _, err := m.deps()
	if err != nil {
		return nil, err
	}
	return WithUser(session, func(ctx context.Context) ([]string, error) {
		return providerSvc.GetModelsByProvider(ctx, providerID)
	})
}

// RefreshModels relista os modelos do provedor ativo descartando cache (AEP-0084 D6).
func (m *LLMModels) RefreshModels() ([]string, error) {
	session, providerSvc, profileMgr, _, err := m.deps()
	if err != nil {
		return nil, err
	}
	return WithUser(session, func(ctx context.Context) ([]string, error) {
		activeProfile, _ := profileMgr.GetActive()
		return providerSvc.RefreshModels(ctx, activeProfile)
	})
}

// RefreshModelsByProvider é o mesmo para um provedor escolhido pelo identificador.
func (m *LLMModels) RefreshModelsByProvider(providerID string) ([]string, error) {
	session, providerSvc, _, _, err := m.deps()
	if err != nil {
		return nil, err
	}
	return WithUser(session, func(ctx context.Context) ([]string, error) {
		return providerSvc.RefreshModelsByProvider(ctx, providerID)
	})
}

// GetModelCatalogByProvider lista modelos com rótulo legível e flag de agente (AEP-0084).
func (m *LLMModels) GetModelCatalogByProvider(providerID string) (llm.ModelCatalog, error) {
	session, providerSvc, _, _, err := m.deps()
	if err != nil {
		return llm.ModelCatalog{}, err
	}
	return WithUser(session, func(ctx context.Context) (llm.ModelCatalog, error) {
		return providerSvc.GetModelCatalogByProvider(ctx, providerID)
	})
}

// GetProfileChatParameterContract resolve parâmetros catalogados e restrições
// aprendidas para o modelo e o formato do provedor autenticado.
func (m *LLMModels) GetProfileChatParameterContract(providerID, remoteModelID string) (map[string]llmcatalog.Parameter, error) {
	session, providerSvc, _, _, err := m.deps()
	if err != nil {
		return nil, err
	}
	m.mu.RLock()
	capabilities := m.capabilities
	m.mu.RUnlock()
	if capabilities == nil {
		return nil, ErrLLMModelsNotWired
	}
	return WithUser(session, func(ctx context.Context) (map[string]llmcatalog.Parameter, error) {
		resolvedProfile := providerSvc.ResolveProfileDefaults(ctx, &profiles.Profile{
			Chat: profiles.ChatConfig{LLMProvider: providerID, Model: remoteModelID},
		})
		if resolvedProfile != nil {
			providerID = resolvedProfile.Chat.LLMProvider
			remoteModelID = resolvedProfile.Chat.Model
		}
		client, provider, err := providerSvc.GetChatProviderWithConfigSnapshot(ctx, providerID)
		if err != nil {
			logging.Warnf(ctx, "wailsapi.llm-models", "Falha ao resolver a conexão para os parâmetros do perfil: provider_id=%q model_id=%q", providerID, remoteModelID)
			return nil, err
		}
		if provider == nil {
			return nil, ErrLLMModelsNotWired
		}
		if remoteModelID == "" {
			return providerSvc.ChatParameterContract(ctx, client, provider, "", nil), nil
		}
		var capability llmcapabilities.Capability
		switch provider.GetAPIFormat() {
		case llm.APIFormatOpenAI:
			capability = llmcapabilities.CapabilityChatCompletions
		case llm.APIFormatOpenAIResponses:
			capability = llmcapabilities.CapabilityResponses
		default:
			return providerSvc.ChatParameterContract(ctx, client, provider, remoteModelID, nil), nil
		}
		unsupported, err := capabilities.ListUnsupportedFieldCodesForProviderModel(ctx, providerID, remoteModelID, capability, provider.CompatibilityRevision)
		if err != nil {
			logging.Warnf(ctx, "wailsapi.llm-models", "Falha ao consultar compatibilidade do perfil: provider_id=%q model_id=%q revision=%d", providerID, remoteModelID, provider.CompatibilityRevision)
			return nil, err
		}
		fields := providerSvc.ChatParameterContract(ctx, client, provider, remoteModelID, unsupported)
		if field := fields["reasoning_effort"]; field.Support != "unsupported" && len(field.Choices) == 0 {
			logging.Infof(ctx, "wailsapi.llm-models", "Consulta de parâmetros sem níveis enumerados: provider_id=%q server_profile_id=%q api_format=%q model_id=%q suporte=%q", providerID, provider.ServerProfileID, provider.GetAPIFormat(), remoteModelID, field.Support)
		}
		return fields, nil
	})
}

// RefreshModelCatalogByProvider é o mesmo descartando cache do provedor (AEP-0084 D6).
func (m *LLMModels) RefreshModelCatalogByProvider(providerID string) (llm.ModelCatalog, error) {
	session, providerSvc, _, _, err := m.deps()
	if err != nil {
		return llm.ModelCatalog{}, err
	}
	return WithUser(session, func(ctx context.Context) (llm.ModelCatalog, error) {
		return providerSvc.RefreshModelCatalogByProvider(ctx, providerID)
	})
}

// CancelStreamingForConversation cancela o streaming LLM em andamento para uma
// conversa (barge-in SIP/UI). Erro de auth/wire (inclui hook ausente); o cancel
// em si não falha.
func (m *LLMModels) CancelStreamingForConversation(conversationID string) error {
	session, _, _, hooks, err := m.deps()
	if err != nil {
		return err
	}
	_, err = WithUser(session, func(_ context.Context) (struct{}, error) {
		if hooks.CancelStreaming == nil {
			return struct{}{}, ErrLLMModelsNotWired
		}
		hooks.CancelStreaming(conversationID)
		return struct{}{}, nil
	})
	return err
}

// CancelStreamingExecution cancela uma execução específica sem descartar a fila.
// O cancelamento não retorna erro; o bind propaga apenas falhas de auth/wiring.
func (m *LLMModels) CancelStreamingExecution(conversationID, executionID string) error {
	session, _, _, hooks, err := m.deps()
	if err != nil {
		return err
	}
	_, err = WithUser(session, func(_ context.Context) (struct{}, error) {
		if hooks.CancelExecution == nil {
			return struct{}{}, ErrLLMModelsNotWired
		}
		hooks.CancelExecution(conversationID, executionID)
		return struct{}{}, nil
	})
	return err
}
