package plugins

import (
	"assistente/internal/pluginpackage"
	"bytes"
	"encoding/json"
	"io/fs"
	"path"
	"slices"
	"strings"
)

const mcpPackageSchema = "https://agent-plugins.org/schemas/1.0.0/mcp.schema.json"

// mcpEntries normalizes only documented, lossless transport aliases. Unknown
// fields stay on the entry so a constraint cannot disappear before validation.
func mcpEntries(snapshot *pluginpackage.LocalSnapshot) (string, map[string]json.RawMessage, bool) {
	if entries, _, ok := claudeMCPDeclarations(snapshot); ok {
		return ".claude-plugin/plugin.json", entries, true
	}
	return defaultMCPEntries(snapshot)
}

func defaultMCPEntries(snapshot *pluginpackage.LocalSnapshot) (string, map[string]json.RawMessage, bool) {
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
	return name, readMCPEntries(raw, format, vendor, false), true
}

func readMCPEntries(raw []byte, format string, vendor, inline bool) map[string]json.RawMessage {
	var fields map[string]json.RawMessage
	if json.Unmarshal(raw, &fields) != nil {
		return nil
	}
	var servers map[string]json.RawMessage
	_, wrapped := fields["mcpServers"]
	if wrapped && format == pluginpackage.ClaudeCode && !inline && fields["$schema"] == nil {
		var candidate map[string]json.RawMessage
		if json.Unmarshal(fields["mcpServers"], &candidate) == nil {
			for _, key := range []string{"url", "command", "type"} {
				var literal string
				if data := candidate[key]; len(data) > 0 && json.Unmarshal(data, &literal) == nil && literal != "" {
					wrapped = false
					break
				}
			}
		}
	}
	if inline {
		wrapped = false
	}
	if format == pluginpackage.ClaudeCode && !wrapped {
		servers = fields
	} else if json.Unmarshal(fields["mcpServers"], &servers) != nil || servers == nil {
		return nil
	}
	if _, declaresSchema := fields["$schema"]; !vendor || declaresSchema && !inline {
		var schema string
		if len(fields) != 2 || !wrapped || json.Unmarshal(fields["$schema"], &schema) != nil || schema != mcpPackageSchema {
			return nil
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
		return servers
	}
	if wrapped && len(fields) != 1 {
		return nil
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
	return servers
}

// O Claude carrega primeiro .mcp.json e aplica as declarações na ordem publicada.
// Se uma fonte não puder ser interpretada, a prévia conserva o diagnóstico do manifesto.
func claudeMCPDeclarations(snap *pluginpackage.LocalSnapshot) (map[string]json.RawMessage, map[string]string, bool) {
	const manifest = ".claude-plugin/plugin.json"
	if snap.Manifest.Format != pluginpackage.ClaudeCode || !slices.Contains(snap.Manifest.Unmapped, "mcpServers") {
		return nil, nil, false
	}
	var fields map[string]json.RawMessage
	if json.Unmarshal(snap.Files[manifest], &fields) != nil {
		return nil, nil, false
	}
	decl := bytes.TrimSpace(fields["mcpServers"])
	if len(decl) == 0 {
		return nil, nil, false
	}
	parts := []json.RawMessage{decl}
	if decl[0] == '[' && (json.Unmarshal(decl, &parts) != nil || len(parts) > 64) {
		return nil, nil, false
	}
	base, entries, exists := defaultMCPEntries(snap)
	if exists && entries == nil {
		return nil, nil, false
	}
	if entries == nil {
		entries = map[string]json.RawMessage{}
	}
	origins := map[string]string{}
	for key := range entries {
		origins[key] = base
	}
	seenFiles := map[string]bool{}
	// Percorrer de trás para frente resolve cada arquivo e cada nome somente na sua última ocorrência.
	resolved := map[string]json.RawMessage{}
	for n := len(parts) - 1; n >= 0; n-- {
		part := parts[n]
		source := manifest
		raw := []byte(part)
		if bytes.HasPrefix(bytes.TrimSpace(part), []byte{'"'}) {
			var name string
			if json.Unmarshal(part, &name) != nil {
				return nil, nil, false
			}
			file, ok := strings.CutPrefix(name, "./")
			if !ok || !fs.ValidPath(file) || strings.ContainsAny(file, "\\:\x00") || path.Ext(file) != ".json" {
				return nil, nil, false
			}
			if seenFiles[file] {
				continue
			}
			seenFiles[file] = true
			source = file
			raw = snap.Files[file]
		}
		servers := readMCPEntries(raw, pluginpackage.ClaudeCode, true, source == manifest && !bytes.HasPrefix(bytes.TrimSpace(part), []byte{'"'}))
		if servers == nil {
			return nil, nil, false
		}
		for key, config := range servers {
			if _, known := resolved[key]; known {
				continue
			}
			resolved[key] = config
			origins[key] = source
		}
	}
	for key, config := range resolved {
		entries[key] = config
	}
	return entries, origins, true
}
