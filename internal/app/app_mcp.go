package app

import (
	"assistente/internal/credentials"
	"assistente/internal/logging"
	"assistente/internal/questionnaire"
	"context"
	"time"

	"assistente/internal/database"
	mcpmgr "assistente/internal/mcp"
	"assistente/internal/nettrust"
	"assistente/internal/toolcatalog"
	toolpkg "assistente/internal/tools"
)

// initMCP inicializa o gerenciador de servidores MCP.
// Deve ser chamado após initToolRegistry (precisa do registry para registrar tools MCP).
// A superfície Wails do domínio MCP vive em wailsapi.MCP (AEP-0088).
func (a *App) initMCP() {
	emitEvent := func(event string, data any) {
		a.emitter.Emit(event, data)
		// Quando o set de tools MCP muda, regenera o catálogo de jobs
		if event == "mcp:tools_changed" && a.jobMgr != nil {
			a.requestCommandCatalogRecovery()
		}
	}

	a.mcpMgr = mcpmgr.NewManager(a.toolRegistry, a.credMgr, emitEvent)
	// MCP Manager precisa existir tanto pré quanto pós-login. O contexto
	// propaga o userID quando existe e devolve ctx puro durante o boot.
	// Escritores reais dentro do MCP manager seguem usando RequireUserID.
	a.mcpMgr.SetAuthContextProvider(a.internalBootstrapCtx)
	a.mcpMgr.SetPackagedLauncher(a.preparePackagedMCP)
	a.mcpMgr.SetStdioCommandPolicy(a.checkMCPStdioPolicy)
	a.mcpMgr.SetCredentialPrompt(a.askRemoteMCPCredential)
	if a.netTrustMgr != nil {
		authorizer := nettrust.NewAuthorizer(a.netTrustMgr, &appNetworkPrompter{ask: a.questionnaireMgr.RequestQuestionnaire})
		authorizer.PersistenceFailed = a.authorizationPersistenceFailed
		a.mcpMgr.SetOAuthNetworkAuthorizer(oauthNetworkAuthorizer(authorizer))
	}
	if database.DB() != nil {
		repo := mcpmgr.NewDBRepository(database.DB())
		a.mcpMgr.SetRepository(repo)
		// O catálogo de tools tem dono dedicado (internal/toolcatalog); o MCP e a
		// tool de catálogo apenas o consomem (AEP-0077, Fase 2 / #120).
		catalog := toolcatalog.NewService(toolcatalog.NewDBRepository(database.DB()))
		a.mcpMgr.SetCatalog(catalog)
		if a.toolRegistry != nil && !a.toolRegistry.Has(toolpkg.ToolCatalogName) {
			a.toolRegistry.MustRegister(toolpkg.NewCatalogTool(catalog))
		}
		if !a.commandCLIOnly {
			a.mcpMgr.StartLogRetention(24*time.Hour, 30*24*time.Hour)
		}
		if err := a.mcpMgr.SyncBuiltinTools(database.WithBootstrap(a.internalBootstrapCtx())); err != nil {
			logging.Errorf(context.Background(), "app.app-mcp", "[MCP] Erro ao sincronizar catálogo de builtin tools: %v", err)
		}
		// Carrega configs somente do DB (NÃO importa filesystem e NÃO conecta).
		// Importações legadas e auto-connect rodam no reloadUserScopedRuntime
		// pós-login, quando as credenciais user-scoped já estão em memória.
		if err := a.mcpMgr.LoadConfigs(); err != nil {
			logging.Errorf(context.Background(), "app.app-mcp", "[MCP] Erro ao carregar configurações: %v", err)
		}
	}

	logging.Infof(context.Background(), "app.app-mcp", "[MCP] Manager inicializado")
}

func (a *App) askRemoteMCPCredential(ctx context.Context, cfg mcpmgr.ServerConfig) (*credentials.AuthConfig, error) {
	gate, err := a.captureDialogAdmission(ctx)
	if err != nil {
		return nil, err
	}
	resource, err := mcpmgr.RemoteCredentialURL(cfg.URL)
	if err != nil {
		return nil, credentials.ErrCredentialResolution
	}
	questions := []questionnaire.Question{}
	if cfg.AuthType == mcpmgr.AuthBasic {
		questions = append(questions, questionnaire.Question{ID: "username", Type: "text", Required: true, Prompt: questionnaire.Keyed("plugins.credentialUser", "Usuário")})
	}
	label := questionnaire.Keyed("plugins.credentialToken", "Token de acesso")
	if cfg.AuthType == mcpmgr.AuthBasic {
		label = questionnaire.Keyed("plugins.credentialPassword", "Senha")
	}
	questions = append(questions, questionnaire.Question{ID: "secret", Type: "password", Prompt: label, Required: true})
	origin := resource.Scheme + "://" + resource.Host
	response, err := a.questionnaireRouter().Ask(ctx, questionnaire.DesktopSurface(""), questionnaire.RequestPayload{
		Title: questionnaire.Keyed("plugins.credentialTitle", "Conectar servidor MCP"), AllowCancel: true,
		Description: questionnaire.KeyedWith("plugins.credentialHost", map[string]any{"name": cfg.Name, "origin": origin, "host": resource.Hostname()}, cfg.Name+" ("+origin+"). A credencial será salva no cofre da conta para "+resource.Hostname()+"."),
		Questions:   questions,
	})
	if err != nil {
		return nil, err
	}
	if response.Cancelled {
		return nil, context.Canceled
	}
	if err := gate.Check(); err != nil {
		return nil, err
	}
	secret, _ := response.Answers["secret"].(string)
	if secret == "" {
		return nil, credentials.ErrCredentialResolution
	}
	auth := &credentials.AuthConfig{Type: string(cfg.AuthType), Source: "static"}
	if cfg.AuthType == mcpmgr.AuthBearer {
		auth.Token = secret
	} else {
		auth.Username, _ = response.Answers["username"].(string)
		if auth.Username == "" {
			return nil, credentials.ErrCredentialResolution
		}
		auth.Password = secret
	}
	return auth, nil
}
