package providers

import (
	"assistente/internal/credentials"
	"context"
	"fmt"
	"math"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"
	"time"

	"assistente/internal/llm"
	"assistente/internal/llmcapabilities"
	"assistente/internal/llmcatalog"
)

func TestChatParameterContractExposesNumericDomainWithoutCatalog(t *testing.T) {
	service := NewService(ServiceConfig{})
	fields := service.ChatParameterContract(t.Context(), nil, nil, "private", nil)
	for _, tc := range []struct {
		name    string
		minimum float64
		maximum *float64
	}{
		{"temperature", 0, nil},
		{"top_p", 0, numericBound(1)},
		{"max_output_tokens", 1, numericBound(math.MaxInt32)},
	} {
		field := fields[tc.name]
		if field.Support != "unknown" || field.Default != nil || field.Minimum == nil || *field.Minimum != tc.minimum {
			t.Fatalf("%s: %+v", tc.name, field)
		}
		if tc.maximum != nil && (field.Maximum == nil || *field.Maximum != *tc.maximum) {
			t.Fatalf("%s: maximum=%v", tc.name, field.Maximum)
		}
		if field.ValidateValue(tc.name, tc.minimum-1) == nil {
			t.Fatalf("%s accepted out of domain value", tc.name)
		}
	}
}

func TestReasoningBudgetEffectiveModel(t *testing.T) {
	doc := llmcatalog.Document{Models: []llmcatalog.Model{{ID: "canonical", Limits: map[string]int64{"max_output_tokens": 1024}}}, Exposures: []llmcatalog.Exposure{{ServerProfileID: "openrouter", APIFormat: "openai", CanonicalModelID: "canonical", ExposedModelID: "model", SupportsReasoningBudget: true}}}
	svc := NewService(ServiceConfig{CatalogSnapshot: func() llmcatalog.Snapshot { return llmcatalog.Snapshot{Document: doc} }})
	route := &llm.ProviderConfig{ServerProfileID: "openrouter", APIFormat: llm.APIFormatOpenAI, DefaultModel: "model"}
	budget, total, effort := 256, 512, "high"
	params := llm.ChatParams{MaxReasoningTokens: &budget, MaxTokens: &total, ReasoningEffort: &effort}
	resolved, err := svc.ApplyChatParameterContract(t.Context(), nil, route, params)
	if err != nil || resolved.MaxReasoningTokens != &budget || resolved.ReasoningEffort != nil {
		t.Fatalf("default model: %+v %v", resolved, err)
	}
	params.Model = "override"
	resolved, err = svc.ApplyChatParameterContract(t.Context(), nil, route, params)
	if err != nil || resolved.MaxReasoningTokens != nil || resolved.Reasoning() != effort {
		t.Fatalf("model override: %+v %v", resolved, err)
	}
	params.Model = "model"
	total = budget
	if _, err := svc.ApplyChatParameterContract(t.Context(), nil, route, params); err == nil {
		t.Fatal("accepted a reasoning budget exhausting the explicit total")
	}
	params.MaxTokens = nil
	budget = 1024
	if _, err := svc.ApplyChatParameterContract(t.Context(), nil, route, params); err == nil || err.Error() != "parameter_error:v1:max_reasoning_tokens:maximum:1023" {
		t.Fatalf("expected physical limit, got %v", err)
	}
}

func numericBound(value float64) *float64 { return &value }

