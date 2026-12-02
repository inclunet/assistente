package database

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"assistente/internal/sqlite"
	"gorm.io/gorm"
)

func setupTaskNotePaginationTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	previous := DB()
	testDB, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	sqlDB, err := testDB.DB()
	if err != nil {
		t.Fatal(err)
	}
	sqlDB.SetMaxOpenConns(1)
	if err := testDB.AutoMigrate(&TaskList{}, &Task{}, &TaskNote{}); err != nil {
		t.Fatal(err)
	}
	SetDB(testDB)
	t.Cleanup(func() {
		_ = sqlDB.Close()
		SetDB(previous)
	})
	return testDB
}

func seedTaskNotePage(t *testing.T, testDB *gorm.DB, userID, listID, taskID string, notes []TaskNote) {
	t.Helper()
	if err := testDB.Create(&TaskList{
		UUIDModel: UUIDModel{ID: listID},
		UserID:    userID,
		Title:     listID,
	}).Error; err != nil {
		t.Fatal(err)
	}
	if err := testDB.Create(&Task{
		UUIDModel:  UUIDModel{ID: taskID},
		TaskListID: listID,
		Title:      taskID,
		StatusID:   1,
	}).Error; err != nil {
		t.Fatal(err)
	}
	for i := range notes {
		notes[i].UserID = userID
		notes[i].TaskID = taskID
		if err := testDB.Create(&notes[i]).Error; err != nil {
			t.Fatal(err)
		}
	}
}

func stringFilter(value string) NullableStringFilter {
	return NullableStringFilter{Set: true, Value: &value}
}

