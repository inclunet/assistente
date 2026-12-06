package wailsapi

import (
	"context"
	"errors"
	"slices"
	"sort"
	"strings"
	"sync"

	"assistente/internal/commandsecurity"
	"assistente/internal/core/ports"
	"assistente/internal/database"
	"assistente/internal/plugincatalog"
	"assistente/internal/pluginpackage"
	"assistente/internal/plugins"
	"assistente/internal/userctx"
	"github.com/google/uuid"
)

var errHookWorkspaceChanged = errors.New("PLUGIN_HOOK_WORKSPACE_CHANGED: reabra a prévia no workspace desejado")

type PluginPreview struct {
	PreviousDisabled       bool                                         `json:"previousDisabled,omitempty"`
	HookWorkspace          string                                       `json:"hookWorkspace,omitempty"`
	JobChoices             []string                                     `json:"jobChoices,omitempty"`
	PreviousInstallationID string                                       `json:"previousInstallationId,omitempty"`
	ProviderReplacements   map[string]plugins.ProviderReplacementReview `json:"providerReplacements,omitempty"`
	Description            string                                       `json:"description,omitempty"`
	Repository             bool                                         `json:"repository,omitempty"`
	Authentication         string                                       `json:"authentication,omitempty"`
	EditedMCPServers       []string                                     `json:"editedMcpServers,omitempty"`
	AffectedMCPServers     []string                                     `json:"affectedMcpServers,omitempty"`
	Components             []plugins.Component                          `json:"components"`
	Token                  string                                       `json:"token"`
	Name                   string                                       `json:"name"`
	Version                string                                       `json:"version"`
	Origin                 string                                       `json:"origin"`
	Digest                 string                                       `json:"digest"`
	PreviousDigest         string                                       `json:"previousDigest"`
	Files                  []string                                     `json:"files"`
	Diagnostics            []string                                     `json:"diagnostics"`
}

type pluginSelection struct {
	inspect  func(context.Context) (*pluginpackage.LocalSnapshot, error)
	bindings plugins.InstallationBindings
	preview  PluginPreview
	owner    string
	validate commandsecurity.Admission
}

type Plugins struct {
	distributionSession string
	distributions       map[string]builderDistribution
	chooseArchive       func(ports.OpenFileOptions) (string, error)
	savePackage         func(ports.SaveFileOptions) (string, error)
	mu                  sync.Mutex
	session             Session
	inventory           *plugins.Inventory
	choose              func() (string, error)
	capture             func(context.Context) (commandsecurity.Admission, error)
	selection           *pluginSelection
	previewGeneration   uint64
	skillsChanged       func()
}

func NewPlugins() *Plugins { return &Plugins{} }

// DecideToolHook confirma a identidade da sessão e do workspace apresentados na UI.
func (api *Plugins) DecideToolHook(id, digest, key, generation, expectedSession, workspace, choice string) error {
	session, _, _, _, err := api.wired()
	if err != nil {
		return err
	}
	source, ok := session.(interface{ ActiveWorkspaceID() string })
	if !ok {
		return database.ErrUserScopeRequired
	}
	return api.mutateComponent(func(ctx context.Context, i *plugins.Inventory, admit commandsecurity.Admission) error {
		current, ok := userctx.SessionIDFromContext(ctx)
		if !ok || current != expectedSession || workspace == "" || workspace != source.ActiveWorkspaceID() {
			return database.ErrUserScopeRequired
		}
		return i.DecideToolHook(ctx, id, digest, key, generation, workspace, choice, admit)
	})
}

func AttachPlugins(api *Plugins, session Session, inventory *plugins.Inventory, choose func() (string, error), capture func(context.Context) (commandsecurity.Admission, error), skillsChanged func()) {
	api.mu.Lock()
	defer api.mu.Unlock()
	api.session, api.inventory, api.choose, api.capture = session, inventory, choose, capture
	api.skillsChanged = skillsChanged
	api.selection = nil
	api.distributions = nil
	api.previewGeneration++
}

