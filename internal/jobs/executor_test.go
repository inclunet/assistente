package jobs

import (
	"context"
	"encoding/json"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"

	"assistente/internal/eventctx"
	"assistente/internal/logging"
	"assistente/internal/toolctx"
	"assistente/internal/toolinvocations"
	"assistente/internal/tools"
	"assistente/internal/tools/invocationctx"
	"assistente/internal/userctx"
)

type secretStoreFunc func(ctx context.Context, key string) (string, error)

func (f secretStoreFunc) GetSecret(ctx context.Context, key string) (string, error) {
	return f(ctx, key)
}

// --- resolveForEachItems ---

func TestResolveForEachItems_SimpleKey(t *testing.T) {
	output := map[string]any{
		"results": []any{
			map[string]any{"id": "a"},
			map[string]any{"id": "b"},
		},
	}

	items := resolveForEachItems(output, "results")
	if len(items) != 2 {
		t.Fatalf("expected 2 items, got %d", len(items))
	}
}

func TestResolveForEachItems_NestedPath(t *testing.T) {
	output := map[string]any{
		"data": map[string]any{
			"rows": []any{"x", "y", "z"},
		},
	}

	items := resolveForEachItems(output, "data.rows")
	if len(items) != 3 {
		t.Fatalf("expected 3 items, got %d", len(items))
	}
}

func TestResolveForEachItems_MissingKey(t *testing.T) {
	output := map[string]any{"other": "value"}
	items := resolveForEachItems(output, "missing")
	if items != nil {
		t.Fatalf("expected nil, got %v", items)
	}
}

func TestResolveForEachItems_NotArray(t *testing.T) {
	output := map[string]any{"field": "string-value"}
	items := resolveForEachItems(output, "field")
	if items != nil {
		t.Fatalf("expected nil for non-array, got %v", items)
	}
}

func TestResolveForEachItems_ContentArray(t *testing.T) {
	output := map[string]any{
		"content": []any{
			map[string]any{"id": "tenant-1", "name": "acme"},
			map[string]any{"id": "tenant-2", "name": "globex"},
		},
	}

	items := resolveForEachItems(output, "content")
	if len(items) != 2 {
		t.Fatalf("expected 2 items, got %d", len(items))
	}
	first := items[0].(map[string]any)
	if first["id"] != "tenant-1" {
		t.Errorf("expected 'tenant-1', got %v", first["id"])
	}
}

// collectEvents subscribes to an event and collects payloads in a thread-safe way.
type eventCollector struct {
	mu     sync.Mutex
	events []map[string]any
	wg     sync.WaitGroup
}

func newEventCollector(eb *EventBus, eventName string, expectedCount int) *eventCollector {
	c := &eventCollector{}
	c.wg.Add(expectedCount)
	eb.Subscribe(eventName, "test-collector", func(_ context.Context, _ string, payload map[string]any) {
		cp := make(map[string]any, len(payload))
		for k, v := range payload {
			cp[k] = v
		}
		c.mu.Lock()
		c.events = append(c.events, cp)
		c.mu.Unlock()
		c.wg.Done()
	})
	return c
}

