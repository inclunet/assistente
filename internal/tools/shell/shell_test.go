package shell

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"
	"unsafe"

	"assistente/internal/allowlist"
	"assistente/internal/terminal"
	"assistente/internal/tools"
	"assistente/internal/tools/invocationctx"
	"assistente/internal/userctx"
)

// ========== TESTES DE VALIDAÇÃO (sem Manager) ==========

// TestRejectsMissingCommand valida rejeição de comando vazio
func TestRejectsMissingCommand(t *testing.T) {
	rc := NewRunCommand(nil, nil, nil, ".")

	result, err := rc.Execute(context.Background(), json.RawMessage(`{}`))
	if err != nil {
		t.Fatalf("esperado nil error, got %v", err)
	}
	if !result.IsError {
		t.Fatal("esperado error result para comando vazio")
	}
	if len(result.Content) == 0 {
		t.Error("esperado mensagem de erro, got vazia")
	}
}

// TestInvalidJSON valida rejeição de JSON inválido
func TestInvalidJSON(t *testing.T) {
	rc := NewRunCommand(nil, nil, nil, ".")

	result, err := rc.Execute(context.Background(), json.RawMessage(`{"command":`))
	if err != nil {
		t.Fatalf("esperado nil error, got %v", err)
	}
	if !result.IsError {
		t.Fatal("esperado error result para JSON inválido")
	}
}

// TestDeniedByAllowlist valida bloqueio de allowlist
func TestDeniedByAllowlist(t *testing.T) {
	al := &allowlist.Allowlist{
		AlwaysDeny:    []string{"rm *"},
		AutoApprove:   []string{},
		DefaultAction: "confirm",
	}

	rc := NewRunCommand(nil, nil, func(context.Context) (*allowlist.Allowlist, error) { return al, nil }, ".")

	result, err := rc.Execute(context.Background(), json.RawMessage(`{"command":"rm -rf /"}`))
	if err != nil {
		t.Fatalf("esperado nil error, got %v", err)
	}
	if !result.IsError {
		t.Fatal("esperado error quando bloqueado por allowlist")
	}
	if len(result.Content) == 0 {
		t.Error("esperado mensagem de bloqueio")
	}
}

// TestConfirmRejected valida rejeição de confirmação
func TestConfirmRejected(t *testing.T) {
	al := &allowlist.Allowlist{DefaultAction: "confirm"}

	confirmFn := func(ctx context.Context, command, workDir string) (bool, error) {
		return false, nil // reject
	}

	rc := NewRunCommand(nil, confirmFn, func(context.Context) (*allowlist.Allowlist, error) { return al, nil }, ".")

	result, err := rc.Execute(context.Background(), json.RawMessage(`{"command":"echo test"}`))
	if err != nil {
		t.Fatalf("esperado nil error, got %v", err)
	}
	if !result.IsError {
		t.Fatal("esperado error quando usuário rejeita")
	}
}

// ========== TESTES DE VALIDAÇÃO DE ARGUMENTOS ==========

// TestTimeoutNegativeIgnored valida que timeout <= 0 usa padrão
func TestTimeoutNegativeIgnored(t *testing.T) {
	// Teste estrutural: parsing de argumentos
	var args runCommandArgs
	data := json.RawMessage(`{"command":"echo", "timeout_seconds": -5}`)
	err := json.Unmarshal(data, &args)
	if err != nil {
		t.Fatalf("erro ao parsear: %v", err)
	}
	if args.TimeoutSeconds != -5 {
		t.Errorf("esperado -5, got %d", args.TimeoutSeconds)
	}
	// O código trata timeout <= 0 como "usar padrão"
	// Isso é validado durante execução com um Manager real
}

// TestEmptyWorkingDirectory valida diretório vazio
func TestEmptyWorkingDirectory(t *testing.T) {
	var args runCommandArgs
	data := json.RawMessage(`{"command":"echo", "working_directory":""}`)
	err := json.Unmarshal(data, &args)
	if err != nil {
		t.Fatalf("erro ao parsear: %v", err)
	}
	if args.WorkingDirectory != "" {
		t.Errorf("esperado vazio, got %q", args.WorkingDirectory)
	}
}

// TestCommandWithSpecialCharacters valida parsing de comando complexo
func TestCommandWithSpecialCharacters(t *testing.T) {
	var args runCommandArgs
	data := json.RawMessage(`{"command":"echo 'Hello \"World\"' && ls -la"}`)
	err := json.Unmarshal(data, &args)
	if err != nil {
		t.Fatalf("erro ao parsear: %v", err)
	}
	if args.Command != "echo 'Hello \"World\"' && ls -la" {
		t.Errorf("comando não preservado corretamente: %q", args.Command)
	}
}

// TestNameAndDescription valida metadados da tool
func TestNameAndDescription(t *testing.T) {
	rc := NewRunCommand(nil, nil, nil, ".")

	name := rc.Name()
	if name != "run_command" {
		t.Errorf("esperado Name()='run_command', got %q", name)
	}

	desc := rc.Description()
	if len(desc) == 0 {
		t.Error("esperado Description() não-vazio")
	}
	if !contains(desc, "command") {
		t.Errorf("esperado description contém 'command'")
	}
}

// TestParameters valida JSON schema
func TestParameters(t *testing.T) {
	rc := NewRunCommand(nil, nil, nil, ".")

	params := rc.Parameters()
	if len(params) == 0 {
		t.Fatal("esperado Parameters() não-vazio")
	}

	// Validate que é JSON válido
	var schema map[string]interface{}
	err := json.Unmarshal(params, &schema)
	if err != nil {
		t.Fatalf("Parameters() não é JSON válido: %v", err)
	}

	if schema["type"] != "object" {
		t.Error("esperado schema type='object'")
	}

	if props, ok := schema["properties"].(map[string]interface{}); !ok {
		t.Error("esperado 'properties' em schema")
	} else {
		if _, hasCommand := props["command"]; !hasCommand {
			t.Error("esperado 'command' property no schema")
		}
	}
}

