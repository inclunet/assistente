package plugins

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"assistente/internal/database"
	"assistente/internal/mcp"
	"gorm.io/gorm"
)

// Usa a validação e a comparação do instalador para oferecer apenas definições
// que podem ser reconstruídas na conta de destino.
func builderMCPDeclaration(row database.MCPServer) (json.RawMessage, bool) {
	transport := row.Transport
	if transport == string(mcp.TransportStreamable) {
		transport = "streamable-http"
	}
	raw, err := json.Marshal(map[string]string{"type": transport, "url": row.URL})
	if err != nil || strings.TrimSpace(row.Slug) == "" || strings.EqualFold(strings.TrimSpace(row.Slug), "native") {
		return nil, false
	}
	config, reason := portableMCP(raw)
	if reason != "" {
		return nil, false
	}
	token, err := matchMCP(row, config)
	return raw, err == nil && token != ""
}

func (i *Inventory) BuilderMCPServers(ctx context.Context) ([]BuilderOption, error) {
	owner, err := database.RequireUserID(ctx)
	if err != nil {
		return nil, err
	}
	var rows []database.MCPServer
	if err := i.db.WithContext(ctx).Where("user_id = ?", owner).Order("slug").Find(&rows).Error; err != nil {
		return nil, err
	}
	options := []BuilderOption{}
	for _, row := range rows {
		option := BuilderOption{Slug: row.Slug, Name: row.Name, Description: row.Description}
		if _, ok := builderMCPDeclaration(row); !ok {
			switch {
			case row.Transport == string(mcp.TransportStdio):
				option.UnavailableReason = "transport"
			case row.AuthType != "" && row.AuthType != string(mcp.AuthNone):
				option.UnavailableReason = "authentication"
			default:
				option.UnavailableReason = "configuration"
			}
		}
		options = append(options, option)
	}
	return options, nil
}

func buildMCPFile(ctx context.Context, tx *gorm.DB, slugs []string) ([]byte, error) {
	owner, err := database.RequireUserID(ctx)
	if err != nil {
		return nil, err
	}
	servers := make(map[string]json.RawMessage, len(slugs))
	for _, slug := range slugs {
		if _, dup := servers[slug]; dup {
			return nil, errors.New("PLUGIN_BUILDER_KEY")
		}
		var row database.MCPServer
		err := tx.Where("user_id=? AND slug=?", owner, slug).Take(&row).Error
		if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, err
		}
		raw, ok := builderMCPDeclaration(row)
		if err != nil || !ok {
			return nil, fmt.Errorf("PLUGIN_BUILDER_MCP_UNAVAILABLE:%s", slug)
		}
		servers[slug] = raw
	}
	return json.MarshalIndent(map[string]any{"$schema": mcpPackageSchema, "mcpServers": servers}, "", "  ")
}
