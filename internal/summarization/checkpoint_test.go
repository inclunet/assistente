package summarization

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"assistente/internal/chat"
	"assistente/internal/contextprovider"
	"assistente/internal/conversation"
	"assistente/internal/database"
	"assistente/internal/llm"
	"assistente/internal/prompt"
)

type checkpointRepository struct {
	repoDeMentira
	messages   []chat.Message
	checkpoint database.SummaryCheckpoint
	previous   database.SummaryCheckpoint
	sourceIDs  []string
}

func (r *checkpointRepository) GetConversationSummary(context.Context, string) (string, string, error) {
	return r.checkpoint.Text, r.checkpoint.MessageID, nil
}

func (r *checkpointRepository) GetMessages(context.Context, string) ([]chat.Message, error) {
	return r.messages, nil
}

// Simula um resumo concluído enquanto a verificação anterior carregava o histórico.
type changedCheckpointRepository struct{ *checkpointRepository }

func (r *changedCheckpointRepository) GetMessages(ctx context.Context, id string) ([]chat.Message, error) {
	r.checkpoint.MessageID = "b"
	return r.checkpointRepository.GetMessages(ctx, id)
}

func (r *checkpointRepository) CommitConversationSummary(_ context.Context, _ string, summary, boundary string, previous database.SummaryCheckpoint, sources []string) error {
	r.previous, r.sourceIDs = previous, sources
	r.checkpoint = database.SummaryCheckpoint{Text: summary, MessageID: boundary}
	return nil
}

func TestRebuildOrphanedSummary(t *testing.T) {
	const decision = "decision-keep-backup"
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		requests.Add(1)
		body, err := io.ReadAll(req.Body)
		if err != nil {
			t.Error(err)
		}
		prompt := string(body)
		if strings.Contains(prompt, "stale-summary") || strings.Contains(prompt, "recent-question") || !strings.Contains(prompt, "surviving-question") {
			t.Error("prompt não isolou as mensagens elegíveis")
		}
		w.Header().Set("Content-Type", "application/json")
		summary := "rebuilt"
		if strings.Contains(prompt, decision) {
			summary += " " + decision
		}
		if err := json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{"message": llm.Message{Role: "assistant", Content: summary}}}}); err != nil {
			t.Error(err)
		}
	}))
	defer server.Close()
	registry := llm.NewProviderRegistry()
	if err := registry.Register(&llm.ProviderConfig{ID: "local", Name: "local", Type: llm.ProviderCustom, APIFormat: llm.APIFormatOpenAI, BaseURL: server.URL}); err != nil {
		t.Fatal(err)
	}
	manager := setupProfileTestEnv(t)
	p := perfilDeAgente("local")
	p.Chat.MinContextMessages = 2
	slug, err := manager.Create(p)
	if err != nil {
		t.Fatal(err)
	}
	repo := &checkpointRepository{
		checkpoint: database.SummaryCheckpoint{Text: "stale-summary", MessageID: "deleted"},
		messages: []chat.Message{
			{ID: "a", Role: "user", Content: "surviving-question"},
			{ID: "b", Role: "assistant", Content: strings.Repeat("answer ", 5000) + decision},
			{ID: "c", Role: "user", Content: "recent-question"},
			{ID: "d", Role: "assistant", Content: "recent-answer"},
		},
	}
	svc := NewService(ServiceConfig{Repo: repo, ProfileManager: manager, LLMRegistry: registry, Emitter: &emissorEspiao{}})
	svc.CheckAndTriggerSummarization(t.Context(), "conv", slug, 0)
	if repo.checkpoint.Text != "rebuilt "+decision || repo.checkpoint.MessageID != "b" || repo.previous != (database.SummaryCheckpoint{Text: "stale-summary", MessageID: "deleted", BoundaryMissing: true}) || !slices.Equal(repo.sourceIDs, []string{"a", "b"}) {
		t.Fatalf("commit inesperado: %+v, anterior %+v, fontes %v", repo.checkpoint, repo.previous, repo.sourceIDs)
	}
	savedSummary, _, err := repo.GetConversationSummary(t.Context(), "conv")
	if err != nil {
		t.Fatal(err)
	}
	blocks, err := conversation.NewContextProvider().Build(t.Context(), contextprovider.BuildRequest{ConversationSummary: savedSummary})
	if err != nil {
		t.Fatal(err)
	}
	next := (&prompt.Builder{}).BuildWithContextBlocks([]llm.Message{{Role: "user", Content: "next question"}}, nil, false, false, nil, blocks)
	if len(next) < 2 || next[0].Role != "system" || !strings.Contains(next[0].Content.(string), decision) {
		t.Fatal("a conclusão resumida não chegou ao próximo pedido")
	}
	svc.CheckAndTriggerSummarization(t.Context(), "conv", slug, 0)
	if requests.Load() != 1 {
		t.Fatalf("chamadas ao modelo = %d", requests.Load())
	}
	repo.checkpoint = database.SummaryCheckpoint{Text: "same-text", MessageID: "deleted"}
	svc = NewService(ServiceConfig{Repo: &changedCheckpointRepository{repo}, ProfileManager: manager, LLMRegistry: registry, Emitter: &emissorEspiao{}})
	svc.CheckAndTriggerSummarization(t.Context(), "conv", slug, 0)
	if requests.Load() != 1 || repo.checkpoint.Text != "same-text" {
		t.Fatal("resumo concorrente deveria ter evitado uma nova chamada")
	}
}
