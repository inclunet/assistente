package database

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"assistente/internal/sqlite"
	"gorm.io/gorm"
)

func setupTaskPaginationTestDB(t *testing.T) *gorm.DB {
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
	if err := testDB.AutoMigrate(&TaskList{}, &TaskListWorkflow{}, &Task{}); err != nil {
		t.Fatal(err)
	}
	SetDB(testDB)
	t.Cleanup(func() {
		_ = sqlDB.Close()
		SetDB(previous)
	})
	return testDB
}

func TestListTasksPageWithContext_KeysetStatusAndStableTieBreaker(t *testing.T) {
	testDB := setupTaskPaginationTestDB(t)
	ctx := WithUserID(context.Background(), "user-a")
	list := TaskList{UUIDModel: UUIDModel{ID: "list-a"}, UserID: "user-a", Title: "Fila"}
	if err := testDB.Create(&list).Error; err != nil {
		t.Fatal(err)
	}

	base := time.Date(2026, 9, 5, 12, 0, 0, 0, time.UTC)
	tasks := []Task{
		{UUIDModel: UUIDModel{ID: "task-a", CreatedAt: base}, TaskListID: list.ID, Title: "A", StatusID: 1},
		{UUIDModel: UUIDModel{ID: "task-b", CreatedAt: base}, TaskListID: list.ID, Title: "B", StatusID: 1},
		{UUIDModel: UUIDModel{ID: "task-c", CreatedAt: base.Add(time.Minute)}, TaskListID: list.ID, Title: "C", StatusID: 2},
		{UUIDModel: UUIDModel{ID: "task-d", CreatedAt: base.Add(2 * time.Minute)}, TaskListID: list.ID, Title: "D", StatusID: 1},
	}
	for i := range tasks {
		if err := testDB.Create(&tasks[i]).Error; err != nil {
			t.Fatal(err)
		}
	}

	statusID := 1
	first, err := ListTasksPageWithContext(ctx, TaskPageQuery{
		TaskListID: list.ID,
		StatusID:   &statusID,
		Limit:      2,
		Sort:       TaskSortCreatedAtAsc,
	})
	if err != nil {
		t.Fatal(err)
	}
	if !first.HasMore || first.NextCursor == "" {
		t.Fatalf("expected first page metadata, got %+v", first)
	}
	if got := []string{first.Tasks[0].ID, first.Tasks[1].ID}; got[0] != "task-a" || got[1] != "task-b" {
		t.Fatalf("unexpected first page order: %v", got)
	}

	second, err := ListTasksPageWithContext(ctx, TaskPageQuery{
		TaskListID: list.ID,
		StatusID:   &statusID,
		Limit:      2,
		Sort:       TaskSortCreatedAtAsc,
		Cursor:     first.NextCursor,
	})
	if err != nil {
		t.Fatal(err)
	}
	if second.HasMore || second.NextCursor != "" || len(second.Tasks) != 1 || second.Tasks[0].ID != "task-d" {
		t.Fatalf("unexpected second page: %+v", second)
	}
}

