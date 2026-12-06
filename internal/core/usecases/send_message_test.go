package usecases_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"assistente/adapters/noop"
	"assistente/internal/agent"
	"assistente/internal/chat"
	"assistente/internal/configdir"
	"assistente/internal/core/ports"
	"assistente/internal/core/usecases"
	"assistente/internal/database"
	"assistente/internal/events"
	"assistente/internal/llm"
	"assistente/internal/mcp"
	"assistente/internal/profiles"
	"assistente/internal/providers"
	"assistente/internal/skills"
	"assistente/internal/speech"
	"assistente/internal/testutil/dbfixture"
	"assistente/internal/toolcatalog"
	"assistente/internal/toolinvocations"
	"assistente/internal/tools"
	"assistente/internal/tools/invocationctx"
)

// setupTestDB abre uma cópia privada do schema produtivo, sem repetir migrações por cenário.
func setupTestDB(t *testing.T) {
	t.Helper()
	cache := t.TempDir()
	t.Setenv("LOCALAPPDATA", cache)
	t.Setenv("XDG_CACHE_HOME", cache)
	dbfixture.Open(t)
	if err := database.DB().Create(&database.User{UUIDModel: database.UUIDModel{ID: "test-user"}, Username: "test-user"}).Error; err != nil {
		t.Fatal(err)
	}
}

// setupProfileDir prepara um HOME temporário isolado para o configdir resolver.
// Retorna o *profiles.Manager pronto, com EnsureDefaults() já chamado.
func setupProfileDir(t *testing.T) *profiles.Manager {
	t.Helper()
	tmp := t.TempDir()
	configdir.ResetForTests()
	t.Setenv("HOME", tmp)
	t.Setenv("USERPROFILE", tmp) // Windows: os.UserHomeDir() usa USERPROFILE
	t.Cleanup(configdir.ResetForTests)
	mgr := profiles.NewManager()
	_ = mgr.EnsureDefaults() // apenas cria o diretório base
	return mgr
}

// setupProfileWith cria e ativa um perfil com os dados fornecidos.
// Exige que o perfil passe em profiles.Validate() — use campos mínimos válidos.
func setupProfileWith(t *testing.T, mgr *profiles.Manager, p profiles.Profile) {
	t.Helper()
	slug, err := mgr.Create(&p)
	if err != nil {
		t.Fatalf("create profile: %v", err)
	}
	if err := mgr.SetActive(slug); err != nil {
		t.Fatalf("set active profile: %v", err)
	}
}

// minValidProfile retorna um perfil válido mínimo para os testes.
// temperature=0.7, maxTokens=4096, topP=1.0, responseTimeout=180.
func minValidProfile(name, llmProvider string) profiles.Profile {
	return profiles.Profile{
		Name: name,
		Chat: profiles.ChatConfig{
			LLMProvider:     llmProvider,
			Temperature:     testParameterPointer(float64(0.7)),
			MaxTokens:       testParameterPointer(int(4096)),
			TopP:            testParameterPointer(float64(1.0)),
			ResponseTimeout: 180,
		},
	}
}

// newTestUseCase cria um SendMessageUseCase com dependências mínimas para testes.
func newTestUseCase(t *testing.T, profileMgr *profiles.Manager) *usecases.SendMessageUseCase {
	t.Helper()
	return newTestUseCaseWithProviders(t, profileMgr)
}

func newTestUseCaseWithProviders(t *testing.T, profileMgr *profiles.Manager, providerConfigs ...*llm.ProviderConfig) *usecases.SendMessageUseCase {
	t.Helper()
	return newTestUseCaseWithRegistry(t, profileMgr, nil, providerConfigs...)
}

func newTestUseCaseWithRegistry(t *testing.T, profileMgr *profiles.Manager, registry *tools.Registry, providerConfigs ...*llm.ProviderConfig) *usecases.SendMessageUseCase {
	t.Helper()
	return newTestUseCaseWithSkills(t, profileMgr, registry, nil, providerConfigs...)
}

func newTestUseCaseWithSkills(t *testing.T, profileMgr *profiles.Manager, registry *tools.Registry, skillMgr chat.SkillRuntimeManager, providerConfigs ...*llm.ProviderConfig) *usecases.SendMessageUseCase {
	t.Helper()
	llmRegistry := llm.NewProviderRegistry()
	provSvc := providers.NewService(providers.ServiceConfig{
		Registry: llmRegistry,
		Store:    providers.NewDBStore(),
	})
	if len(providerConfigs) > 0 {
		ctx := database.WithUserID(context.Background(), "test-user")
		for _, provider := range providerConfigs {
			if err := llmRegistry.Register(provider); err != nil {
				t.Fatalf("register provider %s: %v", provider.ID, err)
			}
		}
		if err := providers.NewDBStore().Save(ctx, providerConfigs); err != nil {
			t.Fatalf("save providers: %v", err)
		}
	}
	speechSvc := speech.NewService(speech.ServiceConfig{
		Emitter:  events.NoopEmitter{},
		Registry: llmRegistry,
	})
	streamMgr := chat.NewStreamingManager(nil)
	serviceConfig := agent.ServiceConfig{Turns: database.NewChatTurnRepository(database.DB()), Timeline: chat.NewDBTimelineReader(database.DB()),
		Emitter: events.NoopEmitter{},
		MsgRepo: chat.NewDBMessageStore(),
	}
	if registry != nil {
		exec := tools.NewExecutor(registry, tools.DefaultExecutorConfig())
		serviceConfig.ToolExecutor = exec
		serviceConfig.ToolInvocations = toolinvocations.NewService(toolinvocations.NewDBRepository(database.DB()), exec)
	}
	agentSvc := agent.NewService(serviceConfig)
	interactor := chat.NewInteractor(chat.InteractorConfig{
		Emitter:     events.NoopEmitter{},
		Repo:        chat.NewDBMessageStore(),
		ConvRepo:    chat.NewDBConversationStore(),
		ProviderSvc: provSvc,
		ProfileMgr:  profileMgr,
		SkillMgr:    skillMgr,
	})

	return usecases.NewSendMessageUseCase(usecases.SendMessageConfig{
		ToolRegistry:   registry,
		ChatInteractor: interactor,
		ProviderSvc:    provSvc,
		StreamMgr:      streamMgr,
		SpeechSvc:      speechSvc,
		Emitter:        noop.EmitterAdapter{},
		AgentSvc:       agentSvc,
	})
}

func createRetryableUserMessage(t *testing.T, ctx context.Context) (conversationID string, userMessageID string) {
	t.Helper()
	conv, err := database.CreateConversationWithContext(ctx, "retry-conv", "")
	if err != nil {
		t.Fatalf("create conversation: %v", err)
	}
	userMsg, err := database.CreateMessageWithContext(ctx, database.MessageOptions{
		ConversationID: conv.ID,
		Role:           "user",
		Content:        "mensagem original",
		Source:         "wails",
	})
	if err != nil {
		t.Fatalf("create user message: %v", err)
	}
	return conv.ID, userMsg.ID
}

func newMediaTestUseCase(
	t *testing.T,
	profileMgr *profiles.Manager,
	transcribe chat.TranscribeFunc,
) (*usecases.SendMessageUseCase, *chat.StreamingManager) {
	return newMediaTestUseCaseWithEmitter(t, profileMgr, transcribe, noop.EmitterAdapter{})
}