func TestChatParameterContractDefaultsExplicitZeroAndLocalSuppression(t *testing.T) {
	minimum, maximum := 0.0, 1.0
	doc := llmcatalog.Document{
		Models: []llmcatalog.Model{{ID: "canonical", Parameters: map[string]llmcatalog.Parameter{
			"temperature":       {Support: "supported", Minimum: &minimum, Maximum: &maximum, Default: 0.7},
			"max_output_tokens": {Support: "supported", Default: 2048.0},
			"reasoning_effort":  {Support: "supported", Choices: []string{"low", "high"}, Default: "low"},
		}}},
		Exposures: []llmcatalog.Exposure{{ServerProfileID: "proxy", APIFormat: "openai", ExposedModelID: "alias", CanonicalModelID: "canonical"}},
	}
	service := NewService(ServiceConfig{CatalogSnapshot: func() llmcatalog.Snapshot { return llmcatalog.Snapshot{Document: doc} }})
	provider := &llm.ProviderConfig{ServerProfileID: "proxy", APIFormat: llm.APIFormatOpenAI, DefaultModel: "alias"}
	provider.Model, provider.DefaultModel = "alias", "other"
	input := llm.ChatParams{}
	resolved, err := service.ApplyChatParameterContract(t.Context(), nil, provider, input)
	if err != nil || resolved.Model != "alias" || resolved.Temperature == nil || *resolved.Temperature != 0.7 || resolved.OutputTokenLimit() != 2048 || resolved.Reasoning() != "low" {
		t.Fatalf("defaults: %+v, %v", resolved, err)
	}
	if input.Temperature != nil || input.MaxTokens != nil || input.ReasoningEffort != nil {
		t.Fatal("resolution changed input")
	}
	zero, off := 0.0, ""
	input.Temperature, input.ReasoningEffort = &zero, &off
	resolved, err = service.ApplyChatParameterContract(t.Context(), nil, provider, input)
	if err != nil || resolved.Temperature == nil || *resolved.Temperature != 0 || resolved.ReasoningEffort == nil || *resolved.ReasoningEffort != "" {
		t.Fatalf("explicit values lost: %+v, %v", resolved, err)
	}
	input.Compatibility = llm.NewCompatibilityState("model", 1, []llm.CompatibilityField{{Capability: llmcapabilities.CapabilityChatCompletions, Field: llmcapabilities.FieldTemperature}}, nil)
	resolved, err = service.ApplyChatParameterContract(t.Context(), nil, provider, input)
	if err != nil || resolved.Temperature != nil || input.Temperature == nil || *input.Temperature != 0 {
		t.Fatalf("local suppression: %+v, %v", resolved, err)
	}
	manual := 1.5
	input = llm.ChatParams{Temperature: &manual}
	if _, err := service.ApplyChatParameterContract(t.Context(), nil, provider, input); err == nil || manual != 1.5 {
		t.Fatal("invalid explicit value was accepted or rewritten")
	}
	input.Model = "private-alias"
	resolved, err = service.ApplyChatParameterContract(t.Context(), nil, provider, input)
	if err != nil || resolved.Temperature != input.Temperature || resolved.MaxTokens != nil {
		t.Fatalf("unknown alias was constrained: %+v, %v", resolved, err)
	}
}

func TestChatParameterContractUsesPublishedOutputLimitWithoutInventingDefault(t *testing.T) {
	doc := llmcatalog.Document{
		Models:    []llmcatalog.Model{{ID: "canonical", Limits: map[string]int64{"max_output_tokens": 128, "context_tokens": 256}}},
		Exposures: []llmcatalog.Exposure{{ServerProfileID: "server", APIFormat: "openai", ExposedModelID: "model", CanonicalModelID: "canonical"}},
	}
	service := NewService(ServiceConfig{CatalogSnapshot: func() llmcatalog.Snapshot { return llmcatalog.Snapshot{Document: doc} }})
	provider := &llm.ProviderConfig{ServerProfileID: "server", APIFormat: llm.APIFormatOpenAI}
	resolved, err := service.ApplyChatParameterContract(t.Context(), nil, provider, llm.ChatParams{Model: "model"})
	if err != nil || resolved.MaxTokens != nil {
		t.Fatalf("invented default: %+v, %v", resolved, err)
	}
	if resolved.ContextWindow != 0 {
		t.Fatal("changed explicitly disabled context management")
	}
	if _, err := service.ApplyChatParameterContract(t.Context(), nil, provider, llm.ChatParams{Model: "model", ContextWindow: 257}); err == nil {
		t.Fatal("published context limit was ignored")
	}
	limit := 129
	if _, err := service.ApplyChatParameterContract(t.Context(), nil, provider, llm.ChatParams{Model: "model", MaxTokens: &limit}); err == nil {
		t.Fatal("published limit was ignored")
	}
	doc.Models[0].Parameters = map[string]llmcatalog.Parameter{"max_output_tokens": {Support: "supported", Default: 64.0}}
	resolved, err = service.ApplyChatParameterContract(t.Context(), nil, provider, llm.ChatParams{Model: "model"})
	if err != nil || resolved.OutputTokenLimit() != 64 {
		t.Fatalf("default alongside limit: %+v, %v", resolved, err)
	}
	if _, err := service.ApplyChatParameterContract(t.Context(), nil, provider, llm.ChatParams{Model: "model", MaxTokens: &limit}); err == nil {
		t.Fatal("declaring a default erased the published limit")
	}
}

