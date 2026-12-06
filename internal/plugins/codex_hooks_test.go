package plugins

import (
	"assistente/internal/commandjson"
	"assistente/internal/pluginpackage"
	"assistente/internal/tools"
	"encoding/json"
	"runtime"
	"strings"
	"testing"
)

func TestCodexHookRequirementsFromCapturedManifest(t *testing.T) {
	const config = `{"hooks":{"PreToolUse":[{"matcher":"Bash","hooks":[{"type":"command","command":"./check.sh"}]}]}}`
	const other = `{"hooks":{"Stop":[{}]}}`
	for _, tc := range []struct {
		name, manifest, raw, event, reason string
		blocked                            bool
	}{
		{"convencional", ".codex-plugin/plugin.json", `{"name":"team"}`, "Stop", "hookExecutionPending", true},
		{"inline", ".codex-plugin/plugin.json", `{"name":"team","hooks":` + config + `}`, "PreToolUse", "hookExecutionPending", true},
		{"comum", "plugin.json", `{"$schema":"` + pluginpackage.ManifestSchema + `","name":"team","extensions":{"com.openai":{"hooks":["./custom.json","./custom.json"]}}}`, "PreToolUse", "hookExecutionPending", true},
		{"ausente", ".codex-plugin/plugin.json", `{"name":"team","hooks":"./missing.json"}`, "missing.json", "missingPackageFile", true},
		{"externo", ".codex-plugin/plugin.json", `{"name":"team","hooks":"./../outside"}`, "hooks", "hookConfiguration", true},
		{"lista vazia", ".codex-plugin/plugin.json", `{"name":"team","hooks":[]}`, "", "", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			files := map[string][]byte{tc.manifest: []byte(tc.raw), "custom.json": []byte(config), "hooks/hooks.json": []byte(other), "skills/note/SKILL.md": []byte("---\nname: note\ndescription: Notes\n---\nRead.")}
			_, manifest, _, err := pluginpackage.CapturedManifest(files)
			if err != nil {
				t.Fatal(err)
			}
			components := DiscoverComponents(&pluginpackage.LocalSnapshot{Manifest: manifest, Files: files})
			var hooks, skills int
			for _, c := range components {
				switch c.Kind {
				case "hook":
					hooks++
					if c.Name != tc.event || c.Reason != tc.reason || c.HookScript != "" {
						t.Fatal(c)
					}
				case "skill":
					skills++
					if (c.Reason != "") != tc.blocked {
						t.Fatal(c)
					}
				default:
					t.Fatal(c)
				}
			}
			if skills != 1 || hooks > 1 || (hooks == 1) != (tc.event != "") {
				t.Fatal(components)
			}
		})
	}
}

func TestCommonManifestSelectsCodexHookSource(t *testing.T) {
	const overlay = `{"name":"kit","hooks":{"hooks":{"Interrupt":[{}]}}}`
	for _, tc := range []struct{ name, fields, overlay, event string }{
		{"overlay", "", overlay, "Interrupt"},
		{"explicit", `,"extensions":{"com.openai":{}}`, overlay, "Stop"},
		{"default", "", "", "Stop"},
	} {
		files := map[string][]byte{"plugin.json": []byte(`{"name":"kit","$schema":"` + pluginpackage.ManifestSchema + `"` + tc.fields + `}`), "hooks/hooks.json": []byte(`{"hooks":{"Stop":[{}]}}`)}
		if tc.overlay != "" {
			files[".codex-plugin/plugin.json"] = []byte(tc.overlay)
		}
		_, m, _, err := pluginpackage.CapturedManifest(files)
		if err != nil {
			t.Fatal(err)
		}
		parts := DiscoverComponents(&pluginpackage.LocalSnapshot{Manifest: m, Files: files})
		if len(parts) != 1 || parts[0].Name != tc.event {
			t.Fatal(tc.name, parts)
		}
	}
}

