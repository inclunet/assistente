package wailsapi

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"assistente/internal/commandsecurity"
	"assistente/internal/core/ports"
	"assistente/internal/database"
	"assistente/internal/pluginpackage"
	"assistente/internal/plugins"
	"assistente/internal/skills"
	"assistente/internal/sqlite"
	"gorm.io/gorm"
)

func TestBuilderSaveRechecksRevisionAndSessionBeforePublishing(t *testing.T) {
	dir := t.TempDir()
	db, err := gorm.Open(sqlite.Open(filepath.Join(dir, "builder.db")), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	conn, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	if err := db.AutoMigrate(&database.TaskList{}, &database.TaskListWorkflow{}, &database.PluginProject{}); err != nil {
		t.Fatal(err)
	}
	list := database.TaskList{UserID: "author", Title: "Release"}
	if err := db.Create(&list).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&database.TaskListWorkflow{TaskListID: list.ID, Statuses: `[{"id":1,"label":"New"}]`, AllowedTransitions: `{}`, InitialStatusID: 1}).Error; err != nil {
		t.Fatal(err)
	}
	ctx := database.WithUserID(context.Background(), "author")
	valid := true
	api := NewPlugins()
	AttachPlugins(api, stubSession{ctx: ctx}, plugins.NewInventory(db).WithBuilderSkillFiles(func([]string, int) (map[string][]byte, error) {
		return map[string][]byte{"notes/SKILL.md": []byte("---\nname: notes\ndescription: Notes\n---\nRead."), "notes/model.bin": {0, 255}, "notes/data.pb": {8, 1}}, nil
	}), func() (string, error) { return "", nil }, func(context.Context) (commandsecurity.Admission, error) {
		return func(_ *gorm.DB, fn func() error) error {
			if !valid {
				return errors.New("session changed")
			}
			return fn()
		}, nil
	}, nil)
	asset, err := api.PreviewBuilder(plugins.BuilderRequest{Name: "assets", Skills: []string{"notes"}})
	if err != nil || !slices.Contains(asset.Files, "skills/notes/model.bin") {
		t.Fatal(asset, err)
	}
	for _, file := range []string{"skills/notes/model.bin", "skills/notes/data.pb"} {
		if _, present := asset.Contents[file]; present {
			t.Fatalf("%s encoded as preview text", file)
		}
	}
	req := plugins.BuilderRequest{Name: "release", TaskLists: []plugins.BuilderTaskList{{ID: list.ID, Key: "plan"}}}
	first, err := api.PreviewBuilder(req)
	if err != nil || len(first.Contents) != 2 {
		t.Fatal(first, err)
	}
	if err := db.Model(&list).Update("title", "Launch").Error; err != nil {
		t.Fatal(err)
	}
	AttachPluginDialogs(api, nil, func(ports.SaveFileOptions) (string, error) { t.Fatal("stale preview opened picker"); return "", nil })
	if _, err := api.SaveBuilder(plugins.BuilderProject{Selection: req}, first.Digest); !errors.Is(err, plugins.ErrPackageChanged) {
		t.Fatal(err)
	}
	current, err := api.PreviewBuilder(req)
	if err != nil {
		t.Fatal(err)
	}
	AttachPluginDialogs(api, nil, func(ports.SaveFileOptions) (string, error) { return "", nil })
	if saved, err := api.SaveBuilder(plugins.BuilderProject{Selection: req}, current.Digest); err != nil || saved {
		t.Fatal(saved, err)
	}
	AttachPluginDialogs(api, nil, func(ports.SaveFileOptions) (string, error) { return filepath.Join(dir, "absent", "output.zip"), nil })
	if saved, err := api.SaveBuilder(plugins.BuilderProject{Selection: req}, current.Digest); saved || !errors.Is(err, errBuilderDestination) {
		t.Fatal(saved, err)
	}
	target := filepath.Join(dir, "review.zip")
	if err := os.WriteFile(target, []byte("previous"), 0600); err != nil {
		t.Fatal(err)
	}
	AttachPluginDialogs(api, nil, func(ports.SaveFileOptions) (string, error) { valid = false; return target, nil })
	if saved, err := api.SaveBuilder(plugins.BuilderProject{Selection: req}, current.Digest); err == nil || saved {
		t.Fatal(saved, err)
	}
	data, err := os.ReadFile(target)
	if err != nil || string(data) != "previous" {
		t.Fatal("changed destination", err)
	}
	valid = true
	AttachPluginDialogs(api, nil, func(ports.SaveFileOptions) (string, error) {
		return target, db.Model(&list).Update("title", "Changed in picker").Error
	})
	if saved, err := api.SaveBuilder(plugins.BuilderProject{Selection: req}, current.Digest); saved || !errors.Is(err, plugins.ErrPackageChanged) {
		t.Fatal(saved, err)
	}
	if data, err := os.ReadFile(target); err != nil || string(data) != "previous" {
		t.Fatal("a origem mudou durante o seletor", err)
	}
	if err := db.Model(&list).Update("title", "Launch").Error; err != nil {
		t.Fatal(err)
	}
	AttachPluginDialogs(api, nil, func(ports.SaveFileOptions) (string, error) { return target, nil })
	if saved, err := api.SaveBuilder(plugins.BuilderProject{Selection: req}, current.Digest); err != nil || !saved {
		t.Fatal(saved, err)
	}
	data, err = os.ReadFile(target)
	if err != nil {
		t.Fatal(err)
	}
	archive, err := pluginpackage.OpenArchive(data)
	if err != nil {
		t.Fatal(err)
	}
	snap, err := archive.Package("review", ".")
	if err != nil || snap.Digest != current.Digest {
		t.Fatal(snap, err)
	}
	if saved, err := api.SaveBuilderLink("missing", 1, current.Digest); saved || !errors.Is(err, plugins.ErrBuilderProjectChanged) {
		t.Fatal(saved, err)
	}
	inventory := plugins.NewInventory(db)
	admit := func(_ *gorm.DB, fn func() error) error { return fn() }
	project, err := inventory.SaveProject(ctx, plugins.BuilderProject{Selection: req}, admit)
	if err != nil {
		t.Fatal(err)
	}
	cancelCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	cancelAfterPublish := func(tx *gorm.DB, fn func() error) error {
		err := fn()
		if tx != nil && err == nil {
			cancel()
		}
		return err
	}
	if file, err := inventory.ExportBuilder(cancelCtx, project, current.Digest, nil, func(string) (string, error) { return target, nil }, nil, cancelAfterPublish); err != nil || file != target || cancelCtx.Err() == nil {
		t.Fatal(file, err, cancelCtx.Err())
	}
	AttachPluginDialogs(api, nil, func(ports.SaveFileOptions) (string, error) {
		project.Selection.Description = "edited during picker"
		if _, err := inventory.SaveProject(ctx, project, admit); err != nil {
			t.Fatal(err)
		}
		return target, nil
	})
	if saved, err := api.SaveBuilderLink(project.ID, project.Revision, current.Digest); saved || !errors.Is(err, plugins.ErrBuilderProjectChanged) {
		t.Fatal(saved, err)
	}
	after, err := os.ReadFile(target)
	if err != nil || !bytes.Equal(after, data) {
		t.Fatal("a exportação obsoleta alterou o ZIP", err)
	}

}

// A discovery warning can cross the bridge only while the caller's session is admitted.
func TestBuilderSkillNamesPublishesPartialCatalogOnlyToAdmittedSession(t *testing.T) {
	ctx := database.WithUserID(context.Background(), "author")
	source := plugins.NewInventory(nil).WithSkillDefinitions(func() (skills.PortableDefinitions, error) {
		return skills.PortableDefinitions{"notes": nil}, os.ErrPermission
	})
	api := NewPlugins()
	var deny error
	AttachPlugins(api, stubSession{ctx: ctx}, source, func() (string, error) { return "", nil }, func(context.Context) (commandsecurity.Admission, error) {
		return func(_ *gorm.DB, fn func() error) error {
			if deny != nil {
				return deny
			}
			return fn()
		}, nil
	}, nil)
	catalog, err := api.BuilderSkillNames()
	if err != nil || catalog == nil || !catalog.Partial || len(catalog.Names) != 1 || catalog.Names[0] != "notes" {
		t.Fatal(catalog, err)
	}
	deny = errors.New("session expired")
	catalog, err = api.BuilderSkillNames()
	if !errors.Is(err, deny) || catalog != nil {
		t.Fatal(catalog, err)
	}
}
