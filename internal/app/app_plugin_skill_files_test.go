package app

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"assistente/internal/configdir"
	"assistente/internal/database"
	"assistente/internal/pluginpackage"
	"assistente/internal/plugins"
	"assistente/internal/profiles"
	"assistente/internal/skills"
	"assistente/internal/tools/filesystem"
	"assistente/internal/tools/invocationctx"
	"assistente/internal/tools/skillloader"
	"gorm.io/gorm"
)

func TestReadFileFromLoadedPluginSkill(t *testing.T) {
	root := t.TempDir()
	t.Setenv("HOME", root)
	t.Setenv("USERPROFILE", root)
	t.Chdir(root)
	configdir.ResetForTests()
	t.Cleanup(configdir.ResetForTests)
	db := setupAuthAppTestDB(t)
	ctx := database.WithUserID(context.Background(), "reader")
	dir := filepath.Join(root, "package")
	if err := os.MkdirAll(filepath.Join(dir, "skills", "manual", "refs"), 0700); err != nil {
		t.Fatal(err)
	}
	for path, content := range map[string]string{
		"plugin.json":                `{"name":"manual","$schema":"` + pluginpackage.ManifestSchema + `"}`,
		"skills/manual/SKILL.md":     "---\nname: manual\ndescription: Use o guia\n---\nLeia o guia.",
		"skills/manual/refs/guia.md": "manual-23",
	} {
		if err := os.WriteFile(filepath.Join(dir, path), []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
	}
	snapshot, err := pluginpackage.InspectLocal(dir)
	if err != nil {
		t.Fatal(err)
	}
	store := plugins.NewInventory(db)
	installed, err := store.InstallLocal(ctx, snapshot.Origin, snapshot.Digest, "")
	if err != nil {
		t.Fatal(err)
	}
	admit := func(_ *gorm.DB, commit func() error) error { return commit() }
	activate := func(active bool) {
		t.Helper()
		if err := store.SetSkillActive(ctx, installed.ID, installed.Digest, "skills/manual", active, admit); err != nil {
			t.Fatal(err)
		}
	}
	activate(true)
	a := &App{profileManager: profiles.NewManager(), skillMgr: skills.NewManagerWithInstalledSkills(store.ActiveSkills)}
	if err := a.profileManager.EnsureDefaults(); err != nil {
		t.Fatal(err)
	}
	catalog, err := store.ActiveSkills(ctx, nil)
	if err != nil || len(catalog) != 1 {
		t.Fatalf("catálogo: %v, %v", catalog, err)
	}
	profile := profiles.DefaultProfile()
	profile.Name = "Leitor de manual"
	profile.Chat.DisableSkills = false
	profile.Chat.DisableOnDemandSkills = false
	profile.Chat.EnabledSkills = nil
	profileSlug, err := a.profileManager.Create(profile)
	if err != nil {
		t.Fatal(err)
	}
	withProfile := func(slug string) context.Context {
		return invocationctx.With(ctx, invocationctx.InvocationContext{ProfileSlug: slug})
	}
	args, err := json.Marshal(map[string]string{"skill": catalog[0].Slug})
	if err != nil {
		t.Fatal(err)
	}
	loaded, err := skillloader.New(a.skillMgr, a.profileManager).Execute(withProfile(profileSlug), args)
	if err != nil || loaded.IsError {
		t.Fatalf("load_skill: %+v, %v", loaded, err)
	}
	var reference string
	for _, field := range strings.Fields(loaded.Content) {
		if strings.HasPrefix(field, skills.PackageFilePrefix) {
			reference = field
			break
		}
	}
	if reference == "" {
		t.Fatalf("referência ausente: %s", loaded.Content)
	}
	args, err = json.Marshal(map[string]any{"path": reference, "raw": true})
	if err != nil {
		t.Fatal(err)
	}
	read := filesystem.NewReadFile(root).WithPackageFiles(a.readSelectedSkillFile)
	check := func(slug string, allowed bool) {
		t.Helper()
		result, err := read.Execute(withProfile(slug), args)
		if err != nil || result.IsError == allowed || allowed && result.Content != "manual-23" {
			t.Fatalf("read_file: %+v, %v", result, err)
		}
	}
	check(profileSlug, true)
	profile.Name = "Sem manual"
	profile.Chat.DisableSkills = true
	disabled, err := a.profileManager.Create(profile)
	if err != nil {
		t.Fatal(err)
	}
	check(disabled, false)
	activate(false)
	check(profileSlug, false)
	activate(true)
	check(profileSlug, false)
}
