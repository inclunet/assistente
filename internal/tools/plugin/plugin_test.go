package plugin

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"assistente/internal/commandsecurity"
	"assistente/internal/database"
	"assistente/internal/plugins"
	"assistente/internal/sqlite"
	"gorm.io/gorm"
)

func TestListUsesInvocationAccountAndRechecksAdmission(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	conn, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	if err := db.AutoMigrate(&database.PluginInstallation{}); err != nil {
		t.Fatal(err)
	}
	for _, owner := range []string{"alice", "bob"} {
		if err := db.Create(&database.PluginInstallation{UserID: owner, Name: owner + "-plugin", Digest: owner + "-digest"}).Error; err != nil {
			t.Fatal(err)
		}
	}
	revoked := errors.New("session changed")
	var deny bool
	inventory := plugins.NewInventory(db)
	tool := New(func() *plugins.Inventory { return inventory }, func(context.Context) (commandsecurity.Admission, error) {
		return func(_ *gorm.DB, commit func() error) error {
			if deny {
				return revoked
			}
			return commit()
		}, nil
	})
	ctx := database.WithUserID(t.Context(), "alice")
	result, err := tool.Execute(ctx, json.RawMessage(`{"action":"list"}`))
	if err != nil || result.IsError || !strings.Contains(result.Content, "alice-plugin") || strings.Contains(result.Content, "bob-plugin") {
		t.Fatal(result, err)
	}
	deny = true
	result, err = tool.Execute(ctx, json.RawMessage(`{"action":"list"}`))
	if !errors.Is(err, revoked) || result.Content != "" {
		t.Fatal(result, err)
	}
}
