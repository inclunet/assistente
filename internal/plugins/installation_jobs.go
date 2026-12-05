package plugins

import (
	"bytes"
	"context"
	"errors"
	"strings"

	"assistente/internal/database"
	"assistente/internal/jobprofilegrant"
	"assistente/internal/jobs"
	"assistente/internal/pluginpackage"
	"assistente/internal/profiles"
	"gorm.io/gorm"
)

// ReviewedJobs belongs to the one-shot installation preview for this account.
type ReviewedJobs struct {
	retained map[string]retainedJob
	choice   *bool
	Pending  map[string]string
}

type retainedJob struct {
	id               string
	legacyDefinition string
}

func (r *ReviewedJobs) Choose(enable bool) { r.choice = &enable }
func (i *Inventory) PreviewInstallationJobs(ctx context.Context, id, digest string, snap *pluginpackage.LocalSnapshot, bindings *InstallationBindings) ([]string, error) {
	owner, err := database.RequireUserID(ctx)
	if err != nil {
		return nil, err
	}
	if id != "" {
		var installed database.PluginInstallation
		if err := i.db.WithContext(ctx).Select("disabled").Where("id=? AND user_id=? AND digest=?", id, owner, digest).Take(&installed).Error; err != nil {
			return nil, err
		}
		if installed.Disabled {
			return nil, nil
		}
	}
	retained, err := reviewJobContinuity(ctx, i.db.WithContext(ctx), owner, id, digest, snap, bindings)
	if err != nil {
		return nil, err
	}
	bindings.Jobs = &ReviewedJobs{retained: retained}
	var pending []string
	for _, c := range DiscoverComponents(snap) {
		if c.Kind == "job" && c.Reason == "" && retained[c.Key].id == "" {
			pending = append(pending, c.Key)
		}
	}
	return pending, nil
}

