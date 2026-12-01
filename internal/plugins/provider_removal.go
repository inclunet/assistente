package plugins

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"sort"

	"assistente/internal/database"
	"assistente/internal/profiles"
	"assistente/internal/providers"
	"gorm.io/gorm"
)

// O título pode mudar ou se repetir; o ID distingue os consumidores durante a revisão.
type acpConsumer struct {
	ProviderID, ConversationID, Title string
}

func acpConversationConsumers(tx *gorm.DB, owner string, ids []string) (map[string][]acpConsumer, error) {
	var rows []acpConsumer
	if len(ids) > 0 {
		err := tx.Table("acp_sessions s").Select("s.provider_id, c.id AS conversation_id, c.title").
			Joins("JOIN conversations c ON c.id=s.conversation_id AND c.user_id=s.user_id").
			Where("s.user_id=? AND s.provider_id IN ?", owner, ids).
			Order("s.provider_id, c.title, c.id").Scan(&rows).Error
		if err != nil {
			return nil, err
		}
	}
	consumers := make(map[string][]acpConsumer)
	for _, row := range rows {
		consumers[row.ProviderID] = append(consumers[row.ProviderID], row)
	}
	return consumers, nil
}

func conversationLabels(rows []acpConsumer) []string {
	var labels []string
	for index, row := range rows {
		label := row.Title
		switch {
		case label == "":
			label = row.ConversationID
		case index > 0 && rows[index-1].Title == label || index+1 < len(rows) && rows[index+1].Title == label:
			label = fmt.Sprintf("%s (%s)", label, row.ConversationID)
		}
		labels = append(labels, label)
	}
	return labels
}

func providerReviewToken(row *database.LLMProvider) (string, error) {
	data, err := json.Marshal(row)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("%x", sha256.Sum256(data)), nil
}

type ProviderRemovalItem struct {
	ACPConversations       []string `json:"acpConversations,omitempty"`
	InheritedConversations []string `json:"inheritedConversations,omitempty"`
	Version                string   `json:"version"`
	Preserve               bool     `json:"preserve"`
	Consumers              []string `json:"consumers"`
}

// ProviderRemovalPreview retorna os slugs exibidos e a versão de cada cadastro local.
func (i *Inventory) ProviderRemovalPreview(ctx context.Context, id, digest string) (map[string]ProviderRemovalItem, error) {
	owner, err := database.RequireUserID(ctx)
	if err != nil {
		return nil, err
	}
	var row database.PluginInstallation
	if err := i.db.WithContext(ctx).Select("id").Where("id=? AND digest=? AND user_id=?", id, digest, owner).Take(&row).Error; err != nil {
		return nil, err
	}
	var bindingCount int64
	if err := i.db.WithContext(ctx).Model(&database.PluginProviderBinding{}).Where("installation_id=?", id).Count(&bindingCount).Error; err != nil {
		return nil, err
	}
	if bindingCount == 0 {
		return map[string]ProviderRemovalItem{}, nil
	}
	var versions map[string]ProviderRemovalItem
	err = i.withProviderConsumers(func(refs map[string][]string, complete bool) error {
		var err error
		_, versions, err = i.boundProviderVersions(i.db.WithContext(ctx), owner, id, refs, complete)
		return err
	})
	return versions, err
}

