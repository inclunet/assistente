// Package plugincatalog interprets publisher indices without fetching or executing plugins.
package plugincatalog

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"

	"os"
	"path"
	"path/filepath"
	"regexp"
	"strings"
	"unicode/utf8"

	"assistente/internal/pluginpackage"
)

type Format string

const (
	Claude  Format = "claude-code"
	Cursor  Format = "cursor"
	Codex   Format = "codex"
	Copilot Format = pluginpackage.CopilotCLI
)

var indices = []struct {
	format Format
	file   string
}{
	{Claude, ".claude-plugin/marketplace.json"}, {Cursor, ".cursor-plugin/marketplace.json"}, {Codex, ".agents/plugins/marketplace.json"},
	{Copilot, "marketplace.json"}, {Copilot, ".plugin/marketplace.json"}, {Copilot, ".github/plugin/marketplace.json"},
}
var identifier = regexp.MustCompile("^[a-z0-9][a-z0-9._-]{0,127}$")

type Entry struct {
	Products       []string `json:"products,omitempty"`
	Category       string   `json:"category,omitempty"`
	Authentication string   `json:"authentication,omitempty"`
	Installation   string   `json:"installation,omitempty"`
	Name           string   `json:"name"`
	Description    string   `json:"description,omitempty"`
	Version        string   `json:"version,omitempty"`
	Author         string   `json:"author,omitempty"`
	License        string   `json:"license,omitempty"`
	Path           string   `json:"path,omitempty"`
	SourceKind     string   `json:"sourceKind"`
	Diagnostic     string   `json:"diagnostic,omitempty"`
}
type Index struct {
	Format  Format  `json:"format"`
	Name    string  `json:"name"`
	Entries []Entry `json:"entries"`
}

// ArchivePrefix prefers a catalog in the root to a common wrapper directory.
func ArchivePrefix(archive *pluginpackage.Archive) string {
	for _, index := range indices {
		if archive.Has(index.file) {
			return ""
		}
	}
	wrapper := archive.Wrapper()
	if strings.EqualFold(wrapper, ".git/") {
		return ""
	}
	return wrapper
}

// IndexDirectory resolves a native picker selection to its marketplace root.
func IndexDirectory(filename string) (string, error) {
	if !filepath.IsAbs(filename) {
		return "", fs.ErrInvalid
	}
	selected, err := os.Stat(filename)
	if err != nil {
		return "", err
	}
	if !selected.Mode().IsRegular() {
		return "", fs.ErrInvalid
	}
	var matchedRoot string
	longest := 0
	for _, index := range indices {
		root := filename
		for range strings.Split(index.file, "/") {
			root = filepath.Dir(root)
		}
		candidate := filepath.Join(root, filepath.FromSlash(index.file))
		if strings.EqualFold(candidate, filename) {
			info, err := os.Stat(candidate)
			if err == nil && len(index.file) > longest && os.SameFile(selected, info) {
				matchedRoot, longest = root, len(index.file)
			}
		}
	}
	if matchedRoot != "" {
		return matchedRoot, nil
	}
	return "", errors.New("PLUGIN_REPOSITORY_INDEX_PATH")
}

// ReadSelectedRoot rejects a picker selection shadowed by a higher priority index.
func ReadSelectedRoot(root *os.Root, selected string) ([]Index, error) {
	matched := selected == ""
	attempted := false
	indices, err := ReadIndices(func(name string) ([]byte, error) {
		raw, err := pluginpackage.ReadFile(root, name, 10<<20)
		if strings.EqualFold(name, selected) {
			attempted = true
			matched = err == nil
		}
		return raw, err
	})
	if err == nil && !matched {
		if attempted {
			return nil, errors.New("PLUGIN_REPOSITORY_INDEX_PATH")
		}
		return nil, errors.New("PLUGIN_REPOSITORY_INDEX_SUPERSEDED")
	}
	return indices, err
}

var ErrCatalogNotFound = errors.New("PLUGIN_CATALOG_NOT_FOUND")

func ReadIndices(read func(string) ([]byte, error)) ([]Index, error) {
	var result []Index
	found := map[Format]bool{}
	for _, index := range indices {
		if found[index.format] {
			continue
		}
		raw, err := read(index.file)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, err
		}
		parsed, err := Decode(index.format, raw)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", index.file, err)
		}
		found[index.format] = true
		result = append(result, parsed)
	}
	if len(result) == 0 {
		return nil, ErrCatalogNotFound
	}
	return result, nil
}

func portablePath(value string) (string, bool) {
	value = strings.TrimPrefix(value, "./")
	if value == "." || !fs.ValidPath(value) || strings.ContainsAny(value, "\\:\x00") {
		return "", false
	}
	for _, part := range strings.Split(value, "/") {
		if strings.EqualFold(part, ".git") {
			return "", false
		}
	}
	_, err := filepath.Localize(value)
	return value, err == nil
}

// externalGitRoot accepts complete repositories only. Extra source fields can
// select a different revision or directory and must never silently use HEAD.
func externalGitRoot(format Format, kind string, raw json.RawMessage) (string, bool) {
	if format != Claude && format != Copilot {
		return "", false
	}
	var fields map[string]string
	if json.Unmarshal(raw, &fields) != nil || len(fields) != 2 {
		return "", false
	}
	switch kind {
	case "github":
		owner, repo, ok := strings.Cut(fields["repo"], "/")
		if !ok || !githubComponent.MatchString(owner) || !githubRepository.MatchString(repo) || repo == "." || repo == ".." {
			return "", false
		}
		return "https://github.com/" + owner + "/" + repo + ".git", true
	case "url":
		u, err := RemoteURL(fields["url"])
		if err != nil || u.Path == "/" {
			return "", false
		}
		u.Host = AddressHost(u, false)
		return u.String(), true
	}
	return "", false
}

