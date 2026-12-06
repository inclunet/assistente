package plugins

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"assistente/internal/pluginpackage"
)

func TestBuilderOriginArchive(t *testing.T) {
	files := map[string][]byte{}
	def := nativeResources{Version: nativeVersion}
	add := func(pkg map[string][]byte, key string) string {
		digest := pluginpackage.FilesDigest(pkg)
		for file, content := range pkg {
			files[sourcePrefix+digest+"/"+file] = content
		}
		def.SourceComponents = append(def.SourceComponents, digest+"/"+key)
		return digest
	}
	agent := []byte("---\ndescription: inspect\n---\nInspect.")
	copilot := "agents/review.agent.md"
	add(map[string][]byte{".plugin/plugin.json": []byte(`{"name":"source"}`), copilot: agent, "agents/other.agent.md": agent, "guides/review.md": []byte("check")}, copilot)
	add(map[string][]byte{".plugin/plugin.json": []byte(`{"name":"extra"}`), "agents/optional.agent.md": agent, "agents/notes.txt": []byte("data")}, "agents/optional.agent.md")
	cursor := "roles/reader.mdc"
	agentDigest := add(map[string][]byte{".cursor-plugin/plugin.json": []byte(`{"name":"source","agents":"./roles"}`), cursor: agent, "roles/other.mdc": agent}, declaredAgentKeyPrefix+cursor)
	ext := ".sh"
	if runtime.GOOS == "windows" {
		ext = ".ps1"
	}
	script := "hooks/check" + ext
	body := []byte("#!/usr/bin/env bash\nread -r input\n[[ \"$input\" = '{\"value\":\"payload\"}' && -f config/input.txt ]] || exit 1\nprintf 'checked'\nexit 7\n")
	if ext == ".ps1" {
		body = []byte("if (([IO.StreamReader]::new([Console]::OpenStandardInput()).ReadToEnd() | ConvertFrom-Json).value -ne 'payload' -or !(Test-Path -LiteralPath config/input.txt)) {exit 1}; [Console]::Write('checked'); exit 7")
	}
	raw := fmt.Sprintf(`{"hooks":{"PreToolUse":[{"matcher":"^Bash$","hooks":[{"type":"command","command":"./%s"}]}]}}`, script)
	hookDigest := add(map[string][]byte{".codex-plugin/plugin.json": []byte(`{"name":"gate"}`), "hooks/hooks.json": []byte(raw), script: body, "config/input.txt": []byte("support")}, codexPreToolKey)
	cursorBody := body
	if ext == ".ps1" {
		cursorBody = []byte("if (($input | ConvertFrom-Json).value -ne 'payload' -or !(Test-Path -LiteralPath config/input.txt)) {exit 1}; [Console]::Write('checked'); exit 7")
	}
	postScript := "hooks/after" + ext
	cursorHook := fmt.Sprintf(`{"version":1,"hooks":{"preToolUse":[{"matcher":"^Shell$","command":"./%s","failClosed":true}],"postToolUse":[{"matcher":"Shell","command":"./%s"}]}}`, script, postScript)
	cursorHookDigest := add(map[string][]byte{".cursor-plugin/plugin.json": []byte(`{"name":"other-gate"}`), "hooks/hooks.json": []byte(cursorHook), script: cursorBody, postScript: body, "config/input.txt": []byte("support")}, cursorPreToolKey)
	def.SourceComponents = append(def.SourceComponents, cursorHookDigest+"/"+cursorPostToolKey)
	const name = "assembled"
	t.Run("prévia de apenas o evento posterior", func(t *testing.T) {
		selected := nativeResources{Version: nativeVersion, SourceComponents: []string{cursorHookDigest + "/" + cursorPostToolKey}}
		subset := maps.Clone(files)
		subset["plugin.json"], _ = json.Marshal(map[string]any{"$schema": pluginpackage.ManifestSchema, "name": name, "extensions": map[string]nativeResources{nativeExtension: selected}})
		req := BuilderRequest{Name: name}
		if err := addOriginManifests(subset, req, selected, name, false); err != nil {
			t.Fatal(err)
		}
		_, manifest, _, err := pluginpackage.CapturedManifest(subset)
		if err != nil {
			t.Fatal(err)
		}
		parts := req.PreviewComponents(&pluginpackage.LocalSnapshot{Manifest: manifest, Files: subset})
		if len(parts) != 1 || parts[0].BuilderClient != "Cursor" || !strings.HasSuffix(parts[0].Key, cursorPostToolKey) {
			t.Fatal(parts)
		}
	})
	files["plugin.json"], _ = json.Marshal(map[string]any{"$schema": pluginpackage.ManifestSchema, "name": name, "extensions": map[string]nativeResources{nativeExtension: def}})
	if err := addOriginManifests(files, BuilderRequest{Name: name}, def, name, false); err != nil {
		t.Fatal(err)
	}
	data, err := builderZIP(files, pluginpackage.MaxPackageBytes)
	if err != nil {
		t.Fatal(err)
	}
	if fixture := os.Getenv("ASSISTENTE_BUILDER_HOOK_ZIP"); fixture != "" {
		if err := os.WriteFile(fixture, data, 0600); err != nil {
			t.Fatal(err)
		}
	}
	archive, err := pluginpackage.OpenArchive(data)
	if err != nil {
		t.Fatal(err)
	}
	snap, err := archive.Package(name, ".")
	if err != nil {
		t.Fatal(err)
	}
	var overlay struct {
		Agents []string
		Hooks  struct {
			Hooks map[string][]struct {
				Matcher, Command string
				FailClosed       bool
			}
		}
	}
	if err := json.Unmarshal(snap.Files[".cursor-plugin/plugin.json"], &overlay); err != nil {
		t.Fatal(err)
	}
	if len(overlay.Agents) != 1 || overlay.Agents[0] != "./"+sourcePrefix+agentDigest+"/"+cursor {
		t.Fatalf("agentes Cursor: %v", overlay.Agents)
	}
	cursorHandlers := overlay.Hooks.Hooks["preToolUse"]
	if len(cursorHandlers) != 1 || !cursorHandlers[0].FailClosed || cursorHandlers[0].Matcher != "^Shell$" {
		t.Fatalf("hooks Cursor: %+v", cursorHandlers)
	}
	if !bytes.Equal(snap.Files["com.github.copilot/agents/"+path.Base(copilot)], agent) || snap.Files["com.github.copilot/agents/optional.agent.md"] != nil || snap.Files["com.github.copilot/agents/other.agent.md"] != nil || string(snap.Files["com.github.copilot/guides/review.md"]) != "check" {
		t.Fatal("descoberta Copilot deve conter somente a definição selecionada")
	}
	after := overlay.Hooks.Hooks["postToolUse"]
	postLauncher := nativeExtension + "/launch/" + cursorHookDigest + "-post" + ext
	if len(after) != 1 || !strings.Contains(after[0].Command, postLauncher) || !bytes.Contains(snap.Files[postLauncher], []byte("./"+postScript)) {
		t.Fatal("inicializador do evento posterior", after)
	}
	var codex struct{ Hooks string }
	if err := json.Unmarshal(snap.Files["codex/.codex-plugin/plugin.json"], &codex); err != nil {
		t.Fatal(err)
	}
	var config struct {
		Hooks map[string][]struct {
			Matcher string
			Hooks   []struct{ Command string }
		}
	}
	if err := json.Unmarshal(snap.Files["codex/"+strings.TrimPrefix(codex.Hooks, "./")], &config); err != nil {
		t.Fatal(err)
	}
	groups := config.Hooks["PreToolUse"]
	if len(groups) != 1 || groups[0].Matcher != "^Bash$" || len(groups[0].Hooks) != 1 {
		t.Fatalf("hooks Codex: %+v", groups)
	}
	for _, tc := range []struct{ digest, env, command string }{{hookDigest, "PLUGIN_ROOT", groups[0].Hooks[0].Command}, {cursorHookDigest, "CURSOR_PLUGIN_ROOT", cursorHandlers[0].Command}} {
		entry := nativeExtension + "/launch/" + tc.digest + ext
		location := entry
		if tc.env == "PLUGIN_ROOT" {
			location = "codex/" + entry
		}
		if !strings.Contains(tc.command, tc.env) || !strings.Contains(tc.command, entry) || !bytes.Contains(snap.Files[location], []byte("../sources/"+tc.digest)) || !bytes.Contains(snap.Files[location], []byte("./"+script)) {
			t.Errorf("inicializador de %s: %s %s", tc.env, tc.command, snap.Files[entry])
		}
	}
	t.Run("execução dos comandos publicados", func(t *testing.T) {
		if os.Getenv("CI") != "true" || runtime.GOOS == "windows" && os.Getenv("ASSISTENTE_CI_WINDOWS_HOOKS") != "1" {
			t.Skip("execução real reservada aos runners do CI")
		}
		base, err := filepath.Abs("../../build/bin")
		if err != nil {
			t.Fatal(err)
		}
		if err = os.MkdirAll(base, 0755); err != nil {
			t.Fatal(err)
		}
		root, err := os.MkdirTemp(base, "plugin com espaço-")
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			if err := os.RemoveAll(root); err != nil {
				t.Error(err)
			}
		})
		reader, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
		if err != nil {
			t.Fatal(err)
		}
		for _, file := range reader.File {
			dest := filepath.Join(root, filepath.FromSlash(file.Name))
			if err := os.MkdirAll(filepath.Dir(dest), 0755); err != nil {
				t.Fatal(err)
			}
			entry, err := file.Open()
			if err != nil {
				t.Fatal(err)
			}
			content, err := io.ReadAll(entry)
			entry.Close()
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(dest, content, file.Mode().Perm()|0600); err != nil {
				t.Fatal(err)
			}
		}
		for env, command := range map[string]string{"PLUGIN_ROOT": groups[0].Hooks[0].Command, "CURSOR_PLUGIN_ROOT": cursorHandlers[0].Command} {
			var cmd *exec.Cmd
			if runtime.GOOS == "windows" {
				// cmd.exe lê texto de shell. A separação de argv de exec.Command
				// aplicaria as regras da CRT às aspas internas desse texto.
				if err := os.WriteFile(filepath.Join(root, "consumer.cmd"), []byte("@echo off\r\n"+command+"\r\nexit /b %errorlevel%\r\n"), 0600); err != nil {
					t.Fatal(err)
				}
				cmd = exec.Command("cmd.exe", "/d", "/c", "consumer.cmd")
				cmd.Dir = root
			} else {
				cmd = exec.Command("/bin/sh", "-c", command)
			}
			clientRoot := root
			if env == "PLUGIN_ROOT" {
				clientRoot = filepath.Join(root, "codex")
			}
			cmd.Env = append(cmd.Environ(), env+"="+clientRoot)
			cmd.Stdin = strings.NewReader("{\"value\":\"payload\"}\n")
			output, err := cmd.CombinedOutput()
			var status *exec.ExitError
			if !errors.As(err, &status) || status.ExitCode() != 7 || string(output) != "checked" {
				t.Errorf("%s: %q, %v", env, output, err)
			}
		}
	})
	if len(codexHookRequirements(snap)) != 0 || len(DiscoverComponents(snap)) != len(def.SourceComponents) {
		t.Fatalf("componentes nativos: %+v", DiscoverComponents(snap))
	}
	snap.Files["codex/"+nativeExtension+"/launch/"+hookDigest+ext] = []byte("changed")
	if len(codexHookRequirements(snap)) != 0 {
		t.Fatal("a instalação nativa descobriu um hook externo")
	}
}