func (api *Plugins) notifySkillsChanged() {
	api.mu.Lock()
	notify := api.skillsChanged
	api.mu.Unlock()
	if notify != nil {
		notify()
	}
}

func (api *Plugins) wired() (Session, *plugins.Inventory, func() (string, error), func(context.Context) (commandsecurity.Admission, error), error) {
	api.mu.Lock()
	defer api.mu.Unlock()
	if api.session == nil || api.inventory == nil || api.capture == nil || api.choose == nil {
		return nil, nil, nil, nil, errors.New("plugins unavailable")
	}
	return api.session, api.inventory, api.choose, api.capture, nil
}

func (api *Plugins) ListInstalled() ([]database.PluginInstallation, error) {
	session, inventory, _, capture, err := api.wired()
	if err != nil {
		return nil, err
	}
	return WithUser(session, func(ctx context.Context) ([]database.PluginInstallation, error) {
		validate, err := capture(ctx)
		if err == nil && validate == nil {
			return nil, errors.New("plugin session unavailable")
		}
		if err != nil {
			return nil, err
		}
		rows, err := inventory.List(ctx)
		if err != nil {
			return nil, err
		}
		if err := validate.Check(); err != nil {
			return nil, err
		}
		return rows, nil
	})
}

var errPreviewSuperseded = errors.New("plugin preview superseded")

func (api *Plugins) previewIsCurrent(generation uint64) bool {
	api.mu.Lock()
	defer api.mu.Unlock()
	return api.previewGeneration == generation
}

func (api *Plugins) beginPreview() uint64 {
	api.mu.Lock()
	api.previewGeneration++
	defer api.mu.Unlock()
	return api.previewGeneration
}

func (api *Plugins) PreviewLocal() (*PluginPreview, error) {
	return api.previewLocal(false)
}

func (api *Plugins) PreviewLocalZIP() (*PluginPreview, error) {
	return api.previewLocal(true)
}

func (api *Plugins) previewLocal(zip bool) (*PluginPreview, error) {
	generation := api.beginPreview()
	session, inventory, choose, capture, err := api.wired()
	if err != nil {
		return nil, err
	}
	return WithUser(session, func(ctx context.Context) (*PluginPreview, error) {
		validate, err := capture(ctx)
		if err == nil && validate == nil {
			return nil, errors.New("plugin session unavailable")
		}
		if err != nil {
			return nil, err
		}
		owner, err := database.RequireUserID(ctx)
		if err != nil {
			return nil, err
		}
		if !api.previewIsCurrent(generation) {
			return nil, errPreviewSuperseded
		}
		inspect := pluginpackage.InspectLocal
		if zip {
			choose = api.pickArchive
			inspect = pluginpackage.InspectLocalZIP
		}
		dir, err := choose()
		if !api.previewIsCurrent(generation) {
			return nil, errPreviewSuperseded
		}
		if err != nil || dir == "" {
			return nil, err
		}
		if err := validate.Check(); err != nil {
			return nil, err
		}
		p, err := api.preparePreview(ctx, inventory, owner, generation, validate, func(context.Context) (*pluginpackage.LocalSnapshot, error) { return inspect(dir) })
		if !zip || !errors.Is(err, pluginpackage.ErrMissingManifest) {
			return p, err
		}
		indices, digest, indexErr := plugins.InspectRepositoryZIP(dir)
		if errors.Is(indexErr, plugincatalog.ErrCatalogNotFound) {
			return nil, err
		}
		if indexErr != nil {
			return nil, indexErr
		}
		return api.rememberPreview(generation, &pluginSelection{owner: owner, validate: validate, preview: PluginPreview{Repository: true, Name: indices[0].Name, Origin: dir, Digest: digest}})

	})
}