func newMediaTestUseCaseWithEmitter(
	t *testing.T,
	profileMgr *profiles.Manager,
	transcribe chat.TranscribeFunc,
	emitter ports.Emitter,
	configure ...func(*usecases.SendMessageConfig),
) (*usecases.SendMessageUseCase, *chat.StreamingManager) {
	t.Helper()
	registry := llm.NewProviderRegistry()
	provider := &llm.ProviderConfig{
		ID:        "media-test",
		Name:      "Media Test",
		Type:      llm.ProviderOpenAI,
		APIFormat: llm.APIFormatOpenAI,
		BaseURL:   "http://127.0.0.1:1/v1",
	}
	if err := registry.Register(provider); err != nil {
		t.Fatal(err)
	}
	ctx := database.WithUserID(context.Background(), "test-user")
	if err := providers.NewDBStore().Save(ctx, []*llm.ProviderConfig{provider}); err != nil {
		t.Fatal(err)
	}
	providerSvc := providers.NewService(providers.ServiceConfig{Registry: registry, Store: providers.NewDBStore()})
	streamMgr := chat.NewStreamingManager(nil)
	interactor := chat.NewInteractor(chat.InteractorConfig{
		Emitter:     emitter,
		Repo:        chat.NewDBMessageStore(),
		ConvRepo:    chat.NewDBConversationStore(),
		ProviderSvc: providerSvc,
		ProfileMgr:  profileMgr,
	})
	agentSvc := agent.NewService(agent.ServiceConfig{Turns: database.NewChatTurnRepository(database.DB()), Timeline: chat.NewDBTimelineReader(database.DB()), Emitter: events.NoopEmitter{}, MsgRepo: chat.NewDBMessageStore()})
	cfg := usecases.SendMessageConfig{
		ChatInteractor: interactor,
		ProviderSvc:    providerSvc,
		StreamMgr:      streamMgr,
		SpeechSvc:      speech.NewService(speech.ServiceConfig{Emitter: events.NoopEmitter{}, Registry: registry}),
		Transcribe:     transcribe,
		Emitter:        emitter,
		AgentSvc:       agentSvc,
	}
	for _, apply := range configure {
		apply(&cfg)
	}
	return usecases.NewSendMessageUseCase(cfg), streamMgr
}

type mcpPreparationEmitter struct{ errors []ports.ErrorEvent }

func (e *mcpPreparationEmitter) Emit(name string, payload any) {
	if name == "chat:error" {
		e.errors = append(e.errors, payload.(ports.ErrorEvent))
	}
}

func TestSendMessageUseCase_MCPPreparationFailurePreservesMessage(t *testing.T) {
	testMCPPreparationFailure(t, false)
}

func TestSendMessageUseCase_MCPPreparationCancellationIsNotFailure(t *testing.T) {
	testMCPPreparationFailure(t, true)
}

func testMCPPreparationFailure(t *testing.T, cancelDuringPreparation bool) {
	t.Helper()
	setupTestDB(t)
	db := database.DB()
	if err := db.AutoMigrate(&database.MCPServer{}, &database.MCPServerLog{}, &database.ToolCatalog{}); err != nil {
		t.Fatal(err)
	}
	ctx := database.WithUserID(context.Background(), "test-user")
	registry := tools.NewRegistry()
	turnCtx, cancelTurn := context.WithCancel(ctx)
	defer cancelTurn()
	manager := mcp.NewManager(registry, nil, func(event string, _ any) {
		if cancelDuringPreparation && event == "mcp:server_connecting" {
			cancelTurn()
		}
	})
	defer manager.CloseAll()
	manager.SetAuthContextProvider(func() context.Context { return ctx })
	manager.SetRepository(mcp.NewDBRepository(db))
	catalog := toolcatalog.NewService(toolcatalog.NewDBRepository(db))
	manager.SetCatalog(catalog)
	// Invalid transport fails before starting a process or accessing the network.
	server := database.MCPServer{UserID: "test-user", Slug: "broken", Name: "Broken", Transport: "invalid", Enabled: true}
	if err := db.Create(&server).Error; err != nil {
		t.Fatal(err)
	}
	if err := manager.LoadConfigs(); err != nil {
		t.Fatal(err)
	}
	name := mcp.BuildToolName("broken", "search")
	if err := catalog.SyncMCPServerTools(ctx, "broken", server.ID, []toolcatalog.MCPToolDescriptor{{FullName: name, Name: "search"}}); err != nil {
		t.Fatal(err)
	}
	profileMgr := setupProfileDir(t)
	profile := minValidProfile("MCP preparation", "media-test")
	profile.Chat.EnabledTools = []string{name}
	setupProfileWith(t, profileMgr, profile)
	conv, err := database.CreateConversationWithContext(ctx, "mcp-preparation", "")
	if err != nil {
		t.Fatal(err)
	}
	emitter := &mcpPreparationEmitter{}
	uc, streamMgr := newMediaTestUseCaseWithEmitter(t, profileMgr, nil, emitter, func(cfg *usecases.SendMessageConfig) {
		cfg.ToolRegistry, cfg.MCPMgr = registry, manager
	})
	_, err = uc.Execute(usecases.SendMessageRequest{
		Ctx: turnCtx, ConversationID: conv.ID, UserContent: "use search", Source: "wails",
		Params: llm.ChatParams{SurfaceSessionKey: "session", SurfaceID: "tab", SurfaceType: "page"},
	})
	if cancelDuringPreparation {
		if !errors.Is(err, context.Canceled) || len(emitter.errors) != 0 {
			t.Fatalf("cancellation reported as failure: err=%v events=%+v", err, emitter.errors)
		}
	} else {
		if err == nil || len(emitter.errors) != 1 {
			t.Fatalf("expected explicit failure and event: err=%v events=%+v", err, emitter.errors)
		}
		event := emitter.errors[0]
		if event.ConversationID != conv.ID || event.Error != ports.ChatErrorMCPPreparation {
			t.Fatalf("incorrect chat error: %+v", event)
		}
		if event.SurfaceOrigin == nil || event.SurfaceOrigin.SurfaceID != "tab" || event.SurfaceOrigin.SessionKey != "session" {
			t.Fatalf("error lost its surface origin: %+v", event.SurfaceOrigin)
		}
	}
	var count int64
	if err := db.Model(&database.ChatMessage{}).Where("conversation_id = ? AND role = ?", conv.ID, "user").Count(&count).Error; err != nil || count != 1 {
		t.Fatalf("user message lost or duplicated: count=%d err=%v", count, err)
	}
	nextCtx, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	_, _, finish, err := streamMgr.Begin(nextCtx, conv.ID)
	if err != nil {
		t.Fatal(err)
	}
	finish()
}

type mediaEventEmitter struct {
	failed chan ports.MediaProcessingEvent
	events chan ports.MediaProcessingEvent
}

type preparationCancelEmitter struct {
	onReady func()
}

func (e *preparationCancelEmitter) Emit(name string, _ any) {
	if name == "chat:messages_ready" {
		e.onReady()
	}
}

func TestSendMessageUseCase_CancelaAntesDeIniciarStream(t *testing.T) {
	setupTestDB(t)
	ctx := database.WithUserID(context.Background(), "test-user")
	mgr := setupProfileDir(t)
	setupProfileWith(t, mgr, minValidProfile("Cancel preparation", "media-test"))
	conv, err := database.CreateConversationWithContext(ctx, "cancel-preparation", "")
	if err != nil {
		t.Fatal(err)
	}
	emitter := &preparationCancelEmitter{}
	uc, streamMgr := newMediaTestUseCaseWithEmitter(t, mgr, nil, emitter)
	ready := false
	emitter.onReady = func() {
		ready = true
		streamMgr.Cancel(conv.ID)
	}
	_, err = uc.Execute(usecases.SendMessageRequest{
		Ctx: ctx, ConversationID: conv.ID, UserContent: "cancelar na preparação", Source: "wails",
	})
	if !ready || !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelamento deve alcançar a preparação: ready=%v err=%v", ready, err)
	}
	// A saída síncrona não pode deixar a conversa bloqueada.
	nextCtx, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	_, _, finish, err := streamMgr.Begin(nextCtx, conv.ID)
	if err != nil {
		t.Fatal(err)
	}
	finish()
}

