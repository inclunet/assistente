package plugin

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"

	"assistente/internal/commandsecurity"
	"assistente/internal/database"
	"assistente/internal/plugins"
	"assistente/internal/tools"
	"assistente/internal/tools/invocationctx"
	"gorm.io/gorm"
)

type Builder struct {
	inventory func() *plugins.Inventory
	capture   func(context.Context) (commandsecurity.Admission, error)
}

func NewBuilder(inventory func() *plugins.Inventory, capture func(context.Context) (commandsecurity.Admission, error)) *Builder {
	return &Builder{inventory, capture}
}
func (*Builder) Name() string { return "plugin_builder" }
func (*Builder) CatalogMetadata() tools.CatalogMetadata {
	return tools.CatalogMetadata{Category: "app", Class: "app_tool", Package: "plugins", Risk: "write"}
}
func (*Builder) Description() string {
	return "Author the invoking account's My Plugins projects. List or get a project, discover eligible resources, create a draft, or update selected fields at the revision returned by get. Include complete arrays only for resource types you want to change. Use preview for the actual package file list, digest."
}
func (*Builder) Parameters() json.RawMessage {
	return json.RawMessage(`{"type":"object","additionalProperties":false,"required":["action"],"properties":{"action":{"type":"string","enum":["list","get","resources","create","update","preview"]},"id":{"type":"string","description":"Saved project ID"},"revision":{"type":"integer","minimum":1,"description":"Current project revision required for update and preview"},"kind":{"type":"string","enum":["skills","profiles","jobs","providers","mcpServers","sourceComponents","tasklists","contextRules"]},"selection":{"type":"object","additionalProperties":false,"properties":{"name":{"type":"string"},"description":{"type":"string"},"version":{"type":"string"},"skills":{"type":"array","items":{"type":"string"}},"profiles":{"type":"array","items":{"type":"string"}},"jobs":{"type":"array","items":{"type":"string"}},"providers":{"type":"array","items":{"type":"string"}},"mcpServers":{"type":"array","items":{"type":"string"}},"sourceComponents":{"type":"array","items":{"type":"string"}},"contextRules":{"type":"object","additionalProperties":{"type":"string"}},"tasklists":{"type":"array","items":{"type":"object","properties":{"id":{"type":"string"},"key":{"type":"string"},"includeTasks":{"type":"boolean"}},"required":["id","key"]}}}}}}`)
}

type builderArgs struct {
	Action    string          `json:"action"`
	ID        string          `json:"id"`
	Revision  int             `json:"revision"`
	Kind      string          `json:"kind"`
	Selection json.RawMessage `json:"selection"`
}

