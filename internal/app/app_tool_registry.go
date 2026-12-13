package app

import (
	"assistente/internal/logging"
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"

	"assistente/internal/allowlist"
	"assistente/internal/authorization"
	"assistente/internal/database"
	"assistente/internal/docextract"
	"assistente/internal/eventctx"
	"assistente/internal/events"
	"assistente/internal/fstrust"
	"assistente/internal/jobprofilegrant"
	"assistente/internal/nettrust"
	"assistente/internal/plugins"
	"assistente/internal/profileaccess"
	"assistente/internal/profiles"
	"assistente/internal/questionnaire"
	"assistente/internal/shelltrust"
	"assistente/internal/tasklist"
	"assistente/internal/tools"
	commandtool "assistente/internal/tools/command"
	deeplinktool "assistente/internal/tools/deeplink"
	feedtool "assistente/internal/tools/feed"
	"assistente/internal/tools/filesystem"
	"assistente/internal/tools/history"
	httpclient "assistente/internal/tools/http"
	"assistente/internal/tools/invocationctx"
	jobtool "assistente/internal/tools/job"
	mcpservertool "assistente/internal/tools/mcpserver"
	memorytool "assistente/internal/tools/memory"
	plugintool "assistente/internal/tools/plugin"
	profiletool "assistente/internal/tools/profile"
	questiontool "assistente/internal/tools/questionnaire"
	"assistente/internal/tools/shell"
	subagenttool "assistente/internal/tools/subagent"
	tasklisttool "assistente/internal/tools/tasklist"
	"assistente/internal/tools/web"
)

type appProfileSwitcher struct {
	app *App
}

func (s appProfileSwitcher) ValidateTabConversation(tabID, conversationID string) error {
	if s.app == nil || s.app.workspaceMgr == nil {
		return fmt.Errorf("workspace indisponível")
	}
	return s.app.workspaceMgr.ValidateTabConversation(tabID, conversationID)
}

func (s appProfileSwitcher) SwitchConversationProfile(ctx context.Context, tabID, conversationID, profileSlug string) error {
	if err := s.ValidateTabConversation(tabID, conversationID); err != nil {
		return err
	}
	return s.app.profilesCtrl.SetConversationProfile(ctx, tabID, conversationID, profileSlug)
}

func (s appProfileSwitcher) ResetConversationTools(conversationID string) {
	if s.app != nil {
		s.app.resetLoadedToolsForConversation(conversationID)
	}
}

func (a *App) profileAccessService() *profileaccess.Service {
	a.profileAccessOnce.Do(func() {
		if a.jobGrantStore == nil {
			a.jobGrantStore = jobprofilegrant.NewStore(database.DB())
		}
		a.profileAccess = profileaccess.NewService(
			a.profileManager,
			a.questionnaireRouter(),
			func(ctx context.Context, source, conversationID string) questionnaire.Surface {
				return resolveProfileAccessSurface(ctx, source, conversationID, database.GetConversationInfoWithContext)
			},
			func(ctx context.Context, profile *profiles.Profile) bool {
				return a.providerSvc != nil && a.providerSvc.GetActiveProviderInfo(ctx, profile).Error == ""
			},
		).WithJobGrants(a.jobGrantStore).
			WithSessionValidator(a.validateProfileGrantSession)
	})
	return a.profileAccess
}

func (a *App) validateProfileGrantSession(ctx context.Context) error {
	expectedUserID, err := database.RequireUserID(ctx)
	if err != nil {
		return err
	}
	a.authMu.RLock()
	currentUserID := a.currentUserID
	a.authMu.RUnlock()
	if currentUserID == "" || currentUserID != expectedUserID {
		return errors.New("sessão mudou durante a autorização")
	}
	return nil
}

type profileConversationLookup func(context.Context, string) (*database.Conversation, error)

