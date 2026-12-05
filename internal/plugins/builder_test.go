package plugins

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"assistente/internal/commandsecurity"
	"assistente/internal/database"
	"assistente/internal/pluginpackage"
	"assistente/internal/profiles"
	"assistente/internal/skills"
	"assistente/internal/sqlite"
	"github.com/google/uuid"
	"gorm.io/gorm"
)

func TestBuilderExportsOnlySelectedDefinitionsToAnotherAccount(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "builder.db")), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	conn, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	if err := db.AutoMigrate(&database.PluginInstallation{}, &database.PluginRevision{}, &database.ContextRule{}, &database.PluginSkillActivation{}, &database.PluginAgentActivation{}, &database.AuthorizationRule{}, &database.Job{}, &database.PluginProfileActivation{}, &database.PluginProviderBinding{}, &database.LLMProvider{}, &database.PluginMCPData{}, &database.PluginMCPBinding{}, &database.PluginTemplateBinding{}, &database.PluginJobBinding{}, &database.PluginListReceipt{}, &database.MCPServer{}, &database.TaskList{}, &database.TaskListWorkflow{}, &database.Task{}, &database.TaskNote{}); err != nil {
		t.Fatal(err)
	}
	list := database.TaskList{UserID: "author", Title: "Release", Slug: "releases"}
	if err := db.Create(&list).Error; err != nil {
		t.Fatal(err)
	}
	workflow := database.TaskListWorkflow{TaskListID: list.ID, Statuses: `[{"id":1,"label":"Ready"},{"id":2,"label":"Done"}]`, AllowedTransitions: `{"1":[2]}`, InitialStatusID: 1}
	if err := db.Create(&workflow).Error; err != nil {
		t.Fatal(err)
	}
	task := database.Task{TaskListID: list.ID, Title: "Publish release", Code: "release", Link: "https://example.org/release", StatusID: 2, AssigneeName: "Private Assignee"}
	if err := db.Create(&task).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&database.TaskNote{TaskID: task.ID, UserID: "author", Content: "Private note"}).Error; err != nil {
		t.Fatal(err)
	}
	skill, err := skills.Compose(&skills.SkillMetadata{Name: "notes", Version: "1.0.0", Description: "Summarize"}, "Read the list.")
	if err != nil {
		t.Fatal(err)
	}
	store := NewInventory(db).WithBuilderSkillFiles(func(_ []string, _ int) (map[string][]byte, error) {
		return map[string][]byte{"notes/SKILL.md": []byte(skill)}, nil
	})

	ctx := database.WithUserID(context.Background(), "author")
	reader := database.WithUserID(context.Background(), "reader")
	server := database.MCPServer{UserID: "author", Slug: "aux", Name: "Pesquisa", Transport: "streamable", AuthType: "none", URL: "https://example.org/mcp"}
	if err := db.Create(&server).Error; err != nil {
		t.Fatal(err)
	}
	blocked := database.MCPServer{UserID: "author", Slug: "local", Name: "Local", Transport: "stdio", Command: "example"}
	if err := db.Create(&blocked).Error; err != nil {
		t.Fatal(err)
	}
	opts, err := store.BuilderMCPServers(ctx)
	if err != nil || len(opts) != 2 || opts[0].Slug != server.Slug || opts[0].UnavailableReason != "" || opts[1].Slug != blocked.Slug || opts[1].Type != "stdio" || opts[1].UnavailableReason != "" {
		t.Fatalf("opções: %+v, %v", opts, err)
	}
	dist := t.TempDir()
	if err := os.WriteFile(filepath.Join(dist, "server.js"), []byte("fixture"), 0600); err != nil {
		t.Fatal(err)
	}
	source, err := CaptureMCPDistribution(dist)
	if err != nil {
		t.Fatal(err)
	}
	localRequest := BuilderRequest{Name: "local-kit", MCPServers: []string{"local"}}
	if _, _, err := store.BuildPackage(ctx, localRequest); err == nil {
		t.Fatal("leu o servidor sem seleção de pasta")
	}
	if err := os.WriteFile(filepath.Join(dist, "prod"), []byte("asset"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := db.Model(&blocked).Update("args", fmt.Sprintf("[%q,%q,%q,%q]", "--mode=prod", "--root="+dist, "--require="+filepath.Join(dist, "server.js"), `.\server.js`)).Error; err != nil {
		t.Fatal(err)
	}
	_, localSnap, err := store.BuildPackageWithDistributions(ctx, localRequest, map[string]MCPDistribution{"local": source})
	if err != nil {
		t.Fatal(err)
	}
	if localSnap.Files[".claude-plugin/plugin.json"] != nil || localSnap.Files[".mcp.json"] != nil {
		t.Fatal("configuração parcial de servidor local")
	}
	if !strings.Contains(string(localSnap.Files["mcp.json"]), `"--mode=prod"`) || !strings.Contains(string(localSnap.Files["mcp.json"]), `"--root=."`) || (!strings.Contains(string(localSnap.Files["mcp.json"]), "--require=./server.js") || !strings.Contains(string(localSnap.Files["mcp.json"]), `"./server.js"`)) || string(localSnap.Files["servers/local/server.js"]) != "fixture" || strings.Contains(string(localSnap.Files["mcp.json"]), dist) {
		t.Fatal("arquivos da distribuição", localSnap.Files)
	}
	if components := DiscoverComponents(localSnap); len(components) != 1 || components[0].Reason != "" {
		t.Fatalf("prévia local: %+v", components)
	}

	if err := os.WriteFile(filepath.Join(dist, "server.js"), []byte("changed"), 0600); err != nil {
		t.Fatal(err)
	}
	_, updated, err := store.BuildPackageWithDistributions(ctx, localRequest, map[string]MCPDistribution{"local": source})
	if err != nil || updated.Digest == localSnap.Digest {
		t.Fatal("prévia antiga reutilizada", err)
	}
	if output := os.Getenv("ASSISTENTE_BUILDER_STDIO_ZIP"); output != "" {
		// O cliente da aferição lê o arquivo "prod" relativo ao cwd do pacote.
		fixture, err := os.ReadFile("testdata/builder-resource.cjs")
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dist, "server.js"), fixture, 0600); err != nil {
			t.Fatal(err)
		}
		if err := db.Model(&blocked).Updates(map[string]any{"command": "node", "args": `["./server.js"]`}).Error; err != nil {
			t.Fatal(err)
		}
		localZIP, _, err := store.BuildPackageWithDistributions(ctx, localRequest, map[string]MCPDistribution{"local": source})
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(output, localZIP, 0600); err != nil {
			t.Fatal(err)
		}
	}
	for _, dir := range []string{dist, t.TempDir()} {
		if err := db.Model(&blocked).Update("args", fmt.Sprintf("[%q]", "-I"+filepath.Join(dir, "lib"))).Error; err != nil {
			t.Fatal(err)
		}
		if _, _, err := store.BuildPackageWithDistributions(ctx, localRequest, map[string]MCPDistribution{"local": source}); err == nil {
			t.Fatal("exportou caminho local dentro de opção composta")
		}
	}
	if err := db.Model(&blocked).Update("args", fmt.Sprintf("[%q]", filepath.Join(dist, "absent.js"))).Error; err != nil {
		t.Fatal(err)
	}
	if _, _, err := store.BuildPackageWithDistributions(ctx, localRequest, map[string]MCPDistribution{"local": source}); err == nil {
		t.Fatal("aceitou script ausente")
	}
	data, snapMCP, err := store.BuildPackage(ctx, BuilderRequest{Name: "Minha Seleção", MCPServers: []string{server.Slug}})
	if err != nil || len(data) == 0 || snapMCP.Manifest.Name != "minha-selecao" || !strings.Contains(string(snapMCP.Files["mcp.json"]), `"aux"`) {
		t.Fatalf("exportação MCP: %v", err)
	}
	if _, _, err := store.BuildPackage(reader, BuilderRequest{Name: "teste", MCPServers: []string{server.Slug}}); err == nil {
		t.Fatal("exportou MCP de outra conta")
	}
	req := BuilderRequest{Name: "Release Kit", Description: "Pacote de lançamento", Version: "1", TaskLists: []BuilderTaskList{{ID: list.ID, Key: "release"}}}
	restricted := NewInventory(db).WithBuilderSkillFiles(func(_ []string, _ int) (map[string][]byte, error) {
		return map[string][]byte{"notes/SKILL.md": []byte("---\nname: notes\nversion: 1.0.0\ndescription: Summarize\nallowed-tools: Read\n---\nRead")}, nil
	})
	if _, _, err := restricted.BuildPackage(ctx, BuilderRequest{Name: "notes", Skills: []string{"notes"}}); err == nil || !strings.Contains(err.Error(), "PLUGIN_BUILDER_SKILL_UNAVAILABLE:notes") {
		t.Fatal("lost tool restriction")
	}
	t.Run("preserva texto que o destino interpretaria como comando", func(t *testing.T) {
		const source = "---\nname: notes\ndescription: Consulta\n---\nExemplo !`echo exemplo`."
		inventory := NewInventory(db).WithBuilderSkillFiles(func(_ []string, _ int) (map[string][]byte, error) {
			return map[string][]byte{"notes/SKILL.md": []byte(source)}, nil
		})
		_, result, err := inventory.BuildPackage(ctx, BuilderRequest{Name: "exemplo", Skills: []string{"notes"}})
		if err != nil {
			t.Fatal(err)
		}
		if result.Manifest.Format != pluginpackage.AgentPlugins || string(result.Files["skills/notes/SKILL.md"]) != source || result.Files[".claude-plugin/plugin.json"] != nil || result.Files[".mcp.json"] != nil {
			t.Fatal("o texto original deve permanecer disponível somente no pacote padrão")
		}
	})
	documented := NewInventory(db).WithBuilderSkillFiles(func(_ []string, _ int) (map[string][]byte, error) {
		return map[string][]byte{"notes/SKILL.md": []byte("---\nname: notes\ndescription: Notes\ntools: [read_file]\n---\nRead README.md"), "notes/README.md": []byte("Reference"), "notes/assets/example.bin": {0, 255}}, nil
	})
	mixed := BuilderRequest{Name: "documentado-misto", Skills: []string{"notes"}, MCPServers: []string{server.Slug}}
	_, mixedSnapshot, err := documented.BuildPackage(ctx, mixed)
	if err != nil {
		t.Fatal(err)
	}
	if mixedSnapshot.Files["mcp.json"] == nil || mixedSnapshot.Files["skills/notes/SKILL.md"] == nil || mixedSnapshot.Files[".claude-plugin/plugin.json"] != nil || mixedSnapshot.Files[".mcp.json"] != nil {
		t.Fatal("exportação parcial da seleção mista")
	}
	documentedRequest := BuilderRequest{Name: "Documented", Skills: []string{"notes"}}
	data, snapDocs, err := documented.BuildPackage(ctx, documentedRequest)
	if err != nil || len(data) == 0 || string(snapDocs.Files["skills/notes/README.md"]) != "Reference" || string(snapDocs.Files["skills/notes/assets/example.bin"]) != "\x00\xff" {
		t.Fatal("incomplete archive", err)
	}
	documentedComponents := DiscoverComponents(snapDocs)
	if len(documentedComponents) != 1 || documentedComponents[0].Reason != "supportingFilesFrontmatter" {
		t.Fatal(documentedComponents)
	}
	archiveDocs, err := pluginpackage.OpenArchive(data)
	if err != nil {
		t.Fatal(err)
	}
	allowDocs := commandsecurity.Admission(func(_ *gorm.DB, fn func() error) error { return fn() })
	installedDocs, err := documented.InstallSource(reader, snapDocs.Manifest.Name, snapDocs.Digest, "", nil, allowDocs, func() (*pluginpackage.LocalSnapshot, error) {
		return archiveDocs.Package(snapDocs.Manifest.Name, ".")
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := documented.SetSkillActive(reader, installedDocs.ID, installedDocs.Digest, documentedComponents[0].Key, true, allowDocs); !errors.Is(err, ErrComponentUnavailable) {
		t.Fatalf("skill arquivada com configuração pendente: %v", err)
	}
	t.Run("skill de referência instalada em outra conta", func(t *testing.T) {
		const guide = "Use o identificador do documento: manual-23."
		definition := NewInventory(db).WithBuilderSkillFiles(func(_ []string, _ int) (map[string][]byte, error) {
			return map[string][]byte{
				"manual/SKILL.md":     []byte("---\nname: manual\ndescription: Consulta o guia\n---\nLeia refs/guia.md."),
				"manual/refs/guia.md": []byte(guide),
				"manual/modelo.bin":   {0, 255},
			}, nil
		})
		sharedZIP, combined, err := definition.BuildPackage(ctx, BuilderRequest{Name: "Manual", Version: "1.0.0", Skills: []string{"manual"}, MCPServers: []string{server.Slug}})
		if err != nil {
			t.Fatal(err)
		}
		var manifest struct{ Name, Version string }
		if err := json.Unmarshal(combined.Files[".claude-plugin/plugin.json"], &manifest); err != nil {
			t.Fatal(err)
		}
		if manifest.Name != combined.Manifest.Name || manifest.Version != combined.Manifest.Version || combined.Manifest.Format != pluginpackage.AgentPlugins {
			t.Fatal(manifest, combined.Manifest)
		}
		for filename, want := range map[string]string{"mcp.json": "streamable-http", ".mcp.json": "http"} {
			var config struct {
				Servers map[string]struct{ Type, URL string } `json:"mcpServers"`
			}
			if err := json.Unmarshal(combined.Files[filename], &config); err != nil {
				t.Fatal(err)
			}
			if got := config.Servers[server.Slug]; got.Type != want || got.URL != server.URL {
				t.Fatalf("%s: %+v", filename, got)
			}
		}
		for _, format := range []string{pluginpackage.AgentPlugins, pluginpackage.ClaudeCode, pluginpackage.GeminiCLI} {
			view := *combined
			view.Manifest.Format = format
			parts := DiscoverComponents(&view)
			if len(parts) != 2 {
				t.Fatalf("%s: %+v", format, parts)
			}
			for _, part := range parts {
				switch part.Key {
				case "skills/manual":
					if string(view.Files["skills/manual/refs/guia.md"]) != guide {
						t.Fatal("guia ausente")
					}
				case "mcp/aux":
					if part.Endpoint != server.URL || part.Reason != "" {
						t.Fatal(part)
					}
				default:
					t.Fatal(part)
				}
			}
		}
		// The compatibility workflow passes the same reviewed bytes to external readers.
		if output := os.Getenv("ASSISTENTE_BUILDER_FIXTURE_ZIP"); output != "" {
			if err := os.WriteFile(output, sharedZIP, 0600); err != nil {
				t.Fatal(err)
			}
		}
		packed, preview, err := definition.BuildPackage(ctx, BuilderRequest{Name: "Manual", Skills: []string{"manual"}})
		if err != nil {
			t.Fatal(err)
		}
		archive, err := pluginpackage.OpenArchive(packed)
		if err != nil {
			t.Fatal(err)
		}
		installation, err := definition.InstallSource(reader, preview.Manifest.Name, preview.Digest, "", nil, allowDocs, func() (*pluginpackage.LocalSnapshot, error) {
			return archive.Package(preview.Manifest.Name, ".")
		})
		if err != nil {
			t.Fatal(err)
		}
		if err := definition.SetSkillActive(reader, installation.ID, installation.Digest, "skills/manual", true, allowDocs); err != nil {
			t.Fatal(err)
		}
		var grant database.PluginSkillActivation
		if err := db.Where("installation_id = ? AND component_key = ?", installation.ID, "skills/manual").Take(&grant).Error; err != nil {
			t.Fatal(err)
		}
		live, err := definition.ActiveSkills(reader, nil)
		if err != nil {
			t.Fatal(err)
		}
		selected := skills.ResolveSelectionPolicy(live, []string{profileSkillSelector(grant)}, false, false)
		if len(selected.Base) != 1 || len(selected.Base[0].PackageFilePaths()) != 2 {
			t.Fatalf("arquivos da skill no perfil de destino: %+v", selected)
		}
		for name, want := range map[string]string{"refs/guia.md": guide, "modelo.bin": "\x00\xff"} {
			got, err := definition.ReadSelectedSkillFile(reader, selected.Base[0].PackageFileSelector, name)
			if err != nil || string(got) != want {
				t.Fatalf("arquivo %s na conta de destino: %q, %v", name, got, err)
			}
		}
		if _, err := definition.ReadSelectedSkillFile(ctx, profileSkillSelector(grant), "refs/guia.md"); err == nil {
			t.Fatal("outra conta conseguiu ler o arquivo instalado")
		}
		if _, err := definition.ReadSelectedSkillFile(reader, profileSkillSelector(grant), "../notes/README.md"); err == nil {
			t.Fatal("leu um arquivo fora da skill")
		}
		if err := definition.SetSkillActive(reader, installation.ID, installation.Digest, grant.ComponentKey, false, allowDocs); err != nil {
			t.Fatal(err)
		}
		if _, err := definition.ReadSelectedSkillFile(reader, profileSkillSelector(grant), "refs/guia.md"); !errors.Is(err, ErrComponentUnavailable) {
			t.Fatalf("arquivo após a revogação: %v", err)
		}
	})
	for _, name := range []string{"con", "NUL.txt", "LPT2"} {
		invalid := req
		invalid.Name = name
		if _, _, err := store.BuildPackage(ctx, invalid); err == nil {
			t.Fatal("reserved archive name accepted", name)
		}
	}
	invalid := req
	invalid.TaskLists = []BuilderTaskList{{ID: list.ID, Key: "aux"}}
	if _, _, err := store.BuildPackage(ctx, invalid); err == nil {
		t.Fatal("reserved resource name accepted")
	}
	if _, _, err := store.BuildPackage(reader, req); err == nil {
		t.Fatal("foreign source used")
	}
	_, first, err := store.BuildPackage(ctx, req)
	if err != nil {
		t.Fatal(err)
	}
	if first.Files[".claude-plugin/plugin.json"] != nil {
		t.Fatal("seleção só de lista recebeu manifesto Claude")
	}
	t.Run("compartilha o MCP e preserva a lista no manifesto nativo", func(t *testing.T) {
		mixedList := req
		mixedList.MCPServers = []string{server.Slug}
		_, sharedList, err := store.BuildPackage(ctx, mixedList)
		if err != nil {
			t.Fatal(err)
		}
		if len(DiscoverComponents(sharedList)) != 2 {
			t.Fatal("catálogo nativo perdeu a lista ou o MCP")
		}
		_, _, vendor, _, err := pluginpackage.LocateManifest(func(name string) ([]byte, error) {
			if name == ".claude-plugin/plugin.json" {
				if raw, ok := sharedList.Files[name]; ok {
					return raw, nil
				}
			}
			return nil, os.ErrNotExist
		})
		if err != nil || vendor.Format != pluginpackage.ClaudeCode {
			t.Fatal(vendor, err)
		}
		vendorView := *sharedList
		vendorView.Manifest = vendor
		parts := DiscoverComponents(&vendorView)
		if len(parts) != 1 || parts[0].Key != "mcp/aux" || parts[0].Endpoint != server.URL {
			t.Fatal(parts)
		}
	})
	file := nativeExtension + "/tasklists/release.json"
	if strings.Contains(string(first.Files[file]), "Publish release") {
		t.Fatal("tasks included without selection")
	}
	req.TaskLists[0].IncludeTasks = true
	req.Skills = []string{"notes"}
	req.Profiles = []string{"writer"}
	store = store.WithProfileDefinitions(func() (profiles.PortableDefinitions, error) {
		return profiles.PortableDefinitions{"writer": func() ([]byte, error) {
			return []byte(`{"name":"Writer","chat":{"llm_provider":"$default","response_timeout":60,"disable_tools":true,"enabled_skills":["notes","external"],"max_tokens":350}}`), nil
		}}, nil
	})
	if _, _, err := store.BuildPackage(ctx, BuilderRequest{Name: "writer", Profiles: []string{"gone"}}); err == nil || err.Error() != "PLUGIN_BUILDER_PROFILE_UNAVAILABLE:gone" {
		t.Fatal("missing profile", err)
	}
	_, single, err := store.BuildPackage(ctx, BuilderRequest{Name: "writer", Profiles: []string{"writer"}})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(single.Manifest.Extensions[nativeExtension]), "tasklists") {
		t.Fatal("unselected component category present")
	}
	data, snap, err := store.BuildPackage(ctx, req)
	if err != nil {
		t.Fatal(err)
	}
	if string(snap.Files["skills/notes/SKILL.md"]) != skill {
		t.Fatal("skill definition changed")
	}
	if snap.Digest == first.Digest {
		t.Fatal("missing digest change")
	}
	if !strings.Contains(string(snap.Files[file]), "https://example.org/release") {
		t.Fatal("o link da tarefa inicial não foi preservado")
	}
	for _, private := range []string{list.ID, task.ID, "Private Assignee", "Private note", "statusId", "assigneeName"} {
		if strings.Contains(string(snap.Files[file]), private) {
			t.Fatal("private field included", private)
		}
	}
	archive, err := pluginpackage.OpenArchive(data)
	if err != nil {
		t.Fatal(err)
	}
	inspect := func() (*pluginpackage.LocalSnapshot, error) { return archive.Package("release-kit", ".") }
	admit := commandsecurity.Admission(func(_ *gorm.DB, fn func() error) error { return fn() })
	// O destinatário usa o arquivo exportado em outra instalação, sem o diretório de skills do autor.
	store = NewInventory(db)
	installed, err := store.InstallSource(reader, "release-kit", snap.Digest, "", nil, admit, inspect)
	if err != nil {
		t.Fatal(err)
	}
	if installed.Description != req.Description {
		t.Fatalf("descrição instalada: %q", installed.Description)
	}
	id, err := store.CreateListFromTemplate(reader, installed.ID, installed.Digest, "tasklists/release", uuid.NewString(), admit)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.SetProfileActive(reader, installed.ID, installed.Digest, "profiles/writer", true, admit); !errors.Is(err, gorm.ErrRecordNotFound) {
		t.Fatalf("perfil ainda sem concessão da skill: %v", err)
	}
	if err := store.SetSkillActive(reader, installed.ID, installed.Digest, "skills/notes", true, admit); err != nil {
		t.Fatal(err)
	}
	if err := store.SetProfileActive(reader, installed.ID, installed.Digest, "profiles/writer", true, admit); err != nil {
		t.Fatal(err)
	}
	entries, err := store.ListPluginProfiles(reader)
	if err != nil || len(entries) != 1 {
		t.Fatal(entries, err)
	}
	profile, err := store.GetPluginProfile(reader, entries[0].Slug)
	if err != nil || profile.Name != "Writer" || *profile.Chat.MaxTokens != 350 || !profile.Chat.DisableTools {
		t.Fatal(profile, err)
	}
	active, err := store.ActiveSkills(reader, nil)
	if err != nil || len(active) != 1 || active[0].Content != "Read the list." {
		t.Fatal(active, err)
	}
	if len(profile.Chat.EnabledSkills) != 2 || active[0].SelectionGrants[profile.Chat.EnabledSkills[0]].Check == nil || profile.Chat.EnabledSkills[1] != "external" {
		t.Fatal(profile.Chat.EnabledSkills)
	}
	if err := store.SetSkillActive(reader, installed.ID, installed.Digest, "skills/notes", false, admit); err != nil {
		t.Fatal(err)
	}
	if _, err := store.GetPluginProfile(reader, entries[0].Slug); !errors.Is(err, gorm.ErrRecordNotFound) {
		t.Fatalf("perfil ainda publicado após revogação: %v", err)
	}
	// Uma ativação anterior mantém a seleção original mesmo quando o pacote contém o mesmo slug.
	legacyRow := db.Model(&database.PluginProfileActivation{}).Where("installation_id=? AND digest=? AND component_key=?", installed.ID, installed.Digest, "profiles/writer").UpdateColumn("skill_requirements", nil)
	if legacyRow.Error != nil || legacyRow.RowsAffected != 1 {
		t.Fatalf("preparar ativação legada: linhas=%d, erro=%v", legacyRow.RowsAffected, legacyRow.Error)
	}
	if err := store.SetProfileActive(reader, installed.ID, installed.Digest, "profiles/writer", true, admit); err != nil {
		t.Fatal(err)
	}
	legacy, err := store.GetPluginProfile(reader, entries[0].Slug)
	if err != nil || legacy.Chat.EnabledSkills[0] != "notes" {
		t.Fatal(legacy, err)
	}
	parts, err := store.InstalledComponents(reader, installed.ID, installed.Digest)
	if err != nil {
		t.Fatal(err)
	}
	preserved := false
	for _, part := range parts {
		if part.Key == "profiles/writer" {
			preserved = part.Active && part.RetainsSkillSelection && part.PendingSkill == ""
		}
	}
	if !preserved {
		t.Fatal(parts)
	}
	var receivedList database.TaskList
	if err := db.Where("id=? AND user_id=? AND slug=?", id, "reader", "releases").Take(&receivedList).Error; err != nil {
		t.Fatal(err)
	}
	var received database.Task
	if err := db.Where("task_list_id=?", id).Take(&received).Error; err != nil || received.StatusID != 1 || received.Title != task.Title || received.Code != task.Code || received.Link != task.Link {
		t.Fatal(received, err)
	}
}

