package plugins

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"

	"sort"
	"strconv"
	"strings"

	"github.com/google/uuid"

	"assistente/internal/commandsecurity"
	"assistente/internal/database"
	"assistente/internal/pluginpackage"
	"assistente/internal/skills"
	"gorm.io/gorm"
)

var ErrComponentUnavailable = errors.New("componente indisponível nesta revisão")

func (i *Inventory) installedSnapshot(ctx context.Context, id, digest string) (*pluginpackage.LocalSnapshot, error) {
	owner, err := database.RequireUserID(ctx)
	if err != nil {
		return nil, err
	}
	var revision database.PluginRevision
	lookup := i.db.WithContext(ctx).Model(&database.PluginRevision{}).Joins("JOIN plugin_installations p ON p.id = plugin_revisions.installation_id AND p.digest = plugin_revisions.digest").Where("p.user_id = ? AND p.id = ? AND p.digest = ?", owner, id, digest).Take(&revision)
	if lookup.Error != nil {
		return nil, lookup.Error
	}
	result := &pluginpackage.LocalSnapshot{Digest: digest}
	if err := json.Unmarshal(revision.Files, &result.Files); err != nil {
		return nil, err
	}
	_, manifest, warnings, err := pluginpackage.CapturedManifest(result.Files)
	if err != nil {
		return nil, err
	}
	result.Manifest, result.Warnings = manifest, warnings
	return result, nil
}

func (i *Inventory) InstalledComponents(ctx context.Context, id, digest string) ([]Component, error) {
	snapshot, err := i.installedSnapshot(ctx, id, digest)
	if err != nil {
		return nil, err
	}
	components := DiscoverComponents(snapshot)
	owner, err := database.RequireUserID(ctx)
	if err != nil {
		return nil, err
	}
	var active []database.PluginSkillActivation
	err = i.db.WithContext(ctx).Model(&database.PluginSkillActivation{}).Select("plugin_skill_activations.component_key, plugin_skill_activations.slug,plugin_skill_activations.shared_slug").Joins("JOIN plugin_installations p ON p.id=plugin_skill_activations.installation_id AND p.digest=plugin_skill_activations.digest").Where("p.id=? AND p.user_id=? AND p.digest=?", id, owner, digest).Find(&active).Error
	if err != nil {
		return nil, err
	}
	slugs := map[string]string{}
	for _, row := range active {
		if row.SharedSlug != "" {
			slugs[row.ComponentKey] = row.SharedSlug
		} else {
			slugs[row.ComponentKey] = row.Slug
		}
	}
	var agents []database.PluginAgentActivation
	if err := i.db.WithContext(ctx).Where("installation_id=? AND digest=?", id, digest).Find(&agents).Error; err != nil {
		return nil, err
	}
	for _, grant := range agents {
		slugs[grant.ComponentKey] = grant.Slug
	}
	bound, err := i.BoundMCPServers(ctx, id, digest)
	if err != nil {
		return nil, err
	}
	preserved := map[string]bool{}
	edited := make(map[string]string)
	for _, server := range bound {
		slugs[server.ComponentKey] = server.Slug
		preserved[server.ComponentKey] = server.Preserved
		if server.Edited {
			edited[server.ComponentKey] = server.Name
		}
	}
	pq, err := i.profileQuery(ctx)
	if err != nil {
		return nil, err
	}
	var granted []database.PluginProfileActivation
	if err := pq.Select("plugin_profile_activations.component_key, plugin_profile_activations.slug").Where("p.id=? AND p.digest=?", id, digest).Find(&granted).Error; err != nil {
		return nil, err
	}
	for _, row := range granted {
		slugs[row.ComponentKey] = row.Slug
	}
	var prepared []database.Job
	if err := i.db.WithContext(ctx).Select("plugin_component_key,slug").Where("user_id=? AND plugin_installation_id=? AND plugin_digest=?", owner, id, digest).Find(&prepared).Error; err != nil {
		return nil, err
	}
	for _, job := range prepared {
		slugs[job.PluginComponentKey] = job.Slug
	}
	type sharedJob struct {
		ComponentKey, Slug, JobID, OriginID string
		Authorized, Enabled                 bool
	}
	var shared []sharedJob
	if err := i.db.WithContext(ctx).Model(&database.PluginJobBinding{}).
		Select("plugin_job_bindings.component_key, jobs.slug, jobs.id AS job_id, jobs.plugin_installation_id AS origin_id, jobs.enabled, plugin_job_bindings.authorized").
		Joins("JOIN jobs ON jobs.id=plugin_job_bindings.job_id").
		Where("jobs.user_id=? AND installation_id=? AND digest=?", owner, id, digest).
		Find(&shared).Error; err != nil {
		return nil, err
	}
	consumers := map[string]sharedJob{}
	for _, binding := range shared {
		slugs[binding.ComponentKey] = binding.Slug
		if binding.OriginID != id && (binding.Enabled || binding.Authorized) {
			consumers[binding.ComponentKey] = binding
		}
	}
	if err := i.DescribeProfileDependencies(ctx, components, snapshot, id); err != nil {
		return nil, err
	}
	for n := range components {
		if components[n].HookScript != "" {
			var row database.PluginInstallation
			if err := i.db.WithContext(ctx).Select("hook_generation").Where("id = ? AND user_id = ? AND digest = ?", id, owner, digest).Take(&row).Error; err != nil {
				return nil, err
			}
			components[n].HookGeneration = strconv.FormatUint(row.HookGeneration, 10)
		}
		if binding, ok := consumers[components[n].Key]; ok {
			components[n].SharedJobID = binding.JobID
			components[n].JobContinuationAuthorized = binding.Authorized
		}
		components[n].EditedServer = edited[components[n].Key]
		components[n].PreserveServer = preserved[components[n].Key]
		slug, ok := slugs[components[n].Key]
		if components[n].Kind == "provider" {
			continue
		}
		components[n].Active = ok
		components[n].Slug = slug
	}
	if err := i.DescribeExistingProviders(ctx, components, snapshot, id); err != nil {
		return nil, err
	}
	if err := i.DescribeExistingMCP(ctx, components, snapshot, id, nil); err != nil {
		return nil, err
	}
	if err := i.DescribeExistingSkills(ctx, components, snapshot, id); err != nil {
		return nil, err
	}
	if err := i.DescribeExistingTemplates(ctx, components, snapshot, id); err != nil {
		return nil, err
	}
	return components, nil
}