func resolveProfileAccessSurface(
	ctx context.Context,
	source string,
	conversationID string,
	lookup profileConversationLookup,
) questionnaire.Surface {
	source = strings.TrimSpace(source)
	conversationID = strings.TrimSpace(conversationID)
	if conversationID == "" {
		return questionnaire.NoSurface(conversationID)
	}
	if provenance, ok := eventctx.From(ctx); ok && provenance.Source == "job" {
		return questionnaire.NoSurface(conversationID)
	}
	if source == "job" || source == "system" {
		return questionnaire.NoSurface(conversationID)
	}
	if source == "wails" {
		return questionnaire.DesktopSurface(conversationID)
	}
	if lookup == nil {
		return questionnaire.NoSurface(conversationID)
	}
	conv, err := lookup(ctx, conversationID)
	if err != nil || conv == nil {
		return questionnaire.NoSurface(conversationID)
	}
	return questionnaire.ChannelSurface(conversationID, conv.Channel, conv.ContactID)
}

// serviceTaskListManager adapta tasklist.Service para a interface tasklisttool.TaskListManager.
type serviceTaskListManager struct {
	svc *tasklist.Service
}

func (m *serviceTaskListManager) CreateTaskList(ctx context.Context, title, description string, templateWorkflow *database.TaskListWorkflow, slug string) (*database.TaskList, error) {
	return m.svc.CreateTaskList(ctx, title, description, templateWorkflow, slug)
}
func (m *serviceTaskListManager) GetTaskList(ctx context.Context, id string) (*database.TaskList, error) {
	return m.svc.GetTaskList(ctx, id)
}
func (m *serviceTaskListManager) GetTaskListWithHierarchy(ctx context.Context, id string) (*database.TaskList, error) {
	return m.svc.GetTaskListWithHierarchy(ctx, id)
}
func (m *serviceTaskListManager) FindTaskListBySlug(ctx context.Context, slug string) (*database.TaskList, error) {
	return m.svc.FindTaskListBySlug(ctx, slug)
}
func (m *serviceTaskListManager) GetAllTaskLists(ctx context.Context) ([]database.TaskList, error) {
	return m.svc.GetAllTaskLists(ctx)
}
func (m *serviceTaskListManager) GetTaskListStats(ctx context.Context, taskListID string) (map[string]interface{}, error) {
	return m.svc.GetTaskListStats(ctx, taskListID)
}
func (m *serviceTaskListManager) ListTasksPage(ctx context.Context, query database.TaskPageQuery) (database.TaskPage, error) {
	return m.svc.ListTasksPage(ctx, query)
}
func (m *serviceTaskListManager) UpdateTaskListFull(ctx context.Context, id string, title, description, preferredViewMode string, slug *string) error {
	return m.svc.UpdateTaskListFull(ctx, id, title, description, preferredViewMode, slug)
}
func (m *serviceTaskListManager) ResolveTaskListRef(ctx context.Context, taskListID *string, taskListSlug string) (string, error) {
	return m.svc.ResolveTaskListRef(ctx, taskListID, taskListSlug)
}
func (m *serviceTaskListManager) SetTaskListConversation(ctx context.Context, id string, conversationID *string) error {
	return m.svc.SetTaskListConversation(ctx, id, conversationID)
}
func (m *serviceTaskListManager) SetTaskListValidationPolicy(ctx context.Context, taskListID string, policyJSON string) error {
	return m.svc.SetTaskListValidationPolicy(ctx, taskListID, policyJSON)
}
func (m *serviceTaskListManager) GetTaskListCustomActions(ctx context.Context, taskListID string) (*database.TaskListCustomActions, error) {
	return m.svc.GetTaskListCustomActions(ctx, taskListID)
}
func (m *serviceTaskListManager) SetTaskListCustomActions(ctx context.Context, taskListID string, actionsJSON string) error {
	return m.svc.SetTaskListCustomActions(ctx, taskListID, actionsJSON)
}
func (m *serviceTaskListManager) UpdateWorkflowFull(ctx context.Context, taskListID string, statuses []database.TaskListWorkflowStatus, transitions database.TaskListWorkflowTransitions, initialStatusID int, statusMigration map[int]int) error {
	return m.svc.UpdateWorkflowFull(ctx, taskListID, statuses, transitions, initialStatusID, statusMigration)
}
func (m *serviceTaskListManager) GetTaskCountsByStatus(ctx context.Context, taskListID string) (map[int]int64, error) {
	return m.svc.GetTaskCountsByStatus(ctx, taskListID)
}
func (m *serviceTaskListManager) CreateTask(ctx context.Context, taskListID string, title, description, code, link string, parentID *string) (*database.Task, error) {
	return m.svc.CreateTask(ctx, taskListID, title, description, code, link, parentID)
}
func (m *serviceTaskListManager) CreateTaskFull(ctx context.Context, taskListID string, title, description, code, link, assigneeName, assigneeID, creatorName, creatorID string, parentID *string) (*database.Task, error) {
	return m.svc.CreateTaskFull(ctx, taskListID, title, description, code, link, assigneeName, assigneeID, creatorName, creatorID, parentID)
}
func (m *serviceTaskListManager) GetTask(ctx context.Context, id string) (*database.Task, error) {
	return m.svc.GetTask(ctx, id)
}
func (m *serviceTaskListManager) FindTaskByCode(ctx context.Context, taskListID string, code string) (*database.Task, error) {
	return m.svc.FindTaskByCode(ctx, taskListID, code)
}
func (m *serviceTaskListManager) ResolveTaskRef(ctx context.Context, taskListID *string, taskListSlug string, taskID *string, code string) (string, error) {
	return m.svc.ResolveTaskRef(ctx, taskListID, taskListSlug, taskID, code)
}
func (m *serviceTaskListManager) ResolveTaskIDByTaskCode(ctx context.Context, taskListID *string, taskCode string) (string, error) {
	return m.svc.ResolveTaskIDByTaskCode(ctx, taskListID, taskCode)
}
func (m *serviceTaskListManager) UpdateTask(ctx context.Context, id string, title, description, code, link string) error {
	return m.svc.UpdateTask(ctx, id, title, description, code, link)
}
func (m *serviceTaskListManager) UpdateTaskFull(ctx context.Context, id string, title, description, code, link, assigneeName, assigneeID, creatorName, creatorID string) error {
	return m.svc.UpdateTaskFull(ctx, id, title, description, code, link, assigneeName, assigneeID, creatorName, creatorID)
}
func (m *serviceTaskListManager) UpdateTaskAssignee(ctx context.Context, id string, assigneeName, assigneeID string) error {
	return m.svc.UpdateTaskAssignee(ctx, id, assigneeName, assigneeID)
}
func (m *serviceTaskListManager) SetTaskConversation(ctx context.Context, id string, conversationID *string) error {
	return m.svc.SetTaskConversation(ctx, id, conversationID)
}
func (m *serviceTaskListManager) UpdateTaskStatus(ctx context.Context, id string, newStatusID int) error {
	return m.svc.UpdateTaskStatus(ctx, id, newStatusID)
}
func (m *serviceTaskListManager) PromoteTask(ctx context.Context, id string) error {
	return m.svc.PromoteTask(ctx, id)
}
func (m *serviceTaskListManager) ReorderTasks(ctx context.Context, taskListID string, statusID int, orderedIDs []string) error {
	return m.svc.ReorderTasks(ctx, taskListID, statusID, orderedIDs)
}
func (m *serviceTaskListManager) MoveTaskToList(ctx context.Context, taskID string, targetTaskListID string) (*database.Task, error) {
	return m.svc.MoveTaskToList(ctx, taskID, targetTaskListID)
}
func (m *serviceTaskListManager) DeleteTask(ctx context.Context, id string) error {
	return m.svc.DeleteTask(ctx, id)
}
func (m *serviceTaskListManager) GetWorkflow(ctx context.Context, taskListID string) (*database.TaskListWorkflow, error) {
	return m.svc.GetWorkflow(ctx, taskListID)
}
func (m *serviceTaskListManager) CreateTaskNote(ctx context.Context, taskID string, noteType database.TaskNoteType, content, authorName, authorID string) (*database.TaskNote, error) {
	return m.svc.CreateTaskNote(ctx, taskID, int(noteType), content, authorName, authorID)
}
func (m *serviceTaskListManager) UpsertTaskNoteByExternal(ctx context.Context, p database.UpsertTaskNoteByExternalParams) (*database.TaskNote, bool, error) {
	return m.svc.UpsertTaskNoteByExternal(ctx, p)
}
func (m *serviceTaskListManager) ListTaskNotesPage(ctx context.Context, query database.TaskNotePageQuery) (database.TaskNotePage, error) {
	return m.svc.ListTaskNotesPage(ctx, query)
}
func (m *serviceTaskListManager) UpdateTaskNote(ctx context.Context, noteID string, content string) error {
	return m.svc.UpdateTaskNote(ctx, noteID, content)
}
func (m *serviceTaskListManager) GetTaskNotes(ctx context.Context, taskID string) ([]database.TaskNote, error) {
	return m.svc.GetTaskNotes(ctx, taskID)
}
func (m *serviceTaskListManager) GetTaskNote(ctx context.Context, noteID string) (*database.TaskNote, error) {
	return m.svc.GetTaskNote(ctx, noteID)
}

