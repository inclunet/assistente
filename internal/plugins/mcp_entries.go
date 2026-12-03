package plugins

import (
	"assistente/internal/pluginpackage"
	"encoding/json"
	"strings"
)

const mcpPackageSchema = "https://agent-plugins.org/schemas/1.0.0/mcp.schema.json"

// mcpEntries normalizes only documented, lossless transport aliases. Unknown
// fields stay on the entry so a constraint cannot disappear before validation.
func mcpEntries(snapshot *pluginpackage.LocalSnapshot) (string, map[string]json.RawMessage, bool) {
	if snapshot.Manifest.Format == pluginpackage.GeminiCLI {
		const file = "gemini-extension.json"
		var manifest map[string]json.RawMessage
		if json.Unmarshal(snapshot.Files[file], &manifest) != nil {
			return file, nil, true
		}
		raw, exists := manifest["mcpServers"]
		if !exists {
			return "", nil, false
		}
		var servers map[string]json.RawMessage
		if json.Unmarshal(raw, &servers) != nil || servers == nil {
			return file, nil, true
		}
		for id, raw := range servers {
			var config map[string]json.RawMessage
			if json.Unmarshal(raw, &config) != nil || config == nil {
				servers[id] = nil
				continue
			}
			_, sse := config["url"]
			_, stream := config["httpUrl"]
			_, stdio := config["command"]
			_, explicitType := config["type"]
			var transport string
			switch {
			case explicitType:
			case sse && !stream && !stdio:
				transport = "sse"
			case stream && !sse && !stdio:
				transport = "streamable-http"
				config["url"] = config["httpUrl"]
				delete(config, "httpUrl")
			case stdio && !sse && !stream:
				transport = "stdio"
			}
			if transport == "" {
				servers[id] = nil
				continue
			}
			config["type"], _ = json.Marshal(transport)
			servers[id], _ = json.Marshal(config)
		}
		return file, servers, true
	}
	name := "mcp.json"
	format := snapshot.Manifest.Format
	vendor := format != "" && format != pluginpackage.AgentPlugins
	if format == pluginpackage.ClaudeCode || format == pluginpackage.Codex || format == pluginpackage.CopilotCLI {
		name = ".mcp.json"
	}
	if format == pluginpackage.CopilotCLI {
		if snapshot.Manifest.MCPFile != "" {
			name = snapshot.Manifest.MCPFile
		} else if _, primary := snapshot.Files[name]; !primary {
			if _, fallback := snapshot.Files[".github/mcp.json"]; fallback {
				name = ".github/mcp.json"
			}
		}
	}
	raw, exists := snapshot.Files[name]
	if !exists {
		if snapshot.Manifest.MCPFile != "" {
			return name, nil, true
		}
		for entry := range snapshot.Files {
			if strings.HasPrefix(entry, name+"/") {
				return name, nil, true
			}
		}
		return "", nil, false
	}
	var fields map[string]json.RawMessage
	if json.Unmarshal(raw, &fields) != nil {
		return name, nil, true
	}
	var servers map[string]json.RawMessage
	_, wrapped := fields["mcpServers"]
	if format == pluginpackage.ClaudeCode && !wrapped {
		servers = fields
	} else if json.Unmarshal(fields["mcpServers"], &servers) != nil || servers == nil {
		return name, nil, true
	}
	if _, declaresSchema := fields["$schema"]; !vendor || declaresSchema {
		var schema string
		if len(fields) != 2 || !wrapped || json.Unmarshal(fields["$schema"], &schema) != nil || schema != mcpPackageSchema {
			return name, nil, true
		}
		// An explicit schema selects portable validation even in an ecosystem
		// manifest. Keep the server name for a precise per-component diagnostic.
		if vendor {
			for id, raw := range servers {
				if _, valid := mcpTransport(raw, pluginpackage.AgentPlugins); !valid {
					servers[id] = nil
				}
			}
		}
		return name, servers, true
	}
	if wrapped && len(fields) != 1 {
		return name, nil, true
	}
	for id, entry := range servers {
		var cfg map[string]json.RawMessage
		if json.Unmarshal(entry, &cfg) != nil || cfg == nil {
			continue
		}
		var transport string
		if rawType, ok := cfg["type"]; ok {
			if json.Unmarshal(rawType, &transport) != nil {
				continue
			}
		} else if _, hasCommand := cfg["command"]; hasCommand {
			transport = "stdio"
		} else if _, hasURL := cfg["url"]; hasURL {
			transport = "streamable-http"
		}
		if transport == "http" {
			transport = "streamable-http"
		}
		cfg["type"], _ = json.Marshal(transport)
		servers[id], _ = json.Marshal(cfg)
	}
	return name, servers, true
}
