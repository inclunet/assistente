package subagent

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"

	"assistente/internal/database"
	"assistente/internal/eventctx"
	"assistente/internal/messaging"
	"assistente/internal/tools/invocationctx"

	"assistente/internal/sqlite"
	"gorm.io/gorm"
)

func setupManagerTest(t *testing.T) (*DBRepository, context.Context) {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	// :memory: SQLite vive enquanto a conexão existir; sob concorrência
	// (runs em background) o pool pode abrir conexões sem o schema. Uma única
	// conexão garante que o schema persista durante o teste.
	if sqlDB, sErr := db.DB(); sErr == nil {
		sqlDB.SetMaxOpenConns(1)
	}
	if err := db.AutoMigrate(&database.User{}, &database.Conversation{}, &database.ChatMessage{}, &database.SubAgentRun{}); err != nil {
		t.Fatalf("automigrate: %v", err)
	}
	for _, parent := range []database.Conversation{
		{UUIDModel: database.UUIDModel{ID: "parent-conv"}, UserID: "user-a", Title: "Parent"},
		{UUIDModel: database.UUIDModel{ID: "parent"}, UserID: "user-a", Title: "Parent"},
		{UUIDModel: database.UUIDModel{ID: "p"}, UserID: "user-a", Title: "Parent"},
		{UUIDModel: database.UUIDModel{ID: "p-b"}, UserID: "user-b", Title: "Parent B"},
		{UUIDModel: database.UUIDModel{ID: "parent-b"}, UserID: "user-b", Title: "Parent B"},
	} {
		if err := db.Create(&parent).Error; err != nil {
			t.Fatalf("seed parent %s: %v", parent.ID, err)
		}
	}
	previous := database.DB()
	database.SetDB(db)
	t.Cleanup(func() { database.SetDB(previous) })
	return NewDBRepository(db), database.WithUserID(context.Background(), "user-a")
}

func TestPrepareConversationDeletionRejectsActiveRunWithoutCancelling(t *testing.T) {
	ctx := database.WithUserID(context.Background(), "user-a")
	mgr := NewManager(ManagerConfig{})
	if err := mgr.reserveConversation("child", "parent", "user-a"); err != nil {
		t.Fatal(err)
	}
	ar := &activeRun{
		childConversationID:  "child",
		parentConversationID: "parent",
		userID:               "user-a",
		cancelCh:             make(chan struct{}),
	}
	mgr.registerActive("run", ar)
	if _, err := mgr.PrepareConversationDeletion(ctx, []string{"parent"}); !errors.Is(err, ErrConversationActive) {
		t.Fatalf("erro=%v, esperado run ativo", err)
	}
	select {
	case <-ar.cancelCh:
		t.Fatal("preparação não deve cancelar run antes do commit")
	default:
	}
	mgr.releaseRunConversation("run", false)

	release, err := mgr.PrepareConversationDeletion(ctx, []string{"parent"})
	if err != nil {
		t.Fatalf("PrepareConversationDeletion sem run: %v", err)
	}
	if err := mgr.reserveConversation("new-child", "parent", "user-a"); !errors.Is(err, database.ErrConversationDeleted) {
		t.Fatalf("novo run durante delete: erro=%v, esperado conversa deletada", err)
	}
	release(false)
	if err := mgr.reserveConversation("new-child", "parent", "user-a"); err != nil {
		t.Fatalf("reserva após release: %v", err)
	}
	mgr.releaseConversation("new-child")
}

func TestPrepareConversationDeletionMantemGateAteRelease(t *testing.T) {
	ctx := database.WithUserID(context.Background(), "user-a")
	mgr := NewManager(ManagerConfig{})
	release, err := mgr.PrepareConversationDeletion(ctx, []string{"existing"})
	if err != nil {
		t.Fatal(err)
	}
	acquired := make(chan struct{})
	go func() {
		mgr.deletionGate.RLock()
		close(acquired)
		mgr.deletionGate.RUnlock()
	}()
	select {
	case <-acquired:
		t.Fatal("novo run atravessou gate antes do release")
	case <-time.After(25 * time.Millisecond):
	}
	release(false)
	select {
	case <-acquired:
	case <-time.After(time.Second):
		t.Fatal("novo run não prosseguiu após release")
	}
}

func TestPrepareConversationGatesRespeitamCancelamento(t *testing.T) {
	ctx := database.WithUserID(context.Background(), "user-a")
	mgr := NewManager(ManagerConfig{})
	mgr.deletionGate.RLock()
	defer mgr.deletionGate.RUnlock()

	for name, prepare := range map[string]func(context.Context) error{
		"delete": func(waitCtx context.Context) error {
			_, err := mgr.PrepareConversationDeletion(waitCtx, []string{"conversation"})
			return err
		},
		"restore": func(waitCtx context.Context) error {
			_, err := mgr.PrepareConversationRestoration(waitCtx)
			return err
		},
	} {
		t.Run(name, func(t *testing.T) {
			waitCtx, cancel := context.WithTimeout(ctx, 25*time.Millisecond)
			defer cancel()
			if err := prepare(waitCtx); !errors.Is(err, context.DeadlineExceeded) {
				t.Fatalf("erro=%v, esperado deadline", err)
			}
		})
	}
}

func TestPrepareConversationDeletionCommitBloqueiaRunTardioAteExpirar(t *testing.T) {
	now := time.Now()
	ctx := database.WithUserID(context.Background(), "user-a")
	mgr := NewManager(ManagerConfig{Now: func() time.Time { return now }})
	finalize, err := mgr.PrepareConversationDeletion(ctx, []string{" parent ", "parent"})
	if err != nil {
		t.Fatal(err)
	}
	finalize(true)

	if err := mgr.reserveConversation("child", "parent", "user-a"); !errors.Is(err, database.ErrConversationDeleted) {
		t.Fatalf("run tardio após commit: erro=%v", err)
	}
	now = now.Add(deletionTombstoneTTL + time.Second)
	if err := mgr.reserveConversation("child", "parent", "user-a"); err != nil {
		t.Fatalf("tombstone expirado bloqueou run: %v", err)
	}
	mgr.releaseConversation("child")
}

func TestPrepareConversationRestorationRemoveTombstoneDoUsuarioEIDImportado(t *testing.T) {
	ctx := database.WithUserID(context.Background(), "user-a")
	mgr := NewManager(ManagerConfig{})
	finalizeDelete, err := mgr.PrepareConversationDeletion(ctx, []string{"restored", "still-deleted"})
	if err != nil {
		t.Fatal(err)
	}
	finalizeDelete(true)

	finalizeRestore, err := mgr.PrepareConversationRestoration(ctx)
	if err != nil {
		t.Fatal(err)
	}
	finalizeRestore([]string{" restored "})
	if err := mgr.reserveConversation("child-restored", "restored", "user-a"); err != nil {
		t.Fatalf("ID restaurado continuou bloqueado: %v", err)
	}
	mgr.releaseConversation("child-restored")
	if err := mgr.reserveConversation("child-deleted", "still-deleted", "user-a"); !errors.Is(err, database.ErrConversationDeleted) {
		t.Fatalf("tombstone não importado foi removido: %v", err)
	}
}

func TestRunNormalizaParentAntesDeConsultarTombstone(t *testing.T) {
	repo, ctx := setupManagerTest(t)
	notifier := messaging.NewResponseNotifier()
	t.Cleanup(notifier.Stop)
	mgr := NewManager(ManagerConfig{
		Repo:     repo,
		Notifier: notifier,
		Send: func(context.Context, SendParams) (string, error) {
			t.Fatal("send não deve executar para parent excluído")
			return "", nil
		},
	})
	finalize, err := mgr.PrepareConversationDeletion(ctx, []string{"parent"})
	if err != nil {
		t.Fatal(err)
	}
	finalize(true)

	if _, err := mgr.Run(ctx, RunParams{Prompt: "x", ParentConversationID: " parent "}); !errors.Is(err, database.ErrConversationDeleted) {
		t.Fatalf("erro=%v, esperado parent excluído após normalização", err)
	}
}

func TestManagerRecebeFalhaDeContextoDoTurno(t *testing.T) {
	repo, ctx := setupManagerTest(t)
	notifier := messaging.NewResponseNotifier()
	t.Cleanup(notifier.Stop)
	mgr := NewManager(ManagerConfig{
		Repo: repo, Notifier: notifier,
		Send: func(sendCtx context.Context, p SendParams) (string, error) {
			notifier.NotifyContext(context.Background(), p.ConversationID, "resposta de outro turno", "outra")
			notifier.NotifyFailureContext(sendCtx, p.ConversationID, "tool_context_exhausted")
			return p.ConversationID, nil
		},
	})
	res, err := mgr.Run(ctx, RunParams{ParentConversationID: "parent-conv", Prompt: "x", Timeout: time.Second})
	if err != nil || res.Status != StatusFailed || res.Error != "tool_context_exhausted" {
		t.Fatalf("resultado=%+v erro=%v", res, err)
	}
}

func TestOutputLimitPreservaResultadoConsultavel(t *testing.T) {
	repo, ctx := setupManagerTest(t)
	notifier := messaging.NewResponseNotifier()
	t.Cleanup(notifier.Stop)
	mgr := NewManager(ManagerConfig{Repo: repo, Notifier: notifier, Send: func(sendCtx context.Context, p SendParams) (string, error) {
		notifier.NotifySavedContext(sendCtx, p.ConversationID, "parcial", "msg", "output_limit")
		return p.ConversationID, nil
	}})
	res, err := mgr.Run(ctx, RunParams{ParentConversationID: "parent-conv", Prompt: "x", Timeout: time.Second})
	if err != nil || res.Status != StatusFailed || res.Error != "output_limit" || res.ResultSummary != "parcial" || res.AssistantMessageID != "msg" {
		t.Fatalf("run=%+v erro=%v", res, err)
	}
	got, err := mgr.Status(ctx, "", res.RunID)
	if err != nil || got.Status != res.Status || got.Error != res.Error || got.AssistantMessageID != res.AssistantMessageID || got.ResultSummary != res.ResultSummary {
		t.Fatalf("status=%+v erro=%v", got, err)
	}
}

func TestFalhaDeAdmissaoPreservaErroSincrono(t *testing.T) {
	repo, ctx := setupManagerTest(t)
	notifier := messaging.NewResponseNotifier()
	t.Cleanup(notifier.Stop)
	mgr := NewManager(ManagerConfig{
		Repo: repo, Notifier: notifier,
		Send: func(sendCtx context.Context, p SendParams) (string, error) {
			notifier.NotifyFailureContext(sendCtx, p.ConversationID, "internal_error")
			return "", context.DeadlineExceeded
		},
	})
	res, err := mgr.Run(ctx, RunParams{ParentConversationID: "parent-conv", Prompt: "x"})
	if err != nil || res.Status != StatusTimedOut || res.Error != context.DeadlineExceeded.Error() {
		t.Fatalf("resultado=%+v erro=%v", res, err)
	}
}

func TestFalhaTardiaPreservaCancelamentoReivindicado(t *testing.T) {
	repo, ctx := setupManagerTest(t)
	notifier := messaging.NewResponseNotifier()
	t.Cleanup(notifier.Stop)
	var mgr *Manager
	mgr = NewManager(ManagerConfig{
		Repo: repo, Notifier: notifier,
		Send: func(sendCtx context.Context, p SendParams) (string, error) {
			run, err := mgr.Status(ctx, p.ConversationID, "")
			if err != nil {
				t.Fatal(err)
			}
			ar, _, claimed := mgr.tryClaimCancel(run.RunID)
			if !claimed {
				t.Fatal("cancelamento deveria decidir primeiro")
			}
			notifier.NotifyFailureContext(sendCtx, p.ConversationID, "tool_context_exhausted")
			got, claimed := mgr.claimOutcome(run.RunID, outcome{status: StatusFailed, errMsg: "tool_context_exhausted"})
			if claimed || got.status != StatusCancelled {
				t.Fatalf("a falha tardia alterou a decisão: %+v", got)
			}
			ar.cancel()
			return p.ConversationID, nil
		},
	})
	res, err := mgr.Run(ctx, RunParams{ParentConversationID: "parent-conv", Prompt: "x", Timeout: time.Second})
	if err != nil || res.Status != StatusCancelled || res.Error != "cancelado" {
		t.Fatalf("resultado=%+v erro=%v", res, err)
	}
	run, err := repo.Get(ctx, res.RunID)
	if err != nil || run.Status != StatusCancelled {
		t.Fatalf("registro=%+v erro=%v", run, err)
	}
}

func TestManagerRunSyncSuccess(t *testing.T) {
	repo, ctx := setupManagerTest(t)
	notifier := messaging.NewResponseNotifier()
	t.Cleanup(notifier.Stop)

	mgr := NewManager(ManagerConfig{
		Repo:     repo,
		Notifier: notifier,
		Send: func(ctx context.Context, p SendParams) (string, error) {
			scope := invocationctx.DelegatedToolsFrom(ctx)
			if !scope.Allows("read_file") || scope.Allows("write_file") {
				t.Error("o envio perdeu a restrição do run")
			}
			if p.Source != Source {
				t.Errorf("esperava Source=%q, veio %q", Source, p.Source)
			}
			// Simula o agentic loop concluindo (SaveAndFinish → Notify).
			go notifier.Notify(p.ConversationID, "resposta do sub-agente", "msg-1")
			return p.ConversationID, nil
		},
	})

	res, err := mgr.Run(ctx, RunParams{
		ParentConversationID: "parent-conv",
		ParentTurnID:         "parent-turn",
		Prompt:               "faça X",
		ProfileSlug:          "coder",
		Tools:                []string{"read_file"},
	})
	if err != nil {
		t.Fatalf("Run erro inesperado: %v", err)
	}
	if res.Status != StatusSucceeded {
		t.Fatalf("status esperado succeeded, veio %q (err=%q)", res.Status, res.Error)
	}
	if res.ResultSummary != "resposta do sub-agente" || res.AssistantMessageID != "msg-1" {
		t.Fatalf("resultado inesperado: %#v", res)
	}
	if res.Response != "" {
		t.Fatalf("modo compatível não deve reter resposta integral: %q", res.Response)
	}
	if res.ConversationID == "" || res.RunID == "" {
		t.Fatalf("handles ausentes: %#v", res)
	}

	// Sub-conversa deve ter kind=subagent e parent vinculado.
	conv, err := database.GetConversationInfoWithContext(ctx, res.ConversationID)
	if err != nil {
		t.Fatalf("buscar sub-conversa: %v", err)
	}
	if conv.Kind != database.ConversationKindSubagent {
		t.Fatalf("kind esperado subagent, veio %q", conv.Kind)
	}
	if conv.ParentConversationID != "parent-conv" {
		t.Fatalf("parent esperado parent-conv, veio %q", conv.ParentConversationID)
	}

	// Run persistido como succeeded.
	run, err := repo.Get(ctx, res.RunID)
	if err != nil {
		t.Fatalf("buscar run: %v", err)
	}
	if run.Status != StatusSucceeded || run.AssistantMessageID != "msg-1" {
		t.Fatalf("run persistido inesperado: %#v", run)
	}
	if run.CompletedAt == nil || run.StartedAt == nil {
		t.Fatalf("timestamps do run não preenchidos: %#v", run)
	}
}

func TestManagerRunSyncPreservesIntegralResponseInMemory(t *testing.T) {
	repo, ctx := setupManagerTest(t)
	notifier := messaging.NewResponseNotifier()
	t.Cleanup(notifier.Stop)
	fullResponse := strings.Repeat("conteúdo extenso ", maxResultSummary)

	mgr := NewManager(ManagerConfig{
		Repo:     repo,
		Notifier: notifier,
		Send: func(_ context.Context, p SendParams) (string, error) {
			go notifier.Notify(p.ConversationID, fullResponse, "msg-large")
			return p.ConversationID, nil
		},
	})

	res, err := mgr.Run(ctx, RunParams{Prompt: "gere conteúdo extenso", PreserveResponse: true})
	if err != nil {
		t.Fatalf("Run erro inesperado: %v", err)
	}
	if res.Response != fullResponse {
		t.Fatalf("resposta em memória foi truncada: got=%d want=%d", len(res.Response), len(fullResponse))
	}
	if len(res.ResultSummary) > maxResultSummary || !utf8.ValidString(res.ResultSummary) {
		t.Fatalf("result_summary deve respeitar limite e UTF-8: len=%d valid=%t", len(res.ResultSummary), utf8.ValidString(res.ResultSummary))
	}
	run, err := repo.Get(ctx, res.RunID)
	if err != nil {
		t.Fatalf("buscar run: %v", err)
	}
	if len(run.ResultSummary) > maxResultSummary || !utf8.ValidString(run.ResultSummary) {
		t.Fatalf("resumo persistido deve respeitar limite e UTF-8: len=%d valid=%t", len(run.ResultSummary), utf8.ValidString(run.ResultSummary))
	}
}

func TestManagerFinishDoesNotRetainIntegralResponseInBackground(t *testing.T) {
	repo, ctx := setupManagerTest(t)
	mgr := NewManager(ManagerConfig{Repo: repo})
	run := &database.SubAgentRun{
		UserID:              "user-a",
		ChildConversationID: "child-background",
		Status:              StatusRunning,
		Background:          true,
	}
	if err := repo.Create(ctx, run); err != nil {
		t.Fatalf("criar run: %v", err)
	}
	result := RunResult{ConversationID: run.ChildConversationID, RunID: run.ID, preserveResponse: true}
	finished := mgr.finalize(ctx, run, &result, outcome{
		status:  StatusSucceeded,
		summary: strings.Repeat("resposta extensa ", maxResultSummary),
	}, false)

	if finished.Response != "" {
		t.Fatalf("background não deve reter resposta integral: %d bytes", len(finished.Response))
	}
	if len(finished.ResultSummary) > maxResultSummary || !utf8.ValidString(finished.ResultSummary) {
		t.Fatalf("background deve manter apenas resumo limitado e válido: len=%d", len(finished.ResultSummary))
	}
}

