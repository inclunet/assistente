package plugin

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"assistente/internal/commandsecurity"
	"assistente/internal/database"
	"assistente/internal/jobs"
	"assistente/internal/llm"
	"assistente/internal/pluginpackage"
	"assistente/internal/plugins"
	"assistente/internal/providers"
	"assistente/internal/questionnaire"
	"assistente/internal/testutil/dbfixture"
	"assistente/internal/tools/invocationctx"
	"gorm.io/gorm"
	"strings"
)

func TestConversationInstallsUpdatesAndRemovesReviewedPackage(t *testing.T) {
	dbfixture.Open(t)
	i := plugins.NewInventory(database.DB())
	ctx := invocationctx.WithWorkspace(database.WithUserID(t.Context(), "owner"), t.TempDir())
	dir, _ := invocationctx.Workspace(ctx)
	manifest := filepath.Join(dir, "plugin.json")
	write := func(version string) {
		t.Helper()
		if err := os.WriteFile(manifest, []byte(`{"$schema":"`+pluginpackage.ManifestSchema+`","name":"example","version":"`+version+`"}`), 0600); err != nil {
			t.Fatal(err)
		}
	}
	write("1.0.0")
	answer := "cancel"
	ask := func(_ context.Context, p questionnaire.RequestPayload) (questionnaire.Response, error) {
		if p.Kind != questionnaire.KindDecision || p.Body == "" {
			t.Fatalf("pergunta incompleta: %v", p)
		}
		if answer == "change" {
			write("2.0.0")
			answer = "install"
		}
		return questionnaire.Response{Answers: map[string]any{questionnaire.AnswerActionID: answer}}, nil
	}
	tool := New(func() *plugins.Inventory { return i }, func(context.Context) (commandsecurity.Admission, error) {
		return func(_ *gorm.DB, f func() error) error { return f() }, nil
	}).WithManagement(ask, nil)
	call := func(q map[string]string) (string, error) {
		t.Helper()
		b, err := json.Marshal(q)
		if err != nil {
			t.Fatal(err)
		}
		out, err := tool.Execute(ctx, b)
		if out.IsError {
			return "", errors.New(out.Content)
		}
		return out.Content, err
	}
	args := map[string]string{"action": "preview", "folder": "."}
	preview, err := call(args)
	if err != nil {
		t.Fatal(err)
	}
	var reviewed struct{ CandidateDigest string }
	if err := json.Unmarshal([]byte(preview), &reviewed); err != nil || reviewed.CandidateDigest == "" {
		t.Fatal(preview, err)
	}
	args["action"] = "install"
	args["candidateDigest"] = reviewed.CandidateDigest
	if _, err = call(args); err == nil {
		t.Fatal("instalação sem consentimento")
	}
	answer = "change"
	if _, err = call(args); !errors.Is(err, plugins.ErrPackageChanged) {
		t.Fatal("origem trocada", err)
	}
	rows, err := i.List(ctx)
	if err != nil || len(rows) != 0 {
		t.Fatal(rows, err)
	}
	write("1.0.0")
	if _, err = call(args); err != nil {
		t.Fatal(err)
	}
	rows, err = i.List(ctx)
	if err != nil || len(rows) != 1 {
		t.Fatal(rows, err)
	}
	row := rows[0]
	write("2.0.0")
	args = map[string]string{"action": "update", "id": row.ID, "digest": row.Digest}
	if _, err = call(args); err != nil {
		t.Fatal(err)
	}
	rows, err = i.List(ctx)
	if err != nil || len(rows) != 1 || rows[0].ID != row.ID || rows[0].Digest == row.Digest {
		t.Fatal(rows, err)
	}
	args["action"] = "disable"
	if _, err = call(args); !errors.Is(err, plugins.ErrInstallationChanged) {
		t.Fatal(err)
	}
	args["digest"] = rows[0].Digest
	for _, action := range []string{"disable", "enable", "uninstall"} {
		answer = action
		args["action"] = action
		if _, err = call(args); err != nil {
			t.Fatal(action, err)
		}
	}
	rows, err = i.List(ctx)
	if err != nil || len(rows) != 0 {
		t.Fatal(rows, err)
	}
}

