package database

import (
	"context"
	"errors"
	"slices"
	"time"

	"gorm.io/gorm"
)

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
		Where("user_id = ? AND parent_conversation_id = ? AND id IN ? AND background = ? AND delivery_tracked=1 AND delivered_at IS NULL", userID, conversationID, batch.runIDs, true).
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
