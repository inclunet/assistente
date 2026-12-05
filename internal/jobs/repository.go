package jobs

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	"assistente/internal/commandjobevents"
	"assistente/internal/database"
	"assistente/internal/jobprofilegrant"
	"assistente/internal/slug"
	"assistente/internal/toolinvocations"
	"assistente/internal/tools"

	"github.com/google/uuid"
	"gorm.io/gorm"
)

const (
	tagResourceJob = "job"
)

// Repository abstrai a persistência DB-only do runtime de jobs.
type Repository interface {
	ListTags(ctx context.Context) ([]Tag, error)
	UpsertTag(ctx context.Context, tag *Tag) error
	SetResourceTags(ctx context.Context, resourceType, resourceID string, tagSlugs []string) error
	GetResourceTags(ctx context.Context, resourceType, resourceID string) ([]Tag, error)

	ListPipelines(ctx context.Context) ([]Pipeline, error)
	GetPipeline(ctx context.Context, slug string) (*Pipeline, error)
	CreatePipeline(ctx context.Context, pipeline *Pipeline) error
	SavePipeline(ctx context.Context, pipeline *Pipeline) error
	DeletePipeline(ctx context.Context, slug string) error

	ListJobs(ctx context.Context, filter JobFilter) ([]Job, error)
	GetJob(ctx context.Context, slug string) (*Job, error)
	GetJobByID(ctx context.Context, id string) (*Job, error)
	CreateJob(ctx context.Context, job *Job) error
	SaveJob(ctx context.Context, job *Job) error
	DeleteJob(ctx context.Context, slug string) error

	ListTriggers(ctx context.Context, jobID string) ([]Trigger, error)
	SaveTriggers(ctx context.Context, jobID string, triggers []Trigger) error
	EnsureManualTrigger(ctx context.Context, jobID string) (*Trigger, error)
	ListToolCatalog(ctx context.Context) ([]CatalogEntry, error)

	LogRun(ctx context.Context, rl *RunLog) error
	GetRuns(ctx context.Context, jobID string, limit int) ([]RunLog, error)
	ListRuns(ctx context.Context, jobID string, filter RunFilter) ([]RunLog, error)
	GetLastRuns(ctx context.Context, jobIDs []string) (map[string]*RunLog, error)
	GetRun(ctx context.Context, jobID, runID string) (*RunLog, error)
	GetRunDetail(ctx context.Context, jobID, runID string) (*RunDetail, error)
	LogEvent(ctx context.Context, entry *EventEntry) error
	ListEvents(ctx context.Context, filter EventFilter) ([]EventEntry, error)
	LogRunEvent(ctx context.Context, entry *RunEvent) error
	GetRunEvents(ctx context.Context, runID string) ([]RunEvent, error)

	CleanOldRuns(ctx context.Context, maxAge time.Duration) (int, error)
	CleanRunsExceedingCount(ctx context.Context, keepPerJob int) (int, error)
	CleanOldEvents(ctx context.Context, maxAge time.Duration) (int, error)
	CleanOldRunEvents(ctx context.Context, maxAge time.Duration) (int, error)
}

// DBRepository implementa Repository usando GORM.
type DBRepository struct {
	db            *gorm.DB
	now           func() time.Time
	commandEvents *commandjobevents.Store

	// jobRowCache guarda mapeamentos (user_id, slug) -> linha de job com TTL.
	// jobRowBySlug é chamado a CADA run (LogRun e afins) e, sob carga do
	// pipeline, esse SELECT está entre os maiores ofensores de contenção do
	// writer SQLite. O mapeamento é estável (slug é a identidade do job por
	// usuário), então um cache user-scoped com invalidação nas mutações elimina a
	// releitura repetida. Ver AEP-0106 (Fase 2).
	jobRowCacheMu sync.RWMutex
	jobRowCache   map[string]jobRowCacheEntry
}

// jobRowResolveCacheTTL limita a validade de cada entrada como rede de
// segurança (além da invalidação explícita nas mutações), cobrindo caminhos de
// escrita não previstos (ex.: migração de slug no boot).
const jobRowResolveCacheTTL = 60 * time.Second

type jobRowCacheEntry struct {
	job       database.Job
	expiresAt time.Time
}

const sqliteDeleteBatchSize = 500

// retentionBatchSize limita o trabalho de uma chamada de manutenção, inclusive
// quando a passagem é retomada pelo coordinator.
const retentionBatchSize = 128

func stringBatches(values []string, size int) [][]string {
	if size <= 0 {
		size = sqliteDeleteBatchSize
	}
	batches := make([][]string, 0, (len(values)+size-1)/size)
	for start := 0; start < len(values); start += size {
		end := start + size
		if end > len(values) {
			end = len(values)
		}
		batches = append(batches, values[start:end])
	}
	return batches
}

func NewDBRepository(db *gorm.DB) *DBRepository {
	return &DBRepository{
		db:            db,
		now:           time.Now,
		commandEvents: commandjobevents.NewStore(db),
		jobRowCache:   make(map[string]jobRowCacheEntry),
	}
}

func (r *DBRepository) retry(ctx context.Context, operation string, fn func() error) error {
	return database.WithSQLiteBusyRetry(ctx, "jobs."+operation, fn)
}

func (r *DBRepository) ListTags(ctx context.Context) ([]Tag, error) {
	if _, err := database.RequireUserID(ctx); err != nil {
		return nil, err
	}
	var rows []database.Tag
	if err := r.retry(ctx, "list_tags", func() error {
		return database.ScopeByUser(ctx, r.db.WithContext(ctx), "user_id").Order("slug ASC").Find(&rows).Error
	}); err != nil {
		return nil, err
	}
	out := make([]Tag, 0, len(rows))
	for _, row := range rows {
		out = append(out, tagModelToDomain(row))
	}
	return out, nil
}

func (r *DBRepository) UpsertTag(ctx context.Context, tag *Tag) error {
	userID, err := database.RequireUserID(ctx)
	if err != nil {
		return err
	}
	if tag == nil {
		return fmt.Errorf("tag nil")
	}
	slug := normalizeSlug(tag.Slug)
	if slug == "" {
		slug = normalizeSlug(tag.Name)
	}
	if slug == "" {
		return fmt.Errorf("slug da tag é obrigatório")
	}
	name := strings.TrimSpace(tag.Name)
	if name == "" {
		name = slug
	}
	row := database.Tag{
		UserID:      userID,
		Slug:        slug,
		Name:        name,
		Description: strings.TrimSpace(tag.Description),
		Color:       strings.TrimSpace(tag.Color),
	}
	return r.retry(ctx, "upsert_tag", func() error {
		return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
			var existing database.Tag
			err := tx.Where("user_id = ? AND slug = ?", userID, slug).First(&existing).Error
			switch {
			case errors.Is(err, gorm.ErrRecordNotFound):
				if err := tx.Create(&row).Error; err != nil {
					return err
				}
				tag.ID = row.ID
			case err != nil:
				return err
			default:
				row.ID = existing.ID
				row.CreatedAt = existing.CreatedAt
				if err := tx.Model(&existing).Select("*").Omit("id", "created_at").Updates(&row).Error; err != nil {
					return err
				}
				tag.ID = existing.ID
			}
			tag.Slug = slug
			tag.Name = name
			return nil
		})
	})
}

func (r *DBRepository) SetResourceTags(ctx context.Context, resourceType, resourceID string, tagSlugs []string) error {
	userID, err := database.RequireUserID(ctx)
	if err != nil {
		return err
	}
	resourceType = strings.TrimSpace(resourceType)
	resourceID = strings.TrimSpace(resourceID)
	if resourceType == "" || resourceID == "" {
		return fmt.Errorf("resourceType e resourceID são obrigatórios")
	}
	slugs := uniqueSlugs(tagSlugs)
	return r.retry(ctx, "set_resource_tags", func() error {
		return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
			if err := tx.Where("user_id = ? AND resource_type = ? AND resource_id = ?", userID, resourceType, resourceID).
				Delete(&database.TagAssignment{}).Error; err != nil {
				return err
			}
			for _, slug := range slugs {
				tag, err := r.ensureTagTx(ctx, tx, userID, slug)
				if err != nil {
					return err
				}
				assign := database.TagAssignment{
					UserID:       userID,
					TagID:        tag.ID,
					ResourceType: resourceType,
					ResourceID:   resourceID,
				}
				if err := tx.Create(&assign).Error; err != nil {
					return err
				}
			}
			return nil
		})
	})
}

func (r *DBRepository) GetResourceTags(ctx context.Context, resourceType, resourceID string) ([]Tag, error) {
	userID, err := database.RequireUserID(ctx)
	if err != nil {
		return nil, err
	}
	var rows []database.Tag
	err = r.retry(ctx, "get_resource_tags", func() error {
		return r.db.WithContext(ctx).
			Joins("JOIN tag_assignments ON tag_assignments.tag_id = tags.id").
			Where("tag_assignments.user_id = ? AND tag_assignments.resource_type = ? AND tag_assignments.resource_id = ?", userID, resourceType, resourceID).
			Scopes(func(tx *gorm.DB) *gorm.DB { return database.ScopeByUser(ctx, tx, "tags.user_id") }).
			Order("tags.slug ASC").
			Find(&rows).Error
	})
	if err != nil {
		return nil, err
	}
	out := make([]Tag, 0, len(rows))
	for _, row := range rows {
		out = append(out, tagModelToDomain(row))
	}
	return out, nil
}

func (r *DBRepository) ListPipelines(ctx context.Context) ([]Pipeline, error) {
	if _, err := database.RequireUserID(ctx); err != nil {
		return nil, err
	}
	var rows []database.JobPipeline
	if err := r.retry(ctx, "list_pipelines", func() error {
		return database.ScopeByUser(ctx, r.db.WithContext(ctx), "user_id").Order("slug ASC").Find(&rows).Error
	}); err != nil {
		return nil, err
	}
	out := make([]Pipeline, 0, len(rows))
	for _, row := range rows {
		out = append(out, pipelineModelToDomain(row))
	}
	return out, nil
}

func (r *DBRepository) GetPipeline(ctx context.Context, slug string) (*Pipeline, error) {
	if _, err := database.RequireUserID(ctx); err != nil {
		return nil, err
	}
	var row database.JobPipeline
	if err := r.retry(ctx, "get_pipeline", func() error {
		return database.ScopeByUser(ctx, r.db.WithContext(ctx), "user_id").
			Where("slug = ?", normalizeSlug(slug)).First(&row).Error
	}); err != nil {
		return nil, err
	}
	p := pipelineModelToDomain(row)
	return &p, nil
}

func (r *DBRepository) CreatePipeline(ctx context.Context, pipeline *Pipeline) error {
	userID, err := database.RequireUserID(ctx)
	if err != nil {
		return err
	}
	if pipeline == nil {
		return fmt.Errorf("pipeline nil")
	}
	slug := normalizeSlug(pipeline.Slug)
	if slug == "" {
		slug = normalizeSlug(pipeline.Name)
	}
	if slug == "" {
		return fmt.Errorf("slug da pipeline é obrigatório")
	}
	name := strings.TrimSpace(pipeline.Name)
	if name == "" {
		name = slug
	}
	meta, err := marshalJSON(pipeline.Metadata)
	if err != nil {
		return err
	}
	row := database.JobPipeline{
		UserID:      userID,
		Slug:        slug,
		Name:        name,
		Description: strings.TrimSpace(pipeline.Description),
		Enabled:     pipeline.Enabled,
		Metadata:    meta,
	}
	if err := r.retry(ctx, "create_pipeline", func() error {
		return r.db.WithContext(ctx).Create(&row).Error
	}); err != nil {
		if isUniqueConstraintError(err) {
			return fmt.Errorf("%w: %s", ErrPipelineAlreadyExists, slug)
		}
		return err
	}
	pipeline.ID = row.ID
	pipeline.Slug = slug
	pipeline.Name = name
	pipeline.CreatedAt = row.CreatedAt
	pipeline.UpdatedAt = row.UpdatedAt
	return nil
}

func (r *DBRepository) SavePipeline(ctx context.Context, pipeline *Pipeline) error {
	userID, err := database.RequireUserID(ctx)
	if err != nil {
		return err
	}
	if pipeline == nil {
		return fmt.Errorf("pipeline nil")
	}
	slug := normalizeSlug(pipeline.Slug)
	if slug == "" {
		slug = normalizeSlug(pipeline.Name)
	}
	if slug == "" {
		return fmt.Errorf("slug da pipeline é obrigatório")
	}
	name := strings.TrimSpace(pipeline.Name)
	if name == "" {
		name = slug
	}
	meta, err := marshalJSON(pipeline.Metadata)
	if err != nil {
		return err
	}
	row := database.JobPipeline{
		UserID:      userID,
		Slug:        slug,
		Name:        name,
		Description: strings.TrimSpace(pipeline.Description),
		Enabled:     pipeline.Enabled,
		Metadata:    meta,
	}
	return r.retry(ctx, "save_pipeline", func() error {
		return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
			var existing database.JobPipeline
			err := tx.Where("user_id = ? AND slug = ?", userID, slug).First(&existing).Error
			switch {
			case errors.Is(err, gorm.ErrRecordNotFound):
				if err := tx.Create(&row).Error; err != nil {
					return err
				}
				pipeline.ID = row.ID
			case err != nil:
				return err
			default:
				row.ID = existing.ID
				row.CreatedAt = existing.CreatedAt
				if err := tx.Model(&existing).Select("*").Omit("id", "created_at").Updates(&row).Error; err != nil {
					return err
				}
				pipeline.ID = existing.ID
			}
			pipeline.Slug = slug
			pipeline.Name = name
			return nil
		})
	})
}

func (r *DBRepository) DeletePipeline(ctx context.Context, slug string) error {
	userID, err := database.RequireUserID(ctx)
	if err != nil {
		return err
	}
	defer r.invalidateJobRowCacheForUser(ctx)
	return r.retry(ctx, "delete_pipeline", func() error {
		return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
			var row database.JobPipeline
			if err := database.ScopeByUser(ctx, tx, "user_id").Where("slug = ?", normalizeSlug(slug)).First(&row).Error; err != nil {
				return err
			}
			if err := tx.Model(&database.Job{}).Where("user_id = ? AND pipeline_id = ?", userID, row.ID).
				Update("pipeline_id", gorm.Expr("NULL")).Error; err != nil {
				return err
			}
			return tx.Delete(&row).Error
		})
	})
}

