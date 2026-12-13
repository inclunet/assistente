package plugins

import (
	"assistente/internal/commandsecurity"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"runtime"
	"strconv"
	"strings"
	"testing"

	"assistente/internal/database"
	"assistente/internal/jobs"
	"assistente/internal/pluginpackage"
	"assistente/internal/tools"
	"assistente/internal/tools/invocationctx"
	"gorm.io/gorm"
)

func installBuilderTeamSources(t *testing.T, inv *Inventory, from context.Context, admit commandsecurity.Admission) {
	t.Helper()
	install := func(name string, files map[string][]byte) {
		t.Helper()
		data, err := encodeBuilderZIP(files)
		if err != nil {
			t.Fatal(err)
		}
		archive, err := pluginpackage.OpenArchive(data)
		if err != nil {
			t.Fatal(err)
		}
		read := func() (*pluginpackage.LocalSnapshot, error) { return archive.Package("origin/"+name, ".") }
		snap, err := read()
		if err != nil {
			t.Fatal(err)
		}
		if _, err = inv.InstallSource(from, snap.Origin, snap.Digest, "", nil, admit, read); err != nil {
			t.Fatal(err)
		}
	}
	install("team-agent", map[string][]byte{
		".claude-plugin/plugin.json": []byte(`{"name":"team-agent"}`),
		"agents/reviewer.md":         []byte("---\nname: reviewer\ndescription: Check work\ntools: Read\n---\nCheck the result."),
		"agents/other.md":            []byte("---\nname: other\ndescription: Other work\n---\nOther agent."),
	})
	ext := ".sh"
	script := "read -r result < settings/rule.txt || exit 1\n[ \"$result\" = 'stop' ] || exit 1\nexit 2\n"
	if runtime.GOOS == "windows" {
		ext = ".ps1"
		script = "if ((Get-Content settings/rule.txt) -ne 'stop') {exit 1}; exit 2"
	}
	install("team-hook", map[string][]byte{
		".cursor-plugin/plugin.json": []byte(`{"name":"team-hook"}`),
		"hooks/hooks.json":           []byte(fmt.Sprintf(`{"version":1,"hooks":{"preToolUse":[{"matcher":"Shell","command":"./hooks/check%s","failClosed":true}]}}`, ext)),
		"hooks/check" + ext:          []byte(script), "settings/rule.txt": []byte("stop\n"),
	})
}

