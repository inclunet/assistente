package plugin

import (
	"assistente/internal/commandsecurity"
	"assistente/internal/contextrules"
	"assistente/internal/database"
	"assistente/internal/pluginpackage"
	"assistente/internal/plugins"
	"assistente/internal/testutil/dbfixture"
	"assistente/internal/tools"
	"assistente/internal/tools/invocationctx"
	"context"
	"encoding/json"
	"errors"
	"gorm.io/gorm"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

func TestChatAndBuilderShareProjectRevisions(t *testing.T) {
	dbfixture.Open(t)
	i := plugins.NewInventory(database.DB()).WithBuilderSkillFiles(func([]string, int) (map[string][]byte, error) {
		return map[string][]byte{"docs/SKILL.md": []byte("---\nname: docs\ndescription: Help\n---\nRead notes.")}, nil
	})
	capture := func(context.Context) (commandsecurity.Admission, error) {
		return func(_ *gorm.DB, fn func() error) error { return fn() }, nil
	}
	tool := NewBuilder(func() *plugins.Inventory { return i }, capture)
	// An author can select this agent without sending its local installation path to the model.
	row := database.PluginInstallation{Name: "pack", Origin: "/private/package-location", Digest: "origin-digest", UserID: "author"}
	if err := database.DB().Create(&row).Error; err != nil {
		t.Fatal(err)
	}
	files, err := json.Marshal(map[string][]byte{".claude-plugin/plugin.json": []byte(`{"name":"pack"}`), "agents/review.md": []byte("---\nname: review\ndescription: Review\n---\nInspect changes.")})
	if err != nil {
		t.Fatal(err)
	}
	if err := database.DB().Create(&database.PluginRevision{InstallationID: row.ID, Digest: row.Digest, Files: files}).Error; err != nil {
		t.Fatal(err)
	}
	ctx := database.WithUserID(t.Context(), "author")
	call := func(ctx context.Context, q map[string]any) (string, error) {
		t.Helper()
		raw, err := json.Marshal(q)
		if err != nil {
			t.Fatal(err)
		}
		out, err := tool.Execute(ctx, raw)
		if out.IsError {
			t.Fatal(out)
		}
		return out.Content, err
	}
	catalog, err := call(ctx, map[string]any{"action": "resources", "kind": "sourceComponents"})
	if err != nil || !strings.Contains(catalog, row.Name+" · "+row.Digest+" · agents/review.md") || strings.Contains(catalog, row.Origin) {
		t.Fatal(catalog, err)
	}
	body, err := call(ctx, map[string]any{"action": "create", "selection": map[string]any{"name": "pack", "skills": []string{"docs"}}})
	if err != nil {
		t.Fatal(err)
	}
	var original plugins.BuilderProject
	if err := json.Unmarshal([]byte(body), &original); err != nil {
		t.Fatal(err)
	}
	update := map[string]any{"action": "update", "id": original.ID, "revision": original.Revision, "selection": map[string]any{"description": "Updated"}}
	if _, err := call(ctx, update); err != nil {
		t.Fatal(err)
	}
	current, err := i.Project(ctx, original.ID)
	if err != nil || current.Selection.Description != "Updated" || len(current.Selection.Skills) != 1 {
		t.Fatal(current, err)
	}
	if _, err := call(ctx, update); err == nil {
		t.Fatal("aceitou edição obsoleta")
	}
	// Replacing tasklists must also clear optional fields of the prior elements.
	current.Selection.TaskLists = []plugins.BuilderTaskList{{ID: "a", Key: "a", IncludeTasks: true}}
	admit, _ := capture(ctx)
	withTasks, err := i.SaveProject(ctx, current, admit)
	if err != nil {
		t.Fatal(err)
	}
	_, err = call(ctx, map[string]any{"action": "update", "id": current.ID, "revision": withTasks.Revision, "selection": map[string]any{"tasklists": []any{map[string]any{"id": "b", "key": "b"}}}})
	if err != nil {
		t.Fatal(err)
	}
	current, err = i.Project(ctx, current.ID)
	if err != nil || len(current.Selection.TaskLists) != 1 || current.Selection.TaskLists[0].IncludeTasks {
		t.Fatal(current, err)
	}
	current.Selection.TaskLists = nil
	current, err = i.SaveProject(ctx, current, admit)
	if err != nil {
		t.Fatal(err)
	}
	preview := map[string]any{"action": "preview", "id": current.ID, "revision": current.Revision}
	if body, err := call(ctx, preview); err != nil || !strings.Contains(body, "skills/docs/SKILL.md") {
		t.Fatal(body, err)
	}
	if body, err := call(database.WithUserID(t.Context(), "other"), preview); err == nil || body != "" {
		t.Fatal(body, err)
	}
	body, err = call(ctx, preview)
	if err != nil {
		t.Fatal(err)
	}
	var reviewed struct{ Digest string }
	if err := json.Unmarshal([]byte(body), &reviewed); err != nil {
		t.Fatal(err)
	}
	export := map[string]any{"action": "export", "id": current.ID, "revision": current.Revision}
	if body, err := call(ctx, export); err != nil || !strings.Contains(body, "assistente://plugin-builder/export/"+current.ID) {
		t.Fatal(body, err)
	}
	export["digest"] = "obsolete"
	if _, err := call(ctx, export); !errors.Is(err, plugins.ErrPackageChanged) {
		t.Fatal(err)
	}
	folder := t.TempDir()
	export["destination"] = "kit.zip"
	export["digest"] = reviewed.Digest
	if body, err := call(invocationctx.WithWorkspace(ctx, folder), export); err != nil || !strings.Contains(body, "kit.zip") {
		t.Fatal(body, err)
	}
	data, err := os.ReadFile(filepath.Join(folder, "kit.zip"))
	if err != nil {
		t.Fatal(err)
	}
	archive, err := pluginpackage.OpenArchive(data)
	if err != nil {
		t.Fatal(err)
	}
	snap, err := archive.Package("kit", ".")
	if err != nil || snap.Digest != reviewed.Digest {
		t.Fatal(snap, err)
	}
	synctest.Test(t, func(t *testing.T) {
		var published bool
		b := NewBuilder(func() *plugins.Inventory { return i }, func(ctx context.Context) (commandsecurity.Admission, error) {
			return func(tx *gorm.DB, fn func() error) error {
				err := fn()
				if tx != nil && err == nil {
					published = true
					<-ctx.Done()
				}
				return err
			}, nil
		})
		reg := tools.NewRegistry()
		reg.MustRegister(b)
		cfg := tools.DefaultExecutorConfig()
		cfg.ToolTimeout = time.Minute
		input, err := json.Marshal(export)
		if err != nil {
			t.Fatal(err)
		}
		got := tools.NewExecutor(reg, cfg).ExecuteOne(invocationctx.WithWorkspace(ctx, folder), tools.ToolCall{ID: "zip", Function: tools.FunctionCall{Name: "plugin_builder", Arguments: string(input)}})
		synctest.Wait()
		if !published || got.Retryable || !got.RetryabilityKnown && got.Result.IsError {
			t.Fatal(published, got)
		}
	})

}

func TestBuilderUsesConversationWorkspaceForRules(t *testing.T) {
	dbfixture.Open(t)
	db := database.DB()
	owner := database.WithUserID(t.Context(), "author")
	desktop, conversation := t.TempDir(), t.TempDir()
	i := plugins.NewInventory(db).WithBuilderProjectDirectory(func() string { return desktop })
	allow := func(_ *gorm.DB, fn func() error) error { return fn() }
	tool := NewBuilder(func() *plugins.Inventory { return i }, func(context.Context) (commandsecurity.Admission, error) { return allow, nil })
	rule := func(dir, name string) database.ContextRule {
		t.Helper()
		r := database.ContextRule{UserID: "author", Origin: contextrules.Project, Source: dir, Name: name, Patterns: []string{"**/*.md"}, Instructions: "Read notes."}
		if err := db.Create(&r).Error; err != nil {
			t.Fatal(err)
		}
		return r
	}
	a, b := rule(desktop, "Desktop"), rule(conversation, "Conversation")
	project, err := i.SaveProject(owner, plugins.BuilderProject{Selection: plugins.BuilderRequest{Name: "kit", ContextRules: map[string]string{b.ID: b.Name}}}, allow)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		dir       string
		permitted bool
	}{{conversation, true}, {"", false}} {
		ctx := invocationctx.WithWorkspace(owner, tc.dir)
		listing, err := tool.Execute(ctx, []byte(`{"action":"resources","kind":"contextRules"}`))
		if err != nil || listing.IsError || strings.Contains(listing.Content, a.ID) || strings.Contains(listing.Content, b.ID) != tc.permitted {
			t.Fatal(listing, err)
		}
		raw, err := json.Marshal(map[string]any{"action": "preview", "id": project.ID, "revision": project.Revision})
		if err != nil {
			t.Fatal(err)
		}
		out, err := tool.Execute(ctx, raw)
		if tc.permitted {
			if err != nil || out.IsError || !strings.Contains(out.Content, "rules/conversation.mdc") {
				t.Fatal(out, err)
			}
		} else if err == nil && !out.IsError {
			t.Fatal("exportou regra fora do projeto", out)
		}
	}
}

