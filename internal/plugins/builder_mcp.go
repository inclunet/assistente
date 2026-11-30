package plugins

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"strings"

	"assistente/internal/database"
	"assistente/internal/mcp"
	"assistente/internal/pluginpackage"
	"assistente/internal/portability"
	"gorm.io/gorm"
)

// Usa a validação e a comparação do instalador para oferecer apenas definições
// que podem ser reconstruídas na conta de destino.
func builderMCPDeclaration(row database.MCPServer) (json.RawMessage, bool) {
	transport := row.Transport
	if transport == string(mcp.TransportStreamable) {
		transport = "streamable-http"
	}
	fields := map[string]any{"type": transport, "url": row.URL}
	switch mcp.AuthType(row.AuthType) {
	case mcp.AuthBasic:
		fields["headers"] = map[string]string{"Authorization": packageBasicHeader}
	case mcp.AuthBearer:
		fields["headers"] = map[string]string{"Authorization": packageBearerHeader}
	}
	raw, err := json.Marshal(fields)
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

func (i *Inventory) remoteDeclaration(ctx context.Context, row database.MCPServer) (json.RawMessage, *portability.MCPServerExport, bool) {
	if !row.OAuthManaged || row.AuthType != string(mcp.AuthOAuth2PKCE) || i.projectOAuth == nil {
		raw, ok := builderMCPDeclaration(row)
		return raw, nil, ok
	}
	public, err := i.projectOAuth(ctx, row)
	if err != nil {
		return nil, nil, false
	}
	row.AuthType, row.OAuthManaged, row.OAuthAuthorizationID = string(mcp.AuthNone), false, ""
	raw, ok := builderMCPDeclaration(row)
	return raw, &public, ok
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
		if builderLocalMCP(row) {
			option.Type = "stdio"
		} else if _, _, ok := i.remoteDeclaration(ctx, row); !ok {
			switch {
			case row.Transport == string(mcp.TransportStdio) && row.Env != "" && row.Env != "{}" && row.Env != "null":
				option.UnavailableReason = "environment"
			case row.AuthType != "" && row.AuthType != string(mcp.AuthNone):
				option.UnavailableReason = "authentication"
			default:
				option.UnavailableReason = "configuration"
			}
		}
		if option.UnavailableReason == "" && (row.AuthType == string(mcp.AuthBasic) || row.AuthType == string(mcp.AuthBearer) || row.AuthType == string(mcp.AuthOAuth2PKCE)) {
			option.Type = row.AuthType
		}
		options = append(options, option)
	}
	return options, nil
}

func (i *Inventory) buildMCPFile(ctx context.Context, tx *gorm.DB, slugs []string, sources map[string]MCPDistribution, files map[string][]byte, total *int, extension *nativeResources) ([]byte, error) {
	owner, err := database.RequireUserID(ctx)
	if err != nil {
		return nil, err
	}
	servers := make(map[string]json.RawMessage, len(slugs))
	keys := builderResourceKeys(slugs, "server")
	for _, slug := range slugs {
		if _, dup := servers[slug]; dup {
			return nil, errors.New("PLUGIN_BUILDER_KEY")
		}
		var row database.MCPServer
		err := tx.Where("user_id=? AND slug=?", owner, slug).Take(&row).Error
		if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, err
		}
		raw, public, ok := i.remoteDeclaration(ctx, row)
		if err == nil && builderLocalMCP(row) {
			src, found := sources[slug]
			if !found {
				return nil, fmt.Errorf("PLUGIN_BUILDER_DISTRIBUTION:%s", slug)
			}
			raw, err = src.packageServer(row, keys[slug], files, total)
			if err != nil {
				return nil, fmt.Errorf("PLUGIN_BUILDER_MCP_UNAVAILABLE:%s", slug)
			}
			ok = true
		}
		if err != nil || !ok {
			return nil, fmt.Errorf("PLUGIN_BUILDER_MCP_UNAVAILABLE:%s", slug)
		}
		if public != nil {
			if extension.MCPOAuth == nil {
				extension.MCPOAuth = make(map[string]portability.MCPServerExport)
			}
			extension.MCPOAuth[slug] = *public
		}
		servers[slug] = raw
	}
	return json.MarshalIndent(map[string]any{"$schema": mcpPackageSchema, "mcpServers": servers}, "", "  ")
}

