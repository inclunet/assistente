package agent

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"time"

	"assistente/internal/llm"
	"assistente/internal/logging"
	"assistente/internal/summarization"
	"assistente/internal/tools"
)

// TurnCompaction usa a conexão efetiva sem ferramentas nativas. O resumo só
// substitui o intervalo correspondente na entrada da próxima chamada.
type TurnCompaction struct {
	MinKeep   int
	Summarize func(context.Context, string, string, string) (string, error)
}

func (r *agenticLoopRunner) prepareToolContext(ctx context.Context, iteration int, executions []tools.ToolExecutionResult, contents []string) (ready bool) {
	if r.params.ContextWindow <= 0 {
		return true
	}
	reasoning := r.replaysReasoningContent()
	original := append([]string(nil), contents...)
	check := func(messages []llm.Message) ContextPreCheckResult {
		copy(contents, original)
		return PreCheckContextWindow(r.params.ContextWindow, r.params.OutputTokenLimit(), messages, contents, reasoning)
	}
	budget := check(r.messages)
	if budget.OriginalTokens <= budget.AvailableTokens {
		return true
	}
	var elapsed time.Duration
	attempts, applied, failures, summarized := 0, 0, 0, 0
	skippedSummaries := 0
	var reduction toolReductionStats
	before := budget
	defer func() {
		outcome := "context_exhausted"
		switch {
		case !ready && ctx.Err() != nil:
			outcome = "cancelled"
		case ready && slices.Equal(contents, original):
			outcome = "prepared_full"
		case ready:
			outcome = "prepared_reduced"
		}
		logging.Logger(ctx, "agent.context").InfoContext(ctx, "tool_context_outcome",
			"iteration", iteration, "outcome", outcome,
			"context_limit_tokens", r.params.ContextWindow, "output_reserve_tokens", r.params.OutputTokenLimit(),
			"tool_result_tokens_estimate", before.OriginalTokens,
			"available_tokens_before", before.AvailableTokens, "available_tokens_after", budget.AvailableTokens,
			"summary_only_spans_skipped", skippedSummaries, "summary_attempts", attempts, "summaries_applied", applied, "summary_failures", failures, "messages_summarized", summarized,
			"reduced_pages", reduction.pages, "reduced_page_bytes", reduction.pageBytes, "reduction_diagnostics", reduction.diagnostics,
			"compaction_ms", elapsed.Milliseconds())
	}()
	if r.compaction != nil && r.compaction.Summarize != nil {
		spans := compactableRanges(r.messages, r.compaction.MinKeep, reasoning)
		for i, span := range spans {
			if budget.OriginalTokens <= budget.AvailableTokens || ctx.Err() != nil {
				break
			}
			if !slices.ContainsFunc(r.messages[span.start:span.end], func(m llm.Message) bool { return !m.TurnCompactionSummary }) {
				skippedSummaries++
				continue
			}
			history := r.messages[span.start:span.end]
			sourceTokens := estimateMessageTokens(history, reasoning)
			// Um único caractere é o menor resumo não vazio aceito pelo estimador.
			maxGain := max(0, sourceTokens-estimateMessageTokens(turnSummaryMessages(history[0].Role, "x"), reasoning))
			required := budget.OriginalTokens - budget.headroomTokens
			start := time.Now()
			var next []llm.Message
			var unavailable bool
			status := "no_possible_gain"
			if maxGain > 0 {
				attempts++
				next, unavailable = r.compactToolHistory(ctx, span, reasoning, sourceTokens)
				status = "no_gain"
			}
			if unavailable && ctx.Err() == nil {
				failures++
				status = "unavailable"
			}
			duration := time.Since(start)
			elapsed += duration
			priorHeadroom := budget.headroomTokens
			if next != nil {
				applied++
				status = "applied"
				summarized += span.end - span.start
				if i == 0 && len(spans) == 2 && span.end <= spans[1].start {
					shift := len(next) - len(r.messages)
					spans[1].start += shift
					spans[1].end += shift
				}
				r.messages = next
				budget = check(next)
			}
			if ctx.Err() != nil && next == nil {
				status = "cancelled"
			}
			logging.Logger(ctx, "agent.context").InfoContext(ctx, "tool_context_span",
				"iteration", iteration, "span_order", i+1, "status", status,
				"required_gain_tokens", required, "max_gain_tokens", maxGain,
				"freed_tokens", budget.headroomTokens-priorHeadroom, "duration_ms", duration.Milliseconds(),
				"full_batch_fits", budget.OriginalTokens <= budget.AvailableTokens)
		}
		if ctx.Err() != nil {
			return false
		}
	}
	reduction = reconcileToolContentsWithContracts(ctx, executions, contents)
	used := 0
	for i, content := range contents {
		if content == "" && original[i] != "" {
			return false
		}
		used += estimateTokens(content)
	}
	return used <= budget.AvailableTokens
}

