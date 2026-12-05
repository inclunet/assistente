// Package contextrules provides file-scoped instructions for chat turns.
package contextrules

import (
	"errors"
	"io/fs"
	"path"
	"slices"
	"strings"
	"unicode/utf8"

	"assistente/internal/database"
	"assistente/internal/pathpattern"
	"gopkg.in/yaml.v3"
)

const MaxDefinitionBytes = 32 << 10

var ErrUnsupported = errors.New("regra sem suporte à aplicação por arquivo")
var ErrInvalid = errors.New("definição de regra inválida")

// Rule is independent of the catalog or file format that supplied it.
type Rule = database.ContextRule

func matches(r Rule, filename string) bool {
	if filename == "." || !fs.ValidPath(filename) || strings.Contains(filename, `\`) {
		return false
	}
	for _, pattern := range r.Patterns {
		if pathpattern.Match(strings.Split(pattern, "/"), filename) {
			return true
		}
	}
	return false
}

// Common uploads carry a display name, never proof of a project directory.
func matchesAttachment(rule Rule, name string) bool {
	if name == "" || name == "." || name == ".." || strings.ContainsAny(name, `/\`) {
		return false
	}
	for _, pattern := range rule.Patterns {
		base := strings.TrimPrefix(pattern, "**/")
		if strings.Contains(base, "/") {
			continue
		}
		if matched, _ := path.Match(base, name); matched {
			return true
		}
	}
	return false
}

// ParseCursor reads only file-scoped MDC rules. Other activation modes must
// remain identifiable to the caller rather than applying more broadly.
func ParseCursor(name string, raw []byte) (Rule, error) {
	return parseCursor(name, raw, false)
}

func parseCursor(name string, raw []byte, projectFile bool) (Rule, error) {
	if len(raw) > MaxDefinitionBytes || !utf8.Valid(raw) {
		return Rule{}, ErrInvalid
	}
	lines := strings.Split(strings.ReplaceAll(string(raw), "\r\n", "\n"), "\n")
	if lines[0] != "---" {
		return Rule{}, ErrUnsupported
	}
	end := 1
	for end < len(lines) && strings.TrimRight(lines[end], " \t") != "---" {
		end++
	}
	if end == len(lines) {
		return Rule{}, ErrInvalid
	}
	var fields map[string]any
	if err := yaml.Unmarshal([]byte(strings.Join(lines[1:end], "\n")), &fields); err != nil {
		return Rule{}, ErrInvalid
	}
	for key := range fields {
		switch key {
		case "description", "globs", "alwaysApply":
		default:
			return Rule{}, ErrUnsupported
		}
	}
	if value, found := fields["alwaysApply"]; found {
		always, ok := value.(bool)
		if !ok {
			return Rule{}, ErrInvalid
		}
		if always {
			if projectFile {
				return ruleBody(name, nil, strings.TrimSpace(strings.Join(lines[end+1:], "\n")))
			}
			return Rule{}, ErrUnsupported
		}
	}
	var patterns []string
	switch value := fields["globs"].(type) {
	case string:
		patterns = strings.Split(value, ",")
	case []any:
		for _, item := range value {
			p, ok := item.(string)
			if !ok {
				return Rule{}, ErrInvalid
			}
			patterns = append(patterns, p)
		}
	case nil:
		return Rule{}, ErrUnsupported
	default:
		return Rule{}, ErrInvalid
	}
	instructions := strings.TrimSpace(strings.Join(lines[end+1:], "\n"))
	rule, err := definition(name, patterns, instructions)
	if description, ok := fields["description"].(string); ok && len(description) <= 256 {
		rule.DisplayName = strings.TrimSpace(description)
	}
	return rule, err
}

// MarshalCursor writes the portable definition without local ownership or activation.
func MarshalCursor(rule Rule) ([]byte, error) {
	r, err := definition(rule.Name, slices.Clone(rule.Patterns), rule.Instructions)
	if err != nil {
		return nil, err
	}
	header, err := yaml.Marshal(map[string]any{"description": r.Name, "globs": r.Patterns, "alwaysApply": false})
	if err != nil {
		return nil, err
	}
	data := []byte("---\n" + string(header) + "---\n" + strings.TrimSpace(r.Instructions) + "\n")
	if len(data) > MaxDefinitionBytes {
		return nil, ErrInvalid
	}
	return data, nil
}

func definition(name string, patterns []string, instructions string) (Rule, error) {
	if len(patterns) == 0 {
		return Rule{}, ErrUnsupported
	}
	for i, p := range patterns {
		p = strings.TrimSpace(p)
		if p == "." || !fs.ValidPath(p) || strings.ContainsAny(p, `\{}`) {
			return Rule{}, ErrInvalid
		}
		for _, segment := range strings.Split(p, "/") {
			if _, err := path.Match(segment, ""); err != nil {
				return Rule{}, ErrInvalid
			}
		}
		patterns[i] = p
	}
	return ruleBody(name, patterns, instructions)
}

func ruleBody(name string, patterns []string, instructions string) (Rule, error) {
	if len(patterns) > 128 || strings.TrimSpace(name) == "" || len(name) > 256 || len(instructions) > MaxDefinitionBytes || strings.TrimSpace(instructions) == "" {
		return Rule{}, ErrInvalid
	}
	return Rule{Name: name, Patterns: patterns, Instructions: instructions}, nil
}