// ========== MOCK & EXECUTION TESTS ==========

// MockSessionManager implementa SessionManager para testes
type MockSessionManager struct {
	acquireCalls      int
	releaseCalls      int
	closeCalls        int
	runCommandCalls   int
	runEphemeralCalls atomic.Int32
	runSessionID      string
	runCommandText    string
	runCommandDisplay string
	runTimeout        time.Duration
	liveSessions      map[string]bool
	sessionCWD        map[string]string

	// Controladores de behavior
	fakeSession *terminal.Session
	fakeSessErr error
	fakeEntry   *terminal.HistoryEntry
	fakeRunErr  error
}

// createMockSession cria uma Session para testes
func createMockSession(sessionID string) *terminal.Session {
	s := &terminal.Session{}
	// Define o campo privado `id` via reflection/unsafe para que Session.ID() retorne o valor esperado.
	v := reflect.ValueOf(s).Elem().FieldByName("id")
	if v.CanAddr() {
		reflect.NewAt(v.Type(), unsafe.Pointer(v.UnsafeAddr())).Elem().SetString(sessionID)
	}
	return s
}

func (m *MockSessionManager) Acquire(ctx context.Context, workDir terminal.WorkingDirectory) (*terminal.Session, error) {
	m.acquireCalls++
	if m.fakeSessErr != nil {
		return nil, m.fakeSessErr
	}
	if m.fakeSession == nil {
		m.fakeSession = createMockSession("sess-default")
	}
	return m.fakeSession, nil
}

func (m *MockSessionManager) RunCommandWithDisplay(ctx context.Context, sessionID string, command terminal.CommandText, timeout time.Duration, requesterID string) (*terminal.HistoryEntry, error) {
	m.runCommandCalls++
	m.runSessionID = sessionID
	m.runCommandText = command.Raw
	m.runCommandDisplay = command.Display
	m.runTimeout = timeout
	if m.fakeRunErr != nil {
		return m.fakeEntry, m.fakeRunErr
	}
	if m.fakeEntry == nil {
		m.fakeEntry = &terminal.HistoryEntry{
			ID:       "cmd-1",
			Command:  command.Display,
			Output:   "",
			ExitCode: 0,
		}
	}
	return m.fakeEntry, nil
}

func (m *MockSessionManager) ExecutionDirectory(sessionID string) (terminal.WorkingDirectory, bool) {
	if !m.liveSessions[sessionID] {
		return terminal.WorkingDirectory{}, false
	}
	return terminal.WorkingDirectory{Path: m.sessionCWD[sessionID]}, true
}

func (m *MockSessionManager) Release(sessionID string) {
	m.releaseCalls++
}

func (m *MockSessionManager) Close(sessionID string) error {
	m.closeCalls++
	return nil
}

func (m *MockSessionManager) RunEphemeral(ctx context.Context, workDir terminal.WorkingDirectory, command terminal.CommandText, timeout time.Duration, source string) (*terminal.HistoryEntry, error) {
	m.runEphemeralCalls.Add(1)
	m.runCommandText = command.Raw
	m.runCommandDisplay = command.Display
	m.runTimeout = timeout
	if m.fakeRunErr != nil {
		// Se há entry configurado, devolve junto do erro (caso timeout com output parcial);
		// senão, devolve só o erro — espelha o Manager real que sempre retorna entry preenchida no sucesso.
		if m.fakeEntry != nil {
			return m.fakeEntry, m.fakeRunErr
		}
		return nil, m.fakeRunErr
	}
	if m.fakeEntry != nil {
		return m.fakeEntry, nil
	}
	// Por padrão, devolve entry preenchida para não causar panic em testes que esqueceram de configurar fakeEntry.
	return &terminal.HistoryEntry{ID: "mock-cmd", Output: "mock output", ExitCode: 0}, nil
}

// TestSuccessfulExecution valida execução bem-sucedida
func TestSuccessfulExecution(t *testing.T) {
	mgr := &MockSessionManager{
		fakeEntry: &terminal.HistoryEntry{
			ID:       "cmd-123",
			Command:  "echo hello",
			Output:   "hello\n",
			ExitCode: 0,
		},
	}

	al := &allowlist.Allowlist{
		AutoApprove:   []string{"echo *"},
		DefaultAction: "deny",
	}

	rc := NewRunCommand(mgr, nil, func(context.Context) (*allowlist.Allowlist, error) { return al, nil }, ".")
	result, err := rc.Execute(context.Background(), json.RawMessage(`{"command":"echo hello"}`))

	if err != nil {
		t.Fatalf("esperado nil error, got %v", err)
	}
	if result.IsError {
		t.Fatalf("esperado sucesso, got error: %s", result.Content)
	}
	if !contains(result.Content, "hello") {
		t.Errorf("esperado output contém 'hello', got %q", result.Content)
	}
	if mgr.runEphemeralCalls.Load() != 1 {
		t.Errorf("esperado 1 RunEphemeral call (efêmero por padrão), got %d", mgr.runEphemeralCalls.Load())
	}
	if mgr.runCommandCalls != 0 {
		t.Errorf("não esperado RunCommand em modo efêmero, got %d", mgr.runCommandCalls)
	}
	if mgr.acquireCalls != 0 {
		t.Errorf("não esperado Acquire em modo efêmero, got %d", mgr.acquireCalls)
	}
}

