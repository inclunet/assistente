package plugins

import (
	"assistente/internal/logging"
	"assistente/internal/pluginpackage"
	"assistente/internal/providers"
	"context"
	"encoding/json"
	"errors"

	"slices"
	"sort"
	"strings"
	"time"

	"assistente/internal/allowlist"
	"assistente/internal/authorization"
	"assistente/internal/commandsecurity"
	"assistente/internal/database"
	"assistente/internal/profiles"
	"github.com/google/uuid"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

func (i *Inventory) SetProfileActive(ctx context.Context, id, digest, key string, active bool, admit commandsecurity.Admission) error {
	return i.setProfileActive(ctx, id, digest, key, active, "", admit)
}

func (i *Inventory) setProfileActive(ctx context.Context, id, digest, key string, active bool, token string, admit commandsecurity.Admission) error {
	owner, err := database.RequireUserID(ctx)
	if err != nil {
		return err
	}
	if admit == nil {
		return database.ErrUserScopeRequired
	}
	var row database.PluginProfileActivation
	var requirements, requiredSkills map[string]string
	if active {
		snap, err := i.installedSnapshot(ctx, id, digest)
		if err != nil {
			return err
		}
		components := DiscoverComponents(snap)
		for _, c := range components {
			if c.Kind == "profile" && c.Key == key && c.Reason == "" {
				row = database.PluginProfileActivation{InstallationID: id, Digest: digest, ComponentKey: key, Slug: profiles.PluginPrefix + uuid.NewString(), Definition: snap.Files[c.Entry]}
				requirements = packageProviderRequirements(snap, components)
				p, err := readPackageProfile(row.Definition)
				if err != nil {
					return err
				}
				requiredSkills = bundledProfileSkills(p, profileSkillRevisions(snap, components, p.Chat.EnabledSkills))
				// SQL NULL identifies activations which predate reviewed skill requirements.
				row.SkillRequirements, err = json.Marshal(requiredSkills)
				if err != nil {
					return err
				}
				break
			}
		}
		if row.Slug == "" {
			return ErrComponentUnavailable
		}
	}
	publish, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	commit := func(local *profiles.Profile, localErr error) error {
		return i.withProfileSkills(ctx, id, digest, requiredSkills, func(native map[string]bool) error {
			return database.WithSQLiteAdmittedCommit(publish, i.db, "plugins.profile.activation", func(tx *gorm.DB) error {
				var installed database.PluginInstallation
				if err := tx.Where("id=? AND user_id=? AND digest=?", id, owner, digest).Take(&installed).Error; err != nil {
					return err
				}
				if !active {
					return tx.Where("installation_id=? AND component_key=?", id, key).Delete(&database.PluginProfileActivation{}).Error
				}
				if installed.Disabled {
					return ErrInstallationDisabled
				}
				// Repeating an earlier activation is not consent to replace its selectors.
				var prior database.PluginProfileActivation
				err := tx.Where("installation_id=? AND digest=? AND component_key=?", id, digest, key).Take(&prior).Error
				existing := err == nil
				if existing {
					if prior.AcceptedReuseToken != token {
						return errProfileReviewChanged
					}
					if prior.SkillRequirements == nil {
						return nil
					}
				}
				if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
					return err
				}
				p, err := resolveProfile(ctx, tx, row.Definition, requirements, id, digest)
				if err != nil {
					return err
				}
				if !existing {
					candidate, err := matchProfile(tx, owner, id, digest, key, row.Definition, p, local, localErr)
					if err != nil {
						return err
					}
					if candidate.reason != "" && candidate.reason != "profileAlreadyAvailable" || candidate.token != token {
						return errProfileReviewChanged
					}
					row.GroupSlug = candidate.group
					row.AcceptedReuseToken = token
					if row.GroupSlug == "" {
						row.GroupSlug = profiles.PluginPrefix + uuid.NewString()
					}
					if len(candidate.legacySlugs) > 0 {
						if err := tx.Model(&database.PluginProfileActivation{}).Where("slug IN ?", candidate.legacySlugs).Update("group_slug", row.GroupSlug).Error; err != nil {
							return err
						}
					}
				}
				bindings, err := profileSkillBindings(ctx, tx, requiredSkills, native, id, digest)
				if err != nil {
					return err
				}
				if err := applyProfileSkillBindings(p, requiredSkills, bindings); err != nil {
					return err
				}
				return tx.Clauses(clause.OnConflict{Columns: []clause.Column{{Name: "installation_id"}, {Name: "component_key"}}, DoNothing: true}).Create(&row).Error
			}, admit)
		})
	}
	if !active {
		return commit(nil, nil)
	}
	return i.reviewLocalProfile(key, commit)
}

