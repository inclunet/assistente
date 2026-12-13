package plugin

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"archive/zip"
	"assistente/internal/commandsecurity"
	"assistente/internal/database"
	"assistente/internal/jobs"
	"assistente/internal/llm"
	"assistente/internal/pluginpackage"
	"assistente/internal/plugins"
	"assistente/internal/providers"
	"assistente/internal/questionnaire"
	"assistente/internal/testutil/dbfixture"
	"assistente/internal/tools"
	"assistente/internal/tools/invocationctx"
	"bytes"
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

func TestPackageReadDenialStopsPreviewAndInstall(t *testing.T) {
	dbfixture.Open(t)
	owner := database.WithUserID(t.Context(), "owner")
	dir := t.TempDir()
	manifest := `{"$schema":"` + pluginpackage.ManifestSchema + `","name":"kit"}`
	if err := os.Mkdir(filepath.Join(dir, "docs"), 0700); err != nil {
		t.Fatal(err)
	}
	for name, content := range map[string]string{"plugin.json": manifest, "docs/notes.md": "notes"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
	}
	var archive bytes.Buffer
	zw := zip.NewWriter(&archive)
	member, err := zw.Create("plugin.json")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = member.Write([]byte(manifest)); err != nil {
		t.Fatal(err)
	}
	if err = zw.Close(); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(dir, "bundle.zip"), archive.Bytes(), 0600); err != nil {
		t.Fatal(err)
	}
	i := plugins.NewInventory(database.DB())
	tool := New(func() *plugins.Inventory { return i }, func(context.Context) (commandsecurity.Admission, error) {
		return func(_ *gorm.DB, fn func() error) error { return fn() }, nil
	}).WithManagement(func(context.Context, questionnaire.RequestPayload) (questionnaire.Response, error) {
		t.Fatal("perguntou após recusa de leitura")
		return questionnaire.Response{}, nil
	}, nil)
	for _, name := range []string{"plugin.json", "docs/notes.md", "docs", "bundle.zip"} {
		for _, action := range []string{"preview", "install"} {
			q := map[string]string{"action": action, "folder": "."}
			if name == "bundle.zip" {
				delete(q, "folder")
				q["zip"] = name
			}
			raw, err := json.Marshal(q)
			if err != nil {
				t.Fatal(err)
			}
			ctx := tools.WithExecutionContext(invocationctx.WithWorkspace(owner, dir), tools.ExecutionContext{Filesystem: &tools.FilesystemScope{Read: []string{filepath.ToSlash(dir), filepath.ToSlash(filepath.Join(dir, "**"))}, Deny: []string{filepath.ToSlash(filepath.Join(dir, name))}}})
			out, err := tool.Execute(ctx, raw)
			if err == nil || !strings.Contains(err.Error(), "denylist") || out.Content != "" {
				t.Fatal(name, action, out, err)
			}
		}
	}
	rows, err := i.List(owner)
	if err != nil || len(rows) != 0 {
		t.Fatal(rows, err)
	}
}