func (r *DBRepository) ListJobs(ctx context.Context, filter JobFilter) ([]Job, error) {
	if _, err := database.RequireUserID(ctx); err != nil {
		return nil, err
	}
	query := database.ScopeByUser(ctx, r.db.WithContext(ctx), "jobs.user_id").
		Model(&database.Job{}).
		Preload("Pipeline").
		Preload("Triggers", "enabled = ?", true).
		Preload("ToolCatalog").
		Joins("LEFT JOIN job_pipelines ON job_pipelines.id = jobs.pipeline_id")
	if filter.Pipeline != "" {
		query = query.Where("job_pipelines.slug = ?", normalizeSlug(filter.Pipeline))
	}
	if filter.Enabled != nil {
		query = query.Where("jobs.enabled = ?", *filter.Enabled)
	}
	if filter.Tag != "" {
		query = query.Joins("JOIN tag_assignments ON tag_assignments.resource_id = jobs.id AND tag_assignments.resource_type = ?", tagResourceJob).
			Joins("JOIN tags ON tags.id = tag_assignments.tag_id").
			Where("tag_assignments.user_id = jobs.user_id AND tags.user_id = jobs.user_id").
			Where("tags.slug = ?", normalizeSlug(filter.Tag))
	}
	var rows []database.Job
	if err := r.retry(ctx, "list_jobs", func() error {
		return query.Order("jobs.slug ASC").Find(&rows).Error
	}); err != nil {
		return nil, err
	}
	jobIDs := make([]string, 0, len(rows))
	for _, row := range rows {
		jobIDs = append(jobIDs, row.ID)
	}
	tagsByJobID, err := r.tagSlugsByResourceIDs(ctx, tagResourceJob, jobIDs)
	if err != nil {
		return nil, err
	}
	out := make([]Job, 0, len(rows))
	for _, row := range rows {
		job, err := jobModelToDomainWithTags(row, tagsByJobID[row.ID])
		if err != nil {
			return nil, err
		}
		out = append(out, *job)
	}
	return out, nil
}

func (r *DBRepository) GetJob(ctx context.Context, slug string) (*Job, error) {
	if _, err := database.RequireUserID(ctx); err != nil {
		return nil, err
	}
	var row database.Job
	if err := r.retry(ctx, "get_job", func() error {
		return database.ScopeByUser(ctx, r.db.WithContext(ctx), "jobs.user_id").
			Preload("Pipeline").Preload("Triggers", "enabled = ?", true).Preload("ToolCatalog").
			Where("jobs.slug = ?", normalizeSlug(slug)).First(&row).Error
	}); err != nil {
		return nil, err
	}
	return r.jobModelToDomain(ctx, row)
}

func (r *DBRepository) GetJobByID(ctx context.Context, id string) (*Job, error) {
	if _, err := database.RequireUserID(ctx); err != nil {
		return nil, err
	}
	var row database.Job
	if err := r.retry(ctx, "get_job_by_id", func() error {
		return database.ScopeByUser(ctx, r.db.WithContext(ctx), "jobs.user_id").
			Preload("Pipeline").Preload("Triggers", "enabled = ?", true).Preload("ToolCatalog").
			Where("jobs.id = ?", strings.TrimSpace(id)).First(&row).Error
	}); err != nil {
		return nil, err
	}
	return r.jobModelToDomain(ctx, row)
}

func (r *DBRepository) CreateJob(ctx context.Context, job *Job) error {
	userID, err := database.RequireUserID(ctx)
	if err != nil {
		return err
	}
	defer r.invalidateJobRowCacheForUser(ctx)
	if job == nil {
		return fmt.Errorf("job is required")
	}
	if err := Validate(job); err != nil {
		return err
	}
	slug := normalizeSlug(job.ID)
	if slug == "" {
		return fmt.Errorf("slug do job é obrigatório")
	}
	return r.retry(ctx, "create_job", func() error {
		return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
			return r.createJobTx(ctx, tx, userID, slug, "", job)
		})
	})
}

// CreatePluginJobTx writes the reviewed definition and its origin in
// the caller's inventory transaction. The native repository resolves tools,
// triggers, tags and job identity exactly as for a locally created job.
func CreatePluginJobTx(ctx context.Context, tx *gorm.DB, job *Job, installationID, digest, key string) error {
	owner, err := database.RequireUserID(ctx)
	if err != nil {
		return err
	}
	if job == nil || installationID == "" || digest == "" || key == "" {
		return ErrInvalidJobDefinition
	}
	if err := Validate(job); err != nil {
		return err
	}
	// A preparação usa somente pipelines já disponíveis na conta de destino.
	if pipeline := normalizeSlug(job.Pipeline); job.Pipeline != "" {
		if pipeline != job.Pipeline {
			return fmt.Errorf("%w: PLUGIN_JOB_PIPELINE_UNAVAILABLE: %s", ErrInvalidJobDefinition, job.Pipeline)
		}
		var count int64
		if err := tx.Model(&database.JobPipeline{}).Where("user_id = ? AND slug = ?", owner, pipeline).Count(&count).Error; err != nil {
			return err
		}
		if count != 1 {
			return fmt.Errorf("%w: PLUGIN_JOB_PIPELINE_UNAVAILABLE: %s", ErrInvalidJobDefinition, pipeline)
		}
	}
	job.PluginInstallationID = installationID
	repo := NewDBRepository(tx)
	if err := repo.createJobTx(ctx, tx, owner, normalizeSlug(job.ID), "", job); err != nil {
		return err
	}
	return tx.Model(&database.Job{}).Where("id=? AND user_id=?", job.DatabaseID, owner).Updates(map[string]any{"plugin_installation_id": installationID, "plugin_digest": digest, "plugin_component_key": key, "plugin_refresh_generation": gorm.Expr("plugin_refresh_generation + 1"), "plugin_refresh_pending": true}).Error
}

// CopyManagedJobTx copies the saved definition in the owner's transaction. A retry
// of the same request returns the same copy without resetting later user edits.
func CopyManagedJobTx(ctx context.Context, tx *gorm.DB, installationID, sourceSlug, request, name string) (string, error) {
	owner, err := database.RequireUserID(ctx)
	if err != nil {
		return "", err
	}
	requestID, err := uuid.Parse(request)
	if err != nil || installationID == "" || strings.TrimSpace(name) == "" {
		return "", ErrInvalidJobDefinition
	}
	receipt := database.PluginJobCopyReceipt{UserID: owner, InstallationID: installationID, SourceSlug: normalizeSlug(sourceSlug), RequestID: requestID.String()}
	if receipt.SourceSlug == "" {
		return "", ErrInvalidJobDefinition
	}
	err = tx.Where(&receipt).Take(&receipt).Error
	if err == nil {
		return receipt.CopySlug, nil
	}
	if !errors.Is(err, gorm.ErrRecordNotFound) {
		return "", err
	}
	repo := NewDBRepository(tx)
	job, err := repo.GetJob(ctx, sourceSlug)
	if err != nil {
		return "", err
	}
	if job.PluginInstallationID != installationID {
		var count int64
		if err := tx.Model(&database.PluginJobBinding{}).
			Joins("JOIN plugin_installations p ON p.id=plugin_job_bindings.installation_id AND p.digest=plugin_job_bindings.digest").
			Where("installation_id=? AND job_id=? AND p.user_id=? AND p.disabled=?", installationID, job.DatabaseID, owner, false).Count(&count).Error; err != nil {
			return "", err
		}
		if count != 1 {
			return "", ErrJobNotFound
		}
	}
	fresh, err := uuid.NewV7()
	if err != nil {
		return "", err
	}
	id := fresh.String()
	slug := "local-" + id
	job.ID, job.Name, job.Enabled = slug, strings.TrimSpace(name), false
	job.PluginInstallationID, job.PluginDigest, job.DatabaseID = "", "", ""
	job.Metadata = Metadata{CreatedBy: "ui"}
	if err := Validate(job); err != nil {
		return "", err
	}
	if err := repo.createJobTx(ctx, tx, owner, slug, id, job); err != nil {
		return "", err
	}
	receipt.CopySlug = slug
	if err := tx.Create(&receipt).Error; err != nil {
		return "", err
	}
	return slug, tx.Model(&database.Job{}).Where("id=? AND user_id=?", id, owner).Updates(map[string]any{
		"plugin_refresh_generation": gorm.Expr("plugin_refresh_generation + 1"), "plugin_refresh_pending": true,
	}).Error
}

func (r *DBRepository) createJobTx(ctx context.Context, tx *gorm.DB, userID, slug, rowID string, job *Job) error {
	pipelineID, err := r.pipelineIDForSlugTx(ctx, tx, userID, job.Pipeline)
	if err != nil {
		return err
	}
	toolCatalogID, err := r.toolCatalogIDForNameTx(ctx, tx, userID, job, "")
	if err != nil {
		return err
	}
	row, err := jobDomainToModel(userID, slug, pipelineID, toolCatalogID, job)
	if err != nil {
		return err
	}
	row.ID = rowID
	allowed, err := r.enabledJobGrantValidTx(tx, userID, "", job)
	if err != nil {
		return err
	}
	if !allowed {
		row.Enabled = false
		job.Enabled = false
	}
	if err := tx.Create(row).Error; err != nil {
		if isUniqueConstraintError(err) {
			return fmt.Errorf("%w: %s", ErrJobAlreadyExists, slug)
		}
		return err
	}
	if err := r.saveTriggersTx(ctx, tx, userID, row.ID, job.Triggers); err != nil {
		return err
	}
	if err := r.setResourceTagsTx(ctx, tx, userID, tagResourceJob, row.ID, job.Tags); err != nil {
		return err
	}
	pipelineEnabled := pipelineID == nil
	if pipelineID != nil {
		var err error
		pipelineEnabled, err = r.pipelineEnabledByIDTx(ctx, tx, userID, *pipelineID)
		if err != nil {
			return err
		}
	}
	job.ID = slug
	job.DatabaseID = row.ID
	job.Pipeline = normalizeSlug(job.Pipeline)
	job.PipelineEnabled = pipelineEnabled
	job.Tags = uniqueSlugs(job.Tags)
	return nil
}

func (r *DBRepository) SaveJob(ctx context.Context, job *Job) error {
	userID, err := database.RequireUserID(ctx)
	if err != nil {
		return err
	}
	defer r.invalidateJobRowCacheForUser(ctx)
	if job == nil {
		return fmt.Errorf("job is required")
	}
	if err := Validate(job); err != nil {
		return err
	}
	slug := normalizeSlug(job.ID)
	if slug == "" {
		return fmt.Errorf("slug do job é obrigatório")
	}
	return r.retry(ctx, "save_job", func() error {
		return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
			pipelineID, err := r.pipelineIDForSlugTx(ctx, tx, userID, job.Pipeline)
			if err != nil {
				return err
			}
			var existing database.Job
			err = tx.Where("user_id = ? AND slug = ?", userID, slug).First(&existing).Error
			if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
				return err
			}
			if job.PluginInstallationID != "" && job.PluginInstallationID != existing.PluginInstallationID {
				return ErrPluginJobInactive
			}
			// O editor identifica a ferramenta pelo nome. Preserve o vínculo local
			// selecionado na preparação quando o nome continuar igual.
			selection := *job
			selection.PluginInstallationID = existing.PluginInstallationID
			pinnedID := ""
			if existing.ID != "" && existing.ToolName == strings.TrimSpace(job.Tool) {
				pinnedID = existing.ToolCatalogID
			} else if existing.ID != "" {
				selection.ToolOrigin = ""
			}
			toolCatalogID, err := r.toolCatalogIDForNameTx(ctx, tx, userID, &selection, pinnedID)
			if err != nil {
				return err
			}
			row, err := jobDomainToModel(userID, slug, pipelineID, toolCatalogID, job)
			if err != nil {
				return err
			}
			if existing.ID != "" {
				row.ID = existing.ID
				row.CreatedAt = existing.CreatedAt
				row.CreatedBy = existing.CreatedBy
				row.PluginInstallationID = existing.PluginInstallationID
				row.PluginDigest = existing.PluginDigest
				row.PluginRefreshPending = existing.PluginRefreshPending
				row.PluginRefreshGeneration = existing.PluginRefreshGeneration
				row.PluginComponentKey = existing.PluginComponentKey
				if row.Enabled && existing.PluginInstallationID != "" {
					if err := checkPluginJobRevision(ctx, tx, userID, &existing); err != nil {
						return err
					}
				}
			}
			allowed, err := r.enabledJobGrantValidTx(tx, userID, row.ID, job)
			if err != nil {
				return err
			}
			if !allowed {
				row.Enabled = false
				job.Enabled = false
			}
			if existing.ID == "" {
				if err := tx.Create(row).Error; err != nil {
					return err
				}
			} else {
				if err := tx.Model(&existing).Select("*").Omit("id", "created_at").Updates(row).Error; err != nil {
					return err
				}
			}
			if err := r.revokeStaleJobGrantsTx(tx, userID, row.ID, job); err != nil {
				return err
			}
			if err := r.saveTriggersTx(ctx, tx, userID, row.ID, job.Triggers); err != nil {
				return err
			}
			if err := r.setResourceTagsTx(ctx, tx, userID, tagResourceJob, row.ID, job.Tags); err != nil {
				return err
			}
			pipelineEnabled := pipelineID == nil
			if pipelineID != nil {
				var err error
				pipelineEnabled, err = r.pipelineEnabledByIDTx(ctx, tx, userID, *pipelineID)
				if err != nil {
					return err
				}
			}
			job.ID = slug
			job.DatabaseID = row.ID
			job.Pipeline = normalizeSlug(job.Pipeline)
			job.PipelineEnabled = pipelineEnabled
			job.Tags = uniqueSlugs(job.Tags)
			return nil
		})
	})
}

