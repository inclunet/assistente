package plugin

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"

	"assistente/internal/commandsecurity"
	"assistente/internal/database"
	"assistente/internal/plugincatalog"
	"assistente/internal/pluginpackage"
	"assistente/internal/plugins"
	"assistente/internal/questionnaire"
	"assistente/internal/tools"
	"assistente/internal/tools/filesystem"
	"assistente/internal/tools/invocationctx"
)

type pluginRequest struct {
	Action, ID, Digest, CandidateDigest, Query, RepositoryID, Revision, Format, Name, Folder, ZIP, Key, RequestID string
	ReplaceProviders                                                                                              []string
	Offset, Limit                                                                                                 int
}
type catalogVariant struct {
	RepositoryID string               `json:"repositoryId"`
	Revision     string               `json:"revision"`
	Store        string               `json:"store"`
	Name         string               `json:"name"`
	Description  string               `json:"description,omitempty"`
	Format       plugincatalog.Format `json:"format"`
	Version      string               `json:"version,omitempty"`
	Unavailable  string               `json:"unavailable,omitempty"`
}

func searchCatalog(ctx context.Context, i *plugins.Inventory, query string) ([]catalogVariant, error) {
	repos, err := i.Repositories(ctx)
	if err != nil {
		return nil, err
	}
	rows := []catalogVariant{}
	query = strings.ToLower(strings.TrimSpace(query))
	for _, r := range repos {
		for _, index := range r.Indices {
			for _, entry := range index.Entries {
				if !strings.Contains(strings.ToLower(entry.Name+" "+entry.Description), query) {
					continue
				}
				description, _ := tools.CatalogDescription(entry.Description)
				version, truncated := tools.CatalogDescription(entry.Version)
				if truncated {
					version = ""
				}
				rows = append(rows, catalogVariant{r.ID, r.Revision, index.Name, entry.Name, description, index.Format, version, entry.Diagnostic})
			}
		}
	}
	return rows, nil
}

func pluginResult(v any) (tools.ToolResult, error) {
	b, err := json.Marshal(v)
	return tools.ToolResult{Content: string(b)}, err
}

