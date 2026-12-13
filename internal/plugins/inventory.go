package plugins

import (
	"assistente/internal/mcp"
	"assistente/internal/oauthflow"
	"context"
	"encoding/json"
	"errors"
	"maps"
	"slices"
	"strings"
	"sync"
	"time"

	"assistente/internal/authorization"
	"assistente/internal/commandsecurity"
	"assistente/internal/credentials"
	"assistente/internal/database"
	"assistente/internal/pluginpackage"
	"assistente/internal/portability"
	"assistente/internal/profiles"
	"assistente/internal/providers"
	"assistente/internal/skills"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

var ErrMCPSyncPending = errors.New("PLUGIN_MCP_SYNC_PENDING")

var ErrPackageChanged = errors.New("o pacote mudou desde a prévia")
var ErrInstallationChanged = errors.New("a instalação mudou desde a prévia")

type Inventory struct {
	repositoryRead          func(context.Context, string) (string, error)
	builderProjectDirectory func() string
	oauthBookings           *sync.Map
	providerService         *providers.Service
	vault                   *credentials.Manager
	authorizeReplacement    func(context.Context, mcp.ServerConfig, oauthflow.Record) (oauthflow.Record, error)
	projectOAuth            func(context.Context, database.MCPServer) (portability.MCPServerExport, error)
	chooseOAuthRemoval      func(context.Context, []string) (string, error)
	chooseMCPData           func(context.Context, []string) (string, error)

	removeProviders    func(func() ([]string, error)) error
	refreshProvider    func(context.Context, string, commandsecurity.Admission) error
	refreshJob         func(context.Context, string, commandsecurity.Admission) error
	providerConsumers  func(func(map[string][]string, bool) error) error
	indexToolConsumers profiles.ConsumerIndexer
	toolConsumers      func(profiles.ConsumerIndexer, func(map[string][]string, bool) error) error
	profileLinkReview  func(func(profiles.PortableDefinitions, error) error) error
	profileDefinitions func() (profiles.PortableDefinitions, error)
	skillLinkReview    func(func(skills.PortableDefinitions, error) error) error
	builderSkillFiles  func([]string, int) (map[string][]byte, error)
	skillDefinitions   func() (skills.PortableDefinitions, error)
	listCreated        func(context.Context, *database.TaskList, commandsecurity.Admission)
	watchRemote        func(context.Context) (context.Context, func(), error)
	queries            *repositoryQueries
	remote             RemoteClient
	db                 *gorm.DB
	syncMCP            func(context.Context) error
	syncAccountMCP     func(context.Context, string) error
}

func NewInventory(db *gorm.DB) *Inventory {
	return &Inventory{db: db, queries: &repositoryQueries{}, oauthBookings: &sync.Map{}}
}

func (i *Inventory) WithToolConsumers(index profiles.ConsumerIndexer, snapshot func(profiles.ConsumerIndexer, func(map[string][]string, bool) error) error) *Inventory {
	copy := *i
	copy.indexToolConsumers = index
	copy.toolConsumers = snapshot
	return &copy
}

func (i *Inventory) WithOAuthProjection(vault *credentials.Manager, project func(context.Context, database.MCPServer) (portability.MCPServerExport, error), choose func(context.Context, []string) (string, error)) *Inventory {
	copy := *i
	copy.projectOAuth = project
	copy.chooseOAuthRemoval = choose
	copy.vault = vault
	return &copy
}

func (i *Inventory) WithMCPReplacementLogin(login func(context.Context, mcp.ServerConfig, oauthflow.Record) (oauthflow.Record, error)) *Inventory {
	copy := *i
	copy.authorizeReplacement = login
	return &copy
}

func (i *Inventory) WithMCPSync(sync func(context.Context) error) *Inventory {
	copy := *i
	copy.syncMCP = sync
	return &copy
}
func (i *Inventory) WithMCPAccountSync(sync func(context.Context, string) error) *Inventory {
	copy := *i
	copy.syncAccountMCP = sync
	return &copy
}
func (i *Inventory) RecoverMCP(ctx context.Context, admit commandsecurity.Admission) error {
	if i.syncAccountMCP == nil {
		return i.SyncMCP(ctx, admit)
	}
	return i.syncMCPData(ctx, admit, func(ctx context.Context) error { return i.syncAccountMCP(ctx, "") })
}
func (i *Inventory) SyncMCP(ctx context.Context, admit commandsecurity.Admission) error {
	return i.syncMCPData(ctx, admit, i.syncMCP)
}
func (i *Inventory) syncMCPData(ctx context.Context, admit commandsecurity.Admission, sync func(context.Context) error) error {
	if err := admit.Check(); err != nil {
		return errors.Join(ErrMCPSyncPending, err)
	}
	owner, err := database.RequireUserID(ctx)
	if err != nil {
		return err
	}
	// Only retire volumes already pending before this runtime reload. A later
	// commit may still have a process writing to its directory.
	pending, err := i.pendingMCPData(ctx, owner)
	if err != nil {
		return errors.Join(ErrMCPSyncPending, err)
	}
	if len(pending) > 0 && sync == nil {
		return ErrMCPSyncPending
	}
	if sync != nil {
		if err := sync(ctx); err != nil {
			return errors.Join(ErrMCPSyncPending, err)
		}
	}
	if err := i.purgeRemovedMCPData(ctx, owner, pending); err != nil {
		return errors.Join(ErrMCPSyncPending, err)
	}
	return nil
}

func (i *Inventory) List(ctx context.Context) ([]database.PluginInstallation, error) {
	owner, err := database.RequireUserID(ctx)
	if err != nil {
		return nil, err
	}
	var rows []database.PluginInstallation
	err = i.db.WithContext(ctx).Where("user_id = ?", owner).Order("name, origin").Find(&rows).Error
	return rows, err
}

// InstallLocal binds publication to both the inspected revision and the
// previously installed digest. The complete captured revision and its pointer
// commit together. Repeating an already published installation is idempotent.
func (i *Inventory) InstallLocal(ctx context.Context, reviewedOrigin, reviewedDigest, previousDigest string) (database.PluginInstallation, error) {
	return i.InstallReviewed(ctx, reviewedOrigin, reviewedDigest, previousDigest, nil, func(_ *gorm.DB, publish func() error) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		return publish()
	})
}