func (r *DBRepository) enabledJobGrantValidTx(tx *gorm.DB, userID, jobID string, job *Job) (bool, error) {
	if job == nil || !job.Enabled {
		return true, nil
	}
	fingerprint, grantable := jobprofilegrant.FingerprintForInputs(job.Tool, job.Inputs)
	if !grantable {
		return true, nil
	}
	if jobID == "" || !tx.Migrator().HasTable(&database.JobProfileGrant{}) {
		return false, nil
	}
	expression, _ := job.Inputs["profile"].(string)
	query := tx.Model(&database.JobProfileGrant{}).
		Where("user_id = ? AND job_id = ? AND delegation_fingerprint = ? AND revoked_at IS NULL",
			userID, jobID, fingerprint).
		Where("NOT EXISTS (SELECT 1 FROM profile_grant_revocation_intents WHERE profile_grant_revocation_intents.target_profile_slug = job_profile_grants.target_profile_slug)").
		Where("generation = (?)", tx.Model(&database.JobProfileGrantEpoch{}).
			Select("generation").
			Where("job_profile_grant_epochs.user_id = job_profile_grants.user_id AND job_profile_grant_epochs.job_id = job_profile_grants.job_id AND job_profile_grant_epochs.target_profile_slug = job_profile_grants.target_profile_slug AND job_profile_grant_epochs.delegation_fingerprint = job_profile_grants.delegation_fingerprint"))
	if !strings.Contains(expression, "{{") {
		query = query.Where("target_profile_slug = ?", strings.TrimSpace(expression))
	}
	var count int64
	if err := query.Count(&count).Error; err != nil {
		return false, err
	}
	return count > 0, nil
}

func (r *DBRepository) ReconcileUnauthorizedJobs(ctx context.Context) error {
	userID, err := database.RequireUserID(ctx)
	if err != nil {
		return err
	}
	return r.retry(ctx, "reconcile_unauthorized_jobs", func() error {
		return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
			var rows []database.Job
			if err := tx.Model(&database.Job{}).
				Select("jobs.*").
				Joins("LEFT JOIN tool_catalog ON tool_catalog.id = jobs.tool_catalog_id").
				Where("jobs.user_id = ? AND jobs.enabled = ? AND (TRIM(jobs.tool_name) = ? OR (TRIM(jobs.tool_name) = '' AND TRIM(tool_catalog.name) = ?))",
					userID, true, jobprofilegrant.ToolSubagent, jobprofilegrant.ToolSubagent).
				Find(&rows).Error; err != nil {
				return err
			}
			for _, row := range rows {
				var inputs map[string]any
				if err := unmarshalJSON(row.Inputs, &inputs); err != nil {
					return err
				}
				candidate := &Job{Tool: jobprofilegrant.ToolSubagent, Inputs: inputs, Enabled: true}
				allowed, err := r.enabledJobGrantValidTx(tx, userID, row.ID, candidate)
				if err != nil {
					return err
				}
				if !allowed {
					if err := tx.Model(&database.Job{}).Where("id = ? AND user_id = ?", row.ID, userID).
						Update("enabled", false).Error; err != nil {
						return err
					}
				}
			}
			return nil
		})
	})
}

func (r *DBRepository) DeleteJob(ctx context.Context, slug string) error {
	userID, err := database.RequireUserID(ctx)
	if err != nil {
		return err
	}
	defer r.invalidateJobRowCacheForUser(ctx)
	return r.retry(ctx, "delete_job", func() error {
		return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
			var row database.Job
			if err := database.ScopeByUser(ctx, tx, "user_id").Where("slug = ?", normalizeSlug(slug)).First(&row).Error; err != nil {
				return err
			}
			var runIDs []string
			if err := tx.Model(&database.JobRun{}).Where("user_id = ? AND job_id = ?", userID, row.ID).Pluck("id", &runIDs).Error; err != nil {
				return err
			}
			if len(runIDs) > 0 {
				if err := tx.Where("user_id = ? AND job_run_id IN ?", userID, runIDs).Delete(&database.JobRunEvent{}).Error; err != nil {
					return err
				}
				if err := tx.Where("user_id = ? AND job_run_id IN ?", userID, runIDs).Delete(&database.JobEvent{}).Error; err != nil {
					return err
				}
			}
			if err := tx.Where("user_id = ? AND job_id = ?", userID, row.ID).Delete(&database.JobRun{}).Error; err != nil {
				return err
			}
			if err := tx.Where("user_id = ? AND job_id = ?", userID, row.ID).Delete(&database.JobEvent{}).Error; err != nil {
				return err
			}
			if err := tx.Where("user_id = ? AND job_id = ?", userID, row.ID).Delete(&database.JobTrigger{}).Error; err != nil {
				return err
			}
			if err := tx.Where("user_id = ? AND resource_type = ? AND resource_id = ?", userID, tagResourceJob, row.ID).Delete(&database.TagAssignment{}).Error; err != nil {
				return err
			}
			if tx.Migrator().HasTable(&database.JobProfileGrant{}) {
				now := r.now().UTC()
				if tx.Migrator().HasTable(&database.JobProfileGrantEpoch{}) {
					if err := tx.Model(&database.JobProfileGrantEpoch{}).
						Where("user_id = ? AND job_id = ?", userID, row.ID).
						UpdateColumn("generation", gorm.Expr("generation + 1")).Error; err != nil {
						return err
					}
				}
				if err := tx.Model(&database.JobProfileGrant{}).
					Where("user_id = ? AND job_id = ? AND revoked_at IS NULL", userID, row.ID).
					Updates(map[string]any{"revoked_at": now, "revoked_by": "job excluído"}).Error; err != nil {
					return err
				}
			}
			return tx.Delete(&row).Error
		})
	})
}

func (r *DBRepository) revokeStaleJobGrantsTx(tx *gorm.DB, userID, jobID string, job *Job) error {
	if !tx.Migrator().HasTable(&database.JobProfileGrant{}) {
		return nil
	}
	fingerprint, grantable := jobprofilegrant.FingerprintForInputs(job.Tool, job.Inputs)
	if tx.Migrator().HasTable(&database.JobProfileGrantEpoch{}) {
		epochs := tx.Model(&database.JobProfileGrantEpoch{}).
			Where("user_id = ? AND job_id = ?", userID, jobID)
		if grantable {
			epochs = epochs.Where("delegation_fingerprint <> ?", fingerprint)
		}
		if err := epochs.UpdateColumn("generation", gorm.Expr("generation + 1")).Error; err != nil {
			return err
		}
	}
	stale := tx.Model(&database.JobProfileGrant{}).
		Where("user_id = ? AND job_id = ? AND revoked_at IS NULL", userID, jobID)
	if grantable {
		stale = stale.Where("delegation_fingerprint <> ?", fingerprint)
	}
	now := r.now().UTC()
	return stale.Updates(map[string]any{"revoked_at": now, "revoked_by": "configuração alterada"}).Error
}

func (r *DBRepository) ListTriggers(ctx context.Context, jobID string) ([]Trigger, error) {
	if _, err := database.RequireUserID(ctx); err != nil {
		return nil, err
	}
	dbID, err := r.resolveJobDBID(ctx, jobID)
	if err != nil {
		return nil, err
	}
	var rows []database.JobTrigger
	if err := r.retry(ctx, "list_triggers", func() error {
		return database.ScopeByUser(ctx, r.db.WithContext(ctx), "user_id").Where("job_id = ? AND enabled = ?", dbID, true).Order("created_at ASC").Find(&rows).Error
	}); err != nil {
		return nil, err
	}
	out := make([]Trigger, 0, len(rows))
	for _, row := range rows {
		trig, err := triggerModelToDomain(row)
		if err != nil {
			return nil, err
		}
		out = append(out, trig)
	}
	return out, nil
}

func (r *DBRepository) SaveTriggers(ctx context.Context, jobID string, triggers []Trigger) error {
	userID, err := database.RequireUserID(ctx)
	if err != nil {
		return err
	}
	dbID, err := r.resolveJobDBID(ctx, jobID)
	if err != nil {
		return err
	}
	return r.retry(ctx, "save_triggers", func() error {
		return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
			return r.saveTriggersTx(ctx, tx, userID, dbID, triggers)
		})
	})
}

func (r *DBRepository) EnsureManualTrigger(ctx context.Context, jobID string) (*Trigger, error) {
	userID, err := database.RequireUserID(ctx)
	if err != nil {
		return nil, err
	}
	dbID, err := r.resolveJobDBID(ctx, jobID)
	if err != nil {
		return nil, err
	}
	var row database.JobTrigger
	err = r.retry(ctx, "ensure_manual_trigger.lookup", func() error {
		return r.db.WithContext(ctx).Where("user_id = ? AND job_id = ? AND type = ?", userID, dbID, string(TriggerManual)).First(&row).Error
	})
	switch {
	case errors.Is(err, gorm.ErrRecordNotFound):
		row = database.JobTrigger{UserID: userID, JobID: dbID, Type: string(TriggerManual), Enabled: true}
		if err := r.retry(ctx, "ensure_manual_trigger.create", func() error {
			return r.db.WithContext(ctx).Create(&row).Error
		}); err != nil {
			return nil, err
		}
	case err != nil:
		return nil, err
	}
	trig, err := triggerModelToDomain(row)
	return &trig, err
}

func (r *DBRepository) ListToolCatalog(ctx context.Context) ([]CatalogEntry, error) {
	userID, err := database.RequireUserID(ctx)
	if err != nil {
		return nil, err
	}
	var rows []database.ToolCatalog
	if err := r.retry(ctx, "list_tool_catalog", func() error {
		return r.db.WithContext(ctx).
			Joins("LEFT JOIN mcp_servers ON mcp_servers.id = tool_catalog.mcp_server_id").
			Where("tool_catalog.user_id IS NULL OR tool_catalog.user_id = ? OR mcp_servers.user_id = ?", userID, userID).
			Order("tool_catalog.name ASC").
			Find(&rows).Error
	}); err != nil {
		return nil, err
	}
	entries := make([]CatalogEntry, 0, len(rows))
	for _, row := range rows {
		mcpServerID := ""
		if row.MCPServerID != nil {
			mcpServerID = *row.MCPServerID
		}
		schema := json.RawMessage(row.Schema)
		if len(schema) == 0 {
			schema = json.RawMessage(`{}`)
		}
		source := "internal"
		if row.Origin == tools.ToolOriginMCPBridge || row.Origin == tools.ToolOriginMCPNative {
			source = "mcp"
		}
		description := row.Description
		if description == "" && row.AvailabilityStatus != "" && row.AvailabilityStatus != tools.ToolAvailabilityAvailable {
			description = row.AvailabilityReason
		}
		entries = append(entries, CatalogEntry{
			ID:                 row.ID,
			MCPServerID:        mcpServerID,
			Name:               row.Name,
			Description:        description,
			Schema:             schema,
			Source:             source,
			Origin:             row.Origin,
			Risk:               row.Risk,
			AvailabilityStatus: row.AvailabilityStatus,
			AvailabilityReason: row.AvailabilityReason,
		})
	}
	return entries, nil
}

func (r *DBRepository) LogRun(ctx context.Context, rl *RunLog) error {
	userID, err := database.RequireUserID(ctx)
	if err != nil {
		return err
	}
	if rl == nil {
		return fmt.Errorf("run log nil")
	}
	jobRow, err := r.jobRowBySlug(ctx, rl.JobID)
	if err != nil {
		return err
	}
	triggerID, err := r.triggerIDForRun(ctx, userID, jobRow.ID, rl.Trigger)
	if err != nil {
		return err
	}
	completedAt := nullableTime(rl.CompletedAt)
	triggerData, err := marshalJSON(rl.Trigger)
	if err != nil {
		return err
	}
	events, err := marshalJSON(rl.EventsEmitted)
	if err != nil {
		return err
	}
	row := database.JobRun{
		UUIDModel:      database.UUIDModel{ID: strings.TrimSpace(rl.RunID)},
		UserID:         userID,
		JobID:          jobRow.ID,
		TriggerID:      triggerID,
		Status:         rl.Status,
		QueuedAt:       rl.QueuedAt,
		StartedAt:      rl.StartedAt,
		RootOriginType: rl.RootOriginType,
		RootOriginID:   rl.RootOriginID,
		CompletedAt:    completedAt,
		DurationMs:     durationMillis(rl.StartedAt, rl.CompletedAt),
		Error:          rl.Error,
		RetryCount:     rl.RetryCount,
		IsDryRun:       rl.IsDryRun,
		TriggerData:    triggerData,
		EventsEmitted:  events,
	}
	row.Provenance, err = marshalJSON(rl.Provenance)
	if err != nil {
		return err
	}
	if row.QueuedAt.IsZero() {
		row.QueuedAt = row.StartedAt
		if row.QueuedAt.IsZero() {
			row.QueuedAt = r.now()
		}
	}
	return r.retry(ctx, "log_run", func() error {
		return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
			if err := tx.Create(&row).Error; err != nil {
				return err
			}
			rl.RunID = row.ID
			for i, event := range rl.RunEvents {
				event.RunID = row.ID
				event.RootOriginType, event.RootOriginID, event.Provenance = rl.RootOriginType, rl.RootOriginID, rl.Provenance
				if event.Sequence <= 0 {
					event.Sequence = i + 1
				}
				if event.Timestamp.IsZero() {
					event.Timestamp = r.now()
				}
				data, err := marshalJSON(event.Data)
				if err != nil {
					return err
				}
				eventRow := database.JobRunEvent{
					UUIDModel:      database.UUIDModel{ID: strings.TrimSpace(event.ID)},
					UserID:         userID,
					JobRunID:       row.ID,
					Sequence:       event.Sequence,
					OccurredAt:     event.Timestamp,
					Type:           event.Type,
					Message:        event.Message,
					Data:           data,
					RootOriginType: event.RootOriginType,
					RootOriginID:   event.RootOriginID,
					Provenance:     row.Provenance,
				}
				if err := tx.Create(&eventRow).Error; err != nil {
					return err
				}
			}
			for _, event := range rl.DomainEvents {
				event.RunID = row.ID
				if event.Timestamp.IsZero() {
					event.Timestamp = r.now()
				}
				data, err := marshalJSON(event.Data)
				if err != nil {
					return err
				}
				eventRow := database.JobEvent{
					UUIDModel:  database.UUIDModel{ID: strings.TrimSpace(event.ID)},
					UserID:     userID,
					JobID:      &jobRow.ID,
					JobRunID:   &row.ID,
					OccurredAt: event.Timestamp,
					Type:       event.Type,
					Event:      event.Event,
					Message:    event.Message,
					Data:       data,
				}
				if err := tx.Create(&eventRow).Error; err != nil {
					return err
				}
			}
			return nil
		})
	})
}

// Mesmo orçamento máximo da política de contenção SQLite. Inclui o preflight
// e a espera por conexão, inclusive para contextos duráveis WithoutCancel.
const runStatePersistenceTimeout = 4 * time.Second

