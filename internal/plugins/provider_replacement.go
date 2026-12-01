package plugins

import (
	"assistente/internal/pluginpackage"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"assistente/internal/commandsecurity"
	"assistente/internal/database"
	"assistente/internal/profiles"
	"assistente/internal/providers"
	"gorm.io/gorm"
)

var errReplacementRequirements = errors.New("PLUGIN_PROVIDER_REPLACEMENT_REQUIREMENTS")

// providerReplacement identifica a definição e o cadastro no mesmo snapshot
// de leitura. Nenhuma permissão é concedida durante a inspeção.
type providerReplacement struct {
	local     *database.LLMProvider
	raw       []byte
	bindings  []providerSourceBinding
	fields    []string
	accepted  string
	inherited []providers.InheritedModelConversation
}

// ProviderReplacementReview contém apenas a definição portável e os consumidores afetados.
type ProviderReplacementReview struct {
	ProviderID             string   `json:"providerId"`
	ACPConversations       []string `json:"acpConversations,omitempty"`
	InheritedConversations []string `json:"inheritedConversations,omitempty"`
	Current                string   `json:"current"`
	Candidate              string   `json:"candidate"`
	Consumers              []string `json:"consumers"`
	Token                  string   `json:"token"`
}

func inheritedConversationLabels(rows []providers.InheritedModelConversation) []string {
	conversations := make([]acpConsumer, len(rows))
	for i, row := range rows {
		conversations[i] = acpConsumer{ConversationID: row.ID, Title: row.Title}
	}
	labels := conversationLabels(conversations)
	for i, row := range rows {
		labels[i] = fmt.Sprintf("%s (%s)", labels[i], row.Model)
	}
	return labels
}

func inspectProviderReplacement(ctx context.Context, tx *gorm.DB, id, revision, key string) (*providerReplacement, error) {
	snapshot, err := NewInventory(tx).installedSnapshot(ctx, id, revision)
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, errProviderReviewChanged
	}
	if err != nil {
		return nil, err
	}
	return inspectReplacementDefinition(ctx, tx, id, revision, key, declaredProviderDefinition(snapshot, key))
}

func inspectReplacementDefinition(ctx context.Context, tx *gorm.DB, id, revision, key string, raw []byte) (*providerReplacement, error) {
	owner, err := database.RequireUserID(ctx)
	if err != nil {
		return nil, err
	}
	slug, ok := strings.CutPrefix(key, "providers/")
	if !ok || slug == "" {
		return nil, ErrComponentUnavailable
	}
	local, err := database.NewProviderRepository(tx).GetBySlug(ctx, slug)
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, errProviderReviewChanged
	}
	if err != nil {
		return nil, err
	}
	before, after, fields := providers.ComparePackageDefinition(local, raw)
	if before != "" && before == after {
		return nil, errProviderReviewChanged
	}
	if before == "" || after == "" {
		return nil, ErrComponentUnavailable
	}
	bindings, err := providerSourceBindings(tx, owner, local.ID)
	if err != nil {
		return nil, err
	}
	origin, err := replacementSource(bindings, id, key, revision, after)
	if errors.Is(err, ErrProviderSourceIncompatible) {
		return nil, fmt.Errorf("%w: %s (%s)", errReplacementRequirements, origin.Name, origin.Origin)
	}
	if err != nil {
		return nil, err
	}
	byProvider, err := providers.InheritedModelConsumers(tx, local.UserID, []string{local.ID})
	inherited := byProvider[local.ID]
	if err != nil {
		return nil, err
	}
	if len(inherited) > 0 && slices.Contains(fields, "base_url") {
		return nil, providers.ErrInheritedModelEndpoint
	}
	return &providerReplacement{local: local, raw: raw, bindings: bindings, fields: fields, accepted: origin.AcceptedDefinition, inherited: inherited}, nil
}

func providerReplacementReview(ctx context.Context, tx *gorm.DB, id, digest, key string, refs map[string][]string, complete bool) (ProviderReplacementReview, *providerReplacement, error) {
	var review ProviderReplacementReview
	plan, err := inspectProviderReplacement(ctx, tx, id, digest, key)
	if err != nil {
		return review, nil, err
	}
	refs, err = replacementProfileRefs(tx, plan.local.UserID, "", refs, complete)
	if err != nil {
		return review, nil, err
	}
	return reviewReplacementPlan(tx, plan, id, digest, key, refs)
}

func replacementProfileRefs(tx *gorm.DB, owner, retiringInstallation string, refs map[string][]string, complete bool) (map[string][]string, error) {
	if !complete {
		return nil, ErrComponentUnavailable
	}
	indexed := make(map[string][]string, len(refs))
	for key, names := range refs {
		indexed[key] = slices.Clone(names)
	}
	complete, err := includePluginProfileProviderRefs(tx, owner, retiringInstallation, indexed, complete)
	if err != nil {
		return nil, err
	}
	if !complete {
		return nil, ErrComponentUnavailable
	}
	return indexed, nil
}

