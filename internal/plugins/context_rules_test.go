package plugins

import (
	"testing"

	"assistente/internal/pluginpackage"
)

func TestCursorFileRuleAndSkillSharePackage(t *testing.T) {
	snapshot := &pluginpackage.LocalSnapshot{Manifest: pluginpackage.Manifest{Format: pluginpackage.Cursor}, Files: map[string][]byte{
		"rules/ui.mdc":         []byte("---\nglobs: '**/*.tsx'\n---\nUse componentes nativos."),
		"skills/note/SKILL.md": []byte("---\ndescription: Read a note\n---\nRead"),
	}}
	found := map[string]bool{}
	for _, c := range DiscoverComponents(snapshot) {
		if c.Reason != "" {
			t.Fatalf("componente indisponível: %+v", c)
		}
		found[c.Kind] = true
	}
	if !found["contextRule"] || !found["skill"] {
		t.Fatal(found)
	}
}