func (api *Plugins) preparePreview(ctx context.Context, inventory *plugins.Inventory, owner string, generation uint64, validate commandsecurity.Admission, inspect func(context.Context) (*pluginpackage.LocalSnapshot, error)) (*PluginPreview, error) {
	snap, err := inspect(ctx)
	if err != nil {
		return nil, err
	}
	list, err := inventory.List(ctx)
	if err != nil {
		return nil, err
	}
	p := PluginPreview{Authentication: snap.DiscoveryAuthentication, Name: snap.Manifest.Name, Description: snap.Manifest.Description, Version: snap.Manifest.Version, Origin: snap.Origin, Digest: snap.Digest, Diagnostics: snap.Warnings, Components: plugins.DiscoverComponents(snap)}
	if snap.Manifest.Format == pluginpackage.ClaudeCode && !slices.ContainsFunc(p.Components, func(c plugins.Component) bool { return c.Key == "manifest/mcpServers" }) {
		p.Diagnostics = slices.DeleteFunc(slices.Clone(p.Diagnostics), func(warning string) bool { return warning == "unknown manifest field: mcpServers" })
	}
	var previousGeneration uint64
	var bindings plugins.InstallationBindings
	for _, row := range list {
		if row.Origin == p.Origin && row.Name == p.Name {
			p.PreviousDisabled = row.Disabled
			previousGeneration = row.HookGeneration
			p.PreviousInstallationID = row.ID
			p.PreviousDigest = row.Digest
			break
		}
	}
	bindings, err = inventory.PreviewProviderDependencies(ctx, p.PreviousInstallationID, p.PreviousDigest, snap, p.Components)
	if err != nil {
		return nil, err
	}
	bindings.PreviousHookGeneration = previousGeneration
	p.ProviderReplacements, err = inventory.PreviewUpdateReplacements(ctx, p.PreviousInstallationID, p.PreviousDigest, snap, p.Components)
	if err != nil {
		return nil, err
	}
	for _, server := range bindings.Servers {
		if server.Preserved {
			continue
		}
		if server.Edited {
			label := strings.TrimPrefix(server.ComponentKey, "mcp/")
			if label != server.Name {
				label += " (" + server.Name + ")"
			}
			p.EditedMCPServers = append(p.EditedMCPServers, label)
		} else {
			p.AffectedMCPServers = append(p.AffectedMCPServers, server.Name)
		}
	}
	var retiring []string
	for _, server := range bindings.Servers {
		if !server.Preserved && !server.Edited {
			retiring = append(retiring, server.ID)
		}
	}
	if err := inventory.DescribeExistingMCP(ctx, p.Components, snap, p.PreviousInstallationID, retiring); err != nil {
		return nil, err
	}

	if err := inventory.DescribeExistingTemplates(ctx, p.Components, snap, p.PreviousInstallationID); err != nil {
		return nil, err
	}
	if err := inventory.DescribeExistingSkills(ctx, p.Components, snap, p.PreviousInstallationID); err != nil {
		return nil, err
	}
	p.JobChoices, err = inventory.PreviewInstallationJobs(ctx, p.PreviousInstallationID, p.PreviousDigest, snap, &bindings)
	if err != nil {
		return nil, err
	}
	for path := range snap.Files {
		p.Files = append(p.Files, path)
	}
	sort.Strings(p.Files)
	return api.rememberPreview(generation, &pluginSelection{inspect: inspect, bindings: bindings, preview: p, owner: owner, validate: validate})
}

