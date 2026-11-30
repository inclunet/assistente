package plugins

import (
	"assistente/internal/pluginpackage"
	"strings"
	"testing"
)

func TestMCPTransportMatchesDeclaredShape(t *testing.T) {
	for _, raw := range []string{`{"type":"stdio","command":"/bin/example"}`, `{"type":"stdio","command":"cmd args"}`, `{"type":"stdio","command":"node","cwd":"${PLUGIN_DATA}/../outside"}`, `{"type":"sse","url":"relative"}`, `{"type":"streamable-http","url":"http://example.org/mcp"}`, `{"type":"sse","url":"https://user@example.org/#f"}`, `{"type":"sse","url":"https://example.org","headers":{"X-Test":"a","x-test":"b"}}`, `{"type":"sse","url":"https://example.org","headers":{"Bad Field":"x"}}`, `{"type":"stdio","command":42}`, `{"type":"stdio","command":"node","args":[null]}`, `{"type":"stdio","command":"node","env":{"PLUGIN_ROOT":"x"}}`, `{"type":"stdio","command":"node","cwd":"/"}`, `{"type":"sse","url":true}`, `{"type":"sse","url":"http://localhost","headers":{"x":null}}`, `{"type":"streamable-http","url":"http://localhost","args":[]}`, `{"type":"custom"}`} {
		if _, valid := mcpTransport([]byte(raw), pluginpackage.AgentPlugins); valid {
			t.Fatal(raw)
		}
	}
	for _, raw := range []string{`{"type":"stdio","command":"node","args":["x"],"cwd":"./src","env":{"A":"b"}}`, `{"type":"sse","url":"https://example.org","headers":{"X":"example"}}`, `{"type":"streamable-http","url":"http://localhost"}`} {
		if transport, valid := mcpTransport([]byte(raw), pluginpackage.AgentPlugins); !valid || transport == "" {
			t.Fatal(raw)
		}
	}
}

func TestDiscoverRejectsMCPEnvelopeAndKeepsIndependentSkill(t *testing.T) {
	for _, raw := range []string{
		`{"$schema":"https://agent-plugins.org/schemas/1.0.0/mcp.schema.json","McpServers":{}}`,
		`{"$schema":"https://agent-plugins.org/schemas/1.0.0/mcp.schema.json","mcpServers":{},"extra":true}`,
	} {
		snap := &pluginpackage.LocalSnapshot{Files: map[string][]byte{"mcp.json": []byte(raw), "skills/note/SKILL.md": []byte("---\nname: note\ndescription: Note\n---\nHello")}}
		got := DiscoverComponents(snap)
		if len(got) != 2 || got[0].Kind != "invalidMcp" || got[1].Kind != "skill" || got[1].Reason != "" {
			t.Fatal(got)
		}
	}
}

func TestPreviewMCPWithPendingConfiguration(t *testing.T) {
	const endpoint = "https://example.org/path%2Fsegment"
	for _, declaration := range []string{
		`{"type":"sse","url":"` + endpoint + `?token=private"}`,
		`{"type":"sse","url":"` + endpoint + `?"}`,
		`{"type":"streamable-http","url":"` + endpoint + `","headers":{"Authorization":"private"}}`,
	} {
		snap := &pluginpackage.LocalSnapshot{Files: map[string][]byte{"mcp.json": []byte(`{"$schema":"https://agent-plugins.org/schemas/1.0.0/mcp.schema.json","mcpServers":{"demo":` + declaration + `}}`)}}
		got := DiscoverComponents(snap)
		if len(got) != 1 || got[0].Endpoint != endpoint || got[0].Reason != "configuration" || got[0].Kind != "mcp" {
			t.Fatal(got)
		}
	}
}

func TestPlatformMCPWithSchemaAndPackageRoot(t *testing.T) {
	for _, tc := range []struct{ format, filename, root string }{
		{pluginpackage.ClaudeCode, ".mcp.json", "${CLAUDE_PLUGIN_ROOT}"},
		{pluginpackage.Cursor, "mcp.json", "${CURSOR_PLUGIN_ROOT}"},
		{pluginpackage.Codex, ".mcp.json", "${PLUGIN_ROOT}"},
		{pluginpackage.AgentPlugins, "mcp.json", "${PLUGIN_ROOT}"},
	} {
		t.Run(tc.format, func(t *testing.T) {
			config := `{"$schema":"` + mcpPackageSchema + `","mcpServers":{"bundled":{"type":"stdio","command":"./bin/server","cwd":"${PLUGIN_ROOT}"},"remote":{"type":"streamable-http","url":"https://example.org/mcp"}}}`
			snap := &pluginpackage.LocalSnapshot{Manifest: pluginpackage.Manifest{Format: tc.format}, Files: map[string][]byte{tc.filename: []byte(config), "bin/server": []byte("server")}}
			got := DiscoverComponents(snap)
			if len(got) != 2 || got[0].Transport != "stdio" || got[0].Reason != "transport" || got[1].Reason != "" || got[1].Endpoint != "https://example.org/mcp" {
				t.Fatal(got)
			}
			snap.Files[tc.filename] = []byte(strings.Replace(config, "./bin/server", "${PLUGIN_ROOT}/bin/server", 1))
			invalid := DiscoverComponents(snap)
			if len(invalid) != 2 || invalid[0].Kind != "invalidMcp" || invalid[1].Reason != "" {
				t.Fatal(invalid)
			}
			snap.Files[tc.filename] = []byte(strings.Replace(config, `"type":"streamable-http",`, "", 1))
			if got := DiscoverComponents(snap); len(got) != 2 || got[1].Kind != "invalidMcp" {
				t.Fatal(got)
			}
			if tc.format == pluginpackage.ClaudeCode || tc.format == pluginpackage.Cursor {
				native := `{"mcpServers":{"bundled":{"command":"` + tc.root + `/bin/server","cwd":"` + tc.root + `"}}}`
				snap.Files[tc.filename] = []byte(native)
				if got := DiscoverComponents(snap); len(got) != 1 || got[0].Transport != "stdio" {
					t.Fatal(got)
				}
			}
			for _, invalid := range []string{strings.Replace(config, mcpPackageSchema, "unknown", 1), strings.Replace(config, `"mcpServers":`, `"unknown":true,"mcpServers":`, 1)} {
				snap.Files[tc.filename] = []byte(invalid)
				if _, servers, found := mcpEntries(snap); !found || servers != nil {
					t.Fatal("accepted unsupported envelope")
				}
			}
		})
	}
}
