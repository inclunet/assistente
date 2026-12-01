package usecases_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"assistente/internal/agent"
	"assistente/internal/chat"
	"assistente/internal/core/usecases"
	"assistente/internal/database"

	"assistente/internal/llm"
	"assistente/internal/messaging"
	"assistente/internal/pluginpackage"
	"assistente/internal/plugins"
	"assistente/internal/prompt"
	"assistente/internal/providers"
	"assistente/internal/skills"
	"assistente/internal/subagent"
	"assistente/internal/toolinvocations"
	"assistente/internal/tools"
	"assistente/internal/tools/invocationctx"
	"gorm.io/gorm"
)

type countedAgentTool struct {
	name  string
	calls atomic.Int32
}

func (p *countedAgentTool) Name() string        { return p.name }
func (p *countedAgentTool) Description() string { return p.name }
func (p *countedAgentTool) Parameters() json.RawMessage {
	return json.RawMessage(`{"type":"object","properties":{}}`)
}
func (p *countedAgentTool) Execute(context.Context, json.RawMessage) (tools.ToolResult, error) {
	p.calls.Add(1)
	return tools.ToolResult{Content: "feito"}, nil
}

type pluginAgentDelivery chan subagent.ParentNotice

func (d pluginAgentDelivery) Deliver(_ context.Context, notice subagent.ParentNotice) error {
	d <- notice
	return nil
}