func (api *Plugins) pickArchive() (string, error) { return api.pickFile("ZIP", "*.zip") }
func (api *Plugins) pickFile(label, pattern string) (string, error) {
	api.mu.Lock()
	picker := api.chooseArchive
	api.mu.Unlock()
	if picker == nil {
		return "", errors.New("archive picker unavailable")
	}
	return picker(ports.OpenFileOptions{Filters: []ports.FileFilter{{DisplayName: label, Pattern: pattern}}})
}
func (api *Plugins) rememberPreview(generation uint64, selection *pluginSelection) (*PluginPreview, error) {
	token, err := uuid.NewRandom()
	if err != nil {
		return nil, err
	}
	selection.preview.Token = token.String()
	api.mu.Lock()
	defer api.mu.Unlock()
	if err := selection.validate.Check(); err != nil {
		return nil, err
	}
	if generation != api.previewGeneration {
		return nil, errPreviewSuperseded
	}
	for _, c := range selection.preview.Components {
		if c.Kind == "hook" && c.HookScript != "" && c.Reason == "" {
			if source, ok := api.session.(interface{ ActiveWorkspaceID() string }); ok {
				selection.preview.HookWorkspace = source.ActiveWorkspaceID()
			}
			break
		}
	}
	api.selection = selection
	return &selection.preview, nil
}

// Runtime synchronization can fail after the inventory transaction has committed.
func pluginChangeCommitted(err error) bool {
	return err == nil || errors.Is(err, plugins.ErrMCPSyncPending) || errors.Is(err, plugins.ErrJobSyncPending)
}

func (api *Plugins) InstallReviewed(token string) (database.PluginInstallation, error) {
	return api.InstallReviewedWithProviders(token, nil)
}

func (api *Plugins) InstallReviewedWithProviders(token string, keys []string) (database.PluginInstallation, error) {
	return api.installReviewed(token, keys, nil, nil, nil)
}

// PluginJobInstallResult mantém os avisos de preparação mesmo quando o runtime precisa sincronizar.
type PluginJobInstallResult struct {
	Pending   map[string]string `json:"pending"`
	SyncError string            `json:"syncError,omitempty"`
}

// InstallReviewedWithJobs aplica a decisão da prévia aos jobs novos ou alterados.
func (api *Plugins) InstallReviewedWithJobs(token string, keys []string, enable bool) (PluginJobInstallResult, error) {
	return api.installWithChoices(token, keys, &enable, nil)
}

// InstallReviewedForUse ativa os agentes da conta, os hooks do workspace apresentado e os novos jobs aceitos.
func (api *Plugins) InstallReviewedForUse(token string, keys []string, workspace string) (PluginJobInstallResult, error) {
	return api.installWithChoices(token, keys, nil, &workspace)
}

func (api *Plugins) installWithChoices(token string, keys []string, enable *bool, workspace *string) (PluginJobInstallResult, error) {
	pending := map[string]string{}
	_, err := api.installReviewed(token, keys, enable, pending, workspace)
	result := PluginJobInstallResult{Pending: pending}
	if err != nil && (pluginChangeCommitted(err) || errors.Is(err, plugins.ErrProviderSyncPending)) {
		result.SyncError = err.Error()
		return result, nil
	}
	return result, err
}

