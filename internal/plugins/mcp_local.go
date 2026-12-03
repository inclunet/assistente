package plugins

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"assistente/internal/authorization"
	"assistente/internal/database"
	"assistente/internal/mcp"
	"assistente/internal/pluginpackage"
	"assistente/internal/portability"
	"gorm.io/gorm"
)

type localMCPDefinition struct {
	Command string            `json:"command"`
	Args    []string          `json:"args"`
	Env     map[string]string `json:"env"`
	CWD     string            `json:"cwd"`
}

func localMCP(snap *pluginpackage.LocalSnapshot, raw json.RawMessage) (localMCPDefinition, string) {
	var def localMCPDefinition
	if transport, valid := mcpTransport(raw, snap.Manifest.Format); !valid || transport != "stdio" || json.Unmarshal(raw, &def) != nil {
		return def, "invalid"
	}
	def.Command = packageCommand(def.Command, snap.Manifest.Format)
	if entry, bundled := strings.CutPrefix(def.Command, "./"); bundled {
		if _, ok := snap.Files[entry]; !ok {
			return def, "missingPackageFile"
		}
	}
	def.CWD = normalizePackageRoot(def.CWD, snap.Manifest.Format)
	if _, err := def.process("package-root", "package-data", snap.Manifest.Format); err != nil {
		return def, "configuration"
	}
	return def, ""
}

// Decode once per catalog; a malformed OAuth declaration cannot fall back to
// an anonymous connection.
func packagedOAuth(snap *pluginpackage.LocalSnapshot) (map[string]portability.MCPServerExport, bool) {
	raw := snap.Manifest.Extensions[nativeExtension]
	if len(raw) == 0 {
		return nil, true
	}
	var fields map[string]json.RawMessage
	if json.Unmarshal(raw, &fields) != nil || fields["mcpOAuth"] == nil {
		return nil, true
	}
	def, valid := readNativeResources(raw)
	if valid && def.MCPOAuth != nil {
		return def.MCPOAuth, true
	}
	// Decode only the affected names when the contract is rejected. A partial
	// typed decode must not silently turn an invalid declaration into AuthNone.
	var affected map[string]json.RawMessage
	if json.Unmarshal(fields["mcpOAuth"], &affected) != nil || affected == nil {
		return nil, false
	}
	clients := make(map[string]portability.MCPServerExport, len(affected))
	for name := range affected {
		clients[name] = portability.MCPServerExport{}
	}
	return clients, false
}

func packagedConfig(snap *pluginpackage.LocalSnapshot, raw json.RawMessage, name string, clients map[string]portability.MCPServerExport, validClients bool) (mcp.ServerConfig, string) {
	transport, _ := mcpTransport(raw, snap.Manifest.Format)
	if snap.Manifest.Format == pluginpackage.GeminiCLI {
		var options map[string]json.RawMessage
		if err := json.Unmarshal(raw, &options); err != nil {
			return mcp.ServerConfig{}, "invalid"
		}
		for _, key := range []string{"excludeTools", "includeTools", "timeout"} {
			if options[key] != nil {
				preview, _ := portableMCP(raw)
				return mcp.ServerConfig{URL: preview.URL}, "gemini." + key
			}
		}
		if transport == "stdio" {
			return mcp.ServerConfig{}, "transport"
		}
	}
	client, hasClient := clients[name]
	if (!validClients && (clients == nil || hasClient)) || (transport == "stdio" && hasClient) {
		return mcp.ServerConfig{}, "configuration"
	}
	if transport != "stdio" {
		if snap.Manifest.Format == pluginpackage.ClaudeCode {
			var fields map[string]json.RawMessage
			if json.Unmarshal(raw, &fields) == nil && fields["oauth"] != nil {
				if hasClient {
					return mcp.ServerConfig{}, "configuration"
				}
				var external struct {
					ClientID     string `json:"clientId"`
					CallbackPort int    `json:"callbackPort"`
					Scopes       string `json:"scopes"`
				}
				decoder := json.NewDecoder(strings.NewReader(string(fields["oauth"])))
				decoder.DisallowUnknownFields()
				if decoder.Decode(&external) != nil {
					return mcp.ServerConfig{}, "configuration"
				}
				delete(fields, "oauth")
				raw, _ = json.Marshal(fields)
				cfg, reason := portableMCP(raw)
				if reason != "" || cfg.AuthType != mcp.AuthNone {
					return cfg, "configuration"
				}
				client = portability.MCPServerExport{Slug: name, Transport: string(cfg.Transport), URL: cfg.URL, AuthType: string(mcp.AuthOAuth2PKCE), OAuth2ClientID: external.ClientID, OAuth2CallbackHost: "localhost", OAuth2CallbackPort: external.CallbackPort, OAuth2Scopes: strings.Fields(external.Scopes)}
				hasClient = true
			}
		}
		cfg, reason := portableMCP(raw)
		if reason != "" || !hasClient {
			return cfg, reason
		}
		if cfg.AuthType != mcp.AuthNone || cfg.URL != client.URL || cfg.Transport != mcp.TransportType(client.Transport) || name != client.Slug || mcp.ValidatePortableOAuth(client) != nil {
			return cfg, "configuration"
		}
		applyPublicOAuth(&cfg, client)
		return cfg, ""
	}
	def, reason := localMCP(snap, raw)
	if reason != "" {
		return mcp.ServerConfig{}, reason
	}
	return mcp.ServerConfig{Transport: mcp.TransportPackageStdio, Command: def.Command, Args: def.Args, Env: def.Env, AuthType: mcp.AuthNone, Enabled: true}, ""
}

