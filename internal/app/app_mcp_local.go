package app

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"slices"
	"strings"

	"assistente/internal/allowlist"
	"assistente/internal/authorization"
	"assistente/internal/commandpolicy"
	"assistente/internal/commandsecurity"
	"assistente/internal/database"
	"assistente/internal/mcp"
	"assistente/internal/plugins"
	"assistente/internal/questionnaire"
	"assistente/internal/tools/invocationctx"
)

func (a *App) checkMCPStdioPolicy(ctx context.Context, cfg mcp.ServerConfig) error {
	policy, err := a.shellCommandPolicy(ctx)
	if err != nil {
		return errors.New("política de autorização de comandos indisponível")
	}
	if commandpolicy.EvaluateProgram(cfg.Command, cfg.Args, policy) == allowlist.DecisionDeny {
		return errors.New("execução do MCP negada pela política de comandos")
	}
	return nil
}

func (a *App) approveMCPStdioConfig(ctx context.Context, cfg mcp.ServerConfig) (commandsecurity.Admission, error) {
	admit, err := a.captureDialogAdmission(ctx)
	if err != nil {
		return nil, err
	}
	if err := a.checkMCPStdioPolicy(ctx, cfg); err != nil {
		return nil, err
	}
	payload, actions := mcpStdioConfigConfirmation(cfg)
	response, err := a.questionnaireRouter().Ask(ctx, questionnaire.DesktopSurface(""), payload)
	if err != nil {
		return nil, err
	}
	choice, err := actions.Parse(response)
	if err != nil {
		return nil, err
	}
	if choice.Effect != "allow" {
		return nil, errors.New("configuração MCP stdio recusada")
	}
	if err := a.checkMCPStdioPolicy(ctx, cfg); err != nil {
		return nil, err
	}
	return admit, nil
}

func mcpStdioConfigConfirmation(cfg mcp.ServerConfig) (questionnaire.RequestPayload, questionnaire.AuthorizationActions) {
	actions := questionnaire.AuthorizationActions{Scopes: []authorization.Scope{authorization.ScopeOnce}}
	argv, _ := json.MarshalIndent(append([]string{cfg.Command}, cfg.Args...), "", "  ")
	questions := []questionnaire.Question{{
		ID: "argv", Type: "readonly_code", Content: string(argv),
		Prompt: questionnaire.Keyed("app.questionnaire.stdioMcp.command", "Executável e argumentos"),
	}}
	if len(cfg.Env) != 0 {
		keys, _ := json.MarshalIndent(slices.Sorted(maps.Keys(cfg.Env)), "", "  ")
		questions = append(questions, questionnaire.Question{
			ID: "env_keys", Type: "readonly_code", Content: string(keys),
			Prompt: questionnaire.Keyed("app.questionnaire.stdioMcp.environment", "Chaves das variáveis de ambiente"),
		})
	}
	hint := questionnaire.Keyed("app.questionnaire.stdioMcp.manual", "A conexão automática está desativada.")
	switch {
	case !cfg.Enabled:
		hint = questionnaire.Keyed("app.questionnaire.stdioMcp.disabled", "O servidor será salvo como desativado.")
	case cfg.AutoConnect:
		hint = questionnaire.Keyed("app.questionnaire.stdioMcp.automatic", "O servidor poderá iniciar automaticamente.")
	}
	return questionnaire.RequestPayload{
		Kind:  questionnaire.KindDecision,
		Title: questionnaire.Keyed("app.questionnaire.stdioMcp.title", "Salvar servidor MCP local?"),
		Description: questionnaire.KeyedWith("app.questionnaire.stdioMcp.prompt", map[string]any{"slug": cfg.Slug},
			"O servidor "+cfg.Slug+" poderá executar este comando com as variáveis de ambiente configuradas, inclusive automaticamente se essa opção estiver ativa. Permitir salvar esta configuração?"),
		Hint:        hint,
		Questions:   questions,
		AllowCancel: true,
		Actions:     actions.Actions(),
	}, actions
}