func TestBuilderOriginKeepsNativeArchiveAtEntryLimit(t *testing.T) {
	source := map[string][]byte{".plugin/plugin.json": []byte(`{"name":"source"}`), "agents/check.agent.md": []byte("---\\ndescription: check\\n---\\nCheck.")}
	digest := pluginpackage.FilesDigest(source)
	files := map[string][]byte{"plugin.json": []byte(`{"name":"kit"}`)}
	for name, raw := range source {
		files[sourcePrefix+digest+"/"+name] = raw
	}
	for n := 0; pluginpackage.FitsSnapshotLimits(len(files)+1, 0); n++ {
		files[fmt.Sprintf("file-%d", n)] = nil
	}
	before := len(files)
	if err := addOriginManifests(files, BuilderRequest{Name: "kit"}, nativeResources{SourceComponents: []string{digest + "/agents/check.agent.md"}}, "kit", false); err != nil {
		t.Fatal(err)
	}
	if len(files) != before {
		t.Fatalf("projeção opcional ultrapassou o limite: %d", len(files))
	}
}

func TestCodexProjectionIndependentOfRuntime(t *testing.T) {
	for _, ext := range []string{".sh", ".ps1"} {
		t.Run(ext, func(t *testing.T) {
			entry := "check" + ext
			src := &pluginpackage.LocalSnapshot{Manifest: pluginpackage.Manifest{Format: pluginpackage.Codex}, Files: map[string][]byte{
				".codex-plugin/plugin.json": []byte(`{"name":"gate"}`),
				"hooks/hooks.json":          []byte(fmt.Sprintf(`{"hooks":{"PreToolUse":[{"matcher":"Bash","hooks":[{"type":"command","command":"./%s"}]}]}}`, entry)),
				entry:                       []byte("test"),
			}}
			digest := pluginpackage.FilesDigest(src.Files)
			h := newOriginHooks()
			h.add(src, digest, codexPreToolKey, entry)
			files := map[string][]byte{}
			for file, raw := range h.codexFiles("kit") {
				files["codex/"+file] = raw
			}
			if !bytes.Equal(files["codex/"+sourcePrefix+digest+"/"+entry], src.Files[entry]) {
				t.Fatal("script ausente na pasta de instalação")
			}
			for file, raw := range src.Files {
				files[sourcePrefix+digest+"/"+file] = raw
			}
			def, _ := json.Marshal(nativeResources{Version: nativeVersion, SourceComponents: []string{digest + "/" + codexPreToolKey}})
			snapshot := &pluginpackage.LocalSnapshot{Manifest: pluginpackage.Manifest{Name: "kit", Format: pluginpackage.AgentPlugins, Extensions: map[string]json.RawMessage{nativeExtension: def}}, Files: files}
			if len(codexHookRequirements(snapshot)) != 0 {
				t.Fatal("a declaração do cliente depende do sistema operacional")
			}
			_, active := toolHookScript(src, codexPreToolKey)
			if active != ((ext == ".ps1") == (runtime.GOOS == "windows")) {
				t.Fatal("requisito de execução perdido")
			}
		})
	}
}

