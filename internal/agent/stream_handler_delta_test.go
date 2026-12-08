package agent

import (
	"assistente/internal/chat"
	"assistente/internal/database"
	"context"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"assistente/internal/core/ports"
	"assistente/internal/llm"
)

func waitForStreamEvents(t *testing.T, emitter *captureEmitter, count int) []captured {
	t.Helper()
	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		if events := emitter.find("chat:stream"); len(events) >= count {
			return events
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatalf("chat:stream não chegou; esperava %d evento(s)", count)
	return nil
}

func capturedNames(emitter *captureEmitter) []string {
	emitter.mu.Lock()
	defer emitter.mu.Unlock()
	names := make([]string, len(emitter.events))
	for i, event := range emitter.events {
		names[i] = event.name
	}
	return names
}

func TestBaseStreamHandlerCoalesceDeltasInOrderWithUnicode(t *testing.T) {
	emitter := &captureEmitter{}
	handler := BaseStreamHandler{
		Emitter:            emitter,
		ConversationID:     "conversation-1",
		TurnID:             "turn-1",
		AssistantMessageID: "assistant-1",
	}

	handler.OnChunk("Olá ")
	handler.OnChunk("世界")
	handler.OnChunk(" 👩🏽‍💻")

	events := waitForStreamEvents(t, emitter, 1)
	time.Sleep(StreamCoalesceInterval * 2)
	if got := len(emitter.find("chat:stream")); got != 1 {
		t.Fatalf("coalescing emitiu %d eventos, esperava 1", got)
	}
	stream := events[0].data.(ports.StreamEvent)
	if stream.ItemID != "turn:turn-1" {
		t.Fatalf("primeiro delta sem identidade canônica: %+v", stream)
	}
	if stream.Delta != "Olá 世界 👩🏽‍💻" {
		t.Fatalf("delta=%q", stream.Delta)
	}
	if !stream.Reset || stream.Sequence != 0 {
		t.Fatalf("primeiro lote precisa iniciar a tentativa: %+v", stream)
	}
	if stream.ConversationId != "conversation-1" || stream.TurnID != "turn-1" || stream.MessageID != "assistant-1" {
		t.Fatalf("correlação perdida: %+v", stream)
	}
}

func TestBaseStreamHandlerFlushPreservesSequenceAndRetryReset(t *testing.T) {
	emitter := &captureEmitter{}
	newHandler := func() *BaseStreamHandler {
		return &BaseStreamHandler{
			Emitter:            emitter,
			ConversationID:     "conversation-1",
			TurnID:             "turn-1",
			AssistantMessageID: "assistant-1",
		}
	}

	firstAttempt := newHandler()
	firstAttempt.OnChunk("primeiro")
	firstAttempt.FlushStream()
	firstAttempt.OnChunk(" segundo")
	firstAttempt.FlushStream()

	secondAttempt := newHandler()
	secondAttempt.OnChunk("recuperado")
	secondAttempt.FlushStream()

	events := emitter.find("chat:stream")
	if len(events) != 3 {
		t.Fatalf("eventos=%d, esperava 3", len(events))
	}
	first := events[0].data.(ports.StreamEvent)
	second := events[1].data.(ports.StreamEvent)
	retry := events[2].data.(ports.StreamEvent)
	if first.ItemID != "turn:turn-1" || second.ItemID != first.ItemID || retry.ItemID != first.ItemID {
		t.Fatalf("identidade mudou entre deltas/tentativas: %+v %+v %+v", first, second, retry)
	}
	if first.Delta != "primeiro" || second.Delta != " segundo" {
		t.Fatalf("buffers de deltas foram alterados após reuso: %+v %+v", first, second)
	}
	if first.Sequence != 0 || !first.Reset || second.Sequence != 1 || second.Reset {
		t.Fatalf("sequência da primeira tentativa inválida: %+v %+v", first, second)
	}
	if retry.Sequence != 0 || !retry.Reset || retry.Delta != "recuperado" {
		t.Fatalf("retry não reiniciou deterministicamente: %+v", retry)
	}
}

func TestBaseStreamHandlerResetStreamAttemptDescartaReasoningAnterior(t *testing.T) {
	emitter := &captureEmitter{}
	handler := &BaseStreamHandler{
		Emitter:            emitter,
		ConversationID:     "conversation-1",
		TurnID:             "turn-1",
		AssistantMessageID: "assistant-1",
	}

	handler.OnThinking("tentativa descartada")
	handler.ResetStreamAttempt()
	handler.OnThinking("tentativa válida")
	handler.OnThinkingDone("tentativa válida")

	_, reasoning := handler.Finalize()
	if reasoning != "tentativa válida" {
		t.Fatalf("reasoning=%q; tentativa descartada vazou para o resultado", reasoning)
	}
	thinkingEvents := emitter.find("chat:thinking")
	if len(thinkingEvents) < 4 {
		t.Fatalf("eventos de thinking=%d, esperava início/fim das duas tentativas", len(thinkingEvents))
	}
	var resetDone *ports.ThinkingEvent
	for _, captured := range thinkingEvents {
		event := captured.data.(ports.ThinkingEvent)
		if event.Done {
			resetDone = &event
			break
		}
	}
	if resetDone == nil {
		t.Fatal("reset não encerrou o thinking descartado")
	}
	if resetDone.Content != "" {
		t.Fatalf("reset promoveu reasoning descartado: %+v", *resetDone)
	}
}

func TestAgenticStreamHandlerOnErrorPreservaParcialEDiagnostico(t *testing.T) {
	emitter := &captureEmitter{}
	handler := NewAgenticStreamHandler(emitter, "conversation-1", 0, nil, "turn-1")
	handler.OnChunk("parcial")
	handler.OnThinking("raciocínio")
	handler.OnFinishReason(llm.FinishInfo{
		Provider:      "provider-1",
		Model:         "model-1",
		OutputLimit:   4096,
		ResponseBytes: 7,
	})
	handler.OnUsage(llm.Usage{
		CompletionTokens:     12,
		OutputTokensReported: true,
	})
	handler.OnError("streaming_interrupted")

	result := handler.Result()
	if result.FullResponse != "parcial" || result.Reasoning != "raciocínio" {
		t.Fatalf("parcial perdido no erro: %+v", result)
	}
	if result.Finish.Provider != "provider-1" || result.Finish.Model != "model-1" ||
		result.Finish.OutputLimit != 4096 || result.Finish.ResponseBytes != 7 {
		t.Fatalf("diagnóstico perdido no erro: %+v", result.Finish)
	}
	if !result.Usage.OutputTokensReported || result.Usage.CompletionTokens != 12 {
		t.Fatalf("usage perdido no erro: %+v", result.Usage)
	}
	events := capturedNames(emitter)
	if !slices.Contains(events, "chat:stream") {
		t.Fatalf("chunk pendente não foi descarregado: %v", events)
	}
	for _, captured := range emitter.find("chat:thinking") {
		if captured.data.(ports.ThinkingEvent).Done {
			t.Fatal("OnError intermediário não deve promover reasoning antes da decisão de retry")
		}
	}
}

func TestAgenticStreamHandlerEmiteAvisoDeRetry(t *testing.T) {
	emitter := &captureEmitter{}
	handler := NewAgenticStreamHandler(emitter, "conversation-1", 0, nil, "turn-1")

	handler.OnTurnNotice(llm.TurnNotice{Kind: llm.TurnNoticeStreamRetry, Count: 2})

	notices := emitter.find("chat:notice")
	if len(notices) != 1 {
		t.Fatalf("chat:notice=%d, esperado 1", len(notices))
	}
	notice := notices[0].data.(ports.ChatNoticeEvent)
	if notice.ConversationID != "conversation-1" ||
		notice.Kind != string(llm.TurnNoticeStreamRetry) || notice.Count != 2 {
		t.Fatalf("aviso agêntico inválido: %+v", notice)
	}
}

func TestAgenticStreamHandlerResetDescartaResultadoEDiagnosticos(t *testing.T) {
	emitter := &captureEmitter{}
	handler := NewAgenticStreamHandler(emitter, "conversation-1", 0, nil, "turn-1")
	handler.OnThinking("reasoning antigo")
	handler.OnFinishReason(llm.FinishInfo{Provider: "provider-antigo"})
	handler.OnUsage(llm.Usage{CompletionTokens: 9, OutputTokensReported: true})
	handler.OnError("erro transitório")

	handler.ResetStreamAttempt()

	result := handler.Result()
	if result.Error != "" || result.Reasoning != "" || result.Finish.Provider != "" ||
		result.Usage.OutputTokensReported {
		t.Fatalf("estado da tentativa anterior vazou: %+v", result)
	}
	thinking := emitter.find("chat:thinking")
	last := thinking[len(thinking)-1].data.(ports.ThinkingEvent)
	if !last.Done || last.Content != "" {
		t.Fatalf("reset não descartou reasoning visual: %+v", last)
	}
}

func TestAgenticDiscardReasoningPreservaDiagnosticosTerminais(t *testing.T) {
	emitter := &captureEmitter{}
	handler := NewAgenticStreamHandler(emitter, "conversation-1", 0, nil, "turn-1")
	handler.OnThinking("reasoning descartado")
	handler.OnFinishReason(llm.FinishInfo{Provider: "provider-1", ResponseBytes: 0})
	handler.OnUsage(llm.Usage{CompletionTokens: 4, OutputTokensReported: true})

	handler.DiscardStreamReasoning()
	handler.OnError("streaming_interrupted")

	result := handler.Result()
	if result.Reasoning != "" || result.Finish.Provider != "provider-1" ||
		!result.Usage.OutputTokensReported || result.Usage.CompletionTokens != 4 {
		t.Fatalf("descarte terminal alterou diagnósticos: %+v", result)
	}
	thinking := emitter.find("chat:thinking")
	doneCount := 0
	for _, captured := range thinking {
		event := captured.data.(ports.ThinkingEvent)
		if event.Done {
			doneCount++
			if event.Content != "" {
				t.Fatalf("reasoning descartado foi promovido: %+v", event)
			}
		}
	}
	if doneCount != 1 {
		t.Fatalf("eventos terminal de thinking=%d, esperado 1", doneCount)
	}
}

func TestSimpleStreamHandlerFlushesBeforeToolAndError(t *testing.T) {
	emitter := &captureEmitter{}
	service := newTestAgentService(ServiceConfig{Emitter: emitter, MsgRepo: &inMemoryMsgRepo{}})
	handler, err := service.NewSimpleStreamHandler(context.Background(), "conversation-1", "turn-1", "", nil)
	if err != nil {
		t.Fatalf("NewSimpleStreamHandler: %v", err)
	}

	handler.OnChunk("antes da tool")
	handler.OnAgentToolEvent(llm.AgentToolEvent{
		ID:     "call-1",
		Kind:   "execute",
		Status: llm.AgentToolRunning,
	})
	handler.OnChunk(" e antes do erro")
	handler.OnFinishReason(llm.FinishInfo{
		Provider: "provider-1", Model: "model-1", OutputLimit: 99, ResponseBytes: 25,
	})
	handler.OnUsage(llm.Usage{
		CompletionTokens: 7, OutputTokensReported: true,
		ReasoningTokens: 3, ReasoningTokensReported: true,
	})
	handler.OnError("falhou")

	names := capturedNames(emitter)
	want := []string{"chat:stream", "chat:tool_start", "chat:stream", "chat:tool_end", "chat:tool_failure", "chat:stream"}
	if len(names) != len(want) {
		t.Fatalf("ordem=%v, esperava %v", names, want)
	}
	for i := range want {
		if names[i] != want[i] {
			t.Fatalf("ordem=%v, esperava %v", names, want)
		}
	}
	terminal := emitter.find("chat:stream")[2].data.(ports.StreamEvent)
	if !terminal.Done || terminal.Error != "falhou" || terminal.Delta != "" {
		t.Fatalf("terminal de erro inválido: %+v", terminal)
	}
	if terminal.Provider != "provider-1" || terminal.Model != "model-1" ||
		terminal.EffectiveOutputLimit != 99 ||
		terminal.ResponseBytes == nil || *terminal.ResponseBytes != 25 ||
		terminal.OutputTokens == nil || *terminal.OutputTokens != 7 ||
		terminal.ReasoningTokens == nil || *terminal.ReasoningTokens != 3 {
		t.Fatalf("diagnóstico simples perdido: %+v", terminal)
	}
}

func TestSimpleStreamHandlerFlushesBeforeSegmentAndResetsNextDelta(t *testing.T) {
	emitter := &captureEmitter{}
	service := newTestAgentService(ServiceConfig{Emitter: emitter, MsgRepo: &inMemoryMsgRepo{}})
	handler, err := service.NewSimpleStreamHandler(context.Background(), "conversation-1", "turn-1", "", nil)
	if err != nil {
		t.Fatalf("NewSimpleStreamHandler: %v", err)
	}

	handler.OnChunk("segmento um")
	handler.OnSegmentDone()
	handler.OnChunk("segmento dois")
	handler.FlushStream()

	names := capturedNames(emitter)
	want := []string{"chat:stream", "chat:segment_done", "chat:stream"}
	if len(names) != len(want) {
		t.Fatalf("ordem=%v, esperava %v", names, want)
	}
	for i := range want {
		if names[i] != want[i] {
			t.Fatalf("ordem=%v, esperava %v", names, want)
		}
	}
	streams := emitter.find("chat:stream")
	next := streams[1].data.(ports.StreamEvent)
	if !next.Reset || next.Sequence != 0 || next.Delta != "segmento dois" {
		t.Fatalf("novo segmento não reiniciou o acumulador visual: %+v", next)
	}
}

func TestSimpleStreamHandlerFlushesBeforeDoneAndOutputLimit(t *testing.T) {
	emitter := &captureEmitter{}
	service := newTestAgentService(ServiceConfig{Emitter: emitter, MsgRepo: &inMemoryMsgRepo{}})
	handler, err := service.NewSimpleStreamHandler(context.Background(), "conversation-1", "turn-1", "", nil)
	if err != nil {
		t.Fatalf("NewSimpleStreamHandler: %v", err)
	}

	handler.OnChunk("parcial")
	handler.OnFinishReason(llm.FinishInfo{Reason: llm.FinishReasonMaxTokens})
	handler.OnDone("parcial", llm.Usage{}, "modelo")

	names := capturedNames(emitter)
	if len(names) < 3 || names[0] != "chat:stream" || names[1] != "chat:stream" || names[len(names)-1] != "chat:done" {
		t.Fatalf("flush/terminais fora de ordem: %v", names)
	}
	streams := emitter.find("chat:stream")
	if delta := streams[0].data.(ports.StreamEvent); delta.Delta != "parcial" || delta.Done {
		t.Fatalf("delta inválido: %+v", delta)
	}
	if terminal := streams[1].data.(ports.StreamEvent); !terminal.Done || terminal.Delta != "" {
		t.Fatalf("terminal inválido: %+v", terminal)
	}
	done := emitter.find("chat:done")[0].data.(ports.DoneEvent)
	if done.Reason != "output_limit" || done.TurnID != "turn-1" {
		t.Fatalf("chat:done inválido: %+v", done)
	}
}

func TestDiscardContinuationReasoningEmitsOnlyForNewContent(t *testing.T) {
	emitter := &captureEmitter{}
	handler := NewAgenticStreamHandler(emitter, "conversation", 0, nil, "turn")
	handler.SetInitialResponse("prefixo", "base")
	handler.DiscardStreamReasoning()
	if len(emitter.find("chat:thinking")) != 0 {
		t.Fatal("base sem delta emitiu evento redundante")
	}
	handler.OnThinking(" transitório")
	handler.DiscardStreamReasoning()
	captured := emitter.find("chat:thinking")
	last := captured[len(captured)-1].data.(ports.ThinkingEvent)
	if !last.Done || last.Content != "base" {
		t.Fatalf("descarte perdeu base: %+v", last)
	}
	before := len(captured)
	handler.DiscardStreamReasoning()
	if len(emitter.find("chat:thinking")) != before {
		t.Fatal("segundo descarte emitiu evento redundante")
	}
	_, reasoning := handler.Finalize()
	if reasoning != "base" {
		t.Fatalf("base perdida: %q", reasoning)
	}
}

func TestThinkingDonePreservesPublishedCutsThroughHandler(t *testing.T) {
	ctx := database.WithUserID(context.Background(), "user")
	projection := chat.NewLiveProjection(nil)
	execution, err := projection.Admit(ctx, "conversation", "question", "execution", func() (database.ChatTimelineVersion, error) {
		return database.ChatTimelineVersion{Incarnation: "storage", Revision: 1}, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	handler := &BaseStreamHandler{Emitter: &captureEmitter{}, ConversationID: "conversation", TurnID: "question", AssistantMessageID: "answer"}
	handler.BindProjection(execution.StartStream(0))
	defer handler.Finalize()
	handler.OnThinking("primeiro 🦜")
	handler.OnChunk("[link](https://example.com)")
	handler.CutSegment()
	handler.OnThinking(" segundo")
	before, err := projection.Snapshot(ctx, "conversation", "question")
	if err != nil {
		t.Fatal(err)
	}
	handler.OnThinkingDone("primeiro 🦜 segundo")
	after, err := projection.Snapshot(ctx, "conversation", "question")
	if err != nil {
		t.Fatal(err)
	}
	if after.Thinking || !reflect.DeepEqual(before.Streams[0].Segments, after.Streams[0].Segments) {
		t.Fatalf("thinking completion changed published segments: before=%+v after=%+v", before.Streams, after.Streams)
	}
	handler.OnThinkingDone("substituição explícita")
	replaced, _ := projection.Snapshot(ctx, "conversation", "question")
	if reflect.DeepEqual(after.Streams[0].Segments, replaced.Streams[0].Segments) {
		t.Fatal("changed reasoning was not replaced")
	}
}

func TestLongReasoningPublishesOnlyLifecycleEvents(t *testing.T) {
	emitter := &captureEmitter{}
	h := NewAgenticStreamHandler(emitter, "conversation", 0, nil, "turn")
	chunk := strings.Repeat("r", 256)
	const fragments = 2048
	for i := 0; i < fragments; i++ {
		h.OnThinking(chunk)
	}
	events := emitter.find("chat:thinking")
	if len(events) != 1 || !events[0].data.(ports.ThinkingEvent).Started {
		t.Fatalf("eventos intermediários: %d", len(events))
	}
	h.FinishThinkingIfActive()
	_, full := h.Finalize()
	events = emitter.find("chat:thinking")
	if len(events) != 2 || !events[1].data.(ports.ThinkingEvent).Done || events[1].data.(ports.ThinkingEvent).Content != full || full != strings.Repeat(chunk, fragments) {
		t.Fatal("fechamento não preservou a cadeia completa")
	}
}
