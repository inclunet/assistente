package mcp

import (
	"assistente/internal/logging"
	"assistente/internal/oauthflow"
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net"
	"net/http"
	"os"
	"os/exec"
	"reflect"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"assistente/internal/configdir"
	"assistente/internal/credentials"
	"assistente/internal/database"
	"assistente/internal/osutil"
	"assistente/internal/portability"
	"assistente/internal/toolcatalog"
	"assistente/internal/tools"
	"assistente/internal/tools/invocationctx"
	"assistente/internal/userctx"

	mcpsdk "github.com/modelcontextprotocol/go-sdk/mcp"
	"gorm.io/gorm"
)

const (
	// configSubdir é o subdiretório de .assistente/ para configs MCP
	configSubdir = "mcp"

	// connectTimeout é o timeout para conexão com um servidor MCP
	connectTimeout = 30 * time.Second

	// listToolsTimeout é o timeout para listar tools de um servidor
	listToolsTimeout = 15 * time.Second

	// closeAllWaitTimeout é o teto de espera pelo join das goroutines de
	// background (refresh OAuth e reconexões) durante o CloseAll. Defensivo.
	closeAllWaitTimeout = 10 * time.Second

	// maxRetries é o número máximo de tentativas rápidas de reconexão
	maxRetries = 3

	// baseRetryDelay é o delay inicial para retry (exponential backoff)
	baseRetryDelay = 15 * time.Second

	// maxRetryDelay é o delay máximo entre retries (usado no modo lento)
	maxRetryDelay = 5 * time.Minute
)

// emitFunc é a callback para emitir eventos Wails
type emitFunc func(event string, data any)

// ToolCatalog é o contrato do catálogo de tools que o MCP CONSOME (não possui).
// A persistência/sync do tool_catalog vive em internal/toolcatalog (AEP-0077,
// Fase 2 / #120); o MCP delega builtins/bridge a esse serviço.
type ToolCatalog interface {
	ListTools(ctx context.Context, filter tools.ToolCatalogFilter) ([]tools.ToolCatalogEntry, error)
	MarkServerToolsUnavailable(ctx context.Context, serverID string, seenNames []string, reason string) (int, error)
	RecordToolTest(ctx context.Context, toolName, status, errorMessage string) error
	RecordToolTestByID(ctx context.Context, toolCatalogID, status, errorMessage string) error
	SyncBuiltins(ctx context.Context, registry *tools.Registry) error
	SyncMCPServerTools(ctx context.Context, slug, serverID string, descriptors []toolcatalog.MCPToolDescriptor) error
}

// serverConnection mantém o estado runtime de um servidor MCP conectado.
type serverConnection struct {
	origin               connectionOrigin // Configuração usada para abrir o transporte.
	oauthAuthorizationID string           // immutable owner captured when the transport is built
	sessionCtx           context.Context
	client               *mcpsdk.Client
	session              *mcpsdk.ClientSession
	cancelSession        context.CancelFunc         // encerra todo o ciclo de vida da sessão
	sessionDone          chan error                 // recebe o resultado de Wait quando a sessão termina
	sessionEnded         bool                       // protegido por Manager.mu; impede publicar sessão já encerrada
	sessionEndErr        error                      // resultado de Wait, protegido por Manager.mu
	bridges              []*MCPToolBridge           // tools registradas no registry
	logHandler           func(LogEntry)             // handler para logs do servidor
	progressHandler      func(ProgressNotification) // handler para progresso
	resourceSubHandler   func(ResourceUpdated)      // handler para resource updates
}

// connectionAttempt representa todo o Connect em andamento, não apenas a
// chamada ao SDK. Disconnect espera done antes de retornar, impedindo que uma
// sessão seja publicada depois de o usuário já tê-la desconectado.
type connectionAttempt struct {
	origin               connectionOrigin
	oauthAuthorizationID string
	reconnectAttemptID   uint64
	cancel               context.CancelFunc
	done                 chan struct{}
}

type managedAttempt struct {
	reconnectAttemptID uint64
	cancel             context.CancelFunc
	done               chan struct{}
}

type reconnectAttempt struct {
	id                   uint64
	oauthAuthorizationID string
	cancel               context.CancelFunc
}

// Manager gerencia servidores MCP: configuração, conexão, discovery de tools.
// Thread-safe para uso concorrente.
type Manager struct {
	promptCredential       func(context.Context, ServerConfig) (*credentials.AuthConfig, error)
	preparePackage         func(context.Context, ServerConfig, bool) (LocalProcess, error)
	configReloadMu         sync.Mutex      // serializes snapshots read by configuration reloads
	retiringLegacy         map[string]bool // blocks Connect until legacy cleanup effects finish
	snapshotRoot           string          // optional test root; production stays outside exported config
	managedAttempts        map[string]*managedAttempt
	mu                     sync.RWMutex
	resolver               *configdir.Resolver
	repo                   Repository
	catalog                ToolCatalog
	credMgr                *credentials.Manager
	registry               *tools.Registry
	emitEvent              emitFunc
	llmHandler             func(context.Context, SamplingRequest) (string, error) // handler para sampling requests
	servers                map[string]*ServerStatus                               // slug -> status
	connections            map[string]*serverConnection                           // slug -> connection ativa
	connectCancels         map[string]*connectionAttempt                          // slug -> tentativa de Connect em andamento
	reconnectCancels       map[string]*reconnectAttempt                           // slug -> retry automático em andamento
	disconnectCleanups     map[string]chan struct{}                               // slug -> cleanup fora do lock em andamento
	nextReconnectAttemptID uint64                                                 // protegido por mu; impede cleanup antigo de limpar retry novo
	ctx                    context.Context
	cancel                 context.CancelFunc
	bgWG                   sync.WaitGroup // join de refresh OAuth e reconexões no CloseAll
	bgMu                   sync.Mutex     // protege bgClosed e serializa Add(1) contra Wait (evita WaitGroup misuse)
	bgClosed               bool           // true após CloseAll iniciar o join; bloqueia novas goroutines rastreadas
	authContext            func() context.Context
	networkMu              sync.RWMutex
	networkAuthorizer      oauthflow.NetworkAuthorizer
	roots                  []Root // workspace roots globais
	connectTimeout         time.Duration
	stdioCommandPolicy     func(context.Context, ServerConfig) error

	// transportFactory existe para testes de lifecycle sem processos ou rede
	// externa. Em produção, createTransport usa os transports oficiais.
	transportFactory func(context.Context, string, ServerConfig) (mcpsdk.Transport, error)
}

// goTracked executa fn numa goroutine rastreada por bgWG, permitindo que
// CloseAll aguarde o término dos trabalhos de background antes do shutdown.
func (m *Manager) goTracked(fn func()) {
	m.tryGoTracked(fn)
}

// tryGoTracked informa se a goroutine pôde ser iniciada. Os chamadores que
// publicam canais de conclusão usam o retorno para fechá-los quando CloseAll
// já bloqueou a criação de novo trabalho.
//
// O Add(1) é serializado com a flag bgClosed sob bgMu: depois que CloseAll
// marca bgClosed (antes de chamar bgWG.Wait()), tryGoTracked vira no-op. Isso
// garante que nenhum Add ocorra concorrente ao Wait — caso contrário o
// runtime aborta com "sync: WaitGroup misuse: Add called concurrently with
// Wait" quando uma reconexão dispara trabalho rastreado durante o shutdown.
// bgMu é dedicado (não reusa m.mu) porque goTracked pode ser chamado com m.mu retido.
func (m *Manager) tryGoTracked(fn func()) bool {
	m.bgMu.Lock()
	if m.bgClosed {
		m.bgMu.Unlock()
		return false
	}
	m.bgWG.Add(1)
	m.bgMu.Unlock()
	go func() {
		defer m.bgWG.Done()
		fn()
	}()
	return true
}

// waitBackground aguarda o término das goroutines rastreadas em bgWG, com
// timeout defensivo para não travar o shutdown caso alguma fique presa.
func (m *Manager) waitBackground(timeout time.Duration) {
	done := make(chan struct{})
	go func() {
		m.bgWG.Wait()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(timeout):
		logging.Warnf(context.Background(), "mcp.manager", "[MCP] Timeout aguardando goroutines de background no shutdown")
	}
}

// NewManager cria um novo gerenciador de servidores MCP.
func NewManager(registry *tools.Registry, credMgr *credentials.Manager, emitEvent emitFunc) *Manager {
	ctx, cancel := context.WithCancel(context.Background())
	return &Manager{
		resolver:           configdir.NewResolver(configSubdir),
		credMgr:            credMgr,
		registry:           registry,
		emitEvent:          emitEvent,
		servers:            make(map[string]*ServerStatus),
		connections:        make(map[string]*serverConnection),
		connectCancels:     make(map[string]*connectionAttempt),
		reconnectCancels:   make(map[string]*reconnectAttempt),
		disconnectCleanups: make(map[string]chan struct{}),
		ctx:                ctx,
		cancel:             cancel,
		connectTimeout:     connectTimeout,
	}
}

// SetRepository configura o backing store persistido do Manager.
// O DB é a fonte de verdade runtime; arquivos JSON antigos são apenas entrada
// de importação idempotente no startup.
func (m *Manager) SetRepository(repo Repository) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.repo = repo
}

func (m *Manager) repository() Repository {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.repo
}

// SetCatalog injeta o catálogo de tools que o Manager consome. A persistência/
// sync do tool_catalog é de responsabilidade do pacote internal/toolcatalog.
func (m *Manager) SetCatalog(catalog ToolCatalog) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.catalog = catalog
}

func (m *Manager) toolCatalog() ToolCatalog {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.catalog
}

func (m *Manager) RecordToolTest(ctx context.Context, toolName string, success bool, errorMessage string) error {
	catalog := m.toolCatalog()
	if catalog == nil {
		return nil
	}
	status := tools.ToolTestStatusOK
	if !success {
		status = tools.ToolTestStatusError
	}
	return catalog.RecordToolTest(ctx, toolName, status, errorMessage)
}

func (m *Manager) RecordToolTestStatus(ctx context.Context, toolName, status, errorMessage string) error {
	catalog := m.toolCatalog()
	if catalog == nil {
		return nil
	}
	return catalog.RecordToolTest(ctx, toolName, status, errorMessage)
}

func (m *Manager) RecordToolTestStatusByID(ctx context.Context, toolCatalogID, status, errorMessage string) error {
	catalog := m.toolCatalog()
	if catalog == nil {
		return nil
	}
	return catalog.RecordToolTestByID(ctx, toolCatalogID, status, errorMessage)
}

func (m *Manager) ListToolCatalog(ctx context.Context, filter tools.ToolCatalogFilter) ([]tools.ToolCatalogEntry, error) {
	catalog := m.toolCatalog()
	if catalog == nil {
		return []tools.ToolCatalogEntry{}, nil
	}
	return catalog.ListTools(ctx, filter)
}

func (m *Manager) GetLogs(slug string, limit int) ([]MCPServerLog, error) {
	repo := m.repository()
	if repo == nil {
		return nil, fmt.Errorf("repository MCP não configurado")
	}
	return repo.GetLogs(m.credentialContext(), slug, limit)
}

func (m *Manager) markServerToolsUnavailable(slug, reason string) {
	m.mu.RLock()
	status := m.servers[slug]
	serverID := ""
	ownerUserID := ""
	if status != nil {
		serverID = strings.TrimSpace(status.ID)
		ownerUserID = status.Config.UserID
	}
	m.mu.RUnlock()
	if serverID == "" {
		return
	}
	ctx := m.credentialContext()
	if _, err := database.RequireUserID(ctx); err != nil {
		if ownerUserID == "" {
			logging.Errorf(context.Background(), "mcp.manager", "[MCP:%s] não foi possível marcar tools indisponíveis sem usuário autenticado: %v", slug, err)
			return
		}
		ctx = database.WithUserID(context.Background(), ownerUserID)
	}
	m.markServerToolsUnavailableByID(ctx, serverID, reason, false)
}

func (m *Manager) markServerToolsUnavailableByID(ctx context.Context, serverID, reason string, retiring bool) {
	catalog := m.toolCatalog()
	if catalog == nil {
		return
	}
	if _, err := catalog.MarkServerToolsUnavailable(ctx, serverID, nil, reason); err != nil {
		// A remoção no banco já desanexou as ferramentas na mesma transação.
		if retiring && errors.Is(err, gorm.ErrRecordNotFound) {
			return
		}
		if benignCtxCancel(ctx, err) {
			logging.Debugf(context.Background(), "mcp.manager", "[MCP:%s] marcação de tools indisponíveis cancelada (shutdown): %v", serverID, err)
		} else {
			logging.Errorf(context.Background(), "mcp.manager", "[MCP:%s] erro ao marcar tools indisponíveis no catálogo: %v", serverID, err)
		}
	}
}

// benignCtxCancel indica que a falha é apenas efeito de cancelamento do
// contexto-pai (shutdown/troca de usuário/timeout de login), não uma anomalia.
// Nesses casos logamos em Debug em vez de ERRO, para não poluir o log durante o
// encerramento. IMPORTANTE: um context.DeadlineExceeded "solto" no erro (sem o
// ctx-pai encerrado) NÃO é considerado benigno — é o caso de timeout real de
// handshake MCP por conexão (connectTimeout), que deve continuar em ERRO.
func benignCtxCancel(ctx context.Context, err error) bool {
	if ctx != nil && ctx.Err() != nil {
		return true
	}
	return errors.Is(err, context.Canceled)
}

func (m *Manager) StartLogRetention(interval, maxAge time.Duration) {
	repo := m.repository()
	if repo == nil || interval <= 0 || maxAge <= 0 {
		return
	}
	go func() {
		clean := func() {
			deleted, err := repo.CleanOldLogs(maxAge)
			if err != nil {
				logging.Errorf(context.Background(), "mcp.manager", "[MCP] erro ao limpar logs antigos: %v", err)
				return
			}
			if deleted > 0 {
				logging.Infof(context.Background(), "mcp.manager", "[MCP] logs antigos removidos: %d", deleted)
			}
		}
		clean()
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		for {
			select {
			case <-m.ctx.Done():
				return
			case <-ticker.C:
				clean()
			}
		}
	}()
}

// SetAuthContextProvider configura o contexto usado para resolver credenciais
// user-scoped de servidores MCP.
func (m *Manager) SetAuthContextProvider(provider func() context.Context) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.authContext = provider
}

// SetStdioCommandPolicy installs the launch policy before connections can start.
func (m *Manager) SetStdioCommandPolicy(check func(context.Context, ServerConfig) error) {
	m.stdioCommandPolicy = check
}

func (m *Manager) credentialContext() context.Context {
	m.mu.RLock()
	provider := m.authContext
	m.mu.RUnlock()
	if provider == nil {
		return context.Background()
	}
	ctx := provider()
	if ctx == nil {
		return context.Background()
	}
	return ctx
}

// SetSamplingHandler configura o handler para requisições de sampling dos servidores.
func (m *Manager) SetSamplingHandler(handler func(context.Context, SamplingRequest) (string, error)) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.llmHandler = handler
}

// SetWorkspaceRoots configura os diretórios raiz do workspace.
// Servidores conectados serão notificados.
func (m *Manager) SetWorkspaceRoots(roots []Root) error {
	m.mu.Lock()
	m.roots = roots

	// Notifica todos os servidores conectados
	for slug, conn := range m.connections {
		if conn.session != nil {
			// Envia notificação em background
			go func(s string, session *mcpsdk.ClientSession, r []Root) {
				// Converte roots para formato do SDK
				sdkRoots := make([]mcpsdk.Root, len(r))
				for i, root := range r {
					sdkRoots[i] = mcpsdk.Root{
						URI:  root.URI,
						Name: root.Name,
					}
				}

				// TODO: Quando SDK suportar, usar session.NotifyRootsListChanged(ctx)
				logging.Infof(context.Background(), "mcp.manager", "[MCP] Roots disponíveis para '%s': %v", s, sdkRoots)
			}(slug, conn.session, roots)
		}

		// Atualiza status
		if status, ok := m.servers[slug]; ok {
			status.Roots = roots
		}
	}
	m.mu.Unlock()

	logging.Infof(context.Background(), "mcp.manager", "[MCP] Workspace roots atualizados: %d roots", len(roots))
	m.emit("mcp:roots_changed", map[string]any{"rootCount": len(roots)})

	return nil
}

