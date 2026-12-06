package llm

import (
	"context"
	"github.com/openai/openai-go"
	"github.com/openai/openai-go/option"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

type lifecycleBody struct {
	io.ReadCloser
	closed   atomic.Bool
	requests atomic.Int32
}

func (b *lifecycleBody) Close() error { b.closed.Store(true); return b.ReadCloser.Close() }

type lifecycleTransport struct{ body *lifecycleBody }

func (t lifecycleTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	t.body.requests.Add(1)
	return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {"text/event-stream"}}, Body: t.body, Request: r}, nil
}
func lifecycleProvider(events string) (*OpenAIProvider, *lifecycleBody) {
	body := &lifecycleBody{ReadCloser: io.NopCloser(strings.NewReader(events))}
	client := openai.NewClient(option.WithBaseURL("https://fixture.invalid/v1"), option.WithAPIKey("fixture"), option.WithHTTPClient(&http.Client{Transport: lifecycleTransport{body}}), option.WithMaxRetries(0))
	provider := NewOpenAIResponsesProvider(&ProviderConfig{ID: "chatgpt", Type: ProviderChatGPT, BaseURL: "https://fixture.invalid/v1", APIFormat: APIFormatOpenAIResponses, AuthMode: AuthModeNone}, nil)
	provider.streamClient = &client
	return provider, body
}
func TestChatGPTCompletionClosesBodyWithoutCallerCancellation(t *testing.T) {
	provider, body := lifecycleProvider("data: {\"type\":\"response.completed\",\"response\":{\"model\":\"model\"}}\n\n")
	ctx := context.Background()
	if _, err := provider.SendChat(ctx, []Message{{Role: "user", Content: "Hi"}}, ChatParams{Model: "model"}); err != nil {
		t.Fatal(err)
	}
	if !body.closed.Load() || ctx.Err() != nil {
		t.Fatal("completion relied on caller cancellation to close HTTP body")
	}
}

type cancelAfterDeltaHandler struct {
	chatGPTTerminalHandler
	cancel   context.CancelFunc
	thinking bool
}

func (h *cancelAfterDeltaHandler) OnChunk(value string) {
	h.spyHandler.OnChunk(value)
	if !h.thinking {
		h.cancel()
	}
}
func (h *cancelAfterDeltaHandler) OnThinking(value string) {
	h.spyHandler.OnThinking(value)
	if h.thinking {
		h.cancel()
	}
}
func TestChatGPTCancellationAfterDeltaHasOneTerminal(t *testing.T) {
	for _, thinking := range []bool{false, true} {
		kind := "response.output_text.delta"
		if thinking {
			kind = "response.reasoning_summary_text.delta"
		}
		t.Run(kind, func(t *testing.T) {
			event := "data: {\"type\":\"" + kind + "\",\"delta\":\"First\"}\n\n"
			provider, body := lifecycleProvider(event + event)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			handler := &cancelAfterDeltaHandler{cancel: cancel, thinking: thinking}
			provider.streamChatResponses(ctx, "model", []Message{{Role: "user", Content: "Hi"}}, ChatParams{}, handler)
			count := 0
			for _, value := range handler.sequence {
				if value == "error" {
					count++
				}
			}
			if count != 1 || handler.err != "chatgpt_request_cancelled" || !handler.nonRetryable || !body.closed.Load() {
				t.Fatalf("inconsistent terminal: count=%d err=%s closed=%v", count, handler.err, body.closed.Load())
			}
		})
	}
}

func TestChatGPTResponsesKeepAlive(t *testing.T) {
	const first = "data: {\"type\":\"response.output_text.delta\",\"delta\":\"pri\"}\n\n"
	const end = "data: {\"type\":\"response.output_text.delta\",\"delta\":\"meiro\"}\n\ndata: {\"type\":\"response.completed\",\"response\":{\"model\":\"model\"}}\n\n"
	for _, tc := range []struct {
		name, middle string
		invalid      bool
	}{
		{"comentário", ": keep-alive\r\n\r\n\n: ping\n\n", false},
		{"JSON truncado", "data: {\n\n", true},
		{"data explícito vazio", "data:\n\n", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			provider, body := lifecycleProvider(first + tc.middle + end)
			opts := provider.streamClient.Options
			shared := make([]option.RequestOption, len(opts)+1)
			copy(shared, opts)
			provider.streamClient.Options = shared[:len(opts)]
			provider.streamClient.Responses.Options = shared[:len(opts)]
			h := &spyHandler{}
			provider.streamChatResponses(t.Context(), "model", nil, ChatParams{}, h)
			if shared[len(opts)] != nil {
				t.Fatal("a tentativa alterou as opções do cliente compartilhado")
			}
			if body.requests.Load() != 1 || !body.closed.Load() {
				t.Fatalf("pedidos=%d fechado=%t", body.requests.Load(), body.closed.Load())
			}
			if tc.invalid {
				if h.err != "chatgpt_request_failed" || h.done != "" || strings.Join(h.chunks, "") != "pri" {
					t.Fatalf("falha inesperada: %+v", h)
				}
				return
			}
			if h.err != "" || h.done != "primeiro" || strings.Join(h.chunks, "") != "primeiro" {
				t.Fatalf("resposta interrompida: %+v", h)
			}
		})
	}
}

