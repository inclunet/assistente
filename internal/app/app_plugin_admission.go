package app

import (
	"context"

	"assistente/internal/commandsecurity"
	"assistente/internal/database"
	"assistente/internal/messaging"
	"assistente/internal/tools/invocationctx"
	"gorm.io/gorm"
)

func (a *App) capturePluginInvocation(ctx context.Context) (commandsecurity.Admission, error) {
	origin, ok := messaging.ChannelInvocationFrom(ctx)
	if !ok {
		if messaging.ChannelTraceIDFromContext(ctx) != "" {
			return nil, database.ErrUserScopeRequired
		}
		return a.captureDialogAdmission(ctx)
	}
	return channelPluginAdmission(ctx, origin)
}

func channelPluginAdmission(ctx context.Context, origin messaging.ChannelInvocation) (commandsecurity.Admission, error) {
	user, err := database.RequireUserID(ctx)
	inv, ok := invocationctx.Get(ctx)
	if err != nil || !ok || user != origin.Owner || origin.PairingID == "" || origin.ChannelID == "" || origin.Conversation != inv.ConversationID || inv.Source != origin.Channel || origin.Registration == nil {
		return nil, database.ErrUserScopeRequired
	}
	ids := []string{origin.Contact}
	if origin.Username != "" {
		ids = append(ids, origin.Username)
	}
	lookup := func(tx *gorm.DB) (string, error) {
		if err := ctx.Err(); err != nil {
			return "", err
		}
		if err := origin.Registration.Err(); err != nil {
			return "", err
		}
		if tx == nil {
			tx = database.DB()
		}
		var row struct{ ID string }
		err := tx.WithContext(ctx).Model(&database.ChannelContact{}).Select("channel_contacts.id").
			Joins("JOIN channels ON channels.id = channel_contacts.channel_id").
			Joins("JOIN conversations ON conversations.user_id = channels.user_id AND conversations.channel = channels.slug").
			Where("channels.id = ? AND channels.user_id = ? AND channels.enabled = ? AND channels.slug = ?", origin.ChannelID, user, true, origin.Channel).
			Where("conversations.id = ? AND conversations.contact_id = ?", origin.Conversation, origin.Contact).
			Where("channel_contacts.id = ? AND (channel_contacts.external_id IN ? OR channel_contacts.username IN ?)", origin.PairingID, ids, ids).
			Take(&row).Error
		if err != nil {
			return "", err
		}
		return row.ID, nil
	}
	_, err = lookup(nil)
	if err != nil {
		return nil, err
	}
	return func(tx *gorm.DB, commit func() error) error {
		current, err := lookup(tx)
		if err != nil {
			return err
		}
		if current != origin.PairingID {
			return database.ErrUserScopeRequired
		}
		if err := origin.Registration.Err(); err != nil {
			return err
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		return commit()
	}, nil
}
