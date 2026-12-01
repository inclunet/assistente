package plugins

import (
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
	owner, err := database.RequireUserID(ctx)
	if err != nil {
		return nil, err
	}
	slug, ok := strings.CutPrefix(key, "providers/")
	if !ok || slug == "" {
		return nil, ErrComponentUnavailable
	}
	snapshot, err := NewInventory(tx).installedSnapshot(ctx, id, revision)
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, errProviderReviewChanged
	}
	if err != nil {
		return nil, err
	}
	raw := declaredProviderDefinition(snapshot, key)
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
	local := plan.local
	refs = maps.Clone(refs)
	complete, err = includePluginProfileProviderRefs(tx, local.UserID, "", refs, complete)
	if err != nil {
		return review, nil, err
	}
	if !complete {
		return review, nil, ErrComponentUnavailable
	}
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
			return tx.Model(&database.PluginProviderBinding{}).Where("installation_id=? AND component_key=? AND provider_id=? AND consumer_only=0", id, key, plan.local.ID).Update("digest", digest).Error
		})
		if committed && err != nil {
			return errors.Join(ErrProviderSyncPending, err)
		}
		return err
	})
}
