package controllers

import (
	"assistente/internal/database"
	"context"
)

func (c *ConversationsController) deleteTimelineWithinMaintenance(ctx context.Context, ids []string) ([]string, error) {
	write := func() ([]string, error) { return c.deleteWithinMaintenance(ctx, ids) }
	return c.projectDeletion(ctx, ids, write)
}

func (c *ConversationsController) projectDeletion(ctx context.Context, ids []string, write func() ([]string, error)) ([]string, error) {
	if c.deleteTimeline == nil {
		return write()
	}
	return c.deleteTimeline(ctx, ids, write)
}

// DeleteConfirmedConversations shares the UI deletion lifecycle. The caller guard holds
// the desktop session and workspace bindings stable only around the storage commit.
func (c *ConversationsController) DeleteConfirmedConversations(ctx context.Context, selected []database.ConfirmedConversation, guard func(func() error) error) ([]string, error) {
	ids := make([]string, 0, len(selected))
	for _, pick := range selected {
		ids = append(ids, pick.ID)
	}
	normalized, err := c.validateBatchDelete(ctx, ids)
	if err != nil {
		return nil, err
	}
	return c.deletePreparedConversations(ctx, normalized, func(ctx context.Context, ids []string) ([]string, error) {
		var deleted []string
		err := c.withMaintenance(ctx, func() error {
			var err error
			deleted, err = c.projectDeletion(ctx, ids, func() ([]string, error) {
				var committed []string
				err := guard(func() error {
					var err error
					committed, err = database.DeleteConfirmedConversationsWithinMaintenance(ctx, selected)
					return err
				})
				return committed, err
			})
			return err
		})
		return deleted, err
	})
}
