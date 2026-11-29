package jobs

import (
	"assistente/internal/pluginpackage"
	"strings"
	"testing"
)

func TestPackagedJobUsesArchiveFileBudget(t *testing.T) {
	const header = "id: revisar\nname: Revisar\ntool: notify\ntriggers: [{type: manual}]\ninputs:\n  text: "
	data := []byte(header + strings.Repeat("a", 100<<10))
	job, err := ParsePackageDefinition(data)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := MarshalPackageDefinition(job); err != nil {
		t.Fatal(err)
	}
	if _, err := ParsePackageDefinition(make([]byte, pluginpackage.MaxFileBytes+1)); err == nil {
		t.Fatal("file budget ignored")
	}
}

func TestNativePackageRejectsUnknownAndTrailingDefinitions(t *testing.T) {
	const job = "id: revisar\nname: Revisar\ntool: notify\ntriggers: [{type: manual}]\n"
	for _, suffix := range []string{"plugin_installation_id: owner-only\n", "---\n" + job} {
		if _, err := ParsePackageDefinition([]byte(job + suffix)); err == nil {
			t.Errorf("aceitou definição adicional ou campo local: %q", suffix)
		}
	}
}
