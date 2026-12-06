package plugins

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io/fs"
	"strings"

	"assistente/internal/commandjson"
	"assistente/internal/pluginpackage"
	"assistente/internal/tools"
	"github.com/tidwall/sjson"
)

// Describe only the selected OpenAI configuration. Installation cannot start handlers.
func codexHookRequirements(snap *pluginpackage.LocalSnapshot) []Component {
	origin, declaration, problem := codexHookDeclaration(snap)
	if problem != nil || origin == "" {
		return problem
	}
	const conventional = "hooks/hooks.json"
	if declaration != nil {
		if entry, source, ok := singleCodexHookSource(snap, origin, declaration); ok {
			parts := hookFileComponents(entry, source, pluginpackage.Codex)
			for i := range parts {
				if parts[i].Name == "PreToolUse" {
					parts[i].Key = codexPreToolKey
				}
			}
			return parts
		}
	}
	if declaration == nil {
		if raw, exists := snap.Files[conventional]; exists {
			return hookFileComponents(conventional, raw, pluginpackage.Codex)
		}
		return nil
	}
	const key = "manifest/com.openai/hooks"
	invalid := Component{Key: key, Entry: "hooks", Name: "hooks", Kind: "hook", Reason: "hookConfiguration"}
	if len(declaration) > 64<<10 {
		invalid.Reason = "hookInspectionLimit"
		return []Component{invalid}
	}
	entries := []json.RawMessage{declaration}
	if bytes.HasPrefix(bytes.TrimSpace(declaration), []byte("[")) {
		if json.Unmarshal(declaration, &entries) != nil {
			return []Component{invalid}
		}
		if len(entries) > 64 {
			invalid.Reason = "hookInspectionLimit"
			return []Component{invalid}
		}
	}
	var result []Component
	seen := map[string]bool{}
	for n, entry := range entries {
		label := fmt.Sprintf("%s/%d", key, n+1)
		source := entry
		if bytes.HasPrefix(bytes.TrimSpace(entry), []byte(`"`)) {
			var name string
			if json.Unmarshal(entry, &name) != nil {
				return []Component{invalid}
			}
			file, ok := strings.CutPrefix(name, "./")
			if !ok || !fs.ValidPath(file) || file == "." || strings.ContainsAny(file, "\\:\x00") {
				return []Component{invalid}
			}
			if seen[file] {
				continue
			}
			seen[file] = true
			label = file
			var exists bool
			source, exists = snap.Files[file]
			if !exists {
				result = append(result, Component{Key: fmt.Sprintf("%s/%d/missing", key, n+1), Name: file, Entry: file, Kind: "hook", Reason: "missingPackageFile"})
				continue
			}
		}
		parts := hookFileComponents(label, source, pluginpackage.Codex)
		for i := range parts {
			parts[i].Key = fmt.Sprintf("%s/%d/%s", key, n+1, parts[i].Key)
		}
		result = append(result, parts...)
	}
	return result
}

func codexHookDeclaration(snap *pluginpackage.LocalSnapshot) (string, json.RawMessage, []Component) {
	manifest := snap.Manifest
	var declaration json.RawMessage
	origin := ".codex-plugin/plugin.json"
	switch manifest.Format {
	case pluginpackage.Codex:
		declaration = manifest.HookDeclaration
	case pluginpackage.AgentPlugins:
		source := "plugin.json"
		label := "com.openai"
		origin = source
		raw, exists := manifest.Extensions["com.openai"]
		if !exists {
			source = ".codex-plugin/plugin.json"
			label = source
			origin = source
			raw, exists = snap.Files[source]
			if !exists {
				break
			}
		}
		if len(raw) > 1<<20 {
			return "", nil, []Component{{Key: "manifest/com.openai", Name: label, Entry: source, Kind: "hostRequirement", Reason: "hookInspectionLimit"}}
		}
		var extension map[string]json.RawMessage
		if json.Unmarshal(raw, &extension) != nil || extension == nil {
			return "", nil, []Component{{Key: "manifest/com.openai", Name: label, Entry: source, Kind: "hostRequirement", Reason: "manifestConfiguration"}}
		}
		declaration = extension["hooks"]
		if declaration != nil {
			// A projeção comum usa a mesma classificação de campos do manifesto Codex.
			if origin == "plugin.json" {
				extension["name"], _ = json.Marshal(manifest.Name)
			}
			projected, _ := json.Marshal(extension)
			_, checked, _, err := pluginpackage.CapturedManifest(map[string][]byte{".codex-plugin/plugin.json": projected})
			if err != nil || len(checked.Unmapped) != 0 {
				return "", nil, []Component{{Key: "manifest/com.openai", Name: label, Entry: source, Kind: "hostRequirement", Reason: "manifestConfiguration"}}
			}
		}
	default:
		return "", nil, nil
	}
	return origin, declaration, nil
}

