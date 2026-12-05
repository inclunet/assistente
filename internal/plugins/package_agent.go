package plugins

import (
	"errors"
	"path"
	"slices"
	"strings"
	"unicode/utf8"

	"assistente/internal/pluginpackage"
	"assistente/internal/subagent"
	"gopkg.in/yaml.v3"
)

var errAgentTooLarge = errors.New("arquivo de agente acima do limite")

const maxPackageAgentBytes = 32 << 10

// readPackageAgent maps the supported definition to the native run contract.
// The caller supplies the user's task separately from the package instructions.
func readPackageAgent(format, entry string, raw []byte) (subagent.RunParams, string, error) {
	var run subagent.RunParams
	invalid := errors.New("definição de agente inválida")
	unsupported := errors.New("configuração de agente sem suporte")
	if len(raw) > maxPackageAgentBytes {
		return run, "", errAgentTooLarge
	}
	if !utf8.Valid(raw) {
		return run, "", invalid
	}
	lines := strings.Split(strings.ReplaceAll(string(raw), "\r\n", "\n"), "\n")
	if len(lines) < 3 || lines[0] != "---" {
		return run, "", invalid
	}
	end := 1
	for end < len(lines) && strings.TrimRight(lines[end], " \t") != "---" {
		end++
	}
	if end == len(lines) {
		return run, "", invalid
	}
	var fields map[string]any
	if err := yaml.Unmarshal([]byte(strings.Join(lines[1:end], "\n")), &fields); err != nil {
		return run, "", invalid
	}
	name, _ := fields["name"].(string)
	description, _ := fields["description"].(string)
	run.AgentInstructions = strings.TrimSpace(strings.Join(lines[end+1:], "\n"))
	if _, present := fields["name"]; !present && (format == pluginpackage.Cursor || format == pluginpackage.CopilotCLI) {
		name = strings.TrimSuffix(path.Base(entry), path.Ext(entry))
		if format == pluginpackage.CopilotCLI {
			name = strings.TrimSuffix(name, ".agent")
		}
	}
	if strings.TrimSpace(name) == "" {
		return run, "name", invalid
	}
	if _, present := fields["description"]; (present || format != pluginpackage.Cursor) && strings.TrimSpace(description) == "" {
		return run, "description", invalid
	}
	if run.AgentInstructions == "" {
		return run, "instructions", invalid
	}
	// Claude expands these placeholders when it loads an agent's Markdown.
	// The native delegation does not expose host directories to the agent.
	variables := []string{"${CLAUDE_PLUGIN_ROOT}", "${CLAUDE_PLUGIN_DATA}", "${CLAUDE_PROJECT_DIR}"}
	if format == pluginpackage.Cursor {
		variables = append(variables, "${CURSOR_PLUGIN_ROOT}")
	}
	for _, variable := range variables {
		if strings.Contains(run.AgentInstructions, variable) {
			return run, variable, unsupported
		}
	}
	run.Title = name
	for key, value := range fields {
		switch key {
		case "name", "description":
		case "model":
			model, ok := value.(string)
			if !ok || model == "" {
				return run, key, invalid
			}
			if format == pluginpackage.CopilotCLI || model != "inherit" {
				return run, key, unsupported
			}
			run.Model = model
		case "readonly", "is_background":
			if format != pluginpackage.Cursor {
				return run, key, unsupported
			}
			enabled, ok := value.(bool)
			if !ok {
				return run, key, invalid
			}
			if enabled {
				if key == "is_background" {
					return run, key, unsupported
				}
				run.Tools = []string{"read_file", "grep_search"}
			}
		case "disable-model-invocation", "user-invocable", "infer":
			if key == "infer" && format == pluginpackage.CopilotCLI {
				if _, present := fields["disable-model-invocation"]; present {
					continue
				}
			}
			enabled, ok := value.(bool)
			if format != pluginpackage.CopilotCLI || !ok || enabled != (key != "disable-model-invocation") {
				return run, key, unsupported
			}
		case "tools":
			if format != pluginpackage.ClaudeCode && format != pluginpackage.CopilotCLI {
				return run, key, unsupported
			}
			var names []string
			switch list := value.(type) {
			case string:
				names = strings.Split(list, ",")
			case []any:
				for _, item := range list {
					n, ok := item.(string)
					if !ok {
						return run, key, invalid
					}
					names = append(names, n)
				}
			default:
				return run, key, invalid
			}
			if format == pluginpackage.CopilotCLI && len(names) == 1 && strings.TrimSpace(names[0]) == "*" {
				continue
			}
			run.Tools = make([]string, 0, len(names))
			for _, n := range names {
				var tool string
				n = strings.TrimSpace(n)
				if format == pluginpackage.CopilotCLI {
					switch strings.ToLower(n) {
					case "read", "notebookread":
						n = "Read"
					case "search", "grep", "glob":
						for _, tool := range []string{"grep_search", "search_files"} {
							if !slices.Contains(run.Tools, tool) {
								run.Tools = append(run.Tools, tool)
							}
						}
						continue
					default:
						return run, key, unsupported
					}
				}
				switch n {
				case "Read":
					tool = "read_file"
				case "Grep":
					tool = "grep_search"
				default:
					return run, key, unsupported
				}
				run.Tools = append(run.Tools, tool)
			}
		default:
			return run, key, unsupported
		}
	}
	return run, "", nil
}
