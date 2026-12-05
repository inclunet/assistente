package database

import (
	"assistente/internal/turnlease"
	"context"
	"errors"
	"github.com/google/uuid"
	"gorm.io/gorm"
	"os"
	"path/filepath"
	"time"
)

// ConversationWriter conserva uma única execução do pipeline por conversa,
// inclusive entre processos. O caminho confirmado no banco é comum a aliases
// do SQLite e a processos com diretórios de cache diferentes.
type ConversationWriter struct {
	lease                   *turnlease.Lease
	repo                    *ChatTurnRepository
	createdHere             bool
	ctx                     context.Context
	conversationID, leaseID string
}

func (r *ChatTurnRepository) AcquireConversationWriter(ctx context.Context, conversationID string) (*ConversationWriter, error) {
	userID, err := RequireUserID(ctx)
	if err != nil {
		return nil, err
	}
	for {
		writer := &ConversationWriter{repo: r, ctx: context.WithoutCancel(ctx), conversationID: conversationID}
		err := r.transaction(ctx, func(tx *gorm.DB) error {
			var row struct{ LeaseID, LeasePath string }
			result := tx.Raw(`SELECT w.lease_id,w.lease_path FROM conversations c LEFT JOIN chat_conversation_writers w ON w.conversation_id=c.id WHERE c.id=? AND c.user_id=?`, conversationID, userID).Scan(&row)
			if result.Error != nil {
				return result.Error
			}
			if result.RowsAffected == 0 {
				return gorm.ErrRecordNotFound
			}
			if row.LeaseID != "" {
				// Se um processo morreu, o SO liberou este arquivo. Um arquivo ausente
				// não é prova de encerramento e não autoriza recriá-lo.
				lock, err := turnlease.Open(ctx, row.LeasePath, row.LeaseID)
				if err != nil {
					return err
				}
				writer.lease, writer.leaseID = lock, row.LeaseID
				return nil
			}
			id, err := uuid.NewV7()
			if err != nil {
				return err
			}
			writer.leaseID = id.String()
			// Usar a conexão da transação para obter o caminho evita reentrada no pool.
			var path string
			if err := tx.Raw("SELECT file FROM pragma_database_list WHERE name='main'").Scan(&path).Error; err != nil {
				return err
			}
			writer.lease, err = turnlease.Create(ctx, filepath.Join(filepath.Dir(path), ".assistente-chat-executions"), writer.leaseID)
			if err != nil {
				return err
			}
			writer.createdHere = true
			return tx.Exec("INSERT INTO chat_conversation_writers(conversation_id,lease_id,lease_path) VALUES (?,?,?)", conversationID, writer.leaseID, writer.lease.Path).Error
		})
		if err == nil {
			return writer, nil
		}
		if writer.lease != nil {
			_ = writer.lease.Close()
		} // COMMIT pode ser ambíguo.
		if !errors.Is(err, turnlease.ErrBusy) {
			return nil, err
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(200 * time.Millisecond):
		}
	}
}

func (w *ConversationWriter) Close() error {
	// Enquanto o registro for visível, somente este participante possui a trava.
	err := w.repo.transaction(w.ctx, func(tx *gorm.DB) error {
		return tx.Exec("DELETE FROM chat_conversation_writers WHERE conversation_id=? AND lease_id=?", w.conversationID, w.leaseID).Error
	})
	closeErr := w.lease.Close()
	if err != nil || closeErr != nil {
		return errors.Join(err, closeErr)
	}
	if w.createdHere {
		return os.Remove(w.lease.Path)
	}
	return nil
}

func migrateChatConversationWriters(db *gorm.DB) error {
	return db.Exec(`CREATE TABLE IF NOT EXISTS chat_conversation_writers (
   conversation_id TEXT PRIMARY KEY NOT NULL REFERENCES conversations(id) ON DELETE CASCADE,
   lease_id TEXT NOT NULL, lease_path TEXT NOT NULL
  )`).Error
}