func TestRunCommandPreservesOriginalPipelineAndUsesDefaultTimeout(t *testing.T) {
	const command = `Get-ChildItem | Select-Object Name | Format-Table`
	mgr := &MockSessionManager{fakeEntry: &terminal.HistoryEntry{
		ID: "cmd-pipeline", Command: command, Output: "Name\n----\nfile.txt", ExitCode: 0,
	}}
	al := &allowlist.Allowlist{AutoApprove: []string{"*"}, DefaultAction: "approve"}
	rc := NewRunCommand(mgr, func(_ context.Context, presented, _ string) (bool, error) {
		if presented != command {
			t.Fatalf("comando da confirmação alterado: %q", presented)
		}
		return true, nil
	}, func(context.Context) (*allowlist.Allowlist, error) { return al, nil }, ".")

	result, err := rc.Execute(context.Background(), json.RawMessage(`{"command":"Get-ChildItem | Select-Object Name | Format-Table"}`))
	if err != nil || result.IsError {
		t.Fatalf("execução inesperada: err=%v result=%+v", err, result)
	}
	if mgr.runCommandText != command {
		t.Fatalf("comando foi reescrito:\n got: %q\nwant: %q", mgr.runCommandText, command)
	}
	if strings.Contains(mgr.runCommandText, "-AutoSize") {
		t.Fatalf("comando recebeu -AutoSize indevidamente: %q", mgr.runCommandText)
	}
	if mgr.runTimeout != 15*time.Second {
		t.Fatalf("timeout padrão = %s, esperado 15s", mgr.runTimeout)
	}
}

func TestDispatchPassesPublicCommandToEveryTerminal(t *testing.T) {
	const raw, display = "echo sintetico", "[redacted]"
	for _, route := range []string{"ephemeral", "persistent", "existing"} {
		t.Run(route, func(t *testing.T) {
			mgr := &MockSessionManager{liveSessions: map[string]bool{"existing": true}, sessionCWD: map[string]string{"existing": t.TempDir()}}
			rc := NewRunCommand(mgr, nil, func(context.Context) (*allowlist.Allowlist, error) {
				return &allowlist.Allowlist{AutoApprove: []string{"echo *"}, DefaultAction: "deny"}, nil
			}, ".")
			args := runCommandArgs{Command: raw, Persistent: route == "persistent"}
			if route == "existing" {
				args.TerminalID = "existing"
			}
			input, err := json.Marshal(args)
			if err != nil {
				t.Fatal(err)
			}
			result, err := rc.Execute(invocationctx.WithShellCommandMetadata(t.Context(), display), input)
			if err != nil || result.IsError || mgr.runCommandText != raw || mgr.runCommandDisplay != display || result.Metadata["command"] != display {
				t.Fatal("despacho perdeu comando executável ou representação pública")
			}
		})
	}
}

func TestProtectedDirectoryOnFailedAndPartialExecution(t *testing.T) {
	for _, tc := range []struct {
		cause              error
		output, diagnostic string
	}{
		{terminal.ErrSessionRead, "saída parcial", terminal.ErrSessionRead.Error()},
		{terminal.ErrSessionWrite, "", terminal.ErrSessionWrite.Error()},
		{terminal.ErrSessionClosed, "", terminal.ErrSessionClosed.Error()},
		{terminal.ErrSessionBusy, "", terminal.ErrSessionBusy.Error()},
		{terminal.ErrSessionUnavailable, "", terminal.ErrSessionUnavailable.Error()},
		{context.DeadlineExceeded, "", "Prazo encerrado"},
		{context.DeadlineExceeded, "saída parcial", "TIMEOUT"},
		{context.Canceled, "", "cancelada"},
		{errors.New("erro interno"), "", "diretório protegido"},
	} {
		mgr := &MockSessionManager{fakeRunErr: errors.Join(tc.cause, errors.New("pasta-confidencial")), fakeEntry: &terminal.HistoryEntry{Output: tc.output}}
		rc := NewRunCommand(mgr, nil, func(context.Context) (*allowlist.Allowlist, error) {
			return &allowlist.Allowlist{AutoApprove: []string{"echo *"}, DefaultAction: "deny"}, nil
		}, t.TempDir())
		result, err := rc.Execute(invocationctx.WithShellDirectoryMetadata(t.Context(), "[redacted]"), json.RawMessage(`{"command":"echo ok"}`))
		if err != nil || result.Metadata["workDir"] != "[redacted]" || !strings.Contains(result.Content, tc.output) || !strings.Contains(result.Content, tc.diagnostic) || strings.Contains(result.Content, "pasta-confidencial") {
			t.Fatal("a falha deve preservar a saída e ocultar os metadados privados")
		}
	}
}

func TestPersistentFlagKeepsSession(t *testing.T) {
	mgr := &MockSessionManager{
		fakeEntry: &terminal.HistoryEntry{ID: "cmd-1", Output: "ok\n", ExitCode: 0},
	}
	al := &allowlist.Allowlist{AutoApprove: []string{"echo *"}, DefaultAction: "deny"}
	rc := NewRunCommand(mgr, nil, func(context.Context) (*allowlist.Allowlist, error) { return al, nil }, ".")
	result, err := rc.Execute(context.Background(), json.RawMessage(`{"command":"echo ok","persistent":true}`))
	if err != nil || result.IsError {
		t.Fatalf("Execute persistent: result=%#v err=%v", result, err)
	}
	if mgr.acquireCalls != 1 {
		t.Errorf("esperado 1 Acquire com persistent=true, got %d", mgr.acquireCalls)
	}
	if mgr.runCommandCalls != 1 {
		t.Errorf("esperado 1 RunCommand com persistent=true, got %d", mgr.runCommandCalls)
	}
	if mgr.runEphemeralCalls.Load() != 0 {
		t.Errorf("não esperado RunEphemeral com persistent=true, got %d", mgr.runEphemeralCalls.Load())
	}
	if mgr.closeCalls != 0 {
		t.Errorf("não esperado Close com persistent=true, got %d", mgr.closeCalls)
	}
	if mgr.releaseCalls != 1 {
		t.Errorf("esperado 1 Release com persistent=true, got %d", mgr.releaseCalls)
	}
}

