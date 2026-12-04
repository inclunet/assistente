package database

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"gorm.io/gorm"
)

const (
	DefaultTaskPageLimit = 100
	MaxTaskPageLimit     = 100

	TaskSortCreatedAtAsc  = "created_at:asc"
	TaskSortCreatedAtDesc = "created_at:desc"
	TaskSortUpdatedAtDesc = "updated_at:desc"
	TaskSortOrderAsc      = "order:asc"
)

// TaskPageQuery descreve uma consulta paginada de tasks. O cursor é opaco para
// consumidores e fica vinculado à lista, filtro e ordenação que o geraram.
type TaskPageQuery struct {
	Codes      []string `json:"codes,omitempty"`
	TaskIDs    []string `json:"task_ids,omitempty"`
	TaskListID string   `json:"task_list_id"`
	StatusID   *int     `json:"status_id,omitempty"`
	Limit      int      `json:"limit"`
	Cursor     string   `json:"cursor,omitempty"`
	Sort       string   `json:"sort"`
	RootOnly   bool     `json:"root_only,omitempty"`
}

// TaskPage contém uma página. No contrato das tools ela é plana e Limit é o
// teto de tasks; no modo RootOnly da UI, Limit conta raízes e cada raiz mantém
// suas subtarefas para preservar a hierarquia visual existente.
type TaskPage struct {
	TaskList   TaskList `json:"task_list"`
	Tasks      []Task   `json:"tasks"`
	NextCursor string   `json:"next_cursor,omitempty"`
	HasMore    bool     `json:"has_more"`
	TotalCount int64    `json:"total_count"`
}

type taskPageCursor struct {
	Batch      string          `json:"batch,omitempty"`
	Version    int             `json:"v"`
	TaskListID string          `json:"task_list_id"`
	StatusID   *int            `json:"status_id,omitempty"`
	Sort       string          `json:"sort"`
	CreatedAt  string          `json:"created_at"`
	UpdatedAt  json.RawMessage `json:"updated_at,omitempty"`
	Order      *int            `json:"order,omitempty"`
	RootOnly   bool            `json:"root_only,omitempty"`
	ID         string          `json:"id"`

	updatedAtKey *string
}

type taskPageUpdatedAtRow struct {
	Task
	UpdatedAtKey *string
}

// normalizeTaskFilterSet preserva nil (filtro omitido) e limita a entrada antes da deduplicação.
func normalizeTaskFilterSet(name string, values []string) ([]string, error) {
	if values == nil {
		return nil, nil
	}
	if len(values) < 1 || len(values) > 100 {
		return nil, fmt.Errorf("%s deve conter entre 1 e 100 entradas", name)
	}
	normalized := make([]string, len(values))
	for i, value := range values {
		normalized[i] = strings.TrimSpace(value)
		if normalized[i] == "" {
			return nil, fmt.Errorf("%s contém um valor vazio", name)
		}
	}
	slices.Sort(normalized)
	return slices.Compact(normalized), nil
}

// Identifica os conjuntos já normalizados sem copiar até 200 valores para o cursor.
func taskBatchKey(domain string, first, second []string) string {
	if first == nil && second == nil {
		return ""
	}
	data, _ := json.Marshal([2][]string{first, second})
	digest := sha256.Sum256(data)
	return domain + "." + base64.RawURLEncoding.EncodeToString(digest[:])
}

func normalizeTaskPageQuery(query TaskPageQuery) (TaskPageQuery, error) {
	var err error
	if query.Codes != nil && query.TaskIDs != nil {
		return query, errors.New("codes e task_ids são mutuamente exclusivos")
	}
	if query.Codes, err = normalizeTaskFilterSet("codes", query.Codes); err != nil {
		return query, err
	}
	if query.TaskIDs, err = normalizeTaskFilterSet("task_ids", query.TaskIDs); err != nil {
		return query, err
	}
	query.TaskListID = strings.TrimSpace(query.TaskListID)
	query.Cursor = strings.TrimSpace(query.Cursor)
	query.Sort = strings.TrimSpace(query.Sort)
	if query.TaskListID == "" {
		return query, errors.New("task_list_id é obrigatório")
	}
	if query.StatusID != nil && *query.StatusID <= 0 {
		return query, errors.New("status_id deve ser maior que zero")
	}
	if query.Limit == 0 {
		query.Limit = DefaultTaskPageLimit
	}
	if query.Limit < 1 || query.Limit > MaxTaskPageLimit {
		return query, fmt.Errorf("limit deve estar entre 1 e %d", MaxTaskPageLimit)
	}
	if query.Sort == "" {
		query.Sort = TaskSortCreatedAtAsc
	}
	switch query.Sort {
	case TaskSortCreatedAtAsc, TaskSortCreatedAtDesc, TaskSortUpdatedAtDesc:
	case TaskSortOrderAsc:
		if !query.RootOnly {
			return query, errors.New("sort order:asc exige root_only")
		}
	default:
		return query, fmt.Errorf("sort inválido: use %q, %q, %q ou %q", TaskSortCreatedAtAsc, TaskSortCreatedAtDesc, TaskSortUpdatedAtDesc, TaskSortOrderAsc)
	}
	return query, nil
}