func (c *eventCollector) wait(t *testing.T, timeout time.Duration) []map[string]any {
	t.Helper()
	done := make(chan struct{})
	go func() {
		c.wg.Wait()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(timeout):
		t.Fatal("timeout waiting for events")
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.events
}

// --- Fan-out payload via emitSuccess ---

func TestEmitSuccess_FanOut_MapItems_FlattenedPayload(t *testing.T) {
	eb := NewEventBus()

	executor := mustNewJobExecutor(t, ExecutorConfig{
		EventBus:       eb,
		CircuitBreaker: NewCircuitBreaker(),
	})

	job := &Job{
		ID: "upstream-job",
		Events: EventsConfig{
			OnSuccess: "job.upstream.success",
			ForEach:   "content",
		},
	}

	rl := &RunLog{
		RunID: "run-001",
		JobID: "upstream-job",
		Output: map[string]any{
			"content": []any{
				map[string]any{"key": "PROJ-100", "summary": "Fix bug", "priority": "high"},
				map[string]any{"key": "PROJ-200", "summary": "Add feature", "priority": "low"},
			},
		},
	}

	collector := newEventCollector(eb, "job.upstream.success", 2)
	executor.emitSuccess(context.Background(), job, rl, &TriggerContext{Type: TriggerManual})
	received := collector.wait(t, 2*time.Second)

	if len(received) != 2 {
		t.Fatalf("expected 2 events, got %d", len(received))
	}

	// Build a map by _fan_out_index to avoid ordering issues
	byIndex := make(map[int]map[string]any)
	for _, ev := range received {
		idx := ev["_fan_out_index"].(int)
		byIndex[idx] = ev
	}

	ev0 := byIndex[0]
	if ev0["key"] != "PROJ-100" {
		t.Errorf("event[0] key: got %v, want PROJ-100", ev0["key"])
	}
	if ev0["summary"] != "Fix bug" {
		t.Errorf("event[0] summary: got %v, want 'Fix bug'", ev0["summary"])
	}
	if ev0["priority"] != "high" {
		t.Errorf("event[0] priority: got %v, want 'high'", ev0["priority"])
	}
	if ev0["_fan_out_total"] != 2 {
		t.Errorf("event[0] _fan_out_total: got %v, want 2", ev0["_fan_out_total"])
	}
	if _, hasItem := ev0["item"]; hasItem {
		t.Error("event[0] should NOT have 'item' wrapper key")
	}

	ev1 := byIndex[1]
	if ev1["key"] != "PROJ-200" {
		t.Errorf("event[1] key: got %v, want PROJ-200", ev1["key"])
	}
	if ev1["summary"] != "Add feature" {
		t.Errorf("event[1] summary: got %v, want 'Add feature'", ev1["summary"])
	}
}

func TestEmitSuccess_FanOut_ScalarItems_WrappedInContent(t *testing.T) {
	eb := NewEventBus()

	executor := mustNewJobExecutor(t, ExecutorConfig{
		EventBus:       eb,
		CircuitBreaker: NewCircuitBreaker(),
	})

	job := &Job{
		ID: "scalar-job",
		Events: EventsConfig{
			OnSuccess: "job.scalar.success",
			ForEach:   "tags",
		},
	}

	rl := &RunLog{
		RunID: "run-002",
		JobID: "scalar-job",
		Output: map[string]any{
			"tags": []any{"alpha", "beta", "gamma"},
		},
	}

	collector := newEventCollector(eb, "job.scalar.success", 3)
	executor.emitSuccess(context.Background(), job, rl, &TriggerContext{Type: TriggerManual})
	received := collector.wait(t, 2*time.Second)

	if len(received) != 3 {
		t.Fatalf("expected 3 events, got %d", len(received))
	}

	byIndex := make(map[int]map[string]any)
	for _, ev := range received {
		idx := ev["_fan_out_index"].(int)
		byIndex[idx] = ev
	}

	expected := []string{"alpha", "beta", "gamma"}
	for i, want := range expected {
		ev := byIndex[i]
		if ev["content"] != want {
			t.Errorf("event[%d] content: got %v, want %q", i, ev["content"], want)
		}
		if ev["_fan_out_total"] != 3 {
			t.Errorf("event[%d] _fan_out_total: got %v, want 3", i, ev["_fan_out_total"])
		}
	}
}

func TestEmitSuccess_NoFanOut_SingleEvent(t *testing.T) {
	eb := NewEventBus()

	executor := mustNewJobExecutor(t, ExecutorConfig{
		EventBus:       eb,
		CircuitBreaker: NewCircuitBreaker(),
	})

	job := &Job{
		ID: "simple-job",
		Events: EventsConfig{
			OnSuccess: "job.simple.success",
		},
	}

	rl := &RunLog{
		RunID:  "run-003",
		JobID:  "simple-job",
		Output: map[string]any{"status": "ok", "count": 42},
	}

	collector := newEventCollector(eb, "job.simple.success", 1)
	executor.emitSuccess(context.Background(), job, rl, &TriggerContext{Type: TriggerManual})
	received := collector.wait(t, 2*time.Second)

	if len(received) != 1 {
		t.Fatalf("expected 1 event, got %d", len(received))
	}

	ev := received[0]
	if ev["status"] != "ok" {
		t.Errorf("status: got %v, want 'ok'", ev["status"])
	}
	if ev["count"] != 42 {
		t.Errorf("count: got %v, want 42", ev["count"])
	}
}

func TestEmitSuccess_DoesNotRecordEventWithoutEnabledConsumer(t *testing.T) {
	eb := NewEventBus()
	executor := mustNewJobExecutor(t, ExecutorConfig{
		EventBus:       eb,
		CircuitBreaker: NewCircuitBreaker(),
	})
	job := &Job{
		ID:     "producer",
		Events: EventsConfig{OnSuccess: "pipeline.card"},
	}
	rl := &RunLog{
		RunID:  "run-dropped",
		JobID:  job.ID,
		Output: map[string]any{"id": "card-1"},
	}

	executor.emitSuccess(context.Background(), job, rl, &TriggerContext{Type: TriggerInterval})

	if len(rl.EventsEmitted) != 0 {
		t.Fatalf("run registrou evento sem consumidor como emitido: %#v", rl.EventsEmitted)
	}
	if len(rl.DomainEvents) != 0 {
		t.Fatalf("timeline registrou evento sem consumidor como emitido: %#v", rl.DomainEvents)
	}
	if got := eb.Stats().EventsDropped; got != 1 {
		t.Fatalf("events_dropped = %d, want 1", got)
	}
}

func TestEmitSuccess_FanOutCountsEligibleEventsDroppedWithoutConsumer(t *testing.T) {
	eb := NewEventBus()
	executor := mustNewJobExecutor(t, ExecutorConfig{
		EventBus:       eb,
		CircuitBreaker: NewCircuitBreaker(),
	})
	job := &Job{
		ID: "producer-fanout",
		Events: EventsConfig{
			OnSuccess: "pipeline.cards",
			ForEach:   "cards",
		},
	}
	rl := &RunLog{
		RunID: "run-fanout-dropped",
		JobID: job.ID,
		Output: map[string]any{
			"cards": []any{
				map[string]any{"id": "TA-1"},
				map[string]any{"id": "TA-2"},
			},
		},
	}

	executor.emitSuccess(context.Background(), job, rl, &TriggerContext{Type: TriggerInterval})

	if len(rl.EventsEmitted) != 0 || len(rl.DomainEvents) != 0 {
		t.Fatalf("fan-out sem consumidor foi registrado como emitido: %#v / %#v", rl.EventsEmitted, rl.DomainEvents)
	}
	if got := eb.Stats().EventsDropped; got != 2 {
		t.Fatalf("events_dropped = %d, want 2", got)
	}
}

func TestEmitSuccess_FanOut_EmptyAndInvalidPaths(t *testing.T) {
	for _, prefix := range []string{"", "event."} {
		for _, field := range []string{"empty", "missing", "scalar", "null"} {
			path := prefix + field
			t.Run(path, func(t *testing.T) {
				bus := NewEventBus()
				executor := mustNewJobExecutor(t, ExecutorConfig{EventBus: bus, CircuitBreaker: NewCircuitBreaker()})
				source := map[string]any{"empty": []any{}, "scalar": "hello", "null": nil}
				run := &RunLog{Output: source}
				job := &Job{Events: EventsConfig{OnSuccess: "changed", ForEach: path}}
				executor.emitSuccess(context.Background(), job, run, &TriggerContext{EventPayload: source})
				if bus.Stats().EventsDropped != 0 || len(run.EventsEmitted) != 0 {
					t.Fatal("unexpected publication", run.EventsEmitted)
				}
				if field == "empty" {
					if len(run.DomainEvents) != 0 {
						t.Fatal(run.DomainEvents)
					}
				} else if len(run.DomainEvents) != 1 || run.DomainEvents[0].Type != "invalid_for_each" || !strings.Contains(run.DomainEvents[0].Message, path) {
					t.Fatal("missing path diagnostic", run.DomainEvents)
				}
			})
		}
	}
}

func TestEmitSuccess_InvalidFanOutInSavedRun(t *testing.T) {
	repo, ctx, _ := setupJobsRepositoryTest(t)
	job := testRepositoryJob("invalid-fanout", "Invalid fan-out")
	job.Events = EventsConfig{OnSuccess: "changed", ForEach: "event.missing"}
	if err := repo.SaveJob(ctx, job); err != nil {
		t.Fatal(err)
	}
	registry := tools.NewRegistry()
	registry.MustRegister(&fakeTool{name: job.Tool, response: `{"ok":true}`})
	executor := mustNewJobExecutor(t, ExecutorConfig{Repository: repo, ToolRegistry: registry, CircuitBreaker: NewCircuitBreaker(), EventBus: NewEventBus()})
	run := executor.Execute(ctx, job, &TriggerContext{Type: TriggerManual})
	detail, err := repo.GetRunDetail(ctx, job.ID, run.RunID)
	if err != nil {
		t.Fatal(err)
	}
	if detail.Status != RunStatusCompleted || len(detail.DomainEvents) != 1 || detail.DomainEvents[0].Type != "invalid_for_each" || detail.DomainEvents[0].Event != "changed" {
		t.Fatalf("status=%s error=%s events=%v", detail.Status, run.Error, detail.DomainEvents)
	}
}

func TestResolveForEachItems_NativeAndLegacyPaths(t *testing.T) {
	source := map[string]any{"data": map[string]any{"keys": []string{"a", "b"}, "empty": []string{}}}
	if items := resolveForEachItems(source, ".data..keys."); len(items) != 2 || items[0] != "a" || items[1] != "b" {
		t.Fatal(items)
	}
	if items := resolveForEachItems(source, "data.empty"); items == nil || len(items) != 0 {
		t.Fatal(items)
	}
}

func TestEmitSuccess_EventFanOut_CompareReferences(t *testing.T) {
	items := []any{
		map[string]any{"id": "same", "version": "1"},
		map[string]any{"id": "changed", "version": "2"},
		map[string]any{"id": "new", "version": "1"},
	}
	for _, path := range []string{"event.issues", "event.data.issues"} {
		t.Run(path, func(t *testing.T) {
			bus := NewEventBus()
			executor := mustNewJobExecutor(t, ExecutorConfig{EventBus: bus, CircuitBreaker: NewCircuitBreaker()})
			event := map[string]any{"group": "batch"}
			if path == "event.issues" {
				event["issues"] = items
			} else {
				event["data"] = map[string]any{"issues": items}
			}
			run := &RunLog{RunID: "origin", Output: map[string]any{"refs": map[string]any{"same": "1", "changed": "1", "other": "0"}}}
			job := &Job{ID: "compare", Events: EventsConfig{
				OnSuccess: "changed", ForEach: path,
				EmitWhen:        `{{ and (eq .event.group "batch") (ne (index .tool_output.refs .output.id) .output.version) }}`,
				PayloadTemplate: `{"id":"{{ .output.id }}","group":"{{ .event.group }}","refs":{{ len .tool_output.refs }},"i":{{ .output._fan_out_index }},"n":{{ .output._fan_out_total }}}`,
			}}
			received := make(chan map[string]any, len(items))
			bus.Subscribe("changed", "consumer", func(_ context.Context, _ string, payload map[string]any) { received <- payload })
			executor.emitSuccess(context.Background(), job, run, &TriggerContext{EventPayload: event})
			bus.Close()
			close(received)
			if len(received) != 2 || len(run.EventsEmitted) != 1 || run.EventsEmitted[0] != "changed x2" {
				t.Fatalf("delivered %d, recorded %v", len(received), run.EventsEmitted)
			}
			want := map[string]float64{"changed": 1, "new": 2}
			for ev := range received {
				id, _ := ev["id"].(string)
				idx, ok := want[id]
				if !ok || ev["i"] != idx || ev["n"] != float64(3) || ev["refs"] != float64(3) || ev["group"] != "batch" || ev["_chain_id"] != "origin" {
					t.Fatal(ev)
				}
				if _, leaked := ev["tool_output"]; leaked {
					t.Fatal(ev)
				}
				delete(want, id)
			}
		})
	}
}

// --- emit_when: single event ---

func TestEmitSuccess_EmitWhen_ConditionMet_Emits(t *testing.T) {
	eb := NewEventBus()
	executor := mustNewJobExecutor(t, ExecutorConfig{
		EventBus:       eb,
		CircuitBreaker: NewCircuitBreaker(),
	})

	job := &Job{
		ID: "cond-job",
		Events: EventsConfig{
			OnSuccess: "cond.success",
			EmitWhen:  `{{ and (eq .output.status "done") (eq .tool_output.id "123") }}`,
		},
	}

	rl := &RunLog{
		RunID:  "run-cond-1",
		JobID:  "cond-job",
		Output: map[string]any{"status": "done", "id": "123"},
	}

	collector := newEventCollector(eb, "cond.success", 1)
	executor.emitSuccess(context.Background(), job, rl, &TriggerContext{Type: TriggerManual})
	received := collector.wait(t, 2*time.Second)

	if len(received) != 1 {
		t.Fatalf("expected 1 event, got %d", len(received))
	}
	if received[0]["id"] != "123" {
		t.Errorf("id: got %v, want 123", received[0]["id"])
	}
}

func TestEmitSuccess_EmitWhen_ConditionNotMet_Skips(t *testing.T) {
	eb := NewEventBus()
	executor := mustNewJobExecutor(t, ExecutorConfig{
		EventBus:       eb,
		CircuitBreaker: NewCircuitBreaker(),
	})

	job := &Job{
		ID: "skip-job",
		Events: EventsConfig{
			OnSuccess: "skip.success",
			EmitWhen:  `{{ eq .output.status "done" }}`,
		},
	}

	rl := &RunLog{
		RunID:  "run-skip-1",
		JobID:  "skip-job",
		Output: map[string]any{"status": "open"},
	}

	var received []map[string]any
	eb.Subscribe("skip.success", "spy", func(_ context.Context, _ string, payload map[string]any) {
		received = append(received, payload)
	})

	executor.emitSuccess(context.Background(), job, rl, &TriggerContext{Type: TriggerManual})
	time.Sleep(100 * time.Millisecond)

	if len(received) != 0 {
		t.Fatalf("expected 0 events (condition not met), got %d", len(received))
	}
	if len(rl.EventsEmitted) != 0 {
		t.Errorf("expected no events emitted in run log, got %v", rl.EventsEmitted)
	}
}

func TestEmitSuccess_EmitWhen_AccessesEventPayload(t *testing.T) {
	eb := NewEventBus()
	executor := mustNewJobExecutor(t, ExecutorConfig{
		EventBus:       eb,
		CircuitBreaker: NewCircuitBreaker(),
	})

	job := &Job{
		ID: "event-ctx-job",
		Events: EventsConfig{
			OnSuccess: "event.ctx.success",
			EmitWhen:  `{{ eq .event.action "deploy" }}`,
		},
	}

	rl := &RunLog{
		RunID:  "run-ectx-1",
		JobID:  "event-ctx-job",
		Output: map[string]any{"result": "ok"},
	}

	trigCtx := &TriggerContext{
		Type:         TriggerEvent,
		EventPayload: map[string]any{"action": "deploy"},
	}

	collector := newEventCollector(eb, "event.ctx.success", 1)
	executor.emitSuccess(context.Background(), job, rl, trigCtx)
	received := collector.wait(t, 2*time.Second)

	if len(received) != 1 {
		t.Fatalf("expected 1 event, got %d", len(received))
	}
}

func TestEmitSuccess_EmitWhen_EventMismatch_Skips(t *testing.T) {
	eb := NewEventBus()
	executor := mustNewJobExecutor(t, ExecutorConfig{
		EventBus:       eb,
		CircuitBreaker: NewCircuitBreaker(),
	})

	job := &Job{
		ID: "event-mismatch",
		Events: EventsConfig{
			OnSuccess: "mismatch.success",
			EmitWhen:  `{{ eq .event.action "deploy" }}`,
		},
	}

	rl := &RunLog{
		RunID:  "run-mm-1",
		JobID:  "event-mismatch",
		Output: map[string]any{"result": "ok"},
	}

	trigCtx := &TriggerContext{
		Type:         TriggerEvent,
		EventPayload: map[string]any{"action": "rollback"},
	}

	var received []map[string]any
	eb.Subscribe("mismatch.success", "spy", func(_ context.Context, _ string, payload map[string]any) {
		received = append(received, payload)
	})

	executor.emitSuccess(context.Background(), job, rl, trigCtx)
	time.Sleep(100 * time.Millisecond)

	if len(received) != 0 {
		t.Fatalf("expected 0 events (event mismatch), got %d", len(received))
	}
}

// --- emit_when: fan-out per-item filtering ---

func TestEmitSuccess_EmitWhen_FanOut_FiltersItems(t *testing.T) {
	eb := NewEventBus()
	executor := mustNewJobExecutor(t, ExecutorConfig{
		EventBus:       eb,
		CircuitBreaker: NewCircuitBreaker(),
	})

	job := &Job{
		ID: "fanout-filter",
		Events: EventsConfig{
			OnSuccess: "filtered.fanout",
			ForEach:   "issues",
			EmitWhen:  `{{ and (eq .output.priority "high") (eq (len .tool_output.issues) 3) }}`,
		},
	}

	rl := &RunLog{
		RunID: "run-ff-1",
		JobID: "fanout-filter",
		Output: map[string]any{
			"issues": []any{
				map[string]any{"key": "A-1", "priority": "high"},
				map[string]any{"key": "A-2", "priority": "low"},
				map[string]any{"key": "A-3", "priority": "high"},
			},
		},
	}

	collector := newEventCollector(eb, "filtered.fanout", 2)
	executor.emitSuccess(context.Background(), job, rl, &TriggerContext{Type: TriggerManual})
	received := collector.wait(t, 2*time.Second)

	if len(received) != 2 {
		t.Fatalf("expected 2 events (only high priority), got %d", len(received))
	}

	keys := make(map[string]bool)
	for _, ev := range received {
		keys[ev["key"].(string)] = true
	}
	if !keys["A-1"] || !keys["A-3"] {
		t.Errorf("expected A-1 and A-3, got %v", keys)
	}
	if keys["A-2"] {
		t.Error("A-2 (low priority) should have been filtered out")
	}
}

func TestEmitSuccess_EmitWhen_FanOut_AllFiltered(t *testing.T) {
	eb := NewEventBus()
	executor := mustNewJobExecutor(t, ExecutorConfig{
		EventBus:       eb,
		CircuitBreaker: NewCircuitBreaker(),
	})

	job := &Job{
		ID: "all-filtered",
		Events: EventsConfig{
			OnSuccess: "none.emitted",
			ForEach:   "items",
			EmitWhen:  `{{ eq .output.status "critical" }}`,
		},
	}

	rl := &RunLog{
		RunID: "run-af-1",
		JobID: "all-filtered",
		Output: map[string]any{
			"items": []any{
				map[string]any{"id": "1", "status": "ok"},
				map[string]any{"id": "2", "status": "warning"},
			},
		},
	}

	var received []map[string]any
	eb.Subscribe("none.emitted", "spy", func(_ context.Context, _ string, payload map[string]any) {
		received = append(received, payload)
	})

	executor.emitSuccess(context.Background(), job, rl, &TriggerContext{Type: TriggerManual})
	time.Sleep(100 * time.Millisecond)

	if len(received) != 0 {
		t.Fatalf("expected 0 events (all filtered), got %d", len(received))
	}
}

// --- End-to-end: fan-out + template resolution in downstream ---

func TestFanOut_DownstreamTemplateResolution(t *testing.T) {
	output := map[string]any{
		"issues": []any{
			map[string]any{"key": "TASK-1", "title": "First", "assignee": "alice"},
			map[string]any{"key": "TASK-2", "title": "Second", "assignee": "bob"},
		},
	}

	items := resolveForEachItems(output, "issues")
	if len(items) != 2 {
		t.Fatalf("expected 2, got %d", len(items))
	}

	for i, item := range items {
		payload := make(map[string]any)
		if m, ok := item.(map[string]any); ok {
			for k, v := range m {
				payload[k] = v
			}
		}
		payload["_fan_out_index"] = i
		payload["_fan_out_total"] = len(items)

		ctx := &TemplateContext{Event: payload}

		key, err := resolveTemplate("{{ .event.key }}", ctx)
		if err != nil {
			t.Fatalf("item[%d] resolve key error: %v", i, err)
		}

		title, err := resolveTemplate("{{ .event.title }}", ctx)
		if err != nil {
			t.Fatalf("item[%d] resolve title error: %v", i, err)
		}

		if i == 0 {
			if key != "TASK-1" {
				t.Errorf("item[0] key = %q, want TASK-1", key)
			}
			if title != "First" {
				t.Errorf("item[0] title = %q, want First", title)
			}
		}
		if i == 1 {
			if key != "TASK-2" {
				t.Errorf("item[1] key = %q, want TASK-2", key)
			}
			if title != "Second" {
				t.Errorf("item[1] title = %q, want Second", title)
			}
		}
	}
}

// --- fakeTool for Execute tests ---

type fakeTool struct {
	identity  tools.MCPToolIdentity
	name      string
	params    json.RawMessage
	response  string
	callCount int
	lastArgs  json.RawMessage
	lastCtx   context.Context
}

func (f *fakeTool) MCPIdentity() tools.MCPToolIdentity { return f.identity }

func (f *fakeTool) Name() string                { return f.name }
func (f *fakeTool) Description() string         { return "fake tool for testing" }
func (f *fakeTool) Parameters() json.RawMessage { return f.params }
func (f *fakeTool) Execute(ctx context.Context, args json.RawMessage) (tools.ToolResult, error) {
	f.callCount++
	f.lastCtx = ctx
	f.lastArgs = args
	return tools.ToolResult{Content: f.response}, nil
}

type contextLoggingTool struct {
	name string
}

func (t *contextLoggingTool) Name() string        { return t.name }
func (t *contextLoggingTool) Description() string { return "tool de teste com log contextual" }
func (t *contextLoggingTool) Parameters() json.RawMessage {
	return json.RawMessage(`{"type":"object"}`)
}
func (t *contextLoggingTool) Execute(ctx context.Context, _ json.RawMessage) (tools.ToolResult, error) {
	logging.Logger(ctx, "jobs.test-tool").Info("tool executada")
	return tools.ToolResult{Content: `{"ok":true}`}, nil
}

type capturedLog struct {
	message string
	attrs   []slog.Attr
}

type logCaptureSink struct {
	mu      sync.Mutex
	records []capturedLog
}

type logCaptureHandler struct {
	sink  *logCaptureSink
	attrs []slog.Attr
}

func (h *logCaptureHandler) Enabled(context.Context, slog.Level) bool { return true }

func (h *logCaptureHandler) Handle(_ context.Context, record slog.Record) error {
	attrs := make([]slog.Attr, 0, len(h.attrs)+record.NumAttrs())
	attrs = append(attrs, h.attrs...)
	record.Attrs(func(attr slog.Attr) bool {
		attrs = append(attrs, attr)
		return true
	})
	h.sink.mu.Lock()
	h.sink.records = append(h.sink.records, capturedLog{message: record.Message, attrs: attrs})
	h.sink.mu.Unlock()
	return nil
}

func (h *logCaptureHandler) WithAttrs(attrs []slog.Attr) slog.Handler {
	merged := make([]slog.Attr, 0, len(h.attrs)+len(attrs))
	merged = append(merged, h.attrs...)
	merged = append(merged, attrs...)
	return &logCaptureHandler{sink: h.sink, attrs: merged}
}

func (h *logCaptureHandler) WithGroup(string) slog.Handler { return h }

func (s *logCaptureSink) snapshot() []capturedLog {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]capturedLog, len(s.records))
	copy(out, s.records)
	return out
}