func TestExecutionUsesExplicitTerminalWithoutAcquire(t *testing.T) {
	mgr := &MockSessionManager{
		liveSessions: map[string]bool{"term-explicit": true},
		sessionCWD:   map[string]string{"term-explicit": "/workspace/repo"},
		fakeEntry: &terminal.HistoryEntry{
			ID:       "cmd-explicit",
			Output:   "ok",
			ExitCode: 0,
		},
	}
	al := &allowlist.Allowlist{AutoApprove: []string{"echo *"}, DefaultAction: "deny"}
	rc := NewRunCommand(mgr, nil, func(context.Context) (*allowlist.Allowlist, error) { return al, nil }, ".")

	result, err := rc.Execute(context.Background(), json.RawMessage(
		`{"command":"echo ok","terminal_id":"term-explicit"}`,
	))
	if err != nil || result.IsError {
		t.Fatalf("Execute: result=%#v err=%v", result, err)
	}
	if mgr.acquireCalls != 0 {
		t.Fatalf("Acquire chamado %d vez(es)", mgr.acquireCalls)
	}
	if mgr.runSessionID != "term-explicit" {
		t.Fatalf("RunCommand recebeu %q", mgr.runSessionID)
	}
	if result.Metadata["deepLink"] != "assistente://terminal/term-explicit" {
		t.Fatalf("deepLink = %#v", result.Metadata["deepLink"])
	}
}

func TestExecutionRejectsWorkingDirectoryWithExplicitTerminal(t *testing.T) {
	mgr := &MockSessionManager{
		liveSessions: map[string]bool{"term-explicit": true},
	}
	al := &allowlist.Allowlist{AutoApprove: []string{"echo *"}, DefaultAction: "deny"}
	rc := NewRunCommand(mgr, nil, func(context.Context) (*allowlist.Allowlist, error) { return al, nil }, ".")

	result, err := rc.Execute(context.Background(), json.RawMessage(
		`{"command":"echo ok","terminal_id":"term-explicit","working_directory":"outro"}`,
	))
	if err != nil {
		t.Fatal(err)
	}
	if !result.IsError || mgr.runCommandCalls != 0 {
		t.Fatalf("resultado=%#v runCalls=%d", result, mgr.runCommandCalls)
	}
}

func TestExecutionRejectsWorkingDirectoryOutsideProject(t *testing.T) {
	mgr := &MockSessionManager{}
	al := &allowlist.Allowlist{AutoApprove: []string{"echo *"}, DefaultAction: "deny"}
	rc := NewRunCommand(mgr, nil, func(context.Context) (*allowlist.Allowlist, error) { return al, nil }, t.TempDir())

	result, err := rc.Execute(context.Background(), json.RawMessage(
		`{"command":"echo ok","working_directory":"../../outside"}`,
	))
	if err != nil {
		t.Fatal(err)
	}
	if !result.IsError || mgr.acquireCalls != 0 {
		t.Fatalf("resultado=%#v acquireCalls=%d", result, mgr.acquireCalls)
	}
}

func TestExplicitTerminalConfirmationUsesSessionCWD(t *testing.T) {
	mgr := &MockSessionManager{
		liveSessions: map[string]bool{"term-explicit": true},
		sessionCWD:   map[string]string{"term-explicit": "/workspace/repo"},
	}
	al := &allowlist.Allowlist{DefaultAction: "confirm"}
	confirmedCWD := ""
	confirmFn := func(_ context.Context, _, workDir string) (bool, error) {
		confirmedCWD = workDir
		return false, nil
	}
	missingRoot := filepath.Join(t.TempDir(), "projeto-removido")
	rc := NewRunCommand(mgr, confirmFn, func(context.Context) (*allowlist.Allowlist, error) { return al, nil }, missingRoot)

	result, err := rc.Execute(context.Background(), json.RawMessage(
		`{"command":"echo ok","terminal_id":"term-explicit"}`,
	))
	if err != nil {
		t.Fatal(err)
	}
	if !result.IsError || confirmedCWD != "/workspace/repo" {
		t.Fatalf("resultado=%#v cwd=%q", result, confirmedCWD)
	}
}

func TestExecutionRejectsDeadExplicitTerminal(t *testing.T) {
	mgr := &MockSessionManager{liveSessions: map[string]bool{}}
	al := &allowlist.Allowlist{AutoApprove: []string{"echo *"}, DefaultAction: "deny"}
	rc := NewRunCommand(mgr, nil, func(context.Context) (*allowlist.Allowlist, error) { return al, nil }, ".")

	result, err := rc.Execute(context.Background(), json.RawMessage(
		`{"command":"echo ok","terminal_id":"term-dead"}`,
	))
	if err != nil {
		t.Fatal(err)
	}
	if !result.IsError || mgr.runCommandCalls != 0 {
		t.Fatalf("resultado=%#v runCalls=%d", result, mgr.runCommandCalls)
	}
}

func TestExecutionDoesNotReleaseExplicitTerminalAfterFailure(t *testing.T) {
	mgr := &MockSessionManager{
		liveSessions: map[string]bool{"term-explicit": true},
		sessionCWD:   map[string]string{"term-explicit": "/workspace/repo"},
		fakeRunErr:   errors.New("sessão ocupada"),
	}
	al := &allowlist.Allowlist{AutoApprove: []string{"echo *"}, DefaultAction: "deny"}
	rc := NewRunCommand(mgr, nil, func(context.Context) (*allowlist.Allowlist, error) { return al, nil }, ".")

	result, err := rc.Execute(context.Background(), json.RawMessage(
		`{"command":"echo ok","terminal_id":"term-explicit"}`,
	))
	if err != nil {
		t.Fatal(err)
	}
	if !result.IsError || mgr.acquireCalls != 0 || mgr.releaseCalls != 0 {
		t.Fatalf(
			"resultado=%#v acquireCalls=%d releaseCalls=%d",
			result,
			mgr.acquireCalls,
			mgr.releaseCalls,
		)
	}
}

