package plugins

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"assistente/internal/commandsecurity"
	"assistente/internal/database"
	"assistente/internal/pluginpackage"
	"assistente/internal/profiles"
	"assistente/internal/providers"
	"gorm.io/gorm"
)

var ErrProviderSourceIncompatible = errors.New("PLUGIN_PROVIDER_SOURCE_INCOMPATIBLE")

// Mantém a classificação do inventário e oferece um identificador estável à interface.
var errProviderReviewChanged = fmt.Errorf("%w: %w", providers.ErrReviewedProviderChanged, ErrInstallationChanged)

// ProviderSourceReview identifies the two origins and the consumers shown before a transfer.
type ProviderSourceReview struct {
	ACPConversations       []string `json:"acpConversations,omitempty"`
	InheritedConversations []string `json:"inheritedConversations,omitempty"`
	From                   string   `json:"from"`
	To                     string   `json:"to"`
	Consumers              []string `json:"consumers"`
	Token                  string   `json:"token"`
}

type providerSourceBinding struct {
	database.PluginProviderBinding
	Name, Origin, CurrentDigest string
	AcceptedDefinition          string
	Disabled                    bool
	Generation                  uint64
}

func declaredProviderDefinition(snapshot *pluginpackage.LocalSnapshot, key string) []byte {
	for _, c := range DiscoverComponents(snapshot) {
		if c.Key == key && c.Kind == "provider" && c.Reason == "" {
			return snapshot.Files[c.Entry]
		}
	}
	return nil
}

func providerSourceBindings(tx *gorm.DB, owner, providerID string) ([]providerSourceBinding, error) {
	var bindings []providerSourceBinding
	err := tx.Table("plugin_provider_bindings b").
		Select("b.*, p.name, p.origin, p.digest AS current_digest, p.disabled, p.hook_generation AS generation, CASE WHEN json_valid(r.provider_requirements) THEN json_extract(r.provider_requirements, '$.' || s.slug) END AS accepted_definition").
		Joins("JOIN plugin_installations p ON p.id=b.installation_id").
		Joins("JOIN llm_providers s ON s.id=b.provider_id AND s.user_id=p.user_id").
		Joins("LEFT JOIN plugin_revisions r ON r.installation_id=b.installation_id AND r.digest=b.digest").
		Where("b.provider_id=? AND p.user_id=?", providerID, owner).Order("b.installation_id, b.component_key").Scan(&bindings).Error
	return bindings, err
}

// replacementSource confere a revisão de cada consumidor antes de
// aplicar a definição da instalação de origem. A própria origem pode estar
// atualizando a definição que forneceu.
func replacementSource(bindings []providerSourceBinding, source, key, revision, candidate string) (providerSourceBinding, error) {
	var origin providerSourceBinding
	for _, b := range bindings {
		if b.InstallationID == source && b.ComponentKey == key && !b.ConsumerOnly {
			if b.Disabled || b.CurrentDigest != revision {
				return origin, errProviderReviewChanged
			}
			origin = b
			continue
		}
		if !b.ConsumerOnly || b.ComponentKey != key || b.Digest != b.CurrentDigest || b.AcceptedDefinition != candidate {
			return b, ErrProviderSourceIncompatible
		}
	}
	if origin.InstallationID == "" {
		return origin, errProviderReviewChanged
	}
	if origin.AcceptedDefinition == "" {
		return origin, ErrComponentUnavailable
	}
	return origin, nil
}

func (i *Inventory) PreviewProviderSource(ctx context.Context, id, digest, key string) (review ProviderSourceReview, err error) {
	err = i.withProviderConsumers(func(refs map[string][]string, complete bool) error {
		return i.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
			review, _, err = providerSourcePlan(ctx, tx, id, digest, key, refs, complete)
			return err
		})
	})
	return
}