func (i *Inventory) InstallReviewed(ctx context.Context, reviewedOrigin, reviewedDigest, previousDigest string, reviewed *InstallationBindings, admit commandsecurity.Admission) (database.PluginInstallation, error) {
	return i.InstallSource(ctx, reviewedOrigin, reviewedDigest, previousDigest, reviewed, admit, func() (*pluginpackage.LocalSnapshot, error) { return pluginpackage.InspectLocal(reviewedOrigin) })
}

// InstallationBindings records the relationships presented before updating a package.
type InstallationBindings struct {
	// ActivationWorkspace registra a opção de usar os agentes e hooks da revisão apresentada.
	// Uma escolha sem workspace permite ativar apenas agentes.
	ActivationWorkspace    *string
	PreviousHookGeneration uint64
	// SelectedProviders contém somente escolhas explícitas da prévia consumida.
	SelectedProviders map[string]string
	Jobs              *ReviewedJobs
	installationID    string
	Servers           []BoundMCPServer
	Providers         []reviewedProviderBinding
}

type reviewedProviderBinding struct {
	database.PluginProviderBinding
	LocalDefinition    string `gorm:"-"`
	AcceptedDefinition string `gorm:"->"`
}

func (b reviewedProviderBinding) retained(previous, candidate string) bool {
	return b.ConsumerOnly && b.Digest == previous && candidate != "" && b.LocalDefinition == candidate && b.AcceptedDefinition == candidate
}

func providerBindings(ctx context.Context, tx *gorm.DB, owner, id, digest string) ([]reviewedProviderBinding, error) {
	var rows []reviewedProviderBinding
	err := tx.Table("plugin_provider_bindings AS b").
		Select("b.*, CASE WHEN b.consumer_only AND json_valid(r.provider_requirements) THEN json_extract(r.provider_requirements, '$.' || s.slug) END AS accepted_definition").
		Joins("JOIN plugin_installations AS p ON p.id=b.installation_id").
		Joins("LEFT JOIN llm_providers AS s ON s.id=b.provider_id AND s.user_id=p.user_id").
		Joins("LEFT JOIN plugin_revisions AS r ON r.installation_id=b.installation_id AND r.digest=b.digest").
		Where("p.user_id=? AND p.id=? AND p.digest=?", owner, id, digest).
		Order("b.component_key").Find(&rows).Error
	if err != nil {
		return nil, err
	}
	repo := database.NewProviderRepository(tx)
	for n := range rows {
		row := &rows[n]
		if !row.ConsumerOnly {
			continue
		}
		local, err := repo.GetLLMProvider(ctx, row.ProviderID)
		if errors.Is(err, gorm.ErrRecordNotFound) {
			continue
		}
		if err != nil {
			return nil, err
		}
		row.LocalDefinition, _ = providers.NativeDefinitionDigest(local)
	}
	return rows, nil
}