func TestBuilderSharesSelectedAgentHookAndJobAcrossAccounts(t *testing.T) {
	if runtime.GOOS == "windows" && os.Getenv("ASSISTENTE_CI_WINDOWS_HOOKS") != "1" {
		t.Skip("integração PowerShell reservada ao CI Windows")
	}
	db := managedJobTestDB(t)
	inv := NewInventory(db).WithJobRefresh(func(context.Context, string, commandsecurity.Admission) error { return nil })
	from := database.WithUserID(t.Context(), "author")
	to := database.WithUserID(t.Context(), "recipient")
	admit := func(_ *gorm.DB, commit func() error) error { return commit() }
	installBuilderTeamSources(t, inv, from, admit)
	job := &jobs.Job{ID: "reminder", Name: "Reminder", Tool: "notify", Triggers: []jobs.Trigger{{Type: jobs.TriggerManual}}}
	if err := jobs.NewDBRepository(db).SaveJob(from, job); err != nil {
		t.Fatal(err)
	}
	list, err := inv.BuilderSourceComponents(from, true)
	if err != nil {
		t.Fatal(err)
	}
	req := BuilderRequest{Name: "team-kit", Jobs: []string{job.ID}}
	for _, item := range list.Options {
		_, tail, _ := strings.Cut(item.Slug, "/")
		digest, _, _ := strings.Cut(tail, "/")
		if item.Entry == "" || !strings.Contains(item.Description, digest) || !strings.Contains(item.Description, "team-"+item.Type+" · origin/team-"+item.Type) {
			t.Fatalf("revisão sem identificação visível: %+v", item)
		}
		if item.Name != "other.md" {
			req.SourceComponents = append(req.SourceComponents, item.Slug)
		}
	}
	if len(req.SourceComponents) != 2 {
		t.Fatalf("opções: %+v", list)
	}
	for _, ref := range req.SourceComponents {
		if _, _, err := inv.BuildPackage(to, BuilderRequest{Name: req.Name, SourceComponents: []string{ref}}); err == nil || err.Error() != "PLUGIN_BUILDER_SOURCE_UNAVAILABLE:"+ref {
			t.Fatalf("seleção de outra conta: %v", err)
		}
	}
	t.Run("seleções mistas mantêm hook no pacote nativo", func(t *testing.T) {
		server := database.MCPServer{UserID: "author", Slug: "calendar", Name: "Calendar", URL: "https://calendar.example/mcp", Transport: "streamable", AuthType: "bearer"}
		if err := db.Create(&server).Error; err != nil {
			t.Fatal(err)
		}
		builder := NewInventory(db).WithBuilderSkillFiles(func(_ []string, _ int) (map[string][]byte, error) {
			return map[string][]byte{"notes/SKILL.md": []byte("---\nname: notes\ndescription: Notes\ntools: [read_file]\n---\nRead README.md"), "notes/README.md": []byte("reference")}, nil
		})
		for _, mixed := range []BuilderRequest{{Name: "with-mcp", MCPServers: []string{server.Slug}}, {Name: "with-skill", Skills: []string{"notes"}}} {
			mixed.SourceComponents = req.SourceComponents
			data, _, err := builder.BuildPackage(from, mixed)
			if err != nil {
				t.Fatal(mixed.Name, err)
			}
			archive, err := pluginpackage.OpenArchive(data)
			if err != nil {
				t.Fatal(err)
			}
			native, err := archive.Package(mixed.Name, ".")
			if err != nil {
				t.Fatal(err)
			}
			if native.Manifest.Format != pluginpackage.AgentPlugins || native.Files[".cursor-plugin/plugin.json"] != nil {
				t.Fatal(mixed.Name, " publicou configuração parcial")
			}
			for file := range native.Files {
				if strings.HasPrefix(file, nativeExtension+"/launch/") {
					t.Fatal(mixed.Name, file)
				}
			}
			hasHook, hasResource := false, false
			for _, component := range mixed.PreviewComponents(native) {
				if component.BuilderClient == "Cursor" {
					t.Fatal(mixed.Name, component)
				}
				if component.Kind == "hook" && component.HookScript != "" && component.Slug != "" {
					hasHook = true
				}
				if component.Kind == "mcp" && len(mixed.MCPServers) > 0 || component.Kind == "skill" && len(mixed.Skills) > 0 {
					hasResource = true
				}
			}
			if !hasHook || !hasResource {
				t.Fatal(mixed.Name, " seleção nativa incompleta")
			}
		}
	})
	data, preview, err := inv.BuildPackage(from, req)
	if err != nil {
		t.Fatal(err)
	}
	var external struct {
		Agents []string `json:"agents"`
	}
	if err := json.Unmarshal(preview.Files[".claude-plugin/plugin.json"], &external); err != nil || len(external.Agents) != 1 || !strings.HasSuffix(external.Agents[0], "/agents/reviewer.md") {
		t.Fatalf("manifesto Claude: %+v, %v", external, err)
	}
	// Outra instalação pode fornecer exatamente os mesmos bytes. A grade precisa
	// associar cada seleção ao mesmo arquivo, inclusive após remover a primeira.
	var agentRef string
	for _, ref := range req.SourceComponents {
		if strings.HasSuffix(ref, "reviewer.md") {
			agentRef = ref
		}
	}
	_, same, _ := strings.Cut(agentRef, "/")
	for _, refs := range [][]string{{agentRef, "another/" + same}, {"another/" + same}} {
		matches := map[string]bool{}
		for _, c := range (BuilderRequest{SourceComponents: refs}).PreviewComponents(preview) {
			if c.Kind == "agent" && c.Entry != "" && c.BuilderClient == "Claude Code" {
				matches[c.Slug] = true
			}
		}
		for _, ref := range refs {
			if !matches[ref] {
				t.Fatalf("seleção sem arquivo na prévia: %v", ref)
			}
		}
	}
	for _, c := range req.PreviewComponents(preview) {
		if (c.BuilderClient == "Claude Code") != (c.Kind == "agent") || c.Kind == "hook" && c.BuilderClient != "Cursor" {
			t.Fatalf("destino Claude: %+v", c)
		}
	}
	agentDigest, _, _ := strings.Cut(same, "/")
	sibling := sourcePrefix + agentDigest + "/agents/other.md"
	if _, exists := preview.Files[sibling]; !exists {
		t.Fatal("arquivo irmão ausente na revisão")
	}
	if _, _, err := selectedSource(preview, sibling); !errors.Is(err, ErrComponentUnavailable) {
		t.Fatalf("agente não selecionado: %v", err)
	}
	tampered := *preview
	tampered.Files = maps.Clone(preview.Files)
	tampered.Files[sibling] = []byte("revisão modificada")
	if _, _, err := selectedSource(&tampered, sourcePrefix+same); !errors.Is(err, ErrComponentUnavailable) {
		t.Fatalf("alteração com digest antigo: %v", err)
	}
	blocked := *preview
	blocked.Manifest.Extensions = maps.Clone(preview.Manifest.Extensions)
	blocked.Manifest.Extensions["com.openai"] = json.RawMessage(`{"hooks":42}`)
	expected := map[string]bool{}
	for _, c := range DiscoverComponents(preview) {
		if portableSourceKind(c) {
			expected[c.Key] = true
		}
	}
	for _, c := range DiscoverComponents(&blocked) {
		delete(expected, c.Key)
		if portableSourceKind(c) && (c.Reason == "" || c.HookScript != "") {
			t.Fatalf("requisito do recipiente ignorado: %+v", c)
		}
	}
	if len(expected) != 0 {
		t.Fatalf("componentes ausentes na prévia: %v", expected)
	}
	archive, err := pluginpackage.OpenArchive(data)
	if err != nil {
		t.Fatal(err)
	}
	read := func() (*pluginpackage.LocalSnapshot, error) { return archive.Package("team-kit", ".") }
	workspace := "review"
	bindings := InstallationBindings{ActivationWorkspace: &workspace}
	choices, err := inv.PreviewInstallationJobs(to, "", "", preview, &bindings)
	if err != nil || len(choices) != 1 {
		t.Fatalf("programações elegíveis: %+v, %v", choices, err)
	}
	bindings.Jobs.Choose(true)
	row, err := inv.InstallSource(to, "team-kit", preview.Digest, "", &bindings, admit, read)
	if err != nil {
		t.Fatal(err)
	}
	components, err := inv.InstalledComponents(to, row.ID, row.Digest)
	if err != nil || len(components) != 3 {
		t.Fatalf("componentes: %+v, erro: %v", components, err)
	}
	foundAgent, foundJob := false, false
	for _, c := range components {
		if c.Kind == "job" && c.Tool == "notify" {
			live, err := jobs.NewDBRepository(db).GetJob(to, c.Slug)
			if err != nil || !live.Enabled {
				t.Fatalf("programação: %+v, %v", live, err)
			}
			foundJob = true
		}
		if c.Kind != "agent" {
			continue
		}
		_, params, err := inv.ResolveAgentSlug(to, c.Slug)
		if err != nil || params.AgentInstructions != "Check the result." {
			t.Fatalf("delegação: %+v, %v", params, err)
		}
		foundAgent = true
	}
	if !foundAgent || !foundJob {
		t.Fatalf("componentes: %+v", components)
	}
	call := tools.ToolCall{ID: "call", Function: tools.FunctionCall{Name: "run_command", Arguments: `{"command":"example"}`}}
	if _, err := inv.BeforeTool(invocationctx.WithVerifiedWorkspaceID(to, workspace), call); !errors.Is(err, errHookVeto) {
		t.Fatalf("veto do hook que leu o apoio: %v", err)
	}
	if _, err := inv.BeforeTool(invocationctx.WithVerifiedWorkspaceID(to, "other"), call); err != nil {
		t.Fatalf("hook fora do workspace: %v", err)
	}
	manual := database.WithUserID(t.Context(), "manual")
	installed, err := inv.InstallSource(manual, "team-kit", preview.Digest, "", nil, admit, read)
	if err != nil {
		t.Fatal(err)
	}
	scoped := invocationctx.WithVerifiedWorkspaceID(manual, workspace)
	if _, err := inv.BeforeTool(scoped, call); err != nil {
		t.Fatalf("ativação antecipada: %v", err)
	}
	var hookKey string
	for _, c := range components {
		if c.Kind == "hook" {
			hookKey = c.Key
		}
	}
	if err := inv.DecideToolHook(manual, installed.ID, installed.Digest, hookKey, strconv.FormatUint(installed.HookGeneration, 10), workspace, "workspace", admit); err != nil {
		t.Fatal(err)
	}
	if _, err := inv.BeforeTool(scoped, call); !errors.Is(err, errHookVeto) {
		t.Fatalf("veto manual: %v", err)
	}
	if _, err := inv.BeforeTool(invocationctx.WithVerifiedWorkspaceID(manual, "other"), call); err != nil {
		t.Fatalf("concessão manual fora do workspace: %v", err)
	}

	// Uma instalação removida durante a leitura não deve apagar as opções saudáveis.
	if err := db.Where("installation_id = ?", strings.Split(req.SourceComponents[0], "/")[0]).Delete(&database.PluginRevision{}).Error; err != nil {
		t.Fatal(err)
	}
	partial, err := inv.BuilderSourceComponents(from, true)
	if err != nil || !partial.Partial || len(partial.Options) == 0 {
		t.Fatalf("catálogo parcial: %+v, %v", partial, err)
	}

	remaining := make(map[string]bool)
	for _, opt := range partial.Options {
		remaining[opt.Slug] = true
		if strings.HasPrefix(opt.Slug, strings.Split(req.SourceComponents[0], "/")[0]+"/") {
			t.Fatalf("revisão removida: %v", opt)
		}
	}
	if !remaining[req.SourceComponents[1]] {
		t.Fatalf("revisão saudável ausente: %v", remaining)
	}

}