func (i *Inventory) TransferProviderSource(ctx context.Context, id, digest, key, token string, admit commandsecurity.Admission) error {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	return i.withProviderConsumers(func(refs map[string][]string, complete bool) error {
		return database.WithSQLiteAdmittedCommit(ctx, i.db, "plugins.provider.transfer", func(tx *gorm.DB) error {
			review, source, err := providerSourcePlan(ctx, tx, id, digest, key, refs, complete)
			if err != nil {
				return err
			}
			if token != review.Token {
				return errProviderReviewChanged
			}
			// O antigo fornecedor passa a consumir a revisão que acabou de ser conferida.
			if err := tx.Model(&source.PluginProviderBinding).Updates(map[string]any{"consumer_only": true, "digest": source.CurrentDigest}).Error; err != nil {
				return err
			}
			return tx.Model(&database.PluginProviderBinding{}).Where("installation_id=? AND component_key=?", id, key).Update("consumer_only", false).Error
		}, admit)
	})
}

func providerSourcePlan(ctx context.Context, tx *gorm.DB, id, digest, key string, refs map[string][]string, complete bool) (review ProviderSourceReview, source providerSourceBinding, err error) {
	owner, err := database.RequireUserID(ctx)
	if err != nil {
		return review, source, err
	}
	slug, ok := strings.CutPrefix(key, "providers/")
	if !ok || !complete {
		return review, source, ErrComponentUnavailable
	}
	local, err := database.NewProviderRepository(tx).GetBySlug(ctx, slug)
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return review, source, errProviderReviewChanged
	}
	if err != nil {
		return review, source, err
	}
	bindings, err := providerSourceBindings(tx, owner, local.ID)
	if err != nil {
		return review, source, err
	}
	var candidate providerSourceBinding
	for _, b := range bindings {
		label := fmt.Sprintf("%s (%s)", b.Name, b.Origin)
		if !b.ConsumerOnly {
			if source.InstallationID != "" {
				return review, source, ErrComponentUnavailable
			}
			source = b
			review.From = label
		}
		if b.InstallationID == id && b.ComponentKey == key {
			candidate = b
			review.To = label
		}
		review.Consumers = append(review.Consumers, label)
	}
	if source.InstallationID == "" || candidate.InstallationID == "" || !candidate.ConsumerOnly || candidate.CurrentDigest != digest || candidate.Digest != digest || source.Disabled || candidate.Disabled {
		return review, source, errProviderReviewChanged
	}

	for _, b := range []providerSourceBinding{source, candidate} {
		snapshot, err := NewInventory(tx).installedSnapshot(ctx, b.InstallationID, b.CurrentDigest)
		if err != nil {
			return review, source, err
		}
		raw := declaredProviderDefinition(snapshot, b.ComponentKey)
		if b.ComponentKey != key || !providers.MatchesPackageDefinition(local, raw) {
			return review, source, ErrProviderSourceIncompatible
		}
	}
	complete, err = includePluginProfileProviderRefs(tx, owner, "", refs, complete)
	if err != nil {
		return review, source, err
	}
	if !complete {
		return review, source, ErrComponentUnavailable
	}
	conversations, err := acpConversationConsumers(tx, owner, []string{local.ID})
	if err != nil {
		return review, source, err
	}
	review.ACPConversations = conversationLabels(conversations[local.ID])
	byProvider, err := providers.InheritedModelConsumers(tx, local.UserID, []string{local.ID})
	inherited := byProvider[local.ID]
	if err != nil {
		return review, source, err
	}
	review.InheritedConversations = inheritedConversationLabels(inherited)
	review.Consumers = append(review.Consumers, refs[local.ID]...)
	review.Consumers = append(review.Consumers, refs[slug]...)
	if local.IsDefault {
		review.Consumers = append(review.Consumers, refs[profiles.DefaultProviderSentinel]...)
	}
	slices.Sort(review.Consumers)
	review.Consumers = slices.Compact(review.Consumers)
	version, err := providerReviewToken(local)
	if err != nil {
		return review, source, err
	}
	data, err := json.Marshal([]any{owner, id, key, digest, version, bindings, review.Consumers, conversations[local.ID], inherited})
	if err != nil {
		return review, source, err
	}
	review.Token = fmt.Sprintf("%x", sha256.Sum256(data))
	return review, source, nil
}