// MCPDistribution is captured by the backend's native picker and never deserialized from a builder request.
type MCPDistribution struct{ Directory, RootID string }

func CaptureMCPDistribution(dir string) (MCPDistribution, error) {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return MCPDistribution{}, err
	}
	defer func() { _ = root.Close() }()
	id, err := pluginpackage.RootIdentity(root)
	return MCPDistribution{Directory: dir, RootID: id}, err
}

func builderLocalMCP(row database.MCPServer) bool {
	cfg, err := mcp.ConfigFromServerRecord(row)
	return err == nil && cfg.Transport == mcp.TransportStdio && cfg.Command != "" && cfg.AuthType == mcp.AuthNone && len(cfg.Env) == 0 && strings.TrimSpace(row.Slug) != "" && !strings.EqualFold(row.Slug, "native")
}

func (src MCPDistribution) packageServer(row database.MCPServer, key string, files map[string][]byte, total *int) (json.RawMessage, error) {
	root, err := os.OpenRoot(src.Directory)
	if err != nil {
		return nil, err
	}
	defer func() { _ = root.Close() }()
	id, err := pluginpackage.RootIdentity(root)
	if err != nil || id != src.RootID {
		return nil, ErrPackageChanged
	}
	assets, err := pluginpackage.DistributionFiles(root, int64(31<<20-*total))
	if err != nil {
		return nil, err
	}
	cfg, err := mcp.ConfigFromServerRecord(row)
	if err != nil {
		return nil, err
	}
	prefix := path.Join("servers", key)
	portable := func(value string, program bool) (string, error) {
		option := ""
		if !program && strings.HasPrefix(value, "-") {
			if flag, arg, split := strings.Cut(value, "="); split {
				option = flag + "="
				value = arg
			} else {
				// A flag without an equals sign may embed a path using
				// runtime-specific syntax (-I/path, /LIBPATH, etc.).
				// A path separator makes that form ambiguous.
				if strings.ContainsAny(value, `/\`) {
					return "", ErrComponentUnavailable
				}
				return value, nil
			}
		}
		absolute := filepath.IsAbs(value)
		if absolute {
			rel, err := filepath.Rel(src.Directory, value)
			if err != nil || !filepath.IsLocal(rel) {
				return "", ErrComponentUnavailable
			}
			value = "./" + filepath.ToSlash(rel)
		}
		entry := path.Clean(strings.ReplaceAll(value, `\`, "/"))
		_, file := assets[entry]
		isPath := absolute || strings.HasPrefix(value, "./") || strings.HasPrefix(value, `.\`) || strings.HasPrefix(value, "../") || strings.HasPrefix(value, `..\`) || program && strings.ContainsAny(value, `/\`)
		if isPath || !program && file && strings.Contains(value, `\`) {
			if !program && entry == "." {
				return option + ".", nil
			}
			dir := false
			if !program && !file {
				for name := range assets {
					if strings.HasPrefix(name, entry+"/") {
						dir = true
						break
					}
				}
			}
			if !file && !dir {
				return "", ErrComponentUnavailable
			}
			if program {
				return "./" + path.Join(prefix, entry), nil
			}
			return option + "./" + entry, nil
		}
		if strings.Contains(value, src.Directory) || strings.Contains(value, `:\`) || strings.HasPrefix(value, `\`) {
			return "", ErrComponentUnavailable
		}
		return option + value, nil
	}
	cmd, err := portable(cfg.Command, true)
	if err != nil {
		return nil, err
	}
	args := make([]string, 0, len(cfg.Args))
	for _, arg := range cfg.Args {
		value, err := portable(arg, false)
		if err != nil {
			return nil, err
		}
		args = append(args, value)
	}
	raw, err := json.Marshal(map[string]any{"type": "stdio", "command": cmd, "args": args, "cwd": "./" + prefix})
	if err != nil {
		return nil, err
	}
	if len(assets) == 0 {
		return nil, ErrComponentUnavailable
	}
	for name, data := range assets {
		files[path.Join(prefix, name)] = data
		*total += len(data)
	}
	return raw, nil
}