// GetWorkspaceRoots retorna os workspace roots configurados.
func (m *Manager) GetWorkspaceRoots() []Root {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.roots
}

// LoadConfigs carrega configs persistidas e popula o estado runtime do Manager.
// NÃO conecta aos servidores — para isso
// chame AutoConnectAll depois (tipicamente do reloadUserScopedRuntime
// pós-Login, quando as credenciais user-scoped já estão em memória).
//
// A separação é o fix do AEP-0061: a versão antiga disparava
// `go m.Connect(slug)` para cada server enabled+autoconnect dentro
// daqui, e como LoadConfigs roda no startup pré-login, todos os
// servidores OAuth perdiam a credencial em memória, caíam no fallback
// "sem token", abriam o navegador para reauth — N janelas em paralelo.
func (m *Manager) LoadConfigs() error {
	m.configReloadMu.Lock()
	defer m.configReloadMu.Unlock()
	repo := m.repository()
	if repo == nil {
		return fmt.Errorf("repository MCP não configurado")
	}
	ctx := m.credentialContext()
	if _, err := database.RequireUserID(ctx); err != nil {
		logging.Infof(context.Background(), "mcp.manager", "[MCP] LoadConfigs aguardando usuário autenticado: %v", err)
		return nil
	}
	_, err := m.reconcileConfigsLocked(ctx, repo, reloadAtLogin, "")
	return err
}

// AutoConnectAll conecta sequencialmente a todos os servidores
// `Enabled && AutoConnect`. É o caminho legítimo pós-login: o caller
// (reloadUserScopedRuntime) já garantiu que as credenciais user-scoped
// estão em memória, então cada Connect resolve o token sem cair no
// flow OAuth interativo.
//
// Ordem é determinística (slug ordenado), serializada (um Connect por
// vez) e cancela imediatamente se `ctx` for cancelado. Não abre autorização
// interativa: grants expirados e cadastros legados exigem ação explícita.
func (m *Manager) AutoConnectAll(ctx context.Context) {
	m.mu.RLock()
	slugs := make([]string, 0, len(m.servers))
	for slug, s := range m.servers {
		if s.Config.Enabled && s.Config.AutoConnect {
			slugs = append(slugs, slug)
		}
	}
	m.mu.RUnlock()

	sort.Strings(slugs)

	for _, slug := range slugs {
		select {
		case <-ctx.Done():
			logging.Debugf(ctx, "mcp.manager", "[MCP] AutoConnectAll interrompido (shutdown): %v", ctx.Err())
			return
		default:
		}
		if err := m.connectWithContext(ctx, slug); err != nil {
			if benignCtxCancel(ctx, err) {
				logging.Debugf(ctx, "mcp.manager", "[MCP] AutoConnectAll: conexão de '%s' cancelada (shutdown): %v", slug, err)
			} else {
				logging.Errorf(ctx, "mcp.manager", "[MCP] AutoConnectAll: erro ao conectar '%s': %v", slug, err)
			}
		}
	}
}

// Connect conecta a um servidor MCP pelo slug.
func (m *Manager) Connect(slug string) error {
	return m.connect(slug, true)
}

// ConnectWithContext serves tool actions using the caller's interaction scope.
// Background tools never inherit the desktop Connect action's consent permission.
func (m *Manager) ConnectWithContext(ctx context.Context, slug string) (connectErr error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	m.mu.RLock()
	previous := m.connections[slug]
	previousStatus := m.servers[slug]
	ended := previous != nil && previous.sessionEnded
	m.mu.RUnlock()
	if ended {
		// O watcher já confirmou o encerramento. O uso atual antecipa o retry
		// agendado, sem tocar em uma conexão que outra chamada tenha substituído.
		m.supersedeReconnectWithManualConnect(slug)
		defer func() {
			if connectErr == nil || ctx.Err() != nil || errors.Is(connectErr, context.Canceled) ||
				errors.Is(connectErr, oauthflow.ErrReauthorize) ||
				errors.Is(connectErr, oauthflow.ErrPermission) ||
				errors.Is(connectErr, oauthflow.ErrClientConfiguration) {
				return
			}
			// Reserve antes de lançar: Desconectar deve poder cancelar o retry.
			m.mu.Lock()
			status := m.servers[slug]
			if status == nil || status != previousStatus || !status.Config.Enabled ||
				status.Status != StatusError || status.Reconnecting || m.ctx.Err() != nil ||
				m.connections[slug] != nil || m.connectCancels[slug] != nil || m.managedAttempts[slug] != nil {
				m.mu.Unlock()
				return
			}
			retryCtx, attemptID := m.reserveReconnectAttemptLocked(slug, status)
			m.mu.Unlock()
			m.launchReconnectAttempt(slug, retryCtx, attemptID)
		}()
		if m.detachConnection(slug, previous) {
			_ = closeServerConnection(slug, previous, true)
		}
	}
	connected, err := m.waitForConnection(ctx, slug)
	if err != nil || connected {
		return err
	}
	cfg, err := m.GetConfig(slug)
	if err != nil {
		return err
	}
	if cfg.Enabled && cfg.AuthType == AuthOAuth2PKCE && cfg.OAuthAuthorizationID != "" {
		if _, err := m.resolveManagedOAuth(ctx, *cfg, ""); err != nil {
			return err
		}
	}
	err = m.connectWithParentContext(ctx, slug, false, 0, true)
	if err == nil {
		return nil
	}
	// Outra chamada pode ter iniciado a conexão enquanto resolvíamos OAuth.
	connected, waitErr := m.waitForConnection(ctx, slug)
	if waitErr != nil || connected {
		return waitErr
	}
	return err
}

// A tentativa inclui discovery: uma sessão publicada provisoriamente ainda não
// confirma que o registry esteja pronto. Leia conexão e tentativa sob o mesmo lock.
func (m *Manager) waitForConnection(ctx context.Context, slug string) (bool, error) {
	for {
		if err := ctx.Err(); err != nil {
			return false, err
		}
		m.mu.RLock()
		var done <-chan struct{}
		if attempt := m.managedAttempts[slug]; attempt != nil {
			done = attempt.done
		} else if attempt := m.connectCancels[slug]; attempt != nil {
			done = attempt.done
		}
		_, connected := m.connections[slug]
		m.mu.RUnlock()
		if done == nil {
			return connected, nil
		}
		select {
		case <-ctx.Done():
			return false, ctx.Err()
		case <-done:
		}
	}
}

func (m *Manager) ReconnectWithContext(ctx context.Context, slug string) error {
	if err := m.Disconnect(slug); err != nil {
		return err
	}
	return m.ConnectWithContext(ctx, slug)
}

// allowConsent is granted only by explicit user actions, never background retry.
func (m *Manager) connect(slug string, allowConsent bool) (connectErr error) {
	return m.connectWithParentContext(m.ctx, slug, allowConsent, 0, false)
}

func (m *Manager) connectWithParentContext(parentCtx context.Context, slug string, allowConsent bool, retryAttemptID uint64, reuse bool) (connectErr error) {
	if parentCtx == nil {
		parentCtx = context.Background()
	}
	if err := parentCtx.Err(); err != nil {
		return err
	}
	if allowConsent && retryAttemptID == 0 {
		m.supersedeReconnectWithManualConnect(slug)
	}
	cfg, err := m.GetConfig(slug)
	if err != nil {
		return err
	}
	if cfg.Enabled && AllowsInteractiveOAuth(parentCtx) && (cfg.AuthType == AuthBearer || cfg.AuthType == AuthBasic) {
		if err := m.ensureInteractiveCredential(parentCtx, *cfg); err != nil {
			return err
		}
	}
	if err := oauthRuntimeError(*cfg); err != nil {
		m.setError(slug, err.Error())
		return err
	}
	if cfg.OAuthAuthorizationID != "" && cfg.Enabled && (cfg.AuthType == AuthOAuth2PKCE || (!allowConsent && cfg.AuthType == AuthOAuth2ClientCredentials)) {
		m.mu.RLock()
		_, connected := m.connections[slug]
		m.mu.RUnlock()
		if connected {
			if reuse {
				ready, err := m.waitForConnection(parentCtx, slug)
				if err != nil {
					return err
				}
				if !ready {
					return fmt.Errorf("conexão MCP '%s' não foi concluída", slug)
				}
				return nil
			}
			disconnect := m.Disconnect
			if !allowConsent {
				if retryAttemptID == 0 {
					return context.Canceled
				}
				disconnected, err := m.disconnectForRetry(slug, retryAttemptID)
				if err != nil {
					return err
				}
				if !disconnected {
					return context.Canceled
				}
			} else if err := disconnect(slug); err != nil {
				return err
			}
		}
		credentialCtx, cancelCredentialCtx := context.WithCancel(m.credentialContext())
		stopParentCancel := context.AfterFunc(parentCtx, cancelCredentialCtx)
		defer func() {
			stopParentCancel()
			cancelCredentialCtx()
		}()
		ctx, done, err := m.beginManagedAttemptWithGuard(credentialCtx, parentCtx, slug, retryAttemptID)
		if err != nil {
			return err
		}
		if err := parentCtx.Err(); err != nil {
			done()
			return err
		}
		defer done()
		defer func() {
			if connectErr == nil {
				return
			}
			if ctx.Err() != nil {
				m.resetConnectingStatus(slug)
				return
			}
			m.mu.RLock()
			status := m.servers[slug]
			connecting := status != nil && status.Status == StatusConnecting
			m.mu.RUnlock()
			if connecting {
				m.setError(slug, connectErr.Error())
			}
		}()
		if _, err = m.resolveManagedOAuthSilent(ctx, *cfg, ""); err != nil {
			if !allowConsent || !errors.Is(err, oauthflow.ErrReauthorize) {
				return err
			}
			if err = m.authorizeManagedOAuthInAttempt(ctx, slug, *cfg); err != nil {
				return err
			}
		}
		m.clearNeedsReauth(*cfg)
		return m.connectWithContextForRetry(ctx, slug, retryAttemptID, reuse)
	}
	return m.connectWithContextForRetry(parentCtx, slug, retryAttemptID, reuse)
}

func (m *Manager) connectWithContext(parentCtx context.Context, slug string) error {
	return m.connectWithContextForRetry(parentCtx, slug, 0, false)
}

