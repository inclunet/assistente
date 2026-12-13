package database

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"gorm.io/gorm"
	"time"
)

type CleanupConversation struct {
	ID           string `json:"id"`
	Title        string `json:"title"`
	LastActivity string `json:"last_activity"`
}

type CleanupPage struct {
	Conversations []CleanupConversation `json:"conversations"`
	NextCursor    string                `json:"next_cursor,omitempty"`
}

type cleanupCursor struct{ Before, Activity, ID string }

func migrateChatMessageActivityIndex(db *gorm.DB) error {
	applied, err := appliedMigrationVersions(db)
	if err != nil {
		return err
	}
	if !applied[19] {
		return errMigrationDeferred
	}
	return deferIfErr(db.Exec("CREATE INDEX IF NOT EXISTS idx_chat_messages_activity ON chat_messages(conversation_id, julianday(updated_at))").Error)
}

func cleanupRows(ctx context.Context, db *gorm.DB, user string) *gorm.DB {
	// Older writers do not necessarily touch the parent when a message changes.
	const activity = "strftime('%Y-%m-%dT%H:%M:%fZ',max(julianday(c.updated_at),coalesce((select julianday(m.updated_at) from chat_messages m where m.conversation_id=c.id order by julianday(m.updated_at) desc limit 1),0)))"
	return db.WithContext(ctx).Table("conversations AS c").Where("c.user_id = ?", user).Select("c.id,c.title," + activity + " AS last_activity")
}

func ListCleanupConversations(ctx context.Context, before time.Time, limit int, cursor string) (CleanupPage, error) {
	user, err := RequireUserID(ctx)
	if err != nil {
		return CleanupPage{}, err
	}
	if limit < 1 || limit > 100 {
		return CleanupPage{}, errors.New("limit must be between 1 and 100")
	}
	q := db.WithContext(ctx).Table("(?) AS candidates", cleanupRows(ctx, db, user))
	if before.Nanosecond()%int(time.Millisecond) != 0 {
		return CleanupPage{}, errors.New("before accepts at most millisecond precision")
	}
	cutoff := before.UTC().Format(time.RFC3339Nano)
	if !before.IsZero() {
		q = q.Where("julianday(last_activity) < julianday(?)", cutoff)
	}
	if cursor != "" {
		data, err := base64.RawURLEncoding.DecodeString(cursor)
		var c cleanupCursor
		if err != nil || json.Unmarshal(data, &c) != nil || c.Before != cutoff || c.ID == "" || c.Activity == "" {
			return CleanupPage{}, errors.New("invalid cursor for this activity filter")
		}
		q = q.Where("(last_activity,id) > (?,?)", c.Activity, c.ID)
	}
	result := CleanupPage{Conversations: []CleanupConversation{}}
	if err := q.Order("last_activity ASC,id ASC").Limit(limit + 1).Scan(&result.Conversations).Error; err != nil {
		return CleanupPage{}, err
	}
	if len(result.Conversations) > limit {
		result.Conversations = result.Conversations[:limit]
		last := result.Conversations[limit-1]
		data, _ := json.Marshal(cleanupCursor{cutoff, last.LastActivity, last.ID})
		result.NextCursor = base64.RawURLEncoding.EncodeToString(data)
	}
	return result, nil
}

type CleanupSelection struct {
	ID           string `json:"id"`
	LastActivity string `json:"last_activity"`
}
type ConfirmedConversation struct {
	CleanupConversation
	Revision string
}

func CaptureConversationCleanup(ctx context.Context, selection []CleanupSelection) ([]ConfirmedConversation, error) {
	user, err := RequireUserID(ctx)
	if err != nil {
		return nil, err
	}
	if len(selection) == 0 || len(selection) > 50 {
		return nil, errors.New("select between 1 and 50 conversations")
	}
	result := make([]ConfirmedConversation, 0, len(selection))
	seen := make(map[string]bool)
	err = db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		for _, pick := range selection {
			if pick.ID == "" || pick.LastActivity == "" || seen[pick.ID] {
				return errors.New("invalid or duplicate selection")
			}
			seen[pick.ID] = true
			var row CleanupConversation
			if err := cleanupRows(ctx, tx, user).Where("c.id = ?", pick.ID).Take(&row).Error; err != nil {
				return err
			}
			if row.LastActivity != pick.LastActivity {
				return ErrConversationContentChanged
			}
			revision, err := conversationContentRevisionTx(ctx, tx, pick.ID)
			if err != nil {
				return err
			}
			result = append(result, ConfirmedConversation{row, revision})
		}
		return nil
	})
	return result, err
}

// Called under lifecycle, maintenance and timeline gates.
func DeleteConfirmedConversationsWithinMaintenance(ctx context.Context, selected []ConfirmedConversation, admit func(*gorm.DB, func() error) error) ([]string, error) {
	ids := make([]string, 0, len(selected))
	if len(selected) == 0 {
		return nil, ErrConversationIDRequired
	}
	for _, pick := range selected {
		ids = append(ids, pick.ID)
	}
	err := WithSQLiteAdmittedCommit(ctx, db, "conversations.delete_confirmed", func(tx *gorm.DB) error {
		for _, pick := range selected {
			revision, err := conversationContentRevisionTx(ctx, tx, pick.ID)
			if err != nil {
				return err
			}
			if revision == "" || revision != pick.Revision {
				return ErrConversationContentChanged
			}
		}
		return deleteOwnedConversationsTx(ctx, tx, ids)
	}, admit)
	if err != nil {
		return nil, err
	}
	return ids, nil
}