func (api *Plugins) installReviewed(token string, keys []string, enable *bool, pending map[string]string, workspace *string) (database.PluginInstallation, error) {
	session, inventory, _, _, err := api.wired()
	if err != nil {
		return database.PluginInstallation{}, err
	}
	return WithUser(session, func(ctx context.Context) (database.PluginInstallation, error) {
		owner, err := database.RequireUserID(ctx)
		if err != nil {
			return database.PluginInstallation{}, err
		}
		api.mu.Lock()
		selection := api.selection
		if selection == nil || selection.preview.Repository || selection.owner != owner || selection.preview.Token != token || strings.TrimSpace(token) == "" {
			api.mu.Unlock()
			return database.PluginInstallation{}, errors.New("plugin preview expired")
		}
		api.selection = nil
		api.mu.Unlock()
		if err := selection.validate.Check(); err != nil {
			return database.PluginInstallation{}, err
		}
		p := selection.preview
		if len(keys) > len(p.ProviderReplacements) {
			return database.PluginInstallation{}, plugins.ErrInstallationChanged
		}
		selection.bindings.SelectedProviders = map[string]string{}
		for _, key := range keys {
			review, ok := p.ProviderReplacements[key]
			if !ok || review.Token == "" || selection.bindings.SelectedProviders[key] != "" {
				return database.PluginInstallation{}, plugins.ErrInstallationChanged
			}
			selection.bindings.SelectedProviders[key] = review.Token
		}
		if workspace != nil {
			if p.PreviousDisabled {
				return database.PluginInstallation{}, plugins.ErrInstallationDisabled
			}
			offered := false
			for _, component := range p.Components {
				if component.Reason != "" {
					continue
				}
				if component.Kind == "hook" && component.HookScript != "" {
					source, ok := session.(interface{ ActiveWorkspaceID() string })
					if !ok || *workspace == "" || p.HookWorkspace != *workspace || source.ActiveWorkspaceID() != *workspace {
						return database.PluginInstallation{}, errHookWorkspaceChanged
					}
					offered = true
				}
				if component.Kind == "agent" {
					offered = true
				}
			}
			if !offered {
				return database.PluginInstallation{}, plugins.ErrInstallationChanged
			}
			selection.bindings.ActivationWorkspace = workspace
			if len(p.JobChoices) > 0 {
				yes := true
				enable = &yes
			}
		}
		if enable != nil {
			if selection.bindings.Jobs == nil || len(p.JobChoices) == 0 {
				return database.PluginInstallation{}, plugins.ErrInstallationChanged
			}
			selection.bindings.Jobs.Choose(*enable)
		}
		row, err := inventory.InstallSource(ctx, p.Origin, p.Digest, p.PreviousDigest, &selection.bindings, selection.validate, func() (*pluginpackage.LocalSnapshot, error) { return selection.inspect(ctx) })
		if enable != nil && (pluginChangeCommitted(err) || errors.Is(err, plugins.ErrProviderSyncPending)) {
			for key, reason := range selection.bindings.Jobs.Pending {
				pending[key] = reason
			}
		}
		if (pluginChangeCommitted(err) || errors.Is(err, plugins.ErrProviderSyncPending)) && p.PreviousDigest != "" && p.PreviousDigest != p.Digest {
			api.notifySkillsChanged()
		}
		return row, err
	})
}

// DiscardPreview revokes only the selection owned by the current account.
func (api *Plugins) DiscardPreview(token string) error {
	session, _, _, _, err := api.wired()
	if err != nil {
		return err
	}
	_, err = WithUser(session, func(ctx context.Context) (struct{}, error) {
		owner, err := database.RequireUserID(ctx)
		if err != nil {
			return struct{}{}, err
		}
		api.mu.Lock()
		defer api.mu.Unlock()
		if api.selection != nil && api.selection.owner == owner && api.selection.preview.Token == token {
			api.selection = nil
		}
		return struct{}{}, nil
	})
	return err
}

func (api *Plugins) InstalledComponents(id, digest string) ([]plugins.Component, error) {
	session, inventory, _, capture, err := api.wired()
	if err != nil {
		return nil, err
	}
	return WithUser(session, func(ctx context.Context) ([]plugins.Component, error) {
		admit, err := capture(ctx)
		if err != nil {
			return nil, err
		}
		rows, err := inventory.InstalledComponents(ctx, id, digest)
		if err != nil {
			return nil, err
		}
		if err := admit.Check(); err != nil {
			return nil, err
		}
		return rows, nil
	})
}

type ProviderRemovalEntry struct {
	Slug string                      `json:"slug"`
	Item plugins.ProviderRemovalItem `json:"item"`
}

func (api *Plugins) ProviderRemovalPreview(id, digest string) ([]ProviderRemovalEntry, error) {
	session, inventory, _, capture, err := api.wired()
	if err != nil {
		return nil, err
	}
	return WithUser(session, func(ctx context.Context) ([]ProviderRemovalEntry, error) {
		admit, err := capture(ctx)
		if err != nil {
			return nil, err
		}
		rows, err := inventory.ProviderRemovalPreview(ctx, id, digest)
		if err != nil {
			return nil, err
		}
		if err := admit.Check(); err != nil {
			return nil, err
		}
		entries := make([]ProviderRemovalEntry, 0, len(rows))
		for slug, item := range rows {
			entries = append(entries, ProviderRemovalEntry{Slug: slug, Item: item})
		}
		return entries, nil
	})
}

