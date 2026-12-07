package providers

import (
	"assistente/internal/logging"
	"assistente/internal/oauthflow"
	"assistente/internal/oauthintegrations"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"gorm.io/gorm"
	"io"
	"net/http"
	"net/url"
	"reflect"
	"strings"
	"sync"
	"time"

	"assistente/internal/acp"
	"assistente/internal/acpregistry"
	"assistente/internal/credentials"
	"assistente/internal/database"
	"assistente/internal/llm"
	"assistente/internal/llmcatalog"
	"assistente/internal/profiles"
)

// CredentialManager abstrai o gerenciador de credenciais para o service.
// Permite testar sem o credentials.Manager concreto se necessário.
type CredentialManager interface {
	RegisterPatternWithContext(ctx context.Context, pattern string, auth *credentials.AuthConfig) error
	GetByPattern(pattern string) (*credentials.AuthConfig, error)
	GetByPatternWithContext(ctx context.Context, pattern string) (*credentials.AuthConfig, error)
	GetConfigByPatternWithContext(ctx context.Context, pattern string) (*credentials.AuthConfig, error)
	DeletePattern(ctx context.Context, pattern string) error
}

// ServiceConfig contém as dependências externas do Service.
type ServiceConfig struct {
	// SkipBootRepairs hidrata o registro e resolve o padrão sem reparar o cadastro no banco.
	SkipBootRepairs bool
	Registry        *llm.ProviderRegistry
	CredMgr         CredentialManager
	Store           ProviderStore
	// RateLimiter aplica rate limiting por usuário nas chamadas de geração ao
	// provedor LLM (Issue #27 / AEP-0065). Opcional: nil = sem limite.
	RateLimiter *llm.RateLimiter
	// RateLimitKeyFunc extrai a chave de limite (tipicamente o userID) do
	// contexto. Opcional: nil cai na chave global do limitador.
	RateLimitKeyFunc func(context.Context) string
	// RateLimitPolicyResolver carrega a política atual e normaliza o slug do
	// perfil antes de cada chamada. Opcional: sem ele, usa ChatParams/defaults.
	RateLimitPolicyResolver llm.RateLimitPolicyResolver
	// ACPManager é o serviço dono dos processos e das sessões dos agentes de
	// código (AEP-0084 D3). Opcional: sem ele um provedor ACP recusa o turno
	// explicando que o serviço não está de pé, em vez de subir um agente por
	// conta própria a cada chamada de GetChatProvider.
	ACPManager *acp.Manager
	// CatalogSnapshot fornece o último catálogo validado disponível. Pode
	// retornar um snapshot vazio durante o primeiro startup/offline; nesse caso
	// as fábricas recusam presets indisponíveis; a configuração manual permanece disponível.
	CatalogSnapshot func() llmcatalog.Snapshot
}

// Service encapsula a lógica de negócio de gerenciamento de provedores LLM.
// Não depende de Wails — é testável de forma isolada.
type Service struct {
	chatGPTDirectory chatGPTDirectoryCache
	skipBootRepairs  bool
	publicationMu    sync.Mutex
	oauth            *oauthflow.Service
	oauthMu          sync.Mutex
	oauthAttempts    map[string]context.CancelFunc
	registry         *llm.ProviderRegistry
	credMgr          CredentialManager
	store            ProviderStore
	rateLimiter      *llm.RateLimiter
	rateLimitKeyFunc func(context.Context) string
	rateLimitPolicy  llm.RateLimitPolicyResolver
	acpMgr           *acp.Manager
	catalogSnapshot  func() llmcatalog.Snapshot
}

// Count retorna o número de provedores no store.
func (s *Service) Count(ctx context.Context) (int, error) {
	return s.store.Count(ctx)
}

// NewService cria um Service com as dependências injetadas.
func NewService(cfg ServiceConfig) *Service {
	oauth := oauthflow.New(oauthintegrations.ChatGPT())
	if mgr, ok := cfg.CredMgr.(*credentials.Manager); ok {
		mgr.SetOAuthService(oauth)
	}
	return &Service{
		oauth: oauth, oauthAttempts: make(map[string]context.CancelFunc),
		registry:         cfg.Registry,
		skipBootRepairs:  cfg.SkipBootRepairs,
		credMgr:          cfg.CredMgr,
		store:            cfg.Store,
		rateLimiter:      cfg.RateLimiter,
		rateLimitKeyFunc: cfg.RateLimitKeyFunc,
		rateLimitPolicy:  cfg.RateLimitPolicyResolver,
		acpMgr:           cfg.ACPManager,
		catalogSnapshot:  cfg.CatalogSnapshot,
	}
}

// ============================================================================
// URL / Hostname helpers
// ============================================================================

// ExtractHostname extrai o hostname de uma base URL para uso como padrão de credencial.
func ExtractHostname(baseURL string) (string, error) {
	if baseURL == "" {
		return "", fmt.Errorf("base_url vazio")
	}
	parsed, err := url.Parse(baseURL)
	if err != nil {
		return "", fmt.Errorf("base_url inválido: %w", err)
	}
	host := strings.ToLower(parsed.Hostname())
	if host == "" {
		return "", fmt.Errorf("host não encontrado no base_url")
	}
	return host, nil
}

// ============================================================================
// Persistence
// ============================================================================

// Save persists generic providers. OAuth consumers have transactional lifecycle
// methods and must never be overwritten by an unrelated registry snapshot.
func (s *Service) Save(ctx context.Context) error {
	s.publicationMu.Lock()
	defer s.publicationMu.Unlock()
	return s.save(ctx)
}

func (s *Service) save(ctx context.Context) error {
	var generic []*llm.ProviderConfig
	for _, provider := range s.registry.List() {
		if provider.Type != llm.ProviderChatGPT && !strings.HasPrefix(provider.CredentialPattern, "oauth:") {
			generic = append(generic, provider)
		}
	}
	return s.store.Save(ctx, generic)
}

// Load carrega provedores do store para o registry.
func (s *Service) Load(ctx context.Context) error {
	s.publicationMu.Lock()
	defer s.publicationMu.Unlock()
	providers, err := s.store.Load(ctx)
	if err != nil {
		return err
	}
	if !s.skipBootRepairs && len(providers) == 0 {
		return fmt.Errorf("nenhum provedor encontrado")
	}

	needsSave := false
	for _, p := range providers {
		// Materializa api_format inferido para providers existentes sem valor explícito.
		// Evita log repetitivo de inferência a cada chamada de GetAPIFormat().
		if p.APIFormat == "" {
			inferred := p.GetAPIFormat()
			p.APIFormat = inferred
			needsSave = true
			logging.Infof(ctx, "providers.service", "[providers] api_format de '%s' materializado como %q", p.Name, inferred)
		}
		if err := s.registry.Register(p); err != nil {
			if errors.Is(err, llm.ErrInsecureHTTPAuthorizationRequired) {
				if pendingErr := s.registry.RegisterPendingAuthorization(p); pendingErr == nil {
					logging.Warnf(ctx, "providers.service", "[providers] Provedor '%s' carregado aguardando aceite explícito para HTTP remoto", p.ID)
					continue
				} else {
					logging.Errorf(ctx, "providers.service", "[providers] Erro ao preservar provedor '%s' para reautorização: %v", p.ID, pendingErr)
				}
			} else if errors.Is(err, llm.ErrInvalidProviderBaseURL) {
				if pendingErr := s.registry.RegisterPendingInvalidBaseURL(p); pendingErr == nil {
					logging.Warnf(ctx, "providers.service", "[providers] Provedor '%s' carregado aguardando correção da URL", p.ID)
					continue
				} else {
					logging.Errorf(ctx, "providers.service", "[providers] Erro ao preservar provedor '%s' para correção da URL: %v", p.ID, pendingErr)
				}
			}
			logging.Errorf(ctx, "providers.service", "[providers] Erro ao registrar provedor '%s': %v", p.ID, err)
		}
	}
	logging.Infof(ctx, "providers.service", "[providers] %d provedor(es) carregado(s) do store", len(providers))
	if s.skipBootRepairs {
		return nil
	}
	s.ensureDefault(ctx)

	// Persistir api_format materializado para não repetir inferência no próximo boot
	if needsSave {
		if err := s.save(ctx); err != nil {
			logging.Errorf(ctx, "providers.service", "[providers] Erro ao persistir api_format materializado: %v", err)
		}
	}
	return nil
}

// EnsureDefault garante que pelo menos um provedor está marcado como padrão.
// Chamado automaticamente após Load. Seguro executar múltiplas vezes.
func (s *Service) EnsureDefault(ctx context.Context) {
	s.publicationMu.Lock()
	defer s.publicationMu.Unlock()
	s.ensureDefault(ctx)
}

