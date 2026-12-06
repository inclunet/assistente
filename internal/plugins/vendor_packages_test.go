package plugins

import (
	"assistente/internal/database"
	"assistente/internal/pluginpackage"
	"assistente/internal/skills"
	"assistente/internal/sqlite"
	"context"
	"errors"
	"gorm.io/gorm"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestGeminiAccountSettingsExcludedWithStandardManifest(t *testing.T) {
	for _, names := range []struct{ manifest, settings string }{
		{"gemini-extension.json", ".env"},
		{"Gemini-Extension.json", ".env"},
		{"gemini-extension.json", ".ENV"},
		{"Gemini-Extension.json", ".ENV"},
	} {
		t.Run(names.manifest+"/"+names.settings, func(t *testing.T) {
			dir := t.TempDir()
			for name, raw := range map[string]string{names.manifest: `{"name":"team","version":"1"}`, "plugin.json": `{"$schema":"` + pluginpackage.ManifestSchema + `","name":"team"}`, names.settings: "VALUE=sample"} {
				if err := os.WriteFile(filepath.Join(dir, name), []byte(raw), 0600); err != nil {
					t.Fatal(err)
				}
			}
			snap, err := pluginpackage.InspectLocal(dir)
			if err != nil {
				t.Fatal(err)
			}
			if snap.Manifest.Format != pluginpackage.AgentPlugins || snap.Files[names.manifest] == nil || snap.Files[names.settings] != nil {
				t.Fatal("seleção do formato comum ou exclusão das configurações locais falhou")
			}
		})
	}
}

func TestGeminiServerRequirementsAreIndependent(t *testing.T) {
	snapshot := &pluginpackage.LocalSnapshot{Manifest: pluginpackage.Manifest{Format: pluginpackage.GeminiCLI}, Files: map[string][]byte{"gemini-extension.json": []byte(`{"mcpServers":{"local":{"command":"node","args":["server.js"]},"filtered":{"httpUrl":"https://example.org/mcp?token=private","excludeTools":["write"]},"included":{"httpUrl":"https://example.org/included","includeTools":["read"]},"timed":{"url":"https://example.org/sse","timeout":5000},"configured":{"httpUrl":"https://example.org/a","headers":{"x-client":"example"}},"templated":{"url":"https://example.org/${extensionPath}"},"ready":{"httpUrl":"https://example.org/mcp"}}}`)}}
	want := map[string]string{"local": "transport", "filtered": "gemini.excludeTools", "included": "gemini.includeTools", "timed": "gemini.timeout", "configured": "configuration", "templated": "configuration", "ready": ""}
	endpoints := map[string]string{"filtered": "https://example.org/mcp", "included": "https://example.org/included", "timed": "https://example.org/sse", "configured": "https://example.org/a", "ready": "https://example.org/mcp"}
	for _, component := range DiscoverComponents(snapshot) {
		reason, ok := want[component.Name]
		if !ok || component.Kind != "mcp" || component.Reason != reason || component.Endpoint != endpoints[component.Name] {
			t.Fatal(component)
		}
		delete(want, component.Name)
	}
	if len(want) != 0 {
		t.Fatal(want)
	}
}

func TestGeminiRequirementsAndAccountSettings(t *testing.T) {
	for _, tc := range []struct {
		name, extra, path string
		blocked           bool
	}{
		{"independent-command", "", "commands/review.toml", false},
		{"policy", "", "policies/tools.toml", true},
		{"context", "", "GEMINI.md", true},
		{"restriction", `,"excludeTools":["run_shell_command"]`, "", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			files := map[string]string{"gemini-extension.json": `{"name":"equipe","version":"1","mcpServers":{"docs":{"url":"https://example.org/sse"}}` + tc.extra + `}`, ".env": "VALUE=sample", "skills/notes/SKILL.md": "---\nname: notes\ndescription: Notes\n---\nRead."}
			if tc.path != "" {
				files[tc.path] = "fixture"
			}
			for name, content := range files {
				filename := filepath.Join(dir, filepath.FromSlash(name))
				if err := os.MkdirAll(filepath.Dir(filename), 0700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filename, []byte(content), 0600); err != nil {
					t.Fatal(err)
				}
			}
			snap, err := pluginpackage.InspectLocal(dir)
			if err != nil {
				t.Fatal(err)
			}
			if _, retained := snap.Files[".env"]; retained {
				t.Fatal("configuração de conta retida")
			}
			found := 0
			restrictionVisible := false
			for _, c := range DiscoverComponents(snap) {
				switch c.Key {
				case "manifest/excludeTools":
					restrictionVisible = c.Kind == "hostRequirement" && c.Reason != ""
				case "skills/notes", "mcp/docs":
					found++
					if (c.Reason != "") != tc.blocked || c.Key == "mcp/docs" && c.Transport != "sse" {
						t.Fatal(c)
					}
				}
			}
			if tc.extra != "" {
				ctx := database.WithUserID(t.Context(), "owner")
				inv := NewInventory(managedJobTestDB(t))
				row, err := inv.InstallLocal(ctx, dir, snap.Digest, "")
				if err != nil {
					t.Fatal(err)
				}
				admit := func(_ *gorm.DB, commit func() error) error { return commit() }
				if err := inv.SetSkillActive(ctx, row.ID, row.Digest, "skills/notes", true, admit); !errors.Is(err, ErrComponentUnavailable) {
					t.Fatalf("ativação com restrição: %v", err)
				}
			}
			if tc.extra != "" && !restrictionVisible {
				t.Fatal("restrição global omitida")
			}
			if found != 2 {
				t.Fatal("faltou skill ou MCP no pacote")
			}
		})
	}
}

