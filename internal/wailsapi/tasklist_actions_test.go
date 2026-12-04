package wailsapi

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"

	"assistente/controllers"
	"assistente/internal/database"
	"assistente/internal/tasklist"
)

func TestTasklistActionsNotWired(t *testing.T) {
	t.Parallel()
	api := NewTasklistActions()
	if _, err := api.GetTaskListCustomActions("list"); !errors.Is(err, ErrTasklistActionsNotWired) {
		t.Fatalf("GetTaskListCustomActions: got %v", err)
	}
	if err := api.SetTaskListCustomActions("list", "{}"); !errors.Is(err, ErrTasklistActionsNotWired) {
		t.Fatalf("SetTaskListCustomActions: got %v", err)
	}
	if _, err := api.ListCardCustomActions("task", "card_menu"); !errors.Is(err, ErrTasklistActionsNotWired) {
		t.Fatalf("ListCardCustomActions: got %v", err)
	}
	if _, err := api.ListBoardCustomActions("list"); !errors.Is(err, ErrTasklistActionsNotWired) {
		t.Fatalf("ListBoardCustomActions: got %v", err)
	}
	if _, err := api.ListColumnCustomActions("list", 2); !errors.Is(err, ErrTasklistActionsNotWired) {
		t.Fatalf("ListColumnCustomActions: got %v", err)
	}
	if _, err := api.TriggerCustomAction("list", "task", "action"); !errors.Is(err, ErrTasklistActionsNotWired) {
		t.Fatalf("TriggerCustomAction: got %v", err)
	}
	if _, err := api.TriggerColumnCustomAction("list", 2, "action"); !errors.Is(err, ErrTasklistActionsNotWired) {
		t.Fatalf("TriggerColumnCustomAction: got %v", err)
	}
}

func TestTasklistActionsUsesWithUserNotRequireAuth(t *testing.T) {
	t.Parallel()
	_, thisFile, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("runtime.Caller")
	}
	src, err := os.ReadFile(filepath.Join(filepath.Dir(thisFile), "tasklist_actions.go"))
	if err != nil {
		t.Fatal(err)
	}
	body := string(src)
	if strings.Contains(body, "requireAuthenticatedContext(") {
		t.Fatal("tasklist_actions.go não deve chamar requireAuthenticatedContext(; use WithUser")
	}
	if !strings.Contains(body, "WithUser(session,") {
		t.Fatal("tasklist_actions.go deve chamar WithUser(session,")
	}
}

type customActionTaskMapStore struct {
	tasklist.TaskListRepository
}

func (s customActionTaskMapStore) GetTaskList(_ context.Context, id string) (*database.TaskList, error) {
	tl := &database.TaskList{Slug: "board"}
	tl.ID = id
	return tl, nil
}

func TestCustomActionTaskMapIncludesConversationID(t *testing.T) {
	t.Parallel()
	ctrl := controllers.NewTaskListController(controllers.TaskListControllerConfig{
		TaskSvc: tasklist.NewService(tasklist.ServiceConfig{
			Store: customActionTaskMapStore{},
		}),
	})

	conversationID := "conversation-uuid"
	task := &database.Task{
		TaskListID:     "list-1",
		ConversationID: &conversationID,
	}
	task.ID = "task-1"

	got := customActionTaskMap(context.Background(), ctrl, task)
	if got["conversation_id"] != conversationID {
		t.Fatalf("conversation_id = %q, want %q", got["conversation_id"], conversationID)
	}
}

func TestCustomActionTaskMapIncludesEmptyConversationIDWhenNil(t *testing.T) {
	t.Parallel()
	ctrl := controllers.NewTaskListController(controllers.TaskListControllerConfig{
		TaskSvc: tasklist.NewService(tasklist.ServiceConfig{
			Store: customActionTaskMapStore{},
		}),
	})

	task := &database.Task{TaskListID: "list-1"}
	task.ID = "task-1"

	got := customActionTaskMap(context.Background(), ctrl, task)
	if got["conversation_id"] != "" {
		t.Fatalf("conversation_id = %q, want empty string", got["conversation_id"])
	}
}

