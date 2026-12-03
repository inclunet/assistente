package plugins

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io/fs"
	"strings"

	"assistente/internal/pluginpackage"
)

// Describe only the selected OpenAI configuration. Installation cannot start handlers.
func codexHookRequirements(snap *pluginpackage.LocalSnapshot) []Component {
	manifest := snap.Manifest
	var declaration json.RawMessage
	switch manifest.Format {
	case pluginpackage.Codex:
		declaration = manifest.HookDeclaration
	case pluginpackage.AgentPlugins:
		source := "plugin.json"
		label := "com.openai"
		raw, exists := manifest.Extensions["com.openai"]
		if !exists {
			source = ".codex-plugin/plugin.json"
			label = source
			raw, exists = snap.Files[source]
			if !exists {
				break
			}
		}
		if len(raw) > 1<<20 {
			return []Component{{Key: "manifest/com.openai", Name: label, Entry: source, Kind: "hostRequirement", Reason: "hookInspectionLimit"}}
		}
		var extension map[string]json.RawMessage
		if json.Unmarshal(raw, &extension) != nil || extension == nil {
			return []Component{{Key: "manifest/com.openai", Name: label, Entry: source, Kind: "hostRequirement", Reason: "manifestConfiguration"}}
		}
		declaration = extension["hooks"]
	default:
		return nil
	}
	const conventional = "hooks/hooks.json"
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