func TestCopilotManifestPrecedenceAndHostComponents(t *testing.T) {
	files := map[string][]byte{"plugin.json": []byte(`{"name":"root"}`), ".plugin/plugin.json": []byte(`{"name":"primary"}`), ".github/plugin/plugin.json": []byte("invalid"), "agents/review.agent.md": []byte("Review"), "agents/README.md": []byte("docs"), ".github/lsp.json": []byte("{}")}
	_, manifest, _, err := pluginpackage.CapturedManifest(files)
	if err != nil || manifest.Name != "primary" || manifest.Format != pluginpackage.CopilotCLI {
		t.Fatal(manifest, err)
	}
	parts := DiscoverComponents(&pluginpackage.LocalSnapshot{Files: files, Manifest: manifest})
	if len(parts) != 2 || parts[0].Entry != ".github/lsp.json" || parts[1].Entry != "agents/review.agent.md" || parts[0].Reason == "" || parts[1].Reason == "" {
		t.Fatal(parts)
	}
	files["plugin.json"] = []byte(`{"name":"common","$schema":"` + pluginpackage.ManifestSchema + `"}`)
	_, manifest, _, err = pluginpackage.CapturedManifest(files)
	if err != nil || manifest.Format != pluginpackage.AgentPlugins {
		t.Fatal(manifest, err)
	}
	files["plugin.json"] = []byte(`{"name":"future","$schema":"future"}`)
	if _, _, _, err := pluginpackage.CapturedManifest(files); err == nil {
		t.Fatal("interpretou schema desconhecido como legado")
	}
}

func TestCopilotLegacyMCPSelection(t *testing.T) {
	const config = `{"mcpServers":{"docs":{"type":"http","url":"https://example.org/mcp"}}}`
	for _, tc := range []struct {
		manifest, fields, want string
		missing                bool
	}{
		{".github/plugin/plugin.json", "", "mcp/docs", false},
		{".plugin/plugin.json", `,"mcpServers":"./.github/mcp.json"`, "mcp/docs", false},
		{".plugin/plugin.json", `,"mcpServers":"./.mcp.json"`, "", true},
	} {
		files := map[string][]byte{tc.manifest: []byte(`{"name":"team"` + tc.fields + `}`), ".github/mcp.json": []byte(config)}
		_, manifest, _, err := pluginpackage.CapturedManifest(files)
		if err != nil || manifest.Format != pluginpackage.CopilotCLI {
			t.Fatal(manifest, err)
		}
		parts := DiscoverComponents(&pluginpackage.LocalSnapshot{Files: files, Manifest: manifest})
		if len(parts) != 1 {
			t.Fatal(parts)
		}
		if tc.missing {
			if parts[0].Kind != "invalidMcp" || parts[0].Entry != ".mcp.json" {
				t.Fatal(parts)
			}
		} else if parts[0].Key != tc.want || parts[0].Reason != "" {
			t.Fatal(parts)
		}
	}
}

