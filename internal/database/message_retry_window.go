package database

import (
	"context"
	"fmt"
	"slices"

	"gorm.io/gorm"
)

// Compara as chaves persistidas sem reformatar datas legadas ao passar por time.Time.
const storedChatOrderKey = "(SELECT created_at, id FROM chat_messages WHERE id = ?)"
const throughStoredChatKey = "(created_at, id) <= " + storedChatOrderKey

// LoadHistoryWindowThroughMessageWithContext lê o contexto de retry sem
// materializar as mensagens posteriores nem todo o prefixo da conversa.
// As duas primeiras mensagens e a cauda limitada preservam a política do
// HistoryLoader. Todas as leituras compartilham um snapshot e o escopo do usuário.
func (r *MessageRepository) LoadHistoryWindowThroughMessageWithContext(ctx context.Context, conversationID, messageID string, maxMessages int) (*HistoryWindowResult, error) {
	if _, err := RequireUserID(ctx); err != nil {
		return nil, err
	}
	if maxMessages <= 0 {
		return nil, fmt.Errorf("maxMessages deve ser positivo")
	}
	var result *HistoryWindowResult
	err := r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var conv Conversation
		if err := ScopeByUser(ctx, tx, "user_id").
			Select("id", "summary", "summary_up_to_message_id").
			First(&conv, "id = ?", conversationID).Error; err != nil {
			return err
		}
		var target struct {
			ID         string
			Undated    bool
			HasUndated bool
		}
		if err := tx.Model(&ChatMessage{}).Select(`id, created_at IS NULL AS undated, EXISTS (SELECT 1 FROM chat_messages u WHERE u.conversation_id=? AND u.parent_id IS NULL AND u.created_at IS NULL) AS has_undated`, conv.ID).
			Where("id = ? AND conversation_id = ? AND parent_id IS NULL AND role = ?", messageID, conv.ID, "user").
			First(&target).Error; err != nil {
			return err
		}
		// A comparação composta usa o mesmo desempate da ordenação canônica,
		// inclusive para mensagens com o mesmo timestamp.
		query := tx.Model(&ChatMessage{}).Where(CurrentChatMessageSQL("chat_messages")).
			Where("conversation_id = ? AND parent_id IS NULL", conv.ID)
		if target.Undated {
			query = query.Where("created_at IS NULL AND id <= ?", target.ID)
		} else if target.HasUndated {
			query = query.Where("(created_at IS NULL OR "+throughStoredChatKey+")", target.ID)
		} else {
			query = query.Where(throughStoredChatKey, target.ID)
		}
		summary := ""
		boundaryAvailable := false
		if conv.SummaryUpToMessageID != "" {
			var boundary ChatMessage
			found := tx.Where(CurrentChatMessageSQL("chat_messages")).Select("id").
				Where("id = ? AND conversation_id = ? AND parent_id IS NULL", conv.SummaryUpToMessageID, conv.ID).
				Where("(created_at, id) < "+storedChatOrderKey, target.ID).
				Limit(1).Find(&boundary)
			if found.Error != nil {
				return found.Error
			}
			if found.RowsAffected > 0 {
				boundaryAvailable = true
				summary = conv.Summary
				query = query.Where("(created_at, id) > "+storedChatOrderKey, boundary.ID)
			}
		}
		var first, recent []ChatMessage
		if err := query.Session(&gorm.Session{}).Order("created_at ASC, id ASC").Limit(2).Find(&first).Error; err != nil {
			return err
		}
		if err := query.Session(&gorm.Session{}).Order("created_at DESC, id DESC").Limit(maxMessages).Find(&recent).Error; err != nil {
			return err
		}
		slices.Reverse(recent)
		messages := make([]ChatMessage, 0, len(first)+len(recent))
		messages = append(messages, first...)
		for _, message := range recent {
			if (len(first) > 0 && message.ID == first[0].ID) || (len(first) > 1 && message.ID == first[1].ID) {
				continue
			}
			messages = append(messages, message)
		}
		if err := LoadMessageMedia(ctx, tx, messages); err != nil {
			return err
		}
		if err := LoadMessageAudios(ctx, tx, messages, AudioReceivedOnly); err != nil {
			return err
		}
		result = &HistoryWindowResult{
			Messages: messages, Summary: summary,
			SummaryUpToMessageID:     conv.SummaryUpToMessageID,
			SummaryBoundaryAvailable: boundaryAvailable,
		}
		return nil
	})
	return result, err
}