func reviewJobContinuity(ctx context.Context, tx *gorm.DB, owner, id, digest string, snap *pluginpackage.LocalSnapshot, bindings *InstallationBindings) (map[string]retainedJob, error) {
	retained := map[string]retainedJob{}
	if id == "" {
		return retained, nil
	}
	var previous *pluginpackage.LocalSnapshot
	repo := jobs.NewDBRepository(tx)
	components := DiscoverComponents(snap)
	for _, c := range components {
		if c.Kind != "job" || c.Reason != "" {
			continue
		}
		var b database.PluginJobBinding
		err := tx.Where("installation_id=? AND digest=? AND component_key=?", id, digest, c.Key).Take(&b).Error
		legacy := errors.Is(err, gorm.ErrRecordNotFound)
		if legacy {
			var ids []string
			err = tx.Model(&database.Job{}).Where("user_id=? AND plugin_installation_id=? AND plugin_digest=? AND plugin_component_key=?", owner, id, digest, c.Key).
				Where("NOT EXISTS (SELECT 1 FROM plugin_job_bindings b WHERE b.job_id=jobs.id)").Limit(2).Pluck("id", &ids).Error
			if err == nil && len(ids) != 1 {
				continue
			}
			if len(ids) == 1 {
				b.JobID = ids[0]
			}
		}
		if err != nil {
			return nil, err
		}
		def, err := jobs.ParsePackageDefinition(snap.Files[c.Entry])
		if err != nil {
			return nil, err
		}
		current, err := repo.GetJobByID(ctx, b.JobID)
		if err != nil {
			return nil, err
		}
		// A atualização revoga as ativações de perfis do pacote. Uma concessão
		// para um perfil de plugin não pode ser transferida para a nova revisão.
		if current.Tool == jobprofilegrant.ToolSubagent {
			profile, _ := current.Inputs["profile"].(string)
			if packagedJobProfile(def, components) != "" {
				continue
			}
			// O plano nativo de provedores já preserva dependências dos perfis.
			// Somente a ativação pertencente à instalação será revogada aqui.
			if profiles.IsPluginProfile(profile) {
				var retiring int64
				if err := tx.Model(&database.PluginProfileActivation{}).Where("installation_id=? AND digest=? AND (slug=? OR group_slug=?)", id, digest, profile, profile).Count(&retiring).Error; err != nil {
					return nil, err
				}
				if retiring != 0 {
					continue
				}
			}
		}
		tool, err := repo.ResolvePackagedTool(ctx, def, id)
		if errors.Is(err, jobs.ErrInvalidJobDefinition) {
			continue
		}
		if err != nil {
			return nil, err
		}
		var row database.Job
		if err := tx.Select("id", "tool_catalog_id").Where("id=? AND user_id=?", b.JobID, owner).Take(&row).Error; err != nil {
			return nil, err
		}
		if row.ToolCatalogID != tool.ID {
			continue
		}
		if tool.MCPServerID != nil {
			removed := false
			for _, server := range bindings.Servers {
				if server.ID == *tool.MCPServerID && !server.Preserved {
					removed = true
					break
				}
			}
			if removed {
				continue
			}
		}
		def.ToolOrigin = tool.Origin
		requested, err := jobs.PackageDefinitionDigest(def)
		if err != nil {
			return nil, err
		}
		saved, err := jobs.PackageDefinitionDigest(current)
		if err != nil {
			return nil, err
		}
		if legacy && requested == saved {
			// Sem o recibo da definição solicitada, confirme também a fonte anterior.
			if previous == nil {
				previous, err = NewInventory(tx).installedSnapshot(ctx, id, digest)
				if err != nil {
					return nil, err
				}
			}
			if !bytes.Equal(previous.Files[c.Entry], snap.Files[c.Entry]) {
				old, err := jobs.ParsePackageDefinition(previous.Files[c.Entry])
				if err != nil {
					continue
				}
				if old.ToolOrigin == "" {
					old.ToolOrigin = tool.Origin
				}
				oldDigest, err := jobs.PackageDefinitionDigest(old)
				if err != nil || oldDigest != requested {
					continue
				}
			}
			retained[c.Key] = retainedJob{id: b.JobID, legacyDefinition: saved}
		} else if !legacy && requested == b.RequestedDefinition && saved == b.SavedDefinition {
			retained[c.Key] = retainedJob{id: b.JobID}
		}
	}
	return retained, nil
}

func (i *Inventory) installReviewedJobs(ctx context.Context, tx *gorm.DB, owner, id string, snap *pluginpackage.LocalSnapshot, review *ReviewedJobs) ([]string, error) {
	components := DiscoverComponents(snap)
	review.Pending = map[string]string{}
	var slugs []string
	for _, c := range components {
		if c.Kind != "job" || c.Reason != "" || review.retained[c.Key].id != "" {
			continue
		}
		var result preparedJob
		// A falha de um pré-requisito não publica parte de um job nem desfaz os demais.
		if err := tx.Exec("SAVEPOINT preparing_plugin_job").Error; err != nil {
			return nil, err
		}
		err := prepareJobTx(ctx, tx, owner, id, snap.Digest, c.Key, snap, components, *review.choice, &result)
		if err != nil {
			if restore := tx.Exec("ROLLBACK TO preparing_plugin_job").Error; restore != nil {
				return nil, errors.Join(err, restore)
			}
		}
		if release := tx.Exec("RELEASE preparing_plugin_job").Error; release != nil {
			return nil, errors.Join(err, release)
		}
		switch {
		case errors.Is(err, ErrJobProfileReviewRequired):
			review.Pending[c.Key] = "profile"
		case errors.Is(err, jobs.ErrInvalidJobDefinition):
			reason := "tool"
			if strings.Contains(err.Error(), "PLUGIN_JOB_PIPELINE_UNAVAILABLE") {
				reason = "pipeline"
			}
			review.Pending[c.Key] = reason
		case err != nil:
			return nil, err
		default:
			if result.created {
				slugs = append(slugs, result.slug)
				if *review.choice && !result.enabled {
					review.Pending[c.Key] = "authorization"
				}
			}
		}
	}
	return slugs, nil
}