func (s *Service) ensureDefault(ctx context.Context) {
	defaultProv, err := s.store.GetDefault(ctx)
	if err == nil && defaultProv != nil {
		return
	}

	var first *llm.ProviderConfig
	for _, candidate := range s.registry.List() {
		if !candidate.RequiresExplicitDefault {
			first = candidate
			break
		}
	}
	if first == nil {
		return
	}
	logging.Warnf(ctx, "providers.service", "[providers] Nenhum provedor default — marcando '%s' como default", first.Name)

	if err := s.store.SetDefault(ctx, first.ID); err != nil {
		logging.Errorf(ctx, "providers.service", "[providers] Erro ao definir default: %v", err)
		return
	}
	first.IsDefault = true

	if first.Type != llm.ProviderChatGPT && !strings.HasPrefix(first.CredentialPattern, "oauth:") && first.DefaultModel == "" && first.Model != "" {
		first.DefaultModel = first.Model
		// Persiste o DefaultModel preenchido
		if err := s.store.Save(ctx, []*llm.ProviderConfig{first}); err != nil {
			logging.Errorf(ctx, "providers.service", "[providers] Erro ao salvar DefaultModel: %v", err)
		}
	}
}

// ============================================================================
// CRUD
// ============================================================================

// CreateRequest contém os dados para criar um provedor.
type CreateRequest struct {
	CredentialFromProviderID  string
	Credential                *CredentialSpec
	AuthMode                  string
	ID                        string
	Name                      string
	Type                      string
	APIFormat                 string
	ServerProfileID           string
	ModelAliases              map[string]string
	InsecureHTTPAuthorizedURL string
	BaseURL                   string
	APIKey                    string
	StreamIdleTimeoutSeconds  int
	DefaultModel              string
	ReasoningContentMode      string
	// ACPCommand, ACPArgs e ACPEnv valem quando APIFormat é acp: é assim que
	// o agente de código é endereçado, no lugar de BaseURL e APIKey.
	ACPCommand string
	ACPArgs    []string
	ACPEnv     map[string]string
	// ACPCredentialEnv são os pares de variável de ambiente e padrão do cofre
	// que o agente recebe ao subir (AEP-0086 D12). Vazio — o padrão — é o
	// ambiente de sempre: o app não injeta credencial nenhuma.
	ACPCredentialEnv map[string]string
	// ACPAgentID diz qual agente do registro é este provedor (AEP-0086 D11).
	// Vazio é agente configurado à mão, que continua sendo caminho válido.
	ACPAgentID string
}

// CreateResult contém os dados retornados após criar um provedor.
type CreateResult struct {
	Provider             *llm.ProviderConfig
	CredentialPattern    string
	CredentialConfigured bool
}

func defaultAuthModeForProviderType(providerType llm.ProviderType) llm.AuthMode {
	switch providerType {
	case llm.ProviderLocalAI:
		return llm.AuthModeOptional
	case llm.ProviderOllama, llm.ProviderLlamaCPP:
		return llm.AuthModeNone
	default:
		return ""
	}
}

func normalizeProviderAuthMode(p *llm.ProviderConfig) {
	if p == nil || p.AuthMode != "" {
		return
	}
	p.AuthMode = defaultAuthModeForProviderType(p.Type)
}

func normalizeProviderAPIFormat(p *llm.ProviderConfig) {
	if p == nil {
		return
	}
	switch p.Type {
	case llm.ProviderLocalAI, llm.ProviderOllama, llm.ProviderLlamaCPP:
		if p.APIFormat == "" || p.APIFormat == llm.APIFormatOpenAIResponses {
			p.APIFormat = llm.APIFormatOpenAI
		}
	}
}

// normalizeProviderACP tira do provedor de agente o que só existe para
// provedor HTTP. A URL sai junto: um agente não tem endereço, e um endereço
// herdado de quando o provedor era HTTP viraria fantasma no banco — ninguém o
// usa, e quem for depurar a linha vai acreditar nele. Sem URL também não há
// hostname para casar credencial, e o login do agente é da máquina, feito fora
// do app (AEP-0084 D12): guardar pattern aqui faria a tela pedir uma chave que
// não vai a lugar nenhum.
//
// Sai o ponteiro para a credencial, não o segredo: o padrão é por hostname, e
// outro provedor da mesma casa pode estar usando o mesmo — apagá-lo do cofre
// derrubaria a autenticação dele sem ninguém pedir.
//
// É por aqui que a edição que transforma um provedor HTTP em agente perde URL e
// credencial; o sentido oposto, largar o comando, é no próprio Update, que precisa
// distinguir o que a requisição pediu do que o provedor já era.
func normalizeProviderACP(p *llm.ProviderConfig) {
	if p == nil || !p.IsACP() {
		return
	}
	p.BaseURL = ""
	p.ServerProfileID = ""
	p.CredentialPattern = ""
	p.AuthMode = llm.AuthModeNone
	p.ReasoningContentMode = llm.ReasoningContentDisabled

	// Quem manda no tipo é o formato: se o provedor sobe um agente, ele é do
	// tipo único, seja qual for o nome com que chegou aqui. O D11 vale para
	// todos, e não só para os dois tipos que ele aposentou — provedor gravado
	// como `custom` com formato acp, ou importado assim, também é agente, e
	// deixá-lo passar reintroduziria pela porta dos fundos o que a decisão
	// tirou pela frente.
	//
	// Dos nomes antigos ainda se aproveita uma coisa: eles diziam qual agente
	// era. A migração v12 converte o banco no boot, mas pode ter sido adiada,
	// e um banco pode ter chegado por cópia de arquivo. Normalizar na leitura
	// faz o resto do app nunca precisar conhecer aqueles nomes.
	if agentID, legado := acpregistry.LegacyProviderTypeAgentID(string(p.Type)); legado &&
		strings.TrimSpace(p.ACPAgentID) == "" {
		p.ACPAgentID = agentID
	}
	p.Type = llm.ProviderACP
}

// copyStringMap devolve uma cópia rasa, ou nil quando não há nada. Guardar o
// mapa de quem chamou deixaria o ambiente do agente a um passo de qualquer
// código que ainda segure a requisição.
func copyStringMap(values map[string]string) map[string]string {
	if len(values) == 0 {
		return nil
	}
	out := make(map[string]string, len(values))
	for k, v := range values {
		out[k] = v
	}
	return out
}

func normalizeProviderRuntimeDefaults(p *llm.ProviderConfig) {
	if p != nil && p.ErrorFamily == "" {
		p.ErrorFamily = llm.ExplicitProviderErrorFamilyFromType(p.Type)
	}
	normalizeProviderAuthMode(p)
	normalizeProviderAPIFormat(p)
	// Por último: o modo de autenticação do agente não se decide pela marca
	// do provedor, e sim por ele não ter para onde mandar credencial.
	normalizeProviderACP(p)
}

