package chat

import (
	"assistente/internal/plugins"
	"assistente/internal/sqlite"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"assistente/internal/configdir"
	"assistente/internal/contextprovider"
	"assistente/internal/conversation"
	"assistente/internal/core/ports"
	"assistente/internal/database"
	"assistente/internal/events"
	"assistente/internal/llm"
	"assistente/internal/profiles"
	"assistente/internal/skills"
	"assistente/internal/slashskill"
	"assistente/internal/tasklist"
	"assistente/internal/tools"
	"assistente/internal/tools/invocationctx"
	"assistente/internal/workspace"
	"gorm.io/gorm"
)

// fakeToolProtocolProvider espelha toolprotocol.catalogFirstActive sem importar
// o pacote toolprotocol (que importa chat e criaria ciclo no teste interno):
// emite o bloco de protocolo catalog-first apenas quando somente tool_catalog
// (+load_skill) está habilitado. Assim os testes exercitam a coerência entre o
// prompt e as tools efetivamente disponíveis no turno.
type fakeToolProtocolProvider struct{}

func (fakeToolProtocolProvider) Name() string { return "tool_protocol" }

func (fakeToolProtocolProvider) Build(_ context.Context, req contextprovider.BuildRequest) ([]contextprovider.Block, error) {
	if !req.ToolCallingEnabled {
		return nil, nil
	}
	hasCatalog := false
	for _, name := range req.EnabledTools {
		switch name {
		case tools.ToolCatalogName:
			hasCatalog = true
		case tools.LoadSkillName:
		default:
			return nil, nil
		}
	}
	if !hasCatalog {
		return nil, nil
	}
	return []contextprovider.Block{{
		Provider:   "tool_protocol",
		Name:       "tool_selection_protocol",
		Volatility: contextprovider.VolatilityStable,
		Priority:   8,
		Content:    "<tool_selection_protocol>use tool_catalog</tool_selection_protocol>",
	}}, nil
}

// spyEmitter captures emitted events for assertions.
type spyEmitter struct {
	emitted []emittedEvent
}

type emittedEvent struct {
	name string
	data any
}

func (s *spyEmitter) Emit(event string, data any) {
	s.emitted = append(s.emitted, emittedEvent{name: event, data: data})
}

func (s *spyEmitter) findError() *ports.ErrorEvent {
	for _, e := range s.emitted {
		if e.name == "chat:error" {
			if ev, ok := e.data.(ports.ErrorEvent); ok {
				return &ev
			}
		}
	}
	return nil
}

func (s *spyEmitter) findSkillLoaded() *ports.SkillLoadedEvent {
	for _, e := range s.emitted {
		if e.name == "chat:skill_loaded" {
			if ev, ok := e.data.(ports.SkillLoadedEvent); ok {
				return &ev
			}
		}
	}
	return nil
}

var _ events.Emitter = (*spyEmitter)(nil)

// noopConvRepo is a minimal ConversationRepository for tests.
type noopConvRepo struct{}

func (noopConvRepo) GetConversationInfo(_ context.Context, _ string) (*Conversation, error) {
	return nil, nil
}
func (noopConvRepo) UpdateConversation(_ context.Context, _ string, _, _ string) error { return nil }
func (noopConvRepo) UpdateConversationChannel(_ context.Context, _ string, _, _ string) error {
	return nil
}

func newTestInteractor(em events.Emitter) *Interactor {
	return NewInteractor(InteractorConfig{
		Emitter:  em,
		ConvRepo: noopConvRepo{},
	})
}

type buildRequestCaptureProvider struct {
	req contextprovider.BuildRequest
}

func (p *buildRequestCaptureProvider) Name() string { return "capture" }

func (p *buildRequestCaptureProvider) Build(_ context.Context, req contextprovider.BuildRequest) ([]contextprovider.Block, error) {
	p.req = req
	return nil, nil
}

func TestBuildDynamicContextPropagatesTypedToolSelectionStatus(t *testing.T) {
	capture := &buildRequestCaptureProvider{}
	interactor := NewInteractor(InteractorConfig{
		ContextProviders: contextprovider.NewRegistry(capture),
	})

	_, err := interactor.buildDynamicContext(
		context.Background(),
		TemplateData{ImplicitToolSelectionUnavailable: true},
		"oi",
		"",
		"",
		nil,
		false,
		&profiles.Profile{},
	)

	if err != nil {
		t.Fatal(err)
	}
	if !capture.req.ImplicitToolSelectionUnavailable {
		t.Fatal("BuildRequest não recebeu o estado tipado de fail-closed")
	}
}

type retryMessageRepoStub struct {
	getMessage    func(messageID string) (*database.ChatMessage, error)
	messages      []Message
	turnMessages  []Message
	summary       string
	summaryUpToID string
}

type staticWorkspaceProvider struct {
	ws *workspace.Workspace
}

func (s staticWorkspaceProvider) Active() *workspace.Workspace {
	return s.ws
}

type staticSkillRuntimeManager struct {
	skills map[string]*skills.Skill
	files  []string
}

func (m staticSkillRuntimeManager) Get(slug string) (*skills.Skill, error) {
	if s, ok := m.skills[slug]; ok {
		return s, nil
	}
	return nil, gorm.ErrRecordNotFound
}

func (m staticSkillRuntimeManager) GetSkillFiles(slug string) ([]string, error) {
	return m.files, nil
}

func (m staticSkillRuntimeManager) GetAllSkillsFull() ([]skills.Skill, error) {
	result := make([]skills.Skill, 0, len(m.skills))
	for _, s := range m.skills {
		result = append(result, *s)
	}
	return result, nil
}

type failingSkillRuntimeManager struct{}

func (failingSkillRuntimeManager) Get(slug string) (*skills.Skill, error) {
	return nil, gorm.ErrRecordNotFound
}

func (failingSkillRuntimeManager) GetSkillFiles(slug string) ([]string, error) {
	return nil, nil
}

func (failingSkillRuntimeManager) GetAllSkillsFull() ([]skills.Skill, error) {
	return nil, errors.New("skills indisponíveis")
}

type capturingPromptBuilder struct {
	contextBlocks []contextprovider.Block
	messages      []llm.Message
	// baseEnabledTools/baseToolCallingEnabled permitem simular um perfil com
	// seleção de tools (ex.: catalog-first) sem depender do registry real. Zero
	// value preserva o comportamento legado (sem tools) dos demais testes.
	baseEnabledTools       []string
	baseToolCallingEnabled bool
}

func (b *capturingPromptBuilder) Build(messages []llm.Message, _ []string, _ bool, _ any, _ string, _ string, _ ...string) []llm.Message {
	return messages
}

func (b *capturingPromptBuilder) BuildWithContextBlocks(messages []llm.Message, _ []string, _ bool, _ bool, _ any, blocks []contextprovider.Block) []llm.Message {
	b.messages = append([]llm.Message{}, messages...)
	b.contextBlocks = append([]contextprovider.Block{}, blocks...)
	return messages
}

func (b *capturingPromptBuilder) ApplySkillToolScope(ctx context.Context, data TemplateData, skillAllowed, skillDenied []string) TemplateData {
	if len(skillAllowed) == 0 && len(skillDenied) == 0 {
		return data
	}
	denied := make(map[string]struct{}, len(skillDenied))
	for _, name := range skillDenied {
		denied[name] = struct{}{}
	}
	var allow map[string]struct{}
	if len(skillAllowed) > 0 {
		allow = make(map[string]struct{}, len(skillAllowed))
		for _, name := range skillAllowed {
			allow[name] = struct{}{}
		}
	}
	filtered := make([]string, 0, len(data.EnabledTools))
	for _, name := range data.EnabledTools {
		if _, blocked := denied[name]; blocked {
			continue
		}
		// Espelha a produção (chat.applySkillScope): o conjunto base protegido é
		// isento do narrowing IMPLÍCITO da allowlist. Mantém o duplo coerente com
		// tools.IsProtectedBaseTool para os testes não afirmarem comportamento
		// que a produção não tem.
		if tools.IsProtectedBaseTool(name) {
			filtered = append(filtered, name)
			continue
		}
		if allow != nil {
			if _, ok := allow[name]; !ok {
				continue
			}
		}
		filtered = append(filtered, name)
	}
	data.EnabledTools = filtered
	data.EnabledToolCount = len(filtered)
	data.ToolCallingEnabled = len(filtered) > 0
	return data
}

func (b *capturingPromptBuilder) BuildTemplateData(_ context.Context, _ *profiles.Profile, params llm.ChatParams, conversationID string) TemplateData {
	data := TemplateData{
		ConversationID:     conversationID,
		EnabledTools:       append([]string(nil), b.baseEnabledTools...),
		EnabledToolCount:   len(b.baseEnabledTools),
		ToolCallingEnabled: b.baseToolCallingEnabled,
	}
	surfaceState := DecodeSurfaceJSONMap(params.SurfaceStateJSON, "[test] surface state json")
	surfaceContext := DecodeSurfaceJSONMap(params.SurfaceContextJSON, "[test] surface context json")
	if strings.TrimSpace(params.TabType) != "" || surfaceState != nil || surfaceContext != nil {
		data.Surface = &SurfaceInfo{
			Type:    params.TabType,
			State:   surfaceState,
			Context: surfaceContext,
		}
	}
	return data
}

func (b *capturingPromptBuilder) slashSkillContent() string {
	for _, block := range b.contextBlocks {
		if block.Provider == "slash_skill" && block.Name == "slash_skill" {
			return block.Content
		}
	}
	return ""
}

func (r *retryMessageRepoStub) CreateMessage(_ context.Context, _ MessageOptions) (*Message, error) {
	return nil, nil
}

func (r *retryMessageRepoStub) UpdateMessageContentAndReasoning(_ context.Context, _ string, _ string, _ string, _, _, _ int, _ string) error {
	return nil
}

func (r *retryMessageRepoStub) GetMessage(_ context.Context, messageID string) (*Message, error) {
	if r.getMessage != nil {
		return r.getMessage(messageID)
	}
	return nil, nil
}

func (r *retryMessageRepoStub) GetMessages(_ context.Context, _ string, _ *string) ([]Message, error) {
	return r.messages, nil
}

func (r *retryMessageRepoStub) GetMessagesByTurnID(_ context.Context, _ string, _ *string, _ string, _ int) ([]Message, error) {
	return r.turnMessages, nil
}

func (r *retryMessageRepoStub) GetConversationSummary(_ context.Context, _ string) (string, string, error) {
	return r.summary, r.summaryUpToID, nil
}

func (r *retryMessageRepoStub) GetDetailedTokenStats(_ context.Context, _ string, _ string) (*DetailedTokenStats, error) {
	return nil, nil
}

func (r *retryMessageRepoStub) GetContextWindowUsage(_ context.Context, _ string, _ int) (float64, int, error) {
	return 0, 0, nil
}

func (r *retryMessageRepoStub) GetRecentMessagesTokenCount(_ context.Context, _ string, _ int) (int, error) {
	return 0, nil
}

func (r *retryMessageRepoStub) GetTurnTokenStats(_ context.Context, _ string, _ string) (*database.TokenStats, error) {
	return nil, nil
}

func (r *retryMessageRepoStub) SearchMessages(_ context.Context, _ string, _ int) ([]MessageSearchResult, error) {
	return nil, nil
}

func setupProfileTestEnv(t *testing.T) *profiles.Manager {
	t.Helper()

	tempDir := t.TempDir()
	t.Setenv("HOME", tempDir)
	t.Setenv("USERPROFILE", tempDir)
	configdir.ResetForTests()
	t.Cleanup(configdir.ResetForTests)

	return profiles.NewManager()
}