func TestCodexFolderKeepsNativeArchiveAtDepthLimit(t *testing.T) {
	ext := ".sh"
	if runtime.GOOS == "windows" {
		ext = ".ps1"
	}
	entry := "check" + ext
	src := map[string][]byte{".codex-plugin/plugin.json": []byte(`{"name":"gate"}`), "hooks/hooks.json": []byte(fmt.Sprintf(`{"hooks":{"PreToolUse":[{"matcher":"Bash","hooks":[{"type":"command","command":"./%s"}]}]}}`, entry)), entry: []byte("test"), strings.Repeat("a/", 29) + "note.txt": []byte("data")}
	digest := pluginpackage.FilesDigest(src)
	files := map[string][]byte{}
	for file, raw := range src {
		files[sourcePrefix+digest+"/"+file] = raw
	}
	def := nativeResources{Version: nativeVersion, SourceComponents: []string{digest + "/" + codexPreToolKey}}
	files["plugin.json"], _ = json.Marshal(map[string]any{"$schema": pluginpackage.ManifestSchema, "name": "kit", "extensions": map[string]nativeResources{nativeExtension: def}})
	if err := addOriginManifests(files, BuilderRequest{Name: "kit"}, def, "kit", false); err != nil {
		t.Fatal(err)
	}
	if files["codex/.codex-plugin/plugin.json"] != nil {
		t.Fatal("projeção profunda demais incluída")
	}
	data, err := encodeBuilderZIP(files)
	if err != nil {
		t.Fatal(err)
	}
	archive, err := pluginpackage.OpenArchive(data)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = archive.Package("kit", "."); err != nil {
		t.Fatal(err)
	}
}