// Create cria e registra um novo provedor LLM.
func (s *Service) Create(ctx context.Context, req CreateRequest) (*CreateResult, error) {
	if req.StreamIdleTimeoutSeconds < 0 || req.StreamIdleTimeoutSeconds > llm.MaxStreamIdleTimeoutSeconds {
		return nil, fmt.Errorf("stream_idle_timeout_seconds must be between 0 and %d", llm.MaxStreamIdleTimeoutSeconds)
	}
	generation := s.registry.Generation()
	if req.Credential == nil && req.APIKey == "" {
		s.publicationMu.Lock()
		defer s.publicationMu.Unlock()
	}
	if req.CredentialFromProviderID != "" && (req.Credential != nil || req.APIKey != "") {
		return nil, credentials.ErrCredentialResolution
	}
	scope, err := s.captureCredentialSave(ctx, req.Credential, generation)
	if err != nil {
		return nil, err
	}
	// O formato e a URL chegam de formulário e de linha de comando, onde
	// espaço nas pontas é acidente comum. Aparar antes de decidir evita que
	// " acp " caia no caminho HTTP e a pessoa receba uma cobrança de URL que
	// o provedor dela não tem.
	if req.Type == string(llm.ProviderChatGPT) {
		return nil, fmt.Errorf("chatgpt_use_oauth_connection")
	}
	apiFormat := llm.APIFormat(strings.TrimSpace(req.APIFormat))
	baseURL := strings.TrimSpace(req.BaseURL)
	isACP := apiFormat == llm.APIFormatACP
	if req.ID == "" || req.Name == "" {
		return nil, fmt.Errorf("campos obrigatórios faltando (id, name)")
	}
	if isACP {
		if strings.TrimSpace(req.ACPCommand) == "" {
			return nil, fmt.Errorf("campo obrigatório faltando (acp_command)")
		}
		// Recusar em vez de ignorar: quem mandou uma chave espera que ela
		// autentique alguma coisa, e aqui ela não autenticaria nada — o login
		// do agente é feito no CLI dele, na máquina.
		if req.APIKey != "" || req.Credential != nil || req.AuthMode != "" {
			return nil, fmt.Errorf("provedor acp não guarda credencial no app; autentique o agente pelo CLI dele")
		}
	} else {
		if baseURL == "" {
			return nil, fmt.Errorf("campos obrigatórios faltando (id, name, base_url)")
		}
		// Recusar aqui, e não lá na frente: a validação do registro só roda
		// depois de a credencial já ter ido para o cofre, e um provedor que
		// nem chegou a existir não pode deixar segredo para trás.
		if strings.TrimSpace(req.ACPCommand) != "" || len(req.ACPArgs) > 0 || len(req.ACPEnv) > 0 ||
			len(req.ACPCredentialEnv) > 0 || strings.TrimSpace(req.ACPAgentID) != "" {
			return nil, fmt.Errorf("configuração de agente exige api_format %q", llm.APIFormatACP)
		}
	}
	// Uma revisão persistida pode aguardar a sincronização e estar ausente do registro.
	stored, lookupErr := s.store.Get(ctx, req.ID)
	if lookupErr != nil && !errors.Is(lookupErr, gorm.ErrRecordNotFound) {
		return nil, lookupErr
	}
	if stored != nil || s.registry.Get(req.ID) != nil {
		return nil, fmt.Errorf("provider com ID '%s' já existe", req.ID)
	}

	// O agente não tem host: o que o endereça é o comando.
	hostname := ""
	if !isACP {
		extracted, err := ExtractHostname(baseURL)
		if err != nil {
			return nil, fmt.Errorf("erro ao extrair hostname: %w", err)
		}
		hostname = extracted
	}

	if req.APIKey != "" && req.Credential != nil {
		return nil, credentials.ErrCredentialResolution
	}
	credConfigured := req.APIKey != ""

	isFirst := len(s.registry.List()) == 0
	provider := &llm.ProviderConfig{
		ID:                        req.ID,
		Name:                      req.Name,
		Type:                      llm.ProviderType(req.Type),
		APIFormat:                 apiFormat,
		ServerProfileID:           strings.TrimSpace(req.ServerProfileID),
		ModelAliases:              copyStringMap(req.ModelAliases),
		InsecureHTTPAuthorizedURL: strings.TrimSpace(req.InsecureHTTPAuthorizedURL),
		BaseURL:                   baseURL,
		DefaultModel:              req.DefaultModel,
		StreamIdleTimeoutSeconds:  req.StreamIdleTimeoutSeconds,
		ReasoningContentMode:      llm.ReasoningContentMode(strings.TrimSpace(req.ReasoningContentMode)),
		IsDefault:                 isFirst,
		Timeout:                   180,
		CredentialPattern:         hostname,
		ACPCommand:                req.ACPCommand,
		ACPArgs:                   append([]string(nil), req.ACPArgs...),
		ACPEnv:                    copyStringMap(req.ACPEnv),
		ACPCredentialEnv:          copyStringMap(req.ACPCredentialEnv),
		ACPAgentID:                strings.TrimSpace(req.ACPAgentID),
	}
	provider.AuthMode = llm.AuthMode(req.AuthMode)
	normalizeProviderRuntimeDefaults(provider)
	source, err := s.credentialSourceProvider(ctx, provider, req.CredentialFromProviderID)
	if err != nil {
		return nil, err
	}
	if err := s.prepareCredential(ctx, provider, source, req.Credential, req.APIKey != ""); err != nil {
		return nil, err
	}
	draft := req.Credential
	if req.APIKey != "" {
		// A entrada legada também representa um segredo novo: normalizá-la
		// permite usar a mesma transação de credencial e conexão do formulário.
		auth := &credentials.AuthConfig{Source: "static", Type: "bearer", Token: req.APIKey}
		if provider.GetAPIFormat() == llm.APIFormatAnthropic {
			auth = &credentials.AuthConfig{Source: "static", Type: "custom", Headers: map[string]string{"x-api-key": req.APIKey}}
		}
		draft = &CredentialSpec{Auth: auth}
		if err := validateCredentialMode(provider, draft); err != nil {
			return nil, err
		}
		scope, err = s.captureCredentialSave(ctx, draft, generation)
		if err != nil {
			return nil, err
		}
	} else if !isACP && draft == nil {
		auth, err := s.credentialConfig(ctx, provider.CredentialPattern)
		credConfigured = err == nil && auth != nil && auth.Source != ""
	}
	if draft != nil {
		// prepareCredential já validou a referência original do editor. Uma
		// nova credencial pertence à nova conexão, não ao hostname compartilhado.
		// Copiar preserva o draft usado pela sondagem e não altera entradas antigas.
		isolated := *draft
		isolated.Pattern = "provider:" + provider.ID
		draft = &isolated
		provider.CredentialPattern = isolated.Pattern
	}

	if err := s.validateModelAliasChanges(provider.ModelAliases, nil); err != nil {
		return nil, err
	}
	if err := provider.Validate(); err != nil {
		return nil, err
	}
	if draft != nil {
		if err := s.saveWithCredential(ctx, provider, nil, draft, scope); err != nil {
			return nil, err
		}
		return &CreateResult{Provider: provider, CredentialPattern: provider.CredentialPattern, CredentialConfigured: true}, nil
	}
	if err := s.saveWithoutCredentialDraft(ctx, provider, generation, "", isFirst); err != nil {
		return nil, err
	}

	if isACP {
		logging.Infof(ctx, "providers.service", "[providers] Provider '%s' criado (agente=%q, default=%v)", req.ID, provider.ACPCommand, isFirst)
	} else {
		logging.Infof(ctx, "providers.service", "[providers] Provider '%s' criado (hostname=%s, default=%v)", req.ID, hostname, isFirst)
	}
	return &CreateResult{
		Provider:             provider,
		CredentialPattern:    provider.CredentialPattern,
		CredentialConfigured: credConfigured,
	}, nil
}

// UpdateRequest contém os campos opcionais para atualizar um provedor.
type UpdateRequest struct {
	Credential                *CredentialSpec
	AuthMode                  string
	Name                      string
	Type                      string
	APIFormat                 string
	ServerProfileID           *string
	ModelAliases              *map[string]string
	InsecureHTTPAuthorizedURL *string
	BaseURL                   string
	APIKey                    string
	StreamIdleTimeoutSeconds  *int
	DefaultModel              string
	ReasoningContentMode      string
	// ACPCommand segue a convenção dos demais: vazio é "não mexer".
	ACPCommand string
	// ACPArgs e ACPEnv são ponteiros porque, aqui, lista vazia é uma escolha
	// legítima — tirar todos os argumentos de um agente é edição de verdade,
	// e "vazio é não mexer" tornaria isso impossível.
	ACPArgs *[]string
	ACPEnv  *map[string]string
	// ACPCredentialEnv é ponteiro pela mesma razão, e aqui ela pesa mais:
	// desligar a passagem de credencial é mandar o mapa vazio, e é a única
	// forma de desligá-la (AEP-0086 D12). Nulo é "não mexer".
	ACPCredentialEnv *map[string]string
	// ACPAgentID é ponteiro pela mesma razão que ACPArgs e ACPEnv: aqui o
	// vazio é escolha legítima. Trocar o agente de um provedor é edição
	// comum — quem instalou o Gemini CLI no lugar do Cursor mantém o provedor
	// e troca o que ele sobe —, mas desvinculá-lo do catálogo mantendo o
	// comando também é, e é o único jeito de consertar um provedor cujo `id`
	// o registro aposentou. Nulo é "não mexer".
	ACPAgentID *string
}

// UpdateResult contém os dados após atualização.
type UpdateResult struct {
	Provider             *llm.ProviderConfig
	CredentialConfigured bool
}