func TestPrepareContext_RejectsContentExceedingMaxSize(t *testing.T) {
	spy := &spyEmitter{}
	inter := newTestInteractor(spy)

	bigContent := strings.Repeat("x", MaxMessageContentSize+1)

	_, err := inter.PrepareContext(context.Background(), PrepareContextRequest{
		ConversationID: "1",
		UserContent:    bigContent,
	})

	if err == nil {
		t.Fatal("expected error for content exceeding max size")
	}
	if !strings.Contains(err.Error(), "Mensagem muito grande") {
		t.Errorf("unexpected error: %q", err.Error())
	}

	ev := spy.findError()
	if ev == nil {
		t.Fatal("expected chat:error event to be emitted")
	}
	if ev.ConversationID != "1" {
		t.Errorf("expected conversationId=1, got %s", ev.ConversationID)
	}
}

func TestPrepareContext_AcceptsContentAtExactMaxSize(t *testing.T) {
	spy := &spyEmitter{}
	inter := newTestInteractor(spy)

	exactContent := strings.Repeat("x", MaxMessageContentSize)

	// Should fail after size check (at provider check), not AT the size check
	_, err := inter.PrepareContext(context.Background(), PrepareContextRequest{
		ConversationID: "1",
		UserContent:    exactContent,
	})

	// Should NOT fail with "Mensagem muito grande"
	if err != nil && strings.Contains(err.Error(), "Mensagem muito grande") {
		t.Errorf("content at exact max size should not be rejected: %q", err.Error())
	}
}

func TestPrepareContext_ContaBytesUTF8EmConteudoMultibyte(t *testing.T) {
	tests := []struct {
		name         string
		content      string
		wantTooLarge bool
	}{
		{
			name:    "emoji exatamente no limite",
			content: strings.Repeat("😀", MaxMessageContentSize/len("😀")),
		},
		{
			name:         "emoji e um byte acima",
			content:      strings.Repeat("😀", MaxMessageContentSize/len("😀")) + "a",
			wantTooLarge: true,
		},
		{
			name:    "combinantes e quebra de linha abaixo",
			content: strings.Repeat("e\u0301\n", MaxMessageContentSize/len("e\u0301\n")-1),
		},
		{
			name:    "vazia",
			content: "",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			inter := newTestInteractor(&spyEmitter{})
			_, err := inter.PrepareContext(context.Background(), PrepareContextRequest{
				ConversationID: "1",
				UserContent:    tt.content,
			})
			gotTooLarge := err != nil && strings.Contains(err.Error(), "Mensagem muito grande")
			if gotTooLarge != tt.wantTooLarge {
				t.Fatalf("erro de tamanho = %v, esperado %v; bytes=%d err=%v", gotTooLarge, tt.wantTooLarge, len(tt.content), err)
			}
		})
	}
}

func TestPrepareContext_NaoContaMediaNoLimiteDoTexto(t *testing.T) {
	inter := newTestInteractor(&spyEmitter{})
	content := strings.Repeat("x", MaxMessageContentSize)
	media := strings.Repeat("m", MaxMessageContentSize+1)

	_, err := inter.PrepareContext(context.Background(), PrepareContextRequest{
		ConversationID: "1",
		UserContent:    content,
		UserMedia:      media,
	})
	if err != nil && strings.Contains(err.Error(), "Mensagem muito grande") {
		t.Fatalf("base64 da mídia não deve entrar no limite do texto: %v", err)
	}
}

func TestPrepareContext_RejectsMediaExceedingMaxSize(t *testing.T) {
	spy := &spyEmitter{}
	inter := newTestInteractor(spy)

	bigMedia := strings.Repeat("x", MaxMediaSize+1)

	_, err := inter.PrepareContext(context.Background(), PrepareContextRequest{
		ConversationID: "1",
		UserContent:    "hello",
		UserMedia:      bigMedia,
	})

	if err == nil {
		t.Fatal("expected error for media exceeding max size")
	}
	if !strings.Contains(err.Error(), "Mídia muito grande") {
		t.Errorf("unexpected error: %q", err.Error())
	}

	ev := spy.findError()
	if ev == nil {
		t.Fatal("expected chat:error event to be emitted")
	}
}

func TestPrepareContext_RejectsConversationIDZero(t *testing.T) {
	spy := &spyEmitter{}
	inter := newTestInteractor(spy)

	_, err := inter.PrepareContext(context.Background(), PrepareContextRequest{
		ConversationID: "",
		UserContent:    "hello",
	})

	if err == nil {
		t.Fatal("expected error for conversationID=0")
	}
	if !strings.Contains(err.Error(), "conversationID") {
		t.Errorf("unexpected error: %q", err.Error())
	}

	if ev := spy.findError(); ev != nil {
		t.Fatalf("não deve emitir chat:error sem conversationId; erro síncrono recebido: %+v", ev)
	}
}

func TestGetRetryableUserMessage_ReturnsDomainErrorWhenMessageNotFound(t *testing.T) {
	interactor := NewInteractor(InteractorConfig{
		Repo: &retryMessageRepoStub{
			getMessage: func(_ string) (*database.ChatMessage, error) {
				return nil, gorm.ErrRecordNotFound
			},
		},
	})

	msg, err := interactor.GetRetryableUserMessage(context.Background(), "7", "42")
	if msg != nil {
		t.Fatalf("expected nil message, got %+v", msg)
	}
	if err == nil {
		t.Fatal("expected error, got nil")
	}
	if err.Error() != "mensagem não encontrada" {
		t.Fatalf("expected domain not found error, got %v", err)
	}
}

func TestGetRetryableUserMessage_ReturnsErrorWhenRepositoryIsUnavailable(t *testing.T) {
	interactor := NewInteractor(InteractorConfig{})

	msg, err := interactor.GetRetryableUserMessage(context.Background(), "7", "42")
	if msg != nil {
		t.Fatalf("expected nil message, got %+v", msg)
	}
	if err == nil {
		t.Fatal("expected error, got nil")
	}
	if err.Error() != "repositório de mensagens indisponível" {
		t.Fatalf("expected repository unavailable error, got %v", err)
	}
}

func TestGetRetryableUserMessage_RejectsThreadUser(t *testing.T) {
	parentID := "root-1"
	interactor := NewInteractor(InteractorConfig{
		Repo: &retryMessageRepoStub{
			getMessage: func(_ string) (*database.ChatMessage, error) {
				return &database.ChatMessage{
					UUIDModel:      database.UUIDModel{ID: "thread-user"},
					ConversationID: "conv-1",
					Role:           "user",
					ParentID:       &parentID,
				}, nil
			},
		},
	})

	msg, err := interactor.GetRetryableUserMessage(context.Background(), "conv-1", "thread-user")
	if msg != nil {
		t.Fatalf("expected nil message, got %+v", msg)
	}
	if err == nil || err.Error() != "mensagem thread-user não é uma pergunta raiz" {
		t.Fatalf("expected root-question validation error, got %v", err)
	}
}

func TestReuseLoadedUserMessage_AnchorsRetryAtSelectedTurnAndPreservesExplicitContinuation(t *testing.T) {
	turnOne := "u-1"
	turnTwo := "u-2"
	repo := &retryMessageRepoStub{
		messages: []Message{
			{UUIDModel: database.UUIDModel{ID: "u-1"}, ConversationID: "conv-1", Role: "user", Content: "pergunta 1", Media: `[{"type":"image/png","data":"abc"}]`, TurnID: &turnOne},
			{UUIDModel: database.UUIDModel{ID: "a-1"}, ConversationID: "conv-1", Role: "assistant", Content: "resposta 1", TurnID: &turnOne},
			{UUIDModel: database.UUIDModel{ID: "u-2"}, ConversationID: "conv-1", Role: "user", Content: "pergunta 2", TurnID: &turnTwo},
			{UUIDModel: database.UUIDModel{ID: "a-2"}, ConversationID: "conv-1", Role: "assistant", Content: "resposta 2", TurnID: &turnTwo},
		},
		turnMessages: []Message{
			{UUIDModel: database.UUIDModel{ID: "a-1"}, ConversationID: "conv-1", Role: "assistant", Content: "resposta 1", TurnID: &turnOne},
			{UUIDModel: database.UUIDModel{ID: "a-1-tool-snapshot"}, ConversationID: "conv-1", Role: "assistant", Content: "snapshot intermediário de tool", TurnID: &turnOne},
			{UUIDModel: database.UUIDModel{ID: "a-2"}, ConversationID: "conv-1", Role: "assistant", Content: "resposta 2", TurnID: &turnTwo},
		},
		summary:       "resumo que inclui a pergunta 2",
		summaryUpToID: "a-2",
	}
	interactor := NewInteractor(InteractorConfig{Emitter: &spyEmitter{}, Repo: repo})
	selected := repo.messages[0]
	repo.getMessage = func(id string) (*database.ChatMessage, error) {
		for _, message := range repo.turnMessages {
			if message.ID == id {
				return &message, nil
			}
		}
		return nil, errors.New("mensagem não encontrada")
	}

	response, err := interactor.ReuseLoadedUserMessage(context.Background(), RecordUserMessageRequest{
		ConversationID:       "conv-1",
		MaxContextMessages:   50,
		ExplicitContinuation: true,
		ResponseMessageID:    "a-1",
	}, &selected)
	if err != nil {
		t.Fatalf("reuse retry: %v", err)
	}
	if response.ConversationSummary != "" {
		t.Fatalf("posterior summary leaked into retry payload: %q", response.ConversationSummary)
	}
	if got := len(response.Messages); got != 2 {
		t.Fatalf("expected selected user plus its assistant continuation candidate, got %d messages", got)
	}
	if response.Messages[0].MessageID != "u-1" || response.Messages[1].MessageID != "a-1" {
		t.Fatalf("unexpected effective retry payload ids: %+v", response.Messages)
	}
	if response.Messages[0].Role != "user" || response.Messages[1].Role != "assistant" {
		t.Fatalf("unexpected retry roles: %+v", response.Messages)
	}
	if _, ok := response.Messages[0].Content.([]interface{}); !ok {
		t.Fatalf("user media was not preserved in retry payload: %#v", response.Messages[0].Content)
	}

	normalRetry, err := interactor.ReuseLoadedUserMessage(context.Background(), RecordUserMessageRequest{
		ConversationID: "conv-1",
	}, &selected)
	if err != nil {
		t.Fatalf("reuse normal retry: %v", err)
	}
	if len(normalRetry.Messages) != 1 || normalRetry.Messages[0].MessageID != "u-1" {
		t.Fatalf("retry normal não deve anexar assistant: %+v", normalRetry.Messages)
	}
}

