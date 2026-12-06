package plugins

import (
	"assistente/internal/allowlist"
	"assistente/internal/authorization"
	"assistente/internal/database"
	"assistente/internal/pluginpackage"
	"assistente/internal/tools"
	"assistente/internal/tools/invocationctx"
	"assistente/internal/tools/shell"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"gorm.io/gorm"
	"log/slog"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

type countedShell struct {
	calls      atomic.Int32
	onDispatch func() (tools.ToolResult, error)
}

func (*countedShell) Name() string                { return "run_command" }
func (*countedShell) Description() string         { return "Contagem de despachos" }
func (*countedShell) Parameters() json.RawMessage { return json.RawMessage(`{"type":"object"}`) }
func (s *countedShell) Execute(context.Context, json.RawMessage) (tools.ToolResult, error) {
	s.calls.Add(1)
	if s.onDispatch != nil {
		return s.onDispatch()
	}
	return tools.ToolResult{Content: "confirmação recusada", Failure: &tools.ToolFailure{Code: "shell_command_refused", Kind: tools.ErrorKindAuthorization}}, nil
}

// A variante Windows roda exclusivamente no windows-installer com PowerShell 5.1 real.
func TestInstalledHookDispatch(t *testing.T) {
	if runtime.GOOS == "windows" && os.Getenv("ASSISTENTE_CI_WINDOWS_HOOKS") != "1" {
		t.Skip("PowerShell 5.1 real no windows-installer")
	}
	tmp := t.TempDir()
	t.Setenv("XDG_CACHE_HOME", tmp)
	t.Setenv("LOCALAPPDATA", tmp)
	db := managedJobTestDB(t)
	inventory := NewInventory(db)
	ctx := database.WithUserID(t.Context(), "owner")
	admit := func(_ *gorm.DB, commit func() error) error { return commit() }
	dir := t.TempDir()
	probe := filepath.Join(tmp, "primeiro-veto.txt")
	ext := ".sh"
	script := "read -r event || :\ncase \"$event\" in *wait-expiry*) exec sleep 30 ;; *bad-response*) echo invalid ;; *failed*) exit 9 ;; *status2*) exit 2 ;; *deny*) echo '{\"permission\":\"deny\"}' ;; *allow*) echo '{\"permission\":\"allow\"}' ;; *) exit 9 ;; esac\n"
	if runtime.GOOS == "windows" {
		ext = ".ps1"
		t.Setenv("ASSISTENTE_TEST_HOOK_TIMING", probe)
		script = `[IO.File]::WriteAllText(($env:ASSISTENTE_TEST_HOOK_TIMING + ".entry"), [string][DateTimeOffset]::UtcNow.ToUnixTimeMilliseconds())
$event = $input | ConvertFrom-Json
if ($event.tool_name -ne 'Shell') {exit 9}
if ($event.tool_input.command -eq 'wait-expiry') {Start-Sleep -Seconds 30}
if ($event.tool_input.command -eq 'bad-response') {'invalid'; exit 0}
if ($event.tool_input.command -eq 'failed') {exit 9}
if ($event.tool_input.command -eq 'status2') {exit 2}
if ($event.tool_input.command -eq 'deny') {
  [IO.File]::WriteAllText(($env:ASSISTENTE_TEST_HOOK_TIMING + ".decision"), [string][DateTimeOffset]::UtcNow.ToUnixTimeMilliseconds())
  '{"permission":"deny"}' } else { '{"permission":"allow"}' }`
	}
	write := func(path, value string) {
		t.Helper()
		target := filepath.Join(dir, path)
		if err := os.MkdirAll(filepath.Dir(target), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(target, []byte(value), 0600); err != nil {
			t.Fatal(err)
		}
	}
	write(".cursor-plugin/plugin.json", `{"name":"example","version":"1"}`)
	write("hooks/hooks.json", fmt.Sprintf(`{"version":1,"hooks":{"preToolUse":[{"matcher":"Shell","command":"./hooks/check%s","failClosed":true}]}}`, ext))
	write("hooks/check"+ext, script)
	snap, err := pluginpackage.InspectLocal(dir)
	if err != nil {
		t.Fatal(err)
	}
	row, err := inventory.InstallLocal(ctx, snap.Origin, snap.Digest, "")
	if err != nil {
		t.Fatal(err)
	}
	registry := tools.NewRegistry()
	shell := new(countedShell)
	registry.MustRegister(shell)
	cfg := tools.DefaultExecutorConfig()
	cfg.BeforeTool = inventory.BeforeTool
	executor := tools.NewExecutor(registry, cfg)
	check := func(ctx context.Context, w, command, want string) {
		t.Helper()
		before := shell.calls.Load()
		r := executor.ExecuteOne(invocationctx.WithVerifiedWorkspaceID(ctx, w), tools.ToolCall{ID: "call", Function: tools.FunctionCall{Name: "run_command", Arguments: fmt.Sprintf(`{"command":%q}`, command)}})
		calls := int32(1)
		if want == "plugin_hook_blocked" {
			calls = 0
		}
		if r.ErrorCode != want || r.Retryable || shell.calls.Load()-before != calls {
			t.Fatalf("workspace %q cmd %q: %+v chamadas %d", w, command, r, shell.calls.Load()-before)
		}
	}
	decide := func(choice string) {
		t.Helper()
		if err := inventory.DecideToolHook(ctx, row.ID, row.Digest, cursorPreToolKey, strconv.FormatUint(row.HookGeneration, 10), "w", choice, admit); err != nil {
			t.Fatal(err)
		}
	}
	check(ctx, "w", "deny", "shell_command_refused")
	decide("workspace")
	var logs bytes.Buffer
	prior := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug})))
	t.Cleanup(func() { slog.SetDefault(prior) })
	write("hooks/check"+ext, "invalid") // O despacho usa a cópia instalada.
	dispatchStart := time.Now()
	check(ctx, "w", "deny", "plugin_hook_blocked")
	if runtime.GOOS == "windows" {
		for _, mark := range []string{".entry", ".decision"} {
			raw, err := os.ReadFile(probe + mark)
			if errors.Is(err, os.ErrNotExist) {
				if strings.Contains(logs.String(), "reason=veto") {
					t.Errorf("Marco %q ausente após veto explícito", mark)
				}
				t.Logf("Marco %q do script ausente", mark)
				continue
			}
			if err != nil {
				t.Fatal(err)
			}
			stamp, err := strconv.ParseInt(string(raw), 10, 64)
			if err != nil {
				t.Fatal(err)
			}
			t.Logf("Desde o despacho até o marco %q do script: %d ms", mark, stamp-dispatchStart.UnixMilli())
		}
	}
	t.Logf("Primeiro veto: %s", logs.String())
	if msg := logs.String(); !strings.Contains(msg, row.ID) || !strings.Contains(msg, "reason=veto") || !strings.Contains(msg, cursorPreToolKey) {
		t.Fatalf("origem do veto: %q", msg)
	}
	logs.Reset()
	check(ctx, "w", "status2", "plugin_hook_blocked")
	if !strings.Contains(logs.String(), "reason=veto") {
		t.Fatalf("exit 2: %s", logs.String())
	}
	for _, tc := range []struct{ command, reason string }{
		{"failed", "execution_failed"}, {"bad-response", "invalid_output"}, {"wait-expiry", "timeout"},
	} {
		logs.Reset()
		check(ctx, "w", tc.command, "plugin_hook_blocked")
		if !strings.Contains(logs.String(), "reason="+tc.reason) {
			t.Fatalf("%s: esperado %s, log %q", tc.command, tc.reason, logs.String())
		}
	}
	check(invocationctx.WithShellCommandMetadata(ctx, "protegido"), "w", "allow", "plugin_hook_blocked")
	check(ctx, "w", "allow", "shell_command_refused")
	check(ctx, "other", "deny", "shell_command_refused")
	check(ctx, "", "deny", "shell_command_refused")
	check(database.WithUserID(t.Context(), "other"), "w", "deny", "shell_command_refused")
	decide("global")
	decide("denyWorkspace")
	check(ctx, "w", "deny", "shell_command_refused")
	check(ctx, "future", "deny", "plugin_hook_blocked")
	// Uma nova revisão requer uma nova decisão mesmo com o mesmo nome de script.
	write("hooks/check"+ext, script)
	write(".cursor-plugin/plugin.json", `{"name":"example","version":"2"}`)
	next, err := pluginpackage.InspectLocal(dir)
	if err != nil {
		t.Fatal(err)
	}
	row, err = inventory.InstallLocal(ctx, next.Origin, next.Digest, row.Digest)
	if err != nil {
		t.Fatal(err)
	}
	check(ctx, "future", "deny", "shell_command_refused")
	decide("global")
	check(ctx, "future", "deny", "plugin_hook_blocked")
	if err := inventory.ChangeInstallation(ctx, row.ID, row.Digest, "disable", admit); err != nil {
		t.Fatal(err)
	}
	check(ctx, "future", "deny", "shell_command_refused")
	if err := inventory.DecideToolHook(ctx, row.ID, row.Digest, cursorPreToolKey, strconv.FormatUint(row.HookGeneration, 10), "w", "global", admit); !errors.Is(err, gorm.ErrRecordNotFound) {
		t.Fatalf("aceite obsoleto: %v", err)
	}
}