func (api *Plugins) mutateComponent(apply func(context.Context, *plugins.Inventory, commandsecurity.Admission) error) error {
	session, inventory, _, capture, err := api.wired()
	if err != nil {
		return err
	}
	_, err = WithUser(session, func(ctx context.Context) (struct{}, error) {
		admit, err := capture(ctx)
		if err != nil {
			return struct{}{}, err
		}
		if admit == nil {
			return struct{}{}, database.ErrUserScopeRequired
		}
		return struct{}{}, apply(ctx, inventory, admit)
	})
	return err
}

func (api *Plugins) SetProfileActive(id, digest, key string, active bool) error {
	return api.withRepositorySession(func(ctx context.Context, inventory *plugins.Inventory, _ func() (string, error), admit commandsecurity.Admission) error {
		return inventory.SetProfileActive(ctx, id, digest, key, active, admit)
	})
}

func (api *Plugins) ReuseProfile(id, digest, key, token string) error {
	return api.withRepositorySession(func(ctx context.Context, inventory *plugins.Inventory, _ func() (string, error), admit commandsecurity.Admission) error {
		return inventory.ReuseProfile(ctx, id, digest, key, token, admit)
	})
}

func (api *Plugins) SetAgentActive(id, digest, key string, active bool) error {
	return api.mutateComponent(func(ctx context.Context, inventory *plugins.Inventory, admit commandsecurity.Admission) error {
		return inventory.SetAgentActive(ctx, id, digest, key, active, admit)
	})
}

func (api *Plugins) ReuseSkill(id, digest, key, token string) error {
	err := api.mutateComponent(func(ctx context.Context, i *plugins.Inventory, admit commandsecurity.Admission) error {
		return i.ReuseSkill(ctx, id, digest, key, token, admit)
	})
	if err == nil {
		api.notifySkillsChanged()
	}
	return err
}

func (api *Plugins) SetSkillActive(id, digest, key string, active bool) error {
	err := api.mutateComponent(func(ctx context.Context, i *plugins.Inventory, admit commandsecurity.Admission) error {
		return i.SetSkillActive(ctx, id, digest, key, active, admit)
	})
	if err == nil {
		api.notifySkillsChanged()
	}
	return err
}

func (api *Plugins) SyncSavedProvider(providerID string) error {
	return api.mutateComponent(func(ctx context.Context, i *plugins.Inventory, admit commandsecurity.Admission) error {
		return i.SyncSavedProvider(ctx, providerID, admit)
	})
}

func (api *Plugins) RegisterProvider(id, digest, key string) error {
	return api.mutateComponent(func(ctx context.Context, i *plugins.Inventory, admit commandsecurity.Admission) error {
		return i.RegisterProvider(ctx, id, digest, key, admit)
	})
}

func (api *Plugins) ReuseProvider(id, digest, key, revision string) error {
	return api.mutateComponent(func(ctx context.Context, i *plugins.Inventory, admit commandsecurity.Admission) error {
		return i.ReuseProvider(ctx, id, digest, key, revision, admit)
	})
}

func (api *Plugins) PreviewProviderSource(id, digest, key string) (plugins.ProviderSourceReview, error) {
	var review plugins.ProviderSourceReview
	err := api.mutateComponent(func(ctx context.Context, i *plugins.Inventory, admit commandsecurity.Admission) error {
		var err error
		review, err = i.PreviewProviderSource(ctx, id, digest, key)
		if err != nil {
			return err
		}
		return admit.Check()
	})
	if err != nil {
		return plugins.ProviderSourceReview{}, err
	}
	return review, nil
}
func (api *Plugins) TransferProviderSource(id, digest, key, token string) error {
	return api.mutateComponent(func(ctx context.Context, i *plugins.Inventory, admit commandsecurity.Admission) error {
		return i.TransferProviderSource(ctx, id, digest, key, token, admit)
	})
}