func (i *Inventory) profileQuery(ctx context.Context) (*gorm.DB, error) {
	owner, err := database.RequireUserID(ctx)
	if err != nil {
		return nil, err
	}
	return i.db.WithContext(ctx).Model(&database.PluginProfileActivation{}).Joins("JOIN plugin_installations p ON p.id=plugin_profile_activations.installation_id AND p.digest=plugin_profile_activations.digest").Where("p.user_id=? AND p.disabled=?", owner, false), nil
}

func (i *Inventory) GetPluginProfile(ctx context.Context, slug string) (*profiles.Profile, error) {
	profile, _, err := i.resolvePluginProfile(ctx, slug)
	return profile, err
}

func (i *Inventory) resolvePluginProfile(ctx context.Context, slug string) (*profiles.Profile, database.PluginProfileActivation, error) {
	q, err := i.profileQuery(ctx)
	if err != nil {
		return nil, database.PluginProfileActivation{}, err
	}
	var rows []database.PluginProfileActivation
	if err := q.Where("(plugin_profile_activations.slug=? OR group_slug=?)", slug, slug).Order("plugin_profile_activations.slug").Find(&rows).Error; err != nil {
		return nil, database.PluginProfileActivation{}, err
	}
	if len(rows) == 0 {
		return nil, database.PluginProfileActivation{}, gorm.ErrRecordNotFound
	}
	groups, err := i.profileSkillCatalog(ctx, rows)
	if err != nil {
		return nil, database.PluginProfileActivation{}, err
	}
	cache := map[string]map[string]string{}
	var chosen *profiles.Profile
	var selected database.PluginProfileActivation
	var unavailable error
	var access string
	for _, row := range rows {
		p, err := i.resolveActivation(ctx, row, cache, groups[row.InstallationID])
		if row.Slug == slug {
			return p, row, err
		}
		if errors.Is(err, gorm.ErrRecordNotFound) {
			if unavailable == nil {
				unavailable = err
			}
			continue
		}
		if err != nil {
			return nil, database.PluginProfileActivation{}, err
		}
		signature, _, err := profileAccess(p, groups[row.InstallationID])
		if err != nil {
			return nil, database.PluginProfileActivation{}, err
		}
		if chosen != nil && access != signature {
			return nil, database.PluginProfileActivation{}, ErrProfileOriginRequired
		}
		if chosen == nil {
			access, chosen, selected = signature, p, row
		}
	}
	if chosen == nil {
		return nil, database.PluginProfileActivation{}, unavailable
	}
	return chosen, selected, nil
}

var ErrProfileOriginRequired = errors.New("PLUGIN_PROFILE_ORIGIN_REQUIRED")

// The activation selector carries the installation's grant. Compare its
// public skill and revision without changing the selector used at dispatch.
func profileAccess(p *profiles.Profile, bindings installationSkillBindings) (string, []string, error) {
	copy := *p
	copy.Name, copy.Description, copy.Icon = "", "", ""
	copy.Active = false
	copy.BuiltinVersion = ""
	copy.Chat.EnabledSkills = slices.Clone(p.Chat.EnabledSkills)
	labels := slices.Clone(p.Chat.EnabledSkills)
	for name, selector := range bindings.resolved {
		for n, value := range p.Chat.EnabledSkills {
			if value == selector {
				revision := bindings.required[name]
				copy.Chat.EnabledSkills[n] = name + "\x00" + revision
				labels[n] = name
				if bindings.native[name] {
					copy.Chat.EnabledSkills[n] = name
					continue
				}
				if _, hash, ok := strings.Cut(revision, ":"); ok && len(hash) >= 8 {
					labels[n] = name + " (" + hash[:8] + ")"
				}
			}
		}
	}
	signature, err := profileDigest(&copy)
	return signature, labels, err
}