type historySpan struct{ start, end int }

func (r *agenticLoopRunner) compactToolHistory(ctx context.Context, span historySpan, reasoning bool, sourceTokens int) (next []llm.Message, unavailable bool) {
	start, end := span.start, span.end
	history := append([]llm.Message(nil), r.messages[start:end]...)
	for i := range history {
		history[i].Thinking = ""
		history[i].ReasoningContent = ""
	}
	raw, err := json.Marshal(history)
	if err != nil {
		return nil, true
	}
	summary, err := r.compaction.Summarize(ctx, r.params.Model, summarization.SummaryPrompt, string(raw))
	if err != nil || strings.TrimSpace(summary) == "" {
		return nil, true
	}
	replacement := turnSummaryMessages(history[0].Role, summary)
	if estimateMessageTokens(replacement, reasoning) >= sourceTokens {
		return nil, false
	}
	next = append([]llm.Message(nil), r.messages[:start]...)
	next = append(next, replacement...)
	next = append(next, r.messages[end:]...)
	return next, false
}

func turnSummaryMessages(firstRole, summary string) []llm.Message {
	var replacement []llm.Message
	if firstRole == "user" {
		// Preserve a alternância dos protocolos que exigem uma primeira mensagem de usuário.
		replacement = append(replacement, llm.Message{Role: "user", TurnCompactionSummary: true, Content: "Resumo da conversa anterior?"})
	}
	replacement = append(replacement, llm.Message{Role: "assistant", TurnCompactionSummary: true, Content: "Resumo do histórico anterior:\n" + summary})
	return replacement
}

func markCompactionTarget(messages []llm.Message) []llm.Message {
	last := -1
	for i, m := range messages {
		if m.Role == "user" {
			if m.TurnContextTarget {
				return messages
			}
			last = i
		}
	}
	if last >= 0 {
		messages = append([]llm.Message(nil), messages...)
		messages[last].TurnContextTarget = true
	}
	return messages
}

// Seleciona um bloco contíguo de turnos antigos ou rodadas de ferramentas já
// consumidas. Mantém o pedido atual, instruções e o lote mais recente intactos.
func compactableRanges(messages []llm.Message, minKeep int, reasoning bool) []historySpan {
	current, lastUser := -1, -1
	for i, m := range messages {
		if m.Role == "user" {
			lastUser = i
			if m.TurnContextTarget {
				current = i
			}
		}
	}
	if current < 0 || minKeep < 1 {
		return nil
	}
	var spans []historySpan
	consider := func(start, end int) {
		if start >= end {
			return
		}
		for _, m := range messages[start:end] {
			if m.Role != "assistant" && m.Role != "user" && m.Role != "tool" {
				return
			}
			if _, ok := m.Content.(string); !ok && m.Content != nil {
				return
			}
		}
		spans = append(spans, historySpan{start, end})
	}
	first := 0
	for first < current && messages[first].Role != "user" {
		first++
	}
	end := current + 1 - minKeep
	for end > first && messages[end].Role != "user" {
		end--
	}
	consider(first, end)
	end = len(messages) - minKeep
	for end > lastUser+1 && messages[end].Role != "assistant" {
		end--
	}
	consider(lastUser+1, end)
	if len(spans) == 2 {
		a, b := spans[0], spans[1]
		if estimateMessageTokens(messages[a.start:a.end], reasoning) < estimateMessageTokens(messages[b.start:b.end], reasoning) {
			spans[0], spans[1] = b, a
		}
	}
	return spans
}