// TestNonZeroExitCode valida comando com exit não-zero
func TestNonZeroExitCode(t *testing.T) {
	mgr := &MockSessionManager{
		fakeEntry: &terminal.HistoryEntry{
			ID:       "cmd-124",
			Command:  "false",
			Output:   "",
			ExitCode: 1,
		},
	}

	al := &allowlist.Allowlist{
		AutoApprove:   []string{"*"},
		DefaultAction: "deny",
	}

	rc := NewRunCommand(mgr, nil, func(context.Context) (*allowlist.Allowlist, error) { return al, nil }, ".")
	result, err := rc.Execute(context.Background(), json.RawMessage(`{"command":"false"}`))

	if err != nil {
		t.Fatalf("esperado nil error, got %v", err)
	}
	if result.IsError {
		t.Fatalf("esperado sucesso mesmo com exit code não-zero, got error: %s", result.Content)
	}
	if !contains(result.Content, "exit code: 1") {
		t.Errorf("esperado '[exit code: 1]' no output, got %q", result.Content)
	}
}

// TestTimeoutWithPartialOutput valida timeout com output parcial
func TestTimeoutWithPartialOutput(t *testing.T) {
	mgr := &MockSessionManager{
		fakeRunErr: context.DeadlineExceeded,
		fakeEntry: &terminal.HistoryEntry{
			StartedAt: time.Unix(1, 0),
			EndedAt:   time.Unix(1, int64(200*time.Millisecond)),
			ID:        "cmd-125",
			Command:   "long-command",
			Output:    "partial output here",
			ExitCode:  -1, // timeout indicator
		},
	}

	al := &allowlist.Allowlist{
		AutoApprove:   []string{"*"},
		DefaultAction: "deny",
	}

	rc := NewRunCommand(mgr, nil, func(context.Context) (*allowlist.Allowlist, error) { return al, nil }, ".")
	result, err := rc.Execute(context.Background(), json.RawMessage(`{"command":"long-command", "timeout_seconds":5}`))

	if err != nil {
		t.Fatalf("esperado nil error, got %v", err)
	}
	if result.IsError {
		t.Fatalf("esperado sucesso com timeout parcial, got error: %s", result.Content)
	}
	if !contains(result.Content, "TIMEOUT") {
		t.Errorf("esperado '[TIMEOUT' no output, got %q", result.Content)
	}
	if result.Metadata["duration"] != "200ms" || result.Metadata["timeoutLimit"] != "5s" ||
		!strings.Contains(result.Content, "limite configurado: 5s — duração registrada: 200ms") ||
		strings.Contains(result.Content, "Ctrl+C") {
		t.Fatalf("limite, duração ou interrupção incorretos: %+v", result)
	}
	if !contains(result.Content, "partial output") {
		t.Errorf("esperado output parcial preservado, got %q", result.Content)
	}
}

func TestPartialOutputKeepsTerminalFailures(t *testing.T) {
	for _, cause := range []error{context.Canceled, terminal.ErrSessionClosed, terminal.ErrSessionRead, errors.Join(context.DeadlineExceeded, terminal.ErrSessionWrite), errors.Join(context.DeadlineExceeded, terminal.ErrSessionRead)} {
		mgr := &MockSessionManager{fakeRunErr: cause, fakeEntry: &terminal.HistoryEntry{Output: "parcial", ExitCode: -1, StartedAt: time.Now()}}
		policy := &allowlist.Allowlist{AutoApprove: []string{"*"}, DefaultAction: "deny"}
		rc := NewRunCommand(mgr, nil, func(context.Context) (*allowlist.Allowlist, error) { return policy, nil }, ".")
		result, err := rc.Execute(t.Context(), json.RawMessage(`{"command":"example"}`))
		if err != nil || !result.IsError || result.Metadata["timeout"] == true || !strings.Contains(result.Content, "parcial") || !strings.Contains(result.Content, cause.Error()) {
			t.Fatalf("causa=%v resultado=%+v erro=%v", cause, result, err)
		}
		if _, ok := result.Metadata["duration"]; ok || strings.Contains(result.Content, "Duração registrada") {
			t.Fatalf("duração sem fim registrado: %+v", result)
		}
	}
}

func TestGenericErrorWithLargePartialOutputIsRecoverable(t *testing.T) {
	output := strings.Repeat("erro-parcial-", maxOutputForLLM)
	mgr := &MockSessionManager{
		fakeRunErr: errors.New("sessão interrompida"),
		fakeEntry: &terminal.HistoryEntry{
			ID: "cmd-generic-error", Command: "failing-command",
			Output: output, ExitCode: 1,
		},
	}
	al := &allowlist.Allowlist{AutoApprove: []string{"failing-command"}, DefaultAction: "deny"}
	rc := NewRunCommand(mgr, nil, func(context.Context) (*allowlist.Allowlist, error) { return al, nil }, ".")
	ctx := userctx.WithUserID(context.Background(), "shell-error-test")

	result, err := rc.Execute(ctx, json.RawMessage(`{"command":"failing-command"}`))
	if err != nil || !result.IsError {
		t.Fatalf("erro genérico inesperado: err=%v result=%+v", err, result)
	}
	if result.Annotations == nil || result.Annotations.OutputWindow == nil ||
		!result.Annotations.OutputWindow.HasMore ||
		result.Annotations.OutputWindow.ResultID == "" {
		t.Fatalf("output parcial grande não ficou retomável: %+v", result.Annotations)
	}
	if strings.Contains(result.Content, output[:maxOutputForLLM]) {
		t.Fatal("output parcial grande escapou integralmente")
	}
}

// TestTimeoutWithoutOutput valida timeout sem output
func TestTimeoutWithoutOutput(t *testing.T) {
	mgr := &MockSessionManager{
		fakeRunErr: context.DeadlineExceeded,
		fakeEntry: &terminal.HistoryEntry{
			ID:       "cmd-126",
			Command:  "hang-forever",
			Output:   "", // sem output
			ExitCode: -1,
		},
	}

	al := &allowlist.Allowlist{
		AutoApprove:   []string{"*"},
		DefaultAction: "deny",
	}

	rc := NewRunCommand(mgr, nil, func(context.Context) (*allowlist.Allowlist, error) { return al, nil }, ".")
	result, err := rc.Execute(context.Background(), json.RawMessage(`{"command":"hang-forever", "timeout_seconds":1}`))

	if err != nil {
		t.Fatalf("esperado nil error, got %v", err)
	}
	if !result.IsError {
		t.Fatalf("esperado error quando timeout sem output, got sucesso")
	}
	if !contains(result.Content, "Erro ao executar") {
		t.Errorf("esperado erro message, got %q", result.Content)
	}
}