func TestListTaskNotesPageWithContext_FiltersAndStableKeyset(t *testing.T) {
	testDB := setupTaskNotePaginationTestDB(t)
	base := time.Date(2026, 9, 5, 12, 0, 0, 0, time.UTC)
	seedTaskNotePage(t, testDB, "user-a", "list-a", "task-a", []TaskNote{
		{UUIDModel: UUIDModel{ID: "note-a", CreatedAt: base}, Type: TaskNoteCustomer, Content: "A", ExternalSource: "jira", ExternalID: "a", ExternalParentID: "thread-1"},
		{UUIDModel: UUIDModel{ID: "note-b", CreatedAt: base}, Type: TaskNoteCustomer, Content: "B", ExternalSource: "jira", ExternalID: "b", ExternalParentID: "thread-1"},
		{UUIDModel: UUIDModel{ID: "note-c", CreatedAt: base.Add(time.Minute)}, Type: TaskNoteInternal, Content: "C"},
		{UUIDModel: UUIDModel{ID: "note-d", CreatedAt: base.Add(2 * time.Minute)}, Type: TaskNoteCustomer, Content: "D", ExternalSource: "jira", ExternalID: "d", ExternalParentID: "thread-1"},
	})
	noteType := TaskNoteCustomer
	query := TaskNotePageQuery{
		TaskID:           ptrString("task-a"),
		Source:           stringFilter("jira"),
		Type:             &noteType,
		ExternalParentID: stringFilter("thread-1"),
		Limit:            2,
		Sort:             TaskSortCreatedAtAsc,
	}
	first, err := ListTaskNotesPageWithContext(WithUserID(context.Background(), "user-a"), query)
	if err != nil {
		t.Fatal(err)
	}
	if !first.HasMore || first.NextCursor == "" {
		t.Fatalf("expected continuation metadata, got %+v", first)
	}
	if got := []string{first.Notes[0].ID, first.Notes[1].ID}; got[0] != "note-a" || got[1] != "note-b" {
		t.Fatalf("unexpected stable order: %v", got)
	}
	query.Cursor = first.NextCursor
	second, err := ListTaskNotesPageWithContext(WithUserID(context.Background(), "user-a"), query)
	if err != nil {
		t.Fatal(err)
	}
	if second.HasMore || second.NextCursor != "" || len(second.Notes) != 1 || second.Notes[0].ID != "note-d" {
		t.Fatalf("unexpected second page: %+v", second)
	}
	exact, err := ListTaskNotesPageWithContext(WithUserID(context.Background(), "user-a"), TaskNotePageQuery{
		ExternalID: stringFilter("b"),
		Limit:      10,
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(exact.Notes) != 1 || exact.Notes[0].ID != "note-b" {
		t.Fatalf("external_id exact filter returned %+v", exact.Notes)
	}
}

func TestListTaskNotesPageWithContext_DescendingAndCursorBinding(t *testing.T) {
	testDB := setupTaskNotePaginationTestDB(t)
	base := time.Date(2026, 9, 5, 12, 0, 0, 0, time.UTC)
	seedTaskNotePage(t, testDB, "user-a", "list-a", "task-a", []TaskNote{
		{UUIDModel: UUIDModel{ID: "note-a", CreatedAt: base}, Type: TaskNoteInternal, Content: "A"},
		{UUIDModel: UUIDModel{ID: "note-b", CreatedAt: base.Add(time.Minute)}, Type: TaskNoteCustomer, Content: "B"},
	})
	query := TaskNotePageQuery{Limit: 1, Sort: TaskSortCreatedAtDesc}
	page, err := ListTaskNotesPageWithContext(WithUserID(context.Background(), "user-a"), query)
	if err != nil {
		t.Fatal(err)
	}
	if len(page.Notes) != 1 || page.Notes[0].ID != "note-b" {
		t.Fatalf("unexpected descending page: %+v", page)
	}
	query.Cursor = page.NextCursor
	query.Type = ptrTaskNoteType(TaskNoteCustomer)
	_, err = ListTaskNotesPageWithContext(WithUserID(context.Background(), "user-a"), query)
	if err == nil || !strings.Contains(err.Error(), "não corresponde") {
		t.Fatalf("expected cursor/filter mismatch, got %v", err)
	}
	if _, err := ListTaskNotesPageWithContext(WithUserID(context.Background(), "user-a"), TaskNotePageQuery{Cursor: "invalid", Limit: 10}); err == nil || !strings.Contains(err.Error(), "cursor inválido") {
		t.Fatalf("expected invalid cursor error, got %v", err)
	}
}

func TestListTaskNotesPageWithContext_NullFiltersAndUserScope(t *testing.T) {
	testDB := setupTaskNotePaginationTestDB(t)
	base := time.Date(2026, 9, 5, 12, 0, 0, 0, time.UTC)
	seedTaskNotePage(t, testDB, "user-a", "list-a", "task-a", []TaskNote{
		{UUIDModel: UUIDModel{ID: "note-local", CreatedAt: base}, Type: TaskNoteInternal, Content: "Local"},
		{UUIDModel: UUIDModel{ID: "note-external", CreatedAt: base.Add(time.Minute)}, Type: TaskNoteCustomer, Content: "External", ExternalSource: "jira", ExternalID: "c1"},
	})
	seedTaskNotePage(t, testDB, "user-b", "list-b", "task-b", []TaskNote{
		{UUIDModel: UUIDModel{ID: "note-private", CreatedAt: base}, Type: TaskNoteInternal, Content: "Private"},
	})
	if err := testDB.Exec(`
		UPDATE task_notes
		SET external_source = NULL, external_id = NULL, external_parent_id = NULL
		WHERE id = ?
	`, "note-local").Error; err != nil {
		t.Fatal(err)
	}
	page, err := ListTaskNotesPageWithContext(WithUserID(context.Background(), "user-a"), TaskNotePageQuery{
		Source:           NullableStringFilter{Set: true},
		ExternalID:       NullableStringFilter{Set: true},
		ExternalParentID: NullableStringFilter{Set: true},
		Limit:            10,
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(page.Notes) != 1 || page.Notes[0].ID != "note-local" {
		t.Fatalf("null filters should select local top-level note, got %+v", page.Notes)
	}
	all, err := ListTaskNotesPageWithContext(WithUserID(context.Background(), "user-a"), TaskNotePageQuery{Limit: 10})
	if err != nil {
		t.Fatal(err)
	}
	if len(all.Notes) != 2 {
		t.Fatalf("cross-user note leaked or own note missing: %+v", all.Notes)
	}
}

func TestEnsureTaskNotePaginationIndexes(t *testing.T) {
	testDB := setupTaskNotePaginationTestDB(t)
	if err := ensureTaskNotePaginationIndexes(testDB); err != nil {
		t.Fatal(err)
	}
	if err := ensureTaskNotePaginationIndexes(testDB); err != nil {
		t.Fatalf("index creation must be idempotent: %v", err)
	}
	var indexes []struct{ Name string }
	if err := testDB.Raw(`PRAGMA index_list('task_notes')`).Scan(&indexes).Error; err != nil {
		t.Fatal(err)
	}
	got := make(map[string]bool, len(indexes))
	for _, index := range indexes {
		got[index.Name] = true
	}
	for _, name := range []string{
		"idx_task_notes_created_id",
		"idx_task_notes_task_created_id",
		"idx_task_notes_source_created_id",
		"idx_task_notes_type_created_id",
		"idx_task_notes_external_id_created_id",
		"idx_task_notes_parent_created_id",
	} {
		if !got[name] {
			t.Fatalf("expected pagination index %q, got %v", name, got)
		}
	}
}

func ptrString(value string) *string {
	return &value
}

func ptrTaskNoteType(value TaskNoteType) *TaskNoteType {
	return &value
}

func TestTaskNoteBatchPaginationAndOwnership(t *testing.T) {
	db := setupTaskNotePaginationTestDB(t)
	ctx := WithUserID(t.Context(), "owner")
	base := time.Date(2026, 9, 5, 15, 0, 0, 0, time.FixedZone("local", -3*3600))
	notes := make([]TaskNote, 100)
	for i := range notes {
		notes[i] = TaskNote{UUIDModel: UUIDModel{ID: fmt.Sprintf("n%03d", i), CreatedAt: base}, Type: TaskNoteCustomer, Content: "ok", ExternalSource: "test", ExternalID: fmt.Sprint(i)}
	}
	seedTaskNotePage(t, db, "owner", "list", "first", notes)
	seedTaskNotePage(t, db, "owner", "other", "foreign-list", []TaskNote{{Content: "hidden"}})
	seedTaskNotePage(t, db, "other-user", "private", "foreign-user", []TaskNote{{Content: "hidden"}})
	for _, id := range []string{"second", "excluded"} {
		task := Task{UUIDModel: UUIDModel{ID: id}, TaskListID: "list", Title: id, StatusID: 1}
		if err := db.Create(&task).Error; err != nil {
			t.Fatal(err)
		}
		note := TaskNote{UUIDModel: UUIDModel{ID: id, CreatedAt: base.Add(time.Minute)}, TaskID: id, UserID: "owner", Content: id}
		if err := db.Create(&note).Error; err != nil {
			t.Fatal(err)
		}
	}
	q := TaskNotePageQuery{TaskListID: "list", TaskIDs: []string{"first", "second", "foreign-list", "foreign-user"}}
	page, err := ListTaskNotesPageWithContext(ctx, q)
	if err != nil || len(page.Notes) != 100 || !page.HasMore {
		t.Fatalf("first page: %d %v", len(page.Notes), err)
	}
	q.Cursor = page.NextCursor
	q.TaskIDs = []string{"foreign-user", " first ", "foreign-list", "first", "second"}
	next, err := ListTaskNotesPageWithContext(ctx, q)
	if err != nil || next.HasMore || len(next.Notes) != 1 || next.Notes[0].TaskID != "second" {
		t.Fatalf("continuation: %+v %v", next, err)
	}
	for _, changed := range []TaskNotePageQuery{{TaskListID: "other", TaskIDs: q.TaskIDs}, {TaskListID: "list", TaskIDs: []string{"first"}}, {TaskListID: "list", TaskIDs: q.TaskIDs, ExternalIDs: []string{"1"}}} {
		changed.Cursor = q.Cursor
		if _, err := ListTaskNotesPageWithContext(ctx, changed); err == nil {
			t.Fatal("accepted different selection")
		}
	}
	q.Cursor = ""
	q.ExternalIDs = []string{"1", "2", "missing"}
	q.Limit = 1
	first, err := ListTaskNotesPageWithContext(ctx, q)
	if err != nil || !first.HasMore {
		t.Fatal(first, err)
	}
	q.ExternalIDs = []string{"missing", "2", " 1 "}
	q.Cursor = first.NextCursor
	last, err := ListTaskNotesPageWithContext(ctx, q)
	if err != nil || len(last.Notes) != 1 || last.HasMore || last.Notes[0].ID == first.Notes[0].ID {
		t.Fatal(last, err)
	}
	denied, err := ListTaskNotesPageWithContext(WithUserID(t.Context(), "other-user"), TaskNotePageQuery{TaskListID: "list", TaskIDs: []string{"first", "foreign-user"}})
	if err != nil || len(denied.Notes) != 0 {
		t.Fatal(denied, err)
	}
}