func (m *Manager) connectWithContextForRetry(parentCtx context.Context, slug string, retryAttemptID uint64, reuse bool) error {
	if parentCtx == nil {
		parentCtx = context.Background()
	}
	if err := parentCtx.Err(); err != nil {
		return err
	}

	identityCtx := parentCtx
	if _, err := database.RequireUserID(identityCtx); err != nil {
		identityCtx = m.credentialContext()
	}
	sessionBase := m.ctx
	if userID, err := database.RequireUserID(identityCtx); err == nil {
		sessionBase = database.WithUserID(sessionBase, userID)
	}

	m.mu.Lock()
	if err := parentCtx.Err(); err != nil {
		m.mu.Unlock()
		return err
	}
	if m.retiringLegacy[slug] {
		m.mu.Unlock()
		return oauthflow.ErrTransient
	}
	managedOwner := managedAttemptFromContext(parentCtx)
	if managed := m.managedAttempts[slug]; managed != nil && managed != managedOwner {
		m.mu.Unlock()
		return oauthflow.ErrConflict
	}
	if cleanupDone := m.disconnectCleanups[slug]; cleanupDone != nil {
		m.mu.Unlock()
		select {
		case <-cleanupDone:
			return m.connectWithContextForRetry(parentCtx, slug, retryAttemptID, reuse)
		case <-parentCtx.Done():
			return parentCtx.Err()
		}
	}
	status, ok := m.servers[slug]
	if !ok {
		m.mu.Unlock()
		return fmt.Errorf("servidor MCP '%s' não encontrado", slug)
	}

	if !status.Config.Enabled {
		m.mu.Unlock()
		return fmt.Errorf("servidor MCP '%s' está desabilitado", slug)
	}
	if err := oauthRuntimeError(status.Config); err != nil {
		m.mu.Unlock()
		m.setError(slug, err.Error())
		return err
	}

	if m.retiringLegacy[slug] {
		m.mu.Unlock()
		return oauthflow.ErrTransient
	}
	if attempt, connecting := m.connectCancels[slug]; connecting {
		m.mu.Unlock()
		if reuse {
			select {
			case <-parentCtx.Done():
				return parentCtx.Err()
			case <-attempt.done:
			}
			return m.connectWithContextForRetry(parentCtx, slug, retryAttemptID, reuse)
		}
		return fmt.Errorf("servidor MCP '%s' já está conectando — use Desconectar para cancelar", slug)
	}

	// Se já conectado, desconecta primeiro. Ordem de locks: Disconnect adquire
	// m.mu internamente, então liberamos o lock antes de chamá-lo e o
	// readquirimos depois (evita deadlock por re-entrância no RWMutex).
	if _, connected := m.connections[slug]; connected {
		if reuse {
			m.mu.Unlock()
			return parentCtx.Err()
		}
		m.mu.Unlock()
		if managedOwner != nil {
			if err := m.disconnectWithManagedOwner(parentCtx, slug, managedOwner); err != nil {
				return err
			}
		} else if retryAttemptID != 0 {
			disconnected, err := m.disconnectForRetry(slug, retryAttemptID)
			if err != nil {
				return err
			}
			if !disconnected {
				return context.Canceled
			}
		} else {
			_ = m.Disconnect(slug)
		}
		m.mu.Lock()
		if err := parentCtx.Err(); err != nil {
			m.mu.Unlock()
			return err
		}
		status, ok = m.servers[slug]
		if m.retiringLegacy[slug] {
			m.mu.Unlock()
			return oauthflow.ErrTransient
		}
		if !ok {
			m.mu.Unlock()
			return fmt.Errorf("servidor MCP '%s' não encontrado", slug)
		}
		if !status.Config.Enabled {
			m.mu.Unlock()
			return fmt.Errorf("servidor MCP '%s' está desabilitado", slug)
		}
		if err := oauthRuntimeError(status.Config); err != nil {
			m.mu.Unlock()
			m.setError(slug, err.Error())
			return err
		}
	}

	// O contexto entregue ao SDK governa toda a jsonrpc2.Connection. Por isso
	// ele é persistente e só termina em Disconnect/CloseAll (ou falha da
	// sessão), nunca no retorno desta função. O timeout do handshake é imposto
	// separadamente em connectClientSession.
	sessionCtx, sessionCancel := context.WithCancel(sessionBase)
	sessionCtx = withOAuthInteraction(sessionCtx)
	sessionCtx = oauthflow.WithNetworkAuthorizer(sessionCtx, m.authorizeOAuthNetwork)
	attempt := &connectionAttempt{origin: originOf(status.Config), cancel: sessionCancel, done: make(chan struct{}), oauthAuthorizationID: status.Config.OAuthAuthorizationID, reconnectAttemptID: retryAttemptID}
	m.connectCancels[slug] = attempt
	stopParentCancel := context.AfterFunc(parentCtx, sessionCancel)
	status.Status = StatusConnecting
	status.Error = ""
	cfg := status.Config
	if cfg.Transport == TransportStdio {
		// O processo e a reconciliação devem observar os mesmos argumentos e ambiente.
		cfg.Args, cfg.Env = attempt.origin.args, attempt.origin.env
	}
	m.mu.Unlock()

	defer func() {
		stopParentCancel()
		m.mu.Lock()
		if m.connectCancels[slug] == attempt {
			delete(m.connectCancels, slug)
		}
		m.mu.Unlock()
		close(attempt.done)
	}()

	m.emit("mcp:server_connecting", map[string]string{"slug": slug})

	// Cria o cliente MCP
	client := mcpsdk.NewClient(
		&mcpsdk.Implementation{
			Name:    "assistente",
			Version: "1.0.0",
		},
		nil,
	)

	if err := parentCtx.Err(); err != nil {
		sessionCancel()
		m.resetConnectingStatus(slug)
		return err
	}

	// Probe SSE: para Streamable HTTP, verifica se o servidor suporta SSE
	// antes de conectar, evitando esperar timeouts longos em 5 retries do SDK.
	if cfg.Transport == TransportStreamable && !cfg.DisableSSE && cfg.URL != "" {
		httpClient := m.buildAuthHTTPClient(sessionCtx, slug, cfg)
		probeCtx, probeCancel := context.WithCancel(sessionCtx)
		stopParentCancel := context.AfterFunc(parentCtx, probeCancel)
		sseSupported, reason, probeErr := probeSSESupport(probeCtx, cfg.URL, httpClient)
		stopParentCancel()
		probeCancel()
		if probeErr != nil {
			sessionCancel()
			m.setError(slug, probeErr.Error())
			return probeErr
		}
		if denied := oauthflow.NetworkAuthorizationError(sessionCtx); denied != nil {
			sessionCancel()
			m.setError(slug, denied.Error())
			return denied
		}
		if !sseSupported {
			if err := parentCtx.Err(); err != nil {
				sessionCancel()
				m.resetConnectingStatus(slug)
				return err
			}
			if sessionCtx.Err() != nil {
				m.resetConnectingStatus(slug)
				return sessionCtx.Err()
			}
			logging.Debugf(sessionCtx, "mcp.manager", "[MCP:%s] SSE não suportado (%s) — usando polling", slug, reason)
			cfg.DisableSSE = true
		}
	}

	if err := parentCtx.Err(); err != nil {
		sessionCancel()
		m.resetConnectingStatus(slug)
		return err
	}

	// Cria o transport com base no tipo (inclui autenticação se configurada)
	var transport mcpsdk.Transport
	var err error
	if cfg.Transport == TransportPackageStdio {
		if m.preparePackage == nil {
			err = errors.New("runtime de MCP empacotado indisponível")
		} else {
			actionCtx, cancel := context.WithCancel(identityCtx)
			stop := context.AfterFunc(sessionCtx, cancel)
			desktop, _ := parentCtx.Value(packageDesktopAction{}).(bool)
			var proc LocalProcess
			proc, err = m.preparePackage(actionCtx, cfg, desktop)
			defer stop()
			defer cancel()
			if err == nil {
				transport = proc.transport(sessionCtx)
			}
		}
	} else {
		transportCtx := sessionCtx
		if inv, ok := invocationctx.Get(parentCtx); cfg.Transport == TransportStdio && ok && inv.ProfileSlug != "" {
			transportCtx = invocationctx.With(sessionCtx, invocationctx.InvocationContext{ProfileSlug: inv.ProfileSlug})
		}
		transport, err = m.createTransport(transportCtx, slug, cfg)
	}
	if err != nil {
		if sessionCtx.Err() != nil {
			m.resetConnectingStatus(slug)
			return sessionCtx.Err()
		}
		sessionCancel()
		m.setError(slug, fmt.Sprintf("erro ao criar transport: %v", err))
		return err
	}

	session, err := m.connectClientSessionWithTimeout(parentCtx, sessionCtx, sessionCancel, client, transport)
	if err != nil {
		if packaged, ok := transport.(*revisionTransport); ok {
			err = errors.Join(err, packaged.cleanup())
		}
		// SSE failure: auto-fallback to polling (disable SSE and retry once)
		if sessionCtx.Err() == nil && parentCtx.Err() == nil &&
			!cfg.DisableSSE && cfg.Transport == TransportStreamable &&
			strings.Contains(err.Error(), "standalone SSE") {
			logging.Infof(context.Background(), "mcp.manager", "[MCP:%s] SSE falhou — tentando reconectar sem SSE (polling)", slug)
			cfg.DisableSSE = true
			m.mu.Lock()
			if s, ok := m.servers[slug]; ok {
				s.Config.DisableSSE = true
			}
			m.mu.Unlock()
			if cfg.OAuthAuthorizationID != "" {
				_ = m.persistManagedPolling(sessionCtx, cfg)
			} else {
				_ = m.SaveConfig(slug, cfg)
			}

			client = mcpsdk.NewClient(&mcpsdk.Implementation{Name: "assistente", Version: "1.0.0"}, nil)
			transport2, err2 := m.createTransport(sessionCtx, slug, cfg)
			if err2 == nil {
				// O fallback é uma nova tentativa e recebe seu próprio orçamento
				// completo de handshake.
				session, err = m.connectClientSessionWithTimeout(parentCtx, sessionCtx, sessionCancel, client, transport2)
			} else {
				err = err2
			}
		}
		if err != nil {
			if sessionCtx.Err() != nil || parentCtx.Err() != nil ||
				errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
				sessionCancel()
				m.resetConnectingStatus(slug)
				if parentCtx.Err() != nil {
					return parentCtx.Err()
				}
				// O timeout do handshake também cancela sessionCtx para limpar
				// o transport. Preserve a causa original em vez de degradá-la
				// para context canceled.
				if errors.Is(err, context.DeadlineExceeded) {
					return err
				}
				if sessionCtx.Err() != nil {
					return sessionCtx.Err()
				}
				return err
			}
			sessionCancel()
			m.setError(slug, fmt.Sprintf("erro ao conectar: %v", err))
			return fmt.Errorf("falha ao conectar ao servidor MCP '%s': %w", slug, err)
		}
	}

	// Captura capabilities do servidor
	// TODO: Quando SDK expor ServerCapabilities(), capturar capabilities reais
	capabilities := ServerCapabilities{}
	logging.Infof(context.Background(), "mcp.manager", "[MCP] Servidor '%s' conectado (capabilities não disponíveis no SDK v1.3.0)", slug)

	// TODO: Quando SDK suportar, configurar handlers:
	// - session.SetLogHandler(logHandler)
	// - session.SetProgressHandler(progressHandler)
	// - session.SetResourceUpdatedHandler(resourceSubHandler)

	logHandler := m.createLogHandler(slug)
	progressHandler := m.createProgressHandler(slug)
	resourceSubHandler := m.createResourceUpdateHandler(slug)

	// Se temos roots configurados, armazenar para futuro uso
	m.mu.RLock()
	currentRoots := m.roots
	m.mu.RUnlock()

	if len(currentRoots) > 0 {
		logging.Infof(context.Background(), "mcp.manager", "[MCP] Roots disponíveis para '%s': %d roots", slug, len(currentRoots))
		// TODO: Quando SDK suportar, enviar via session.NotifyRootsListChanged
	}

	sessionDone := make(chan error, 1)
	conn := &serverConnection{
		origin:               attempt.origin,
		oauthAuthorizationID: cfg.OAuthAuthorizationID,
		sessionCtx:           sessionCtx,
		client:               client,
		session:              session,
		cancelSession:        sessionCancel,
		sessionDone:          sessionDone,
		logHandler:           logHandler,
		progressHandler:      progressHandler,
		resourceSubHandler:   resourceSubHandler,
	}

	// Publica provisoriamente a sessão para permitir o discovery. A tentativa
	// continua registrada até o discovery terminar, portanto
	// Disconnect ainda consegue cancelá-la e aguardar seu cleanup completo.
	m.mu.Lock()
	if m.connectCancels[slug] != attempt || sessionCtx.Err() != nil {
		m.mu.Unlock()
		sessionCancel()
		_ = closeAndWaitClientSession(session)
		m.resetConnectingStatus(slug)
		return context.Canceled
	}
	m.connections[slug] = conn
	m.mu.Unlock()
	watchSession := func() {
		waitErr := session.Wait()
		m.mu.Lock()
		conn.sessionEnded = true
		conn.sessionEndErr = waitErr
		m.mu.Unlock()
		sessionDone <- waitErr
		close(sessionDone)
		m.handleSessionEnded(slug, conn, waitErr)
	}
	if !m.tryGoTracked(watchSession) {
		// CloseAll pode bloquear novos Adds no bgWG entre a publicação da
		// conexão e o início do watcher. Ainda assim Wait precisa rodar:
		// closeServerConnection aguarda este canal e, portanto, coleta a
		// sessão antes de o shutdown retornar.
		go watchSession()
	}

	// Descobre tools, resources e prompts do servidor
	operationCtx, operationCancel := context.WithCancel(parentCtx)
	stopSessionCancel := context.AfterFunc(sessionCtx, operationCancel)
	err = m.refreshServerOfferingsWithContextFor(operationCtx, slug, conn)
	stopSessionCancel()
	operationCancel()
	if err != nil {
		if isSessionTerminationError(err) {
			// Preserve the remote termination before detaching the connection.
			// The watcher may still be waiting to acquire m.mu, so detaching first
			// would make it discard this lifecycle event.
			m.handleSessionEnded(slug, conn, err)
		}
		detached := m.detachConnection(slug, conn)
		_ = closeServerConnection(slug, conn, true)
		if detached {
			m.invalidateServerTools(slug, "connection failed during discovery")
		}
		if sessionCtx.Err() != nil || errors.Is(err, context.Canceled) {
			m.resetConnectingStatus(slug)
			return context.Canceled
		}
		m.setError(slug, fmt.Sprintf("erro ao descobrir offerings: %v", err))
		return fmt.Errorf("falha ao descobrir offerings do servidor MCP '%s': %w", slug, err)
	}

	now := time.Now()
	m.mu.Lock()
	// A publicação de StatusConnected é o ponto em que o chamador deixa de
	// possuir a sessão. Serialize o desarme do callback e a guarda com as
	// mudanças de ownership do Manager para que um cancelamento anterior à
	// publicação seja aplicado antes de aceitar a sessão.
	parentCancelStopped := stopParentCancel()
	if !parentCancelStopped || parentCtx.Err() != nil {
		sessionCancel()
	}
	if m.connectCancels[slug] != attempt || m.connections[slug] != conn || sessionCtx.Err() != nil {
		if m.connectCancels[slug] == attempt {
			if s, ok := m.servers[slug]; ok && s.Status == StatusConnecting {
				s.Status = StatusDisconnected
				s.Error = ""
			}
		}
		m.mu.Unlock()
		detached := m.detachConnection(slug, conn)
		_ = closeServerConnection(slug, conn, true)
		if detached {
			m.invalidateServerTools(slug, "connection attempt was canceled")
		}
		if err := parentCtx.Err(); err != nil {
			return err
		}
		return context.Canceled
	}
	if conn.sessionEnded {
		sessionErr := conn.sessionEndErr
		m.mu.Unlock()
		m.handleSessionEnded(slug, conn, sessionErr)
		detached := m.detachConnection(slug, conn)
		_ = closeServerConnection(slug, conn, true)
		if detached {
			m.invalidateServerTools(slug, "session ended during discovery")
		}
		return fmt.Errorf("sessão MCP '%s' encerrou durante a conexão", slug)
	}
	if s, ok := m.servers[slug]; ok && s.Status == StatusError {
		failure := s.Error
		m.mu.Unlock()
		detached := m.detachConnection(slug, conn)
		_ = closeServerConnection(slug, conn, true)
		if detached {
			m.invalidateServerTools(slug, "session failed during discovery")
		}
		if failure == "" {
			failure = "falha reportada durante o discovery"
		}
		return fmt.Errorf("sessão MCP '%s' falhou durante a conexão: %s", slug, failure)
	}
	if s, ok := m.servers[slug]; ok {
		s.Status = StatusConnected
		s.Error = ""
		s.Capabilities = capabilities
		s.Roots = currentRoots
		s.ConnectedAt = &now
		if retryAttemptID == 0 {
			s.RetryCount = 0
		}
	}
	m.mu.Unlock()

	m.emit("mcp:server_connected", map[string]any{
		"slug": slug,
	})
	m.logEvent(slug, "connected", "Servidor MCP conectado", map[string]any{
		"tool_count": len(m.GetTools(slug)),
		"transport":  cfg.Transport,
	})

	return nil
}

func isSessionTerminationError(err error) bool {
	if err == nil || errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return false
	}
	var expiredSessionErr *SessionExpiredError
	if errors.As(err, &expiredSessionErr) {
		return true
	}
	var networkErr *net.OpError
	if errors.As(err, &networkErr) || errors.Is(err, net.ErrClosed) || errors.Is(err, os.ErrClosed) {
		return true
	}
	return errors.Is(err, mcpsdk.ErrConnectionClosed) ||
		errors.Is(err, io.EOF) ||
		errors.Is(err, io.ErrUnexpectedEOF) ||
		errors.Is(err, io.ErrClosedPipe)
}

type clientConnectResult struct {
	session *mcpsdk.ClientSession
	err     error
}

// connectClientSession aplica timeout/cancelamento ao handshake sem entregar
// esse contexto efêmero ao jsonrpc2.NewConnection. Ao cancelar, espera o SDK
// fechar transport/processo antes de retornar, evitando goroutines e processos
// órfãos. O canal bufferizado cobre a corrida em que Connect conclui junto do
// timeout.
func connectClientSession(
	handshakeCtx context.Context,
	sessionCtx context.Context,
	sessionCancel context.CancelFunc,
	client *mcpsdk.Client,
	transport mcpsdk.Transport,
) (*mcpsdk.ClientSession, error) {
	resultCh := make(chan clientConnectResult, 1)
	go func() {
		session, err := client.Connect(sessionCtx, transport, nil)
		resultCh <- clientConnectResult{session: session, err: err}
	}()

	select {
	case result := <-resultCh:
		// O resultado e o deadline podem ficar prontos no mesmo instante. Se o
		// orçamento já expirou, não publique uma sessão vencedora por acaso nem
		// exponha o erro interno context canceled do cleanup.
		if handshakeCtx.Err() != nil {
			sessionCancel()
			_ = closeAndWaitClientSession(result.session)
			return nil, handshakeCtx.Err()
		}
		return result.session, result.err
	case <-handshakeCtx.Done():
		sessionCancel()
		result := <-resultCh
		_ = closeAndWaitClientSession(result.session)
		return nil, handshakeCtx.Err()
	case <-sessionCtx.Done():
		result := <-resultCh
		_ = closeAndWaitClientSession(result.session)
		return nil, sessionCtx.Err()
	}
}

func closeAndWaitClientSession(session *mcpsdk.ClientSession) error {
	if session == nil {
		return nil
	}
	closeErr := session.Close()
	waitErr := session.Wait()
	return errors.Join(closeErr, waitErr)
}

func (m *Manager) connectClientSessionWithTimeout(
	parentCtx context.Context,
	sessionCtx context.Context,
	sessionCancel context.CancelFunc,
	client *mcpsdk.Client,
	transport mcpsdk.Transport,
) (*mcpsdk.ClientSession, error) {
	handshakeCtx, handshakeCancel := oauthHandshakeContext(parentCtx, sessionCtx, m.connectTimeout)
	defer handshakeCancel()
	return connectClientSession(handshakeCtx, sessionCtx, sessionCancel, client, transport)
}

func (m *Manager) resetConnectingStatus(slug string) {
	m.mu.Lock()
	if s, ok := m.servers[slug]; ok && s.Status == StatusConnecting {
		s.Status = StatusDisconnected
		s.Error = ""
	}
	m.mu.Unlock()
}