func (api *Plugins) PreviewProviderReplacement(id, digest, key string) (plugins.ProviderReplacementReview, error) {
	var review plugins.ProviderReplacementReview
	err := api.mutateComponent(func(ctx context.Context, i *plugins.Inventory, admit commandsecurity.Admission) error {
		var err error
		review, err = i.PreviewProviderReplacement(ctx, id, digest, key)
		if err != nil {
			return err
		}
		return admit.Check()
	})
	if err != nil {
		return plugins.ProviderReplacementReview{}, err
	}
	return review, nil
}
func (api *Plugins) ReplaceProvider(id, digest, key, token string) error {
	return api.mutateComponent(func(ctx context.Context, i *plugins.Inventory, admit commandsecurity.Admission) error {
		return i.ReplaceProvider(ctx, id, digest, key, token, admit)
	})
}

func (api *Plugins) RegisterMCP(id, digest, key string) error {
	return api.mutateComponent(func(ctx context.Context, i *plugins.Inventory, admit commandsecurity.Admission) error {
		return i.RegisterMCP(ctx, id, digest, key, admit)
	})
}
func (api *Plugins) ReuseMCP(id, digest, key, revision string) error {
	return api.mutateComponent(func(ctx context.Context, i *plugins.Inventory, admit commandsecurity.Admission) error {
		return i.ReuseMCP(ctx, id, digest, key, revision, admit)
	})
}

func (api *Plugins) ReplaceMCPTransport(id, digest, key, revision string) error {
	return api.mutateComponent(func(ctx context.Context, i *plugins.Inventory, admit commandsecurity.Admission) error {
		return i.ReplaceMCPTransport(ctx, id, digest, key, revision, admit)
	})
}

func (api *Plugins) ReplaceMCPOAuth(id, digest, key, revision, request string) error {
	return api.mutateComponent(func(ctx context.Context, i *plugins.Inventory, admit commandsecurity.Admission) error {
		return i.ReplaceMCPOAuth(ctx, id, digest, key, revision, request, admit)
	})
}

func (api *Plugins) PrepareMCPOAuth(slug, review string) (string, error) {
	var request string
	err := api.mutateComponent(func(ctx context.Context, i *plugins.Inventory, admit commandsecurity.Admission) error {
		if err := admit.Check(); err != nil {
			return err
		}
		var err error
		request, err = i.PrepareMCPOAuth(ctx, slug, review)
		return err
	})
	return request, err
}

func (api *Plugins) CancelMCPOAuth(request string) error {
	return api.mutateComponent(func(ctx context.Context, i *plugins.Inventory, admit commandsecurity.Admission) error {
		if err := admit.Check(); err != nil {
			return err
		}
		return i.CancelMCPOAuth(ctx, request)
	})
}

func (api *Plugins) RemoveMCP(id, digest, key string, preserve bool) error {
	return api.mutateComponent(func(ctx context.Context, i *plugins.Inventory, admit commandsecurity.Admission) error {
		return i.RemoveMCP(ctx, id, digest, key, preserve, admit)
	})
}

func (api *Plugins) SyncPendingJobs(expectedSession string) error {
	return api.mutateComponent(func(ctx context.Context, i *plugins.Inventory, admit commandsecurity.Admission) error {
		if session, ok := userctx.SessionIDFromContext(ctx); !ok || session != expectedSession {
			return database.ErrUserScopeRequired
		}
		return i.SyncPendingJobs(ctx, admit)
	})
}

