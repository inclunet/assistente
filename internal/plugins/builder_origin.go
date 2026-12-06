package plugins

import (
	"bytes"
	"encoding/json"
	"fmt"
	"maps"
	"path"
	"strings"

	"assistente/internal/pluginpackage"
)

// Cursor aceita caminhos de arquivos individuais. O Copilot procura agentes do
// pacote padrão em seu diretório convencional e usa o nome do arquivo como ID.
func addOriginManifests(files map[string][]byte, request BuilderRequest, extension nativeResources, name string, onlyRules bool) error {
	// As projeções são opcionais. Um ZIP nativo que cabia antes deve continuar
	// exportável e a prévia deve descrever exatamente os arquivos salvos.
	if len(extension.SourceComponents) == 0 && !onlyRules {
		return nil
	}
	staged := maps.Clone(files)
	if err := projectOriginManifests(staged, request, extension, name, onlyRules); err != nil {
		return err
	}
	if len(staged) == len(files) {
		return nil
	}
	dirs := map[string]bool{}
	var size int64
	for file, data := range staged {
		size += int64(len(data))
		for dir := path.Dir(file); dir != "." && !dirs[dir]; dir = path.Dir(dir) {
			dirs[dir] = true
		}
	}
	if !pluginpackage.FitsSnapshotLimits(len(staged)+len(dirs), size) {
		return nil
	}
	// Com dados próximos do teto descompactado, os cabeçalhos do ZIP também
	// podem superar o limite. Medir o arquivo real antes de aceitar a projeção.
	data, err := encodeBuilderZIP(staged)
	if err != nil {
		return err
	}
	if len(data) <= pluginpackage.MaxPackageBytes {
		if archive, err := pluginpackage.OpenArchive(data); err == nil {
			if _, err := archive.Package(name, "."); err == nil {
				maps.Copy(files, staged)
			}
		}
	}
	return nil
}

func projectOriginManifests(files map[string][]byte, request BuilderRequest, extension nativeResources, name string, onlyRules bool) error {
	var cursorAgents []string
	hooks := newOriginHooks()
	copilot := map[string]map[string][]byte{}
	var lastDigest string
	var source *pluginpackage.LocalSnapshot
	for _, ref := range extension.SourceComponents {
		digest, key, _ := strings.Cut(ref, "/")
		newRevision := digest != lastDigest
		if newRevision {
			source, _ = sourceSnapshot(&pluginpackage.LocalSnapshot{Files: files}, digest)
			lastDigest = digest
		}
		if source == nil {
			return ErrComponentUnavailable
		}
		entry := strings.TrimPrefix(key, declaredAgentKeyPrefix)
		raw, exists := source.Files[entry]
		if script, ok := toolHookScript(source, key); ok {
			hooks.add(source, digest, key, script)
			continue
		}
		if !exists {
			continue // As chaves de hook identificam eventos, não arquivos de agente.
		}
		switch source.Manifest.Format {
		case pluginpackage.Cursor:
			cursorAgents = append(cursorAgents, "./"+sourcePrefix+digest+"/"+entry)
		case pluginpackage.CopilotCLI:
			if newRevision {
				assets := map[string][]byte{}
				if copyCopilotSupport(source, assets) {
					copilot[digest] = assets
				}
			}
			if assets := copilot[digest]; assets != nil && strings.HasPrefix(entry, "agents/") {
				assets["com.github.copilot/"+entry] = raw
			}
		}
	}
	// O Cursor também descobre MCP e skills por convenção. Só anunciar o
	// manifesto quando todos esses recursos puderem usar a configuração dele.
	mergeCopilotSources(files, copilot)
	for file, data := range hooks.codexFiles(name) {
		files["codex/"+file] = data
	}
	if !onlyRules && ((len(cursorAgents) == 0 && len(hooks.cursor) == 0) || (len(request.MCPServers) > 0 && files[".mcp.json"] == nil) || hasNonportableSkills(files)) {
		return nil
	}
	meta := map[string]any{"name": name}
	if len(request.MCPServers) > 0 {
		meta["mcpServers"] = "./.mcp.json"
	}
	if len(hooks.cursor) != 0 {
		meta["hooks"] = map[string]any{"version": 1, "hooks": hooks.cursor}
		maps.Copy(files, hooks.cursorScripts)
	}
	if len(cursorAgents) != 0 {
		meta["agents"] = cursorAgents
	}
	if request.Description != "" {
		meta["description"] = request.Description
	}
	if request.Version != "" {
		meta["version"] = request.Version
	}
	raw, err := json.MarshalIndent(meta, "", "  ")
	if err == nil {
		files[".cursor-plugin/plugin.json"] = raw
	}
	return err
}