func decodeTaskPageCursor(encoded string, query TaskPageQuery) (*taskPageCursor, time.Time, error) {
	if encoded == "" {
		return nil, time.Time{}, nil
	}
	raw, err := base64.RawURLEncoding.DecodeString(encoded)
	if err != nil {
		return nil, time.Time{}, errors.New("cursor inválido")
	}
	var cursor taskPageCursor
	if err := json.Unmarshal(raw, &cursor); err != nil {
		return nil, time.Time{}, errors.New("cursor inválido")
	}
	if cursor.Version != 1 || cursor.TaskListID != query.TaskListID || cursor.Sort != query.Sort ||
		cursor.RootOnly != query.RootOnly || cursor.Batch != taskBatchKey("tasks", query.Codes, query.TaskIDs) ||
		!sameOptionalInt(cursor.StatusID, query.StatusID) || strings.TrimSpace(cursor.ID) == "" {
		return nil, time.Time{}, errors.New("cursor não corresponde à lista, filtro e ordenação informados")
	}
	switch query.Sort {
	case TaskSortOrderAsc:
		if cursor.Order == nil {
			return nil, time.Time{}, errors.New("cursor inválido")
		}
		return &cursor, time.Time{}, nil
	case TaskSortUpdatedAtDesc:
		// O valor pode ser null, mas a chave deve estar presente neste sort.
		if err := json.Unmarshal(cursor.UpdatedAt, &cursor.updatedAtKey); err != nil {
			return nil, time.Time{}, errors.New("cursor inválido")
		}
		return &cursor, time.Time{}, nil
	}
	createdAt, err := time.Parse(time.RFC3339Nano, cursor.CreatedAt)
	if err != nil {
		return nil, time.Time{}, errors.New("cursor inválido")
	}
	return &cursor, createdAt, nil
}

func sameOptionalInt(left, right *int) bool {
	if left == nil || right == nil {
		return left == nil && right == nil
	}
	return *left == *right
}

func encodeTaskPageCursor(query TaskPageQuery, task Task, updatedAtKey *string) (string, error) {
	cursor := taskPageCursor{
		Version:    1,
		Batch:      taskBatchKey("tasks", query.Codes, query.TaskIDs),
		TaskListID: query.TaskListID,
		StatusID:   query.StatusID,
		Sort:       query.Sort,
		RootOnly:   query.RootOnly,
		ID:         task.ID,
	}
	switch query.Sort {
	case TaskSortOrderAsc:
		order := task.Order
		cursor.Order = &order
	case TaskSortUpdatedAtDesc:
		value, err := json.Marshal(updatedAtKey)
		if err != nil {
			return "", err
		}
		cursor.UpdatedAt = value
	default:
		cursor.CreatedAt = task.CreatedAt.Format(time.RFC3339Nano)
	}
	raw, err := json.Marshal(cursor)
	if err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(raw), nil
}

func readTasksByUpdatedAt(query *gorm.DB, cursor *taskPageCursor, limit int) ([]taskPageUpdatedAtRow, error) {
	// Conserve a representação usada na comparação SQLite. Uma data
	// legada sem hora, por exemplo, mudaria ao formatar um time.Time.
	ordered := query.Session(&gorm.Session{}).Select("tasks.*, CAST(tasks.updated_at AS TEXT) AS updated_at_key").
		Order("tasks.updated_at DESC").Order("tasks.id DESC")
	var rows []taskPageUpdatedAtRow
	if cursor == nil {
		err := ordered.Limit(limit).Find(&rows).Error
		return rows, err
	}
	nulls := ordered.Session(&gorm.Session{}).Where("tasks.updated_at IS NULL")
	if cursor.updatedAtKey == nil {
		err := nulls.Where("tasks.id < ?", cursor.ID).Limit(limit).Find(&rows).Error
		return rows, err
	}
	err := ordered.Where("(tasks.updated_at, tasks.id) < (?, ?)", *cursor.updatedAtKey, cursor.ID).
		Limit(limit).Find(&rows).Error
	if err != nil || len(rows) == limit {
		return rows, err
	}
	// Em DESC, NULLs vêm após as datas. Buscá-los só ao fim da faixa
	// mantém a busca por intervalo de updated_at utilizável pelo índice.
	var tail []taskPageUpdatedAtRow
	err = nulls.Limit(limit - len(rows)).Find(&tail).Error
	return append(rows, tail...), err
}

