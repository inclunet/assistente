package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"assistente/internal/core/ports"
	"assistente/internal/credentials"
	"assistente/internal/database"
	"assistente/internal/llm"
)

func TestAutomaticTextContinuationPersistsPrefixBeforeNextRequest(t *testing.T) {
	for _, mode := range []string{"nova", "fallback", "prefill", "delegada"} {
		t.Run(mode, func(t *testing.T) {
			svc, ctx, conv, turn, em := setupTurnRuntime(t)
			id, err := svc.EnsureTurnResponse(ctx, conv, turn)
			if err != nil {
				t.Fatal(err)
			}
			messages := []llm.Message{{Role: "user", Content: "uma frase"}}
			params := llm.ChatParams{Model: "modelo"}
			prefix := ""
			if mode != "nova" {
				prefix = "Antes: "
				if !svc.SaveAndFinish(ctx, conv, turn, id, AgenticResult{FullResponse: prefix}, "", nil, nil) {
					t.Fatal("falha ao salvar base")
				}
				svc.EndUnfinishedTurn(ctx, conv, turn, nil)
				ctx, err = svc.BeginTurn(ctx, conv, turn, database.TurnModeContinue)
				if err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() { svc.EndUnfinishedTurn(ctx, conv, turn, nil) })
				id, err = svc.EnsureTurnResponse(ctx, conv, turn)
				if err != nil {
					t.Fatal(err)
				}
				params.ContinueViaUserMessage = mode == "fallback" || mode == "delegada"
				params.AllowAssistantPrefill = mode == "prefill"
				messages = append(messages, llm.Message{Role: "assistant", Content: prefix})
				if mode == "delegada" {
					messages = AppendDelegatedContinuation(messages, "aviso do filho")
				}
			}
			priorDone := len(em.find("chat:done"))
			var calls atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "text/event-stream")
				switch calls.Add(1) {
				case 1:
					_, _ = fmt.Fprint(w, "data: {\"type\":\"response.output_text.delta\",\"delta\":\"O gato\"}\n\n")
				case 2:
					msg, err := database.GetMessageWithContext(ctx, id)
					if err != nil || msg.Content != prefix+"O gato" {
						t.Errorf("parcial antes da continuação: %v %v", msg, err)
					}
					var body struct {
						Input json.RawMessage
						Tools json.RawMessage
					}
					if err := json.NewDecoder(r.Body).Decode(&body); err != nil || !strings.Contains(string(body.Input), "uma frase") || !strings.Contains(string(body.Input), prefix+"O gato") || (prefix != "" && strings.Count(string(body.Input), prefix) != 1) || len(body.Tools) > 0 || (mode == "delegada" && strings.Count(string(body.Input), "aviso do filho") != 1) {
						t.Errorf("payload de continuação: %+v, %v", body, err)
					}
					_, _ = fmt.Fprint(w, "data: {\"type\":\"response.output_text.delta\",\"delta\":\" dormiu\"}\n\ndata: {\"type\":\"response.completed\",\"response\":{\"status\":\"completed\",\"model\":\"modelo\"}}\n\n")
				default:
					t.Errorf("chamada extra")
					w.WriteHeader(400)
				}
			}))
			defer server.Close()
			provider := llm.NewOpenAIResponsesProvider(&llm.ProviderConfig{ID: "test", APIFormat: llm.APIFormatOpenAIResponses, BaseURL: server.URL + "/v1", AuthMode: llm.AuthModeNone}, credentials.NewManager(nil))
			limit := 64
			params.MaxTokens = &limit
			svc.StreamSimpleWithRecovery(ctx, provider, messages, params, conv, turn, "", nil, true, 2)
			msg, err := database.GetMessageWithContext(ctx, id)
			if err != nil || calls.Load() != 2 || msg.Content != prefix+"O gato dormiu" || len(em.find("chat:done")) != priorDone+1 {
				t.Fatalf("resposta final: %v, %v, chamadas %d, eventos %v", msg, err, calls.Load(), em.find("chat:done"))
			}
		})
	}
}

func TestAutomaticTextContinuationRefusesToolInResumedCall(t *testing.T) {
	svc, ctx, conv, turn, _ := setupTurnRuntime(t)
	id, err := svc.EnsureTurnResponse(ctx, conv, turn)
	if err != nil {
		t.Fatal(err)
	}
	runner := agenticLoopRunner{svc: svc, conversationID: conv, turnID: turn, assistantMessageID: id, activeStreamer: &toolAfterInterruption{t: t}, activeToolDefs: []llm.ToolDefinition{{Type: "function"}}, streamingRecoveryEnabled: true, maxRecoveryAttempts: 3, newHandler: func(c string, i int) IterationHandler { return NewAgenticStreamHandler(svc.emitter, c, i, nil, turn) }}
	result, errText, _ := runner.streamIteration(ctx, 0)
	if errText == "" || len(result.ToolCalls) != 0 || result.FullResponse != "parcial" {
		t.Fatalf("resultado inseguro: %+v erro=%q", result, errText)
	}
}

type toolAfterInterruption struct {
	t     *testing.T
	calls int
}

func (s *toolAfterInterruption) StreamChat(_ context.Context, _ []llm.Message, p llm.ChatParams, h llm.StreamHandler, tools ...llm.ToolDefinition) {
	s.calls++
	switch s.calls {
	case 1:
		if len(tools) != 1 {
			s.t.Fatal("faltou ferramenta da chamada original")
		}
		h.OnChunk("parcial")
		if !p.OnTextInterrupted() {
			s.t.Fatal("faltou continuação")
		}
	case 2:
		if len(tools) != 0 {
			s.t.Fatal("continuação recebeu ferramentas")
		}
		h.OnToolCalls([]llm.ToolCall{{ID: "imprevista"}}, "", llm.Usage{}, "modelo")
	default:
		s.t.Fatal("reiniciou a pergunta original")
	}
}

type checkpointFailureStore struct {
	TurnStore
	writes int
}

func (s *checkpointFailureStore) WritePartial(ctx context.Context, e, id, text, reason string, empty bool) error {
	s.writes++
	if s.writes == 1 {
		return fmt.Errorf("falha no checkpoint")
	}
	return s.TurnStore.WritePartial(ctx, e, id, text, reason, empty)
}

func TestTextContinuationCheckpointFailureStopsBeforeNextRequest(t *testing.T) {
	svc, ctx, conv, turn, em := setupTurnRuntime(t)
	store := &checkpointFailureStore{TurnStore: svc.turns}
	svc.turns = store
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = fmt.Fprint(w, "data: {\"type\":\"response.output_text.delta\",\"delta\":\"texto\"}\n\n")
	}))
	defer server.Close()
	provider := llm.NewOpenAIResponsesProvider(&llm.ProviderConfig{ID: "test", APIFormat: llm.APIFormatOpenAIResponses, BaseURL: server.URL + "/v1", AuthMode: llm.AuthModeNone}, credentials.NewManager(nil))
	limit := 32
	svc.StreamSimpleWithRecovery(ctx, provider, []llm.Message{{Role: "user", Content: "oi"}}, llm.ChatParams{Model: "m", MaxTokens: &limit}, conv, turn, "", nil, true, 2)
	event := assertRuntimeTerminal(t, ctx, conv, turn, database.TurnFailed, "persistence_error", em)
	if calls.Load() != 1 || store.writes != 1 || event.ErrorMessage != ports.ChatErrorPersistence {
		t.Fatalf("chamadas %d escritas %d erro %q", calls.Load(), store.writes, event.ErrorMessage)
	}
}