func TestExecute_EventChainReplacesParentRunLogIdentity(t *testing.T) {
	defaultLogger := slog.Default()
	sink := &logCaptureSink{}
	slog.SetDefault(slog.New(&logCaptureHandler{sink: sink}))
	t.Cleanup(func() { slog.SetDefault(defaultLogger) })

	registry := tools.NewRegistry()
	registry.MustRegister(&contextLoggingTool{name: "context_log"})
	eventBus := NewEventBus()
	executor := mustNewJobExecutor(t, ExecutorConfig{
		ToolRegistry:   registry,
		EventBus:       eventBus,
		CircuitBreaker: NewCircuitBreaker(),
	})

	parent := &Job{
		ID:   "parent-job",
		Tool: "context_log",
		Events: EventsConfig{
			OnSuccess: "parent.completed",
		},
	}
	child := &Job{ID: "child-job", Tool: "context_log"}
	childRun := make(chan *RunLog, 1)
	eventBus.Subscribe("parent.completed", child.ID, func(ctx context.Context, eventName string, payload map[string]any) {
		chainID, _ := payload["_chain_id"].(string)
		chainHistory, _ := payload["_chain_history"].([]string)
		childRun <- executor.Execute(ctx, child, &TriggerContext{
			Type:         TriggerEvent,
			EventName:    eventName,
			EventPayload: payload,
			ChainID:      chainID,
			ChainHistory: chainHistory,
		})
	})

	ctx := userctx.WithUserID(context.Background(), "user-1")
	ctx = invocationctx.With(ctx, invocationctx.InvocationContext{
		ConversationID: "conversation-1",
		TurnID:         "turn-1",
	})
	ctx = logging.WithAttrs(ctx,
		slog.String("job_id", "stale-job"),
		slog.String("run_id", "stale-run"),
		slog.String("trigger_type", "stale-trigger"),
		slog.String("trigger_event", "stale-event"),
		slog.String("trigger_chain_id", "stale-chain"),
		slog.String("request_id", "request-1"),
	)

	parentRun := executor.Execute(ctx, parent, &TriggerContext{Type: TriggerManual})
	var gotChildRun *RunLog
	select {
	case gotChildRun = <-childRun:
	case <-time.After(2 * time.Second):
		t.Fatal("timeout aguardando execução do job filho")
	}
	eventBus.Close()

	var childToolLog *capturedLog
	for _, record := range sink.snapshot() {
		if record.message == "tool executada" && attrString(record.attrs, "job_id") == child.ID {
			record := record
			childToolLog = &record
			break
		}
	}
	if childToolLog == nil {
		t.Fatal("log da tool do job filho não capturado")
	}

	assertCapturedAttrOnce(t, childToolLog.attrs, "job_id", child.ID)
	assertCapturedAttrOnce(t, childToolLog.attrs, "run_id", gotChildRun.RunID)
	assertCapturedAttrOnce(t, childToolLog.attrs, "trigger_type", string(TriggerEvent))
	assertCapturedAttrOnce(t, childToolLog.attrs, "trigger_event", "parent.completed")
	assertCapturedAttrOnce(t, childToolLog.attrs, "source_job_id", child.ID)
	assertCapturedAttrOnce(t, childToolLog.attrs, "chain_id", parentRun.RunID)
	assertCapturedAttrOnce(t, childToolLog.attrs, "chain_depth", int64(2))
	assertCapturedAttrOnce(t, childToolLog.attrs, "user_id", "user-1")
	// Jobs mantêm identidade própria no ledger; a conversa publicadora não
	// pode reaparecer como origem da invocação da tool descendente.
	for _, key := range []string{"conversation_id", "turn_id"} {
		if countCapturedAttrs(childToolLog.attrs, key) != 0 {
			t.Fatalf("tool do job filho herdou %s da conversa publicadora", key)
		}
	}
	assertCapturedAttrOnce(t, childToolLog.attrs, "request_id", "request-1")
	if countCapturedAttrs(childToolLog.attrs, "trigger_chain_id") != 0 {
		t.Fatal("trigger_chain_id não deve duplicar o chain_id canônico")
	}
	for _, stale := range []string{"stale-job", "stale-run", "stale-trigger", "stale-event", "stale-chain"} {
		if hasCapturedValue(childToolLog.attrs, stale) {
			t.Fatalf("valor residual do run pai encontrado no log filho: %q", stale)
		}
	}

	var eventBusLog *capturedLog
	for _, record := range sink.snapshot() {
		if record.message == `Event "parent.completed" published to 1 listener(s)` {
			record := record
			eventBusLog = &record
			break
		}
	}
	if eventBusLog == nil {
		t.Fatal("log de publicação do EventBus não capturado")
	}
	assertCapturedAttrOnce(t, eventBusLog.attrs, "job_id", parent.ID)
	assertCapturedAttrOnce(t, eventBusLog.attrs, "run_id", parentRun.RunID)
	assertCapturedAttrOnce(t, eventBusLog.attrs, "trigger_type", string(TriggerManual))
	assertCapturedAttrOnce(t, eventBusLog.attrs, "source_job_id", parent.ID)
	assertCapturedAttrOnce(t, eventBusLog.attrs, "chain_id", parentRun.RunID)
	assertCapturedAttrOnce(t, eventBusLog.attrs, "chain_depth", int64(1))
	assertCapturedAttrOnce(t, eventBusLog.attrs, "request_id", "request-1")
}