// No underlying provider: an unexpected model lookup panics through the embedded interface.
type panicOnModelLookup struct{ llm.ChatProvider }

func TestChatGPTReasoningUsesVisibleAccountModelsAndExactLoginCatalog(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/models" {
			http.NotFound(w, r)
			return
		}
		_, _ = fmt.Fprint(w, `{"models":[{"slug":"live","visibility":"list","supported_reasoning_levels":[{"effort":"new"}],"default_reasoning_level":"new"},{"slug":"empty","visibility":"list","supported_reasoning_levels":[]},{"slug":"listed","visibility":"list"},{"slug":"manual","visibility":"list"},{"slug":"hidden","visibility":"hide"}]}`)
	}))
	defer server.Close()
	provider := &llm.ProviderConfig{Type: llm.ProviderChatGPT, BaseURL: server.URL, APIFormat: llm.APIFormatOpenAIResponses, AuthMode: llm.AuthModeNone}
	client := llm.NewOpenAIResponsesProvider(provider, nil)
	fallback := llmcatalog.Parameter{Support: "supported", Choices: []string{"low", "high"}, Default: "low"}
	service := NewService(ServiceConfig{CatalogSnapshot: func() llmcatalog.Snapshot {
		return llmcatalog.Snapshot{Document: llmcatalog.Document{ChatGPTReasoning: map[string]llmcatalog.Parameter{"live": fallback, "empty": fallback, "listed": fallback, "hidden": fallback}}}
	}})
	for _, tc := range []struct {
		slug, support, effort string
		choices               []string
	}{
		{"live", "supported", "new", []string{"new"}}, {"listed", "supported", "low", []string{"low", "high"}}, {"empty", "unsupported", "", nil}, {"manual", "", "", nil}, {"hidden", "", "", nil},
	} {
		field := service.ChatParameterContract(t.Context(), client, provider, tc.slug, nil)["reasoning_effort"]
		if field.Support != tc.support || !slices.Equal(field.Choices, tc.choices) {
			t.Errorf("%s: %+v", tc.slug, field)
		}
		params, err := service.ApplyChatParameterContract(t.Context(), client, provider, llm.ChatParams{Model: tc.slug})
		if err != nil || params.Reasoning() != tc.effort {
			t.Errorf("%s: effort=%q err=%v", tc.slug, params.Reasoning(), err)
		}
	}
	omitted := ""
	if _, err := service.ApplyChatParameterContract(t.Context(), panicOnModelLookup{}, provider, llm.ChatParams{Model: "live", ReasoningEffort: &omitted}); err != nil {
		t.Fatal(err)
	}
	incompatible := "low"
	if _, err := service.ApplyChatParameterContract(t.Context(), client, provider, llm.ChatParams{Model: "live", ReasoningEffort: &incompatible}); err == nil {
		t.Fatal("accepted catalog-only effort over account declaration")
	}
	if field := service.ChatParameterContract(t.Context(), client, provider, "live", []string{"reasoning_effort"})["reasoning_effort"]; field.Support != "unsupported" {
		t.Fatal(field)
	}
}