// TestPrepareContext_ProfileSlugDoesNotInheritFromGlobalActiveProfile
// é o teste de regressão do bug "selecionei perfil Y mas o app usa X
// do perfil global". A versão antiga do interactor chamava
// `inheritProfileRoutingFields(panel, globalActive)` e qualquer campo
// de routing vazio em `panel` virava silenciosamente o do global,
// produzindo um Active profile híbrido — o perfil escolhido herdando
// provider/model de OUTRO perfil sem nenhum sinal pra UI ou pro user.
//
// O comportamento correto é: cada profile vive sozinho. Profiles
// legacy com campos vazios são normalizados na carga (`Manager.Get`)
// para `$default`, o sentinela explícito que `ResolveProfileDefaults`
// já sabe resolver para o provider default do user. NUNCA o valor
// concreto de OUTRO profile.
func TestPrepareContext_ProfileSlugDoesNotInheritFromGlobalActiveProfile(t *testing.T) {
	spy := &spyEmitter{}
	profileMgr := setupProfileTestEnv(t)

	active := profiles.DefaultProfile()
	active.Name = "Padrão Ativo"
	active.Active = true
	active.Chat.MaxReasoningTokens = testParameterPointer(2048)
	active.Chat.LLMProvider = "provider-global"
	active.Chat.Model = "model-global"
	active.Voice.Assistant.LLMProviderID = "voice-global"
	active.Input.LLMProviderID = "stt-global"
	activeSlug, err := profileMgr.Create(active)
	if err != nil {
		t.Fatalf("create active profile: %v", err)
	}
	if err := profileMgr.SetActive(activeSlug); err != nil {
		t.Fatalf("set active profile: %v", err)
	}

	// Panel legacy: salvo no disco com campos de routing VAZIOS.
	// Manager.Get vai normalizar para `$default` na leitura — esse é o
	// valor que o interactor deve devolver, NÃO os concretos do global.
	panel := profiles.DefaultProfile()
	panel.Name = "Perfil do Editor"
	panel.Active = false
	panel.Chat.LLMProvider = ""
	panel.Chat.Model = ""
	panel.Voice.Assistant.LLMProviderID = ""
	panel.Input.LLMProviderID = ""
	panel.Chat.Temperature = testParameterPointer(0.2)
	panel.Chat.ResponseTimeout = 180
	panelSlug := "perfil-editor-legado"
	panelData, err := json.Marshal(panel)
	if err != nil {
		t.Fatalf("marshal panel profile: %v", err)
	}
	if err := configdir.NewResolver("profiles").Create(panelSlug+".json", panelData); err != nil {
		t.Fatalf("write legacy panel profile: %v", err)
	}

	inter := NewInteractor(InteractorConfig{
		Emitter:     spy,
		ConvRepo:    noopConvRepo{},
		ProfileMgr:  profileMgr,
		ProviderSvc: nil,
	})

	resp, err := inter.PrepareContext(context.Background(), PrepareContextRequest{
		ConversationID: "1",
		UserContent:    "oi",
		Params: ChatParams{
			ProfileSlug: panelSlug,
		},
	})
	if err != nil {
		t.Fatalf("PrepareContext: %v", err)
	}
	if resp == nil || resp.ActiveProfile == nil {
		t.Fatal("expected activeProfile in response")
	}

	// CONTRATO: o profile escolhido NÃO herda nada do global ativo.
	// Campos de routing legacy vazios viram `$default` (sentinela
	// resolvido por providers.Service.ResolveProfileDefaults), que é
	// o valor explícito de "use o default do user", não o valor
	// concreto de outro profile.
	if resp.ActiveProfile.Chat.LLMProvider != profiles.DefaultProviderSentinel {
		t.Fatalf("LLMProvider = %q, want %q (cross-profile leak detected)", resp.ActiveProfile.Chat.LLMProvider, profiles.DefaultProviderSentinel)
	}
	if resp.ActiveProfile.Chat.Model != profiles.DefaultProviderSentinel {
		t.Fatalf("Model = %q, want %q (cross-profile leak detected)", resp.ActiveProfile.Chat.Model, profiles.DefaultProviderSentinel)
	}
	if resp.ActiveProfile.Voice.Assistant.LLMProviderID != profiles.DefaultProviderSentinel {
		t.Fatalf("Voice.Assistant.LLMProviderID = %q, want %q (cross-profile leak detected)", resp.ActiveProfile.Voice.Assistant.LLMProviderID, profiles.DefaultProviderSentinel)
	}
	if resp.ActiveProfile.Input.LLMProviderID != profiles.DefaultProviderSentinel {
		t.Fatalf("Input.LLMProviderID = %q, want %q (cross-profile leak detected)", resp.ActiveProfile.Input.LLMProviderID, profiles.DefaultProviderSentinel)
	}

	if resp.Params.MaxReasoningTokens != nil {
		t.Fatalf("perfil sem orçamento herdou %d", *resp.Params.MaxReasoningTokens)
	}
	selected, err := inter.PrepareContext(t.Context(), PrepareContextRequest{
		ConversationID: "1", UserContent: "oi", Params: ChatParams{ProfileSlug: activeSlug},
	})
	if err != nil {
		t.Fatal(err)
	}
	if budget := selected.Params.MaxReasoningTokens; budget == nil || *budget != 2048 {
		t.Fatalf("orçamento do perfil selecionado não chegou à chamada: %v", budget)
	}
	if resp.Params.ResponseTimeout != 180 {
		t.Fatalf("timeout na chamada = %d, esperado 180", resp.Params.ResponseTimeout)
	}

	// E os campos não-routing do panel preservados intactos.
	if resp.ActiveProfile.Chat.Temperature == nil || *resp.ActiveProfile.Chat.Temperature != 0.2 {
		t.Fatalf("Temperature = %v, want 0.2", resp.ActiveProfile.Chat.Temperature)
	}
	if resp.ActiveProfile.Name != "Perfil do Editor" {
		t.Fatalf("Name = %q, want %q", resp.ActiveProfile.Name, "Perfil do Editor")
	}
}

func TestPrepareContext_ExplicitMissingProfileFailsClosed(t *testing.T) {
	profileMgr := setupProfileTestEnv(t)
	active := profiles.DefaultProfile()
	active.Name = "Ativo"
	active.Active = true
	activeSlug, err := profileMgr.Create(active)
	if err != nil {
		t.Fatal(err)
	}
	if err := profileMgr.SetActive(activeSlug); err != nil {
		t.Fatal(err)
	}
	interactor := NewInteractor(InteractorConfig{
		Emitter:    &spyEmitter{},
		ConvRepo:   &convRepoDeTitulo{conv: &Conversation{ProfileSlug: "profile-removido"}},
		ProfileMgr: profileMgr,
	})

	for _, source := range []string{"subagent", "wails"} {
		t.Run(source, func(t *testing.T) {
			prepared, err := interactor.PrepareContext(t.Context(), PrepareContextRequest{
				ConversationID: "conversation-1",
				Source:         source,
				Params: ChatParams{
					ProfileSlug: "profile-removido",
				},
			})
			if err == nil || prepared != nil {
				t.Fatalf("profile explícito não deve cair no global: prepared=%#v err=%v", prepared, err)
			}
		})
	}
}

func TestPrepareContext_ResolvePerfilDoWorkspaceQuandoParamsNaoTrazemSlug(t *testing.T) {
	spy := &spyEmitter{}
	profileMgr := setupProfileTestEnv(t)

	active := profiles.DefaultProfile()
	active.Name = "Padrão"
	active.Active = true
	activeSlug, err := profileMgr.Create(active)
	if err != nil {
		t.Fatalf("create active profile: %v", err)
	}
	if err := profileMgr.SetActive(activeSlug); err != nil {
		t.Fatalf("set active profile: %v", err)
	}

	qwen := profiles.DefaultProfile()
	qwen.Name = "Qwen4"
	qwen.Active = false
	qwen.Chat.LLMProvider = "localai-provider"
	qwenSlug, err := profileMgr.Create(qwen)
	if err != nil {
		t.Fatalf("create qwen profile: %v", err)
	}

	inter := NewInteractor(InteractorConfig{
		Emitter:    spy,
		ConvRepo:   &convRepoDeTitulo{conv: &Conversation{ProfileSlug: qwenSlug}},
		ProfileMgr: profileMgr,
		Workspace: staticWorkspaceProvider{ws: &workspace.Workspace{
			ID:             "ws-1",
			Name:           "Workspace",
			DefaultProfile: activeSlug,
			Tabs: workspace.TabsState{
				Active: "tab-chat",
				Items: []workspace.Tab{
					{
						ID:             "tab-chat",
						Type:           workspace.TabTypeChat,
						ConversationID: "conv-1",
					},
				},
			},
		}},
	})

	resp, err := inter.PrepareContext(context.Background(), PrepareContextRequest{
		ConversationID: "conv-1",
		Source:         "wails",
		Params: ChatParams{
			SurfaceTabID: "tab-chat",
		},
	})
	if err != nil {
		t.Fatalf("PrepareContext: %v", err)
	}
	if resp == nil || resp.ActiveProfile == nil {
		t.Fatal("expected activeProfile in response")
	}
	if resp.Params.ProfileSlug != qwenSlug {
		t.Fatalf("ProfileSlug = %q, want %q", resp.Params.ProfileSlug, qwenSlug)
	}
	if resp.ActiveProfile.Name != "Qwen4" {
		t.Fatalf("active profile = %q, want Qwen4", resp.ActiveProfile.Name)
	}
	if resp.ActiveProfile.Chat.LLMProvider != "localai-provider" {
		t.Fatalf("LLMProvider = %q, want localai-provider", resp.ActiveProfile.Chat.LLMProvider)
	}
}

func TestPrepareContext_WorkspaceOverrideMissingFailsClosed(t *testing.T) {
	profileMgr := setupProfileTestEnv(t)
	active := profiles.DefaultProfile()
	active.Name = "Ativo"
	active.Active = true
	activeSlug, err := profileMgr.Create(active)
	if err != nil {
		t.Fatal(err)
	}
	if err := profileMgr.SetActive(activeSlug); err != nil {
		t.Fatal(err)
	}
	interactor := NewInteractor(InteractorConfig{
		Emitter:    &spyEmitter{},
		ConvRepo:   &convRepoDeTitulo{conv: &Conversation{ProfileSlug: "profile-removido"}},
		ProfileMgr: profileMgr,
		Workspace: staticWorkspaceProvider{ws: &workspace.Workspace{
			ID: "ws-1",
			Tabs: workspace.TabsState{
				Active: "tab-chat",
				Items: []workspace.Tab{{
					ID:             "tab-chat",
					Type:           workspace.TabTypeChat,
					ConversationID: "conv-1",
				}},
			},
		}},
	})

	prepared, err := interactor.PrepareContext(t.Context(), PrepareContextRequest{
		ConversationID: "conv-1",
		Source:         "wails",
		Params:         ChatParams{SurfaceTabID: "tab-chat"},
	})
	if err == nil || prepared != nil {
		t.Fatalf("override inválido não deve cair no global: prepared=%#v err=%v", prepared, err)
	}
}

func TestTabModelIsBoundToProviderAcrossConversationSurfaces(t *testing.T) {
	tabs := []workspace.Tab{
		{ID: "a", ConversationID: "conversation", ModelOverride: "model-a", ModelProvider: "provider-a"},
		{ID: "b", ConversationID: "conversation", ModelOverride: "model-b", ModelProvider: "provider-b"},
	}
	interactor := NewInteractor(InteractorConfig{Workspace: staticWorkspaceProvider{
		ws: &workspace.Workspace{Tabs: workspace.TabsState{Items: tabs}},
	}})
	profile := profiles.DefaultProfile()
	profile.Chat.LLMProvider = "provider-b"
	for tabID, want := range map[string]string{"a": "", "b": "model-b"} {
		got := interactor.resolveWorkspaceTabModel("conversation", "wails", ChatParams{SurfaceTabID: tabID}, profile)
		if got != want {
			t.Errorf("modelo da aba %s = %q, esperado %q", tabID, got, want)
		}
	}
}

