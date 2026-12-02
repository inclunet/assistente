package plugins

import (
	"assistente/internal/commandsecurity"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"

	"assistente/internal/database"
	"assistente/internal/pluginpackage"
	"assistente/internal/profiles"
	"gorm.io/gorm"
)

func (i *Inventory) WithLocalProfileReview(review func(func(profiles.PortableDefinitions, error) error) error) *Inventory {
	copy := *i
	copy.profileLinkReview = review
	return &copy
}

func (i *Inventory) reviewLocalProfile(key string, use func(*profiles.Profile, error) error) error {
	if i.profileLinkReview == nil {
		return use(nil, nil)
	}
	return i.profileLinkReview(func(definitions profiles.PortableDefinitions, err error) error {
		profile, readErr := localProfile(definitions, key, err)
		return use(profile, readErr)
	})
}

type localProfileSnapshot struct {
	profile *profiles.Profile
	err     error
}

func localProfile(definitions profiles.PortableDefinitions, key string, err error) (*profiles.Profile, error) {
	if err != nil {
		return nil, err
	}
	read := definitions[strings.TrimPrefix(key, "profiles/")]
	if read == nil {
		return nil, nil
	}
	raw, err := read()
	if err != nil {
		return nil, err
	}
	return profiles.ReadPortableDefinition(raw)
}
func (i *Inventory) localProfilesForPreview(components []Component) (map[string]localProfileSnapshot, error) {
	if i.profileLinkReview == nil {
		return nil, nil
	}
	local := map[string]localProfileSnapshot{}
	for _, c := range components {
		if c.Kind == "profile" && c.Reason == "" {
			local[c.Key] = localProfileSnapshot{}
		}
	}
	return i.readLocalProfiles(local)
}

func (i *Inventory) readLocalProfiles(local map[string]localProfileSnapshot) (map[string]localProfileSnapshot, error) {
	if len(local) == 0 || i.profileLinkReview == nil {
		return local, nil
	}
	err := i.profileLinkReview(func(defs profiles.PortableDefinitions, err error) error {
		for key := range local {
			profile, readErr := localProfile(defs, key, err)
			local[key] = localProfileSnapshot{profile, readErr}
		}
		return nil
	})
	return local, err
}

func profileDigest(p *profiles.Profile) (string, error) {
	raw, err := json.Marshal(p)
	if err != nil {
		return "", err
	}
	return pluginpackage.FilesDigest(map[string][]byte{"profile": raw}), nil
}

type profileCandidate struct {
	group, reason, token string
	consumers            []string
	legacySlugs          []string
}

func matchProfile(tx *gorm.DB, owner, id, digest, key string, raw []byte, resolved, local *profiles.Profile, localErr error) (profileCandidate, error) {
	var candidate profileCandidate
	if localErr != nil {
		candidate.reason = "profileDiscoveryUnavailable"
		return candidate, nil
	}
	type peer struct {
		database.PluginProfileActivation
		Name, Origin string
	}
	var rows []peer
	err := tx.Table("plugin_profile_activations AS a").Select("a.*,p.name,p.origin").
		Joins("JOIN plugin_installations p ON p.id=a.installation_id AND p.digest=a.digest").
		Where("p.user_id=? AND p.disabled=? AND a.installation_id<>? AND a.component_key=?", owner, false, id, key).
		Order("a.slug").Find(&rows).Error
	if err != nil {
		return candidate, err
	}
	versions := map[string][]byte{"installation": []byte(id), "digest": []byte(digest), "key": []byte(key)}
	if local != nil {
		digest, err := profileDigest(local)
		if err != nil {
			return candidate, err
		}
		wanted, err := profileDigest(resolved)
		if err != nil {
			return candidate, err
		}
		if digest != wanted {
			candidate.reason = "profileConflict"
		}
		candidate.group = strings.TrimPrefix(key, "profiles/")
		versions["native:"+candidate.group] = []byte(digest)
	}
	proposed, err := readPackageProfile(raw)
	if err != nil {
		return candidate, err
	}
	revision, err := profileDigest(proposed)
	if err != nil {
		return candidate, err
	}
	var peerGroup string
	for _, r := range rows {
		p, err := readPackageProfile(r.Definition)
		if err != nil {
			return candidate, err
		}
		digest, err := profileDigest(p)
		if err != nil {
			return candidate, err
		}
		group := r.GroupSlug
		if group == "" {
			candidate.legacySlugs = append(candidate.legacySlugs, r.Slug)
		}
		if revision != digest || group != "" && peerGroup != "" && peerGroup != group {
			candidate.reason = "profileConflict"
		}
		if group != "" {
			peerGroup = group
			candidate.group = group
		}
		candidate.consumers = append(candidate.consumers, r.Name+" ("+r.Origin+")")
		versions["peer:"+r.Slug] = []byte(r.Digest)
	}
	sort.Strings(candidate.consumers)
	if candidate.reason == "" && (candidate.group != "" || len(candidate.legacySlugs) > 0) {
		candidate.reason = "profileAlreadyAvailable"
		versions["incoming"] = []byte(revision)
		candidate.token = pluginpackage.FilesDigest(versions)
	}
	return candidate, nil
}

var errProfileReviewChanged = fmt.Errorf("PLUGIN_PROFILE_REVIEW_CHANGED: %w", ErrInstallationChanged)

func (i *Inventory) ReuseProfile(ctx context.Context, id, digest, key, token string, admit commandsecurity.Admission) error {
	if token == "" {
		return ErrInstallationChanged
	}
	err := i.setProfileActive(ctx, id, digest, key, true, token, admit)
	if errors.Is(err, ErrInstallationChanged) {
		return errProfileReviewChanged
	}
	return err
}