func (e mediaEventEmitter) Emit(name string, payload any) {
	event, ok := payload.(ports.MediaProcessingEvent)
	if name != "chat:media_processing" || !ok {
		return
	}
	if event.Status == "failed" && e.failed != nil {
		select {
		case e.failed <- event:
		default:
		}
	}
	if e.events != nil {
		select {
		case e.events <- event:
		default:
		}
	}
}

func TestSendMessageUseCase_STTAssincronoUnicoEPersistido(t *testing.T) {
	for _, scenario := range []string{"send", "retry_normalized", "retry_uppercase_media", "retry_data_uri", "retry_url_data_uri", "desktop_retry_channel", "channel_retry_desktop"} {
		retry := scenario != "send"
		t.Run(scenario, func(t *testing.T) {
			setupTestDB(t)
			sqlDB, err := database.DB().DB()
			if err != nil {
				t.Fatal(err)
			}
			sqlDB.SetMaxOpenConns(1)
			ctx, cancel := context.WithCancel(database.WithUserID(context.Background(), "test-user"))
			defer cancel()
			mgr := setupProfileDir(t)
			profile := minValidProfile("Media Async", "media-test")
			profile.Input = profiles.InputConfig{Enabled: true, STTProvider: "whisper_api", Language: "pt-BR"}
			setupProfileWith(t, mgr, profile)
			conv, err := database.CreateConversationWithContext(ctx, "media", "")
			if err != nil {
				t.Fatal(err)
			}
			media := `[{"name":"voz.webm","type":"audio/webm","data":"YXVkaW8=","size":5}]`
			actionSource, storedSource := "wails", "wails"
			switch scenario {
			case "desktop_retry_channel":
				storedSource = "channel"
			case "channel_retry_desktop":
				actionSource = "channel"
			}
			retryID := ""
			if retry {
				retryMedia := ""
				switch scenario {
				case "retry_uppercase_media":
					retryMedia = `[{"type":"Audio/WebM; codecs=opus","data":"YXVkaW8="}]`
				case "retry_data_uri":
					retryMedia = `[{"type":"audio/webm","data":"data:audio/webm;base64,YXVkaW8="}]`
				case "retry_url_data_uri":
					retryMedia = `[{"type":"audio/webm","url":"data:audio/webm;base64,YXVkaW8="}]`
				}
				message, err := database.CreateMessageWithContext(ctx, database.MessageOptions{ConversationID: conv.ID, Role: "user", Media: retryMedia, Audio: "YXVkaW8=", AudioMimeType: "audio/webm", AudioOrigin: database.AttachmentReceived, Source: storedSource})
				if err != nil {
					t.Fatal(err)
				}
				if retryMedia != "" {
					var slots int64
					if err := database.DB().Table("chat_message_attachments").Where("message_id=? AND purpose='audio'", message.ID).Count(&slots).Error; err != nil || slots != 0 {
						t.Fatalf("slot recebido redundante: %d %v", slots, err)
					}
				}
				retryID = message.ID
				media = ""
			}
			started := make(chan struct{}, 1)
			release := make(chan struct{})
			var calls atomic.Int32
			uc, _ := newMediaTestUseCase(t, mgr, func(ctx context.Context, audio, filename string) (string, error) {
				if mcp.AllowsInteractiveOAuth(ctx) != (actionSource == "wails") {
					t.Errorf("interactive consent changed during transcription for %s", scenario)
				}
				if audio != "YXVkaW8=" || filename != "audio.webm" {
					t.Errorf("áudio para STT: %q %q", audio, filename)
				}
				calls.Add(1)
				select {
				case started <- struct{}{}:
				default:
				}
				select {
				case <-release:
					return "transcrição persistida", nil
				case <-ctx.Done():
					return "", ctx.Err()
				}
			})

			type executeResult struct {
				id  string
				err error
			}
			result := make(chan executeResult, 1)
			finished := make(chan struct{})
			go func() {
				got, executeErr := uc.Execute(usecases.SendMessageRequest{
					Ctx:            ctx,
					ConversationID: conv.ID,
					UserMedia:      media,
					RetryMessageID: retryID,
					OnFinished:     func() { close(finished) },
					Source:         actionSource,
				})
				result <- executeResult{id: got, err: executeErr}
			}()
			select {
			case <-started:
			case <-time.After(time.Second):
				t.Fatal("Whisper não iniciou")
			}
			select {
			case got := <-result:
				if got.err != nil || got.id != conv.ID {
					t.Fatalf("envio assíncrono: id=%q err=%v", got.id, got.err)
				}
			case <-time.After(time.Second):
				t.Fatal("SendMessage bloqueou aguardando Whisper")
			}
			close(release)

			deadline := time.Now().Add(2 * time.Second)
			for time.Now().Before(deadline) {
				messages, loadErr := chat.NewDBMessageStore().GetMessages(ctx, conv.ID, nil)
				if loadErr == nil && len(messages) > 0 && messages[0].Content == "transcrição persistida" {
					cancel()
					select {
					case <-finished:
					case <-time.After(2 * time.Second):
						t.Fatal("execução não liberou seus recursos")
					}
					if calls.Load() != 1 {
						t.Fatalf("Whisper chamado %d vezes; esperado 1", calls.Load())
					}
					return
				}
				time.Sleep(10 * time.Millisecond)
			}
			t.Fatal("transcrição não foi persistida no histórico")
		})
	}
}

func TestSendMessageUseCase_CancelaSTTEmAndamento(t *testing.T) {
	setupTestDB(t)
	sqlDB, err := database.DB().DB()
	if err != nil {
		t.Fatal(err)
	}
	sqlDB.SetMaxOpenConns(1)
	ctx := database.WithUserID(context.Background(), "test-user")
	mgr := setupProfileDir(t)
	profile := minValidProfile("Media Cancel", "media-test")
	profile.Input = profiles.InputConfig{Enabled: true, STTProvider: "whisper_api", Language: "pt-BR"}
	setupProfileWith(t, mgr, profile)
	conv, err := database.CreateConversationWithContext(ctx, "media", "")
	if err != nil {
		t.Fatal(err)
	}
	started := make(chan struct{}, 1)
	cancelled := make(chan struct{}, 1)
	uc, streamMgr := newMediaTestUseCase(t, mgr, func(ctx context.Context, _, _ string) (string, error) {
		select {
		case started <- struct{}{}:
		default:
		}
		<-ctx.Done()
		select {
		case cancelled <- struct{}{}:
		default:
		}
		return "", ctx.Err()
	})
	if _, err := uc.Execute(usecases.SendMessageRequest{
		Ctx:            ctx,
		ConversationID: conv.ID,
		UserMedia:      `[{"name":"voz.ogg","type":"audio/ogg","data":"YXVkaW8=","size":5}]`,
		Source:         "wails",
	}); err != nil {
		t.Fatal(err)
	}
	select {
	case <-started:
	case <-time.After(time.Second):
		t.Fatal("Whisper não iniciou antes do cancelamento")
	}
	streamMgr.Cancel(conv.ID)
	select {
	case <-cancelled:
	case <-time.After(time.Second):
		t.Fatal("cancelamento não chegou ao Whisper")
	}
}

