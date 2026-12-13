package app

import (
	"assistente/controllers"
	"assistente/internal/acpinstall"
	"assistente/internal/chat"
	"assistente/internal/commandcatalog"
	"assistente/internal/commandruntime"
	"assistente/internal/commandsecurity"
	"assistente/internal/contextrules"
	"assistente/internal/core/ports"
	"assistente/internal/database"
	"assistente/internal/logging"
	"assistente/internal/plugins"
	httpclient "assistente/internal/tools/http"
	"assistente/internal/wailsapi"
	"assistente/internal/workspace"
	"context"
	"fmt"
)

func (a *App) fileRuleCatalog() contextrules.Catalog {
	return contextrules.Catalog{DB: database.DB, PluginRules: func(ctx context.Context) ([]contextrules.Rule, error) {
		return plugins.NewInventory(database.DB()).ContextRules(ctx)
	}}
}

// wireTokens monta o TokensController e associa o bind Wails (AEP-0088 Fase 4).
func (a *App) wireTokens() {
	a.tokensCtrl = controllers.NewTokensController(controllers.TokensControllerConfig{
		ProfileMgr: a.profileManager,
		TokenSvc:   a.tokenSvc,
	})
	if a.tokensAPI != nil {
		wailsapi.AttachTokens(a.tokensAPI, wailsSession{app: a}, a.tokensCtrl)
	}
}

// wireAllowlist monta o AllowlistController e associa o bind Wails (AEP-0088).
func (a *App) wireAllowlist() {
	a.allowlistCtrl = controllers.NewAllowlistController(controllers.AllowlistControllerConfig{
		AllowlistMgr:     a.allowlistMgr,
		QuestionnaireMgr: a.questionnaireMgr,
	})
	if a.allowlistsAPI != nil {
		wailsapi.AttachAllowlists(a.allowlistsAPI, wailsSession{app: a}, a.allowlistCtrl)
	}
}

// Serialize registry publication with login/logout. The manager checks the captured session.
func (a *App) reloadPluginMCP(ctx context.Context, reload func() error) error {
	a.authSessionMu.Lock()
	defer a.authSessionMu.Unlock()
	if a.mcpMgr == nil {
		return fmt.Errorf("gerenciador MCP indisponível")
	}
	return reload()
}

func (a *App) wirePlugins() {
	if a.profileManager != nil && database.DB() != nil {
		source := plugins.NewInventory(database.DB()).WithLocalProfileReview(a.profileManager.WithLinkableDefinitions)
		if a.skillMgr != nil {
			source = source.WithLocalSkillReview(a.skillMgr.WithLinkableDefinitions)
		}
		a.profileManager.SetPluginSource(source)
	}
	var authorizer httpclient.NetworkAuthorizer
	if a.netTrustMgr != nil && a.questionnaireMgr != nil {
		// Repository requests originate in the desktop manager, outside a conversation.
		authorizer = a.repositoryNetworkAuthorizer()
	}
	inventory := plugins.NewInventory(database.DB()).WithOAuthProjection(a.credMgr, a.mcpMgr.PublicOAuthRegistration, a.chooseOAuthRemoval).WithMCPReplacementLogin(a.mcpMgr.AuthorizeReplacement).WithMCPDataDecision(a.chooseMCPDataRemoval).WithMCPSync(func(ctx context.Context) error {
		return a.reloadPluginMCP(ctx, func() error { return a.mcpMgr.ReloadPackagedConfigs(ctx) })
	}).WithMCPAccountSync(func(ctx context.Context, id string) error {
		return a.reloadPluginMCP(ctx, func() error { return a.mcpMgr.ReloadAccountConfigs(ctx, id) })
	}).WithRemoteClient(func(ref string) *httpclient.Client {
		return plugins.RepositoryHTTPClient(a.credMgr, ref, authorizer)
	}, a.watchRepositorySession).WithJobRefresh(func(ctx context.Context, slug string, admit commandsecurity.Admission) error {
		if a.jobMgr == nil {
			return fmt.Errorf("gerenciador de jobs indisponível")
		}
		return a.jobMgr.RefreshPluginJob(ctx, slug, admit)
	}).WithProviderRefresh(func(ctx context.Context, id string, admit commandsecurity.Admission) error {
		if a.providerSvc == nil {
			return fmt.Errorf("gerenciador de provedores indisponível")
		}
		return a.providerSvc.RefreshPackagedProvider(ctx, id, admit)
	}).WithProviderReplacement(a.providerSvc).WithProviderRemoval(func(commit func() ([]string, error)) error {
		if a.providerSvc == nil {
			return fmt.Errorf("gerenciador de provedores indisponível")
		}
		return a.providerSvc.RemovePackagedProviders(commit)
	}).WithProviderConsumers(a.profileManager.WithProviderConsumers).WithToolConsumers(chat.IndexProfileToolConsumers, a.profileManager.WithToolConsumers).WithLocalProfileReview(a.profileManager.WithLinkableDefinitions).WithProfileDefinitions(a.profileManager.DiscoverPortableDefinitions).WithSkillDefinitions(a.skillMgr.DiscoverPortableDefinitions).WithBuilderProjectDirectory(a.workspaceMgr.ActivePath).WithBuilderSkillFiles(a.skillMgr.ReadBuilderSkillFiles).WithLocalSkillReview(a.skillMgr.WithLinkableDefinitions).WithListCreated(a.taskSvc.NotifyTemplateListCreated)
	a.pluginInventory.Store(inventory)
	if a.pluginsAPI != nil && a.dialogPort != nil {
		wailsapi.AttachPluginDialogs(a.pluginsAPI, a.dialogPort.OpenFileDialog, a.dialogPort.SaveFileDialog)
		wailsapi.AttachPlugins(a.pluginsAPI, wailsSession{app: a}, inventory, a.dialogPort.OpenDirectoryDialog, a.captureDialogAdmission, a.notifyPluginSkillsChanged)
	}
}

