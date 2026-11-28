package llm

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"assistente/internal/credentials"
	"assistente/internal/database"
)

func TestTextRecoveryRequiresInterruptedTextWithoutEffects(t *testing.T) {
	text := "data: {\"type\":\"response.output_text.delta\",\"delta\":\"texto\"}\n\n"
	anthropicText := strings.Split(sseAnthropicCompletion, "event: content_block_stop")[0]
	for _, tc := range []struct {
		name             string
		format           APIFormat
		data             string
		native, eligible bool
	}{
		{"responses", APIFormatOpenAIResponses, text, false, true},
		{"responses-argumentos", APIFormatOpenAIResponses, text + "data: {\"type\":\"response.function_call_arguments.delta\",\"delta\":\"{}\"}\n\n", false, false},
		{"responses-raciocinio", APIFormatOpenAIResponses, text + "data: {\"type\":\"response.reasoning_summary_text.delta\",\"delta\":\"r\"}\n\n", false, false},
		{"responses-mcp", APIFormatOpenAIResponses, text, true, false},
		{"chat", APIFormatOpenAI, strings.Split(sseChatCompletion, "\n\n")[0] + "\n\n", false, true},
		{"anthropic", APIFormatAnthropic, anthropicText, false, true},
		{"anthropic-ferramenta", APIFormatAnthropic, anthropicText + "event: content_block_start\ndata: {\"type\":\"content_block_start\",\"index\":1,\"content_block\":{\"type\":\"tool_use\",\"id\":\"t\",\"name\":\"run\"}}\n\n", false, false},
		{"google", APIFormatGoogle, strings.Replace(sseGeminiChunk, `"finishReason":"STOP",`, "", 1), false, true},
	} {
		for _, end := range []string{"timeout", "eof"} {
			t.Run(tc.name+"/"+end, func(t *testing.T) {
				t.Parallel()
				server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					w.Header().Set("Content-Type", "text/event-stream")
					_, _ = fmt.Fprint(w, tc.data)
					w.(http.Flusher).Flush()
					if end == "timeout" {
						<-r.Context().Done()
					}
				}))
				defer server.Close()
				ctx := database.WithUserID(t.Context(), "test")
				creds := credentials.NewManager([]byte("test-key-exactly-32-bytes-long!!"))
				cfg := &ProviderConfig{ID: "test", Model: "m", APIFormat: tc.format, BaseURL: server.URL, AuthMode: AuthModeNone, StreamIdleTimeoutSeconds: 1}
				if tc.format == APIFormatGoogle {
					cfg.CredentialPattern = "test-gemini"
					if err := creds.RegisterPatternWithContext(ctx, cfg.CredentialPattern, &credentials.AuthConfig{Source: "static", Type: "bearer", Token: "test"}); err != nil {
						t.Fatal(err)
					}
				}
				p := NewChatProvider(cfg, creds, nil)
				if tc.native {
					p = p.WithMCPServers([]MCPServerConfig{{Name: "remote", URL: "https://example.invalid/mcp"}})
				}
				offered := 0
				h := &espiaoAvisos{}
				p.StreamChat(ctx, []Message{{Role: "user", Content: "oi"}}, ChatParams{Model: "m", MaxTokens: testParameterPointer(32), OnTextInterrupted: func() bool { offered++; return true }}, h)
				if (offered == 1) != tc.eligible || (h.err == "") != tc.eligible {
					t.Fatalf("ofertas=%d erro=%q elegível=%v", offered, h.err, tc.eligible)
				}
			})
		}
	}
}

func TestTextContinuationKeepsToolReasoningContract(t *testing.T) {
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		raw, err := io.ReadAll(r.Body)
		if err != nil || !strings.Contains(string(raw), `"reasoning_content":"anterior"`) || !strings.Contains(string(raw), `"tools"`) {
			t.Errorf("histórico de ferramentas alterado: %s, %v", raw, err)
		}
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = fmt.Fprint(w, strings.Split(sseChatCompletion, "\n\n")[0]+"\n\n")
	}))
	defer server.Close()
	p := NewOpenAIProvider(&ProviderConfig{ID: "replay", APIFormat: APIFormatOpenAI, ReasoningContentMode: ReasoningContentReplayWithTools, BaseURL: server.URL + "/v1", AuthMode: AuthModeNone}, credentials.NewManager(nil))
	h := &espiaoAvisos{}
	p.StreamChat(t.Context(), []Message{{Role: "assistant", ReasoningContent: "anterior", ToolCalls: []ToolCall{{ID: "t", Type: "function", Function: FunctionCall{Name: "teste", Arguments: "{}"}}}}, {Role: "tool", ToolCallID: "t", Content: "feito"}}, ChatParams{Model: "m", MaxTokens: testParameterPointer(32), OnTextInterrupted: func() bool { t.Error("ofereceu perder o reasoning da sequência"); return true }}, h, ToolDefinition{Type: "function", Function: FunctionDefinition{Name: "teste", Parameters: json.RawMessage(`{"type":"object"}`)}})
	if calls.Load() != 1 || h.err == "" || !h.naoRetentavel {
		t.Fatalf("chamadas=%d erro=%q", calls.Load(), h.err)
	}
}