// PersistRunState grava uma transição incremental do runtime. O run e o
// job_run_event são escritos na mesma transação; quando a transição é elegível
// para ativação contextual, o fato normalizado e sua outbox entram nessa mesma
// transação. A ausência do schema da outbox não habilita fallback para o
// EventBus: apenas deixa o adapter durável indisponível até a migração central.
func (r *DBRepository) PersistRunState(ctx context.Context, rl *RunLog, event *RunEvent) error {
	userID, err := database.RequireUserID(ctx)
	if err != nil {
		return err
	}
	if rl == nil || event == nil {
		return fmt.Errorf("run e evento são obrigatórios")
	}
	if strings.TrimSpace(rl.RunID) == "" || strings.TrimSpace(rl.JobID) == "" {
		return fmt.Errorf("run/job id são obrigatórios")
	}
	ctx, cancel := context.WithTimeout(ctx, runStatePersistenceTimeout)
	defer cancel()
	deadline, _ := ctx.Deadline()
	jobRow, err := r.jobRowBySlug(ctx, rl.JobID)
	if err != nil {
		return err
	}
	if rl.QueuedAt.IsZero() {
		rl.QueuedAt = r.now()
	}
	if event.Timestamp.IsZero() {
		event.Timestamp = r.now()
	}
	if strings.TrimSpace(event.ID) == "" {
		id, err := uuid.NewV7()
		if err != nil {
			return err
		}
		event.ID = id.String()
	}
	if !isUUIDv7(event.ID) {
		return fmt.Errorf("run event id deve ser UUIDv7")
	}
	if event.RunID == "" {
		event.RunID = rl.RunID
	}
	if event.RunID != rl.RunID {
		return fmt.Errorf("evento pertence a outro run")
	}
	// O runtime usa (unknown, "") quando não há prova de origem. Esse par é
	// uma marca explícita de desconhecido, não uma origem parcial; ele permite
	// a timeline normal, mas commandJobFact o mantém inelegível para outbox.
	unknownRoot := strings.TrimSpace(rl.RootOriginType) == "unknown" && strings.TrimSpace(rl.RootOriginID) == ""
	if !unknownRoot && (rl.RootOriginType != "" && rl.RootOriginID == "" || rl.RootOriginType == "" && rl.RootOriginID != "") {
		return fmt.Errorf("root origin type/id devem ser informados juntos")
	}
	event.RootOriginType, event.RootOriginID, event.Provenance = rl.RootOriginType, rl.RootOriginID, rl.Provenance
	data, err := marshalJSON(event.Data)
	if err != nil {
		return err
	}
	triggerData, err := marshalJSON(rl.Trigger)
	if err != nil {
		return err
	}
	triggerID, err := r.triggerIDForRun(ctx, userID, jobRow.ID, rl.Trigger)
	if err != nil {
		return err
	}
	eventsEmitted, err := marshalJSON(rl.EventsEmitted)
	if err != nil {
		return err
	}
	provenance, err := marshalJSON(rl.Provenance)
	if err != nil {
		return err
	}
	outboxReady := r.commandEvents != nil && r.commandEvents.Ready(ctx)

	return database.WithSQLiteImmediateTransactionOnce(ctx, deadline, r.db, "jobs.persist_run_state", func(tx *gorm.DB) error {
		var row database.JobRun
		err := tx.Where("user_id = ? AND id = ?", userID, strings.TrimSpace(rl.RunID)).First(&row).Error
		if errors.Is(err, gorm.ErrRecordNotFound) {
			if event.Type != RunStatusQueued || rl.Status != RunStatusQueued {
				return fmt.Errorf("run incremental deve nascer em queued")
			}
			row = database.JobRun{
				UUIDModel: database.UUIDModel{ID: strings.TrimSpace(rl.RunID)}, UserID: userID,
				JobID: jobRow.ID, TriggerID: "", Status: RunStatusQueued, QueuedAt: rl.QueuedAt,
				TriggerData: triggerData, EventsEmitted: eventsEmitted, IsDryRun: rl.IsDryRun,
				RootOriginType: rl.RootOriginType, RootOriginID: rl.RootOriginID, Provenance: provenance,
			}
			row.TriggerID = triggerID
			// started_at precisa ser NULL na fila; map insert evita que o zero
			// value de time.Time vire uma data sentinela no SQLite.
			values := map[string]any{
				"id": row.ID, "user_id": row.UserID, "job_id": row.JobID, "trigger_id": row.TriggerID,
				"status": row.Status, "queued_at": row.QueuedAt, "started_at": nil,
				"trigger_data": row.TriggerData, "events_emitted": row.EventsEmitted, "is_dry_run": row.IsDryRun,
				"root_origin_type": row.RootOriginType, "root_origin_id": row.RootOriginID, "provenance": row.Provenance,
			}
			if err := tx.Table("job_runs").Create(values).Error; err != nil {
				return err
			}
		} else if err != nil {
			return err
		} else if row.UserID != userID || row.JobID != jobRow.ID {
			return gorm.ErrRecordNotFound
		}
		if rl.RootOriginType == "" && rl.RootOriginID == "" && row.RootOriginType != "" && row.RootOriginID != "" {
			rl.RootOriginType, rl.RootOriginID = row.RootOriginType, row.RootOriginID
			_ = unmarshalJSON(row.Provenance, &rl.Provenance)
		}
		provenance, err = marshalJSON(rl.Provenance)
		if err != nil {
			return err
		}

		updates := map[string]any{
			"status": rl.Status, "queued_at": rl.QueuedAt, "completed_at": nullableTime(rl.CompletedAt),
			"duration_ms": durationMillis(rl.StartedAt, rl.CompletedAt), "error": rl.Error,
			"retry_count": rl.RetryCount, "is_dry_run": rl.IsDryRun, "trigger_data": triggerData,
			"events_emitted": eventsEmitted,
		}
		if rl.RootOriginType != "" && rl.RootOriginID != "" {
			updates["root_origin_type"], updates["root_origin_id"], updates["provenance"] = rl.RootOriginType, rl.RootOriginID, provenance
		}
		if rl.StartedAt.IsZero() {
			updates["started_at"] = nil
		} else {
			updates["started_at"] = rl.StartedAt
		}
		if err := tx.Model(&database.JobRun{}).Where("user_id = ? AND id = ?", userID, rl.RunID).Updates(updates).Error; err != nil {
			return err
		}

		var existing database.JobRunEvent
		err = tx.Where("user_id = ? AND id = ?", userID, event.ID).First(&existing).Error
		if errors.Is(err, gorm.ErrRecordNotFound) {
			sequence := event.Sequence
			if sequence <= 0 {
				if err := tx.Model(&database.JobRunEvent{}).Where("user_id = ? AND job_run_id = ?", userID, rl.RunID).Select("COALESCE(MAX(sequence), 0)").Scan(&sequence).Error; err != nil {
					return err
				}
				sequence++
			}
			existing = database.JobRunEvent{UUIDModel: database.UUIDModel{ID: event.ID}, UserID: userID, JobRunID: rl.RunID, Sequence: sequence, OccurredAt: event.Timestamp, Type: event.Type, Message: event.Message, Data: data, RootOriginType: rl.RootOriginType, RootOriginID: rl.RootOriginID, Provenance: provenance}
			if err := tx.Create(&existing).Error; err != nil {
				return err
			}
		} else if err != nil {
			return err
		} else if existing.UserID != userID || existing.JobRunID != rl.RunID || existing.Sequence != event.Sequence && event.Sequence > 0 || existing.Type != event.Type || existing.Message != event.Message || existing.Data != data {
			return fmt.Errorf("run event %s: %w", event.ID, commandjobevents.ErrFingerprintConflict)
		}
		event.ID, event.Sequence = existing.ID, existing.Sequence
		event.RootOriginType, event.RootOriginID = existing.RootOriginType, existing.RootOriginID
		_ = unmarshalJSON(existing.Provenance, &event.Provenance)
		if err := persistDomainEventsTx(ctx, tx, userID, jobRow, rl.RunID, rl.DomainEvents); err != nil {
			return err
		}

		if fact, ok := commandJobFact(userID, *jobRow, rl, event); ok && outboxReady {
			if err := r.commandEvents.InsertFactTx(tx, fact); err != nil {
				return err
			}
		}
		return nil
	})
}

func persistDomainEventsTx(ctx context.Context, tx *gorm.DB, userID string, jobRow *database.Job, runID string, entries []EventEntry) error {
	for index := range entries {
		entry := &entries[index]
		if strings.TrimSpace(entry.ID) == "" {
			id, err := uuid.NewV7()
			if err != nil {
				return err
			}
			entry.ID = id.String()
		}
		if entry.Timestamp.IsZero() {
			entry.Timestamp = time.Now()
		}
		entry.RunID = runID
		data, err := marshalJSON(entry.Data)
		if err != nil {
			return err
		}
		var existing database.JobEvent
		err = tx.WithContext(ctx).Where("user_id = ? AND id = ?", userID, entry.ID).First(&existing).Error
		if err == nil {
			continue
		}
		if !errors.Is(err, gorm.ErrRecordNotFound) {
			return err
		}
		jobID := jobRow.ID
		runIDCopy := runID
		row := database.JobEvent{
			UUIDModel: database.UUIDModel{ID: entry.ID}, UserID: userID, JobID: &jobID, JobRunID: &runIDCopy,
			OccurredAt: entry.Timestamp, Type: entry.Type, Event: entry.Event, Message: entry.Message, Data: data,
		}
		if err := tx.WithContext(ctx).Create(&row).Error; err != nil {
			return err
		}
	}
	return nil
}

func commandJobFact(userID string, jobRow database.Job, rl *RunLog, event *RunEvent) (commandjobevents.Fact, bool) {
	state := ""
	switch event.Type {
	case RunStatusQueued:
		state = commandjobevents.StateQueued
	case RunStatusRunning:
		state = commandjobevents.StateStarted
	case "retry_scheduled", RunStatusRetrying:
		state = commandjobevents.StateRetryScheduled
	case RunStatusCompleted:
		state = commandjobevents.StateCompleted
	case RunStatusFailed:
		state = commandjobevents.StateFailed
	case RunStatusSkipped:
		state = commandjobevents.StateSkipped
	default:
		return commandjobevents.Fact{}, false
	}
	rootType := strings.TrimSpace(rl.RootOriginType)
	rootID := strings.TrimSpace(rl.RootOriginID)
	if !commandJobRootEligible(rootType) || rootID == "" || strings.TrimSpace(jobRow.ID) == "" || !isUUIDv7(jobRow.ID) || !isUUIDv7(event.ID) {
		return commandjobevents.Fact{}, false
	}
	return commandjobevents.Fact{
		SchemaVersion: commandjobevents.SchemaVersion, EventName: commandjobevents.SchemaVersion,
		SourceEventID: event.ID, UserID: userID, JobDatabaseID: jobRow.ID, JobSlug: jobRow.Slug,
		RunID: rl.RunID, RunEventID: event.ID, Sequence: event.Sequence, State: state,
		OccurredAt: event.Timestamp, RootOriginType: rootType, RootOriginID: rootID, Provenance: rl.Provenance,
	}, true
}

func commandJobRootEligible(rootType string) bool {
	switch rootType {
	case "manual", "cron", "interval", "user_hotkey", "internal_event":
		return true
	default:
		return false
	}
}

func isUUIDv7(value string) bool {
	id, err := uuid.Parse(value)
	return err == nil && id.Version() == 7 && id.Variant() == uuid.RFC4122 && id.String() == value
}

func (r *DBRepository) GetRuns(ctx context.Context, jobID string, limit int) ([]RunLog, error) {
	if _, err := database.RequireUserID(ctx); err != nil {
		return nil, err
	}
	jobRow, err := r.jobRowBySlug(ctx, jobID)
	if err != nil {
		return nil, err
	}
	query := database.ScopeByUser(ctx, r.db.WithContext(ctx), "user_id").Where("job_id = ?", jobRow.ID).
		Order("started_at DESC, created_at DESC, id DESC")
	if limit > 0 {
		query = query.Limit(limit)
	}
	var rows []database.JobRun
	if err := r.retry(ctx, "get_runs", func() error {
		return query.Find(&rows).Error
	}); err != nil {
		return nil, err
	}
	out := make([]RunLog, 0, len(rows))
	for _, row := range rows {
		out = append(out, runModelToDomain(row, jobRow.Slug))
	}
	return out, nil
}

func (r *DBRepository) ListRuns(ctx context.Context, jobID string, filter RunFilter) ([]RunLog, error) {
	if _, err := database.RequireUserID(ctx); err != nil {
		return nil, err
	}
	jobRow, err := r.jobRowBySlug(ctx, jobID)
	if err != nil {
		return nil, err
	}
	query := database.ScopeByUser(ctx, r.db.WithContext(ctx), "user_id").Where("job_id = ?", jobRow.ID).
		Order("started_at DESC, created_at DESC, id DESC")
	if len(filter.Status) > 0 {
		query = query.Where("status IN ?", filter.Status)
	}
	if !filter.StartedAfter.IsZero() {
		query = query.Where("started_at >= ?", filter.StartedAfter)
	}
	if !filter.StartedBefore.IsZero() {
		query = query.Where("started_at < ?", filter.StartedBefore)
	}
	if !filter.IncludeDryRun {
		query = query.Where("is_dry_run = ?", false)
	}
	limit := filter.Limit
	if limit <= 0 {
		limit = 20
	}
	if limit > 100 {
		limit = 100
	}
	query = query.Limit(limit)
	var rows []database.JobRun
	if err := r.retry(ctx, "list_runs", func() error {
		return query.Find(&rows).Error
	}); err != nil {
		return nil, err
	}
	out := make([]RunLog, 0, len(rows))
	for _, row := range rows {
		out = append(out, runModelToDomain(row, jobRow.Slug))
	}
	return out, nil
}

func (r *DBRepository) GetLastRuns(ctx context.Context, jobIDs []string) (map[string]*RunLog, error) {
	userID, err := database.RequireUserID(ctx)
	if err != nil {
		return nil, err
	}
	slugs := uniqueSlugs(jobIDs)
	out := make(map[string]*RunLog, len(slugs))
	if len(slugs) == 0 {
		return out, nil
	}
	type lastRunRow struct {
		database.JobRun
		JobSlug string `gorm:"column:job_slug"`
	}
	var rows []lastRunRow
	if err := r.retry(ctx, "get_last_runs", func() error {
		return r.db.WithContext(ctx).
			Raw(`
			SELECT *
			FROM (
				SELECT
					job_runs.*,
					jobs.slug AS job_slug,
					ROW_NUMBER() OVER (
						PARTITION BY job_runs.job_id
						ORDER BY job_runs.started_at DESC, job_runs.created_at DESC, job_runs.id DESC
					) AS rn
				FROM job_runs
				JOIN jobs ON jobs.id = job_runs.job_id
				WHERE job_runs.user_id = ? AND jobs.user_id = ? AND jobs.slug IN ?
			)
			WHERE rn = 1
			ORDER BY started_at DESC, created_at DESC
		`, userID, userID, slugs).
			Scan(&rows).Error
	}); err != nil {
		return nil, err
	}
	for _, row := range rows {
		if row.JobSlug == "" {
			continue
		}
		rl := runModelToDomain(row.JobRun, row.JobSlug)
		out[row.JobSlug] = &rl
	}
	return out, nil
}