func reviewReplacementPlan(tx *gorm.DB, plan *providerReplacement, id, digest, key string, refs map[string][]string) (ProviderReplacementReview, *providerReplacement, error) {
	var review ProviderReplacementReview
	local := plan.local
	review.ProviderID = local.ID
	review.Consumers = append(slices.Clone(refs[local.ID]), refs[local.Slug]...)
	if local.IsDefault {
		review.Consumers = append(review.Consumers, refs[profiles.DefaultProviderSentinel]...)
	}
	// O índice de perfis identifica o uso, mas não certifica que outro
	// protocolo, destino ou catálogo continuará servindo os modelos do perfil.
	if len(review.Consumers) > 0 {
		for _, field := range plan.fields {
			switch field {
			case "name", "timeout", "stream_idle_timeout_seconds":
			default:
				return review, nil, fmt.Errorf("%w: %s", errReplacementRequirements, strings.Join(review.Consumers, ", "))
			}
		}
	}
	convs, err := acpConversationConsumers(tx, local.UserID, []string{local.ID})
	if err != nil {
		return review, nil, err
	}
	if len(convs[local.ID]) > 0 && local.APIFormat == "acp" && slices.Contains(plan.fields, "api_format") {
		return review, nil, fmt.Errorf("%w: %s", errReplacementRequirements, strings.Join(conversationLabels(convs[local.ID]), ", "))
	}
	review.ACPConversations = conversationLabels(convs[local.ID])
	review.InheritedConversations = inheritedConversationLabels(plan.inherited)
	for _, b := range plan.bindings {
		if b.ConsumerOnly {
			review.Consumers = append(review.Consumers, fmt.Sprintf("%s (%s)", b.Name, b.Origin))
		}
	}
	slices.Sort(review.Consumers)
	raw, err := providers.MarshalPackageDefinition(local)
	if err != nil {
		return review, nil, err
	}
	review.Current = string(raw)
	review.Candidate = string(plan.raw)
	data, err := json.Marshal([]any{local, id, digest, key, plan.accepted, plan.bindings, review.Consumers, plan.inherited, convs[local.ID]})
	if err != nil {
		return review, nil, err
	}
	review.Token = fmt.Sprintf("%x", sha256.Sum256(data))
	return review, plan, nil
}

func (i *Inventory) PreviewProviderReplacement(ctx context.Context, id, digest, key string) (review ProviderReplacementReview, err error) {
	err = i.withProviderConsumers(func(refs map[string][]string, complete bool) error {
		return i.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
			review, _, err = providerReplacementReview(ctx, tx, id, digest, key, refs, complete)
			return err
		})
	})
	return
}

func (i *Inventory) WithProviderReplacement(service *providers.Service) *Inventory {
	copy := *i
	copy.providerService = service
	return &copy
}

func (i *Inventory) ReplaceProvider(ctx context.Context, id, digest, key, token string, admit commandsecurity.Admission) error {
	if i.providerService == nil || token == "" || admit == nil {
		return ErrComponentUnavailable
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	return i.withProviderConsumers(func(refs map[string][]string, complete bool) error {
		var plan *providerReplacement
		err := i.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
			preview, current, err := providerReplacementReview(ctx, tx, id, digest, key, refs, complete)
			if err != nil {
				return err
			}
			if preview.Token != token {
				return errProviderReviewChanged
			}
			plan = current
			return nil
		})
		if err != nil {
			return err
		}
		committed, err := i.providerService.ReplacePackagedProvider(ctx, i.db, plan.local, plan.raw, admit, func(tx *gorm.DB) error {
			review, _, err := providerReplacementReview(ctx, tx, id, digest, key, refs, complete)
			if err != nil {
				return err
			}
			if review.Token != token {
				return errProviderReviewChanged
			}
			return recordProviderReplacement(tx, id, key, plan.local.ID, digest)
		})
		if committed && err != nil {
			return errors.Join(ErrProviderSyncPending, err)
		}
		return err
	})
}