func (m *Manager) refreshServerOfferingsWithContextFor(parentCtx context.Context, slug string, expected *serverConnection) error {
	m.mu.RLock()
	conn, ok := m.connections[slug]
	if !ok || (expected != nil && conn != expected) {
		m.mu.RUnlock()
		return fmt.Errorf("servidor '%s' não está conectado", slug)
	}
	session := conn.session
	m.mu.RUnlock()

	ctx, cancel := context.WithTimeout(parentCtx, listToolsTimeout)
	defer cancel()

	// Descobre tools
	toolsResult, err := session.ListTools(ctx, nil)
	if err != nil {
		return fmt.Errorf("erro ao listar ferramentas: %w", err)
	}

	var bridges []*MCPToolBridge
	var toolInfos []MCPToolInfo
	for _, mcpTool := range toolsResult.Tools {
		bridge := NewMCPToolBridge(slug, mcpTool, session)
		bridge.onSessionError = func(_ string, err error) {
			m.handleToolCallErrorForConnection(slug, conn, err)
		}
		bridges = append(bridges, bridge)
		toolInfos = append(toolInfos, bridge.ToMCPToolInfo())
	}

	// Descobre resources
	var resourceInfos []MCPResourceInfo
	resourcesResult, err := session.ListResources(ctx, nil)
	if isSessionTerminationError(err) {
		return fmt.Errorf("erro ao listar resources: %w", err)
	}
	if err == nil && resourcesResult != nil {
		for _, res := range resourcesResult.Resources {
			resourceInfos = append(resourceInfos, MCPResourceInfo{
				URI:         res.URI,
				Name:        res.Name,
				Description: res.Description,
				MIMEType:    res.MIMEType,
				ServerSlug:  slug,
			})
		}
	}

	// Descobre prompts
	var promptInfos []MCPPromptInfo
	promptsResult, err := session.ListPrompts(ctx, nil)
	if isSessionTerminationError(err) {
		return fmt.Errorf("erro ao listar prompts: %w", err)
	}
	if err == nil && promptsResult != nil {
		for _, prompt := range promptsResult.Prompts {
			args := make([]MCPPromptArgument, len(prompt.Arguments))
			for i, arg := range prompt.Arguments {
				args[i] = MCPPromptArgument{
					Name:        arg.Name,
					Description: arg.Description,
					Required:    arg.Required,
				}
			}
			promptInfos = append(promptInfos, MCPPromptInfo{
				Name:        prompt.Name,
				Description: prompt.Description,
				Arguments:   args,
				ServerSlug:  slug,
			})
		}
	}
	sortMCPBridges(bridges)
	sortMCPToolInfos(toolInfos)
	sortMCPResourceInfos(resourceInfos)
	sortMCPPromptInfos(promptInfos)

	// Atualiza registry: remove bridges antigos, registra novos
	m.mu.Lock()
	conn, ok = m.connections[slug]
	if !ok || (expected != nil && conn != expected) {
		m.mu.Unlock()
		return fmt.Errorf("servidor '%s' desconectou durante refresh", slug)
	}

	oldBridges := conn.bridges
	for _, old := range oldBridges {
		m.registry.Unregister(old.Name())
	}
	for _, bridge := range bridges {
		if err := m.registry.Register(bridge); err != nil {
			logging.Warnf(context.Background(), "mcp.manager", "[MCP] Aviso: tool '%s' já registrada: %v", bridge.Name(), err)
		}
	}
	conn.bridges = bridges

	changed := false
	if s, ok := m.servers[slug]; ok {
		changed = len(s.Tools) != len(toolInfos) ||
			len(s.Resources) != len(resourceInfos) ||
			len(s.Prompts) != len(promptInfos)
		s.Tools = toolInfos
		s.Resources = resourceInfos
		s.Prompts = promptInfos
	}
	m.mu.Unlock()

	if changed {
		m.emit("mcp:tools_changed", nil)
	}
	m.syncMCPToolsBestEffort(m.credentialContext(), slug, toolInfos)

	logging.Infof(context.Background(), "mcp.manager", "[MCP] Servidor '%s' offerings atualizados: %d tools, %d resources, %d prompts",
		slug, len(toolInfos), len(resourceInfos), len(promptInfos))

	return nil
}

// Disconnect desconecta de um servidor MCP.
// Se o servidor está em StatusConnecting, cancela a tentativa de conexão.
func (m *Manager) Disconnect(slug string) error {
	return m.disconnect(slug, false)
}

// After conversion only the runtime built from legacy credentials is retired.
// Selection and cancellation share the lock so a newer managed connection wins.
func (m *Manager) disconnect(slug string, legacyOnly bool) error {
	return m.disconnectWithRecovery(slug, legacyOnly, true)
}

func (m *Manager) disconnectForRetry(slug string, retryAttemptID uint64) (bool, error) {
	return m.disconnectWithRecoveryForAttempt(slug, false, false, retryAttemptID)
}

func (m *Manager) supersedeReconnectWithManualConnect(slug string) {
	m.mu.Lock()
	retry := m.reconnectCancels[slug]
	var pending []<-chan struct{}
	cleanupDone := m.disconnectCleanups[slug]
	if retry != nil {
		retry.cancel()
		delete(m.reconnectCancels, slug)
		if status := m.servers[slug]; status != nil && status.reconnectAttemptID == retry.id {
			status.Reconnecting = false
			status.reconnectAttemptID = 0
		}
		if attempt := m.connectCancels[slug]; attempt != nil && attempt.reconnectAttemptID == retry.id {
			attempt.cancel()
			pending = append(pending, attempt.done)
		}
		if attempt := m.managedAttempts[slug]; attempt != nil && attempt.reconnectAttemptID == retry.id {
			attempt.cancel()
			pending = append(pending, attempt.done)
		}
	}
	m.mu.Unlock()
	for _, done := range pending {
		if done != nil {
			<-done
		}
	}
	if cleanupDone != nil {
		<-cleanupDone
	}
}

func (m *Manager) disconnectWithRecovery(slug string, legacyOnly, cancelRecovery bool) error {
	_, err := m.disconnectWithRecoveryForAttempt(slug, legacyOnly, cancelRecovery, 0)
	return err
}

func (m *Manager) disconnectWithRecoveryForAttempt(slug string, legacyOnly, cancelRecovery bool, retryAttemptID uint64) (bool, error) {
	return m.disconnectWithRecoveryForAttemptAndOwner(slug, legacyOnly, cancelRecovery, retryAttemptID, nil, nil, nil)
}

func (m *Manager) disconnectWithManagedOwner(ctx context.Context, slug string, owner *managedAttempt) error {
	retryAttemptID := owner.reconnectAttemptID
	cancelRecovery := retryAttemptID == 0
	disconnected, err := m.disconnectWithRecoveryForAttemptAndOwner(slug, false, cancelRecovery, retryAttemptID, owner, ctx, nil)
	if err == nil && !disconnected && retryAttemptID != 0 {
		return oauthflow.ErrConflict
	}
	return err
}

// Uma edição nativa pode atualizar a configuração da próxima conexão enquanto
// o transporte anterior ainda atende chamadas. Ambos devem refletir o destino.
type connectionOrigin struct {
	id, owner, url, grant string
	transport             TransportType
	auth                  AuthType
	command               string
	args                  []string
	env                   map[string]string
}

func originOf(cfg ServerConfig) connectionOrigin {
	cfg.applyDefaults(cfg.Slug)
	origin := connectionOrigin{id: cfg.ID, owner: cfg.UserID, url: cfg.URL, grant: cfg.OAuthAuthorizationID, transport: cfg.Transport, auth: cfg.AuthType}
	if cfg.Transport == TransportStdio {
		origin.command = cfg.Command
		if len(cfg.Args) > 0 {
			origin.args = slices.Clone(cfg.Args)
		}
		if len(cfg.Env) > 0 {
			origin.env = maps.Clone(cfg.Env)
		}
	}
	return origin
}

type reloadObservation struct {
	published           ServerConfig
	connection, attempt connectionOrigin
	wanted              *ServerConfig
}

// A edição nativa pode omitir valores que o carregamento do repositório
// completa na leitura. Compare o significado da configuração nos dois lados.
func canonicalReloadConfig(cfg ServerConfig) ServerConfig {
	cfg.applyDefaults(cfg.Slug)
	return persistedLegacyConfig(cfg)
}

func (o reloadObservation) matches(cfg ServerConfig) bool {
	wanted := originOf(cfg)
	return reflect.DeepEqual(o.published, canonicalReloadConfig(cfg)) &&
		(o.connection.id == "" || reflect.DeepEqual(o.connection, wanted)) && (o.attempt.id == "" || reflect.DeepEqual(o.attempt, wanted))
}

// Uma edição só de nome pode chegar pelo banco antes de ser publicada na
// memória. Preserve a conexão sem sobrescrever outra edição durante a leitura.
func (m *Manager) publishStdioRename(original reloadObservation, cfg ServerConfig) bool {
	if cfg.Transport != TransportStdio || cfg.Name == original.published.Name {
		return false
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	status := m.servers[cfg.Slug]
	if status == nil || status.ID != cfg.ID {
		return false
	}
	now := m.observeReloadLocked(cfg.Slug, status)
	if !reflect.DeepEqual(now.published, original.published) {
		return false
	}
	now.published.Name = cfg.Name
	if !now.matches(cfg) {
		return false
	}
	status.Config.Name = cfg.Name
	return true
}

func (m *Manager) observeReloadLocked(slug string, status *ServerStatus) reloadObservation {
	o := reloadObservation{published: canonicalReloadConfig(status.Config)}
	if c := m.connections[slug]; c != nil {
		o.connection = c.origin
	}
	if a := m.connectCancels[slug]; a != nil {
		o.attempt = a.origin
	}
	return o
}

func (m *Manager) disconnectWithRecoveryForAttemptAndOwner(slug string, legacyOnly, cancelRecovery bool, retryAttemptID uint64, managedOwner *managedAttempt, managedOwnerCtx context.Context, retireConfig *reloadObservation) (bool, error) {
	m.mu.Lock()
	if retireConfig != nil {
		current := m.servers[slug]
		if current == nil || current.ID != retireConfig.published.ID {
			m.mu.Unlock()
			return false, nil
		}
		now := m.observeReloadLocked(slug, current)
		unchanged := reflect.DeepEqual(now.published, retireConfig.published)
		// A publicação nativa da configuração desejada só dispensa a retirada se
		// o transporte aberto e a tentativa de conexão também forem compatíveis.
		if retireConfig.wanted != nil && now.matches(*retireConfig.wanted) {
			m.mu.Unlock()
			return false, nil
		}
		if !unchanged && (retireConfig.wanted == nil || !reflect.DeepEqual(now.published, canonicalReloadConfig(*retireConfig.wanted))) {
			m.mu.Unlock()
			return false, nil
		}
	}
	if managedOwner != nil {
		if managedOwnerCtx == nil {
			m.mu.Unlock()
			return false, context.Canceled
		}
		if err := managedOwnerCtx.Err(); err != nil {
			m.mu.Unlock()
			return false, err
		}
		if m.managedAttempts[slug] != managedOwner {
			m.mu.Unlock()
			return false, context.Canceled
		}
	}
	if cleanupDone := m.disconnectCleanups[slug]; cleanupDone != nil {
		m.mu.Unlock()
		if managedOwner != nil && managedOwnerCtx != nil {
			if err := managedOwnerCtx.Err(); err != nil {
				return false, err
			}
			select {
			case <-cleanupDone:
				if err := managedOwnerCtx.Err(); err != nil {
					return false, err
				}
			case <-managedOwnerCtx.Done():
				return false, managedOwnerCtx.Err()
			}
		} else {
			<-cleanupDone
		}
		return m.disconnectWithRecoveryForAttemptAndOwner(slug, legacyOnly, cancelRecovery, retryAttemptID, managedOwner, managedOwnerCtx, retireConfig)
	}
	if retryAttemptID != 0 {
		status := m.servers[slug]
		retry := m.reconnectCancels[slug]
		if status == nil || retry == nil || retry.id != retryAttemptID || status.reconnectAttemptID != retryAttemptID || !status.Reconnecting {
			m.mu.Unlock()
			return false, nil
		}
	}
	conn, ok := m.connections[slug]
	managed := m.managedAttempts[slug]
	attempt := m.connectCancels[slug]
	reconnect := m.reconnectCancels[slug]
	if legacyOnly {
		managed = nil
		if conn != nil && conn.oauthAuthorizationID != "" {
			conn, ok = nil, false
		}
		if attempt != nil && attempt.oauthAuthorizationID != "" {
			attempt = nil
		}
		if reconnect != nil && reconnect.oauthAuthorizationID != "" {
			reconnect = nil
		}
	}
	if cancelRecovery && reconnect != nil {
		reconnect.cancel()
		delete(m.reconnectCancels, slug)
		if status := m.servers[slug]; status != nil && status.reconnectAttemptID == reconnect.id {
			status.Reconnecting = false
			status.reconnectAttemptID = 0
		}
	} else {
		reconnect = nil
	}
	if managed != nil && managed != managedOwner {
		managed.cancel()
	}
	// A retirada do pacote impede novas reservas antes de liberar o lock.
	// O cleanup continua dono da conexão e da tentativa já capturadas.
	if retireConfig != nil {
		delete(m.servers, slug)
	}
	if !ok && attempt == nil && managed == nil && reconnect == nil {
		status := m.servers[slug]
		if !cancelRecovery || legacyOnly || status == nil || status.Status == StatusDisconnected {
			m.mu.Unlock()
			return true, nil
		}
		// Uma desconexão explícita também encerra o estado de erro sem sessão.
		// Isso impede uma tentativa recém-finalizada de reservar outro retry.
	}
	if legacyOnly {
		if m.retiringLegacy == nil {
			m.retiringLegacy = make(map[string]bool)
		}
		if m.retiringLegacy[slug] {
			m.mu.Unlock()
			return true, nil
		}
		m.retiringLegacy[slug] = true
	}
	if m.disconnectCleanups == nil {
		m.disconnectCleanups = make(map[string]chan struct{})
	}
	cleanupDone := make(chan struct{})
	m.disconnectCleanups[slug] = cleanupDone

	if attempt != nil {
		attempt.cancel()
	}
	if conn != nil {
		if conn.cancelSession != nil {
			conn.cancelSession()
		}

		for _, bridge := range conn.bridges {
			m.registry.Unregister(bridge.Name())
		}
		delete(m.connections, slug)
	}

	if s, ok := m.servers[slug]; ok {
		s.Status = StatusDisconnected
		s.Error = ""
		s.Tools = []MCPToolInfo{}
		s.Resources = []MCPResourceInfo{}
		s.Prompts = []MCPPromptInfo{}
		s.ConnectedAt = nil
	}
	m.mu.Unlock()

	var closeErr error
	if conn != nil {
		closeErr = closeServerConnection(slug, conn, true)
	}
	if attempt != nil {
		<-attempt.done
	}
	if managed != nil && managed != managedOwner && managed.done != nil {
		<-managed.done
	}

	if retireConfig == nil {
		m.markServerToolsUnavailable(slug, "server disconnected")
	} else {
		// A descoberta por slug pode encontrar a identidade substituta.
		m.markServerToolsUnavailableByID(database.WithUserID(context.Background(), retireConfig.published.UserID), retireConfig.published.ID, "server disconnected", true)
	}
	logging.Infof(context.Background(), "mcp.manager", "[MCP] Servidor '%s' desconectado", slug)

	m.emit("mcp:server_disconnected", map[string]string{"slug": slug})
	m.emit("mcp:tools_changed", nil)
	if retireConfig == nil {
		m.logEvent(slug, "disconnected", "Servidor MCP desconectado", nil)
	}

	m.mu.Lock()
	delete(m.disconnectCleanups, slug)
	if legacyOnly {
		delete(m.retiringLegacy, slug)
	}
	close(cleanupDone)
	m.mu.Unlock()

	return true, closeErr
}

func (m *Manager) detachConnection(slug string, expected *serverConnection) bool {
	m.mu.Lock()
	detached := false
	if m.connections[slug] == expected {
		for _, bridge := range expected.bridges {
			m.registry.Unregister(bridge.Name())
		}
		delete(m.connections, slug)
		detached = true
	}
	m.mu.Unlock()
	return detached
}

func (m *Manager) invalidateServerTools(slug, reason string) {
	m.markServerToolsUnavailable(slug, reason)
	m.emit("mcp:tools_changed", nil)
}

func closeServerConnection(slug string, conn *serverConnection, expected bool) error {
	if conn == nil {
		return nil
	}
	waitCompleted := false
	var waitErr error
	if conn.sessionDone != nil {
		select {
		case result, ok := <-conn.sessionDone:
			// Canal fechado sem valor significa que o watcher nem chegou a
			// iniciar (CloseAll já havia bloqueado tryGoTracked), não que
			// session.Wait comprovou o encerramento.
			waitCompleted = ok
			if ok {
				waitErr = result
				// O watcher fecha o canal logo depois do envio. Aguarde esse
				// passo também para que o retorno represente um join completo.
				<-conn.sessionDone //nolint:errcheck // Apenas aguarda o fechamento depois do resultado.
			}
		default:
		}
	}
	if conn.cancelSession != nil {
		conn.cancelSession()
	}
	if conn.session == nil {
		return nil
	}
	closeErr := conn.session.Close()
	if !waitCompleted {
		waitErr, waitCompleted = waitConnectionSession(conn)
	}
	combinedErr := errors.Join(closeErr, waitErr)
	if combinedErr == nil {
		return nil
	}
	var unexpectedErrs []error
	for _, err := range []error{closeErr, waitErr} {
		if err != nil && (!expected || !isExpectedSessionCloseError(err, waitCompleted)) {
			unexpectedErrs = append(unexpectedErrs, err)
		}
	}
	if len(unexpectedErrs) == 0 {
		logging.Infof(context.Background(), "mcp.manager", "[MCP] Sessão '%s' já estava encerrada durante cleanup: %v", slug, combinedErr)
		return nil
	}
	unexpectedErr := errors.Join(unexpectedErrs...)
	logging.Errorf(context.Background(), "mcp.manager", "[MCP] Erro inesperado ao fechar sessão '%s': %v", slug, unexpectedErr)
	return unexpectedErr
}

func waitConnectionSession(conn *serverConnection) (error, bool) {
	if conn != nil && conn.sessionDone != nil {
		result, ok := <-conn.sessionDone
		if ok {
			// Há exatamente um resultado por watcher; o segundo receive
			// aguarda o close que conclui sua execução.
			<-conn.sessionDone //nolint:errcheck // Apenas aguarda o fechamento depois do resultado.
		}
		return result, ok
	}
	return nil, false
}

func isExpectedSessionCloseError(err error, alreadyEnded bool) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, mcpsdk.ErrConnectionClosed) ||
		errors.Is(err, context.Canceled) ||
		errors.Is(err, io.EOF) {
		return true
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "client is closing") ||
		strings.Contains(msg, "connection closed") ||
		strings.Contains(msg, "closed pipe") ||
		(alreadyEnded && strings.Contains(msg, "exit status"))
}