func (i *Inventory) ListPluginProfiles(ctx context.Context) ([]profiles.ProfileInfo, error) {
	q, err := i.profileQuery(ctx)
	if err != nil {
		return nil, err
	}
	var rows []database.PluginProfileActivation
	if err := q.Order("plugin_profile_activations.slug").Find(&rows).Error; err != nil {
		return nil, err
	}
	groups, err := i.profileSkillCatalog(ctx, rows)
	if err != nil {
		return nil, err
	}
	cached := map[string]map[string]string{}
	result := []profiles.ProfileInfo{}
	indices := map[string]int{}
	access := []map[string]bool{}
	keys := make(map[string]localProfileSnapshot, len(rows))
	for _, row := range rows {
		keys[row.ComponentKey] = localProfileSnapshot{}
	}
	locals, err := i.readLocalProfiles(keys)
	if err != nil {
		return nil, err
	}
	for _, row := range rows {
		p, err := i.resolveActivation(ctx, row, cached, groups[row.InstallationID])
		if errors.Is(err, gorm.ErrRecordNotFound) {
			continue
		}
		if err != nil {
			return nil, errors.Join(ErrComponentUnavailable, err)
		}
		group := row.GroupSlug
		if group == "" {
			group = row.Slug
		}
		local := locals[row.ComponentKey]
		nativeSlug := strings.TrimPrefix(row.ComponentKey, "profiles/")
		linked := false
		if local.profile != nil && local.err == nil {
			definition := *p
			definition.Chat.EnabledSkills = slices.Clone(p.Chat.EnabledSkills)
			for name, selector := range groups[row.InstallationID].resolved {
				for n, value := range definition.Chat.EnabledSkills {
					if value == selector {
						definition.Chat.EnabledSkills[n] = name
					}
				}
			}
			localDigest, err := profileDigest(local.profile)
			if err != nil {
				return nil, err
			}
			resolvedDigest, err := profileDigest(&definition)
			if err != nil {
				return nil, err
			}
			linked = localDigest == resolvedDigest
		}
		displaySlug := group
		if linked {
			group = nativeSlug
			displaySlug = nativeSlug
		} else if !profiles.IsPluginProfile(group) {
			group = "detached:" + group
			displaySlug = row.Slug
		}
		idx, ok := indices[group]
		if !ok {
			idx = len(result)
			indices[group] = idx
			result = append(result, profiles.ProfileInfo{Name: p.Name, Slug: displaySlug, Description: p.Description, Icon: p.Icon, Source: "plugin"})
			access = append(access, map[string]bool{})
			if linked {
				signature, labels, err := profileAccess(local.profile, installationSkillBindings{})
				if err != nil {
					return nil, err
				}
				access[idx][signature] = true
				result[idx].Origins = append(result[idx].Origins, profiles.ProfileOrigin{Slug: nativeSlug, Name: local.profile.Name, Skills: labels})
			}
		}
		signature, labels, err := profileAccess(p, groups[row.InstallationID])
		if err != nil {
			return nil, err
		}
		var installation database.PluginInstallation
		if err := i.db.WithContext(ctx).Select("name", "origin").Where("id=?", row.InstallationID).Take(&installation).Error; err != nil {
			return nil, err
		}
		result[idx].Aliases = append(result[idx].Aliases, row.Slug)
		result[idx].Origins = append(result[idx].Origins, profiles.ProfileOrigin{Slug: row.Slug, Skills: labels, Name: installation.Name + " (" + installation.Origin + ")"})
		access[idx][signature] = true
	}
	for n := range result {
		if len(access[n]) == 1 {
			result[n].Origins = nil
		}
		sort.Slice(result[n].Origins, func(a, b int) bool { return result[n].Origins[a].Name < result[n].Origins[b].Name })
	}
	return result, nil
}

// An invalid supplied definition remains an unsatisfied requirement even when its file is missing.
func packageProviderRequirements(snap *pluginpackage.LocalSnapshot, components []Component) map[string]string {
	required := map[string]string{}
	for _, c := range components {
		if c.Kind == "provider" {
			digest, _ := providers.PackageDefinitionDigest(snap.Files[c.Entry], c.Slug)
			required[c.Slug] = digest
		}
	}
	return required
}

