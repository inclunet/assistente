package plugin

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"

	"assistente/internal/commandsecurity"
	"assistente/internal/database"
	"assistente/internal/plugins"
	"assistente/internal/questionnaire"
	"assistente/internal/tools"
	"assistente/internal/tools/invocationctx"
	"github.com/google/uuid"
)

func (t *Tool) component(ctx context.Context, i *plugins.Inventory, admit commandsecurity.Admission, row database.PluginInstallation, q pluginRequest) (tools.ToolResult, error) {
	cs, err := i.InstalledComponents(ctx, row.ID, row.Digest)
	if err != nil {
		return tools.ToolResult{}, err
	}
	n := slices.IndexFunc(cs, func(c plugins.Component) bool { return c.Key == q.Key })
	if n < 0 || row.Disabled {
		return tools.ToolResult{}, plugins.ErrComponentUnavailable
	}
	c := cs[n]
	active := q.Action == "activate_component"
	if !active && !slices.Contains([]string{"mcp", "skill", "agent", "profile", "hook"}, c.Kind) {
		return tools.ToolResult{}, errors.New("este recurso tem gerenciador próprio para desativação")
	}
	if active && c.Reason != "" && !slices.Contains([]string{"mcpAlreadyAvailable", "skillAlreadyAvailable", "nativeSkillAvailable", "providerAlreadyAvailable", "profileAlreadyAvailable", "templateAlreadyAvailable"}, c.Reason) {
		return tools.ToolResult{IsError: true, Content: "O componente exige revisão em Plugins: " + c.Reason}, nil
	}
	key, verb := "plugins.deactivate", "Desativar "
	if active {
		key, verb = "plugins.activate", "Ativar "
	}
	if c.Kind == "job" {
		key, verb = "plugins.prepareJob", "Preparar job "
	}
	label := questionnaire.KeyedWith(key, map[string]any{"name": c.Name}, verb+c.Name)
	body := fmt.Sprintf("%s (%s)\n%s\n%s\n%s", row.Name, row.Version, row.Origin, row.Digest, c.Key)
	body += "\n" + componentEffects(c)
	workspace := invocationctx.VerifiedWorkspaceID(ctx)
	description := questionnaire.Text{}
	hint := componentHint(c)
	actions := []questionnaire.DecisionAction{{ID: "apply", Label: label, Variant: "primary", Scope: questionnaire.DecisionScopeCurrent, Polarity: questionnaire.DecisionPolarityAffirmative}}
	switch c.Kind {
	case "skill", "profile", "agent", "job", "provider":
	case "tasklistTemplate":
		if _, err := uuid.Parse(q.RequestID); err != nil {
			return tools.ToolResult{}, errors.New("informe requestId UUID estável para a criação da lista")
		}
	case "hook":
		if workspace == "" || c.HookScript == "" {
			return tools.ToolResult{}, plugins.ErrComponentUnavailable
		}
		hookKey := "plugins.hookConsent"
		if c.Name == "postToolUse" {
			hookKey = "plugins.postHookConsent"
		}
		description = questionnaire.KeyedWith(hookKey, map[string]any{"name": row.Name, "version": row.Version, "origin": row.Origin, "digest": row.Digest, "script": c.HookScript, "workspace": workspace}, fmt.Sprintf("O hook %s no workspace %s recebe dados dos comandos e roda com suas permissões. Script: %s", c.Name, workspace, c.HookScript))
		if c.Name == "PreToolUse" {
			hint = questionnaire.Keyed("plugins.hookRewriteConsent", "O hook pode vetar ou alterar o comando. A política e a confirmação do shell se aplicam ao comando final.")
		}
		if active {
			actions = []questionnaire.DecisionAction{decisionAction("workspace", "plugins.hookHere", "Permitir neste workspace")}
		} else {
			actions = []questionnaire.DecisionAction{decisionAction("denyWorkspace", "plugins.hookDenyHere", "Bloquear neste workspace")}
		}
	case "mcp":
		if !active {
			actions = []questionnaire.DecisionAction{{ID: "keep", Label: questionnaire.KeyedWith("plugins.keepServer", map[string]any{"name": c.Name}, "Manter "+c.Name+" como independente"), Polarity: questionnaire.DecisionPolarityAffirmative, Scope: questionnaire.DecisionScopeCurrent}}
			if !c.PreserveServer {
				actions = append(actions, questionnaire.DecisionAction{ID: "remove", Label: questionnaire.KeyedWith("plugins.removeServer", map[string]any{"name": c.Name}, "Remover "+c.Name), Variant: "danger"})
			}
		}
	default:
		return tools.ToolResult{}, plugins.ErrComponentUnavailable
	}
	answer, err := t.askChoice(ctx, admit, label, description, hint, strings.TrimSpace(body), actions)
	if err != nil {
		return tools.ToolResult{}, err
	}
	switch c.Kind {
	case "skill":
		if active && c.SkillReuseToken != "" {
			err = i.ReuseSkill(ctx, row.ID, row.Digest, c.Key, c.SkillReuseToken, admit)
		} else {
			err = i.SetSkillActive(ctx, row.ID, row.Digest, c.Key, active, admit)
		}
	case "profile":
		if active && c.ProfileReuseToken != "" {
			err = i.ReuseProfile(ctx, row.ID, row.Digest, c.Key, c.ProfileReuseToken, admit)
		} else {
			err = i.SetProfileActive(ctx, row.ID, row.Digest, c.Key, active, admit)
		}
	case "agent":
		err = i.SetAgentActive(ctx, row.ID, row.Digest, c.Key, active, admit)
	case "hook":
		err = i.DecideToolHook(ctx, row.ID, row.Digest, c.Key, c.HookGeneration, workspace, answer, admit)
	case "provider":
		if c.Reason == "providerAlreadyAvailable" {
			err = i.ReuseProvider(ctx, row.ID, row.Digest, c.Key, c.ProviderRevision, admit)
		} else {
			err = i.RegisterProvider(ctx, row.ID, row.Digest, c.Key, admit)
		}
	case "mcp":
		if !active {
			err = i.RemoveMCP(ctx, row.ID, row.Digest, c.Key, answer == "keep", admit)
		} else if c.Reason == "mcpAlreadyAvailable" {
			err = i.ReuseMCP(ctx, row.ID, row.Digest, c.Key, c.MCPRevision, admit)
		} else {
			err = i.RegisterMCP(ctx, row.ID, row.Digest, c.Key, admit)
		}
	case "tasklistTemplate":
		list, err := i.CreateListFromReviewedTemplate(ctx, row.ID, row.Digest, c.Key, q.RequestID, c.TemplateReview, admit)
		if err != nil {
			return tools.ToolResult{}, err
		}
		return pluginResult(map[string]string{"tasklistId": list})
	case "job":
		slug, enabled, err := i.PrepareJobState(ctx, row.ID, row.Digest, c.Key, admit)
		if err != nil && !errors.Is(err, plugins.ErrJobSyncPending) {
			return tools.ToolResult{}, err
		}
		return pluginResult(map[string]any{"state": "prepared", "slug": slug, "enabled": enabled, "syncPending": err != nil})
	}
	return t.mutationResult(row.ID, row.Digest, err, c.Kind == "skill")
}