func TestCancelamentoDuranteAdmissaoInterrompeSomenteOSucessor(t *testing.T) {
	repo, ctx := setupManagerTest(t)
	notifier := messaging.NewResponseNotifier()
	t.Cleanup(notifier.Stop)
	entered := make(chan string, 1)
	finished := make(chan RunResult, 1)
	streamCancelled := make(chan struct{}, 1)
	mgr := NewManager(ManagerConfig{Repo: repo, Notifier: notifier, CancelStream: func(string, string) { streamCancelled <- struct{}{} }, Send: func(call context.Context, p SendParams) (string, error) {
		if p.Prompt == "primeiro" {
			notifier.NotifyContext(call, p.ConversationID, "ok", "m")
			return p.ConversationID, nil
		}
		entered <- p.ConversationID
		<-call.Done()
		return "", call.Err()
	}})
	first, err := mgr.Run(ctx, RunParams{ParentConversationID: "parent", Prompt: "primeiro"})
	if err != nil {
		t.Fatal(err)
	}
	safety, stop := context.WithTimeout(ctx, 3*time.Second)
	defer stop()
	go func() {
		res, _ := mgr.Run(safety, RunParams{ConversationID: first.ConversationID, ParentConversationID: "parent", Prompt: "sucessor"})
		finished <- res
	}()
	select {
	case <-entered:
	case <-safety.Done():
		t.Fatal("sucessor não chegou à admissão")
	}
	other := make(chan string, 1)
	notifier.Register(first.ConversationID, messaging.ResponseCallback{TraceID: "outro", Callback: func(text, id string) { other <- text }})
	res, err := mgr.Cancel(ctx, first.ConversationID, "")
	if err != nil || !res.Cancelled {
		t.Fatalf("cancel=%+v err=%v", res, err)
	}
	select {
	case got := <-finished:
		if got.Status != StatusCancelled || got.RunID != res.RunID {
			t.Fatalf("run=%+v", got)
		}
	case <-safety.Done():
		t.Fatal("envio não recebeu cancelamento")
	}
	notifier.Notify(first.ConversationID, "preservado", "msg")
	select {
	case <-other:
	case <-safety.Done():
		t.Fatal("cancelamento apagou callback alheio")
	}
	select {
	case <-streamCancelled:
		t.Fatal("cancelou o worker anterior da conversa")
	default:
	}
}

func TestCancelamentoBloqueadoPreservaReservaDepoisDoTimeout(t *testing.T) {
	repo, ctx := setupManagerTest(t)
	notifier := messaging.NewResponseNotifier()
	t.Cleanup(notifier.Stop)
	entered := make(chan struct{})
	release := make(chan struct{})
	unblock := sync.OnceFunc(func() { close(release) })
	defer unblock()
	delivery := &recordingDelivery{ch: make(chan ParentNotice, 1)}
	mgr := NewManager(ManagerConfig{Repo: repo, Notifier: notifier, Delivery: delivery, Send: func(_ context.Context, p SendParams) (string, error) { return p.ConversationID, nil }, CancelStream: func(string, string) { close(entered); <-release }})
	handle, err := mgr.Run(ctx, RunParams{Prompt: "x", ParentConversationID: "parent", Background: true, Timeout: 300 * time.Millisecond})
	if err != nil {
		t.Fatal(err)
	}
	go func() { _, _ = mgr.Cancel(ctx, handle.ConversationID, handle.RunID) }()
	select {
	case <-entered:
	case <-time.After(3 * time.Second):
		t.Fatal("cancelamento não começou")
	}
	// O timeout já persistiu o desfecho decidido por Cancel, mas o cancelamento
	// por conversa ainda não saiu. Um sucessor nesse intervalo seria cancelado.
	deadline := time.Now().Add(3 * time.Second)
	for {
		res, err := mgr.Status(ctx, "", handle.RunID)
		if err != nil {
			t.Fatal(err)
		}
		if res.Status == StatusCancelled {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("timeout não finalizou o run")
		}
		time.Sleep(5 * time.Millisecond)
	}
	if err := mgr.reserveConversation(handle.ConversationID, "parent", "user-a"); err == nil {
		t.Fatal("conversa liberada com cancelamento em andamento")
	}
	unblock()
	select {
	case <-delivery.ch:
	case <-time.After(3 * time.Second):
		t.Fatal("resultado não entregue")
	}
	if err := mgr.reserveConversation(handle.ConversationID, "parent", "user-a"); err != nil {
		t.Fatal(err)
	}
	mgr.releaseConversation(handle.ConversationID)
}

func TestEntregaTerminalPreservaReservaDaExecucaoSeguinte(t *testing.T) {
	repo, ctx := setupManagerTest(t)
	mgr := NewManager(ManagerConfig{Repo: repo})
	run := &database.SubAgentRun{
		UserID:               "user-a",
		ChildConversationID:  "child-delivery",
		ParentConversationID: "parent",
		Status:               StatusRunning,
		Background:           true,
	}
	if err := repo.Create(ctx, run); err != nil {
		t.Fatal(err)
	}
	if err := mgr.reserveConversation(run.ChildConversationID, run.ParentConversationID, run.UserID); err != nil {
		t.Fatal(err)
	}
	mgr.registerActive(run.ID, &activeRun{
		childConversationID:  run.ChildConversationID,
		parentConversationID: run.ParentConversationID,
		userID:               run.UserID,
	})

	result := RunResult{ConversationID: run.ChildConversationID, RunID: run.ID}
	mgr.finalize(ctx, run, &result, outcome{status: StatusSucceeded}, true)
	if err := mgr.reserveConversation(run.ChildConversationID, "novo-pai", run.UserID); err != nil {
		t.Fatalf("reserva após desfecho: %v", err)
	}
	mgr.deliverAndUnregister(ctx, run)
	if reserva, ok := mgr.activeConvs[run.ChildConversationID]; !ok || reserva.parentConversationID != "novo-pai" {
		t.Fatal("a entrega do run anterior removeu a reserva do novo run")
	}
	if mgr.lookupActive(run.ID) != nil {
		t.Fatal("entrega terminal ainda registrada")
	}
}

// TestWaitClassifiesCtxDone garante que o caminho ctx.Done() do wait distingue
// timed_out (deadline) de cancelled (cancelamento explícito), em vez de marcar
// sempre cancelled. cancelCh aberto, done vazio e timeout longo: só o ctx.Done()
// está pronto.
func TestWaitClassifiesCtxDone(t *testing.T) {
	notifier := messaging.NewResponseNotifier()
	t.Cleanup(notifier.Stop)
	m := &Manager{notifier: notifier, now: time.Now}

	t.Run("cancel", func(t *testing.T) {
		ar := &activeRun{childConversationID: "c", cancelCh: make(chan struct{})}
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		o := m.wait(ctx, "c", make(chan outcome, 1), ar, time.Hour, false)
		if o.status != StatusCancelled {
			t.Fatalf("esperava cancelled, veio %q", o.status)
		}
		if o.errMsg == "" {
			t.Fatalf("esperava mensagem de erro preenchida")
		}
	})

	t.Run("deadline", func(t *testing.T) {
		ar := &activeRun{childConversationID: "c", cancelCh: make(chan struct{})}
		ctx, cancel := context.WithDeadline(context.Background(), time.Now().Add(-time.Hour))
		defer cancel()
		o := m.wait(ctx, "c", make(chan outcome, 1), ar, time.Hour, false)
		if o.status != StatusTimedOut {
			t.Fatalf("esperava timed_out, veio %q", o.status)
		}
		if o.errMsg == "" {
			t.Fatalf("esperava mensagem de erro preenchida")
		}
	})
}

func TestManagerRunRequiresPrompt(t *testing.T) {
	repo, ctx := setupManagerTest(t)
	notifier := messaging.NewResponseNotifier()
	t.Cleanup(notifier.Stop)
	mgr := NewManager(ManagerConfig{Repo: repo, Notifier: notifier, Send: func(_ context.Context, p SendParams) (string, error) { return p.ConversationID, nil }})

	if _, err := mgr.Run(ctx, RunParams{Prompt: "   "}); err == nil {
		t.Fatal("esperava erro para prompt vazio")
	}
}

func TestManagerRunSendError(t *testing.T) {
	repo, ctx := setupManagerTest(t)
	notifier := messaging.NewResponseNotifier()
	t.Cleanup(notifier.Stop)
	mgr := NewManager(ManagerConfig{
		Repo:     repo,
		Notifier: notifier,
		Send: func(_ context.Context, _ SendParams) (string, error) {
			// Erro comum (não derivado do ctx) → failed.
			return "", fmt.Errorf("falha no envio")
		},
	})

	res, err := mgr.Run(ctx, RunParams{Prompt: "faça X"})
	if err != nil {
		t.Fatalf("Run não deve retornar erro de pré-condição: %v", err)
	}
	if res.Status != StatusFailed {
		t.Fatalf("status esperado failed, veio %q", res.Status)
	}
	run, err := repo.Get(ctx, res.RunID)
	if err != nil {
		t.Fatalf("buscar run: %v", err)
	}
	if run.Status != StatusFailed || run.Error == "" {
		t.Fatalf("run failed esperado com erro: %#v", run)
	}
}

// TestManagerRunSendClassifiesCtxError garante que um cancel/timeout que se
// manifeste como erro de m.send seja classificado como cancelled/timed_out
// (não failed), conforme o enum do AEP-0068. A mensagem real do erro deve ser
// preservada no run.
func TestManagerRunSendClassifiesCtxError(t *testing.T) {
	cases := []struct {
		name    string
		sendErr error
		want    string
	}{
		{"canceled", context.Canceled, StatusCancelled},
		{"deadline", context.DeadlineExceeded, StatusTimedOut},
		{"wrapped-canceled", fmt.Errorf("envio abortado: %w", context.Canceled), StatusCancelled},
		{"wrapped-deadline", fmt.Errorf("envio expirou: %w", context.DeadlineExceeded), StatusTimedOut},
	}
	// send é compartilhado antes do branch p.Background: a classificação deve
	// valer tanto para o caminho síncrono quanto para o background.
	for _, bg := range []bool{false, true} {
		for _, tc := range cases {
			name := tc.name
			if bg {
				name += "/background"
			}
			t.Run(name, func(t *testing.T) {
				repo, ctx := setupManagerTest(t)
				notifier := messaging.NewResponseNotifier()
				t.Cleanup(notifier.Stop)
				mgr := NewManager(ManagerConfig{
					Repo:     repo,
					Notifier: notifier,
					Send: func(_ context.Context, _ SendParams) (string, error) {
						return "", tc.sendErr
					},
				})

				res, err := mgr.Run(ctx, RunParams{Prompt: "faça X", Background: bg})
				if err != nil {
					t.Fatalf("Run não deve retornar erro de pré-condição: %v", err)
				}
				if res.Status != tc.want {
					t.Fatalf("status esperado %q, veio %q", tc.want, res.Status)
				}
				run, err := repo.Get(ctx, res.RunID)
				if err != nil {
					t.Fatalf("buscar run: %v", err)
				}
				if run.Status != tc.want {
					t.Fatalf("run persistido esperado %q, veio %#v", tc.want, run)
				}
				if run.Error == "" {
					t.Fatalf("mensagem de erro deveria ser preservada: %#v", run)
				}
			})
		}
	}
}

func TestManagerRunTimeout(t *testing.T) {
	repo, ctx := setupManagerTest(t)
	notifier := messaging.NewResponseNotifier()
	t.Cleanup(notifier.Stop)
	mgr := NewManager(ManagerConfig{
		Repo:     repo,
		Notifier: notifier,
		// Send nunca notifica → deve estourar timeout.
		Send: func(_ context.Context, p SendParams) (string, error) { return p.ConversationID, nil },
	})

	res, err := mgr.Run(ctx, RunParams{Prompt: "faça X", Timeout: 50 * time.Millisecond})
	if err != nil {
		t.Fatalf("Run erro inesperado: %v", err)
	}
	if res.Status != StatusTimedOut {
		t.Fatalf("status esperado timed_out, veio %q", res.Status)
	}
}

type recordingDelivery struct {
	mu      sync.Mutex
	notices []ParentNotice
	ch      chan ParentNotice
	err     error
}

func (d *recordingDelivery) Deliver(_ context.Context, n ParentNotice) error {
	d.mu.Lock()
	d.notices = append(d.notices, n)
	d.mu.Unlock()
	if d.ch != nil {
		select {
		case d.ch <- n:
		default:
		}
	}
	return d.err
}

func (d *recordingDelivery) count() int {
	d.mu.Lock()
	defer d.mu.Unlock()
	return len(d.notices)
}

func (d *recordingDelivery) lastNotice() (ParentNotice, bool) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if len(d.notices) == 0 {
		return ParentNotice{}, false
	}
	return d.notices[len(d.notices)-1], true
}