func (i *Inventory) resolveActivation(ctx context.Context, row database.PluginProfileActivation, cached map[string]map[string]string, skillBindings installationSkillBindings) (*profiles.Profile, error) {
	p, err := readPackageProfile(row.Definition)
	if err != nil {
		return nil, err
	}
	var requiredSkills map[string]string
	if len(row.SkillRequirements) > 0 {
		if err := json.Unmarshal(row.SkillRequirements, &requiredSkills); err != nil {
			return nil, err
		}
	}
	if err := applyProfileSkillBindings(p, requiredSkills, skillBindings.resolved); err != nil {
		return nil, err
	}
	explicit := false
	_ = p.MapProviderReferences(func(ref string) (string, error) { explicit = true; return ref, nil })
	if !explicit {
		return resolveParsedProfile(ctx, i.db, p, nil, row.InstallationID, row.Digest)
	}
	required, ok := cached[row.Digest]
	if !ok {
		var revision database.PluginRevision
		if err := i.db.WithContext(ctx).Select("provider_requirements").Where("installation_id=? AND digest=?", row.InstallationID, row.Digest).Take(&revision).Error; err != nil {
			return nil, err
		}
		if revision.ProviderRequirements == nil {
			snap, err := i.installedSnapshot(ctx, row.InstallationID, row.Digest)
			if err != nil {
				return nil, err
			}
			required = packageProviderRequirements(snap, nativeComponents(snap))
			raw, err := json.Marshal(required)
			if err != nil {
				return nil, err
			}
			// Somente metadados derivados. Uma revisão substituída nunca recebe o índice da sucessora.
			if err := database.WithSQLiteImmediateTransactionOnce(ctx, time.Time{}, i.db, "plugins.profile.index", func(tx *gorm.DB) error {
				return tx.Model(&database.PluginRevision{}).Where("installation_id=? AND digest=? AND provider_requirements IS NULL", row.InstallationID, row.Digest).UpdateColumn("provider_requirements", raw).Error
			}); err != nil {
				if ctx.Err() != nil {
					return nil, ctx.Err()
				}
				logging.Warnf(ctx, "plugins", "reason=provider_requirement_index_write_failed")
			}
		} else if err := json.Unmarshal(revision.ProviderRequirements, &required); err != nil {
			return nil, err
		}
		cached[row.Digest] = required
	}
	return resolveParsedProfile(ctx, i.db, p, required, row.InstallationID, row.Digest)
}

func resolveProfile(ctx context.Context, db *gorm.DB, raw []byte, required map[string]string, installationID, digest string) (*profiles.Profile, error) {
	p, err := readPackageProfile(raw)
	if err != nil {
		return nil, err
	}
	return resolveParsedProfile(ctx, db, p, required, installationID, digest)
}

func resolveParsedProfile(ctx context.Context, db *gorm.DB, p *profiles.Profile, required map[string]string, installationID, digest string) (*profiles.Profile, error) {
	if slug := p.Chat.CommandAllowlist; slug != "" {
		policies := allowlist.NewManager(allowlist.Options{Repository: authorization.NewRepository(func() *gorm.DB { return db })})
		ok, err := policies.HasProfilePolicy(ctx, slug)
		if err != nil {
			return nil, err
		}
		if !ok {
			return nil, missingProfileAllowlist(slug)
		}
	}
	repo := database.NewProviderRepository(db)
	chatSlug := p.Chat.LLMProvider
	// Uma conexão ChatGPT só pode suprir a dependência de texto.
	chatOnly := chatSlug != "" && chatSlug != p.Voice.Assistant.LLMProviderID && chatSlug != p.Voice.User.LLMProviderID && chatSlug != p.Voice.System.LLMProviderID && chatSlug != p.Input.LLMProviderID
	resolved := make(map[string]string)
	err := p.MapProviderReferences(func(slug string) (string, error) {
		if id, ok := resolved[slug]; ok {
			return id, nil
		}
		_, bundled := required[slug]
		row, err := repo.GetBySlug(ctx, slug)
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return "", missingProfileProvider{slug: slug, chatOnly: !bundled && chatOnly && slug == chatSlug}
		}
		if err != nil {
			return "", err
		}
		if expected, ok := required[slug]; ok {
			current, err := providers.NativeDefinitionDigest(row)
			if err != nil || current != expected {
				return "", unavailableProfileProvider(slug)
			}
			var count int64
			if err := db.WithContext(ctx).Model(&database.PluginProviderBinding{}).Where("installation_id=? AND component_key=? AND provider_id=? AND (consumer_only=? OR digest=?)", installationID, "providers/"+slug, row.ID, false, digest).Count(&count).Error; err != nil {
				return "", err
			}
			if count == 0 {
				return "", unavailableProfileProvider(slug)
			}
		}
		resolved[slug] = row.ID
		return row.ID, nil
	})
	if err != nil {
		return nil, err
	}
	return p, nil
}

type unavailableProfileProvider string

func (e unavailableProfileProvider) Error() string {
	return "PLUGIN_PROFILE_PROVIDER_UNSATISFIED: " + string(e)
}
func (e unavailableProfileProvider) Unwrap() error { return gorm.ErrRecordNotFound }

type missingProfileProvider struct {
	slug     string
	chatOnly bool
}

