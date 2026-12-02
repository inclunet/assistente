package plugins

import (
	"context"
	"slices"
	"sort"
	"strings"

	"assistente/internal/database"
	"assistente/internal/pluginpackage"
	"assistente/internal/portability"
	"gorm.io/gorm"
)

type boundTemplate struct {
	database.PluginTemplateBinding
	Name, Origin string
}

func templateBindings(tx *gorm.DB, owner string, slugs []string) (map[string][]boundTemplate, error) {
	groups := map[string][]boundTemplate{}
	sort.Strings(slugs)
	slugs = slices.Compact(slugs)
	for len(slugs) > 0 {
		n := min(len(slugs), 300)
		var rows []boundTemplate
		err := tx.Table("plugin_template_bindings AS b").
			Select("b.*, p.name, p.origin").
			Joins("JOIN plugin_installations p ON p.id=b.installation_id AND p.digest=b.digest").
			Where("p.user_id=? AND p.disabled=? AND b.model_slug IN ?", owner, false, slugs[:n]).Find(&rows).Error
		if err != nil {
			return nil, err
		}
		for _, row := range rows {
			groups[row.ModelSlug] = append(groups[row.ModelSlug], row)
		}
		slugs = slugs[n:]
	}
	return groups, nil
}

func templateSlug(def *portability.TaskListExport, key string) string {
	if def.Slug != "" {
		return def.Slug
	}
	return strings.TrimPrefix(key, "tasklists/")
}

// A binding confirms this installation's participation in the shared model.
// An already-linked installation can instantiate again without new consent.
func templateReview(peers []boundTemplate, id, digest, key, revision string) (reason, token string, consumers []string) {
	generations := map[string][]byte{"revision": []byte(revision), "installation": []byte(id), "digest": []byte(digest), "key": []byte(key)}
	linked := false
	conflict := false
	for _, peer := range peers {
		if peer.InstallationID == id && peer.ComponentKey == key {
			linked = peer.ModelRevision == revision && peer.Digest == digest
			continue
		}
		generations[peer.InstallationID+"\x00"+peer.ComponentKey] = []byte(peer.Generation)
		consumers = append(consumers, peer.Name+" ("+peer.Origin+")")
		conflict = conflict || peer.ModelRevision != revision
	}
	sort.Strings(consumers)
	if conflict {
		return "templateConflict", "", consumers
	}
	if len(consumers) == 0 || linked {
		return "", "", consumers
	}
	return "templateAlreadyAvailable", pluginpackage.FilesDigest(generations), consumers
}

func (i *Inventory) DescribeExistingTemplates(ctx context.Context, items []Component, snap *pluginpackage.LocalSnapshot, id string) error {
	owner, err := database.RequireUserID(ctx)
	if err != nil {
		return err
	}
	definitions := map[int]*portability.TaskListExport{}
	var slugs []string
	for n, c := range items {
		if c.Kind != "tasklistTemplate" || c.Reason != "" {
			continue
		}
		def, err := portability.ReadTaskListTemplate(snap.Files[c.Entry])
		if err != nil {
			return err
		}
		definitions[n] = def
		slugs = append(slugs, templateSlug(def, c.Key))
	}
	groups, err := templateBindings(i.db.WithContext(ctx), owner, slugs)
	if err != nil {
		return err
	}
	for n, def := range definitions {
		c := &items[n]
		peers := groups[templateSlug(def, c.Key)]
		if len(peers) == 0 {
			continue
		}
		revision, err := def.TemplateRevision()
		if err != nil {
			return err
		}
		c.Reason, c.TemplateReview, c.TemplateConsumers = templateReview(peers, id, snap.Digest, c.Key, revision)
	}
	return nil
}