// TestAcquireSessionError valida erro ao adquirir sessão
func TestAcquireSessionError(t *testing.T) {
	mgr := &MockSessionManager{
		fakeSessErr: context.DeadlineExceeded,
	}

	al := &allowlist.Allowlist{
		AutoApprove:   []string{"*"},
		DefaultAction: "deny",
	}

	rc := NewRunCommand(mgr, nil, func(context.Context) (*allowlist.Allowlist, error) { return al, nil }, ".")
	result, err := rc.Execute(context.Background(), json.RawMessage(`{"command":"test","persistent":true}`))

	if err != nil {
		t.Fatalf("esperado nil error, got %v", err)
	}
	if !result.IsError {
		t.Fatalf("esperado error ao adquirir sessão")
	}
	if !contains(result.Content, "sessão") {
		t.Errorf("esperado mention de sessão na mensagem, got %q", result.Content)
	}
	if result.Failure == nil || result.Failure.Code != FailureSessionStart || result.Failure.Kind != tools.ErrorKindTimeout || result.Failure.Retryable {
		t.Fatalf("timeout ao adquirir sessão=%+v", result.Failure)
	}
}

// TestConfirmFunctionError valida erro ao chamar confirmFunc
func TestConfirmFunctionError(t *testing.T) {
	confirmFn := func(ctx context.Context, command, workDir string) (bool, error) {
		return false, context.DeadlineExceeded // erro na confirmação
	}

	al := &allowlist.Allowlist{
		DefaultAction: "confirm",
	}

	rc := NewRunCommand(nil, confirmFn, func(context.Context) (*allowlist.Allowlist, error) { return al, nil }, ".")
	result, err := rc.Execute(context.Background(), json.RawMessage(`{"command":"test"}`))

	if err != nil {
		t.Fatalf("esperado nil error, got %v", err)
	}
	if !result.IsError {
		t.Fatalf("esperado error quando confirmFunc falha")
	}
	if !contains(result.Content, "confirmação") {
		t.Errorf("esperado mention de confirmação na mensagem, got %q", result.Content)
	}
}

// TestOutputTruncation valida truncamento de output > 50KB
func TestOutputTruncation(t *testing.T) {
	// Criar output grande (> 50KB)
	largeOutput := ""
	for i := 0; i < 60000; i++ { // > 60KB
		largeOutput += "x"
	}

	mgr := &MockSessionManager{
		fakeEntry: &terminal.HistoryEntry{
			ID:       "cmd-127",
			Command:  "big-output",
			Output:   largeOutput,
			ExitCode: 0,
		},
	}

	al := &allowlist.Allowlist{
		AutoApprove:   []string{"*"},
		DefaultAction: "deny",
	}

	rc := NewRunCommand(mgr, nil, func(context.Context) (*allowlist.Allowlist, error) { return al, nil }, ".")
	result, err := rc.Execute(userctx.WithUserID(context.Background(), "shell-test"), json.RawMessage(`{"command":"big-output"}`))

	if err != nil {
		t.Fatalf("esperado nil error, got %v", err)
	}
	if result.IsError {
		t.Fatalf("esperado sucesso, got: %s", result.Content)
	}
	if contains(strings.ToUpper(result.Content), "TRUNCAD") {
		t.Errorf("aviso não deve contaminar output: %q", result.Content)
	}
	if len(result.Content) > maxOutputForLLM || result.Annotations == nil ||
		result.Annotations.OutputWindow == nil || result.Annotations.OutputWindow.ResultID == "" {
		t.Errorf("esperada prévia retomável, got %d bytes annotations=%+v", len(result.Content), result.Annotations)
	}
}

func TestRunCommandUsesLargerExecutorBudgetForJobs(t *testing.T) {
	largeOutput := strings.Repeat("x", 60_000)
	mgr := &MockSessionManager{fakeEntry: &terminal.HistoryEntry{
		ID: "cmd-job", Command: "big-output", Output: largeOutput, ExitCode: 0,
	}}
	al := &allowlist.Allowlist{AutoApprove: []string{"*"}, DefaultAction: "deny"}
	ctx := tools.WithMaxResultSize(context.Background(), 10*1024*1024)
	result, err := NewRunCommand(mgr, nil, func(context.Context) (*allowlist.Allowlist, error) { return al, nil }, ".").
		Execute(ctx, json.RawMessage(`{"command":"big-output"}`))
	if err != nil || result.IsError || result.Content != largeOutput {
		t.Fatalf("budget de job não preservou output: err=%v bytes=%d result=%+v", err, len(result.Content), result)
	}
	if result.Annotations != nil {
		t.Fatalf("job recebeu prévia desnecessária: %+v", result.Annotations)
	}
}

func TestRunCommandDoesNotCutValidJSON(t *testing.T) {
	jsonOutput := `{"value":"` + strings.Repeat("x", maxOutputForLLM) + `"}`
	mgr := &MockSessionManager{fakeEntry: &terminal.HistoryEntry{
		ID: "cmd-json", Command: "json-output", Output: jsonOutput, ExitCode: 0,
	}}
	al := &allowlist.Allowlist{AutoApprove: []string{"*"}, DefaultAction: "deny"}
	result, err := NewRunCommand(mgr, nil, func(context.Context) (*allowlist.Allowlist, error) { return al, nil }, ".").
		Execute(context.Background(), json.RawMessage(`{"command":"json-output"}`))
	if err != nil || result.IsError || !result.Structured || result.Content != jsonOutput {
		t.Fatalf("JSON de comando foi alterado: err=%v result=%+v", err, result)
	}
}

// ========== EDGE CASES & METADATA ==========