func TestSendMessageUseCase_CancelamentoAssincronoNaoViraFalha(t *testing.T) {
	setupTestDB(t)
	sqlDB, err := database.DB().DB()
	if err != nil {
		t.Fatal(err)
	}
	sqlDB.SetMaxOpenConns(1)
	ctx := database.WithUserID(context.Background(), "test-user")
	mgr := setupProfileDir(t)
	profile := minValidProfile("Media Cancel Async", "media-test")
	profile.Input = profiles.InputConfig{Enabled: true, STTProvider: "whisper_api", Language: "pt-BR"}
	setupProfileWith(t, mgr, profile)
	conv, err := database.CreateConversationWithContext(ctx, "media", "")
	if err != nil {
		t.Fatal(err)
	}
	started := make(chan struct{}, 1)
	mediaEvents := make(chan ports.MediaProcessingEvent, 4)
	uc, streamMgr := newMediaTestUseCaseWithEmitter(t, mgr, func(ctx context.Context, _, _ string) (string, error) {
		started <- struct{}{}
		<-ctx.Done()
		return "texto concluído durante cancelamento", nil
	}, mediaEventEmitter{events: mediaEvents})

	if _, err := uc.Execute(usecases.SendMessageRequest{
		Ctx:            ctx,
		ConversationID: conv.ID,
		UserMedia:      `[{"name":"voz.ogg","type":"audio/ogg","data":"YXVkaW8=","size":5}]`,
		Source:         "wails",
	}); err != nil {
		t.Fatal(err)
	}
	select {
	case <-started:
	case <-time.After(time.Second):
		t.Fatal("Whisper não iniciou antes do cancelamento")
	}
	streamMgr.Cancel(conv.ID)

	timeout := time.After(2 * time.Second)
	for {
		select {
		case event := <-mediaEvents:
			if event.Status == "failed" {
				t.Fatalf("cancelamento assíncrono emitido como falha: %+v", event)
			}
			if event.Status == "cancelled" {
				return
			}
		case <-timeout:
			t.Fatal("cancelamento assíncrono não foi emitido")
		}
	}
}

func TestSendMessageUseCase_RecuperaPanicNoSTTAssincrono(t *testing.T) {
	setupTestDB(t)
	sqlDB, err := database.DB().DB()
	if err != nil {
		t.Fatal(err)
	}
	sqlDB.SetMaxOpenConns(1)
	ctx := database.WithUserID(context.Background(), "test-user")
	mgr := setupProfileDir(t)
	profile := minValidProfile("Media Panic", "media-test")
	profile.Input = profiles.InputConfig{Enabled: true, STTProvider: "whisper_api", Language: "pt-BR"}
	setupProfileWith(t, mgr, profile)
	conv, err := database.CreateConversationWithContext(ctx, "media", "")
	if err != nil {
		t.Fatal(err)
	}
	failed := make(chan ports.MediaProcessingEvent, 1)
	uc, _ := newMediaTestUseCaseWithEmitter(t, mgr, func(context.Context, string, string) (string, error) {
		panic("falha inesperada no cliente STT")
	}, mediaEventEmitter{failed: failed})

	if _, err := uc.Execute(usecases.SendMessageRequest{
		Ctx:            ctx,
		ConversationID: conv.ID,
		UserMedia:      `[{"name":"voz.webm","type":"audio/webm","data":"YXVkaW8=","size":5}]`,
		Source:         "wails",
	}); err != nil {
		t.Fatal(err)
	}

	select {
	case event := <-failed:
		if event.ConversationID != conv.ID || event.Error != ports.ChatErrorInternal {
			t.Fatalf("evento de panic inválido: %+v", event)
		}
	case <-time.After(time.Second):
		t.Fatal("panic no STT não emitiu falha de processamento")
	}
}

// TestSendMessageUseCase_ReturnsErrorWhenNoLLMProviders verifica que o UC retorna
// erro síncrono quando não há nenhum provedor LLM cadastrado no banco.
// O check de Count()==0 é feito em PrepareContext antes da resolução de provider do perfil.
func TestSendMessageUseCase_ReturnsErrorWhenNoLLMProviders(t *testing.T) {
	setupTestDB(t) // banco vazio: 0 providers
	mgr := setupProfileDir(t)
	// GetActive() fallback -> DefaultProfile() com LLMProvider="$default", válido
	uc := newTestUseCase(t, mgr)

	// ConversationID pode ser qualquer valor pois Count==0 falha antes do check de conv.
	// Ctx precisa carregar userID por causa do fail-closed em Execute (B14 / AEP-0052).
	ctx := database.WithUserID(context.Background(), "test-user")
	_, err := uc.Execute(usecases.SendMessageRequest{
		Ctx:            ctx,
		ConversationID: "1",
		UserContent:    "hello",
		Source:         "test",
	})

	if err == nil {
		t.Fatal("expected error when no LLM providers in DB, got nil")
	}
	if !strings.Contains(err.Error(), "provedor LLM") {
		t.Errorf("unexpected error message: %q", err.Error())
	}
}

// TestSendMessageUseCase_RejectsUnauthenticatedContext garante o fail-closed
// de B14: ctx sem userID retorna ErrUserScopeRequired antes de qualquer
// query no banco/registry.
func TestSendMessageUseCase_RejectsUnauthenticatedContext(t *testing.T) {
	setupTestDB(t)
	mgr := setupProfileDir(t)
	uc := newTestUseCase(t, mgr)

	_, err := uc.Execute(usecases.SendMessageRequest{
		Ctx:            context.Background(),
		ConversationID: "1",
		UserContent:    "hello",
		Source:         "test",
	})
	if err == nil {
		t.Fatal("ctx sem userID deveria falhar")
	}
	if !errors.Is(err, database.ErrUserScopeRequired) {
		t.Errorf("esperava ErrUserScopeRequired, recebeu: %v", err)
	}
}

func TestSendMessageUseCase_RejectsAssistantPrefillWithoutRetryMessage(t *testing.T) {
	setupTestDB(t)
	mgr := setupProfileDir(t)
	uc := newTestUseCase(t, mgr)

	ctx := database.WithUserID(context.Background(), "test-user")
	_, err := uc.Execute(usecases.SendMessageRequest{
		Ctx:            ctx,
		ConversationID: "1",
		UserContent:    "hello",
		Source:         "test",
		Params:         llm.ChatParams{AllowAssistantPrefill: true},
	})
	if err == nil {
		t.Fatal("expected AllowAssistantPrefill without RetryMessageID to fail")
	}
	if !strings.Contains(err.Error(), "RetryMessage") {
		t.Fatalf("expected RetryMessage error, got %q", err.Error())
	}
}

func TestSendMessageUseCase_RejectsAssistantPrefillWhenProfileDisablesContinue(t *testing.T) {
	setupTestDB(t)
	ctx := database.WithUserID(context.Background(), "test-user")
	mgr := setupProfileDir(t)
	profile := minValidProfile("Continue Disabled", "openai-real")
	disabled := false
	profile.Chat.StreamingRecoveryShowContinue = &disabled
	setupProfileWith(t, mgr, profile)
	uc := newTestUseCaseWithProviders(t, mgr, &llm.ProviderConfig{
		ID:        "openai-real",
		Name:      "OpenAI Real",
		Type:      llm.ProviderOpenAI,
		APIFormat: llm.APIFormatOpenAIResponses,
		BaseURL:   "https://api.openai.com/v1",
	})
	conversationID, userMessageID := createRetryableUserMessage(t, ctx)

	_, err := uc.Execute(usecases.SendMessageRequest{
		Ctx:            ctx,
		ConversationID: conversationID,
		RetryMessageID: userMessageID,
		Source:         "test",
		Params:         llm.ChatParams{AllowAssistantPrefill: true},
	})
	if err == nil {
		t.Fatal("expected disabled continue profile to fail")
	}
	if !strings.Contains(err.Error(), "desabilitada") {
		t.Fatalf("expected disabled continue error, got %q", err.Error())
	}
}

