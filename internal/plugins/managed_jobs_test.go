package plugins

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"sync/atomic"

	"strings"
	"testing"

	"assistente/internal/commandsecurity"
	"assistente/internal/database"
	"assistente/internal/jobs"
	"assistente/internal/pluginpackage"
	"assistente/internal/profiles"
	"assistente/internal/sqlite"
	"assistente/internal/toolinvocations"
	"assistente/internal/tools"
	"github.com/google/uuid"
	"gorm.io/gorm"
)

func managedJobTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "jobs.db")), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	conn, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	if err = db.AutoMigrate(&database.PluginInstallation{}, &database.PluginRevision{}, &database.PluginTemplateBinding{}, &database.PluginProfileActivation{}, &database.ContextRule{}, &database.PluginSkillActivation{}, &database.PluginAgentActivation{}, &database.AuthorizationRule{}, &database.PluginProviderBinding{}, &database.LLMProvider{}, &database.PluginMCPData{}, &database.PluginMCPBinding{}, &database.User{}, &database.MCPServer{}, &database.ToolCatalog{}, &database.Job{}, &database.JobPipeline{}, &database.JobTrigger{}, &database.Tag{}, &database.TagAssignment{}, &database.PluginJobCopyReceipt{}, &database.PluginJobBinding{}, &database.JobProfileGrant{}); err != nil {
		t.Fatal(err)
	}
	if err = db.AutoMigrate(&database.ACPSession{}, &database.Conversation{}); err != nil {
		t.Fatal(err)
	}
	if err = db.Create(&database.ToolCatalog{Name: "notify", Origin: "builtin", AvailabilityStatus: "available"}).Error; err != nil {
		t.Fatal(err)
	}
	return db
}

func writeManagedJobPackage(t *testing.T, trigger string) string {
	t.Helper()
	root := t.TempDir()
	dir := filepath.Join(root, nativeExtension, "jobs")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	for path, body := range map[string]string{filepath.Join(root, "plugin.json"): `{"$schema":"` + pluginpackage.ManifestSchema + `","name":"reminders","extensions":{"br.com.inclunet.assistente":{"version":1,"jobs":["review"]}}}`, filepath.Join(dir, "review.yaml"): "id: review\nname: Review\ntool: notify\ntriggers: [" + trigger + "]\n"} {
		if err := os.WriteFile(path, []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
	}
	return root
}

func TestSharedScheduleContinuesOnlyWithIndependentConsent(t *testing.T) {
	for _, action := range []string{"uninstall", "disable", "update"} {
		for _, authorized := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s_consent_%t", action, authorized), func(t *testing.T) {
				db := managedJobTestDB(t)
				ctx := database.WithUserID(t.Context(), "owner")
				admit := func(_ *gorm.DB, fn func() error) error { return fn() }
				inventory := NewInventory(db).WithJobRefresh(func(context.Context, string, commandsecurity.Admission) error { return nil })
				for _, slug := range []string{"ops", "build"} {
					if err := db.Create(&database.Tag{UserID: "owner", Slug: slug, Name: slug}).Error; err != nil {
						t.Fatal(err)
					}
				}
				install := func(explicit bool) (database.PluginInstallation, string) {
					trigger := "{type: interval, every: 2h}"
					settings := "tags: [ops, build]\n"
					if explicit {
						trigger = "{type: manual}, " + trigger
						settings = "tool_origin: builtin\ntags: [build, ops]\n"
					}
					root := writeManagedJobPackage(t, trigger)
					file := filepath.Join(root, nativeExtension, "jobs", "review.yaml")
					content, err := os.ReadFile(file)
					if err != nil {
						t.Fatal(err)
					}
					if explicit {
						content = []byte(strings.Replace(string(content), "tool: notify", "tool: ' notify '", 1))
					}
					if err := os.WriteFile(file, append(content, settings...), 0600); err != nil {
						t.Fatal(err)
					}
					snap, err := pluginpackage.InspectLocal(root)
					if err != nil {
						t.Fatal(err)
					}
					row, err := inventory.InstallLocal(ctx, root, snap.Digest, "")
					if err != nil {
						t.Fatal(err)
					}
					return row, root
				}
				a, root := install(false)
				b, _ := install(true)
				prepare := func(row database.PluginInstallation) string {
					slug, err := inventory.PrepareJob(ctx, row.ID, row.Digest, "jobs/review", admit)
					if err != nil {
						t.Fatal(err)
					}
					return slug
				}
				slug := prepare(a)
				repo := jobs.NewDBRepository(db)
				first, err := repo.GetJob(ctx, slug)
				if err != nil {
					t.Fatal(err)
				}
				first.Enabled = true
				if err := repo.SaveJob(ctx, first); err != nil {
					t.Fatal(err)
				}
				if action == "disable" {
					// Banco atualizado a partir da versão que mantinha a origem só no próprio job.
					if err := db.Where("installation_id=?", a.ID).Delete(&database.PluginJobBinding{}).Error; err != nil {
						t.Fatal(err)
					}
				}
				if got := prepare(b); got != slug {
					t.Fatalf("duplicou o job: %s / %s", slug, got)
				}
				if authorized {
					if err := inventory.SetJobContinuation(ctx, b.ID, b.Digest, "jobs/review", first.DatabaseID, true, admit); err != nil {
						t.Fatal(err)
					}
				}
				if action == "update" {
					if err := os.WriteFile(filepath.Join(root, "README.md"), []byte("revisão seguinte"), 0600); err != nil {
						t.Fatal(err)
					}
					next, err := pluginpackage.InspectLocal(root)
					if err != nil {
						t.Fatal(err)
					}
					if _, err := inventory.InstallReviewed(ctx, next.Origin, next.Digest, a.Digest, nil, admit); err != nil {
						t.Fatal(err)
					}
				} else if err := inventory.ChangeInstallation(ctx, a.ID, a.Digest, action, admit); err != nil {
					t.Fatal(err)
				}
				live, err := repo.GetJob(ctx, slug)
				if err != nil || live.DatabaseID != first.DatabaseID || live.Enabled != authorized || live.PluginInstallationID != b.ID {
					t.Fatalf("job após remover origem: %+v, %v", live, err)
				}
				if err := repo.CheckPluginJobActivation(ctx, first); !errors.Is(err, jobs.ErrPluginJobInactive) {
					t.Fatalf("despacho antigo: %v", err)
				}
			})
		}
	}
}