func TestVendorPackagesUseRetainedFormatAndCommandRunner(t *testing.T) {
	for _, format := range []string{"claude", "cursor", "codex", pluginpackage.CopilotCLI, pluginpackage.GeminiCLI, pluginpackage.AgentPlugins} {
		t.Run(format, func(t *testing.T) {
			dir := t.TempDir()
			write := func(name, content string) {
				t.Helper()
				file := filepath.Join(dir, name)
				if err := os.MkdirAll(filepath.Dir(file), 0700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(file, []byte(content), 0600); err != nil {
					t.Fatal(err)
				}
			}
			nameField := ""
			switch format {
			case pluginpackage.AgentPlugins:
				write("plugin.json", `{"$schema":"`+pluginpackage.ManifestSchema+`","name":"kit","version":"1"}`)
				write("mcp.json", `{"$schema":"`+mcpPackageSchema+`","mcpServers":{"docs":{"type":"streamable-http","url":"https://example.org/mcp"}}}`)
				nameField = "name: note\n"
			case pluginpackage.GeminiCLI:
				write("gemini-extension.json", `{"name":"kit","version":"1","mcpServers":{"docs":{"httpUrl":"https://example.org/mcp"}}}`)
			default:
				manifestFile := "." + format + "-plugin/plugin.json"
				if format == pluginpackage.CopilotCLI {
					manifestFile = ".plugin/plugin.json"
				}
				manifest := `{"name":"kit","version":"1","skills":"./skills/"}`
				if format == pluginpackage.CopilotCLI {
					manifest = `{"name":"kit","version":"1","skills":["./skills/"]}`
				}
				write(manifestFile, manifest)
				mcpFile := ".mcp.json"
				if format == "cursor" {
					mcpFile = "mcp.json"
				}
				write(mcpFile, `{"mcpServers":{"docs":{"type":"http","url":"https://example.org/mcp"}}}`)
			}
			write("skills/restricted/SKILL.md", "---\nname: restricted\ndescription: Restricted skill\nunsupported-option: true\n---\nRead")
			body := "Read the notes."
			if format == "claude" {
				write("skills/note/docs/reference.md", "Referência da revisão.")
				body = "Context: !`echo first` and !`echo second`."
			}
			write("skills/note/SKILL.md", "---\n"+nameField+"description: Read a note\n---\n"+body)
			snap, err := pluginpackage.InspectLocal(dir)
			if err != nil {
				t.Fatal(err)
			}
			if snap.Manifest.Name != "kit" || len(snap.Manifest.Unmapped) != 0 {
				t.Fatal(snap.Manifest)
			}
			preview := DiscoverComponents(snap)
			if len(preview) != 3 || preview[2].Key != "skills/restricted" || preview[2].Reason != "frontmatter" {
				t.Fatalf("prévia da restrição: %+v", preview)
			}
			db, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "vendor.db")), &gorm.Config{})
			if err != nil {
				t.Fatal(err)
			}
			conn, err := db.DB()
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = conn.Close() })
			if err := db.AutoMigrate(&database.PluginInstallation{}, &database.PluginRevision{}, &database.ContextRule{}, &database.PluginSkillActivation{}, &database.PluginAgentActivation{}, &database.AuthorizationRule{}, &database.PluginTemplateBinding{}, &database.PluginJobBinding{}, &database.PluginProfileActivation{}, &database.Job{}, &database.PluginProviderBinding{}, &database.LLMProvider{}, &database.PluginMCPData{}, &database.PluginMCPBinding{}, &database.MCPServer{}); err != nil {
				t.Fatal(err)
			}
			owner := database.WithUserID(context.Background(), "reader")
			store := NewInventory(db)
			allow := func(_ *gorm.DB, commit func() error) error { return commit() }
			row, err := store.InstallLocal(owner, dir, snap.Digest, "")
			if err != nil {
				t.Fatal(err)
			}
			components, err := store.InstalledComponents(owner, row.ID, row.Digest)
			if err != nil || len(components) != 3 || components[0].Reason != "" || components[0].Endpoint != "https://example.org/mcp" || components[1].Reason != "" || components[1].RequestsShell != (format == "claude") {
				t.Fatal(components, err)
			}
			if err := store.SetSkillActive(owner, row.ID, row.Digest, "skills/note", true, allow); err != nil {
				t.Fatal(err)
			}
			if blocked := components[2]; blocked.Key != "skills/restricted" || blocked.Reason != "frontmatter" || blocked.Active {
				t.Fatalf("requisito não suportado: %+v", blocked)
			}
			if err := store.SetSkillActive(owner, row.ID, row.Digest, "skills/restricted", true, allow); !errors.Is(err, ErrComponentUnavailable) {
				t.Fatalf("ativação restrita: %v", err)
			}
			manager := skills.NewManagerWithInstalledSkills(store.ActiveSkills)
			catalog, err := skills.ListForContext(owner, manager)
			if err != nil {
				t.Fatal(err)
			}
			policy := skills.ResolveSelectionPolicy(catalog, nil, false, false)
			active, err := store.ActiveSkills(owner, nil)
			if err != nil || len(active) != 1 {
				t.Fatal(active, err)
			}
			refused := errors.New("denied by command policy")
			if format == "claude" {
				ref, err := store.ReadSelectedSkillFile(owner, active[0].PackageFileSelector, "docs/reference.md")
				if err != nil || string(ref) != "Referência da revisão." {
					t.Fatalf("referência: %q %v", ref, err)
				}
			}
			var calls []string
			run := func(reject bool) (string, error) {
				ctx := skills.WithCommandTurn(owner, func(_ context.Context, s *skills.Skill, cmd string) (string, error) {
					calls = append(calls, cmd)
					if s.Slug != active[0].Slug {
						t.Fatal(s.Slug)
					}
					if reject {
						return "", refused
					}
					return "result !`other`", nil
				})
				result, found, err := skills.InvokeContext(ctx, "/"+active[0].Slug, manager, "conversation", policy)
				if !found {
					t.Fatal("skill missing")
				}
				if err != nil {
					return "", err
				}
				return result.Content, nil
			}
			if format == "claude" {
				if _, err = run(true); !errors.Is(err, refused) || len(calls) != 1 {
					t.Fatal(calls, err)
				}
				calls = nil
			}
			result, err := run(false)
			if err != nil {
				t.Fatal(err)
			}
			if format == "claude" {
				paths := active[0].PackageFilePaths()
				if len(paths) != 1 || !strings.Contains(result, paths[0]) {
					t.Fatalf("referência ausente no conteúdo da invocação: %q, esperado %v", result, paths)
				}
			}
			if format == "claude" && (strings.Join(calls, ",") != "echo first,echo second" || strings.Count(result, "result !`other`") != 2) {
				t.Fatal(calls, result)
			}
			if err := store.SetSkillActive(owner, row.ID, row.Digest, "skills/note", true, allow); err != nil {
				t.Fatal(err)
			}
			if err := active[0].CheckCommandActivation(owner); err != nil {
				t.Fatal(err)
			}
			if err := store.SetSkillActive(owner, row.ID, row.Digest, "skills/note", false, allow); err != nil {
				t.Fatal(err)
			}
			if err := active[0].CheckCommandActivation(owner); !errors.Is(err, ErrComponentUnavailable) {
				t.Fatal("stale skill retained command access", err)
			}
			if err := store.SetSkillActive(owner, row.ID, row.Digest, "skills/note", true, allow); err != nil {
				t.Fatal(err)
			}
			if err := active[0].CheckCommandActivation(owner); !errors.Is(err, ErrComponentUnavailable) {
				t.Fatal("old activation became valid again", err)
			}
			if format != "claude" && len(calls) != 0 {
				t.Fatal(calls)
			}
		})
	}
}