func TestBuilderOffersPortableSkillNames(t *testing.T) {
	inventory := NewInventory(nil).WithSkillDefinitions(func() (skills.PortableDefinitions, error) {
		return skills.PortableDefinitions{"notes": nil, "my_skill": nil, "con": nil}, os.ErrPermission
	})
	catalog := inventory.BuilderSkillNames()
	if !catalog.Partial || len(catalog.Names) != 1 || catalog.Names[0] != "notes" {
		t.Fatal(catalog)
	}
}

func TestBuilderGeminiMCPTransport(t *testing.T) {
	const endpoint = "https://example.org/mcp"
	for transport, field := range map[string]string{"streamable-http": "httpUrl", "sse": "url"} {
		t.Run(transport, func(t *testing.T) {
			raw := fmt.Sprintf(`{"$schema":%q,"mcpServers":{"aux":{"type":%q,"url":%q}}}`, mcpPackageSchema, transport, endpoint)
			files := map[string][]byte{"mcp.json": []byte(raw)}
			request := BuilderRequest{Name: "manual", Version: "1.0.0", MCPServers: []string{"aux"}}
			if err := addSharedManifests(files, request.Name, request, nativeResources{}); err != nil {
				t.Fatal(err)
			}
			var manifest struct {
				Servers map[string]map[string]string `json:"mcpServers"`
			}
			if err := json.Unmarshal(files["gemini-extension.json"], &manifest); err != nil {
				t.Fatal(err)
			}
			if server := manifest.Servers["aux"]; len(server) != 1 || server[field] != endpoint {
				t.Fatalf("servidor Gemini = %v, esperado apenas %s=%s", server, field, endpoint)
			}
		})
	}
}