func pluginComponentSlug(id, key, prefix string) string {
	hash := sha256.Sum256([]byte(id + "\x00" + key))
	if len(prefix) > 28 {
		prefix = prefix[:28]
	}
	return skills.PluginPrefix + strings.TrimRight(prefix, "-") + "-" + hex.EncodeToString(hash[:12])
}

func (i *Inventory) SetSkillActive(ctx context.Context, id, digest, key string, active bool, admit commandsecurity.Admission) error {
	if admit == nil {
		return database.ErrUserScopeRequired
	}
	return i.setSkillActive(ctx, id, digest, key, active, "", admit)
}

// ReuseSkill requires the reviewed identity and revision of an existing activation.
func (i *Inventory) ReuseSkill(ctx context.Context, id, digest, key, token string, admit commandsecurity.Admission) error {
	if token == "" || admit == nil {
		return ErrInstallationChanged
	}
	return i.setSkillActive(ctx, id, digest, key, true, token, admit)
}

func (i *Inventory) setSkillActive(ctx context.Context, id, digest, key string, active bool, token string, admit commandsecurity.Admission) error {
	owner, err := database.RequireUserID(ctx)
	if err != nil {
		return err
	}
	var activation database.PluginSkillActivation
	if active {
		snap, err := i.installedSnapshot(ctx, id, digest)
		if err != nil {
			return err
		}
		for _, component := range DiscoverComponents(snap) {
			if component.Key != key || component.Kind != "skill" || component.Reason != "" {
				continue
			}
			revision := skillRevisions(snap, []string{key})[key]
			activation = database.PluginSkillActivation{SkillRevision: revision, Generation: uuid.NewString(), PackageFormat: snap.Manifest.Format, InstallationID: id, ComponentKey: key, Digest: digest, Slug: pluginComponentSlug(id, key, component.Name), Definition: string(snap.Files[component.Entry])}
			for entry := range snap.Files {
				if name, ok := strings.CutPrefix(entry, key+"/"); ok && name != "SKILL.md" {
					activation.SupportingFiles = append(activation.SupportingFiles, name)
				}
			}
			sort.Strings(activation.SupportingFiles)
			break
		}
		if activation.Slug == "" {
			return ErrComponentUnavailable
		}
	}
	commit := func(native skillCandidate) error {
		return database.WithSQLiteAdmittedCommit(ctx, i.db, "plugins.skill.activation", func(tx *gorm.DB) error {
			var installation database.PluginInstallation
			if err := tx.Where("user_id = ? AND id = ? AND digest = ?", owner, id, digest).Take(&installation).Error; err != nil {
				return err
			}
			if active && installation.Disabled {
				return ErrInstallationDisabled
			}
			if !active {
				return tx.Where("installation_id = ? AND component_key = ?", id, key).Delete(&database.PluginSkillActivation{}).Error
			}
			var current database.PluginSkillActivation
			found := tx.Where("installation_id=? AND component_key=?", id, key).Take(&current).Error
			if found == nil {
				if current.SharedSlug != "" && !strings.HasPrefix(current.SharedSlug, skills.PluginPrefix) {
					if native.conflict || native.slug != current.SharedSlug {
						return ErrInstallationChanged
					}
				}
				if current.Digest != digest || current.AcceptedReuseToken != token {
					return ErrInstallationChanged
				}
				return nil
			}
			if !errors.Is(found, gorm.ErrRecordNotFound) {
				return found
			}
			groups, err := activeSkillCandidates(tx, owner, id, []string{key})
			if err != nil {
				return err
			}
			candidate := skillMatch(groups[key], activation.SkillRevision, native)
			if candidate.conflict || candidate.token != token {
				return ErrInstallationChanged
			}
			activation.SharedSlug = candidate.slug
			activation.AcceptedReuseToken = token
			return tx.Create(&activation).Error
		}, admit)
	}
	if !active {
		return commit(skillCandidate{})
	}
	return i.reviewLocalSkills(func(files skills.PortableDefinitions, discoveryErr error) error {
		return commit(localSkillMatch(files, discoveryErr, key, activation.PackageFormat, activation.SkillRevision))
	})
}

