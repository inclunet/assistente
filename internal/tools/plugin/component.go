package plugin

import (
	"context"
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
	label := questionnaire.KeyedWith(key, map[string]any{"name": c.Name}, verb+c.Name)
	body := fmt.Sprintf("%s (%s)\n%s\n%s\n%s", row.Name, row.Version, row.Origin, row.Digest, c.Key)
	if c.Endpoint != "" {
		body += "\n" + c.Endpoint
	}
	for _, value := range []string{c.Transport, c.Tool, c.ProfileDefinition, c.AgentInstructions, c.PendingProvider, c.PendingSkill} {
		if value != "" {
			body += "\n" + value
		}
	}
	if c.AgentTools != nil {
		body += "\n" + strings.Join(*c.AgentTools, ", ")
	}
	body += "\n" + strings.Join(append(slices.Clone(c.SkillConsumers), c.ProfileConsumers...), ", ")
	workspace := invocationctx.VerifiedWorkspaceID(ctx)
	description := questionnaire.Text{}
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
	answer, err := t.askChoice(ctx, admit, label, description, strings.TrimSpace(body), actions)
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
		_, err = i.PrepareJob(ctx, row.ID, row.Digest, c.Key, admit)
	}
	return t.mutationResult(row.ID, row.Digest, err, c.Kind == "skill")
}