// TestSendMessageUseCase_FallsBackToUserMessageWhenProviderUnsupported cobre o
// caminho (b) do Issue #124: o provider/modelo NÃO suporta assistant prefill mas
// a continuação está habilitada no perfil. Em vez de falhar, o UC deve recorrer
// ao fallback por mensagem de usuário e prosseguir o streaming (sem erro síncrono).
func TestSendMessageUseCase_FallsBackToUserMessageWhenProviderUnsupported(t *testing.T) {
	setupTestDB(t)
	ctx := database.WithUserID(context.Background(), "test-user")
	mgr := setupProfileDir(t)
	profile := minValidProfile("Unsupported Prefill Provider", "openai-compatible")
	disabled := false
	profile.Chat.StreamingRecoveryEnabled = &disabled
	setupProfileWith(t, mgr, profile)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Erro estruturado explicitamente terminal: o teste cobre fallback de
		// prefill, não heurísticas de retry sobre a URL/porta aleatória do servidor.
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("x-should-retry", "false")
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte(`{"error":{"message":"temperature value is outside the allowed range","type":"invalid_request_error","param":"temperature","code":"unsupported_value"}}`))
	}))
	t.Cleanup(server.Close)
	uc := newTestUseCaseWithProviders(t, mgr, &llm.ProviderConfig{
		ID:        "openai-compatible",
		Name:      "OpenAI Compatible",
		Type:      llm.ProviderOpenAI,
		APIFormat: llm.APIFormatOpenAI,
		// Resposta controlada, sem depender de porta fechada ou backoff de rede.
		BaseURL: server.URL + "/v1",
	})
	conversationID, userMessageID := createRetryableUserMessage(t, ctx)
	if _, err := database.CreateMessageWithContext(ctx, database.MessageOptions{ConversationID: conversationID, TurnID: &userMessageID, Role: "assistant", Content: "resposta parcial"}); err != nil {
		t.Fatal(err)
	}
	finished := make(chan struct{})

	gotConversationID, err := uc.Execute(usecases.SendMessageRequest{
		Ctx:            ctx,
		ConversationID: conversationID,
		RetryMessageID: userMessageID,
		Source:         "test",
		Params:         llm.ChatParams{AllowAssistantPrefill: true},
		OnFinished:     func() { close(finished) },
	})
	if err != nil {
		t.Fatalf("expected fallback to user message (no sync error), got %v", err)
	}
	if gotConversationID != conversationID {
		t.Fatalf("expected conversationID %q, got %q", conversationID, gotConversationID)
	}
	select {
	case <-finished:
	case <-time.After(10 * time.Second):
		t.Fatal("execução não terminou")
	}
	turn, err := database.NewChatTurnRepository(database.DB()).Get(ctx, conversationID, userMessageID)
	if err != nil || turn.State != database.TurnFailed || turn.ActiveExecutionID != nil {
		t.Fatalf("terminal não persistido: %+v %v", turn, err)
	}
}

// TestSendMessageUseCase_RejectsAssistantPrefillWhenContinueDisabledEvenIfUnsupported
// cobre o caminho (c): mesmo com provider sem suporte a prefill, se o perfil
// desabilita a continuação manual o backend deve falhar fechado (sem fallback).
func TestSendMessageUseCase_RejectsAssistantPrefillWhenContinueDisabledEvenIfUnsupported(t *testing.T) {
	setupTestDB(t)
	ctx := database.WithUserID(context.Background(), "test-user")
	mgr := setupProfileDir(t)
	profile := minValidProfile("Continue Disabled Unsupported", "openai-compatible")
	disabled := false
	profile.Chat.StreamingRecoveryShowContinue = &disabled
	setupProfileWith(t, mgr, profile)
	uc := newTestUseCaseWithProviders(t, mgr, &llm.ProviderConfig{
		ID:        "openai-compatible",
		Name:      "OpenAI Compatible",
		Type:      llm.ProviderOpenAI,
		APIFormat: llm.APIFormatOpenAI,
		BaseURL:   "https://example.com/v1",
	})
	conversationID, userMessageID := createRetryableUserMessage(t, ctx)

	_, err := uc.Execute(usecases.SendMessageRequest{
		Ctx:            ctx,
		ConversationID: conversationID,
		RetryMessageID: userMessageID,
		Source:         "test",
		Params:         llm.ChatParams{AllowAssistantPrefill: true},
	})
	if err == nil {
		t.Fatal("expected disabled continue profile to fail even when prefill unsupported")
	}
	if !strings.Contains(err.Error(), "desabilitada") {
		t.Fatalf("expected disabled continue error, got %q", err.Error())
	}
}

// TestSendMessageUseCase_ReturnsErrorWhenProviderNotFound verifica que o UC retorna
// erro quando o provedor referenciado no perfil não existe no registry.
func TestSendMessageUseCase_ReturnsErrorWhenProviderNotFound(t *testing.T) {
	setupTestDB(t)
	ctx := database.WithUserID(context.Background(), "test-user")

	// Insere um provider no DB para que Count() > 0 e PrepareContext passe o check inicial.
	store := providers.NewDBStore()
	if err := store.Save(ctx, []*llm.ProviderConfig{{
		ID:      "dummy",
		Name:    "Dummy",
		Type:    "openai",
		BaseURL: "http://localhost",
	}}); err != nil {
		t.Fatalf("save dummy provider: %v", err)
	}

	mgr := setupProfileDir(t)
	// Perfil aponta para "nonexistent" — diferente do "dummy" no BD.
	setupProfileWith(t, mgr, minValidProfile("Test Provider", "nonexistent"))

	conv, err := database.CreateConversationWithContext(ctx, "test-conv", "")
	if err != nil {
		t.Fatalf("create conversation: %v", err)
	}

	uc := newTestUseCase(t, mgr)
	_, err = uc.Execute(usecases.SendMessageRequest{
		Ctx:            ctx,
		ConversationID: conv.ID,
		UserContent:    "hello",
		Source:         "test",
		Params:         llm.ChatParams{Model: "gpt-4o"},
	})

	if err == nil {
		t.Fatal("expected error when provider not found, got nil")
	}
	if !strings.Contains(err.Error(), "nonexistent") {
		t.Errorf("expected error to mention provider ID, got: %q", err.Error())
	}
}

func TestSendMessageUseCase_RetryExistingUserMessageDoesNotDuplicateUserRow(t *testing.T) {
	setupTestDB(t)
	ctx := database.WithUserID(context.Background(), "test-user")

	store := providers.NewDBStore()
	if err := store.Save(ctx, []*llm.ProviderConfig{{
		ID:      "dummy",
		Name:    "Dummy",
		Type:    "openai",
		BaseURL: "http://localhost",
	}}); err != nil {
		t.Fatalf("save dummy provider: %v", err)
	}

	mgr := setupProfileDir(t)
	setupProfileWith(t, mgr, minValidProfile("Retry Existing Message", "nonexistent"))

	conv, err := database.CreateConversationWithContext(ctx, "retry-conv", "")
	if err != nil {
		t.Fatalf("create conversation: %v", err)
	}
	userMsg, err := database.CreateMessageWithContext(ctx, database.MessageOptions{
		ConversationID: conv.ID,
		Role:           "user",
		Content:        "mensagem original",
		Source:         "wails",
	})
	if err != nil {
		t.Fatalf("create user message: %v", err)
	}

	uc := newTestUseCase(t, mgr)
	_, err = uc.Execute(usecases.SendMessageRequest{
		Ctx:            ctx,
		ConversationID: conv.ID,
		RetryMessageID: userMsg.ID,
		Source:         "wails",
		Params:         llm.ChatParams{Model: "gpt-4o"},
	})
	if err == nil {
		t.Fatal("expected error when provider not found during retry, got nil")
	}

	var count int64
	if err := database.DB().Model(&database.ChatMessage{}).Where("conversation_id = ?", conv.ID).Count(&count).Error; err != nil {
		t.Fatalf("count messages: %v", err)
	}
	if count != 1 {
		t.Fatalf("retry should not duplicate user messages, got %d rows", count)
	}
}