// wireSkills monta o SkillsController e associa o bind Wails (AEP-0088).
func (a *App) wireSkills() {
	a.skillsCtrl = controllers.NewSkillsController(controllers.SkillsControllerConfig{
		SkillMgr:   a.skillMgr,
		ProfileMgr: a.profileManager,
		Emitter:    a.emitter,
	})
	if a.skillsAPI != nil {
		wailsapi.AttachSkills(a.skillsAPI, wailsSession{app: a}, a.skillsCtrl)
	}
}

// wireTools monta o ToolsController e associa o bind Wails (AEP-0088).
func (a *App) wireTools() {
	a.toolsCtrl = controllers.NewToolsController(controllers.ToolsControllerConfig{
		ToolRegistry: a.toolRegistry,
		MCPMgr:       a.mcpMgr,
	})
	if a.toolsAPI != nil {
		wailsapi.AttachTools(a.toolsAPI, wailsSession{app: a}, a.toolsCtrl)
	}
}

func (a *App) wireCommandCatalog() {
	if a.commandCatalogAPI == nil {
		return
	}
	a.authMu.RLock()
	registry := a.commandRegistry
	a.authMu.RUnlock()
	wailsapi.AttachCommandCatalog(a.commandCatalogAPI, wailsSession{app: a}, registry, func(ctx context.Context, definition commandcatalog.Definition, source commandcatalog.Source) error {
		if ctx == nil {
			return commandcatalog.ErrNotReady
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if source != commandcatalog.Palette {
			return commandcatalog.ErrNotReady
		}
		product := a.commandProduct.Load()
		if product == nil || product.service == nil || product.bridge == nil || product.sessionSvc == nil || product.host == nil {
			return commandcatalog.ErrNotReady
		}
		product.mu.Lock()
		closed := product.closed
		product.mu.Unlock()
		if closed || !product.dependenciesMatch(a) {
			return commandcatalog.ErrNotReady
		}
		if _, err := product.sessionSvc.RevalidateLocalSession(ctx, product.principal); err != nil {
			return commandcatalog.ErrNotReady
		}
		// A descoberta precisa reconciliar a projeção contextual pelo mesmo
		// caminho da execução. Mudanças de aba/perfil ou heartbeat de jobs
		// invalidam o guard, mas não tornam todos os comandos indisponíveis
		// permanentemente. Refresh não restaura claims nem ignora os gates.
		if err := product.refreshCommandJobProjection(ctx); err != nil {
			return commandcatalog.ErrNotReady
		}
		versions, err := product.host.Snapshot(ctx, product.principal)
		if err != nil || !versions.Unlocked {
			return commandcatalog.ErrNotReady
		}
		snapshot, err := CommandLifecycleSnapshot(a)
		if err != nil || snapshot.State != commandruntime.StateReady || !snapshot.Published {
			return commandcatalog.ErrNotReady
		}
		a.authMu.RLock()
		currentRegistry := a.commandRegistry
		currentUser := a.currentAuthUser
		currentUserID := a.currentUserID
		terminalManager := a.terminalMgr
		a.authMu.RUnlock()
		if currentRegistry != registry || currentUser == nil || currentUserID != product.principal.UserID || currentUser.SessionID != product.principal.SessionID {
			return commandcatalog.ErrNotReady
		}
		current, ok := currentRegistry.Lookup(definition.ID)
		if !ok || current.ID != definition.ID || current.Availability.Status != commandcatalog.Available {
			return commandcatalog.ErrNotReady
		}
		if current.HandlerClassification != commandcatalog.HandlerBackend &&
			(current.HandlerClassification != commandcatalog.HandlerUI || product.ui == nil) {
			return commandcatalog.ErrNotReady
		}
		if isChatMessageCommand(current.ID) {
			if _, err := a.captureChatMessageTarget(ctx, product); err != nil {
				return commandcatalog.ErrNotReady
			}
		}
		if isWorkspaceMutationCommand(current.ID) {
			if isPageMutationCommand(current.ID) {
				a.authMu.RLock()
				ready := a.taskSvc != nil
				if isProfileMutationCommand(current.ID) {
					ready = a.profileManager != nil && a.profilesCtrl != nil
				}
				a.authMu.RUnlock()
				if !ready {
					return commandcatalog.ErrNotReady
				}
			}
			if current.ID == commandTerminalInterruptID {
				if _, _, _, err := a.captureTerminalInterrupt(ctx, product); err != nil {
					return commandcatalog.ErrNotReady
				}
			}
			validEffect := current.Effect == commandcatalog.Write && current.Decision == commandcatalog.NoDecision
			if current.ID == commandMessageDeleteID || pageMutationDestructive(current.ID) {
				validEffect = current.Effect == commandcatalog.Destructive && current.Decision == commandcatalog.Interactive
			}
			if isChatActionCommand(current.ID) {
				if _, _, err := a.captureChatAction(ctx, product, current.ID); err != nil {
					return commandcatalog.ErrNotReady
				}
			}
			if current.ID == commandConversationClearID {
				validEffect = current.Effect == commandcatalog.Destructive && current.Decision == commandcatalog.Interactive
				if err := a.conversationClearReady(ctx, product); err != nil {
					return commandcatalog.ErrNotReady
				}
			}
			if current.ID == commandTerminalSessionCloseID {
				if _, _, _, err := a.captureTerminalClose(ctx, product); err != nil {
					return commandcatalog.ErrNotReady
				}
				validEffect = current.Effect == commandcatalog.Destructive && current.Decision == commandcatalog.Interactive
			}
			// Esta escrita tem submissão própria, alvo versionado e confirmação
			// do backend. Não ampliar o preflight read-only dos demais comandos.
			if product.ui == nil || product.workspaceMgr == nil ||
				!validEffect || !current.HasMutableTarget ||
				current.HandlerClassification != commandcatalog.HandlerBackend ||
				current.MutatesEffectiveCapability != isProfileMutationCommand(current.ID) ||
				!current.AllowsSource(commandcatalog.Palette) || current.Context.None ||
				len(current.Context.Facts) != 1 || current.Context.Facts[0].Provider != "workspace" ||
				current.Context.Facts[0].Fact != "active_tab" || current.Context.Facts[0].Mode != commandcatalog.ExactVersion {
				return commandcatalog.ErrNotReady
			}
			if target, err := product.workspaceMgr.CommandSnapshot(); err != nil || target.WorkspaceID != product.workspaceID {
				return commandcatalog.ErrNotReady
			}
			if (current.ID == commandWorkspaceTabTerminalCreateID || current.ID == commandTerminalSessionCreateID || current.ID == commandTerminalSessionCloseID) && terminalManager == nil {
				return commandcatalog.ErrNotReady
			}
			if current.ID == commandTerminalSessionCreateID || current.ID == commandTerminalSessionCloseID {
				target, err := product.workspaceMgr.CommandSnapshot()
				if err != nil || target.Tab.Type != workspace.TabTypeTerminal {
					return commandcatalog.ErrNotReady
				}
			}
		} else if isCommandLayerAction(current.ID) {
			if !commandLayerPaletteReady(ctx, product, current) {
				return commandcatalog.ErrNotReady
			}
		} else if isAuditedUIContextualCommand(current.ID) {
			if current.Effect != commandcatalog.Write || !current.HasMutableTarget || current.HandlerClassification != commandcatalog.HandlerUI || current.Decision != commandcatalog.NoDecision || current.MutatesEffectiveCapability || !current.AllowsSource(commandcatalog.Palette) || current.Context.None || len(current.Context.Facts) != 1 || current.Context.Facts[0].Provider != "workspace" || current.Context.Facts[0].Fact != "active_tab" || current.Context.Facts[0].Mode != commandcatalog.ExactVersion {
				return commandcatalog.ErrNotReady
			}
		} else if _, err := currentRegistry.CheckReadiness(definition.ID, commandcatalog.Palette); err != nil {
			return err
		}
		if a.commandProduct.Load() != product {
			return commandcatalog.ErrNotReady
		}
		currentPrincipal, err := a.currentCommandPrincipal()
		if err != nil || currentPrincipal != product.principal {
			return commandcatalog.ErrNotReady
		}
		return nil
	})
}

// wireUpdater monta o UpdaterController e associa o bind Wails (AEP-0088).
func (a *App) wireUpdater() {
	a.updaterCtrl = controllers.NewUpdaterController(controllers.UpdaterControllerConfig{
		Updater:          a.updater,
		Emitter:          a.emitter,
		QuestionnaireMgr: a.questionnaireMgr,
		AppVersion:       AppVersion,
	})
	if a.updaterAPI != nil {
		wailsapi.AttachUpdater(a.updaterAPI, wailsSession{app: a}, a.updaterCtrl)
	}
}

// wireProfiles monta o ProfilesController e associa o bind Wails (AEP-0088).
func (a *App) wireProfiles() {
	a.syncWorkspaceDefaultProfile()
	a.profilesCtrl = controllers.NewProfilesController(controllers.ProfilesControllerConfig{
		ProfileMgr:       a.profileManager,
		Emitter:          a.emitter,
		ContextProviders: a.contextProviders,
		OnProfileChanged: func(slug string) {
			a.initLLMClient()
			a.reinitSpeechFromActiveProfile(slug)
			a.registerActiveProfileHotkeys()
		},
		ChangeConversationProfile: func(tabID, id string, persist func() error) error {
			return a.workspaceMgr.ChangeConversationProfile(tabID, id, persist)
		},
		CommitProfileMutation: a.commitProfileMutation,
	})
	if a.profilesAPI != nil {
		wailsapi.AttachProfiles(a.profilesAPI, wailsSession{app: a}, a.profilesCtrl)
	}
}

// reinitSpeechFromActiveProfile reinicia o speech manager após troca de perfil.
// Precisa do userID: InitFromProfile resolve API keys no cofre com
// GetByPatternWithContext. Sem sessão autenticada não tenta — a.ctx puro
// deixaria TTS/STT sem credencial mesmo com chave cadastrada (comportamento
// que InitSpeechManagerFromProfile no App já garantia).
func (a *App) reinitSpeechFromActiveProfile(slug string) {
	if a == nil || a.speechSvc == nil {
		return
	}
	ctx, err := a.requireAuthenticatedContext()
	if err != nil {
		logging.Errorf(a.ctx, "app.app_wire", "[Profile] Sem sessão para reinicializar speech no perfil %s: %v", slug, err)
		return
	}
	if err := a.speechSvc.InitFromProfile(ctx); err != nil {
		logging.Errorf(ctx, "app.app_wire", "[Profile] Erro ao inicializar speech manager para perfil %s: %v", slug, err)
	}
}

// wireHotkeys monta o HotkeysController e associa o bind Wails (AEP-0088).
func (a *App) wireHotkeys() {
	a.hotkeyCtrl = controllers.NewHotkeysController(controllers.HotkeysControllerConfig{
		DispatchCommandHotkey: a.dispatchCommandProfileHotkey,
		ProfileMgr:            a.profileManager,
	})
	if a.hotkeysAPI != nil {
		wailsapi.AttachHotkeys(a.hotkeysAPI, wailsSession{app: a}, a.hotkeyCtrl)
	}
}

// wireFSTrust monta o FSTrustController e associa o bind Wails (AEP-0092).
func (a *App) wireFSTrust() {
	a.fsTrustCtrl = controllers.NewFSTrustController(controllers.FSTrustControllerConfig{
		FSTrustMgr: a.fsTrustMgr,
		ProfileMgr: a.profileManager,
	})
	if a.fsTrustAPI != nil {
		wailsapi.AttachFSTrust(a.fsTrustAPI, wailsSession{app: a}, a.fsTrustCtrl)
	}
}

// wireCredentials monta o CredentialsController e associa o bind Wails (AEP-0088).
func (a *App) wireCredentials() {
	a.credentialsCtrl = controllers.NewCredentialsController(controllers.CredentialsControllerConfig{
		CredMgr: a.credMgr,
	})
	if a.credentialsAPI != nil {
		wailsapi.AttachCredentials(a.credentialsAPI, wailsSession{app: a}, a.credentialsCtrl)
	}
}

// wireSettings monta o SettingsController e associa o bind Wails (AEP-0088).
func (a *App) wireSettings() {
	a.settingsCtrl = controllers.NewSettingsController(controllers.SettingsControllerConfig{
		CredMgr:    a.credMgr,
		ProfileMgr: a.profileManager,
		SkillMgr:   a.skillMgr,
		Emitter:    a.emitter,
		ClearMessages: func(ctx context.Context) error {
			if a.conversationsCtrl == nil {
				return fmt.Errorf("controller de conversas não inicializado")
			}
			_, err := a.conversationsCtrl.ClearConversations(ctx)
			return err
		},
		DatabasePath:        a.desktopDatabasePath,
		BeforeDatabaseReset: a.beforeCommandDatabaseReset,
		DeleteProfile: func(slug string) error {
			return a.profileAccessService().DeleteProfile(context.Background(), slug, func() error {
				return a.profileManager.Delete(slug)
			})
		},
		RestartChannel: func(channelName string) error {
			// Via Messaging bind: WithUser + SetCredentialUserID + ownership
			// (não chamar msgCtrl.RestartChannel direto — perde escopo de credenciais).
			if a.messagingAPI == nil {
				return fmt.Errorf("messaging API não inicializado")
			}
			return a.messagingAPI.RestartChannel(channelName)
		},
		GetModels: func() ([]string, error) {
			if a.llmModelsAPI != nil {
				return a.llmModelsAPI.GetModels()
			}
			ctx, err := a.requireAuthenticatedContext()
			if err != nil {
				return nil, err
			}
			activeProfile, _ := a.profileManager.GetActive()
			return a.providerSvc.GetModels(ctx, activeProfile)
		},
	})
	if a.settingsAPI != nil {
		wailsapi.AttachSettings(a.settingsAPI, wailsSession{app: a}, a.settingsCtrl)
		if a.workspaceMgr != nil {
			wailsapi.AttachContextRules(a.settingsAPI, a.fileRuleCatalog(), a.workspaceMgr.ActivePath, a.captureDialogAdmission)
		}
	}
}

// wireDatabase associa o bind Wails de database/manutenção (AEP-0088).
// Reusa settingsCtrl (montado em wireSettings) e callbacks ACP do App.
func (a *App) wireDatabase() {
	if a.databaseAPI != nil {
		wailsapi.AttachDatabase(
			a.databaseAPI,
			wailsSession{app: a},
			a.settingsCtrl,
			a.resetACPRuntime,
			a.closeAllACPSessions,
		)
	}
}

// wireMCP monta o MCPController e associa o bind Wails (AEP-0088).
func (a *App) wireMCP() {
	a.mcpCtrl = controllers.NewMCPController(a.mcpMgr, a.jobMgr, a.emitter)
	if a.mcpAPI != nil {
		wailsapi.AttachMCP(a.mcpAPI, wailsSession{app: a}, a.mcpCtrl)
	}
}

// wireSignal monta o SignalController e associa o bind Wails (AEP-0088).
func (a *App) wireSignal() {
	a.signalCtrl = controllers.NewSignalController()
	if a.signalAPI != nil {
		wailsapi.AttachSignal(a.signalAPI, wailsSession{app: a}, a.signalCtrl)
	}
}

// wireTerminal monta o TerminalController e associa o bind Wails (AEP-0088).
// initTerminalAndAllowlists (managers) e Shutdown/CloseAll permanecem no App.
func (a *App) wireTerminal() {
	a.terminalCtrl = controllers.NewTerminalController(controllers.TerminalControllerConfig{
		TerminalMgr: a.terminalMgr,
		WorkDir:     a.initialToolWorkDir,
	})
	if a.terminalAPI != nil {
		wailsapi.AttachTerminal(a.terminalAPI, wailsSession{app: a}, a.terminalCtrl)
	}
}

// wireMemory monta o MemoryController e associa o bind Wails (AEP-0088).
func (a *App) wireMemory() {
	a.memoryCtrl = controllers.NewMemoryController(controllers.MemoryControllerConfig{
		MemorySvc: a.memorySvc,
	})
	if a.memoryAPI != nil {
		wailsapi.AttachMemory(a.memoryAPI, wailsSession{app: a}, a.memoryCtrl)
	}
}

// wireWelcome monta o WelcomeController e associa o bind Wails (AEP-0088).
func (a *App) wireWelcome() {
	a.welcomeCtrl = controllers.NewWelcomeController(controllers.WelcomeControllerConfig{
		QuestionnaireMgr:           a.questionnaireMgr,
		ProviderSvc:                a.providerSvc,
		ConfigureCredentialManager: a.configureCredentialManager,
	})
	if a.welcomeAPI != nil {
		wailsapi.AttachWelcome(a.welcomeAPI, wailsSession{app: a}, a.welcomeCtrl, welcomeRuntime{app: a})
	}
}

// wireWorkspace associa o bind Wails de workspace/tabs (AEP-0088).
// Reusa workspaceCtrl criado em initWorkspace; eventos workspace:* permanecem no App.
func (a *App) wireWorkspace() {
	if a.workspaceAPI != nil {
		wailsapi.AttachWorkspace(a.workspaceAPI, wailsSession{app: a}, a.workspaceCtrl)
	}
}

// wireMessaging associa o bind Wails de messaging/canais/contatos (AEP-0088).
// Reusa msgCtrl criado em initMessaging; StartAdapters permanece no App.
func (a *App) wireMessaging() {
	if a.messagingAPI != nil {
		wailsapi.AttachMessaging(a.messagingAPI, wailsSession{app: a}, a.msgCtrl)
	}
}

// wireEditor associa o bind Wails do domínio editor (AEP-0088).
// Watcher, eventos editor:fileChanged e assisted writes permanecem no App via hooks.
func (a *App) wireEditor() {
	if a.editorAPI != nil {
		wailsapi.AttachEditor(a.editorAPI, wailsSession{app: a}, wailsapi.EditorHooks{
			AppContext:           func() context.Context { return a.ctx },
			Dialog:               func() ports.SystemDialogPort { return a.dialogPort },
			CaptureDialogSession: a.captureEditorDialogSession,
			MarkSelfWrite:        a.markEditorSelfWrite,
			WatchFile:            a.editorWatchFile,
			UnwatchFile:          a.editorUnwatchFile,
			CommandTarget:        a.editorCommandTarget,
			CommandPrepare:       a.editorCommandPrepare,
			CommandCommit:        a.editorCommandCommit,
		})
	}
}

// wireExportImport associa o bind Wails de export/import (AEP-0088).
// Na CLI o bind é criado aqui (main GUI já registra via SetExportImportAPI).
func (a *App) wireExportImport() {
	if a.exportImportAPI == nil {
		a.exportImportAPI = wailsapi.NewExportImport()
	}
	wailsapi.AttachExportImport(
		a.exportImportAPI,
		wailsSession{app: a},
		a.credMgr,
		func() ports.SystemDialogPort { return a.dialogPort },
		AppVersion,
		a.prepareConversationRestoration,
	)
	wailsapi.AttachCommandImport(a.exportImportAPI, a.importCommandLayers)
	wailsapi.AttachCommandExport(a.exportImportAPI, a.exportCommandLayers)
	wailsapi.AttachMCPImportReload(a.exportImportAPI, a.reloadMCPAfterImport)
}

// wireLegacyCleanup associa o bind Wails de cleanup de JSON legado (AEP-0088).
// Sem controller: o bind chama channels.CleanupLegacyJSONFiles diretamente.
func (a *App) wireLegacyCleanup() {
	if a.legacyCleanupAPI != nil {
		wailsapi.AttachLegacyCleanup(a.legacyCleanupAPI, wailsSession{app: a})
	}
}

// wireTasklist associa o bind Wails de CRUD de tasklist (AEP-0088).
// Reusa taskListCtrl já montado; helpers internos permanecem no App.
func (a *App) wireTasklist() {
	if a.tasklistAPI != nil {
		wailsapi.AttachTasklist(a.tasklistAPI, wailsSession{app: a}, a.taskListCtrl)
	}
}

// wireConversations associa o bind Wails de conversations/persistência (AEP-0088).
// Reusa conversationsCtrl; helpers reset* permanecem no App.
func (a *App) wireConversations() {
	if a.conversationsAPI != nil {
		wailsapi.AttachConversations(a.conversationsAPI, wailsSession{app: a}, a.conversationsCtrl)
	}
}

// wireSpeech associa o bind Wails de speech/TTS/STT (AEP-0088).
// Reusa speechCtrl; helpers dispatchSpeechEvent/resolveSpeechProfile permanecem no App.
func (a *App) wireSpeech() {
	if a.speechAPI != nil {
		wailsapi.AttachSpeech(a.speechAPI, wailsSession{app: a}, a.speechCtrl, speechDispatcher{app: a})
	}
}

// wireTasklistActions associa o bind Wails de custom actions (AEP-0088).
// Reusa taskListCtrl + jobMgr já montados; domínio separado do CRUD de tasklist.
func (a *App) wireTasklistActions() {
	if a.tasklistActionsAPI != nil {
		wailsapi.AttachTasklistActions(a.tasklistActionsAPI, wailsSession{app: a}, a.taskListCtrl, a.jobMgr)
	}
}

// wireSubagent associa o bind Wails ao Manager já criado no startup (AEP-0088).
// subagentParentDelivery e a criação do Manager permanecem no App.
func (a *App) wireSubagent() {
	if a.subagentAPI != nil {
		wailsapi.AttachSubagent(a.subagentAPI, wailsSession{app: a}, a.subagentMgr)
	}
}

// wireJobs associa o bind Wails de jobs após NewJobsController (AEP-0088).
// initJobs (Manager) permanece no App; dry-run MCP e custom action events via hooks.
func (a *App) wireJobs() {
	if a.jobsAPI != nil {
		wailsapi.AttachJobs(
			a.jobsAPI,
			wailsSession{app: a},
			a.jobsCtrl,
			a.mcpMgr,
			a.customActionEventNames,
			a.profileAccessService(),
		)
	}
}

// wireLLMProviders monta o LLMController e associa o bind Wails (AEP-0088).
func (a *App) wireLLMProviders() {
	a.llmCtrl = controllers.NewLLMController(controllers.LLMControllerConfig{
		LLMRegistry:      a.llmRegistry,
		ProfileMgr:       a.profileManager,
		ProviderSvc:      a.providerSvc,
		Emitter:          a.emitter,
		OnProviderChange: a.initLLMClient,
	})
	if a.llmProvidersAPI != nil {
		wailsapi.AttachLLMProviders(a.llmProvidersAPI, wailsSession{app: a}, a.llmCtrl, wailsapi.LLMProvidersHooks{
			ApplyInstalledBinaryEnv: a.applyInstalledBinaryEnv,
			ReloadClient:            a.initLLMClient,
			CreateDefault:           a.createDefaultLLMProvider,
		})
	}
}

// wireLLMModels associa o bind Wails de catálogo/refresh/cancel (AEP-0088).
// streamMgr permanece no App; cancel entra via hook (sem duplicar estado).
// Na CLI o bind é criado aqui (main GUI já registra via SetLLMModelsAPI).
func (a *App) wireLLMModels() {
	if a.llmModelsAPI == nil {
		a.llmModelsAPI = wailsapi.NewLLMModels()
	}
	wailsapi.AttachLLMModels(
		a.llmModelsAPI,
		wailsSession{app: a},
		a.providerSvc,
		a.profileManager,
		wailsapi.LLMModelsHooks{
			CancelStreaming: func(conversationID string) {
				CancelStreamingForConversation(a, conversationID)
			},
			CancelExecution: func(conversationID, executionID string) {
				if a.streamMgr != nil {
					a.streamMgr.CancelExecution(conversationID, executionID)
				}
			},
		},
		database.NewLLMModelCapabilitiesRepository(database.DB()),
	)
}

// wireChat associa o bind Wails de SendMessage/RetryMessage (AEP-0040, AEP-0088).
// ChatController interno, streamMgr e sendMessageFromChannel permanecem no App.
// Na CLI o bind é criado aqui (main GUI já registra via SetChatAPI).
func (a *App) wireChat() {
	if a.chatAPI == nil {
		a.chatAPI = wailsapi.NewChat()
	}
	wailsapi.AttachChat(a.chatAPI, commandChatSession{wailsSession{app: a}}, a.chatCtrl)
	wailsapi.AttachChatCommandHook(a.chatAPI, a.commitChatSubmission)
}

// wireACPCommands associa o bind Wails ao Manager ACP já criado em initACP (AEP-0088).
// agentSessionCommandsChanged permanece no App.
func (a *App) wireACPCommands() {
	if a.acpCommandsAPI != nil {
		wailsapi.AttachACPCommands(a.acpCommandsAPI, wailsSession{app: a}, a.acpMgr)
	}
}

// wireACPProviders associa o bind Wails de detect/test de agentes ACP (AEP-0088).
// initACP (Manager) permanece no App.
func (a *App) wireACPProviders() {
	if a.acpProvidersAPI != nil {
		wailsapi.AttachACPProviders(a.acpProvidersAPI, wailsSession{app: a}, a.acpMgr, a.acpWorkDir)
	}
}

// wireACPOptions associa o bind Wails de opções de sessão ACP (AEP-0088).
// agentSessionOptionsChanged e noticePermissionBarrier permanecem no App.
func (a *App) wireACPOptions() {
	if a.acpOptionsAPI != nil {
		wailsapi.AttachACPOptions(a.acpOptionsAPI, wailsSession{app: a}, a.acpMgr, a.noticePermissionBarrier)
	}
}

// wireACPRegistry associa o bind Wails do catálogo ACP (AEP-0088).
// Helpers de montagem (acpCatalogOf) permanecem no App.
func (a *App) wireACPRegistry() {
	if a.acpRegistryAPI != nil {
		wailsapi.AttachACPRegistry(a.acpRegistryAPI, wailsSession{app: a}, a.acpRegistry, a.acpCatalogOf)
	}
}

// wireACPWorkDir associa o bind Wails de diretório por conversa (AEP-0088).
// agentConversationDir / conversationAgentDir / acpWorkDir permanecem no App.
func (a *App) wireACPWorkDir() {
	if a.acpWorkDirAPI != nil {
		wailsapi.AttachACPWorkDir(a.acpWorkDirAPI, wailsSession{app: a}, a.acpMgr)
	}
}

// wireACPInstall associa o bind Wails de install/update/remove de agentes ACP
// (AEP-0088). Handshake, progresso e repontar provedores permanecem no App.
func (a *App) wireACPInstall() {
	if a.acpInstallAPI != nil {
		wailsapi.AttachACPInstall(a.acpInstallAPI, wailsSession{app: a}, wailsapi.ACPInstallHooks{
			Installer: func() *acpinstall.Installer {
				return a.acpCatalogServices().installer
			},
			ProvidersFrom:            a.acpProvidersFrom,
			RefuseUpdateDuringTurn:   a.refuseUpdateDuringTurn,
			RepointProviders:         a.repointACPProviders,
			RemoveSupersededVersions: a.removeSupersededVersions,
		})
	}
}

func (a *App) notifyPluginSkillsChanged() {
	if a.emitter != nil {
		a.emitter.Emit("plugins:skills_changed", nil)
	}
}