// Update atualiza um provedor LLM existente.
func (s *Service) Update(ctx context.Context, id string, req UpdateRequest) (*UpdateResult, error) {
	if req.StreamIdleTimeoutSeconds != nil && (*req.StreamIdleTimeoutSeconds < 0 || *req.StreamIdleTimeoutSeconds > llm.MaxStreamIdleTimeoutSeconds) {
		return nil, fmt.Errorf("stream_idle_timeout_seconds must be between 0 and %d", llm.MaxStreamIdleTimeoutSeconds)
	}
	generation := s.registry.Generation()
	// Draft saves acquire this lock around their transaction after preflight.
	// Other edits must serialize their entire snapshot/read/write/publication.
	locked := req.Credential == nil
	if locked {
		s.publicationMu.Lock()
	}
	defer func() {
		if locked {
			s.publicationMu.Unlock()
		}
	}()
	scope, err := s.captureCredentialSave(ctx, req.Credential, generation)
	if err != nil {
		return nil, err
	}
	existing := s.registry.Get(id)
	if existing == nil {
		return nil, fmt.Errorf("provider '%s' não encontrado", id)
	}

	if existing.Type == llm.ProviderChatGPT {
		if locked {
			s.publicationMu.Unlock()
			locked = false
		}
		return s.updateChatGPTPreferences(ctx, id, req)
	}

	updated := &llm.ProviderConfig{
		ID:                        existing.ID,
		Name:                      existing.Name,
		Type:                      existing.Type,
		ErrorFamily:               existing.ErrorFamily,
		ServerProfileID:           existing.ServerProfileID,
		ModelAliases:              copyStringMap(existing.ModelAliases),
		InsecureHTTPAuthorizedURL: existing.InsecureHTTPAuthorizedURL,
		APIFormat:                 existing.APIFormat,
		BaseURL:                   existing.BaseURL,
		Model:                     existing.Model,
		DefaultModel:              existing.DefaultModel,
		RequiresExplicitDefault:   existing.RequiresExplicitDefault,
		IsDefault:                 existing.IsDefault,
		Timeout:                   existing.Timeout,
		StreamIdleTimeoutSeconds:  existing.StreamIdleTimeoutSeconds,
		CredentialPattern:         existing.CredentialPattern,
		AuthMode:                  existing.AuthMode,
		ReasoningContentMode:      existing.ReasoningContentMode,
		ACPCommand:                existing.ACPCommand,
		ACPArgs:                   append([]string(nil), existing.ACPArgs...),
		ACPEnv:                    copyStringMap(existing.ACPEnv),
		ACPCredentialEnv:          copyStringMap(existing.ACPCredentialEnv),
		ACPAgentID:                existing.ACPAgentID,
	}

	if req.Name != "" {
		updated.Name = req.Name
	}
	if req.Type != "" && req.Type != string(existing.Type) {
		updated.Type = llm.ProviderType(req.Type)
		updated.ErrorFamily = llm.ExplicitProviderErrorFamilyFromType(updated.Type)
		updated.AuthMode = defaultAuthModeForProviderType(updated.Type)
	}
	if apiFormat := strings.TrimSpace(req.APIFormat); apiFormat != "" {
		updated.APIFormat = llm.APIFormat(apiFormat)
	}
	if req.ServerProfileID != nil {
		updated.ServerProfileID = strings.TrimSpace(*req.ServerProfileID)
	}
	if req.ModelAliases != nil {
		updated.ModelAliases = copyStringMap(*req.ModelAliases)
	}
	if req.StreamIdleTimeoutSeconds != nil {
		updated.StreamIdleTimeoutSeconds = *req.StreamIdleTimeoutSeconds
	}
	if req.DefaultModel != "" {
		updated.DefaultModel = req.DefaultModel
	}
	if mode := strings.TrimSpace(req.ReasoningContentMode); mode != "" {
		updated.ReasoningContentMode = llm.ReasoningContentMode(mode)
	}
	if baseURL := strings.TrimSpace(req.BaseURL); baseURL != "" {
		hostname, err := ExtractHostname(baseURL)
		if err != nil {
			return nil, fmt.Errorf("erro ao extrair hostname: %w", err)
		}
		updated.BaseURL = baseURL
		if updated.InsecureHTTPAuthorizedURL != baseURL {
			updated.InsecureHTTPAuthorizedURL = ""
		}
		if existing.CredentialPattern == "" || !sameCredentialOrigin(baseURL, existing.BaseURL) {
			updated.CredentialPattern = hostname
		}
	}
	if req.InsecureHTTPAuthorizedURL != nil {
		updated.InsecureHTTPAuthorizedURL = strings.TrimSpace(*req.InsecureHTTPAuthorizedURL)
	}
	// Aparado uma vez e usado nas duas decisões — aplicar e recusar —, como no
	// Create: um valor só de espaços não é edição, e não pode virar nem
	// comando nem erro.
	acpCommand := strings.TrimSpace(req.ACPCommand)
	if acpCommand != "" {
		updated.ACPCommand = acpCommand
	}
	// Nulo é "não mexer"; presente, mesmo vazio, é edição — e o vazio
	// desvincula o provedor do catálogo sem tirar dele o comando.
	acpAgentID := ""
	if req.ACPAgentID != nil {
		acpAgentID = strings.TrimSpace(*req.ACPAgentID)
		updated.ACPAgentID = acpAgentID
	}
	if req.ACPArgs != nil {
		updated.ACPArgs = append([]string(nil), (*req.ACPArgs)...)
	}
	if req.ACPEnv != nil {
		updated.ACPEnv = copyStringMap(*req.ACPEnv)
	}
	if req.ACPCredentialEnv != nil {
		updated.ACPCredentialEnv = copyStringMap(*req.ACPCredentialEnv)
	}
	if !updated.IsACP() {
		if acpCommand != "" || req.ACPArgs != nil || req.ACPEnv != nil ||
			req.ACPCredentialEnv != nil || acpAgentID != "" {
			return nil, fmt.Errorf("provider '%s' não é acp: para configurar um agente, mude o api_format para %q", id, llm.APIFormatACP)
		}
		// Deixar de ser agente é largar o comando junto. Guardá-lo escondido
		// travaria a própria edição — a validação recusa comando em provedor
		// HTTP — e ressuscitaria o processo antigo se o formato voltasse. O par
		// deste bloco, virar agente e largar URL e credencial, está no
		// normalizeProviderACP chamado logo abaixo.
		updated.ACPCommand = ""
		updated.ACPArgs = nil
		updated.ACPEnv = nil
		updated.ACPCredentialEnv = nil
		updated.ACPAgentID = ""
		if existing.IsACP() {
			// O `none` era decisão de quando não havia para onde mandar
			// credencial. Mantê-lo faria o provedor HTTP chamar a API sem a
			// chave que ele acabou de ganhar, e o 401 não explicaria por quê.
			updated.AuthMode = defaultAuthModeForProviderType(updated.Type)
		}
	}
	if req.AuthMode != "" {
		updated.AuthMode = llm.AuthMode(req.AuthMode)
	} else if req.Credential == nil && req.APIKey == "" && !existing.IsACP() &&
		updated.Type == existing.Type && updated.GetAPIFormat() == existing.GetAPIFormat() &&
		sameCredentialOrigin(updated.BaseURL, existing.BaseURL) {
		// Partial preference edits must preserve legacy inferred no-auth semantics
		// before a missing credential reference is filled from the hostname.
		updated.AuthMode = existing.EffectiveAuthMode()
	}
	normalizeProviderRuntimeDefaults(updated)
	// A protocol transition discards inherited HTTP metadata, but an explicit
	// incompatible binding is still rejected by ProviderConfig.Validate.
	if updated.IsACP() && req.ModelAliases == nil {
		updated.ModelAliases = nil
	}
	if updated.IsACP() && (req.APIKey != "" || req.Credential != nil || req.AuthMode != "") {
		return nil, fmt.Errorf("provedor acp não guarda credencial no app; autentique o agente pelo CLI dele")
	}
	if req.APIKey != "" && req.Credential != nil {
		return nil, credentials.ErrCredentialResolution
	}
	if err := s.prepareCredential(ctx, updated, existing, req.Credential, req.APIKey != ""); err != nil {
		return nil, err
	}
	// Conferir antes de mexer no registro: a troca é remover e registrar de
	// novo, e uma edição inválida — virar acp sem informar o comando, por
	// exemplo — faria o provedor sumir da lista em vez de a edição falhar.
	if err := s.validateModelAliasChanges(updated.ModelAliases, existing.ModelAliases); err != nil {
		return nil, err
	}
	if err := updated.Validate(); err != nil {
		return nil, fmt.Errorf("provider '%s' inválido após a edição: %w", id, err)
	}

	if req.Credential != nil {
		if err := s.saveWithCredential(ctx, updated, existing, req.Credential, scope); err != nil {
			return nil, err
		}
		return &UpdateResult{Provider: updated, CredentialConfigured: true}, nil
	}
	credConfigured := req.APIKey != ""
	if req.APIKey == "" && updated.CredentialPattern != "" {
		auth, err := s.credentialConfig(ctx, updated.CredentialPattern)
		credConfigured = err == nil && auth != nil && auth.Source != ""
	}
	if err := s.saveWithoutCredentialDraft(ctx, updated, generation, req.APIKey, false); err != nil {
		return nil, err
	}

	logging.Infof(ctx, "providers.service", "[providers] Provider '%s' atualizado", id)
	return &UpdateResult{Provider: updated, CredentialConfigured: credConfigured}, nil
}