func testParameterPointer[T any](value T) *T { return &value }

func TestSendMessageRejectsPendingTurnMigrationBeforeWriting(t *testing.T) {
	setupTestDB(t)
	ctx := database.WithUserID(context.Background(), "test-user")
	mgr := setupProfileDir(t)
	uc := newTestUseCase(t, mgr)
	conv, err := database.CreateConversationWithContext(ctx, "upgrade", "")
	if err != nil {
		t.Fatal(err)
	}
	if err := database.DB().Exec("DELETE FROM schema_migrations WHERE version = 41").Error; err != nil {
		t.Fatal(err)
	}
	_, err = uc.Execute(usecases.SendMessageRequest{Ctx: ctx, ConversationID: conv.ID, UserContent: "não salvar ainda", Source: "test"})
	if !errors.Is(err, database.ErrChatTurnMigrationPending) {
		t.Fatalf("erro=%v", err)
	}
	var count int64
	if err := database.DB().Model(&database.ChatMessage{}).Where("conversation_id = ?", conv.ID).Count(&count).Error; err != nil {
		t.Fatal(err)
	}
	if count != 0 {
		t.Fatalf("gravou %d mensagens antes da migração", count)
	}
}

func TestSendMessageUseCase_RetryNormalizedAudioWithoutServerSTT(t *testing.T) {
	for _, stt := range []string{"", "webspeech"} {
		t.Run("provider_"+stt, func(t *testing.T) {
			setupTestDB(t)
			ctx, cancel := context.WithCancel(database.WithUserID(context.Background(), "test-user"))
			defer cancel()
			mgr := setupProfileDir(t)
			profile := minValidProfile("Retry sem STT", "media-test")
			profile.Input = profiles.InputConfig{Enabled: true, STTProvider: stt, Language: "pt-BR"}
			setupProfileWith(t, mgr, profile)
			conv, err := database.CreateConversationWithContext(ctx, "retry", "")
			if err != nil {
				t.Fatal(err)
			}
			message, err := database.CreateMessageWithContext(ctx, database.MessageOptions{ConversationID: conv.ID, Role: "user", Audio: "YXVkaW8=", AudioMimeType: "audio/wav", AudioOrigin: database.AttachmentReceived, Source: "telegram"})
			if err != nil {
				t.Fatal(err)
			}
			var calls atomic.Int32
			uc, _ := newMediaTestUseCase(t, mgr, func(context.Context, string, string) (string, error) { calls.Add(1); return "unexpected", nil })
			finished := make(chan struct{})
			_, err = uc.Execute(usecases.SendMessageRequest{Ctx: ctx, ConversationID: conv.ID, RetryMessageID: message.ID, Source: "telegram", OnFinished: func() { close(finished) }})
			if err != nil {
				t.Fatal(err)
			}
			stored, err := database.GetMessageWithContext(ctx, message.ID)
			if err != nil || stored.Content != chat.AudioSTTNotConfiguredFallback("pt-BR") {
				t.Fatalf("aviso não persistido: %+v %v", stored, err)
			}
			cancel()
			select {
			case <-finished:
			case <-time.After(2 * time.Second):
				t.Fatal("execução não terminou")
			}
			if calls.Load() != 0 {
				t.Fatal("transcritor sem configuração foi chamado")
			}
		})
	}
}

func TestSendMessageUseCase_RetryImageWithoutServerSTTPreservesEmptyText(t *testing.T) {
	for _, stt := range []string{"", "webspeech"} {
		t.Run("provider_"+stt, func(t *testing.T) {
			setupTestDB(t)
			ctx, cancel := context.WithCancel(database.WithUserID(context.Background(), "test-user"))
			defer cancel()
			mgr := setupProfileDir(t)
			profile := minValidProfile("Retry sem STT", "media-test")
			profile.Input = profiles.InputConfig{Enabled: true, STTProvider: stt, Language: "pt-BR"}
			setupProfileWith(t, mgr, profile)
			conv, err := database.CreateConversationWithContext(ctx, "retry", "")
			if err != nil {
				t.Fatal(err)
			}
			message, err := database.CreateMessageWithContext(ctx, database.MessageOptions{ConversationID: conv.ID, Role: "user", Media: `[{"type":"image/png","data":"aW1hZ2U="}]`, Source: "telegram"})
			if err != nil {
				t.Fatal(err)
			}
			var calls atomic.Int32
			uc, _ := newMediaTestUseCase(t, mgr, func(context.Context, string, string) (string, error) { calls.Add(1); return "unexpected", nil })
			finished := make(chan struct{})
			_, err = uc.Execute(usecases.SendMessageRequest{Ctx: ctx, ConversationID: conv.ID, RetryMessageID: message.ID, Source: "telegram", OnFinished: func() { close(finished) }})
			if err != nil {
				t.Fatal(err)
			}
			stored, err := database.GetMessageWithContext(ctx, message.ID)
			if err != nil {
				t.Fatal(err)
			}
			hydrated := []database.ChatMessage{*stored}
			if err := database.LoadMessageMedia(ctx, database.DB(), hydrated); err != nil {
				t.Fatal(err)
			}
			var beforeMedia, afterMedia any
			if err := json.Unmarshal([]byte(message.Media), &beforeMedia); err != nil {
				t.Fatal(err)
			}
			if err := json.Unmarshal([]byte(hydrated[0].Media), &afterMedia); err != nil {
				t.Fatal(err)
			}
			if stored.Content != "" || !reflect.DeepEqual(beforeMedia, afterMedia) {
				t.Fatalf("imagem alterada pelo aviso de áudio: %+v %v", stored, err)
			}
			cancel()
			select {
			case <-finished:
			case <-time.After(2 * time.Second):
				t.Fatal("execução não terminou")
			}
			if calls.Load() != 0 {
				t.Fatal("transcritor sem configuração foi chamado")
			}
		})
	}
}

func TestSendMessageContinuesToolOnlyRestartFromSavedResult(t *testing.T) {
	testContinueFromSavedResult(t, "restart", "perfil")
}

func TestSendMessageContinuesAfterOutputLimit(t *testing.T) {
	for _, origin := range []string{"perfil", "skill", "subagent", "load_skill", "filho-reiniciado"} {
		t.Run(origin, func(t *testing.T) { testContinueFromSavedResult(t, "output_limit", origin) })
	}
}