func TestApprovalShowsProgramAndSchedule(t *testing.T) {
	c := plugins.Component{Kind: "provider", Transport: "acp", Endpoint: "node", ProcessArgs: []string{"worker.js", "with spaces"}, RequiresAuthentication: true}
	body := componentEffects(c)
	for _, part := range []string{`["node","worker.js","with spaces"]`, "requiresAuthentication = true"} {
		if !strings.Contains(body, part) {
			t.Fatal(body)
		}
	}
	c = plugins.Component{Kind: "job", Tool: "read_file", JobMaxRunsPerHour: 3, JobTriggers: []jobs.Trigger{{Type: "event", Listen: "ready", When: "ok"}}}
	body = componentEffects(c)
	for _, part := range []string{"read_file", "maxRunsPerHour = 3", `"listen":"ready"`, `"when":"ok"`} {
		if !strings.Contains(body, part) {
			t.Fatal(body)
		}
	}
}
func TestDefaultScheduleRateUsesDestinationLabel(t *testing.T) {
	c := plugins.Component{Kind: "job"}
	if componentHint(c).Key != "plugins.jobDefaultRate" || strings.Contains(componentEffects(c), "maxRunsPerHour = 0") {
		t.Fatal(componentHint(c), componentEffects(c))
	}
	if componentHint(plugins.Component{RequiresAuthentication: true}).Key != "plugins.destinationSignIn" {
		t.Fatal("a indicação de autenticação precisa ser traduzível")
	}
}
func TestMutationReportsAllPendingRuntimeUpdates(t *testing.T) {
	out, err := new(Tool).mutationResult("id", "digest", errors.Join(plugins.ErrMCPSyncPending, plugins.ErrJobSyncPending), false)
	if err != nil || !strings.Contains(out.Content, `"pendingSync":["mcp","jobs"]`) || !strings.Contains(out.Content, `"state":"saved"`) {
		t.Fatal(out, err)
	}
}

func TestInstallForUseRequiresWorkspaceOnlyForEligibleHooks(t *testing.T) {
	p := plugins.InstallationPreview{Components: []plugins.Component{{Kind: "agent"}}}
	if !canInstallForUse(p, "") {
		t.Fatal("agente disponível")
	}
	p.Components = append(p.Components, plugins.Component{Kind: "hook", HookScript: "./run"})
	if canInstallForUse(p, "") || !canInstallForUse(p, "ws") {
		t.Fatal("escopo do hook")
	}
	p.Components[1].Reason = "unsupported"
	if !canInstallForUse(p, "") {
		t.Fatal("hook indisponível")
	}
	p.PreviousDisabled = true
	if canInstallForUse(p, "ws") {
		t.Fatal("instalação desativada")
	}
}

func TestCombinedConsentPresentsHookAndDefaultJobLimit(t *testing.T) {
	tool := Tool{ask: func(_ context.Context, p questionnaire.RequestPayload) (questionnaire.Response, error) {
		if p.Hint.Key != "plugins.toolInstallHooksAndRate" || !strings.Contains(p.Body, "hook.sh") || !strings.Contains(p.Body, "workspace: work") {
			t.Fatalf("consentimento incompleto: %+v", p)
		}
		var names any
		for _, action := range p.Actions {
			if action.ID == "use" {
				names = action.Label.Params["names"]
			}
		}
		if names != "Revisor" {
			t.Fatal("agente omitido na decisão", names)
		}
		return questionnaire.Response{Answers: map[string]any{questionnaire.AnswerActionID: "use"}}, nil
	}}
	preview := plugins.InstallationPreview{Components: []plugins.Component{{Kind: "agent", Name: "Revisor"}, {Kind: "hook", HookScript: "hook.sh"}, {Kind: "job", Key: "jobs/job"}}, JobChoices: []string{"jobs/job"}}
	choice, err := tool.confirmInstallation(t.Context(), func(_ *gorm.DB, f func() error) error { return f() }, preview, pluginRequest{Action: "install"}, "work")
	if err != nil || choice != "use" {
		t.Fatal(choice, err)
	}
}

