package plugins

import (
	"assistente/internal/pluginpackage"
	"context"
	"slices"
	"sort"
	"strings"
)

type InstallationPreview struct {
	PreviousDisabled       bool                                 `json:"previousDisabled,omitempty"`
	HookWorkspace          string                               `json:"hookWorkspace,omitempty"`
	JobChoices             []string                             `json:"jobChoices,omitempty"`
	PreviousInstallationID string                               `json:"previousInstallationId,omitempty"`
	ProviderReplacements   map[string]ProviderReplacementReview `json:"providerReplacements,omitempty"`
	Description            string                               `json:"description,omitempty"`
	Repository             bool                                 `json:"repository,omitempty"`
	Authentication         string                               `json:"authentication,omitempty"`
	EditedMCPServers       []string                             `json:"editedMcpServers,omitempty"`
	AffectedMCPServers     []string                             `json:"affectedMcpServers,omitempty"`
	Components             []Component                          `json:"components"`
	Token                  string                               `json:"token"`
	Name                   string                               `json:"name"`
	Version                string                               `json:"version"`
	Origin                 string                               `json:"origin"`
	Digest                 string                               `json:"digest"`
	PreviousDigest         string                               `json:"previousDigest"`
	Files                  []string                             `json:"files"`
	Diagnostics            []string                             `json:"diagnostics"`
}

// PrepareInstallation computes the impact and bindings for both desktop and conversation review.
func (inventory *Inventory) PrepareInstallation(ctx context.Context, snap *pluginpackage.LocalSnapshot) (InstallationPreview, InstallationBindings, error) {
	list, err := inventory.List(ctx)
	if err != nil {
		return InstallationPreview{}, InstallationBindings{}, err
	}
	p := InstallationPreview{Authentication: snap.DiscoveryAuthentication, Name: snap.Manifest.Name, Description: snap.Manifest.Description, Version: snap.Manifest.Version, Origin: snap.Origin, Digest: snap.Digest, Diagnostics: snap.Warnings, Components: DiscoverComponents(snap)}
	if snap.Manifest.Format == pluginpackage.ClaudeCode && !slices.ContainsFunc(p.Components, func(c Component) bool { return c.Key == "manifest/mcpServers" }) {
		p.Diagnostics = slices.DeleteFunc(slices.Clone(p.Diagnostics), func(warning string) bool { return warning == "unknown manifest field: mcpServers" })
	}
	var previousGeneration uint64
	var bindings InstallationBindings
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
		return InstallationPreview{}, InstallationBindings{}, err
	}
	bindings.PreviousHookGeneration = previousGeneration
	p.ProviderReplacements, err = inventory.PreviewUpdateReplacements(ctx, p.PreviousInstallationID, p.PreviousDigest, snap, p.Components)
	if err != nil {
		return InstallationPreview{}, InstallationBindings{}, err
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
		return InstallationPreview{}, InstallationBindings{}, err
	}

	if err := inventory.DescribeExistingTemplates(ctx, p.Components, snap, p.PreviousInstallationID); err != nil {
		return InstallationPreview{}, InstallationBindings{}, err
	}
	if err := inventory.DescribeExistingSkills(ctx, p.Components, snap, p.PreviousInstallationID); err != nil {
		return InstallationPreview{}, InstallationBindings{}, err
	}
	p.JobChoices, err = inventory.PreviewInstallationJobs(ctx, p.PreviousInstallationID, p.PreviousDigest, snap, &bindings)
	if err != nil {
		return InstallationPreview{}, InstallationBindings{}, err
	}
	for path := range snap.Files {
		p.Files = append(p.Files, path)
	}
	sort.Strings(p.Files)
	return p, bindings, nil
}