func (i *Inventory) boundProviderVersions(tx *gorm.DB, owner, id string, refs map[string][]string, complete bool) ([]database.LLMProvider, map[string]ProviderRemovalItem, error) {
	var rows []database.LLMProvider
	err := tx.Model(&database.LLMProvider{}).Joins("JOIN plugin_provider_bindings b ON b.provider_id=llm_providers.id").Where("b.installation_id=? AND llm_providers.user_id=?", id, owner).Find(&rows).Error
	if err != nil {
		return nil, nil, err
	}
	versions := make(map[string]ProviderRemovalItem, len(rows))
	if len(rows) == 0 {
		return rows, versions, nil
	}
	complete, err = includePluginProfileProviderRefs(tx, owner, id, refs, complete)
	if err != nil {
		return nil, nil, err
	}
	ids := make([]string, 0, len(rows))
	for _, row := range rows {
		token, err := providerReviewToken(&row)
		if err != nil {
			return nil, nil, err
		}
		ids = append(ids, row.ID)
		consumers := append(slices.Clone(refs[row.ID]), refs[row.Slug]...)
		if row.IsDefault {
			consumers = append(consumers, refs[profiles.DefaultProviderSentinel]...)
		}
		versions[row.Slug] = ProviderRemovalItem{Version: token, Preserve: !complete || row.IsDefault, Consumers: consumers}
	}
	conversations, err := acpConversationConsumers(tx, owner, ids)
	if err != nil {
		return nil, nil, err
	}
	inherited, err := providers.InheritedModelConsumers(tx, owner, ids)
	if err != nil {
		return nil, nil, err
	}
	for _, row := range rows {
		item := versions[row.Slug]
		for _, c := range conversations[row.ID] {
			item.Version = fmt.Sprintf("%x", sha256.Sum256([]byte(item.Version+"/"+c.ConversationID)))
		}
		item.ACPConversations = conversationLabels(conversations[row.ID])
		item.InheritedConversations = inheritedConversationLabels(inherited[row.ID])
		for _, c := range inherited[row.ID] {
			item.Version = fmt.Sprintf("%x", sha256.Sum256([]byte(item.Version+"/"+c.ID)))
		}
		versions[row.Slug] = item
	}
	var bindings []struct {
		Slug, InstallationID, Name, Origin string
		ConsumerOnly                       bool
	}
	err = tx.Table("plugin_provider_bindings b").Select("s.slug, p.id AS installation_id, p.name, p.origin, b.consumer_only").Joins("JOIN plugin_installations p ON p.id=b.installation_id").Joins("JOIN llm_providers s ON s.id=b.provider_id AND s.user_id=p.user_id").Where("p.user_id=? AND s.id IN ?", owner, ids).Order("s.slug, p.id, b.component_key").Scan(&bindings).Error
	if err != nil {
		return nil, nil, err
	}
	for _, binding := range bindings {
		item := versions[binding.Slug]
		item.Version = fmt.Sprintf("%x", sha256.Sum256([]byte(fmt.Sprintf("%s/%s/%t", item.Version, binding.InstallationID, binding.ConsumerOnly))))
		if binding.InstallationID == id {
			item.Preserve = item.Preserve || binding.ConsumerOnly
		} else {
			item.Consumers = append(item.Consumers, fmt.Sprintf("%s (%s)", binding.Name, binding.Origin))
		}
		versions[binding.Slug] = item
	}
	for slug, item := range versions {
		sort.Strings(item.Consumers)
		item.Consumers = slices.Compact(item.Consumers)
		item.Preserve = item.Preserve || len(item.Consumers) > 0 || len(item.ACPConversations) > 0 || len(item.InheritedConversations) > 0
		versions[slug] = item
	}
	return rows, versions, nil
}

func includePluginProfileProviderRefs(tx *gorm.DB, owner, except string, refs map[string][]string, complete bool) (bool, error) {
	var active []database.PluginProfileActivation
	if err := tx.Joins("JOIN plugin_installations p ON p.id=plugin_profile_activations.installation_id AND p.digest=plugin_profile_activations.digest").Where("p.user_id=? AND p.id<>? AND p.disabled=?", owner, except, false).Find(&active).Error; err != nil {
		return false, err
	}
	for _, activation := range active {
		p, err := readPackageProfile(activation.Definition)
		if err != nil {
			complete = false
			continue
		}
		p.IndexProviderConsumers(refs, p.Name+" ("+activation.InstallationID+"/"+activation.ComponentKey+")")
	}
	return complete, nil
}

func (i *Inventory) WithProviderConsumers(snapshot func(func(map[string][]string, bool) error) error) *Inventory {
	copy := *i
	copy.providerConsumers = snapshot
	return &copy
}

func (i *Inventory) withProviderConsumers(use func(map[string][]string, bool) error) error {
	if i.providerConsumers == nil {
		return use(map[string][]string{}, false)
	}
	return i.providerConsumers(use)
}

func (i *Inventory) applyProviderRemoval(tx *gorm.DB, ctx context.Context, owner, id, choice string, reviewed map[string]ProviderRemovalItem, refs map[string][]string, complete bool) ([]string, error) {
	rows, current, err := i.boundProviderVersions(tx, owner, id, refs, complete)
	if err != nil {
		return nil, err
	}
	if !maps.EqualFunc(current, reviewed, func(a, b ProviderRemovalItem) bool {
		return a.Version == b.Version && a.Preserve == b.Preserve && slices.Equal(a.Consumers, b.Consumers) && slices.Equal(a.ACPConversations, b.ACPConversations) && slices.Equal(a.InheritedConversations, b.InheritedConversations)
	}) || (len(rows) > 0 && choice != "detach" && choice != "remove") {
		return nil, ErrInstallationChanged
	}
	var removed []string
	if choice == "remove" {
		for _, row := range rows {
			if current[row.Slug].Preserve {
				continue
			}
			if err := providers.DeleteNativeProviderTx(ctx, tx, row.ID); err != nil {
				return nil, err
			}
			removed = append(removed, row.ID)
		}
	}
	return removed, tx.Where("installation_id=?", id).Delete(&database.PluginProviderBinding{}).Error
}
