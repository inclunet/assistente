package plugins

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"

	"testing"

	"assistente/internal/commandsecurity"
	"assistente/internal/database"
	"assistente/internal/jobs"
	"assistente/internal/pluginpackage"
	"assistente/internal/sqlite"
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
	if err = db.AutoMigrate(&database.PluginInstallation{}, &database.PluginRevision{}, &database.PluginProfileActivation{}, &database.PluginSkillActivation{}, &database.PluginAgentActivation{}, &database.AuthorizationRule{}, &database.PluginProviderBinding{}, &database.LLMProvider{}, &database.PluginMCPData{}, &database.PluginMCPBinding{}, &database.User{}, &database.MCPServer{}, &database.ToolCatalog{}, &database.Job{}, &database.JobPipeline{}, &database.JobTrigger{}, &database.Tag{}, &database.TagAssignment{}, &database.PluginJobCopyReceipt{}, &database.JobProfileGrant{}); err != nil {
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

func writeManagedJobPackage(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	dir := filepath.Join(root, nativeExtension, "jobs")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	for path, body := range map[string]string{filepath.Join(root, "plugin.json"): `{"$schema":"` + pluginpackage.ManifestSchema + `","name":"reminders","extensions":{"br.com.inclunet.assistente":{"version":1,"jobs":["review"]}}}`, filepath.Join(dir, "review.yaml"): "id: review\nname: Review\ntool: notify\ntriggers: [{type: manual}]\n"} {
		if err := os.WriteFile(path, []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
	}
	return root
}

func TestManagedJobRevisionAndRecovery(t *testing.T) {
	db := managedJobTestDB(t)
	root := writeManagedJobPackage(t)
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
	if err := jobs.CreateDisabledPluginJobTx(owner, db, source, "origem", "revisao", "jobs/lembrete"); err != nil {
		t.Fatal(err)
	}
	if _, err := revokeJobs(db, "ana", "origem"); err != nil {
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

func TestResumeUpdateWithHomonymousJobPackages(t *testing.T) {
	db := managedJobTestDB(t)
	owner := database.WithUserID(t.Context(), "alice")
	repo := jobs.NewDBRepository(db)
	admit := func(_ *gorm.DB, publish func() error) error { return publish() }
	var published []string
	inventory := NewInventory(db).WithJobRefresh(func(ctx context.Context, slug string, _ commandsecurity.Admission) error {
		current, err := repo.GetJob(ctx, slug)
		if err != nil {
			return err
		}
		if current.Enabled {
			t.Errorf("publicou job habilitado durante preparação ou revogação: %s", slug)
		}
		published = append(published, slug)
		return nil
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
	first := inspect(writeManagedJobPackage(t))
	second := inspect(writeManagedJobPackage(t))
	a, b := install(first, ""), install(second, "")
	if a.ID == b.ID || a.Digest != b.Digest || a.Name != b.Name {
		t.Fatalf("instalações homônimas: %+v, %+v", a, b)
	}
	old, neighbor := prepare(a), prepare(b)
	for _, job := range []*jobs.Job{old, neighbor} {
		job.Enabled = true
		if err := repo.SaveJob(owner, job); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(first.Origin, "README.md"), []byte("nova revisão"), 0600); err != nil {
		t.Fatal(err)
	}
	next := inspect(first.Origin)
	checkPublished(old.ID, neighbor.ID)
	stopped := errors.New("atualização interrompida")
	_, err := inventory.InstallReviewed(owner, next.Origin, next.Digest, a.Digest, nil, func(*gorm.DB, func() error) error { return stopped })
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
	repeated := install(next, a.Digest)
	again := prepare(repeated)
	checkPublished()
	if updated.ID != a.ID || repeated.ID != a.ID || fresh.DatabaseID != again.DatabaseID || fresh.DatabaseID == old.DatabaseID || fresh.Enabled {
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
		if len(current.Triggers) != 1 || current.Enabled != (job == neighbor) {
			t.Fatalf("gatilhos e habilitação de %s: %+v", job.ID, current)
		}
	}
}