func TestChatGPTResponsesKeepAliveDoesNotExtendIdleTimeout(t *testing.T) {
	var requests, comments atomic.Int32
	closed := make(chan struct{}, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, "data: {\"type\":\"response.output_text.delta\",\"delta\":\"parcial\"}\n\n")
		w.(http.Flusher).Flush()
		ticker := time.NewTicker(50 * time.Millisecond)
		defer ticker.Stop()
		for {
			select {
			case <-r.Context().Done():
				select {
				case closed <- struct{}{}:
				default:
				}
				return
			case <-ticker.C:
				_, _ = io.WriteString(w, ": keep-alive\n\n")
				w.(http.Flusher).Flush()
				comments.Add(1)
			}
		}
	}))
	defer server.Close()
	client := openai.NewClient(option.WithBaseURL(server.URL+"/v1"), option.WithAPIKey("fixture"), option.WithHTTPClient(server.Client()), option.WithMaxRetries(0))
	p := NewOpenAIResponsesProvider(&ProviderConfig{ID: "chatgpt", Type: ProviderChatGPT, StreamIdleTimeoutSeconds: 1}, nil)
	p.streamClient = &client
	ctx, cancel := context.WithTimeout(t.Context(), 6*time.Second)
	defer cancel()
	h := &spyHandler{}
	p.streamChatResponses(ctx, "model", nil, ChatParams{}, h)
	if h.err != streamIdleErrorMessage || !h.nonRetryable || strings.Join(h.chunks, "") != "parcial" || requests.Load() != 1 || comments.Load() < 2 {
		t.Fatalf("erro=%q parcial=%v pedidos=%d comentários=%d", h.err, h.chunks, requests.Load(), comments.Load())
	}
	select {
	case <-closed:
	case <-ctx.Done():
		t.Fatal("conexão permaneceu aberta após o timeout")
	}
}

type cancelAtFinalizationHandler struct {
	chatGPTTerminalHandler
	cancel      context.CancelFunc
	diagnostics bool
	doneCount   int
}

func (h *cancelAtFinalizationHandler) OnThinkingDone(value string) {
	h.chatGPTTerminalHandler.OnThinkingDone(value)
	if !h.diagnostics {
		h.cancel()
	}
}
func (h *cancelAtFinalizationHandler) OnFinishReason(FinishInfo) {
	if h.diagnostics {
		h.cancel()
	}
}
func (h *cancelAtFinalizationHandler) OnDone(string, Usage, string) { h.doneCount++ }
func TestChatGPTCancellationDuringFinalizationHasOneTerminal(t *testing.T) {
	for _, diagnostics := range []bool{false, true} {
		events := "data: {\"type\":\"response.reasoning_summary_text.delta\",\"delta\":\"Reason\"}\n\ndata: {\"type\":\"response.output_text.delta\",\"delta\":\"Text\"}\n\ndata: {\"type\":\"response.completed\",\"response\":{\"model\":\"model\"}}\n\n"
		provider, body := lifecycleProvider(events)
		ctx, cancel := context.WithCancel(context.Background())
		handler := &cancelAtFinalizationHandler{cancel: cancel, diagnostics: diagnostics}
		provider.streamChatResponses(ctx, "model", nil, ChatParams{}, handler)
		cancel()
		errors := 0
		for _, event := range handler.sequence {
			if event == "error" {
				errors++
			}
		}
		if errors != 1 || handler.doneCount != 0 || handler.err != "chatgpt_request_cancelled" || !handler.nonRetryable || !body.closed.Load() {
			t.Fatalf("finalization cancellation: diagnostics=%v errors=%d done=%d err=%s", diagnostics, errors, handler.doneCount, handler.err)
		}
	}
}
