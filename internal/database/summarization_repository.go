package database

import (
	"context"
	"errors"

	"gorm.io/gorm"
)

var ErrSummarySourceChanged = errors.New("conteúdo resumido foi substituído; resumo descartado")

// SummaryCheckpoint é a base observada pela sumarização antes de chamar o modelo.
type SummaryCheckpoint struct {
	Text            string
	MessageID       string
	BoundaryMissing bool
}

// PromptText omite um resumo cuja origem já não pertence ao histórico vigente.
func (c SummaryCheckpoint) PromptText() string {
	if c.BoundaryMissing {
		return ""
	}
	return c.Text
}

// CommitConversationSummary confirma as fontes sob o mesmo writer lock do commit.
// Retry pode invalidar um resumo anterior mesmo quando seu boundary é um turno
// posterior; comparar só o último ID permitiria reintroduzir conteúdo substituído.
func (r *SummarizationRepository) CommitConversationSummary(ctx context.Context, conversationID, summary, upToMessageID string, previous SummaryCheckpoint, sourceIDs []string) error {
	if _, err := RequireUserID(ctx); err != nil {
		return err
	}
	return withSQLiteImmediateTransaction(ctx, r.db, "chat.summary_commit", func(tx *gorm.DB) error {
		var conversation Conversation
		if err := ScopeByUser(ctx, tx, "user_id").Select("id,summary,summary_up_to_message_id").First(&conversation, "id=?", conversationID).Error; err != nil {
			return err
		}
		if conversation.Summary != previous.Text || conversation.SummaryUpToMessageID != previous.MessageID || len(sourceIDs) == 0 {
			return ErrSummarySourceChanged
		}
		current := tx.Model(&ChatMessage{}).Where("conversation_id=? AND parent_id IS NULL", conversationID).Where(CurrentChatMessageSQL("chat_messages"))
		if previous.MessageID != "" {
			var count int64
			if err := current.Session(&gorm.Session{}).Where("id=?", previous.MessageID).Count(&count).Error; err != nil {
				return err
			}
			if (count == 0) != previous.BoundaryMissing {
				return ErrSummarySourceChanged
			}
		}
		for start := 0; start < len(sourceIDs); start += 400 {
			ids := sourceIDs[start:min(start+400, len(sourceIDs))]
			var count int64
			if err := current.Session(&gorm.Session{}).Where("id IN ?", ids).Count(&count).Error; err != nil {
				return err
			}
			if count != int64(len(ids)) {
				return ErrSummarySourceChanged
			}
		}
		return NewSummarizationRepository(tx).UpdateConversationSummaryWithContext(ctx, conversationID, summary, upToMessageID)
	})
}

// SummarizationRepository encapsula a persistencia de sumario/rolling context com um *gorm.DB injetado.
type SummarizationRepository struct {
	db *gorm.DB
}

// NewSummarizationRepository cria um SummarizationRepository com o *gorm.DB injetado.
func NewSummarizationRepository(database *gorm.DB) *SummarizationRepository {
	return &SummarizationRepository{db: database}
}

// ==================== Rolling Context (Summary) ====================

// GetConversationSummaryWithContext retorna o resumo e o ID da última mensagem
// resumida de uma conversa do usuário do contexto.
//
// SECURITY: fail-closed (AEP-0052). Sem userID no ctx retorna
// ErrUserScopeRequired — não cabe ler resumo cross-user.
func GetConversationSummaryWithContext(ctx context.Context, conversationID string) (summary string, upToMessageID string, err error) {
	return NewSummarizationRepository(db).GetConversationSummaryWithContext(ctx, conversationID)
}

func (r *SummarizationRepository) GetConversationSummaryWithContext(ctx context.Context, conversationID string) (summary string, upToMessageID string, err error) {
	db := r.db
	if _, err := RequireUserID(ctx); err != nil {
		return "", "", err
	}
	var conv Conversation
	err = ScopeByUser(ctx, db.WithContext(ctx).Select("summary", "summary_up_to_message_id"), "user_id").First(&conv, "id = ?", conversationID).Error
	if err != nil {
		return "", "", err
	}
	return conv.Summary, conv.SummaryUpToMessageID, nil
}

// UpdateConversationSummaryWithContext atualiza o resumo de uma conversa do
// usuário do contexto.
//
// SECURITY: fail-closed (AEP-0052). Sem userID no ctx retorna
// ErrUserScopeRequired — escrita global de summary é vetor de poluição
// cross-user.
func UpdateConversationSummaryWithContext(ctx context.Context, conversationID string, summary string, upToMessageID string) error {
	return NewSummarizationRepository(db).UpdateConversationSummaryWithContext(ctx, conversationID, summary, upToMessageID)
}

func (r *SummarizationRepository) UpdateConversationSummaryWithContext(ctx context.Context, conversationID string, summary string, upToMessageID string) error {
	db := r.db
	if _, err := RequireUserID(ctx); err != nil {
		return err
	}
	return ScopeByUser(ctx, db.WithContext(ctx).Model(&Conversation{}), "user_id").Where("id = ?", conversationID).Updates(map[string]interface{}{
		"summary":                  summary,
		"summary_up_to_message_id": upToMessageID,
		"summarizing_in_progress":  false,
	}).Error
}

// SetSummarizingInProgressWithContext marca se uma sumarização está em
// andamento para o usuário do contexto.
//
// SECURITY: fail-closed (AEP-0052). Sem userID no ctx retorna
// ErrUserScopeRequired.
func SetSummarizingInProgressWithContext(ctx context.Context, conversationID string, inProgress bool) error {
	return NewSummarizationRepository(db).SetSummarizingInProgressWithContext(ctx, conversationID, inProgress)
}

func (r *SummarizationRepository) SetSummarizingInProgressWithContext(ctx context.Context, conversationID string, inProgress bool) error {
	db := r.db
	if _, err := RequireUserID(ctx); err != nil {
		return err
	}
	return ScopeByUser(ctx, db.WithContext(ctx).Model(&Conversation{}), "user_id").Where("id = ?", conversationID).
		Update("summarizing_in_progress", inProgress).Error
}

// IsSummarizingInProgressWithContext verifica se há sumarização em andamento
// para o usuário do contexto.
//
// SECURITY: fail-closed (AEP-0052). Sem userID no ctx retorna
// ErrUserScopeRequired.
func IsSummarizingInProgressWithContext(ctx context.Context, conversationID string) (bool, error) {
	return NewSummarizationRepository(db).IsSummarizingInProgressWithContext(ctx, conversationID)
}

func (r *SummarizationRepository) IsSummarizingInProgressWithContext(ctx context.Context, conversationID string) (bool, error) {
	db := r.db
	if _, err := RequireUserID(ctx); err != nil {
		return false, err
	}
	var conv Conversation
	err := ScopeByUser(ctx, db.WithContext(ctx).Select("summarizing_in_progress"), "user_id").First(&conv, "id = ?", conversationID).Error
	if err != nil {
		return false, err
	}
	return conv.SummarizingInProgress, nil
}