func (r *DBRepository) GetRun(ctx context.Context, jobID, runID string) (*RunLog, error) {
	if _, err := database.RequireUserID(ctx); err != nil {
		return nil, err
	}
	jobRow, err := r.jobRowBySlug(ctx, jobID)
	if err != nil {
		return nil, err
	}
	var row database.JobRun
	if err := r.retry(ctx, "get_run", func() error {
		return database.ScopeByUser(ctx, r.db.WithContext(ctx), "user_id").
			Where("job_id = ? AND id = ?", jobRow.ID, strings.TrimSpace(runID)).First(&row).Error
	}); err != nil {
		return nil, err
	}
	rl := runModelToDomain(row, jobRow.Slug)
	runs := []RunLog{rl}
	if err := r.hydrateRunLogsFromLedger(ctx, runs); err != nil {
		return nil, err
	}
	rl = runs[0]
	return &rl, nil
}

func (r *DBRepository) GetRunDetail(ctx context.Context, jobID, runID string) (*RunDetail, error) {
	run, err := r.GetRun(ctx, jobID, runID)
	if err != nil {
		return nil, err
	}
	runEvents, err := r.GetRunEvents(ctx, run.RunID)
	if err != nil {
		return nil, err
	}
	domainEvents, err := r.listDomainEvents(ctx, EventFilter{RunID: run.RunID})
	if err != nil {
		return nil, err
	}
	return &RunDetail{
		RunLog:       *run,
		RunEvents:    runEvents,
		DomainEvents: domainEvents,
	}, nil
}

func (r *DBRepository) LogEvent(ctx context.Context, entry *EventEntry) error {
	userID, err := database.RequireUserID(ctx)
	if err != nil {
		return err
	}
	if entry == nil {
		return fmt.Errorf("event entry nil")
	}
	var jobID *string
	if strings.TrimSpace(entry.JobID) != "" {
		jobRow, err := r.jobRowBySlug(ctx, entry.JobID)
		if err != nil {
			return err
		}
		jobID = &jobRow.ID
	}
	var runID *string
	if strings.TrimSpace(entry.RunID) != "" {
		var run database.JobRun
		if err := database.ScopeByUser(ctx, r.db.WithContext(ctx), "user_id").
			Where("id = ?", strings.TrimSpace(entry.RunID)).First(&run).Error; err != nil {
			return err
		}
		runID = &run.ID
	}
	data, err := marshalJSON(entry.Data)
	if err != nil {
		return err
	}
	occurredAt := entry.Timestamp
	if occurredAt.IsZero() {
		occurredAt = r.now()
	}
	row := database.JobEvent{
		UUIDModel:  database.UUIDModel{ID: strings.TrimSpace(entry.ID)},
		UserID:     userID,
		JobID:      jobID,
		JobRunID:   runID,
		OccurredAt: occurredAt,
		Type:       entry.Type,
		Event:      entry.Event,
		Message:    entry.Message,
		Data:       data,
	}
	return r.retry(ctx, "log_event", func() error {
		return r.db.WithContext(ctx).Create(&row).Error
	})
}

func (r *DBRepository) listDomainEvents(ctx context.Context, filter EventFilter) ([]EventEntry, error) {
	userID, err := database.RequireUserID(ctx)
	if err != nil {
		return nil, err
	}
	type eventRow struct {
		ID         string    `gorm:"column:id"`
		JobSlug    string    `gorm:"column:job_slug"`
		OccurredAt time.Time `gorm:"column:occurred_at"`
		Type       string    `gorm:"column:type"`
		Event      string    `gorm:"column:event"`
		Message    string    `gorm:"column:message"`
		Data       string    `gorm:"column:data"`
		JobRunID   string    `gorm:"column:job_run_id"`
	}
	where := []string{"job_events.user_id = ?"}
	args := []any{userID}
	if filter.JobID != "" {
		where = append(where, "jobs.slug = ?")
		args = append(args, normalizeSlug(filter.JobID))
	}
	if filter.Type != "" {
		where = append(where, "job_events.type = ?")
		args = append(args, filter.Type)
	}
	if filter.Event != "" {
		where = append(where, "job_events.event = ?")
		args = append(args, filter.Event)
	}
	if runID := strings.TrimSpace(filter.RunID); runID != "" {
		where = append(where, "job_events.job_run_id = ?")
		args = append(args, runID)
	}
	if !filter.StartAt.IsZero() {
		where = append(where, "job_events.occurred_at >= ?")
		args = append(args, filter.StartAt)
	}
	if !filter.EndAt.IsZero() {
		where = append(where, "job_events.occurred_at < ?")
		args = append(args, filter.EndAt)
	}
	offset := filter.Offset
	if offset < 0 {
		offset = 0
	}
	sql := `SELECT job_events.id AS id, COALESCE(jobs.slug, '') AS job_slug, job_events.occurred_at AS occurred_at, job_events.type AS type, job_events.event AS event, job_events.message AS message, job_events.data AS data, COALESCE(job_events.job_run_id, '') AS job_run_id, job_events.created_at AS created_at FROM job_events LEFT JOIN jobs ON jobs.id = job_events.job_id WHERE ` + strings.Join(where, " AND ") + " ORDER BY job_events.occurred_at DESC, job_events.created_at DESC, job_events.id DESC"
	if filter.Limit > 0 {
		args = append(args, filter.Limit, offset)
		sql += " LIMIT ? OFFSET ?"
	}
	var rows []eventRow
	if err := r.retry(ctx, "list_domain_events", func() error {
		return r.db.WithContext(ctx).Raw(sql, args...).Scan(&rows).Error
	}); err != nil {
		return nil, err
	}
	out := make([]EventEntry, 0, len(rows))
	for _, row := range rows {
		var data map[string]any
		_ = unmarshalJSON(row.Data, &data)
		if row.JobRunID != "" {
			if data == nil {
				data = make(map[string]any)
			}
			data["run_id"] = row.JobRunID
		}
		out = append(out, EventEntry{
			ID:        row.ID,
			JobID:     row.JobSlug,
			RunID:     row.JobRunID,
			Timestamp: row.OccurredAt,
			Type:      row.Type,
			Event:     row.Event,
			Message:   row.Message,
			Data:      data,
		})
	}
	return out, nil
}

func (r *DBRepository) ListEvents(ctx context.Context, filter EventFilter) ([]EventEntry, error) {
	userID, err := database.RequireUserID(ctx)
	if err != nil {
		return nil, err
	}
	type combinedEventRow struct {
		ID         string    `gorm:"column:id"`
		JobSlug    string    `gorm:"column:job_slug"`
		OccurredAt time.Time `gorm:"column:occurred_at"`
		Type       string    `gorm:"column:type"`
		Event      string    `gorm:"column:event"`
		Message    string    `gorm:"column:message"`
		Data       string    `gorm:"column:data"`
		JobRunID   string    `gorm:"column:job_run_id"`
	}
	whereJobEvents := []string{"job_events.user_id = ?"}
	jobArgs := []any{userID}
	whereRunEvents := []string{"job_run_events.user_id = ?"}
	runArgs := []any{userID}
	if filter.JobID != "" {
		whereJobEvents = append(whereJobEvents, "jobs.slug = ?")
		jobArgs = append(jobArgs, normalizeSlug(filter.JobID))
		whereRunEvents = append(whereRunEvents, "jobs.slug = ?")
		runArgs = append(runArgs, normalizeSlug(filter.JobID))
	}
	if filter.Type != "" {
		whereJobEvents = append(whereJobEvents, "job_events.type = ?")
		jobArgs = append(jobArgs, filter.Type)
		whereRunEvents = append(whereRunEvents, "job_run_events.type = ?")
		runArgs = append(runArgs, filter.Type)
	}
	if filter.Event != "" {
		whereJobEvents = append(whereJobEvents, "job_events.event = ?")
		jobArgs = append(jobArgs, filter.Event)
	}
	if runID := strings.TrimSpace(filter.RunID); runID != "" {
		whereJobEvents = append(whereJobEvents, "job_events.job_run_id = ?")
		jobArgs = append(jobArgs, runID)
		whereRunEvents = append(whereRunEvents, "job_run_events.job_run_id = ?")
		runArgs = append(runArgs, runID)
	}
	if !filter.StartAt.IsZero() {
		whereJobEvents = append(whereJobEvents, "job_events.occurred_at >= ?")
		jobArgs = append(jobArgs, filter.StartAt)
		whereRunEvents = append(whereRunEvents, "job_run_events.occurred_at >= ?")
		runArgs = append(runArgs, filter.StartAt)
	}
	if !filter.EndAt.IsZero() {
		whereJobEvents = append(whereJobEvents, "job_events.occurred_at < ?")
		jobArgs = append(jobArgs, filter.EndAt)
		whereRunEvents = append(whereRunEvents, "job_run_events.occurred_at < ?")
		runArgs = append(runArgs, filter.EndAt)
	}
	offset := filter.Offset
	if offset < 0 {
		offset = 0
	}

	jobSQL := `SELECT job_events.id AS id, COALESCE(jobs.slug, '') AS job_slug, job_events.occurred_at AS occurred_at, job_events.type AS type, job_events.event AS event, job_events.message AS message, job_events.data AS data, COALESCE(job_events.job_run_id, '') AS job_run_id, job_events.created_at AS created_at FROM job_events LEFT JOIN jobs ON jobs.id = job_events.job_id WHERE ` + strings.Join(whereJobEvents, " AND ")
	parts := []string{jobSQL}
	args := append([]any{}, jobArgs...)
	if filter.Event == "" {
		runSQL := `SELECT job_run_events.id AS id, jobs.slug AS job_slug, job_run_events.occurred_at AS occurred_at, job_run_events.type AS type, '' AS event, job_run_events.message AS message, job_run_events.data AS data, job_run_events.job_run_id AS job_run_id, job_run_events.created_at AS created_at FROM job_run_events JOIN job_runs ON job_runs.id = job_run_events.job_run_id AND job_runs.user_id = job_run_events.user_id JOIN jobs ON jobs.id = job_runs.job_id WHERE ` + strings.Join(whereRunEvents, " AND ")
		parts = append(parts, runSQL)
		args = append(args, runArgs...)
	}
	sql := "SELECT * FROM (" + strings.Join(parts, " UNION ALL ") + ") AS combined ORDER BY occurred_at DESC, created_at DESC, id DESC"
	if filter.Limit > 0 {
		args = append(args, filter.Limit, offset)
		sql += " LIMIT ? OFFSET ?"
	}
	var rows []combinedEventRow
	if err := r.retry(ctx, "list_events", func() error {
		return r.db.WithContext(ctx).Raw(sql, args...).Scan(&rows).Error
	}); err != nil {
		return nil, err
	}
	out := make([]EventEntry, 0, len(rows))
	for _, row := range rows {
		var data map[string]any
		_ = unmarshalJSON(row.Data, &data)
		if row.JobRunID != "" {
			if data == nil {
				data = make(map[string]any)
			}
			data["run_id"] = row.JobRunID
		}
		out = append(out, EventEntry{
			ID:        row.ID,
			JobID:     row.JobSlug,
			RunID:     row.JobRunID,
			Timestamp: row.OccurredAt,
			Type:      row.Type,
			Event:     row.Event,
			Message:   row.Message,
			Data:      data,
		})
	}
	return out, nil
}

func (r *DBRepository) LogRunEvent(ctx context.Context, entry *RunEvent) error {
	userID, err := database.RequireUserID(ctx)
	if err != nil {
		return err
	}
	if entry == nil {
		return fmt.Errorf("run event nil")
	}
	var run database.JobRun
	if err := database.ScopeByUser(ctx, r.db.WithContext(ctx), "user_id").
		Where("id = ?", strings.TrimSpace(entry.RunID)).First(&run).Error; err != nil {
		return err
	}
	data, err := marshalJSON(entry.Data)
	if err != nil {
		return err
	}
	occurredAt := entry.Timestamp
	if occurredAt.IsZero() {
		occurredAt = r.now()
	}
	return r.retry(ctx, "log_run_event", func() error {
		return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
			sequence := entry.Sequence
			if sequence <= 0 {
				var maxSequence int
				if err := tx.Model(&database.JobRunEvent{}).
					Where("user_id = ? AND job_run_id = ?", userID, run.ID).
					Select("COALESCE(MAX(sequence), 0)").
					Scan(&maxSequence).Error; err != nil {
					return err
				}
				sequence = maxSequence + 1
			}
			row := database.JobRunEvent{
				UUIDModel:  database.UUIDModel{ID: strings.TrimSpace(entry.ID)},
				UserID:     userID,
				JobRunID:   run.ID,
				Sequence:   sequence,
				OccurredAt: occurredAt,
				Type:       entry.Type,
				Message:    entry.Message,
				Data:       data,
			}
			if err := tx.Create(&row).Error; err != nil {
				return err
			}
			entry.ID = row.ID
			entry.Sequence = sequence
			return nil
		})
	})
}

func (r *DBRepository) GetRunEvents(ctx context.Context, runID string) ([]RunEvent, error) {
	if _, err := database.RequireUserID(ctx); err != nil {
		return nil, err
	}
	var rows []database.JobRunEvent
	if err := r.retry(ctx, "get_run_events", func() error {
		return database.ScopeByUser(ctx, r.db.WithContext(ctx), "user_id").
			Where("job_run_id = ?", strings.TrimSpace(runID)).Order("sequence ASC").Find(&rows).Error
	}); err != nil {
		return nil, err
	}
	out := make([]RunEvent, 0, len(rows))
	for _, row := range rows {
		out = append(out, runEventModelToDomain(row))
	}
	return out, nil
}

