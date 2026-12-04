package wailsapi

import (
	"assistente/controllers"
	"assistente/internal/apidto"
	"assistente/internal/database"
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"
)

func toCustomActionView(a database.CustomAction) apidto.CustomActionView {
	return apidto.CustomActionView{
		ID:               a.ID,
		Label:            a.Label,
		Icon:             a.Icon,
		Danger:           a.Danger,
		Confirm:          a.Confirm,
		HasEvent:         a.Event != "",
		HasLink:          a.Link != "",
		HasColumnSurface: a.HasSurface(database.CustomActionSurfaceColumnMenu),
	}
}

// isSupportedActionLink informa se o link renderizado usa um esquema que o
// frontend (lib/deepLinks.openTaskLink) sabe abrir: deep link interno
// (assistente://) ou URL externa (http/https).
func isSupportedActionLink(link string) bool {
	return strings.HasPrefix(link, "assistente://") ||
		strings.HasPrefix(link, "http://") ||
		strings.HasPrefix(link, "https://")
}

// customActionTaskMap normaliza os campos de um card para a raiz `.task` dos templates.
func customActionTaskMap(ctx context.Context, ctrl *controllers.TaskListController, task *database.Task) map[string]any {
	m := emptyTaskMap()
	if task == nil {
		return m
	}
	m["task_id"] = task.ID
	m["id"] = task.ID
	m["task_list_id"] = task.TaskListID
	m["code"] = task.Code
	m["title"] = task.Title
	m["description"] = task.Description
	m["status_id"] = task.StatusID
	m["assignee_id"] = task.AssigneeID
	m["assignee_name"] = task.AssigneeName
	m["creator_id"] = task.CreatorID
	m["link"] = task.Link
	conversationID := ""
	if task.ConversationID != nil {
		conversationID = *task.ConversationID
	}
	m["conversation_id"] = conversationID
	if task.ParentID != nil {
		m["parent_id"] = *task.ParentID
	}
	if ctrl != nil {
		if tl, err := ctrl.GetTaskListMetadata(ctx, task.TaskListID); err == nil && tl != nil {
			m["task_list_slug"] = tl.Slug
		}
	}
	return m
}

type customActionContext struct {
	task   map[string]any
	column *database.TaskListWorkflowStatus
}

func (target customActionContext) templateData() map[string]any {
	data := map[string]any{"task": target.task, "now": time.Now()}
	if target.column != nil {
		data["column"] = map[string]any{"id": target.column.ID, "label": target.column.Label}
	}
	return data
}

func boardActionSurface(columnID *int) string {
	if columnID != nil {
		return database.CustomActionSurfaceColumnMenu
	}
	return database.CustomActionSurfaceBoardMenu
}

func customActionBoardContext(ctx context.Context, ctrl *controllers.TaskListController, taskListID string, columnID *int) (customActionContext, error) {
	target := customActionContext{task: emptyTaskMap()}
	target.task["task_list_id"] = taskListID
	list, err := ctrl.GetTaskListMetadata(ctx, taskListID)
	if err == nil && list != nil {
		target.task["task_list_slug"] = list.Slug
	}
	if columnID == nil {
		return target, nil
	}
	if err != nil {
		return customActionContext{}, err
	}
	if list != nil && list.Workflow != nil {
		var statuses []database.TaskListWorkflowStatus
		if err := json.Unmarshal([]byte(list.Workflow.Statuses), &statuses); err != nil {
			return customActionContext{}, fmt.Errorf("read workflow statuses: %w", err)
		}
		for _, status := range statuses {
			if status.ID == *columnID {
				target.column = &status
				return target, nil
			}
		}
	}
	return customActionContext{}, fmt.Errorf("column %d does not belong to task list %q", *columnID, taskListID)
}

func emptyTaskMap() map[string]any {
	return map[string]any{
		"task_id":         "",
		"id":              "",
		"task_list_id":    "",
		"task_list_slug":  "",
		"code":            "",
		"title":           "",
		"description":     "",
		"status_id":       0,
		"parent_id":       "",
		"assignee_id":     "",
		"assignee_name":   "",
		"creator_id":      "",
		"link":            "",
		"conversation_id": "",
	}
}