func TestLogSkippedUnavailableToolReplacesParentRunIdentity(t *testing.T) {
	defaultLogger := slog.Default()
	sink := &logCaptureSink{}
	slog.SetDefault(slog.New(&logCaptureHandler{sink: sink}))
	t.Cleanup(func() { slog.SetDefault(defaultLogger) })

	manager := mustNewManager(t, ManagerConfig{})
	job := &Job{ID: "child-job", Tool: "mcp_unavailable"}
	trigCtx := &TriggerContext{
		Type:         TriggerEvent,
		EventName:    "parent.failed",
		ChainID:      "parent-chain",
		ChainHistory: []string{"parent-job"},
	}
	ctx := logging.WithAttrs(context.Background(),
		slog.String("job_id", "parent-job"),
		slog.String("run_id", "parent-run"),
		slog.String("trigger_type", "manual"),
		slog.String("request_id", "request-1"),
	)
	ctx = eventctx.With(ctx, eventctx.Provenance{
		Source:       "job",
		SourceJobID:  "parent-job",
		ChainID:      "parent-chain",
		ChainHistory: []string{"parent-job"},
	})

	manager.logSkippedUnavailableTool(ctx, job, trigCtx, "tool indisponível")

	var skippedLog *capturedLog
	for _, record := range sink.snapshot() {
		if record.message == "child-job: skipping automatic run; tool indisponível" {
			record := record
			skippedLog = &record
			break
		}
	}
	if skippedLog == nil {
		t.Fatal("log do run pulado não capturado")
	}
	assertCapturedAttrOnce(t, skippedLog.attrs, "job_id", job.ID)
	assertCapturedAttrOnce(t, skippedLog.attrs, "trigger_type", string(TriggerEvent))
	assertCapturedAttrOnce(t, skippedLog.attrs, "trigger_event", "parent.failed")
	assertCapturedAttrOnce(t, skippedLog.attrs, "source_job_id", job.ID)
	assertCapturedAttrOnce(t, skippedLog.attrs, "chain_id", "parent-chain")
	assertCapturedAttrOnce(t, skippedLog.attrs, "chain_depth", int64(2))
	assertCapturedAttrOnce(t, skippedLog.attrs, "request_id", "request-1")
	if countCapturedAttrs(skippedLog.attrs, "run_id") != 1 {
		t.Fatalf("run_id ocorre %d vezes, want 1", countCapturedAttrs(skippedLog.attrs, "run_id"))
	}
	if runID := attrString(skippedLog.attrs, "run_id"); runID == "parent-run" || runID == "" {
		t.Fatalf("run_id do run pulado = %q, want identidade nova do filho", runID)
	}
}