func TestVendorConventionsInCapturedFiles(t *testing.T) {
	snapshot := &pluginpackage.LocalSnapshot{
		Manifest: pluginpackage.Manifest{Format: pluginpackage.ClaudeCode},
		Files:    map[string][]byte{".mcp.json": []byte(`{"docs":{"url":"https://example.org/mcp"}}`)},
	}
	components := DiscoverComponents(snapshot)
	if len(components) != 1 || components[0].Name != "docs" || components[0].Reason != "" {
		t.Fatal(components)
	}

	snapshot.Manifest.Format = pluginpackage.Cursor
	snapshot.Files = map[string][]byte{"rules/project.mdc": []byte("project instructions"), "skills/note/SKILL.md": []byte("---\ndescription: Read a note\n---\nRead")}
	components = DiscoverComponents(snapshot)
	if len(components) != 1 || components[0].Reason != "manifestConfiguration" {
		t.Fatal(components)
	}

	files := map[string][]byte{"plugin.json": []byte(`{"$schema":"` + pluginpackage.ManifestSchema + `","name":"legacy"}`), ".claude-plugin/plugin.json": []byte(`{"name":"overlay"}`)}
	_, _, manifest, _, err := pluginpackage.LocateManifest(func(name string) ([]byte, error) {
		raw, ok := files[name]
		if !ok {
			return nil, os.ErrNotExist
		}
		return raw, nil
	})
	if err != nil || manifest.Format != pluginpackage.AgentPlugins || manifest.Name != "legacy" {
		t.Fatal(manifest, err)
	}
}

func TestVendorMCPRequirements(t *testing.T) {
	for _, tc := range []struct{ path, data, kind, reason string }{
		{".mcp.json", `{"mcpServers":{"docs":{"url":"https://${TENANT}.example.org/mcp"}}}`, "mcp", "configuration"},
		{".mcp.json/example", "{}", "invalidMcp", ""},
		{".mcp.json", `{"mcpServers":{"docs":{"url":"https://example.org/${TENANT}/mcp"}}}`, "mcp", "configuration"},
	} {
		snap := &pluginpackage.LocalSnapshot{Manifest: pluginpackage.Manifest{Format: pluginpackage.ClaudeCode}, Files: map[string][]byte{tc.path: []byte(tc.data)}}
		got := DiscoverComponents(snap)
		if len(got) != 1 || got[0].Kind != tc.kind || got[0].Reason != tc.reason {
			t.Fatalf("%s: %+v", tc.path, got)
		}
	}
}

func TestVendorRequirementsStayWithTheirContribution(t *testing.T) {
	files := map[string][]byte{".cursor-plugin/plugin.json": []byte(`{"name":"kit","mcpServers":{"server":{}}}`), "skills/note/SKILL.md": []byte("---\nname: note\ndescription: A note\n---\nread")}
	_, manifest, _, err := pluginpackage.CapturedManifest(files)
	if err != nil {
		t.Fatal(err)
	}
	components := DiscoverComponents(&pluginpackage.LocalSnapshot{Manifest: manifest, Files: files})
	if len(components) != 2 || components[0].Kind != "mcp" || components[0].Reason != "manifestConfiguration" || components[1].Reason != "" {
		t.Fatal(components)
	}
	delete(files, "skills/note/SKILL.md")
	files["SKILL.md"] = []byte("note")
	components = DiscoverComponents(&pluginpackage.LocalSnapshot{Manifest: manifest, Files: files})
	if len(components) != 2 || components[0].Entry != "SKILL.md" || components[0].Reason != "rootSkill" {
		t.Fatal(components)
	}
}

func TestAdditionalClaudeContributionsKeepDefaultsVisible(t *testing.T) {
	files := map[string][]byte{".claude-plugin/plugin.json": []byte(`{"name":"kit","skills":["./extra"],"mcpServers":"./servers.json"}`), "skills/note/SKILL.md": []byte("---\ndescription: A note\n---\nnotes"), ".mcp.json": []byte(`{"docs":{"url":"https://example.org/mcp"}}`)}
	_, manifest, _, err := pluginpackage.CapturedManifest(files)
	if err != nil {
		t.Fatal(err)
	}
	snap := &pluginpackage.LocalSnapshot{Manifest: manifest, Files: files}
	components := DiscoverComponents(snap)
	if len(components) != 4 || components[2].Key != "mcp/docs" || components[2].Reason != "manifestConfiguration" || components[3].Key != "skills/note" || components[3].Reason != "" {
		t.Fatal(components)
	}
	files["bin/package-tool"] = []byte("utility")
	files["skills/note/SKILL.md"] = []byte("---\ndescription: A note\n---\nRun !`package-tool`.")
	components = DiscoverComponents(snap)
	if components[3].Reason != "supportingFiles" || !components[3].RequestsShell {
		t.Fatal(components)
	}
}

func TestSupportingFilesPreserveClaudeShellNotice(t *testing.T) {
	snap := &pluginpackage.LocalSnapshot{Manifest: pluginpackage.Manifest{Format: pluginpackage.ClaudeCode}, Files: map[string][]byte{
		"skills/note/SKILL.md":     []byte("---\ndescription: Note\n---\nRead !`echo note`."),
		"skills/note/reference.md": []byte("material"),
	}}
	got := DiscoverComponents(snap)
	if len(got) != 1 || got[0].Reason != "" || !got[0].RequestsShell {
		t.Fatal(got)
	}
	snap.Files["skills/note/helper.sh"] = []byte("unused")
	got = DiscoverComponents(snap)
	if len(got) != 1 || got[0].Reason != "supportingFiles" || !got[0].RequestsShell {
		t.Fatal(got)
	}

}