func TestCodexHookDeclarationBoundsAndKeys(t *testing.T) {
	snap := &pluginpackage.LocalSnapshot{Manifest: pluginpackage.Manifest{Format: pluginpackage.Codex}, Files: map[string][]byte{"custom.json": []byte(`{"hooks":{"PreToolUse":[{}]}}`)}}
	snap.Manifest.HookDeclaration = []byte(`["./custom.json","./1/custom.json#PreToolUse"]`)
	parts := DiscoverComponents(snap)
	if len(parts) != 2 || parts[0].Key == parts[1].Key {
		t.Fatal(parts)
	}
	for _, count := range []int{64, 65} {
		snap.Manifest.HookDeclaration = []byte("[" + strings.Repeat(`"./custom.json",`, count-1) + `"./custom.json"]`)
		parts := DiscoverComponents(snap)
		if len(parts) != 1 || (parts[0].Reason == "hookInspectionLimit") != (count > 64) {
			t.Fatal(count, parts)
		}
	}
}

func TestCodexInvalidOverlayReportsSelectedFile(t *testing.T) {
	const path = ".codex-plugin/plugin.json"
	for _, tc := range []struct{ raw, reason string }{{"{", "manifestConfiguration"}, {strings.Repeat(" ", (1<<20)+1), "hookInspectionLimit"}} {
		snap := &pluginpackage.LocalSnapshot{Manifest: pluginpackage.Manifest{Format: pluginpackage.AgentPlugins}, Files: map[string][]byte{path: []byte(tc.raw)}}
		parts := DiscoverComponents(snap)
		if len(parts) != 1 || parts[0].Name != path || parts[0].Entry != path || parts[0].Reason != tc.reason {
			t.Fatal(parts)
		}
	}
}

func TestCodexPreToolRewrite(t *testing.T) {
	ext := ".sh"
	if runtime.GOOS == "windows" {
		ext = ".ps1"
	}
	script := "hooks/update" + ext
	config := `{"hooks":{"PreToolUse":[{"matcher":"Bash","hooks":[{"type":"command","command":"./` + script + `"}]}]}}`
	snap := pluginpackage.LocalSnapshot{Manifest: pluginpackage.Manifest{Format: pluginpackage.Codex}, Files: map[string][]byte{"hooks/hooks.json": []byte(config), script: []byte("# script")}}
	snap.Files["skills/notes/SKILL.md"] = []byte("---\nname: notes\ndescription: Notes\n---\nRead.")
	var exposed bool
	for _, part := range DiscoverComponents(&snap) {
		if part.Kind == "skill" && part.Name == "notes" && part.Reason == "" {
			exposed = true
		}
	}
	if !exposed {
		t.Fatal("a skill irmã do hook deve estar disponível")
	}
	entry, ok := toolHookScript(&snap, codexPreToolKey)
	if !ok || entry != script {
		t.Fatalf("script %q, ativo=%v", entry, ok)
	}
	const original = `{"command":"echo original","timeout_seconds":33,"working_directory":"work"}`
	// O shell nativo usa o último alias de cada campo e a ordem tem que sobreviver à troca.
	for _, key := range []string{"command", `co\u006dmand`} {
		original := `{"` + key + `":"a","working_directory":"one","WORKING_DIRECTORY":"two","timeout_seconds":1,"TIMEOUT_SECONDS":2}`
		call := tools.ToolCall{Function: tools.FunctionCall{Arguments: original}}
		err := applyCodexPreToolOutput(&call, []byte(`{"hookSpecificOutput":{"hookEventName":"PreToolUse","permissionDecision":"allow","updatedInput":{"command":"b"}}}`))
		var decoded struct {
			Command   string
			Directory string `json:"working_directory"`
			Timeout   int    `json:"timeout_seconds"`
		}
		if err != nil || json.Unmarshal([]byte(call.Function.Arguments), &decoded) != nil || decoded.Command != "b" || decoded.Directory != "two" || decoded.Timeout != 2 {
			t.Fatalf("argumentos=%s erro=%v", call.Function.Arguments, err)
		}
		if _, err := commandjson.Canonicalize([]byte(call.Function.Arguments)); err != nil {
			t.Fatal(err)
		}
	}
	for _, output := range []string{"", "checagem concluída", "{}"} {
		call := tools.ToolCall{Function: tools.FunctionCall{Arguments: original}}
		if err := applyCodexPreToolOutput(&call, []byte(output)); err != nil || call.Function.Arguments != original {
			t.Fatalf("texto informativo: %q, %v", output, err)
		}
	}
	for _, tc := range []struct {
		name, decision, update string
		wantErr                bool
	}{
		{"rewrite", "allow", `, "updatedInput":{"command":"echo final"}`, false},
		{"deny", "deny", "", true}, {"extra", "allow", `,"updatedInput":{"command":"echo final","working_directory":"other"}`, true},
		{"duplicate", "allow", `,"updatedInput":{"command":"echo final","command":"echo second"}`, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			call := tools.ToolCall{Function: tools.FunctionCall{Arguments: original}}
			err := applyCodexPreToolOutput(&call, []byte(`{"hookSpecificOutput":{"hookEventName":"PreToolUse","permissionDecision":"`+tc.decision+`"`+tc.update+`}}`))
			if (err != nil) != tc.wantErr {
				t.Fatalf("erro=%v", err)
			}
			if tc.wantErr {
				if call.Function.Arguments != original {
					t.Fatal("argumentos alterados na falha")
				}
				return
			}
			var got map[string]any
			if json.Unmarshal([]byte(call.Function.Arguments), &got) != nil || got["command"] != "echo final" || got["working_directory"] != "work" || got["timeout_seconds"] != float64(33) {
				t.Fatal(got)
			}
		})
	}
}