func countCapturedAttrs(attrs []slog.Attr, key string) int {
	count := 0
	for _, attr := range attrs {
		if attr.Key == key {
			count++
		}
	}
	return count
}

func attrString(attrs []slog.Attr, key string) string {
	for _, attr := range attrs {
		if attr.Key == key {
			return attr.Value.String()
		}
	}
	return ""
}

func hasCapturedValue(attrs []slog.Attr, value string) bool {
	for _, attr := range attrs {
		if attr.Value.Any() == value {
			return true
		}
	}
	return false
}

func assertCapturedAttrOnce(t *testing.T, attrs []slog.Attr, key string, want any) {
	t.Helper()
	if count := countCapturedAttrs(attrs, key); count != 1 {
		t.Fatalf("attr %q ocorre %d vezes, want 1", key, count)
	}
	for _, attr := range attrs {
		if attr.Key == key && attr.Value.Any() != want {
			t.Fatalf("attr %q = %v, want %v", key, attr.Value.Any(), want)
		}
	}
}

// --- Execute captures ToolName and ResolvedInputs ---

func TestExecute_CapturesToolNameAndResolvedInputs(t *testing.T) {
	registry := tools.NewRegistry()
	ft := &fakeTool{
		name:     "test_greet",
		params:   json.RawMessage(`{"type":"object","properties":{"name":{"type":"string"},"count":{"type":"integer"}}}`),
		response: `{"greeting":"hello world"}`,
	}
	registry.MustRegister(ft)

	executor := mustNewJobExecutor(t, ExecutorConfig{
		ToolRegistry:   registry,
		EventBus:       NewEventBus(),
		CircuitBreaker: NewCircuitBreaker(),
	})

	job := &Job{
		ID:   "greet-job",
		Tool: "test_greet",
		Inputs: map[string]any{
			"name":  "Alice",
			"count": "5",
		},
	}

	rl := executor.Execute(context.Background(), job, &TriggerContext{Type: TriggerManual})

	if rl.Status != "completed" {
		t.Fatalf("expected completed, got %s (error: %s)", rl.Status, rl.Error)
	}
	if rl.ToolName != "test_greet" {
		t.Errorf("ToolName: got %q, want %q", rl.ToolName, "test_greet")
	}
	if rl.ResolvedInputs == nil {
		t.Fatal("ResolvedInputs is nil, expected non-nil")
	}
	if rl.ResolvedInputs["name"] != "Alice" {
		t.Errorf("ResolvedInputs[name]: got %v, want 'Alice'", rl.ResolvedInputs["name"])
	}
}