// deleteRunDependenciesByIDs remove em cascata os dados técnicos associados aos
// runs informados (tool_invocations de origem job_run, eventos de timeline e
// eventos de domínio), antes da remoção dos próprios job_runs. Escopado por
// usuário do contexto. Não remove os job_runs em si — isso fica a cargo do
// chamador, que define o critério (idade ou contagem).
func (r *DBRepository) deleteRunDependenciesByIDsTx(ctx context.Context, tx *gorm.DB, runIDs []string, hasToolInvocations bool) error {
	if len(runIDs) == 0 {
		return nil
	}
	for _, batch := range stringBatches(runIDs, sqliteDeleteBatchSize) {
		// tool_invocations: remove execuções técnicas associadas aos runs purgados.
		// Best-effort: pode não existir em migrações parciais.
		if hasToolInvocations {
			target := database.ScopeByUser(ctx, tx.WithContext(ctx).Model(&database.ToolInvocation{}), "user_id").
				Where("origin_type = ? AND origin_id IN ?", toolinvocations.OriginJobRun, batch)
			if _, err := database.DeleteToolInvocationsWithChildrenDetachedTx(ctx, tx, target); err != nil {
				return err
			}
		}
		if err := database.ScopeByUser(ctx, tx.WithContext(ctx), "user_id").
			Where("job_run_id IN ?", batch).Delete(&database.JobRunEvent{}).Error; err != nil {
			return err
		}
		if err := database.ScopeByUser(ctx, tx.WithContext(ctx), "user_id").
			Where("job_run_id IN ?", batch).Delete(&database.JobEvent{}).Error; err != nil {
			return err
		}
	}
	return nil
}

func (r *DBRepository) deleteRunsByIDsTx(ctx context.Context, tx *gorm.DB, runIDs []string) (int64, error) {
	deleted := int64(0)
	for _, batch := range stringBatches(runIDs, sqliteDeleteBatchSize) {
		res := database.ScopeByUser(ctx, tx.WithContext(ctx), "user_id").
			Where("id IN ?", batch).Delete(&database.JobRun{})
		if res.Error != nil {
			return deleted, res.Error
		}
		deleted += res.RowsAffected
	}
	return deleted, nil
}

func (r *DBRepository) CleanOldRuns(ctx context.Context, maxAge time.Duration) (int, error) {
	var total int
	for {
		deleted, more, err := r.CleanOldRunsBatch(ctx, maxAge, retentionBatchSize)
		total += deleted
		if err != nil || !more {
			return total, err
		}
	}
}

func (r *DBRepository) CleanOldRunsBatch(ctx context.Context, maxAge time.Duration, limit int) (int, bool, error) {
	userID, err := database.RequireUserID(ctx)
	if err != nil {
		return 0, false, err
	}
	if limit <= 0 {
		return 0, false, fmt.Errorf("limite de retenção inválido")
	}
	now := r.now()
	cutoff := now.Add(-maxAge)
	deleted := int64(0)
	more := false
	hasToolInvocations := r.db.WithContext(ctx).Migrator().HasTable(&database.ToolInvocation{})
	err = r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var runIDs []string
		query := database.ScopeByUser(ctx, tx.Model(&database.JobRun{}), "user_id").
			Where("julianday(COALESCE(started_at, queued_at)) < julianday(?)", cutoff.UTC())
		query = r.retainableRunQuery(query, userID, now)
		// Todos os candidatos já venceram a política de idade. Ordenar pela
		// expressão COALESCE exige examinar e ordenar o histórico inteiro antes
		// do LIMIT; a manutenção só precisa de qualquer lote elegível.
		if err := query.Limit(limit+1).Pluck("id", &runIDs).Error; err != nil {
			return err
		}
		more = len(runIDs) > limit
		if more {
			runIDs = runIDs[:limit]
		}
		if err := r.deleteRunDependenciesByIDsTx(ctx, tx, runIDs, hasToolInvocations); err != nil {
			return err
		}
		var err error
		deleted, err = r.deleteRunsByIDsTx(ctx, tx, runIDs)
		return err
	})
	if err != nil {
		return 0, false, err
	}
	return int(deleted), more, nil
}

// CleanRunsExceedingCount mantém apenas os `keepPerJob` runs mais recentes por
// job (do usuário do contexto), removendo o excedente em cascata. Complementa a
// retenção por idade para conter jobs de alta frequência (AEP-0074, D4).
// keepPerJob <= 0 desativa a limpeza.
func (r *DBRepository) CleanRunsExceedingCount(ctx context.Context, keepPerJob int) (int, error) {
	var total int
	for {
		deleted, more, err := r.CleanRunsExceedingCountBatch(ctx, keepPerJob, retentionBatchSize)
		total += deleted
		if err != nil || !more {
			return total, err
		}
	}
}

func (r *DBRepository) CleanRunsExceedingCountBatch(ctx context.Context, keepPerJob, limit int) (int, bool, error) {
	userID, err := database.RequireUserID(ctx)
	if err != nil {
		return 0, false, err
	}
	if keepPerJob <= 0 {
		return 0, false, nil
	}
	if limit <= 0 {
		return 0, false, fmt.Errorf("limite de retenção inválido")
	}
	// Enumera os runs de cada job em ordem decrescente (mais recentes primeiro)
	// com uma window function e remove tudo além dos `keepPerJob` mais novos.
	// Evita a subquery correlacionada O(n²) por job — relevante justamente nos
	// jobs de alta frequência que este cap quer conter. O desempate por id trata
	// started_at idêntico.
	deleted := int64(0)
	more := false
	hasToolInvocations := r.db.WithContext(ctx).Migrator().HasTable(&database.ToolInvocation{})
	err = r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		// Seleção e remoção usam o mesmo snapshot transacional: uma lease
		// não pode ser concedida entre a escolha do run e sua exclusão.
		ranked := tx.Model(&database.JobRun{}).
			Select("id, ROW_NUMBER() OVER (PARTITION BY job_id ORDER BY julianday(COALESCE(started_at, queued_at)) DESC, id DESC) AS rn").
			Where("user_id = ?", userID)
		ranked = r.retainableRunQuery(ranked, userID, r.now())
		var runIDs []string
		if err := tx.Table("(?) AS ranked", ranked).Where("rn > ?", keepPerJob).Order("id ASC").Limit(limit+1).Pluck("id", &runIDs).Error; err != nil {
			return err
		}
		more = len(runIDs) > limit
		if more {
			runIDs = runIDs[:limit]
		}
		if err := r.deleteRunDependenciesByIDsTx(ctx, tx, runIDs, hasToolInvocations); err != nil {
			return err
		}
		var err error
		deleted, err = r.deleteRunsByIDsTx(ctx, tx, runIDs)
		return err
	})
	if err != nil {
		return 0, false, err
	}
	return int(deleted), more, nil
}

// retainableRunQuery protege runs que ainda são fontes necessárias para o
// Consumer da outbox e runs não terminais que sustentam uma ativação. Embora o
// fato normalizado sobreviva sem job_runs, o Consumer revalida o job e o run
// antes de aplicar cada fato; portanto, pending/processing deve manter a linha
// de origem até entrega ou dead-letter. Depois disso, um run não terminal só é
// elegível para exclusão quando NÃO existe lease viva com claim ativa
// correspondente, no mesmo user/run/activation. Sem as tabelas de leases,
// nenhum run não terminal é removido (fail closed).
func (r *DBRepository) retainableRunQuery(query *gorm.DB, userID string, now time.Time) *gorm.DB {
	terminal := []string{RunStatusCompleted, RunStatusFailed, RunStatusSkipped}
	// Materializa os conjuntos protegidos uma vez por usuário, em vez de
	// reexaminar a outbox/leases para cada run candidato. LIMIT no SELECT
	// externo não limita o trabalho de uma subquery correlacionada antes do
	// ORDER BY. run_id é NOT NULL nos dois schemas; o filtro explícito também
	// impede que um NULL legado contamine a semântica de NOT IN.
	if query.Migrator().HasTable("command_job_activation_outbox") {
		query = query.Where(`job_runs.id NOT IN (
			SELECT source.run_id FROM command_job_activation_outbox source
			WHERE source.user_id = ? AND source.run_id IS NOT NULL
			  AND source.delivery_state IN (?, ?)
		)`, userID, commandjobevents.DeliveryPending, commandjobevents.DeliveryProcessing)
	}
	if !query.Migrator().HasTable("command_job_activation_leases") || !query.Migrator().HasTable("command_layer_activation_state") {
		return query.Where("status IN ?", terminal)
	}
	return query.Where(`status IN ? OR (
		status NOT IN ? AND job_runs.id NOT IN (
			SELECT lease.run_id FROM command_job_activation_leases lease
			JOIN command_layer_activation_state claim
			  ON claim.activation_id = lease.activation_id
			 AND claim.user_id = lease.user_id
			 AND claim.state = 'active'
			WHERE lease.user_id = ? AND lease.run_id IS NOT NULL
			  AND julianday(lease.expires_at) > julianday(?)
		)
	)`, terminal, terminal, userID, now.UTC())
}

func (r *DBRepository) CleanOldEvents(ctx context.Context, maxAge time.Duration) (int, error) {
	var total int
	for {
		deleted, more, err := r.CleanOldEventsBatch(ctx, maxAge, retentionBatchSize)
		total += deleted
		if err != nil || !more {
			return total, err
		}
	}
}

func (r *DBRepository) CleanOldEventsBatch(ctx context.Context, maxAge time.Duration, limit int) (int, bool, error) {
	if _, err := database.RequireUserID(ctx); err != nil {
		return 0, false, err
	}
	if limit <= 0 {
		return 0, false, fmt.Errorf("limite de retenção inválido")
	}
	cutoff := r.now().Add(-maxAge)
	var ids []string
	query := database.ScopeByUser(ctx, r.db.WithContext(ctx).Model(&database.JobEvent{}), "user_id").Where("occurred_at < ?", cutoff).Order("occurred_at ASC").Limit(limit + 1)
	if err := query.Pluck("id", &ids).Error; err != nil {
		return 0, false, err
	}
	more := len(ids) > limit
	if more {
		ids = ids[:limit]
	}
	if len(ids) == 0 {
		return 0, false, nil
	}
	res := database.ScopeByUser(ctx, r.db.WithContext(ctx), "user_id").Where("id IN ?", ids).Delete(&database.JobEvent{})
	return int(res.RowsAffected), more, res.Error
}

func (r *DBRepository) CleanOldRunEvents(ctx context.Context, maxAge time.Duration) (int, error) {
	var total int
	for {
		deleted, more, err := r.CleanOldRunEventsBatch(ctx, maxAge, retentionBatchSize)
		total += deleted
		if err != nil || !more {
			return total, err
		}
	}
}

func (r *DBRepository) CleanOldRunEventsBatch(ctx context.Context, maxAge time.Duration, limit int) (int, bool, error) {
	if _, err := database.RequireUserID(ctx); err != nil {
		return 0, false, err
	}
	if limit <= 0 {
		return 0, false, fmt.Errorf("limite de retenção inválido")
	}
	cutoff := r.now().Add(-maxAge)
	var ids []string
	query := database.ScopeByUser(ctx, r.db.WithContext(ctx).Model(&database.JobRunEvent{}), "user_id").Where("occurred_at < ?", cutoff).Order("occurred_at ASC").Limit(limit + 1)
	if err := query.Pluck("id", &ids).Error; err != nil {
		return 0, false, err
	}
	more := len(ids) > limit
	if more {
		ids = ids[:limit]
	}
	if len(ids) == 0 {
		return 0, false, nil
	}
	res := database.ScopeByUser(ctx, r.db.WithContext(ctx), "user_id").Where("id IN ?", ids).Delete(&database.JobRunEvent{})
	return int(res.RowsAffected), more, res.Error
}

func (r *DBRepository) ensureTagTx(ctx context.Context, tx *gorm.DB, userID, slug string) (*database.Tag, error) {
	slug = normalizeSlug(slug)
	if slug == "" {
		return nil, fmt.Errorf("tag vazia")
	}
	var row database.Tag
	err := tx.WithContext(ctx).Where("user_id = ? AND slug = ?", userID, slug).First(&row).Error
	switch {
	case errors.Is(err, gorm.ErrRecordNotFound):
		row = database.Tag{UserID: userID, Slug: slug, Name: slug}
		if err := tx.WithContext(ctx).Create(&row).Error; err != nil {
			return nil, err
		}
	case err != nil:
		return nil, err
	}
	return &row, nil
}

func (r *DBRepository) setResourceTagsTx(ctx context.Context, tx *gorm.DB, userID, resourceType, resourceID string, tagSlugs []string) error {
	if err := tx.WithContext(ctx).Where("user_id = ? AND resource_type = ? AND resource_id = ?", userID, resourceType, resourceID).
		Delete(&database.TagAssignment{}).Error; err != nil {
		return err
	}
	for _, slug := range uniqueSlugs(tagSlugs) {
		tag, err := r.ensureTagTx(ctx, tx, userID, slug)
		if err != nil {
			return err
		}
		if err := tx.WithContext(ctx).Create(&database.TagAssignment{
			UserID:       userID,
			TagID:        tag.ID,
			ResourceType: resourceType,
			ResourceID:   resourceID,
		}).Error; err != nil {
			return err
		}
	}
	return nil
}

func (r *DBRepository) tagSlugsByResourceIDs(ctx context.Context, resourceType string, resourceIDs []string) (map[string][]string, error) {
	userID, err := database.RequireUserID(ctx)
	if err != nil {
		return nil, err
	}
	out := make(map[string][]string, len(resourceIDs))
	if len(resourceIDs) == 0 {
		return out, nil
	}
	type row struct {
		ResourceID string `gorm:"column:resource_id"`
		Slug       string `gorm:"column:slug"`
	}
	var rows []row
	if err := database.ScopeByUser(ctx, r.db.WithContext(ctx).Model(&database.TagAssignment{}), "tag_assignments.user_id").
		Select("tag_assignments.resource_id, tags.slug").
		Joins("JOIN tags ON tags.id = tag_assignments.tag_id").
		Where("tag_assignments.resource_type = ? AND tag_assignments.resource_id IN ?", resourceType, resourceIDs).
		Where("tags.user_id = ?", userID).
		Order("tags.slug ASC").
		Scan(&rows).Error; err != nil {
		return nil, err
	}
	for _, row := range rows {
		out[row.ResourceID] = append(out[row.ResourceID], row.Slug)
	}
	return out, nil
}

