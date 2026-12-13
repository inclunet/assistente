package plugins

import (
	"assistente/internal/tools"
	"context"

	"errors"
	"fmt"
	"maps"
	"strings"
	"time"

	"assistente/internal/commandsecurity"
	"assistente/internal/database"
	"assistente/internal/jobprofilegrant"
	"assistente/internal/jobs"
	"assistente/internal/pluginpackage"
	"assistente/internal/profiles"
	"github.com/google/uuid"
	"gorm.io/gorm"
)

var ErrJobSyncPending = errors.New("PLUGIN_JOB_SYNC_PENDING")
var ErrJobProfileReviewRequired = errors.New("PLUGIN_JOB_PROFILE_REVIEW_REQUIRED")

func (i *Inventory) WithJobRefresh(refresh func(context.Context, string, commandsecurity.Admission) error) *Inventory {
	copy := *i
	copy.refreshJob = refresh
	return &copy
}

func (i *Inventory) PrepareJob(ctx context.Context, id, digest, key string, admit commandsecurity.Admission) (string, error) {
	slug, _, err := i.PrepareJobState(ctx, id, digest, key, admit)
	return slug, err
}

// PrepareJobState returns the actual schedule state captured in the preparation transaction.
func (i *Inventory) PrepareJobState(ctx context.Context, id, digest, key string, admit commandsecurity.Admission) (string, bool, error) {
	owner, err := database.RequireUserID(ctx)
	if err != nil {
		return "", false, err
	}
	if admit == nil {
		return "", false, database.ErrUserScopeRequired
	}
	if i.refreshJob == nil {
		return "", false, ErrComponentUnavailable
	}
	snap, err := i.installedSnapshot(ctx, id, digest)
	if err != nil {
		return "", false, err
	}
	components := DiscoverComponents(snap)
	var result preparedJob
	publish, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	err = database.WithSQLiteAdmittedCommit(publish, i.db, "plugins.job.prepare", func(tx *gorm.DB) error {
		var installed database.PluginInstallation
		if err := tx.Where("id=? AND user_id=? AND digest=? AND disabled=?", id, owner, digest, false).Take(&installed).Error; err != nil {
			return err
		}
		return prepareJobTx(ctx, tx, owner, id, digest, key, snap, components, false, &result)
	}, admit)
	if err != nil {
		return "", false, err
	}
	if err := i.syncPendingJob(ctx, result.slug, admit); err != nil {
		return result.slug, result.enabled, errors.Join(ErrJobSyncPending, err)
	}
	return result.slug, result.enabled, nil
}

// packagedJobProfile resolves only a literal dependency declared by this package.
func packagedJobProfile(job *jobs.Job, components []Component) string {
	if job.Tool != jobprofilegrant.ToolSubagent || (job.ToolOrigin != "" && job.ToolOrigin != tools.ToolOriginBuiltin) {
		return ""
	}
	target, _ := job.Inputs["profile"].(string)
	key := "profiles/" + strings.TrimSpace(target)
	for _, c := range components {
		if c.Kind == "profile" && c.Key == key {
			return key
		}
	}
	return ""
}

type preparedJob struct {
	slug    string
	created bool
	enabled bool
}

