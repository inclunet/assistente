package chat

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"assistente/internal/configdir"
	"assistente/internal/profiles"
	"assistente/internal/tools"
)

type policyMetadataTool struct {
	name  string
	pkg   string
	optIn bool
}

func (t policyMetadataTool) Name() string                { return t.name }
func (t policyMetadataTool) Description() string         { return t.name }
func (t policyMetadataTool) Parameters() json.RawMessage { return json.RawMessage(`{"type":"object"}`) }
func (t policyMetadataTool) CatalogMetadata() tools.CatalogMetadata {
	return tools.CatalogMetadata{Package: t.pkg}
}
func (t policyMetadataTool) Execute(context.Context, json.RawMessage) (tools.ToolResult, error) {
	return tools.ToolResult{}, nil
}

func TestParseToolPolicySelectorNormalizaAliases(t *testing.T) {
	tests := map[string]string{
		"mcp/atlassian/*":       "mcp/atlassian/*",
		"mcp:atlassian/*":       "mcp/atlassian/*",
		"mcp_atlassian__*":      "mcp/atlassian/*",
		"mcp__atlassian__*":     "mcp/atlassian/*",
		"package/history/*":     "package/history/*",
		"history/*":             "package/history/*",
		"mcp/*":                 "mcp/*",
		"mcp_*__*":              "mcp/*",
		"package/*":             "package/*",
		"*":                     "*",
		"mcp_atlassian__search": "mcp_atlassian__search",
	}
	for raw, want := range tests {
		t.Run(raw, func(t *testing.T) {
			got, ok := ParseToolPolicySelector(raw)
			if !ok || got.Canonical != want {
				t.Fatalf("ParseToolPolicySelector(%q) = %#v, %v; esperado %q", raw, got, ok, want)
			}
		})
	}
}

func TestParseToolPolicySelectorRejeitaEscoposNaoCanonicos(t *testing.T) {
	for _, raw := range []string{
		"mcp/atlassian cloud/*",
		"mcp:atlassian\tcloud/*",
		"package/my package/*",
		"my package/*",
	} {
		t.Run(raw, func(t *testing.T) {
			if selector, ok := ParseToolPolicySelector(raw); ok {
				t.Fatalf("seletor não canônico deveria ser rejeitado: %#v", selector)
			}
		})
	}
}

func TestToolPolicyMatcherPrecedenciaEDesempateRestritivo(t *testing.T) {
	matcher := NewToolPolicyMatcher(map[string]string{
		"mcp/*":                       string(ToolPolicyPreloaded),
		"mcp/atlassian/*":             string(ToolPolicyOnDemand),
		"mcp:atlassian/*":             string(ToolPolicyPreloaded),
		"mcp_atlassian__create_issue": string(ToolPolicyDisabled),
		"package/history/*":           string(ToolPolicyPreloaded),
		"history/*":                   string(ToolPolicyOnDemand),
		"search_conversations":        string(ToolPolicyDisabled),
	}, string(ToolPolicyDisabled))

	tests := []struct {
		name   string
		target ToolPolicyTarget
		want   ToolPolicyState
	}{
		{"literal disabled vence wildcard específico", ToolPolicyTarget{Name: "mcp_atlassian__create_issue", MCPServerSlug: "atlassian"}, ToolPolicyDisabled},
		{"wildcard específico vence geral", ToolPolicyTarget{Name: "mcp_atlassian__search", MCPServerSlug: "atlassian"}, ToolPolicyOnDemand},
		{"wildcard geral cobre outro MCP", ToolPolicyTarget{Name: "mcp_slack__send", MCPServerSlug: "slack"}, ToolPolicyPreloaded},
		{"literal builtin vence pacote", ToolPolicyTarget{Name: "search_conversations", Package: "history"}, ToolPolicyDisabled},
		{"aliases empatados escolhem restritivo", ToolPolicyTarget{Name: "history_other", Package: "history"}, ToolPolicyOnDemand},
		{"default rege sem correspondência", ToolPolicyTarget{Name: "read_file", Package: "filesystem"}, ToolPolicyDisabled},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := matcher.Resolve(tc.target).State; got != tc.want {
				t.Fatalf("estado = %s, esperado %s", got, tc.want)
			}
		})
	}
}

func TestToolPolicyMatcherWildcardPermissivoNaoElevaOptIn(t *testing.T) {
	matcher := NewToolPolicyMatcher(map[string]string{
		"*":     string(ToolPolicyPreloaded),
		"job":   string(ToolPolicyOnDemand),
		"mcp/*": string(ToolPolicyPreloaded),
	}, string(ToolPolicyOnDemand))

	if got := matcher.Resolve(ToolPolicyTarget{Name: "text_edit", Package: "filesystem", OptIn: true}).State; got != ToolPolicyDisabled {
		t.Fatalf("wildcard não deveria elevar opt-in, got %s", got)
	}
	if got := matcher.Resolve(ToolPolicyTarget{Name: "job", Package: "job", OptIn: true}).State; got != ToolPolicyOnDemand {
		t.Fatalf("literal deveria poder autorizar opt-in, got %s", got)
	}
}

func TestToolPolicySelectorMatchesNamespaces(t *testing.T) {
	mcpAll, _ := ParseToolPolicySelector("mcp/*")
	mcpServer, _ := ParseToolPolicySelector("mcp/atlassian/*")
	pkg, _ := ParseToolPolicySelector("package/history/*")
	native, _ := ParseToolPolicySelector("*")

	mcpTarget := ToolPolicyTarget{Name: "mcp_atlassian__search", MCPServerSlug: "atlassian"}
	nativeTarget := ToolPolicyTarget{Name: "search_conversations", Package: "history"}
	if !mcpAll.Matches(mcpTarget) || !mcpServer.Matches(mcpTarget) || native.Matches(mcpTarget) {
		t.Fatal("seletores MCP/native não reconheceram namespaces")
	}
	if !pkg.Matches(nativeTarget) || !native.Matches(nativeTarget) || mcpAll.Matches(nativeTarget) {
		t.Fatal("seletores de package/native não reconheceram metadata")
	}
}