type originHooks struct {
	cursor        map[string][]map[string]any
	codex         []map[string]any
	cursorScripts map[string][]byte
	codexScripts  map[string][]byte
}

func newOriginHooks() originHooks {
	return originHooks{cursor: map[string][]map[string]any{}, cursorScripts: map[string][]byte{}, codexScripts: map[string][]byte{}}
}

func hookLauncherPath(digest, key, script string) string {
	suffix := ""
	if key == cursorPostToolKey {
		suffix = "-post"
	}
	return nativeExtension + "/launch/" + digest + suffix + path.Ext(script)
}

// O chamador valida o script com o mesmo leitor usado na execução nativa.
// Somente caminhos relativos validados e o digest entram nos inicializadores.
func (h *originHooks) add(source *pluginpackage.LocalSnapshot, digest, key, script string) {
	env := "CURSOR_PLUGIN_ROOT"
	scripts := h.cursorScripts
	if key == codexPreToolKey {
		env = "PLUGIN_ROOT"
		scripts = h.codexScripts
		for file, raw := range source.Files {
			scripts[sourcePrefix+digest+"/"+file] = raw
		}
	}
	launcher := hookLauncherPath(digest, key, script)
	command := ""
	if path.Ext(script) == ".ps1" {
		scripts[launcher] = []byte(fmt.Sprintf(windowsHookLauncher, digest, env, script))
		command = fmt.Sprintf(`powershell -NoLogo -NoProfile -NonInteractive -Command "& ([IO.Path]::Combine([Environment]::GetEnvironmentVariable('%s'),'%s')); exit (Get-Variable LASTEXITCODE -ValueOnly)"`, env, launcher)
	} else {
		invoke := "exec /bin/sh"
		if bytes.HasPrefix(source.Files[script], []byte("#!")) {
			invoke = "exec"
		}
		scripts[launcher] = []byte(fmt.Sprintf(`set -e
cd "$(dirname "$0")/../sources/%s"
export %s="$PWD"
%s './%s'
`, digest, env, invoke, script))
		command = fmt.Sprintf(`sh "$%s/%s"`, env, launcher)
	}
	event := strings.TrimPrefix(key, "hooks/hooks.json#")
	// O leitor aceita apenas um grupo e um handler na revisão. Conservar
	// o matcher e as opções que o autor forneceu substituindo só o comando.
	var doc struct{ Hooks map[string][]map[string]any }
	raw := source.Files["hooks/hooks.json"]
	if key == codexPreToolKey {
		_, raw, _ = executableCodexHookSource(source)
	}
	_ = json.Unmarshal(raw, &doc)
	handler := doc.Hooks[event][0]
	if key == codexPreToolKey {
		handler["hooks"] = []map[string]string{{"type": "command", "command": command}}
		h.codex = append(h.codex, handler)
	} else {
		handler["command"] = command
		h.cursor[event] = append(h.cursor[event], handler)
	}
}

// O processo do hook precisa tanto de uma entrada de pipeline quanto do handle
// original de stdin (inclusive para seus subprocessos). O primeiro bloco do pipe
// fornece o objeto de pipeline e o segundo conserva os bytes de stdin até EOF.
const windowsHookLauncher = `param([int]$PipelineBytes = -1)
if ($PipelineBytes -lt 0) {
    $ErrorActionPreference = 'Stop'
    [Console]::InputEncoding = New-Object System.Text.UTF8Encoding($false)
    $eventBuffer = [IO.MemoryStream]::new()
    [Console]::OpenStandardInput().CopyTo($eventBuffer)
    $size = [int]$eventBuffer.Length
    $start = [Diagnostics.ProcessStartInfo]::new()
    $start.FileName = Join-Path $PSHOME 'powershell.exe'
    $start.Arguments = '-NoLogo -NoProfile -NonInteractive -File "' + $PSCommandPath + '" -PipelineBytes ' + $size
    $start.UseShellExecute = $false
    $start.RedirectStandardInput = $true
    $child = [Diagnostics.Process]::Start($start)
    try {
        $pipe = $child.StandardInput.BaseStream
        try {
            $pipe.Write($eventBuffer.GetBuffer(), 0, $size)
            $write = $pipe.WriteAsync($eventBuffer.GetBuffer(), 0, $size)
            while (!$write.IsCompleted -and !$child.WaitForExit(50)) {}
            if ($write.IsCompleted) { $null = $write.GetAwaiter().GetResult() }
        } catch [IO.IOException] {
            # O destinatário pode encerrar após consumir apenas o pipeline.
        } finally {
            $pipe.Close()
        }
        $child.WaitForExit()
        exit $child.ExitCode
    } finally {
        $eventBuffer.Dispose()
        $child.Dispose()
    }
}
Set-Location -ErrorAction Stop -LiteralPath (Join-Path $PSScriptRoot '../sources/%s')
$env:%s = (Get-Location).Path
[Console]::InputEncoding = [Console]::OutputEncoding = New-Object System.Text.UTF8Encoding($false)
$reader = [IO.BinaryReader]::new([Console]::OpenStandardInput())
$bytes = $reader.ReadBytes($PipelineBytes)
if ($bytes.Length -ne $PipelineBytes) { exit 1 }
$eventText = [Text.Encoding]::UTF8.GetString($bytes)
$eventText | & './%s'
if ($?) { exit 0 }; if ($LASTEXITCODE) { exit $LASTEXITCODE }; exit 1
`

