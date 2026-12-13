package plugin

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"strings"

	"assistente/internal/commandsecurity"
	"assistente/internal/plugincatalog"
	"assistente/internal/plugins"
	"assistente/internal/tools"
	"assistente/internal/tools/filesystem"
)

type RepositoryChange struct {
	Action, Origin, Kind string
	Authenticated        bool
}

type Repository struct {
	inventory func() *plugins.Inventory
	capture   func(context.Context) (commandsecurity.Admission, error)
	confirm   func(context.Context, RepositoryChange) error
}

func NewRepository(inventory func() *plugins.Inventory, capture func(context.Context) (commandsecurity.Admission, error), confirm func(context.Context, RepositoryChange) error) *Repository {
	return &Repository{inventory, capture, confirm}
}
func (*Repository) Name() string { return "plugin_repository" }
func (*Repository) Description() string {
	return "Manage the invoking account's plugin stores. List stores and inspect catalog variants with offset and limit. Continue with next_offset, passing the returned revision to get. Add a Git or HTTPS URL, local folder, marketplace index or ZIP. Use the store ID and current revision for refresh and removal. Removing a source preserves installed plugins. Set authenticated only for an HTTPS or Git source using the account's configured credential."
}
func (*Repository) CatalogMetadata() tools.CatalogMetadata {
	return tools.CatalogMetadata{Category: "app", Class: "app_tool", Package: "plugins", Risk: "write"}
}
func (*Repository) Parameters() json.RawMessage {
	return json.RawMessage(`{"type":"object","additionalProperties":false,"required":["action"],"properties":{"action":{"type":"string","enum":["list","get","add","refresh","remove"]},"id":{"type":"string"},"revision":{"type":"string"},"kind":{"type":"string","enum":["https","git","folder","index","zip"]},"origin":{"type":"string"},"offset":{"type":"integer","minimum":0},"limit":{"type":"integer","minimum":1,"maximum":50},"authenticated":{"type":"boolean"}}}`)
}

type storeSummary struct {
	Origin   string `json:"origin"`
	ID       string `json:"id"`
	Revision string `json:"revision"`
	Name     string `json:"name"`
}

func summarizeStore(row plugins.Repository) storeSummary {
	origin := filepath.Base(row.Origin)
	if strings.HasPrefix(row.Origin, "https://") {
		origin = row.Origin
	}
	summary := storeSummary{ID: row.ID, Revision: row.Revision, Origin: origin, Name: origin}
	if len(row.Indices) > 0 && row.Indices[0].Name != "" {
		summary.Name = row.Indices[0].Name
	}
	return summary
}

func (t *Repository) Execute(ctx context.Context, raw json.RawMessage) (tools.ToolResult, error) {
	var q struct {
		Action, ID, Revision, Kind, Origin string
		Offset, Limit                      int
		Authenticated                      bool
	}
	if err := json.Unmarshal(raw, &q); err != nil {
		return tools.ToolResult{}, err
	}
	i := t.inventory()
	if i == nil {
		return tools.ToolResult{}, errors.New("inventário indisponível")
	}
	i = i.WithRepositoryRead(filesystem.ResolveReadPath)
	admit, err := t.capture(ctx)
	if err != nil {
		return tools.ToolResult{}, err
	}
	if err := admit.Check(); err != nil {
		return tools.ToolResult{}, err
	}
	result := any(map[string]bool{"saved": true})
	switch q.Action {
	case "add":
		if q.Origin == "" {
			return tools.ToolResult{}, errors.New("informe a origem da loja")
		}
		switch q.Kind {
		case "https", "git":
			if _, err := plugincatalog.RemoteURL(q.Origin); err != nil {
				return tools.ToolResult{}, err
			}
		case "folder", "index", "zip":
			q.Origin, err = filesystem.InvocationPath(ctx, q.Origin)
			if err != nil {
				return tools.ToolResult{}, err
			}
			if q.Authenticated {
				return tools.ToolResult{}, errors.New("credencial só se aplica às lojas remotas")
			}
		default:
			return tools.ToolResult{}, errors.New("tipo de loja inválido")
		}
		if err := t.confirm(ctx, RepositoryChange{Action: "add", Origin: q.Origin, Kind: q.Kind, Authenticated: q.Authenticated}); err != nil {
			return tools.ToolResult{}, err
		}
		switch q.Kind {
		case "https":
			err = i.SaveRemoteRepository(ctx, q.Origin, q.Authenticated, admit)
		case "git":
			err = i.SaveGitRepository(ctx, q.Origin, q.Authenticated, admit)
		case "folder":
			err = i.SaveRepository(ctx, q.Origin, "", "", admit)
		case "zip":
			err = i.AddRepositoryZIP(ctx, q.Origin, "", admit)
		case "index":
			err = i.AddRepositoryIndex(ctx, q.Origin, admit)
		}
	case "list", "get", "refresh", "remove":
		rows, lookupErr := i.Repositories(ctx)
		if lookupErr != nil {
			return tools.ToolResult{}, lookupErr
		}
		var row *plugins.Repository
		if q.Action == "list" {
			list := make([]storeSummary, 0, len(rows))
			for _, r := range rows {
				list = append(list, summarizeStore(r))
			}
			result = catalogPage(list, q.Offset, q.Limit)
			break
		}
		for n := range rows {
			if rows[n].ID == q.ID {
				row = &rows[n]
				break
			}
		}
		if row == nil {
			return tools.ToolResult{}, errors.New("loja indisponível nesta conta")
		}
		if q.Action == "get" {
			if q.Revision != "" && q.Revision != row.Revision {
				return tools.ToolResult{}, plugins.ErrInstallationChanged
			}
			type variant struct {
				Format plugincatalog.Format `json:"format"`
				Name   string               `json:"name"`
			}
			var entries []variant
			for _, index := range row.Indices {
				for _, entry := range index.Entries {
					entries = append(entries, variant{index.Format, entry.Name})
				}
			}
			result = struct {
				storeSummary
				page[variant]
			}{summarizeStore(*row), catalogPage(entries, q.Offset, q.Limit)}
			break
		}
		if q.Revision != row.Revision {
			return tools.ToolResult{}, plugins.ErrInstallationChanged
		}
		if q.Action == "remove" {
			if err = t.confirm(ctx, RepositoryChange{Action: "remove", Origin: row.Origin}); err == nil {
				err = i.RemoveRepository(ctx, row.ID, row.Revision, admit)
			}
		} else {
			err = i.SaveRepository(ctx, "", row.ID, row.Revision, admit)
		}
	default:
		return tools.ToolResult{}, errors.New("ação de loja desconhecida")
	}
	if err != nil {
		return tools.ToolResult{}, err
	}
	if q.Action == "list" || q.Action == "get" {
		if err := ctx.Err(); err != nil {
			return tools.ToolResult{}, err
		}
		if err := admit.Check(); err != nil {
			return tools.ToolResult{}, err
		}
	}
	body, err := json.Marshal(result)
	return tools.ToolResult{Content: string(body)}, err
}

type page[T any] struct {
	Items      []T `json:"items"`
	Total      int `json:"total"`
	NextOffset int `json:"next_offset,omitempty"`
}

func catalogPage[T any](items []T, offset, limit int) page[T] {
	if limit <= 0 {
		limit = 20
	}
	start := min(max(offset, 0), len(items))
	end := start + min(len(items)-start, limit, 50)
	result := page[T]{Items: items[start:end], Total: len(items)}
	if result.Items == nil {
		result.Items = []T{}
	}
	if end < len(items) {
		result.NextOffset = end
	}
	return result
}
