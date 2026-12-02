package app

import (
	"strings"
	"testing"

	"assistente/internal/mcp"
	"assistente/internal/questionnaire"
)

func TestMCPStdioConfirmationShowsLaunchWithoutEnvValues(t *testing.T) {
	payload, _ := mcpStdioConfigConfirmation(mcp.ServerConfig{
		Slug:        "local",
		Command:     "test-server",
		Args:        []string{"with spaces"},
		Env:         map[string]string{"MCP_TOKEN": "secret-value"},
		Enabled:     true,
		AutoConnect: true,
	})
	if payload.Kind != questionnaire.KindDecision || len(payload.Actions) != 2 || !payload.Actions[0].Primary {
		t.Fatalf("diálogo de decisão inválido: %#v", payload)
	}
	if payload.Hint.Key != "app.questionnaire.stdioMcp.automatic" || len(payload.Questions) != 2 {
		t.Fatalf("diálogo deve mostrar autoconexão e detalhes: %#v", payload)
	}
	argv, env := payload.Questions[0], payload.Questions[1]
	if !strings.Contains(argv.Content, `"test-server"`) || !strings.Contains(argv.Content, `"with spaces"`) {
		t.Errorf("diálogo não mostra executável e argumentos: %#v", argv)
	}
	if !strings.Contains(env.Content, `"MCP_TOKEN"`) || strings.Contains(env.Content, "secret-value") {
		t.Fatalf("diálogo deve mostrar apenas as chaves de ambiente: %#v", env)
	}
}
