package contextrules

import (
	"context"
	"errors"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"assistente/internal/logging"
	"assistente/internal/pluginpackage"
)

// ProjectRules reads only the conventional rules directory of the captured project.
func ProjectRules(ctx context.Context, project *os.Root) ([]Rule, error) {
	rules, err := project.OpenRoot(filepath.Join(".cursor", "rules"))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer func() { _ = rules.Close() }()
	var found []Rule
	remaining := 512
	var visit func(string) error
	visit = func(folder string) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		f, err := rules.Open(filepath.FromSlash(folder))
		if err != nil {
			return err
		}
		entries, err := f.ReadDir(remaining + 1)
		_ = f.Close()
		if err != nil && !errors.Is(err, io.EOF) {
			return err
		}
		if len(entries) > remaining {
			return pluginpackage.ErrTooLarge
		}
		remaining -= len(entries)
		for _, entry := range entries {
			name := path.Join(folder, entry.Name())
			if entry.IsDir() {
				if err := visit(name); err != nil {
					return err
				}
			} else if entry.Type().IsRegular() && path.Ext(name) == ".mdc" {
				raw, err := pluginpackage.ReadFile(rules, name, MaxDefinitionBytes)
				if err != nil {
					logging.Warnf(ctx, "context.rules", "Regra do projeto indisponível %q: %v", name, err)
					continue
				}
				rule, err := parseCursor(name, raw, true)
				if errors.Is(err, ErrUnsupported) {
					continue
				}
				if err != nil {
					logging.Warnf(ctx, "context.rules", "Regra do projeto inválida %q: %v", name, err)
					continue
				}
				found = append(found, rule)
			}
		}
		return nil
	}
	if err := visit("."); err != nil {
		return nil, err
	}
	slices.SortFunc(found, func(a, b Rule) int { return strings.Compare(a.Name, b.Name) })
	return found, nil
}
