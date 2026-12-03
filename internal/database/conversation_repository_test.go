package database

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"

	"assistente/internal/sqlite"
	"gorm.io/gorm"
)

func TestGetConversationInfoRejectsEmptyIDBeforeQuery(t *testing.T) {
	testDB, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatalf("abrir banco: %v", err)
	}

	var queries atomic.Int32
	const callbackName = "test:count_empty_conversation_queries"
	if err := testDB.Callback().Query().Before("gorm:query").Register(callbackName, func(*gorm.DB) {
		queries.Add(1)
	}); err != nil {
		t.Fatalf("registrar callback: %v", err)
	}
	t.Cleanup(func() {
		_ = testDB.Callback().Query().Remove(callbackName)
	})

	repo := NewConversationRepository(testDB)
	ctx := WithUserID(context.Background(), "user-1")
	if _, err := repo.GetConversationInfoWithContext(ctx, " \t "); !errors.Is(err, ErrConversationIDRequired) {
		t.Fatalf("erro = %v, esperava ErrConversationIDRequired", err)
	}
	if got := queries.Load(); got != 0 {
		t.Fatalf("consultas SQL = %d, esperava zero", got)
	}
}

func TestGetConversationInfoKeepsUserScopePrecondition(t *testing.T) {
	repo := NewConversationRepository(&gorm.DB{})
	if _, err := repo.GetConversationInfoWithContext(context.Background(), ""); !errors.Is(err, ErrUserScopeRequired) {
		t.Fatalf("erro = %v, esperava ErrUserScopeRequired", err)
	}
}

func TestSetConversationProfileBelongsToDesktopConversation(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&Conversation{}); err != nil {
		t.Fatal(err)
	}
	repo := NewConversationRepository(db)
	ctx := WithUserID(context.Background(), "owner")
	for _, tc := range []struct {
		name, owner, channel, kind string
		allowed                    bool
	}{
		{"desktop", "owner", "wails", "", true},
		{"local", "owner", "", "", true},
		{"other_account", "other", "wails", "", false},
		{"channel", "owner", "telegram", "", false},
		{"subagent", "owner", "", "subagent", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			conversation := Conversation{UserID: tc.owner, Channel: tc.channel, Kind: tc.kind}
			if err := db.Create(&conversation).Error; err != nil {
				t.Fatal(err)
			}
			err := repo.SetConversationProfile(ctx, conversation.ID, "revisor")
			if tc.allowed && err != nil || !tc.allowed && !errors.Is(err, gorm.ErrRecordNotFound) {
				t.Fatalf("SetConversationProfile = %v", err)
			}
			if tc.allowed {
				err := repo.SetConversationProfile(ctx, conversation.ID, "revisor")
				if !errors.Is(err, ErrConversationProfileUnchanged) {
					t.Fatalf("seleção repetida: %v", err)
				}
			}
			got, err := repo.GetConversationInfoWithContext(WithUserID(context.Background(), tc.owner), conversation.ID)
			if err != nil {
				t.Fatal(err)
			}
			want := ""
			if tc.allowed {
				want = "revisor"
			}
			if got.ProfileSlug != want {
				t.Errorf("ProfileSlug = %q, esperado %q", got.ProfileSlug, want)
			}
		})
	}
	if err := repo.SetConversationProfile(context.Background(), "missing", "revisor"); !errors.Is(err, ErrUserScopeRequired) {
		t.Errorf("sem conta: %v", err)
	}
	if err := repo.SetConversationProfile(ctx, "", "revisor"); !errors.Is(err, ErrConversationIDRequired) {
		t.Errorf("sem conversa: %v", err)
	}
	if err := repo.SetConversationProfile(ctx, "missing", "revisor"); !errors.Is(err, gorm.ErrRecordNotFound) {
		t.Errorf("conversa inexistente: %v", err)
	}
}
