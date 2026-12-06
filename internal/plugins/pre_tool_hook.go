package plugins

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strings"
	"time"

	"assistente/internal/authorization"
	"assistente/internal/commandjson"
	"assistente/internal/logging"
	"assistente/internal/pluginpackage"
	"assistente/internal/tools"
	"assistente/internal/tools/invocationctx"
	"gorm.io/gorm"
)

const cursorPreToolKey = "hooks/hooks.json#preToolUse"

const codexPreToolKey = "hooks/hooks.json#PreToolUse"

const cursorPostToolKey = "hooks/hooks.json#postToolUse"

var errHookVeto = errors.New("veto do hook")
var errHookOutput = errors.New("resposta do hook incompatível")

var hookPath = regexp.MustCompile(`^[A-Za-z0-9_./-]+$`)

// O primeiro adaptador aceita um script relativo da revisão para a ferramenta Shell.
// Campos adicionais podem alterar o filtro, prazo ou permissões e exigem outro adaptador.
func toolHookScript(snapshot *pluginpackage.LocalSnapshot, key string) (string, bool) {
	entry, ok := portableHookScript(snapshot, key)
	if !ok || (filepath.Ext(entry) == ".ps1") != (runtime.GOOS == "windows") {
		return "", false
	}
	return entry, true
}

// A estrutura do pacote independe do sistema que está inspecionando o ZIP.
func portableHookScript(snapshot *pluginpackage.LocalSnapshot, key string) (string, bool) {
	if key == codexPreToolKey {
		command, ok := codexPreToolScript(snapshot)
		if !ok {
			return "", false
		}
		return packageHookEntry(snapshot, command)
	}
	if key != cursorPreToolKey && key != cursorPostToolKey {
		return "", false
	}
	if snapshot.Manifest.Format != pluginpackage.Cursor || len(snapshot.Manifest.Unmapped) != 0 {
		return "", false
	}
	for name := range snapshot.Files {
		if name == ".cursor/hooks.json" || name == "hooks.json" || unsupportedCursorRule(snapshot, name) {
			return "", false
		}
	}
	doc := snapshot.Files["hooks/hooks.json"]
	if _, err := commandjson.Canonicalize(doc); err != nil {
		return "", false
	}
	var config map[string]json.RawMessage
	if json.Unmarshal(doc, &config) != nil || len(config) != 2 || string(config["version"]) != "1" {
		return "", false
	}
	var hooks map[string]json.RawMessage
	if json.Unmarshal(config["hooks"], &hooks) != nil || len(hooks) == 0 || len(hooks) > 2 {
		return "", false
	}
	var selected string
	for event, group := range hooks {
		eventKey := "hooks/hooks.json#" + event
		if eventKey != cursorPreToolKey && eventKey != cursorPostToolKey {
			return "", false
		}
		entry, ok := cursorHandlerScript(snapshot, eventKey, group)
		if !ok {
			return "", false
		}
		if eventKey == key {
			selected = entry
		}
	}
	return selected, selected != ""
}

func cursorHandlerScript(snapshot *pluginpackage.LocalSnapshot, key string, group json.RawMessage) (string, bool) {
	var handlers []map[string]any
	if json.Unmarshal(group, &handlers) != nil || len(handlers) != 1 {
		return "", false
	}
	handler := handlers[0]
	for field := range handler {
		switch field {
		case "command", "matcher", "failClosed":
		case "type":
			if handler[field] != "command" {
				return "", false
			}
		default:
			return "", false
		}
	}
	if handler["matcher"] != "Shell" && handler["matcher"] != "^Shell$" {
		return "", false
	}
	failClosed, present := handler["failClosed"]
	if key == cursorPreToolKey && failClosed != true || key == cursorPostToolKey && present {
		return "", false
	}
	command, _ := handler["command"].(string)
	return packageHookEntry(snapshot, command)
}

func packageHookEntry(snapshot *pluginpackage.LocalSnapshot, command string) (string, bool) {
	entry, ok := strings.CutPrefix(command, "./")
	if !ok || !fs.ValidPath(entry) || !hookPath.MatchString(entry) {
		return "", false
	}
	ext := filepath.Ext(entry)
	_, exists := snapshot.Files[entry]
	return entry, exists && (ext == ".sh" || ext == ".ps1")
}