func TestListTasksPageWithContext_DescendingAndCursorBinding(t *testing.T) {
	testDB := setupTaskPaginationTestDB(t)
	ctx := WithUserID(context.Background(), "user-a")
	list := TaskList{UUIDModel: UUIDModel{ID: "list-a"}, UserID: "user-a", Title: "Fila"}
	if err := testDB.Create(&list).Error; err != nil {
		t.Fatal(err)
	}
	base := time.Date(2026, 9, 5, 12, 0, 0, 0, time.UTC)
	for _, task := range []Task{
		{UUIDModel: UUIDModel{ID: "task-a", CreatedAt: base}, TaskListID: list.ID, Title: "A", StatusID: 1},
		{UUIDModel: UUIDModel{ID: "task-b", CreatedAt: base.Add(time.Minute)}, TaskListID: list.ID, Title: "B", StatusID: 1},
	} {
		if err := testDB.Create(&task).Error; err != nil {
			t.Fatal(err)
		}
	}
	page, err := ListTasksPageWithContext(ctx, TaskPageQuery{
		TaskListID: list.ID,
		Limit:      1,
		Sort:       TaskSortCreatedAtDesc,
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(page.Tasks) != 1 || page.Tasks[0].ID != "task-b" {
		t.Fatalf("unexpected descending page: %+v", page)
	}
	_, err = ListTasksPageWithContext(ctx, TaskPageQuery{
		TaskListID: list.ID,
		Limit:      1,
		Sort:       TaskSortCreatedAtAsc,
		Cursor:     page.NextCursor,
	})
	if err == nil || !strings.Contains(err.Error(), "não corresponde") {
		t.Fatalf("expected cursor binding error, got %v", err)
	}
}

func TestListTasksPageWithContext_UpdatedAtDescending(t *testing.T) {
	testDB := setupTaskPaginationTestDB(t)
	ctx := WithUserID(context.Background(), "user-a")
	for _, id := range []string{"list-a", "list-b"} {
		if err := testDB.Create(&TaskList{UUIDModel: UUIDModel{ID: id}, UserID: "user-a", Title: id}).Error; err != nil {
			t.Fatal(err)
		}
	}
	base := time.Date(2026, 9, 5, 12, 0, 0, 123456789, time.UTC)
	tasks := []Task{
		{UUIDModel: UUIDModel{ID: "old-a", CreatedAt: base, UpdatedAt: base.Add(4 * time.Hour)}, TaskListID: "list-a", StatusID: 1},
		{UUIDModel: UUIDModel{ID: "old-b", CreatedAt: base.Add(time.Minute), UpdatedAt: base.Add(4 * time.Hour)}, TaskListID: "list-a", StatusID: 1},
		{UUIDModel: UUIDModel{ID: "newest-created", CreatedAt: base.Add(time.Hour), UpdatedAt: base.Add(2 * time.Hour)}, TaskListID: "list-a", StatusID: 1},
		{UUIDModel: UUIDModel{ID: "other-status", CreatedAt: base, UpdatedAt: base.Add(5 * time.Hour)}, TaskListID: "list-a", StatusID: 2},
		{UUIDModel: UUIDModel{ID: "other-list", CreatedAt: base, UpdatedAt: base.Add(5 * time.Hour)}, TaskListID: "list-b", StatusID: 1},
	}
	if err := testDB.Create(&tasks).Error; err != nil {
		t.Fatal(err)
	}

	status := 1
	q := TaskPageQuery{TaskListID: "list-a", StatusID: &status, Limit: 1, Sort: TaskSortUpdatedAtDesc}
	for i, want := range []string{"old-b", "old-a", "newest-created"} {
		page, err := ListTasksPageWithContext(ctx, q)
		if err != nil {
			t.Fatal(err)
		}
		hasMore := i < 2
		if page.TotalCount != 3 || len(page.Tasks) != 1 || page.Tasks[0].ID != want ||
			page.HasMore != hasMore || (page.NextCursor != "") != hasMore {
			t.Fatalf("página %d: esperava %q e has_more=%v, veio %+v", i+1, want, hasMore, page)
		}
		if i == 0 {
			otherStatus := 2
			for _, mismatch := range []TaskPageQuery{
				{TaskListID: "list-b", StatusID: &status, Sort: q.Sort},
				{TaskListID: q.TaskListID, StatusID: &otherStatus, Sort: q.Sort},
				{TaskListID: q.TaskListID, Sort: q.Sort},
				{TaskListID: q.TaskListID, StatusID: &status, Codes: []string{"new"}, Sort: q.Sort},
				{TaskListID: q.TaskListID, StatusID: &status, Sort: TaskSortCreatedAtDesc},
			} {
				mismatch.Cursor = page.NextCursor
				if _, err := ListTasksPageWithContext(ctx, mismatch); err == nil || !strings.Contains(err.Error(), "cursor não corresponde") {
					t.Fatalf("consulta com origem do cursor incompatível: %+v, erro=%v", mismatch, err)
				}
			}
		}
		q.Cursor = page.NextCursor
	}
}

func TestListTasksPageWithContext_UpdatedAtUsesStoredKeyIncludingNull(t *testing.T) {
	testDB := setupTaskPaginationTestDB(t)
	ctx := WithUserID(context.Background(), "user-a")
	list := TaskList{UUIDModel: UUIDModel{ID: "list-a"}, UserID: "user-a", Title: "Fila"}
	if err := testDB.Create(&list).Error; err != nil {
		t.Fatal(err)
	}
	for _, row := range []struct {
		id  string
		key any
	}{{"legacy-b", "2026-09-05"}, {"legacy-a", "2026-09-05"}, {"null-a", nil}, {"null-b", nil}} {
		task := Task{UUIDModel: UUIDModel{ID: row.id}, TaskListID: list.ID, StatusID: 1}
		if err := testDB.Create(&task).Error; err != nil {
			t.Fatal(err)
		}
		if err := testDB.Model(&task).UpdateColumn("updated_at", row.key).Error; err != nil {
			t.Fatal(err)
		}
	}

	q := TaskPageQuery{TaskListID: list.ID, Sort: TaskSortUpdatedAtDesc, Limit: 1}
	var ids []string
	for range 4 {
		page, err := ListTasksPageWithContext(ctx, q)
		if err != nil || len(page.Tasks) != 1 {
			t.Fatalf("página inválida: %+v, erro=%v", page, err)
		}
		ids = append(ids, page.Tasks[0].ID)
		q.Cursor = page.NextCursor
		if !page.HasMore {
			break
		}
	}
	if want := []string{"legacy-b", "legacy-a", "null-b", "null-a"}; !slices.Equal(ids, want) || q.Cursor != "" {
		t.Fatalf("ordem das chaves legadas e nulas: %v, cursor final=%q", ids, q.Cursor)
	}
}

func TestListTasksPageWithContext_AcceptsLegacyCursors(t *testing.T) {
	testDB := setupTaskPaginationTestDB(t)
	ctx := WithUserID(context.Background(), "user-a")
	list := TaskList{UUIDModel: UUIDModel{ID: "list-a"}, UserID: "user-a", Title: "Fila"}
	if err := testDB.Create(&list).Error; err != nil {
		t.Fatal(err)
	}
	base := time.Date(2026, 9, 5, 12, 0, 0, 0, time.UTC)
	tasks := []Task{
		{UUIDModel: UUIDModel{ID: "task-a", CreatedAt: base}, TaskListID: list.ID, StatusID: 1, Order: 1},
		{UUIDModel: UUIDModel{ID: "task-b", CreatedAt: base.Add(time.Minute)}, TaskListID: list.ID, StatusID: 1, Order: 2},
	}
	if err := testDB.Create(&tasks).Error; err != nil {
		t.Fatal(err)
	}

	for _, tc := range []struct {
		sort     string
		rootOnly bool
		raw      string
		want     string
	}{
		{"", false, `{"v":1,"task_list_id":"list-a","sort":"created_at:asc","created_at":"2026-09-05T12:00:00Z","id":"task-a"}`, "task-b"},
		{TaskSortCreatedAtDesc, false, `{"v":1,"task_list_id":"list-a","sort":"created_at:desc","created_at":"2026-09-05T12:01:00Z","id":"task-b"}`, "task-a"},
		{TaskSortOrderAsc, true, `{"v":1,"task_list_id":"list-a","sort":"order:asc","created_at":"","order":1,"root_only":true,"id":"task-a"}`, "task-b"},
	} {
		page, err := ListTasksPageWithContext(ctx, TaskPageQuery{
			TaskListID: list.ID, Sort: tc.sort, RootOnly: tc.rootOnly,
			Cursor: base64.RawURLEncoding.EncodeToString([]byte(tc.raw)),
		})
		if err != nil || len(page.Tasks) != 1 || page.Tasks[0].ID != tc.want || page.HasMore {
			t.Fatalf("cursor legado (%q): página=%+v, erro=%v", tc.sort, page, err)
		}
	}
}

func TestListTasksPageWithContext_RetriesContinuation(t *testing.T) {
	for _, sort := range []string{TaskSortCreatedAtDesc, TaskSortUpdatedAtDesc} {
		t.Run(sort, func(t *testing.T) {
			testDB := setupTaskPaginationTestDB(t)
			ctx := WithUserID(context.Background(), "user-a")
			list := TaskList{UUIDModel: UUIDModel{ID: "list-a"}, UserID: "user-a", Title: "Fila"}
			if err := testDB.Create(&list).Error; err != nil {
				t.Fatal(err)
			}
			base := time.Date(2026, 9, 5, 12, 0, 0, 0, time.UTC)
			tasks := []Task{
				{UUIDModel: UUIDModel{ID: "task-a", CreatedAt: base, UpdatedAt: base}, TaskListID: list.ID, StatusID: 1},
				{UUIDModel: UUIDModel{ID: "task-b", CreatedAt: base, UpdatedAt: base}, TaskListID: list.ID, StatusID: 1},
			}
			if err := testDB.Create(&tasks).Error; err != nil {
				t.Fatal(err)
			}
			q := TaskPageQuery{TaskListID: list.ID, Limit: 1, Sort: sort}
			first, err := ListTasksPageWithContext(ctx, q)
			if err != nil || first.NextCursor == "" {
				t.Fatalf("primeira página: %+v, erro=%v", first, err)
			}
			var attempts int
			if err := testDB.Callback().Query().Before("gorm:query").Register("test:busy_task_page", func(tx *gorm.DB) {
				if tx.Statement.Table == "tasks" && tx.Error == nil {
					attempts++
					if attempts == 1 {
						_ = tx.AddError(errors.New("database is locked (SQLITE_BUSY)"))
					}
				}
			}); err != nil {
				t.Fatal(err)
			}

			q.Cursor = first.NextCursor
			next, err := ListTasksPageWithContext(ctx, q)
			if err != nil || attempts < 2 || len(next.Tasks) != 1 || next.Tasks[0].ID != "task-a" || next.HasMore {
				t.Fatalf("continuação após SQLITE_BUSY: página=%+v, tentativas=%d, erro=%v", next, attempts, err)
			}
		})
	}
}

func TestListTasksPageWithContext_EnforcesUserScope(t *testing.T) {
	testDB := setupTaskPaginationTestDB(t)
	otherList := TaskList{UUIDModel: UUIDModel{ID: "list-b"}, UserID: "user-b", Title: "Privada"}
	if err := testDB.Create(&otherList).Error; err != nil {
		t.Fatal(err)
	}
	if err := testDB.Create(&Task{
		UUIDModel:  UUIDModel{ID: "task-private"},
		TaskListID: otherList.ID,
		Title:      "Segredo",
		StatusID:   1,
	}).Error; err != nil {
		t.Fatal(err)
	}

	_, err := ListTasksPageWithContext(WithUserID(context.Background(), "user-a"), TaskPageQuery{
		TaskListID: otherList.ID,
		Limit:      10,
	})
	if err == nil {
		t.Fatal("expected cross-user query to fail")
	}
}

func TestListTasksPageWithContext_RootOrderPaginationPreservesHierarchyAndCompleteness(t *testing.T) {
	testDB := setupTaskPaginationTestDB(t)
	ctx := WithUserID(context.Background(), "user-a")
	list := TaskList{UUIDModel: UUIDModel{ID: "list-a"}, UserID: "user-a", Title: "Fila"}
	if err := testDB.Create(&list).Error; err != nil {
		t.Fatal(err)
	}
	if err := testDB.Create(&TaskListWorkflow{TaskListID: list.ID, Statuses: "[]", AllowedTransitions: "{}"}).Error; err != nil {
		t.Fatal(err)
	}
	for _, task := range []Task{
		{UUIDModel: UUIDModel{ID: "root-c"}, TaskListID: list.ID, Title: "C", StatusID: 1, Order: 2},
		{UUIDModel: UUIDModel{ID: "root-a"}, TaskListID: list.ID, Title: "A", StatusID: 1, Order: 0},
		{UUIDModel: UUIDModel{ID: "root-b"}, TaskListID: list.ID, Title: "B", StatusID: 1, Order: 1},
		{UUIDModel: UUIDModel{ID: "child-a"}, TaskListID: list.ID, Title: "A.1", StatusID: 1, ParentID: stringPointer("root-a"), Order: 0},
	} {
		if err := testDB.Create(&task).Error; err != nil {
			t.Fatal(err)
		}
	}

	first, err := ListTasksPageWithContext(ctx, TaskPageQuery{
		TaskListID: list.ID,
		Limit:      2,
		Sort:       TaskSortOrderAsc,
		RootOnly:   true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if first.TotalCount != 3 || !first.HasMore || len(first.Tasks) != 2 {
		t.Fatalf("metadados incompletos na primeira página: %+v", first)
	}
	if first.Tasks[0].ID != "root-a" || first.Tasks[1].ID != "root-b" {
		t.Fatalf("ordem visual não preservada: %v, %v", first.Tasks[0].ID, first.Tasks[1].ID)
	}
	if len(first.Tasks[0].Subtasks) != 1 || first.Tasks[0].Subtasks[0].ID != "child-a" {
		t.Fatalf("subtasks da raiz não foram preservadas: %+v", first.Tasks[0].Subtasks)
	}

	second, err := ListTasksPageWithContext(ctx, TaskPageQuery{
		TaskListID: list.ID,
		Limit:      2,
		Sort:       TaskSortOrderAsc,
		RootOnly:   true,
		Cursor:     first.NextCursor,
	})
	if err != nil {
		t.Fatal(err)
	}
	if second.TotalCount != 3 || second.HasMore || len(second.Tasks) != 1 || second.Tasks[0].ID != "root-c" {
		t.Fatalf("segunda página não completou a lista: %+v", second)
	}
}

func TestListTasksPageWithContext_PreservesArbitraryHierarchyWithoutNPlusOne(t *testing.T) {
	testDB := setupTaskPaginationTestDB(t)
	ctx := WithUserID(context.Background(), "user-a")
	list := TaskList{UUIDModel: UUIDModel{ID: "list-a"}, UserID: "user-a", Title: "Fila"}
	if err := testDB.Create(&list).Error; err != nil {
		t.Fatal(err)
	}
	parent := func(id string) *string { return &id }
	for _, task := range []Task{
		{UUIDModel: UUIDModel{ID: "root"}, TaskListID: list.ID, Title: "Raiz", StatusID: 1, Order: 0},
		{UUIDModel: UUIDModel{ID: "child"}, TaskListID: list.ID, Title: "Filha", StatusID: 1, ParentID: parent("root"), Order: 0},
		{UUIDModel: UUIDModel{ID: "grandchild"}, TaskListID: list.ID, Title: "Neta", StatusID: 1, ParentID: parent("child"), Order: 0},
		{UUIDModel: UUIDModel{ID: "great-grandchild"}, TaskListID: list.ID, Title: "Bisneta", StatusID: 1, ParentID: parent("grandchild"), Order: 0},
	} {
		if err := testDB.Create(&task).Error; err != nil {
			t.Fatal(err)
		}
	}

	page, err := ListTasksPageWithContext(ctx, TaskPageQuery{
		TaskListID: list.ID,
		Limit:      1,
		Sort:       TaskSortOrderAsc,
		RootOnly:   true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if got := page.Tasks[0].Subtasks[0].Subtasks[0].Subtasks[0].ID; got != "great-grandchild" {
		t.Fatalf("hierarquia profunda incompleta: %s", got)
	}
}

func TestGetAllTaskListsWithContext_ProjectsCountsWithoutTasks(t *testing.T) {
	testDB := setupTaskPaginationTestDB(t)
	ctx := WithUserID(context.Background(), "user-a")
	for _, list := range []TaskList{
		{UUIDModel: UUIDModel{ID: "list-a"}, UserID: "user-a", Title: "A"},
		{UUIDModel: UUIDModel{ID: "list-b"}, UserID: "user-a", Title: "B"},
	} {
		if err := testDB.Create(&list).Error; err != nil {
			t.Fatal(err)
		}
	}
	tasks := make([]Task, 2507)
	for i := range tasks {
		listID := "list-a"
		if i >= 2500 {
			listID = "list-b"
		}
		tasks[i] = Task{TaskListID: listID, Title: "Task", StatusID: 1, Order: i}
	}
	if err := testDB.CreateInBatches(tasks, 250).Error; err != nil {
		t.Fatal(err)
	}
	parentID := tasks[0].ID
	if err := testDB.Create(&Task{
		TaskListID: "list-a", ParentID: &parentID, Title: "Subtask", StatusID: 1,
	}).Error; err != nil {
		t.Fatal(err)
	}

	lists, err := GetAllTaskListsWithContext(ctx)
	if err != nil {
		t.Fatal(err)
	}
	counts := make(map[string]int64, len(lists))
	for _, list := range lists {
		if list.Tasks != nil {
			t.Fatalf("catálogo hidratou tasks da lista %s", list.ID)
		}
		counts[list.ID] = list.TaskCount
	}
	if counts["list-a"] != 2500 || counts["list-b"] != 7 {
		t.Fatalf("contagens agregadas incorretas: %v", counts)
	}
}

func TestConversationTaskListProjectionIsBoundedAndOrdered(t *testing.T) {
	testDB := setupTaskPaginationTestDB(t)
	ctx := WithUserID(context.Background(), "user-a")
	conversationID := "conversation-a"
	listIDs := []string{"list-a", "list-b"}
	for _, listID := range listIDs {
		list := TaskList{
			UUIDModel:      UUIDModel{ID: listID},
			UserID:         "user-a",
			Title:          listID,
			ConversationID: &conversationID,
		}
		if err := testDB.Create(&list).Error; err != nil {
			t.Fatal(err)
		}
		for i := 0; i < 150; i++ {
			if err := testDB.Create(&Task{
				TaskListID: list.ID, Title: fmt.Sprintf("Task %d", i), StatusID: 1, Order: i,
			}).Error; err != nil {
				t.Fatal(err)
			}
		}
	}

	lists, err := GetTaskListsByConversationIDWithContext(ctx, conversationID)
	if err != nil {
		t.Fatal(err)
	}
	if len(lists) != 2 {
		t.Fatalf("projeção de listas inesperada: %+v", lists)
	}
	for _, list := range lists {
		if list.TaskCount != 150 || list.Tasks != nil {
			t.Fatalf("projeção de lista inesperada: %+v", list)
		}
	}
	tasks, err := GetTaskListContextTasksWithContext(ctx, listIDs, 25)
	if err != nil {
		t.Fatal(err)
	}
	if len(tasks) != 50 || tasks[0].TaskListID != "list-a" || tasks[24].Order != 24 ||
		tasks[25].TaskListID != "list-b" || tasks[49].Order != 24 {
		t.Fatalf("projeção de contexto inesperada: len=%d first=%+v last=%+v", len(tasks), tasks[0], tasks[len(tasks)-1])
	}
}

func TestTaskListContextProjectionPropagatesCancellation(t *testing.T) {
	setupTaskPaginationTestDB(t)
	ctx, cancel := context.WithCancel(WithUserID(context.Background(), "user-a"))
	cancel()

	if _, err := GetTaskListContextTasksWithContext(ctx, []string{"list-a"}, 10); err == nil {
		t.Fatal("projeção deveria propagar cancelamento do contexto")
	}
}

func TestGetTaskListMetadataWithContext_DoesNotHydrateTasks(t *testing.T) {
	testDB := setupTaskPaginationTestDB(t)
	ctx := WithUserID(context.Background(), "user-a")
	list := TaskList{UUIDModel: UUIDModel{ID: "list-a"}, UserID: "user-a", Title: "Fila"}
	if err := testDB.Create(&list).Error; err != nil {
		t.Fatal(err)
	}
	if err := testDB.Create(&TaskListWorkflow{TaskListID: list.ID, Statuses: "[]", AllowedTransitions: "{}"}).Error; err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 150; i++ {
		if err := testDB.Create(&Task{TaskListID: list.ID, Title: "Task", StatusID: 1, Order: i}).Error; err != nil {
			t.Fatal(err)
		}
	}

	metadata, err := GetTaskListMetadataWithContext(ctx, list.ID)
	if err != nil {
		t.Fatal(err)
	}
	if metadata.Workflow == nil {
		t.Fatal("workflow ausente no read model de metadados")
	}
	if metadata.Tasks != nil {
		t.Fatalf("read model hidratou tasks indevidamente: %d", len(metadata.Tasks))
	}
	if metadata.TaskCount != 150 {
		t.Fatalf("read model perdeu contagem de cards: %d", metadata.TaskCount)
	}
}

func stringPointer(value string) *string {
	return &value
}

func TestListTasksPageWithContext_RetriesMetadataReadDuringTransientLock(t *testing.T) {
	path := t.TempDir() + "/task-page-retry.db"
	testDB, cleanup := openSQLitePolicyTestDB(t, "file:"+path+"?_pragma=busy_timeout(1)&_pragma=journal_mode(DELETE)")
	defer cleanup()
	if err := testDB.AutoMigrate(&TaskList{}, &Task{}); err != nil {
		t.Fatal(err)
	}
	restore := SetDB(testDB)
	defer restore()

	ctx := WithUserID(context.Background(), "user-a")
	list := TaskList{UUIDModel: UUIDModel{ID: "list-a"}, UserID: "user-a", Title: "Fila"}
	if err := testDB.Create(&list).Error; err != nil {
		t.Fatal(err)
	}
	if err := testDB.Create(&Task{
		UUIDModel:  UUIDModel{ID: "task-a"},
		TaskListID: list.ID,
		Title:      "A",
		StatusID:   1,
	}).Error; err != nil {
		t.Fatal(err)
	}

	sqlDB, err := testDB.DB()
	if err != nil {
		t.Fatal(err)
	}
	lockConn, err := sqlDB.Conn(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = lockConn.Close() }()
	if _, err := lockConn.ExecContext(ctx, "BEGIN EXCLUSIVE"); err != nil {
		t.Fatal(err)
	}
	defer func() { _, _ = lockConn.ExecContext(ctx, "ROLLBACK") }()

	released := make(chan struct{})
	go func() {
		time.Sleep(90 * time.Millisecond)
		_, _ = lockConn.ExecContext(ctx, "COMMIT")
		close(released)
	}()

	started := time.Now()
	page, err := ListTasksPageWithContext(ctx, TaskPageQuery{TaskListID: list.ID, Limit: 10})
	if err != nil {
		t.Fatalf("paged read should recover from transient metadata lock: %v", err)
	}
	<-released
	if elapsed := time.Since(started); elapsed < 50*time.Millisecond {
		t.Fatalf("read completed too quickly (%s), metadata retry path was not exercised", elapsed)
	}
	if len(page.Tasks) != 1 || page.Tasks[0].ID != "task-a" {
		t.Fatalf("unexpected page after retry: %+v", page)
	}
}

func TestEnsureTaskPaginationIndexes(t *testing.T) {
	testDB := setupTaskPaginationTestDB(t)
	if err := ensureTaskPaginationIndexes(testDB); err != nil {
		t.Fatal(err)
	}
	if err := ensureTaskPaginationIndexes(testDB); err != nil {
		t.Fatalf("index creation must be idempotent: %v", err)
	}
	var indexes []struct {
		Name string
	}
	if err := testDB.Raw(`PRAGMA index_list('tasks')`).Scan(&indexes).Error; err != nil {
		t.Fatal(err)
	}
	got := make(map[string]bool, len(indexes))
	for _, index := range indexes {
		got[index.Name] = true
	}
	for _, name := range []string{"idx_tasks_list_created_id", "idx_tasks_list_status_created_id", "idx_tasks_list_parent_order"} {
		if !got[name] {
			t.Fatalf("expected pagination index %q, got %v", name, got)
		}
	}
}

func TestTaskUpdatedAtIndexMigrationSupportsStatusPages(t *testing.T) {
	testDB := setupTaskPaginationTestDB(t)
	if err := ensureTaskPaginationIndexes(testDB); err != nil {
		t.Fatal(err)
	}
	migrationIndex := slices.IndexFunc(schemaMigrations, func(step migration) bool {
		return step.Name == "task_status_updated_at_index"
	})
	if migrationIndex < 0 {
		t.Fatal("migração do índice de updated_at não encontrada")
	}
	steps := schemaMigrations[migrationIndex : migrationIndex+1]
	var attempts int
	if err := testDB.Callback().Raw().Before("gorm:raw").Register("test:busy_task_updated_at_index", func(tx *gorm.DB) {
		if strings.Contains(tx.Statement.SQL.String(), "CREATE INDEX IF NOT EXISTS idx_tasks_list_status_updated_id") {
			attempts++
			if attempts == 1 {
				_ = tx.AddError(errors.New("database is locked (SQLITE_BUSY)"))
			}
		}
	}); err != nil {
		t.Fatal(err)
	}
	if err := runMigrationList(testDB, phasePostAutoMigrate, steps); err != nil {
		t.Fatalf("falha no índice auxiliar não deve bloquear o startup: %v", err)
	}
	if versions := schemaMigrationRows(t, testDB); attempts != 1 || len(versions) != 0 {
		t.Fatalf("migração adiada foi registrada: tentativas=%d, versões=%v", attempts, versions)
	}
	for range 2 {
		if err := runMigrationList(testDB, phasePostAutoMigrate, steps); err != nil {
			t.Fatal(err)
		}
	}
	if versions := schemaMigrationRows(t, testDB); attempts != 2 || !slices.Equal(versions, []int{steps[0].Version}) {
		t.Fatalf("retry do índice: tentativas=%d, versões=%v", attempts, versions)
	}
	for _, continuation := range []string{
		"",
		" AND (tasks.updated_at, tasks.id) < ('2026-09-05', 'task-a')",
		" AND tasks.updated_at IS NULL",
		" AND tasks.updated_at IS NULL AND tasks.id < 'task-a'",
	} {
		var plan []struct{ Detail string }
		if err := testDB.Raw(`EXPLAIN QUERY PLAN SELECT tasks.*, CAST(tasks.updated_at AS TEXT) AS updated_at_key FROM tasks
			JOIN task_lists ON task_lists.id = tasks.task_list_id
			WHERE task_lists.user_id = 'user-a' AND tasks.task_list_id = 'list-a' AND tasks.status_id = 1` +
			continuation + " ORDER BY tasks.updated_at DESC, tasks.id DESC LIMIT 101").Scan(&plan).Error; err != nil {
			t.Fatal(err)
		}
		var usesIndex bool
		for _, row := range plan {
			usesIndex = usesIndex || strings.Contains(row.Detail, "idx_tasks_list_status_updated_id")
			if strings.Contains(row.Detail, "TEMP B-TREE") {
				t.Fatalf("o plano ordenou temporariamente: %+v", plan)
			}
		}
		if !usesIndex {
			t.Fatalf("o plano não usou o índice novo: %+v", plan)
		}
	}
}

func BenchmarkListTasksPageWithContext_2581Roots(b *testing.B) {
	testDB, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		b.Fatal(err)
	}
	if err := testDB.AutoMigrate(&TaskList{}, &TaskListWorkflow{}, &Task{}); err != nil {
		b.Fatal(err)
	}
	if err := ensureTaskPaginationIndexes(testDB); err != nil {
		b.Fatal(err)
	}
	restore := SetDB(testDB)
	defer restore()

	list := TaskList{UUIDModel: UUIDModel{ID: "list-a"}, UserID: "user-a", Title: "Fila"}
	if err := testDB.Create(&list).Error; err != nil {
		b.Fatal(err)
	}
	if err := testDB.Create(&TaskListWorkflow{TaskListID: list.ID, Statuses: "[]", AllowedTransitions: "{}"}).Error; err != nil {
		b.Fatal(err)
	}
	tasks := make([]Task, 2581)
	for i := range tasks {
		tasks[i] = Task{TaskListID: list.ID, Title: "Task", StatusID: 1, Order: i}
	}
	if err := testDB.CreateInBatches(tasks, 250).Error; err != nil {
		b.Fatal(err)
	}
	ctx := WithUserID(context.Background(), "user-a")

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		page, err := ListTasksPageWithContext(ctx, TaskPageQuery{
			TaskListID: list.ID,
			Limit:      100,
			Sort:       TaskSortOrderAsc,
			RootOnly:   true,
		})
		if err != nil {
			b.Fatal(err)
		}
		if len(page.Tasks) != 100 || page.TotalCount != 2581 {
			b.Fatalf("página inesperada: tasks=%d total=%d", len(page.Tasks), page.TotalCount)
		}
	}
}

func BenchmarkTaskListCatalogWithContext_2581Roots(b *testing.B) {
	testDB, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		b.Fatal(err)
	}
	if err := testDB.AutoMigrate(&TaskList{}, &TaskListWorkflow{}, &Task{}); err != nil {
		b.Fatal(err)
	}
	if err := ensureTaskPaginationIndexes(testDB); err != nil {
		b.Fatal(err)
	}
	restore := SetDB(testDB)
	defer restore()

	for i := 0; i < 10; i++ {
		list := TaskList{UUIDModel: UUIDModel{ID: fmt.Sprintf("list-%02d", i)}, UserID: "user-a", Title: "Fila"}
		if err := testDB.Create(&list).Error; err != nil {
			b.Fatal(err)
		}
	}
	tasks := make([]Task, 2581)
	for i := range tasks {
		tasks[i] = Task{
			TaskListID: fmt.Sprintf("list-%02d", i%10),
			Title:      "Task",
			StatusID:   1,
			Order:      i,
		}
	}
	if err := testDB.CreateInBatches(tasks, 250).Error; err != nil {
		b.Fatal(err)
	}
	ctx := WithUserID(context.Background(), "user-a")

	b.Run("antes_preload_ilimitado", func(b *testing.B) {
		for i := 0; i < b.N; i++ {
			var lists []TaskList
			if err := ScopeByUser(ctx, testDB.WithContext(ctx), "user_id").
				Preload("Workflow").
				Preload("Tasks", func(query *gorm.DB) *gorm.DB {
					return query.Where("parent_id IS NULL").Order(`"order" ASC`)
				}).
				Find(&lists).Error; err != nil {
				b.Fatal(err)
			}
		}
	})
	b.Run("depois_catalogo_projetado", func(b *testing.B) {
		for i := 0; i < b.N; i++ {
			lists, err := GetAllTaskListsWithContext(ctx)
			if err != nil {
				b.Fatal(err)
			}
			if len(lists) != 10 || lists[0].Tasks != nil {
				b.Fatalf("catálogo inesperado: %d listas", len(lists))
			}
		}
	})
}

func TestTaskBatchCursorAndCount(t *testing.T) {
	db := setupTaskPaginationTestDB(t)
	ctx := WithUserID(t.Context(), "owner")
	list := TaskList{UUIDModel: UUIDModel{ID: "list"}, UserID: "owner", Title: "list"}
	if err := db.Create(&list).Error; err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"A", "B", "C"} {
		task := Task{UUIDModel: UUIDModel{ID: id, CreatedAt: time.Date(2026, 9, 5, 15, 0, 0, 0, time.FixedZone("local", -3*3600))}, TaskListID: list.ID, Code: id, Title: id, StatusID: 1}
		if err := db.Create(&task).Error; err != nil {
			t.Fatal(err)
		}
	}
	q := TaskPageQuery{TaskListID: list.ID, Codes: []string{"B", "A"}, Limit: 1}
	first, err := ListTasksPageWithContext(ctx, q)
	if err != nil || first.TotalCount != 2 || !first.HasMore {
		t.Fatal(first, err)
	}
	if _, _, err := decodeTaskNotePageCursor(first.NextCursor, TaskNotePageQuery{TaskListID: list.ID, TaskIDs: []string{"A", "B"}, Sort: TaskSortCreatedAtAsc}); err == nil {
		t.Fatal("accepted task cursor for notes")
	}
	q.Cursor = first.NextCursor
	q.Codes = []string{" A", "B", "A"}
	last, err := ListTasksPageWithContext(ctx, q)
	if err != nil || last.TotalCount != 2 || last.HasMore || len(last.Tasks) != 1 || last.Tasks[0].ID == first.Tasks[0].ID {
		t.Fatal(last, err)
	}
	q.Codes = []string{"C", "A"}
	if _, err := ListTasksPageWithContext(ctx, q); err == nil {
		t.Fatal("cursor accepted changed codes")
	}
	q.Codes = nil
	q.TaskIDs = []string{"A", "B"}
	if _, err := ListTasksPageWithContext(ctx, q); err == nil {
		t.Fatal("cursor accepted change from codes to IDs")
	}
}