// O registro compartilhado conserva suas preferências; a escolha só alcança jobs criados nesta operação.
func prepareJobTx(ctx context.Context, tx *gorm.DB, owner, id, digest, key string, snap *pluginpackage.LocalSnapshot, components []Component, enable bool, result *preparedJob) error {
	var definition *jobs.Job
	for _, c := range components {
		if c.Key == key && c.Kind == "job" && c.Reason == "" {
			var err error
			definition, err = jobs.ParsePackageDefinition(snap.Files[c.Entry])
			if err != nil {
				return err
			}
			break
		}
	}
	if definition == nil {
		return ErrComponentUnavailable
	}
	var current database.Job
	bound := tx.Model(&database.PluginJobBinding{}).Select("job_id").Where("installation_id=? AND digest=? AND component_key=?", id, digest, key)
	err := tx.Where("user_id=? AND ((plugin_installation_id=? AND plugin_digest=? AND plugin_component_key=?) OR id IN (?))", owner, id, digest, key, bound).Take(&current).Error
	if err == nil {
		result.slug = current.Slug
		result.enabled = current.Enabled

		saved, err := jobs.NewDBRepository(tx).GetJob(ctx, result.slug)
		if err != nil {
			return err
		}
		old, _ := saved.Inputs["profile"].(string)
		if saved.Tool == jobprofilegrant.ToolSubagent && profiles.IsPluginProfile(old) {
			var available int64
			if err := tx.Model(&database.PluginProfileActivation{}).
				Joins("JOIN plugin_installations p ON p.id=plugin_profile_activations.installation_id AND p.digest=plugin_profile_activations.digest").
				Where("p.user_id=? AND p.disabled=? AND (plugin_profile_activations.slug=? OR group_slug=?)", owner, false, old, old).Count(&available).Error; err != nil {
				return err
			}
			if available == 0 {
				return ErrJobProfileReviewRequired
			}
		}
		return nil
	}
	if !errors.Is(err, gorm.ErrRecordNotFound) {
		return err
	}
	job := *definition
	if profileKey := packagedJobProfile(&job, components); profileKey != "" {
		var profile database.PluginProfileActivation
		if err := tx.Select("slug").Where("installation_id=? AND digest=? AND component_key=?", id, digest, profileKey).Take(&profile).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return fmt.Errorf("%w: %w: PLUGIN_JOB_PROFILE_UNAVAILABLE: %s", ErrJobProfileReviewRequired, err, strings.TrimPrefix(profileKey, "profiles/"))
			}
			return err
		}
		job.Inputs = maps.Clone(job.Inputs)
		job.ToolOrigin = tools.ToolOriginBuiltin
		job.Inputs["profile"] = profile.Slug
	}
	tool, err := jobs.NewDBRepository(tx).ResolvePackagedTool(ctx, &job, id)
	if err != nil {
		return err
	}
	job.ToolOrigin = tool.Origin
	requested, err := jobs.PackageDefinitionDigest(&job)
	if err != nil {
		return err
	}
	var matches []database.PluginJobBinding
	if err := tx.Model(&database.PluginJobBinding{}).
		Joins("JOIN plugin_installations p ON p.id=plugin_job_bindings.installation_id AND p.digest=plugin_job_bindings.digest").
		Joins("JOIN jobs j ON j.id=plugin_job_bindings.job_id AND j.user_id=p.user_id").
		Where("p.user_id=? AND p.disabled=? AND component_key=? AND requested_definition=? AND j.tool_catalog_id=?", owner, false, key, requested, tool.ID).
		Order("plugin_job_bindings.job_id, plugin_job_bindings.installation_id").Find(&matches).Error; err != nil {
		return err
	}
	for _, match := range matches {
		live, err := jobs.NewDBRepository(tx).GetJobByID(ctx, match.JobID)
		if err != nil {
			return err
		}
		saved, err := jobs.PackageDefinitionDigest(live)
		if err != nil || saved != match.SavedDefinition {
			continue
		}
		result.slug = live.ID
		result.enabled = live.Enabled
		return tx.Create(&database.PluginJobBinding{
			InstallationID: id, Digest: digest, ComponentKey: key, JobID: match.JobID,
			RequestedDefinition: requested, SavedDefinition: saved,
		}).Error
	}
	// Instalações anteriores aos recibos já mantêm o UUID e a revisão
	// no próprio job. Só adote uma definição nativa equivalente.
	var legacy []database.Job
	if err := tx.Model(&database.Job{}).
		Joins("JOIN plugin_installations p ON p.id=jobs.plugin_installation_id AND p.digest=jobs.plugin_digest AND p.user_id=jobs.user_id").
		Where("jobs.user_id=? AND p.disabled=? AND jobs.plugin_component_key=? AND jobs.tool_catalog_id=?", owner, false, key, tool.ID).
		Where("NOT EXISTS (SELECT 1 FROM plugin_job_bindings b WHERE b.job_id=jobs.id)").
		Order("jobs.id").Find(&legacy).Error; err != nil {
		return err
	}
	for _, previous := range legacy {
		live, err := jobs.NewDBRepository(tx).GetJobByID(ctx, previous.ID)
		if err != nil {
			return err
		}
		got, err := jobs.PackageDefinitionDigest(live)
		if err != nil || requested != got {
			continue
		}
		bindings := []database.PluginJobBinding{
			{InstallationID: previous.PluginInstallationID, Digest: previous.PluginDigest, ComponentKey: key, JobID: previous.ID, RequestedDefinition: requested, SavedDefinition: got},
			{InstallationID: id, Digest: digest, ComponentKey: key, JobID: previous.ID, RequestedDefinition: requested, SavedDefinition: got},
		}
		result.slug = live.ID
		result.enabled = live.Enabled
		return tx.Create(&bindings).Error
	}
	job.ID = jobs.NormalizeSlug("plugin-" + strings.TrimPrefix(key, "jobs/") + "-" + uuid.NewString())
	job.Enabled = enable
	job.Metadata = jobs.Metadata{CreatedBy: "plugin"}
	if err := jobs.CreatePluginJobTx(ctx, tx, &job, id, digest, key); err != nil {
		return err
	}
	result.slug = job.ID
	result.created = true
	result.enabled = job.Enabled
	persisted, err := jobs.NewDBRepository(tx).GetJobByID(ctx, job.DatabaseID)
	if err != nil {
		return err
	}
	saved, err := jobs.PackageDefinitionDigest(persisted)
	if err != nil {
		return err
	}
	return tx.Create(&database.PluginJobBinding{InstallationID: id, Digest: digest, ComponentKey: key,
		JobID: job.DatabaseID, RequestedDefinition: requested, SavedDefinition: saved}).Error
}