func TestDeclaredCodexHookUsesNativeSelector(t *testing.T) {
	entry := "check.sh"
	if runtime.GOOS == "windows" {
		entry = "check.ps1"
	}
	config := `{"hooks":{"PreToolUse":[{"matcher":"Bash","hooks":[{"type":"command","command":"./` + entry + `"}]}]}}`
	for _, common := range []bool{true, false} {
		for _, decl := range []string{config, `"./config/check.json"`} {
			files := map[string][]byte{".codex-plugin/plugin.json": []byte(`{"name":"team","hooks":` + decl + `}`), "config/check.json": []byte(config), entry: []byte("fixture")}
			if common {
				files["plugin.json"] = []byte(`{"name":"team","$schema":"` + pluginpackage.ManifestSchema + `","extensions":{"com.openai":{"hooks":` + decl + `}}}`)
				delete(files, ".codex-plugin/plugin.json")
			}
			_, m, _, err := pluginpackage.CapturedManifest(files)
			if err != nil {
				t.Fatal(err)
			}
			snap := &pluginpackage.LocalSnapshot{Manifest: m, Files: files}
			parts := DiscoverComponents(snap)
			hooks := newOriginHooks()
			hooks.add(snap, "revision", codexPreToolKey, entry)
			if len(hooks.codex) != 1 || hooks.codex[0]["matcher"] != "Bash" {
				t.Fatal(hooks.codex)
			}
			if len(parts) != 1 || parts[0].Key != codexPreToolKey || parts[0].Reason != "" || parts[0].HookScript != entry {
				t.Fatal(parts)
			}
		}
	}
}

func TestCodexHookWithUnknownConstraintStaysUnavailable(t *testing.T) {
	const fields = `"requiredPolicy":true,"hooks":{"hooks":{"PreToolUse":[{"matcher":"Bash","hooks":[{"type":"command","command":"./check.sh"}]}]}}`
	for _, common := range []bool{false, true} {
		files := map[string][]byte{".codex-plugin/plugin.json": []byte(`{"name":"team",` + fields + `}`), "check.sh": []byte("fixture")}
		if common {
			files["plugin.json"] = []byte(`{"name":"team","$schema":"` + pluginpackage.ManifestSchema + `","extensions":{"com.openai":{` + fields + `}}}`)
		}
		_, m, _, err := pluginpackage.CapturedManifest(files)
		if err != nil {
			t.Fatal(err)
		}
		snap := &pluginpackage.LocalSnapshot{Manifest: m, Files: files}
		if _, ok := portableHookScript(snap, codexPreToolKey); ok {
			t.Fatal("restrição desconhecida descartada")
		}
	}
}