func TestPrepareContext_ModeloDaAbaRespeitaPrecedencia(t *testing.T) {
	profileMgr := setupProfileTestEnv(t)
	profile := profiles.DefaultProfile()
	profile.Name = "Perfil"
	profile.Chat.LLMProvider = "provedor"
	profile.Chat.Model = "modelo-perfil"
	slug, err := profileMgr.Create(profile)
	if err != nil {
		t.Fatal(err)
	}
	interactor := NewInteractor(InteractorConfig{
		Emitter:    &spyEmitter{},
		ConvRepo:   &convRepoDeTitulo{conv: &Conversation{ProfileSlug: slug}},
		ProfileMgr: profileMgr,
		Workspace: staticWorkspaceProvider{ws: &workspace.Workspace{
			ID: "ws-1",
			Tabs: workspace.TabsState{Items: []workspace.Tab{{
				ID:             "tab-chat",
				Type:           workspace.TabTypeChat,
				ConversationID: "conv-1",
				ModelOverride:  "modelo-aba", ModelProvider: "provedor",
			}}},
		}},
	})

	tests := []struct {
		name          string
		explicitModel string
		defaultModel  string
		want          string
	}{
		{name: "aba antes do perfil", want: "modelo-aba"},
		{name: "requisição antes da aba", explicitModel: "modelo-explicito", want: "modelo-explicito"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			resp, err := interactor.PrepareContext(t.Context(), PrepareContextRequest{
				ConversationID: "conv-1",
				Source:         "wails",
				DefaultModel:   tt.defaultModel,
				Params: ChatParams{
					Model:        tt.explicitModel,
					ProfileSlug:  slug,
					SurfaceTabID: "tab-chat",
				},
			})
			if err != nil {
				t.Fatalf("PrepareContext: %v", err)
			}
			if resp.Params.Model != tt.want {
				t.Fatalf("Model = %q, want %q", resp.Params.Model, tt.want)
			}
		})
	}
}

func TestPrepareContext_ModeloDaAbaExigeWailsTabExplicitaEVinculoValido(t *testing.T) {
	ws := &workspace.Workspace{
		ID: "ws-1",
		Tabs: workspace.TabsState{Items: []workspace.Tab{
			{
				ID:             "tab-dona",
				Type:           workspace.TabTypeChat,
				ConversationID: "conv-1",
				ModelOverride:  "modelo-aba", ModelProvider: "provedor",
			},
			{
				ID:             "tab-outra",
				Type:           workspace.TabTypeChat,
				ConversationID: "conv-2",
			},
		}},
	}
	profileMgr := setupProfileTestEnv(t)
	profile := profiles.DefaultProfile()
	profile.Name = "Perfil"
	profile.Chat.LLMProvider = "provedor"
	profile.Chat.Model = "modelo-do-perfil"
	slug, err := profileMgr.Create(profile)
	if err != nil {
		t.Fatal(err)
	}
	interactor := NewInteractor(InteractorConfig{
		Emitter:    &spyEmitter{},
		ConvRepo:   &convRepoDeTitulo{conv: &Conversation{ProfileSlug: slug}},
		ProfileMgr: profileMgr,
		Workspace:  staticWorkspaceProvider{ws: ws},
	})

	tests := []struct {
		name   string
		source string
		tabID  string
	}{
		{name: "aba vinculada", source: "wails", tabID: "tab-dona"},
		{name: "canal", source: "telegram", tabID: "tab-dona"},
		{name: "sem tab explicita", source: "wails"},
		{name: "vinculo divergente", source: "wails", tabID: "tab-outra"},
		{name: "tab inexistente", source: "wails", tabID: "tab-ausente"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			resp, err := interactor.PrepareContext(t.Context(), PrepareContextRequest{
				ConversationID: "conv-1",
				Source:         tt.source,
				DefaultModel:   "modelo-global",
				Params:         ChatParams{SurfaceTabID: tt.tabID, ProfileSlug: slug},
			})
			if err != nil {
				t.Fatalf("PrepareContext: %v", err)
			}
			want := "modelo-do-perfil"
			if tt.name == "aba vinculada" {
				want = "modelo-aba"
			}
			if resp.Params.Model != want {
				t.Fatalf("Model = %q, want %q", resp.Params.Model, want)
			}
		})
	}
}

func TestPrepareContext_NaoProcuraModeloPorConversationID(t *testing.T) {
	profileMgr := setupProfileTestEnv(t)
	profile := profiles.DefaultProfile()
	profile.Name = "Perfil"
	profile.Chat.LLMProvider = "provedor"
	profile.Chat.Model = "modelo-do-perfil"
	slug, err := profileMgr.Create(profile)
	if err != nil {
		t.Fatal(err)
	}
	interactor := NewInteractor(InteractorConfig{
		Emitter:    &spyEmitter{},
		ConvRepo:   &convRepoDeTitulo{conv: &Conversation{ProfileSlug: slug}},
		ProfileMgr: profileMgr,
		Workspace: staticWorkspaceProvider{ws: &workspace.Workspace{
			ID: "ws-1",
			Tabs: workspace.TabsState{Items: []workspace.Tab{
				{
					ID:             "tab-com-modelo",
					Type:           workspace.TabTypeChat,
					ConversationID: "conv-1",
					ModelOverride:  "modelo-aba", ModelProvider: "provedor",
				},
				{
					ID:             "tab-sem-modelo",
					Type:           workspace.TabTypeChat,
					ConversationID: "conv-1",
				},
			}},
		}},
	})
	resp, err := interactor.PrepareContext(t.Context(), PrepareContextRequest{
		ConversationID: "conv-1",
		Source:         "wails",
		DefaultModel:   "modelo-global",
		Params:         ChatParams{SurfaceTabID: "tab-sem-modelo"},
	})
	if err != nil {
		t.Fatalf("PrepareContext: %v", err)
	}
	if resp.Params.Model != "modelo-do-perfil" {
		t.Fatalf("Model = %q, want modelo-do-perfil", resp.Params.Model)
	}
}

func TestPrepareContext_ModeloDoPerfilPrecedeDefaultGlobal(t *testing.T) {
	profileMgr := setupProfileTestEnv(t)
	profile := profiles.DefaultProfile()
	profile.Name = "Perfil"
	profile.Chat.LLMProvider = "provedor"
	profile.Chat.Model = "modelo-perfil"
	slug, err := profileMgr.Create(profile)
	if err != nil {
		t.Fatal(err)
	}
	interactor := NewInteractor(InteractorConfig{
		Emitter:    &spyEmitter{},
		ConvRepo:   noopConvRepo{},
		ProfileMgr: profileMgr,
	})
	resp, err := interactor.PrepareContext(t.Context(), PrepareContextRequest{
		ConversationID: "conv-1",
		Source:         "wails",
		DefaultModel:   "modelo-global",
		Params:         ChatParams{ProfileSlug: slug},
	})
	if err != nil {
		t.Fatalf("PrepareContext: %v", err)
	}
	if resp.Params.Model != "modelo-perfil" {
		t.Fatalf("Model = %q, want modelo-perfil", resp.Params.Model)
	}
}

func TestPrepareMessagesEmitsSkillLoadedForOnDemandSkill(t *testing.T) {
	em := &spyEmitter{}
	promptBuilder := &capturingPromptBuilder{}
	skill := &skills.Skill{
		SkillMetadata: skills.SkillMetadata{Name: "helper", DisplayName: "Helper", Description: "Help"},
		Slug:          "helper",
		Content:       "help instructions",
	}
	baseSkill := &skills.Skill{
		SkillMetadata: skills.SkillMetadata{Name: "base", DisplayName: "Base", Description: "Base"},
		Slug:          "base",
		Content:       "base instructions",
	}
	interactor := NewInteractor(InteractorConfig{
		Emitter:          em,
		PromptBuilder:    promptBuilder,
		ContextProviders: contextprovider.NewRegistry(slashskill.NewContextProvider()),
		SkillMgr: staticSkillRuntimeManager{
			skills: map[string]*skills.Skill{"base": baseSkill, "helper": skill},
		},
	})
	profile := &profiles.Profile{}
	profile.Chat.EnabledSkills = []string{"base", "helper"}

	result := interactor.PrepareMessages(context.Background(), PrepareMessagesRequest{
		Messages:       []llm.Message{{Role: "user", Content: "/helper now"}},
		UserContent:    "/helper now",
		ConversationID: "conv-1",
		TurnID:         "turn-1",
		ActiveProfile:  profile,
	})

	if result.Err != nil {
		t.Fatalf("PrepareMessages returned error: %v", result.Err)
	}
	loaded := em.findSkillLoaded()
	if loaded == nil {
		t.Fatal("expected chat:skill_loaded event")
	}
	if loaded.ConversationID != "conv-1" || loaded.TurnID != "turn-1" || loaded.Slug != "helper" || loaded.Mode != string(skills.SkillModeOnDemand) {
		t.Fatalf("unexpected skill_loaded event: %+v", loaded)
	}
	if result.InvokedSkillSlug != "helper" {
		t.Fatalf("expected invoked skill helper, got %q", result.InvokedSkillSlug)
	}
	if !strings.Contains(promptBuilder.slashSkillContent(), "<invoked_skill>") {
		t.Fatalf("expected slash skill block to be injected, got %q", promptBuilder.slashSkillContent())
	}
}

func TestPrepareMessagesPreservesSlashSkillExecutionContext(t *testing.T) {
	skill := &skills.Skill{
		SkillMetadata: skills.SkillMetadata{Name: "helper", DisplayName: "Helper", Description: "Help"},
		Slug:          "helper",
		Content:       "help instructions",
	}
	skill.Filesystem = &skills.FilesystemPermissions{Read: []string{"src/**"}, Write: []string{"tmp/**"}, Deny: []string{".env"}}
	skill.Tools = &skills.ToolPermissions{
		Allowed: []string{"web_fetch"},
		Denied:  []string{"danger_tool"},
		BashCommands: &skills.BashCommands{
			Allowed: []string{"go test ./..."},
			Denied:  []string{"rm -rf /"},
		},
	}
	skill.Network = &skills.NetworkPermissions{
		AllowedHosts: []string{"api.example.com"},
		DeniedHosts:  []string{"metadata.google.internal"},
	}
	baseSkill := &skills.Skill{
		SkillMetadata: skills.SkillMetadata{Name: "base", DisplayName: "Base", Description: "Base"},
		Slug:          "base",
		Content:       "base instructions",
	}
	promptBuilder := &capturingPromptBuilder{}
	interactor := NewInteractor(InteractorConfig{
		PromptBuilder:    promptBuilder,
		ContextProviders: contextprovider.NewRegistry(slashskill.NewContextProvider()),
		SkillMgr: staticSkillRuntimeManager{
			skills: map[string]*skills.Skill{"base": baseSkill, "helper": skill},
		},
	})
	profile := &profiles.Profile{}
	profile.Chat.EnabledSkills = []string{"base", "helper"}

	result := interactor.PrepareMessages(context.Background(), PrepareMessagesRequest{
		Messages:       []llm.Message{{Role: "user", Content: "/helper now"}},
		UserContent:    "/helper now",
		ConversationID: "conv-1",
		ActiveProfile:  profile,
	})

	if result.Err != nil {
		t.Fatalf("PrepareMessages returned error: %v", result.Err)
	}
	if result.InvokedExecutionContext == nil {
		t.Fatal("expected full execution context for slash skill")
	}
	ec := result.InvokedExecutionContext
	if ec.Filesystem == nil || len(ec.Filesystem.Read) != 1 || ec.Filesystem.Read[0] != "src/**" {
		t.Fatalf("filesystem scope not preserved: %+v", ec.Filesystem)
	}
	if len(ec.AllowedTools) != 1 || ec.AllowedTools[0] != "web_fetch" ||
		len(ec.DeniedTools) != 1 || ec.DeniedTools[0] != "danger_tool" ||
		len(ec.AllowedBash) != 1 || ec.AllowedBash[0] != "go test ./..." ||
		len(ec.DeniedBash) != 1 || ec.DeniedBash[0] != "rm -rf /" ||
		len(ec.NetworkAllowedHost) != 1 || ec.NetworkAllowedHost[0] != "api.example.com" ||
		len(ec.NetworkDeniedHost) != 1 || ec.NetworkDeniedHost[0] != "metadata.google.internal" {
		t.Fatalf("non-filesystem permissions not preserved: %+v", ec)
	}
}