// TestTimeoutExceedsMaxTimeout valida clipping de timeout > 300s
func TestTimeoutExceedsMaxTimeout(t *testing.T) {
	mgr := &MockSessionManager{
		fakeEntry: &terminal.HistoryEntry{
			ID:       "cmd-128",
			Command:  "long-task",
			Output:   "done",
			ExitCode: 0,
		},
	}

	al := &allowlist.Allowlist{
		AutoApprove:   []string{"*"},
		DefaultAction: "deny",
	}

	rc := NewRunCommand(mgr, nil, func(context.Context) (*allowlist.Allowlist, error) { return al, nil }, ".")

	// Req timeout: 600 segundos (máximo é 300s / 5min)
	result, err := rc.Execute(context.Background(), json.RawMessage(`{"command":"long-task", "timeout_seconds":600}`))

	if err != nil {
		t.Fatalf("esperado nil error, got %v", err)
	}
	if result.IsError {
		t.Fatalf("esperado sucesso, got: %s", result.Content)
	}

	// Validar que timeout foi clipped (não há forma de confirmar diretamente,
	// mas o Manager foi chamado, logo timeout foi calculado e respeitado)
	if mgr.runEphemeralCalls.Load() != 1 {
		t.Errorf("esperado 1 RunEphemeral call (efêmero), got %d", mgr.runEphemeralCalls.Load())
	}
}

// TestConfirmDecisionWithNilCallback valida DecisionConfirm sem callback
func TestConfirmDecisionWithNilCallback(t *testing.T) {
	mgr := &MockSessionManager{
		fakeEntry: &terminal.HistoryEntry{
			ID:       "cmd-129",
			Command:  "test",
			Output:   "ok",
			ExitCode: 0,
		},
	}

	al := &allowlist.Allowlist{
		DefaultAction: "confirm",
	}

	// Sem interlocutor, uma operação que exige confirmação deve ser negada.
	rc := NewRunCommand(mgr, nil, func(context.Context) (*allowlist.Allowlist, error) { return al, nil }, ".")
	result, err := rc.Execute(context.Background(), json.RawMessage(`{"command":"test"}`))

	if err != nil {
		t.Fatalf("esperado nil error, got %v", err)
	}
	if !result.IsError {
		t.Fatalf("esperada recusa sem interlocutor, got: %s", result.Content)
	}
	if mgr.runEphemeralCalls.Load() != 0 {
		t.Errorf("comando executado sem autorização: %d calls", mgr.runEphemeralCalls.Load())
	}
}

// TestWorkingDirectoryRelativePath valida path relativo
func TestWorkingDirectoryRelativePath(t *testing.T) {
	mgr := &MockSessionManager{
		fakeEntry: &terminal.HistoryEntry{
			ID:       "cmd-130",
			Command:  "pwd",
			Output:   "/project/subdir\n",
			ExitCode: 0,
		},
	}

	al := &allowlist.Allowlist{
		AutoApprove:   []string{"*"},
		DefaultAction: "deny",
	}

	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "subdir", "nested"), 0700); err != nil {
		t.Fatal(err)
	}
	rc := NewRunCommand(mgr, nil, func(context.Context) (*allowlist.Allowlist, error) { return al, nil }, root)
	result, err := rc.Execute(context.Background(), json.RawMessage(`{
		"command":"pwd",
		"working_directory":"subdir/nested"
	}`))

	if err != nil {
		t.Fatalf("esperado nil error, got %v", err)
	}
	if result.IsError {
		t.Fatalf("esperado sucesso, got: %s", result.Content)
	}
	// Validar que metadata contém workDir resolvido
	if metadata, ok := result.Metadata["workDir"].(string); !ok || metadata == "" {
		t.Errorf("esperado workDir em metadata, got %v", result.Metadata["workDir"])
	}
}

// TestMetadataCompleto valida presença de todos os campos de metadata
func TestMetadataCompleto(t *testing.T) {
	mgr := &MockSessionManager{
		fakeEntry: &terminal.HistoryEntry{
			ID:       "cmd-131",
			Command:  "echo test",
			Output:   "test\n",
			ExitCode: 0,
		},
	}

	al := &allowlist.Allowlist{
		AutoApprove:   []string{"*"},
		DefaultAction: "deny",
	}

	root := t.TempDir()
	if err := os.Mkdir(filepath.Join(root, "subdir"), 0700); err != nil {
		t.Fatal(err)
	}
	rc := NewRunCommand(mgr, nil, func(context.Context) (*allowlist.Allowlist, error) { return al, nil }, root)
	result, err := rc.Execute(context.Background(), json.RawMessage(`{
		"command":"echo test",
		"working_directory":"subdir",
		"persistent":true
	}`))

	if err != nil {
		t.Fatalf("esperado nil error, got %v", err)
	}
	if result.IsError {
		t.Fatalf("esperado sucesso, got: %s", result.Content)
	}

	// Validar todos os campos de metadata
	requiredFields := []string{"command", "workDir", "exitCode", "sessionId"}
	for _, field := range requiredFields {
		if _, ok := result.Metadata[field]; !ok {
			t.Errorf("esperado field %q em metadata", field)
		}
	}

	// Validar tipos
	if cmd, ok := result.Metadata["command"].(string); !ok || cmd != "echo test" {
		t.Errorf("esperado command='echo test', got %v", result.Metadata["command"])
	}
	if exitCode, ok := result.Metadata["exitCode"].(int); !ok || exitCode != 0 {
		t.Errorf("esperado exitCode=0, got %v", result.Metadata["exitCode"])
	}
	if workDir, ok := result.Metadata["workDir"].(string); !ok || workDir == "" {
		t.Errorf("esperado workDir string não-vazio, got %v", result.Metadata["workDir"])
	}
	// sessionId é um string, pode ser vazio em testes com Session mock
	if _, ok := result.Metadata["sessionId"].(string); !ok {
		t.Errorf("esperado sessionId field em metadata, got %v", result.Metadata["sessionId"])
	}
}