func TestEffectiveToolPolicyExpandePackagePelosMetadadosDoRegistry(t *testing.T) {
	registry := tools.NewRegistry()
	registry.MustRegister(policyMetadataTool{name: tools.ToolCatalogName, pkg: "control"})
	registry.MustRegister(policyMetadataTool{name: "search_conversations", pkg: "history"})
	registry.MustRegister(policyMetadataTool{name: "read_file", pkg: "filesystem"})
	registry.MustRegisterOptIn(policyMetadataTool{name: "text_edit", pkg: "filesystem", optIn: true})

	effective := NewToolSelectionPolicy(registry).ResolveEffectiveToolPolicy(ProfileToolConfig{
		ToolPolicyDefault: string(ToolPolicyDisabled),
		ToolPolicy: map[string]string{
			"package/history/*":    string(ToolPolicyPreloaded),
			"package/filesystem/*": string(ToolPolicyOnDemand),
		},
	})

	if got := effective.State("search_conversations"); got != ToolPolicyPreloaded {
		t.Fatalf("package history = %s, esperado preloaded", got)
	}
	if got := effective.State("read_file"); got != ToolPolicyOnDemand {
		t.Fatalf("package filesystem = %s, esperado on_demand", got)
	}
	if got := effective.State("text_edit"); got != ToolPolicyDisabled {
		t.Fatalf("wildcard de package não deve elevar opt-in, got %s", got)
	}
}

func TestEffectiveToolPolicyDistingueBuiltinMCPServerDePonteCanonica(t *testing.T) {
	registry := tools.NewRegistry()
	registry.MustRegister(policyMetadataTool{name: tools.ToolCatalogName, pkg: "control"})
	policy := NewToolSelectionPolicy(registry)
	cfg := ProfileToolConfig{
		ToolPolicyDefault: string(ToolPolicyDisabled),
		ToolPolicy: map[string]string{
			"package/mcp/*":   string(ToolPolicyPreloaded),
			"mcp/atlassian/*": string(ToolPolicyOnDemand),
		},
	}
	effectiveLazy := policy.ResolveEffectiveToolPolicy(cfg)

	// Ambas entram depois da resolução para exercitar EffectiveToolPolicy.target.
	registry.MustRegister(policyMetadataTool{name: "mcp_server", pkg: "mcp"})
	registry.MustRegister(newMCPToolDef("atlassian", "search"))

	if got := effectiveLazy.State("mcp_server"); got != ToolPolicyPreloaded {
		t.Fatalf("builtin mcp_server deveria manter package no caminho lazy, got %s", got)
	}
	if got := effectiveLazy.State("mcp_atlassian__search"); got != ToolPolicyOnDemand {
		t.Fatalf("ponte MCP canônica deveria usar namespace, não package, got %s", got)
	}

	// Nova resolução exercita ToolSelectionPolicy.toolPolicyTarget.
	effectiveResolved := policy.ResolveEffectiveToolPolicy(cfg)
	if got := effectiveResolved.State("mcp_server"); got != ToolPolicyPreloaded {
		t.Fatalf("builtin mcp_server deveria manter package no resolve, got %s", got)
	}
	if got := effectiveResolved.State("mcp_atlassian__search"); got != ToolPolicyOnDemand {
		t.Fatalf("ponte MCP canônica deveria continuar on_demand no resolve, got %s", got)
	}
}

func TestIndexProfileToolConsumers(t *testing.T) {
	var p profiles.Profile
	p.Chat.EnabledTools = []string{" mcp_old__one ", "mcp_old__one"}
	refs := map[string][]string{}
	IndexProfileToolConsumers(p, refs, "legacy")
	if len(refs["mcp_old__one"]) != 1 {
		t.Fatal(refs)
	}
	p.Chat.ToolPolicy = map[string]string{"mcp/other/*": "disabled", "mcp:other/*": "preloaded", "mcp/*": "on_demand", "mcp:search/*": "on_demand", "mcp_report__read": "preloaded"}
	refs = map[string][]string{}
	IndexProfileToolConsumers(p, refs, "configured")
	if len(refs) != 2 || len(refs["mcp/search/*"]) != 1 || len(refs["mcp_report__read"]) != 1 {
		t.Fatal(refs)
	}
	p.Chat.DisableTools = true
	refs = map[string][]string{}
	IndexProfileToolConsumers(p, refs, "disabled")
	if len(refs) != 0 {
		t.Fatal(refs)
	}
}

func TestToolConsumersUseExplicitProfileSelection(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Chdir(home)
	configdir.ResetForTests()
	t.Cleanup(configdir.ResetForTests)
	manager := profiles.NewManager()
	dir := filepath.Join(configdir.GetHomeDir(), "profiles")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	for filename, raw := range map[string]string{
		"geral.json":     `{"name":"Geral","chat":{}}`,
		"relatorio.json": `{"name":"Relatorio","chat":{"enabled_tools":["mcp_busca__ler","mcp_busca__ler"]}}`,
	} {
		if err := os.WriteFile(filepath.Join(dir, filename), []byte(raw), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if err := manager.WithToolConsumers(IndexProfileToolConsumers, func(refs map[string][]string, complete bool) error {
		if !complete || !slices.Equal(refs["mcp_busca__ler"], []string{"relatorio"}) {
			t.Errorf("seleção explícita: %v, completa=%v", refs, complete)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}