// RecoverMCPData retries a previously confirmed cleanup for the current session.
func (api *Plugins) RecoverMCPData(expectedSession string) error {
	return api.mutateComponent(func(ctx context.Context, i *plugins.Inventory, admit commandsecurity.Admission) error {
		if session, ok := userctx.SessionIDFromContext(ctx); !ok || session != expectedSession {
			return database.ErrUserScopeRequired
		}
		return i.RecoverMCPData(ctx, admit)
	})
}

func (api *Plugins) SyncMCP(expectedSession string) error {
	return api.mutateComponent(func(ctx context.Context, i *plugins.Inventory, admit commandsecurity.Admission) error {
		if session, ok := userctx.SessionIDFromContext(ctx); !ok || session != expectedSession {
			return database.ErrUserScopeRequired
		}
		return i.RecoverMCP(ctx, admit)
	})
}

func (api *Plugins) UninstallReviewed(id, digest, choice string, reviewed []ProviderRemovalEntry) error {
	err := api.mutateComponent(func(ctx context.Context, i *plugins.Inventory, admit commandsecurity.Admission) error {
		items := make(map[string]plugins.ProviderRemovalItem, len(reviewed))
		for _, entry := range reviewed {
			if _, exists := items[entry.Slug]; exists {
				return plugins.ErrInstallationChanged
			}
			items[entry.Slug] = entry.Item
		}
		return i.UninstallReviewed(ctx, id, digest, choice, items, admit)
	})
	if pluginChangeCommitted(err) || errors.Is(err, plugins.ErrProviderSyncPending) {
		api.notifySkillsChanged()
	}
	return err
}

func (api *Plugins) ChangeInstallation(id, digest, action string) error {
	err := api.mutateComponent(func(ctx context.Context, i *plugins.Inventory, admit commandsecurity.Admission) error {
		return i.ChangeInstallation(ctx, id, digest, action, admit)
	})
	if (action == "disable" || action == "uninstall") && pluginChangeCommitted(err) {
		api.notifySkillsChanged()
	}
	return err
}

func (api *Plugins) CreateListFromTemplate(id, digest, key, request string) (string, error) {
	return api.CreateListFromReviewedTemplate(id, digest, key, request, "")
}

func (api *Plugins) CreateListFromReviewedTemplate(id, digest, key, request, token string) (string, error) {
	var listID string
	err := api.mutateComponent(func(ctx context.Context, inventory *plugins.Inventory, admit commandsecurity.Admission) error {
		var err error
		listID, err = inventory.CreateListFromReviewedTemplate(ctx, id, digest, key, request, token, admit)
		return err
	})
	if errors.Is(err, database.ErrTaskListCapacity) {
		return "", errors.New("PLUGIN_LIST_CAPACITY")
	}
	return listID, err
}

// CopyJob creates an independent, disabled job from the saved managed definition.
func (api *Plugins) CopyJob(installationID, sourceSlug, request, name string) (string, error) {
	var slug string
	err := api.withRepositorySession(func(ctx context.Context, inventory *plugins.Inventory, _ func() (string, error), admit commandsecurity.Admission) error {
		var err error
		slug, err = inventory.CopyJob(ctx, installationID, sourceSlug, request, name, admit)
		return err
	})
	return slug, err
}

func (api *Plugins) PrepareJob(id, digest, key string) (string, error) {
	var slug string
	err := api.withRepositorySession(func(ctx context.Context, inventory *plugins.Inventory, _ func() (string, error), admit commandsecurity.Admission) error {
		var err error
		slug, err = inventory.PrepareJob(ctx, id, digest, key, admit)
		return err
	})
	return slug, err
}

func (api *Plugins) SetJobContinuation(id, digest, key, jobID string, allow bool) error {
	return api.withRepositorySession(func(ctx context.Context, inventory *plugins.Inventory, _ func() (string, error), admit commandsecurity.Admission) error {
		return inventory.SetJobContinuation(ctx, id, digest, key, jobID, allow, admit)
	})
}
