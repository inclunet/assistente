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
	// A native link uses the same snapshot reader after checking the current
	// native tree. An existing reference cannot read through a changed link.
	activate(false)
	nativeRoot := filepath.Join(root, ".assistente", "skills")
	for name, contents := range map[string][]byte{
		"manual/SKILL.md":     snapshot.Files["skills/manual/SKILL.md"],
		"manual/refs/guia.md": snapshot.Files["skills/manual/refs/guia.md"],
		"base/SKILL.md":       []byte("---\nname: base\ndescription: Base\n---\nBase."),
	} {
		path := filepath.Join(nativeRoot, name)
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, contents, 0600); err != nil {
			t.Fatal(err)
		}
	}
	linked := store.WithLocalSkillReview(a.skillMgr.WithLinkableDefinitions)
	a.skillMgr = skills.NewManagerWithInstalledSkills(linked.ActiveSkills)
	items, err := linked.InstalledComponents(ctx, installed.ID, installed.Digest)
	if err != nil || len(items) != 1 || items[0].Reason != "nativeSkillAvailable" {
		t.Fatal(items, err)
	}
	if err := linked.ReuseSkill(ctx, installed.ID, installed.Digest, items[0].Key, items[0].SkillReuseToken, admit); err != nil {
		t.Fatal(err)
	}
	all, err := skills.ListForContext(ctx, a.skillMgr)
	if err != nil {
		t.Fatal(err)
	}
	var selector string
	for _, skill := range all {
		if skill.Slug == "manual" {
			for key := range skill.SelectionGrants {
				selector = key
			}
		}
	}
	if selector == "" {
		t.Fatal("native link missing")
	}
	profile.Name = "Manual local vinculado"
	profile.Chat.DisableSkills = false
	profile.Chat.EnabledSkills = []string{"base", selector}
	linkProfile, err := a.profileManager.Create(profile)
	if err != nil {
		t.Fatal(err)
	}
	loaded, err = skillloader.New(a.skillMgr, a.profileManager).Execute(withProfile(linkProfile), json.RawMessage(`{"skill":"manual"}`))
	reference = skills.PackageFilePrefix + selector + "/refs%2Fguia.md"
	if err != nil || loaded.IsError || !strings.Contains(loaded.Content, reference) {
		t.Fatal(loaded, err)
	}
	args, err = json.Marshal(map[string]any{"path": reference, "raw": true})
	if err != nil {
		t.Fatal(err)
	}
	check(linkProfile, true)
	if err := os.WriteFile(filepath.Join(nativeRoot, "manual", "refs", "guia.md"), []byte("alterado"), 0600); err != nil {
		t.Fatal(err)
	}
	check(linkProfile, false)

}