// appDeepLinkEmitter emite deep links para o frontend via events.Emitter.
type appDeepLinkEmitter struct {
	emitter events.Emitter
}

func (e *appDeepLinkEmitter) EmitDeepLink(uri string) {
	e.emitter.Emit("deeplink:execute", uri)
}

// initToolRegistry inicializa o registro de ferramentas disponíveis
func (a *App) initToolRegistry() {
	a.toolRegistry = tools.NewRegistry()
	cfg := tools.DefaultExecutorConfig()
	cfg.BeforeTool = func(ctx context.Context, call tools.ToolCall) (string, error) {
		if call.Function.Name != "run_command" {
			return "", nil
		}
		db := database.DB()
		if db == nil {
			return "", database.ErrUserScopeRequired
		}
		return plugins.NewInventory(db).BeforeTool(ctx, call)
	}
	cfg.AfterTool = func(ctx context.Context, call tools.ToolCall, result tools.ToolResult, duration int64) error {
		if call.Function.Name != "run_command" {
			return nil
		}
		db := database.DB()
		if db == nil {
			return database.ErrUserScopeRequired
		}
		return plugins.NewInventory(db).AfterTool(ctx, call, result, duration)
	}
	a.toolExecutor = tools.NewExecutor(a.toolRegistry, cfg)
	a.toolRegistry.MustRegister(tools.NewReadToolResult())
	a.toolRegistry.MustRegister(commandtool.NewCatalog(commandAgentTools{app: a}))
	a.toolRegistry.MustRegister(commandtool.NewConfig(commandAgentTools{app: a}))
	profileAccess := a.profileAccessService()

	// Determina diretório de trabalho para as tools de filesystem
	workDir, err := a.initialToolWorkDir()
	if err != nil {
		logging.Errorf(context.Background(), "app.app-tool-registry", "[Tools] Erro ao obter diretório de trabalho: %v", err)
		workDir = "."
	}

	// Registra ferramentas de filesystem
	documentCache := docextract.NewProjectionCache(docextract.DefaultCacheConfig())
	a.toolRegistry.MustRegister(filesystem.NewReadFile(workDir, documentCache).WithPackageFiles(a.readSelectedSkillFile))
	a.toolRegistry.MustRegister(filesystem.NewListDirectory(workDir))
	a.toolRegistry.MustRegister(filesystem.NewSearchFiles(workDir))
	a.toolRegistry.MustRegister(filesystem.NewGrepSearch(workDir, documentCache))
	a.toolRegistry.MustRegister(filesystem.NewWriteFile(workDir, filesystem.WithWriteFileQuestionnaire(a.questionnaireMgr), filesystem.WithWriteFileWriteObserver(a.markEditorAssistedWrite)))
	a.toolRegistry.MustRegister(filesystem.NewEditFile(workDir, a.questionnaireMgr, filesystem.WithEditFileWriteObserver(a.markEditorAssistedWrite)))
	a.toolRegistry.MustRegister(filesystem.NewApplyPatch(workDir, a.questionnaireMgr, filesystem.WithApplyPatchWriteObserver(a.markEditorAssistedWrite)))
	// text_edit é opt-in: só entra no payload de perfis que a habilitam
	// explicitamente (ex.: editor-texto). Específica da superfície do editor.
	a.toolRegistry.MustRegisterOptIn(filesystem.NewTextEdit(workDir, a.questionnaireMgr, filesystem.WithTextEditWriteObserver(a.markEditorAssistedWrite)))
	a.toolRegistry.MustRegister(filesystem.NewMoveFile(workDir))
	a.toolRegistry.MustRegister(filesystem.NewCopyFile(workDir))
	a.toolRegistry.MustRegister(filesystem.NewDeleteFile(workDir))
	a.toolRegistry.MustRegister(filesystem.NewMakeDirectory(workDir))

	// AEP-0092: raiz do sandbox = workspace ativo; paths fora → fstrust + DecisionDialog.
	filesystem.SetSandboxRootFunc(func() string {
		if a.workspaceMgr != nil {
			if base := a.workspaceMgr.ActivePath(); base != "" {
				return base
			}
		}
		return workDir
	})
	if a.fsTrustMgr != nil {
		fsAuthorizer := fstrust.NewAuthorizer(a.fsTrustMgr, &appFSPrompter{ask: a.askOperationAuthorization})
		fsAuthorizer.PersistenceFailed = a.authorizationPersistenceFailed
		fsAuthorizer.ScopeFilter = a.authorizationScopes
		filesystem.SetPathAuthorizer(fsAuthorizer)
	}

	// Authorizer anti-SSRF: liga a allowlist de rede escopável (netTrustMgr) ao
	// fluxo de consentimento via questionnaire. Instalado nas tools de rede para
	// que hosts privados/CGNAT passem por autorização explícita + allowlist em vez
	// de hard-deny seco. nil-safe: sem manager, as tools mantêm o bloqueio padrão.
	var netAuthorizer *nettrust.Authorizer
	if a.netTrustMgr != nil {
		netAuthorizer = a.newNetworkAuthorizer(&appNetworkPrompter{ask: a.askOperationAuthorization})
		netAuthorizer.ScopeFilter = a.authorizationScopes
	}

	// Registra ferramentas web (credMgr já foi inicializado antes)
	webFetchTool := web.NewWebFetch(a.credMgr) // GET simples, foco em leitura
	if netAuthorizer != nil {
		webFetchTool.SetNetworkAuthorizer(netAuthorizer)
	}
	a.toolRegistry.MustRegister(webFetchTool)

	// HTTPRequest com CredentialManager (autenticação automática por domínio)
	httpReqTool := web.NewHTTPRequest(a.credMgr)
	if err := httpReqTool.SetArtifactDir(filepath.Join(workDir, ".assistente-http-artifacts")); err != nil {
		logging.Logger(context.Background(), "app.app-tool-registry").Error("Erro ao configurar artefatos HTTP", "error", err)
	}
	a.httpResponseArtifacts = httpReqTool
	if netAuthorizer != nil {
		httpReqTool.SetNetworkAuthorizer(netAuthorizer)
	}

	// Confirmação para operações destrutivas
	httpReqTool.SetConfirmFunc(func(ctx context.Context, method, url, body string) (bool, error) {
		if a.questionnaireMgr == nil {
			return false, fmt.Errorf("questionnaire manager não inicializado")
		}
		bodyPreview := body
		if bodyPreview == "" {
			bodyPreview = "(sem body)"
		}
		resp, err := a.questionnaireMgr.RequestQuestionnaire(ctx, httpConfirmationPayload(method, url, bodyPreview))
		if err != nil {
			return false, err
		}
		return approvedFromHTTPDecision(resp)
	})
	a.toolRegistry.MustRegister(httpReqTool)

	a.toolRegistry.MustRegister(web.NewWebSearch(a.credMgr))

	// feed_read: RSS/Atom/JSON Feed/podcast -> JSON canônico (auth por domínio)
	feedReadTool := feedtool.NewFeedRead(a.credMgr)
	if netAuthorizer != nil {
		feedReadTool.SetNetworkAuthorizer(netAuthorizer)
	}
	a.toolRegistry.MustRegister(feedReadTool)

	// Registra ferramenta de shell (run_command)
	getAllowlistFn := a.shellCommandPolicy
	surfaceForOperation := func(ctx context.Context) questionnaire.Surface {
		inv, _ := invocationctx.Get(ctx)
		return resolveProfileAccessSurface(ctx, inv.Source, inv.ConversationID, database.GetConversationInfoWithContext)
	}
	shellAuthorizer := &shelltrust.Authorizer{
		PersistenceFailed: a.authorizationPersistenceFailed,
		Manager:           a.shellTrustMgr,
		Policy:            getAllowlistFn,
		PersistentAllowed: func(ctx context.Context) bool { return surfaceForOperation(ctx).AllowsPersistentAuthorization() },
		Prompt: func(ctx context.Context, req shelltrust.PromptRequest) (shelltrust.PromptDecision, error) {
			return askShellConfirmation(ctx, a.questionnaireRouter(), surfaceForOperation(ctx), req)
		},
	}
	confirmFn := shellAuthorizer.Authorize
	a.toolRegistry.MustRegister(shell.NewRunCommand(a.terminalMgr, confirmFn, getAllowlistFn, workDir))
	a.toolRegistry.MustRegister(shell.NewTerminalSession(a.terminalMgr, workDir))

	// Registra ferramenta de questionário (collect_responses)
	a.toolRegistry.MustRegister(questiontool.NewCollectResponses(a.questionnaireMgr))
	// Control-plane de profiles (AEP-0101): catálogo e troca persistente
	// autorizada. A policy de cada profile decide se entra no payload.
	a.toolRegistry.MustRegister(profiletool.New(profileAccess, appProfileSwitcher{app: a}))

	// Registra ferramenta de busca no histórico de conversas
	a.toolRegistry.MustRegister(history.NewSearchConversations(a.msgRepo))
	a.toolRegistry.MustRegister(history.NewGetConversationInfo())
	a.toolRegistry.MustRegister(history.NewGetMessages())
	a.toolRegistry.MustRegister(workspaceTabsTool{a})
	a.toolRegistry.MustRegister(listConversationsTool{})
	a.toolRegistry.MustRegisterDiscoverableOptIn(deleteConversationsTool{a})
	a.toolRegistry.MustRegisterDiscoverableOptIn(history.RenameConversation{Rename: a.renameToolConversation})
	a.toolRegistry.MustRegisterDiscoverableOptIn(workspaceCloseTool{a})
	a.toolRegistry.MustRegisterDiscoverableOptIn(workspaceNewTabTool{a})

	// Registra ferramentas de gerenciamento de task lists
	tlMgr := &serviceTaskListManager{svc: a.taskSvc}
	a.toolRegistry.MustRegister(tasklisttool.NewUpdatePlan(tlMgr))
	a.toolRegistry.MustRegister(tasklisttool.NewTaskList(tlMgr))
	a.toolRegistry.MustRegister(tasklisttool.NewTask(tlMgr))
	a.toolRegistry.MustRegister(tasklisttool.NewTaskNote(tlMgr))
	a.toolRegistry.MustRegister(memorytool.New(a.memorySvc))

	// Jobs são opt-in para não inflar o payload padrão, mas descobríveis
	// na UI/catálogo para enabled_tools explícito.
	jobMgr := func() jobtool.Manager {
		if a.jobMgr == nil {
			return nil
		}
		return a.jobMgr
	}
	// The tool's network prompts follow its calling conversation or channel.
	repositoryInventory := func() *plugins.Inventory {
		i := a.pluginInventory.Load()
		if i == nil {
			return nil
		}
		return i.WithRemoteClient(func(ref string) *httpclient.Client {
			var guard httpclient.NetworkAuthorizer
			if netAuthorizer != nil {
				guard = netAuthorizer
			}
			client := plugins.RepositoryHTTPClient(a.credMgr, ref, guard)
			base := client.GetBaseClient()
			base.Transport = repositoryInvocationTransport{base.Transport}
			return client
		}, a.watchInvocationRepositorySession)
	}
	a.toolRegistry.MustRegisterDiscoverableOptIn(plugintool.NewRepository(repositoryInventory, a.capturePluginInvocation, a.confirmRepositoryTool))
	a.toolRegistry.MustRegisterDiscoverableOptIn(plugintool.NewBuilder(a.pluginInventory.Load, a.capturePluginInvocation))
	a.toolRegistry.MustRegisterDiscoverableOptIn(plugintool.New(repositoryInventory, a.capturePluginInvocation).WithManagement(a.askOperationAuthorization, a.notifyPluginSkillsChanged))
	a.toolRegistry.MustRegisterDiscoverableOptIn(jobtool.NewJobWithProvider(jobMgr))
	a.toolRegistry.MustRegisterDiscoverableOptIn(jobtool.NewPipelineWithProvider(jobMgr))
	a.toolRegistry.MustRegisterDiscoverableOptIn(mcpservertool.NewWithProvider(func() mcpservertool.Manager {
		if a.mcpMgr == nil {
			return nil
		}
		return a.mcpMgr
	}, a.approveMCPStdioConfig))

	// Sub-agentes (AEP-0068): opt-in para não inflar o payload padrão, mas
	// descobrível na UI/catálogo. O gate de profundidade é o próprio profile —
	// o sub-agente só pode criar novos sub-agentes se o profile dele habilitar
	// a tool `subagent` (EnabledTools / DisableTools). O Manager é criado mais
	// tarde no wiring (após o ChatController existir), então o provider é lazy.
	subagentRunner := func() subagenttool.Runner {
		if a.subagentMgr == nil {
			return nil
		}
		return a.subagentMgr
	}
	a.toolRegistry.MustRegisterDiscoverableOptIn(subagenttool.NewWithProvider(subagentRunner, profileAccess))

	// Registra ferramenta de deep links
	a.toolRegistry.MustRegister(deeplinktool.NewOpenDeepLink(&appDeepLinkEmitter{emitter: a.emitter}))

	logging.Infof(context.Background(), "app.app-tool-registry", "[Tools] Registry inicializado com %d ferramentas: %v", a.toolRegistry.Count(), a.toolRegistry.Names())
}

