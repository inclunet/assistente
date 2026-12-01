package plugins

import (
	"context"

	"errors"
	"slices"
	"strings"
	"time"

	"assistente/internal/commandsecurity"
	"assistente/internal/database"
	"assistente/internal/pluginpackage"
	"assistente/internal/providers"
	"github.com/google/uuid"
	"gorm.io/gorm"
)

var ErrProviderSlugTaken = errors.New("PLUGIN_PROVIDER_SLUG_TAKEN")
var ErrProviderSyncPending = errors.New("PLUGIN_PROVIDER_SYNC_PENDING")

func (i *Inventory) WithProviderRefresh(refresh func(context.Context, string, commandsecurity.Admission) error) *Inventory {
	copy := *i
	copy.refreshProvider = refresh
	return &copy
}

// SyncSavedProvider publica o cadastro atual da conta mesmo que o pacote já
// tenha retirado a definição. O serviço nativo relê o banco sob seu lock.
func (i *Inventory) SyncSavedProvider(ctx context.Context, providerID string, admit commandsecurity.Admission) error {
	if _, err := database.RequireUserID(ctx); err != nil {
		return err
	}
	if admit == nil || i.refreshProvider == nil {
		return ErrComponentUnavailable
	}
	err := i.refreshProvider(ctx, providerID, admit)
	// O cadastro foi removido da conta antes da recuperação. Já não há o que publicar.
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return admit.Check()
	}
	return err
}

// RegisterProvider só registra o recurso da revisão conferida na conta atual.
func (i *Inventory) RegisterProvider(ctx context.Context, id, digest, key string, admit commandsecurity.Admission) error {
	return i.registerProvider(ctx, id, digest, key, "", admit)
}

// ReuseProvider binds a reviewed existing registration without acquiring ownership.
func (i *Inventory) ReuseProvider(ctx context.Context, id, digest, key, revision string, admit commandsecurity.Admission) error {
	if revision == "" {
		return ErrInstallationChanged
	}
	return i.registerProvider(ctx, id, digest, key, revision, admit)
}

func (i *Inventory) registerProvider(ctx context.Context, id, digest, key, revision string, admit commandsecurity.Admission) error {
	owner, err := database.RequireUserID(ctx)
	if err != nil {
		return err
	}
	if admit == nil || i.refreshProvider == nil {
		return ErrComponentUnavailable
	}
	snap, err := i.installedSnapshot(ctx, id, digest)
	if err != nil {
		return err
	}
	var entry string
	for _, c := range DiscoverComponents(snap) {
		if c.Key == key && c.Kind == "provider" && c.Reason == "" {
			entry = c.Entry
			break
		}
	}
	if entry == "" {
		return ErrComponentUnavailable
	}
	p, err := providers.ReadPackageDefinition(snap.Files[entry], strings.TrimPrefix(key, "providers/"))
	if err != nil {
		return err
	}
	publish, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	var providerID string
	err = database.WithSQLiteAdmittedCommit(publish, i.db, "plugins.provider.register", func(tx *gorm.DB) error {
		var installed database.PluginInstallation
		if err := tx.Where("id=? AND user_id=? AND digest=? AND disabled=?", id, owner, digest, false).Take(&installed).Error; err != nil {
			return err
		}
		repo := database.NewProviderRepository(tx)
		local, err := repo.GetBySlug(ctx, p.Slug)
		if err == nil {
			if revision != "" {
				token, err := providerReviewToken(local)
				if err != nil {
					return err
				}
				if token != revision || !providers.MatchesPackageDefinition(local, snap.Files[entry]) {
					return ErrInstallationChanged
				}
				var binding database.PluginProviderBinding
				err = tx.Where("installation_id=? AND component_key=?", id, key).Take(&binding).Error
				if err == nil {
					if !binding.ConsumerOnly || binding.ProviderID != local.ID {
						return ErrInstallationChanged
					}
					return tx.Model(&binding).Update("digest", digest).Error
				}
				if !errors.Is(err, gorm.ErrRecordNotFound) {
					return err
				}
				return tx.Create(&database.PluginProviderBinding{InstallationID: id, ComponentKey: key, Digest: digest, ProviderID: local.ID, ConsumerOnly: true}).Error
			}
			var receipt database.PluginProviderBinding
			if err := tx.Where("installation_id=? AND component_key=? AND provider_id=?", id, key, local.ID).Take(&receipt).Error; err != nil {
				if errors.Is(err, gorm.ErrRecordNotFound) {
					return ErrProviderSlugTaken
				}
				return err
			}
			if receipt.ConsumerOnly {
				return ErrInstallationChanged
			}
			providerID = local.ID
			return nil
		}
		if !errors.Is(err, gorm.ErrRecordNotFound) {
			return err
		}
		if revision != "" {
			return ErrInstallationChanged
		}
		if err := tx.Where("installation_id=? AND component_key=? AND NOT EXISTS (SELECT 1 FROM llm_providers WHERE id=plugin_provider_bindings.provider_id)", id, key).Delete(&database.PluginProviderBinding{}).Error; err != nil {
			return err
		}
		fresh, err := uuid.NewV7()
		if err != nil {
			return err
		}
		providerID = fresh.String()
		if err := providers.InsertPackageDefinition(ctx, tx, *p, providerID); err != nil {
			return err
		}
		return tx.Create(&database.PluginProviderBinding{InstallationID: id, ComponentKey: key, Digest: digest, ProviderID: providerID}).Error
	}, admit)
	if err != nil {
		return err
	}
	if revision != "" {
		return nil
	}
	if err := i.refreshProvider(ctx, providerID, admit); err != nil {
		return errors.Join(ErrProviderSyncPending, err)
	}
	return nil
}

