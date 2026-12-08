package llm

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"

	"assistente/internal/credentials"
)

type reasoningToolSpy struct {
	spyHandler
	replay string
	calls  int
}

func (h *reasoningToolSpy) OnToolCallsWithReasoning(calls []ToolCall, _ string, _ Usage, _, replay string) {
	h.calls = len(calls)
	h.replay = replay
}

func TestChatCompletionsPublicReasoning(t *testing.T) {
	for _, tc := range []struct {
		name   string
		mode   ReasoningContentMode
		finish string
		want   []string
		replay string
	}{
		{"limite sem texto final", ReasoningContentDisabled, "length", []string{"A", "B", "C", "done:ABC"}, ""},
		{"ferramenta sem replay", ReasoningContentDisabled, "tool_calls", []string{"A", "B", "C", "done:ABC"}, ""},
		{"replay exato", ReasoningContentReplayWithTools, "tool_calls", []string{"nativo", "B", "C", "done:nativoBC"}, "nativo"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Content-Type", "text/event-stream")
				chunk := func(delta, finish string) {
					_, _ = fmt.Fprintf(w, "data: {\"id\":\"c\",\"object\":\"chat.completion.chunk\",\"choices\":[{\"index\":0,\"delta\":%s,\"finish_reason\":%s}]}\n\n", delta, finish)
				}
				chunk(`{"reasoning_content":"nativo","reasoning":"A","content":"<thinking>A</thinking>","reasoning_details":[{"type":"reasoning.text","text":"A"}]}`, "null")
				chunk(`{"reasoning_details":[{"type":"reasoning.encrypted","data":"segredo"},{"type":"reasoning.text","text":"B"}]}`, "null")
				chunk(`{"reasoning_details":[{"type":"reasoning.summary","summary":"C"}]}`, "null")
				if tc.finish == "tool_calls" {
					chunk(`{"tool_calls":[{"index":0,"type":"function","id":"t","function":{"name":"ler","arguments":"{}"}}]}`, "null")
				}
				chunk("{}", fmt.Sprintf("%q", tc.finish))
				_, _ = fmt.Fprint(w, "data: [DONE]\n\n")
			}))
			defer server.Close()
			p := NewOpenAIProvider(&ProviderConfig{ID: "proxy", BaseURL: server.URL + "/v1", AuthMode: AuthModeNone, ReasoningContentMode: tc.mode}, credentials.NewManager(nil))
			h := &reasoningToolSpy{}
			p.StreamChat(t.Context(), []Message{{Role: "user", Content: "oi"}}, ChatParams{Model: "m"}, h)
			if h.err != "" || len(h.chunks) != 0 || !slices.Equal(h.thinking, tc.want) || h.replay != tc.replay || (h.calls == 1) != (tc.finish == "tool_calls") {
				t.Fatalf("erro=%q texto=%v raciocínio=%v replay=%q ferramentas=%d", h.err, h.chunks, h.thinking, h.replay, h.calls)
			}
		})
	}
}