func (a *App) newNetworkAuthorizer(prompter *appNetworkPrompter) *nettrust.Authorizer {
	netAuthorizer := nettrust.NewAuthorizer(a.netTrustMgr, prompter)
	netAuthorizer.PersistenceFailed = a.authorizationPersistenceFailed
	return netAuthorizer
}

func (a *App) shellCommandPolicy(ctx context.Context) (*allowlist.Allowlist, error) {
	if err := a.allowlistMgr.EnsureDefaults(ctx); err != nil {
		return nil, err
	}
	inv, _ := invocationctx.Get(ctx)
	slug := inv.ProfileSlug
	if slug == "" {
		slug = a.profileManager.GetActiveSlug()
	}
	if slug == "" {
		return a.allowlistMgr.Get(ctx, "padrao")
	}
	profile, err := a.profileManager.GetForContext(ctx, slug)
	if err != nil {
		return nil, err
	}
	policy := profile.Chat.CommandAllowlist
	if policy == "" {
		policy = "padrao"
	}
	inv.ProfileSlug = slug
	ctx = invocationctx.With(ctx, inv)
	return a.allowlistMgr.Get(ctx, policy)
}

func repositoryDecision(change plugintool.RepositoryChange, choices questionnaire.AuthorizationActions) questionnaire.RequestPayload {
	title := questionnaire.Keyed("plugins.addRepo", "Adicionar loja")
	if change.Action == "remove" {
		title = questionnaire.Keyed("plugins.removeRepo", "Remover repositório")
	}
	payload := questionnaire.RequestPayload{Kind: questionnaire.KindDecision, Title: title, Body: change.Origin, Actions: choices.Actions(), AllowCancel: true}
	if change.Kind == "https" || change.Kind == "git" {
		format := strings.ToUpper(change.Kind)
		params := map[string]any{"format": format}
		if change.Authenticated {
			payload.Description = questionnaire.KeyedWith("plugins.repositoryUseCredential", params, format+" com a credencial da conta para este host e porta, inclusive nas atualizações.")
		} else {
			payload.Description = questionnaire.KeyedWith("plugins.repositoryAnonymous", params, format+" com acesso anônimo, inclusive nas atualizações.")
		}
	}
	return payload
}

func (a *App) confirmRepositoryTool(ctx context.Context, change plugintool.RepositoryChange) error {
	choices := questionnaire.AuthorizationActions{Scopes: []authorization.Scope{authorization.ScopeOnce}}
	payload := repositoryDecision(change, choices)
	answer, err := a.askOperationAuthorization(ctx, payload)
	if err != nil {
		return err
	}
	choice, err := choices.Parse(answer)
	if err != nil {
		return err
	}
	if choice.Effect != "allow" {
		return errors.New("alteração da loja recusada")
	}
	return ctx.Err()
}
