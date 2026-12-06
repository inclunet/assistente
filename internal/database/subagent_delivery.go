package database

import (
	"context"
	"errors"
	"slices"
	"time"

	"gorm.io/gorm"
)

// A limpeza de histórico e a exclusão de uma mensagem podem alcançar a raiz por
// cascata. A guarda vive no SQLite para valer em qualquer superfície/processo.
func migrateSubagentDeliveryMessageGuard(db *gorm.DB) error {
	if !db.Migrator().HasColumn(&SubAgentRun{}, "DeliveryExecutionID") || !db.Migrator().HasTable(&ChatTurn{}) {
		return errMigrationDeferred
	}
	return db.Exec(`CREATE TRIGGER IF NOT EXISTS guard_active_subagent_delivery_message
	BEFORE DELETE ON chat_messages
	WHEN EXISTS (SELECT 1 FROM chat_turns t JOIN sub_agent_runs r
		ON r.parent_conversation_id=t.conversation_id AND r.delivery_execution_id=t.active_execution_id
		JOIN chat_turn_attempts a ON a.execution_id=t.active_execution_id
		WHERE t.conversation_id=OLD.conversation_id AND (t.user_message_id=OLD.id OR t.response_message_id=OLD.id OR a.base_response_message_id=OLD.id)
		AND r.delivered_at IS NULL)
	BEGIN SELECT RAISE(ABORT,'a mensagem está recebendo resultados de subagentes'); END`).Error
}

// PendingSubagentBatch é lido sob o writer da conversa, antes de abrir a tentativa.
func PendingSubagentBatch(ctx context.Context, db *gorm.DB, parentID, seedID string) ([]SubAgentRun, error) {
	user, err := RequireUserID(ctx)
	if err != nil {
		return nil, err
	}
	var seed SubAgentRun
	query := db.WithContext(ctx).Where("user_id=? AND parent_conversation_id=? AND background=? AND delivery_tracked=?", user, parentID, true, true)
	if err := query.Session(&gorm.Session{}).First(&seed, "id=?", seedID).Error; err != nil {
		return nil, err
	}
	if seed.DeliveredAt != nil {
		return nil, nil
	}
	states := []string{SubAgentRunStatusSucceeded, SubAgentRunStatusFailed, SubAgentRunStatusCancelled, SubAgentRunStatusTimedOut}
	if !slices.Contains(states, seed.Status) {
		return nil, errors.New("resultado do filho ainda não foi persistido")
	}
	// Limita o prompt a quatro resumos e sempre inclui quem disparou a entrega.
	var others []SubAgentRun
	query = query.Where("delivery_source IS ? AND delivery_source_job_id IS ?", seed.DeliverySource, seed.DeliverySourceJobID)
	if seed.DeliverySource == "job" {
		query = query.Where("chain_id=? AND chain_history=?", seed.ChainID, seed.ChainHistory)
	}
	err = query.Where("delivered_at IS NULL AND id <> ? AND status IN ?", seedID, states).Order("completed_at,id").Limit(3).Find(&others).Error
	if err != nil {
		return nil, err
	}
	return append([]SubAgentRun{seed}, others...), nil
}

type subagentDeliveryKey struct{}
type subagentDelivery struct {
	executionID string
	runIDs      []string
}

// WithSubagentDelivery vincula o recibo ao término da tentativa exata do pai.
func WithSubagentDelivery(ctx context.Context, executionID string, runIDs []string) context.Context {
	return context.WithValue(ctx, subagentDeliveryKey{}, subagentDelivery{executionID, slices.Clone(runIDs)})
}

// ReserveSubagentDelivery associa todo o lote à tentativa antes da chamada ao
// modelo. Outra instância verifica esse vínculo na transação de exclusão.
func ReserveSubagentDelivery(ctx context.Context, db *gorm.DB, parentID, executionID string, ids []string) error {
	user, err := RequireUserID(ctx)
	if err != nil {
		return err
	}
	if len(ids) == 0 || executionID == "" {
		return ErrChatTurnInvalid
	}
	return db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		result := tx.Model(&SubAgentRun{}).Where("user_id=? AND parent_conversation_id=? AND id IN ? AND delivery_tracked=1 AND delivered_at IS NULL", user, parentID, ids).
			Update("delivery_execution_id", executionID)
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected != int64(len(ids)) {
			return ErrChatTurnStale
		}
		return nil
	})
}

func confirmSubagentDelivery(ctx context.Context, tx *gorm.DB, conversationID, executionID string) error {
	batch, ok := ctx.Value(subagentDeliveryKey{}).(subagentDelivery)
	if !ok || batch.executionID != executionID || len(batch.runIDs) == 0 {
		return nil
	}
	userID, err := RequireUserID(ctx)
	if err != nil {
		return err
	}
	result := tx.Model(&SubAgentRun{}).
		Where("user_id = ? AND parent_conversation_id = ? AND id IN ? AND background = ? AND delivery_tracked=1 AND delivered_at IS NULL AND delivery_execution_id=?", userID, conversationID, batch.runIDs, true, executionID).
		Where("status IN ?", []string{SubAgentRunStatusSucceeded, SubAgentRunStatusFailed, SubAgentRunStatusCancelled, SubAgentRunStatusTimedOut}).
		Update("delivered_at", time.Now().UTC())
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected != int64(len(batch.runIDs)) {
		return errors.New("o lote de resultados pendentes mudou durante a entrega")
	}
	return nil
}