// SetJobContinuation registra a decisão para o vínculo exibido na prévia.
// Não habilita o job nem concede acesso às ferramentas que ele utiliza.
func (i *Inventory) SetJobContinuation(ctx context.Context, id, digest, key, jobID string, allow bool, admit commandsecurity.Admission) error {
	owner, err := database.RequireUserID(ctx)
	if err != nil {
		return err
	}
	if admit == nil {
		return database.ErrUserScopeRequired
	}
	return database.WithSQLiteAdmittedCommit(ctx, i.db, "plugins.job.continuation", func(tx *gorm.DB) error {
		var binding database.PluginJobBinding
		err := tx.Model(&binding).Joins("JOIN plugin_installations p ON p.id=plugin_job_bindings.installation_id AND p.digest=plugin_job_bindings.digest").
			Where("p.user_id=? AND p.disabled=? AND installation_id=? AND plugin_job_bindings.digest=? AND component_key=? AND job_id=?", owner, false, id, digest, key, jobID).Take(&binding).Error
		if err != nil {
			return err
		}
		if allow {
			job, err := jobs.NewDBRepository(tx).GetJobByID(ctx, jobID)
			if err != nil {
				return err
			}
			if !job.Enabled || job.PluginInstallationID == id {
				return ErrComponentUnavailable
			}
			if err := jobs.NewDBRepository(tx).CheckPluginJobActivation(ctx, job); err != nil {
				return err
			}
			saved, err := jobs.PackageDefinitionDigest(job)
			if err != nil {
				return err
			}
			if saved != binding.SavedDefinition {
				return ErrComponentUnavailable
			}
		}
		return tx.Model(&binding).Update("authorized", allow).Error
	}, admit)
}

// CopyJob preserves the owner's saved changes even after the managed revision is revoked.
func (i *Inventory) CopyJob(ctx context.Context, installationID, slug, request, name string, admit commandsecurity.Admission) (string, error) {
	if admit == nil || i.refreshJob == nil {
		return "", ErrComponentUnavailable
	}
	var copied string
	publish, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	err := database.WithSQLiteAdmittedCommit(publish, i.db, "plugins.job.copy", func(tx *gorm.DB) error {
		var err error
		copied, err = jobs.CopyManagedJobTx(ctx, tx, installationID, slug, request, name)
		return err
	}, admit)
	if err != nil {
		return "", err
	}
	if err := i.syncPendingJob(ctx, copied, admit); err != nil {
		return copied, errors.Join(ErrJobSyncPending, err)
	}
	return copied, nil
}