func (t *Tool) manage(ctx context.Context, i *plugins.Inventory, admit commandsecurity.Admission, q pluginRequest) (tools.ToolResult, error) {
	if err := admit.Check(); err != nil {
		return tools.ToolResult{}, err
	}
	if q.Action == "search" {
		rows, err := searchCatalog(ctx, i, q.Query)
		if err != nil {
			return tools.ToolResult{}, err
		}
		if err := admit.Check(); err != nil {
			return tools.ToolResult{}, err
		}
		return pluginResult(catalogPage(rows, q.Offset, q.Limit))
	}
	var installed database.PluginInstallation
	switch q.Action {
	case "preview", "install":
	case "update", "enable", "disable", "uninstall", "activate_component", "deactivate_component":
		rows, err := i.List(ctx)
		if err != nil {
			return tools.ToolResult{}, err
		}
		idx := slices.IndexFunc(rows, func(row database.PluginInstallation) bool {
			return row.ID == q.ID && q.Digest != "" && row.Digest == q.Digest
		})
		if idx < 0 {
			return tools.ToolResult{}, plugins.ErrInstallationChanged
		}
		installed = rows[idx]
	default:
		return tools.ToolResult{}, errors.New("ação de plugin desconhecida")
	}
	switch q.Action {
	case "activate_component", "deactivate_component":
		return t.component(ctx, i, admit, installed, q)
	case "enable", "disable", "uninstall":
		return t.lifecycle(ctx, i, admit, q.Action, installed)
	}
	inspect, err := packageInspector(ctx, i, q, installed)
	if err != nil {
		return tools.ToolResult{}, err
	}
	snapshot, err := inspect()
	if err != nil {
		return tools.ToolResult{}, err
	}
	preview, bindings, err := i.PrepareInstallation(ctx, snapshot)
	if err != nil {
		return tools.ToolResult{}, err
	}
	if q.Action == "update" && (preview.PreviousInstallationID != installed.ID || preview.PreviousDigest != installed.Digest || snapshot.DiscoveryRepositoryID != installed.DiscoveryRepositoryID) {
		return tools.ToolResult{}, plugins.ErrInstallationChanged
	}
	if err := ctx.Err(); err != nil {
		return tools.ToolResult{}, err
	}
	if err := admit.Check(); err != nil {
		return tools.ToolResult{}, err
	}
	if q.CandidateDigest != "" && q.CandidateDigest != preview.Digest {
		return tools.ToolResult{}, plugins.ErrPackageChanged
	}
	var parts []componentSummary
	for _, c := range preview.Components {
		parts = append(parts, componentSummary{Key: c.Key, Kind: c.Kind, Name: c.Name, Reason: c.Reason, Slug: c.Slug})
	}
	replacementKeys := make([]string, 0, len(preview.ProviderReplacements))
	for key := range preview.ProviderReplacements {
		replacementKeys = append(replacementKeys, key)
	}
	slices.Sort(replacementKeys)
	if q.Action == "preview" {
		return pluginResult(map[string]any{"name": preview.Name, "version": preview.Version, "candidateDigest": preview.Digest, "previousId": preview.PreviousInstallationID, "previousDigest": preview.PreviousDigest, "components": parts, "diagnostics": preview.Diagnostics, "replaceableProviders": replacementKeys, "jobs": preview.JobChoices, "affectedMCP": preview.AffectedMCPServers, "editedMCP": preview.EditedMCPServers})
	}
	if len(q.ReplaceProviders) > 0 {
		if q.Action != "update" {
			return tools.ToolResult{}, plugins.ErrInstallationChanged
		}
		bindings.SelectedProviders = make(map[string]string, len(q.ReplaceProviders))
		for _, key := range q.ReplaceProviders {
			review, ok := preview.ProviderReplacements[key]
			if !ok || review.Token == "" || bindings.SelectedProviders[key] != "" {
				return tools.ToolResult{}, plugins.ErrInstallationChanged
			}
			title := questionnaire.Keyed("plugins.replaceProviderQuestion", "Confira as configurações e quem usa o provedor antes de substituí-lo.")
			details, err := json.MarshalIndent(map[string]any{"component": key, "current": json.RawMessage(review.Current), "candidate": json.RawMessage(review.Candidate), "consumers": review.Consumers, "acpConversations": review.ACPConversations, "inheritedConversations": review.InheritedConversations}, "", "  ")
			if err != nil {
				return tools.ToolResult{}, err
			}
			_, err = t.askChoice(ctx, admit, title, questionnaire.Text{}, questionnaire.Text{}, string(details), []questionnaire.DecisionAction{decisionAction("replace", "commandImport.policyReplace", "Substituir")})
			if err != nil {
				return tools.ToolResult{}, err
			}
			bindings.SelectedProviders[key] = review.Token
		}
	}
	if preview.PreviousDigest == preview.Digest {
		return pluginResult(map[string]string{"id": preview.PreviousInstallationID, "digest": preview.Digest, "state": "current"})
	}
	if q.Action == "install" && preview.PreviousInstallationID != "" {
		return tools.ToolResult{IsError: true, Content: "O pacote já está instalado. Use update com o id e digest da instalação."}, nil
	}
	workspace := invocationctx.VerifiedWorkspaceID(ctx)
	answer, err := t.confirmInstallation(ctx, admit, preview, q, workspace)
	if err != nil {
		return tools.ToolResult{}, err
	}
	if len(preview.JobChoices) > 0 {
		bindings.Jobs.Choose(answer == "jobs" || answer == "use")
	}
	if answer == "use" {
		bindings.ActivationWorkspace = &workspace
	}
	row, err := i.InstallSource(ctx, preview.Origin, preview.Digest, preview.PreviousDigest, &bindings, admit, inspect)
	var pendingJobs map[string]string
	if bindings.Jobs != nil {
		pendingJobs = bindings.Jobs.Pending
	}
	return t.installationResult(row.ID, row.Digest, err, preview.PreviousInstallationID != "", pendingJobs)
}