func TestClaudeAgentFilesAppearInPreviewWithoutActivation(t *testing.T) {
	snap := &pluginpackage.LocalSnapshot{
		Manifest: pluginpackage.Manifest{Format: pluginpackage.ClaudeCode},
		Files: map[string][]byte{
			"agents/reviewer.md":         []byte("---\nname: reviewer\n---\nReview"),
			"agents/backend/reviewer.md": []byte("Review the backend"),
			"agents/schema.json":         []byte("{}"),
			"examples/reviewer.md":       []byte("example"),
			"skills/notes/SKILL.md":      []byte("---\nname: notes\ndescription: Read notes\n---\nRead."),
		},
	}
	got := DiscoverComponents(snap)
	if len(got) != 3 {
		t.Fatal(got)
	}
	for i, entry := range []string{"agents/backend/reviewer.md", "agents/reviewer.md"} {
		c := got[i]
		if c.Entry != entry || c.Key != entry || c.Kind != "agent" || c.Reason != "agentConfiguration" || c.Active {
			t.Fatal(c)
		}
	}
	if got[2].Kind != "skill" || got[2].Reason != "" {
		t.Fatal(got[2])
	}
}

func TestClaudeDeclaredAgentPaths(t *testing.T) {
	t.Run("arquivos explícitos com sufixos iguais preservam a origem", func(t *testing.T) {
		files := map[string][]byte{
			".claude-plugin/plugin.json": []byte(`{"name":"kit","agents":["./agents/roles/reviewer.md","./roles/reviewer.md"]}`),
			"agents/roles/reviewer.md":   []byte("interno"),
			"roles/reviewer.md":          []byte("externo"),
		}
		_, manifest, _, err := pluginpackage.CapturedManifest(files)
		if err != nil {
			t.Fatal(err)
		}
		parts := DiscoverComponents(&pluginpackage.LocalSnapshot{Manifest: manifest, Files: files})
		if len(parts) != 2 || parts[0].Name == parts[1].Name {
			t.Fatal(parts)
		}
		for _, part := range parts {
			if part.Name != part.Entry {
				t.Fatal(part)
			}
		}
	})
	for _, variable := range []string{"${CLAUDE_PLUGIN_ROOT}", "${CLAUDE_PLUGIN_DATA}", "${CLAUDE_PROJECT_DIR}"} {
		raw := []byte("---\nname: reader\ndescription: Read\n---\nRead " + variable + "/manual.md")
		if _, field, err := readPackageAgent(pluginpackage.ClaudeCode, "agents/test.md", raw); err == nil || field != variable {
			t.Fatalf("variável do agente %s: %q, %v", variable, field, err)
		}
	}
	for _, tc := range []struct {
		value, entry, reason string
	}{
		{`"./roles/missing.md"`, "roles/missing.md", "missingPackageFile"},
		{`["./roles/missing.md","./roles/missing.md"]`, "roles/missing.md", "missingPackageFile"},
		{`[]`, "", ""},
		{`null`, "", "invalid"},
		{`["./roles/missing.md","./../outside.md"]`, "", "invalid"},
		{`"./roles"`, "", "invalid"},
	} {
		files := map[string][]byte{
			".claude-plugin/plugin.json": []byte(`{"name":"kit","agents":` + tc.value + `}`),
			"agents/unlisted.md":         []byte("example"),
		}
		_, manifest, warnings, err := pluginpackage.CapturedManifest(files)
		if err != nil || (len(warnings) > 0) != (tc.reason == "invalid") {
			t.Fatalf("%s: %v, %v", tc.value, warnings, err)
		}
		if tc.reason == "invalid" && warnings[0] != "invalid agents declaration" {
			t.Fatalf("%s: %v", tc.value, warnings)
		}
		parts := DiscoverComponents(&pluginpackage.LocalSnapshot{Manifest: manifest, Files: files})
		if tc.entry == "" && len(parts) != 0 || tc.entry != "" && (len(parts) != 1 || parts[0].Entry != tc.entry || parts[0].Reason != tc.reason) {
			t.Fatalf("%s: %+v", tc.value, parts)
		}
	}
}

func TestCopilotToolSelection(t *testing.T) {
	for _, tc := range []struct {
		option         string
		inherit, valid bool
	}{
		{"", true, true}, {"tools: ['*']", true, true}, {"tools: []", false, true}, {"tools: [read, unknown]", false, false}, {"disable-model-invocation: true", false, false}, {"disable-model-invocation: false", true, true}, {"user-invocable: true", true, true}, {"infer: true", true, true}, {"target: vscode", false, false}, {"model: custom", false, false},
	} {
		run, _, err := readPackageAgent(pluginpackage.CopilotCLI, "agents/review.agent.md", []byte("---\ndescription: Review\n"+tc.option+"\n---\nReview the work."))
		if (err == nil) != tc.valid || tc.valid && (run.Tools == nil) != tc.inherit {
			t.Errorf("%q: tools %#v, error %v", tc.option, run.Tools, err)
		}
	}
}

func TestCopilotAgentGrantIsLocalAndRevocable(t *testing.T) {
	testPackageAgentGrant(t, ".plugin/plugin.json", "tools: [read, SEARCH]\ndisable-model-invocation: false\ninfer: false", `{"name":"equipe"}`, "agents/reviewer.agent.md", "agents/reviewer.agent.md")
}