// PreviewUpdateReplacements usa os mesmos requisitos dos detalhes da instalação,
// mas compara o cadastro com os bytes da revisão candidata.
func (i *Inventory) PreviewUpdateReplacements(ctx context.Context, id, previous string, snap *pluginpackage.LocalSnapshot, components []Component) (map[string]ProviderReplacementReview, error) {
	if previous == "" || previous == snap.Digest || i.providerService == nil {
		return nil, nil
	}
	var candidates []int
	for index, c := range components {
		if c.Active && c.Kind == "provider" && (c.Reason == "providerLocalChanged" || c.Reason == "providerBothChanged" || c.Reason == "providerPackageChanged") {
			candidates = append(candidates, index)
		}
	}
	if len(candidates) == 0 {
		return nil, nil
	}
	reviews := map[string]ProviderReplacementReview{}
	err := i.withProviderConsumers(func(refs map[string][]string, complete bool) error {
		return i.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
			owner, err := database.RequireUserID(ctx)
			if err != nil {
				return err
			}
			indexed, err := replacementProfileRefs(tx, owner, id, refs, complete)
			if errors.Is(err, ErrComponentUnavailable) {
				return nil
			}
			if err != nil {
				return err
			}
			for _, index := range candidates {
				c := &components[index]
				key, raw := c.Key, snap.Files[c.Entry]
				review, _, err := updateReplacementReview(ctx, tx, id, previous, snap.Digest, key, raw, indexed)
				if errors.Is(err, errReplacementRequirements) {
					c.ReplacementBlocker = strings.TrimPrefix(err.Error(), errReplacementRequirements.Error()+": ")
					continue
				}
				if errors.Is(err, errProviderReviewChanged) || errors.Is(err, ErrComponentUnavailable) || errors.Is(err, providers.ErrInheritedModelEndpoint) {
					continue
				}
				if err != nil {
					return err
				}
				reviews[key] = review
			}
			return nil
		})
	})
	return reviews, err
}

func updateReplacementReview(ctx context.Context, tx *gorm.DB, id, previous, digest, key string, raw []byte, refs map[string][]string) (ProviderReplacementReview, *providerReplacement, error) {
	plan, err := inspectReplacementDefinition(ctx, tx, id, previous, key, raw)
	if err != nil {
		return ProviderReplacementReview{}, nil, err
	}
	return reviewReplacementPlan(tx, plan, id, digest, key, refs)
}

func (i *Inventory) commitSelectedProviders(ctx context.Context, bindings *InstallationBindings, previous string, snap *pluginpackage.LocalSnapshot, admit commandsecurity.Admission, commit func(func(*gorm.DB) error) error) error {
	if i.providerService == nil || bindings.installationID == "" || previous == "" {
		return ErrComponentUnavailable
	}
	keys := slices.Sorted(maps.Keys(bindings.SelectedProviders))
	raw := map[string][]byte{}
	for _, c := range DiscoverComponents(snap) {
		if c.Kind == "provider" && c.Reason == "" {
			raw[c.Key] = snap.Files[c.Entry]
		}
	}
	return i.withProviderConsumers(func(refs map[string][]string, complete bool) error {
		owner, err := database.RequireUserID(ctx)
		if err != nil {
			return err
		}
		check := func(tx *gorm.DB, key string, indexed map[string][]string) (*providerReplacement, error) {
			review, plan, err := updateReplacementReview(ctx, tx, bindings.installationID, previous, snap.Digest, key, raw[key], indexed)
			if err != nil {
				return nil, err
			}
			if review.Token != bindings.SelectedProviders[key] {
				return nil, errProviderReviewChanged
			}
			return plan, nil
		}
		var items []providers.PackageReplacement
		if err := i.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
			indexed, err := replacementProfileRefs(tx, owner, bindings.installationID, refs, complete)
			if err != nil {
				return err
			}
			for _, key := range keys {
				plan, err := check(tx, key, indexed)
				if err != nil {
					return err
				}
				items = append(items, providers.PackageReplacement{Current: plan.local, Definition: plan.raw})
			}
			return nil
		}); err != nil {
			return err
		}
		committed, err := i.providerService.WithPackageReplacements(ctx, items, admit, func(save func(*gorm.DB) error) error {
			return commit(func(tx *gorm.DB) error {
				indexed, err := replacementProfileRefs(tx, owner, bindings.installationID, refs, complete)
				if err != nil {
					return err
				}
				for _, key := range keys {
					if _, err := check(tx, key, indexed); err != nil {
						return err
					}
				}
				for index, key := range keys {
					if err := recordProviderReplacement(tx, bindings.installationID, key, items[index].Current.ID, snap.Digest); err != nil {
						return err
					}
				}
				return save(tx)
			})
		})
		if committed && err != nil {
			return errors.Join(ErrProviderSyncPending, err)
		}
		return err
	})
}

func recordProviderReplacement(tx *gorm.DB, id, key, providerID, digest string) error {
	return tx.Model(&database.PluginProviderBinding{}).Where("installation_id=? AND component_key=? AND provider_id=? AND consumer_only=0", id, key, providerID).Update("digest", digest).Error
}
