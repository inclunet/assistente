package plugins

import (
	"context"
	"errors"
	"maps"
	"testing"

	"assistente/internal/commandsecurity"
	"assistente/internal/database"
	"assistente/internal/jobprofilegrant"
	"assistente/internal/jobs"
	"assistente/internal/pluginpackage"
	"assistente/internal/profiles"
	"github.com/google/uuid"
	"gorm.io/gorm"
)

func TestBuilderTeamPackageLifecycleAcrossAccounts(t *testing.T) {
	db := managedJobTestDB(t)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(db.AutoMigrate(&database.PluginListReceipt{}, &database.TaskList{}, &database.TaskListWorkflow{}, &database.Task{}, &database.TaskNote{}, &database.JobProfileGrantEpoch{}, &database.ProfileGrantRevocationIntent{}))
	must(db.Create(&database.ToolCatalog{Name: "subagent", Origin: "builtin", AvailabilityStatus: "available"}).Error)
	author := database.WithUserID(t.Context(), "author")
	reader := database.WithUserID(t.Context(), "reader")
	list := database.TaskList{UserID: "author", Title: "Release", Slug: "release"}
	must(db.Create(&list).Error)
	must(db.Create(&database.TaskListWorkflow{TaskListID: list.ID, Statuses: `[{"id":1,"label":"Ready"},{"id":2,"label":"Done"}]`, AllowedTransitions: `{"1":[2]}`, InitialStatusID: 1}).Error)
	must(db.Create(&database.Task{TaskListID: list.ID, Title: "Publish", StatusID: 1}).Error)
	repo := jobs.NewDBRepository(db)
	must(repo.SaveJob(author, &jobs.Job{ID: "review", Name: "Review release", Tool: "subagent", Inputs: map[string]any{"profile": "writer", "prompt": "Review"}, Triggers: []jobs.Trigger{{Type: jobs.TriggerInterval, Every: "2h"}}}))
	builder := NewInventory(db).WithProfileDefinitions(func() (profiles.PortableDefinitions, error) {
		return profiles.PortableDefinitions{"writer": func() ([]byte, error) {
			return []byte(`{"name":"Writer","chat":{"llm_provider":"$default","response_timeout":60,"enabled_skills":["notes"]}}`), nil
		}}, nil
	}).WithBuilderSkillFiles(func(_ []string, _ int) (map[string][]byte, error) {
		return map[string][]byte{"notes/SKILL.md": []byte("---\nname: notes\ndescription: Review notes\n---\nRead release notes.")}, nil
	})
	request := BuilderRequest{Name: "team", Version: "1", Skills: []string{"notes"}, Profiles: []string{"writer"}, Jobs: []string{"review"}, TaskLists: []BuilderTaskList{{ID: list.ID, Key: "release", IncludeTasks: true}}}
	inventory := NewInventory(db).WithJobRefresh(func(context.Context, string, commandsecurity.Admission) error { return nil })
	admit := func(_ *gorm.DB, commit func() error) error { return commit() }
	installBuilderTeamSources(t, builder, author, admit)
	sources, err := builder.BuilderSourceComponents(author, true)
	must(err)
	for _, source := range sources.Options {
		if source.Name != "other.md" {
			request.SourceComponents = append(request.SourceComponents, source.Slug)
		}
	}
	install := func(previous string) database.PluginInstallation {
		t.Helper()
		data, preview, err := builder.BuildPackage(author, request)
		must(err)
		kinds := map[string]int{}
		for _, component := range DiscoverComponents(preview) {
			if component.Reason != "" {
				t.Fatalf("componente indisponível na prévia: %s (%s)", component.Key, component.Reason)
			}
			kinds[component.Kind]++
		}
		want := map[string]int{"skill": 1, "profile": 1, "job": 1, "tasklistTemplate": 1, "agent": 1, "hook": 1}
		if !maps.Equal(kinds, want) {
			t.Fatalf("componentes na prévia: %v, esperados: %v", kinds, want)
		}
		archive, err := pluginpackage.OpenArchive(data)
		must(err)
		row, err := inventory.InstallSource(reader, "team", preview.Digest, previous, nil, admit, func() (*pluginpackage.LocalSnapshot, error) { return archive.Package("team", ".") })
		must(err)
		return row
	}
	activate := func(row database.PluginInstallation) (*jobs.Job, string) {
		t.Helper()
		must(inventory.SetSkillActive(reader, row.ID, row.Digest, "skills/notes", true, admit))
		must(inventory.SetProfileActive(reader, row.ID, row.Digest, "profiles/writer", true, admit))
		slug, err := inventory.PrepareJob(reader, row.ID, row.Digest, "jobs/review", admit)
		must(err)
		scheduled, err := repo.GetJob(reader, slug)
		must(err)
		if scheduled.Enabled {
			t.Fatal("a programação foi habilitada antes da decisão do destinatário")
		}
		chosen, ok := scheduled.Inputs["profile"].(string)
		if !ok || chosen == "writer" {
			t.Fatal(scheduled.Inputs)
		}
		resolved, err := inventory.GetPluginProfile(reader, chosen)
		must(err)
		if resolved.Name != "Writer" || len(resolved.Chat.EnabledSkills) != 1 {
			t.Fatal(resolved)
		}
		grants := jobprofilegrant.NewStore(db)
		snapshot, err := grants.AuthorizationSnapshot(reader, scheduled.DatabaseID, chosen)
		must(err)
		must(grants.Grant(reader, scheduled.DatabaseID, chosen, snapshot.Config.Fingerprint, "desktop", snapshot.Generation))
		scheduled.Enabled = true
		must(repo.SaveJob(reader, scheduled))
		must(repo.CheckPluginJobActivation(reader, scheduled))
		return scheduled, chosen
	}
	row := install("")
	scheduled, _ := activate(row)
	id, err := inventory.CreateListFromTemplate(reader, row.ID, row.Digest, "tasklists/release", uuid.NewString(), admit)
	must(err)
	var task database.Task
	must(db.Where("task_list_id=? AND title=?", id, "Publish").Take(&task).Error)
	must(db.Model(&task).Update("status_id", 2).Error)
	note := database.TaskNote{TaskID: task.ID, UserID: "reader", Content: "Publicado pela equipe"}
	must(db.Create(&note).Error)
	must(db.Model(&database.Task{}).Where("task_list_id=? AND title=?", list.ID, "Publish").Update("title", "Verify release").Error)
	request.Version = "2"
	next := install(row.Digest)
	if next.ID != row.ID || next.Digest == row.Digest {
		t.Fatal("atualização não substituiu a revisão")
	}
	if err := repo.CheckPluginJobActivation(reader, scheduled); !errors.Is(err, jobs.ErrPluginJobInactive) {
		t.Fatalf("despacho da revisão anterior: %v", err)
	}
	updatedList, err := inventory.CreateListFromTemplate(reader, next.ID, next.Digest, "tasklists/release", uuid.NewString(), admit)
	must(err)
	var updatedTask database.Task
	must(db.Where("task_list_id=? AND title=?", updatedList, "Verify release").Take(&updatedTask).Error)
	if updatedList == id || updatedTask.StatusID != 1 {
		t.Fatal("a nova revisão deve criar uma lista independente no estado inicial")
	}
	current, chosen := activate(next)
	must(inventory.ChangeInstallation(reader, next.ID, next.Digest, "uninstall", admit))
	if err := repo.CheckPluginJobActivation(reader, current); !errors.Is(err, jobs.ErrPluginJobInactive) {
		t.Fatalf("despacho após desinstalação: %v", err)
	}
	if _, err := inventory.GetPluginProfile(reader, chosen); !errors.Is(err, gorm.ErrRecordNotFound) {
		t.Fatalf("perfil após desinstalação: %v", err)
	}
	var kept database.Task
	must(db.Where("id=? AND task_list_id=?", task.ID, id).Take(&kept).Error)
	var keptNote database.TaskNote
	must(db.Where("id=? AND task_id=? AND user_id=?", note.ID, kept.ID, "reader").Take(&keptNote).Error)
	if kept.Title != "Publish" || kept.StatusID != 2 || keptNote.Content != note.Content {
		t.Fatal(kept, keptNote)
	}
}