func TestClaudeAgentGrantIsLocalAndRevocable(t *testing.T) {
	t.Run("pasta padrão", func(t *testing.T) {
		testPackageAgentGrant(t, ".claude-plugin/plugin.json", "tools: Read, Grep", `{"name":"equipe"}`, "agents/reviewer.md", "agents/reviewer.md")
	})
	t.Run("lista explícita", func(t *testing.T) {
		testPackageAgentGrant(t, ".claude-plugin/plugin.json", "tools: Read, Grep", `{"name":"equipe","agents":["./roles/reviewer.md","./agents/unsupported.md"]}`, "roles/reviewer.md", "agent-file:roles/reviewer.md")
	})
}

func TestCursorAgentOptionsInPreviewAndActivation(t *testing.T) {
	dir := t.TempDir()
	for _, name := range []string{"agents", ".cursor-plugin"} {
		if err := os.Mkdir(filepath.Join(dir, name), 0700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(dir, ".cursor-plugin", "plugin.json"), []byte(`{"name":"team"}`), 0600); err != nil {
		t.Fatal(err)
	}
	cases := []struct{ name, option, problem string }{
		{"background", "is_background: true", "is_background"},
		{"foreground", "is_background: false", ""},
		{"writable", "readonly: false", ""},
		{"bad-background", "is_background: 'false'", "is_background"},
		{"bad-readonly", "readonly: 1", "readonly"},
	}
	for _, tc := range cases {
		if err := os.WriteFile(filepath.Join(dir, "agents", tc.name+".md"), []byte("---\n"+tc.option+"\n---\nReview."), 0600); err != nil {
			t.Fatal(err)
		}
	}
	snapshot, err := pluginpackage.InspectLocal(dir)
	if err != nil {
		t.Fatal(err)
	}
	preview := DiscoverComponents(snapshot)
	store := NewInventory(managedJobTestDB(t))
	ctx := database.WithUserID(t.Context(), "owner")
	row, err := store.InstallLocal(ctx, dir, snapshot.Digest, "")
	if err != nil {
		t.Fatal(err)
	}
	admit := func(_ *gorm.DB, commit func() error) error { return commit() }
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			key := "agents/" + tc.name + ".md"
			for _, component := range preview {
				if component.Key != key {
					continue
				}
				if component.AgentProblemField != tc.problem {
					t.Fatalf("campo da prévia: %+v", component)
				}
				err := store.SetAgentActive(ctx, row.ID, row.Digest, key, true, admit)
				if tc.problem != "" {
					if component.Reason != "agentConfiguration" || !errors.Is(err, ErrComponentUnavailable) {
						t.Fatal(component, err)
					}
				} else if err != nil || component.Reason != "" || component.AgentTools != nil {
					t.Fatalf("herança de ferramentas: %+v, %v", component, err)
				} else {
					installed, err := store.InstalledComponents(ctx, row.ID, row.Digest)
					if err != nil {
						t.Fatal(err)
					}
					for _, agent := range installed {
						if agent.Key == key && agent.Active {
							_, run, err := store.ResolveAgentSlug(ctx, agent.Slug)
							if err != nil || run.Tools != nil {
								t.Fatalf("ferramentas da delegação: %v, %v", run.Tools, err)
							}
							return
						}
					}
					t.Fatal("agente ausente depois da ativação", key)
				}
				return
			}
			t.Fatal("agente ausente da prévia", key)
		})
	}
}

func TestCursorReadonlyAgentGrantIsLocalAndRevocable(t *testing.T) {
	for _, ext := range []string{".md", ".mdc", ".markdown"} {
		t.Run(ext, func(t *testing.T) {
			entry := "agents/reviewer" + ext
			testPackageAgentGrant(t, ".cursor-plugin/plugin.json", "readonly: true", `{"name":"equipe"}`, entry, entry)
		})
	}
}

func TestCursorDeclaredAgentWithoutDefinition(t *testing.T) {
	for _, tc := range []struct{ entry, reason string }{
		{"roles", "agentConfiguration"}, {"roles/readme.txt", "agentConfiguration"}, {"absent", "missingPackageFile"}, {"roles/reviewer.md/", "missingPackageFile"},
	} {
		files := map[string][]byte{".cursor-plugin/plugin.json": []byte(`{"name":"teste","agents":"./` + tc.entry + `"}`), "roles/readme.txt": []byte("README")}
		_, manifest, _, err := pluginpackage.CapturedManifest(files)
		if err != nil {
			t.Fatal(err)
		}
		snap := &pluginpackage.LocalSnapshot{Manifest: manifest, Files: files}
		if strings.HasSuffix(tc.entry, "/") {
			snap.Files["roles/reviewer.md"] = []byte("---\nname: example\n---\nReview.")
		}
		parts := DiscoverComponents(snap)
		if len(parts) != 1 || parts[0].Entry != tc.entry || parts[0].Reason != tc.reason {
			t.Fatalf("%s: %+v", tc.entry, parts)
		}
	}
}

func TestCursorDeclaredAgentGrant(t *testing.T) {
	for _, declaration := range []string{`"./roles/"`, `["roles/nested/reviewer.mdc","agents/unsupported.md"]`} {
		testPackageAgentGrant(t, ".cursor-plugin/plugin.json", "readonly: true", `{"name":"equipe","agents":`+declaration+`}`, "roles/nested/reviewer.mdc", "agent-file:roles/nested/reviewer.mdc")
	}
}