// Reconnect desconecta e reconecta a um servidor.
func (m *Manager) Reconnect(slug string) error {
	return m.reconnectWithContext(m.ctx, slug)
}

func (m *Manager) reconnectWithContext(ctx context.Context, slug string) error {
	_ = m.Disconnect(slug)
	return m.connectWithContext(ctx, slug)
}

// ReauthorizeServer força o fluxo OAuth interativo (abre o browser) de um
// servidor MCP, independentemente de ele estar em modo nativo ou bridge e sem
// depender de um 401 incidental (AEP-0105). O lifecycle compartilhado persiste
// a autorização composta e o protocolo respeita o oauthFlowArbiter global.
// Cadastros PKCE antigos precisam de migração explícita antes desta operação.
// Ao concluir, reconecta servidores habilitados para atualizar as offerings.
func (m *Manager) ReauthorizeServer(ctx context.Context, slug string) error {
	if m.credMgr == nil {
		return fmt.Errorf("gerenciador de credenciais indisponível")
	}
	if ctx == nil {
		ctx = m.ctx
	}

	m.mu.RLock()
	status, ok := m.servers[slug]
	if !ok {
		m.mu.RUnlock()
		return fmt.Errorf("servidor MCP '%s' não encontrado", slug)
	}
	cfg := status.Config
	m.mu.RUnlock()

	if cfg.AuthType != AuthOAuth2PKCE {
		return fmt.Errorf("reautorização interativa só é suportada em servidores OAuth2 PKCE (servidor '%s' usa auth '%s')", slug, cfg.AuthType)
	}
	if err := oauthRuntimeError(cfg); err != nil {
		return err
	}

	if cfg.OAuthAuthorizationID != "" {
		user, err := database.RequireUserID(m.credentialContext())
		if err != nil {
			return err
		}
		ctx = database.WithUserID(ctx, user)
		if err = m.authorizeManagedOAuth(ctx, slug, cfg); err != nil {
			return err
		}
		m.clearNeedsReauth(cfg)
		current, err := m.GetConfig(slug)
		if err != nil {
			return err
		}
		if !current.Enabled {
			return nil
		}
		return m.reconnectWithContext(ctx, slug)
	}
	return oauthflow.ErrResource
}

// signalNeedsReauth marca um servidor como precisando de reautorização OAuth
// interativa e emite o evento tipado mcp:server_needs_reauth para a UI. Emite
// apenas na transição (false→true) para não repetir o alerta a cada turno de
// chat (GetEligibleNativeMCPServers roda por turno). AEP-0105.
func (m *Manager) signalNeedsReauth(cfg ServerConfig, reason string) {
	slug, name := cfg.Slug, cfg.Name
	m.mu.Lock()
	changed := false
	if s, ok := m.servers[slug]; ok && !s.NeedsReauth &&
		sameOAuthConsumer(s.Config, cfg) {
		s.NeedsReauth = true
		changed = true
	}
	m.mu.Unlock()
	if !changed {
		return
	}
	logging.Warnf(context.Background(), "mcp.manager", "[MCP:%s] Reautorização OAuth necessária: %s", slug, reason)
	m.logEvent(slug, "needs_reauth", reason, nil)
	m.emit("mcp:server_needs_reauth", MCPServerReauthEvent{
		Slug:   slug,
		Name:   name,
		Reason: reason,
	})
}

// clearNeedsReauth limpa o sinal de reauth de um servidor (após renovação bem
// sucedida ou reautorização) e emite mcp:server_reauthorized apenas na transição.
func (m *Manager) clearNeedsReauth(cfg ServerConfig) {
	slug := cfg.Slug
	m.mu.Lock()
	changed := false
	if s, ok := m.servers[slug]; ok && s.NeedsReauth && sameOAuthConsumer(s.Config, cfg) {
		s.NeedsReauth = false
		changed = true
	}
	m.mu.Unlock()
	if changed {
		m.emit("mcp:server_reauthorized", map[string]string{"slug": slug})
	}
}

func sameOAuthConsumer(current, expected ServerConfig) bool {
	return current.ID == expected.ID && current.UserID == expected.UserID &&
		current.OAuthAuthorizationID == expected.OAuthAuthorizationID &&
		current.URL == expected.URL && current.AuthType == expected.AuthType
}

// List retorna informações de todos os servidores (formato frontend-safe).
func (m *Manager) List() []ServerInfo {
	m.mu.RLock()
	defer m.mu.RUnlock()

	result := make([]ServerInfo, 0, len(m.servers))
	for _, status := range m.servers {
		result = append(result, status.toServerInfo())
	}
	return result
}

// GetTools retorna as tools de um servidor específico.
func (m *Manager) GetTools(slug string) []MCPToolInfo {
	m.mu.RLock()
	defer m.mu.RUnlock()

	if s, ok := m.servers[slug]; ok {
		return s.Tools
	}
	return []MCPToolInfo{}
}

// GetConfig retorna a configuração de um servidor.
func (m *Manager) GetConfig(slug string) (*ServerConfig, error) {
	m.mu.RLock()
	if s, ok := m.servers[slug]; ok {
		cfg := s.Config // cópia
		m.mu.RUnlock()
		return m.projectManagedOAuth(&cfg)
	}
	m.mu.RUnlock()

	if repo := m.repository(); repo != nil {
		cfg, err := repo.GetServer(m.credentialContext(), slug)
		if err == nil {
			return m.projectManagedOAuth(cfg)
		}
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, fmt.Errorf("servidor MCP '%s' não encontrado: %w", slug, err)
		}
		return nil, err
	}
	return nil, fmt.Errorf("servidor MCP '%s' não encontrado", slug)
}

// SaveConfig salva (cria ou atualiza) a configuração de um servidor MCP.
func (m *Manager) SaveConfig(slug string, cfg ServerConfig) error {
	slug = strings.TrimSpace(slug)
	if slug == "" {
		return fmt.Errorf("slug do servidor MCP é obrigatório")
	}
	repo := m.repository()
	if repo == nil {
		return fmt.Errorf("repository MCP não configurado")
	}
	ctx := m.credentialContext()
	if _, err := database.RequireUserID(ctx); err != nil {
		return err
	}
	cfg.Slug = slug
	cfg.applyDefaults(slug)
	existing, loadErr := repo.GetServer(ctx, slug)
	if loadErr != nil && !errors.Is(loadErr, gorm.ErrRecordNotFound) {
		return loadErr
	}
	if existing != nil && existing.OAuthAuthorizationID != "" {
		if cfg.AuthType != AuthOAuth2PKCE && cfg.AuthType != AuthOAuth2ClientCredentials {
			return m.detachManagedOAuth(ctx, slug, cfg, false)
		}
		cfg.OAuthManaged = true
	}
	if cfg.OAuthManaged || cfg.OAuthAuthorizationID != "" {
		return m.saveManagedOAuth(slug, cfg, nil)
	}
	if existing != nil && cfg.AuthType == AuthNone && (existing.AuthType != AuthNone || hostnameFromURL(existing.URL) != "") {
		return m.detachLegacyOAuth(ctx, *existing, cfg, false)
	}
	if err := repo.SaveServer(ctx, &cfg); err != nil {
		return fmt.Errorf("erro ao salvar config: %w", err)
	}
	m.publishSavedConfig(cfg)
	logging.Infof(context.Background(), "mcp.manager", "[MCP] Configuração salva no DB: %s", slug)
	m.emit("mcp:config_changed", map[string]string{"slug": slug})
	return nil
}

func (m *Manager) publishSavedConfig(cfg ServerConfig) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.publishSavedConfigLocked(cfg)
}

func (m *Manager) publishSavedConfigLocked(cfg ServerConfig) {
	slug := cfg.Slug
	if existing, ok := m.servers[slug]; ok {
		existing.ID = cfg.ID
		existing.Config = cfg
		existing.Roots = m.roots
	} else {
		m.servers[slug] = &ServerStatus{
			ID:     cfg.ID,
			Slug:   slug,
			Config: cfg,
			Status: StatusDisconnected,
			Tools:  []MCPToolInfo{},
			Roots:  m.roots,
		}
	}
}

// DuplicateConfig cria uma copia da configuracao de um servidor MCP.
func (m *Manager) DuplicateConfig(slug string) (string, error) {
	cfg, err := m.GetConfig(slug)
	if err != nil {
		return "", err
	}

	newSlug := m.nextCopySlug(slug)
	newCfg := *cfg
	newCfg.ID = ""
	newCfg.OAuthAuthorizationID = ""
	newCfg.Slug = newSlug
	if newCfg.Name == "" {
		newCfg.Name = slug
	}
	newCfg.Name = fmt.Sprintf("%s (Cópia)", newCfg.Name)

	if err := m.SaveConfig(newSlug, newCfg); err != nil {
		return "", err
	}

	return newSlug, nil
}

func (m *Manager) nextCopySlug(baseSlug string) string {
	if baseSlug == "" {
		baseSlug = "mcp"
	}

	if !m.slugExists(baseSlug + "-copia") {
		return baseSlug + "-copia"
	}

	for i := 2; ; i++ {
		candidate := fmt.Sprintf("%s-copia-%d", baseSlug, i)
		if !m.slugExists(candidate) {
			return candidate
		}
	}
}

func (m *Manager) slugExists(slug string) bool {
	repo := m.repository()
	if repo == nil {
		return false
	}
	_, err := repo.GetServer(m.credentialContext(), slug)
	return err == nil
}

// DeleteConfig remove a configuração de um servidor MCP.
// Desconecta automaticamente se estiver conectado.
func (m *Manager) DeleteConfig(slug string) error {
	slug = strings.TrimSpace(slug)
	if slug == "" {
		return fmt.Errorf("slug do servidor MCP é obrigatório")
	}
	repo := m.repository()
	if repo == nil {
		return fmt.Errorf("repository MCP não configurado")
	}
	ctx := m.credentialContext()
	if _, err := database.RequireUserID(ctx); err != nil {
		return err
	}
	existing, loadErr := repo.GetServer(ctx, slug)
	if loadErr != nil {
		return loadErr
	}
	if existing.OAuthAuthorizationID != "" {
		return m.detachManagedOAuth(ctx, slug, *existing, true)
	}
	if existing.AuthType == AuthOAuth2PKCE {
		return m.detachLegacyOAuth(ctx, *existing, *existing, true)
	}
	ctx = withMCPConsumerSnapshot(ctx, *existing)
	_ = m.Disconnect(slug)
	if err := repo.DeleteServer(ctx, slug); err != nil {
		return fmt.Errorf("erro ao deletar config: %w", err)
	}
	m.mu.Lock()
	delete(m.servers, slug)
	m.mu.Unlock()
	logging.Infof(context.Background(), "mcp.manager", "[MCP] Configuração removida do DB: %s", slug)
	m.emit("mcp:config_changed", map[string]string{"slug": slug})
	return nil
}

// CloseAll desconecta todos os servidores e cancela operações
// pendentes. É shutdown DEFINITIVO do Manager — depois desta chamada
// o Manager não conecta mais (`m.cancel()` invalida o ctx base).
// Use no Stop do app. Para logout/troca de user use DisconnectAll.
func (m *Manager) CloseAll() {
	m.cancel()
	// Bloqueia novas goroutines rastreadas ANTES do Wait: a partir daqui
	// goTracked vira no-op, então nenhum Add corre concorrente ao Wait.
	m.bgMu.Lock()
	m.bgClosed = true
	m.bgMu.Unlock()
	m.disconnectAllConnections("shutdown")
	// Aguarda refreshes OAuth e reconexões em andamento encerrarem
	// após o cancelamento do ctx, evitando goroutines órfãs no shutdown.
	m.waitBackground(closeAllWaitTimeout)
	logging.Infof(context.Background(), "mcp.manager", "[MCP] Todos os servidores MCP desconectados")
}

// DisconnectAll fecha todas as conexões abertas SEM derrubar o
// Manager. É o caminho do logout/troca de user: as conexões do user
// anterior precisam soltar (porque os tokens user-scoped vão sair de
// memória), mas o Manager continua vivo para conectar de novo
// quando o próximo user fizer login.
func (m *Manager) DisconnectAll() {
	m.disconnectAllConnections("logout")
}