// Delete remove um provedor do registry.
func (s *Service) Delete(ctx context.Context, id string) error {
	s.publicationMu.Lock()
	defer s.publicationMu.Unlock()
	provider := s.registry.Get(id)
	if provider == nil {
		return fmt.Errorf("provider '%s' não encontrado", id)
	}
	if provider.Type == llm.ProviderChatGPT {
		user, err := database.RequireUserID(ctx)
		if err != nil {
			return err
		}
		s.oauthMu.Lock()
		defer s.oauthMu.Unlock()
		if _, active := s.oauthAttempts[user+":"+id]; active {
			return errors.New("chatgpt_authorization_in_progress")
		}

		mgr, ok := s.credMgr.(*credentials.Manager)
		if !ok {
			return errors.New("oauth_vault_unavailable")
		}
		if mgr.CanPersist() {
			status, err := s.ChatGPTConnection(ctx, id)
			if err != nil {
				return err
			}
			if status.State != "disconnected" {
				return fmt.Errorf("chatgpt_disconnect_before_delete")
			}
		}
		if err = mgr.DeleteOAuthAuthorization(ctx, credentials.OAuthCredentialID(provider.CredentialPattern), func(tx *gorm.DB) error {
			repository := database.NewProviderRepository(tx)
			current, err := repository.GetLLMProvider(ctx, id)
			if err != nil {
				return err
			}
			if current.Type != string(llm.ProviderChatGPT) || current.CredentialPattern != provider.CredentialPattern {
				return oauthflow.ErrConflict
			}
			return repository.DeleteLLMProvider(ctx, id)
		}); err != nil {
			return err
		}
	} else if err := s.store.Delete(ctx, id); err != nil {
		return err
	}
	if err := s.registry.Remove(id); err != nil {
		return fmt.Errorf("erro ao remover provider: %w", err)
	}
	logging.Infof(ctx, "providers.service", "[providers] Provider '%s' removido", id)
	return nil
}

// SetDefault marca um provedor como padrão do sistema.
func (s *Service) SetDefault(ctx context.Context, id string) error {
	s.publicationMu.Lock()
	defer s.publicationMu.Unlock()
	generation := s.registry.Generation()
	if s.registry.Get(id) == nil {
		return fmt.Errorf("provider '%s' não encontrado", id)
	}
	if err := s.store.SetDefault(ctx, id); err != nil {
		return fmt.Errorf("erro ao definir provider default: %w", err)
	}
	if err := s.registry.SetDefaultGeneration(id, generation); err != nil {
		return err
	}
	logging.Infof(ctx, "providers.service", "[providers] Provider '%s' definido como default", id)
	return nil
}

// ============================================================================
// Provider Status
// ============================================================================

// ProviderStatus combina o ProviderConfig com status de credencial.
type ProviderStatus struct {
	Provider             *llm.ProviderConfig
	CredentialConfigured bool
}

// ListWithStatus retorna todos os provedores com flag de credencial configurada.
func (s *Service) ListWithStatus(ctx context.Context) []ProviderStatus {
	providers := s.registry.List()
	result := make([]ProviderStatus, 0, len(providers))
	for _, p := range providers {
		credConfigured := false
		if p.CredentialPattern != "" {
			auth, err := s.credentialConfig(ctx, p.CredentialPattern)
			if err != nil {
				logging.Infof(ctx, "providers.service", "[providers] Credencial '%s' do provider '%s' não pode ser usada: %v", p.CredentialPattern, p.ID, err)
			}
			credConfigured = err == nil && auth != nil && auth.Source != ""
		}
		if p.Type == llm.ProviderChatGPT {
			status, err := s.ChatGPTConnection(ctx, p.ID)
			credConfigured = err == nil && status.State == "connected"
		}
		result = append(result, ProviderStatus{Provider: p, CredentialConfigured: credConfigured})
	}
	return result
}

// ============================================================================
// Profile defaults resolution
// ============================================================================

// O desktop grava o primeiro ID do registro ordenado quando falta um padrão.
// O chat da CLI faz a mesma escolha apenas para a conta e a operação atuais.
func (s *Service) profileDefaultProvider(ctx context.Context) (*llm.ProviderConfig, error) {
	provider, err := s.store.GetDefault(ctx)
	if err != nil || provider != nil || !s.skipBootRepairs {
		return provider, err
	}
	available, err := s.store.Load(ctx)
	if err != nil {
		return nil, err
	}
	var first *llm.ProviderConfig
	for _, p := range available {
		// O desktop pode ter escolhido o padrão entre as duas leituras.
		if p.IsDefault {
			return p, nil
		}
		if p.RequiresExplicitDefault {
			continue
		}
		// Load inclui no registro os cadastros válidos e os mantidos para
		// autorizar HTTP ou corrigir a URL. Os demais ficam fora da seleção.
		err := validateStoredProvider(p)
		if err != nil && !errors.Is(err, llm.ErrInsecureHTTPAuthorizationRequired) && !errors.Is(err, llm.ErrInvalidProviderBaseURL) {
			continue
		}
		if first == nil || p.ID < first.ID {
			first = p
		}
	}
	return first, nil
}

// ResolveProfileDefaults substitui sentinelas "$default" no perfil pelo
// provedor/modelo correspondente. Retorna uma cópia modificada — não altera
// o perfil em disco.
//
// Regra do modelo: `Model == $default` significa "use o modelo padrão **do
// provider escolhido**", não o modelo do provider default global. Se o
// profile fixou `LLMProvider="ollama-local"` mas deixou `Model=""` (que
// `normalizeRoutingFields` transformou em $default), o modelo resolvido
// vem de `ollama-local.DefaultModel`. Antes esse caminho usava o
// `defaultProvider.DefaultModel`, o que misturava providers — um profile
// `Modelo Local` acabava enviando o modelo padrão da OpenAI para o
// servidor local. Esse cross-provider leak gerava o sintoma "troquei o
// perfil mas continua usando OpenAI".
func (s *Service) ResolveProfileDefaults(ctx context.Context, p *profiles.Profile) *profiles.Profile {
	if p == nil {
		return nil
	}
	needsResolve := p.Chat.LLMProvider == profiles.DefaultProviderSentinel ||
		p.Chat.Model == profiles.DefaultProviderSentinel ||
		p.Voice.Assistant.LLMProviderID == profiles.DefaultProviderSentinel ||
		p.Input.LLMProviderID == profiles.DefaultProviderSentinel
	if !needsResolve {
		return p
	}

	resolved := *p
	resolved.Chat = p.Chat
	resolved.Voice = p.Voice
	resolved.Input = p.Input

	// Resolve o provider default só se for realmente necessário: se algum
	// dos campos *Provider* do profile estiver com $default, ou se Model
	// estiver $default e Chat.LLMProvider também (caso em que precisamos
	// herdar provider+modelo do default global).
	var defaultProvider *llm.ProviderConfig
	needsDefaultProvider := resolved.Chat.LLMProvider == profiles.DefaultProviderSentinel ||
		resolved.Voice.Assistant.LLMProviderID == profiles.DefaultProviderSentinel ||
		resolved.Input.LLMProviderID == profiles.DefaultProviderSentinel ||
		(resolved.Chat.Model == profiles.DefaultProviderSentinel && resolved.Chat.LLMProvider == profiles.DefaultProviderSentinel)

	if needsDefaultProvider {
		dp, err := s.profileDefaultProvider(ctx)
		if err != nil || dp == nil {
			logging.Infof(ctx, "providers.service", "[providers] Nenhum provedor default encontrado para resolução: %v", err)
			return p
		}
		defaultProvider = dp
	}

	if resolved.Chat.LLMProvider == profiles.DefaultProviderSentinel {
		resolved.Chat.LLMProvider = defaultProvider.ID
	}
	if resolved.Voice.Assistant.LLMProviderID == profiles.DefaultProviderSentinel {
		resolved.Voice.Assistant.LLMProviderID = defaultProvider.ID
	}
	if resolved.Input.LLMProviderID == profiles.DefaultProviderSentinel {
		resolved.Input.LLMProviderID = defaultProvider.ID
	}

	if resolved.Chat.Model == profiles.DefaultProviderSentinel {
		// IMPORTANTE: o modelo é resolvido a partir do provider que o
		// profile (já resolvido acima) acabou de fixar. Evita pegar o
		// modelo do provider global quando o profile escolheu outro.
		var modelSourceProvider *llm.ProviderConfig
		if s.registry != nil {
			modelSourceProvider = s.registry.Get(resolved.Chat.LLMProvider)
		}
		if modelSourceProvider == nil {
			modelSourceProvider = defaultProvider
		}
		resolvedModel := ""
		if modelSourceProvider != nil {
			if modelSourceProvider.DefaultModel != "" {
				resolvedModel = modelSourceProvider.DefaultModel
			} else if modelSourceProvider.Model != "" {
				resolvedModel = modelSourceProvider.Model
			}
		}
		resolved.Chat.Model = resolvedModel
		if modelSourceProvider != nil {
			logging.Debugf(ctx, "providers.service", "[providers] Resolvido $default model → provider=%s, model=%s", modelSourceProvider.ID, resolvedModel)
		}
	} else if defaultProvider != nil {
		logging.Debugf(ctx, "providers.service", "[providers] Resolvido $default → provider=%s", defaultProvider.ID)
	}
	return &resolved
}

