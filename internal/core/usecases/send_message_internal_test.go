package usecases

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"assistente/internal/chat"
	"assistente/internal/database"
	"assistente/internal/events"
	"assistente/internal/llm"
	"assistente/internal/messaging"
	"assistente/internal/tools"
	"strings"
)

type testTool struct {
	name string
}

func (t testTool) Name() string { return t.name }

func (t testTool) Description() string { return t.name }

func (t testTool) Parameters() json.RawMessage { return json.RawMessage(`{"type":"object"}`) }

func (t testTool) Execute(context.Context, json.RawMessage) (tools.ToolResult, error) {
	return tools.ToolResult{Content: "ok"}, nil
}

func TestExecuteReservaConversaAntesDoPipeline(t *testing.T) {
	streamMgr := chat.NewStreamingManager(nil)
	uc := NewSendMessageUseCase(SendMessageConfig{
		StreamMgr: streamMgr,
		Emitter:   events.NoopEmitter{},
	})
	releaseDeletion, err := streamMgr.PrepareConversationDeletion([]string{"conversation-1"})
	if err != nil {
		t.Fatalf("PrepareConversationDeletion: %v", err)
	}

	finished := make(chan error, 1)
	go func() {
		_, executeErr := uc.Execute(SendMessageRequest{
			Ctx:            database.WithUserID(context.Background(), "user-1"),
			ConversationID: "conversation-1",
			Params:         llm.ChatParams{AllowAssistantPrefill: true},
		})
		finished <- executeErr
	}()
	select {
	case err := <-finished:
		t.Fatalf("pipeline atravessou gate de exclusão antes de reservar a conversa: %v", err)
	case <-time.After(25 * time.Millisecond):
	}

	releaseDeletion(false)
	select {
	case executeErr := <-finished:
		if executeErr == nil {
			t.Fatal("esperava erro da validação de prefill após liberar o gate")
		}
	case <-time.After(time.Second):
		t.Fatal("pipeline não prosseguiu após release")
	}
}

func TestExecuteLiberaNovaExecucaoComContextoDeMidiaHerdado(t *testing.T) {
	streamMgr := chat.NewStreamingManager(nil)
	uc := NewSendMessageUseCase(SendMessageConfig{StreamMgr: streamMgr, Emitter: events.NoopEmitter{}})
	ctx := database.WithUserID(context.Background(), "user-1")
	ctx = context.WithValue(ctx, deferredMediaContextKey{}, true)
	finished := 0
	_, err := uc.Execute(SendMessageRequest{
		Ctx: ctx, ConversationID: "child-conversation",
		Params:     llm.ChatParams{AllowAssistantPrefill: true},
		OnFinished: func() { finished++ },
	})
	if err == nil {
		t.Fatal("esperava falha síncrona de validação")
	}
	if finished != 1 {
		t.Fatalf("cleanup de recursos deve executar uma vez: %d", finished)
	}
	waitCtx, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	_, _, finish, err := streamMgr.Begin(waitCtx, "child-conversation")
	if err != nil {
		t.Fatalf("contexto herdado não pode impedir cleanup: %v", err)
	}
	finish()
}

// A expansão dinâmica do use case delega agora a chat.ToolSelectionPolicy
// (AEP-0077 F3, #119). Este teste fixa a regra de opt-in via a API pública que
// o pipeline de envio consome: perfil sem tools fixas (enabled nil) descarta
// tools opt-in; perfil com allowlist explícito pode selecioná-las.
func TestDynamicExpansionDropsOptInOnlyForDynamicProfile(t *testing.T) {
	registry := tools.NewRegistry()
	registry.MustRegister(testTool{name: tools.ToolCatalogName})
	registry.MustRegister(testTool{name: "regular_tool"})
	registry.MustRegisterOptIn(testTool{name: "text_edit"})
	policy := chat.NewToolSelectionPolicy(registry)

	names := []string{"regular_tool", "text_edit"}

	dynamic := policy.ResolveExpandedToolDefs(nil, nil, names, chat.ProfileToolConfig{EnabledTools: nil})
	if len(dynamic) != 1 || dynamic[0].Function.Name != "regular_tool" {
		t.Fatalf("dynamic expansion should drop opt-in tools, got %#v", dynamic)
	}

	explicit := policy.ResolveExpandedToolDefs(nil, nil, names, chat.ProfileToolConfig{EnabledTools: []string{"text_edit"}})
	if len(explicit) != 1 || explicit[0].Function.Name != "text_edit" {
		t.Fatalf("explicit enabled_tools should allow opt-in tools, got %#v", explicit)
	}
}

func TestAvisoDoNetoAguardaPaiSemReivindicarExecucaoDoPai(t *testing.T) {
	streams := chat.NewStreamingManager(nil)
	uc := NewSendMessageUseCase(SendMessageConfig{StreamMgr: streams, Emitter: events.NoopEmitter{}})
	ctx := messaging.WithResponseRun(database.WithUserID(t.Context(), "user"), "run-pai")
	_, _, release, err := streams.Begin(ctx, "conversa-pai", "run-pai")
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	done := make(chan error, 1)
	go func() {
		_, err := uc.Execute(SendMessageRequest{Ctx: ctx, ConversationID: "conversa-pai", Source: "subagent", Params: llm.ChatParams{AllowAssistantPrefill: true}})
		done <- err
	}()
	select {
	case err := <-done:
		t.Fatalf("aviso não aguardou: %v", err)
	case <-time.After(30 * time.Millisecond):
	}
	release()
	select {
	case err := <-done:
		if err == nil || !strings.Contains(err.Error(), "RetryMessage") {
			t.Fatalf("aviso não chegou ao pipeline: %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("aviso não entrou após liberação")
	}
}