func TestExecutePersistsRunThroughRepository(t *testing.T) {
	repo, userA, _ := setupJobsRepositoryTest(t)
	registry := tools.NewRegistry()
	ft := &fakeTool{
		name:     "test_tool",
		params:   json.RawMessage(`{"type":"object","properties":{"name":{"type":"string"}}}`),
		response: `{"greeting":"hello world"}`,
	}
	registry.MustRegister(ft)
	job := testRepositoryJob("persist-job", "Persist Job")
	job.Tool = "test_tool"
	job.Inputs = map[string]any{"name": "Alice"}
	job.Events.OnSuccess = "persist-job.done"
	if err := repo.SaveJob(userA, job); err != nil {
		t.Fatalf("save job: %v", err)
	}
	eventBus := NewEventBus()
	eventBus.Subscribe("persist-job.done", "persist-test", func(context.Context, string, map[string]any) {})
	invocationService := toolinvocations.NewService(
		toolinvocations.NewDBRepository(repo.db),
		tools.NewExecutor(registry, tools.DefaultExecutorConfig()),
	)
	executor := mustNewJobExecutor(t, ExecutorConfig{
		ToolRegistry:    registry,
		ToolInvocations: invocationService,
		EventBus:        eventBus,
		Repository:      repo,
		CircuitBreaker:  NewCircuitBreaker(),
	})
	rl := executor.Execute(userA, job, &TriggerContext{Type: TriggerManual})
	if rl.Status != "completed" {
		t.Fatalf("expected completed, got %s (error: %s)", rl.Status, rl.Error)
	}
	got, err := repo.GetRun(userA, "persist-job", rl.RunID)
	if err != nil {
		t.Fatalf("get persisted run: %v", err)
	}
	if got.ToolName != "test_tool" {
		t.Fatalf("ToolName = %q, want test_tool", got.ToolName)
	}
	if got.ResolvedInputs["name"] != "Alice" {
		t.Fatalf("ResolvedInputs[name] = %v, want Alice", got.ResolvedInputs["name"])
	}
	if got.Output["greeting"] != "hello world" {
		t.Fatalf("Output[greeting] = %v, want hello world", got.Output["greeting"])
	}
	events, err := repo.ListEvents(userA, EventFilter{JobID: "persist-job", Limit: 10})
	if err != nil {
		t.Fatalf("list events: %v", err)
	}
	var sawCompleted, sawEmitted bool
	for _, event := range events {
		if event.RunID != rl.RunID {
			t.Fatalf("event %s missing run correlation: got %q, want %q", event.Type, event.RunID, rl.RunID)
		}
		switch event.Type {
		case "completed":
			sawCompleted = true
		case "event_emitted":
			if event.Event == "persist-job.done" {
				sawEmitted = true
			}
		}
	}
	if !sawCompleted || !sawEmitted {
		t.Fatalf("expected completed and emitted events, got %#v", events)
	}
}

func TestExecutePersistsRunWithCanceledExecutionContext(t *testing.T) {
	repo, userA, _ := setupJobsRepositoryTest(t)
	job := testRepositoryJob("cancelled-context-job", "Cancelled Context Job")
	job.Tool = "test_tool"
	job.DryRun.Enabled = true
	job.DryRun.MockOutput = map[string]any{"ok": true}
	if err := repo.SaveJob(userA, job); err != nil {
		t.Fatalf("save job: %v", err)
	}
	ctx, cancel := context.WithCancel(userA)
	cancel()
	executor := mustNewJobExecutor(t, ExecutorConfig{
		ToolRegistry:   tools.NewRegistry(),
		EventBus:       NewEventBus(),
		Repository:     repo,
		CircuitBreaker: NewCircuitBreaker(),
	})

	rl := executor.Execute(ctx, job, &TriggerContext{Type: TriggerManual})
	if rl.Status != "completed" {
		t.Fatalf("status = %q, want completed: %s", rl.Status, rl.Error)
	}
	if _, err := repo.GetRun(userA, "cancelled-context-job", rl.RunID); err != nil {
		t.Fatalf("run was not persisted with uncanceled scoped context: %v", err)
	}
}

func TestExecuteRecordsSkippedTerminalRunEvent(t *testing.T) {
	executor := mustNewJobExecutor(t, ExecutorConfig{
		ToolRegistry:   tools.NewRegistry(),
		EventBus:       NewEventBus(),
		CircuitBreaker: NewCircuitBreaker(),
	})
	job := &Job{
		ID:          "skip-job",
		Tool:        "missing_tool",
		ErrorPolicy: ErrorPolicy{Strategy: ErrorSkip},
	}

	rl := executor.Execute(context.Background(), job, &TriggerContext{Type: TriggerManual})
	if rl.Status != "skipped" {
		t.Fatalf("status = %q, want skipped", rl.Status)
	}
	if len(rl.RunEvents) == 0 || rl.RunEvents[len(rl.RunEvents)-1].Type != "skipped" {
		t.Fatalf("terminal event = %#v, want skipped", rl.RunEvents)
	}
}

func TestExecute_CapturesResolvedInputsWithTemplates(t *testing.T) {
	registry := tools.NewRegistry()
	ft := &fakeTool{
		name:     "test_search",
		params:   json.RawMessage(`{"type":"object","properties":{"query":{"type":"string"},"limit":{"type":"integer"}}}`),
		response: `{"results":[]}`,
	}
	registry.MustRegister(ft)

	executor := mustNewJobExecutor(t, ExecutorConfig{
		ToolRegistry:   registry,
		EventBus:       NewEventBus(),
		CircuitBreaker: NewCircuitBreaker(),
	})

	job := &Job{
		ID:   "search-job",
		Tool: "test_search",
		Inputs: map[string]any{
			"query": "{{ .event.keyword }}",
			"limit": "10",
		},
	}

	trigCtx := &TriggerContext{
		Type:         TriggerEvent,
		EventName:    "job.upstream.success",
		EventPayload: map[string]any{"keyword": "golang"},
	}

	rl := executor.Execute(context.Background(), job, trigCtx)

	if rl.Status != "completed" {
		t.Fatalf("expected completed, got %s (error: %s)", rl.Status, rl.Error)
	}
	if rl.ResolvedInputs["query"] != "golang" {
		t.Errorf("ResolvedInputs[query]: got %v, want 'golang'", rl.ResolvedInputs["query"])
	}
}