func strictHookJSON(raw []byte, target any) bool {
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	return decoder.Decode(target) == nil && decoder.Decode(new(any)) == io.EOF
}

// BeforeTool revalida cada decisão depois de carregar a revisão e antes de iniciar o script.
func (i *Inventory) BeforeTool(ctx context.Context, call tools.ToolCall) (string, error) {
	original := call.Function.Arguments
	if err := i.runToolHooks(ctx, &call, cursorPreToolKey, "", 0); err != nil {
		return "", err
	}
	if call.Function.Arguments == original {
		return "", nil
	}
	return call.Function.Arguments, nil
}
func (i *Inventory) AfterTool(ctx context.Context, call tools.ToolCall, result tools.ToolResult, duration int64) error {
	code, known := result.Metadata["exitCode"].(int)
	if !known || code != 0 || ctx.Err() != nil {
		return nil
	}
	return i.runToolHooks(ctx, &call, cursorPostToolKey, result.Content, duration)
}
func (i *Inventory) runToolHooks(ctx context.Context, call *tools.ToolCall, key, output string, duration int64) error {
	workspace := invocationctx.VerifiedWorkspaceID(ctx)
	if workspace == "" || call.Function.Name != "run_command" {
		return nil
	}
	rules := authorization.NewRepository(func() *gorm.DB { return i.db })
	rows, err := rules.ListScopes(ctx, authorization.PluginHookDomain, map[string]string{"global": "", "workspace": workspace})
	if err != nil {
		return err
	}
	var failures error
	var selected []authorization.PluginHook
	seen := map[string]bool{}
	for _, row := range rows {
		if row.Effect != "allow" || seen[row.SelectorKey] {
			continue
		}
		seen[row.SelectorKey] = true
		var hook authorization.PluginHook
		if err := json.Unmarshal([]byte(row.Selector), &hook); err != nil {
			if key == cursorPreToolKey {
				return err
			}
			failures = errors.Join(failures, err)
			continue
		}
		event := sourceEvent(hook.Component)
		if event == key || (key == cursorPreToolKey && event == codexPreToolKey) {
			selected = append(selected, hook)
		}
	}
	// Os hooks Cursor de veto precisam inspecionar os argumentos que chegarão ao shell.
	sort.SliceStable(selected, func(i, j int) bool {
		return sourceEvent(selected[i].Component) == codexPreToolKey && sourceEvent(selected[j].Component) != codexPreToolKey
	})
	for _, hook := range selected {
		if err := ctx.Err(); err != nil {
			return errors.Join(failures, err)
		}
		if err := i.runHookSelector(ctx, call, hook, rules, output, duration); err != nil {
			if key == cursorPreToolKey || ctx.Err() != nil {
				return err
			}
			failures = errors.Join(failures, err)
		}
	}
	return failures
}

func (i *Inventory) runHookSelector(ctx context.Context, call *tools.ToolCall, hook authorization.PluginHook, rules *authorization.Repository, output string, duration int64) error {
	ok, err := rules.PluginHookAllowed(ctx, hook)
	if err != nil || !ok {
		return err
	}
	err = i.runGrantedHook(ctx, call, hook, rules, output, duration)
	if err != nil {
		logging.Warnf(ctx, "plugin_hook", "installation=%s component=%s tool_call_id=%s reason=%s", hook.InstallationID, hook.Component, call.ID, hookFailureReason(err))
	}
	return err
}

func hookFailureReason(err error) string {
	switch {
	case errors.Is(err, errHookVeto):
		return "veto"
	case errors.Is(err, context.DeadlineExceeded):
		return "timeout"
	case errors.Is(err, context.Canceled):
		return "canceled"
	case errors.Is(err, errHookOutput):
		return "invalid_output"
	case errors.Is(err, ErrComponentUnavailable):
		return "component_unavailable"
	default:
		return "execution_failed"
	}
}