// componentEffects describes public execution parameters retained in the native preview.
func componentEffects(c plugins.Component) string {
	lines := []string{c.Transport}
	if len(c.ProcessArgs) > 0 {
		command, _ := json.Marshal(append([]string{c.Endpoint}, c.ProcessArgs...))
		lines = append(lines, string(command))
	} else {
		lines = append(lines, c.Endpoint)
	}
	if c.RequiresAuthentication {
		lines = append(lines, "requiresAuthentication = true")
	}
	lines = append(lines, c.Tool, c.ProfileDefinition, c.AgentInstructions, c.PendingProvider, c.PendingSkill)
	if c.AgentTools != nil {
		tools, _ := json.Marshal(*c.AgentTools)
		lines = append(lines, string(tools))
	}
	if c.Kind == "job" {
		triggers, _ := json.Marshal(c.JobTriggers)
		lines = append(lines, string(triggers))
		if c.JobMaxRunsPerHour > 0 {
			lines = append(lines, fmt.Sprintf("maxRunsPerHour = %d", c.JobMaxRunsPerHour))
		}
	}
	lines = append(lines, c.SkillConsumers...)
	lines = append(lines, c.ProfileConsumers...)
	return strings.Join(slices.DeleteFunc(lines, func(value string) bool { return value == "" }), "\n")
}

func componentHint(c plugins.Component) questionnaire.Text {
	if c.Kind == "job" && c.JobMaxRunsPerHour <= 0 {
		return questionnaire.Keyed("plugins.jobDefaultRate", "Limite por hora padrão do destino")
	}
	if c.RequiresAuthentication {
		return questionnaire.Keyed("plugins.destinationSignIn", "Autenticação necessária no destino")
	}
	return questionnaire.Text{}
}