func (r *DBRepository) pipelineIDForSlugTx(ctx context.Context, tx *gorm.DB, userID, slug string) (*string, error) {
	slug = normalizeSlug(slug)
	if slug == "" {
		return nil, nil
	}
	var row database.JobPipeline
	err := tx.WithContext(ctx).Where("user_id = ? AND slug = ?", userID, slug).First(&row).Error
	switch {
	case errors.Is(err, gorm.ErrRecordNotFound):
		row = database.JobPipeline{UserID: userID, Slug: slug, Name: slug, Enabled: true}
		if err := tx.WithContext(ctx).Create(&row).Error; err != nil {
			return nil, err
		}
	case err != nil:
		return nil, err
	}
	return &row.ID, nil
}

func (r *DBRepository) pipelineEnabledByIDTx(ctx context.Context, tx *gorm.DB, userID, id string) (bool, error) {
	var row database.JobPipeline
	if err := tx.WithContext(ctx).Where("user_id = ? AND id = ?", userID, id).First(&row).Error; err != nil {
		return false, err
	}
	return row.Enabled, nil
}

// ResolvePackagedTool identifica a ferramenta elegível na conta antes de
// reutilizar um agendamento que já possui sua própria referência no catálogo.
func (r *DBRepository) ResolvePackagedTool(ctx context.Context, job *Job, installationID string) (*database.ToolCatalog, error) {
	owner, err := database.RequireUserID(ctx)
	if err != nil {
		return nil, err
	}
	def := *job
	def.PluginInstallationID = installationID
	id, err := r.toolCatalogIDForNameTx(ctx, r.db, owner, &def, "")
	if err != nil {
		return nil, err
	}
	var tool database.ToolCatalog
	if err := r.db.WithContext(ctx).Select("id", "origin", "mcp_server_id").Where("id=?", id).Take(&tool).Error; err != nil {
		return nil, err
	}
	return &tool, nil
}

// BoundPackagedTool recupera a identidade já aceita mesmo com o servidor temporariamente offline.
func (r *DBRepository) BoundPackagedTool(ctx context.Context, job *Job, jobID string) (*database.ToolCatalog, error) {
	owner, err := database.RequireUserID(ctx)
	if err != nil {
		return nil, err
	}
	query := scopedJobTool(ctx, r.db, owner, strings.TrimSpace(job.Tool)).
		Joins("JOIN jobs ON jobs.tool_catalog_id=tool_catalog.id AND jobs.user_id=? AND jobs.id=?", owner, jobID).
		Where("tool_catalog.mcp_server_id IS NULL OR mcp_servers.user_id=?", owner)
	if job.ToolOrigin != "" {
		query = query.Where("tool_catalog.origin=?", job.ToolOrigin)
	}
	var tool database.ToolCatalog
	err = query.Take(&tool).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, ErrInvalidJobDefinition
	}
	return &tool, err
}

func scopedJobTool(ctx context.Context, tx *gorm.DB, userID, name string) *gorm.DB {
	return tx.WithContext(ctx).Model(&database.ToolCatalog{}).
		Joins("LEFT JOIN mcp_servers ON mcp_servers.id = tool_catalog.mcp_server_id").
		Where("tool_catalog.name = ? AND (tool_catalog.user_id IS NULL OR tool_catalog.user_id = ? OR mcp_servers.user_id = ?)", name, userID, userID)
}

func (r *DBRepository) toolCatalogIDForNameTx(ctx context.Context, tx *gorm.DB, userID string, job *Job, pinnedID string) (string, error) {
	name := strings.TrimSpace(job.Tool)
	if name == "" {
		return "", fmt.Errorf("tool é obrigatória")
	}
	var row database.ToolCatalog
	query := scopedJobTool(ctx, tx, userID, name)
	if pinnedID != "" || job.PluginInstallationID != "" || job.ToolOrigin != "" {
		if job.PluginInstallationID != "" && (job.Enabled || pinnedID == "") {
			query = query.Where("tool_catalog.availability_status = ?", "available")
		}
		if pinnedID != "" {
			query = query.Where("tool_catalog.id = ?", pinnedID)
		} else if job.ToolOrigin != "" {
			query = query.Where("tool_catalog.origin = ?", job.ToolOrigin)
		}
		var candidates []database.ToolCatalog
		if err := query.Limit(2).Find(&candidates).Error; err != nil {
			return "", err
		}
		if len(candidates) == 0 {
			return "", fmt.Errorf("%w: PLUGIN_JOB_TOOL_UNAVAILABLE: %s", ErrInvalidJobDefinition, name)
		}
		if len(candidates) > 1 {
			return "", fmt.Errorf("%w: PLUGIN_JOB_TOOL_AMBIGUOUS: %s", ErrInvalidJobDefinition, name)
		}
		return candidates[0].ID, nil
	}
	err := query.Order("tool_catalog.mcp_server_id IS NULL ASC").
		Order("tool_catalog.availability_status = 'available' DESC").
		Order("tool_catalog.user_id IS NULL ASC").
		First(&row).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return r.createUnresolvedMCPToolTx(ctx, tx, userID, name)
		}
		return "", err
	}
	return row.ID, nil
}

func (r *DBRepository) createUnresolvedMCPToolTx(ctx context.Context, tx *gorm.DB, userID, name string) (string, error) {
	serverSlug, ok := mcpServerSlugFromToolName(name)
	if !ok {
		return "", fmt.Errorf("tool %q not found", name)
	}
	var server database.MCPServer
	if err := tx.WithContext(ctx).Where("user_id = ? AND slug = ?", userID, serverSlug).First(&server).Error; err != nil {
		return "", fmt.Errorf("tool %q references unknown MCP server %q: %w", name, serverSlug, err)
	}
	now := r.now()
	row := database.ToolCatalog{
		UserID:             &userID,
		MCPServerID:        &server.ID,
		Name:               name,
		DisplayName:        name,
		Origin:             tools.ToolOriginMCPBridge,
		Category:           "mcp:" + serverSlug,
		Class:              "mcp_tool",
		Package:            "mcp:" + serverSlug,
		Risk:               "network",
		AvailabilityStatus: tools.ToolAvailabilityUnavailable,
		AvailabilityReason: "not discovered yet",
		LastUnavailableAt:  &now,
	}
	if err := tx.WithContext(ctx).Create(&row).Error; err != nil {
		return "", err
	}
	return row.ID, nil
}

// Compatibilidade de importação: jobs antigos podem referenciar uma ponte ainda
// não descoberta apenas pelo nome persistido. O runtime usa a origem do catálogo.
func mcpServerSlugFromToolName(name string) (string, bool) {
	name = strings.TrimSpace(name)
	if !strings.HasPrefix(name, "mcp_") {
		return "", false
	}
	rest := strings.TrimPrefix(name, "mcp_")
	serverSlug, _, ok := strings.Cut(rest, "__")
	serverSlug = normalizeSlug(serverSlug)
	return serverSlug, ok && serverSlug != ""
}

func (r *DBRepository) saveTriggersTx(ctx context.Context, tx *gorm.DB, userID, jobID string, triggers []Trigger) error {
	if err := tx.WithContext(ctx).Model(&database.JobTrigger{}).Where("user_id = ? AND job_id = ?", userID, jobID).Update("enabled", false).Error; err != nil {
		return err
	}
	for _, trigger := range WithManualTrigger(triggers) {
		if err := r.upsertTriggerTx(ctx, tx, userID, jobID, trigger); err != nil {
			return err
		}
	}
	return nil
}

// WithManualTrigger devolve os gatilhos efetivos de um job, incluindo o disparo
// manual nativo quando o autor declarou somente gatilhos automáticos.
func WithManualTrigger(triggers []Trigger) []Trigger {
	for _, trigger := range triggers {
		if trigger.Type == TriggerManual {
			return triggers
		}
	}
	return append(slices.Clip(triggers), Trigger{Type: TriggerManual})
}

func (r *DBRepository) upsertTriggerTx(ctx context.Context, tx *gorm.DB, userID, jobID string, trigger Trigger) error {
	row, err := triggerDomainToModel(userID, jobID, trigger)
	if err != nil {
		return err
	}
	var existing database.JobTrigger
	err = tx.WithContext(ctx).
		Where("user_id = ? AND job_id = ? AND type = ? AND expression = ? AND config = ?", userID, jobID, row.Type, row.Expression, row.Config).
		First(&existing).Error
	switch {
	case errors.Is(err, gorm.ErrRecordNotFound):
		return tx.WithContext(ctx).Create(row).Error
	case err != nil:
		return err
	default:
		return tx.WithContext(ctx).Model(&existing).Updates(map[string]any{
			"enabled":    true,
			"config":     row.Config,
			"updated_at": r.now(),
		}).Error
	}
}

func (r *DBRepository) resolveJobDBID(ctx context.Context, ref string) (string, error) {
	ref = strings.TrimSpace(ref)
	var row database.Job
	if err := database.ScopeByUser(ctx, r.db.WithContext(ctx), "user_id").
		Where("id = ? OR slug = ?", ref, normalizeSlug(ref)).First(&row).Error; err != nil {
		return "", err
	}
	return row.ID, nil
}

func isUniqueConstraintError(err error) bool {
	if err == nil {
		return false
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "unique constraint") ||
		strings.Contains(msg, "unique constraint failed") ||
		strings.Contains(msg, "duplicate key value") ||
		strings.Contains(msg, "sqlstate 23505")
}

func (r *DBRepository) jobRowBySlug(ctx context.Context, slug string) (*database.Job, error) {
	normalized := normalizeSlug(slug)
	userID, _ := database.UserIDFromContext(ctx)
	if userID != "" {
		if cached, ok := r.lookupJobRowCache(userID, normalized); ok {
			// Devolve uma cópia: os callers só leem (jobRow.ID), mas isolar evita
			// que uma mutação acidental futura corrompa a entrada compartilhada.
			row := cached
			return &row, nil
		}
	}

	var row database.Job
	if err := database.ScopeByUser(ctx, r.db.WithContext(ctx), "user_id").
		Where("slug = ?", normalized).First(&row).Error; err != nil {
		return nil, err
	}
	if userID != "" {
		r.storeJobRowCache(userID, normalized, row)
	}
	return &row, nil
}

// jobRowCacheKey compõe a chave (user_id, slug) com separador que não ocorre em
// UUIDs nem em slugs, evitando colisão entre pares distintos.
func (r *DBRepository) jobRowCacheKey(userID, slug string) string {
	return userID + "\x00" + slug
}

func (r *DBRepository) lookupJobRowCache(userID, slug string) (database.Job, bool) {
	r.jobRowCacheMu.RLock()
	entry, ok := r.jobRowCache[r.jobRowCacheKey(userID, slug)]
	r.jobRowCacheMu.RUnlock()
	if !ok || !r.now().Before(entry.expiresAt) {
		return database.Job{}, false
	}
	return entry.job, true
}

func (r *DBRepository) storeJobRowCache(userID, slug string, job database.Job) {
	r.jobRowCacheMu.Lock()
	if r.jobRowCache == nil {
		r.jobRowCache = make(map[string]jobRowCacheEntry)
	}
	r.jobRowCache[r.jobRowCacheKey(userID, slug)] = jobRowCacheEntry{
		job:       job,
		expiresAt: r.now().Add(jobRowResolveCacheTTL),
	}
	r.jobRowCacheMu.Unlock()
}

// invalidateJobRowCacheForUser remove todas as entradas de um usuário. É
// chamado por TODA mutação de job (create/save/delete/pipeline): como slug é a
// identidade e mutações são raras frente às leituras, limpar o usuário inteiro
// evita qualquer chave perdida (ex.: delete+recreate com novo ID) sem
// complicar cada site de escrita.
func (r *DBRepository) invalidateJobRowCacheForUser(ctx context.Context) {
	userID, _ := database.UserIDFromContext(ctx)
	if userID == "" {
		return
	}
	prefix := userID + "\x00"
	r.jobRowCacheMu.Lock()
	for k := range r.jobRowCache {
		if strings.HasPrefix(k, prefix) {
			delete(r.jobRowCache, k)
		}
	}
	r.jobRowCacheMu.Unlock()
}

func (r *DBRepository) triggerIDForRun(ctx context.Context, userID, jobID string, info TriggerInfo) (string, error) {
	triggerType := string(info.Type)
	if triggerType == "" {
		triggerType = string(TriggerManual)
	}
	var row database.JobTrigger
	query := r.db.WithContext(ctx).Where("user_id = ? AND job_id = ? AND type = ?", userID, jobID, triggerType)
	switch {
	case info.Event != "":
		query = query.Where("expression = ?", info.Event)
		if info.When != "" {
			triggerRow, err := triggerDomainToModel(userID, jobID, Trigger{
				Type:   TriggerEvent,
				Listen: info.Event,
				When:   info.When,
			})
			if err != nil {
				return "", err
			}
			query = query.Where("config = ?", triggerRow.Config)
		}
	case info.Expression != "":
		query = query.Where("expression = ?", info.Expression)
		if info.When != "" {
			triggerRow, err := triggerDomainToModel(userID, jobID, Trigger{Type: TriggerCron, Expression: info.Expression, When: info.When})
			if err != nil {
				return "", err
			}
			query = query.Where("config = ?", triggerRow.Config)
		}
	case info.Every != "":
		query = query.Where("expression = ?", info.Every)
		if info.When != "" {
			triggerRow, err := triggerDomainToModel(userID, jobID, Trigger{Type: TriggerInterval, Every: info.Every, When: info.When})
			if err != nil {
				return "", err
			}
			query = query.Where("config = ?", triggerRow.Config)
		}
	case info.Keys != "":
		query = query.Where("expression = ?", info.Keys)
		if info.When != "" {
			triggerRow, err := triggerDomainToModel(userID, jobID, Trigger{Type: TriggerHotkey, Keys: info.Keys, When: info.When})
			if err != nil {
				return "", err
			}
			query = query.Where("config = ?", triggerRow.Config)
		}
	}
	err := query.First(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) && triggerType == string(TriggerManual) {
		row = database.JobTrigger{UserID: userID, JobID: jobID, Type: string(TriggerManual), Enabled: true}
		err = r.db.WithContext(ctx).Create(&row).Error
	}
	if err != nil {
		return "", err
	}
	return row.ID, nil
}

func (r *DBRepository) jobModelToDomain(ctx context.Context, row database.Job) (*Job, error) {
	tags, err := r.GetResourceTags(ctx, tagResourceJob, row.ID)
	if err != nil {
		return nil, err
	}
	tagSlugs := make([]string, 0, len(tags))
	for _, tag := range tags {
		tagSlugs = append(tagSlugs, tag.Slug)
	}
	return jobModelToDomainWithTags(row, tagSlugs)
}

