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

const turnSummaryPrompt = summarization.SummaryPrompt + `
- Prioritize what the next step depends on: distinguish established findings from open questions.
- For a finding based on a lookup, reading, or test, keep the finding together with the source reference needed to verify it, when one is present. Omit sources that add nothing to the remaining work.`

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
		guideReadPageRetries(executions, original, contents, budget.AvailableTokens-budget.OriginalTokens, nil)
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
	var contextQuotas map[int]int
	for i, execution := range executions {
		if execution.ReadPageRetry != nil && i < len(contents) && contents[i] != original[i] {
			if contextQuotas == nil {
				contextQuotas = make(map[int]int)
			}
			contextQuotas[i] = len(contents[i])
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
	if used > budget.AvailableTokens {
		return false
	}
	guideReadPageRetries(executions, original, contents, budget.AvailableTokens-used, contextQuotas)
	return true
}

// O lote atual, a reserva de saída e o overhead de seus resultados já foram
// descontados. Modelamos uma releitura isolada na iteração seguinte.
func guideReadPageRetries(executions []tools.ToolExecutionResult, original, contents []string, freeTokens int, contextQuotas map[int]int) {
	type candidate struct {
		index, quota int
		render       func(string) string
	}
	var candidates []candidate
	for i, execution := range executions {
		if execution.ReadPageRetry == nil || (original[i] == contents[i] && execution.ErrorCode != "raw_result_too_large") {
			continue
		}
		preserveAnnotations := execution.Result.IsError && original[i] == contents[i]
		render := func(hint string) string {
			if !preserveAnnotations {
				return hint
			}
			failure := execution.Result
			failure.Content = hint
			return tools.ContentForModel(failure)
		}
		oldCost := estimateTokens(contents[i])
		// Reserve espaço para todas as dicas antes de prometer a próxima
		// página. Isso impede que uma segunda dica gaste a folga da primeira.
		upper := estimateTokens(render(execution.ReadPageRetry.Guidance(contextQuotas[i], nil)))
		growth := min(freeTokens, max(0, upper-oldCost))
		freeTokens -= growth
		candidates = append(candidates, candidate{i, oldCost + growth, render})
	}
	for _, c := range candidates {
		execution := executions[c.index]
		hint := execution.ReadPageRetry.Guidance(contextQuotas[c.index], func(hint, args string, pageBytes int) bool {
			hintCost := estimateTokens(c.render(hint))
			if hintCost > c.quota {
				return false
			}
			call := llm.Message{Role: "assistant", ToolCalls: []llm.ToolCall{{Function: llm.FunctionCall{Name: "read_tool_result", Arguments: args}}}}
			// Um byte custa no máximo um caractere no estimador atual.
			pageTokens := (pageBytes + charsPerToken - 1) / charsPerToken
			return hintCost+estimateMessageTokens([]llm.Message{call}, false)+4+pageTokens <= freeTokens+c.quota
		})
		rendered := c.render(hint)
		if estimateTokens(rendered) <= c.quota && (!execution.Result.IsError || len(rendered) <= len(original[c.index])) {
			contents[c.index] = rendered
		} else if marker := "[raw_result_too_large]"; len(marker) <= len(contents[c.index]) {
			contents[c.index] = marker
		}
	}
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
	summary, err := r.compaction.Summarize(ctx, r.params.Model, turnSummaryPrompt, string(raw))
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