func TestPrepareMessagesDoesNotAbortNormalMessageWhenSkillPolicyFails(t *testing.T) {
	promptBuilder := &capturingPromptBuilder{}
	interactor := NewInteractor(InteractorConfig{
		PromptBuilder: promptBuilder,
		SkillMgr:      failingSkillRuntimeManager{},
	})

	result := interactor.PrepareMessages(context.Background(), PrepareMessagesRequest{
		Messages:       []llm.Message{{Role: "user", Content: "mensagem normal"}},
		UserContent:    "mensagem normal",
		ConversationID: "conv-1",
		ActiveProfile:  &profiles.Profile{},
	})

	if result.Err != nil {
		t.Fatalf("normal message should not fail when skill policy is unavailable: %v", result.Err)
	}
	if result.ModelOnDemandSkillAvailable {
		t.Fatal("model on-demand skills should be disabled when policy cannot be loaded")
	}
}

func TestPrepareMessagesDoesNotDuplicateBaseSkillOnSlashInvocation(t *testing.T) {
	em := &spyEmitter{}
	baseSkill := &skills.Skill{
		SkillMetadata: skills.SkillMetadata{Name: "base", DisplayName: "Base", Description: "Base"},
		Slug:          "base",
		Content:       "base instructions",
	}
	promptBuilder := &capturingPromptBuilder{}
	interactor := NewInteractor(InteractorConfig{
		Emitter:       em,
		PromptBuilder: promptBuilder,
		ContextProviders: contextprovider.NewRegistry(
			slashskill.NewContextProvider(),
		),
		SkillMgr: staticSkillRuntimeManager{
			skills: map[string]*skills.Skill{"base": baseSkill},
		},
	})
	profile := &profiles.Profile{}
	profile.Chat.EnabledSkills = []string{"base"}

	result := interactor.PrepareMessages(context.Background(), PrepareMessagesRequest{
		Messages:       []llm.Message{{Role: "user", Content: "/base"}},
		UserContent:    "/base",
		ConversationID: "conv-1",
		ActiveProfile:  profile,
	})

	if result.Err != nil {
		t.Fatalf("PrepareMessages returned error: %v", result.Err)
	}
	if result.InvokedSkillSlug != "base" {
		t.Fatalf("expected invoked base skill, got %q", result.InvokedSkillSlug)
	}
	if content := promptBuilder.slashSkillContent(); content != "" {
		t.Fatalf("base skill should not be appended again as slash content: %q", content)
	}
	if em.findSkillLoaded() != nil {
		t.Fatal("base skill without arguments should not emit skill_loaded")
	}
}

func TestPrepareMessagesPreservesBaseSkillSlashArguments(t *testing.T) {
	baseSkill := &skills.Skill{
		SkillMetadata: skills.SkillMetadata{Name: "base", DisplayName: "Base", Description: "Base"},
		Slug:          "base",
		Content:       "base instructions with $ARGUMENTS",
	}
	promptBuilder := &capturingPromptBuilder{}
	interactor := NewInteractor(InteractorConfig{
		PromptBuilder: promptBuilder,
		ContextProviders: contextprovider.NewRegistry(
			slashskill.NewContextProvider(),
		),
		SkillMgr: staticSkillRuntimeManager{
			skills: map[string]*skills.Skill{"base": baseSkill},
		},
	})
	profile := &profiles.Profile{}
	profile.Chat.EnabledSkills = []string{"base"}

	result := interactor.PrepareMessages(context.Background(), PrepareMessagesRequest{
		Messages:       []llm.Message{{Role: "user", Content: "/base revisar login"}},
		UserContent:    "/base revisar login",
		ConversationID: "conv-1",
		ActiveProfile:  profile,
	})

	if result.Err != nil {
		t.Fatalf("PrepareMessages returned error: %v", result.Err)
	}
	slashSkillContent := promptBuilder.slashSkillContent()
	if !strings.Contains(slashSkillContent, "<invoked_skill_arguments>") ||
		!strings.Contains(slashSkillContent, "revisar login") ||
		!strings.Contains(slashSkillContent, "$ARGUMENTS") {
		t.Fatalf("base skill arguments should be appended as a lightweight argument block: %q", slashSkillContent)
	}
	if strings.Contains(slashSkillContent, "base instructions") {
		t.Fatalf("base skill body should not be duplicated: %q", slashSkillContent)
	}
}

func TestPrepareMessagesDoesNotReportSlashSkillLoadedWhenProviderDisabled(t *testing.T) {
	em := &spyEmitter{}
	skill := &skills.Skill{
		SkillMetadata: skills.SkillMetadata{Name: "helper", DisplayName: "Helper", Description: "Help"},
		Slug:          "helper",
		Content:       "help instructions",
	}
	skill.Tools = &skills.ToolPermissions{Allowed: []string{"web_fetch"}}
	promptBuilder := &capturingPromptBuilder{}
	interactor := NewInteractor(InteractorConfig{
		Emitter:          em,
		PromptBuilder:    promptBuilder,
		ContextProviders: contextprovider.NewRegistry(slashskill.NewContextProvider()),
		SkillMgr: staticSkillRuntimeManager{
			skills: map[string]*skills.Skill{"helper": skill},
		},
	})
	disabled := false
	profile := &profiles.Profile{
		ContextProviders: map[string]profiles.ContextProviderProfileConfig{
			"slash_skill": {Enabled: &disabled},
		},
	}
	profile.Chat.EnabledSkills = []string{"helper"}

	result := interactor.PrepareMessages(context.Background(), PrepareMessagesRequest{
		Messages:       []llm.Message{{Role: "user", Content: "/helper now"}},
		UserContent:    "/helper now",
		ConversationID: "conv-1",
		TurnID:         "turn-1",
		ActiveProfile:  profile,
	})

	if result.Err != nil {
		t.Fatalf("PrepareMessages returned error: %v", result.Err)
	}
	if result.InvokedSkillSlug != "" || result.InvokedExecutionContext != nil || result.InvokedScope != nil {
		t.Fatalf("slash skill should not be reported/applied without provider block: slug=%q ec=%+v scope=%+v", result.InvokedSkillSlug, result.InvokedExecutionContext, result.InvokedScope)
	}
	if em.findSkillLoaded() != nil {
		t.Fatal("skill_loaded should not be emitted when slash_skill provider omits the block")
	}
	if content := promptBuilder.slashSkillContent(); content != "" {
		t.Fatalf("slash skill block should be omitted when provider is disabled: %q", content)
	}
}

func TestPrepareMessagesDropsCatalogProtocolWhenSkillDeniesCatalog(t *testing.T) {
	skill := &skills.Skill{
		SkillMetadata: skills.SkillMetadata{Name: "helper", DisplayName: "Helper", Description: "Help"},
		Slug:          "helper",
		Content:       "help instructions",
	}
	// tool_catalog é base protegido: só sai por deny EXPLÍCITO da skill (uma
	// allowlist que apenas o omitisse não o removeria). Aqui a denylist o remove,
	// então o protocolo catalog-first também deve cair.
	skill.Tools = &skills.ToolPermissions{Allowed: []string{"read_file"}, Denied: []string{tools.ToolCatalogName}}
	promptBuilder := &capturingPromptBuilder{
		baseEnabledTools:       []string{tools.ToolCatalogName},
		baseToolCallingEnabled: true,
	}
	interactor := NewInteractor(InteractorConfig{
		PromptBuilder: promptBuilder,
		ContextProviders: contextprovider.NewRegistry(
			slashskill.NewContextProvider(),
			fakeToolProtocolProvider{},
		),
		SkillMgr: staticSkillRuntimeManager{
			skills: map[string]*skills.Skill{"helper": skill},
		},
	})
	profile := &profiles.Profile{}
	profile.Chat.EnabledSkills = []string{"helper"}

	result := interactor.PrepareMessages(context.Background(), PrepareMessagesRequest{
		Messages:       []llm.Message{{Role: "user", Content: "/helper"}},
		UserContent:    "/helper",
		ConversationID: "conv-1",
		ActiveProfile:  profile,
	})

	if result.Err != nil {
		t.Fatalf("PrepareMessages returned error: %v", result.Err)
	}
	if result.InvokedExecutionContext == nil || !containsSkillTool(result.InvokedExecutionContext.AllowedTools, "read_file") {
		t.Fatalf("esperava execution context com allowlist do skill, got %+v", result.InvokedExecutionContext)
	}
	if hasContextBlock(promptBuilder.contextBlocks, "tool_protocol", "tool_selection_protocol") {
		t.Fatal("prompt não deve instruir catalog-first quando o skill nega explicitamente tool_catalog")
	}
}

// Allowlist que OMITE tool_catalog não o remove (base protegido): o protocolo
// catalog-first permanece coerente com as tools disponíveis no turno. Trava a
// regressão do bug em que a allowlist da skill amputava o control-plane.
func TestPrepareMessagesKeepsCatalogProtocolWhenAllowlistOmitsProtectedCatalog(t *testing.T) {
	skill := &skills.Skill{
		SkillMetadata: skills.SkillMetadata{Name: "helper", DisplayName: "Helper", Description: "Help"},
		Slug:          "helper",
		Content:       "help instructions",
	}
	// Allowlist focada no domínio, sem tool_catalog: por ser base protegido, ele
	// permanece disponível e o protocolo catalog-first continua no prompt.
	skill.Tools = &skills.ToolPermissions{Allowed: []string{"read_file"}}
	promptBuilder := &capturingPromptBuilder{
		baseEnabledTools:       []string{tools.ToolCatalogName},
		baseToolCallingEnabled: true,
	}
	interactor := NewInteractor(InteractorConfig{
		PromptBuilder: promptBuilder,
		ContextProviders: contextprovider.NewRegistry(
			slashskill.NewContextProvider(),
			fakeToolProtocolProvider{},
		),
		SkillMgr: staticSkillRuntimeManager{
			skills: map[string]*skills.Skill{"helper": skill},
		},
	})
	profile := &profiles.Profile{}
	profile.Chat.EnabledSkills = []string{"helper"}

	result := interactor.PrepareMessages(context.Background(), PrepareMessagesRequest{
		Messages:       []llm.Message{{Role: "user", Content: "/helper"}},
		UserContent:    "/helper",
		ConversationID: "conv-1",
		ActiveProfile:  profile,
	})

	if result.Err != nil {
		t.Fatalf("PrepareMessages returned error: %v", result.Err)
	}
	if !hasContextBlock(promptBuilder.contextBlocks, "tool_protocol", "tool_selection_protocol") {
		t.Fatal("prompt deve manter catalog-first quando a allowlist apenas omite o tool_catalog protegido")
	}
}