func (t *Tool) confirmInstallation(ctx context.Context, admit commandsecurity.Admission, preview plugins.InstallationPreview, q pluginRequest, workspace string) (string, error) {
	var body strings.Builder
	fmt.Fprintf(&body, "%s (%s)\n%s\n%s", preview.Name, preview.Version, preview.Origin, preview.Digest)
	hint := questionnaire.Text{}
	if len(q.ReplaceProviders) > 0 {
		body.WriteString("\nreplaceProviders: " + strings.Join(q.ReplaceProviders, ", "))
	}
	for _, c := range preview.Components {
		if c.Kind == "job" && c.JobMaxRunsPerHour <= 0 && slices.Contains(preview.JobChoices, c.Key) {
			hint = componentHint(c)
		}
		body.WriteString("\n" + c.Key + " " + componentEffects(c))
		if c.Reason != "" {
			body.WriteString(" (" + c.Reason + ")")
		}
	}
	if len(preview.AffectedMCPServers)+len(preview.EditedMCPServers) > 0 {
		body.WriteString("\nMCP: " + strings.Join(append(slices.Clone(preview.AffectedMCPServers), preview.EditedMCPServers...), ", "))
	}
	actions := []questionnaire.DecisionAction{decisionAction("install", "plugins.onlyInstall", "Só instalar")}
	description := questionnaire.Text{}
	if q.Action == "update" {
		actions[0] = decisionAction("install", "plugins.update", "Atualizar revisão")
		description = questionnaire.Keyed("plugins.updateNotice", "A atualização substitui a revisão instalada nesta conta.")
	}
	if len(preview.JobChoices) > 0 {
		actions = append(actions, decisionAction("jobs", "plugins.applyEnableJobs", "Confirmar e ativar as programações"))
		names := strings.Join(preview.JobChoices, ", ")
		description = questionnaire.KeyedWith("plugins.jobsInstallQuestion", map[string]any{"names": names}, "Ativar as programações novas ou alteradas ("+names+")? Jobs compartilhados preservam seu estado atual.")
	}

	if canInstallForUse(preview, workspace) {
		hasDefaultRate := hint.Key == "plugins.jobDefaultRate"
		use := decisionAction("use", "plugins.installForUse", "Confirmar e usar")
		var agentNames []string
		for _, c := range preview.Components {
			if c.Kind == "agent" && c.Reason == "" {
				agentNames = append(agentNames, c.Name)
			}
		}
		if len(agentNames) > 0 {
			names := strings.Join(agentNames, ", ")
			use.Label = questionnaire.KeyedWith("plugins.toolUseAgents", map[string]any{"names": names}, "Confirmar e usar, inclusive disponibilizar para delegação nesta conta: "+names)
		}
		actions = append(actions, use)
		if workspace != "" {
			body.WriteString("\nworkspace: " + workspace)
		}
		for _, c := range preview.Components {
			if c.Kind == "hook" && c.Reason == "" && c.HookScript != "" {
				body.WriteString("\n" + c.Name + " " + c.HookScript)
				hint = questionnaire.Keyed("plugins.toolInstallHooksConsent", "Os hooks recebem os dados dos comandos e podem acessar arquivos com suas permissões. Hooks anteriores podem vetar ou alterar o comando, sujeito à política de shell. Hooks posteriores recebem também a saída.")
				if hasDefaultRate {
					hint = questionnaire.Keyed("plugins.toolInstallHooksAndRate", hint.Fallback+" As programações sem limite explícito usam o limite por hora configurado no destino.")
				}
			}
		}
	}
	return t.askChoice(ctx, admit, questionnaire.Keyed("plugins.install", "Instalar revisão"), description, hint, body.String(), actions)
}