func jobModelToDomainWithTags(row database.Job, tagSlugs []string) (*Job, error) {
	var inputs map[string]any
	if err := unmarshalJSON(row.Inputs, &inputs); err != nil {
		return nil, err
	}
	var output OutputConfig
	if err := unmarshalJSON(row.OutputConfig, &output); err != nil {
		return nil, err
	}
	var events EventsConfig
	if err := unmarshalJSON(row.EventsConfig, &events); err != nil {
		return nil, err
	}
	var policy ErrorPolicy
	if err := unmarshalJSON(row.ErrorPolicy, &policy); err != nil {
		return nil, err
	}
	var dryRun DryRunConfig
	if err := unmarshalJSON(row.DryRunConfig, &dryRun); err != nil {
		return nil, err
	}
	triggers := make([]Trigger, 0, len(row.Triggers))
	for _, trigRow := range row.Triggers {
		trig, err := triggerModelToDomain(trigRow)
		if err != nil {
			return nil, err
		}
		triggers = append(triggers, trig)
	}
	pipelineSlug := ""
	pipelineEnabled := true
	if row.Pipeline != nil {
		pipelineSlug = row.Pipeline.Slug
		pipelineEnabled = row.Pipeline.Enabled
	}
	toolName := row.ToolName
	if toolName == "" {
		toolName = row.ToolCatalogID
	}
	toolOrigin := ""
	if row.ToolCatalog != nil && row.ToolCatalog.Name != "" {
		toolName = row.ToolCatalog.Name
		toolOrigin = row.ToolCatalog.Origin
	}
	return &Job{
		PluginInstallationID: row.PluginInstallationID,
		PluginDigest:         row.PluginDigest,
		ToolOrigin:           toolOrigin,
		DatabaseID:           row.ID,
		ID:                   row.Slug,
		Name:                 row.Name,
		Description:          row.Description,
		Enabled:              row.Enabled,
		Pipeline:             pipelineSlug,
		Tags:                 tagSlugs,
		Triggers:             triggers,
		Tool:                 toolName,
		Inputs:               inputs,
		Output:               output,
		Events:               events,
		ErrorPolicy:          policy,
		MaxRunsPerHour:       row.MaxRunsPerHour,
		DryRun:               dryRun,
		Metadata: Metadata{
			CreatedAt: row.CreatedAt.Format(time.RFC3339),
			CreatedBy: row.CreatedBy,
			UpdatedAt: row.UpdatedAt.Format(time.RFC3339),
		},
		PipelineEnabled: pipelineEnabled,
	}, nil
}

func jobDomainToModel(userID, slug string, pipelineID *string, toolCatalogID string, job *Job) (*database.Job, error) {
	inputs, err := marshalJSON(job.Inputs)
	if err != nil {
		return nil, err
	}
	output, err := marshalJSON(job.Output)
	if err != nil {
		return nil, err
	}
	events, err := marshalJSON(job.Events)
	if err != nil {
		return nil, err
	}
	policy, err := marshalJSON(job.ErrorPolicy)
	if err != nil {
		return nil, err
	}
	dryRun, err := marshalJSON(job.DryRun)
	if err != nil {
		return nil, err
	}
	row := &database.Job{
		UserID:         userID,
		PipelineID:     pipelineID,
		Slug:           slug,
		Name:           strings.TrimSpace(job.Name),
		Description:    strings.TrimSpace(job.Description),
		Enabled:        job.Enabled,
		ToolCatalogID:  toolCatalogID,
		ToolName:       strings.TrimSpace(job.Tool),
		Inputs:         inputs,
		OutputConfig:   output,
		EventsConfig:   events,
		ErrorPolicy:    policy,
		MaxRunsPerHour: job.MaxRunsPerHour,
		DryRunConfig:   dryRun,
		CreatedBy:      job.Metadata.CreatedBy,
	}
	if ts, err := time.Parse(time.RFC3339, strings.TrimSpace(job.Metadata.CreatedAt)); err == nil && !ts.IsZero() {
		row.CreatedAt = ts
		if strings.TrimSpace(job.Metadata.UpdatedAt) == "" {
			row.UpdatedAt = ts
		}
	}
	if ts, err := time.Parse(time.RFC3339, strings.TrimSpace(job.Metadata.UpdatedAt)); err == nil && !ts.IsZero() {
		row.UpdatedAt = ts
	}
	return row, nil
}

func triggerDomainToModel(userID, jobID string, trigger Trigger) (*database.JobTrigger, error) {
	normalized := normalizeTriggerForStorage(trigger)
	config, err := marshalJSON(normalized)
	if err != nil {
		return nil, err
	}
	expression := triggerExpression(normalized)
	return &database.JobTrigger{
		UserID:     userID,
		JobID:      jobID,
		Type:       string(trigger.Type),
		Enabled:    true,
		Expression: expression,
		Config:     config,
	}, nil
}

func normalizeTriggerForStorage(trigger Trigger) Trigger {
	normalized := Trigger{Type: trigger.Type, When: strings.TrimSpace(trigger.When)}
	switch trigger.Type {
	case TriggerCron:
		normalized.Expression = strings.TrimSpace(trigger.Expression)
	case TriggerInterval:
		normalized.Every = strings.TrimSpace(trigger.Every)
	case TriggerEvent:
		normalized.Listen = strings.TrimSpace(trigger.Listen)
	case TriggerHotkey:
		normalized.Keys = strings.TrimSpace(trigger.Keys)
	case TriggerWebhook:
		normalized.Path = strings.TrimSpace(trigger.Path)
	case TriggerManual:
	default:
		normalized.Expression = strings.TrimSpace(trigger.Expression)
	}
	return normalized
}

func triggerExpression(trigger Trigger) string {
	switch trigger.Type {
	case TriggerCron:
		return strings.TrimSpace(trigger.Expression)
	case TriggerInterval:
		return strings.TrimSpace(trigger.Every)
	case TriggerEvent:
		return strings.TrimSpace(trigger.Listen)
	case TriggerHotkey:
		return strings.TrimSpace(trigger.Keys)
	case TriggerWebhook:
		return strings.TrimSpace(trigger.Path)
	default:
		return strings.TrimSpace(trigger.Expression)
	}
}

func triggerModelToDomain(row database.JobTrigger) (Trigger, error) {
	var trigger Trigger
	if strings.TrimSpace(row.Config) != "" {
		if err := json.Unmarshal([]byte(row.Config), &trigger); err != nil {
			return trigger, err
		}
	}
	if trigger.Type == "" {
		trigger.Type = TriggerType(row.Type)
	}
	return trigger, nil
}

func pipelineModelToDomain(row database.JobPipeline) Pipeline {
	var meta map[string]any
	_ = unmarshalJSON(row.Metadata, &meta)
	return Pipeline{
		ID:          row.ID,
		Slug:        row.Slug,
		Name:        row.Name,
		Description: row.Description,
		Enabled:     row.Enabled,
		Metadata:    meta,
		CreatedAt:   row.CreatedAt,
		UpdatedAt:   row.UpdatedAt,
	}
}

func tagModelToDomain(row database.Tag) Tag {
	return Tag{
		ID:          row.ID,
		Slug:        row.Slug,
		Name:        row.Name,
		Description: row.Description,
		Color:       row.Color,
		CreatedAt:   row.CreatedAt,
		UpdatedAt:   row.UpdatedAt,
	}
}

func (r *DBRepository) hydrateRunLogsFromLedger(ctx context.Context, runs []RunLog) error {
	if len(runs) == 0 {
		return nil
	}
	if !r.db.Migrator().HasTable(&database.ToolInvocation{}) {
		return nil
	}
	runIDs := make([]string, 0, len(runs))
	byRunID := make(map[string]*RunLog, len(runs))
	for i := range runs {
		runID := strings.TrimSpace(runs[i].RunID)
		if runID == "" {
			continue
		}
		runIDs = append(runIDs, runID)
		byRunID[runID] = &runs[i]
	}
	if len(runIDs) == 0 {
		return nil
	}
	type invocationRow struct {
		OriginID           string
		Input              string
		Output             string
		ResultAvailability string
		ToolName           string
		Attempt            int
	}
	var rows []invocationRow
	if err := r.retry(ctx, "hydrate_run_ledger", func() error {
		return database.ScopeByUser(ctx, r.db.WithContext(ctx).Model(&database.ToolInvocation{}), "tool_invocations.user_id").
			Select("tool_invocations.origin_id, tool_invocations.input, tool_invocations.output, tool_invocations.result_availability, tool_invocations.attempt, tool_catalog.name AS tool_name").
			Joins("LEFT JOIN tool_catalog ON tool_catalog.id = tool_invocations.tool_catalog_id").
			Where("tool_invocations.origin_type = ? AND tool_invocations.origin_id IN ?", toolinvocations.OriginJobRun, runIDs).
			Order("tool_invocations.origin_id, tool_invocations.attempt DESC, tool_invocations.queued_at DESC, tool_invocations.id DESC").
			Find(&rows).Error
	}); err != nil {
		return fmt.Errorf("hydrate job runs from tool invocation ledger: %w", err)
	}
	hydrated := make(map[string]struct{}, len(rows))
	for _, row := range rows {
		run := byRunID[row.OriginID]
		if run == nil {
			continue
		}
		if _, exists := hydrated[row.OriginID]; exists {
			continue
		}
		hydrated[row.OriginID] = struct{}{}
		run.ToolName = strings.TrimSpace(row.ToolName)
		run.ResolvedInputs = invocationArguments(row.Input)
		run.Output = invocationOutput(row.Output)
		run.OutputSize = len(row.Output)
		run.Replayable = run.Status != "skipped" &&
			run.ToolName != "" &&
			run.ResolvedInputs != nil &&
			!ContainsRedactedValue(run.ResolvedInputs)
	}
	return nil
}

func invocationArguments(raw string) map[string]any {
	var envelope struct {
		ToolCall struct {
			Function struct {
				Arguments string `json:"arguments"`
			} `json:"function"`
		} `json:"tool_call"`
	}
	if json.Unmarshal([]byte(raw), &envelope) != nil || strings.TrimSpace(envelope.ToolCall.Function.Arguments) == "" {
		return nil
	}
	var arguments map[string]any
	if json.Unmarshal([]byte(envelope.ToolCall.Function.Arguments), &arguments) != nil {
		return nil
	}
	return arguments
}

func invocationOutput(raw string) map[string]any {
	result := toolinvocations.ExtractToolInvocationResult(raw)
	// O histórico omite conteúdo composto apenas por espaços, mesmo quando
	// a execução o disponibilizou literalmente aos templates do job.
	if strings.TrimSpace(result.Content) == "" {
		result.Content = ""
	}
	output := jobToolOutput(result, nil)
	if len(output) == 0 {
		return nil
	}
	return output
}

func runModelToDomain(row database.JobRun, jobSlug string) RunLog {
	var trigger TriggerInfo
	_ = unmarshalJSON(row.TriggerData, &trigger)
	var events []string
	_ = unmarshalJSON(row.EventsEmitted, &events)
	rl := RunLog{
		RunID:          row.ID,
		JobID:          jobSlug,
		JobDatabaseID:  row.JobID,
		Trigger:        trigger,
		Status:         row.Status,
		QueuedAt:       row.QueuedAt,
		StartedAt:      row.StartedAt,
		Error:          row.Error,
		RetryCount:     row.RetryCount,
		EventsEmitted:  events,
		IsDryRun:       row.IsDryRun,
		RootOriginType: row.RootOriginType,
		RootOriginID:   row.RootOriginID,
		Duration:       time.Duration(row.DurationMs * int64(time.Millisecond)).String(),
		CompletedAt:    time.Time{},
	}
	_ = unmarshalJSON(row.Provenance, &rl.Provenance)
	// Linhas anteriores à coluna queued_at não têm esse fato; a migração
	// compatível deve preenchê-lo com started_at. O fallback aqui só representa
	// a leitura de bases antigas e nunca torna a linha elegível para a outbox.
	if rl.QueuedAt.IsZero() && !rl.StartedAt.IsZero() {
		rl.QueuedAt = rl.StartedAt
	}
	if row.CompletedAt != nil {
		rl.CompletedAt = *row.CompletedAt
	}
	return rl
}

func runEventModelToDomain(row database.JobRunEvent) RunEvent {
	var data map[string]any
	var provenance map[string]any
	_ = unmarshalJSON(row.Data, &data)
	_ = unmarshalJSON(row.Provenance, &provenance)
	return RunEvent{
		ID:             row.ID,
		RunID:          row.JobRunID,
		Sequence:       row.Sequence,
		Timestamp:      row.OccurredAt,
		Type:           row.Type,
		Message:        row.Message,
		Data:           data,
		RootOriginType: row.RootOriginType,
		RootOriginID:   row.RootOriginID,
		Provenance:     provenance,
	}
}

func marshalJSON(v any) (string, error) {
	if v == nil {
		return "", nil
	}
	b, err := json.Marshal(v)
	if err != nil {
		return "", err
	}
	if string(b) == "null" {
		return "", nil
	}
	return string(b), nil
}

func unmarshalJSON(raw string, dst any) error {
	if strings.TrimSpace(raw) == "" {
		return nil
	}
	return json.Unmarshal([]byte(raw), dst)
}

// normalizeSlug delega ao algoritmo canônico em internal/slug. Usa fallback
// vazio para preservar o contrato dos call sites (ex.: uniqueSlugs ignora slugs
// vazios e lookups por slug vazio não devem casar registros).
func normalizeSlug(s string) string {
	return slug.Slugify(s, "")
}

// NormalizeSlug expõe a mesma normalização usada na persistência para adapters
// que precisam devolver ou consultar a identidade canônica após salvar.
func NormalizeSlug(s string) string {
	return normalizeSlug(s)
}

func uniqueSlugs(values []string) []string {
	seen := make(map[string]bool, len(values))
	out := make([]string, 0, len(values))
	for _, value := range values {
		slug := normalizeSlug(value)
		if slug == "" || seen[slug] {
			continue
		}
		seen[slug] = true
		out = append(out, slug)
	}
	return out
}

func nullableTime(t time.Time) *time.Time {
	if t.IsZero() {
		return nil
	}
	return &t
}

func durationMillis(start, end time.Time) int64 {
	if start.IsZero() || end.IsZero() {
		return 0
	}
	return end.Sub(start).Milliseconds()
}