func testPackageAgentGrant(t *testing.T, manifestPath, restriction, manifest, reviewer, key string) {
	t.Helper()
	store := NewInventory(managedJobTestDB(t))
	user := database.WithUserID(t.Context(), "owner")
	other := database.WithUserID(t.Context(), "other")
	dir := t.TempDir()
	header := "name: reviewer\ndescription: Review\n"
	model := "\nmodel: inherit"
	unsupportedEntry := "agents/unsupported.md"
	if manifestPath == ".plugin/plugin.json" {
		model = ""
		unsupportedEntry = "agents/unsupported.agent.md"
		header = "description: Review\n"
	}
	if manifestPath == ".cursor-plugin/plugin.json" {
		header = ""
	}
	for name, content := range map[string]string{
		manifestPath:         manifest,
		reviewer:             "---\n" + header + restriction + model + "\n---\nReview the change.",
		"agents/unlisted.md": "---\nname: unlisted\ndescription: Edit\n---\nEdit.",
		unsupportedEntry:     "---\nname: writer\ndescription: Edit\ntools: [UnknownTool]\n---\nEdit.",
	} {
		p := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(p), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
	}
	snap, err := pluginpackage.InspectLocal(dir)
	if err != nil {
		t.Fatal(err)
	}
	admit := func(_ *gorm.DB, commit func() error) error { return commit() }
	row, err := store.InstallSource(user, snap.Origin, snap.Digest, "", nil, admit, func() (*pluginpackage.LocalSnapshot, error) { return snap, nil })
	if err != nil {
		t.Fatal(err)
	}
	toggle := func(key string, active bool) error {
		return store.SetAgentActive(user, row.ID, row.Digest, key, active, admit)
	}
	if err := toggle(unsupportedEntry, true); err == nil {
		t.Fatal("ativou uma restrição desconhecida")
	}
	if reviewer != key {
		if err := toggle("agents/unlisted.md", true); err == nil {
			t.Fatal("ativou agente da pasta padrão apesar da lista explícita")
		}
	}
	if err := toggle(key, true); err != nil {
		t.Fatal(err)
	}
	items, err := store.InstalledComponents(user, row.ID, row.Digest)
	if err != nil {
		t.Fatal(err)
	}
	var slug string
	for _, item := range items {
		if item.Key == key && item.Active {
			slug = item.Slug
		}
	}
	if slug == "" {
		t.Fatal("ativação ausente")
	}
	generation, err := store.AgentGeneration(user, slug)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.AgentGeneration(other, slug); err == nil {
		t.Fatal("outra conta resolveu o slug")
	}
	run, err := store.ResolveAgent(user, generation)
	wantTools := []string{"read_file", "grep_search"}
	if manifestPath == ".plugin/plugin.json" {
		wantTools = append(wantTools, "search_files")
	}
	if err != nil || run.Title != "reviewer" || run.AgentInstructions != "Review the change." || !slices.Equal(run.Tools, wantTools) {
		t.Fatal(run, err)
	}
	if err := toggle(key, false); err != nil {
		t.Fatal(err)
	}
	if err := toggle(key, true); err != nil {
		t.Fatal(err)
	}
	if err := store.CheckAgent(user, generation); err == nil {
		t.Fatal("uma reativação restaurou a concessão anterior")
	}
}

func TestClaudeAgentDefinitionDiagnostics(t *testing.T) {
	const header = "---\nname: reviewer\ndescription: Review\n"
	const body = "---\nInstructions."
	for _, tc := range []struct{ option, field string }{
		{"tools: [Write]\n", "tools"},
		{"hooks: {}\n", "hooks"},
		{"model: opus\n", "model"},
		{"size: small\n", "size"},
	} {
		_, field, err := readPackageAgent(pluginpackage.ClaudeCode, "agents/test.md", []byte(header+tc.option+body))
		if err == nil || field != tc.field {
			t.Errorf("%q: field=%q error=%v", tc.option, field, err)
		}
	}
	exact := header + body + strings.Repeat("x", maxPackageAgentBytes-len(header+body))
	if _, _, err := readPackageAgent(pluginpackage.ClaudeCode, "agents/test.md", []byte(exact)); err != nil {
		t.Fatal(err)
	}
	if _, field, err := readPackageAgent(pluginpackage.ClaudeCode, "agents/test.md", []byte(exact+"x")); err != errAgentTooLarge || field != "" {
		t.Fatal(field, err)
	}
}

func TestHookDeclarationsAppearWithoutActivation(t *testing.T) {
	for _, tc := range []struct{ format, entry string }{
		{pluginpackage.ClaudeCode, "hooks/hooks.json"},
		{pluginpackage.Cursor, "hooks/hooks.json"},
		{pluginpackage.Cursor, ".cursor/hooks.json"},
	} {
		snap := &pluginpackage.LocalSnapshot{Manifest: pluginpackage.Manifest{Format: tc.format},
			Files: map[string][]byte{tc.entry: []byte(`{"hooks":{"PreToolUse":[{"hooks":[{"type":"command","command":"private command"}]}],"PostToolUse":null}}`),
				"skills/read/SKILL.md": []byte("---\nname: read\ndescription: Read\n---\nRead")}}
		got := DiscoverComponents(snap)
		if len(got) != 3 {
			t.Fatal(tc, got)
		}
		for _, c := range got {
			switch c.Kind {
			case "hook":
				want := map[string]string{"PreToolUse": "hookExecutionPending", "PostToolUse": "hookConfiguration"}
				if c.Active || c.Entry != tc.entry || c.Key != tc.entry+"#"+c.Name || want[c.Name] != c.Reason {
					t.Fatal(tc, c)
				}
			case "skill":
				if c.Reason != "manifestConfiguration" {
					t.Fatal(tc, c)
				}
			default:
				t.Fatal(tc, c)
			}
		}
		snap.Files = map[string][]byte{tc.entry: []byte("invalid")}
		got = DiscoverComponents(snap)
		if len(got) != 1 || got[0].Reason != "hookConfiguration" || got[0].Entry != tc.entry {
			t.Fatal(tc, got)
		}
	}
}