func TestManagedJobRevisionAndRecovery(t *testing.T) {
	db := managedJobTestDB(t)
	root := writeManagedJobPackage(t, "{type: manual}")
	owner := database.WithUserID(t.Context(), "alice")
	other := database.WithUserID(t.Context(), "bob")
	unavailable := false
	refreshes := 0
	store := NewInventory(db).WithJobRefresh(func(context.Context, string, commandsecurity.Admission) error {
		refreshes++
		if unavailable {
			return errors.New("offline")
		}
		return nil
	})
	snap, err := pluginpackage.InspectLocal(root)
	if err != nil {
		t.Fatal(err)
	}
	row, err := store.InstallLocal(owner, root, snap.Digest, "")
	if err != nil {
		t.Fatal(err)
	}
	admit := func(_ *gorm.DB, fn func() error) error { return fn() }
	prepare := func(ctx context.Context) (string, error) {
		return store.PrepareJob(ctx, row.ID, row.Digest, "jobs/review", admit)
	}
	if _, err = prepare(other); err == nil {
		t.Fatal("outra conta preparou o job")
	}
	slug, err := prepare(owner)
	if err != nil {
		t.Fatal(err)
	}
	again, err := prepare(owner)
	if err != nil || again != slug {
		t.Fatalf("repetição %q: %v", again, err)
	}
	repo := jobs.NewDBRepository(db)
	job, err := repo.GetJob(owner, slug)
	if err != nil {
		t.Fatal(err)
	}
	if job.Enabled || job.PluginDigest != row.Digest {
		t.Fatalf("preparação incorreta: %+v", job)
	}
	job.Enabled = true
	if err = repo.SaveJob(owner, job); err != nil {
		t.Fatal(err)
	}
	if err = repo.CheckPluginJobActivation(owner, job); err != nil {
		t.Fatal(err)
	}
	unavailable = true
	if err = store.ChangeInstallation(owner, row.ID, row.Digest, "uninstall", admit); !errors.Is(err, ErrJobSyncPending) {
		t.Fatalf("falha posterior ao commit: %v", err)
	}
	if err = repo.CheckPluginJobActivation(owner, job); !errors.Is(err, jobs.ErrPluginJobInactive) {
		t.Fatalf("revisão removida: %v", err)
	}
	unavailable = false
	before := refreshes
	if err = store.SyncPendingJobs(other, admit); err != nil || refreshes != before {
		t.Fatalf("reparo cruzou contas: %v", err)
	}
	if err = store.SyncPendingJobs(owner, admit); err != nil {
		t.Fatal(err)
	}
	if err = store.SyncPendingJobs(owner, admit); err != nil || refreshes != before+1 {
		t.Fatalf("reparo duplicado: %d, %v", refreshes, err)
	}
}