func TestExecuteSubagentTemplateResolvingEmptyFailsBeforeFallback(t *testing.T) {
	registry := tools.NewRegistry()
	ft := &fakeTool{
		name:     "subagent",
		params:   json.RawMessage(`{"type":"object","properties":{"profile":{"type":"string"},"prompt":{"type":"string"}}}`),
		response: `{"ok":true}`,
	}
	registry.MustRegister(ft)
	executor := mustNewJobExecutor(t, ExecutorConfig{
		ToolRegistry: registry, EventBus: NewEventBus(), CircuitBreaker: NewCircuitBreaker(),
	})
	job := &Job{
		ID: "delegado", Tool: "subagent",
		Inputs: map[string]any{
			"profile": `{{ default .event.profile "" }}`,
			"prompt":  "teste",
		},
	}
	rl := executor.Execute(context.Background(), job, &TriggerContext{
		Type: TriggerEvent, EventPayload: map[string]any{},
	})
	if rl.Status != "failed" || ft.callCount != 0 || !strings.Contains(rl.Error, "profile resolveu para vazio") {
		t.Fatalf("template vazio deveria falhar antes da tool: status=%s calls=%d error=%q", rl.Status, ft.callCount, rl.Error)
	}
}

func TestRunProvenanceKeepsPublicJobSlug(t *testing.T) {
	executor := mustNewJobExecutor(t, ExecutorConfig{})
	provenance := executor.runProvenance(
		&Job{ID: "move-card-job", DatabaseID: "018f0000-0000-7000-8000-000000000099"},
		&TriggerContext{},
		&RunLog{RunID: "run-1"},
	)
	if provenance.SourceJobID != "move-card-job" {
		t.Fatalf("SourceJobID público = %q, esperado slug", provenance.SourceJobID)
	}
}

func TestExecuteDoesNotInheritConversationInvocationContext(t *testing.T) {
	registry := tools.NewRegistry()
	ft := &fakeTool{
		name: "subagent", params: json.RawMessage(`{"type":"object"}`), response: `{"ok":true}`,
	}
	registry.MustRegister(ft)
	executor := mustNewJobExecutor(t, ExecutorConfig{
		ToolRegistry: registry, EventBus: NewEventBus(), CircuitBreaker: NewCircuitBreaker(),
	})
	parent := invocationctx.With(context.Background(), invocationctx.InvocationContext{
		ConversationID: "conversation-parent", TurnID: "turn-parent", ProfileSlug: "pesquisa",
	})
	parent = toolinvocations.WithCurrentInvocationID(parent, "invocacao-publicadora")
	parent = invocationctx.WithVerifiedWorkspaceID(parent, "workspace-publicador")
	parent = toolctx.WithParentInvocationID(parent, "invocacao-ancestral")
	rl := executor.Execute(parent, &Job{
		ID: "job-evento", Tool: "subagent", Inputs: map[string]any{"profile": "pesquisa"},
	}, &TriggerContext{Type: TriggerEvent})
	if rl.Status != "completed" {
		t.Fatalf("execução falhou: %s", rl.Error)
	}
	if _, inherited := invocationctx.Get(ft.lastCtx); inherited {
		t.Fatal("job herdou invocationctx da conversa que publicou o evento")
	}
	if id := invocationctx.VerifiedWorkspaceID(ft.lastCtx); id != "" {
		t.Fatalf("job herdou workspace de hooks da conversa: %q", id)
	}
	if current := toolinvocations.CurrentInvocationID(ft.lastCtx); current == "" || current == "invocacao-publicadora" {
		t.Fatalf("job não recebeu identidade canônica própria: %q", current)
	}
	if parentID := toolctx.ParentInvocationIDFromContext(ft.lastCtx); parentID != "" {
		t.Fatalf("job herdou invocação ancestral: %q", parentID)
	}
}

func TestExecute_RedactsSecretResolvedInputsFromRunLog(t *testing.T) {
	registry := tools.NewRegistry()
	ft := &fakeTool{
		name:     "test_secret",
		params:   json.RawMessage(`{"type":"object","properties":{"api_key":{"type":"string"},"apiKey":{"type":"string"},"accessKey":{"type":"string"},"query":{"type":"string"},"nested":{"type":"object"}}}`),
		response: `{"ok":true}`,
	}
	registry.MustRegister(ft)

	executor := mustNewJobExecutor(t, ExecutorConfig{
		ToolRegistry:   registry,
		EventBus:       NewEventBus(),
		CircuitBreaker: NewCircuitBreaker(),
		SecretStore: secretStoreFunc(func(ctx context.Context, key string) (string, error) {
			if key != "jobs/api" {
				t.Fatalf("unexpected secret key %q", key)
			}
			return "super-secret", nil
		}),
	})

	job := &Job{
		ID:   "secret-job",
		Tool: "test_secret",
		Inputs: map[string]any{
			"api_key":   "{{ secret \"jobs/api\" }}",
			"apiKey":    "manual-api-key",
			"accessKey": "manual-access-key",
			"query":     "public",
			"nested": map[string]any{
				"privateKey": "manually-entered",
			},
		},
	}

	rl := executor.Execute(context.Background(), job, &TriggerContext{Type: TriggerManual})

	if rl.Status != "completed" {
		t.Fatalf("expected completed, got %s (error: %s)", rl.Status, rl.Error)
	}
	var toolArgs map[string]any
	if err := json.Unmarshal(ft.lastArgs, &toolArgs); err != nil {
		t.Fatalf("decode tool args: %v", err)
	}
	if toolArgs["api_key"] != "super-secret" {
		t.Fatalf("tool did not receive resolved secret: %#v", toolArgs)
	}
	if rl.ResolvedInputs["api_key"] != redactedValue {
		t.Fatalf("api_key not redacted in run log: %#v", rl.ResolvedInputs)
	}
	if rl.ResolvedInputs["apiKey"] != redactedValue || rl.ResolvedInputs["accessKey"] != redactedValue {
		t.Fatalf("camelCase sensitive keys not redacted in run log: %#v", rl.ResolvedInputs)
	}
	if rl.ResolvedInputs["query"] != "public" {
		t.Fatalf("public input should remain visible: %#v", rl.ResolvedInputs)
	}
	nested, ok := rl.ResolvedInputs["nested"].(map[string]any)
	if !ok || nested["privateKey"] != redactedValue {
		t.Fatalf("nested privateKey not redacted: %#v", rl.ResolvedInputs)
	}
}

func TestExecute_CapturesInputsEvenOnFailure(t *testing.T) {
	registry := tools.NewRegistry()
	ft := &fakeTool{
		name:     "test_fail",
		params:   json.RawMessage(`{"type":"object","properties":{"id":{"type":"string"}}}`),
		response: `{"error":true,"message":"not found"}`,
	}
	ft.response = "" // force empty response to test error handling
	registry.MustRegister(ft)

	executor := mustNewJobExecutor(t, ExecutorConfig{
		ToolRegistry:   registry,
		EventBus:       NewEventBus(),
		CircuitBreaker: NewCircuitBreaker(),
	})

	// Use a tool that returns IsError
	failTool := &fakeErrorTool{name: "test_fail_tool"}
	registry.Unregister("test_fail")
	registry.MustRegister(failTool)

	job := &Job{
		ID:   "fail-job",
		Tool: "test_fail_tool",
		Inputs: map[string]any{
			"id": "item-999",
		},
	}

	rl := executor.Execute(context.Background(), job, &TriggerContext{Type: TriggerManual})

	if rl.Status != "failed" {
		t.Fatalf("expected failed, got %s", rl.Status)
	}
	if rl.ToolName != "test_fail_tool" {
		t.Errorf("ToolName: got %q, want %q", rl.ToolName, "test_fail_tool")
	}
	if rl.ResolvedInputs == nil {
		t.Fatal("ResolvedInputs should be captured even on failure")
	}
	if rl.ResolvedInputs["id"] != "item-999" {
		t.Errorf("ResolvedInputs[id]: got %v, want 'item-999'", rl.ResolvedInputs["id"])
	}
}

// fakeBlockingTool simula uma tool MCP que leva alguns ms para responder e
// respeita o ctx: se o contexto for cancelado antes do delay, retorna o erro
// do contexto (reproduzindo "tool execute: context canceled").
type fakeBlockingTool struct {
	name     string
	delay    time.Duration
	response string

	mu       sync.Mutex
	finished bool
	canceled bool
}