func testContinueFromSavedResult(t *testing.T, reason, origin string) {
	setupTestDB(t)
	ctx := database.WithUserID(t.Context(), "test-user")
	mgr := setupProfileDir(t)
	profile := minValidProfile("Retomada", "resume-chat")
	registry := tools.NewRegistry()
	registry.MustRegister(&countedAgentTool{name: "write_file"})
	registry.MustRegister(&countedAgentTool{name: "read_file"})
	profile.Chat.EnabledTools = []string{"write_file", "read_file"}
	setupProfileWith(t, mgr, profile)
	var received atomic.Bool
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var request struct {
			Messages []llm.Message
			Tools    []llm.ToolDefinition
		}
		if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
			t.Error(err)
		}
		if origin == "filho-reiniciado" && len(request.Tools) > 0 {
			t.Errorf("escopo ampliado após reinício: %v", request.Tools)
		}
		canWrite := false
		for _, tool := range request.Tools {
			if tool.Function.Name == "write_file" {
				canWrite = true
			}
		}
		if canWrite != (reason == "output_limit" && origin == "perfil") {
			t.Errorf("write_file oferecida=%v, causa=%s, origem=%s", canWrite, reason, origin)
		}
		for _, msg := range request.Messages {
			if msg.Role == "user" && strings.Contains(msg.GetContentAsString(), "resultado-gravado-123") && (reason != "output_limit" || origin == "filho-reiniciado" || strings.Contains(msg.GetContentAsString(), "progresso-anterior-123")) {
				received.Store(true)
			}
		}
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = w.Write([]byte("data: {\"choices\":[{\"delta\":{\"content\":\"Confirmado\"},\"finish_reason\":\"stop\"}]}\n\ndata: [DONE]\n\n"))
	}))
	defer server.Close()
	uc := newTestUseCaseWithRegistry(t, mgr, registry, &llm.ProviderConfig{ID: "resume-chat", Name: "Resume", Type: llm.ProviderOpenAI, APIFormat: llm.APIFormatOpenAI, BaseURL: server.URL + "/v1"})
	conv, turn := createRetryableUserMessage(t, ctx)
	db := database.DB()
	if origin == "subagent" || origin == "filho-reiniciado" {
		if err := db.Model(&database.ChatMessage{}).Where("id=?", turn).Update("source", "subagent").Error; err != nil {
			t.Fatal(err)
		}
	}
	if origin == "skill" {
		if err := db.Model(&database.ChatMessage{}).Where("id=?", turn).Update("content", "/skill-anterior pedido").Error; err != nil {
			t.Fatal(err)
		}
	}
	repo := database.NewChatTurnRepository(db)
	first, err := repo.Begin(ctx, conv, turn, "", database.TurnModeNew)
	if err != nil {
		t.Fatal(err)
	}
	responseID, err := repo.EnsureResponse(ctx, conv, turn, first.ExecutionID)
	if err != nil {
		t.Fatal(err)
	}
	if reason == "output_limit" {
		if _, err := repo.SaveIntermediate(ctx, first.ExecutionID, responseID, database.MessageOptions{ConversationID: conv, TurnID: &turn, ChatExecutionID: &first.ExecutionID, Role: "assistant", Content: "progresso-anterior-123"}); err != nil {
			t.Fatal(err)
		}
	}
	catalog := database.ToolCatalog{Name: "record_restart_test", DisplayName: "Teste", Origin: "builtin"}
	if origin == "load_skill" {
		catalog.Name = "load_skill"
	}
	if err := db.Create(&catalog).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Table("tool_invocations").Create(map[string]any{
		"id": "inv-restart", "user_id": "test-user", "tool_catalog_id": catalog.ID, "origin_type": "chat", "origin_id": turn,
		"conversation_id": conv, "turn_id": turn, "chat_execution_id": first.ExecutionID, "status": "succeeded", "queued_at": time.Now(),
		"result_availability": "available", "output": `{"content":"resultado-gravado-123"}`,
	}).Error; err != nil {
		t.Fatal(err)
	}
	if err := repo.Finish(ctx, conv, turn, first.ExecutionID, database.TurnInterrupted, reason); err != nil {
		t.Fatal(err)
	}
	if origin == "filho-reiniciado" {
		continued, err := repo.Begin(ctx, conv, turn, "", database.TurnModeContinue)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := repo.EnsureResponse(ctx, conv, turn, continued.ExecutionID); err != nil {
			t.Fatal(err)
		}
		if err := repo.Finish(ctx, conv, turn, continued.ExecutionID, database.TurnInterrupted, "restart"); err != nil {
			t.Fatal(err)
		}
	}
	done := make(chan struct{})
	_, err = uc.Execute(usecases.SendMessageRequest{Ctx: ctx, ConversationID: conv, RetryMessageID: turn, Params: llm.ChatParams{AllowAssistantPrefill: true}, OnFinished: func() { close(done) }})
	if err != nil {
		t.Fatal(err)
	}
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("retomada não encerrou")
	}
	if !received.Load() {
		t.Fatal("resultado persistido ausente no request ao provedor")
	}
}

func TestEntregaDescartaWorkspaceESkillDaOrigem(t *testing.T) {
	ctx := database.WithUserID(t.Context(), "dono")
	ctx = invocationctx.WithVerifiedWorkspaceID(invocationctx.WithWorkspace(ctx, "raiz-anterior"), "workspace-anterior")
	ctx = tools.WithExecutionContext(ctx, tools.ExecutionContext{InvokedSkillSlug: "skill-anterior", AllowedTools: []string{"read_file"}})
	sentinel := errors.New("fim do teste")
	_, err := usecases.DeliverSubagentResult(func(req usecases.SendMessageRequest) (string, error) {
		root, scoped := invocationctx.Workspace(req.Ctx)
		scope, _ := tools.GetExecutionContext(req.Ctx)
		owner, _ := database.UserIDFromContext(req.Ctx)
		if !scoped || root != "" || invocationctx.VerifiedWorkspaceID(req.Ctx) != "" || scope.InvokedSkillSlug != "" || len(scope.AllowedTools) != 0 || owner != "dono" {
			t.Fatal("entrega não isolou o contexto da origem ou perdeu o dono")
		}
		return "", sentinel
	}, ctx, "conversa", func(context.Context) (usecases.DelegatedBatch, error) {
		t.Fatal("preparação inesperada")
		return usecases.DelegatedBatch{}, nil
	})
	if !errors.Is(err, sentinel) {
		t.Fatal(err)
	}
}