func TestChatGPTDirectoryDoesNotReuseOtherAuthorizationOrOlderRefresh(t *testing.T) {
	var cache chatGPTDirectoryCache
	start := time.Now()
	scope := chatGPTDirectoryScope{user: "user", provider: "login", authorization: "grant", revision: 3, generation: 1}
	newer := map[string]llmcatalog.Parameter{"listed": {Support: "supported"}}
	cache.publish(scope, directoryRead{order: 2, at: start}, newer)
	cache.publish(scope, directoryRead{order: 1, at: start}, map[string]llmcatalog.Parameter{})
	got, ok := cache.read(scope, start.Add(time.Second))
	if !ok || got["listed"].Support != "supported" {
		t.Fatal("lost latest directory")
	}
	for _, different := range []chatGPTDirectoryScope{{}, {user: "other", provider: "login", authorization: "grant", revision: 3, generation: 1}, {user: "user", provider: "login", authorization: "other", revision: 3, generation: 1}, {user: "user", provider: "login", authorization: "grant", revision: 4, generation: 1}, {user: "user", provider: "login", authorization: "grant", revision: 3, generation: 2}} {
		if _, ok := cache.read(different, start); ok {
			t.Fatal("reused another scope")
		}
	}
	if _, ok := cache.read(scope, start.Add(time.Minute)); ok {
		t.Fatal("reused expired directory")
	}
}

type countedAccountDirectory struct {
	llm.ChatProvider
	calls     int
	available bool
}

func (p *countedAccountDirectory) ModelOptions(context.Context) ([]llm.ModelOption, error) {
	p.calls++
	if !p.available {
		return nil, fmt.Errorf("disconnected")
	}
	return []llm.ModelOption{{Value: "model", Catalog: &llmcatalog.Model{Parameters: map[string]llmcatalog.Parameter{"reasoning_effort": {Support: "supported", Choices: []string{"low"}}}}}}, nil
}
func (p *countedAccountDirectory) RefreshModelOptions(ctx context.Context) ([]llm.ModelOption, error) {
	return p.ModelOptions(ctx)
}

func TestChatGPTDirectoryReusesOnlyCurrentVaultRevisionAndSession(t *testing.T) {
	s, mgr, ctx := chatGPTTestService(t)
	created, err := s.CreateChatGPTConnection(ctx, "Directory test")
	if err != nil {
		t.Fatal(err)
	}
	p := s.registry.GetSnapshot(created.ID)
	store, err := mgr.OAuthStore(ctx)
	if err != nil {
		t.Fatal(err)
	}
	record, err := store.Load(ctx, credentials.OAuthCredentialID(p.CredentialPattern))
	if err != nil {
		t.Fatal(err)
	}
	record.State = "connected"
	bump := func() {
		t.Helper()
		record.Revision++
		if err := store.CompareAndSwap(ctx, record, record.Revision-1); err != nil {
			t.Fatal(err)
		}
	}
	bump()
	directory := &countedAccountDirectory{available: true}
	read := func(want int, known bool) {
		t.Helper()
		fields := s.ChatParameterContract(ctx, directory, p, "model", nil)
		if _, ok := fields["reasoning_effort"]; ok != known || directory.calls != want {
			t.Fatalf("calls=%d known=%v, wanted %d/%v", directory.calls, ok, want, known)
		}
	}
	read(1, true)
	read(1, true)
	bump()
	read(2, true)
	read(2, true)
	s.registry.Clear()
	if err := s.registry.Register(p); err != nil {
		t.Fatal(err)
	}
	read(3, true)
	read(3, true)
	if _, err := s.DisconnectChatGPT(ctx, created.ID); err != nil {
		t.Fatal(err)
	}
	directory.available = false
	read(4, false)
}