func (m *Manager) disconnectAllConnections(reason string) {
	m.mu.RLock()
	slugSet := make(map[string]struct{}, len(m.connections)+len(m.connectCancels))
	for slug := range m.connections {
		slugSet[slug] = struct{}{}
	}
	for slug := range m.connectCancels {
		slugSet[slug] = struct{}{}
	}
	for slug := range m.managedAttempts {
		slugSet[slug] = struct{}{}
	}
	for slug := range m.reconnectCancels {
		slugSet[slug] = struct{}{}
	}
	m.mu.RUnlock()

	slugs := make([]string, 0, len(slugSet))
	for slug := range slugSet {
		slugs = append(slugs, slug)
	}
	sort.Strings(slugs)
	for _, slug := range slugs {
		if err := m.Disconnect(slug); err != nil {
			logging.Errorf(context.Background(), "mcp.manager", "[MCP] Erro ao desconectar '%s' (%s): %v", slug, reason, err)
		}
	}
}

// createTransport cria o transport apropriado para o tipo de servidor,
// incluindo autenticação integrada com o gerenciador de credenciais.
func (m *Manager) createTransport(ctx context.Context, slug string, cfg ServerConfig) (mcpsdk.Transport, error) {
	if m.transportFactory != nil {
		return m.transportFactory(ctx, slug, cfg)
	}
	switch cfg.Transport {
	case TransportStdio:
		if cfg.Command == "" {
			return nil, fmt.Errorf("campo 'command' é obrigatório para transport stdio")
		}
		if m.stdioCommandPolicy != nil {
			if err := m.stdioCommandPolicy(ctx, cfg); err != nil {
				return nil, err
			}
		}

		cmd := exec.CommandContext(ctx, cfg.Command, cfg.Args...)
		// Sem isso, no Windows cada servidor MCP stdio (incluindo reconexões)
		// abre uma janela de console que rouba o foco do app.
		osutil.HideConsoleWindow(cmd)

		if len(cfg.Env) > 0 {
			cmd.Env = buildEnv(cfg.Env)
		}

		return &mcpsdk.CommandTransport{Command: cmd}, nil

	case TransportSSE:
		if cfg.URL == "" {
			return nil, fmt.Errorf("campo 'url' é obrigatório para transport sse")
		}

		httpClient := m.buildAuthHTTPClient(ctx, slug, cfg)

		return &mcpsdk.SSEClientTransport{
			Endpoint:   cfg.URL,
			HTTPClient: httpClient,
		}, nil

	case TransportStreamable:
		if cfg.URL == "" {
			return nil, fmt.Errorf("campo 'url' é obrigatório para transport streamable")
		}

		httpClient := m.buildAuthHTTPClient(ctx, slug, cfg)

		transport := &mcpsdk.StreamableClientTransport{
			Endpoint:             cfg.URL,
			HTTPClient:           httpClient,
			DisableStandaloneSSE: cfg.DisableSSE,
		}

		if cfg.DisableSSE {
			logStandaloneSSEDisabled(slug)
		}

		return transport, nil

	default:
		return nil, fmt.Errorf("transport desconhecido: '%s' (use 'stdio', 'sse' ou 'streamable')", cfg.Transport)
	}
}

// buildAuthHTTPClient cria um *http.Client com autenticação configurada
// com base no authType do servidor e credenciais do gerenciador.
// Retorna nil se nenhuma autenticação estiver configurada (o SDK usará http.DefaultClient).
func (m *Manager) buildAuthHTTPClient(ctx context.Context, slug string, cfg ServerConfig) *http.Client {
	if cfg.OAuthAuthorizationID != "" {
		return m.managedHTTPClient(ctx, cfg)
	}
	switch cfg.AuthType {
	case AuthOAuth2PKCE, AuthOAuth2ClientCredentials:
		return oauthflow.NewResourceHTTPClient(cfg.URL, oauthErrorTransport{errOAuthMigrationRequired})

	case AuthBearer, AuthBasic:
		return m.credentialHTTPClient(cfg)

	default:
		return nil
	}
}

// sseAwareTransport routes SSE requests (long-lived GET with text/event-stream)
// through a transport with relaxed timeouts, while regular requests use strict
// timeouts. This avoids ResponseHeaderTimeout killing SSE connections behind
// corporate proxies that buffer responses.
type sseAwareTransport struct {
	regular *http.Transport
	sse     *http.Transport
}

func (t *sseAwareTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	if req.Method == http.MethodGet &&
		strings.Contains(req.Header.Get("Accept"), "text/event-stream") {
		cloned := req.Clone(req.Context())
		cloned.Header.Set("X-Accel-Buffering", "no")
		cloned.Header.Set("Cache-Control", "no-cache")
		return t.sse.RoundTrip(cloned)
	}
	return t.regular.RoundTrip(req)
}

func newMCPTransport() http.RoundTripper {
	regular := &http.Transport{
		MaxIdleConns:          10,
		MaxIdleConnsPerHost:   2,
		IdleConnTimeout:       60 * time.Second,
		TLSHandshakeTimeout:   10 * time.Second,
		ResponseHeaderTimeout: 30 * time.Second,
		ForceAttemptHTTP2:     true,
	}

	sse := &http.Transport{
		MaxIdleConns:          10,
		MaxIdleConnsPerHost:   2,
		IdleConnTimeout:       0,
		TLSHandshakeTimeout:   10 * time.Second,
		ResponseHeaderTimeout: 60 * time.Second,
		ForceAttemptHTTP2:     false,
		TLSNextProto:          make(map[string]func(authority string, c *tls.Conn) http.RoundTripper),
	}

	return &sseAwareTransport{regular: regular, sse: sse}
}

// probeSSESupport sends a quick GET with Accept: text/event-stream to the MCP
// endpoint to check if the server supports SSE. Returns (true, "") if supported,
// or (false, reason) if not. Uses a short timeout so this doesn't slow down connect.
func probeSSESupport(parentCtx context.Context, mcpURL string, authClient *http.Client) (bool, string, error) {
	ctx, cancel := oauthHandshakeContext(parentCtx, parentCtx, 10*time.Second)
	defer cancel()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, mcpURL, nil)
	if err != nil {
		return true, "", nil // can't probe, assume SSE is supported
	}
	req.Header.Set("Accept", "text/event-stream")
	req.Header.Set("Cache-Control", "no-cache")

	client := authClient
	if client == nil {
		client = &http.Client{Timeout: 10 * time.Second}
	}

	resp, err := client.Do(req)
	if err != nil {
		if errors.Is(err, errOAuthPersistence) {
			return false, "", err
		}
		if ctx.Err() != nil {
			return false, "timeout — servidor não respondeu ao GET SSE", nil
		}
		return false, fmt.Sprintf("erro: %v", err), nil
	}
	defer func() { _ = resp.Body.Close() }()

	ct := resp.Header.Get("Content-Type")
	switch {
	case resp.StatusCode == http.StatusMethodNotAllowed:
		return false, "405 Method Not Allowed", nil
	case resp.StatusCode == http.StatusNotFound:
		return false, "404 Not Found", nil
	case resp.StatusCode >= 400:
		return false, fmt.Sprintf("HTTP %d", resp.StatusCode), nil
	case strings.Contains(ct, "text/event-stream"):
		return true, "", nil
	default:
		logging.Debugf(context.Background(), "mcp.manager", "[MCP:probe] SSE probe: HTTP %d, Content-Type: %s", resp.StatusCode, ct)
		return true, "", nil // ambiguous — assume supported, let SDK handle it
	}
}

// setError atualiza o status de um servidor para erro.
func (m *Manager) setError(slug, errMsg string) {
	m.mu.Lock()
	if s, ok := m.servers[slug]; ok {
		s.Status = StatusError
		s.Error = errMsg
	}
	m.mu.Unlock()

	logging.Errorf(context.Background(), "mcp.manager", "[MCP] Erro no servidor '%s': %s", slug, errMsg)
	m.logEvent(slug, "error", errMsg, nil)
	m.emit("mcp:server_error", map[string]string{
		"slug":  slug,
		"error": errMsg,
	})
}

// emit emite um evento Wails.
func (m *Manager) emit(event string, data any) {
	if m.emitEvent != nil {
		m.emitEvent(event, data)
	}
}

func (m *Manager) logEvent(slug, eventType, message string, data map[string]any) {
	repo := m.repository()
	if repo == nil {
		return
	}
	var payload json.RawMessage
	if len(data) > 0 {
		b, err := json.Marshal(data)
		if err != nil {
			logging.Errorf(context.Background(), "mcp.manager", "[MCP:%s] erro ao serializar log %s: %v", slug, eventType, err)
			return
		}
		payload = b
	}
	if err := repo.LogEvent(m.credentialContext(), &MCPServerLog{
		Slug:      slug,
		Type:      eventType,
		Message:   message,
		Data:      payload,
		Timestamp: time.Now(),
	}); err != nil {
		if benignCtxCancel(context.Background(), err) {
			logging.Debugf(context.Background(), "mcp.manager", "[MCP:%s] persistência de log %s cancelada (shutdown): %v", slug, eventType, err)
		} else {
			logging.Errorf(context.Background(), "mcp.manager", "[MCP:%s] erro ao persistir log %s: %v", slug, eventType, err)
		}
	}
}

// checkAndRefreshToken verifica se o token OAuth2 está próximo de expirar
// e força um refresh proativo usando o refresh_token.
func (m *Manager) checkAndRefreshToken(slug string) {
	m.checkAndRefreshTokenWithContext(m.ctx, slug)
}

func (m *Manager) checkAndRefreshTokenWithContext(ctx context.Context, slug string) {
	refreshed, err := m.refreshOAuthTokenBestEffort(ctx, slug, false)
	if err != nil {
		logging.Errorf(context.Background(), "mcp.manager", "[MCP:%s] Refresh proativo falhou: %v", slug, err)
		return
	}
	if refreshed {
		logging.Infof(context.Background(), "mcp.manager", "[MCP:%s] Token renovado proativamente", slug)
	}
}

func (m *Manager) refreshOAuthTokenBestEffort(ctx context.Context, slug string, force bool) (bool, error) {
	if m.credMgr == nil {
		return false, nil
	}

	m.mu.RLock()
	status, ok := m.servers[slug]
	if !ok || status.Reconnecting {
		m.mu.RUnlock()
		return false, nil
	}
	cfg := status.Config
	m.mu.RUnlock()
	if cfg.Transport != TransportSSE && cfg.Transport != TransportStreamable {
		return false, nil
	}
	if err := oauthRuntimeError(cfg); err != nil {
		return false, err
	}

	if cfg.OAuthAuthorizationID != "" {
		user, err := database.RequireUserID(m.credentialContext())
		if err != nil {
			return false, err
		}
		ctx = database.WithUserID(ctx, user)
		_, before, _, err := m.managedOAuth(ctx, cfg)
		if err != nil {
			return false, err
		}
		rejected := ""
		if force {
			rejected = before.Tokens.Access
		}
		after, err := m.resolveManagedOAuth(ctx, cfg, rejected)
		return err == nil && after.Revision != before.Revision, err
	}
	return false, nil
}

// handleToolCallError é chamado pelo MCPToolBridge quando um tool call falha
// com erro de transporte/sessão. Dispara reconexão imediata.
func (m *Manager) handleToolCallError(slug string, err error) {
	m.handleToolCallErrorForConnection(slug, nil, err)
}

func (m *Manager) handleToolCallErrorForConnection(slug string, conn *serverConnection, err error) {
	m.mu.Lock()
	status, ok := m.servers[slug]
	if !ok || !status.Config.Enabled || (conn != nil && m.connections[slug] != conn) {
		m.mu.Unlock()
		return
	}

	logging.Errorf(context.Background(), "mcp.manager", "[MCP] Erro de sessão/transporte em tool call para '%s': %v", slug, err)

	status.Status = StatusError
	status.Error = fmt.Sprintf("sessão perdida: %v", err)
	scheduleReconnect := !status.Reconnecting
	var retryCtx context.Context
	var retryAttemptID uint64
	if scheduleReconnect && m.ctx.Err() == nil {
		retryCtx, retryAttemptID = m.reserveReconnectAttemptLocked(slug, status)
	}
	m.mu.Unlock()

	m.emit("mcp:server_unhealthy", map[string]string{
		"slug":  slug,
		"error": err.Error(),
	})
	m.logEvent(slug, "error", "Erro de sessão/transporte durante tool call", map[string]any{"error": err.Error()})

	if retryCtx != nil {
		m.launchReconnectAttempt(slug, retryCtx, retryAttemptID)
	}
}

// handleSessionEnded trata o encerramento espontâneo reportado pelo transporte.
// O protocolo não exige keepalive; session.Wait é a notificação passiva de que
// a conexão realmente terminou. Encerramentos iniciados pelo Manager já removem
// ou desmarcam a conexão antes de cancelar a sessão e são ignorados aqui.
func (m *Manager) handleSessionEnded(slug string, conn *serverConnection, err error) {
	if m.ctx.Err() != nil || (conn != nil && conn.sessionCtx != nil && conn.sessionCtx.Err() != nil) {
		return
	}
	if err == nil {
		err = errors.New("transporte encerrou a sessão MCP")
	}

	m.mu.Lock()
	status, ok := m.servers[slug]
	if !ok || !status.Config.Enabled ||
		(status.Status != StatusConnected && status.Status != StatusConnecting) ||
		m.connections[slug] != conn ||
		(conn.sessionCtx != nil && conn.sessionCtx.Err() != nil) {
		m.mu.Unlock()
		return
	}
	status.Status = StatusError
	status.Error = fmt.Sprintf("sessão perdida: %v", err)
	scheduleReconnect := !status.Reconnecting
	var retryCtx context.Context
	var retryAttemptID uint64
	if scheduleReconnect {
		retryCtx, retryAttemptID = m.reserveReconnectAttemptLocked(slug, status)
	}
	m.mu.Unlock()

	logging.Errorf(context.Background(), "mcp.manager", "[MCP] Sessão/transporte encerrado inesperadamente para '%s': %v", slug, err)
	m.emit("mcp:server_unhealthy", map[string]string{"slug": slug, "error": err.Error()})
	m.logEvent(slug, "error", "Sessão/transporte encerrado inesperadamente", map[string]any{"error": err.Error()})
	if retryCtx != nil {
		m.launchReconnectAttempt(slug, retryCtx, retryAttemptID)
	}
}

// reconnectWithRetry tenta reconectar ao servidor com exponential backoff.
// Após esgotar as tentativas rápidas, entra em modo lento (a cada maxRetryDelay)
// até conseguir reconectar ou o servidor ser desabilitado/removido.
func (m *Manager) reconnectWithRetry(slug string) {
	// Se o Manager já foi encerrado (CloseAll cancelou o ctx base), não inicia
	// reconexão — sai cedo para não segurar o join do shutdown.
	if m.ctx.Err() != nil {
		return
	}

	m.mu.Lock()
	status, ok := m.servers[slug]
	if !ok || !status.Config.Enabled {
		m.mu.Unlock()
		return
	}
	if err := oauthRuntimeError(status.Config); err != nil {
		m.mu.Unlock()
		m.setError(slug, err.Error())
		return
	}

	if status.Reconnecting || status.Status == StatusConnecting || status.Status == StatusConnected {
		m.mu.Unlock()
		return
	}

	reconnectCtx, attemptID := m.reserveReconnectAttemptLocked(slug, status)
	m.mu.Unlock()
	m.runReconnectWithRetry(slug, reconnectCtx, attemptID)
}

func (m *Manager) reserveReconnectAttemptLocked(slug string, status *ServerStatus) (context.Context, uint64) {
	reconnectCtx, reconnectCancel := context.WithCancel(m.ctx)
	if m.reconnectCancels == nil {
		m.reconnectCancels = make(map[string]*reconnectAttempt)
	}
	attemptID := m.beginReconnectAttemptLocked(status)
	m.reconnectCancels[slug] = &reconnectAttempt{
		id:                   attemptID,
		oauthAuthorizationID: status.Config.OAuthAuthorizationID,
		cancel:               reconnectCancel,
	}
	return reconnectCtx, attemptID
}