func (i *Inventory) ActiveSkills(ctx context.Context, local []skills.Skill) ([]skills.Skill, error) {
	owner, err := database.RequireUserID(ctx)
	if err != nil {
		return nil, err
	}
	var rows []database.PluginSkillActivation
	err = i.db.WithContext(ctx).Model(&database.PluginSkillActivation{}).Joins("JOIN plugin_installations p ON p.id = plugin_skill_activations.installation_id AND p.digest = plugin_skill_activations.digest").Where("p.user_id = ? AND p.disabled = ?", owner, false).Order("plugin_skill_activations.slug").Find(&rows).Error
	if err != nil {
		return nil, err
	}
	result := append([]skills.Skill(nil), local...)
	nativeBySlug := make(map[string]int, len(local))
	for idx, s := range local {
		nativeBySlug[s.Slug] = idx
	}
	bySlug := map[string]int{}
	for _, row := range rows {
		public := row.Slug
		if row.SharedSlug != "" {
			public = row.SharedSlug
		}
		if row.SharedSlug != "" && !strings.HasPrefix(public, skills.PluginPrefix) {
			idx, found := nativeBySlug[public]
			// Match the instructions loaded in the catalog. The guard below rechecks the full tree at use time.
			if !found || result[idx].DefinitionDigest != pluginpackage.FilesDigest(map[string][]byte{"SKILL.md": []byte(row.Definition)}) {
				continue
			}
			if result[idx].SelectionGrants == nil {
				result[idx].SelectionGrants = map[string]skills.SelectionGrant{}
			}
			grantGuard := i.skillGrantGuard(owner, row)
			check := func(ctx context.Context) error {
				if err := grantGuard(ctx); err != nil {
					return err
				}
				return i.reviewLocalSkills(func(files skills.PortableDefinitions, discoveryErr error) error {
					candidate := localSkillMatch(files, discoveryErr, row.ComponentKey, row.PackageFormat, row.SkillRevision)
					if candidate.conflict || candidate.slug != public {
						return ErrComponentUnavailable
					}
					return nil
				})
			}
			result[idx].SelectionGrants[profileSkillSelector(row)] = skills.SelectionGrant{Check: check, Files: row.SupportingFiles}
			continue
		}
		grant := skills.SelectionGrant{Check: i.skillGrantGuard(owner, row), Files: row.SupportingFiles}
		selector := profileSkillSelector(row)
		if idx, ok := bySlug[public]; ok {
			result[idx].SelectionGrants[selector] = grant
			continue
		}
		bySlug[public] = len(result)
		meta, body, err := skills.Parse(row.Definition)
		if err != nil {
			return nil, fmt.Errorf("plugin skill %s: %w", row.Slug, err)
		}
		if meta.Name == "" {
			meta.Name = strings.TrimPrefix(row.ComponentKey, "skills/")
		}
		meta.DisplayName = meta.Name
		meta.Name = public

		result = append(result, skills.Skill{PackageFileSelector: selector, PackageFileNames: row.SupportingFiles, SelectionGrants: map[string]skills.SelectionGrant{selector: grant}, CheckCommandActivation: grant.Check, SkillMetadata: *meta, Slug: public, Source: "plugin", PackageFormat: row.PackageFormat, Content: body})
	}
	return result, nil
}