func TestCopyManagedJobAfterRevocation(t *testing.T) {
	db := managedJobTestDB(t)
	owner := database.WithUserID(t.Context(), "ana")
	other := database.WithUserID(t.Context(), "bob")
	source := &jobs.Job{ID: "lembrete", Name: "Lembrete", Tool: "notify",
		Inputs: map[string]any{"text": "edição local"}, Triggers: []jobs.Trigger{{Type: jobs.TriggerManual}}}
	if err := jobs.CreatePluginJobTx(owner, db, source, "origem", "revisao", "jobs/lembrete"); err != nil {
		t.Fatal(err)
	}
	if _, err := revokeJobs(db, "ana", "origem", ""); err != nil {
		t.Fatal(err)
	}
	unavailable := true
	store := NewInventory(db).WithJobRefresh(func(context.Context, string, commandsecurity.Admission) error {
		if unavailable {
			return errors.New("offline")
		}
		return nil
	})
	admit := func(_ *gorm.DB, f func() error) error { return f() }
	const request = "ed2712e4-28c5-4c7b-90b9-8c2705aa9e02"
	copyJob := func(ctx context.Context) (string, error) {
		return store.CopyJob(ctx, "origem", source.ID, request, "Cópia", admit)
	}
	if _, err := copyJob(other); err == nil {
		t.Fatal("cópia entre contas")
	}
	copySlug, err := copyJob(owner)
	if !errors.Is(err, ErrJobSyncPending) {
		t.Fatalf("falha após commit: %v", err)
	}
	repo := jobs.NewDBRepository(db)
	copied, err := repo.GetJob(owner, copySlug)
	if err != nil {
		t.Fatal(err)
	}
	original, err := repo.GetJob(owner, source.ID)
	if err != nil {
		t.Fatal(err)
	}
	id, err := uuid.Parse(copied.DatabaseID)
	if err != nil || id.Version() != 7 {
		t.Fatalf("UUID da cópia: %s, %v", copied.DatabaseID, err)
	}
	if copied.Enabled || copied.DatabaseID == original.DatabaseID || copied.PluginInstallationID != "" ||
		copied.Inputs["text"] != "edição local" || len(copied.Triggers) != 1 || copied.Name != "Cópia" {
		t.Fatalf("cópia inesperada: %+v", copied)
	}
	copied.Enabled = true
	copied.Inputs["options"] = false
	copied.Name = "Nome editado"
	if err := repo.SaveJob(owner, copied); err != nil {
		t.Fatal(err)
	}
	unavailable = false
	repeated, err := copyJob(owner)
	if err != nil || repeated != copySlug {
		t.Fatalf("repetição: %s, %v", repeated, err)
	}
	copied, err = repo.GetJob(owner, copySlug)
	if err != nil || copied.Name != "Nome editado" {
		t.Fatalf("edição perdida: %+v, %v", copied, err)
	}
	if err := db.Create(&database.ToolCatalog{Name: "review", Origin: "builtin", AvailabilityStatus: "available"}).Error; err != nil {
		t.Fatal(err)
	}
	copied.Tool, copied.Inputs = "review", nil
	if err := repo.SaveJob(owner, copied); err != nil {
		t.Fatalf("troca de ferramenta local: %v", err)
	}
	copied, err = repo.GetJob(owner, copySlug)
	if err != nil || copied.Tool != "review" || len(copied.Inputs) != 0 {
		t.Fatalf("requisitos da ferramenta anterior: %+v %v", copied, err)
	}
	if _, err := store.CopyJob(owner, "outra", source.ID, request, "Cópia", admit); err == nil {
		t.Fatal("origem incorreta aceita")
	}
	if err := db.Where("id=? AND user_id=?", copied.DatabaseID, "ana").Delete(&database.Job{}).Error; err != nil {
		t.Fatal(err)
	}
	if again, err := copyJob(owner); err != nil || again != copySlug {
		t.Fatalf("pedido após exclusão: %s, %v", again, err)
	}
	if _, err := repo.GetJob(owner, copySlug); !errors.Is(err, gorm.ErrRecordNotFound) {
		t.Fatalf("a cópia excluída reapareceu: %v", err)
	}
}