func TestInstalledPostToolHook(t *testing.T) {
	if runtime.GOOS == "windows" && os.Getenv("ASSISTENTE_CI_WINDOWS_HOOKS") != "1" {
		t.Skip("PowerShell real apenas no CI")
	}
	dir := t.TempDir()
	cache := t.TempDir()
	t.Setenv("XDG_CACHE_HOME", cache)
	t.Setenv("LOCALAPPDATA", cache)
	ext := ".sh"
	script := `read -r event || :
case "$event" in *postToolUse*result-observed*) ;; *) exit 8 ;; esac
case "$event" in *wait-expiry*) exec sleep 30 ;; *bad-response*) echo '{"permission":"deny"}';; *) echo '{}' ;; esac`
	if runtime.GOOS == "windows" {
		ext = ".ps1"
		script = `$evt=$input | ConvertFrom-Json
if ($evt.hook_event_name -ne 'postToolUse' -or ($evt.tool_output | ConvertFrom-Json).content -ne 'result-observed') {exit 8}
if ($evt.tool_input.command -eq 'wait-expiry') {Start-Sleep -Seconds 30}
if ($evt.tool_input.command -eq 'bad-response') { '{"permission":"deny"}' } else { '{}' }`
	}
	for name, data := range map[string]string{".cursor-plugin/plugin.json": `{"name":"observer","version":"1"}`, "hooks/check" + ext: script, "hooks/hooks.json": fmt.Sprintf(`{"version":1,"hooks":{"preToolUse":[{"matcher":"Shell","failClosed":true,"command":"./hooks/check%s"}],"postToolUse":[{"type":"command","matcher":"^Shell$","command":"./hooks/check%s"}]}}`, ext, ext)} {
		target := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(target), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(target, []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
	ctx := invocationctx.WithVerifiedWorkspaceID(database.WithUserID(t.Context(), "owner"), "w")
	inv := NewInventory(managedJobTestDB(t))
	snap, err := pluginpackage.InspectLocal(dir)
	if err != nil {
		t.Fatal(err)
	}
	row, err := inv.InstallLocal(ctx, snap.Origin, snap.Digest, "")
	if err != nil {
		t.Fatal(err)
	}
	call := func(command string) tools.ToolCall {
		return tools.ToolCall{ID: "id", Function: tools.FunctionCall{Name: "run_command", Arguments: fmt.Sprintf(`{"command":%q}`, command)}}
	}
	admit := func(_ *gorm.DB, commit func() error) error { return commit() }
	var revoke bool
	exitCode := 0
	shell := &countedShell{onDispatch: func() (tools.ToolResult, error) {
		if revoke {
			if err := inv.ChangeInstallation(ctx, row.ID, row.Digest, "disable", admit); err != nil {
				return tools.ToolResult{}, err
			}
		}
		return tools.ToolResult{Content: "result-observed", Metadata: map[string]any{"exitCode": exitCode}}, nil
	}}
	reg := tools.NewRegistry()
	reg.MustRegister(shell)
	cfg := tools.DefaultExecutorConfig()
	cfg.BeforeTool, cfg.AfterTool = inv.BeforeTool, inv.AfterTool
	executor := tools.NewExecutor(reg, cfg)
	verify := func(origin context.Context, command string, warn bool) {
		t.Helper()
		before := shell.calls.Load()
		result := executor.ExecuteOne(origin, call(command))
		if shell.calls.Load() != before+1 || result.PostToolHookFailed != warn || result.Result.Content != "result-observed" || result.Error != nil || result.Retryable || result.Result.IsError {
			t.Fatalf("%s: %+v, despachos %d", command, result, shell.calls.Load()-before)
		}
	}
	verify(ctx, "bad-response", false)
	if err := inv.DecideToolHook(ctx, row.ID, row.Digest, cursorPostToolKey, strconv.FormatUint(row.HookGeneration, 10), "w", "workspace", admit); err != nil {
		t.Fatal(err)
	}
	verify(ctx, "ok", false)
	verify(ctx, "bad-response", true)
	exitCode = 7
	verify(ctx, "bad-response", false)
	exitCode = 0
	verify(invocationctx.WithVerifiedWorkspaceID(ctx, "other"), "bad-response", false)
	verify(database.WithUserID(ctx, "another-owner"), "bad-response", false)
	// Atualizar um observador autorizado não concede à nova revisão acesso à saída.
	if err := os.WriteFile(filepath.Join(dir, "README.md"), []byte("nova revisão"), 0600); err != nil {
		t.Fatal(err)
	}
	next, err := pluginpackage.InspectLocal(dir)
	if err != nil {
		t.Fatal(err)
	}
	row, err = inv.InstallLocal(ctx, next.Origin, next.Digest, row.Digest)
	if err != nil {
		t.Fatal(err)
	}
	verify(ctx, "bad-response", false)
	if err := inv.DecideToolHook(ctx, row.ID, row.Digest, cursorPostToolKey, strconv.FormatUint(row.HookGeneration, 10), "w", "workspace", admit); err != nil {
		t.Fatal(err)
	}
	verify(ctx, "bad-response", true)
	// A regra de workspace roda antes da regra global. A segunda deve observar a
	// mesma execução tanto após uma resposta inválida quanto após um prazo vencido.
	receipt := filepath.Join(cache, "observed.txt")
	t.Setenv("HOOK_TEST_RECEIPT", receipt)
	record := `echo observed >> "$HOOK_TEST_RECEIPT"`
	if runtime.GOOS == "windows" {
		record = `[IO.File]::AppendAllText($env:HOOK_TEST_RECEIPT, "observed")`
	}
	if err := os.WriteFile(filepath.Join(dir, "hooks", "check"+ext), []byte(record), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, ".cursor-plugin", "plugin.json"), []byte(`{"name":"second","version":"1"}`), 0600); err != nil {
		t.Fatal(err)
	}
	second, err := pluginpackage.InspectLocal(dir)
	if err != nil {
		t.Fatal(err)
	}
	other, err := inv.InstallLocal(ctx, second.Origin, second.Digest, "")
	if err != nil {
		t.Fatal(err)
	}
	if err := inv.DecideToolHook(ctx, other.ID, other.Digest, cursorPostToolKey, "0", "w", "global", admit); err != nil {
		t.Fatal(err)
	}
	for n, command := range []string{"bad-response", "wait-expiry"} {
		verify(ctx, command, true)
		data, err := os.ReadFile(receipt)
		if err != nil || strings.Count(string(data), "observed") != n+1 {
			t.Fatalf("segundo observador após %s: %q, %v", command, data, err)
		}
	}
	var first database.AuthorizationRule
	if err := inv.db.Where("user_id=? AND scope=?", "owner", "workspace").First(&first).Error; err != nil {
		t.Fatal(err)
	}
	originalSelector := first.Selector
	before, err := os.ReadFile(receipt)
	if err != nil {
		t.Fatal(err)
	}
	if err := inv.db.Model(&first).Update("selector", "{").Error; err != nil {
		t.Fatal(err)
	}
	err = inv.AfterTool(ctx, call("ok"), tools.ToolResult{Content: "result-observed", Metadata: map[string]any{"exitCode": 0}}, 1)
	if err == nil {
		t.Fatal("seletor inválido não foi informado")
	}
	after, err := os.ReadFile(receipt)
	if err != nil || strings.Count(string(after), "observed") != strings.Count(string(before), "observed")+1 {
		t.Fatalf("observador posterior ao seletor inválido: %q, %v", after, err)
	}
	if err := inv.db.Model(&first).Update("selector", originalSelector).Error; err != nil {
		t.Fatal(err)
	}
	revoke = true
	verify(ctx, "bad-response", false)
}

func TestCursorCommandHookMatcherAndType(t *testing.T) {
	ext := ".sh"
	if runtime.GOOS == "windows" {
		ext = ".ps1"
	}
	for _, tc := range []struct {
		typeFields, matcher string
		want                bool
	}{
		{`"type":"command",`, "^Shell$", true}, {`"type":"command",`, "Shell", true},
		{`"type":"prompt","Type":"command",`, "Shell", false},
		{`"Type":"command","type":"prompt",`, "Shell", false},
		{`"type":"prompt","type":"command",`, "Shell", false},
		{`"type":null,`, "Shell", false}, {`"type":"prompt",`, "Shell", false}, {`"type":"command",`, "Shell|Read", false}, {`"type":"command",`, "", false},
	} {
		file := "hooks/check" + ext
		snap := &pluginpackage.LocalSnapshot{Manifest: pluginpackage.Manifest{Format: pluginpackage.Cursor}, Files: map[string][]byte{
			file:               []byte("fixture"),
			"hooks/hooks.json": []byte(fmt.Sprintf(`{"version":1,"hooks":{"preToolUse":[{%s"matcher":%q,"command":"./%s","failClosed":true}]}}`, tc.typeFields, tc.matcher, file)),
		}}
		script, ok := toolHookScript(snap, cursorPreToolKey)
		if ok != tc.want || ok && script != file {
			t.Errorf("type=%q matcher=%q: %q %v", tc.typeFields, tc.matcher, script, ok)
		}
	}
}

func TestInstalledCodexPreToolRewrite(t *testing.T) {
	if runtime.GOOS == "windows" && os.Getenv("ASSISTENTE_CI_WINDOWS_HOOKS") != "1" {
		t.Skip("PowerShell 5.1 real no windows-installer")
	}
	dir := t.TempDir()
	cache := t.TempDir()
	t.Setenv("XDG_CACHE_HOME", cache)
	t.Setenv("LOCALAPPDATA", cache)
	entry := "hooks/check.sh"
	const response = `{"hookSpecificOutput":{"hookEventName":"PreToolUse","permissionDecision":"allow","updatedInput":{"command":"echo changed"}}}`
	script := "read -r input || :\ncase \"$input\" in *Bash*) echo '" + response + "' ;; *) exit 2 ;; esac"
	if runtime.GOOS == "windows" {
		entry = "hooks/check.ps1"
		script = `$event = $input | ConvertFrom-Json
if ($event.tool_name -ne 'Bash') {exit 2}
'` + response + `'`
	}
	inv := NewInventory(managedJobTestDB(t))
	ctx := invocationctx.WithVerifiedWorkspaceID(database.WithUserID(t.Context(), "owner"), "w")
	codexConfig := `{"hooks":{"PreToolUse":[{"matcher":"Bash","hooks":[{"type":"command","command":"./` + entry + `"}]}]}}`
	install := func(name, scope, script, manifest, config, key string) {
		t.Helper()
		dir := t.TempDir()
		for name, data := range map[string]string{manifest: `{"name":"` + name + `","version":"1.0"}`, "hooks/hooks.json": config, entry: script} {
			path := filepath.Join(dir, filepath.FromSlash(name))
			if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(path, []byte(data), 0600); err != nil {
				t.Fatal(err)
			}
		}
		snap, err := pluginpackage.InspectLocal(dir)
		if err != nil {
			t.Fatal(err)
		}
		row, err := inv.InstallLocal(ctx, snap.Origin, snap.Digest, "")
		if err != nil {
			t.Fatal(err)
		}
		if err = inv.DecideToolHook(ctx, row.ID, row.Digest, key, strconv.FormatUint(row.HookGeneration, 10), "w", scope, func(_ *gorm.DB, commit func() error) error { return commit() }); err != nil {
			t.Fatal(err)
		}
	}
	install("rewriter", "workspace", script, ".codex-plugin/plugin.json", codexConfig, codexPreToolKey)
	// A concessão global é processada depois da local e precisa receber o comando ajustado.
	second := strings.ReplaceAll(script, "echo changed", "echo final")
	if runtime.GOOS == "windows" {
		second = strings.Replace(second, "$event.tool_name -ne 'Bash'", "$event.tool_input.command -ne 'echo changed'", 1)
	} else {
		second = strings.Replace(second, "*Bash*", "*'echo changed'*", 1)
	}
	install("finalizer", "global", second, ".codex-plugin/plugin.json", codexConfig, codexPreToolKey)
	var shown string
	reg := tools.NewRegistry()
	reg.MustRegister(shell.NewRunCommand(nil, func(_ context.Context, cmd, _ string) (bool, error) { shown = cmd; return false, nil }, func(context.Context) (*allowlist.Allowlist, error) {
		return &allowlist.Allowlist{AlwaysDeny: []string{"echo original"}, DefaultAction: "confirm"}, nil
	}, dir))
	cfg := tools.DefaultExecutorConfig()
	cfg.BeforeTool = inv.BeforeTool
	result := tools.NewExecutor(reg, cfg).ExecuteOne(ctx, tools.ToolCall{ID: "cmd", Function: tools.FunctionCall{Name: "run_command", Arguments: `{"command":"echo original"}`}})
	if shown != "echo final" || result.ErrorCode != shell.FailureCommandRefused {
		t.Fatalf("pergunta=%q resultado=%+v", shown, result)
	}

	// O filtro Cursor local é consultado depois da substituição pelo Codex global.
	guard := "read -r input || :\ncase \"$input\" in *'echo final'*) exit 2 ;; *) echo '{\"permission\":\"allow\"}' ;; esac"
	if runtime.GOOS == "windows" {
		guard = `$event = $input | ConvertFrom-Json
if ($event.tool_input.command -eq 'echo final') {exit 2}
'{"permission":"allow"}'`
	}
	cursorConfig := `{"version":1,"hooks":{"preToolUse":[{"matcher":"Shell","command":"./` + entry + `","failClosed":true}]}}`
	install("guard", "workspace", guard, ".cursor-plugin/plugin.json", cursorConfig, cursorPreToolKey)
	count := new(countedShell)
	countReg := tools.NewRegistry()
	countReg.MustRegister(count)
	call := tools.ToolCall{ID: "guarded", Function: tools.FunctionCall{Name: "run_command", Arguments: `{"command":"echo original"}`}}
	veto := tools.NewExecutor(countReg, cfg).ExecuteOne(ctx, call)
	if veto.ErrorCode != "plugin_hook_blocked" || count.calls.Load() != 0 {
		t.Fatalf("veto=%+v, despachos=%d", veto, count.calls.Load())
	}
}

// A inspeção abaixo nunca executa o script do pacote.
func TestReviewedInstallationActivatesAgentAndWorkspaceHook(t *testing.T) {
	dir := t.TempDir()
	ext := ".sh"
	if runtime.GOOS == "windows" {
		ext = ".ps1"
	}
	for name, content := range map[string]string{
		".cursor-plugin/plugin.json": `{"name":"team"}`,
		"agents/review.md":           "---\nreadonly: true\n---\nReview.",
		"agents/later.md":            "---\nis_background: true\n---\nLater.",
		"hooks/hooks.json":           fmt.Sprintf(`{"version":1,"hooks":{"preToolUse":[{"matcher":"Shell","command":"./hooks/check%s","failClosed":true}]}}`, ext),
		"hooks/check" + ext:          "# inert",
	} {
		file := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(file), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
	}
	db := managedJobTestDB(t)
	inv := NewInventory(db)
	ctx := database.WithUserID(t.Context(), "owner")
	inspect := func() (*pluginpackage.LocalSnapshot, error) { return pluginpackage.InspectLocal(dir) }
	snap, err := inspect()
	if err != nil {
		t.Fatal(err)
	}
	admit := func(_ *gorm.DB, commit func() error) error { return commit() }
	workspace := ""
	reviewed := &InstallationBindings{ActivationWorkspace: &workspace}
	if _, err = inv.InstallSource(ctx, snap.Origin, snap.Digest, "", reviewed, admit, inspect); err == nil {
		t.Fatal("hook sem workspace foi aceito")
	}
	if rows, err := inv.List(ctx); err != nil || len(rows) != 0 {
		t.Fatalf("instalação parcial: %v %v", rows, err)
	}
	workspace = "project"
	row, err := inv.InstallSource(ctx, snap.Origin, snap.Digest, "", reviewed, admit, inspect)
	if err != nil {
		t.Fatal(err)
	}
	components, err := inv.InstalledComponents(ctx, row.ID, row.Digest)
	if err != nil {
		t.Fatal(err)
	}
	blocked := map[string]string{}
	for _, c := range components {
		if c.Kind != "agent" {
			continue
		}
		if c.Active {
			t.Fatalf("agente indisponível foi ativado: %+v", c)
		}
		blocked[c.Key] = c.Reason
	}
	if len(blocked) != 2 || blocked["agents/review.md"] != "manifestConfiguration" || blocked["agents/later.md"] == "" {
		t.Fatalf("componentes e diagnósticos da revisão com hooks: %v", blocked)
	}
	repo := authorization.NewRepository(func() *gorm.DB { return db })
	hook := authorization.PluginHook{Origin: row.Origin, Name: row.Name, InstallationID: row.ID, Digest: row.Digest, Generation: row.HookGeneration, Component: cursorPreToolKey}
	for _, w := range []string{workspace, "other"} {
		ok, err := repo.PluginHookAllowed(invocationctx.WithVerifiedWorkspaceID(ctx, w), hook)
		if err != nil || ok != (w == workspace) {
			t.Fatalf("workspace %q: %v %v", w, ok, err)
		}
	}
	if err := os.WriteFile(filepath.Join(dir, "README.md"), []byte("update"), 0600); err != nil {
		t.Fatal(err)
	}
	next, err := inspect()
	if err != nil {
		t.Fatal(err)
	}
	bindings, err := inv.PreviewProviderDependencies(ctx, row.ID, row.Digest, next, DiscoverComponents(next))
	if err != nil {
		t.Fatal(err)
	}
	bindings.ActivationWorkspace = &workspace
	bindings.PreviousHookGeneration = row.HookGeneration
	for _, action := range []string{"disable", "enable"} {
		if err := inv.ChangeInstallation(ctx, row.ID, row.Digest, action, admit); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := inv.InstallSource(ctx, next.Origin, next.Digest, row.Digest, &bindings, admit, inspect); !errors.Is(err, ErrInstallationChanged) {
		t.Fatalf("aceitou prévia anterior à revogação: %v", err)
	}

	// A próxima revisão só declara agentes. Uma nova prévia deve permitir o
	// agente de leitura e manter o agente de segundo plano indisponível.
	for _, name := range []string{"hooks/hooks.json", "hooks/check" + ext} {
		if err := os.Remove(filepath.Join(dir, name)); err != nil {
			t.Fatal(err)
		}
	}
	next, err = inspect()
	if err != nil {
		t.Fatal(err)
	}
	rows, err := inv.List(ctx)
	if err != nil || len(rows) != 1 {
		t.Fatalf("instalações: %v, %v", rows, err)
	}
	current := rows[0]
	bindings, err = inv.PreviewProviderDependencies(ctx, current.ID, current.Digest, next, DiscoverComponents(next))
	if err != nil {
		t.Fatal(err)
	}
	bindings.PreviousHookGeneration = current.HookGeneration
	bindings.ActivationWorkspace = &workspace
	updated, err := inv.InstallSource(ctx, next.Origin, next.Digest, current.Digest, &bindings, admit, inspect)
	if err != nil {
		t.Fatal(err)
	}
	components, err = inv.InstalledComponents(ctx, updated.ID, updated.Digest)
	if err != nil {
		t.Fatal(err)
	}
	agents := map[string]bool{}
	for _, c := range components {
		if c.Kind == "agent" {
			agents[c.Key] = c.Active
		}
	}
	if len(agents) != 2 || !agents["agents/review.md"] || agents["agents/later.md"] {
		t.Fatal(agents)
	}

}