func (a *App) preparePackagedMCP(ctx context.Context, cfg mcp.ServerConfig, desktop bool) (mcp.LocalProcess, error) {
	admit, err := a.captureDialogAdmission(ctx)
	if err != nil {
		return mcp.LocalProcess{}, err
	}
	inv, _ := invocationctx.Get(ctx)
	surface := resolveProfileAccessSurface(ctx, inv.Source, inv.ConversationID, database.GetConversationInfoWithContext)
	if desktop {
		surface = questionnaire.DesktopSurface("")
	}
	repo := authorization.NewRepository(database.DB)
	var remembered *authorization.PluginMCP
	proc, err := plugins.NewInventory(database.DB()).PrepareLocalMCP(ctx, cfg, func(ctx context.Context, id authorization.PluginMCP, plugin, program string, args []string) error {
		scopes := []authorization.Scope{authorization.ScopeOnce, authorization.ScopeGlobal}
		actions := questionnaire.AuthorizationActions{Scopes: scopes, RememberDenial: true, PersistentShortcut: authorization.ScopeGlobal}
		choice, err := authorization.Resolve(ctx, authorization.Request{Domain: authorization.PluginMCPDomain, Operation: "connect", Resource: id.ServerID, AvailableScopes: scopes}, authorization.Flow[struct{}]{
			Evaluate: func(ctx context.Context) (authorization.Decision, error) {
				policy, err := a.shellCommandPolicy(ctx)
				if err != nil {
					return authorization.Decision{}, err
				}
				if commandpolicy.EvaluateProgram(program, args, policy) == allowlist.DecisionDeny {
					return authorization.Decision{Effect: "deny"}, nil
				}
				return repo.PackagedMCPDecision(ctx, id)
			},
			Ask: func(ctx context.Context) (authorization.Consent[struct{}], error) {
				argv, _ := json.Marshal(append([]string{program}, args...))
				resp, err := a.questionnaireRouter().Ask(ctx, surface, questionnaire.RequestPayload{
					Kind: questionnaire.KindDecision, Title: questionnaire.Keyed("app.questionnaire.packageMcp.title", "Executar servidor MCP do plugin?"),
					Description: questionnaire.KeyedWith("app.questionnaire.packageMcp.prompt", map[string]any{"plugin": plugin, "server": strings.TrimPrefix(id.Component, "mcp/")}, "O plugin "+plugin+" solicita executar o servidor "+strings.TrimPrefix(id.Component, "mcp/")+". Uma decisão lembrada vale para esta revisão."),
					Body:        string(argv), AllowCancel: true, Actions: actions.Actions(),
				})
				if err != nil {
					return authorization.Consent[struct{}]{}, err
				}
				c, err := actions.Parse(resp)
				return authorization.Consent[struct{}]{Effect: c.Effect, Scope: c.Scope}, err
			},
			Remember: func(ctx context.Context, c authorization.Consent[struct{}]) error {
				return repo.RememberPackagedMCP(ctx, id, c.Effect, admit)
			},
			PersistenceFailed: a.authorizationPersistenceFailed,
		})
		if err != nil {
			return err
		}
		if choice.Effect != "allow" {
			return errors.New("execução do MCP de plugin negada")
		}
		if choice.Scope == authorization.ScopeGlobal {
			remembered = &id
		}
		return nil
	})
	if err != nil {
		return proc, err
	}
	previous := proc.Validate
	proc.Validate = func(check context.Context) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := admit.Check(); err != nil {
			return err
		}
		policy, err := a.shellCommandPolicy(ctx)
		if err != nil {
			return err
		}
		if commandpolicy.EvaluateProgram(cfg.Command, cfg.Args, policy) == allowlist.DecisionDeny {
			return errors.New("execução do MCP negada pela política")
		}
		if remembered != nil {
			grant, err := repo.PackagedMCPDecision(ctx, *remembered)
			if err != nil {
				return err
			}
			if grant.Effect != "allow" {
				return errors.New("autorização do servidor MCP mudou")
			}
		}
		return previous(check)
	}
	return proc, nil
}

func (a *App) chooseMCPDataRemoval(ctx context.Context, names []string) (string, error) {
	return a.askMCPRemoval(ctx, questionnaire.RequestPayload{
		Kind:        questionnaire.KindDecision,
		Title:       questionnaire.Keyed("app.questionnaire.packageMcp.dataTitle", "Dados dos servidores MCP"),
		Description: questionnaire.Keyed("app.questionnaire.packageMcp.dataPrompt", "Este é o último plugin que usa os dados destes servidores. Deseja mantê-los para uma reinstalação ou apagá-los?"),
		Body:        strings.Join(names, "\n"), AllowCancel: true,
		Actions: []questionnaire.DecisionAction{
			{ID: "keep", Label: questionnaire.Keyed("app.questionnaire.packageMcp.keep", "Manter dados"), Primary: true, Variant: "primary"},
			{ID: "delete", Label: questionnaire.Keyed("app.questionnaire.packageMcp.delete", "Apagar dados"), Variant: "danger"},
			{ID: "cancel", Label: questionnaire.Keyed("common.cancel", "Cancelar"), Variant: "secondary"},
		},
	})
}

func (a *App) chooseOAuthRemoval(ctx context.Context, names []string) (string, error) {
	return a.askMCPRemoval(ctx, questionnaire.RequestPayload{
		Kind:        questionnaire.KindDecision,
		Title:       questionnaire.Keyed("app.questionnaire.packageMcp.oauthTitle", "Conexões OAuth dos plugins"),
		Description: questionnaire.Keyed("app.questionnaire.packageMcp.oauthPrompt", "Este é o último plugin que usa estas conexões. Deseja mantê-las na conta ou remover as conexões e o acesso salvo no Assistente? A revogação no serviço externo é uma ação separada."),
		Body:        strings.Join(names, "\n"), AllowCancel: true,
		Actions: []questionnaire.DecisionAction{
			{ID: "keep", Label: questionnaire.Keyed("app.questionnaire.packageMcp.keepOAuth", "Manter conexões"), Primary: true, Variant: "primary"},
			{ID: "delete", Label: questionnaire.Keyed("app.questionnaire.packageMcp.removeOAuth", "Remover conexões e acesso local"), Variant: "danger"},
			{ID: "cancel", Label: questionnaire.Keyed("common.cancel", "Cancelar"), Variant: "secondary"},
		},
	})
}

func (a *App) askMCPRemoval(ctx context.Context, payload questionnaire.RequestPayload) (string, error) {
	var resp questionnaire.Response
	var err error
	if _, ok := invocationctx.Get(ctx); ok {
		resp, err = a.askOperationAuthorization(ctx, payload)
	} else {
		resp, err = a.questionnaireRouter().Ask(ctx, questionnaire.DesktopSurface(""), payload)
	}
	if err != nil {
		return "", err
	}
	action, ok := questionnaire.DecisionActionID(resp)
	if !ok || action == "cancel" {
		return "", plugins.ErrMCPDataCanceled
	}
	return action, nil
}
