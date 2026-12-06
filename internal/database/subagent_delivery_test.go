package database

import (
	"assistente/internal/sqlite"
	"context"
	"errors"
	"gorm.io/gorm"
	"testing"
)

func TestSubagentDeliveryGuardsAllChildrenUntilTerminal(t *testing.T) {
	db := newChatTurnTestDB(t, true)
	seedChatTurnTestMessages(t, db, "conv", "turn", "response")
	if err := MigrateChatTurns(db); err != nil {
		t.Fatal(err)
	}
	if err := MigrateChatExecutionContent(db); err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&SubAgentRun{}); err != nil {
		t.Fatal(err)
	}
	user := WithUserID(t.Context(), "user")
	for _, id := range []string{"a", "b"} {
		if err := db.Create(&Conversation{UUIDModel: UUIDModel{ID: id}, UserID: "user"}).Error; err != nil {
			t.Fatal(err)
		}
		if err := db.Create(&SubAgentRun{UUIDModel: UUIDModel{ID: id}, UserID: "user", ParentConversationID: "conv", ChildConversationID: id, Status: SubAgentRunStatusSucceeded, Background: true, DeliveryTracked: true}).Error; err != nil {
			t.Fatal(err)
		}
	}
	var paths []struct{ Name, File string }
	if err := db.Raw("PRAGMA database_list").Scan(&paths).Error; err != nil {
		t.Fatal(err)
	}
	var path string
	for _, p := range paths {
		if p.Name == "main" {
			path = p.File
		}
	}
	if path == "" {
		t.Fatal("banco compartilhado ausente")
	}
	peer, err := gorm.Open(sqlite.Open(SQLiteDSN(path)), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	sqlPeer, err := peer.DB()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := sqlPeer.Close(); err != nil {
			t.Error(err)
		}
	})
	repo := NewChatTurnRepository(db)
	attempt, err := repo.Begin(user, "conv", "turn", "response", TurnModeRetry)
	if err != nil {
		t.Fatal(err)
	}
	responseID, err := repo.EnsureResponse(user, "conv", "turn", attempt.ExecutionID)
	if err != nil {
		t.Fatal(err)
	}
	if err := repo.FinishResponse(user, "conv", "turn", attempt.ExecutionID, TurnCompleted, "completed", responseID, &MessageOptions{Content: "resposta anterior"}); err != nil {
		t.Fatal(err)
	}
	baseID := responseID
	attempt, err = repo.Begin(user, "conv", "turn", baseID, TurnModeContinue)
	if err != nil {
		t.Fatal(err)
	}
	if err := migrateSubagentDeliveryMessageGuard(db); err != nil {
		t.Fatal(err)
	}
	caller, cancel := context.WithCancel(user)
	if err := ReserveSubagentDelivery(caller, db, "conv", attempt.ExecutionID, []string{"a", "b"}); err != nil {
		t.Fatal(err)
	}
	messages := NewMessageRepository(peer)
	if err := messages.DeleteMessageWithContext(user, baseID); err == nil {
		t.Fatal("excluiu a base entre a reserva e a criação da resposta")
	}
	responseID, err = repo.EnsureResponse(user, "conv", "turn", attempt.ExecutionID)
	if err != nil {
		t.Fatal(err)
	}
	cancel()
	for _, id := range []string{"turn", responseID} {
		if err := messages.DeleteMessageWithContext(user, id); err == nil {
			t.Fatalf("excluiu mensagem protegida: %s", id)
		}
	}
	if err := messages.ClearConversationContentWithContext(user, "conv"); err == nil {
		t.Fatal("limpou o turno ativo")
	}
	deleter := NewConversationRepository(peer)
	for _, id := range []string{"a", "b", "conv"} {
		if _, err := deleter.DeleteConversationsWithinMaintenanceWithContext(user, []string{id}); !errors.Is(err, ErrChatTurnActive) {
			t.Fatalf("exclusão de %s durante a tentativa: %v", id, err)
		}
	}
	if err := repo.Finish(user, "conv", "turn", attempt.ExecutionID, TurnInterrupted, "cancelled"); err != nil {
		t.Fatal(err)
	}
	if _, err := deleter.DeleteConversationsWithinMaintenanceWithContext(user, []string{"a", "b"}); err != nil {
		t.Fatalf("exclusão após interrupção: %v", err)
	}
	if err := messages.DeleteMessageWithContext(user, responseID); err != nil {
		t.Fatal(err)
	}
	if err := messages.ClearConversationContentWithContext(user, "conv"); err != nil {
		t.Fatal(err)
	}
}

func TestSubagentDeliveryCommitsWithParent(t *testing.T) {
	db := newChatTurnTestDB(t, false)
	seedChatTurnTestMessages(t, db, "conv", "turn", "response")
	if err := MigrateChatTurns(db); err != nil {
		t.Fatal(err)
	}
	if err := MigrateChatExecutionContent(db); err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&SubAgentRun{}); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"a", "b"} {
		run := SubAgentRun{UUIDModel: UUIDModel{ID: id}, UserID: "user", ParentConversationID: "conv", ChildConversationID: "conv", Background: true, DeliveryTracked: true, Status: SubAgentRunStatusSucceeded}
		if err := db.Create(&run).Error; err != nil {
			t.Fatal(err)
		}
	}
	ctx := WithUserID(t.Context(), "user")
	r := NewChatTurnRepository(db)
	attempt, err := r.Begin(ctx, "conv", "turn", "response", TurnModeRetry)
	if err != nil {
		t.Fatal(err)
	}
	responseID, err := r.EnsureResponse(ctx, "conv", "turn", attempt.ExecutionID)
	if err != nil {
		t.Fatal(err)
	}
	var original ChatMessage
	if err := db.First(&original, "id=?", responseID).Error; err != nil {
		t.Fatal(err)
	}
	if err := ReserveSubagentDelivery(ctx, db, "conv", attempt.ExecutionID, []string{"a", "b"}); err != nil {
		t.Fatal(err)
	}
	finish := func(ids []string) error {
		return r.FinishResponse(WithSubagentDelivery(ctx, attempt.ExecutionID, ids), "conv", "turn", attempt.ExecutionID, TurnCompleted, "completed", responseID, &MessageOptions{Content: "nova resposta"})
	}
	if err := finish([]string{"a", "ausente"}); err == nil {
		t.Fatal("concluiu um lote incompleto")
	}
	var msg ChatMessage
	if err := db.First(&msg, "id=?", responseID).Error; err != nil || msg.Content != original.Content {
		t.Fatalf("resposta não reverteu: %q %v", msg.Content, err)
	}
	var delivered int64
	count := func() int64 {
		if err := db.Model(&SubAgentRun{}).Where("delivered_at IS NOT NULL").Count(&delivered).Error; err != nil {
			t.Fatal(err)
		}
		return delivered
	}
	if count() != 0 {
		t.Fatal("gravou recibo parcial")
	}
	if err := finish([]string{"a", "b"}); err != nil {
		t.Fatal(err)
	}
	if count() != 2 {
		t.Fatal("faltam recibos do lote concluído")
	}
}