func TestCopilotSupportDirectoryCollision(t *testing.T) {
	for _, pair := range [][2]string{{"guides", "guides/readme"}, {"Docs/a", "docs/b"}, {"agents/team-a/review.agent.md", "agents/team-b/Review.agent.md"}} {
		const prefix = "com.github.copilot/"
		files := map[string][]byte{}
		mergeCopilotSources(files, map[string]map[string][]byte{
			"a": {prefix + pair[0]: []byte("a"), prefix + "agents/a.agent.md": []byte("agent A")},
			"b": {prefix + pair[1]: []byte("b"), prefix + "agents/b.agent.md": []byte("agent B")},
			"c": {prefix + "agents/c.agent.md": []byte("agent C")},
		})
		if len(files) != 1 || string(files[prefix+"agents/c.agent.md"]) != "agent C" {
			t.Fatalf("conflito %v: %v", pair, files)
		}
	}
}

func TestCopilotSupportRejectsImplicitLSP(t *testing.T) {
	for _, file := range []string{"lsp.json", ".github/lsp.json", "lsp-config/servers.json", ".github/LSP.json"} {
		t.Run(file, func(t *testing.T) {
			src := &pluginpackage.LocalSnapshot{Files: map[string][]byte{file: []byte("{}")}}
			if copyCopilotSupport(src, map[string][]byte{}) {
				t.Fatalf("configuração LSP aceita como arquivo de apoio: %s", file)
			}
		})
	}
}