func (e missingProfileProvider) Error() string {
	return "PLUGIN_PROFILE_PROVIDER_MISSING: " + e.slug
}
func (e missingProfileProvider) Unwrap() error { return gorm.ErrRecordNotFound }

type missingProfileAllowlist string

func (e missingProfileAllowlist) Error() string {
	return "PLUGIN_PROFILE_ALLOWLIST_MISSING: " + string(e)
}
func (e missingProfileAllowlist) Unwrap() error { return gorm.ErrRecordNotFound }

// DescribeProfileDependencies resolves the displayed revision without activating a profile.
func (i *Inventory) DescribeProfileDependencies(ctx context.Context, components []Component, snapshot *pluginpackage.LocalSnapshot, id string) error {
	local, err := i.localProfilesForPreview(components)
	if err != nil {
		return err
	}
	return i.describeProfileDependencies(ctx, components, snapshot, id, nil, local)
}

func (i *Inventory) describeProfileDependencies(ctx context.Context, components []Component, snapshot *pluginpackage.LocalSnapshot, id string, retained map[string]bool, local map[string]localProfileSnapshot) error {
	required := packageProviderRequirements(snapshot, components)
	// Na prévia, esses vínculos já foram comprovados para a candidata na mesma
	// transação. Na execução, a resolução sempre confere o vínculo persistido.
	for slug := range retained {
		delete(required, slug)
	}
	legacy := map[string]bool{}
	var names []string
	for _, c := range components {
		if c.Kind != "profile" || c.Reason != "" {
			continue
		}
		p, err := readPackageProfile(snapshot.Files[c.Entry])
		if err != nil {
			return err
		}
		if !p.Chat.DisableSkills {
			names = append(names, p.Chat.EnabledSkills...)
		}
	}
	if id != "" && len(names) > 0 {
		query, err := i.profileQuery(ctx)
		if err != nil {
			return err
		}
		var keys []string
		if err := query.Where("p.id=? AND p.digest=? AND plugin_profile_activations.skill_requirements IS NULL", id, snapshot.Digest).Pluck("plugin_profile_activations.component_key", &keys).Error; err != nil {
			return err
		}
		for _, key := range keys {
			legacy[key] = true
		}
	}
	skillRevs := profileSkillRevisions(snapshot, components, names)
	wanted := map[string]string{}
	for _, name := range names {
		if revision, ok := skillRevs["skills/"+name]; ok {
			wanted[name] = revision
		}
	}
	bindings, err := i.readProfileSkillBindings(ctx, id, snapshot.Digest, wanted)
	if err != nil {
		return err
	}
	for n := range components {
		if components[n].Kind == "profile" && components[n].Reason == "" {
			definition := snapshot.Files[components[n].Entry]
			p, err := resolveProfile(ctx, i.db, definition, required, id, snapshot.Digest)
			if err == nil {
				c := &components[n]
				var count int64
				query, queryErr := i.profileQuery(ctx)
				if queryErr != nil {
					return queryErr
				}
				if err := query.Where("p.id=? AND p.digest=? AND component_key=?", id, snapshot.Digest, c.Key).Count(&count).Error; err != nil {
					return err
				}
				if count == 0 {
					owner, err := database.RequireUserID(ctx)
					if err != nil {
						return err
					}
					selected := local[c.Key]
					match, err := matchProfile(i.db.WithContext(ctx), owner, id, snapshot.Digest, c.Key, definition, p, selected.profile, selected.err)
					c.Reason, c.ProfileReuseToken, c.ProfileConsumers = match.reason, match.token, match.consumers
					if err != nil {
						return err
					}
				}
				deps := bundledProfileSkills(p, skillRevs)
				if legacy[components[n].Key] && len(deps) > 0 {
					components[n].RetainsSkillSelection = true
				} else {
					err = applyProfileSkillBindings(p, deps, bindings)
				}
			}
			if err != nil {
				var skill pendingProfileSkill
				var missing missingProfileProvider
				var pending unavailableProfileProvider
				var policy missingProfileAllowlist
				switch {
				case errors.As(err, &skill):
					components[n].PendingSkill = string(skill)
				case errors.As(err, &missing):
					components[n].MissingProvider = missing.slug
					components[n].CanCreateChatGPT = missing.chatOnly
				case errors.As(err, &pending):
					components[n].PendingProvider = string(pending)
				case errors.As(err, &policy):
					components[n].MissingAllowlist = string(policy)
				default:
					return err
				}
			}
		}
	}
	return nil
}