func (m *Manager) launchReconnectAttempt(slug string, ctx context.Context, attemptID uint64) {
	if !m.tryGoTracked(func() { m.runReconnectWithRetry(slug, ctx, attemptID) }) {
		m.releaseReconnectAttempt(slug, attemptID)
	}
}

func (m *Manager) runReconnectWithRetry(slug string, reconnectCtx context.Context, attemptID uint64) {
	defer m.releaseReconnectAttempt(slug, attemptID)
	if reconnectCtx.Err() != nil {
		return
	}

	m.mu.RLock()
	status, ok := m.servers[slug]
	attempt := m.reconnectCancels[slug]
	ownsAttempt := ok && attempt != nil && attempt.id == attemptID && status.Reconnecting && status.reconnectAttemptID == attemptID
	m.mu.RUnlock()
	if !ownsAttempt {
		return
	}

	for {
		m.mu.RLock()
		status, ok := m.servers[slug]
		if !ok || !status.Config.Enabled {
			m.mu.RUnlock()
			return
		}
		retryCount := status.RetryCount
		runtimeErr := oauthRuntimeError(status.Config)
		m.mu.RUnlock()
		if runtimeErr != nil {
			m.setError(slug, runtimeErr.Error())
			return
		}

		var delay time.Duration
		if retryCount >= maxRetries {
			delay = maxRetryDelay
			logging.Infof(context.Background(), "mcp.manager", "[MCP] Retries rápidos esgotados para '%s', nova tentativa em %v", slug, delay)
		} else {
			delay = baseRetryDelay * time.Duration(1<<uint(retryCount))
			if delay > maxRetryDelay {
				delay = maxRetryDelay
			}
			logging.Infof(context.Background(), "mcp.manager", "[MCP] Tentando reconectar '%s' em %v (tentativa %d/%d)",
				slug, delay, retryCount+1, maxRetries)
		}

		m.mu.Lock()
		if s, ok := m.servers[slug]; ok && retryCount < maxRetries {
			s.RetryCount++
		}
		m.mu.Unlock()

		select {
		case <-time.After(delay):
		case <-reconnectCtx.Done():
			return
		}
		if reconnectCtx.Err() != nil {
			return
		}

		m.mu.RLock()
		status, ok = m.servers[slug]
		if !ok || !status.Config.Enabled || status.Status == StatusConnected {
			m.mu.RUnlock()
			return
		}
		m.mu.RUnlock()

		disconnected, err := m.disconnectForRetry(slug, attemptID)
		if err != nil {
			logging.Errorf(context.Background(), "mcp.manager", "[MCP] Falha ao preparar reconexão de '%s': %v", slug, err)
			continue
		}
		if !disconnected {
			return
		}
		// Resolve before the SDK wraps errors, preserving the typed OAuth reason.
		// Background recovery never receives permission to open consent.
		if err := m.connectWithParentContext(reconnectCtx, slug, false, attemptID, false); err != nil {
			logging.Errorf(context.Background(), "mcp.manager", "[MCP] Falha ao reconectar '%s': %v", slug, err)
			if errors.Is(err, oauthflow.ErrReauthorize) || errors.Is(err, oauthflow.ErrPermission) || errors.Is(err, oauthflow.ErrClientConfiguration) {
				m.mu.RLock()
				clientCredentials := false
				var currentConfig ServerConfig
				if current, exists := m.servers[slug]; exists {
					clientCredentials = current.Config.AuthType == AuthOAuth2ClientCredentials
					currentConfig = current.Config
				}
				m.mu.RUnlock()
				if clientCredentials {
					// This grant needs configuration, not browser consent.
					m.clearNeedsReauth(currentConfig)
				}
				return
			}
			continue
		}

		logReconnectSuccess(slug)
		if m.finishReconnectAttempt(slug, attemptID) {
			return
		}
	}
}

func (m *Manager) beginReconnectAttemptLocked(status *ServerStatus) uint64 {
	m.nextReconnectAttemptID++
	status.Reconnecting = true
	status.reconnectAttemptID = m.nextReconnectAttemptID
	return status.reconnectAttemptID
}

func (m *Manager) releaseReconnectAttempt(slug string, attemptID uint64) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if attempt := m.reconnectCancels[slug]; attempt != nil && attempt.id == attemptID {
		attempt.cancel()
		delete(m.reconnectCancels, slug)
	}
	if status, ok := m.servers[slug]; ok && status.reconnectAttemptID == attemptID {
		status.Reconnecting = false
		status.reconnectAttemptID = 0
	}
}

// finishReconnectAttempt libera o ownership da reconexão sob o mesmo lock em
// que o watcher registra session.Wait. Se a sessão caiu durante a reconexão,
// a tentativa atual continua o backoff; se cair depois, o watcher encontra o
// ownership liberado e agenda uma nova tentativa.
func (m *Manager) finishReconnectAttempt(slug string, attemptID uint64) bool {
	m.mu.Lock()
	status, ok := m.servers[slug]
	if !ok || !status.Config.Enabled {
		m.mu.Unlock()
		return true
	}
	if !status.Reconnecting || status.reconnectAttemptID != attemptID {
		m.mu.Unlock()
		return true
	}
	conn := m.connections[slug]
	if (conn != nil && conn.sessionEnded) || status.Status == StatusError {
		var endErr error
		if conn != nil {
			endErr = conn.sessionEndErr
		}
		m.mu.Unlock()
		if conn != nil {
			m.handleSessionEnded(slug, conn, endErr)
		}
		return false
	}
	if status.Status != StatusConnected || conn == nil {
		m.mu.Unlock()
		return true
	}
	status.RetryCount = 0
	status.Reconnecting = false
	status.reconnectAttemptID = 0
	m.mu.Unlock()
	return true
}

func logReconnectSuccess(slug string) {
	logging.Infof(context.Background(), "mcp.manager", "[MCP] Reconexão bem-sucedida para '%s'", slug)
}

// logStandaloneSSEDisabled registra que o canal SSE standalone foi desabilitado
// por configuração. É um estado benigno: o servidor continua conectando via HTTP
// streamable/polling. DEBUG preserva o diagnóstico sem repetir configuração
// rotineira no log INFO a cada conexão.
func logStandaloneSSEDisabled(slug string) {
	logging.Debugf(context.Background(), "mcp.manager", "[MCP:%s] Standalone SSE desabilitado por configuração", slug)
}

// ReadResource lê o conteúdo de um resource MCP.
func (m *Manager) ReadResource(slug, uri string) (string, error) {
	m.mu.RLock()
	conn, ok := m.connections[slug]
	if !ok {
		m.mu.RUnlock()
		return "", fmt.Errorf("servidor MCP '%s' não está conectado", slug)
	}
	session := conn.session
	m.mu.RUnlock()

	ctx, cancel := context.WithTimeout(m.ctx, listToolsTimeout)
	defer cancel()

	result, err := session.ReadResource(ctx, &mcpsdk.ReadResourceParams{
		URI: uri,
	})
	if err != nil {
		if isSessionTerminationError(err) {
			m.handleSessionEnded(slug, conn, err)
		}
		return "", fmt.Errorf("erro ao ler resource: %w", err)
	}

	if len(result.Contents) == 0 {
		return "", fmt.Errorf("resource vazio")
	}

	// Extrai texto do primeiro conteúdo
	if result.Contents[0].Text != "" {
		return result.Contents[0].Text, nil
	}

	return "", fmt.Errorf("resource não contém texto")
}

// GetPrompt executa um prompt MCP e retorna as mensagens geradas.
func (m *Manager) GetPrompt(slug, name string, arguments map[string]string) ([]string, error) {
	m.mu.RLock()
	conn, ok := m.connections[slug]
	if !ok {
		m.mu.RUnlock()
		return nil, fmt.Errorf("servidor MCP '%s' não está conectado", slug)
	}
	session := conn.session
	m.mu.RUnlock()

	ctx, cancel := context.WithTimeout(m.ctx, listToolsTimeout)
	defer cancel()

	result, err := session.GetPrompt(ctx, &mcpsdk.GetPromptParams{
		Name:      name,
		Arguments: arguments,
	})
	if err != nil {
		if isSessionTerminationError(err) {
			m.handleSessionEnded(slug, conn, err)
		}
		return nil, fmt.Errorf("erro ao obter prompt: %w", err)
	}

	var messages []string
	for _, msg := range result.Messages {
		if tc, ok := msg.Content.(*mcpsdk.TextContent); ok {
			messages = append(messages, tc.Text)
		}
	}

	return messages, nil
}

// createLogHandler cria um handler para logs do servidor MCP.
func (m *Manager) createLogHandler(slug string) func(LogEntry) {
	return func(entry LogEntry) {
		entry.ServerSlug = slug
		entry.Timestamp = time.Now()

		// Log local
		logging.Infof(context.Background(), "mcp.manager", "[MCP:%s] [%s] %v", slug, entry.Level, entry.Data)

		// Emite para frontend
		m.emit("mcp:log", entry)
	}
}

// createProgressHandler cria um handler para notificações de progresso.
func (m *Manager) createProgressHandler(slug string) func(ProgressNotification) {
	return func(progress ProgressNotification) {
		logging.Infof(context.Background(), "mcp.manager", "[MCP:%s] Progress: %.1f%%", slug, progress.Progress)

		// Emite para frontend
		m.emit("mcp:progress", map[string]any{
			"slug":     slug,
			"token":    progress.ProgressToken.Value,
			"progress": progress.Progress,
			"total":    progress.Total,
		})
	}
}

// createResourceUpdateHandler cria um handler para notificações de resource updates.
func (m *Manager) createResourceUpdateHandler(slug string) func(ResourceUpdated) {
	return func(update ResourceUpdated) {
		logging.Infof(context.Background(), "mcp.manager", "[MCP:%s] Resource updated: %s", slug, update.URI)

		// Emite para frontend
		m.emit("mcp:resource_updated", map[string]any{
			"slug": slug,
			"uri":  update.URI,
		})

		// Re-lista resources para atualizar cache
		go func() {
			m.mu.RLock()
			conn, ok := m.connections[slug]
			m.mu.RUnlock()

			if !ok {
				return
			}

			ctx, cancel := context.WithTimeout(m.ctx, listToolsTimeout)
			defer cancel()

			resourcesResult, err := conn.session.ListResources(ctx, nil)
			if err != nil {
				logging.Errorf(context.Background(), "mcp.manager", "[MCP:%s] Erro ao re-listar resources: %v", slug, err)
				return
			}

			var resourceInfos []MCPResourceInfo
			for _, res := range resourcesResult.Resources {
				resourceInfos = append(resourceInfos, MCPResourceInfo{
					URI:         res.URI,
					Name:        res.Name,
					Description: res.Description,
					MIMEType:    res.MIMEType,
					ServerSlug:  slug,
				})
			}

			m.mu.Lock()
			if s, ok := m.servers[slug]; ok {
				s.Resources = resourceInfos
			}
			m.mu.Unlock()

			logging.Infof(context.Background(), "mcp.manager", "[MCP:%s] Resources atualizados: %d total", slug, len(resourceInfos))
		}()
	}
}

// SubscribeToResource inscreve para receber notificações de um resource.
// TODO: Implementar quando SDK suportar session.SubscribeResource
func (m *Manager) SubscribeToResource(slug, uri string) error {
	m.mu.RLock()
	_, ok := m.connections[slug]
	if !ok {
		m.mu.RUnlock()
		return fmt.Errorf("servidor MCP '%s' não está conectado", slug)
	}

	status, ok := m.servers[slug]
	if !ok || status.Capabilities.Resources == nil || !status.Capabilities.Resources.Subscribe {
		m.mu.RUnlock()
		return fmt.Errorf("servidor '%s' não suporta resource subscriptions", slug)
	}
	m.mu.RUnlock()

	// TODO: Implementar quando SDK expor SubscribeResource
	logging.Errorf(context.Background(), "mcp.manager", "[MCP:%s] Subscriptions ainda não suportadas pelo SDK (v1.3.0)", slug)
	return fmt.Errorf("resource subscriptions não disponíveis no SDK atual")
}

// UnsubscribeFromResource cancela inscrição de um resource.
// TODO: Implementar quando SDK suportar session.UnsubscribeResource
func (m *Manager) UnsubscribeFromResource(slug, uri string) error {
	m.mu.RLock()
	_, ok := m.connections[slug]
	if !ok {
		m.mu.RUnlock()
		return fmt.Errorf("servidor MCP '%s' não está conectado", slug)
	}
	m.mu.RUnlock()

	// TODO: Implementar quando SDK expor UnsubscribeResource
	logging.Errorf(context.Background(), "mcp.manager", "[MCP:%s] Unsubscribe ainda não suportado pelo SDK (v1.3.0)", slug)
	return fmt.Errorf("resource subscriptions não disponíveis no SDK atual")
}

// HandleSamplingRequest processa uma requisição de sampling de um servidor MCP.
// Requer que um handler LLM tenha sido configurado via SetSamplingHandler.
func (m *Manager) HandleSamplingRequest(ctx context.Context, slug string, request SamplingRequest) (string, error) {
	m.mu.RLock()
	handler := m.llmHandler
	m.mu.RUnlock()

	if handler == nil {
		return "", fmt.Errorf("nenhum handler LLM configurado para sampling")
	}

	logging.Errorf(ctx, "mcp.manager", "[MCP:%s] Processando sampling request com %d mensagens", slug, len(request.Messages))

	response, err := handler(ctx, request)
	if err != nil {
		return "", fmt.Errorf("erro no handler LLM: %w", err)
	}

	logging.Infof(ctx, "mcp.manager", "[MCP:%s] Sampling completado, resposta: %d chars", slug, len(response))
	return response, nil
}

// ImportFromMCPJSON parses Cursor/Claude MCP config formats and imports them
// through the shared portability pipeline. Returns the number of servers imported.
// Expects {"mcpServers": {...}} (Cursor) or entries keyed directly.
// Skips servers that already exist (won't overwrite).
func (m *Manager) ImportFromMCPJSON(data []byte) (int, error) {
	if m.repository() == nil {
		return 0, fmt.Errorf("repository MCP não configurado")
	}
	ctx := m.credentialContext()
	if _, err := database.RequireUserID(ctx); err != nil {
		return 0, err
	}
	result, err := portability.ImportMCPServersJSONWithContext(ctx, data, m.credMgr)
	if err != nil {
		return result.Imported, err
	}
	if result.Imported > 0 {
		if loadErr := m.LoadConfigs(); loadErr != nil {
			return result.Imported, loadErr
		}
	}
	if result.Failed > 0 {
		return result.Imported, errors.New(strings.Join(result.Errors, "; "))
	}
	return result.Imported, nil
}

// NativeMCPServer descreve um servidor MCP HTTP elegível para passthrough nativo.
// Usado pelo chat loop para montar MCPServerConfig e passar ao ChatProvider.
type NativeMCPTool struct {
	RegisteredName string
	Name           string
}

type NativeMCPServer struct {
	Slug      string
	Name      string
	URL       string
	AuthToken string
	Tools     []NativeMCPTool
}

// MCPServerReauthEvent é o payload tipado do evento mcp:server_needs_reauth,
// emitido quando a autorização OAuth de um servidor exige ação explícita
// silenciosamente (AEP-0105). O frontend tipa o payload à mão (espelho deste
// struct), conforme a regra de eventos do AGENTS.md.
type MCPServerReauthEvent struct {
	Slug   string `json:"slug"`
	Name   string `json:"name"`
	Reason string `json:"reason,omitempty"`
}

// nativeMCPCandidate é o snapshot imutável de um servidor candidato a MCP nativo,
// coletado sob RLock. A resolução de token (que pode disparar refresh e adquirir
// locks) acontece FORA do lock a partir deste snapshot, evitando deadlock/corrida
// no RWMutex do Manager (AEP-0105).
type nativeMCPCandidate struct {
	managedConfig ServerConfig
	slug          string
	name          string
	url           string
	authType      AuthType
	tools         []NativeMCPTool
}