// notificationProbe recebe apenas chamadas em memória pelo executor nativo.
type notificationProbe struct{ calls atomic.Int32 }

func (*notificationProbe) Name() string                { return "notify" }
func (*notificationProbe) Description() string         { return "Notificação de teste" }
func (*notificationProbe) Parameters() json.RawMessage { return json.RawMessage(`{"type":"object"}`) }
func (p *notificationProbe) Execute(context.Context, json.RawMessage) (tools.ToolResult, error) {
	p.calls.Add(1)
	return tools.ToolResult{Content: "ok"}, nil
}

func TestResumeUpdateWithHomonymousJobPackages(t *testing.T) {
	t.Run("revisão retomada inativa", func(t *testing.T) { checkResumedJobDispatch(t, false, false) })
	t.Run("revisão ativada antes da repetição", func(t *testing.T) { checkResumedJobDispatch(t, true, false) })
	t.Run("revisão ativada e depois desinstalada", func(t *testing.T) { checkResumedJobDispatch(t, true, true) })
}

func checkResumedJobDispatch(t *testing.T, enableBeforeReplay, uninstallBeforeEvent bool) {
	t.Helper()
	db := managedJobTestDB(t)
	owner := database.WithUserID(t.Context(), "alice")
	repo := jobs.NewDBRepository(db)
	admit := func(_ *gorm.DB, publish func() error) error { return publish() }
	if err := db.AutoMigrate(&database.ToolInvocation{}, &database.JobRun{}, &database.JobEvent{}, &database.JobRunEvent{}, &database.ChatMessage{}); err != nil {
		t.Fatal(err)
	}
	// A manutenção iniciada com o gerenciador também deve usar o banco do teste.
	t.Cleanup(database.SetDB(db))
	probe := &notificationProbe{}
	registry := tools.NewRegistry()
	registry.MustRegister(probe)
	ledger := toolinvocations.NewService(toolinvocations.NewDBRepository(db), tools.NewExecutor(registry, tools.DefaultExecutorConfig()))
	manager := jobs.NewManager(jobs.ManagerConfig{MaxConcurrentRuns: 1, Repository: repo, ContextProvider: func() context.Context { return owner }, ToolRegistry: registry, ToolInvocations: ledger})
	if err := manager.Start(); err != nil {
		t.Fatal(err)
	}
	stop := sync.OnceFunc(manager.Stop)
	t.Cleanup(stop)
	var published []string
	inventory := NewInventory(db).WithJobRefresh(func(ctx context.Context, slug string, admission commandsecurity.Admission) error {
		current, err := repo.GetJob(ctx, slug)
		if err != nil {
			return err
		}
		if current.Enabled {
			t.Errorf("publicou job habilitado durante preparação ou revogação: %s", slug)
		}
		published = append(published, slug)
		return manager.RefreshPluginJob(ctx, slug, admission)
	})
	checkPublished := func(want ...string) {
		t.Helper()
		if !slices.Equal(published, want) {
			t.Fatalf("publicações: %v; esperado %v", published, want)
		}
		published = nil
	}
	inspect := func(root string) *pluginpackage.LocalSnapshot {
		t.Helper()
		snapshot, err := pluginpackage.InspectLocal(root)
		if err != nil {
			t.Fatal(err)
		}
		return snapshot
	}
	install := func(snap *pluginpackage.LocalSnapshot, previous string) database.PluginInstallation {
		t.Helper()
		installed, err := inventory.InstallLocal(owner, snap.Origin, snap.Digest, previous)
		if err != nil {
			t.Fatal(err)
		}
		return installed
	}
	prepare := func(row database.PluginInstallation) *jobs.Job {
		t.Helper()
		slug, err := inventory.PrepareJob(owner, row.ID, row.Digest, "jobs/review", admit)
		if err != nil {
			t.Fatal(err)
		}
		job, err := repo.GetJob(owner, slug)
		if err != nil {
			t.Fatal(err)
		}
		return job
	}
	const event = "tasklist.task.updated"
	const trigger = "{type: event, listen: " + event + "}"
	first := inspect(writeManagedJobPackage(t, trigger))
	second := inspect(writeManagedJobPackage(t, trigger))
	a, b := install(first, ""), install(second, "")
	if a.ID == b.ID || a.Digest != b.Digest || a.Name != b.Name {
		t.Fatalf("instalações homônimas: %+v, %+v", a, b)
	}
	old := prepare(a)
	// Uma edição local separa as definições apesar dos pacotes homônimos idênticos.
	old.Name += " local"
	if err := repo.SaveJob(owner, old); err != nil {
		t.Fatal(err)
	}
	neighbor := prepare(b)
	for _, job := range []*jobs.Job{old, neighbor} {
		if err := manager.ToggleJobContext(owner, job.ID, true); err != nil {
			t.Fatal(err)
		}
	}
	jobPath := filepath.Join(first.Origin, nativeExtension, "jobs", "review.yaml")
	raw, err := os.ReadFile(jobPath)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(jobPath, append(raw, []byte("description: nova programação\n")...), 0600); err != nil {
		t.Fatal(err)
	}
	next := inspect(first.Origin)
	checkPublished(old.ID, neighbor.ID)
	stopped := errors.New("atualização interrompida")
	_, err = inventory.InstallReviewed(owner, next.Origin, next.Digest, a.Digest, nil, func(*gorm.DB, func() error) error { return stopped })
	if !errors.Is(err, stopped) {
		t.Fatalf("interrupção: %v", err)
	}
	for _, job := range []*jobs.Job{old, neighbor} {
		if err := repo.CheckPluginJobActivation(owner, job); err != nil {
			t.Fatal(err)
		}
	}
	checkPublished()
	updated := install(next, a.Digest)
	checkPublished(old.ID)
	fresh := prepare(updated)
	checkPublished(fresh.ID)
	if fresh.Enabled {
		t.Fatal("a preparação habilitou o job da revisão nova")
	}
	if enableBeforeReplay {
		if err := manager.ToggleJobContext(owner, fresh.ID, true); err != nil {
			t.Fatal(err)
		}
	}
	repeated := install(next, a.Digest)
	again := prepare(repeated)
	checkPublished()
	if updated.ID != a.ID || repeated.ID != a.ID || fresh.DatabaseID != again.DatabaseID || fresh.DatabaseID == old.DatabaseID || again.Enabled != enableBeforeReplay {
		t.Fatalf("retomada alterou a identidade ou habilitou o job: %v, %v", fresh, again)
	}
	if err := repo.CheckPluginJobActivation(owner, old); !errors.Is(err, jobs.ErrPluginJobInactive) {
		t.Fatalf("geração anterior: %v", err)
	}
	if err := repo.CheckPluginJobActivation(owner, neighbor); err != nil {
		t.Fatalf("job homônimo: %v", err)
	}
	for _, job := range []*jobs.Job{old, neighbor, fresh} {
		current, err := repo.GetJob(owner, job.ID)
		if err != nil {
			t.Fatal(err)
		}
		// O repositório nativo conserva também o disparo manual de todo job.
		hasEvent := slices.Contains(current.Triggers, jobs.Trigger{Type: jobs.TriggerEvent, Listen: event})
		hasManual := slices.Contains(current.Triggers, jobs.Trigger{Type: jobs.TriggerManual})
		if len(current.Triggers) != 2 || !hasEvent || !hasManual || current.Enabled != (job == neighbor || job == fresh && enableBeforeReplay) {
			t.Fatalf("gatilhos e habilitação de %s: %+v", job.ID, current)
		}
	}

	if uninstallBeforeEvent {
		if err := inventory.ChangeInstallation(owner, updated.ID, updated.Digest, "uninstall", admit); err != nil {
			t.Fatal(err)
		}
		checkPublished(fresh.ID)
	}
	expectFreshRun := enableBeforeReplay && !uninstallBeforeEvent
	if err := manager.PublishDomainEvent(owner, event, nil); err != nil {
		t.Fatal(err)
	}
	// Stop drena os handlers que o barramento admitiu em PublishDomainEvent.
	stop()
	wantCalls := int32(1)
	if expectFreshRun {
		wantCalls++
	}
	if calls := probe.calls.Load(); calls != wantCalls {
		t.Fatalf("chamadas da ferramenta após um evento: %d, esperado %d", calls, wantCalls)
	}
	for _, job := range []*jobs.Job{old, neighbor, fresh} {
		runs, err := repo.GetRuns(owner, job.ID, 0)
		if err != nil {
			t.Fatal(err)
		}
		if job == neighbor || (job == fresh && expectFreshRun) {
			if len(runs) != 1 || runs[0].Status != jobs.RunStatusCompleted || runs[0].Trigger.Event != event || runs[0].Trigger.Type != jobs.TriggerEvent {
				t.Fatalf("histórico do job ativo %s: %+v", job.ID, runs)
			}
		} else if len(runs) != 0 {
			t.Fatalf("job inativo %s recebeu o evento: %+v", job.ID, runs)
		}
	}
}