func (f *fakeBlockingTool) Name() string                { return f.name }
func (f *fakeBlockingTool) Description() string         { return "blocking tool that honors ctx" }
func (f *fakeBlockingTool) Parameters() json.RawMessage { return json.RawMessage(`{"type":"object"}`) }
func (f *fakeBlockingTool) Execute(ctx context.Context, _ json.RawMessage) (tools.ToolResult, error) {
	select {
	case <-time.After(f.delay):
		f.mu.Lock()
		f.finished = true
		f.mu.Unlock()
		return tools.ToolResult{Content: f.response}, nil
	case <-ctx.Done():
		f.mu.Lock()
		f.canceled = true
		f.mu.Unlock()
		return tools.ToolResult{}, ctx.Err()
	}
}

func (f *fakeBlockingTool) didFinish() bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.finished
}

func (f *fakeBlockingTool) wasCanceled() bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.canceled
}

type fakeErrorTool struct {
	name string
}

func (f *fakeErrorTool) Name() string        { return f.name }
func (f *fakeErrorTool) Description() string { return "always fails" }
func (f *fakeErrorTool) Parameters() json.RawMessage {
	return json.RawMessage(`{"type":"object","properties":{"id":{"type":"string"}}}`)
}
func (f *fakeErrorTool) Execute(_ context.Context, _ json.RawMessage) (tools.ToolResult, error) {
	return tools.ToolResult{Content: "something went wrong", IsError: true}, nil
}

// fakeDomainPublishTool simula uma tool que, ao rodar, faz uma mutação de domínio
// que publica um evento no EventBus (via Manager.PublishDomainEvent), usando o ctx
// do run. Permite verificar que o dry-run suprime a ponte de eventos.
type fakeDomainPublishTool struct {
	name     string
	mgr      *Manager
	event    string
	observed chan dryRunContext
}

type dryRunContext struct {
	provenance eventctx.Provenance
	attrs      []slog.Attr
}

func (f *fakeDomainPublishTool) Name() string        { return f.name }
func (f *fakeDomainPublishTool) Description() string { return "publishes a domain event when executed" }
func (f *fakeDomainPublishTool) Parameters() json.RawMessage {
	return json.RawMessage(`{"type":"object"}`)
}
func (f *fakeDomainPublishTool) Execute(ctx context.Context, _ json.RawMessage) (tools.ToolResult, error) {
	if f.observed != nil {
		provenance, _ := eventctx.From(ctx)
		f.observed <- dryRunContext{
			provenance: provenance,
			attrs:      logging.ContextAttrs(ctx),
		}
	}
	_ = f.mgr.PublishDomainEvent(ctx, f.event, map[string]any{"task_id": "t-1"})
	return tools.ToolResult{Content: `{"ok":true}`}, nil
}

// TestExecuteDryRunNilTrigCtxNoPanic garante que ExecuteDryRun normaliza um
// trigCtx nil (como Execute), evitando o panic em executeSingle ao acessar
// trigCtx.EventPayload. Regressão do review #171.
func TestExecuteDryRunNilTrigCtxNoPanic(t *testing.T) {
	registry := tools.NewRegistry()
	registry.MustRegister(&fakeTool{
		name:     "noop_tool",
		params:   json.RawMessage(`{"type":"object"}`),
		response: `{"ok":true}`,
	})
	executor := mustNewJobExecutor(t, ExecutorConfig{
		ToolRegistry:   registry,
		EventBus:       NewEventBus(),
		CircuitBreaker: NewCircuitBreaker(),
	})

	job := &Job{ID: "dry-nil", Tool: "noop_tool"}
	res := executor.ExecuteDryRun(context.Background(), job, nil)
	if res == nil || !res.Success {
		t.Fatalf("dry-run com trigCtx nil deveria suceder, veio: %+v", res)
	}
}

// TestExecuteDryRunSuppressesDomainEvents garante que, durante um dry-run, uma
// mutação feita pela tool não dispara a ponte de eventos de domínio (e portanto
// não cascateia outros jobs), enquanto a execução normal continua publicando.
// Regressão do review #171.
func TestExecuteDryRunSuppressesDomainEvents(t *testing.T) {
	repo, userA, _ := setupJobsRepositoryTest(t)
	mgr := mustNewManager(t, ManagerConfig{
		Repository:      repo,
		ContextProvider: func() context.Context { return userA },
	})
	if err := mgr.Start(); err != nil {
		t.Fatalf("start manager: %v", err)
	}
	t.Cleanup(mgr.Stop)

	const evt = "tasklist.task.updated"
	fired := make(chan struct{}, 4)
	mgr.eventBus.Subscribe(evt, "test-listener", func(_ context.Context, _ string, _ map[string]any) {
		fired <- struct{}{}
	})

	registry := tools.NewRegistry()
	observed := make(chan dryRunContext, 1)
	registry.MustRegister(&fakeDomainPublishTool{name: "domain_pub", mgr: mgr, event: evt, observed: observed})

	executor := mustNewJobExecutor(t, ExecutorConfig{
		ToolRegistry:   registry,
		EventBus:       mgr.eventBus,
		CircuitBreaker: NewCircuitBreaker(),
	})

	job := &Job{ID: "dry-job", Tool: "domain_pub"}

	// Dry-run: a tool publica, mas a ponte deve ficar muda.
	dryCtx := logging.WithAttrs(userA,
		slog.String("job_id", "parent-job"),
		slog.String("run_id", "parent-run"),
		slog.String("trigger_type", "event"),
		slog.String("request_id", "request-1"),
	)
	res := executor.ExecuteDryRun(dryCtx, job, &TriggerContext{Type: TriggerManual})
	if !res.Success {
		t.Fatalf("dry-run falhou: %s", res.Error)
	}
	gotCtx := <-observed
	if gotCtx.provenance.SourceJobID != job.ID ||
		gotCtx.provenance.Source != "job" ||
		gotCtx.provenance.ChainID == "" ||
		len(gotCtx.provenance.ChainHistory) != 1 ||
		gotCtx.provenance.ChainHistory[0] != job.ID {
		t.Fatalf("proveniência do dry-run = %+v, want job atual com cadeia própria", gotCtx.provenance)
	}
	assertCapturedAttrOnce(t, gotCtx.attrs, "job_id", job.ID)
	assertCapturedAttrOnce(t, gotCtx.attrs, "trigger_type", string(TriggerManual))
	assertCapturedAttrOnce(t, gotCtx.attrs, "source_job_id", job.ID)
	assertCapturedAttrOnce(t, gotCtx.attrs, "chain_id", gotCtx.provenance.ChainID)
	assertCapturedAttrOnce(t, gotCtx.attrs, "chain_depth", int64(1))
	assertCapturedAttrOnce(t, gotCtx.attrs, "request_id", "request-1")
	if countCapturedAttrs(gotCtx.attrs, "run_id") != 0 {
		t.Fatal("dry-run herdou run_id do contexto pai")
	}
	select {
	case <-fired:
		t.Fatal("evento de domínio publicado durante dry-run (deveria ser suprimido)")
	case <-time.After(300 * time.Millisecond):
	}

	// Controle: execução normal deve publicar e disparar o listener.
	executor.Execute(userA, job, &TriggerContext{Type: TriggerManual})
	select {
	case <-fired:
	case <-time.After(2 * time.Second):
		t.Fatal("execução normal não publicou o evento de domínio (controle)")
	}
}

// --- Execute no longer persists RunLog to disk without Repository ---
