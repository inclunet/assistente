package plugin

import (
	"assistente/internal/commandsecurity"
	"assistente/internal/database"
	"assistente/internal/plugins"
	"assistente/internal/testutil/dbfixture"
	"context"
	"encoding/json"
	"gorm.io/gorm"
	"strings"
	"testing"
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
	preview := map[string]any{"action": "preview", "id": current.ID, "revision": current.Revision}
	if body, err := call(ctx, preview); err != nil || !strings.Contains(body, "skills/docs/SKILL.md") {
		t.Fatal(body, err)
	}
	if body, err := call(database.WithUserID(t.Context(), "other"), preview); err == nil || body != "" {
		t.Fatal(body, err)
	}
}