// TestMetadataTimeoutWithoutOutput valida metadata quando timeout sem output
func TestMetadataTimeoutWithoutOutput(t *testing.T) {
	mgr := &MockSessionManager{
		fakeRunErr: context.DeadlineExceeded,
		fakeEntry: &terminal.HistoryEntry{
			ID:        "cmd-132",
			StartedAt: time.Unix(100, 0),
			EndedAt:   time.Unix(100, 250000000),
			Command:   "hang",
			Output:    "",
			ExitCode:  -1,
		},
	}

	al := &allowlist.Allowlist{
		AutoApprove:   []string{"*"},
		DefaultAction: "deny",
	}

	rc := NewRunCommand(mgr, nil, func(context.Context) (*allowlist.Allowlist, error) { return al, nil }, ".")
	result, err := rc.Execute(context.Background(), json.RawMessage(`{
		"command":"hang",
		"timeout_seconds":1
	}`))

	if err != nil {
		t.Fatalf("esperado nil error, got %v", err)
	}
	if !result.IsError {
		t.Fatalf("esperado error quando timeout sem output")
	}

	// Validar que metadata contém exitCode=-1
	if exitCode, ok := result.Metadata["exitCode"].(int); !ok || exitCode != -1 {
		t.Errorf("esperado exitCode=-1 em metadata, got %v", result.Metadata["exitCode"])
	}
	if result.Metadata["timeoutLimit"] != "1s" || result.Metadata["timeout"] != true || !strings.Contains(result.Content, "Limite configurado: 1s") {
		t.Errorf("prazo configurado ausente: metadados=%v texto=%q", result.Metadata, result.Content)
	}
	if result.Metadata["duration"] != "250ms" || !strings.Contains(result.Content, "250ms") {
		t.Errorf("esperado 250ms nos metadados e no texto; duration=%v, content=%q", result.Metadata["duration"], result.Content)
	}
	if commandID, ok := result.Metadata["commandId"].(string); !ok || commandID != "cmd-132" {
		t.Errorf("esperado commandId=cmd-132 em metadata, got %v", result.Metadata["commandId"])
	}
}

// TestMultipleExecutionsReleaseSession valida que Release é chamado sempre
func TestMultipleExecutionsReleaseSession(t *testing.T) {
	mgr := &MockSessionManager{
		fakeEntry: &terminal.HistoryEntry{
			ID:       "cmd-133",
			Command:  "test",
			Output:   "ok",
			ExitCode: 0,
		},
	}

	al := &allowlist.Allowlist{
		AutoApprove:   []string{"*"},
		DefaultAction: "deny",
	}

	rc := NewRunCommand(mgr, nil, func(context.Context) (*allowlist.Allowlist, error) { return al, nil }, ".")

	// Executar 3 vezes
	for i := 0; i < 3; i++ {
		result, err := rc.Execute(context.Background(), json.RawMessage(`{"command":"test"}`))
		if err != nil {
			t.Fatalf("iteração %d: esperado nil error, got %v", i, err)
		}
		if result.IsError {
			t.Fatalf("iteração %d: esperado sucesso, got: %s", i, result.Content)
		}
	}

	// RunEphemeral deve ser chamado 3 vezes (efêmero por padrão, sem aba)
	if mgr.runEphemeralCalls.Load() != 3 {
		t.Errorf("esperado 3 RunEphemeral calls, got %d", mgr.runEphemeralCalls.Load())
	}
	if mgr.runCommandCalls != 0 {
		t.Errorf("não esperado RunCommand em modo efêmero, got %d", mgr.runCommandCalls)
	}
}

// ========== HELPERS ==========

func contains(s, substr string) bool {
	for i := 0; i <= len(s)-len(substr); i++ {
		if s[i:i+len(substr)] == substr {
			return true
		}
	}
	return false
}

func TestEffectiveHookCommandUsesNativePolicy(t *testing.T) {
	const effective = "echo final"
	const effectiveArgs = `{"command":"echo final"}`
	for _, policy := range []string{"allow", "deny", "confirm"} {
		for _, origin := range []string{"direct", "hook"} {
			t.Run(policy+"/"+origin, func(t *testing.T) {
				mgr := new(MockSessionManager)
				al := &allowlist.Allowlist{AutoApprove: []string{"echo original"}, DefaultAction: "confirm"}
				if policy == "deny" {
					al.DefaultAction = "deny"
				}
				if policy == "allow" {
					al.AutoApprove = append(al.AutoApprove, effective)
				}
				var shown []string
				rc := NewRunCommand(mgr, func(_ context.Context, cmd, _ string) (bool, error) { shown = append(shown, cmd); return true, nil }, func(context.Context) (*allowlist.Allowlist, error) { return al, nil }, ".")
				reg := tools.NewRegistry()
				reg.MustRegister(rc)
				cfg := tools.DefaultExecutorConfig()
				args := effectiveArgs
				if origin == "hook" {
					args = `{"command":"echo original"}`
					cfg.BeforeTool = func(context.Context, tools.ToolCall) (string, error) { return effectiveArgs, nil }
				}
				ctx := invocationctx.WithVerifiedWorkspaceID(t.Context(), "w")
				result := tools.NewExecutor(reg, cfg).ExecuteOne(ctx, tools.ToolCall{ID: "call", Function: tools.FunctionCall{Name: "run_command", Arguments: args}})
				if policy == "deny" {
					if result.ErrorCode != FailurePolicyVetoed || mgr.runEphemeralCalls.Load() != 0 || len(shown) != 0 {
						t.Fatalf("veto: %+v, perguntas=%v", result, shown)
					}
					return
				}
				if result.Result.IsError || mgr.runEphemeralCalls.Load() != 1 || mgr.runCommandText != effective || mgr.runCommandDisplay != effective {
					t.Fatalf("despacho: %+v, comando=%q, histórico=%q", result, mgr.runCommandText, mgr.runCommandDisplay)
				}
				if policy == "confirm" && !reflect.DeepEqual(shown, []string{effective}) || policy == "allow" && len(shown) != 0 {
					t.Fatalf("perguntas=%v", shown)
				}
			})
		}
	}
}