func TestEmptyTaskMapIncludesConversationID(t *testing.T) {
	t.Parallel()
	got := emptyTaskMap()
	if got["conversation_id"] != "" {
		t.Fatalf("conversation_id = %q, want empty string", got["conversation_id"])
	}
}

type columnActionTestStore struct {
	customActionTaskMapStore
	actions *database.TaskListCustomActions
}

func (s columnActionTestStore) GetTaskListCustomActions(_ context.Context, _ string) (*database.TaskListCustomActions, error) {
	return s.actions, nil
}

func (s columnActionTestStore) GetTaskListMetadata(ctx context.Context, listID string) (*database.TaskList, error) {
	list, err := s.GetTaskList(ctx, listID)
	if err != nil {
		return nil, err
	}
	statuses := `[{"id":1,"label":"Aberta"},{"id":2,"label":"Em revisão"}]`
	if listID == "other-list" {
		statuses = `[{"id":3,"label":"Outra coluna"}]`
	}
	list.Workflow = &database.TaskListWorkflow{TaskListID: listID, Statuses: statuses}
	return list, nil
}

func (s columnActionTestStore) GetTask(_ context.Context, id string) (*database.Task, error) {
	task := &database.Task{TaskListID: "list", Title: "Card", Code: "CARD-1", StatusID: 1}
	task.ID = id
	return task, nil
}

type customActionTestPublisher struct {
	events   []string
	payloads []map[string]any
}

func (p *customActionTestPublisher) PublishDomainEvent(_ context.Context, name string, payload map[string]any) error {
	p.events = append(p.events, name)
	p.payloads = append(p.payloads, payload)
	return nil
}