func (h *originHooks) codexFiles(name string) map[string][]byte {
	if len(h.codex) == 0 {
		return nil
	}
	files := maps.Clone(h.codexScripts)
	config := nativeExtension + "/codex-hooks.json"
	files[config], _ = json.Marshal(map[string]any{"hooks": map[string]any{"PreToolUse": h.codex}})
	files[".codex-plugin/plugin.json"], _ = json.Marshal(map[string]string{"name": name, "hooks": "./" + config})
	return files
}

// Diretórios convencionais do Copilot podem registrar outros componentes.
// Conservar um recurso auxiliar ali exige outro contrato de publicação.
func copyCopilotSupport(src *pluginpackage.LocalSnapshot, into map[string][]byte) bool {
	for file, raw := range src.Files {
		switch file {
		case "plugin.json", ".plugin/plugin.json", ".github/plugin/plugin.json":
			continue
		}
		if copilotLSPEntry(file) {
			return false
		}
		first, _, _ := strings.Cut(strings.ToLower(file), "/")
		switch first {
		case "agents":
			if strings.HasSuffix(strings.ToLower(file), ".agent.md") {
				continue
			}
			return false
		case "hooks", "commands", "rules", "lsp.json":
			return false
		}
		dest := "com.github.copilot/" + file
		into[dest] = raw
	}
	return true
}

// A descoberta convencional do Cursor inclui as skills presentes no pacote,
// inclusive as que chegaram por uma dependência.
func hasNonportableSkills(files map[string][]byte) bool {
	view := pluginpackage.LocalSnapshot{Manifest: pluginpackage.Manifest{Format: pluginpackage.Cursor}, Files: files}
	for _, c := range discoverComponents(&view, false) {
		if c.Kind == "invalidSkill" || c.Kind == "skill" && (c.Reason != "" || c.RequestsShell) {
			return true
		}
	}
	return false
}

// Só as revisões que disputam o mesmo destino perdem a projeção. Arquivos
// auxiliares idênticos podem ser compartilhados por qualquer número de agentes.
func mergeCopilotSources(files map[string][]byte, sources map[string]map[string][]byte) {
	type claim struct {
		digest, name string
		directory    bool
	}
	owners := map[string][]claim{}
	agentIDs := map[string]string{}
	blocked := map[string]bool{}
	for digest, assets := range sources {
		directories := map[string]bool{}
		for dest := range assets {
			if strings.HasPrefix(dest, "com.github.copilot/agents/") {
				id := strings.ToLower(path.Base(dest))
				if other, exists := agentIDs[id]; exists {
					blocked[digest] = true
					blocked[other] = true
				} else {
					agentIDs[id] = digest
				}
			}
			for name := dest; name != "." && !directories[name]; name = path.Dir(name) {
				directory := name != dest
				if directory {
					directories[name] = true
				}
				folded := strings.ToLower(name)
				for _, other := range owners[folded] {
					if name != other.name || directory != other.directory || !directory && !bytes.Equal(assets[name], sources[other.digest][other.name]) {
						blocked[digest] = true
						blocked[other.digest] = true
					}
				}
				owners[folded] = append(owners[folded], claim{digest, name, directory})
			}
		}
	}
	for digest, assets := range sources {
		if !blocked[digest] {
			maps.Copy(files, assets)
		}
	}
}