// updateProviderConsumers conserva somente o uso já confirmado da mesma definição
// na mesma conta. O vínculo de origem tem ciclo de vida próprio.
func updateProviderConsumers(tx *gorm.DB, previous, next string, links []reviewedProviderBinding, required map[string]string) error {
	for _, link := range links {
		if !link.ConsumerOnly {
			continue
		}
		slug := strings.TrimPrefix(link.ComponentKey, "providers/")
		if link.retained(previous, required[slug]) {
			if err := tx.Model(&link.PluginProviderBinding).Update("digest", next).Error; err != nil {
				return err
			}
			continue
		}
		if err := tx.Delete(&link.PluginProviderBinding).Error; err != nil {
			return err
		}
	}
	return nil
}

// DescribeExistingProviders compares the portable definitions without modifying local registrations.
func (i *Inventory) DescribeExistingProviders(ctx context.Context, components []Component, snapshot *pluginpackage.LocalSnapshot, installation string) error {
	return i.describeExistingProviders(ctx, components, snapshot, installation, nil)
}

func (i *Inventory) describeExistingProviders(ctx context.Context, components []Component, snapshot *pluginpackage.LocalSnapshot, installation string, retained map[string]bool) error {
	owner, err := database.RequireUserID(ctx)
	if err != nil {
		return err
	}
	indices := make(map[string]int)
	var slugs []string
	for n, c := range components {
		if c.Kind == "provider" && c.Reason == "" {
			indices[c.Slug] = n
			slugs = append(slugs, c.Slug)
		}
	}
	if len(slugs) == 0 {
		return nil
	}
	var rows []struct {
		database.LLMProvider
		ComponentKey       string
		ConsumerOnly       bool
		BindingDigest      string
		AcceptedDefinition string
		HasPackageSource   bool
	}
	err = i.db.WithContext(ctx).Model(&database.LLMProvider{}).
		Select("llm_providers.*, coalesce(b.component_key, '') as component_key, coalesce(b.consumer_only,0) as consumer_only, coalesce(b.digest,'') as binding_digest, EXISTS (SELECT 1 FROM plugin_provider_bindings src JOIN plugin_installations p ON p.id=src.installation_id WHERE src.provider_id=llm_providers.id AND p.user_id=llm_providers.user_id AND p.disabled=0 AND src.consumer_only=0) AS has_package_source, CASE WHEN json_valid(r.provider_requirements) THEN json_extract(r.provider_requirements, '$.' || llm_providers.slug) END AS accepted_definition").
		Joins("LEFT JOIN plugin_provider_bindings b ON b.provider_id=llm_providers.id AND b.installation_id=?", installation).
		Joins("LEFT JOIN plugin_revisions r ON r.installation_id=b.installation_id AND r.digest=b.digest").
		Where("llm_providers.user_id=? AND llm_providers.slug IN ?", owner, slugs).Scan(&rows).Error
	if err != nil {
		return err
	}
	var boundIDs []string
	for _, row := range rows {
		if row.ComponentKey != "" && !row.ConsumerOnly {
			boundIDs = append(boundIDs, row.ID)
		}
	}
	conversations, err := acpConversationConsumers(i.db.WithContext(ctx), owner, boundIDs)
	if err != nil {
		return err
	}
	inherited, err := providers.InheritedModelConsumers(i.db.WithContext(ctx), owner, boundIDs)
	if err != nil {
		return err
	}
	for _, row := range rows {
		c := &components[indices[row.Slug]]
		c.ACPConversations = conversationLabels(conversations[row.ID])
		c.InheritedConversations = inheritedConversationLabels(inherited[row.ID])
		bound := row.ComponentKey == c.Key
		local, candidate, fields := providers.ComparePackageDefinition(&row.LLMProvider, snapshot.Files[c.Entry])
		comparable := local != "" && candidate != ""
		equivalent := comparable && local == candidate
		c.ProviderChangedFields = fields
		if bound && !equivalent {
			c.Active = !row.ConsumerOnly
			c.Reason = "providerDefinitionChanged"
			if !row.ConsumerOnly && comparable && slices.Contains(fields, "base_url") && len(inherited[row.ID]) > 0 {
				c.Reason = "providerInheritedModelEndpoint"
				continue
			}
			if !row.ConsumerOnly && row.APIFormat == "acp" && slices.Contains(fields, "api_format") && len(c.ACPConversations) > 0 {
				c.Reason = "providerACPSessionRequired"
				continue
			}
			if row.AcceptedDefinition != "" && comparable {
				switch row.AcceptedDefinition {
				case local:
					c.Reason = "providerPackageChanged"
				case candidate:
					c.Reason = "providerLocalChanged"
				default:
					c.Reason = "providerBothChanged"
				}
			}
		} else if bound && !row.ConsumerOnly {
			c.Active = true
		} else if equivalent {
			if bound && row.ConsumerOnly && (row.BindingDigest == snapshot.Digest || retained[row.Slug]) {
				c.Reason = "providerInUse"
				c.CanTransferProvider = row.HasPackageSource
			} else {
				c.Reason = "providerAlreadyAvailable"
				c.ProviderRevision, err = providerReviewToken(&row.LLMProvider)
				if err != nil {
					return err
				}
			}
		} else {
			c.Reason = "providerSlugTaken"
		}
	}
	return nil
}

func (i *Inventory) WithProviderRemoval(remove func(func() ([]string, error)) error) *Inventory {
	copy := *i
	copy.removeProviders = remove
	return &copy
}