func TestUnsupportedRequiredCursorHookInPreview(t *testing.T) {
	snap := &pluginpackage.LocalSnapshot{Manifest: pluginpackage.Manifest{Format: pluginpackage.Cursor},
		Files: map[string][]byte{"hooks/hooks.json": []byte(`{"version":1,"hooks":{"preToolUse":[{"matcher":"Shell","command":"./missing.sh","failClosed":true}]}}`)}}
	got := DiscoverComponents(snap)
	if len(got) != 1 || got[0].Reason != "requiredHookUnavailable" || got[0].HookScript != "" || got[0].Active {
		t.Fatal(got)
	}
}

func TestHookInspectionSizeBoundary(t *testing.T) {
	const doc = `{"hooks":{"PreToolUse":[{}]}}`
	raw := []byte(doc + strings.Repeat(" ", (64<<10)-len(doc)))
	for _, tc := range []struct {
		data   []byte
		reason string
	}{
		{raw, "hookExecutionPending"}, {append(raw, ' '), "hookInspectionLimit"},
		{[]byte(`{"hooks":{"":[],"` + strings.Repeat("a", 81) + `":[]}}`), "hookInspectionLimit"},
	} {
		got := hookFileComponents("hooks/hooks.json", tc.data, pluginpackage.Cursor)
		if len(got) != 1 || got[0].Reason != tc.reason {
			t.Fatalf("tamanho %d: %+v", len(tc.data), got)
		}
	}
}

func TestClaudeMCPDeclaredSourcesOverrideInOrder(t *testing.T) {
	files := map[string][]byte{
		".claude-plugin/plugin.json": []byte(`{"name":"review","mcpServers":["./extra/servers.json",{"review":{"url":"https://review.example/final"}}]}`),
		".mcp.json":                  []byte(`{"review":{"url":"https://review.example/old"},"base":{"url":"https://base.example"}}`),
		"extra/servers.json":         []byte(`{"extra":{"url":"https://extra.example"},"review":{"url":"https://review.example/middle"}}`),
	}
	_, manifest, _, err := pluginpackage.CapturedManifest(files)
	if err != nil {
		t.Fatal(err)
	}
	snap := &pluginpackage.LocalSnapshot{Manifest: manifest, Files: files}
	parts := DiscoverComponents(snap)
	if len(parts) != 3 || parts[0].Entry != ".mcp.json" || parts[1].Entry != "extra/servers.json" || parts[2].Entry != ".claude-plugin/plugin.json" || parts[2].Endpoint != "https://review.example/final" {
		t.Fatal(parts)
	}
	_, entries, _ := mcpEntries(snap)
	for _, part := range parts {
		cfg, reason := packagedConfig(snap, entries[part.Name], part.Name, nil, true)
		if part.Reason != "" || reason != "" || cfg.URL != part.Endpoint {
			t.Fatal(part, reason)
		}
	}
	delete(files, "extra/servers.json")
	for _, part := range DiscoverComponents(snap) {
		if part.Kind == "mcp" && part.Reason == "" {
			t.Fatal(part)
		}
	}
}

func TestClaudeMCPInlineServerNameAndRepeatedFile(t *testing.T) {
	files := map[string][]byte{".claude-plugin/plugin.json": []byte(`{"name":"team","mcpServers":["./servers.json",{"mcpServers":{"url":"https://named.example"},"review":{"url":"https://overridden.example"}},"./servers.json"]}`), "servers.json": []byte(`{"mcpServers":{"url":"https://from-file.example"},"review":{"url":"https://last.example"}}`)}
	_, manifest, _, err := pluginpackage.CapturedManifest(files)
	if err != nil {
		t.Fatal(err)
	}
	files[".claude-plugin/plugin.json"] = []byte(`{"name":"team","mcpServers":{"mcpServers":{"url":"https://named.example"}}}`)
	onlyInline := DiscoverComponents(&pluginpackage.LocalSnapshot{Manifest: manifest, Files: files})
	if len(onlyInline) != 1 || onlyInline[0].Name != "mcpServers" || onlyInline[0].Endpoint != "https://named.example" {
		t.Fatal(onlyInline)
	}
	files[".claude-plugin/plugin.json"] = []byte(`{"name":"team","mcpServers":["./servers.json",{"mcpServers":{"url":"https://named.example"},"review":{"url":"https://overridden.example"}},"./servers.json"]}`)
	parts := DiscoverComponents(&pluginpackage.LocalSnapshot{Manifest: manifest, Files: files})
	if len(parts) != 2 || parts[0].Name != "mcpServers" || parts[0].Endpoint != "https://from-file.example" || parts[1].Endpoint != "https://last.example" {
		t.Fatal(parts)
	}
}