func TestPrepareMessagesKeepsCatalogProtocolWhenSkillAllowsCatalog(t *testing.T) {
	skill := &skills.Skill{
		SkillMetadata: skills.SkillMetadata{Name: "helper", DisplayName: "Helper", Description: "Help"},
		Slug:          "helper",
		Content:       "help instructions",
	}
	// Allowlist inclui tool_catalog: catalog-first permanece coerente.
	skill.Tools = &skills.ToolPermissions{Allowed: []string{tools.ToolCatalogName, "read_file"}}
	promptBuilder := &capturingPromptBuilder{
		baseEnabledTools:       []string{tools.ToolCatalogName},
		baseToolCallingEnabled: true,
	}
	interactor := NewInteractor(InteractorConfig{
		PromptBuilder: promptBuilder,
		ContextProviders: contextprovider.NewRegistry(
			slashskill.NewContextProvider(),
			fakeToolProtocolProvider{},
		),
		SkillMgr: staticSkillRuntimeManager{
			skills: map[string]*skills.Skill{"helper": skill},
		},
	})
	profile := &profiles.Profile{}
	profile.Chat.EnabledSkills = []string{"helper"}

	result := interactor.PrepareMessages(context.Background(), PrepareMessagesRequest{
		Messages:       []llm.Message{{Role: "user", Content: "/helper"}},
		UserContent:    "/helper",
		ConversationID: "conv-1",
		ActiveProfile:  profile,
	})

	if result.Err != nil {
		t.Fatalf("PrepareMessages returned error: %v", result.Err)
	}
	if !hasContextBlock(promptBuilder.contextBlocks, "tool_protocol", "tool_selection_protocol") {
		t.Fatal("prompt deve manter o protocolo catalog-first quando o skill permite tool_catalog")
	}
}

func containsSkillTool(list []string, name string) bool {
	for _, item := range list {
		if item == name {
			return true
		}
	}
	return false
}

func TestPrepareMessagesDoesNotReportSlashSkillLoadedWithoutPromptBuilder(t *testing.T) {
	em := &spyEmitter{}
	skill := &skills.Skill{
		SkillMetadata: skills.SkillMetadata{Name: "helper", DisplayName: "Helper", Description: "Help"},
		Slug:          "helper",
		Content:       "help instructions",
	}
	skill.Tools = &skills.ToolPermissions{Allowed: []string{"web_fetch"}}
	interactor := NewInteractor(InteractorConfig{
		Emitter:          em,
		ContextProviders: contextprovider.NewRegistry(slashskill.NewContextProvider()),
		SkillMgr: staticSkillRuntimeManager{
			skills: map[string]*skills.Skill{"helper": skill},
		},
	})
	profile := &profiles.Profile{}
	profile.Chat.EnabledSkills = []string{"helper"}

	result := interactor.PrepareMessages(context.Background(), PrepareMessagesRequest{
		Messages:       []llm.Message{{Role: "user", Content: "/helper now"}},
		UserContent:    "/helper now",
		ConversationID: "conv-1",
		TurnID:         "turn-1",
		ActiveProfile:  profile,
	})

	if result.Err != nil {
		t.Fatalf("PrepareMessages returned error: %v", result.Err)
	}
	if result.InvokedSkillSlug != "" || result.InvokedExecutionContext != nil || result.InvokedScope != nil {
		t.Fatalf("slash skill should not be reported/applied without prompt builder: slug=%q ec=%+v scope=%+v", result.InvokedSkillSlug, result.InvokedExecutionContext, result.InvokedScope)
	}
	if em.findSkillLoaded() != nil {
		t.Fatal("skill_loaded should not be emitted when prompt builder cannot inject slash_skill")
	}
}

func TestPrepareMessagesMarksTurnContextTargetByTurnID(t *testing.T) {
	promptBuilder := &capturingPromptBuilder{}
	interactor := NewInteractor(InteractorConfig{
		PromptBuilder:    promptBuilder,
		ContextProviders: contextprovider.NewRegistry(slashskill.NewContextProvider()),
	})

	result := interactor.PrepareMessages(context.Background(), PrepareMessagesRequest{
		Messages: []llm.Message{
			{Role: "user", MessageID: "retry-target", Content: "retry this"},
			{Role: "assistant", Content: "old answer"},
			{Role: "user", MessageID: "later", Content: "newer message"},
		},
		UserContent:    "retry this",
		ConversationID: "conv-1",
		TurnID:         "retry-target",
		ActiveProfile:  &profiles.Profile{},
	})

	if result.Err != nil {
		t.Fatalf("PrepareMessages returned error: %v", result.Err)
	}
	if len(promptBuilder.messages) != 3 {
		t.Fatalf("len(messages) = %d, want 3", len(promptBuilder.messages))
	}
	if !promptBuilder.messages[0].TurnContextTarget {
		t.Fatalf("retry target should be marked: %+v", promptBuilder.messages[0])
	}
	if promptBuilder.messages[2].TurnContextTarget {
		t.Fatalf("later user message should not be marked: %+v", promptBuilder.messages[2])
	}
}

func TestPrepareMessagesBuildsSurfaceContextFromChatParams(t *testing.T) {
	promptBuilder := &capturingPromptBuilder{}
	interactor := NewInteractor(InteractorConfig{
		PromptBuilder:    promptBuilder,
		ContextProviders: contextprovider.NewRegistry(workspace.NewSurfaceContextProvider()),
	})

	selectedText := "texto selecionado que deve chegar ao backend"
	result := interactor.PrepareMessages(context.Background(), PrepareMessagesRequest{
		Messages:       []llm.Message{{Role: "user", Content: "explique isto", MessageID: "turn-1"}},
		UserContent:    "explique isto",
		ConversationID: "conv-1",
		TurnID:         "turn-1",
		Params: llm.ChatParams{
			TabType: "editor",
			SurfaceContextJSON: `{
				"surfaceType": "editor",
				"surfaceId": "tab-editor",
				"snapshotVersion": "editor:tab-editor:1",
				"selection": {
					"kind": "text",
					"text": "` + selectedText + `",
					"explicit": true
				}
			}`,
		},
	})

	if result.Err != nil {
		t.Fatalf("PrepareMessages returned error: %v", result.Err)
	}
	if len(promptBuilder.contextBlocks) != 1 {
		t.Fatalf("contextBlocks = %+v, want only surface context", promptBuilder.contextBlocks)
	}
	block := promptBuilder.contextBlocks[0]
	if block.Provider != "surface_context" || block.Name != "surface_context" {
		t.Fatalf("unexpected surface context block: %+v", block)
	}
	if !strings.Contains(block.Content, `<selection kind="text" explicit="true">`+selectedText+`</selection>`) {
		t.Fatalf("surface context should contain selected text, got %q", block.Content)
	}
}

func TestPrepareMessagesInjectsLinkedTaskListsAsDynamicContext(t *testing.T) {
	promptBuilder := &capturingPromptBuilder{}
	taskListSkill := &skills.Skill{
		SkillMetadata: skills.SkillMetadata{Name: "tasklist-manager", DisplayName: "Task List Manager"},
		Slug:          "tasklist-manager",
		Content:       "tasklist instructions",
	}
	interactor := NewInteractor(InteractorConfig{
		PromptBuilder:    promptBuilder,
		ContextProviders: contextprovider.NewRegistry(tasklist.NewContextProvider()),
		SkillMgr: staticSkillRuntimeManager{
			skills: map[string]*skills.Skill{"tasklist-manager": taskListSkill},
		},
		LinkedTaskLists: func(_ context.Context, conversationID string) []contextprovider.LinkedTaskList {
			if conversationID != "conv-1" {
				t.Fatalf("conversationID = %q, want conv-1", conversationID)
			}
			return []contextprovider.LinkedTaskList{{
				ID:          "list-1",
				Title:       "Sprint",
				Description: "Current sprint",
				Tasks: []contextprovider.LinkedTask{{
					ID:         "task-1",
					Title:      "Fix login",
					Status:     "Doing",
					StatusIcon: "*",
				}},
			}}
		},
	})
	profile := &profiles.Profile{}
	profile.Chat.EnabledSkills = []string{"tasklist-manager"}

	result := interactor.PrepareMessages(context.Background(), PrepareMessagesRequest{
		Messages:       []llm.Message{{Role: "user", Content: "status"}},
		UserContent:    "status",
		ConversationID: "conv-1",
		ActiveProfile:  profile,
	})

	if result.Err != nil {
		t.Fatalf("PrepareMessages returned error: %v", result.Err)
	}
	if len(promptBuilder.contextBlocks) != 1 {
		t.Fatalf("expected one tasklist context block, got %#v", promptBuilder.contextBlocks)
	}
	block := promptBuilder.contextBlocks[0]
	if block.Provider != "tasklist" || block.Name != "linked_task_lists" {
		t.Fatalf("unexpected context block: %+v", block)
	}
	if !strings.Contains(block.Content, "<linked_task_lists>") ||
		!strings.Contains(block.Content, "Sprint (ID: list-1)") ||
		!strings.Contains(block.Content, "| * Doing | Fix login | task-1 |") {
		t.Fatalf("linked task list context missing expected content: %q", block.Content)
	}
}

func TestPrepareMessagesInjectsConversationSummaryContextProvider(t *testing.T) {
	promptBuilder := &capturingPromptBuilder{}
	interactor := NewInteractor(InteractorConfig{
		PromptBuilder:    promptBuilder,
		ContextProviders: contextprovider.NewRegistry(conversation.NewContextProvider()),
	})

	result := interactor.PrepareMessages(context.Background(), PrepareMessagesRequest{
		Messages:            []llm.Message{{Role: "user", Content: "continue"}},
		UserContent:         "continue",
		ConversationID:      "conv-1",
		ConversationSummary: "O usuário quer migrar conversation_summary para provider.",
		ActiveProfile:       &profiles.Profile{},
	})

	if result.Err != nil {
		t.Fatalf("PrepareMessages returned error: %v", result.Err)
	}
	if len(promptBuilder.contextBlocks) != 1 {
		t.Fatalf("expected one conversation context block, got %#v", promptBuilder.contextBlocks)
	}
	block := promptBuilder.contextBlocks[0]
	if block.Provider != "conversation" || block.Name != "conversation_summary" {
		t.Fatalf("unexpected context block: %+v", block)
	}
	if block.Volatility != contextprovider.VolatilityRolling {
		t.Fatalf("block volatility = %q, want %q", block.Volatility, contextprovider.VolatilityRolling)
	}
	if !strings.Contains(block.Content, "migrar conversation_summary") {
		t.Fatalf("summary content missing from block: %q", block.Content)
	}
}

func TestPrepareMessagesOmitsProfileDisabledContextProvider(t *testing.T) {
	promptBuilder := &capturingPromptBuilder{}
	taskListSkill := &skills.Skill{
		SkillMetadata: skills.SkillMetadata{Name: "tasklist-manager", DisplayName: "Task List Manager"},
		Slug:          "tasklist-manager",
		Content:       "tasklist instructions",
	}
	interactor := NewInteractor(InteractorConfig{
		PromptBuilder:    promptBuilder,
		ContextProviders: contextprovider.NewRegistry(tasklist.NewContextProvider()),
		SkillMgr: staticSkillRuntimeManager{
			skills: map[string]*skills.Skill{"tasklist-manager": taskListSkill},
		},
		LinkedTaskLists: func(_ context.Context, _ string) []contextprovider.LinkedTaskList {
			return []contextprovider.LinkedTaskList{{ID: "list-1", Title: "Sprint"}}
		},
	})
	disabled := false
	profile := &profiles.Profile{
		ContextProviders: map[string]profiles.ContextProviderProfileConfig{
			"tasklist": {Enabled: &disabled},
		},
	}
	profile.Chat.EnabledSkills = []string{"tasklist-manager"}

	result := interactor.PrepareMessages(context.Background(), PrepareMessagesRequest{
		Messages:       []llm.Message{{Role: "user", Content: "status"}},
		UserContent:    "status",
		ConversationID: "conv-1",
		ActiveProfile:  profile,
	})

	if result.Err != nil {
		t.Fatalf("PrepareMessages returned error: %v", result.Err)
	}
	if len(promptBuilder.contextBlocks) != 0 {
		t.Fatalf("expected no context blocks when provider is disabled, got %#v", promptBuilder.contextBlocks)
	}
}