func (i *Inventory) PreviewUpdateBindings(ctx context.Context, id, digest string) (InstallationBindings, error) {
	owner, err := database.RequireUserID(ctx)
	if err != nil {
		return InstallationBindings{}, err
	}
	var review InstallationBindings
	err = i.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		review.Servers, err = boundMCPServers(ctx, tx, owner, id, digest)
		if err != nil {
			return err
		}
		review.Providers, err = providerBindings(ctx, tx, owner, id, digest)
		return err
	})
	return review, err
}

// PreviewProviderDependencies projeta os vínculos e os perfis na mesma leitura
// usada para a revalidação da instalação.
func (i *Inventory) PreviewProviderDependencies(ctx context.Context, id, previous string, snap *pluginpackage.LocalSnapshot, components []Component) (InstallationBindings, error) {
	var bindings InstallationBindings
	local, err := i.localProfilesForPreview(components)
	if err != nil {
		return bindings, err
	}
	err = i.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		reader := *i
		reader.db = tx
		retained := map[string]bool{}
		if id != "" && previous != snap.Digest {
			var err error
			bindings, err = reader.PreviewUpdateBindings(ctx, id, previous)
			if err != nil {
				return err
			}
			bindings.installationID = id
			required := packageProviderRequirements(snap, components)
			for _, link := range bindings.Providers {
				slug := strings.TrimPrefix(link.ComponentKey, "providers/")
				if link.retained(previous, required[slug]) {
					retained[slug] = true
				}
			}
		}
		if err := reader.describeExistingProviders(ctx, components, snap, id, retained); err != nil {
			return err
		}
		return reader.describeProfileDependencies(ctx, components, snap, id, retained, local)
	})
	return bindings, err
}

