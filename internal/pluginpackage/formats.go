package pluginpackage

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"sort"
	"strings"
	"unicode/utf8"
)

const (
	AgentPlugins = "agent-plugins"
	ClaudeCode   = "claude-code"
	Cursor       = "cursor"
	Codex        = "codex"
	CopilotCLI   = "copilot-cli"
	GeminiCLI    = "gemini-cli"
)

var manifestFiles = []struct{ name, format string }{
	{"plugin.json", AgentPlugins}, {".claude-plugin/plugin.json", ClaudeCode}, {".cursor-plugin/plugin.json", Cursor}, {".codex-plugin/plugin.json", Codex},
	{".plugin/plugin.json", CopilotCLI}, {".github/plugin/plugin.json", CopilotCLI}, {"gemini-extension.json", GeminiCLI},
}

var ErrMissingManifest = fmt.Errorf("PLUGIN_MANIFEST_MISSING: %w", fs.ErrNotExist)

// LocateManifest requires an unambiguous interpreter. Multiple package
// manifests require choosing an interpreter, since their policies can differ.
func LocateManifest(read func(string) ([]byte, error)) (string, []byte, Manifest, []string, error) {
	var selected, format string
	var contents []byte
	for _, file := range manifestFiles {
		if format == CopilotCLI && file.format == CopilotCLI && file.name != ".plugin/plugin.json" {
			continue // The legacy .plugin location takes precedence over .github/plugin.
		}
		raw, err := read(file.name)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return "", nil, Manifest{}, nil, err
		}
		if file.format == AgentPlugins {
			var fields map[string]json.RawMessage
			if json.Unmarshal(raw, &fields) == nil && fields != nil && fields["$schema"] == nil {
				selected, format, contents = file.name, CopilotCLI, raw
				continue
			}
		}
		if selected != "" && !(format == CopilotCLI && file.format == CopilotCLI) {
			return "", nil, Manifest{}, nil, errors.New("PLUGIN_FORMAT_AMBIGUOUS")
		}
		selected, format, contents = file.name, file.format, raw
		// Standard packages historically allowed additional ecosystem overlays.
		if format == AgentPlugins {
			break
		}
	}
	if selected == "" {
		return "", nil, Manifest{}, nil, ErrMissingManifest
	}
	if format == AgentPlugins {
		m, w, err := decodeManifest(contents)
		m.Format = format
		return selected, contents, m, w, err
	}
	m, w, err := decodeVendorManifest(format, contents)
	return selected, contents, m, w, err
}
func decodeVendorManifest(format string, raw []byte) (Manifest, []string, error) {
	var m Manifest
	m.Format = format
	var fields map[string]json.RawMessage
	if !utf8.Valid(raw) || json.Unmarshal(raw, &fields) != nil || fields == nil {
		return m, nil, errors.New("invalid plugin manifest")
	}
	get := func(key string, dst *string) error {
		if v, ok := fields[key]; ok && (string(v) == "null" || json.Unmarshal(v, dst) != nil) {
			return fmt.Errorf("invalid manifest field %s", key)
		}
		return nil
	}
	for key, dst := range map[string]*string{"name": &m.Name, "description": &m.Description, "version": &m.Version, "license": &m.License} {
		if err := get(key, dst); err != nil {
			return m, nil, err
		}
	}
	if !manifestName.MatchString(m.Name) || strings.Contains(m.Name, "..") || strings.Contains(m.Name, "--") {
		return m, nil, errors.New("invalid plugin name")
	}
	if v, ok := fields["author"]; ok {
		if json.Unmarshal(v, &m.Author) != nil && json.Unmarshal(v, &m.Author.Name) != nil {
			return m, nil, errors.New("invalid author")
		}
	}
	if format == GeminiCLI && strings.TrimSpace(m.Version) == "" {
		return m, nil, errors.New("missing extension version")
	}
	var warnings []string
	for key := range fields {
		if format == GeminiCLI {
			switch key {
			case "name", "version", "description", "mcpServers":
				continue
			}
			m.Unmapped = append(m.Unmapped, key)
			warnings = append(warnings, "unknown manifest field: "+key)
			continue
		}
		switch key {
		case "hooks":
			if format == Codex {
				m.HookDeclaration = fields[key]
				continue
			}
		case "agents":
			if format == ClaudeCode || format == Cursor {
				paths, valid := declaredAgentPaths(format, fields[key])
				m.AgentFiles = paths
				if !valid {
					m.Unmapped = append(m.Unmapped, key)
					warnings = append(warnings, "invalid agents declaration")
				}
				continue
			}
		case "metadata":
			if format == ClaudeCode {
				var object map[string]json.RawMessage
				if json.Unmarshal(fields[key], &object) == nil && object != nil {
					continue
				}
			}
		case "skills":
			m.DeclaresSkills = true
			var dir string
			if err := json.Unmarshal(fields[key], &dir); err != nil && format == CopilotCLI {
				var paths []string
				if json.Unmarshal(fields[key], &paths) == nil && len(paths) == 1 {
					dir = paths[0]
				}
			}
			if strings.TrimSuffix(strings.TrimPrefix(dir, "./"), "/") == "skills" {
				continue
			}
		case "mcpServers":
			var file string
			if format == CopilotCLI && json.Unmarshal(fields[key], &file) == nil {
				name := strings.TrimPrefix(file, "./")
				if name == ".mcp.json" || name == ".github/mcp.json" {
					m.MCPFile = name
					continue
				}
			}
			if json.Unmarshal(fields[key], &file) == nil && ((format == Cursor && strings.TrimPrefix(file, "./") == "mcp.json") || (format != Cursor && strings.TrimPrefix(file, "./") == ".mcp.json")) {
				continue
			}
		case "name", "version", "description", "author", "license", "homepage", "repository", "keywords", "interface", "logo", "icon", "documentationUrl", "supportUrl", "privacyPolicyUrl", "termsOfServiceUrl", "category", "displayName":
			continue
		}
		m.Unmapped = append(m.Unmapped, key)
		warnings = append(warnings, "unknown manifest field: "+key)
	}
	sort.Strings(m.Unmapped)
	sort.Strings(warnings)
	return m, warnings, nil
}

// An explicit declaration replaces the default directory, even if malformed.
func declaredAgentPaths(format string, raw json.RawMessage) (map[string]bool, bool) {
	files := map[string]bool{}
	var paths []string
	var single string
	if json.Unmarshal(raw, &single) == nil && single != "" {
		paths = []string{single}
	} else if json.Unmarshal(raw, &paths) != nil || paths == nil {
		return files, false
	}
	if len(paths) > maxEntries {
		return files, false
	}
	for _, item := range paths {
		name, relative := strings.CutPrefix(item, "./")
		validate := name
		if format == Cursor {
			validate = strings.TrimSuffix(name, "/")
		} else if !relative || !strings.HasSuffix(name, ".md") {
			return map[string]bool{}, false
		}
		if validate == "." || !fs.ValidPath(validate) || strings.ContainsAny(name, "\\:\x00") {
			return map[string]bool{}, false
		}
		files[name] = true
	}
	return files, true
}

// CapturedManifest selects the interpreter using only the retained revision.
func CapturedManifest(files map[string][]byte) (string, Manifest, []string, error) {
	name, _, manifest, warnings, err := LocateManifest(func(name string) ([]byte, error) {
		if raw, ok := files[name]; ok {
			if len(raw) > 1<<20 {
				return nil, ErrTooLarge
			}
			return raw, nil
		}
		return nil, fs.ErrNotExist
	})
	return name, manifest, warnings, err
}