func TestPrepareMessagesOmitsLinkedTaskListsWhenSkillsDisabled(t *testing.T) {
	promptBuilder := &capturingPromptBuilder{}
	taskListSkill := &skills.Skill{
		SkillMetadata: skills.SkillMetadata{Name: "tasklist-manager", DisplayName: "Task List Manager"},
		Slug:          "tasklist-manager",
		Content:       "tasklist instructions",
	}
	interactor := NewInteractor(InteractorConfig{
		PromptBuilder:    promptBuilder,
		ContextProviders: contextprovider.NewRegistry(tasklist.NewContextProvider()),
		SkillMgr: staticSkillRuntimeManager{
			skills: map[string]*skills.Skill{"tasklist-manager": taskListSkill},
		},
		LinkedTaskLists: func(_ context.Context, _ string) []contextprovider.LinkedTaskList {
			t.Fatal("LinkedTaskLists should not be resolved when skills are disabled")
			return nil
		},
	})
	profile := &profiles.Profile{}
	profile.Chat.DisableSkills = true

	result := interactor.PrepareMessages(context.Background(), PrepareMessagesRequest{
		Messages:       []llm.Message{{Role: "user", Content: "status"}},
		UserContent:    "status",
		ConversationID: "conv-1",
		ActiveProfile:  profile,
	})

	if result.Err != nil {
		t.Fatalf("PrepareMessages returned error: %v", result.Err)
	}
	if len(promptBuilder.contextBlocks) != 0 {
		t.Fatalf("expected no tasklist context when skills are disabled, got %#v", promptBuilder.contextBlocks)
	}
}

func TestPrepareMessagesOmitsLinkedTaskListsWhenTasklistSkillDisabled(t *testing.T) {
	promptBuilder := &capturingPromptBuilder{}
	taskListSkill := &skills.Skill{
		SkillMetadata: skills.SkillMetadata{Name: "tasklist-manager", DisplayName: "Task List Manager"},
		Slug:          "tasklist-manager",
		Content:       "tasklist instructions",
	}
	interactor := NewInteractor(InteractorConfig{
		PromptBuilder:    promptBuilder,
		ContextProviders: contextprovider.NewRegistry(tasklist.NewContextProvider()),
		SkillMgr: staticSkillRuntimeManager{
			skills: map[string]*skills.Skill{"tasklist-manager": taskListSkill},
		},
		LinkedTaskLists: func(_ context.Context, _ string) []contextprovider.LinkedTaskList {
			t.Fatal("LinkedTaskLists should not be resolved when tasklist-manager is disabled")
			return nil
		},
	})
	profile := &profiles.Profile{}
	profile.Chat.EnabledSkills = []string{"other-skill"}

	result := interactor.PrepareMessages(context.Background(), PrepareMessagesRequest{
		Messages:       []llm.Message{{Role: "user", Content: "status"}},
		UserContent:    "status",
		ConversationID: "conv-1",
		ActiveProfile:  profile,
	})

	if result.Err != nil {
		t.Fatalf("PrepareMessages returned error: %v", result.Err)
	}
	if len(promptBuilder.contextBlocks) != 0 {
		t.Fatalf("expected no tasklist context when tasklist-manager is disabled, got %#v", promptBuilder.contextBlocks)
	}
}

func TestPrepareMessagesOmitsLinkedTaskListsWithoutContextProviders(t *testing.T) {
	promptBuilder := &capturingPromptBuilder{}
	taskListSkill := &skills.Skill{
		SkillMetadata: skills.SkillMetadata{Name: "tasklist-manager", DisplayName: "Task List Manager"},
		Slug:          "tasklist-manager",
		Content:       "tasklist instructions",
	}
	interactor := NewInteractor(InteractorConfig{
		PromptBuilder: promptBuilder,
		SkillMgr: staticSkillRuntimeManager{
			skills: map[string]*skills.Skill{"tasklist-manager": taskListSkill},
		},
		LinkedTaskLists: func(_ context.Context, _ string) []contextprovider.LinkedTaskList {
			t.Fatal("LinkedTaskLists should not be resolved without ContextProviders")
			return nil
		},
	})
	profile := &profiles.Profile{}
	profile.Chat.EnabledSkills = []string{"tasklist-manager"}

	result := interactor.PrepareMessages(context.Background(), PrepareMessagesRequest{
		Messages:       []llm.Message{{Role: "user", Content: "status"}},
		UserContent:    "status",
		ConversationID: "conv-1",
		ActiveProfile:  profile,
	})

	if result.Err != nil {
		t.Fatalf("PrepareMessages returned error: %v", result.Err)
	}
	if len(promptBuilder.contextBlocks) != 0 {
		t.Fatalf("expected no tasklist context without ContextProviders, got %#v", promptBuilder.contextBlocks)
	}
}

func TestPrepareMessagesOmitsLinkedTaskListsWithoutPromptBuilder(t *testing.T) {
	taskListSkill := &skills.Skill{
		SkillMetadata: skills.SkillMetadata{Name: "tasklist-manager", DisplayName: "Task List Manager"},
		Slug:          "tasklist-manager",
		Content:       "tasklist instructions",
	}
	interactor := NewInteractor(InteractorConfig{
		ContextProviders: contextprovider.NewRegistry(tasklist.NewContextProvider()),
		SkillMgr: staticSkillRuntimeManager{
			skills: map[string]*skills.Skill{"tasklist-manager": taskListSkill},
		},
		LinkedTaskLists: func(_ context.Context, _ string) []contextprovider.LinkedTaskList {
			t.Fatal("LinkedTaskLists should not be resolved without PromptBuilder")
			return nil
		},
	})
	profile := &profiles.Profile{}
	profile.Chat.EnabledSkills = []string{"tasklist-manager"}

	result := interactor.PrepareMessages(context.Background(), PrepareMessagesRequest{
		Messages:       []llm.Message{{Role: "user", Content: "status"}},
		UserContent:    "status",
		ConversationID: "conv-1",
		ActiveProfile:  profile,
	})

	if result.Err != nil {
		t.Fatalf("PrepareMessages returned error: %v", result.Err)
	}
	if got := len(result.Messages); got != 1 {
		t.Fatalf("len(result.Messages) = %d, want original message only", got)
	}
}

func TestPrepareMessagesRejectsDisabledSkill(t *testing.T) {
	em := &spyEmitter{}
	skill := &skills.Skill{
		SkillMetadata: skills.SkillMetadata{Name: "disabled", DisplayName: "Disabled", Description: "Disabled"},
		Slug:          "disabled",
		Content:       "disabled instructions",
	}
	interactor := NewInteractor(InteractorConfig{
		Emitter: em,
		SkillMgr: staticSkillRuntimeManager{
			skills: map[string]*skills.Skill{"disabled": skill},
		},
	})
	profile := &profiles.Profile{}
	profile.Chat.EnabledSkills = []string{"other"}

	result := interactor.PrepareMessages(context.Background(), PrepareMessagesRequest{
		Messages:       []llm.Message{{Role: "user", Content: "/disabled"}},
		UserContent:    "/disabled",
		ConversationID: "conv-1",
		TurnID:         "turn-1",
		ActiveProfile:  profile,
	})

	if result.Err == nil {
		t.Fatal("expected disabled skill error")
	}
	if em.findError() == nil {
		t.Fatal("expected chat:error event")
	}
	if em.findSkillLoaded() != nil {
		t.Fatal("disabled skill must not emit skill_loaded")
	}
}

func testParameterPointer[T any](value T) *T { return &value }

func TestPrepareContext_ModeloDaAbaPreservaIDExato(t *testing.T) {
	mgr := setupProfileTestEnv(t)
	profile := profiles.DefaultProfile()
	profile.Name = "Modelo exato"
	profile.Chat.Model = "default"
	profile.Chat.LLMProvider = "provedor"
	slug, err := mgr.Create(profile)
	if err != nil {
		t.Fatal(err)
	}
	for _, model := range []string{" team/private ", "team/private", "   "} {
		t.Run(model, func(t *testing.T) {
			interactor := NewInteractor(InteractorConfig{Emitter: &spyEmitter{}, ConvRepo: &convRepoDeTitulo{conv: &Conversation{ProfileSlug: slug}}, ProfileMgr: mgr, Workspace: staticWorkspaceProvider{ws: &workspace.Workspace{ID: "ws", Tabs: workspace.TabsState{Items: []workspace.Tab{{ID: "tab", Type: workspace.TabTypeChat, ConversationID: "conv", ModelOverride: model, ModelProvider: "provedor"}}}}}})
			prepared, err := interactor.PrepareContext(t.Context(), PrepareContextRequest{ConversationID: "conv", Source: "wails", DefaultModel: "default", Params: ChatParams{SurfaceTabID: "tab"}})
			if err != nil {
				t.Fatal(err)
			}
			want := model
			if model == "   " {
				want = "default"
			}
			if prepared.Params.Model != want {
				t.Fatalf("model=%q want=%q", prepared.Params.Model, want)
			}
		})
	}
}

func TestSlashCommandRequiresActiveProviderAndShellAccess(t *testing.T) {
	for _, tc := range []struct {
		name                         string
		enabled, allowShell, wantRun bool
		budget                       int
	}{{"ativo", true, true, true, 0}, {"provider desativado", false, true, false, 0}, {"perfil sem shell", true, false, false, 0}, {"bloco sem orçamento", true, true, false, 1}} {
		t.Run(tc.name, func(t *testing.T) {
			s := &skills.Skill{Slug: "helper", SkillMetadata: skills.SkillMetadata{Name: "helper"}, Content: "!echo report"}
			s.Tools = &skills.ToolPermissions{BashCommands: &skills.BashCommands{Allowed: []string{"echo"}}}
			count := 0
			i := NewInteractor(InteractorConfig{PromptBuilder: &capturingPromptBuilder{}, ContextProviders: contextprovider.NewRegistry(slashskill.NewContextProvider()), SkillMgr: staticSkillRuntimeManager{skills: map[string]*skills.Skill{"helper": s}}, SkillCommands: func(ctx context.Context, skill *skills.Skill, command string) (string, error) {
				count++
				return "report", nil
			}})
			profile := &profiles.Profile{ContextProviders: map[string]profiles.ContextProviderProfileConfig{"slash_skill": {Enabled: &tc.enabled, Budget: tc.budget}}}
			result := i.PrepareMessages(context.Background(), PrepareMessagesRequest{Messages: []llm.Message{{Role: "user", Content: "/helper"}}, UserContent: "/helper", ConversationID: "conv", TurnID: "turn", ActiveProfile: profile, AllowSkillShell: tc.allowShell})
			if tc.wantRun && (count != 1 || result.Err != nil) {
				t.Fatalf("calls=%d err=%v", count, result.Err)
			}
			if !tc.wantRun && (count != 0 || result.Err == nil) {
				t.Fatalf("calls=%d err=%v", count, result.Err)
			}
		})
	}
}