func TestPreparedJobUsesProfileOfItsInstallation(t *testing.T) {
	db := managedJobTestDB(t)
	if err := db.Create(&database.ToolCatalog{Name: "subagent", Origin: "builtin", AvailabilityStatus: "available"}).Error; err != nil {
		t.Fatal(err)
	}
	ctx := database.WithUserID(t.Context(), "colleague")
	store := NewInventory(db).WithJobRefresh(func(context.Context, string, commandsecurity.Admission) error { return nil })
	root := writeManagedJobPackage(t, "{type: manual}")
	if err := os.MkdirAll(filepath.Join(root, nativeExtension, "profiles"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(root, "skills", "notes"), 0700); err != nil {
		t.Fatal(err)
	}
	for path, content := range map[string]string{
		"skills/notes/SKILL.md":                   "---\nname: notes\ndescription: Review notes\n---\nRead the notes.",
		"plugin.json":                             `{"$schema":"` + pluginpackage.ManifestSchema + `","name":"team","extensions":{"br.com.inclunet.assistente":{"version":1,"profiles":["writer"],"jobs":["review"]}}}`,
		nativeExtension + "/profiles/writer.json": `{"name":"Writer","chat":{"llm_provider":"$default","response_timeout":60,"enabled_skills":["notes"]}}`,
		nativeExtension + "/jobs/review.yaml":     "id: review\ntool: ' subagent '\ninputs: {profile: ' writer ', prompt: revisar}\ntriggers: [{type: interval, every: 2h}]\n",
	} {
		if err := os.WriteFile(filepath.Join(root, path), []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
	}
	snap, err := pluginpackage.InspectLocal(root)
	if err != nil {
		t.Fatal(err)
	}
	row, err := store.InstallLocal(ctx, root, snap.Digest, "")
	if err != nil {
		t.Fatal(err)
	}
	admit := func(_ *gorm.DB, commit func() error) error { return commit() }
	if _, err := store.PrepareJob(ctx, row.ID, row.Digest, "jobs/review", admit); !errors.Is(err, gorm.ErrRecordNotFound) {
		t.Fatalf("prepared before profile activation: %v", err)
	}
	if err := store.SetSkillActive(ctx, row.ID, row.Digest, "skills/notes", true, admit); err != nil {
		t.Fatal(err)
	}
	if err := store.SetProfileActive(ctx, row.ID, row.Digest, "profiles/writer", true, admit); err != nil {
		t.Fatal(err)
	}
	var active database.PluginProfileActivation
	if err := db.Where("installation_id=? AND component_key=?", row.ID, "profiles/writer").Take(&active).Error; err != nil {
		t.Fatal(err)
	}
	slug, err := store.PrepareJob(ctx, row.ID, row.Digest, "jobs/review", admit)
	if err != nil {
		t.Fatal(err)
	}
	job, err := jobs.NewDBRepository(db).GetJob(ctx, slug)
	if err != nil {
		t.Fatal(err)
	}
	if job.Enabled || job.Inputs["profile"] != active.Slug || len(job.Triggers) != 2 || !slices.ContainsFunc(job.Triggers, func(trigger jobs.Trigger) bool { return trigger.Type == jobs.TriggerInterval && trigger.Every == "2h" }) || !slices.ContainsFunc(job.Triggers, func(trigger jobs.Trigger) bool { return trigger.Type == jobs.TriggerManual }) {
		t.Fatalf("job: %+v", job)
	}
	group := profiles.PluginPrefix + uuid.NewString()
	if err := db.Model(&active).UpdateColumn("group_slug", group).Error; err != nil {
		t.Fatal(err)
	}
	job.Inputs["profile"] = group
	if err := jobs.NewDBRepository(db).SaveJob(ctx, job); err != nil {
		t.Fatal(err)
	}
	req := BuilderRequest{Name: "Team", Jobs: []string{slug}}
	_, exported, err := store.BuildPackage(ctx, req)
	if err != nil {
		t.Fatal(err)
	}
	if _, exists := exported.Files[filepath.ToSlash(filepath.Join(nativeExtension, "profiles", "writer.json"))]; !exists {
		t.Fatal("a definição de perfil da instalação não acompanhou o job")
	}
	for _, file := range []string{"skills/notes/SKILL.md", ".claude-plugin/plugin.json"} {
		if _, ok := exported.Files[file]; !ok {
			t.Fatalf("faltou %s na reexportação do job", file)
		}
	}
	if err := db.Model(&active).UpdateColumn("skill_requirements", nil).Error; err != nil {
		t.Fatal(err)
	}
	_, legacy, err := store.BuildPackage(ctx, req)
	if err != nil {
		t.Fatal(err)
	}
	if _, present := legacy.Files["skills/notes/SKILL.md"]; present {
		t.Fatal("perfil anterior passou a depender da skill homônima")
	}
	job.Inputs["profile"] = active.Slug
	if err := jobs.NewDBRepository(db).SaveJob(ctx, job); err != nil {
		t.Fatal(err)
	}
	for _, enabled := range []bool{false, true} {
		if err := store.SetProfileActive(ctx, row.ID, row.Digest, "profiles/writer", enabled, admit); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := store.PrepareJob(ctx, row.ID, row.Digest, "jobs/review", admit); !errors.Is(err, ErrJobProfileReviewRequired) {
		t.Fatalf("perfil reativado sem nova revisão do job: %v", err)
	}
	job.Inputs["profile"] = "local"
	if err := jobs.NewDBRepository(db).SaveJob(ctx, job); err != nil {
		t.Fatal(err)
	}
	if err := store.SetProfileActive(ctx, row.ID, row.Digest, "profiles/writer", false, admit); err != nil {
		t.Fatal(err)
	}
	if got, err := store.PrepareJob(ctx, row.ID, row.Digest, "jobs/review", admit); got != slug || err != nil {
		t.Fatal(got, err)
	}
	for _, c := range DiscoverComponents(exported) {
		if c.Kind == "job" {
			prepared, err := jobs.ParsePackageDefinition(exported.Files[c.Entry])
			if err != nil || prepared.Inputs["profile"] != "writer" {
				t.Fatal(prepared, err)
			}
			return
		}
	}
	t.Fatal("job ausente do pacote")

}

func TestReviewedInstallationJobChoiceAndUpdate(t *testing.T) {
	for _, enable := range []bool{false, true} {
		t.Run(fmt.Sprint(enable), func(t *testing.T) {
			db := managedJobTestDB(t)
			ctx := database.WithUserID(t.Context(), "owner")
			admit := func(_ *gorm.DB, f func() error) error { return f() }
			inventory := NewInventory(db).WithJobRefresh(func(context.Context, string, commandsecurity.Admission) error { return nil })
			dir := writeManagedJobPackage(t, "{type: interval, every: 2h}")
			var installed database.PluginInstallation
			install := func(choice *bool, wantChoices int) {
				snap, err := pluginpackage.InspectLocal(dir)
				if err != nil {
					t.Fatal(err)
				}
				bindings := InstallationBindings{}
				choices, err := inventory.PreviewInstallationJobs(ctx, installed.ID, installed.Digest, snap, &bindings)
				if err != nil || len(choices) != wantChoices {
					t.Fatalf("choices %v: %v", choices, err)
				}
				if choice != nil {
					bindings.Jobs.Choose(*choice)
				}
				installed, err = inventory.InstallReviewed(ctx, dir, snap.Digest, installed.Digest, &bindings, admit)
				if err != nil {
					t.Fatal(err)
				}
			}
			install(&enable, 1)
			var before database.Job
			if err := db.Where("user_id=? AND plugin_installation_id=?", "owner", installed.ID).Take(&before).Error; err != nil || before.Enabled != enable {
				t.Fatal(before, err)
			}
			// A instalação habilitada representa o formato anterior aos recibos.
			if enable {
				if err := db.Where("job_id=?", before.ID).Delete(&database.PluginJobBinding{}).Error; err != nil {
					t.Fatal(err)
				}
			}
			if err := os.WriteFile(filepath.Join(dir, "README.md"), []byte("revised documentation"), 0600); err != nil {
				t.Fatal(err)
			}
			if err := db.Model(&database.ToolCatalog{}).Where("name=?", "notify").Update("availability_status", "unavailable").Error; err != nil {
				t.Fatal(err)
			}
			install(nil, 0)
			if err := db.Model(&database.ToolCatalog{}).Where("name=?", "notify").Update("availability_status", "available").Error; err != nil {
				t.Fatal(err)
			}
			var kept database.Job
			if err := db.Where("plugin_installation_id=? AND plugin_digest=?", installed.ID, installed.Digest).Take(&kept).Error; err != nil || kept.ID != before.ID || kept.Enabled != enable {
				t.Fatal(kept, err)
			}
			file := filepath.Join(dir, nativeExtension, "jobs", "review.yaml")
			raw, err := os.ReadFile(file)
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(file, append(raw, []byte("description: nova definição\n")...), 0600); err != nil {
				t.Fatal(err)
			}
			paused := false
			install(&paused, 1)
			var updated database.Job
			if err := db.Where("plugin_installation_id=? AND plugin_digest=?", installed.ID, installed.Digest).Take(&updated).Error; err != nil || updated.ID == before.ID || updated.Enabled {
				t.Fatal(updated, err)
			}
			if err := db.First(&kept, "id=?", before.ID).Error; err != nil || kept.Enabled {
				t.Fatal(kept, err)
			}
		})
	}
}

func TestReviewedInstallationPartialPreparation(t *testing.T) {
	db := managedJobTestDB(t)
	ctx := database.WithUserID(t.Context(), "owner")
	store := NewInventory(db).WithJobRefresh(func(context.Context, string, commandsecurity.Admission) error { return nil })
	dir := writeManagedJobPackage(t, "{type: manual}")
	manifest := filepath.Join(dir, "plugin.json")
	raw, err := os.ReadFile(manifest)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(manifest, []byte(strings.Replace(string(raw), `["review"]`, `["review","missing"]`, 1)), 0600); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(dir, nativeExtension, "jobs", "missing.yaml"), []byte("id: missing\ntool: absent\ntriggers: [{type: manual}]\n"), 0600); err != nil {
		t.Fatal(err)
	}
	snap, err := pluginpackage.InspectLocal(dir)
	if err != nil {
		t.Fatal(err)
	}
	bindings := InstallationBindings{}
	choices, err := store.PreviewInstallationJobs(ctx, "", "", snap, &bindings)
	if err != nil || len(choices) != 2 {
		t.Fatalf("choices %v: %v", choices, err)
	}
	bindings.Jobs.Choose(true)
	row, err := store.InstallReviewed(ctx, dir, snap.Digest, "", &bindings, func(_ *gorm.DB, commit func() error) error { return commit() })
	if err != nil || len(bindings.Jobs.Pending) != 1 || bindings.Jobs.Pending["jobs/missing"] != "tool" {
		t.Fatalf("pending %v: %v", bindings.Jobs.Pending, err)
	}
	var records []database.Job
	if err := db.Where("plugin_installation_id=?", row.ID).Find(&records).Error; err != nil || len(records) != 1 || !records[0].Enabled {
		t.Fatalf("jobs %v: %v", records, err)
	}
	if err := db.Model(&row).Update("disabled", true).Error; err != nil {
		t.Fatal(err)
	}
	var disabled InstallationBindings
	choices, err = store.PreviewInstallationJobs(ctx, row.ID, row.Digest, snap, &disabled)
	if err != nil || len(choices) != 0 || disabled.Jobs != nil {
		t.Fatalf("disabled choices %v: %v", choices, err)
	}
}

func TestJobSyncAcknowledgesOnlyObservedGeneration(t *testing.T) {
	db := managedJobTestDB(t)
	ctx := database.WithUserID(t.Context(), "owner")
	job := database.Job{UserID: "owner", Slug: "scheduled", PluginDigest: "A", PluginRefreshPending: true}
	if err := db.Create(&job).Error; err != nil {
		t.Fatal(err)
	}
	store := NewInventory(db).WithJobRefresh(func(context.Context, string, commandsecurity.Admission) error {
		for _, digest := range []string{"B", "A"} {
			if err := db.Model(&job).Updates(map[string]any{"plugin_digest": digest, "plugin_refresh_pending": true, "plugin_refresh_generation": gorm.Expr("plugin_refresh_generation + 1")}).Error; err != nil {
				return err
			}
		}
		return nil
	})
	if err := store.SyncPendingJobs(ctx, nil); err != nil {
		t.Fatal(err)
	}
	var current database.Job
	if err := db.First(&current, "id=?", job.ID).Error; err != nil || !current.PluginRefreshPending || current.PluginDigest != "A" {
		t.Fatalf("estado após confirmação atrasada %+v: %v", current, err)
	}
}
