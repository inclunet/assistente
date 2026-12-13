package app

import (
	"assistente/internal/database"
	"assistente/internal/messaging"
	"assistente/internal/testutil/dbfixture"
	"assistente/internal/tools/invocationctx"
	"context"
	"gorm.io/gorm"
	"testing"
)

func TestChannelPluginAdmissionRevalidatesSenderInWriteTransaction(t *testing.T) {
	dbfixture.Open(t)
	db := database.DB()
	user := database.User{Username: "tester", PasswordHash: "test"}
	if err := db.Create(&user).Error; err != nil {
		t.Fatal(err)
	}
	ch := database.Channel{UserID: user.ID, Slug: "telegram", Type: "telegram", DisplayName: "Telegram", Enabled: true}
	if err := db.Create(&ch).Error; err != nil {
		t.Fatal(err)
	}
	contact := database.ChannelContact{UserID: user.ID, ExternalID: "123", ChannelID: ch.ID}
	if err := db.Create(&contact).Error; err != nil {
		t.Fatal(err)
	}
	conv := database.Conversation{UserID: user.ID, Channel: ch.Slug, ContactID: contact.ExternalID}
	if err := db.Create(&conv).Error; err != nil {
		t.Fatal(err)
	}
	ctx := invocationctx.With(database.WithUserID(t.Context(), user.ID), invocationctx.InvocationContext{Source: ch.Slug, ConversationID: conv.ID})
	life, cancel := context.WithCancel(t.Context())
	defer cancel()
	origin := messaging.ChannelInvocation{PairingID: contact.ID, Owner: user.ID, ChannelID: ch.ID, Channel: ch.Slug, Conversation: conv.ID, Contact: conv.ContactID, Registration: life}
	admit, err := channelPluginAdmission(ctx, origin)
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Transaction(func(tx *gorm.DB) error {
		if err := admit(tx, func() error { return nil }); err != nil {
			return err
		}
		if err := tx.Delete(&contact).Error; err != nil {
			return err
		}
		if err := admit(tx, func() error { t.Fatal("admitiu após remoção do contato"); return nil }); err == nil {
			t.Error("esperava recusa")
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	contact.ID = ""
	if err := db.Create(&contact).Error; err != nil {
		t.Fatal(err)
	}
	if _, err := channelPluginAdmission(ctx, origin); err == nil {
		t.Fatal("turno antigo herdou o novo pareamento")
	}
	origin.PairingID = contact.ID
	admit, err = channelPluginAdmission(ctx, origin)
	if err != nil {
		t.Fatal(err)
	}
	cancel()
	if err := admit.Check(); err == nil {
		t.Fatal("registro revogado")
	}
}