func TestResultadoDelegadoContinuaUltimaResposta(t *testing.T) {
	for _, tc := range []struct {
		name            string
		semBase, nested bool
	}{{"resposta existente", false, false}, {"falha antes do placeholder", true, false}, {"sub-conversa com ferramentas restritas", false, true}, {"interrupção antes do placeholder", true, false}, {"provedor falha após admissão", false, false}, {"skill com shell", false, false}} {
		t.Run(tc.name, func(t *testing.T) {
			setupTestDB(t)
			ctx := database.WithUserID(t.Context(), "test-user")
			mgr := setupProfileDir(t)
			profile := minValidProfile("Turno", "resume-chat")
			registry := tools.NewRegistry()
			registry.MustRegister(&countedAgentTool{name: "read_file"})
			profile.Chat.EnabledTools = []string{"read_file"}
			var skillMgr chat.SkillRuntimeManager
			prompt := "considere só o segundo"
			if tc.name == "skill com shell" {
				m := skills.NewManager()
				slug, err := m.Create(&skills.SkillMetadata{Name: "ajudante-de-teste", Version: "1.0.0", Description: "Teste da retomada", Tools: &skills.ToolPermissions{BashCommands: &skills.BashCommands{Allowed: []string{"go version"}}}}, "instrução privada da skill\n!`go version`")
				if err != nil {
					t.Fatal(err)
				}
				skillMgr = m
				// A primeira skill habilitada é a base; a segunda é invocada pela barra.
				profile.Chat.EnabledSkills = []string{"base-de-teste", slug}
				if _, err := m.Create(&skills.SkillMetadata{Name: "base-de-teste", Version: "1.0.0", Description: "Base do teste"}, "base"); err != nil {
					t.Fatal(err)
				}
				prompt = "/" + slug
			}
			setupProfileWith(t, mgr, profile)
			const notice = "resultado-filho-458"
			var received atomic.Bool
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var request struct {
					Messages []llm.Message
					Tools    []struct{ Function struct{ Name string } }
				}
				if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
					t.Error(err)
				}
				if tc.name == "skill com shell" {
					var history strings.Builder
					for _, message := range request.Messages {
						history.WriteString(message.GetContentAsString())
					}
					if !strings.Contains(history.String(), prompt) || strings.Contains(history.String(), "instrução privada da skill") {
						t.Error("pergunta histórica ausente ou skill reativada")
					}
				}
				if tc.name == "provedor falha após admissão" {
					http.Error(w, "pedido inválido", http.StatusBadRequest)
					return
				}
				if len(request.Tools) != 0 {
					t.Errorf("sub-conversa=%t, ferramentas=%+v", tc.nested, request.Tools)
				}
				if len(request.Messages) > 0 && strings.HasSuffix(request.Messages[len(request.Messages)-1].GetContentAsString(), notice) {
					if !tc.semBase && !strings.Contains(request.Messages[len(request.Messages)-1].GetContentAsString(), "sem repetir o que já foi escrito e sem reintroduções:\n\nresposta atual") {
						t.Error("continuação sem instrução e sem o texto anterior")
					}
					received.Store(true)
				}
				w.Header().Set("Content-Type", "text/event-stream")
				_, _ = w.Write([]byte("data: {\"choices\":[{\"delta\":{\"content\":\" complemento\"},\"finish_reason\":\"stop\"}]}\n\ndata: [DONE]\n\n"))
			}))
			defer server.Close()
			uc := newTestUseCaseWithSkills(t, mgr, registry, skillMgr, &llm.ProviderConfig{ID: "resume-chat", Name: "Resume", Type: llm.ProviderOpenAI, APIFormat: llm.APIFormatOpenAI, BaseURL: server.URL + "/v1"})
			conv, original := createRetryableUserMessage(t, ctx)
			if tc.nested {
				if err := database.DB().Model(&database.Conversation{}).Where("id = ?", conv).Update("kind", "subagent").Error; err != nil {
					t.Fatal(err)
				}
			}
			repo := database.NewChatTurnRepository(database.DB())
			finish := func(turn, text string) string {
				run, err := repo.Begin(ctx, conv, turn, "", database.TurnModeNew)
				if err != nil {
					t.Fatal(err)
				}
				id, err := repo.EnsureResponse(ctx, conv, turn, run.ExecutionID)
				if err != nil {
					t.Fatal(err)
				}
				err = repo.FinishResponse(ctx, conv, turn, run.ExecutionID, database.TurnCompleted, "completed", id, &database.MessageOptions{Content: text})
				if err != nil {
					t.Fatal(err)
				}
				return id
			}
			frozen := finish(original, "resposta congelada")
			latest, err := database.CreateMessageWithContext(ctx, database.MessageOptions{ConversationID: conv, Role: "user", Content: prompt})
			if err != nil {
				t.Fatal(err)
			}
			want := "resposta atual complemento"
			if tc.semBase {
				a, err := repo.Begin(ctx, conv, latest.ID, "", database.TurnModeNew)
				if err != nil {
					t.Fatal(err)
				}
				state, reason := database.TurnFailed, "internal_error"
				if strings.HasPrefix(tc.name, "interrupção") {
					state, reason = database.TurnInterrupted, "cancelled"
				}
				if err := repo.Finish(ctx, conv, latest.ID, a.ExecutionID, state, reason); err != nil {
					t.Fatal(err)
				}
				want = " complemento"
			} else {
				finish(latest.ID, "resposta atual")
			}
			runs := []database.SubAgentRun{
				{UserID: "test-user", ParentConversationID: conv, ChildConversationID: conv, Status: database.SubAgentRunStatusSucceeded, Background: true, DeliveryTracked: true},
				{UserID: "test-user", ParentConversationID: conv, ChildConversationID: conv, Status: database.SubAgentRunStatusSucceeded, Background: true, DeliveryTracked: true},
			}
			for i := range runs {
				if err := database.DB().Create(&runs[i]).Error; err != nil {
					t.Fatal(err)
				}
			}
			load := func(ctx context.Context) (usecases.DelegatedBatch, error) {
				found, err := database.PendingSubagentBatch(ctx, database.DB(), conv, runs[0].ID)
				if err != nil || len(found) == 0 {
					return usecases.DelegatedBatch{}, err
				}
				if len(found) != 2 {
					t.Fatalf("lote com %d filhos", len(found))
				}
				return usecases.DelegatedBatch{Notice: notice, RunIDs: []string{found[0].ID, found[1].ID}}, nil
			}
			_, err = usecases.DeliverSubagentResult(uc.Execute, ctx, conv, load)
			if tc.name == "provedor falha após admissão" {
				if err == nil || !strings.Contains(err.Error(), "tentativa de entrega terminou") {
					t.Fatalf("falha definitiva não observada: %v", err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if !received.Load() {
				t.Fatal("resultado ausente no pedido ao modelo")
			}
			// Simula o próximo worker/restart usando o mesmo banco, sem informação em memória.
			received.Store(false)
			id, err := usecases.DeliverSubagentResult(uc.Execute, ctx, conv, load)
			if err != nil || id != "" || received.Load() {
				t.Fatalf("reentrega após commit: id=%q chamada=%t erro=%v", id, received.Load(), err)
			}
			current, err := repo.Get(ctx, conv, latest.ID)
			if err != nil || current.ResponseMessageID == nil {
				t.Fatalf("turno atual: %+v %v", current, err)
			}
			msg, err := database.GetMessageWithContext(ctx, *current.ResponseMessageID)
			if err != nil || msg.Content != want {
				t.Fatalf("resposta atual=%+v erro=%v", msg, err)
			}
			previous, err := repo.Get(ctx, conv, original)
			if err != nil || previous.ResponseMessageID == nil || *previous.ResponseMessageID != frozen {
				t.Fatalf("turno congelado=%+v erro=%v", previous, err)
			}
			var count int64
			if err := database.DB().Model(&database.ChatMessage{}).Where("conversation_id=? AND role='user'", conv).Count(&count).Error; err != nil || count != 2 {
				t.Fatalf("perguntas=%d erro=%v", count, err)
			}
		})
	}
}

func TestEnvioConcorrenteAguardaWriterDaConversa(t *testing.T) {
	setupTestDB(t)
	ctx := database.WithUserID(t.Context(), "test-user")
	mgr := setupProfileDir(t)
	setupProfileWith(t, mgr, minValidProfile("Posse", "resume-chat"))
	uc := newTestUseCaseWithProviders(t, mgr, &llm.ProviderConfig{ID: "resume-chat", Name: "teste", BaseURL: "http://127.0.0.1:1/v1", Type: llm.ProviderOpenAI, APIFormat: llm.APIFormatOpenAI})
	conv, _ := createRetryableUserMessage(t, ctx)
	if err := database.DB().Model(&database.Conversation{}).Where("id=?", conv).Update("title", chat.DefaultConversationTitle).Error; err != nil {
		t.Fatal(err)
	}
	other := database.NewChatTurnRepository(database.DB())
	lock, err := other.AcquireConversationWriter(ctx, conv)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := lock.Close(); err != nil {
			t.Error(err)
		}
	})
	// Simula outra instância usando outro StreamingManager no mesmo arquivo.
	cancelled, stop := context.WithTimeout(ctx, 100*time.Millisecond)
	defer stop()
	_, err = uc.Execute(usecases.SendMessageRequest{Ctx: cancelled, ConversationID: conv, Source: "wails", UserContent: "pedido concorrente"})
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("envio atravessou a posse do worker: %v", err)
	}
	var title string
	if err := database.DB().Model(&database.Conversation{}).Where("id=?", conv).Pluck("title", &title).Error; err != nil || title != chat.DefaultConversationTitle {
		t.Fatalf("título modificado antes da admissão: %q %v", title, err)
	}
	var count int64
	if err = database.DB().Model(&database.ChatMessage{}).Where("conversation_id=? AND content=?", conv, "pedido concorrente").Count(&count).Error; err != nil || count != 0 {
		t.Fatalf("gravação antes da admissão: %d %v", count, err)
	}
}