func TestManagerRunBackgroundDeliversNotice(t *testing.T) {
	repo, ctx := setupManagerTest(t)
	notifier := messaging.NewResponseNotifier()
	t.Cleanup(notifier.Stop)
	delivery := &recordingDelivery{ch: make(chan ParentNotice, 1)}

	mgr := NewManager(ManagerConfig{
		Repo:     repo,
		Notifier: notifier,
		Delivery: delivery,
		Send: func(_ context.Context, p SendParams) (string, error) {
			go notifier.Notify(p.ConversationID, "resultado bg", "msg-bg")
			return p.ConversationID, nil
		},
	})

	res, err := mgr.Run(ctx, RunParams{
		ParentConversationID: "parent-conv",
		Prompt:               "trabalho longo",
		Background:           true,
	})
	if err != nil {
		t.Fatalf("Run bg erro: %v", err)
	}
	if res.Status != StatusRunning {
		t.Fatalf("status imediato esperado running, veio %q", res.Status)
	}

	select {
	case n := <-delivery.ch:
		if n.Status != StatusSucceeded || n.Summary != "resultado bg" {
			t.Fatalf("notice inesperada: %#v", n)
		}
		if n.ParentConversationID != "parent-conv" {
			t.Fatalf("parent na notice inesperado: %q", n.ParentConversationID)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("aviso de conclusão não entregue ao pai")
	}

	// Run persistido como succeeded e marcado como entregue (idempotência).
	deadline := time.Now().Add(2 * time.Second)
	for {
		run, err := repo.Get(ctx, res.RunID)
		if err != nil {
			t.Fatalf("buscar run: %v", err)
		}
		if run.Status == StatusSucceeded && run.DeliveredAt != nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("run não chegou a succeeded/delivered: %#v", run)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestManagerDeliverIsIdempotent(t *testing.T) {
	repo, ctx := setupManagerTest(t)
	notifier := messaging.NewResponseNotifier()
	t.Cleanup(notifier.Stop)
	delivery := &recordingDelivery{}
	mgr := NewManager(ManagerConfig{Repo: repo, Notifier: notifier, Delivery: delivery, Send: func(_ context.Context, p SendParams) (string, error) { return p.ConversationID, nil }})

	// Cria um run terminal (succeeded) manualmente.
	conv, err := database.CreateSubAgentConversationWithContext(ctx, "t", "parent-conv")
	if err != nil {
		t.Fatalf("criar conv: %v", err)
	}
	run := &database.SubAgentRun{UserID: "user-a", ParentConversationID: "parent-conv", ChildConversationID: conv.ID, Status: StatusSucceeded, ResultSummary: "x"}
	if err := repo.Create(ctx, run); err != nil {
		t.Fatalf("criar run: %v", err)
	}

	mgr.deliver(ctx, run)
	mgr.deliver(ctx, run)

	if delivery.count() != 1 {
		t.Fatalf("esperava 1 entrega (idempotente), veio %d", delivery.count())
	}
}

func TestManagerStatus(t *testing.T) {
	repo, ctx := setupManagerTest(t)
	notifier := messaging.NewResponseNotifier()
	t.Cleanup(notifier.Stop)
	mgr := NewManager(ManagerConfig{Repo: repo, Notifier: notifier, Send: func(_ context.Context, p SendParams) (string, error) {
		go notifier.Notify(p.ConversationID, "ok", "m1")
		return p.ConversationID, nil
	}})

	res, err := mgr.Run(ctx, RunParams{Prompt: "x"})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	st, err := mgr.Status(ctx, res.ConversationID, "")
	if err != nil {
		t.Fatalf("Status: %v", err)
	}
	if st.Status != StatusSucceeded || st.RunID != res.RunID {
		t.Fatalf("status inesperado: %#v", st)
	}
}

func TestManagerCancelNoOpWhenTerminal(t *testing.T) {
	repo, ctx := setupManagerTest(t)
	notifier := messaging.NewResponseNotifier()
	t.Cleanup(notifier.Stop)
	mgr := NewManager(ManagerConfig{Repo: repo, Notifier: notifier, Send: func(_ context.Context, p SendParams) (string, error) {
		go notifier.Notify(p.ConversationID, "ok", "m1")
		return p.ConversationID, nil
	}})

	res, err := mgr.Run(ctx, RunParams{Prompt: "x"})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	cr, err := mgr.Cancel(ctx, res.ConversationID, "")
	if err != nil {
		t.Fatalf("Cancel: %v", err)
	}
	if cr.Cancelled {
		t.Fatalf("esperava no-op (cancelled=false) para run terminal; veio %#v", cr)
	}
	if cr.Status != StatusSucceeded {
		t.Fatalf("status real esperado succeeded; veio %q", cr.Status)
	}
}

// TestManagerCancelRequiresConversationID garante a invariante do AEP-0068:
// cancel SEMPRE exige conversation_id (defense-in-depth no Manager, alinhado à
// validação da tool). Cancelar só por run_id deve falhar; com conversation_id
// funciona como antes; e o STATUS por run_id sozinho NÃO regride (segue válido).
func TestManagerCancelRequiresConversationID(t *testing.T) {
	repo, ctx := setupManagerTest(t)
	notifier := messaging.NewResponseNotifier()
	t.Cleanup(notifier.Stop)
	mgr := NewManager(ManagerConfig{Repo: repo, Notifier: notifier, Send: func(_ context.Context, p SendParams) (string, error) {
		go notifier.Notify(p.ConversationID, "ok", "m1")
		return p.ConversationID, nil
	}})

	res, err := mgr.Run(ctx, RunParams{Prompt: "x"})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}

	// cancel só por run_id (sem conversation_id) → erro de validação, NÃO cancela.
	if _, err := mgr.Cancel(ctx, "", res.RunID); err == nil {
		t.Fatal("cancel sem conversation_id deveria falhar (AEP-0068: cancel exige conversation_id)")
	}

	// cancel COM conversation_id → funciona como antes (run terminal ⇒ no-op real).
	cr, err := mgr.Cancel(ctx, res.ConversationID, res.RunID)
	if err != nil {
		t.Fatalf("Cancel com conversation_id: %v", err)
	}
	if cr.Status != StatusSucceeded {
		t.Fatalf("status real esperado succeeded; veio %q", cr.Status)
	}

	// STATUS por run_id sozinho (sem conversation_id) → NÃO regrediu.
	st, err := mgr.Status(ctx, "", res.RunID)
	if err != nil {
		t.Fatalf("Status por run_id sozinho deveria funcionar (sem regressão): %v", err)
	}
	if st.RunID != res.RunID || st.Status != StatusSucceeded {
		t.Fatalf("status por run_id inesperado: %#v", st)
	}
}

// TestManagerStatusCancelGuardWhenNotConfigured garante que Status e Cancel
// falham-fechado (como o Run) quando o Manager não está configurado, SEM panic:
// receiver nil, repo nil e (no Cancel) notifier nil.
func TestManagerStatusCancelGuardWhenNotConfigured(t *testing.T) {
	ctx := database.WithUserID(context.Background(), "user-a")

	// Receiver nil: método com receiver ponteiro pode ser chamado com m==nil.
	var nilMgr *Manager
	if _, err := nilMgr.Status(ctx, "conv", ""); err == nil {
		t.Fatal("Status com receiver nil deveria retornar erro 'não configurado'")
	}
	if _, err := nilMgr.Cancel(ctx, "conv", ""); err == nil {
		t.Fatal("Cancel com receiver nil deveria retornar erro 'não configurado'")
	}

	// repo nil: Status e Cancel derreferenciariam m.repo via resolveRun.
	noRepo := NewManager(ManagerConfig{Notifier: messaging.NewResponseNotifier()})
	t.Cleanup(noRepo.notifier.Stop)
	if _, err := noRepo.Status(ctx, "conv", ""); err == nil {
		t.Fatal("Status sem repo deveria retornar erro 'não configurado'")
	}
	if _, err := noRepo.Cancel(ctx, "conv", ""); err == nil {
		t.Fatal("Cancel sem repo deveria retornar erro 'não configurado'")
	}

	// notifier nil: específico do Cancel (usa m.notifier.Cancel).
	repo, _ := setupManagerTest(t)
	noNotifier := NewManager(ManagerConfig{Repo: repo})
	if _, err := noNotifier.Cancel(ctx, "conv", ""); err == nil {
		t.Fatal("Cancel sem notifier deveria retornar erro 'não configurado'")
	}
	// Status só-leitura NÃO exige notifier: deve passar da guarda (e dar erro de
	// run inexistente, não de configuração).
	if _, err := noNotifier.Status(ctx, "conv-inexistente", ""); err == nil {
		t.Fatal("Status sem notifier deveria prosseguir e falhar por run inexistente")
	}
}

func TestManagerCancelActiveBackgroundRun(t *testing.T) {
	repo, ctx := setupManagerTest(t)
	notifier := messaging.NewResponseNotifier()
	t.Cleanup(notifier.Stop)
	var cancelledConv string
	mgr := NewManager(ManagerConfig{
		Repo:         repo,
		Notifier:     notifier,
		Delivery:     &recordingDelivery{},
		CancelStream: func(conversationID, runID string) { cancelledConv = conversationID + "/" + runID },
		// Nunca notifica → run fica ativo até cancelar.
		Send: func(_ context.Context, p SendParams) (string, error) { return p.ConversationID, nil },
	})

	res, err := mgr.Run(ctx, RunParams{Prompt: "loop", Background: true, ParentConversationID: "parent-conv"})
	if err != nil {
		t.Fatalf("Run bg: %v", err)
	}
	cr, err := mgr.Cancel(ctx, res.ConversationID, res.RunID)
	if err != nil {
		t.Fatalf("Cancel: %v", err)
	}
	if !cr.Cancelled {
		t.Fatalf("esperava cancelled=true para run ativo; veio %#v", cr)
	}
	if cancelledConv != res.ConversationID+"/"+res.RunID {
		t.Fatalf("CancelStream não chamado com a sub-conversa; veio %q", cancelledConv)
	}

	// Eventualmente o run persiste como cancelado.
	deadline := time.Now().Add(2 * time.Second)
	for {
		run, _ := repo.Get(ctx, res.RunID)
		if run != nil && run.Status == StatusCancelled {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("run não chegou a cancelled")
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestManagerResumeReusesConversationAndIncrementsTurn(t *testing.T) {
	repo, ctx := setupManagerTest(t)
	notifier := messaging.NewResponseNotifier()
	t.Cleanup(notifier.Stop)
	mgr := NewManager(ManagerConfig{Repo: repo, Notifier: notifier, Send: func(_ context.Context, p SendParams) (string, error) {
		go notifier.Notify(p.ConversationID, "ok", "m")
		return p.ConversationID, nil
	}})

	first, err := mgr.Run(ctx, RunParams{ParentConversationID: "parent-conv", Prompt: "passo 1"})
	if err != nil {
		t.Fatalf("Run 1: %v", err)
	}

	// Resume: mesma sub-conversa, novo run com turn_index incrementado.
	second, err := mgr.Run(ctx, RunParams{ParentConversationID: "parent-conv", ConversationID: first.ConversationID, Prompt: "passo 2"})
	if err != nil {
		t.Fatalf("Run 2 (resume): %v", err)
	}
	if second.ConversationID != first.ConversationID {
		t.Fatalf("resume deveria reusar a sub-conversa: %q != %q", second.ConversationID, first.ConversationID)
	}
	if second.RunID == first.RunID {
		t.Fatal("resume deveria criar um novo run")
	}
	run2, err := repo.Get(ctx, second.RunID)
	if err != nil {
		t.Fatalf("buscar run 2: %v", err)
	}
	if run2.TurnIndex != 1 {
		t.Fatalf("turn_index esperado 1, veio %d", run2.TurnIndex)
	}
}

// TestManagerResumeTrimsConversationID garante que um
// conversation_id com espaços ao redor é normalizado e tratado como o id real:
// faz RESUME da sub-conversa existente, não "não encontrada" nem criação de nova.
func TestManagerResumeTrimsConversationID(t *testing.T) {
	repo, ctx := setupManagerTest(t)
	notifier := messaging.NewResponseNotifier()
	t.Cleanup(notifier.Stop)
	mgr := NewManager(ManagerConfig{Repo: repo, Notifier: notifier, Send: func(_ context.Context, p SendParams) (string, error) {
		go notifier.Notify(p.ConversationID, "ok", "m")
		return p.ConversationID, nil
	}})

	first, err := mgr.Run(ctx, RunParams{ParentConversationID: "parent-conv", Prompt: "passo 1"})
	if err != nil {
		t.Fatalf("Run 1: %v", err)
	}

	// Resume com o MESMO id, porém cercado de espaços.
	padded := "  " + first.ConversationID + "  "
	second, err := mgr.Run(ctx, RunParams{ParentConversationID: "parent-conv", ConversationID: padded, Prompt: "passo 2"})
	if err != nil {
		t.Fatalf("Run 2 (resume com id com espaços): %v", err)
	}
	if second.ConversationID != first.ConversationID {
		t.Fatalf("id com espaços deveria reusar a sub-conversa: %q != %q", second.ConversationID, first.ConversationID)
	}
	if second.RunID == first.RunID {
		t.Fatal("resume deveria criar um novo run (não uma sub-conversa nova)")
	}
	run2, err := repo.Get(ctx, second.RunID)
	if err != nil {
		t.Fatalf("buscar run 2: %v", err)
	}
	if run2.TurnIndex != 1 {
		t.Fatalf("turn_index esperado 1 (resume), veio %d", run2.TurnIndex)
	}
}

// TestAppendChainDoesNotMutateInput garante que appendChain nunca
// muta o slice recebido (vindo de eventctx no ctx — imutável): faz cópia
// defensiva antes de anexar.
func TestAppendChainDoesNotMutateInput(t *testing.T) {
	// Capacidade > len: um append in-place sobrescreveria o backing array.
	orig := make([]string, 2, 4)
	orig[0], orig[1] = "a", "b"

	out := appendChain(orig, "c")
	if len(out) != 3 || out[2] != "c" {
		t.Fatalf("appendChain deveria anexar 'c'; veio %#v", out)
	}
	if len(orig) != 2 || orig[0] != "a" || orig[1] != "b" {
		t.Fatalf("slice original não deveria ser mutado; veio %#v", orig)
	}
	// Backing arrays distintos: mutar o resultado não afeta o original.
	out[0] = "X"
	if orig[0] != "a" {
		t.Fatal("appendChain deveria copiar: mutação no resultado vazou para o original")
	}
	// id vazio é no-op (history inalterado).
	if got := appendChain(orig, ""); len(got) != 2 {
		t.Fatalf("id vazio deveria retornar history inalterado; veio %#v", got)
	}
}

// TestManagerRunDoesNotMutateCtxChainHistory garante, ponta a ponta, que um Run
// que anexa seu run.ID à cadeia NÃO muta o ChainHistory de proveniência guardado
// no ctx (context values são imutáveis). Usa uma sentinela no
// backing array (capacidade > len) para detectar um append in-place.
func TestManagerRunDoesNotMutateCtxChainHistory(t *testing.T) {
	repo, ctx := setupManagerTest(t)
	notifier := messaging.NewResponseNotifier()
	t.Cleanup(notifier.Stop)
	mgr := NewManager(ManagerConfig{Repo: repo, Notifier: notifier, Send: func(_ context.Context, p SendParams) (string, error) {
		go notifier.Notify(p.ConversationID, "ok", "m")
		return p.ConversationID, nil
	}})

	// ChainHistory len 1, cap 4: um append in-place escreveria no índice 1 do
	// backing array. Plantamos uma sentinela nesse índice para detectar a mutação.
	hist := make([]string, 1, 4)
	hist[0] = "chain-root"
	backing := hist[:2]
	backing[1] = "SENTINELA"

	provCtx := eventctx.With(ctx, eventctx.Provenance{Source: "user", ChainID: "chain-1", ChainHistory: hist})
	if _, err := mgr.Run(provCtx, RunParams{ParentConversationID: "parent-conv", Prompt: "x"}); err != nil {
		t.Fatalf("Run: %v", err)
	}

	if backing[1] != "SENTINELA" {
		t.Fatalf("Run mutou o backing array do ChainHistory do ctx (append in-place); índice 1 = %q", backing[1])
	}
	if len(hist) != 1 || hist[0] != "chain-root" {
		t.Fatalf("ChainHistory do ctx alterado: %#v", hist)
	}
}

func TestManagerResumeRejectsNonSubagentConversation(t *testing.T) {
	repo, ctx := setupManagerTest(t)
	notifier := messaging.NewResponseNotifier()
	t.Cleanup(notifier.Stop)
	mgr := NewManager(ManagerConfig{Repo: repo, Notifier: notifier, Send: func(_ context.Context, p SendParams) (string, error) { return p.ConversationID, nil }})

	// Conversa normal (Kind vazio) criada diretamente.
	normal := &database.Conversation{UserID: "user-a", Title: "normal"}
	if err := database.DB().WithContext(ctx).Create(normal).Error; err != nil {
		t.Fatalf("criar conversa normal: %v", err)
	}

	if _, err := mgr.Run(ctx, RunParams{ConversationID: normal.ID, Prompt: "x"}); err == nil {
		t.Fatal("esperava erro ao reusar conversa que não é de sub-agente")
	}
}

func TestDelegationBindsOriginalDefinitionToChild(t *testing.T) {
	repo, ctx := setupManagerTest(t)
	notifier := messaging.NewResponseNotifier()
	t.Cleanup(notifier.Stop)
	mgr := NewManager(ManagerConfig{
		Repo: repo, Notifier: notifier,
		ResolveAgent: func(_ context.Context, slug string) (string, RunParams, error) {
			if slug != "reviewer" {
				t.Fatalf("slug=%q", slug)
			}
			return "ativação", RunParams{AgentInstructions: "Somente leitura", Model: "inherit"}, nil
		},
		Send: func(inner context.Context, p SendParams) (string, error) {
			child, err := database.GetConversationInfoWithContext(inner, p.ConversationID)
			if err != nil {
				return "", err
			}
			if child.PluginAgentGeneration != "ativação" || child.PluginAgentProvider != "p" || child.PluginAgentModel != "aba" || child.PluginAgentInstructions != "Somente leitura" {
				t.Errorf("vínculo da sub-conversa: %+v", child)
			}
			go notifier.Notify(p.ConversationID, "ok", "m")
			return p.ConversationID, nil
		},
	})
	db := database.DB()
	if err := db.AutoMigrate(&database.LLMProvider{}); err != nil {
		t.Fatal(err)
	}
	provider := database.LLMProvider{ID: "p", Slug: "provedor", UserID: "user-a", BaseURL: "https://atual.example"}
	if err := db.Create(&provider).Error; err != nil {
		t.Fatal(err)
	}
	if _, err := mgr.Run(invocationctx.WithTurnModel(ctx, "p", "aba", "https://anterior.example"), RunParams{AgentSlug: "reviewer", ParentConversationID: "parent-conv", Prompt: "revisar"}); err == nil {
		t.Fatal("delegação aceitou um destino alterado depois do início do turno")
	}
	result, err := mgr.Run(invocationctx.WithTurnModel(ctx, "p", "aba", provider.BaseURL), RunParams{AgentSlug: "reviewer", ParentConversationID: "parent-conv", Prompt: "revisar"})
	if err != nil || result.Status != StatusSucceeded {
		t.Fatal(result, err)
	}
}

func TestPluginAgentDefersClearUntilSendIsAdmitted(t *testing.T) {
	repo, ctx := setupManagerTest(t)
	notifier := messaging.NewResponseNotifier()
	t.Cleanup(notifier.Stop)
	revoked := errors.New("ativação revogada")
	mgr := NewManager(ManagerConfig{
		Repo: repo, Notifier: notifier,
		Send: func(_ context.Context, p SendParams) (string, error) {
			if !p.ClearPluginHistory {
				t.Error("perdeu a intenção de limpar o histórico após a validação")
			}
			return "", revoked
		},
	})
	conv, err := database.NewConversationRepository(database.DB()).CreateDelegatedConversation(ctx, "Agente", "parent-conv", "ativação", "", "", "", "")
	if err != nil {
		t.Fatal(err)
	}
	msg := database.ChatMessage{ConversationID: conv.ID, Role: "user", Content: "histórico anterior"}
	if err := database.DB().WithContext(ctx).Create(&msg).Error; err != nil {
		t.Fatal(err)
	}
	result, err := mgr.Run(ctx, RunParams{ParentConversationID: "parent-conv", ConversationID: conv.ID, Prompt: "outra tarefa", Clear: true})
	if err != nil || result.Status != database.SubAgentRunStatusFailed || result.Error != revoked.Error() {
		t.Fatalf("esperava recusa de envio, recebeu %+v %v", result, err)
	}
	var stored database.ChatMessage
	if err := database.DB().WithContext(ctx).First(&stored, "id = ?", msg.ID).Error; err != nil || stored.Content != msg.Content {
		t.Fatalf("histórico após tentativa de limpeza: %q, erro %v", stored.Content, err)
	}
}

func TestManagerClearResetsHistoryBeforeSend(t *testing.T) {
	repo, ctx := setupManagerTest(t)
	notifier := messaging.NewResponseNotifier()
	t.Cleanup(notifier.Stop)
	mgr := NewManager(ManagerConfig{Repo: repo, Notifier: notifier, Send: func(_ context.Context, p SendParams) (string, error) {
		go notifier.Notify(p.ConversationID, "ok", "m")
		return p.ConversationID, nil
	}})

	first, err := mgr.Run(ctx, RunParams{ParentConversationID: "parent-conv", Prompt: "passo 1"})
	if err != nil {
		t.Fatalf("Run 1: %v", err)
	}

	// Simula histórico e resumo na sub-conversa.
	msg := &database.ChatMessage{ConversationID: first.ConversationID, Role: "user", Content: "antigo"}
	if err := database.DB().WithContext(ctx).Create(msg).Error; err != nil {
		t.Fatalf("criar mensagem: %v", err)
	}
	if err := database.UpdateConversationSummaryWithContext(ctx, first.ConversationID, "resumo antigo", msg.ID); err != nil {
		t.Fatalf("set summary: %v", err)
	}

	// clear: reset + envio.
	if _, err := mgr.Run(ctx, RunParams{ParentConversationID: "parent-conv", ConversationID: first.ConversationID, Clear: true, Prompt: "novo problema"}); err != nil {
		t.Fatalf("Run clear: %v", err)
	}

	var count int64
	if err := database.DB().WithContext(ctx).Model(&database.ChatMessage{}).Where("conversation_id = ? AND content = ?", first.ConversationID, "antigo").Count(&count).Error; err != nil {
		t.Fatalf("contar mensagens: %v", err)
	}
	if count != 0 {
		t.Fatalf("clear deveria ter removido o histórico antigo; restaram %d", count)
	}
	summary, _, err := database.GetConversationSummaryWithContext(ctx, first.ConversationID)
	if err != nil {
		t.Fatalf("get summary: %v", err)
	}
	if summary != "" {
		t.Fatalf("clear deveria ter limpado o resumo; veio %q", summary)
	}
}

func TestManagerConcurrencyLimitPerUser(t *testing.T) {
	repo, ctx := setupManagerTest(t)
	notifier := messaging.NewResponseNotifier()
	t.Cleanup(notifier.Stop)
	mgr := NewManager(ManagerConfig{
		Repo:                 repo,
		Notifier:             notifier,
		Delivery:             &recordingDelivery{},
		MaxConcurrentPerUser: 1,
		CancelStream:         func(string, string) {},
		// Nunca notifica → o primeiro run em background ocupa a vaga.
		Send: func(_ context.Context, p SendParams) (string, error) { return p.ConversationID, nil },
	})

	first, err := mgr.Run(ctx, RunParams{Prompt: "ocupa a vaga", Background: true, ParentConversationID: "p"})
	if err != nil {
		t.Fatalf("primeiro run: %v", err)
	}

	// Segundo run deve ser barrado pelo teto de concorrência.
	if _, err := mgr.Run(ctx, RunParams{Prompt: "deve falhar", Background: true, ParentConversationID: "p"}); err == nil {
		t.Fatal("esperava erro de limite de concorrência no segundo run")
	}

	// Cancelar o primeiro libera a vaga.
	if _, err := mgr.Cancel(ctx, first.ConversationID, first.RunID); err != nil {
		t.Fatalf("cancel: %v", err)
	}
	// Aguarda a goroutine do primeiro run liberar a vaga.
	deadline := time.Now().Add(2 * time.Second)
	var lastErr error
	for time.Now().Before(deadline) {
		_, lastErr = mgr.Run(ctx, RunParams{Prompt: "agora vai", Background: true, ParentConversationID: "p"})
		if lastErr == nil {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if lastErr != nil {
		t.Fatalf("vaga não liberada após cancelar o primeiro run: %v", lastErr)
	}
}

// blockingDelivery sinaliza quando deliver começa (entered) e bloqueia até
// release ser fechado — usado para provar que a vaga de concorrência é liberada
// ANTES de deliver().
type blockingDelivery struct {
	entered chan struct{}
	release chan struct{}
}

func (d *blockingDelivery) Deliver(_ context.Context, _ ParentNotice) error {
	close(d.entered)
	<-d.release
	return nil
}

// O pai pode estar aguardando Run antes de aceitar o aviso do filho.
func TestFalhaInicialEmBackgroundDevolveControleAntesDaEntrega(t *testing.T) {
	for _, etapa := range []string{"envio", "persistencia"} {
		t.Run(etapa, func(t *testing.T) {
			realRepo, ctx := setupManagerTest(t)
			var repo Repository = realRepo
			if etapa == "persistencia" {
				repo = &runningUpdateFailRepo{Repository: realRepo, failOnStatus: database.SubAgentRunStatusRunning}
			}
			var enviado bool
			notifier := messaging.NewResponseNotifier()
			t.Cleanup(notifier.Stop)
			delivery := &blockingDelivery{entered: make(chan struct{}), release: make(chan struct{})}
			mgr := NewManager(ManagerConfig{
				Repo: repo, Notifier: notifier, Delivery: delivery,
				Send: func(context.Context, SendParams) (string, error) {
					enviado = true
					return "", errors.New("falha no envio")
				},
			})
			done := make(chan error, 1)
			go func() {
				res, err := mgr.Run(ctx, RunParams{Prompt: "teste", Background: true, ParentConversationID: "parent-conv"})
				if err == nil && res.Status != StatusFailed {
					err = fmt.Errorf("estado recebido: %s", res.Status)
				}
				if err == nil && enviado != (etapa == "envio") {
					err = fmt.Errorf("Send chamado=%t durante %s", enviado, etapa)
				}
				done <- err
			}()
			defer close(delivery.release)
			select {
			case <-delivery.entered:
			case <-time.After(3 * time.Second):
				t.Fatal("aviso ausente")
			}
			select {
			case err := <-done:
				if err != nil {
					t.Fatal(err)
				}
			case <-time.After(3 * time.Second):
				t.Fatal("pai preso aguardando o proprio aviso")
			}
		})
	}
}

// TestReleaseSlotBeforeDeliverBackground garante que, num run em background, a
// vaga de concorrência do usuário é liberada IMEDIATAMENTE após o estado terminal
// e ANTES de deliver() (que pode bloquear): com o deliver travado, um novo
// acquireSlot já deve ser possível. Também verifica que não há double-release
// (a chave do usuário é limpa exatamente uma vez ao final).
func TestReleaseSlotBeforeDeliverBackground(t *testing.T) {
	repo, ctx := setupManagerTest(t)
	notifier := messaging.NewResponseNotifier()
	t.Cleanup(notifier.Stop)
	delivery := &blockingDelivery{entered: make(chan struct{}), release: make(chan struct{})}
	mgr := NewManager(ManagerConfig{
		Repo:                 repo,
		Notifier:             notifier,
		Delivery:             delivery,
		MaxConcurrentPerUser: 1,
		CancelStream:         func(string, string) {},
		Send: func(_ context.Context, p SendParams) (string, error) {
			go notifier.Notify(p.ConversationID, "ok", "m1")
			return p.ConversationID, nil
		},
	})

	handle, err := mgr.Run(ctx, RunParams{Prompt: "bg", Background: true, ParentConversationID: "p"})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}

	// Espera o deliver começar (e, portanto, bloquear no <-release).
	select {
	case <-delivery.entered:
	case <-time.After(3 * time.Second):
		t.Fatal("deliver não foi chamado a tempo")
	}

	// Uma nova execução síncrona deve conseguir usar a mesma sub-conversa
	// enquanto o pai ainda não recebeu o primeiro resultado.
	next, err := mgr.Run(ctx, RunParams{Prompt: "continue", ConversationID: handle.ConversationID, ParentConversationID: "p", Timeout: time.Second})
	if err != nil || next.Status != StatusSucceeded || next.RunID == handle.RunID {
		t.Fatalf("segunda execução=%+v erro=%v", next, err)
	}
	for _, id := range []string{"p", handle.ConversationID} {
		if release, err := mgr.PrepareConversationDeletion(ctx, []string{id}); err == nil {
			release(false)
			t.Fatalf("exclusão admitida durante a entrega de %s", id)
		} else if !errors.Is(err, ErrConversationActive) {
			t.Fatal(err)
		}
	}
	// Com deliver BLOQUEADO, a vaga já deve estar livre: o release acontece antes
	// do deliver. Um novo acquireSlot precisa ser possível imediatamente.
	if err := mgr.acquireSlot("user-a"); err != nil {
		t.Fatalf("a vaga deveria estar livre antes de deliver desbloquear (release antes de deliver): %v", err)
	}
	mgr.releaseSlot("user-a")

	// Libera o deliver e confirma que, ao final, a chave do usuário some exatamente
	// uma vez (sem double-release: contador não foi a negativo nem ficou preso).
	close(delivery.release)
	deadline := time.Now().Add(3 * time.Second)
	for {
		mgr.mu.Lock()
		_, present := mgr.activeByUser["user-a"]
		mgr.mu.Unlock()
		if !present {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("a vaga do usuário não foi liberada/limpa após o término")
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// TestReleaseSlotNoMapLeak garante que releaseSlot remove a entrada do
// activeByUser ao zerar (sem vazar chaves por userID em processo long-lived),
// é idempotente (release a mais não recria a chave nem vai negativo) e que o
// teto de concorrência continua funcionando após acquire→release→acquire.
func TestReleaseSlotNoMapLeak(t *testing.T) {
	mgr := NewManager(ManagerConfig{MaxConcurrentPerUser: 1})
	const u = "user-x"

	if err := mgr.acquireSlot(u); err != nil {
		t.Fatalf("acquire: %v", err)
	}
	if got := mgr.activeByUser[u]; got != 1 {
		t.Fatalf("após acquire esperava 1, veio %d", got)
	}

	mgr.releaseSlot(u)
	if _, ok := mgr.activeByUser[u]; ok {
		t.Fatalf("após release a chave deveria ser removida (sem leak), mas permanece: %d", mgr.activeByUser[u])
	}

	// Idempotência: release a mais não recria a chave nem vai negativo.
	mgr.releaseSlot(u)
	if v, ok := mgr.activeByUser[u]; ok {
		t.Fatalf("release idempotente não deveria recriar a chave; veio %d", v)
	}
	// Leitura de ausente = 0 (não negativo).
	if got := mgr.activeByUser[u]; got != 0 {
		t.Fatalf("chave ausente deveria ler 0, veio %d", got)
	}

	// Teto continua funcionando após acquire→release→acquire.
	if err := mgr.acquireSlot(u); err != nil {
		t.Fatalf("acquire pós-release: %v", err)
	}
	if err := mgr.acquireSlot(u); err == nil {
		t.Fatal("esperava barrar o 2º acquire pelo teto de concorrência")
	}
	mgr.releaseSlot(u)
	if _, ok := mgr.activeByUser[u]; ok {
		t.Fatal("após liberar a única vaga a chave deveria sumir novamente")
	}
}

func TestManagerInheritsJobProvenance(t *testing.T) {
	repo, ctx := setupManagerTest(t)
	notifier := messaging.NewResponseNotifier()
	t.Cleanup(notifier.Stop)
	mgr := NewManager(ManagerConfig{Repo: repo, Notifier: notifier, Send: func(_ context.Context, p SendParams) (string, error) {
		go notifier.Notify(p.ConversationID, "ok", "m")
		return p.ConversationID, nil
	}})

	// Simula um job chamando o sub-agente: o ctx carrega a proveniência do job.
	jobCtx := eventctx.With(ctx, eventctx.Provenance{Source: "job", SourceJobID: "job-a", ChainID: "chain-1", ChainHistory: []string{"job-a"}})

	res, err := mgr.Run(jobCtx, RunParams{Prompt: "tarefa do job"})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	run, err := repo.Get(ctx, res.RunID)
	if err != nil {
		t.Fatalf("buscar run: %v", err)
	}
	if run.ChainID != "chain-1" {
		t.Fatalf("chain_id do job não herdado: %q", run.ChainID)
	}
	if run.ChainHistory == "" || !contains(run.ChainHistory, "job-a") {
		t.Fatalf("chain_history do job não preservado: %q", run.ChainHistory)
	}
}

// TestManagerAppendsRunIDToProvenanceBeforeSend garante que o run.ID é anexado
// à cadeia de proveniência ANTES do envio (fix review PR #186): assim qualquer
// sub-agente/job disparado DENTRO deste run vê a cadeia maior e o backstop de
// profundidade cresce nível a nível.
func TestManagerAppendsRunIDToProvenanceBeforeSend(t *testing.T) {
	repo, ctx := setupManagerTest(t)
	notifier := messaging.NewResponseNotifier()
	t.Cleanup(notifier.Stop)

	var sentProv eventctx.Provenance
	var sentOK bool
	var sentWorkspace string
	mgr := NewManager(ManagerConfig{Repo: repo, Notifier: notifier, Send: func(sctx context.Context, p SendParams) (string, error) {
		sentProv, sentOK = eventctx.From(sctx)
		sentWorkspace, _ = invocationctx.Workspace(sctx)
		go notifier.Notify(p.ConversationID, "ok", "m")
		return p.ConversationID, nil
	}})

	jobCtx := eventctx.With(ctx, eventctx.Provenance{Source: "job", ChainID: "chain-1", ChainHistory: []string{"job-a"}})
	jobCtx = invocationctx.WithWorkspace(jobCtx, "workspace-origem")
	res, err := mgr.Run(jobCtx, RunParams{Prompt: "tarefa"})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if !sentOK {
		t.Fatal("ctx de envio deveria carregar proveniência (eventctx)")
	}
	if sentWorkspace != "workspace-origem" {
		t.Fatalf("subagente perdeu workspace capturado: %q", sentWorkspace)
	}
	if len(sentProv.ChainHistory) != 2 {
		t.Fatalf("cadeia deveria crescer de 1 para 2 ao enviar; veio %v", sentProv.ChainHistory)
	}
	last := sentProv.ChainHistory[len(sentProv.ChainHistory)-1]
	if last != res.RunID {
		t.Fatalf("último elo da cadeia deveria ser o run.ID (%s); veio %q", res.RunID, last)
	}
}

func TestManagerChainDepthBackstop(t *testing.T) {
	repo, ctx := setupManagerTest(t)
	notifier := messaging.NewResponseNotifier()
	t.Cleanup(notifier.Stop)
	sendCalled := false
	mgr := NewManager(ManagerConfig{
		Repo:          repo,
		Notifier:      notifier,
		MaxChainDepth: 2,
		Send:          func(_ context.Context, p SendParams) (string, error) { sendCalled = true; return p.ConversationID, nil },
	})

	// Cadeia já no limite (2 itens) → deve recusar antes de criar conversa/run.
	deepCtx := eventctx.With(ctx, eventctx.Provenance{Source: "job", ChainID: "c", ChainHistory: []string{"a", "b"}})
	if _, err := mgr.Run(deepCtx, RunParams{Prompt: "x"}); err == nil {
		t.Fatal("esperava erro de profundidade de cadeia")
	}
	if sendCalled {
		t.Fatal("não deveria ter enviado nada ao atingir o limite de cadeia")
	}
}

func TestManagerReconcileOrphans(t *testing.T) {
	repo, ctx := setupManagerTest(t)
	notifier := messaging.NewResponseNotifier()
	t.Cleanup(notifier.Stop)
	mgr := NewManager(ManagerConfig{Repo: repo, Notifier: notifier, Send: func(_ context.Context, p SendParams) (string, error) { return p.ConversationID, nil }})

	mkRun := func(status string) string {
		conv, err := database.CreateSubAgentConversationWithContext(ctx, "t", "parent")
		if err != nil {
			t.Fatalf("criar conv: %v", err)
		}
		run := &database.SubAgentRun{UserID: "user-a", ParentConversationID: "parent", ChildConversationID: conv.ID, Status: status}
		if err := repo.Create(ctx, run); err != nil {
			t.Fatalf("criar run: %v", err)
		}
		return run.ID
	}
	runningID := mkRun(StatusRunning)
	queuedID := mkRun(StatusQueued)
	succeededID := mkRun(StatusSucceeded)

	// cutoff no futuro: inclui os runs já criados (simulando órfãos de um
	// processo anterior).
	n, err := mgr.ReconcileOrphans(ctx, time.Now().Add(time.Hour))
	if err != nil {
		t.Fatalf("ReconcileOrphans: %v", err)
	}
	if n != 2 {
		t.Fatalf("esperava 2 runs reconciliados, veio %d", n)
	}

	for _, id := range []string{runningID, queuedID} {
		run, err := repo.Get(ctx, id)
		if err != nil {
			t.Fatalf("buscar run %s: %v", id, err)
		}
		if run.Status != StatusFailed || run.Error == "" || run.CompletedAt == nil {
			t.Fatalf("run órfão %s não reconciliado: %#v", id, run)
		}
	}
	done, err := repo.Get(ctx, succeededID)
	if err != nil {
		t.Fatalf("buscar run concluído: %v", err)
	}
	if done.Status != StatusSucceeded {
		t.Fatalf("run terminal não deveria ser alterado; veio %q", done.Status)
	}
}

func contains(haystack, needle string) bool {
	return strings.Contains(haystack, needle)
}

// TestManagerReconcileOrphansRespectsCutoff garante que a reconciliação NÃO
// marca como órfão um run criado após o cutoff (instante de início do app):
// runs legítimos criados em paralelo ao startup devem ser preservados.
func TestReconcileDoesNotPublishUnprovenOutcome(t *testing.T) {
	repo, ctx := setupManagerTest(t)
	live := &database.SubAgentRun{ParentConversationID: "parent", ChildConversationID: "child", Status: StatusRunning, Background: true}
	if err := repo.Create(ctx, live); err != nil {
		t.Fatal(err)
	}
	second := NewDBRepository(repo.db)
	now := time.Now().UTC()
	if _, err := second.ReconcileOrphans(ctx, now.Add(time.Second), now); err != nil {
		t.Fatal(err)
	}
	if _, err := database.PendingSubagentBatch(ctx, repo.db, "parent", live.ID); err == nil {
		t.Fatal("reconciliação por idade publicou falha")
	}
	live.Status = StatusSucceeded
	live.CompletedAt = &now
	if err := repo.Update(ctx, live); err != nil {
		t.Fatal(err)
	}
	rows, err := database.PendingSubagentBatch(ctx, repo.db, "parent", live.ID)
	if err != nil || len(rows) != 1 || rows[0].Status != StatusSucceeded {
		t.Fatalf("resultado do dono: %+v %v", rows, err)
	}
}

func TestManagerReconcileOrphansRespectsCutoff(t *testing.T) {
	repo, ctx := setupManagerTest(t)
	notifier := messaging.NewResponseNotifier()
	t.Cleanup(notifier.Stop)
	mgr := NewManager(ManagerConfig{Repo: repo, Notifier: notifier, Send: func(_ context.Context, p SendParams) (string, error) { return p.ConversationID, nil }})

	conv, err := database.CreateSubAgentConversationWithContext(ctx, "t", "parent")
	if err != nil {
		t.Fatalf("criar conv: %v", err)
	}
	run := &database.SubAgentRun{UserID: "user-a", ParentConversationID: "parent", ChildConversationID: conv.ID, Status: StatusRunning}
	if err := repo.Create(ctx, run); err != nil {
		t.Fatalf("criar run: %v", err)
	}

	// cutoff no passado: o run (criado agora) é POSTERIOR ao cutoff → não pode
	// ser reconciliado.
	n, err := mgr.ReconcileOrphans(ctx, time.Now().Add(-time.Hour))
	if err != nil {
		t.Fatalf("ReconcileOrphans: %v", err)
	}
	if n != 0 {
		t.Fatalf("nenhum run deveria ser reconciliado (criado após cutoff), veio %d", n)
	}
	got, err := repo.Get(ctx, run.ID)
	if err != nil {
		t.Fatalf("buscar run: %v", err)
	}
	if got.Status != StatusRunning {
		t.Fatalf("run criado após cutoff não deveria mudar de status; veio %q", got.Status)
	}
}

// TestManagerReconcileOrphansIsInstanceWide documenta o contrato DELIBERADAMENTE
// instance-wide (SECURITY: instance-wide): a reconciliação de startup roda sem
// ator de usuário e marca como failed os órfãos de TODOS os donos — deixar o run
// de outro usuário preso em running após um crash seria o bug.
func TestManagerReconcileOrphansIsInstanceWide(t *testing.T) {
	repo, ctxA := setupManagerTest(t)
	notifier := messaging.NewResponseNotifier()
	t.Cleanup(notifier.Stop)
	mgr := NewManager(ManagerConfig{Repo: repo, Notifier: notifier, Send: func(_ context.Context, p SendParams) (string, error) { return p.ConversationID, nil }})
	ctxB := database.WithUserID(context.Background(), "user-b")

	mkRunFor := func(userCtx context.Context, userID string) string {
		parentID := "parent"
		if userID == "user-b" {
			parentID = "parent-b"
		}
		conv, err := database.CreateSubAgentConversationWithContext(userCtx, "t", parentID)
		if err != nil {
			t.Fatalf("criar conv (%s): %v", userID, err)
		}
		run := &database.SubAgentRun{UserID: userID, ParentConversationID: parentID, ChildConversationID: conv.ID, Status: StatusRunning}
		if err := repo.Create(userCtx, run); err != nil {
			t.Fatalf("criar run (%s): %v", userID, err)
		}
		return run.ID
	}
	runA := mkRunFor(ctxA, "user-a")
	runB := mkRunFor(ctxB, "user-b")

	// Reconciliação instance-wide (não filtra por usuário) deve atingir ambos.
	n, err := mgr.ReconcileOrphans(ctxA, time.Now().Add(time.Hour))
	if err != nil {
		t.Fatalf("ReconcileOrphans: %v", err)
	}
	if n != 2 {
		t.Fatalf("esperava 2 runs reconciliados (de 2 usuários), veio %d", n)
	}

	gotA, err := repo.Get(ctxA, runA)
	if err != nil {
		t.Fatalf("buscar run A: %v", err)
	}
	gotB, err := repo.Get(ctxB, runB)
	if err != nil {
		t.Fatalf("buscar run B: %v", err)
	}
	if gotA.Status != StatusFailed || gotB.Status != StatusFailed {
		t.Fatalf("ambos os órfãos deveriam virar failed (instance-wide); A=%q B=%q", gotA.Status, gotB.Status)
	}
}

// TestManagerReconcileOrphansUnconfiguredFails garante que, sem repo/manager, a
// reconciliação falha explicitamente (não mascara wiring quebrado no startup).
func TestManagerReconcileOrphansUnconfiguredFails(t *testing.T) {
	var nilMgr *Manager
	if _, err := nilMgr.ReconcileOrphans(context.Background(), time.Now()); err == nil {
		t.Fatal("esperava erro com Manager nil")
	}
	mgr := &Manager{} // sem repo
	if _, err := mgr.ReconcileOrphans(context.Background(), time.Now()); err == nil {
		t.Fatal("esperava erro com repo não configurado")
	}
}

// TestManagerReconcileOrphansNilClockDoesNotPanic garante que um
// Manager construído manualmente com repo setado mas SEM `now` (clock nil) não
// panica em ReconcileOrphans — o helper nowFn cai para time.Now.
func TestManagerReconcileOrphansNilClockDoesNotPanic(t *testing.T) {
	repo, ctx := setupManagerTest(t)
	// Manager manual: repo setado, demais campos zero (now == nil).
	mgr := &Manager{repo: repo}

	conv, err := database.CreateSubAgentConversationWithContext(ctx, "t", "parent")
	if err != nil {
		t.Fatalf("criar conv: %v", err)
	}
	run := &database.SubAgentRun{UserID: "user-a", ParentConversationID: "parent", ChildConversationID: conv.ID, Status: StatusRunning}
	if err := repo.Create(ctx, run); err != nil {
		t.Fatalf("criar run: %v", err)
	}

	// Não deve panicar mesmo com now nil; deve reconciliar o órfão.
	n, err := mgr.ReconcileOrphans(ctx, time.Now().Add(time.Hour))
	if err != nil {
		t.Fatalf("ReconcileOrphans com now nil: %v", err)
	}
	if n != 1 {
		t.Fatalf("esperava 1 run reconciliado, veio %d", n)
	}
	got, err := repo.Get(ctx, run.ID)
	if err != nil {
		t.Fatalf("buscar run: %v", err)
	}
	if got.Status != StatusFailed || got.CompletedAt == nil {
		t.Fatalf("órfão deveria virar failed com completed_at preenchido (time.Now); veio %#v", got)
	}
}

// TestManagerClearDoesNotWipeHistoryWhenConcurrencyRejects garante que um
// Clear=true NÃO apague histórico/resumo quando o run for rejeitado pelo fail-fast
// de concorrência: o clear (destrutivo) só roda APÓS a reserva da sub-conversa.
// Uma 2ª chamada concorrente com Clear=true deve falhar ANTES de limpar.
func TestManagerClearDoesNotWipeHistoryWhenConcurrencyRejects(t *testing.T) {
	repo, ctx := setupManagerTest(t)
	notifier := messaging.NewResponseNotifier()
	t.Cleanup(notifier.Stop)
	mgr := NewManager(ManagerConfig{
		Repo:     repo,
		Notifier: notifier,
		Delivery: &recordingDelivery{},
		// Nunca notifica → o 1º run fica ATIVO, mantendo a reserva da sub-conversa.
		Send: func(_ context.Context, p SendParams) (string, error) { return p.ConversationID, nil },
	})

	// 1º run em background: cria a sub-conversa e a mantém reservada (ativa).
	first, err := mgr.Run(ctx, RunParams{ParentConversationID: "parent-conv", Background: true, Prompt: "passo 1"})
	if err != nil {
		t.Fatalf("Run 1: %v", err)
	}

	// Semeia histórico e resumo na sub-conversa.
	msg := &database.ChatMessage{ConversationID: first.ConversationID, Role: "user", Content: "preservar"}
	if err := database.DB().WithContext(ctx).Create(msg).Error; err != nil {
		t.Fatalf("criar mensagem: %v", err)
	}
	if err := database.UpdateConversationSummaryWithContext(ctx, first.ConversationID, "resumo a preservar", msg.ID); err != nil {
		t.Fatalf("set summary: %v", err)
	}

	// 2ª chamada concorrente com Clear=true: deve falhar no fail-fast (run ativo)
	// e NÃO limpar histórico/resumo (o clear só roda após a reserva).
	if _, err := mgr.Run(ctx, RunParams{ParentConversationID: "parent-conv", ConversationID: first.ConversationID, Clear: true, Prompt: "novo"}); err == nil {
		t.Fatal("2ª chamada concorrente com Clear deveria falhar no fail-fast de concorrência")
	}

	// Histórico e resumo devem permanecer INTACTOS (clear não rodou).
	var count int64
	if err := database.DB().WithContext(ctx).Model(&database.ChatMessage{}).Where("conversation_id = ? AND content = ?", first.ConversationID, "preservar").Count(&count).Error; err != nil {
		t.Fatalf("contar mensagens: %v", err)
	}
	if count != 1 {
		t.Fatalf("clear NÃO deveria ter rodado (run rejeitado); esperado 1 mensagem preservada, veio %d", count)
	}
	summary, _, err := database.GetConversationSummaryWithContext(ctx, first.ConversationID)
	if err != nil {
		t.Fatalf("get summary: %v", err)
	}
	if summary != "resumo a preservar" {
		t.Fatalf("resumo deveria permanecer intacto; veio %q", summary)
	}

	// Encerra o run ativo para não vazar a goroutine de background.
	if _, err := mgr.Cancel(ctx, first.ConversationID, first.RunID); err != nil {
		t.Fatalf("Cancel: %v", err)
	}
}

// TestManagerClearWithoutConversationIDFails garante o contrato do AEP-0068
// (defense-in-depth no Manager, consistente com a tool): Clear=true SEM
// conversation_id falha — NÃO cria uma sub-conversa nova ignorando o reset.
func TestManagerClearWithoutConversationIDFails(t *testing.T) {
	repo, ctx := setupManagerTest(t)
	notifier := messaging.NewResponseNotifier()
	t.Cleanup(notifier.Stop)
	sendCalled := false
	mgr := NewManager(ManagerConfig{Repo: repo, Notifier: notifier, Send: func(_ context.Context, p SendParams) (string, error) {
		sendCalled = true
		return p.ConversationID, nil
	}})

	if _, err := mgr.Run(ctx, RunParams{ParentConversationID: "parent-conv", Clear: true, Prompt: "x"}); err == nil {
		t.Fatal("clear sem conversation_id deveria falhar (clear é reset de sub-conversa existente)")
	}
	if sendCalled {
		t.Fatal("não deveria enviar nada quando a validação de clear falha")
	}
	// Nenhuma sub-conversa nova pode ter sido criada.
	var count int64
	if err := database.DB().WithContext(ctx).Model(&database.Conversation{}).Where("kind = ?", database.ConversationKindSubagent).Count(&count).Error; err != nil {
		t.Fatalf("contar sub-conversas: %v", err)
	}
	if count != 0 {
		t.Fatalf("clear sem conversation_id NÃO deveria criar sub-conversa; criou %d", count)
	}
}

// TestManagerClearNotAppliedWhenRunCreateFails garante que o clear
// destrutivo só roda APÓS o run ser persistido: se o Create falhar, o histórico/
// resumo da sub-conversa permanece INTACTO (sem perda de dados sem run registrado).
func TestManagerClearNotAppliedWhenRunCreateFails(t *testing.T) {
	repo, ctx := setupManagerTest(t)
	notifier := messaging.NewResponseNotifier()
	t.Cleanup(notifier.Stop)

	// Sub-conversa existente com histórico + resumo a preservar.
	conv, err := database.CreateSubAgentConversationWithContext(ctx, "t", "parent-conv")
	if err != nil {
		t.Fatalf("criar conv: %v", err)
	}
	msg := &database.ChatMessage{ConversationID: conv.ID, Role: "user", Content: "preservar"}
	if err := database.DB().WithContext(ctx).Create(msg).Error; err != nil {
		t.Fatalf("criar mensagem: %v", err)
	}
	if err := database.UpdateConversationSummaryWithContext(ctx, conv.ID, "resumo a preservar", msg.ID); err != nil {
		t.Fatalf("set summary: %v", err)
	}

	sendCalled := false
	mgr := NewManager(ManagerConfig{
		Repo:     &createFailRepo{Repository: repo},
		Notifier: notifier,
		Send:     func(_ context.Context, p SendParams) (string, error) { sendCalled = true; return p.ConversationID, nil },
	})

	if _, err := mgr.Run(ctx, RunParams{ParentConversationID: "parent-conv", ConversationID: conv.ID, Clear: true, Prompt: "novo"}); err == nil {
		t.Fatal("Run deveria falhar quando o Create do run falha")
	}
	if sendCalled {
		t.Fatal("não deveria enviar quando o Create falha")
	}

	// Histórico e resumo INTACTOS: o clear roda só APÓS o Create (que falhou).
	var count int64
	if err := database.DB().WithContext(ctx).Model(&database.ChatMessage{}).Where("conversation_id = ? AND content = ?", conv.ID, "preservar").Count(&count).Error; err != nil {
		t.Fatalf("contar mensagens: %v", err)
	}
	if count != 1 {
		t.Fatalf("clear NÃO deveria ter rodado (Create falhou); esperado 1 mensagem, veio %d", count)
	}
	summary, _, err := database.GetConversationSummaryWithContext(ctx, conv.ID)
	if err != nil {
		t.Fatalf("get summary: %v", err)
	}
	if summary != "resumo a preservar" {
		t.Fatalf("resumo deveria permanecer intacto; veio %q", summary)
	}
}

// TestNextTurnIndexErrors garante que o cálculo do turn_index trate "nenhum run
// anterior" (ErrRecordNotFound) como turno 0 e PROPAGUE qualquer outro erro de DB
// (não mascara falha transitória virando 0 silencioso).
func TestNextTurnIndexErrors(t *testing.T) {
	repo, ctx := setupManagerTest(t)
	notifier := messaging.NewResponseNotifier()
	t.Cleanup(notifier.Stop)
	mgr := NewManager(ManagerConfig{Repo: repo, Notifier: notifier})

	// (a) sub-conversa com run anterior (turn_index 3) → próximo é 4.
	conv, err := database.CreateSubAgentConversationWithContext(ctx, "t", "parent-conv")
	if err != nil {
		t.Fatalf("criar conv: %v", err)
	}
	prev := &database.SubAgentRun{UserID: "user-a", ParentConversationID: "parent-conv", ChildConversationID: conv.ID, Status: StatusSucceeded, TurnIndex: 3}
	if err := repo.Create(ctx, prev); err != nil {
		t.Fatalf("criar run anterior: %v", err)
	}
	if ti, err := mgr.nextTurnIndex(ctx, conv.ID, false); err != nil || ti != 4 {
		t.Fatalf("turn_index esperado 4 sem erro; veio %d, err=%v", ti, err)
	}

	// (b) sub-conversa SEM run anterior (ErrRecordNotFound) → 0, sem erro.
	empty, err := database.CreateSubAgentConversationWithContext(ctx, "t2", "parent-conv")
	if err != nil {
		t.Fatalf("criar conv vazia: %v", err)
	}
	if ti, err := mgr.nextTurnIndex(ctx, empty.ID, false); err != nil || ti != 0 {
		t.Fatalf("turn_index esperado 0 sem erro para sub-conversa sem run; veio %d, err=%v", ti, err)
	}

	// (c) erro transitório de DB (não-NotFound) → PROPAGA (não vira 0 silencioso).
	failMgr := NewManager(ManagerConfig{Repo: &latestErrRepo{Repository: repo}, Notifier: notifier})
	if _, err := failMgr.nextTurnIndex(ctx, conv.ID, false); err == nil {
		t.Fatal("erro transitório de GetLatestByChildConversation deveria propagar, não virar turn_index 0")
	}
}

// TestManagerCancelAfterCompletionIsNoOp garante que, após a conclusão de um run
// em background, um Cancel posterior seja no-op (cancelled:false + status
// terminal real) e NÃO cancele o streaming já concluído (corrida — AEP-0068:
// cancel após término é no-op). Fluxo real: o callback do notifier marca
// terminalStatus e publica em `done`; a remoção de `active` ocorre depois, em
// unregisterActive, após o finish persistir o terminal.
func TestManagerCancelAfterCompletionIsNoOp(t *testing.T) {
	repo, ctx := setupManagerTest(t)
	notifier := messaging.NewResponseNotifier()
	t.Cleanup(notifier.Stop)

	var mu sync.Mutex
	cancelStreamCalls := 0
	mgr := NewManager(ManagerConfig{
		Repo:         repo,
		Notifier:     notifier,
		Delivery:     &recordingDelivery{},
		CancelStream: func(string, string) { mu.Lock(); cancelStreamCalls++; mu.Unlock() },
		// Não notifica automaticamente: controlamos a conclusão no teste.
		Send: func(_ context.Context, p SendParams) (string, error) { return p.ConversationID, nil },
	})

	res, err := mgr.Run(ctx, RunParams{Prompt: "bg", Background: true, ParentConversationID: "parent-conv"})
	if err != nil {
		t.Fatalf("Run bg: %v", err)
	}

	// Entrega a conclusão: o callback marca terminalStatus e publica em `done`.
	notifier.Notify(res.ConversationID, "resultado", "msg-1")

	// Aguarda o run sair de `active` — o que ocorre em unregisterActive, após o
	// finish persistir (o callback do notifier roda em goroutine).
	deadline := time.Now().Add(2 * time.Second)
	for mgr.lookupActive(res.RunID) != nil {
		if time.Now().After(deadline) {
			t.Fatal("run não saiu de active após a conclusão")
		}
		time.Sleep(5 * time.Millisecond)
	}

	// E persistir como succeeded, para asserir o status terminal real no no-op.
	deadline = time.Now().Add(2 * time.Second)
	for {
		run, _ := repo.Get(ctx, res.RunID)
		if run != nil && run.Status == StatusSucceeded {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("run não chegou a succeeded")
		}
		time.Sleep(5 * time.Millisecond)
	}

	cr, err := mgr.Cancel(ctx, res.ConversationID, res.RunID)
	if err != nil {
		t.Fatalf("Cancel: %v", err)
	}
	if cr.Cancelled {
		t.Fatalf("cancel após conclusão deveria ser no-op (cancelled=false); veio %#v", cr)
	}
	if cr.Status != StatusSucceeded {
		t.Fatalf("status terminal real esperado succeeded; veio %q", cr.Status)
	}
	mu.Lock()
	calls := cancelStreamCalls
	mu.Unlock()
	if calls != 0 {
		t.Fatalf("CancelStream não deveria ser chamado após a conclusão; chamadas=%d", calls)
	}
}

// blockingTerminalUpdateRepo bloqueia a persistência do status TERMINAL (a do
// finish, identificada por CompletedAt != nil) até ser liberado, dando
// determinismo à janela "conclusão entregue mas finish ainda não persistiu".
type blockingTerminalUpdateRepo struct {
	Repository
	entered chan struct{}
	release chan struct{}
	once    sync.Once
}

func (r *blockingTerminalUpdateRepo) Update(ctx context.Context, run *database.SubAgentRun) error {
	if run != nil && run.CompletedAt != nil {
		r.once.Do(func() { close(r.entered) })
		<-r.release
	}
	return r.Repository.Update(ctx, run)
}

// TestManagerCancelDuringCompletionWindowReturnsTerminal cobre a janela entre a
// entrega da conclusão (o callback marca terminalStatus e o run AINDA está em
// `active`) e a persistência do terminal pelo finish: Cancel deve retornar no-op
// (cancelled:false) com o status TERMINAL real (succeeded), NUNCA running.
func TestManagerCancelDuringCompletionWindowReturnsTerminal(t *testing.T) {
	repo, ctx := setupManagerTest(t)
	blocking := &blockingTerminalUpdateRepo{
		Repository: repo,
		entered:    make(chan struct{}),
		release:    make(chan struct{}),
	}
	notifier := messaging.NewResponseNotifier()
	t.Cleanup(notifier.Stop)

	var mu sync.Mutex
	cancelStreamCalls := 0
	mgr := NewManager(ManagerConfig{
		Repo:         blocking,
		Notifier:     notifier,
		Delivery:     &recordingDelivery{},
		CancelStream: func(string, string) { mu.Lock(); cancelStreamCalls++; mu.Unlock() },
		Send:         func(_ context.Context, p SendParams) (string, error) { return p.ConversationID, nil },
	})

	res, err := mgr.Run(ctx, RunParams{Prompt: "bg", Background: true, ParentConversationID: "parent-conv"})
	if err != nil {
		t.Fatalf("Run bg: %v", err)
	}

	// Entrega a conclusão: o callback marca terminalStatus=succeeded e publica done.
	notifier.Notify(res.ConversationID, "resultado", "msg-1")

	// Aguarda o finish ENTRAR no persist do terminal (bloqueado): estamos na janela.
	select {
	case <-blocking.entered:
	case <-time.After(2 * time.Second):
		t.Fatal("finish não entrou no persist do terminal")
	}
	// Garante liberação do finish mesmo se a asserção falhar (LIFO: roda antes do Stop).
	t.Cleanup(func() { close(blocking.release) })

	// Na janela: run ainda em `active`, DB ainda NÃO terminal. Cancel deve ser
	// no-op com o status terminal real (succeeded), nunca running.
	cr, err := mgr.Cancel(ctx, res.ConversationID, res.RunID)
	if err != nil {
		t.Fatalf("Cancel: %v", err)
	}
	if cr.Cancelled {
		t.Fatalf("cancel na janela de conclusão deveria ser no-op (cancelled=false); veio %#v", cr)
	}
	if cr.Status != StatusSucceeded {
		t.Fatalf("status terminal real esperado succeeded (NUNCA running); veio %q", cr.Status)
	}
	mu.Lock()
	calls := cancelStreamCalls
	mu.Unlock()
	if calls != 0 {
		t.Fatalf("CancelStream não deveria ser chamado na janela de conclusão; chamadas=%d", calls)
	}
}

// TestManagerCancelDuringSendErrorWindowReturnsTerminal cobre a MESMA janela do
// teste de conclusão, mas no CAMINHO DE ERRO de send: o run marca o terminal
// (failed) em memória (markCompleting) e o finish bloqueia ao persistir. Um
// Cancel concorrente na janela deve ser no-op (cancelled:false) com o status
// terminal real (failed), NUNCA running. Garante que o caminho de erro segue a
// ordem markCompleting → finish → unregisterActive.
func TestManagerCancelDuringSendErrorWindowReturnsTerminal(t *testing.T) {
	repo, ctx := setupManagerTest(t)
	blocking := &blockingTerminalUpdateRepo{
		Repository: repo,
		entered:    make(chan struct{}),
		release:    make(chan struct{}),
	}
	notifier := messaging.NewResponseNotifier()
	t.Cleanup(notifier.Stop)

	var mu sync.Mutex
	cancelStreamCalls := 0
	convCh := make(chan string, 1)
	mgr := NewManager(ManagerConfig{
		Repo:         blocking,
		Notifier:     notifier,
		Delivery:     &recordingDelivery{},
		CancelStream: func(string, string) { mu.Lock(); cancelStreamCalls++; mu.Unlock() },
		// Send falha com erro comum (não derivado do ctx) → desfecho failed.
		Send: func(_ context.Context, p SendParams) (string, error) {
			convCh <- p.ConversationID
			return "", fmt.Errorf("falha de envio")
		},
	})

	// O caminho de erro de send é síncrono (antes do branch background): Run
	// bloqueia no finish (persist do terminal). Rodamos em goroutine.
	runDone := make(chan RunResult, 1)
	go func() {
		res, _ := mgr.Run(ctx, RunParams{Prompt: "x", ParentConversationID: "parent-conv"})
		runDone <- res
	}()

	childConvID := <-convCh

	// Aguarda o finish ENTRAR no persist do terminal (bloqueado): estamos na janela.
	select {
	case <-blocking.entered:
	case <-time.After(2 * time.Second):
		t.Fatal("finish não entrou no persist do terminal")
	}
	// Garante liberação do finish mesmo se a asserção falhar (LIFO: roda antes do Stop).
	t.Cleanup(func() { close(blocking.release) })

	// Na janela: run ainda em `active`, DB ainda NÃO terminal. Cancel (resolvido
	// pela sub-conversa) deve ser no-op com o status terminal real (failed).
	cr, err := mgr.Cancel(ctx, childConvID, "")
	if err != nil {
		t.Fatalf("Cancel: %v", err)
	}
	if cr.Cancelled {
		t.Fatalf("cancel na janela de erro deveria ser no-op (cancelled=false); veio %#v", cr)
	}
	if cr.Status != StatusFailed {
		t.Fatalf("status terminal real esperado failed (NUNCA running); veio %q", cr.Status)
	}
	mu.Lock()
	calls := cancelStreamCalls
	mu.Unlock()
	if calls != 0 {
		t.Fatalf("CancelStream não deveria ser chamado na janela de erro; chamadas=%d", calls)
	}
}

// TestManagerCancelDuringBackgroundTimeoutWindowReturnsTerminal cobre a janela
// do caminho BACKGROUND quando o wait retorna por timeout (sem callback): o
// finalize marca terminalStatus=timed_out e bloqueia no persist. Um Cancel na
// janela deve ser no-op (cancelled:false) com o status terminal real (timed_out),
// NUNCA running, e sem chamar CancelStream.
func TestManagerCancelDuringBackgroundTimeoutWindowReturnsTerminal(t *testing.T) {
	repo, ctx := setupManagerTest(t)
	blocking := &blockingTerminalUpdateRepo{
		Repository: repo,
		entered:    make(chan struct{}),
		release:    make(chan struct{}),
	}
	notifier := messaging.NewResponseNotifier()
	t.Cleanup(notifier.Stop)

	var mu sync.Mutex
	cancelStreamCalls := 0
	mgr := NewManager(ManagerConfig{
		Repo:         blocking,
		Notifier:     notifier,
		Delivery:     &recordingDelivery{},
		CancelStream: func(string, string) { mu.Lock(); cancelStreamCalls++; mu.Unlock() },
		// Não notifica: o run expira por timeout.
		Send: func(_ context.Context, p SendParams) (string, error) { return p.ConversationID, nil },
	})

	// Timeout curto: o wait do background retorna timed_out e chama finalize, que
	// bloqueia no persist do terminal → janela determinística.
	res, err := mgr.Run(ctx, RunParams{Prompt: "bg", Background: true, Timeout: 15 * time.Millisecond, ParentConversationID: "parent-conv"})
	if err != nil {
		t.Fatalf("Run bg: %v", err)
	}

	select {
	case <-blocking.entered:
	case <-time.After(2 * time.Second):
		t.Fatal("finish não entrou no persist do terminal (timeout não disparou?)")
	}
	t.Cleanup(func() { close(blocking.release) })

	cr, err := mgr.Cancel(ctx, res.ConversationID, res.RunID)
	if err != nil {
		t.Fatalf("Cancel: %v", err)
	}
	if cr.Cancelled {
		t.Fatalf("cancel na janela de timeout (bg) deveria ser no-op; veio %#v", cr)
	}
	if cr.Status != StatusTimedOut {
		t.Fatalf("status terminal real esperado timed_out (NUNCA running); veio %q", cr.Status)
	}
	mu.Lock()
	calls := cancelStreamCalls
	mu.Unlock()
	if calls != 0 {
		t.Fatalf("CancelStream não deveria ser chamado na janela de timeout; chamadas=%d", calls)
	}
}

// TestManagerCancelDuringSyncTimeoutWindowReturnsTerminal cobre a MESMA janela no
// caminho SÍNCRONO: o Run síncrono bloqueia no finalize ao persistir o terminal
// (timed_out). Como o Run síncrono bloqueia o chamador, roda em goroutine; o
// Cancel concorrente na janela deve ser no-op com timed_out (nunca running).
func TestManagerCancelDuringSyncTimeoutWindowReturnsTerminal(t *testing.T) {
	repo, ctx := setupManagerTest(t)
	blocking := &blockingTerminalUpdateRepo{
		Repository: repo,
		entered:    make(chan struct{}),
		release:    make(chan struct{}),
	}
	notifier := messaging.NewResponseNotifier()
	t.Cleanup(notifier.Stop)

	var mu sync.Mutex
	cancelStreamCalls := 0
	convCh := make(chan string, 1)
	mgr := NewManager(ManagerConfig{
		Repo:         blocking,
		Notifier:     notifier,
		Delivery:     &recordingDelivery{},
		CancelStream: func(string, string) { mu.Lock(); cancelStreamCalls++; mu.Unlock() },
		Send: func(_ context.Context, p SendParams) (string, error) {
			convCh <- p.ConversationID
			return p.ConversationID, nil
		},
	})

	go func() {
		_, _ = mgr.Run(ctx, RunParams{Prompt: "x", Timeout: 15 * time.Millisecond, ParentConversationID: "parent-conv"})
	}()

	childConvID := <-convCh

	select {
	case <-blocking.entered:
	case <-time.After(2 * time.Second):
		t.Fatal("finish não entrou no persist do terminal (timeout síncrono não disparou?)")
	}
	t.Cleanup(func() { close(blocking.release) })

	cr, err := mgr.Cancel(ctx, childConvID, "")
	if err != nil {
		t.Fatalf("Cancel: %v", err)
	}
	if cr.Cancelled {
		t.Fatalf("cancel na janela de timeout (sync) deveria ser no-op; veio %#v", cr)
	}
	if cr.Status != StatusTimedOut {
		t.Fatalf("status terminal real esperado timed_out (NUNCA running); veio %q", cr.Status)
	}
	mu.Lock()
	calls := cancelStreamCalls
	mu.Unlock()
	if calls != 0 {
		t.Fatalf("CancelStream não deveria ser chamado na janela de timeout síncrono; chamadas=%d", calls)
	}
}

// TestManagerSecondCancelAfterEffectiveCancelIsNoOp garante que, após um Cancel
// EFETIVO (cancelled:true), um segundo Cancel concorrente na janela até o finalize
// persistir seja no-op (cancelled:false) com o status terminal cancelled, e que o
// streaming seja interrompido UMA única vez (CancelStream chamado 1x). Reusa o
// blockingTerminalUpdateRepo para segurar o finalize na janela.
func TestManagerSecondCancelAfterEffectiveCancelIsNoOp(t *testing.T) {
	repo, ctx := setupManagerTest(t)
	blocking := &blockingTerminalUpdateRepo{
		Repository: repo,
		entered:    make(chan struct{}),
		release:    make(chan struct{}),
	}
	notifier := messaging.NewResponseNotifier()
	t.Cleanup(notifier.Stop)

	var mu sync.Mutex
	cancelStreamCalls := 0
	mgr := NewManager(ManagerConfig{
		Repo:         blocking,
		Notifier:     notifier,
		Delivery:     &recordingDelivery{},
		CancelStream: func(string, string) { mu.Lock(); cancelStreamCalls++; mu.Unlock() },
		// Não notifica e timeout longo: o run fica GENUINAMENTE ativo até o Cancel.
		Send: func(_ context.Context, p SendParams) (string, error) { return p.ConversationID, nil },
	})

	res, err := mgr.Run(ctx, RunParams{Prompt: "bg", Background: true, Timeout: time.Hour, ParentConversationID: "parent-conv"})
	if err != nil {
		t.Fatalf("Run bg: %v", err)
	}

	// 1º Cancel: run genuinamente ativo → efetivo (cancelled:true), CancelStream 1x.
	cr1, err := mgr.Cancel(ctx, res.ConversationID, res.RunID)
	if err != nil {
		t.Fatalf("Cancel 1: %v", err)
	}
	if !cr1.Cancelled || cr1.Status != StatusCancelled {
		t.Fatalf("1º cancel deveria ser efetivo (cancelled:true, cancelled); veio %#v", cr1)
	}

	// O ar.cancel() acorda o waiter, que chama finalize → finish (terminal) e
	// BLOQUEIA no persist: estamos na janela com terminalStatus=cancelled.
	select {
	case <-blocking.entered:
	case <-time.After(2 * time.Second):
		t.Fatal("finalize não entrou no persist do terminal após o cancel efetivo")
	}
	t.Cleanup(func() { close(blocking.release) })

	// 2º Cancel na janela: deve ser no-op com o status terminal cancelled.
	cr2, err := mgr.Cancel(ctx, res.ConversationID, res.RunID)
	if err != nil {
		t.Fatalf("Cancel 2: %v", err)
	}
	if cr2.Cancelled {
		t.Fatalf("2º cancel deveria ser no-op (cancelled:false); veio %#v", cr2)
	}
	if cr2.Status != StatusCancelled {
		t.Fatalf("2º cancel deveria devolver o terminal real cancelled; veio %q", cr2.Status)
	}

	mu.Lock()
	calls := cancelStreamCalls
	mu.Unlock()
	if calls != 1 {
		t.Fatalf("CancelStream deveria ser chamado exatamente 1x (cancela uma única vez); chamadas=%d", calls)
	}
}

// TestManagerBackgroundCallbackTTLAlignsToTimeout garante que o callback de
// conclusão de um run em BACKGROUND é registrado no ResponseNotifier com um TTL
// alinhado ao timeout efetivo do run (bem além do TTL padrão de 5min). Sem isso,
// um run background longo perderia a conclusão (callback expirado aos 5min) e
// viraria timed_out. Também valida que o callback é REMOVIDO no caminho terminal
// (Notify) e no cancel — sem leak.
func TestManagerBackgroundCallbackTTLAlignsToTimeout(t *testing.T) {
	repo, ctx := setupManagerTest(t)
	notifier := messaging.NewResponseNotifier()
	t.Cleanup(notifier.Stop)
	mgr := NewManager(ManagerConfig{
		Repo:     repo,
		Notifier: notifier,
		Delivery: &recordingDelivery{},
		// Não notifica automaticamente: controlamos a conclusão no teste.
		Send: func(_ context.Context, p SendParams) (string, error) { return p.ConversationID, nil },
	})

	// Timeout explícito de 30min: o TTL do callback deve ficar bem acima dos 5min
	// padrão (timeout + margem), provando que um run longo não expira o callback.
	res, err := mgr.Run(ctx, RunParams{Prompt: "bg", Background: true, Timeout: 30 * time.Minute, ParentConversationID: "parent-conv"})
	if err != nil {
		t.Fatalf("Run bg: %v", err)
	}

	exp, ok := notifier.PendingExpiry(res.ConversationID)
	if !ok {
		t.Fatal("callback do sub-agente deveria estar registrado")
	}
	if remaining := time.Until(exp); remaining <= 6*time.Minute {
		t.Fatalf("TTL do callback deveria exceder o padrão de 5min (alinhado ao timeout do run); restante=%s", remaining)
	}

	// Caminho terminal (conclusão por Notify): o callback é consumido e removido.
	notifier.Notify(res.ConversationID, "ok", "msg-1")
	deadline := time.Now().Add(2 * time.Second)
	for notifier.PendingCount() != 0 {
		if time.Now().After(deadline) {
			t.Fatalf("callback não foi removido após a conclusão (leak); pending=%d", notifier.PendingCount())
		}
		time.Sleep(time.Millisecond)
	}
}

// TestManagerBackgroundCancelRemovesCallback garante que o cancel de um run em
// background remove o callback do notifier (sem leak), além de concluir cancelled.
func TestManagerBackgroundCancelRemovesCallback(t *testing.T) {
	repo, ctx := setupManagerTest(t)
	notifier := messaging.NewResponseNotifier()
	t.Cleanup(notifier.Stop)
	mgr := NewManager(ManagerConfig{
		Repo:     repo,
		Notifier: notifier,
		Delivery: &recordingDelivery{},
		Send:     func(_ context.Context, p SendParams) (string, error) { return p.ConversationID, nil },
	})

	res, err := mgr.Run(ctx, RunParams{Prompt: "bg", Background: true, Timeout: time.Hour, ParentConversationID: "parent-conv"})
	if err != nil {
		t.Fatalf("Run bg: %v", err)
	}
	if notifier.PendingCount() != 1 {
		t.Fatalf("callback deveria estar pendente antes do cancel; pending=%d", notifier.PendingCount())
	}

	cr, err := mgr.Cancel(ctx, res.ConversationID, res.RunID)
	if err != nil {
		t.Fatalf("Cancel: %v", err)
	}
	if !cr.Cancelled {
		t.Fatalf("cancel de run ativo deveria ser efetivo; veio %#v", cr)
	}

	deadline := time.Now().Add(2 * time.Second)
	for notifier.PendingCount() != 0 {
		if time.Now().After(deadline) {
			t.Fatalf("callback não foi removido após o cancel (leak); pending=%d", notifier.PendingCount())
		}
		time.Sleep(time.Millisecond)
	}
}

// TestManagerRunCancelsSendOnTimeout garante que, ao concluir por timeout, o
// ctx passado ao pipeline de envio (que dispara o agentic loop da sub-conversa
// em background) é efetivamente cancelado — interrompendo trabalho/custo após o
// desfecho — SEM depender do cancelamento do ctx-pai.
func TestManagerRunCancelsSendOnTimeout(t *testing.T) {
	repo, ctx := setupManagerTest(t)
	notifier := messaging.NewResponseNotifier()
	t.Cleanup(notifier.Stop)

	var sendCtx context.Context
	mgr := NewManager(ManagerConfig{
		Repo:     repo,
		Notifier: notifier,
		// Captura o ctx do envio e retorna sem notificar → estoura timeout.
		// (O loop real rodaria em background sob um filho deste ctx.)
		Send: func(c context.Context, p SendParams) (string, error) {
			sendCtx = c
			return p.ConversationID, nil
		},
	})

	res, err := mgr.Run(ctx, RunParams{Prompt: "faça X", Timeout: 20 * time.Millisecond})
	if err != nil {
		t.Fatalf("Run erro inesperado: %v", err)
	}
	if res.Status != StatusTimedOut {
		t.Fatalf("status esperado timed_out, veio %q", res.Status)
	}
	if sendCtx == nil {
		t.Fatal("send não foi chamado")
	}
	if sendCtx.Err() == nil {
		t.Fatal("sendCtx deveria ter sido cancelado após o timeout (loop em background não interrompido)")
	}
	if ctx.Err() != nil {
		t.Fatalf("ctx-pai não deveria ser cancelado pelo desfecho do run: %v", ctx.Err())
	}
}

// TestManagerRunCancelsSendOnCtxCancel garante que um cancelamento do ctx (ex.:
// usuário cancela a tool) conclui cancelled E cancela o ctx do envio (escopado
// ao run), interrompendo o loop da sub-conversa.
func TestManagerRunCancelsSendOnCtxCancel(t *testing.T) {
	repo, base := setupManagerTest(t)
	notifier := messaging.NewResponseNotifier()
	t.Cleanup(notifier.Stop)

	cctx, cancel := context.WithCancel(base)
	defer cancel()
	var sendCtx context.Context
	mgr := NewManager(ManagerConfig{
		Repo:     repo,
		Notifier: notifier,
		Send: func(c context.Context, p SendParams) (string, error) {
			sendCtx = c
			cancel() // simula cancelamento depois que o envio iniciou o loop
			return p.ConversationID, nil
		},
	})

	res, err := mgr.Run(cctx, RunParams{Prompt: "faça X", Timeout: time.Hour})
	if err != nil {
		t.Fatalf("Run erro inesperado: %v", err)
	}
	if res.Status != StatusCancelled {
		t.Fatalf("status esperado cancelled, veio %q", res.Status)
	}
	if sendCtx == nil || sendCtx.Err() == nil {
		t.Fatal("sendCtx deveria ter sido cancelado")
	}
}

// TestManagerRunBackgroundCancelsSendOnTimeout garante que, no modo background,
// o ctx do envio (desacoplado do pai via WithoutCancel para o run sobreviver ao
// turno-pai) é cancelado quando a espera em background estoura o timeout —
// interrompendo o loop daquele run sem cancelar o ctx-pai.
func TestManagerRunBackgroundCancelsSendOnTimeout(t *testing.T) {
	repo, ctx := setupManagerTest(t)
	notifier := messaging.NewResponseNotifier()
	t.Cleanup(notifier.Stop)

	sendCtxCh := make(chan context.Context, 1)
	mgr := NewManager(ManagerConfig{
		Repo:     repo,
		Notifier: notifier,
		Delivery: &recordingDelivery{},
		Send: func(c context.Context, p SendParams) (string, error) {
			sendCtxCh <- c
			return p.ConversationID, nil // nunca notifica → timeout no background
		},
	})

	res, err := mgr.Run(ctx, RunParams{
		ParentConversationID: "parent-conv",
		Prompt:               "trabalho longo",
		Background:           true,
		Timeout:              20 * time.Millisecond,
	})
	if err != nil {
		t.Fatalf("Run bg erro: %v", err)
	}
	if res.Status != StatusRunning {
		t.Fatalf("status imediato esperado running, veio %q", res.Status)
	}

	var sendCtx context.Context
	select {
	case sendCtx = <-sendCtxCh:
	case <-time.After(2 * time.Second):
		t.Fatal("send não foi chamado")
	}

	// Após o timeout do background, o sendCtx (detached do pai) deve ser cancelado.
	deadline := time.Now().Add(2 * time.Second)
	for sendCtx.Err() == nil {
		if time.Now().After(deadline) {
			t.Fatal("sendCtx do run em background deveria ter sido cancelado após o timeout")
		}
		time.Sleep(5 * time.Millisecond)
	}
	if ctx.Err() != nil {
		t.Fatalf("ctx-pai não deveria ser cancelado pelo desfecho do run: %v", ctx.Err())
	}
}

// TestResolveTimeoutByMode prova a separação de semântica de timeout por modo
// (determinístico, sem depender de 5min/1h reais): explícito é respeitado em
// ambos os modos; sem timeout, síncrono usa DefaultSyncTimeout e background usa
// DefaultBackgroundTimeout (nunca o default síncrono).
func TestResolveTimeoutByMode(t *testing.T) {
	if got := resolveTimeout(0, false); got != DefaultSyncTimeout {
		t.Fatalf("síncrono sem timeout: esperava DefaultSyncTimeout (%v), veio %v", DefaultSyncTimeout, got)
	}
	if got := resolveTimeout(0, true); got != DefaultBackgroundTimeout {
		t.Fatalf("background sem timeout: esperava DefaultBackgroundTimeout (%v), veio %v", DefaultBackgroundTimeout, got)
	}
	if got := resolveTimeout(0, true); got == DefaultSyncTimeout {
		t.Fatal("background sem timeout NÃO deve usar DefaultSyncTimeout")
	}
	explicit := 50 * time.Millisecond
	if got := resolveTimeout(explicit, false); got != explicit {
		t.Fatalf("síncrono com timeout explícito: esperava %v, veio %v", explicit, got)
	}
	if got := resolveTimeout(explicit, true); got != explicit {
		t.Fatalf("background com timeout explícito: esperava %v, veio %v", explicit, got)
	}
}

// TestManagerRunBackgroundNoTimeoutDoesNotUseSyncDefault garante, em nível de
// comportamento, que um run background SEM Timeout não expira por causa do
// default síncrono: com Send que nunca notifica, o run permanece ativo (não vira
// timed_out) e só termina por cancelamento explícito. Cancela ao fim para não
// vazar a goroutine de backstop longo.
func TestManagerRunBackgroundNoTimeoutDoesNotUseSyncDefault(t *testing.T) {
	repo, ctx := setupManagerTest(t)
	notifier := messaging.NewResponseNotifier()
	t.Cleanup(notifier.Stop)
	mgr := NewManager(ManagerConfig{
		Repo:     repo,
		Notifier: notifier,
		Delivery: &recordingDelivery{},
		// Nunca notifica: sem timeout síncrono, o run fica ativo (backstop longo).
		Send: func(_ context.Context, p SendParams) (string, error) { return p.ConversationID, nil },
	})

	res, err := mgr.Run(ctx, RunParams{
		ParentConversationID: "parent-conv",
		Prompt:               "trabalho de fundo",
		Background:           true, // sem Timeout: usa DefaultBackgroundTimeout, não o síncrono
	})
	if err != nil {
		t.Fatalf("Run bg erro: %v", err)
	}
	if res.Status != StatusRunning {
		t.Fatalf("status imediato esperado running, veio %q", res.Status)
	}

	// Janela de observação: o run NÃO pode virar timed_out (não usou default síncrono).
	deadline := time.Now().Add(200 * time.Millisecond)
	for time.Now().Before(deadline) {
		got, err := repo.Get(ctx, res.RunID)
		if err != nil {
			t.Fatalf("Get run: %v", err)
		}
		if got.Status == StatusTimedOut {
			t.Fatal("run background sem Timeout não deveria expirar (default síncrono indevido)")
		}
		if isTerminal(got.Status) {
			t.Fatalf("run não deveria estar terminal ainda, veio %q", got.Status)
		}
		time.Sleep(10 * time.Millisecond)
	}

	// Limpeza: cancela o run para encerrar a goroutine do backstop (1h).
	if _, err := mgr.Cancel(ctx, res.ConversationID, res.RunID); err != nil {
		t.Fatalf("Cancel: %v", err)
	}
}

// TestManagerRunBackgroundExplicitTimeoutRespected garante que um Timeout
// explícito é respeitado no modo background (vira timed_out), sem depender do
// default de background longo.
func TestManagerRunBackgroundExplicitTimeoutRespected(t *testing.T) {
	repo, ctx := setupManagerTest(t)
	notifier := messaging.NewResponseNotifier()
	t.Cleanup(notifier.Stop)
	delivery := &recordingDelivery{ch: make(chan ParentNotice, 1)}
	mgr := NewManager(ManagerConfig{
		Repo:     repo,
		Notifier: notifier,
		Delivery: delivery,
		Send:     func(_ context.Context, p SendParams) (string, error) { return p.ConversationID, nil },
	})

	res, err := mgr.Run(ctx, RunParams{
		ParentConversationID: "parent-conv",
		Prompt:               "trabalho longo",
		Background:           true,
		Timeout:              20 * time.Millisecond,
	})
	if err != nil {
		t.Fatalf("Run bg erro: %v", err)
	}
	if res.Status != StatusRunning {
		t.Fatalf("status imediato esperado running, veio %q", res.Status)
	}

	// Espera o aviso de conclusão do background com status terminal.
	select {
	case n := <-delivery.ch:
		if n.Status != StatusTimedOut {
			t.Fatalf("esperava timed_out pelo Timeout explícito, veio %q", n.Status)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("aviso de conclusão do background não chegou no prazo")
	}
}

// TestDeriveProvenanceSourceDefaults garante a normalização do Source ao
// contrato do eventctx/AEP-0067 ("user"/"job"): sem carimbo ou Source vazio →
// "user"; "job" preservado; existingChainID só preenche ChainID vazio sem mexer
// no Source, e ChainID herdado não é sobrescrito.
func TestDeriveProvenanceSourceDefaults(t *testing.T) {
	if p := deriveProvenance(context.Background(), ""); p.Source != "user" {
		t.Fatalf("sem carimbo esperava Source=user, veio %q", p.Source)
	}
	if p := deriveProvenance(context.Background(), ""); p.Source == Source {
		t.Fatalf("Source nunca deve ser subagent.Source (%q)", Source)
	}
	jctx := eventctx.With(context.Background(), eventctx.Provenance{Source: "job", SourceJobID: "j1"})
	if p := deriveProvenance(jctx, ""); p.Source != "job" {
		t.Fatalf("com job esperava Source=job, veio %q", p.Source)
	}
	ectx := eventctx.With(context.Background(), eventctx.Provenance{Source: ""})
	if p := deriveProvenance(ectx, ""); p.Source != "user" {
		t.Fatalf("Source vazio carimbado esperava user, veio %q", p.Source)
	}
	if p := deriveProvenance(context.Background(), "conv-x"); p.ChainID != "conv-x" || p.Source != "user" {
		t.Fatalf("esperava ChainID=conv-x/Source=user, veio %q/%q", p.ChainID, p.Source)
	}
	cctx := eventctx.With(context.Background(), eventctx.Provenance{Source: "job", ChainID: "chain-1"})
	if p := deriveProvenance(cctx, "conv-x"); p.ChainID != "chain-1" {
		t.Fatalf("ChainID herdado deveria ser preservado (chain-1), veio %q", p.ChainID)
	}
}

// provCapturingDelivery captura a proveniência (eventctx) do ctx de entrega para
// verificar a continuidade da cadeia (_chain_id) no auto-wake.
type provCapturingDelivery struct {
	ch chan eventctx.Provenance
}

func (d provCapturingDelivery) Deliver(ctx context.Context, _ ParentNotice) error {
	prov, _ := eventctx.From(ctx)
	select {
	case d.ch <- prov:
	default:
	}
	return nil
}

// TestManagerRunUserFlowDerivesStableChainID garante que, num fluxo de usuário
// (ctx sem eventctx), o run persiste um ChainID estável (= conv.ID, não vazio) e
// que a entrega/auto-wake propaga o MESMO ChainID com Source=user — preservando
// a continuidade da cadeia/circuit breaker do AEP-0067.
func TestManagerRunUserFlowDerivesStableChainID(t *testing.T) {
	repo, ctx := setupManagerTest(t) // ctx => user-a, SEM eventctx carimbado
	notifier := messaging.NewResponseNotifier()
	t.Cleanup(notifier.Stop)
	provCh := make(chan eventctx.Provenance, 1)
	mgr := NewManager(ManagerConfig{
		Repo:     repo,
		Notifier: notifier,
		Delivery: provCapturingDelivery{ch: provCh},
		Send: func(_ context.Context, p SendParams) (string, error) {
			go notifier.Notify(p.ConversationID, "ok", "msg")
			return p.ConversationID, nil
		},
	})

	res, err := mgr.Run(ctx, RunParams{
		ParentConversationID: "parent-conv",
		Prompt:               "trabalho",
		Background:           true,
	})
	if err != nil {
		t.Fatalf("Run erro: %v", err)
	}

	// O run persistido tem ChainID estável = conv.ID (não vazio).
	got, err := repo.Get(ctx, res.RunID)
	if err != nil {
		t.Fatalf("Get run: %v", err)
	}
	if got.ChainID == "" {
		t.Fatal("ChainID do run não deveria ser vazio em fluxo de usuário")
	}
	if got.ChainID != res.ConversationID {
		t.Fatalf("ChainID deveria ser semeado de conv.ID (%q), veio %q", res.ConversationID, got.ChainID)
	}

	// A entrega/auto-wake propaga o MESMO ChainID, com Source=user.
	select {
	case prov := <-provCh:
		if prov.ChainID != got.ChainID {
			t.Fatalf("auto-wake deveria propagar o mesmo ChainID (%q), veio %q", got.ChainID, prov.ChainID)
		}
		if prov.Source != "user" {
			t.Fatalf("auto-wake esperava Source=user, veio %q", prov.Source)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("entrega/auto-wake não ocorreu no prazo")
	}
}

// ---- B2: idempotência/erros do deliver ----

// getFailRepo falha o Get para exercitar a idempotência fail-closed do deliver.
// latestErrRepo simula um erro transitório (não-NotFound) em
// GetLatestByChildConversation, para verificar que o cálculo de turn_index
// PROPAGA o erro em vez de mascará-lo como turno 0.
type latestErrRepo struct {
	Repository
}

func (r *latestErrRepo) GetLatestByChildConversation(_ context.Context, _ string) (*database.SubAgentRun, error) {
	return nil, fmt.Errorf("falha transitória simulada de DB")
}

// createFailRepo simula falha (lock/erro transitório) no Create do run, para
// verificar que o clear destrutivo NÃO roda quando o registro do run falha.
type createFailRepo struct {
	Repository
}

func (r *createFailRepo) Create(_ context.Context, _ *database.SubAgentRun) error {
	return fmt.Errorf("falha simulada no Create do run")
}

type getFailRepo struct {
	Repository
	fail bool
}

func (r *getFailRepo) Get(ctx context.Context, id string) (*database.SubAgentRun, error) {
	if r.fail {
		return nil, fmt.Errorf("falha simulada no Get")
	}
	return r.Repository.Get(ctx, id)
}

// deliveredUpdateFailRepo falha o Update que grava DeliveredAt (run já entregue).
type deliveredUpdateFailRepo struct {
	Repository
}

func (r *deliveredUpdateFailRepo) Update(ctx context.Context, run *database.SubAgentRun) error {
	if run != nil && run.DeliveredAt != nil {
		return fmt.Errorf("falha simulada ao persistir DeliveredAt")
	}
	return r.Repository.Update(ctx, run)
}

func captureLog(t *testing.T) *bytes.Buffer {
	t.Helper()
	var buf bytes.Buffer
	prevOut := log.Writer()
	prevFlags := log.Flags()
	log.SetOutput(&buf)
	log.SetFlags(0)
	t.Cleanup(func() {
		log.SetOutput(prevOut)
		log.SetFlags(prevFlags)
	})
	return &buf
}

func seedDeliverableRun(t *testing.T, repo Repository, ctx context.Context) *database.SubAgentRun {
	t.Helper()
	run := &database.SubAgentRun{
		ParentConversationID: "parent-conv",
		ParentTurnID:         "parent-turn",
		ChildConversationID:  "child-conv",
		Status:               database.SubAgentRunStatusSucceeded,
		ResultSummary:        "ok",
	}
	if err := repo.Create(ctx, run); err != nil {
		t.Fatalf("Create run: %v", err)
	}
	return run
}

// TestDeliverIdempotencyFailClosed garante que, se não for possível confirmar o
// estado de entrega (repo.Get erro), o deliver NÃO entrega (fail-closed) e loga.
func TestDeliverIdempotencyFailClosed(t *testing.T) {
	repo, ctx := setupManagerTest(t)
	run := seedDeliverableRun(t, repo, ctx)
	delivery := &recordingDelivery{}
	logBuf := captureLog(t)

	mgr := NewManager(ManagerConfig{
		Repo:     &getFailRepo{Repository: repo, fail: true},
		Notifier: messaging.NewResponseNotifier(),
		Delivery: delivery,
		Send:     func(_ context.Context, p SendParams) (string, error) { return p.ConversationID, nil },
	})
	t.Cleanup(mgr.notifier.Stop)

	mgr.deliver(ctx, run)

	if delivery.count() != 0 {
		t.Fatalf("fail-closed: não deveria entregar quando Get falha, entregou %d", delivery.count())
	}
	if !strings.Contains(logBuf.String(), "fail-closed") {
		t.Fatalf("esperava log de fail-closed, veio: %q", logBuf.String())
	}
}

// TestDeliverDeliveryErrorIsLoggedAndNotMarked garante que falha de Deliver é
// logada (best-effort) e NÃO marca DeliveredAt (permite reentrega).
func TestDeliverDeliveryErrorIsLoggedAndNotMarked(t *testing.T) {
	repo, ctx := setupManagerTest(t)
	run := seedDeliverableRun(t, repo, ctx)
	delivery := &recordingDelivery{err: fmt.Errorf("falha de entrega")}
	logBuf := captureLog(t)

	mgr := NewManager(ManagerConfig{
		Repo:     repo,
		Notifier: messaging.NewResponseNotifier(),
		Delivery: delivery,
		Send:     func(_ context.Context, p SendParams) (string, error) { return p.ConversationID, nil },
	})
	t.Cleanup(mgr.notifier.Stop)

	mgr.deliver(ctx, run)

	if delivery.count() != 1 {
		t.Fatalf("Deliver deveria ter sido tentado uma vez, veio %d", delivery.count())
	}
	got, err := repo.Get(ctx, run.ID)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if got.DeliveredAt != nil {
		t.Fatal("DeliveredAt não deveria ser marcado quando Deliver falha (reentrega)")
	}
	if !strings.Contains(logBuf.String(), "falha ao entregar") {
		t.Fatalf("esperava log de falha de entrega, veio: %q", logBuf.String())
	}
}

// TestDeliverDeliveredAtPersistErrorIsLogged garante que o erro ao persistir
// DeliveredAt NÃO é engolido: a entrega ocorre, mas o erro é logado.
func TestDeliverDeliveredAtPersistErrorIsLogged(t *testing.T) {
	repo, ctx := setupManagerTest(t)
	run := seedDeliverableRun(t, repo, ctx)
	delivery := &recordingDelivery{}
	logBuf := captureLog(t)

	mgr := NewManager(ManagerConfig{
		Repo:     &deliveredUpdateFailRepo{Repository: repo},
		Notifier: messaging.NewResponseNotifier(),
		Delivery: delivery,
		Send:     func(_ context.Context, p SendParams) (string, error) { return p.ConversationID, nil },
	})
	t.Cleanup(mgr.notifier.Stop)

	mgr.deliver(ctx, run)

	if delivery.count() != 1 {
		t.Fatalf("Deliver deveria ter ocorrido uma vez, veio %d", delivery.count())
	}
	if !strings.Contains(logBuf.String(), "DeliveredAt") {
		t.Fatalf("esperava log do erro de persistência de DeliveredAt, veio: %q", logBuf.String())
	}
}

// TestDeliverUsesInMemoryTerminalNotStaleDB garante que o payload entregue ao pai
// venha do desfecho terminal DECIDIDO EM MEMÓRIA (finalize/finish), e NÃO do que
// está no DB — que pode estar defasado caso o Update terminal do finish (best-
// effort) tenha falhado. Simula DB em running/summary vazio e desfecho em memória
// succeeded/summary X → deliver deve entregar succeeded/X.
func TestDeliverUsesInMemoryTerminalNotStaleDB(t *testing.T) {
	repo, ctx := setupManagerTest(t)

	// DB DEFASADO: o Update terminal do finish "falhou", então persiste running e
	// summary vazio (estado anterior ao desfecho).
	stale := &database.SubAgentRun{
		ParentConversationID: "parent-conv",
		ParentTurnID:         "parent-turn",
		ChildConversationID:  "child-conv",
		Status:               database.SubAgentRunStatusRunning,
		ResultSummary:        "",
	}
	if err := repo.Create(ctx, stale); err != nil {
		t.Fatalf("Create run defasado: %v", err)
	}

	delivery := &recordingDelivery{}
	mgr := NewManager(ManagerConfig{
		Repo:     repo,
		Notifier: messaging.NewResponseNotifier(),
		Delivery: delivery,
		Send:     func(_ context.Context, p SendParams) (string, error) { return p.ConversationID, nil },
	})
	t.Cleanup(mgr.notifier.Stop)

	// Desfecho REAL em memória (mesmo ID do run): o que o finalize/finish calculou.
	inMem := &database.SubAgentRun{
		UUIDModel:            database.UUIDModel{ID: stale.ID},
		ParentConversationID: "parent-conv",
		ParentTurnID:         "parent-turn",
		ChildConversationID:  "child-conv",
		Status:               database.SubAgentRunStatusSucceeded,
		ResultSummary:        "resultado final X",
		AssistantMessageID:   "msg-final",
	}

	mgr.deliver(ctx, inMem)

	n, ok := delivery.lastNotice()
	if !ok {
		t.Fatal("deveria ter entregue uma notícia ao pai")
	}
	if n.Status != StatusSucceeded {
		t.Fatalf("status deveria vir do desfecho em memória (succeeded), não do DB defasado (running); veio %q", n.Status)
	}
	if n.Summary != "resultado final X" {
		t.Fatalf("summary deveria vir do desfecho em memória; veio %q", n.Summary)
	}
	if n.AssistantMessageID != "msg-final" {
		t.Fatalf("assistant_message_id deveria vir do desfecho em memória; veio %q", n.AssistantMessageID)
	}
}

// TestDeliverAlreadyDeliveredIsNoOp garante idempotência: se o DB indica que o
// run já foi entregue (DeliveredAt != nil), deliver é no-op (não reentrega).
func TestDeliverAlreadyDeliveredIsNoOp(t *testing.T) {
	repo, ctx := setupManagerTest(t)
	run := seedDeliverableRun(t, repo, ctx)

	// Marca como já entregue no DB.
	now := time.Now()
	run.DeliveredAt = &now
	if err := repo.Update(ctx, run); err != nil {
		t.Fatalf("Update DeliveredAt: %v", err)
	}

	delivery := &recordingDelivery{}
	mgr := NewManager(ManagerConfig{
		Repo:     repo,
		Notifier: messaging.NewResponseNotifier(),
		Delivery: delivery,
		Send:     func(_ context.Context, p SendParams) (string, error) { return p.ConversationID, nil },
	})
	t.Cleanup(mgr.notifier.Stop)

	mgr.deliver(ctx, run)

	if delivery.count() != 0 {
		t.Fatalf("run já entregue: deliver deveria ser no-op, entregou %d", delivery.count())
	}
}

// TestResolveTerminalStatusSurvivesCancelledCtx garante que a releitura best-
// effort do status terminal (no-op de Cancel) NÃO falhe por cancelamento do ctx
// do caller: usa context.WithoutCancel. DB com desfecho terminal (succeeded) e
// ctx do caller já cancelado → deve devolver succeeded (o terminal real), e não
// o status defasado (running) do fallback.
func TestResolveTerminalStatusSurvivesCancelledCtx(t *testing.T) {
	repo, ctx := setupManagerTest(t)

	// DB já com o desfecho TERMINAL persistido pelo finalize/finish.
	stored := &database.SubAgentRun{
		ParentConversationID: "parent-conv",
		ChildConversationID:  "child-conv",
		Status:               database.SubAgentRunStatusSucceeded,
		ResultSummary:        "ok",
	}
	if err := repo.Create(ctx, stored); err != nil {
		t.Fatalf("Create: %v", err)
	}

	mgr := NewManager(ManagerConfig{Repo: repo})

	// ctx do caller JÁ cancelado (ex.: expirou entre o resolveRun e a releitura).
	cancelledCtx, cancel := context.WithCancel(ctx)
	cancel()

	// Pré-condição (prova do fallback SEM o fix): um Get com o ctx cancelado
	// falha — então, sem WithoutCancel, resolveTerminalStatus cairia no
	// fallback run.Status e devolveria o status defasado (running).
	if _, err := repo.Get(cancelledCtx, stored.ID); err == nil {
		t.Fatal("pré-condição: Get com ctx cancelado deveria falhar (prova do fallback sem o fix)")
	}

	// run em memória com status NÃO-terminal (defasado) e ar==nil → dispara a
	// releitura best-effort.
	stale := &database.SubAgentRun{
		UUIDModel: database.UUIDModel{ID: stored.ID},
		Status:    database.SubAgentRunStatusRunning,
	}

	got := mgr.resolveTerminalStatus(cancelledCtx, stale, nil, "")
	if got != database.SubAgentRunStatusSucceeded {
		t.Fatalf("esperava o terminal real (succeeded) via WithoutCancel; veio %q (fallback defasado)", got)
	}
}

// ---- B4: striped locks por conversa-pai ----

// TestParentLockStripedStable garante que o mesmo parentID mapeia sempre para o
// MESMO mutex (serialização por pai preservada) e que parentLock nunca retorna
// nil para qualquer id (sem crescimento de map: array fixo).
func TestParentLockStripedStable(t *testing.T) {
	mgr := NewManager(ManagerConfig{})
	// Mesmo parentID deve devolver sempre o MESMO mutex (serialização por pai).
	p1First := mgr.parentLock("p1")
	p1Again := mgr.parentLock("p1")
	if p1First != p1Again {
		t.Fatal("mesmo parentID deveria devolver o mesmo mutex (stripe estável)")
	}
	alphaFirst := mgr.parentLock("alpha")
	alphaAgain := mgr.parentLock("alpha")
	if alphaFirst != alphaAgain {
		t.Fatal("mapeamento por id deveria ser estável")
	}
	for i := 0; i < 5000; i++ {
		if mgr.parentLock(fmt.Sprintf("parent-%d", i)) == nil {
			t.Fatalf("parentLock retornou nil para id %d", i)
		}
	}
}

func TestManagerRunRequiresUserScope(t *testing.T) {
	repo, _ := setupManagerTest(t)
	notifier := messaging.NewResponseNotifier()
	t.Cleanup(notifier.Stop)
	mgr := NewManager(ManagerConfig{Repo: repo, Notifier: notifier, Send: func(_ context.Context, p SendParams) (string, error) { return p.ConversationID, nil }})

	if _, err := mgr.Run(context.Background(), RunParams{Prompt: "faça X"}); err == nil {
		t.Fatal("esperava erro de escopo de usuário ausente")
	}
}

// TestManagerFailFastConcurrentRunSameConversation garante o fail-fast (AEP-0068):
// enquanto houver um run ATIVO em uma sub-conversa, iniciar outro run (resume) na
// MESMA sub-conversa deve falhar de imediato, em vez de dois runs disputarem o
// mesmo ResponseNotifier (que é indexado só por conversationID).
func TestManagerFailFastConcurrentRunSameConversation(t *testing.T) {
	repo, ctx := setupManagerTest(t)
	notifier := messaging.NewResponseNotifier()
	t.Cleanup(notifier.Stop)
	mgr := NewManager(ManagerConfig{
		Repo:     repo,
		Notifier: notifier,
		Delivery: &recordingDelivery{},
		// Nunca notifica → o 1º run permanece ativo.
		Send: func(_ context.Context, p SendParams) (string, error) { return p.ConversationID, nil },
	})

	// 1º run em background → fica ativo (sem notificação). Timeout curto só para
	// o goroutine encerrar após o teste.
	first, err := mgr.Run(ctx, RunParams{ParentConversationID: "parent-conv", Prompt: "tarefa longa", Background: true, Timeout: 2 * time.Second})
	if err != nil {
		t.Fatalf("primeiro Run: %v", err)
	}

	// 2º run (resume) na MESMA sub-conversa enquanto o 1º está ativo → fail-fast.
	if _, err := mgr.Run(ctx, RunParams{ParentConversationID: "parent-conv", ConversationID: first.ConversationID, Prompt: "tarefa concorrente"}); err == nil {
		t.Fatal("esperava fail-fast ao iniciar run concorrente na mesma sub-conversa")
	}

	// Cancela o 1º para liberar a reserva e, então, um novo run na mesma
	// sub-conversa deve ser aceito.
	if _, err := mgr.Cancel(ctx, first.ConversationID, first.RunID); err != nil {
		t.Fatalf("cancelar 1º run: %v", err)
	}
	deadline := time.Now().Add(2 * time.Second)
	for {
		if _, err := mgr.Run(ctx, RunParams{ParentConversationID: "parent-conv", ConversationID: first.ConversationID, Prompt: "agora pode", Background: true, Timeout: time.Second}); err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("após cancelar o 1º run, a sub-conversa deveria aceitar novo run")
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// TestWaitPrefersDoneOverCancelAndTimeout garante a semântica de prioridade do
// select no limite: com a resposta já disponível em `done`, mesmo que cancelCh,
// timer e ctx também estejam prontos, o desfecho deve ser succeeded (não pode
// virar cancelled/timed_out por causa do não-determinismo do select).
func TestWaitPrefersDoneOverCancelAndTimeout(t *testing.T) {
	notifier := messaging.NewResponseNotifier()
	t.Cleanup(notifier.Stop)
	m := &Manager{notifier: notifier, now: time.Now}

	for i := 0; i < 300; i++ {
		done := make(chan outcome, 1)
		done <- outcome{status: StatusSucceeded, summary: "ok", assistantMessageID: "msg"}
		ar := &activeRun{childConversationID: "c", cancelCh: make(chan struct{})}
		close(ar.cancelCh) // cancel também pronto ao mesmo tempo que done

		cctx, cancel := context.WithCancel(context.Background())
		cancel() // ctx.Done() também pronto

		o := m.wait(cctx, "c", done, ar, time.Nanosecond, false) // timer praticamente pronto
		if o.status != StatusSucceeded {
			t.Fatalf("iter %d: com done disponível esperava succeeded, veio %q", i, o.status)
		}
		if o.summary != "ok" || o.assistantMessageID != "msg" {
			t.Fatalf("iter %d: desfecho de sucesso incompleto: %#v", i, o)
		}
	}
}

// runningUpdateFailRepo embute um Repository real mas falha o Update que marca
// o run como running (segundo Update da vida do run), permitindo exercitar o
// tratamento de erro de persistência da transição para running.
type runningUpdateFailRepo struct {
	Repository
	failOnStatus string
}

func (r *runningUpdateFailRepo) Update(ctx context.Context, run *database.SubAgentRun) error {
	if run != nil && run.Status == r.failOnStatus {
		return fmt.Errorf("falha simulada ao persistir status %q", r.failOnStatus)
	}
	return r.Repository.Update(ctx, run)
}

// TestManagerRunningUpdateErrorAborts garante que, se a transição para running
// não puder ser persistida, o Run aborta ANTES de enviar (não deixa trabalho
// órfão) e reporta failed, em vez de descartar o erro silenciosamente.
func TestManagerRunningUpdateErrorAborts(t *testing.T) {
	repo, ctx := setupManagerTest(t)
	notifier := messaging.NewResponseNotifier()
	t.Cleanup(notifier.Stop)

	sendCalled := false
	mgr := NewManager(ManagerConfig{
		Repo:     &runningUpdateFailRepo{Repository: repo, failOnStatus: database.SubAgentRunStatusRunning},
		Notifier: notifier,
		Send: func(_ context.Context, p SendParams) (string, error) {
			sendCalled = true
			return p.ConversationID, nil
		},
	})

	res, err := mgr.Run(ctx, RunParams{Prompt: "faça X"})
	if err != nil {
		t.Fatalf("Run não deve retornar erro de pré-condição: %v", err)
	}
	if res.Status != StatusFailed {
		t.Fatalf("status esperado failed, veio %q", res.Status)
	}
	if res.Error == "" {
		t.Fatal("esperava mensagem de erro no RunResult")
	}
	if sendCalled {
		t.Fatal("Send NÃO deveria ser chamado quando a transição para running falha")
	}
}
