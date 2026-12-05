package contextrules

import (
	"context"
	"path/filepath"

	"assistente/internal/contextprovider"
	"assistente/internal/tools/invocationctx"
)

// Turn supplies additional blocks when an authorized tool opens a file after
// the first model request. The agent loop owns it and consumes it sequentially.
type Turn struct {
	catalog   Catalog
	root      string
	remaining int
	used      map[string]bool
}

// NewTurn preserves the provider decision and budget from prompt preparation.
func (p Provider) NewTurn(ctx context.Context, req contextprovider.BuildRequest, blocks []contextprovider.Block) *Turn {
	root, ok := invocationctx.Workspace(ctx)
	if !ok || !filepath.IsAbs(root) || !req.Enabled(providerName) {
		return nil
	}
	t := &Turn{catalog: p.Catalog, root: root, remaining: req.Budget(providerName, defaultBudget), used: map[string]bool{}}
	t.consume(blocks)
	return t
}

func (t *Turn) consume(blocks []contextprovider.Block) []contextprovider.Block {
	var fresh []contextprovider.Block
	for _, b := range blocks {
		if b.Provider != providerName || t.used[b.Name] {
			continue
		}
		size := contextprovider.RuneLen(b.Content)
		if size > t.remaining {
			continue
		}
		t.used[b.Name] = true
		t.remaining -= size
		fresh = append(fresh, b)
	}
	return fresh
}

func (t *Turn) FilesRead(ctx context.Context, names []string) ([]contextprovider.Block, error) {
	if t == nil || t.remaining <= 0 || len(names) == 0 {
		return nil, nil
	}
	blocks, err := t.catalog.projectBlocks(ctx, t.root, names, t.remaining, t.used, nil)
	return t.consume(blocks), err
}

type turnKey struct{}

func WithTurn(ctx context.Context, t *Turn) context.Context {
	return context.WithValue(ctx, turnKey{}, t)
}

func FromTurn(ctx context.Context) *Turn {
	t, _ := ctx.Value(turnKey{}).(*Turn)
	return t
}
