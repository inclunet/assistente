package database

import (
	"errors"
	"testing"
	"time"
)

func TestCleanupHistoryPageAndAtomicSelection(t *testing.T) {
	setupTestDB(t)
	ctx := testCtx()
	first := createTestConversation(t, "A")
	second := createTestConversation(t, "B")
	foreign, err := CreateConversationWithContext(WithUserID(ctx, "another"), "foreign", "")
	if err != nil {
		t.Fatal(err)
	}
	before := time.Now().Add(time.Hour).Truncate(time.Millisecond)
	if _, err := ListCleanupConversations(ctx, before.Add(time.Nanosecond), 1, ""); err == nil {
		t.Fatal("submillisecond cutoff accepted")
	}
	var picks []CleanupSelection
	cursor := ""
	for {
		page, err := ListCleanupConversations(ctx, before, 1, cursor)
		if err != nil {
			t.Fatal(err)
		}
		if len(page.Conversations) != 1 {
			t.Fatalf("%+v", page)
		}
		row := page.Conversations[0]
		picks = append(picks, CleanupSelection{row.ID, row.LastActivity})
		cursor = page.NextCursor
		if cursor == "" {
			break
		}
		if _, err := ListCleanupConversations(ctx, before.Add(time.Hour), 1, cursor); err == nil {
			t.Fatal("accepted changed filter")
		}
		if len(picks) > 2 {
			t.Fatal("pagination did not advance")
		}
	}
	if len(picks) != 2 || picks[0].ID == picks[1].ID {
		t.Fatal(picks)
	}
	if _, err := CaptureConversationCleanup(ctx, []CleanupSelection{{foreign.ID, picks[0].LastActivity}}); err == nil {
		t.Fatal("foreign conversation visible")
	}
	captured, err := CaptureConversationCleanup(ctx, picks)
	if err != nil {
		t.Fatal(err)
	}
	createTestMessage(t, second, "user", "new activity")
	if _, err = DeleteConfirmedConversationsWithinMaintenance(ctx, captured); !errors.Is(err, ErrConversationContentChanged) {
		t.Fatal(err)
	}
	if _, err := GetConversationInfoWithContext(ctx, first); err != nil {
		t.Fatal("partial deletion", err)
	}
	page, err := ListCleanupConversations(ctx, before, 10, "")
	if err != nil {
		t.Fatal(err)
	}
	picks = nil
	for _, row := range page.Conversations {
		picks = append(picks, CleanupSelection{row.ID, row.LastActivity})
	}
	captured, err = CaptureConversationCleanup(ctx, picks)
	if err != nil {
		t.Fatal(err)
	}
	ids, err := DeleteConfirmedConversationsWithinMaintenance(ctx, captured)
	if err != nil || len(ids) != 2 {
		t.Fatal(ids, err)
	}
	if _, err := GetConversationInfoWithContext(ctx, first); err == nil {
		t.Fatal("conversation still exists")
	}
}