func TestComponentDecisionFromTool(t *testing.T) {
	dbfixture.Open(t)
	db := database.DB()
	owner := database.User{UUIDModel: database.UUIDModel{ID: "account"}, Username: "component-owner", PasswordHash: "test-only"}
	if err := db.Create(&owner).Error; err != nil {
		t.Fatal(err)
	}
	i := plugins.NewInventory(db).WithMCPSync(func(context.Context) error { return nil })
	dir := t.TempDir()
	ctx := invocationctx.WithWorkspace(database.WithUserID(t.Context(), "account"), dir)
	answer := "cancel"
	asked := 0
	revoke := false
	rejected := errors.New("authorization expired")
	tool := New(func() *plugins.Inventory { return i }, func(context.Context) (commandsecurity.Admission, error) {
		return func(tx *gorm.DB, fn func() error) error {
			if revoke && tx != nil {
				return rejected
			}
			return fn()
		}, nil
	}).WithManagement(func(_ context.Context, p questionnaire.RequestPayload) (questionnaire.Response, error) {
		asked++
		return questionnaire.Response{Answers: map[string]any{questionnaire.AnswerActionID: answer}}, nil
	}, nil)
	write := func(folder, name, content string) {
		t.Helper()
		path := filepath.Join(folder, name)
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
	}
	install := func(folder string) database.PluginInstallation {
		t.Helper()
		snap, err := pluginpackage.InspectLocal(folder)
		if err != nil {
			t.Fatal(err)
		}
		row, err := i.InstallLocal(ctx, folder, snap.Digest, "")
		if err != nil {
			t.Fatal(err)
		}
		return row
	}
	call := func(row database.PluginInstallation, action, key string) error {
		t.Helper()
		raw, err := json.Marshal(map[string]string{"action": action, "key": key, "id": row.ID, "digest": row.Digest})
		if err != nil {
			t.Fatal(err)
		}
		out, err := tool.Execute(ctx, raw)
		if out.IsError {
			return errors.New(out.Content)
		}
		return err
	}
	count := func(want int64) {
		t.Helper()
		var got int64
		if err := db.Model(&database.MCPServer{}).Where("user_id=?", "account").Count(&got).Error; err != nil || got != want {
			t.Fatal(got, want, err)
		}
	}
	makeMCP := func(folder, name, server string) database.PluginInstallation {
		write(folder, "plugin.json", `{"$schema":"`+pluginpackage.ManifestSchema+`","name":"`+name+`"}`)
		write(folder, "mcp.json", `{"$schema":"https://agent-plugins.org/schemas/1.0.0/mcp.schema.json","mcpServers":{"`+server+`":{"type":"streamable-http","url":"https://example.org/`+server+`"}}}`)
		return install(folder)
	}
	row := makeMCP(filepath.Join(dir, "one"), "one", "sample")
	key := "mcp/sample"
	if err := call(row, "activate_component", key); err == nil {
		t.Fatal("aceitou cancelamento")
	}
	count(0)
	stale := row
	stale.Digest = "stale"
	before := asked
	if err := call(stale, "activate_component", key); !errors.Is(err, plugins.ErrInstallationChanged) || asked != before {
		t.Fatal(err, asked)
	}
	answer = "apply"
	revoke = true
	if err := call(row, "activate_component", key); !errors.Is(err, rejected) {
		t.Fatal(err)
	}
	count(0)
	revoke = false
	if err := call(row, "activate_component", key); err != nil {
		t.Fatal(err)
	}
	count(1)
	answer = "keep"
	if err := call(row, "deactivate_component", key); err != nil {
		t.Fatal(err)
	}
	count(1)
	other := makeMCP(filepath.Join(dir, "two"), "two", "sample")
	answer = "apply"
	if err := call(other, "activate_component", key); err != nil {
		t.Fatal(err)
	}
	count(1)
	third := makeMCP(filepath.Join(dir, "three"), "three", "other")
	if err := call(third, "activate_component", "mcp/other"); err != nil {
		t.Fatal(err)
	}
	count(2)
	answer = "remove"
	if err := call(third, "deactivate_component", "mcp/other"); err != nil {
		t.Fatal(err)
	}
	count(1)
	folder := filepath.Join(dir, "hook")
	ext := ".sh"
	if runtime.GOOS == "windows" {
		ext = ".ps1"
	}
	write(folder, ".cursor-plugin/plugin.json", `{"name":"hook-pack"}`)
	write(folder, "hooks/hooks.json", `{"version":1,"hooks":{"preToolUse":[{"matcher":"Shell","command":"./hooks/check`+ext+`","failClosed":true}]}}`)
	write(folder, "hooks/check"+ext, "# inert")
	hook := install(folder)
	before = asked
	if err := call(hook, "activate_component", "hooks/hooks.json#preToolUse"); !errors.Is(err, plugins.ErrComponentUnavailable) || asked != before {
		t.Fatal(err, asked)
	}
}

func TestSearchReturnsLargeCatalogDescriptionWithinBudget(t *testing.T) {
	dbfixture.Open(t)
	dir := t.TempDir()
	ctx := database.WithUserID(t.Context(), "owner")
	i := plugins.NewInventory(database.DB())
	manifest := filepath.Join(dir, ".claude-plugin", "marketplace.json")
	if err := os.Mkdir(filepath.Dir(manifest), 0700); err != nil {
		t.Fatal(err)
	}
	text := strings.Repeat("🚀", 160000) + "needle"
	data, err := json.Marshal(map[string]any{"name": "team", "owner": map[string]string{"name": "Team"}, "plugins": []map[string]string{{"name": "example", "source": "./example", "description": text, "version": text}}})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(manifest, data, 0600); err != nil {
		t.Fatal(err)
	}
	allow := func(_ *gorm.DB, fn func() error) error { return fn() }
	if err := i.SaveRepository(ctx, dir, "", "", allow); err != nil {
		t.Fatal(err)
	}
	tool := New(func() *plugins.Inventory { return i }, func(context.Context) (commandsecurity.Admission, error) { return allow, nil })
	out, err := tool.Execute(ctx, []byte(`{"action":"search","query":"needle","limit":1}`))
	if err != nil || out.IsError || len(out.Content) > 4096 || !strings.Contains(out.Content, "example") {
		t.Fatal(len(out.Content), err)
	}
}
func TestLocalPackageBindsReadPermissionToOpenedFile(t *testing.T) {
	dbfixture.Open(t)
	dir := t.TempDir()
	manifest := filepath.Join(dir, "plugin.json")
	if err := os.WriteFile(manifest, []byte(`{"$schema":"`+pluginpackage.ManifestSchema+`","name":"kit"}`), 0600); err != nil {
		t.Fatal(err)
	}
	other := filepath.Join(dir, "another.json")
	if err := os.WriteFile(other, []byte("{}"), 0600); err != nil {
		t.Fatal(err)
	}
	i := plugins.NewInventory(database.DB()).WithRepositoryRead(func(_ context.Context, path string) (string, error) {
		if path == manifest {
			return other, nil
		}
		return path, nil
	})
	snap, err := i.InspectLocalSource(database.WithUserID(t.Context(), "owner"), dir, false)
	if snap != nil || !errors.Is(err, plugins.ErrInstallationChanged) {
		t.Fatal(snap, err)
	}
}