// isNativeMCPEligibleURL verifica se a URL é segura para MCP nativo.
// HTTPS é sempre aceito. HTTP é aceito apenas para localhost/loopback (dev local).
// URLs HTTP com host remoto são rejeitadas: o LLM provider faz a conexão
// server-side, e enviar auth tokens por HTTP sem encriptação é inseguro.
func isNativeMCPEligibleURL(rawURL string) bool {
	if strings.HasPrefix(rawURL, "https://") {
		return true
	}
	if strings.HasPrefix(rawURL, "http://") {
		host := hostnameFromURL(rawURL)
		return host == "localhost" || host == "127.0.0.1" || host == "::1" || host == "[::1]"
	}
	return false
}

// collectNativeMCPCandidates coleta, sob RLock, o snapshot dos servidores
// candidatos a MCP nativo (conectados, HTTP, com tools, URL segura,
// prefer_bridge=false). A resolução de token — que pode disparar refresh e
// adquirir locks — acontece FORA deste lock (AEP-0105), a partir do snapshot.
func (m *Manager) collectNativeMCPCandidates() []nativeMCPCandidate {
	m.mu.RLock()
	defer m.mu.RUnlock()

	var candidates []nativeMCPCandidate
	for slug, status := range m.servers {
		if status.Status != StatusConnected {
			continue
		}
		if status.Config.Transport != TransportSSE && status.Config.Transport != TransportStreamable {
			continue
		}
		if status.Config.URL == "" {
			continue
		}
		if len(status.Tools) == 0 {
			continue
		}
		if status.Config.PreferBridge {
			logging.Infof(context.Background(), "mcp.manager", "[MCP] servidor %q excluído do MCP nativo: prefer_bridge=true (bridge local será usado)",
				slug)
			continue
		}
		if !isNativeMCPEligibleURL(status.Config.URL) {
			logging.Infof(context.Background(), "mcp.manager", "[MCP] servidor %q excluído do MCP nativo: URL %q não é HTTPS nem localhost (adapter será usado)",
				slug, status.Config.URL)
			continue
		}

		c := nativeMCPCandidate{
			managedConfig: status.Config,
			slug:          slug,
			name:          status.Config.Name,
			url:           status.Config.URL,
			authType:      status.Config.AuthType,
		}
		for _, t := range status.Tools {
			c.tools = append(c.tools, NativeMCPTool{RegisteredName: t.FullName, Name: t.Name})
		}
		sort.Slice(c.tools, func(i, j int) bool { return c.tools[i].RegisteredName < c.tools[j].RegisteredName })
		candidates = append(candidates, c)
	}
	return candidates
}

// GetEligibleNativeMCPServers retorna servidores HTTP conectados e com tools,
// elegíveis para MCP nativo (SSE ou Streamable HTTP).
// Servidores STDIO são excluídos — não podem ser acessados remotamente.
// Servidores HTTP com URL insegura (HTTP em host não-local) são excluídos.
//
// Nunca entrega um Bearer OAuth expirado em silêncio (AEP-0105): quando o token
// de um servidor OAuth2 PKCE está expirado/perto de expirar, tenta refresh
// forçado; se o refresh falhar (sem/refresh_token inválido, invalid_grant), o
// servidor é sinalizado como precisando de reautorização e EXCLUÍDO do caminho
// nativo, em vez de mandar um token morto ao provider.
func (m *Manager) GetEligibleNativeMCPServers(ctx context.Context, enabledTools []string) []NativeMCPServer {
	candidates := m.collectNativeMCPCandidates()
	if ctx == nil {
		ctx = m.credentialContext()
	}
	allowed := make(map[string]bool, len(enabledTools))
	for _, name := range enabledTools {
		allowed[name] = true
	}

	var result []NativeMCPServer
	for _, c := range candidates {
		if enabledTools != nil {
			selected := false
			for _, tool := range c.tools {
				if allowed[tool.RegisteredName] {
					selected = true
					break
				}
			}
			if !selected {
				continue
			}
		}
		if err := oauthRuntimeError(c.managedConfig); err != nil {
			m.mu.RLock()
			status := m.servers[c.slug]
			unchanged := status != nil && status.Status == StatusError && status.Error == err.Error()
			m.mu.RUnlock()
			if !unchanged {
				m.setError(c.slug, err.Error())
			}
			continue
		}
		token, ok := m.resolveNativeAuthToken(ctx, c)
		if !ok {
			// Reauth sinalizada; não entrega Bearer morto ao provider.
			continue
		}
		result = append(result, NativeMCPServer{
			Slug:      c.slug,
			Name:      c.name,
			URL:       c.url,
			AuthToken: token,
			Tools:     c.tools,
		})
	}
	sort.SliceStable(result, func(i, j int) bool {
		if result[i].Slug != result[j].Slug {
			return result[i].Slug < result[j].Slug
		}
		return result[i].Name < result[j].Name
	})
	return result
}

// resolveNativeAuthToken resolve o Bearer fora do lock do Manager. OAuth exige
// uma autorização composta; referências inválidas e grants históricos nunca
// liberam fallback por slug/hostname nem uma tentativa anônima.
func (m *Manager) resolveNativeAuthToken(ctx context.Context, c nativeMCPCandidate) (string, bool) {
	if c.managedConfig.OAuthAuthorizationID != "" {
		r, err := m.resolveManagedOAuth(ctx, c.managedConfig, "")
		if err != nil {
			if errors.Is(err, oauthflow.ErrReauthorize) || errors.Is(err, oauthflow.ErrPermission) || errors.Is(err, oauthflow.ErrClientConfiguration) {
				if c.managedConfig.AuthType == AuthOAuth2ClientCredentials {
					m.clearNeedsReauth(c.managedConfig)
					reason := "oauth_client_configuration_required"
					if errors.Is(err, oauthflow.ErrPermission) {
						reason = "oauth_permission_missing"
					}
					m.mu.RLock()
					status := m.servers[c.slug]
					unchanged := status != nil && status.Status == StatusError && status.Error == reason
					m.mu.RUnlock()
					if !unchanged {
						m.setError(c.slug, reason)
					}
				}
			}
			return "", false
		}
		return r.Tokens.Access, true
	}

	if c.managedConfig.OAuthManaged || c.authType == AuthOAuth2PKCE || c.authType == AuthOAuth2ClientCredentials ||
		c.managedConfig.AuthType == AuthOAuth2PKCE || c.managedConfig.AuthType == AuthOAuth2ClientCredentials {
		return "", false
	}
	if m.credMgr == nil {
		return "", true
	}

	auth, err := m.credMgr.GetByPatternWithContext(ctx, userTokensPattern(c.slug))
	if err == nil && auth != nil && auth.Token != "" {
		m.clearNeedsReauth(c.managedConfig)
		logging.Infof(context.Background(), "mcp.manager", "[MCP] servidor %q: token OAuth resolvido (pattern=%s, len=%d, expires=%d)",
			c.slug, userTokensPattern(c.slug), len(auth.Token), auth.ExpiresAt)
		return auth.Token, true
	}

	return m.resolveNativeHostnameToken(ctx, c)
}

func (m *Manager) resolveNativeHostnameToken(ctx context.Context, c nativeMCPCandidate) (string, bool) {
	// Only absence of an OAuth row permits this compatibility fallback.
	if hostname := hostnameFromURL(c.url); hostname != "" {
		if hostAuth, hostErr := m.credMgr.GetByPatternWithContext(ctx, hostname); hostErr == nil && hostAuth != nil && hostAuth.Token != "" {
			logging.Infof(context.Background(), "mcp.manager", "[MCP] servidor %q: token resolvido por hostname (pattern=%s)", c.slug, hostname)
			return hostAuth.Token, true
		}
		logging.Infof(context.Background(), "mcp.manager", "[MCP] servidor %q: NENHUM token encontrado (oauth=%s, hostname=%s)",
			c.slug, userTokensPattern(c.slug), hostname)
		return "", true
	}
	logging.Infof(context.Background(), "mcp.manager", "[MCP] servidor %q: NENHUM token encontrado (oauth=%s, sem hostname)",
		c.slug, userTokensPattern(c.slug))
	return "", true
}

func sortMCPBridges(bridges []*MCPToolBridge) {
	sort.SliceStable(bridges, func(i, j int) bool {
		return bridges[i].Name() < bridges[j].Name()
	})
}

func sortMCPToolInfos(infos []MCPToolInfo) {
	sort.SliceStable(infos, func(i, j int) bool {
		if infos[i].FullName != infos[j].FullName {
			return infos[i].FullName < infos[j].FullName
		}
		return infos[i].Name < infos[j].Name
	})
}

func sortMCPResourceInfos(infos []MCPResourceInfo) {
	sort.SliceStable(infos, func(i, j int) bool {
		if infos[i].URI != infos[j].URI {
			return infos[i].URI < infos[j].URI
		}
		return infos[i].Name < infos[j].Name
	})
}

func sortMCPPromptInfos(infos []MCPPromptInfo) {
	sort.SliceStable(infos, func(i, j int) bool {
		if infos[i].Name != infos[j].Name {
			return infos[i].Name < infos[j].Name
		}
		return infos[i].Description < infos[j].Description
	})
	for i := range infos {
		sort.SliceStable(infos[i].Arguments, func(a, b int) bool {
			return infos[i].Arguments[a].Name < infos[i].Arguments[b].Name
		})
	}
}

// ReloadPackagedConfigs reconciles the native registry after the package
// transaction commits. Startup already calls LoadConfigs after login.
func (m *Manager) ReloadPackagedConfigs(ctx context.Context) error {
	return m.reloadCurrentConfigs(ctx, reloadPackages, "")
}

// ReloadAccountConfigs reconciles an explicitly edited local registration and
// recovers committed changes after a failed publication in this account.
func (m *Manager) ReloadAccountConfigs(ctx context.Context, serverID string) error {
	return m.reloadCurrentConfigs(ctx, reloadAccount, serverID)
}

type configReloadScope int

const (
	reloadAtLogin configReloadScope = iota
	reloadPackages
	reloadAccount
)

func (m *Manager) reloadCurrentConfigs(ctx context.Context, scope configReloadScope, serverID string) error {
	m.configReloadMu.Lock()
	repo := m.repository()
	if repo == nil {
		m.configReloadMu.Unlock()
		return errors.New("repository MCP indisponível")
	}
	published, err := m.reconcileConfigsLocked(ctx, repo, scope, serverID)
	m.configReloadMu.Unlock()
	if published {
		m.emit("mcp:config_changed", map[string]string{})
	}
	return err
}

// O carregamento completo também retira servidores da conta anterior. O
// incremental só alcança servidores de pacotes da conta da chamada.
func (m *Manager) reconcileConfigsLocked(ctx context.Context, repo Repository, scope configReloadScope, serverID string) (bool, error) {
	owner, err := database.RequireUserID(ctx)
	if err != nil {
		return false, err
	}
	sessionID, _ := userctx.SessionIDFromContext(ctx)
	checkScope := func() error {
		if err := ctx.Err(); err != nil {
			return err
		}
		current := m.credentialContext()
		currentOwner, _ := userctx.UserIDFromContext(current)
		currentSession, _ := userctx.SessionIDFromContext(current)
		if currentOwner != owner || currentSession != sessionID {
			return database.ErrUserScopeRequired
		}
		return nil
	}
	if err := checkScope(); err != nil {
		return false, err
	}
	// Compare a identidade observada antes da leitura com a do banco. Uma
	// edição nativa concorrente publica sua própria configuração no runtime.
	before := map[string]reloadObservation{}
	m.mu.RLock()
	for slug, status := range m.servers {
		if (serverID == "" || status.Config.ID == serverID) && (scope == reloadAtLogin || (status.Config.UserID == owner && (scope == reloadAccount || strings.HasPrefix(slug, "plugin-")))) {
			before[slug] = m.observeReloadLocked(slug, status)
		}
	}
	m.mu.RUnlock()
	configs, err := repo.ListServers(ctx)
	if err != nil {
		return false, err
	}
	// A sessão pode mudar enquanto o repositório lê a configuração. Descarte a
	// fotografia antiga antes de alterar o mapa usado pela próxima conta.
	if err := checkScope(); err != nil {
		return false, err
	}
	var reviewed ServerConfig
	pending := make(map[string]ServerConfig)
	for _, cfg := range configs {
		if (serverID == "" || cfg.ID == serverID) && (scope != reloadPackages || strings.HasPrefix(cfg.Slug, "plugin-")) {
			cfg.applyDefaults(cfg.Slug)
			pending[cfg.Slug] = cfg
			if serverID != "" {
				reviewed = cfg
			}
			if scope == reloadAtLogin {
				logging.Infof(context.Background(), "mcp.manager", "[MCP] Servidor carregado do DB: %s (%s, transport=%s, enabled=%v, auto_connect=%v)",
					cfg.Slug, cfg.Name, cfg.Transport, cfg.Enabled, cfg.AutoConnect)
			}
		}
	}
	var cleanupErrs []error
	retiredAny := false
	for slug, original := range before {
		if cfg, ok := pending[slug]; ok {
			original.wanted = &cfg
			if original.matches(cfg) || m.publishStdioRename(original, cfg) {
				delete(pending, slug)
				continue
			}
		}
		retired, err := m.disconnectWithRecoveryForAttemptAndOwner(slug, false, true, 0, nil, nil, &original)
		if err != nil {
			cleanupErrs = append(cleanupErrs, fmt.Errorf("retirar servidor MCP %q: %w", slug, err))
		}
		if !retired {
			// A identidade observada já foi substituída por outra operação.
			delete(pending, slug)
		} else {
			retiredAny = true
			// A CLI pode recriar esse slug enquanto a conexão anterior encerra.
			pending[slug] = ServerConfig{}
		}
	}
	cleanupErr := errors.Join(cleanupErrs...)
	if retiredAny {
		latest, err := repo.ListServers(ctx)
		if err != nil {
			return false, errors.Join(cleanupErr, err)
		}
		current := make(map[string]ServerConfig)
		reviewed = ServerConfig{}
		for _, cfg := range latest {
			if _, candidate := pending[cfg.Slug]; candidate && (serverID == "" || cfg.ID == serverID) {
				cfg.applyDefaults(cfg.Slug)
				current[cfg.Slug] = cfg
				if serverID != "" {
					reviewed = cfg
				}
			}
		}
		pending = current
	}
	if err := checkScope(); err != nil {
		return false, errors.Join(cleanupErr, err)
	}
	m.mu.Lock()
	for slug, cfg := range pending {
		if m.servers[slug] == nil {
			cfg.applyDefaults(slug)
			m.servers[slug] = &ServerStatus{ID: cfg.ID, Slug: slug, Config: cfg, Status: StatusDisconnected, Roots: m.roots, Tools: []MCPToolInfo{}}
		}
	}
	// Uma publicação direcionada só termina quando a configuração lida está
	// no runtime, inclusive se outra operação ocupou o slug durante a leitura.
	if serverID != "" {
		status := m.servers[reviewed.Slug]
		if reviewed.ID != serverID || status == nil || status.ID != serverID || !m.observeReloadLocked(reviewed.Slug, status).matches(reviewed) {
			cleanupErr = errors.Join(cleanupErr, errors.New("configuração MCP revisada não publicada no runtime"))
		}
	} else if scope == reloadAccount {
		for slug, status := range m.servers {
			if status.Config.UserID == owner && !m.observeReloadLocked(slug, status).matches(status.Config) {
				cleanupErr = errors.Join(cleanupErr, fmt.Errorf("o transporte em uso diverge do cadastro MCP %q", slug))
			}
		}
	}
	m.mu.Unlock()
	return true, cleanupErr
}
