package contextrules

import (
	"context"
	"errors"
	"html"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"assistente/internal/contextprovider"
	"assistente/internal/tools/invocationctx"
)

const providerName = "file_rules"
const defaultBudget = 4000

type Provider struct{ Catalog Catalog }

func (Provider) Name() string { return providerName }

func (Provider) Metadata() contextprovider.ProviderMetadata {
	return contextprovider.ProviderMetadata{Name: providerName, DisplayName: "File rules", Description: "Project-wide instructions and rules for files involved in the turn.", DefaultEnabled: true, DefaultBudget: defaultBudget}
}

func (p Provider) Build(ctx context.Context, req contextprovider.BuildRequest) ([]contextprovider.Block, error) {
	root, _ := invocationctx.Workspace(ctx)
	if !filepath.IsAbs(root) {
		root = ""
		if len(req.AttachmentNames) == 0 {
			return nil, nil
		}
	}
	var names []string
	if req.Surface != nil && req.Surface.Type == "editor" {
		if name, ok := req.Surface.State["filePath"].(string); ok {
			names = append(names, name)
		}
	}
	for _, match := range fileMention.FindAllStringSubmatch(req.CurrentUserText, -1) {
		name := match[1]
		if name == "" {
			name = strings.TrimRight(match[2], ".,;:!?")
		}
		if strings.HasPrefix(name, "assistente://") {
			u, err := url.Parse(name)
			if err != nil || u.Host != "editor" || u.Path != "/open" {
				continue
			}
			name = u.Query().Get("file")
		}
		names = append(names, name)
	}
	return p.Catalog.projectBlocks(ctx, root, names, req.Budget(providerName, defaultBudget), nil, req.AttachmentNames)
}

// Quoted paths may contain spaces. Only existing project files are eligible.
var fileMention = regexp.MustCompile("`([^`\\r\\n]+)`|([^\\s`()<>\"']*[./\\\\][^\\s`()<>\"']*[^\\s`()<>\"'.,;:!?])")

func (c Catalog) projectBlocks(ctx context.Context, directory string, names []string, budget int, used map[string]bool, attachments []string) ([]contextprovider.Block, error) {
	if directory == "" && len(attachments) == 0 {
		return nil, nil
	}
	var root *os.Root
	var err, openErr error
	if directory != "" {
		root, openErr = os.OpenRoot(directory)
	}
	if root != nil {
		defer func() { _ = root.Close() }()
	} else {
		names = nil
	}
	var files []string
	seen := make(map[string]bool)
	for _, name := range names {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if filepath.IsAbs(name) {
			name, err = filepath.Rel(directory, name)
			if err != nil {
				continue
			}
		}
		name = filepath.Clean(name)
		if name == "." || !filepath.IsLocal(name) || !fs.ValidPath(filepath.ToSlash(name)) {
			continue
		}
		if seen[name] {
			continue
		}
		seen[name] = true
		if info, err := root.Stat(name); err == nil && info.Mode().IsRegular() {
			files = append(files, filepath.ToSlash(name))
		}
	}
	mode := turnRules
	if len(files) == 0 && len(attachments) == 0 {
		mode = projectWideRules
	}
	rules, err := c.rules(ctx, directory, root, mode)
	if err != nil && rules == nil {
		return nil, err
	}
	var blocks []contextprovider.Block
	for _, rule := range rules {
		if rule.Disabled || used[rule.ID] {
			continue
		}
		projectWide := root != nil && rule.Origin == Repository && len(rule.Patterns) == 0
		if projectWide || slices.ContainsFunc(files, func(file string) bool { return matches(rule, file) }) ||
			slices.ContainsFunc(attachments, func(name string) bool { return matchesAttachment(rule, name) }) {
			content := "<file_rule patterns=\"" + html.EscapeString(strings.Join(rule.Patterns, ", ")) + "\">\n" + html.EscapeString(rule.Instructions) + "\n</file_rule>"
			if projectWide {
				content = "<project_rule>\n" + html.EscapeString(rule.Instructions) + "\n</project_rule>"
			}
			size := contextprovider.RuneLen(content)
			if size <= budget {
				blocks = append(blocks, contextprovider.Block{Provider: providerName, Name: rule.ID, Volatility: contextprovider.VolatilityTurnDynamic, Content: content})
				budget -= size
			}
		}
	}
	return blocks, errors.Join(err, openErr)
}