func TestPrepareContextUsesInstalledConversationProfile(t *testing.T) {
	manager := setupProfileTestEnv(t)
	db, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "profile.db")), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	conn, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	if err := db.AutoMigrate(&database.PluginInstallation{}, &database.PluginTemplateBinding{}, &database.PluginJobBinding{}, &database.PluginProfileActivation{}); err != nil {
		t.Fatal(err)
	}
	install := database.PluginInstallation{UserID: "alice", Origin: "local", Name: "example", Digest: "v1"}
	if err := db.Create(&install).Error; err != nil {
		t.Fatal(err)
	}
	row := database.PluginProfileActivation{InstallationID: install.ID, ComponentKey: "profiles/test", Digest: "v1", Slug: "plugin--12345678-1234-4234-8234-123456789abc", Definition: []byte(`{"name":"Portable","chat":{"llm_provider":"$default","response_timeout":60,"disable_skills":true,"disable_tools":true,"max_tokens":123}}`)}
	if err := db.Create(&row).Error; err != nil {
		t.Fatal(err)
	}
	manager.SetPluginSource(plugins.NewInventory(db))
	conversation := &Conversation{Title: "Conversa existente"}
	inter := NewInteractor(InteractorConfig{Emitter: &spyEmitter{}, ConvRepo: &convRepoDeTitulo{conv: conversation}, ProfileMgr: manager, Workspace: staticWorkspaceProvider{ws: &workspace.Workspace{Tabs: workspace.TabsState{Active: "tab", Items: []workspace.Tab{{ID: "tab", Type: workspace.TabTypeChat, ConversationID: "conv"}}}}}})
	req := PrepareContextRequest{ConversationID: "conv", Source: "wails", Params: ChatParams{SurfaceTabID: "tab"}}
	ctx := database.WithUserID(t.Context(), "alice")
	// Uma aba antiga e um cliente antigo ainda podem enviar o perfil anterior.
	req.Params.ProfileSlug = row.Slug
	legacy, err := inter.PrepareContext(ctx, req)
	if err != nil || legacy.Params.ProfileSlug != manager.GetActiveSlug() {
		t.Fatalf("conversa sem escolha deve usar o padrão: %v, %v", legacy, err)
	}
	conversation.ProfileSlug = row.Slug
	resp, err := inter.PrepareContext(ctx, req)
	if err != nil || resp.Params.ProfileSlug != row.Slug || *resp.Params.MaxTokens != 123 {
		t.Fatal(resp, err)
	}
	if resp, err := inter.PrepareContext(database.WithUserID(t.Context(), "bob"), req); err == nil || resp != nil {
		t.Fatal("foreign conversation profile", resp, err)
	}
	if err := db.Delete(&row).Error; err != nil {
		t.Fatal(err)
	}
	if resp, err := inter.PrepareContext(ctx, req); err == nil || resp != nil {
		t.Fatal("revoked conversation profile", resp, err)
	}
}

func TestPrepareMessagesBaseSkillRefusalPreservesOriginAndMessages(t *testing.T) {
	denied := contextprovider.ErrCommandRefused
	origin := ports.NewChatSurfaceOrigin("conversation", "session", "surface", "chat", "tab")
	source := staticSkillRuntimeManager{skills: map[string]*skills.Skill{"base": {Slug: "base", Content: "!echo test", SkillMetadata: skills.SkillMetadata{Name: "base", Tools: &skills.ToolPermissions{BashCommands: &skills.BashCommands{Allowed: []string{"echo"}}}}}}}
	emitter := &spyEmitter{}
	runner := func(ctx context.Context, _ *skills.Skill, _ string) (string, error) {
		inv, _ := invocationctx.Get(ctx)
		if inv.Source != "cli" || inv.SurfaceTabID != "tab" || inv.ProfileSlug != "profile" {
			t.Fatalf("lost origin: %+v", inv)
		}
		return "", denied
	}
	i := NewInteractor(InteractorConfig{Emitter: emitter, SkillMgr: source, ContextProviders: contextprovider.NewRegistry(skills.NewContextProvider(source)), PromptBuilder: &capturingPromptBuilder{baseToolCallingEnabled: true}, SkillCommands: runner})
	profile := &profiles.Profile{}
	profile.Chat.EnabledSkills = []string{"base"}
	ctx := invocationctx.With(t.Context(), invocationctx.InvocationContext{Source: "cli", SurfaceTabID: "tab", ProfileSlug: "profile"})
	msgs := []llm.Message{{Role: "user", Content: "hello"}}
	result := i.PrepareMessages(ctx, PrepareMessagesRequest{Messages: msgs, ConversationID: "conversation", TurnID: "turn", UserContent: "hello", ActiveProfile: profile, AllowSkillShell: true, SurfaceOrigin: origin})
	event := emitter.findError()
	if !errors.Is(result.Err, denied) || len(result.Messages) != 1 || result.Messages[0].Content != "hello" || event == nil || event.Error != denied.Error() || event.ConversationID != "conversation" || event.SurfaceOrigin != origin {
		t.Fatalf("result=%+v event=%+v", result, event)
	}
}

type missingSupportFiles struct {
	staticSkillRuntimeManager
	listings int
}

func (m *missingSupportFiles) GetSkillFiles(slug string) ([]string, error) {
	if slug == "helper" {
		m.listings++
		return nil, os.ErrPermission
	}
	return m.staticSkillRuntimeManager.GetSkillFiles(slug)
}

func TestPrepareMessagesDeduplicatesSlashAndCatalogWarningPerAttempt(t *testing.T) {
	var logs bytes.Buffer
	original := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelWarn})))
	t.Cleanup(func() { slog.SetDefault(original) })

	src := &missingSupportFiles{staticSkillRuntimeManager: staticSkillRuntimeManager{skills: map[string]*skills.Skill{
		"base":   {Slug: "base", SkillMetadata: skills.SkillMetadata{Name: "base"}, Content: "instruções base"},
		"helper": {Slug: "helper", SkillMetadata: skills.SkillMetadata{Name: "helper"}, Content: "instruções por barra"},
	}}}
	builder := &capturingPromptBuilder{baseToolCallingEnabled: true, baseEnabledTools: []string{"load_skill"}}
	i := NewInteractor(InteractorConfig{SkillMgr: src, ContextProviders: contextprovider.NewRegistry(skills.NewContextProvider(src), slashskill.NewContextProvider()), PromptBuilder: builder,
		SkillCommands: func(context.Context, *skills.Skill, string) (string, error) {
			t.Fatal("skill textual executou comando")
			return "", nil
		},
	})
	profile := &profiles.Profile{}
	profile.Chat.EnabledSkills = []string{"base", "helper"}
	req := PrepareMessagesRequest{Messages: []llm.Message{{Role: "user", Content: "/helper"}}, UserContent: "/helper", ConversationID: "conv", TurnID: "turn", ActiveProfile: profile, AllowSkillShell: true}
	for range 2 {
		logs.Reset()
		src.listings = 0
		result := i.PrepareMessages(t.Context(), req)
		if result.Err != nil || !strings.Contains(builder.slashSkillContent(), "instruções por barra") || src.listings < 2 {
			t.Fatalf("resultado=%+v listagens=%d blocos=%+v", result, src.listings, builder.contextBlocks)
		}
		catalogIncludesHelper := false
		for _, block := range builder.contextBlocks {
			if block.Name == "available_skills" && strings.Contains(block.Content, "Identifier: `helper`") {
				catalogIncludesHelper = true
			}
		}
		if !catalogIncludesHelper || strings.Count(logs.String(), "Listagem de arquivos de apoio indisponível") != 1 || !strings.Contains(logs.String(), "skill=helper") {
			t.Fatalf("catálogo=%t avisos=%s", catalogIncludesHelper, logs.String())
		}
	}
}

func TestBaseRefusalPrecedesSlashCommand(t *testing.T) {
	base := &skills.Skill{Slug: "base", Content: "!echo base", SkillMetadata: skills.SkillMetadata{Name: "base", Tools: &skills.ToolPermissions{BashCommands: &skills.BashCommands{Allowed: []string{"echo"}}}}}
	slash := *base
	slash.Slug = "helper"
	slash.Name = "helper"
	slash.Content = "!echo slash"
	src := staticSkillRuntimeManager{skills: map[string]*skills.Skill{"base": base, "helper": &slash}}
	profile := &profiles.Profile{}
	profile.Chat.EnabledSkills = []string{"base", "helper"}
	var calls []string
	i := NewInteractor(InteractorConfig{SkillMgr: src, ContextProviders: contextprovider.NewRegistry(skills.NewContextProvider(src), slashskill.NewContextProvider()), PromptBuilder: &capturingPromptBuilder{baseToolCallingEnabled: true}, SkillCommands: func(ctx context.Context, s *skills.Skill, cmd string) (string, error) {
		calls = append(calls, s.Slug)
		return "", contextprovider.ErrCommandRefused
	}})
	msgs := []llm.Message{{Role: "user", Content: "/helper"}}
	result := i.PrepareMessages(t.Context(), PrepareMessagesRequest{Messages: msgs, ConversationID: "conv", TurnID: "turn", UserContent: "/helper", ActiveProfile: profile, AllowSkillShell: true})
	if !errors.Is(result.Err, contextprovider.ErrCommandRefused) || strings.Join(calls, ",") != "base" {
		t.Fatalf("calls=%v err=%v", calls, result.Err)
	}
	calls = nil
	slash.Tools = &skills.ToolPermissions{Denied: []string{"run_command"}, BashCommands: base.Tools.BashCommands}
	result = i.PrepareMessages(t.Context(), PrepareMessagesRequest{Messages: msgs, ConversationID: "conv", TurnID: "turn", UserContent: "/helper", ActiveProfile: profile, AllowSkillShell: true})
	if result.Err == nil || len(calls) != 0 {
		t.Fatalf("barra incompatível: calls=%v err=%v", calls, result.Err)
	}
}

func TestPrepareMessagesStopsWhenRequiredSkillIsRevoked(t *testing.T) {
	src := staticSkillRuntimeManager{skills: map[string]*skills.Skill{"other": {Slug: "other", Content: "secondary instructions"}}}
	i := NewInteractor(InteractorConfig{SkillMgr: src, PromptBuilder: &capturingPromptBuilder{}})
	profile := &profiles.Profile{}
	profile.Chat.EnabledSkills = []string{skills.PluginGrantPrefix + "revoked", "other"}
	res := i.PrepareMessages(t.Context(), PrepareMessagesRequest{Messages: []llm.Message{{Role: "user", Content: "hello"}}, UserContent: "hello", ConversationID: "conv", TurnID: "turn", ActiveProfile: profile})
	if !errors.Is(res.Err, contextprovider.ErrRequiredSkillUnavailable) {
		t.Fatalf("turno com concessão revogada: %v", res.Err)
	}
}

func TestPrepareMessagesRejectsUnreadableCatalogWithRequiredSkill(t *testing.T) {
	i := NewInteractor(InteractorConfig{SkillMgr: failingSkillRuntimeManager{}, PromptBuilder: &capturingPromptBuilder{}})
	profile := &profiles.Profile{}
	profile.Chat.EnabledSkills = []string{skills.PluginGrantPrefix + "required"}
	res := i.PrepareMessages(t.Context(), PrepareMessagesRequest{Messages: []llm.Message{{Role: "user", Content: "hello"}}, UserContent: "hello", ConversationID: "conv", TurnID: "turn", ActiveProfile: profile})
	if !errors.Is(res.Err, contextprovider.ErrRequiredSkillUnavailable) {
		t.Fatal(res.Err)
	}
}