// PrepareLocalMCP uses installed bytes only. No process exists during authorization.
func (i *Inventory) PrepareLocalMCP(ctx context.Context, cfg mcp.ServerConfig, confirm func(context.Context, authorization.PluginMCP, string, string, []string) error) (mcp.LocalProcess, error) {
	owner, err := database.RequireUserID(ctx)
	if err != nil || owner != cfg.UserID || cfg.ID == "" || confirm == nil {
		return mcp.LocalProcess{}, ErrComponentUnavailable
	}
	var row struct{ InstallationID, Digest, ComponentKey, Name string }
	err = i.db.WithContext(ctx).Table("plugin_mcp_bindings AS b").Select("b.installation_id,b.digest,b.component_key,p.name").Joins("JOIN plugin_installations p ON p.id=b.installation_id AND p.digest=b.digest").Where("p.user_id=? AND p.disabled=? AND b.server_id=?", owner, false, cfg.ID).Order("b.consumer_only, b.installation_id").Take(&row).Error
	if err != nil {
		return mcp.LocalProcess{}, err
	}
	snap, err := i.installedSnapshot(ctx, row.InstallationID, row.Digest)
	if err != nil {
		return mcp.LocalProcess{}, err
	}
	_, servers, _ := mcpEntries(snap)
	def, reason := localMCP(snap, servers[strings.TrimPrefix(row.ComponentKey, "mcp/")])
	if reason != "" {
		return mcp.LocalProcess{}, ErrComponentUnavailable
	}
	id := authorization.PluginMCP{InstallationID: row.InstallationID, Digest: row.Digest, ServerID: cfg.ID, Component: row.ComponentKey}
	if err := confirm(ctx, id, row.Name, def.Command, def.Args); err != nil {
		return mcp.LocalProcess{}, err
	}
	entry, bundled := strings.CutPrefix(def.Command, "./")
	if !bundled {
		entry = ""
	}
	root, err := snap.Materialize(ctx, "plugin-mcp", entry)
	if err != nil {
		return mcp.LocalProcess{}, err
	}
	clean := func() error { return os.RemoveAll(root) }
	var dataDir string
	err = database.WithSQLiteImmediateTransaction(ctx, i.db, "plugins.mcp.data.open", func(tx *gorm.DB) error {
		var volume database.PluginMCPData
		if err := tx.Where("user_id=? AND installation_id=? AND component_key=? AND state='bound'", owner, row.InstallationID, row.ComponentKey).Take(&volume).Error; err != nil {
			return err
		}
		var err error
		dataDir, err = mcpDataDirectory(volume.VolumeID, true)
		return err
	})
	if err != nil {
		return mcp.LocalProcess{}, errors.Join(err, clean())
	}
	launch, err := def.process(root, dataDir, snap.Manifest.Format)
	if err != nil {
		return mcp.LocalProcess{}, errors.Join(err, clean())
	}
	launch.Validate = func(checkCtx context.Context) error {
		if err := checkCtx.Err(); err != nil {
			return err
		}
		decision, err := authorization.NewRepository(func() *gorm.DB { return i.db }).PackagedMCPDecision(database.WithUserID(checkCtx, owner), id)
		if err != nil {
			return err
		}
		if decision.Effect == "deny" {
			return ErrComponentUnavailable
		}
		return nil
	}
	launch.Cleanup = clean
	return launch, nil
}
func (d localMCPDefinition) process(root, dataDir, format string) (mcp.LocalProcess, error) {
	expand := func(s string) (string, error) {
		s = strings.ReplaceAll(s, "${PLUGIN_ROOT}", root)
		s = strings.ReplaceAll(s, "${PLUGIN_DATA}", dataDir)
		if format == pluginpackage.ClaudeCode {
			s = strings.ReplaceAll(s, "${CLAUDE_PLUGIN_DATA}", dataDir)
		}
		if format == pluginpackage.ClaudeCode || format == pluginpackage.Cursor {
			s = strings.ReplaceAll(s, "${CLAUDE_PLUGIN_ROOT}", root)
		}
		if format == pluginpackage.Cursor {
			s = strings.ReplaceAll(s, "${CURSOR_PLUGIN_ROOT}", root)
		}
		if strings.Contains(s, "${") || strings.ContainsRune(s, 0) {
			return "", fmt.Errorf("variável ou caminho MCP indisponível")
		}
		return s, nil
	}
	launch := mcp.LocalProcess{Command: d.Command, Directory: root, Env: map[string]string{"PLUGIN_ROOT": root, "PLUGIN_DATA": dataDir}}
	if format == pluginpackage.ClaudeCode {
		launch.Env["CLAUDE_PLUGIN_DATA"] = dataDir
	}
	if format == pluginpackage.Cursor || format == pluginpackage.ClaudeCode {
		launch.Env["CLAUDE_PLUGIN_ROOT"] = root
	}
	if format == pluginpackage.Cursor {
		launch.Env["CURSOR_PLUGIN_ROOT"] = root
	}
	if entry, ok := strings.CutPrefix(d.Command, "./"); ok {
		launch.Command = filepath.Join(root, filepath.FromSlash(entry))
	}
	for _, arg := range d.Args {
		value, err := expand(arg)
		if err != nil {
			return launch, err
		}
		launch.Args = append(launch.Args, value)
	}
	for key, value := range d.Env {
		for reserved := range launch.Env {
			if strings.EqualFold(reserved, key) {
				return launch, ErrComponentUnavailable
			}
		}
		if strings.ContainsAny(key, "=\x00") || key == "" {
			return launch, ErrComponentUnavailable
		}
		expanded, err := expand(value)
		if err != nil {
			return launch, err
		}
		launch.Env[key] = expanded
	}
	if d.CWD != "" {
		cwd, err := expand(d.CWD)
		if err != nil {
			return launch, err
		}
		if !filepath.IsAbs(cwd) {
			cwd = filepath.Join(root, filepath.FromSlash(cwd))
		}
		launch.Directory = cwd
	}
	return launch, nil
}

func applyPublicOAuth(cfg *mcp.ServerConfig, client portability.MCPServerExport) {
	cfg.AuthType = mcp.AuthOAuth2PKCE
	cfg.OAuthManaged = true
	cfg.OAuth2ClientID = client.OAuth2ClientID
	cfg.OAuth2TokenURL, cfg.OAuth2AuthURL = client.OAuth2TokenURL, client.OAuth2AuthURL
	cfg.OAuth2RegistrationURL, cfg.OAuth2DeviceAuthURL = client.OAuth2RegistrationURL, client.OAuth2DeviceAuthURL
	cfg.OAuth2CallbackHost, cfg.OAuth2CallbackPort = client.OAuth2CallbackHost, client.OAuth2CallbackPort
	cfg.OAuth2Scopes = client.OAuth2Scopes
}
