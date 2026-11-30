package agent

import (
	"context"
	"encoding/json"
	"log/slog"
	"os"
	"strings"
	"testing"

	"assistente/internal/database"
	"assistente/internal/llm"
	"assistente/internal/tools"
)

func TestToolContextOutcome(t *testing.T) {
	for _, tc := range []struct {
		name, outcome string
		window, keep  int
		cancel        bool
	}{
		{"zero recuperado", "prepared_full", 120, 1, false},
		{"resultado reduzido", "prepared_reduced", 300, 10, false},
		{"página reduzida", "prepared_reduced", 1000, 10, false},
		{"mínimo protegido", "context_exhausted", 120, 10, false},
		{"cancelamento", "cancelled", 120, 1, true},
		{"arredondamento de duas ferramentas", "context_exhausted", 120, 10, false},
		{"resumo indisponível", "context_exhausted", 120, 1, false},
		{"somente resumo anterior", "context_exhausted", 120, 1, false},
		{"sem ganho possível", "prepared_reduced", 300, 1, false},
		{"sem pressão", "", 2000, 1, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f, err := os.CreateTemp(t.TempDir(), "diagnostico")
			if err != nil {
				t.Fatal(err)
			}
			old := slog.Default()
			slog.SetDefault(slog.New(slog.NewJSONHandler(f, nil)))
			t.Cleanup(func() { slog.SetDefault(old); _ = f.Close() })
			params := llm.ChatParams{ContextWindow: tc.window}
			ctx, cancel := context.WithCancel(buildAgenticInvocationContext(database.WithUserID(t.Context(), "teste"), params, "conversa-1", "turno-1"))
			defer cancel()
			secret := "conteudo-privado"
			r := &agenticLoopRunner{params: params, messages: markCompactionTarget([]llm.Message{
				{Role: "user", Content: secret}, {Role: "assistant", Content: strings.Repeat("x", 450)}, {Role: "user", Content: "pedido"}, {Role: "assistant", ToolCalls: []llm.ToolCall{{ID: "call-1"}}},
			}), compaction: &TurnCompaction{MinKeep: tc.keep, Summarize: func(context.Context, string, string, string) (string, error) {
				if tc.name == "resumo indisponível" {
					return "", nil
				}
				if tc.cancel {
					cancel()
					return "", ctx.Err()
				}
				return "resumo", nil
			}}}
			content := secret
			if tc.outcome == "prepared_reduced" {
				content = strings.Repeat(secret, 1000)
			}
			result := tools.ToolResult{Content: content, RawExact: tc.name != "página reduzida"}
			original := tools.ContentForModel(result)
			contents := []string{original}
			batch := []tools.ToolExecutionResult{{Result: result}}
			if tc.name == "arredondamento de duas ferramentas" {
				r.messages = []llm.Message{{Role: "user", Content: "a"}}
				r.params.ContextWindow = 16 // 14 tokens seguros - 5 do pedido - 8 de overhead = 1 disponível.
				batch = []tools.ToolExecutionResult{{Result: tools.ToolResult{Content: "a"}}, {Result: tools.ToolResult{Content: "b"}}}
				contents = []string{"a", "b"}
			}
			if tc.name == "somente resumo anterior" {
				r.messages[0].TurnCompactionSummary = true
				r.messages[1].TurnCompactionSummary = true
			}
			if tc.name == "sem ganho possível" {
				r.messages[1].Content = "curto"
				r.compaction.Summarize = func(context.Context, string, string, string) (string, error) {
					t.Fatal("um resumo não poderia liberar espaço")
					return "", nil
				}
			}
			ready := r.prepareToolContext(ctx, 7, batch, contents)
			raw, err := os.ReadFile(f.Name())
			if err != nil {
				t.Fatal(err)
			}
			if strings.Contains(string(raw), secret) {
				t.Fatal("conteúdo exposto no diagnóstico")
			}
			count, spans := 0, 0
			for _, line := range strings.Split(strings.TrimSpace(string(raw)), "\n") {
				if line == "" {
					continue
				}
				var entry map[string]any
				if err := json.Unmarshal([]byte(line), &entry); err != nil {
					t.Fatal(err)
				}
				if entry["component"] != "agent.context" {
					continue
				}
				if entry["msg"] == "tool_context_span" {
					spans++
					if entry["turn_id"] != "turno-1" || entry["iteration"] != float64(7) || entry["span_order"] != float64(1) {
						t.Fatalf("faixa sem correlação: %v", entry)
					}
					switch tc.name {
					case "zero recuperado":
						// O histórico já excede a janela. O déficit inclui esse excesso.
						if entry["status"] != "applied" || entry["required_gain_tokens"].(float64) <= float64(estimateTokens(original)) ||
							entry["freed_tokens"].(float64) < entry["required_gain_tokens"].(float64) || entry["full_batch_fits"] != true {
							t.Fatalf("ganho da faixa incorreto: %v", entry)
						}
					case "sem ganho possível":
						if entry["status"] != "no_possible_gain" || entry["max_gain_tokens"] != float64(0) || entry["full_batch_fits"] != false {
							t.Fatalf("teto incorreto: %v", entry)
						}
					}
					continue
				}
				if entry["msg"] != "tool_context_outcome" {
					t.Fatalf("registro duplicado de contexto: %v", entry)
				}
				count++
				if entry["outcome"] != tc.outcome || entry["conversation_id"] != "conversa-1" || entry["turn_id"] != "turno-1" || entry["iteration"] != float64(7) {
					t.Fatalf("diagnóstico incorreto: %v", entry)
				}
				wantSpans := int(entry["summary_attempts"].(float64))
				if tc.name == "sem ganho possível" {
					wantSpans++
				}
				if spans != wantSpans {
					t.Fatalf("faixas=%d, esperado=%d", spans, wantSpans)
				}
				if tc.name == "somente resumo anterior" && (entry["summary_only_spans_skipped"] != float64(1) || entry["summary_attempts"] != float64(0)) {
					t.Fatalf("faixa ignorada contabilizada incorretamente: %v", entry)
				}
				if tc.outcome == "prepared_reduced" {
					if tc.name == "página reduzida" {
						_, body, ok := strings.Cut(contents[0], "Conteúdo da tool:\n")
						if !ok || len(body) == 0 || entry["reduced_pages"] != float64(1) || entry["reduced_page_bytes"] != float64(len(body)) || entry["reduction_diagnostics"] != float64(0) {
							t.Fatalf("métricas da página incorretas: %v", entry)
						}
					} else if entry["reduction_diagnostics"] != float64(1) || entry["reduced_pages"] != float64(0) {
						t.Fatalf("métricas do diagnóstico incorretas: %v", entry)
					}
				}
				if tc.name == "resumo indisponível" && entry["summary_failures"] != float64(1) {
					t.Fatalf("falha não identificada: %v", entry)
				}
				if tc.name == "arredondamento de duas ferramentas" && (entry["available_tokens_before"] != float64(1) || entry["tool_result_tokens_estimate"] != float64(2)) {
					t.Fatalf("pressão incorreta: %v", entry)
				}
				if _, ok := entry["compaction_ms"].(float64); !ok {
					t.Fatal("sem duração")
				}
				if tc.outcome == "prepared_full" && (entry["available_tokens_before"] != float64(0) || entry["available_tokens_after"].(float64) <= 0 || entry["summaries_applied"] != float64(1) || contents[0] != original) {
					t.Fatalf("recuperação incorreta: %v", entry)
				}
				if tc.outcome == "prepared_reduced" && contents[0] == original {
					t.Fatal("resultado deveria ter mudado")
				}
			}
			wantCount := 1
			if tc.outcome == "" {
				wantCount = 0
			}
			if count != wantCount || ready != (tc.outcome != "context_exhausted" && tc.outcome != "cancelled") {
				t.Fatalf("registros=%d pronto=%v", count, ready)
			}
		})
	}
}