// PackageIdentity identifies the package independently of how the request was
// authorized. Path retains its explicit port for the actual network request.
func (e Entry) PackageIdentity() string {
	if e.SourceKind != "github" && e.SourceKind != "url" {
		return e.Path
	}
	u, err := RemoteURL(e.Path)
	if err != nil {
		return e.Path
	}
	u.Host = AddressHost(u, true)
	if u.Host == "github.com" && u.RawPath == "" {
		owner, repo, ok := strings.Cut(strings.TrimPrefix(strings.TrimSuffix(u.Path, "/"), "/"), "/")
		if ok && githubComponent.MatchString(owner) && githubRepository.MatchString(repo) {
			u.Path = "/" + strings.ToLower(owner) + "/" + strings.TrimSuffix(strings.ToLower(repo), ".git") + ".git"
		}
	}
	return u.String()
}

var githubRepository = regexp.MustCompile("^[A-Za-z0-9._-]+$")
var githubComponent = regexp.MustCompile("^[A-Za-z0-9_-][A-Za-z0-9._-]*$")

func Decode(format Format, raw []byte) (Index, error) {
	var doc struct {
		Name     string
		Owner    struct{ Name string }
		Metadata struct{ PluginRoot string }
		Plugins  []struct {
			Name        string
			Source      json.RawMessage
			Version     string
			Description string
			Author      struct{ Name string }
			License     string
			Category    string
			Policy      struct {
				Products       []string
				Installation   string
				Authentication string
			}
		}
	}
	if format != Claude && format != Cursor && format != Codex && format != Copilot {
		return Index{}, errors.New("unsupported catalog format")
	}
	if len(raw) > 10<<20 || !utf8.Valid(raw) || json.Unmarshal(raw, &doc) != nil || !identifier.MatchString(doc.Name) || doc.Plugins == nil || len(doc.Plugins) > 10000 || format != Codex && strings.TrimSpace(doc.Owner.Name) == "" {
		return Index{}, errors.New("invalid marketplace")
	}
	var declared struct{ Plugins []map[string]json.RawMessage }
	if err := json.Unmarshal(raw, &declared); err != nil {
		return Index{}, err
	}
	prefix := ""
	if doc.Metadata.PluginRoot != "" {
		var ok bool
		prefix, ok = portablePath(doc.Metadata.PluginRoot)
		if !ok {
			return Index{}, errors.New("invalid pluginRoot")
		}
	}
	result := Index{Format: format, Name: doc.Name, Entries: make([]Entry, 0, len(doc.Plugins))}
	seen := map[string]bool{}
	for pos, src := range doc.Plugins {
		if !identifier.MatchString(src.Name) || seen[src.Name] {
			return Index{}, errors.New("invalid or duplicate plugin name")
		}
		seen[src.Name] = true
		entry := Entry{Name: src.Name, Version: src.Version, Description: src.Description, Author: src.Author.Name, License: src.License, SourceKind: "local", Category: src.Category}
		if format == Codex {
			entry.Authentication = src.Policy.Authentication
			entry.Installation = src.Policy.Installation
			entry.Products = src.Policy.Products
		}
		var dir string
		if err := json.Unmarshal(src.Source, &dir); err != nil {
			var spec struct {
				Source string
				Path   string
			}
			if json.Unmarshal(src.Source, &spec) != nil {
				return Index{}, errors.New("invalid plugin source")
			}
			entry.SourceKind = spec.Source
			if format == Cursor && spec.Source == "" {
				entry.SourceKind = "local"
			}
			if entry.SourceKind == "local" {
				dir = spec.Path
			} else if location, ok := externalGitRoot(format, entry.SourceKind, src.Source); ok {
				entry.Path = location
			} else {
				entry.Diagnostic = "source"
			}
		}
		if (format == Claude && dir == ".") || (format == Copilot && (dir == "." || dir == "./")) {
			entry.Diagnostic = "source"
		}
		if entry.Diagnostic == "" && entry.SourceKind == "local" {
			cleaned, ok := portablePath(dir)
			if !ok || format == Codex && !strings.HasPrefix(dir, "./") {
				return Index{}, errors.New("invalid plugin path")
			}
			switch {
			case format == Claude && strings.HasPrefix(dir, "./"):
				entry.Path = cleaned
			case format == Claude && (prefix == "" || strings.Contains(dir, "/")):
				return Index{}, errors.New("invalid Claude plugin source")
			case format == Codex:
				entry.Path = cleaned
			default:
				entry.Path = path.Join(prefix, cleaned)
			}
		}
		if format == Codex && ((src.Policy.Installation != "AVAILABLE" && src.Policy.Installation != "INSTALLED_BY_DEFAULT") || (src.Policy.Authentication != "ON_INSTALL" && src.Policy.Authentication != "ON_USE") || src.Policy.Products != nil || strings.TrimSpace(src.Category) == "") {
			entry.Diagnostic = "policy"
		}
		for _, field := range []string{"skills", "commands", "agents", "rules", "hooks", "mcpServers", "variables", "userConfig", "dependencies", "strict", "lspServers", "outputStyles", "channels", "monitors", "themes", "workflows"} {
			if field == "strict" && format == Copilot && string(declared.Plugins[pos][field]) == "true" {
				continue
			}
			if field == "strict" && format == Claude && (string(declared.Plugins[pos][field]) == "true" || string(declared.Plugins[pos][field]) == "false") {
				continue
			}
			if _, ok := declared.Plugins[pos][field]; ok && entry.Diagnostic == "" {
				entry.Diagnostic = "configuration"
				break
			}
		}
		result.Entries = append(result.Entries, entry)
	}
	return result, nil
}