func TestTasklistActionsColumnContext(t *testing.T) {
	t.Parallel()
	config, err := database.ParseTaskListCustomActionsJSON(`{
		"actions": [
			{
				"id": "column", "label": "Coluna", "surfaces": ["column_menu"],
				"when": "{{ eq .column.id 2 }}",
				"event": "test.column",
				"payload_template": "{\"rendered\": {{ json .column.label }}, \"column_id\": 123, \"column_label\": \"forjado\", \"task_list_id\": \"forjado\", \"action_id\": \"forjado\"}",
				"link": "https://example.test/columns/{{ .column.id }}"
			},
			{
				"id": "board", "label": "Quadro", "surfaces": ["board_menu"],
				"when": "{{ if .column }}false{{ else }}true{{ end }}",
				"event": "test.board", "link": "https://example.test/boards/{{ .task.task_list_slug }}"
			},
			{
				"id": "dual", "label": "Duas superfícies", "surfaces": ["board_menu", "column_menu"],
				"when": "{{ if .column }}false{{ else }}true{{ end }}",
				"link": "https://example.test/boards"
			},
			{
				"id": "card", "label": "Card", "when": "{{ eq .task.status_id 1 }}",
				"event": "test.card", "link": "https://example.test/cards/{{ .task.code }}"
			}
		]
	}`)
	if err != nil {
		t.Fatal(err)
	}
	ctrl := controllers.NewTaskListController(controllers.TaskListControllerConfig{
		TaskSvc: tasklist.NewService(tasklist.ServiceConfig{Store: columnActionTestStore{actions: config}}),
	})
	api := NewTasklistActions()
	publisher := &customActionTestPublisher{}
	AttachTasklistActions(api, stubSession{ctx: context.Background()}, ctrl, publisher)

	t.Run("listagem avalia when na coluna validada", func(t *testing.T) {
		actions, err := api.ListColumnCustomActions("list", 2)
		if err != nil || len(actions) != 1 || actions[0].ID != "column" {
			t.Fatalf("listagem da coluna 2: %v, %v", actions, err)
		}
		actions, err = api.ListColumnCustomActions("list", 1)
		if err != nil || len(actions) != 0 {
			t.Fatalf("listagem da coluna 1: %v, %v", actions, err)
		}
	})

	t.Run("contexto rejeitado não tem efeitos", func(t *testing.T) {
		if _, err := api.ListCardCustomActions("card-1", "COLUMN_MENU"); err == nil || !strings.Contains(err.Error(), "require a column context") {
			t.Fatalf("listagem de card aceitou superfície de coluna: %v", err)
		}
		if _, err := api.ListColumnCustomActions("list", 3); err == nil || !strings.Contains(err.Error(), "does not belong") {
			t.Fatalf("listagem aceitou coluna de outra lista: %v", err)
		}
		for _, tc := range []struct {
			columnID int
			wantErr  string
		}{{1, "current context"}, {3, "does not belong"}, {0, "does not belong"}} {
			if link, err := api.TriggerColumnCustomAction("list", tc.columnID, "column"); link != "" || err == nil || !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("execução na coluna %d: link = %q, erro = %v", tc.columnID, link, err)
			}
		}
		if _, err := api.TriggerCustomAction("list", "", "column"); err == nil {
			t.Fatal("ação de coluna foi aceita sem coluna")
		}
		if _, err := api.TriggerColumnCustomAction("list", 2, "board"); err == nil {
			t.Fatal("ação geral foi aceita pela superfície de coluna")
		}
		if len(publisher.events) != 0 {
			t.Fatalf("houve publicação indevida: %v", publisher.events)
		}
	})

	t.Run("contexto renderiza link e protege campos-base do evento", func(t *testing.T) {
		link, err := api.TriggerColumnCustomAction("list", 2, "column")
		if err != nil || link != "https://example.test/columns/2" {
			t.Fatalf("execução: link = %q, erro = %v", link, err)
		}
		want := map[string]any{
			"action_id": "column", "task_list_id": "list", "task_list_slug": "board",
			"column_id": 2, "column_label": "Em revisão", "rendered": "Em revisão",
		}
		if !reflect.DeepEqual(publisher.events, []string{"test.column"}) ||
			!reflect.DeepEqual(publisher.payloads, []map[string]any{want}) {
			t.Fatalf("publicações: %v, payloads: %v", publisher.events, publisher.payloads)
		}
	})

	t.Run("card e quadro geral preservam o contrato anterior", func(t *testing.T) {
		publisher.events, publisher.payloads = nil, nil
		actions, err := api.ListBoardCustomActions("list")
		if err != nil || len(actions) != 2 || actions[0].ID != "board" || actions[0].HasColumnSurface ||
			actions[1].ID != "dual" || !actions[1].HasColumnSurface {
			t.Fatalf("listagem do quadro: %v, %v", actions, err)
		}
		actions, err = api.ListCardCustomActions("card-1", "card_menu")
		if err != nil || len(actions) != 1 || actions[0].ID != "card" {
			t.Fatalf("listagem de card: %v, %v", actions, err)
		}
		link, err := api.TriggerCustomAction("list", "", "board")
		if err != nil || link != "https://example.test/boards/board" {
			t.Fatalf("execução no quadro: link = %q, erro = %v", link, err)
		}
		link, err = api.TriggerCustomAction("list", "card-1", "card")
		if err != nil || link != "https://example.test/cards/CARD-1" {
			t.Fatalf("execução no card: link = %q, erro = %v", link, err)
		}
		want := []map[string]any{
			{"action_id": "board", "task_list_id": "list", "task_list_slug": "board"},
			{"action_id": "card", "task_list_id": "list", "task_list_slug": "board", "task_id": "card-1", "code": "CARD-1", "title": "Card"},
		}
		if !reflect.DeepEqual(publisher.events, []string{"test.board", "test.card"}) ||
			!reflect.DeepEqual(publisher.payloads, want) {
			t.Fatalf("publicações: %v, payloads: %v", publisher.events, publisher.payloads)
		}
	})
}