func TestBuilderReturnsReceiptWhenAccessEndsAfterCommit(t *testing.T) {
	dbfixture.Open(t)
	i := plugins.NewInventory(database.DB())
	ctx := database.WithUserID(t.Context(), "author")
	revoked := false
	tool := NewBuilder(func() *plugins.Inventory { return i }, func(context.Context) (commandsecurity.Admission, error) {
		return func(tx *gorm.DB, commit func() error) error {
			if revoked {
				return context.Canceled
			}
			err := commit()
			if tx != nil && err == nil {
				revoked = true
			}
			return err
		}, nil
	})
	out, err := tool.Execute(ctx, []byte(`{"action":"create","selection":{"name":"private-draft"}}`))
	if err != nil || out.IsError {
		t.Fatal(out, err)
	}
	var receipt plugins.BuilderProject
	if err := json.Unmarshal([]byte(out.Content), &receipt); err != nil || receipt.ID == "" || receipt.Revision != 1 || strings.Contains(out.Content, "selection") {
		t.Fatal(out, err)
	}
	projects, err := i.Projects(ctx)
	if err != nil || len(projects) != 1 || projects[0].ID != receipt.ID || projects[0].Revision != receipt.Revision || projects[0].Selection.Name != "private-draft" {
		t.Fatal(projects, err)
	}
}