func decisionAction(id, key, fallback string) questionnaire.DecisionAction {
	return questionnaire.DecisionAction{ID: id, Label: questionnaire.Keyed(key, fallback), Variant: "secondary", Polarity: questionnaire.DecisionPolarityAffirmative, Scope: questionnaire.DecisionScopeCurrent}
}

func (t *Tool) askChoice(ctx context.Context, admit commandsecurity.Admission, title, description, hint questionnaire.Text, body string, actions []questionnaire.DecisionAction) (string, error) {
	if t.ask == nil {
		return "", errors.New("confirmação indisponível")
	}
	if err := admit.Check(); err != nil {
		return "", err
	}
	actions[0].Primary = true
	offered := append(slices.Clone(actions), questionnaire.DecisionAction{ID: "cancel", Label: questionnaire.Keyed("common.cancel", "Cancelar"), Variant: "outline", Polarity: questionnaire.DecisionPolarityNegative, Scope: questionnaire.DecisionScopeCurrent})
	resp, err := t.ask(ctx, questionnaire.RequestPayload{Kind: questionnaire.KindDecision, Severity: questionnaire.DecisionSeverityPermission, Title: title, Description: description, Hint: hint, Body: body, Actions: offered, AllowCancel: true})
	if err != nil {
		return "", err
	}
	id, ok := questionnaire.DecisionActionID(resp)
	if !ok || !slices.ContainsFunc(actions, func(a questionnaire.DecisionAction) bool { return a.ID == id }) {
		return "", errors.New("operação de plugin cancelada")
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	return id, admit.Check()
}

func packageInspector(ctx context.Context, i *plugins.Inventory, q pluginRequest, row database.PluginInstallation) (func() (*pluginpackage.LocalSnapshot, error), error) {
	if q.Action == "update" {
		if q.Folder != "" || q.ZIP != "" || (q.RepositoryID != "" && q.RepositoryID != row.DiscoveryRepositoryID) || (q.Name != "" && q.Name != row.Name) {
			return nil, plugins.ErrInstallationChanged
		}
		if row.DiscoveryRepositoryID != "" {
			q.RepositoryID = row.DiscoveryRepositoryID
			q.Name = row.Name
			repos, err := i.Repositories(ctx)
			if err != nil {
				return nil, err
			}
			idx := slices.IndexFunc(repos, func(r plugins.Repository) bool { return r.ID == q.RepositoryID })
			if idx < 0 {
				return nil, plugins.ErrInstallationChanged
			}
			r := repos[idx]
			if q.Revision != "" && q.Revision != r.Revision {
				return nil, plugins.ErrInstallationChanged
			}
			q.Revision = r.Revision
			if q.Format == "" {
				for _, index := range r.Indices {
					if slices.ContainsFunc(index.Entries, func(e plugincatalog.Entry) bool { return e.Name == row.Name }) {
						if q.Format != "" {
							return nil, errors.New("selecione o formato da loja para atualizar esta instalação")
						}
						q.Format = string(index.Format)
					}
				}
			}
		} else {
			info, err := os.Stat(row.Origin)
			if err != nil {
				return nil, plugins.ErrInstallationChanged
			}
			if info.IsDir() {
				q.Folder = row.Origin
			} else {
				q.ZIP = row.Origin
			}
		}
	}
	if q.RepositoryID != "" && q.Name != "" && q.Format != "" && q.Revision != "" && q.Folder == "" && q.ZIP == "" {
		return func() (*pluginpackage.LocalSnapshot, error) {
			return i.InspectRepositoryEntry(ctx, q.RepositoryID, q.Revision, plugincatalog.Format(q.Format), q.Name)
		}, nil
	}
	if q.RepositoryID != "" || (q.Folder == "") == (q.ZIP == "") {
		return nil, errors.New("informe uma pasta, ZIP ou entrada da loja com revisão e formato")
	}
	path := q.Folder
	if path == "" {
		path = q.ZIP
	}
	full, err := filesystem.InvocationPath(ctx, path)
	if err != nil {
		return nil, err
	}
	return func() (*pluginpackage.LocalSnapshot, error) { return i.InspectLocalSource(ctx, full, q.ZIP != "") }, nil
}

func (t *Tool) lifecycle(ctx context.Context, i *plugins.Inventory, admit commandsecurity.Admission, action string, row database.PluginInstallation) (tools.ToolResult, error) {
	key := "plugins." + action
	title := questionnaire.KeyedWith(key, map[string]any{"name": row.Name}, map[string]string{"enable": "Habilitar ", "disable": "Desativar ", "uninstall": "Desinstalar "}[action]+row.Name)
	body := row.Origin + "\n" + row.Digest
	actions := []questionnaire.DecisionAction{{ID: action, Label: title, Variant: "primary", Polarity: questionnaire.DecisionPolarityAffirmative, Scope: questionnaire.DecisionScopeCurrent}}
	var providers map[string]plugins.ProviderRemovalItem
	if action == "uninstall" {
		var err error
		providers, err = i.ProviderRemovalPreview(ctx, row.ID, row.Digest)
		if err != nil {
			return tools.ToolResult{}, err
		}
		if len(providers) > 0 {
			actions = []questionnaire.DecisionAction{decisionAction("detach", "plugins.detachProviders", "Desinstalar e desvincular provedores")}
			var labels []string
			canRemove := false
			for slug, item := range providers {
				labels = append(labels, slug+" "+strings.Join(item.Consumers, ", "))
				canRemove = canRemove || !item.Preserve
			}
			slices.Sort(labels)
			body += "\n" + strings.Join(labels, "\n")
			if canRemove {
				actions = append(actions, decisionAction("remove", "plugins.removeProviders", "Desinstalar e remover provedores"))
			}
		}
	}
	explanation := map[string]string{"enable": "Permitir novas ativações nesta revisão?", "disable": "Desativar o plugin e remover as ativações e os servidores exclusivos?", "uninstall": "Remover o plugin, suas revisões e os componentes exclusivos?"}
	choice, err := t.askChoice(ctx, admit, title, questionnaire.Keyed("plugins."+action+"Confirm", explanation[action]), questionnaire.Text{}, body, actions)
	if err != nil {
		return tools.ToolResult{}, err
	}
	if action == "uninstall" {
		if choice == "uninstall" {
			choice = "detach"
		}
		err = i.UninstallReviewed(ctx, row.ID, row.Digest, choice, providers, admit)
	} else {
		err = i.ChangeInstallation(ctx, row.ID, row.Digest, action, admit)
	}
	return t.mutationResult(row.ID, row.Digest, err, action != "enable")
}

func (t *Tool) mutationResult(id, digest string, err error, notify bool) (tools.ToolResult, error) {
	return t.installationResult(id, digest, err, notify, nil)
}

func (t *Tool) installationResult(id, digest string, err error, notify bool, pendingJobs map[string]string) (tools.ToolResult, error) {
	var pending []string
	for _, sync := range []struct {
		cause error
		name  string
	}{{plugins.ErrMCPSyncPending, "mcp"}, {plugins.ErrJobSyncPending, "jobs"}, {plugins.ErrProviderSyncPending, "providers"}} {
		if errors.Is(err, sync.cause) {
			pending = append(pending, sync.name)
		}
	}
	if err != nil && len(pending) == 0 {
		return tools.ToolResult{}, err
	}
	if notify && t.changed != nil {
		t.changed()
	}
	return pluginResult(map[string]any{"id": id, "digest": digest, "state": "saved", "pendingSync": pending, "pendingJobs": pendingJobs})
}

func canInstallForUse(preview plugins.InstallationPreview, workspace string) bool {
	if preview.PreviousDisabled {
		return false
	}
	eligible := false
	for _, component := range preview.Components {
		if component.Reason != "" {
			continue
		}
		if component.Kind == "hook" && component.HookScript != "" {
			if workspace == "" {
				return false
			}
			eligible = true
		}
		if component.Kind == "agent" {
			eligible = true
		}
	}
	return eligible
}
