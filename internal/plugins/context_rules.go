package plugins

import (
	"context"
	"errors"
	"path"
	"strings"

	"assistente/internal/contextrules"
	"assistente/internal/pluginpackage"
)

func cursorRuleFile(entry string) bool {
	return strings.HasPrefix(entry, "rules/") || strings.HasPrefix(entry, ".cursor/rules/")
}

func packageFileRule(snapshot *pluginpackage.LocalSnapshot, entry string) (contextrules.Rule, bool) {
	if snapshot.Manifest.Format != pluginpackage.Cursor || !cursorRuleFile(entry) || path.Ext(entry) != ".mdc" {
		return contextrules.Rule{}, false
	}
	r, err := contextrules.ParseCursor(entry, snapshot.Files[entry])
	return r, err == nil
}

func unsupportedCursorRule(snapshot *pluginpackage.LocalSnapshot, entry string) bool {
	if !cursorRuleFile(entry) {
		return false
	}
	_, supported := packageFileRule(snapshot, entry)
	return !supported
}

// ContextRules discovers candidates from the same installed snapshot and
// component availability shown by the package preview.
func (i *Inventory) ContextRules(ctx context.Context) ([]contextrules.Rule, error) {
	installations, err := i.List(ctx)
	if err != nil {
		return nil, err
	}
	var problem error
	var rules []contextrules.Rule
	for _, row := range installations {
		if row.Disabled {
			continue
		}
		snap, err := i.installedSnapshot(ctx, row.ID, row.Digest)
		if err != nil {
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			problem = errors.Join(problem, err)
			continue
		}
		if snap.Manifest.Format != pluginpackage.Cursor && snap.Manifest.Format != pluginpackage.AgentPlugins {
			continue
		}
		for _, c := range DiscoverComponents(snap) {
			if c.Kind != "contextRule" || c.Reason != "" {
				continue
			}
			r, err := contextrules.ParseCursor(c.Entry, snap.Files[c.Entry])
			if err != nil {
				continue
			}
			r.Source = row.ID
			r.SourceLabel = row.Name + " (" + row.Origin + ")"
			r.Origin = contextrules.Plugin
			r.ID = contextrules.PluginRuleID(row.ID, c.Entry, row.HookGeneration)
			r.Digest = row.Digest
			rules = append(rules, r)
		}
	}
	return rules, problem
}