func (i *Inventory) InstallSource(ctx context.Context, reviewedOrigin, reviewedDigest, previousDigest string, reviewed *InstallationBindings, admit commandsecurity.Admission, inspect func() (*pluginpackage.LocalSnapshot, error)) (database.PluginInstallation, error) {
	owner, err := database.RequireUserID(ctx)
	if err != nil {
		return database.PluginInstallation{}, err
	}
	snapshot, err := inspect()
	if err != nil {
		return database.PluginInstallation{}, err
	}
	if snapshot.Origin != reviewedOrigin || snapshot.Digest != reviewedDigest {
		return database.PluginInstallation{}, ErrPackageChanged
	}
	files, err := json.Marshal(snapshot.Files)
	if err != nil {
		return database.PluginInstallation{}, err
	}
	providerRequirements := packageProviderRequirements(snapshot, nativeComponents(snapshot))
	requirements, err := json.Marshal(providerRequirements)
	if err != nil {
		return database.PluginInstallation{}, err
	}
	var installed database.PluginInstallation
	if admit == nil {
		return database.PluginInstallation{}, database.ErrUserScopeRequired
	}
	var revokedJobs []string
	mcpChanged := false
	var oauthPlan oauthRemovalPlan
	if previousDigest != "" && snapshot.Digest != previousDigest {
		var previous database.PluginInstallation
		if err := i.db.WithContext(ctx).Where("user_id=? AND name=? AND origin=? AND digest=?", owner, snapshot.Manifest.Name, snapshot.Origin, previousDigest).Take(&previous).Error; err == nil {
			oauthPlan, err = i.reviewOAuthRemoval(ctx, owner, previous.ID, "")
			if err != nil {
				return database.PluginInstallation{}, err
			}
		} else if !errors.Is(err, gorm.ErrRecordNotFound) {
			return database.PluginInstallation{}, err
		}
	}
	publishCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	install := func(tx *gorm.DB, deleteGrants, apply func(*gorm.DB) error) error {
		if snapshot.DiscoveryRepositoryID != "" {
			var repo database.PluginRepository
			if err := tx.Select("id").Where("user_id=? AND id=? AND revision=?", owner, snapshot.DiscoveryRepositoryID, snapshot.DiscoveryRepositoryRevision).Take(&repo).Error; err != nil {
				return err
			}
		}
		installed = database.PluginInstallation{}
		identity := database.PluginInstallation{UserID: owner, Name: snapshot.Manifest.Name, Origin: snapshot.Origin}
		lookup := tx.Where(&identity).First(&installed).Error
		switch {
		case errors.Is(lookup, gorm.ErrRecordNotFound):
			if previousDigest != "" {
				return ErrInstallationChanged
			}
			installed = identity
			installed.DiscoveryRepositoryID = snapshot.DiscoveryRepositoryID
			installed.Digest = snapshot.Digest
			installed.Version = snapshot.Manifest.Version
			installed.Description = snapshot.Manifest.Description
			if err := tx.Create(&installed).Error; err != nil {
				return err
			}
		case lookup != nil:
			return lookup
		case installed.Digest == snapshot.Digest:
			if reviewed != nil && reviewed.ActivationWorkspace != nil {
				return ErrInstallationChanged
			}
			if apply != nil {
				return errProviderReviewChanged
			}
			return nil
		case installed.Digest != previousDigest:
			return ErrInstallationChanged
		default:
			if reviewed != nil && reviewed.ActivationWorkspace != nil && (installed.ID != reviewed.installationID || installed.HookGeneration != reviewed.PreviousHookGeneration) {
				return ErrInstallationChanged
			}
			actual, err := boundMCPServers(publishCtx, tx, owner, installed.ID, previousDigest)
			if err != nil {
				return err
			}
			links, err := providerBindings(publishCtx, tx, owner, installed.ID, previousDigest)
			if err != nil {
				return err
			}
			if reviewed == nil {
				reviewed = &InstallationBindings{}
			}
			if !slices.Equal(actual, reviewed.Servers) || !slices.Equal(links, reviewed.Providers) {
				return ErrInstallationChanged
			}
			if apply != nil {
				if installed.ID != reviewed.installationID {
					return errProviderReviewChanged
				}
				if err := apply(tx); err != nil {
					return err
				}
			}
			var keep map[string]retainedJob
			if reviewed.Jobs != nil {
				if installed.Disabled {
					return ErrInstallationChanged
				}
				keep, err = reviewJobContinuity(ctx, tx, owner, installed.ID, previousDigest, snapshot, reviewed)
				if err != nil {
					return err
				}
				if !maps.Equal(keep, reviewed.Jobs.retained) {
					return ErrInstallationChanged
				}
			}
			update := tx.Model(&installed).Where("user_id = ? AND digest = ?", owner, previousDigest).Updates(map[string]any{"digest": snapshot.Digest, "version": snapshot.Manifest.Version, "description": snapshot.Manifest.Description, "hook_generation": installed.HookGeneration + 1})
			if update.Error != nil {
				return update.Error
			}
			if update.RowsAffected != 1 {
				return ErrInstallationChanged
			}
			if err := authorization.DeleteInstallationHookRules(tx, owner, installed.ID); err != nil {
				return err
			}
			var count int64
			if err := tx.Model(&database.PluginMCPBinding{}).Where("installation_id=?", installed.ID).Count(&count).Error; err != nil {
				return err
			}
			if reviewed.Jobs != nil {
				for key, kept := range keep {
					jobID := kept.id
					if kept.legacyDefinition != "" {
						binding := database.PluginJobBinding{InstallationID: installed.ID, ComponentKey: key, Digest: snapshot.Digest, JobID: jobID, RequestedDefinition: kept.legacyDefinition, SavedDefinition: kept.legacyDefinition}
						if err := tx.Create(&binding).Error; err != nil {
							return err
						}
					} else if err := tx.Model(&database.PluginJobBinding{}).Where("installation_id=? AND component_key=? AND digest=? AND job_id=?", installed.ID, key, previousDigest, jobID).Update("digest", snapshot.Digest).Error; err != nil {
						return err
					}
					var live database.Job
					err := tx.Select("id", "slug").Where("id=? AND user_id=? AND plugin_installation_id=? AND plugin_digest=?", jobID, owner, installed.ID, previousDigest).Take(&live).Error
					if errors.Is(err, gorm.ErrRecordNotFound) {
						continue
					}
					if err != nil {
						return err
					}
					if err := tx.Model(&live).Updates(map[string]any{"plugin_digest": snapshot.Digest, "plugin_refresh_generation": gorm.Expr("plugin_refresh_generation + 1"), "plugin_refresh_pending": true}).Error; err != nil {
						return err
					}
					revokedJobs = append(revokedJobs, live.Slug)
				}
			}
			revoked, err := revokeJobs(tx, owner, installed.ID, snapshot.Digest)
			if err != nil {
				return err
			}
			revokedJobs = append(revokedJobs, revoked...)
			mcpChanged = count > 0
			if err := oauthPlan.apply(publishCtx, tx, owner, installed.ID, "", deleteGrants); err != nil {
				return err
			}
			if err := removeMCPBindings(publishCtx, tx, installed.ID, "", false); err != nil {
				return err
			}
			if err := updateProviderConsumers(tx, previousDigest, snapshot.Digest, links, providerRequirements); err != nil {
				return err
			}
			if err := tx.Where("installation_id=?", installed.ID).Delete(&database.PluginTemplateBinding{}).Error; err != nil {
				return err
			}
			if err := tx.Where("installation_id=?", installed.ID).Delete(&database.PluginProfileActivation{}).Error; err != nil {
				return err
			}
			if err := tx.Where("origin=? AND source=?", "plugin", installed.ID).Delete(&database.ContextRule{}).Error; err != nil {
				return err
			}
			if err := tx.Where("installation_id = ?", installed.ID).Delete(&database.PluginSkillActivation{}).Error; err != nil {
				return err
			}
			if err := tx.Where("installation_id = ?", installed.ID).Delete(&database.PluginAgentActivation{}).Error; err != nil {
				return err
			}
		}
		if reviewed != nil && reviewed.ActivationWorkspace != nil {
			if installed.Disabled {
				return ErrInstallationDisabled
			}
			for _, component := range DiscoverComponents(snapshot) {
				if component.Reason != "" {
					continue
				}
				switch component.Kind {
				case "agent":
					grant, err := newAgentGrant(installed.ID, snapshot.Digest, component)
					if err != nil {
						return err
					}
					if err := tx.Create(&grant).Error; err != nil {
						return err
					}
				case "hook":
					if component.HookScript == "" {
						continue
					}
					hook := authorization.PluginHook{Origin: installed.Origin, Name: installed.Name, InstallationID: installed.ID, Digest: snapshot.Digest, Generation: installed.HookGeneration, Component: component.Key}
					if err := authorization.RememberPluginHookInTransaction(tx, owner, hook, authorization.ScopeWorkspace, *reviewed.ActivationWorkspace, "allow"); err != nil {
						return err
					}
				}
			}
		}
		if reviewed != nil && reviewed.Jobs != nil && reviewed.Jobs.choice != nil && !installed.Disabled {
			slugs, err := i.installReviewedJobs(ctx, tx, owner, installed.ID, snapshot, reviewed.Jobs)
			if err != nil {
				return err
			}
			revokedJobs = append(revokedJobs, slugs...)
		}
		revision := database.PluginRevision{InstallationID: installed.ID, Digest: snapshot.Digest, Files: files, ProviderRequirements: requirements}
		return tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&revision).Error

	}
	commit := func(apply func(*gorm.DB) error) error {
		return i.commitWithOAuthRemoval(publishCtx, "plugins.install", oauthPlan, admit, func(tx *gorm.DB, deleteGrants func(*gorm.DB) error) error {
			return install(tx, deleteGrants, apply)
		})
	}
	if reviewed == nil || len(reviewed.SelectedProviders) == 0 {
		err = commit(nil)
	} else {
		err = i.commitSelectedProviders(publishCtx, reviewed, previousDigest, snapshot, admit, commit)
	}
	if err != nil && !errors.Is(err, ErrProviderSyncPending) {
		return database.PluginInstallation{}, err
	}
	return installed, errors.Join(err, i.refreshRuntime(ctx, revokedJobs, mcpChanged, admit))
}