func (t *Builder) Execute(ctx context.Context, raw json.RawMessage) (tools.ToolResult, error) {
	var q builderArgs
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&q); err != nil {
		return tools.ToolResult{IsError: true, Content: "Argumentos inválidos para plugin_builder."}, nil
	}
	i := t.inventory()
	if i == nil {
		return tools.ToolResult{}, errors.New("inventário de plugins indisponível")
	}
	workspace, _ := invocationctx.Workspace(ctx)
	i = i.WithBuilderProjectDirectory(func() string { return workspace })
	admit, err := t.capture(ctx)
	if err != nil {
		return tools.ToolResult{}, err
	}
	var result any
	switch q.Action {
	case "list":
		result, err = i.Projects(ctx)
	case "resources":
		switch q.Kind {
		case "contextRules":
			result, err = i.BuilderRules(ctx)
		case "tasklists":
			var lists []database.TaskList
			lists, err = database.GetAllTaskListsWithContext(ctx)
			options := make([]plugins.BuilderOption, 0, len(lists))
			for _, list := range lists {
				options = append(options, plugins.BuilderOption{Slug: list.ID, Name: list.Title, Description: list.Slug})
			}
			result = options
		case "skills":
			result = i.BuilderSkillNames()
		case "profiles":
			result = i.BuilderProfileNames()
		case "jobs":
			result, err = i.BuilderJobs(ctx)
		case "providers":
			result, err = i.BuilderProviders(ctx)
		case "mcpServers":
			options, lookupErr := i.BuilderMCPServers(ctx)
			for n := range options {
				if options[n].Type == "stdio" && options[n].UnavailableReason == "" {
					options[n].UnavailableReason = "selectDistributionInBuilder"
				}
			}
			result, err = options, lookupErr
		case "sourceComponents":
			result, err = i.BuilderSourceComponents(ctx, false)
		default:
			return tools.ToolResult{IsError: true, Content: "Tipo de recurso indisponível."}, nil
		}
	case "create", "update", "get", "preview":
		var project plugins.BuilderProject
		if q.Action == "create" {
			if q.ID != "" || q.Revision != 0 {
				return tools.ToolResult{IsError: true, Content: "Um projeto novo não recebe id nem revisão."}, nil
			}
		} else {
			project, err = i.Project(ctx, q.ID)
			if err != nil {
				return tools.ToolResult{}, err
			}
			if q.Action != "get" && project.Revision != q.Revision {
				return tools.ToolResult{}, errors.New("PLUGIN_PROJECT_CHANGED")
			}
		}
		switch q.Action {
		case "get":
			result = project
		case "create", "update":
			if len(q.Selection) == 0 || q.Selection[0] != '{' {
				return tools.ToolResult{IsError: true, Content: "Informe os campos da seleção."}, nil
			}
			// Maps are replaced as a whole, like slices. Omitted fields keep their values.
			var fields map[string]json.RawMessage
			if err := json.Unmarshal(q.Selection, &fields); err != nil {
				return tools.ToolResult{}, err
			}
			for key := range fields {
				switch key {
				case "tasklists":
					project.Selection.TaskLists = nil
				case "contextRules":
					project.Selection.ContextRules = nil
				case "name", "description", "version", "jobs", "profiles", "skills", "providers", "mcpServers", "sourceComponents":
				default:
					return tools.ToolResult{IsError: true, Content: "Campo de seleção desconhecido."}, nil
				}
			}
			selection := json.NewDecoder(bytes.NewReader(q.Selection))
			selection.DisallowUnknownFields()
			if err := selection.Decode(&project.Selection); err != nil {
				return tools.ToolResult{IsError: true, Content: "Seleção inválida."}, nil
			}
			if err := ctx.Err(); err != nil {
				return tools.ToolResult{}, err
			}
			saved, saveErr := i.SaveProject(ctx, project, func(tx *gorm.DB, commit func() error) error {
				return admit(tx, func() error {
					tools.PublishAuthorizationApproval(ctx)
					return commit()
				})
			})
			if saveErr != nil {
				return tools.ToolResult{}, saveErr
			}
			// A admissão no commit autoriza o recibo. A seleção completa depende de acesso atual.
			if ctx.Err() != nil || admit.Check() != nil {
				receipt, err := json.Marshal(struct {
					ID       string `json:"id"`
					Revision int    `json:"revision"`
				}{saved.ID, saved.Revision})
				return tools.ToolResult{Content: string(receipt)}, err
			}
			body, err := json.Marshal(saved)
			return tools.ToolResult{Content: string(body)}, err
		case "preview":
			_, snapshot, buildErr := i.BuildPackage(ctx, project.Selection)
			if buildErr != nil && strings.HasPrefix(buildErr.Error(), "PLUGIN_BUILDER_DISTRIBUTION:") {
				return tools.ToolResult{IsError: true, Content: "Selecione a pasta de distribuição do servidor MCP local no editor do Builder para exportar este projeto."}, nil
			}
			if buildErr != nil {
				return tools.ToolResult{}, buildErr
			}
			files := make([]string, 0, len(snapshot.Files))
			for file := range snapshot.Files {
				files = append(files, file)
			}
			slices.Sort(files)
			result = struct {
				ID       string   `json:"id"`
				Revision int      `json:"revision"`
				Digest   string   `json:"digest"`
				Files    []string `json:"files"`
			}{project.ID, project.Revision, snapshot.Digest, files}
		}
	default:
		return tools.ToolResult{IsError: true, Content: "Ação desconhecida."}, nil
	}
	if err != nil {
		return tools.ToolResult{}, err
	}
	if err := ctx.Err(); err != nil {
		return tools.ToolResult{}, err
	}
	out, err := json.Marshal(result)
	if err != nil {
		return tools.ToolResult{}, err
	}
	if err := admit.Check(); err != nil {
		return tools.ToolResult{}, err
	}
	return tools.ToolResult{Content: string(out)}, nil
}