func TestChatBuilderShowsMCPDistributionRequirement(t *testing.T) {
	dbfixture.Open(t)
	db := database.DB()
	account := database.User{UUIDModel: database.UUIDModel{ID: "author"}, Username: "author"}
	if err := db.Create(&account).Error; err != nil {
		t.Fatal(err)
	}
	const privateProgram = "/private/package-location/server"
	servers := []database.MCPServer{
		{UserID: account.ID, Slug: "local", Name: "Local", Transport: "stdio", Command: privateProgram},
		{UserID: account.ID, Slug: "remote", Name: "Remote", Transport: "streamable", URL: "https://example.org/mcp"},
		{UserID: account.ID, Slug: "env", Name: "Env", Transport: "stdio", Command: privateProgram, Env: `{"PRIVATE":"value"}`},
	}
	if err := db.Create(&servers).Error; err != nil {
		t.Fatal(err)
	}
	i := plugins.NewInventory(db)
	ctx := database.WithUserID(t.Context(), account.ID)
	allow := func(_ *gorm.DB, fn func() error) error { return fn() }
	b := NewBuilder(func() *plugins.Inventory { return i }, func(context.Context) (commandsecurity.Admission, error) { return allow, nil })
	list, err := b.Execute(ctx, []byte(`{"action":"resources","kind":"mcpServers"}`))
	if err != nil || list.IsError || strings.Contains(list.Content, privateProgram) {
		t.Fatal(list, err)
	}
	var options []plugins.BuilderOption
	if err := json.Unmarshal([]byte(list.Content), &options); err != nil {
		t.Fatal(err)
	}
	want := map[string]string{"local": "selectDistributionInBuilder", "remote": "", "env": "environment"}
	for _, option := range options {
		reason, ok := want[option.Slug]
		if !ok || option.UnavailableReason != reason {
			t.Fatalf("%s: motivo %q, esperado %q", option.Slug, option.UnavailableReason, reason)
		}
		delete(want, option.Slug)
	}
	if len(want) != 0 {
		t.Fatalf("opções ausentes: %v", want)
	}
	project, err := i.SaveProject(ctx, plugins.BuilderProject{Selection: plugins.BuilderRequest{Name: "kit", MCPServers: []string{"local"}}}, allow)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(builderArgs{Action: "preview", ID: project.ID, Revision: project.Revision})
	if err != nil {
		t.Fatal(err)
	}
	out, err := b.Execute(ctx, raw)
	if err != nil || !out.IsError || !strings.Contains(out.Content, "pasta de distribuição") || !strings.Contains(out.Content, "editor do Builder") || strings.Contains(out.Content, privateProgram) {
		t.Fatal(out, err)
	}
}