func TestUpdateRequiresReviewedProviderChoice(t *testing.T) {
	dbfixture.Open(t)
	db := database.DB()
	author := database.WithUserID(t.Context(), "author")
	dir := t.TempDir()
	ctx := invocationctx.WithWorkspace(database.WithUserID(t.Context(), "recipient"), dir)
	repo := database.NewProviderRepository(db)
	provider := database.LLMProvider{ID: "author-id", Name: "Equipe", BaseURL: "https://example.test/v1", Type: "openai"}
	if err := repo.SaveLLMProvider(author, &provider); err != nil {
		t.Fatal(err)
	}
	i := plugins.NewInventory(db).WithProviderConsumers(func(read func(map[string][]string, bool) error) error { return read(map[string][]string{}, true) }).
		WithProviderRefresh(func(context.Context, string, commandsecurity.Admission) error { return nil }).
		WithProviderReplacement(providers.NewService(providers.ServiceConfig{Store: providers.NewDBStore(), Registry: llm.NewProviderRegistry()}))
	file := filepath.Join(dir, "equipe.zip")
	writeVersion := func(version string) {
		t.Helper()
		data, _, err := i.BuildPackage(author, plugins.BuilderRequest{Name: "equipe", Version: version, Providers: []string{provider.Slug}})
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, data, 0600); err != nil {
			t.Fatal(err)
		}
	}
	writeVersion("1")
	allow := func(_ *gorm.DB, fn func() error) error { return fn() }
	accept := false
	comparisons := 0
	tool := New(func() *plugins.Inventory { return i }, func(context.Context) (commandsecurity.Admission, error) { return allow, nil }).WithManagement(func(_ context.Context, p questionnaire.RequestPayload) (questionnaire.Response, error) {
		id := "install"
		if p.Title.Key == "plugins.replaceProviderQuestion" {
			comparisons++
			if !strings.Contains(p.Body, "Nome local") || !strings.Contains(p.Body, "Equipe") || !strings.Contains(p.Body, "consumers") {
				t.Fatal(p.Body)
			}
			id = "cancel"
			if accept {
				id = "replace"
			}
		}
		return questionnaire.Response{Answers: map[string]any{questionnaire.AnswerActionID: id}}, nil
	}, nil)
	call := func(q any) error {
		raw, err := json.Marshal(q)
		if err != nil {
			t.Fatal(err)
		}
		res, err := tool.Execute(ctx, raw)
		if res.IsError {
			t.Fatal(res.Content)
		}
		return err
	}
	if err := call(map[string]string{"action": "install", "zip": "equipe.zip"}); err != nil {
		t.Fatal(err)
	}
	rows, err := i.List(ctx)
	if err != nil || len(rows) != 1 {
		t.Fatal(rows, err)
	}
	row := rows[0]
	key := "providers/" + provider.Slug
	if err := i.RegisterProvider(ctx, row.ID, row.Digest, key, allow); err != nil {
		t.Fatal(err)
	}
	local, err := repo.GetBySlug(ctx, provider.Slug)
	if err != nil {
		t.Fatal(err)
	}
	local.Name = "Nome local"
	if err := repo.SaveLLMProvider(ctx, local); err != nil {
		t.Fatal(err)
	}
	writeVersion("2")
	request := map[string]any{"action": "update", "id": row.ID, "digest": row.Digest, "replaceProviders": []string{key}}
	if err := call(request); err == nil || comparisons != 1 {
		t.Fatal("faltou decisão antes de substituir", err, comparisons)
	}
	check := func(name string) {
		t.Helper()
		got, err := repo.GetBySlug(ctx, provider.Slug)
		if err != nil || got.Name != name {
			t.Fatal(got, err)
		}
	}
	check("Nome local")
	accept = true
	if err := call(request); err != nil || comparisons != 2 {
		t.Fatal(err, comparisons)
	}
	check("Equipe")
}