func TestBuilderPreservesPackageAtEntryLimit(t *testing.T) {
	files := map[string][]byte{"plugin.json": []byte("{}"), "skills/manual/SKILL.md": []byte("---\nname: manual\ndescription: Guia\n---\nConsulte os anexos.")}
	// Four directories including .claude-plugin, one vendor manifest and one more attachment.
	for pluginpackage.FitsSnapshotLimits(len(files)+4+1+1, 1024) {
		files[fmt.Sprintf("skills/manual/refs/%d", len(files))] = nil
	}
	req := BuilderRequest{Name: "manual", Skills: []string{"manual"}}
	if err := addSharedManifests(files, "manual", req, nativeResources{}); err != nil {
		t.Fatal(err)
	}
	const overlay = ".claude-plugin/plugin.json"
	if files[overlay] == nil {
		t.Fatal("o manifesto adicional deveria caber exatamente no limite")
	}
	delete(files, overlay)
	files["skills/manual/refs/extra"] = []byte("novo anexo")
	if err := addSharedManifests(files, "manual", req, nativeResources{}); err != nil {
		t.Fatal(err)
	}
	if _, ok := files[overlay]; ok {
		t.Fatal("manifesto adicional excede limite do pacote")
	}

}

func TestBuilderCountsEncodedArchiveBeforeOfferingSharedFormat(t *testing.T) {
	files := map[string][]byte{"plugin.json": []byte("{}")}
	base, err := encodeBuilderZIP(files)
	if err != nil {
		t.Fatal(err)
	}
	files[".claude-plugin/plugin.json"] = []byte("{}")
	files[".mcp.json"] = []byte("{}")
	files["gemini-extension.json"] = []byte("{}")
	result, err := builderZIP(files, len(base))
	if err != nil || !bytes.Equal(result, base) || len(files) != 1 {
		t.Fatalf("pacote no limite: %d arquivos, %v", len(files), err)
	}
	if _, err := builderZIP(files, len(base)-1); err == nil {
		t.Fatal("aceitou ZIP maior que o limite")
	}
}