// ============================================================================
// Connection testing
// ============================================================================

// TestRequest contém os parâmetros para testar uma conexão.
type TestRequest struct {
	BaseURL    string
	APIKey     string
	ProviderID string // Se informado e APIKey vazio, busca credencial existente
}

// TestConnection verifica se um endpoint LLM está acessível.
func (s *Service) TestConnection(ctx context.Context, req TestRequest) (bool, error) {
	if req.BaseURL == "" {
		return false, fmt.Errorf("base_url é obrigatório")
	}

	parsed, err := url.Parse(req.BaseURL)
	if err != nil {
		return false, fmt.Errorf("URL inválida: %w", err)
	}
	if parsed.Scheme != "http" && parsed.Scheme != "https" {
		return false, fmt.Errorf("URL deve começar com http:// ou https://")
	}
	if parsed.Host == "" || parsed.Hostname() == "" || parsed.User != nil {
		return false, fmt.Errorf("URL deve conter um endereço de servidor válido")
	}

	modelsEndpoint := strings.TrimSuffix(req.BaseURL, "/") + "/models"
	client := &http.Client{Timeout: 15 * time.Second}
	defer client.CloseIdleConnections()

	httpReq, err := http.NewRequestWithContext(ctx, http.MethodGet, modelsEndpoint, nil)
	if err != nil {
		return false, fmt.Errorf("erro ao criar requisição: %w", err)
	}
	if err := s.prepareProbeAuth(ctx, req, httpReq, client); err != nil {
		return false, err
	}

	resp, err := client.Do(httpReq)
	if err != nil {
		return false, fmt.Errorf("erro ao conectar: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()

	switch {
	case resp.StatusCode >= 500:
		return false, fmt.Errorf("servidor retornou erro: %d", resp.StatusCode)
	case resp.StatusCode == http.StatusUnauthorized:
		return false, fmt.Errorf("API Key inválida ou não autorizada")
	case resp.StatusCode == http.StatusForbidden:
		return false, fmt.Errorf("acesso negado (403). A API Key pode não ter permissões suficientes")
	}

	return true, nil
}

// ListModels lista os modelos disponíveis em um endpoint LLM.
func (s *Service) ListModels(ctx context.Context, req TestRequest) ([]string, error) {
	if req.BaseURL == "" {
		return nil, fmt.Errorf("base_url é obrigatório")
	}

	parsed, err := url.Parse(req.BaseURL)
	if err != nil {
		return nil, fmt.Errorf("URL inválida: %w", err)
	}
	if parsed.Scheme != "http" && parsed.Scheme != "https" {
		return nil, fmt.Errorf("URL deve começar com http:// ou https://")
	}
	if parsed.Host == "" || parsed.Hostname() == "" || parsed.User != nil {
		return nil, fmt.Errorf("URL deve conter um endereço de servidor válido")
	}

	modelsEndpoint := strings.TrimSuffix(req.BaseURL, "/") + "/models"
	client := &http.Client{Timeout: 30 * time.Second}
	defer client.CloseIdleConnections()

	httpReq, err := http.NewRequestWithContext(ctx, http.MethodGet, modelsEndpoint, nil)
	if err != nil {
		return nil, fmt.Errorf("erro ao criar requisição: %w", err)
	}
	if err := s.prepareProbeAuth(ctx, req, httpReq, client); err != nil {
		return nil, err
	}

	resp, err := client.Do(httpReq)
	if err != nil {
		return nil, fmt.Errorf("erro ao conectar: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode == http.StatusUnauthorized {
		return nil, fmt.Errorf("API Key inválida ou não autorizada")
	}
	if resp.StatusCode >= 400 {
		return nil, fmt.Errorf("erro do servidor: %d", resp.StatusCode)
	}

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("erro ao ler resposta: %w", err)
	}

	var modelsResp struct {
		Data []struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	if err := json.Unmarshal(body, &modelsResp); err != nil {
		return nil, fmt.Errorf("erro ao processar resposta: %w", err)
	}

	models := make([]string, 0, len(modelsResp.Data))
	for _, m := range modelsResp.Data {
		if m.ID != "" {
			models = append(models, m.ID)
		}
	}
	return models, nil
}

// GetChatProvider returns a ready-to-use ChatProvider for the given provider ID.
// Looks up the provider config in the registry and wraps it with the credential manager.
func (s *Service) GetChatProvider(ctx context.Context, providerID string) (llm.ChatProvider, error) {
	provider, _, err := s.GetChatProviderWithConfigSnapshot(ctx, providerID)
	return provider, err
}

// GetChatProviderWithConfigSnapshot devolve o adapter e a configuração exata
// usada para construí-lo. A cópia impede que uma atualização concorrente altere
// a revisão que será associada a evidências deste turno.
func (s *Service) GetChatProviderWithConfigSnapshot(ctx context.Context, providerID string) (llm.ChatProvider, *llm.ProviderConfig, error) {
	if s.registry == nil {
		return nil, nil, fmt.Errorf("registro de provedores não inicializado")
	}
	provider := s.registry.GetSnapshot(providerID)
	if s.skipBootRepairs {
		if err := s.validateChatProviderSnapshot(ctx, providerID, provider); err != nil {
			return nil, nil, err
		}
	}
	if provider == nil {
		return nil, nil, fmt.Errorf("provedor LLM não encontrado: %s", providerID)
	}
	if err := provider.Validate(); err != nil {
		return nil, nil, err
	}
	cm, _ := s.credMgr.(*credentials.Manager)
	// Aplica rate limiting por usuário de forma central (Issue #27). Quando
	// rateLimiter é nil, NewRateLimitedProvider devolve o provider inalterado.
	chatProvider := llm.NewRateLimitedProviderWithResolver(
		llm.NewChatProvider(provider, cm, s.acpMgr),
		s.rateLimiter,
		s.rateLimitKeyFunc,
		s.rateLimitPolicy,
	)
	return chatProvider, provider, nil
}

var errChatProviderSnapshotChanged = errors.New("o cadastro do provedor mudou ou está indisponível nesta sessão; reabra a CLI")

// A CLI mantém o registro e as credenciais da abertura. Confira o cadastro
// escolhido antes de montar o cliente a partir desse mesmo snapshot.
func (s *Service) validateChatProviderSnapshot(ctx context.Context, id string, loaded *llm.ProviderConfig) error {
	stored, err := s.store.Get(ctx, id)
	if errors.Is(err, gorm.ErrRecordNotFound) || err == nil && stored == nil {
		if loaded == nil {
			return fmt.Errorf("provedor LLM não encontrado: %s", id)
		}
		return errChatProviderSnapshotChanged
	}
	if err != nil {
		return fmt.Errorf("revalidar provedor de chat: %w", err)
	}
	validationErr := validateStoredProvider(stored)
	if loaded == nil {
		if validationErr != nil {
			return validationErr
		}
		return errChatProviderSnapshotChanged
	}
	// A promoção a padrão muda a seleção e pode ocorrer entre dois turnos.
	stored.IsDefault = loaded.IsDefault
	if len(stored.ACPArgs) == 0 {
		stored.ACPArgs = nil
	}
	if !reflect.DeepEqual(stored, loaded) {
		return errChatProviderSnapshotChanged
	}
	return validationErr
}

// O carregamento do registro materializa o formato antes de validar o cadastro.
func validateStoredProvider(p *llm.ProviderConfig) error {
	if p.APIFormat == "" {
		p.APIFormat = p.GetAPIFormat()
	}
	return p.Validate()
}

// ListModelsRawRequest contém os parâmetros para listagem de modelos via credenciais ad-hoc.
type ListModelsRawRequest struct {
	Credential                *CredentialSpec
	AuthMode                  string
	APIFormat                 string
	Type                      string
	BaseURL                   string
	APIKey                    string // se vazio e ProviderID preenchido, busca credencial existente
	ProviderID                string // opcional; usado para recuperar credencial existente
	InsecureHTTPAuthorizedURL string
}

// buildTempProviderForListModels monta o ProviderConfig efêmero usado em
// `ListModelsRaw`. Espelha campos críticos do provider persistido (quando
// disponível) para que a rota usada no teste de chave coincida com a rota
// usada em produção. Sem o espelhamento de `APIFormat`, o teste cairia no
// client default (Chat Completions) enquanto o uso real bateria em
// Responses API — divergência que mascarava o motivo real do 400.
//
// Extraído como função pura para permitir teste unitário sem precisar
// rodar o pipeline HTTP completo. Não toca `s.credMgr` nem o registry.
func buildTempProviderForListModels(req ListModelsRawRequest, hostname string, existing *llm.ProviderConfig) *llm.ProviderConfig {
	temp := &llm.ProviderConfig{
		ID:                "temp-form",
		Name:              "temp",
		Type:              llm.ProviderType(req.Type),
		BaseURL:           req.BaseURL,
		CredentialPattern: hostname,
		Timeout:           15,
	}
	if existing != nil {
		temp.APIFormat = existing.APIFormat
		temp.AuthMode = existing.EffectiveAuthMode()
	}
	if req.APIFormat != "" {
		temp.APIFormat = llm.APIFormat(req.APIFormat)
	}
	if req.AuthMode != "" {
		temp.AuthMode = llm.AuthMode(req.AuthMode)
	}
	normalizeProviderRuntimeDefaults(temp)
	return temp
}

// ListModelsRaw lista modelos de um provedor usando credenciais ad-hoc ou existentes.
// Não requer que o provedor já esteja persistido — usado pelo formulário de criação/edição.
func (s *Service) ListModelsRaw(ctx context.Context, req ListModelsRawRequest) ([]string, error) {
	if req.BaseURL == "" {
		return nil, fmt.Errorf("base_url é obrigatório")
	}
	parsedURL, err := url.Parse(req.BaseURL)
	if err != nil {
		return nil, fmt.Errorf("URL inválida: %w", err)
	}
	if parsedURL.Scheme != "http" && parsedURL.Scheme != "https" {
		return nil, fmt.Errorf("URL deve começar com http:// ou https://")
	}
	if parsedURL.Host == "" || parsedURL.Hostname() == "" || parsedURL.User != nil {
		return nil, fmt.Errorf("URL deve conter um endereço de servidor válido")
	}

	apiKey := strings.TrimSpace(req.APIKey)
	// Fallback: busca credencial existente quando provider_id informado e api_key ausente
	var existingProvider *llm.ProviderConfig
	if req.ProviderID != "" && s.registry != nil {
		existingProvider = s.registry.Get(req.ProviderID)
	}

	hostname := strings.ToLower(parsedURL.Hostname())
	tempProvider := buildTempProviderForListModels(req, hostname, existingProvider)
	if tempProvider.EffectiveAuthMode() != llm.AuthModeNone && llm.RequiresInsecureHTTPAuthorization(req.BaseURL) &&
		req.InsecureHTTPAuthorizedURL != req.BaseURL {
		return nil, fmt.Errorf("autorização explícita necessária para enviar credenciais por HTTP remoto")
	}
	if err := s.prepareCredential(ctx, tempProvider, existingProvider, req.Credential, req.APIKey != ""); err != nil {
		return nil, err
	}
	cm, _ := s.credMgr.(*credentials.Manager)
	if req.Credential != nil && apiKey != "" {
		return nil, credentials.ErrCredentialResolution
	}
	if req.Credential != nil {
		cm = credentials.NewManager(nil)
		if err := cm.RegisterPatternWithContext(ctx, tempProvider.CredentialPattern, req.Credential.Auth); err != nil {
			return nil, err
		}
	} else if apiKey != "" {
		// Never write an ad-hoc key into the persistent manager.
		tempProvider.CredentialPattern = hostname
		cm = credentials.NewManager(nil)
		if err := cm.RegisterPatternWithContext(ctx, hostname, &credentials.AuthConfig{Source: "static", Type: "bearer", Token: apiKey}); err != nil {
			return nil, err
		}
	} else if existingProvider != nil {
		if tempProvider.EffectiveAuthMode() != llm.AuthModeNone && !sameCredentialOrigin(req.BaseURL, existingProvider.BaseURL) {
			return nil, fmt.Errorf("URL alterada: informe uma credencial para testar o novo destino")
		}
	}

	if err := validateCredentialMode(tempProvider, req.Credential); err != nil {
		return nil, err
	}
	if tempProvider.IsACP() || tempProvider.Type == llm.ProviderChatGPT {
		return nil, credentials.ErrCredentialResolution
	}
	// One total deadline covers source resolution, SDK and HTTP fallback.
	budget := 30 * time.Second
	if tempProvider.EffectiveAuthMode() != llm.AuthModeNone && cm != nil {
		auth, err := cm.GetConfigByPatternWithContext(ctx, tempProvider.CredentialPattern)
		if err == nil && auth != nil && auth.Source == "command" {
			seconds := 30
			if auth.SourceConfig != nil && auth.SourceConfig.TimeoutSeconds > 0 {
				seconds = auth.SourceConfig.TimeoutSeconds
			}
			if seconds > 300 {
				seconds = 300
			}
			budget += time.Duration(seconds) * time.Second
		}
	}
	tempProvider.Timeout = int(budget / time.Second)
	previewCtx, cancel := context.WithTimeout(ctx, budget)
	defer cancel()
	// Sem agente: esta rota exige base_url e só atende provedor HTTP.
	cp := llm.NewChatProvider(tempProvider, cm, nil)
	return cp.GetModels(previewCtx)
}

// GetModels retorna os modelos disponíveis para o provedor do perfil ativo.
// Resolve sentinelas $default antes de consultar o provider.
func (s *Service) GetModels(ctx context.Context, activeProfile *profiles.Profile) ([]string, error) {
	activeProfile = s.ResolveProfileDefaults(ctx, activeProfile)
	if activeProfile == nil || activeProfile.Chat.LLMProvider == "" {
		return nil, fmt.Errorf("nenhum provedor LLM configurado no perfil ativo")
	}
	cp, err := s.GetChatProvider(ctx, activeProfile.Chat.LLMProvider)
	if err != nil {
		return nil, err
	}
	return cp.GetModels(ctx)
}

// GetModelsByProvider retorna os modelos disponíveis para um provider específico pelo ID.
func (s *Service) GetModelsByProvider(ctx context.Context, providerID string) ([]string, error) {
	if providerID == "" {
		return []string{}, nil
	}
	cp, err := s.GetChatProvider(ctx, providerID)
	if err != nil {
		return nil, err
	}
	return cp.GetModels(ctx)
}

// RefreshModelsByProvider relista os modelos descartando o que o provedor tiver
// guardado. É o que a pessoa pede ao recarregar a lista na tela: sem isso, um
// agente de código serviria para sempre a lista da sua sessão de descoberta, e
// quem instalou um modelo novo nele não o veria aparecer (AEP-0084 D6).
func (s *Service) RefreshModelsByProvider(ctx context.Context, providerID string) ([]string, error) {
	if providerID == "" {
		return []string{}, nil
	}
	cp, err := s.GetChatProvider(ctx, providerID)
	if err != nil {
		return nil, err
	}
	return llm.RefreshModels(ctx, cp)
}

// GetModelCatalogByProvider lista os modelos de um provider com o nome pelo
// qual cada um quer ser chamado, junto com a natureza de quem respondeu. É o
// que a escolha de modelo do perfil usa: um agente de código oferece rótulo, e
// a lista vazia dele é ele dizendo que a escolha é dele — não falta de modelo
// (AEP-0084, Fase 8).
func (s *Service) GetModelCatalogByProvider(ctx context.Context, providerID string) (llm.ModelCatalog, error) {
	return s.modelCatalog(ctx, providerID, llm.ModelOptions)
}

// RefreshModelCatalogByProvider é o mesmo descartando o que o provedor tiver
// guardado (AEP-0084 D6).
func (s *Service) RefreshModelCatalogByProvider(ctx context.Context, providerID string) (llm.ModelCatalog, error) {
	return s.modelCatalog(ctx, providerID, llm.RefreshModelOptions)
}

func (s *Service) modelCatalog(
	ctx context.Context,
	providerID string,
	list func(context.Context, llm.ChatProvider) ([]llm.ModelOption, error),
) (llm.ModelCatalog, error) {
	catalog := llm.ModelCatalog{Models: []llm.ModelOption{}}
	if providerID == "" {
		return catalog, nil
	}
	cp, provider, err := s.GetChatProviderWithConfigSnapshot(ctx, providerID)
	if err != nil {
		return llm.ModelCatalog{}, err
	}
	catalog.Agent = provider.IsACP()
	catalog.UsesChatGPTPlan = provider.Type == llm.ProviderChatGPT
	var scope chatGPTDirectoryScope
	if catalog.UsesChatGPTPlan {
		scope = s.directoryScope(ctx, provider)
	}
	started := directoryRead{}
	if scope.authorization != "" {
		started = s.chatGPTDirectory.begin()
	}
	models, err := list(ctx, cp)
	if err != nil {
		return llm.ModelCatalog{}, err
	}
	if catalog.UsesChatGPTPlan {
		s.chatGPTDirectory.publish(scope, started, accountReasoning(models))
	}
	if len(models) > 0 {
		catalog.Models = append([]llm.ModelOption(nil), models...)
	}
	if !catalog.Agent && !catalog.UsesChatGPTPlan && s.catalogSnapshot != nil {
		ids := make([]string, len(models))
		for i, model := range models {
			ids[i] = model.Value
		}
		metadata := s.catalogSnapshot().Document.ResolveModels(provider.ServerProfileID, string(provider.GetAPIFormat()), ids, provider.ModelAliases)
		for i := range catalog.Models {
			if model, ok := metadata[catalog.Models[i].Value]; ok {
				catalog.Models[i].Catalog = &model
				catalog.Models[i].Label = model.Name + " (" + catalog.Models[i].Value + ")"
			}
		}
	}
	return catalog, nil
}

// RefreshModels é o mesmo para o provedor do perfil ativo.
func (s *Service) RefreshModels(ctx context.Context, activeProfile *profiles.Profile) ([]string, error) {
	activeProfile = s.ResolveProfileDefaults(ctx, activeProfile)
	if activeProfile == nil || activeProfile.Chat.LLMProvider == "" {
		return nil, fmt.Errorf("nenhum provedor LLM configurado no perfil ativo")
	}
	return s.RefreshModelsByProvider(ctx, activeProfile.Chat.LLMProvider)
}

// ActiveProviderInfo contém campos informativos sobre o provedor ativo.
type ActiveProviderInfo struct {
	ID                       string           `json:"id"`
	Name                     string           `json:"name"`
	Type                     llm.ProviderType `json:"type"`
	BaseURL                  string           `json:"base_url"`
	Model                    string           `json:"model"`
	SupportsAssistantPrefill bool             `json:"supports_assistant_prefill"`
	Error                    string           `json:"error,omitempty"`
}

// GetActiveProviderInfo retorna informações sobre o provedor do perfil ativo.
func (s *Service) GetActiveProviderInfo(ctx context.Context, activeProfile *profiles.Profile) ActiveProviderInfo {
	if activeProfile == nil {
		return ActiveProviderInfo{Error: "perfil ativo não encontrado"}
	}
	activeProfile = s.ResolveProfileDefaults(ctx, activeProfile)

	if s.registry == nil {
		return ActiveProviderInfo{Error: "registro de provedores não inicializado"}
	}
	provider := s.registry.Get(activeProfile.Chat.LLMProvider)
	if provider == nil {
		return ActiveProviderInfo{
			Error: fmt.Sprintf("provedor não encontrado: %s", activeProfile.Chat.LLMProvider),
		}
	}
	return ActiveProviderInfo{
		ID:                       provider.ID,
		Name:                     provider.Name,
		Type:                     provider.Type,
		BaseURL:                  provider.BaseURL,
		Model:                    provider.Model,
		SupportsAssistantPrefill: llm.SupportsAssistantPrefill(provider),
	}
}

// SupportsAssistantPrefill aplica a mesma resolução de perfil usada em runtime
// para decidir se a continuação explícita pode enviar assistant prefill.
func (s *Service) SupportsAssistantPrefill(ctx context.Context, activeProfile *profiles.Profile) bool {
	if activeProfile == nil || s.registry == nil {
		return false
	}
	activeProfile = s.ResolveProfileDefaults(ctx, activeProfile)
	if activeProfile == nil {
		return false
	}
	return llm.SupportsAssistantPrefill(s.registry.Get(activeProfile.Chat.LLMProvider))
}

// UsesAgentTurn informa se o turno do perfil é conduzido por um agente externo
// (provider ACP). Nesse caso as ferramentas são do agente, e o app planeja o
// turno sem oferecer as suas (AEP-0084 D7).
func (s *Service) UsesAgentTurn(ctx context.Context, activeProfile *profiles.Profile) bool {
	if activeProfile == nil || s.registry == nil {
		return false
	}
	activeProfile = s.ResolveProfileDefaults(ctx, activeProfile)
	if activeProfile == nil {
		return false
	}
	return s.registry.Get(activeProfile.Chat.LLMProvider).IsACP()
}

// SupportsExplicitCacheControl aplica a resolução de perfil usada em runtime
// para decidir se o provider ativo aceita cache_control explícito no payload.
func (s *Service) SupportsExplicitCacheControl(ctx context.Context, activeProfile *profiles.Profile) bool {
	if activeProfile == nil || s.registry == nil {
		return false
	}
	activeProfile = s.ResolveProfileDefaults(ctx, activeProfile)
	if activeProfile == nil {
		return false
	}
	return llm.SupportsExplicitCacheControl(s.registry.Get(activeProfile.Chat.LLMProvider))
}

func (s *Service) credentialConfig(ctx context.Context, pattern string) (*credentials.AuthConfig, error) {
	if s.credMgr == nil {
		return nil, nil
	}
	return s.credMgr.GetConfigByPatternWithContext(ctx, pattern)
}

func sameCredentialOrigin(a, b string) bool {
	u, err := url.Parse(a)
	if err != nil {
		return false
	}
	v, err := url.Parse(b)
	if err != nil {
		return false
	}
	port := func(u *url.URL) string {
		if p := u.Port(); p != "" {
			return p
		}
		switch strings.ToLower(u.Scheme) {
		case "https":
			return "443"
		case "http":
			return "80"
		default:
			return ""
		}
	}
	return strings.EqualFold(u.Scheme, v.Scheme) && strings.EqualFold(u.Hostname(), v.Hostname()) && port(u) == port(v)
}

func (s *Service) applyProbeAuth(ctx context.Context, req TestRequest, target *http.Request) error {
	var provider *llm.ProviderConfig
	if req.ProviderID != "" && s.registry != nil {
		provider = s.registry.Get(req.ProviderID)
		if provider == nil {
			return fmt.Errorf("provedor não encontrado")
		}
		if provider.EffectiveAuthMode() == llm.AuthModeNone {
			target.Header.Del("Authorization")
			return nil
		}
	}
	if strings.TrimSpace(req.APIKey) != "" {
		return credentials.ApplyAuth(target, &credentials.AuthConfig{Source: "static", Type: "bearer", Token: strings.TrimSpace(req.APIKey)})
	}
	if req.ProviderID == "" {
		if s.credMgr == nil {
			return nil
		}
		u, err := url.Parse(req.BaseURL)
		if err != nil {
			return err
		}
		auth, err := s.credMgr.GetByPatternWithContext(ctx, u.Hostname())
		if err != nil {
			return err
		}
		return credentials.ApplyAuth(target, auth)
	}
	if provider == nil {
		return nil
	}
	if !sameCredentialOrigin(req.BaseURL, provider.BaseURL) {
		return fmt.Errorf("URL alterada: informe uma credencial para testar o novo destino")
	}
	if s.credMgr == nil {
		return fmt.Errorf("credential manager indisponível")
	}
	auth, err := s.credMgr.GetByPatternWithContext(ctx, provider.CredentialPattern)
	if err != nil {
		if provider.EffectiveAuthMode() == llm.AuthModeOptional {
			return nil
		}
		return err
	}
	if auth == nil {
		if provider.EffectiveAuthMode() == llm.AuthModeOptional {
			return nil
		}
		return fmt.Errorf("credencial não configurada")
	}
	if provider.EffectiveAuthMode() == llm.AuthModeOptional && auth.Type == "bearer" && strings.TrimSpace(auth.Token) == "" {
		return nil
	}
	return credentials.ApplyAuth(target, auth)
}

// Keep the same session reservation for existing references and legacy API keys.
// The APIKey compatibility path still uses separate vault/consumer writes.
func (s *Service) saveWithoutCredentialDraft(ctx context.Context, p *llm.ProviderConfig, generation uint64, apiKey string, makeDefault bool) error {
	return s.registry.WithGeneration(generation, func() error {
		if apiKey != "" {
			if credentials.IsManagedPattern(p.CredentialPattern) {
				return oauthflow.ErrConflict
			}
			if err := s.credMgr.RegisterPatternWithContext(ctx, p.CredentialPattern, &credentials.AuthConfig{Source: "static", Type: "bearer", Token: apiKey}); err != nil {
				return err
			}
		}
		if err := s.store.Save(ctx, []*llm.ProviderConfig{p}); err != nil {
			return err
		}
		if err := s.registry.RegisterGeneration(p, generation); err != nil {
			return err
		}
		if makeDefault {
			if err := s.store.SetDefault(ctx, p.ID); err != nil {
				logging.Warnf(ctx, "providers.service", "[providers] Aviso: erro ao marcar como default: %v", err)
			}
		}
		return nil
	})
}