// ListTasksPageWithContext executa paginação keyset no banco, usando
// (created_at, id) ou (updated_at, id) nas tools e (order, id) na ordem visual.
// O cursor não representa um snapshot: atualizações entre páginas podem
// deslocar cards ordenados por updated_at. A consulta busca limit+1 registros.
func ListTasksPageWithContext(ctx context.Context, input TaskPageQuery) (TaskPage, error) {
	query, err := normalizeTaskPageQuery(input)
	if err != nil {
		return TaskPage{}, err
	}
	var taskList TaskList
	err = WithSQLiteBusyRetry(ctx, "tasklist.get.page", func() error {
		metadataQuery := ScopeByUser(ctx, db.WithContext(ctx), "user_id")
		if db.Migrator().HasTable(&TaskListWorkflow{}) {
			metadataQuery = metadataQuery.Preload("Workflow")
		}
		return metadataQuery.First(&taskList, "id = ?", query.TaskListID).Error
	})
	if err != nil {
		return TaskPage{}, err
	}
	cursor, cursorTime, err := decodeTaskPageCursor(query.Cursor, query)
	if err != nil {
		return TaskPage{}, err
	}

	dbQuery := taskQuery(ctx, db.Model(&Task{})).
		Where("tasks.task_list_id = ?", query.TaskListID)
	if query.StatusID != nil {
		dbQuery = dbQuery.Where("tasks.status_id = ?", *query.StatusID)
	}
	if query.RootOnly {
		dbQuery = dbQuery.Where("tasks.parent_id IS NULL")
	}
	if query.Codes != nil {
		dbQuery = dbQuery.Where("tasks.code IN ?", query.Codes)
	}
	if query.TaskIDs != nil {
		dbQuery = dbQuery.Where("tasks.id IN ?", query.TaskIDs)
	}
	countQuery := dbQuery.Session(&gorm.Session{})
	dbQuery = dbQuery.Session(&gorm.Session{})
	if cursor != nil {
		switch query.Sort {
		case TaskSortOrderAsc:
			dbQuery = dbQuery.Where(
				`(tasks."order" > ?) OR (tasks."order" = ? AND tasks.id > ?)`,
				*cursor.Order, *cursor.Order, cursor.ID,
			)
		case TaskSortCreatedAtAsc:
			dbQuery = dbQuery.Where(
				"(tasks.created_at > ?) OR (tasks.created_at = ? AND tasks.id > ?)",
				cursorTime, cursorTime, cursor.ID,
			)
		case TaskSortCreatedAtDesc:
			dbQuery = dbQuery.Where(
				"(tasks.created_at < ?) OR (tasks.created_at = ? AND tasks.id < ?)",
				cursorTime, cursorTime, cursor.ID,
			)
		}
	}

	var tasks []Task
	var updatedAtRows []taskPageUpdatedAtRow
	err = WithSQLiteBusyRetry(ctx, "tasklist.tasks.page", func() error {
		if query.Sort == TaskSortUpdatedAtDesc {
			var readErr error
			updatedAtRows, readErr = readTasksByUpdatedAt(dbQuery, cursor, query.Limit+1)
			return readErr
		}
		paged := dbQuery.Session(&gorm.Session{}).Limit(query.Limit + 1)
		switch query.Sort {
		case TaskSortOrderAsc:
			paged = paged.Order(`tasks."order" ASC`).Order("tasks.id ASC")
		case TaskSortCreatedAtDesc:
			paged = paged.Order("tasks.created_at DESC").Order("tasks.id DESC")
		default:
			paged = paged.Order("tasks.created_at ASC").Order("tasks.id ASC")
		}
		return paged.Find(&tasks).Error
	})
	if err != nil {
		return TaskPage{}, err
	}
	if query.Sort == TaskSortUpdatedAtDesc {
		tasks = make([]Task, len(updatedAtRows))
		for i, row := range updatedAtRows {
			tasks[i] = row.Task
		}
	}

	hasMore := len(tasks) > query.Limit
	if hasMore {
		tasks = tasks[:query.Limit]
	}

	if query.RootOnly {
		tasks, err = hydrateTaskPageHierarchy(ctx, query.TaskListID, tasks)
		if err != nil {
			return TaskPage{}, err
		}
	}

	var totalCount int64
	if err := WithSQLiteBusyRetry(ctx, "tasklist.tasks.page.count", func() error {
		return countQuery.Count(&totalCount).Error
	}); err != nil {
		return TaskPage{}, err
	}

	page := TaskPage{TaskList: taskList, Tasks: tasks, HasMore: hasMore, TotalCount: totalCount}
	if page.HasMore {
		last := len(page.Tasks) - 1
		var updatedAtKey *string
		if query.Sort == TaskSortUpdatedAtDesc {
			updatedAtKey = updatedAtRows[last].UpdatedAtKey
		}
		nextCursor, err := encodeTaskPageCursor(query, page.Tasks[last], updatedAtKey)
		if err != nil {
			return TaskPage{}, err
		}
		page.NextCursor = nextCursor
	}
	if page.Tasks == nil {
		page.Tasks = []Task{}
	}
	return page, nil
}