// Uma única declaração usa o mesmo seletor de evento e a mesma autorização
// da disposição convencional. Fontes compostas conservam o diagnóstico individual.
func singleCodexHookSource(snap *pluginpackage.LocalSnapshot, origin string, declaration json.RawMessage) (string, []byte, bool) {
	decl := bytes.TrimSpace(declaration)
	if len(decl) == 0 {
		raw, ok := snap.Files["hooks/hooks.json"]
		return "hooks/hooks.json", raw, ok
	}
	if len(decl) > 64<<10 {
		return "", nil, false
	}
	if decl[0] == '{' {
		return origin, decl, true
	}
	var name string
	if json.Unmarshal(decl, &name) != nil {
		return "", nil, false
	}
	file, ok := strings.CutPrefix(name, "./")
	if !ok || file == "." || !fs.ValidPath(file) || strings.ContainsAny(file, "\\:\x00") {
		return "", nil, false
	}
	raw, ok := snap.Files[file]
	return file, raw, ok
}

func executableCodexHookSource(snap *pluginpackage.LocalSnapshot) (string, []byte, bool) {
	origin, decl, problem := codexHookDeclaration(snap)
	if problem != nil || origin == "" || (snap.Manifest.Format != pluginpackage.Codex && decl == nil) {
		return "", nil, false
	}
	return singleCodexHookSource(snap, origin, decl)
}

// Só ativa o evento convencional cujo único handler pode ser executado pelo runner nativo.
func codexPreToolScript(snap *pluginpackage.LocalSnapshot) (string, bool) {
	if len(snap.Manifest.Unmapped) != 0 {
		return "", false
	}
	_, raw, ok := executableCodexHookSource(snap)
	if !ok || len(raw) > 64<<10 {
		return "", false
	}
	if _, err := commandjson.Canonicalize(raw); err != nil {
		return "", false
	}
	var doc map[string]json.RawMessage
	var events map[string]json.RawMessage
	var groups []map[string]json.RawMessage
	var handlers []map[string]string
	if json.Unmarshal(raw, &doc) != nil || len(doc) != 1 ||
		json.Unmarshal(doc["hooks"], &events) != nil || len(events) != 1 ||
		json.Unmarshal(events["PreToolUse"], &groups) != nil || len(groups) != 1 || len(groups[0]) != 2 ||
		(string(groups[0]["matcher"]) != `"Bash"` && string(groups[0]["matcher"]) != `"^Bash$"`) ||
		json.Unmarshal(groups[0]["hooks"], &handlers) != nil || len(handlers) != 1 ||
		len(handlers[0]) != 2 || handlers[0]["type"] != "command" {
		return "", false
	}
	return handlers[0]["command"], true
}

func applyCodexPreToolOutput(call *tools.ToolCall, raw []byte) error {
	raw = bytes.TrimSpace(raw)
	// Texto informativo em stdout não altera a decisão de PreToolUse.
	if len(raw) == 0 || (raw[0] != '{' && raw[0] != '[') {
		return nil
	}
	if _, err := commandjson.Canonicalize(raw); err != nil {
		return errHookOutput
	}
	var envelope map[string]json.RawMessage
	if json.Unmarshal(raw, &envelope) != nil || envelope == nil {
		return errHookOutput
	}
	if len(envelope) == 0 {
		return nil
	}
	var response map[string]json.RawMessage
	if len(envelope) != 1 || json.Unmarshal(envelope["hookSpecificOutput"], &response) != nil || string(response["hookEventName"]) != `"PreToolUse"` {
		return errHookOutput
	}
	switch string(response["permissionDecision"]) {
	case `"deny"`:
		return errHookVeto
	case `"allow"`:
	default:
		return errHookOutput
	}
	for key := range response {
		switch key {
		case "hookEventName", "permissionDecision", "permissionDecisionReason", "updatedInput":
		default:
			return errHookOutput
		}
	}
	update, ok := response["updatedInput"]
	if !ok {
		return nil
	}
	var fields map[string]string
	if json.Unmarshal(update, &fields) != nil || len(fields) != 1 || strings.TrimSpace(fields["command"]) == "" {
		return errHookOutput
	}
	original := []byte(call.Function.Arguments)
	if _, err := commandjson.Canonicalize(original); err != nil {
		return errHookOutput
	}
	var args map[string]json.RawMessage
	if json.Unmarshal(original, &args) != nil || args == nil {
		return errHookOutput
	}
	for key := range args {
		if strings.EqualFold(key, "command") && key != "command" {
			return errHookOutput
		}
	}
	// O decoder nativo aceita aliases cuja precedência depende da ordem.
	// Substitua apenas o valor selecionado, mantendo todos os demais bytes.
	encoded, err := sjson.Set(call.Function.Arguments, "command", fields["command"])
	if err != nil {
		return err
	}
	call.Function.Arguments = encoded
	return nil
}