func TestActivatedPluginAgentPromptAndDispatch(t *testing.T) {
	setupTestDB(t)
	db := database.DB()
	ctx := database.WithUserID(t.Context(), "test-user")
	profileMgr := setupProfileDir(t)
	dir := t.TempDir()
	const replacement = "Instruções exclusivas da segunda revisão."
	const instructions = "Verifique a tarefa usando apenas leitura."
	for key, body := range map[string]string{".claude-plugin/plugin.json": `{"name":"suite"}`, "agents/check.md": "---\nname: review\ndescription: Review\ntools: Read\nmodel: inherit\n---\n" + instructions} {
		file := filepath.Join(dir, filepath.FromSlash(key))
		if err := os.MkdirAll(filepath.Dir(file), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
	}
	inv := plugins.NewInventory(db)
	snap, err := pluginpackage.InspectLocal(dir)
	if err != nil {
		t.Fatal(err)
	}
	admit := func(_ *gorm.DB, commit func() error) error { return commit() }
	row, err := inv.InstallSource(ctx, snap.Origin, snap.Digest, "", nil, admit, func() (*pluginpackage.LocalSnapshot, error) { return snap, nil })
	if err != nil {
		t.Fatal(err)
	}
	if err = inv.SetAgentActive(ctx, row.ID, row.Digest, "agents/check.md", true, admit); err != nil {
		t.Fatal(err)
	}
	components, err := inv.InstalledComponents(ctx, row.ID, row.Digest)
	if err != nil || len(components) != 1 {
		t.Fatal(components, err)
	}
	generation, err := inv.AgentGeneration(ctx, components[0].Slug)
	if err != nil {
		t.Fatal(err)
	}
	parent, err := database.CreateConversationWithContext(ctx, "Principal", "")
	if err != nil {
		t.Fatal(err)
	}
	stranger := database.WithUserID(t.Context(), "other-user")
	if _, err := inv.ResolveAgent(stranger, generation); !errors.Is(err, plugins.ErrAgentInactive) {
		t.Fatalf("outra conta resolveu a geração: %v", err)
	}
	if err := inv.CheckAgent(stranger, generation); !errors.Is(err, gorm.ErrRecordNotFound) {
		t.Fatalf("outra conta recebeu autorização: %v", err)
	}

	read := &countedAgentTool{name: "read_file"}
	write := &countedAgentTool{name: "write_file"}
	registry := tools.NewRegistry()
	registry.MustRegister(read)
	registry.MustRegister(write)
	var requests, revokedCall atomic.Int32
	var afterRevocation, holdNextRequest atomic.Bool
	advertised, release := make(chan struct{}), make(chan struct{})
	releaseRequest := sync.OnceFunc(func() { close(release) })
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, err := io.ReadAll(r.Body)
		if err != nil {
			t.Error(err)
			return
		}
		var request struct {
			Model    string
			Tools    []struct{ Function struct{ Name string } }
			Messages []json.RawMessage
		}
		if err = json.Unmarshal(raw, &request); err != nil {
			t.Error(err)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		turn := requests.Add(1)
		if afterRevocation.Load() {
			if len(request.Tools) != 0 || !strings.Contains(string(raw), "Analise.") || request.Model != "modelo-herdado" || !strings.Contains(string(raw), instructions) || strings.Contains(string(raw), replacement) {
				t.Errorf("retomada após revogação: %s", raw)
			}
		}
		atDispatch := holdNextRequest.CompareAndSwap(true, false)
		if atDispatch {
			revokedCall.Store(turn)
			if request.Model != "modelo-herdado" || len(request.Tools) != 1 || request.Tools[0].Function.Name != read.name {
				t.Errorf("restrições na retomada ativa: %s", raw)
			}
			close(advertised)
			select {
			case <-release:
			case <-r.Context().Done():
				return
			}
		}
		if turn <= 2 || atDispatch {
			name := read.name
			if turn == 1 {
				if request.Model != "modelo-herdado" || !strings.Contains(string(raw), instructions) || len(request.Tools) != 1 || request.Tools[0].Function.Name != read.name {
					t.Errorf("prompt ou catálogo incorretos: %s", raw)
				}
			} else if !atDispatch {
				name = write.name
			}
			if _, err := fmt.Fprintf(w, "data: "+`{"id":"chatcmpl-test","object":"chat.completion.chunk","model":"teste","choices":[{"index":0,"delta":{"tool_calls":[{"index":0,"id":"call-%d","type":"function","function":{"name":"%s","arguments":"{}"}}]}}]}`+"\n\n", turn, name); err != nil {
				t.Error(err)
				return
			}
			if _, err := fmt.Fprint(w, "data: "+`{"id":"chatcmpl-test","object":"chat.completion.chunk","model":"teste","choices":[{"index":0,"delta":{},"finish_reason":"tool_calls"}]}`+"\n\n"); err != nil {
				t.Error(err)
				return
			}
		} else {
			if _, err := fmt.Fprint(w, "data: "+`{"id":"chatcmpl-test","object":"chat.completion.chunk","model":"teste","choices":[{"index":0,"delta":{"content":"pronto"},"finish_reason":"stop"}]}`+"\n\n"); err != nil {
				t.Error(err)
				return
			}
		}
		if _, err := fmt.Fprint(w, "data: [DONE]\n\n"); err != nil {
			t.Error(err)
			return
		}
	}))
	defer server.Close()
	defer releaseRequest()
	provider := &llm.ProviderConfig{ID: "local-test", Name: "Local", Type: llm.ProviderOpenAI, APIFormat: llm.APIFormatOpenAI, BaseURL: server.URL + "/v1"}
	llms := llm.NewProviderRegistry()
	if err := llms.Register(provider); err != nil {
		t.Fatal(err)
	}
	store := providers.NewDBStore()
	if err = store.Save(ctx, []*llm.ProviderConfig{provider}); err != nil {
		t.Fatal(err)
	}
	prov := providers.NewService(providers.ServiceConfig{Registry: llms, Store: store})
	profile := minValidProfile("Teste", provider.ID)
	profile.Chat.EnabledTools = []string{read.name, write.name}
	setupProfileWith(t, profileMgr, profile)
	emitter := &mcpPreparationEmitter{}
	messages := chat.NewDBMessageStore()
	interactor := chat.NewInteractor(chat.InteractorConfig{Emitter: emitter, Repo: messages, ConvRepo: chat.NewDBConversationStore(), ProviderSvc: prov, ProfileMgr: profileMgr, SkillMgr: skills.NewManager(), PromptBuilder: &prompt.Builder{Tools: registry}})
	exec := tools.NewExecutor(registry, tools.DefaultExecutorConfig())
	notifier := messaging.NewResponseNotifier()
	t.Cleanup(notifier.Stop)
	service := agent.NewService(agent.ServiceConfig{ResponseNotifier: notifier, Emitter: emitter, MsgRepo: messages, Turns: database.NewChatTurnRepository(db), Timeline: chat.NewDBTimelineReader(db), ToolExecutor: exec, ToolInvocations: toolinvocations.NewService(toolinvocations.NewDBRepository(db), exec)})
	uc := usecases.NewSendMessageUseCase(usecases.SendMessageConfig{Emitter: emitter, StreamMgr: chat.NewStreamingManager(nil), ChatInteractor: interactor, ToolRegistry: registry, ProviderSvc: prov, AgentSvc: service})
	delivered := make(pluginAgentDelivery, 1)
	manager := subagent.NewManager(subagent.ManagerConfig{
		Repo: subagent.NewDBRepository(db), Notifier: notifier, Delivery: delivered,
		ResolveAgent: inv.ResolveAgentSlug,
		Send: func(ctx context.Context, p subagent.SendParams) (string, error) {
			return uc.Execute(usecases.SendMessageRequest{Ctx: ctx, ConversationID: p.ConversationID, UserContent: p.Prompt,
				Source: p.Source, ClearPluginHistory: p.ClearPluginHistory, Params: llm.ChatParams{ProfileSlug: p.ProfileSlug, Model: p.Model}})
		},
	})
	ctx = invocationctx.WithTurnModel(ctx, provider.ID, "modelo-herdado", provider.BaseURL)
	run, err := manager.Run(ctx, subagent.RunParams{ParentConversationID: parent.ID, AgentSlug: components[0].Slug, Prompt: "Analise.", Background: true})
	if err != nil || run.Status != subagent.StatusRunning {
		t.Fatal(run, err)
	}
	select {
	case notice := <-delivered:
		if notice.RunID != run.RunID || notice.Status != subagent.StatusSucceeded || notice.ParentConversationID != parent.ID {
			t.Fatal(notice)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("delegação em segundo plano não terminou")
	}
	if _, err := manager.Run(stranger, subagent.RunParams{ConversationID: run.ConversationID, Prompt: "retomar"}); !errors.Is(err, gorm.ErrRecordNotFound) {
		t.Fatalf("retomada por outra conta: %v", err)
	}
	if requests.Load() < 3 || read.calls.Load() != 1 || write.calls.Load() != 0 {
		var turns []database.ChatTurn
		db.Find(&turns, "conversation_id = ?", run.ConversationID)
		t.Fatalf("pedidos=%d leitura=%d escrita=%d erros=%+v turnos=%+v", requests.Load(), read.calls.Load(), write.calls.Load(), emitter.errors, turns)
	}
	var before, after int64
	history := db.Model(&database.ChatMessage{}).Where("conversation_id = ?", run.ConversationID)
	if err := history.Count(&before).Error; err != nil || before == 0 {
		t.Fatal(before, err)
	}
	_, err = uc.Execute(usecases.SendMessageRequest{Ctx: ctx, ConversationID: run.ConversationID, UserContent: "Reset", Source: "subagent", ClearPluginHistory: true, Params: llm.ChatParams{Model: "outro"}})
	if err == nil || !strings.Contains(err.Error(), "modelo do turno de origem") {
		t.Fatal("retomada incompatível", err)
	}
	_, err = uc.Execute(usecases.SendMessageRequest{Ctx: ctx, ConversationID: run.ConversationID, UserContent: "/plugin:missing", Source: "subagent", ClearPluginHistory: true})
	if err == nil || !strings.Contains(err.Error(), "skill de plugin indisponível") {
		t.Fatal("skill indisponível", err)
	}
	if err := history.Count(&after).Error; err != nil || after != before {
		t.Fatalf("histórico passou de %d para %d: %v", before, after, err)
	}

	// The active revision advertises Read. Change the revision before the model sends
	// its tool call, so the real dispatcher must revalidate the grant.
	holdNextRequest.Store(true)
	activeTurnDone := make(chan struct{})
	_, err = uc.Execute(usecases.SendMessageRequest{Ctx: ctx, ConversationID: run.ConversationID, UserContent: "Confira novamente.", Source: "wails", OnFinished: func() { close(activeTurnDone) }})
	if err != nil {
		t.Fatal(err)
	}
	select {
	case <-advertised:
	case <-time.After(10 * time.Second):
		t.Fatal("a retomada ativa não chegou ao provedor")
	}
	if err := os.WriteFile(filepath.Join(dir, "agents", "check.md"), []byte("---\nname: review\ndescription: Review\n---\n"+replacement), 0600); err != nil {
		t.Fatal(err)
	}
	updated, err := pluginpackage.InspectLocal(dir)
	if err != nil {
		t.Fatal(err)
	}
	next, err := inv.InstallSource(ctx, updated.Origin, updated.Digest, row.Digest, nil, admit, func() (*pluginpackage.LocalSnapshot, error) { return updated, nil })
	if err != nil {
		t.Fatal(err)
	}
	if err = inv.SetAgentActive(ctx, next.ID, next.Digest, "agents/check.md", true, admit); err != nil {
		t.Fatal(err)
	}
	releaseRequest()
	select {
	case <-activeTurnDone:
	case <-time.After(10 * time.Second):
		t.Fatal("o turno em andamento não terminou após a revogação")
	}
	if read.calls.Load() != 1 || write.calls.Load() != 0 {
		t.Fatal("a revisão anterior despachou a ferramenta após a revogação")
	}
	var denied database.ToolInvocation
	if err := db.Where("tool_call_id = ? AND conversation_id = ?", fmt.Sprintf("call-%d", revokedCall.Load()), run.ConversationID).Take(&denied).Error; err != nil {
		t.Fatal(err)
	}
	if denied.Status != "failed" || !strings.Contains(denied.ErrorMessage, gorm.ErrRecordNotFound.Error()) {
		t.Fatalf("resultado da invocação revogada: status=%s erro=%q", denied.Status, denied.ErrorMessage)
	}
	afterRevocation.Store(true)
	resumed := make(chan struct{})
	earlier := requests.Load()
	_, err = uc.Execute(usecases.SendMessageRequest{Ctx: ctx, ConversationID: run.ConversationID, UserContent: "Continue a conversa.", Source: "wails", OnFinished: func() { close(resumed) }})
	if err != nil {
		t.Fatal(err)
	}
	select {
	case <-resumed:
	case <-time.After(10 * time.Second):
		t.Fatal("retomada não terminou")
	}
	if requests.Load() != earlier+1 || read.calls.Load() != 1 || write.calls.Load() != 0 {
		t.Fatal("retomada não chegou ao provedor sem ferramentas")
	}
	other := *provider
	other.ID = "alternate"
	other.Slug = "alternate"
	other.Name = "Alternate"
	if err = llms.Register(&other); err != nil {
		t.Fatal(err)
	}
	if err = store.Save(ctx, []*llm.ProviderConfig{provider, &other}); err != nil {
		t.Fatal(err)
	}
	alternateProfile := minValidProfile("Alternativo", other.ID)
	alternative, err := profileMgr.Create(&alternateProfile)
	if err != nil {
		t.Fatal(err)
	}
	_, err = uc.Execute(usecases.SendMessageRequest{Ctx: ctx, ConversationID: run.ConversationID, UserContent: "Continue.", Source: "wails", Params: llm.ChatParams{ProfileSlug: alternative}})
	if err == nil || !strings.Contains(err.Error(), "herdar o modelo") || requests.Load() != earlier+1 {
		t.Fatal("retomada mudou de provedor", err)
	}
}
