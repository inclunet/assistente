package database

import (
	"testing"
)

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