// Revoke the exact installed generation while preserving the native job and its history.
// Re-enabling an installation never revives the previous grant.
func revokeJobs(tx *gorm.DB, owner, id string, keepDigest string) ([]string, error) {
	var slugs []string
	query := tx.Model(&database.Job{}).Where("user_id=? AND plugin_installation_id=? AND plugin_digest<>'' AND plugin_digest<>?", owner, id, keepDigest)
	if err := query.Session(&gorm.Session{}).Pluck("slug", &slugs).Error; err != nil {
		return nil, err
	}
	// Retira primeiro os vínculos da revisão que perdeu a autorização. Um
	// consumidor sem aceite próprio pode conservar o job, mas não seu disparo.
	if err := tx.Where("installation_id=? AND digest<>?", id, keepDigest).Delete(&database.PluginJobBinding{}).Error; err != nil {
		return nil, err
	}
	for _, slug := range slugs {
		var job database.Job
		if err := tx.Where("user_id=? AND slug=?", owner, slug).Take(&job).Error; err != nil {
			return nil, err
		}
		var remaining []database.PluginJobBinding
		err := tx.Joins("JOIN plugin_installations p ON p.id=plugin_job_bindings.installation_id AND p.digest=plugin_job_bindings.digest").
			Where("job_id=? AND p.user_id=? AND p.disabled=?", job.ID, owner, false).
			Order("authorized DESC, installation_id").Find(&remaining).Error
		if err != nil {
			return nil, err
		}
		updates := map[string]any{"enabled": false, "plugin_digest": "", "plugin_refresh_generation": gorm.Expr("plugin_refresh_generation + 1"), "plugin_refresh_pending": true}
		if len(remaining) > 0 {
			next := remaining[0]
			updates["plugin_installation_id"] = next.InstallationID
			updates["plugin_component_key"] = next.ComponentKey
			updates["plugin_digest"] = next.Digest
			if next.Authorized && job.Enabled {
				live, err := jobs.NewDBRepository(tx).GetJobByID(database.WithUserID(tx.Statement.Context, owner), job.ID)
				if err != nil {
					return nil, err
				}
				fingerprint, err := jobs.PackageDefinitionDigest(live)
				updates["enabled"] = err == nil && fingerprint == next.SavedDefinition
			}
		}
		if err := tx.Model(&job).Updates(updates).Error; err != nil {
			return nil, err
		}
	}
	return slugs, nil
}

// SyncPendingJobs retries committed changes, including jobs whose installation was removed.
func (i *Inventory) SyncPendingJobs(ctx context.Context, admit commandsecurity.Admission) error {
	owner, err := database.RequireUserID(ctx)
	if err != nil {
		return err
	}
	var slugs []string
	if err := i.db.WithContext(ctx).Model(&database.Job{}).Where("user_id=? AND plugin_refresh_pending=?", owner, true).Pluck("slug", &slugs).Error; err != nil {
		return err
	}
	var failures []error
	for _, slug := range slugs {
		if err := i.syncPendingJob(ctx, slug, admit); err != nil {
			failures = append(failures, err)
		}
	}
	return errors.Join(failures...)
}

func (i *Inventory) syncPendingJob(ctx context.Context, slug string, admit commandsecurity.Admission) error {
	owner, err := database.RequireUserID(ctx)
	if err != nil {
		return err
	}
	var job database.Job
	err = i.db.WithContext(ctx).Select("id", "plugin_refresh_generation").Where("user_id=? AND slug=? AND plugin_refresh_pending=?", owner, slug, true).Take(&job).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	if i.refreshJob == nil {
		return ErrJobSyncPending
	}
	if err := i.refreshJob(ctx, slug, admit); err != nil {
		return errors.Join(ErrJobSyncPending, err)
	}
	return i.db.WithContext(ctx).Model(&database.Job{}).Where("id=? AND user_id=? AND plugin_refresh_generation=?", job.ID, owner, job.PluginRefreshGeneration).UpdateColumn("plugin_refresh_pending", false).Error
}

func (i *Inventory) refreshRuntime(ctx context.Context, slugs []string, syncMCP bool, admit commandsecurity.Admission) error {
	var failures []error
	for _, slug := range slugs {
		if i.refreshJob == nil {
			failures = append(failures, ErrJobSyncPending)
			break
		}
		if err := i.syncPendingJob(ctx, slug, admit); err != nil {
			failures = append(failures, errors.Join(ErrJobSyncPending, err))
		}
	}
	if syncMCP {
		if err := i.SyncMCP(ctx, admit); err != nil {
			failures = append(failures, errors.Join(ErrMCPSyncPending, err))
		}
	}
	return errors.Join(failures...)
}