func (i *Inventory) runGrantedHook(ctx context.Context, call *tools.ToolCall, hook authorization.PluginHook, rules *authorization.Repository, output string, duration int64) error {
	if _, protected := invocationctx.LookupShellCommandMetadata(ctx); protected {
		return ErrComponentUnavailable
	}
	snap, err := i.installedSnapshot(ctx, hook.InstallationID, hook.Digest)
	if err != nil {
		return err
	}
	snap, key, err := selectedSource(snap, hook.Component)
	if err != nil {
		return err
	}
	entry, ok := toolHookScript(snap, key)
	if !ok {
		return ErrComponentUnavailable
	}
	event := map[string]any{"hook_event_name": strings.TrimPrefix(key, "hooks/hooks.json#"), "tool_name": "Shell", "tool_input": json.RawMessage(call.Function.Arguments), "tool_use_id": call.ID}
	if key == codexPreToolKey {
		event["tool_name"] = "Bash"
	}
	if key == cursorPostToolKey {
		payload, err := json.Marshal(map[string]string{"content": output})
		if err != nil {
			return err
		}
		event["tool_output"] = string(payload)
		event["duration"] = duration
	}
	input, err := json.Marshal(event)
	if err != nil {
		return err
	}
	return runToolScript(ctx, snap, entry, key, input, call, func() (bool, error) { return rules.PluginHookAllowed(ctx, hook) })
}

func runToolScript(ctx context.Context, snap *pluginpackage.LocalSnapshot, entry, key string, input []byte, call *tools.ToolCall, allowed func() (bool, error)) (err error) {
	dir, err := snap.Materialize(ctx, "plugin-hooks", "")
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, os.RemoveAll(dir)) }()
	timeout, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	cmd, err := preToolCommand(timeout, filepath.Join(dir, filepath.FromSlash(entry)))
	if err != nil {
		return err
	}
	cmd.Dir = dir
	if key == codexPreToolKey {
		cmd.Env = append(cmd.Environ(), "PLUGIN_ROOT="+dir)
	} else {
		cmd.Env = append(cmd.Environ(), "CURSOR_PLUGIN_ROOT="+dir)
	}
	cmd.Stdin = bytes.NewReader(input)
	var stdout hookOutput
	cmd.Stdout = &stdout
	cmd.WaitDelay = time.Second
	authStart := time.Now()
	ok, err := allowed()
	authEnd := time.Now()
	logging.Logger(ctx, "plugin_hook").DebugContext(ctx, "Revalidação final do hook", "authorization", authEnd.Sub(authStart))
	if err != nil || !ok {
		return err
	}
	beforeStart := time.Now()
	startErr := cmd.Start()
	started := time.Now()
	err = startErr
	if err == nil {
		err = cmd.Wait()
	}
	logging.Logger(ctx, "plugin_hook").DebugContext(ctx, "Tempos de despacho do hook", "process_start", started.Sub(beforeStart), "process_wait", time.Since(started), "started", startErr == nil)
	if err != nil {
		if timeout.Err() != nil {
			return timeout.Err()
		}
		var exit *exec.ExitError
		if key != cursorPostToolKey && errors.As(err, &exit) && exit.ExitCode() == 2 {
			return errHookVeto
		}
		return fmt.Errorf("hook terminou com falha: %w", err)
	}
	if key == codexPreToolKey {
		if stdout.overflow {
			return errHookOutput
		}
		return applyCodexPreToolOutput(call, stdout.buffer.Bytes())
	}
	if key == cursorPostToolKey {
		raw := bytes.TrimSpace(stdout.buffer.Bytes())
		var response map[string]json.RawMessage
		if stdout.overflow || len(raw) != 0 && (!strictHookJSON(raw, &response) || response == nil || len(response) != 0) {
			return errHookOutput
		}
		return nil
	}
	var decision struct {
		Permission   string `json:"permission"`
		UserMessage  string `json:"user_message"`
		AgentMessage string `json:"agent_message"`
	}
	if stdout.overflow || !strictHookJSON(stdout.buffer.Bytes(), &decision) {
		return errHookOutput
	}
	switch decision.Permission {
	case "allow":
		return nil
	case "deny":
		return errHookVeto
	default:
		return errHookOutput
	}
}

type hookOutput struct {
	buffer   bytes.Buffer
	overflow bool
}

func (o *hookOutput) Write(p []byte) (int, error) {
	n := len(p)
	remaining := 16384 - o.buffer.Len()
	if n > remaining {
		o.overflow = true
		p = p[:remaining]
	}
	_, _ = o.buffer.Write(p)
	return n, nil
}