// hydrateTaskPageHierarchy busca toda a descendência das raízes da página em
// uma única CTE recursiva e monta a árvore em memória. Isso preserva
// profundidade arbitrária sem um Preload por nível (N+1).
func hydrateTaskPageHierarchy(ctx context.Context, taskListID string, roots []Task) ([]Task, error) {
	if len(roots) == 0 {
		return []Task{}, nil
	}
	rootIDs := make([]string, len(roots))
	for i := range roots {
		rootIDs[i] = roots[i].ID
		roots[i].Subtasks = nil
	}

	var descendants []Task
	err := WithSQLiteBusyRetry(ctx, "tasklist.tasks.page.descendants", func() error {
		return db.WithContext(ctx).Raw(`
			WITH RECURSIVE descendants AS (
				SELECT tasks.* FROM tasks
				WHERE task_list_id = ? AND parent_id IN ?
				UNION
				SELECT child.* FROM tasks child
				JOIN descendants parent ON child.parent_id = parent.id
				WHERE child.task_list_id = ?
			)
			SELECT * FROM descendants
			ORDER BY "order" ASC, id ASC
		`, taskListID, rootIDs, taskListID).Scan(&descendants).Error
	})
	if err != nil {
		return nil, err
	}

	nodes := make(map[string]*Task, len(roots)+len(descendants))
	childrenByParent := make(map[string][]*Task)
	for i := range roots {
		nodes[roots[i].ID] = &roots[i]
	}
	for i := range descendants {
		descendants[i].Subtasks = nil
		nodes[descendants[i].ID] = &descendants[i]
	}
	for i := range descendants {
		child := &descendants[i]
		if child.ParentID != nil {
			childrenByParent[*child.ParentID] = append(childrenByParent[*child.ParentID], child)
		}
	}

	var build func(*Task, map[string]bool) Task
	build = func(task *Task, ancestors map[string]bool) Task {
		cloned := *task
		if ancestors[task.ID] {
			cloned.Subtasks = []Task{}
			return cloned
		}
		ancestors[task.ID] = true
		defer delete(ancestors, task.ID)
		children := childrenByParent[task.ID]
		cloned.Subtasks = make([]Task, 0, len(children))
		for _, child := range children {
			cloned.Subtasks = append(cloned.Subtasks, build(child, ancestors))
		}
		return cloned
	}

	result := make([]Task, 0, len(roots))
	for i := range roots {
		result = append(result, build(nodes[roots[i].ID], make(map[string]bool)))
	}
	return result, nil
}

func ensureTaskPaginationIndexes(database *gorm.DB) error {
	if database == nil || !database.Migrator().HasTable(&Task{}) {
		return nil
	}
	statements := []string{
		`CREATE INDEX IF NOT EXISTS idx_tasks_list_created_id ON tasks (task_list_id, created_at, id)`,
		`CREATE INDEX IF NOT EXISTS idx_tasks_list_status_created_id ON tasks (task_list_id, status_id, created_at, id)`,
		`CREATE INDEX IF NOT EXISTS idx_tasks_list_parent_order ON tasks (task_list_id, parent_id, "order", id)`,
	}
	for _, statement := range statements {
		if err := database.Exec(statement).Error; err != nil {
			return fmt.Errorf("criar índice de paginação de tasks: %w", err)
		}
	}
	return nil
}