func (i *Inventory) skillGrantGuard(owner string, row database.PluginSkillActivation) func(context.Context) error {
	return func(ctx context.Context) error {
		current, err := database.RequireUserID(ctx)
		if err != nil || current != owner {
			return ErrComponentUnavailable
		}
		var count int64
		err = i.db.WithContext(ctx).Model(&database.PluginSkillActivation{}).
			Joins("JOIN plugin_installations p ON p.id = plugin_skill_activations.installation_id AND p.digest = plugin_skill_activations.digest").
			Where("p.user_id = ? AND p.disabled = ? AND p.id = ? AND p.digest = ? AND plugin_skill_activations.component_key = ? AND plugin_skill_activations.generation = ?", owner, false, row.InstallationID, row.Digest, row.ComponentKey, row.Generation).
			Count(&count).Error
		if err != nil {
			return err
		}
		if count != 1 {
			return ErrComponentUnavailable
		}
		return nil
	}
}

// ReadSelectedSkillFile resolve o arquivo da concessão selecionada na conta.
func (i *Inventory) ReadSelectedSkillFile(ctx context.Context, selector, name string) ([]byte, error) {
	owner, err := database.RequireUserID(ctx)
	if err != nil {
		return nil, err
	}
	if !fs.ValidPath(name) || name == "." || name == "SKILL.md" || strings.ContainsAny(name, "\\:") {
		return nil, fs.ErrInvalid
	}
	identity, ok := strings.CutPrefix(selector, skills.PluginGrantPrefix)
	split := strings.LastIndexByte(identity, ':')
	if !ok || split < 1 || split == len(identity)-1 {
		return nil, ErrComponentUnavailable
	}
	var encoded []string
	query := i.db.WithContext(ctx).Table("plugin_skill_activations AS a").
		Joins("JOIN plugin_installations p ON p.id=a.installation_id AND p.digest=a.digest").
		Joins("JOIN plugin_revisions r ON r.installation_id=p.id AND r.digest=p.digest").
		Joins("JOIN json_each(CAST(r.files AS TEXT)) file").
		Where("p.user_id=? AND p.disabled=? AND a.slug=? AND a.generation=?", owner, false, identity[:split], identity[split+1:]).
		Where("file.key=(a.component_key || '/' || ?)", name).
		Select("COALESCE(file.value,'')").Limit(1).Scan(&encoded)
	if query.Error != nil {
		return nil, query.Error
	}
	if len(encoded) != 1 {
		return nil, ErrComponentUnavailable
	}
	return base64.StdEncoding.DecodeString(encoded[0])
}
