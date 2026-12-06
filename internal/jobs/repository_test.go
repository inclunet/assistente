package jobs

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"assistente/internal/database"
	"assistente/internal/jobprofilegrant"
	"assistente/internal/toolinvocations"
	"assistente/internal/tools"

	"assistente/internal/sqlite"
	"gorm.io/gorm"
)

func setupJobsRepositoryTest(t *testing.T) (*DBRepository, context.Context, context.Context) {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	// :memory: SQLite vive enquanto a conexão existir; é POR conexão. Sob
	// concorrência (ex.: runs disparados por evento rodam em goroutine de
	// fan-out enquanto o teste consulta) o pool pode abrir uma 2ª conexão SEM o
	// schema migrado, causando "no such table: jobs". Uma única conexão garante
	// que o schema persista durante o teste.
	if sqlDB, sErr := db.DB(); sErr == nil {
		sqlDB.SetMaxOpenConns(1)
	}
	if err := db.AutoMigrate(
		&database.User{},
		&database.MCPServer{},
		&database.ToolCatalog{},
		&database.ToolInvocation{},
		&database.Tag{},
		&database.TagAssignment{},
		&database.JobPipeline{},
		&database.Job{},
		&database.JobProfileGrant{},
		&database.JobProfileGrantEpoch{},
		&database.ProfileGrantRevocationIntent{},
		&database.JobTrigger{},
		&database.JobRun{},
		&database.JobEvent{},
		&database.JobRunEvent{},
	); err != nil {
		t.Fatalf("automigrate: %v", err)
	}
	previous := database.DB()
	database.SetDB(db)
	t.Cleanup(func() {
		database.SetDB(previous)
	})
	if err := db.Create(&database.ToolCatalog{
		Name:               "test_tool",
		DisplayName:        "test_tool",
		Description:        "Test tool",
		Origin:             "builtin",
		AvailabilityStatus: "available",
	}).Error; err != nil {
		t.Fatalf("seed tool catalog: %v", err)
	}
	return NewDBRepository(db), database.WithUserID(context.Background(), "user-a"), database.WithUserID(context.Background(), "user-b")
}

func TestUpdatingToolNameResolvesItsOwnOrigin(t *testing.T) {
	repo, ctx, _ := setupJobsRepositoryTest(t)
	job := testRepositoryJob("change-tool", "Change tool")
	if err := repo.SaveJob(ctx, job); err != nil {
		t.Fatal(err)
	}
	saved, err := repo.GetJob(ctx, job.ID)
	if err != nil || saved.ToolOrigin != tools.ToolOriginBuiltin {
		t.Fatalf("job inicial: %+v, erro %v", saved, err)
	}
	target := database.ToolCatalog{Name: "remote", DisplayName: "Remote", Origin: tools.ToolOriginMCPBridge, AvailabilityStatus: "available"}
	if err := repo.db.Create(&target).Error; err != nil {
		t.Fatal(err)
	}
	saved.Tool = target.Name
	if err := repo.SaveJob(ctx, saved); err != nil {
		t.Fatal(err)
	}
	updated, err := repo.GetJob(ctx, job.ID)
	if err != nil || updated.ToolOrigin != target.Origin {
		t.Fatalf("job atualizado: %+v, erro %v", updated, err)
	}
}

func TestImportedJobCannotCreateProfileGrantFromApprovedFlag(t *testing.T) {
	repo, userA, _ := setupJobsRepositoryTest(t)
	if err := repo.db.Create(&database.ToolCatalog{
		Name: "subagent", DisplayName: "subagent", Origin: "builtin", AvailabilityStatus: "available",
	}).Error; err != nil {
		t.Fatal(err)
	}
	var job Job
	if err := json.Unmarshal([]byte(`{
		"id":"importado","name":"Importado","enabled":true,"tool":"subagent",
		"inputs":{"profile":"pesquisa","prompt":"x","approved":true},
		"approved":true,"triggers":[{"type":"manual"}]
	}`), &job); err != nil {
		t.Fatal(err)
	}
	if err := repo.SaveJob(userA, &job); err != nil {
		t.Fatal(err)
	}
	var grants int64
	if err := repo.db.Model(&database.JobProfileGrant{}).Count(&grants).Error; err != nil {
		t.Fatal(err)
	}
	if grants != 0 {
		t.Fatalf("importação criou %d grant(s) a partir de approved", grants)
	}
	saved, err := repo.GetJob(userA, "importado")
	if err != nil {
		t.Fatal(err)
	}
	if saved.Enabled {
		t.Fatal("job importado sem grant permaneceu habilitado")
	}
}

func TestDBRepositoryEnablesSubagentOnlyWithCurrentExactGrant(t *testing.T) {
	repo, userA, _ := setupJobsRepositoryTest(t)
	if err := repo.db.Create(&database.ToolCatalog{
		Name: "subagent", DisplayName: "subagent", Origin: "builtin", AvailabilityStatus: "available",
	}).Error; err != nil {
		t.Fatal(err)
	}
	job := testRepositoryJob("delegado", "Delegado")
	job.Tool = "subagent"
	job.Inputs = map[string]any{"profile": "pesquisa", "prompt": "x"}
	job.Enabled = false
	if err := repo.SaveJob(userA, job); err != nil {
		t.Fatal(err)
	}
	store := jobprofilegrant.NewStore(repo.db)
	config, err := store.CurrentDelegation(userA, job.DatabaseID)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Grant(userA, job.DatabaseID, "pesquisa", config.Fingerprint, "desktop", 0); err != nil {
		t.Fatal(err)
	}
	job.Enabled = true
	if err := repo.SaveJob(userA, job); err != nil {
		t.Fatal(err)
	}
	if !job.Enabled {
		t.Fatal("grant corrente deveria permitir habilitação")
	}
	job.Inputs["profile"] = "programacao"
	if err := repo.SaveJob(userA, job); err != nil {
		t.Fatal(err)
	}
	if job.Enabled {
		t.Fatal("mudança da expressão deveria desabilitar o job atomicamente")
	}
}

func TestDBRepositoryReconcilesUnauthorizedEnabledSubagent(t *testing.T) {
	repo, userA, _ := setupJobsRepositoryTest(t)
	if err := repo.db.Create(&database.ToolCatalog{
		Name: "subagent", DisplayName: "subagent", Origin: "builtin", AvailabilityStatus: "available",
	}).Error; err != nil {
		t.Fatal(err)
	}
	job := testRepositoryJob("legado-habilitado", "Legado")
	job.Tool = "subagent"
	job.Inputs = map[string]any{"profile": "pesquisa", "prompt": "x"}
	job.Enabled = false
	if err := repo.SaveJob(userA, job); err != nil {
		t.Fatal(err)
	}
	if err := repo.db.Model(&database.Job{}).Where("id = ?", job.DatabaseID).
		Updates(map[string]any{"enabled": true, "tool_name": " subagent "}).Error; err != nil {
		t.Fatal(err)
	}
	inherited := testRepositoryJob("legado-herdado", "Legado herdado")
	inherited.Tool = "subagent"
	inherited.Inputs = nil
	inherited.Enabled = false
	if err := repo.SaveJob(userA, inherited); err != nil {
		t.Fatal(err)
	}
	if err := repo.db.Model(&database.Job{}).Where("id = ?", inherited.DatabaseID).
		Updates(map[string]any{"inputs": "", "enabled": true, "tool_name": ""}).Error; err != nil {
		t.Fatal(err)
	}
	if err := repo.ReconcileUnauthorizedJobs(userA); err != nil {
		t.Fatal(err)
	}
	var row database.Job
	if err := repo.db.First(&row, "id = ?", job.DatabaseID).Error; err != nil {
		t.Fatal(err)
	}
	if row.Enabled {
		t.Fatal("reconciliação de startup deveria desabilitar job sem grant")
	}
	row = database.Job{}
	if err := repo.db.First(&row, "id = ?", inherited.DatabaseID).Error; err != nil {
		t.Fatal(err)
	}
	if !row.Enabled {
		t.Fatal("reconciliação deveria preservar job com payload vazio e profile herdado")
	}
}

func TestDBRepositoryDeleteJobPreservesRevokedGrantAudit(t *testing.T) {
	repo, userA, _ := setupJobsRepositoryTest(t)
	if err := repo.db.Create(&database.ToolCatalog{
		Name: "subagent", DisplayName: "subagent", Origin: "builtin", AvailabilityStatus: "available",
	}).Error; err != nil {
		t.Fatal(err)
	}
	job := testRepositoryJob("auditado", "Auditado")
	job.Tool = "subagent"
	job.Inputs = map[string]any{"profile": "pesquisa", "prompt": "x"}
	job.Enabled = false
	if err := repo.SaveJob(userA, job); err != nil {
		t.Fatal(err)
	}
	store := jobprofilegrant.NewStore(repo.db)
	config, _ := store.CurrentDelegation(userA, job.DatabaseID)
	if err := store.Grant(userA, job.DatabaseID, "pesquisa", config.Fingerprint, "desktop", 0); err != nil {
		t.Fatal(err)
	}
	if err := repo.DeleteJob(userA, job.ID); err != nil {
		t.Fatal(err)
	}
	var grant database.JobProfileGrant
	if err := repo.db.Where("job_id = ?", job.DatabaseID).First(&grant).Error; err != nil {
		t.Fatalf("auditoria do grant deveria permanecer: %v", err)
	}
	if grant.RevokedAt == nil {
		t.Fatal("grant preservado deveria estar revogado")
	}
}

func TestDBRepositoryJobsAreScopedByUser(t *testing.T) {
	repo, userA, userB := setupJobsRepositoryTest(t)

	jobA := testRepositoryJob("daily-report", "A")
	if err := repo.SaveJob(userA, jobA); err != nil {
		t.Fatalf("save user A: %v", err)
	}
	jobB := testRepositoryJob("daily-report", "B")
	if err := repo.SaveJob(userB, jobB); err != nil {
		t.Fatalf("save user B: %v", err)
	}

	gotA, err := repo.GetJob(userA, "daily-report")
	if err != nil {
		t.Fatalf("get user A: %v", err)
	}
	gotB, err := repo.GetJob(userB, "daily-report")
	if err != nil {
		t.Fatalf("get user B: %v", err)
	}
	if gotA.Name != "A" || gotB.Name != "B" {
		t.Fatalf("escopo por usuário falhou: A=%q B=%q", gotA.Name, gotB.Name)
	}
}

func TestDBRepositorySaveJobNormalizesPipelineTriggersAndTags(t *testing.T) {
	repo, userA, _ := setupJobsRepositoryTest(t)
	job := testRepositoryJob("sync-jira", "Sync Jira")
	job.Pipeline = "Ops"
	job.Tags = []string{"Ops", "jira", "ops"}
	job.Triggers = []Trigger{{Type: TriggerInterval, Every: "1h"}}

	if err := repo.SaveJob(userA, job); err != nil {
		t.Fatalf("save job: %v", err)
	}
	if job.Pipeline != "ops" {
		t.Fatalf("pipeline normalizada no objeto salvo: got %q, want ops", job.Pipeline)
	}
	if len(job.Tags) != 2 || job.Tags[0] != "ops" || job.Tags[1] != "jira" {
		t.Fatalf("tags normalizadas no objeto salvo: %#v", job.Tags)
	}
	got, err := repo.GetJob(userA, "sync-jira")
	if err != nil {
		t.Fatalf("get job: %v", err)
	}
	if got.Pipeline != "ops" {
		t.Fatalf("pipeline: got %q, want ops", got.Pipeline)
	}
	if len(got.Triggers) != 2 {
		t.Fatalf("triggers: got %d, want interval + manual", len(got.Triggers))
	}
	if len(got.Tags) != 2 || got.Tags[0] != "jira" || got.Tags[1] != "ops" {
		t.Fatalf("tags normalizadas: %#v", got.Tags)
	}
	listed, err := repo.ListJobs(userA, JobFilter{})
	if err != nil {
		t.Fatalf("list jobs: %v", err)
	}
	if len(listed) != 1 || len(listed[0].Tags) != 2 || listed[0].Tags[0] != "jira" || listed[0].Tags[1] != "ops" {
		t.Fatalf("tags normalizadas na listagem: %#v", listed)
	}
}

func TestDBRepositoryKeepsJobEnabledSeparateFromPipelineState(t *testing.T) {
	repo, userA, _ := setupJobsRepositoryTest(t)
	if err := repo.SavePipeline(userA, &Pipeline{Slug: "ops", Name: "Ops", Enabled: false}); err != nil {
		t.Fatalf("save pipeline: %v", err)
	}
	job := testRepositoryJob("sync-jira", "Sync Jira")
	job.Pipeline = "ops"
	job.Enabled = true
	if err := repo.SaveJob(userA, job); err != nil {
		t.Fatalf("save job: %v", err)
	}

	got, err := repo.GetJob(userA, "sync-jira")
	if err != nil {
		t.Fatalf("get job: %v", err)
	}
	if !got.Enabled {
		t.Fatal("job-level enabled flag was folded into disabled pipeline state")
	}
	if got.PipelineEnabled {
		t.Fatal("expected disabled pipeline runtime state to be preserved separately")
	}
}

func TestDBRepositoryRequiresUser(t *testing.T) {
	repo, _, _ := setupJobsRepositoryTest(t)
	err := repo.SaveJob(context.Background(), testRepositoryJob("x", "X"))
	if err != database.ErrUserScopeRequired {
		t.Fatalf("SaveJob sem usuário: got %v, want ErrUserScopeRequired", err)
	}
}

func TestDBRepositorySaveJobCreatesUnresolvedMCPToolForImportedServer(t *testing.T) {
	repo, userA, _ := setupJobsRepositoryTest(t)
	userID := "user-a"
	if err := repo.db.Create(&database.MCPServer{
		UserID: userID,
		Slug:   "jira",
		Name:   "Jira",
	}).Error; err != nil {
		t.Fatalf("seed mcp server: %v", err)
	}
	job := testRepositoryJob("sync-jira", "Sync Jira")
	job.Tool = "mcp_jira__create_issue"
	if err := repo.SaveJob(userA, job); err != nil {
		t.Fatalf("save job with unresolved mcp tool: %v", err)
	}
	var row database.ToolCatalog
	if err := repo.db.Where("name = ?", "mcp_jira__create_issue").First(&row).Error; err != nil {
		t.Fatalf("expected placeholder tool catalog row: %v", err)
	}
	if row.AvailabilityStatus != "unavailable" || row.MCPServerID == nil {
		t.Fatalf("unexpected placeholder row: %#v", row)
	}
	var jobRow database.Job
	if err := repo.db.Where("slug = ?", "sync-jira").First(&jobRow).Error; err != nil {
		t.Fatalf("load job row: %v", err)
	}
	if jobRow.ToolName != "mcp_jira__create_issue" {
		t.Fatalf("job tool_name = %q, want mcp_jira__create_issue", jobRow.ToolName)
	}
	catalog, err := repo.ListToolCatalog(userA)
	if err != nil {
		t.Fatalf("list tool catalog: %v", err)
	}
	found := false
	for _, entry := range catalog {
		if entry.Name == "mcp_jira__create_issue" && entry.Source == "mcp" {
			if entry.AvailabilityStatus != "unavailable" {
				t.Fatalf("placeholder availability = %q, want unavailable", entry.AvailabilityStatus)
			}
			found = true
		}
	}
	if !found {
		t.Fatalf("persistent MCP placeholder hidden from job catalog: %#v", catalog)
	}
}

func TestDBRepositorySaveJobPrefersAttachedAvailableMCPTool(t *testing.T) {
	repo, userA, _ := setupJobsRepositoryTest(t)
	userID := "user-a"
	if err := repo.db.Create(&database.MCPServer{
		UserID: userID,
		Slug:   "jira",
		Name:   "Jira",
	}).Error; err != nil {
		t.Fatalf("seed mcp server: %v", err)
	}
	var server database.MCPServer
	if err := repo.db.Where("user_id = ? AND slug = ?", userID, "jira").First(&server).Error; err != nil {
		t.Fatalf("load server: %v", err)
	}
	detached := database.ToolCatalog{
		UserID:             &userID,
		Name:               "mcp_jira__create_issue",
		DisplayName:        "old",
		Origin:             "mcp_bridge",
		AvailabilityStatus: "unavailable",
	}
	if err := repo.db.Create(&detached).Error; err != nil {
		t.Fatalf("seed detached tool: %v", err)
	}
	attached := database.ToolCatalog{
		UserID:             &userID,
		MCPServerID:        &server.ID,
		Name:               "mcp_jira__create_issue",
		DisplayName:        "new",
		Origin:             "mcp_bridge",
		AvailabilityStatus: "available",
	}
	if err := repo.db.Create(&attached).Error; err != nil {
		t.Fatalf("seed attached tool: %v", err)
	}
	job := testRepositoryJob("sync-jira", "Sync Jira")
	job.Tool = "mcp_jira__create_issue"
	if err := repo.SaveJob(userA, job); err != nil {
		t.Fatalf("save job: %v", err)
	}
	var row database.Job
	if err := repo.db.Where("slug = ?", "sync-jira").First(&row).Error; err != nil {
		t.Fatalf("load job: %v", err)
	}
	if row.ToolCatalogID != attached.ID {
		t.Fatalf("job picked stale tool catalog id %s, want attached %s", row.ToolCatalogID, attached.ID)
	}
}

func TestDBRepositorySaveJobPreservesCreatedByOnUpdate(t *testing.T) {
	repo, userA, _ := setupJobsRepositoryTest(t)
	job := testRepositoryJob("sync-jira", "Sync Jira")
	job.Metadata.CreatedBy = "seed-import"
	if err := repo.SaveJob(userA, job); err != nil {
		t.Fatalf("save initial: %v", err)
	}

	update := testRepositoryJob("sync-jira", "Sync Jira Updated")
	update.Metadata.CreatedBy = "malicious-update"
	if err := repo.SaveJob(userA, update); err != nil {
		t.Fatalf("save update: %v", err)
	}
	got, err := repo.GetJob(userA, "sync-jira")
	if err != nil {
		t.Fatalf("get job: %v", err)
	}
	if got.Metadata.CreatedBy != "seed-import" {
		t.Fatalf("created_by: got %q, want seed-import", got.Metadata.CreatedBy)
	}
}

func TestDBRepositorySaveJobRejectsNilJob(t *testing.T) {
	repo, userA, _ := setupJobsRepositoryTest(t)
	if err := repo.SaveJob(userA, nil); err == nil {
		t.Fatal("expected nil job to return an error")
	}
}

func TestDBRepositoryLogRunMatchesEventTriggerByExpression(t *testing.T) {
	repo, userA, _ := setupJobsRepositoryTest(t)
	job := testRepositoryJob("event-job", "Event Job")
	job.Triggers = []Trigger{
		{Type: TriggerEvent, Listen: "deploy"},
		{Type: TriggerEvent, Listen: "deploy-extra"},
	}
	if err := repo.SaveJob(userA, job); err != nil {
		t.Fatalf("save job: %v", err)
	}
	rl := &RunLog{
		RunID:     "run-event",
		JobID:     "event-job",
		Status:    "completed",
		Trigger:   TriggerInfo{Type: TriggerEvent, Event: "deploy"},
		StartedAt: time.Now(),
	}
	if err := repo.LogRun(userA, rl); err != nil {
		t.Fatalf("log run: %v", err)
	}
	var row database.JobRun
	if err := repo.db.Preload("Trigger").First(&row, "id = ?", "run-event").Error; err != nil {
		t.Fatalf("load run row: %v", err)
	}
	if row.Trigger == nil || row.Trigger.Expression != "deploy" {
		t.Fatalf("trigger expression: %#v", row.Trigger)
	}
}

func TestDBRepositoryTriggerExpressionFollowsTriggerType(t *testing.T) {
	repo, userA, _ := setupJobsRepositoryTest(t)
	job := testRepositoryJob("event-job", "Event Job")
	job.Triggers = []Trigger{{Type: TriggerEvent, Expression: "wrong-cron", Listen: "deploy"}}
	if err := repo.SaveJob(userA, job); err != nil {
		t.Fatalf("save job: %v", err)
	}

	var row database.JobTrigger
	if err := repo.db.Where("type = ?", string(TriggerEvent)).First(&row).Error; err != nil {
		t.Fatalf("load trigger: %v", err)
	}
	if row.Expression != "deploy" {
		t.Fatalf("expression = %q, want deploy", row.Expression)
	}
	if strings.Contains(row.Config, "wrong-cron") {
		t.Fatalf("trigger config kept stale expression field: %s", row.Config)
	}
	rl := &RunLog{
		RunID:     "run-event-extra-expression",
		JobID:     "event-job",
		Status:    "completed",
		Trigger:   TriggerInfo{Type: TriggerEvent, Event: "deploy"},
		StartedAt: time.Now(),
	}
	if err := repo.LogRun(userA, rl); err != nil {
		t.Fatalf("log run: %v", err)
	}
}

func TestDBRepositoryLogRunDisambiguatesEventTriggerByWhen(t *testing.T) {
	repo, userA, _ := setupJobsRepositoryTest(t)
	job := testRepositoryJob("deploy-listeners", "Deploy Listeners")
	job.Triggers = []Trigger{
		{Type: TriggerEvent, Listen: "deploy", When: `{{ eq .event.env "prod" }}`},
		{Type: TriggerEvent, Listen: "deploy", When: `{{ eq .event.env "staging" }}`},
	}
	if err := repo.SaveJob(userA, job); err != nil {
		t.Fatalf("save job: %v", err)
	}
	rl := &RunLog{
		RunID:     "run-staging",
		JobID:     "deploy-listeners",
		Status:    "completed",
		Trigger:   TriggerInfo{Type: TriggerEvent, Event: "deploy", When: `{{ eq .event.env "staging" }}`},
		StartedAt: time.Now(),
	}
	if err := repo.LogRun(userA, rl); err != nil {
		t.Fatalf("log run: %v", err)
	}

	var row database.JobRun
	if err := repo.db.Preload("Trigger").First(&row, "id = ?", "run-staging").Error; err != nil {
		t.Fatalf("load run row: %v", err)
	}
	if row.Trigger == nil || !strings.Contains(row.Trigger.Config, "staging") {
		t.Fatalf("run was linked to wrong trigger: %#v", row.Trigger)
	}
}

func TestDBRepositorySaveJobKeepsDistinctTriggersWithSameExpression(t *testing.T) {
	repo, userA, _ := setupJobsRepositoryTest(t)
	job := testRepositoryJob("deploy-listeners", "Deploy Listeners")
	job.Triggers = []Trigger{
		{Type: TriggerEvent, Listen: "deploy", When: `{{ eq .event.env "prod" }}`},
		{Type: TriggerEvent, Listen: "deploy", When: `{{ eq .event.env "staging" }}`},
	}
	if err := repo.SaveJob(userA, job); err != nil {
		t.Fatalf("save job: %v", err)
	}

	triggers, err := repo.ListTriggers(userA, "deploy-listeners")
	if err != nil {
		t.Fatalf("list triggers: %v", err)
	}
	eventTriggers := 0
	seen := map[string]bool{}
	for _, trigger := range triggers {
		if trigger.Type != TriggerEvent {
			continue
		}
		eventTriggers++
		seen[trigger.When] = true
	}
	if eventTriggers != 2 || !seen[`{{ eq .event.env "prod" }}`] || !seen[`{{ eq .event.env "staging" }}`] {
		t.Fatalf("distinct event triggers were not preserved: %#v", triggers)
	}
}

func TestDBRepositoryJobTriggerIdentityIsUniqueInDatabase(t *testing.T) {
	repo, userA, _ := setupJobsRepositoryTest(t)
	job := testRepositoryJob("unique-trigger-job", "Unique Trigger Job")
	if err := repo.SaveJob(userA, job); err != nil {
		t.Fatalf("save job: %v", err)
	}
	var existing database.JobTrigger
	if err := repo.db.Where("type = ?", string(TriggerManual)).First(&existing).Error; err != nil {
		t.Fatalf("load trigger: %v", err)
	}
	duplicate := existing
	duplicate.ID = ""
	if err := repo.db.Create(&duplicate).Error; err == nil {
		t.Fatal("expected duplicate trigger identity to violate unique index")
	}
}

func TestDBRepositoryLogRunRejectsDuplicateRunID(t *testing.T) {
	repo, userA, _ := setupJobsRepositoryTest(t)
	job := testRepositoryJob("duplicate-run", "Duplicate Run")
	if err := repo.SaveJob(userA, job); err != nil {
		t.Fatalf("save job: %v", err)
	}
	rl := &RunLog{RunID: "run-duplicate", JobID: "duplicate-run", Status: "completed", Trigger: TriggerInfo{Type: TriggerManual}, StartedAt: time.Now()}
	if err := repo.LogRun(userA, rl); err != nil {
		t.Fatalf("log initial run: %v", err)
	}
	duplicate := *rl
	duplicate.Status = "failed"
	if err := repo.LogRun(userA, &duplicate); err == nil {
		t.Fatal("expected duplicate run id to fail instead of overwriting")
	}
	got, err := repo.GetRun(userA, "duplicate-run", "run-duplicate")
	if err != nil {
		t.Fatalf("get run: %v", err)
	}
	if got.Status != "completed" {
		t.Fatalf("duplicate run overwrote original status: got %q", got.Status)
	}
}

func TestDBRepositoryLogRunPersistsOnlyOperationalJSON(t *testing.T) {
	repo, userA, _ := setupJobsRepositoryTest(t)
	job := testRepositoryJob("empty-runtime-json", "Empty Runtime JSON")
	if err := repo.SaveJob(userA, job); err != nil {
		t.Fatalf("save job: %v", err)
	}
	rl := &RunLog{
		RunID:          "run-empty-json",
		JobID:          "empty-runtime-json",
		Status:         "completed",
		Trigger:        TriggerInfo{Type: TriggerManual},
		StartedAt:      time.Now(),
		ResolvedInputs: map[string]any{},
		Output:         map[string]any{},
		EventsEmitted:  []string{},
	}
	if err := repo.LogRun(userA, rl); err != nil {
		t.Fatalf("log run: %v", err)
	}

	got, err := repo.GetRun(userA, "empty-runtime-json", "run-empty-json")
	if err != nil {
		t.Fatalf("get run: %v", err)
	}
	if got.ResolvedInputs != nil {
		t.Fatalf("resolved inputs vieram de job_runs: %#v", got.ResolvedInputs)
	}
	if got.Output != nil {
		t.Fatalf("output veio de job_runs: %#v", got.Output)
	}
	if got.EventsEmitted == nil || len(got.EventsEmitted) != 0 {
		t.Fatalf("events emitted not preserved as empty array: %#v", got.EventsEmitted)
	}
}

func TestDBRepositoryLogRunDoesNotPersistTechnicalPayload(t *testing.T) {
	repo, userA, _ := setupJobsRepositoryTest(t)
	job := testRepositoryJob("redact-run", "Redact Run")
	if err := repo.SaveJob(userA, job); err != nil {
		t.Fatalf("save job: %v", err)
	}
	rl := &RunLog{
		RunID:     "run-redact",
		JobID:     "redact-run",
		Status:    "completed",
		Trigger:   TriggerInfo{Type: TriggerManual},
		StartedAt: time.Now(),
		ResolvedInputs: map[string]any{
			"api_key":    "secret-value",
			"apiKey":     "camel-secret",
			"privateKey": "private-secret",
			"accessKey":  "access-secret",
			"cookie":     "cookie-secret",
			"session_id": "session-secret",
			"jwt":        "jwt-secret",
			"query":      "public",
		},
		Output:        map[string]any{},
		EventsEmitted: []string{},
	}
	if err := repo.LogRun(userA, rl); err != nil {
		t.Fatalf("log run: %v", err)
	}

	for _, column := range []string{"tool_name", "inputs", "output"} {
		if repo.db.Migrator().HasColumn("job_runs", column) {
			t.Fatalf("job_runs ainda expõe coluna técnica %q", column)
		}
	}
}

func TestDBRepositoryHydratesRunTechnicalDetailsFromLedger(t *testing.T) {
	repo, userA, _ := setupJobsRepositoryTest(t)
	job := testRepositoryJob("ledger-run", "Ledger Run")
	if err := repo.SaveJob(userA, job); err != nil {
		t.Fatalf("save job: %v", err)
	}
	run := &RunLog{
		RunID: "run-ledger", JobID: job.ID, Status: "completed",
		Trigger: TriggerInfo{Type: TriggerManual}, StartedAt: time.Now(),
	}
	if err := repo.LogRun(userA, run); err != nil {
		t.Fatalf("log run: %v", err)
	}
	var catalog database.ToolCatalog
	if err := repo.db.Where("name = ?", "test_tool").First(&catalog).Error; err != nil {
		t.Fatalf("get catalog: %v", err)
	}
	resultJSON, err := json.Marshal(tools.ToolResult{
		Content:  `{"answer":42}`,
		Metadata: map[string]any{"source": "ledger"},
	})
	if err != nil {
		t.Fatal(err)
	}
	invocation := database.ToolInvocation{
		UserID: "user-a", ToolCatalogID: catalog.ID,
		OriginType: toolinvocations.OriginJobRun, OriginID: run.RunID,
		ToolCallID: run.RunID + "_tool", Attempt: 1,
		Status: toolinvocations.StatusSucceeded,
		Input:  `{"tool_call":{"function":{"arguments":"{\"query\":\"public\"}"}}}`,
		Output: string(resultJSON), ResultAvailability: "available", QueuedAt: time.Now(),
	}
	if err := repo.db.Create(&invocation).Error; err != nil {
		t.Fatalf("create invocation: %v", err)
	}

	got, err := repo.GetRun(userA, job.ID, run.RunID)
	if err != nil {
		t.Fatalf("get run: %v", err)
	}
	if got.ToolName != "test_tool" || got.ResolvedInputs["query"] != "public" {
		t.Fatalf("detalhes do ledger não hidratados: %#v", got)
	}
	if got.Output["answer"] != float64(42) || got.Output["_meta_source"] != "ledger" {
		t.Fatalf("output do ledger não hidratado: %#v", got.Output)
	}
	if !got.Replayable {
		t.Fatalf("run canônico deveria ser reproduzível: %#v", got)
	}

	t.Run("null com metadados", func(t *testing.T) {
		raw, err := json.Marshal(tools.ToolResult{Content: " null\n", Metadata: map[string]any{"source": "ledger"}})
		if err != nil {
			t.Fatal(err)
		}
		if err := repo.db.Model(&invocation).Update("output", string(raw)).Error; err != nil {
			t.Fatal(err)
		}
		got, err := repo.GetRun(userA, job.ID, run.RunID)
		if err != nil || got.Output["content"] != " null\n" || got.Output["_meta_source"] != "ledger" {
			t.Fatalf("run=%+v erro=%v", got, err)
		}
	})
}

func TestDBRepositoryLogRunPersistsRunEvents(t *testing.T) {
	repo, userA, _ := setupJobsRepositoryTest(t)
	job := testRepositoryJob("run-events", "Run Events")
	if err := repo.SaveJob(userA, job); err != nil {
		t.Fatalf("save job: %v", err)
	}
	rl := &RunLog{
		RunID:     "run-with-events",
		JobID:     "run-events",
		Status:    "failed",
		Trigger:   TriggerInfo{Type: TriggerManual},
		StartedAt: time.Now(),
		RunEvents: []RunEvent{
			{Type: "triggered", Message: "started"},
			{Type: "failed", Message: "failed"},
		},
	}
	if err := repo.LogRun(userA, rl); err != nil {
		t.Fatalf("log run: %v", err)
	}
	events, err := repo.GetRunEvents(userA, "run-with-events")
	if err != nil {
		t.Fatalf("get run events: %v", err)
	}
	if len(events) != 2 || events[0].Type != "triggered" || events[1].Type != "failed" {
		t.Fatalf("unexpected run events: %#v", events)
	}
	timeline, err := repo.ListEvents(userA, EventFilter{})
	if err != nil {
		t.Fatalf("list events: %v", err)
	}
	if len(timeline) != 2 || timeline[0].JobID != "run-events" || timeline[1].JobID != "run-events" {
		t.Fatalf("run events not exposed in public timeline: %#v", timeline)
	}
}

func TestDBRepositoryLogRunEventAssignsMissingSequence(t *testing.T) {
	repo, userA, _ := setupJobsRepositoryTest(t)
	if err := repo.SaveJob(userA, testRepositoryJob("sequenced-events", "Sequenced Events")); err != nil {
		t.Fatalf("save job: %v", err)
	}
	rl := &RunLog{RunID: "run-sequenced", JobID: "sequenced-events", Status: "completed", Trigger: TriggerInfo{Type: TriggerManual}, StartedAt: time.Now()}
	if err := repo.LogRun(userA, rl); err != nil {
		t.Fatalf("log run: %v", err)
	}
	first := &RunEvent{RunID: "run-sequenced", Type: "note", Message: "first"}
	second := &RunEvent{RunID: "run-sequenced", Type: "note", Message: "second"}
	if err := repo.LogRunEvent(userA, first); err != nil {
		t.Fatalf("log first run event: %v", err)
	}
	if err := repo.LogRunEvent(userA, second); err != nil {
		t.Fatalf("log second run event: %v", err)
	}
	events, err := repo.GetRunEvents(userA, "run-sequenced")
	if err != nil {
		t.Fatalf("get run events: %v", err)
	}
	if len(events) != 2 || events[0].Sequence != 1 || events[1].Sequence != 2 {
		t.Fatalf("sequences not assigned monotonically: %#v", events)
	}
	if first.Sequence != 1 || second.Sequence != 2 {
		t.Fatalf("entry sequences not reflected back: first=%d second=%d", first.Sequence, second.Sequence)
	}
}

func TestDBRepositoryLogRunEventRequiresScopedRun(t *testing.T) {
	repo, userA, userB := setupJobsRepositoryTest(t)
	if err := repo.SaveJob(userA, testRepositoryJob("user-a-job", "User A Job")); err != nil {
		t.Fatalf("save user A job: %v", err)
	}
	rl := &RunLog{RunID: "run-user-a", JobID: "user-a-job", Status: "completed", Trigger: TriggerInfo{Type: TriggerManual}, StartedAt: time.Now()}
	if err := repo.LogRun(userA, rl); err != nil {
		t.Fatalf("log run: %v", err)
	}
	err := repo.LogRunEvent(userB, &RunEvent{RunID: "run-user-a", Type: "triggered", Message: "cross user"})
	if err == nil {
		t.Fatal("expected cross-user run event insertion to fail")
	}
	events, err := repo.GetRunEvents(userA, "run-user-a")
	if err != nil {
		t.Fatalf("get run events: %v", err)
	}
	if len(events) != 0 {
		t.Fatalf("cross-user run event was inserted: %#v", events)
	}
}

func TestDBRepositorySaveJobNamesUnknownTool(t *testing.T) {
	repo, userA, _ := setupJobsRepositoryTest(t)
	job := testRepositoryJob("unknown-tool", "Unknown Tool")
	job.Tool = "not_a_real_tool"
	err := repo.SaveJob(userA, job)
	if err == nil || !strings.Contains(err.Error(), "not_a_real_tool") {
		t.Fatalf("expected missing tool error to include tool name, got %v", err)
	}
}

func TestDBRepositoryListEventsReturnsJobSlugAndFiltersByJob(t *testing.T) {
	repo, userA, _ := setupJobsRepositoryTest(t)
	jobA := testRepositoryJob("job-a", "Job A")
	jobB := testRepositoryJob("job-b", "Job B")
	if err := repo.SaveJob(userA, jobA); err != nil {
		t.Fatalf("save job A: %v", err)
	}
	if err := repo.SaveJob(userA, jobB); err != nil {
		t.Fatalf("save job B: %v", err)
	}
	now := time.Now()
	if err := repo.LogEvent(userA, &EventEntry{JobID: "job-a", Timestamp: now, Type: "emitted", Event: "done", Message: "A"}); err != nil {
		t.Fatalf("log event A: %v", err)
	}
	if err := repo.LogEvent(userA, &EventEntry{JobID: "job-b", Timestamp: now.Add(time.Second), Type: "emitted", Event: "done", Message: "B"}); err != nil {
		t.Fatalf("log event B: %v", err)
	}

	got, err := repo.ListEvents(userA, EventFilter{JobID: "job-a"})
	if err != nil {
		t.Fatalf("list events: %v", err)
	}
	if len(got) != 1 {
		t.Fatalf("events count: got %d, want 1", len(got))
	}
	if got[0].JobID != "job-a" || got[0].Message != "A" {
		t.Fatalf("unexpected event: %#v", got[0])
	}
}

func TestDBRepositoryListEventsFiltersByDateRange(t *testing.T) {
	repo, userA, _ := setupJobsRepositoryTest(t)
	job := testRepositoryJob("job-a", "Job A")
	if err := repo.SaveJob(userA, job); err != nil {
		t.Fatalf("save job: %v", err)
	}
	day := time.Date(2026, 5, 13, 10, 0, 0, 0, time.UTC)
	if err := repo.LogEvent(userA, &EventEntry{JobID: "job-a", Timestamp: day.Add(-time.Hour), Type: "emitted", Message: "old"}); err != nil {
		t.Fatalf("log old event: %v", err)
	}
	if err := repo.LogEvent(userA, &EventEntry{JobID: "job-a", Timestamp: day.Add(time.Hour), Type: "emitted", Message: "inside"}); err != nil {
		t.Fatalf("log inside event: %v", err)
	}
	if err := repo.LogEvent(userA, &EventEntry{JobID: "job-a", Timestamp: day.Add(25 * time.Hour), Type: "emitted", Message: "new"}); err != nil {
		t.Fatalf("log new event: %v", err)
	}

	got, err := repo.ListEvents(userA, EventFilter{StartAt: day, EndAt: day.Add(24 * time.Hour)})
	if err != nil {
		t.Fatalf("list events: %v", err)
	}
	if len(got) != 1 || got[0].Message != "inside" {
		t.Fatalf("unexpected events: %#v", got)
	}
}

func TestDBRepositoryGetLastRunsBatch(t *testing.T) {
	repo, userA, _ := setupJobsRepositoryTest(t)
	if err := repo.SaveJob(userA, testRepositoryJob("job-a", "Job A")); err != nil {
		t.Fatalf("save job A: %v", err)
	}
	if err := repo.SaveJob(userA, testRepositoryJob("job-b", "Job B")); err != nil {
		t.Fatalf("save job B: %v", err)
	}
	start := time.Now()
	runs := []RunLog{
		{RunID: "run-a-old", JobID: "job-a", Status: "completed", Trigger: TriggerInfo{Type: TriggerManual}, StartedAt: start},
		{RunID: "run-a-new", JobID: "job-a", Status: "failed", Trigger: TriggerInfo{Type: TriggerManual}, StartedAt: start.Add(time.Hour)},
		{RunID: "run-b", JobID: "job-b", Status: "completed", Trigger: TriggerInfo{Type: TriggerManual}, StartedAt: start.Add(2 * time.Hour)},
	}
	for i := range runs {
		if err := repo.LogRun(userA, &runs[i]); err != nil {
			t.Fatalf("log run %s: %v", runs[i].RunID, err)
		}
	}

	got, err := repo.GetLastRuns(userA, []string{"job-a", "job-b"})
	if err != nil {
		t.Fatalf("get last runs: %v", err)
	}
	if got["job-a"] == nil || got["job-a"].RunID != "run-a-new" {
		t.Fatalf("job-a last run: %#v", got["job-a"])
	}
	if got["job-b"] == nil || got["job-b"].RunID != "run-b" {
		t.Fatalf("job-b last run: %#v", got["job-b"])
	}
}

func TestDBRepositoryListRunsFilterByStatus(t *testing.T) {
	repo, userA, _ := setupJobsRepositoryTest(t)
	if err := repo.SaveJob(userA, testRepositoryJob("filter-status", "Filter Status")); err != nil {
		t.Fatalf("save job: %v", err)
	}
	base := time.Now()
	runs := []RunLog{
		{RunID: "r-completed", JobID: "filter-status", Status: "completed", Trigger: TriggerInfo{Type: TriggerManual}, StartedAt: base},
		{RunID: "r-failed", JobID: "filter-status", Status: "failed", Trigger: TriggerInfo{Type: TriggerManual}, StartedAt: base.Add(time.Minute)},
		{RunID: "r-skipped", JobID: "filter-status", Status: "skipped", Trigger: TriggerInfo{Type: TriggerManual}, StartedAt: base.Add(2 * time.Minute)},
	}
	for i := range runs {
		if err := repo.LogRun(userA, &runs[i]); err != nil {
			t.Fatalf("log run %s: %v", runs[i].RunID, err)
		}
	}

	got, err := repo.ListRuns(userA, "filter-status", RunFilter{Status: []string{"failed"}})
	if err != nil {
		t.Fatalf("list runs: %v", err)
	}
	if len(got) != 1 || got[0].RunID != "r-failed" {
		t.Fatalf("status filter: %#v", got)
	}

	got, err = repo.ListRuns(userA, "filter-status", RunFilter{Status: []string{"failed", "skipped"}})
	if err != nil {
		t.Fatalf("list runs (multi): %v", err)
	}
	if len(got) != 2 {
		t.Fatalf("multi status filter count: got %d want 2", len(got))
	}
}

func TestDBRepositoryListRunsFilterByDateRange(t *testing.T) {
	repo, userA, _ := setupJobsRepositoryTest(t)
	if err := repo.SaveJob(userA, testRepositoryJob("filter-range", "Filter Range")); err != nil {
		t.Fatalf("save job: %v", err)
	}
	day := time.Date(2026, 5, 10, 12, 0, 0, 0, time.UTC)
	runs := []RunLog{
		{RunID: "r-before", JobID: "filter-range", Status: "completed", Trigger: TriggerInfo{Type: TriggerManual}, StartedAt: day.Add(-2 * time.Hour)},
		{RunID: "r-inside", JobID: "filter-range", Status: "completed", Trigger: TriggerInfo{Type: TriggerManual}, StartedAt: day.Add(time.Hour)},
		{RunID: "r-after", JobID: "filter-range", Status: "completed", Trigger: TriggerInfo{Type: TriggerManual}, StartedAt: day.Add(25 * time.Hour)},
	}
	for i := range runs {
		if err := repo.LogRun(userA, &runs[i]); err != nil {
			t.Fatalf("log run %s: %v", runs[i].RunID, err)
		}
	}

	got, err := repo.ListRuns(userA, "filter-range", RunFilter{StartedAfter: day, StartedBefore: day.Add(24 * time.Hour)})
	if err != nil {
		t.Fatalf("list runs: %v", err)
	}
	if len(got) != 1 || got[0].RunID != "r-inside" {
		t.Fatalf("date range filter: %#v", got)
	}
}

func TestDBRepositoryListRunsExcludesDryRunByDefault(t *testing.T) {
	repo, userA, _ := setupJobsRepositoryTest(t)
	if err := repo.SaveJob(userA, testRepositoryJob("filter-dryrun", "Filter DryRun")); err != nil {
		t.Fatalf("save job: %v", err)
	}
	base := time.Now()
	runs := []RunLog{
		{RunID: "r-real", JobID: "filter-dryrun", Status: "completed", Trigger: TriggerInfo{Type: TriggerManual}, StartedAt: base},
		{RunID: "r-dry", JobID: "filter-dryrun", Status: "completed", Trigger: TriggerInfo{Type: TriggerManual}, StartedAt: base.Add(time.Minute), IsDryRun: true},
	}
	for i := range runs {
		if err := repo.LogRun(userA, &runs[i]); err != nil {
			t.Fatalf("log run %s: %v", runs[i].RunID, err)
		}
	}

	got, err := repo.ListRuns(userA, "filter-dryrun", RunFilter{})
	if err != nil {
		t.Fatalf("list runs default: %v", err)
	}
	if len(got) != 1 || got[0].RunID != "r-real" {
		t.Fatalf("default should exclude dry-runs: %#v", got)
	}

	got, err = repo.ListRuns(userA, "filter-dryrun", RunFilter{IncludeDryRun: true})
	if err != nil {
		t.Fatalf("list runs include: %v", err)
	}
	if len(got) != 2 {
		t.Fatalf("include_dry_run: got %d want 2", len(got))
	}
}

func TestDBRepositoryGetRunDetailHydratesEvents(t *testing.T) {
	repo, userA, _ := setupJobsRepositoryTest(t)
	if err := repo.SaveJob(userA, testRepositoryJob("detail-job", "Detail Job")); err != nil {
		t.Fatalf("save job: %v", err)
	}
	rl := &RunLog{
		RunID:     "run-detail",
		JobID:     "detail-job",
		Status:    "failed",
		Trigger:   TriggerInfo{Type: TriggerManual},
		StartedAt: time.Now(),
		RunEvents: []RunEvent{
			{Type: "triggered", Message: "started"},
			{Type: "failed", Message: "boom"},
		},
	}
	if err := repo.LogRun(userA, rl); err != nil {
		t.Fatalf("log run: %v", err)
	}
	if err := repo.LogEvent(userA, &EventEntry{JobID: "detail-job", RunID: "run-detail", Timestamp: time.Now(), Type: "emitted", Event: "fail", Message: "domain fail"}); err != nil {
		t.Fatalf("log event: %v", err)
	}
	if err := repo.LogEvent(userA, &EventEntry{JobID: "detail-job", Timestamp: time.Now(), Type: "emitted", Event: "unrelated", Message: "no run"}); err != nil {
		t.Fatalf("log unrelated event: %v", err)
	}

	detail, err := repo.GetRunDetail(userA, "detail-job", "run-detail")
	if err != nil {
		t.Fatalf("get run detail: %v", err)
	}
	if detail.RunID != "run-detail" || detail.Status != "failed" {
		t.Fatalf("unexpected run log in detail: %#v", detail.RunLog)
	}
	if len(detail.RunEvents) != 2 || detail.RunEvents[0].Sequence != 1 || detail.RunEvents[1].Sequence != 2 {
		t.Fatalf("run events not hydrated ordered: %#v", detail.RunEvents)
	}
	if len(detail.DomainEvents) != 1 {
		t.Fatalf("domain events should include only job_events for run-detail, got %#v", detail.DomainEvents)
	}
	if detail.DomainEvents[0].RunID != "run-detail" || detail.DomainEvents[0].Event != "fail" {
		t.Fatalf("domain event not scoped to run or leaked run timeline event: %#v", detail.DomainEvents[0])
	}
}

func TestDBRepositoryListEventsFilterByRunID(t *testing.T) {
	repo, userA, _ := setupJobsRepositoryTest(t)
	if err := repo.SaveJob(userA, testRepositoryJob("evt-runid", "Evt RunID")); err != nil {
		t.Fatalf("save job: %v", err)
	}
	rl := &RunLog{
		RunID:     "run-x",
		JobID:     "evt-runid",
		Status:    "completed",
		Trigger:   TriggerInfo{Type: TriggerManual},
		StartedAt: time.Now(),
		RunEvents: []RunEvent{{Type: "triggered", Message: "x"}},
	}
	if err := repo.LogRun(userA, rl); err != nil {
		t.Fatalf("log run x: %v", err)
	}
	rl2 := &RunLog{
		RunID:     "run-y",
		JobID:     "evt-runid",
		Status:    "completed",
		Trigger:   TriggerInfo{Type: TriggerManual},
		StartedAt: time.Now().Add(time.Second),
		RunEvents: []RunEvent{{Type: "triggered", Message: "y"}},
	}
	if err := repo.LogRun(userA, rl2); err != nil {
		t.Fatalf("log run y: %v", err)
	}
	if err := repo.LogEvent(userA, &EventEntry{JobID: "evt-runid", RunID: "run-x", Timestamp: time.Now(), Type: "emitted", Event: "x-event", Message: "domain x"}); err != nil {
		t.Fatalf("log domain x: %v", err)
	}
	if err := repo.LogEvent(userA, &EventEntry{JobID: "evt-runid", RunID: "run-y", Timestamp: time.Now(), Type: "emitted", Event: "y-event", Message: "domain y"}); err != nil {
		t.Fatalf("log domain y: %v", err)
	}

	got, err := repo.ListEvents(userA, EventFilter{RunID: "run-x"})
	if err != nil {
		t.Fatalf("list events run-x: %v", err)
	}
	if len(got) == 0 {
		t.Fatalf("expected events for run-x")
	}
	for _, ev := range got {
		if ev.RunID != "run-x" {
			t.Fatalf("run-id filter leaked event from other run: %#v", ev)
		}
	}
}

func TestDBRepositoryCleanRunsExceedingCount(t *testing.T) {
	repo, userA, userB := setupJobsRepositoryTest(t)

	if err := repo.SaveJob(userA, testRepositoryJob("freq-job", "Freq")); err != nil {
		t.Fatalf("save freq-job A: %v", err)
	}
	if err := repo.SaveJob(userA, testRepositoryJob("other-job", "Other")); err != nil {
		t.Fatalf("save other-job A: %v", err)
	}
	if err := repo.SaveJob(userB, testRepositoryJob("freq-job", "Freq B")); err != nil {
		t.Fatalf("save freq-job B: %v", err)
	}

	base := time.Now().Add(-time.Hour)
	logRun := func(ctx context.Context, jobID, runID string, offset time.Duration) {
		t.Helper()
		rl := &RunLog{
			RunID:     runID,
			JobID:     jobID,
			Status:    "completed",
			Trigger:   TriggerInfo{Type: TriggerManual},
			StartedAt: base.Add(offset),
		}
		if err := repo.LogRun(ctx, rl); err != nil {
			t.Fatalf("log run %s: %v", runID, err)
		}
	}

	// freq-job (A): 5 runs — acima do cap de 2.
	for i := 0; i < 5; i++ {
		logRun(userA, "freq-job", fmt.Sprintf("a-freq-%d", i), time.Duration(i)*time.Minute)
	}
	// other-job (A): 2 runs — no limite, não deve perder nada.
	logRun(userA, "other-job", "a-other-0", 0)
	logRun(userA, "other-job", "a-other-1", time.Minute)
	// freq-job (B): 4 runs — não devem ser tocados ao limpar user A.
	for i := 0; i < 4; i++ {
		logRun(userB, "freq-job", fmt.Sprintf("b-freq-%d", i), time.Duration(i)*time.Minute)
	}

	// Evento de timeline no run mais antigo de freq-job (A): deve cascatear.
	if err := repo.db.Create(&database.JobRunEvent{
		UserID:     "user-a",
		JobRunID:   "a-freq-0",
		Sequence:   1,
		OccurredAt: base,
		Type:       "started",
		Message:    "old",
	}).Error; err != nil {
		t.Fatalf("seed run event: %v", err)
	}

	deleted, err := repo.CleanRunsExceedingCount(userA, 2)
	if err != nil {
		t.Fatalf("clean: %v", err)
	}
	// freq-job (A): mantém 2, remove 3. other-job (A): remove 0. Total = 3.
	if deleted != 3 {
		t.Fatalf("deleted = %d, want 3", deleted)
	}

	runsA, err := repo.GetRuns(userA, "freq-job", 100)
	if err != nil {
		t.Fatalf("get freq-job A runs: %v", err)
	}
	if len(runsA) != 2 {
		t.Fatalf("freq-job A runs = %d, want 2", len(runsA))
	}
	// Os mantidos devem ser os mais recentes (a-freq-4 e a-freq-3).
	kept := map[string]bool{}
	for _, r := range runsA {
		kept[r.RunID] = true
	}
	if !kept["a-freq-4"] || !kept["a-freq-3"] {
		t.Fatalf("cap manteve runs errados: %v", kept)
	}

	otherA, err := repo.GetRuns(userA, "other-job", 100)
	if err != nil {
		t.Fatalf("get other-job A runs: %v", err)
	}
	if len(otherA) != 2 {
		t.Fatalf("other-job A runs = %d, want 2 (abaixo do cap)", len(otherA))
	}

	runsB, err := repo.GetRuns(userB, "freq-job", 100)
	if err != nil {
		t.Fatalf("get freq-job B runs: %v", err)
	}
	if len(runsB) != 4 {
		t.Fatalf("freq-job B runs = %d, want 4 (escopo por usuário)", len(runsB))
	}

	// Cascata: o evento do run purgado deve ter sumido.
	var remainingEvents int64
	if err := repo.db.Model(&database.JobRunEvent{}).
		Where("job_run_id = ?", "a-freq-0").Count(&remainingEvents).Error; err != nil {
		t.Fatalf("count run events: %v", err)
	}
	if remainingEvents != 0 {
		t.Fatalf("eventos do run purgado = %d, want 0 (cascata)", remainingEvents)
	}

	// keep <= 0 desativa o cap.
	if d0, err := repo.CleanRunsExceedingCount(userA, 0); err != nil || d0 != 0 {
		t.Fatalf("keep=0 deveria ser noop: deleted=%d err=%v", d0, err)
	}
}

func TestRunRetentionDetachesSurvivingToolInvocationChildrenWithForeignKeys(t *testing.T) {
	for _, mode := range []string{"age", "count"} {
		t.Run(mode, func(t *testing.T) {
			path, err := filepath.Abs(filepath.Join(t.TempDir(), "job-retention.db"))
			if err != nil {
				t.Fatal(err)
			}
			restoreDB := database.SetDB(database.DB(), t.TempDir())
			var initializedDB *gorm.DB
			t.Cleanup(func() {
				if initializedDB != nil {
					if sqlDB, err := initializedDB.DB(); err == nil {
						_ = sqlDB.Close()
					}
				}
				restoreDB()
			})
			if err := database.InitPath(path); err != nil {
				initializedDB = database.DB()
				t.Fatalf("InitPath: %v", err)
			}
			db := database.DB()
			initializedDB = db
			ctx := database.WithUserID(context.Background(), "retention-owner")
			if err := db.Create(&database.User{
				UUIDModel: database.UUIDModel{ID: "retention-owner"}, Username: "retention-owner", PasswordHash: "test",
				Role: database.UserRoleUser, IsActive: true,
			}).Error; err != nil {
				t.Fatal(err)
			}
			tool := database.ToolCatalog{
				UUIDModel: database.UUIDModel{ID: "retention-tool"}, Name: "test_tool", DisplayName: "Retention tool",
				Origin: tools.ToolOriginBuiltin, AvailabilityStatus: tools.ToolAvailabilityAvailable,
			}
			if err := db.Create(&tool).Error; err != nil {
				t.Fatal(err)
			}
			repo := NewDBRepository(db)
			now := time.Now().UTC()
			repo.now = func() time.Time { return now }
			if err := repo.SaveJob(ctx, testRepositoryJob("retention-job", "Retention job")); err != nil {
				t.Fatalf("save job: %v", err)
			}
			logRun := func(runID string, startedAt time.Time) {
				t.Helper()
				if err := repo.LogRun(ctx, &RunLog{
					RunID: runID, JobID: "retention-job", Trigger: TriggerInfo{Type: TriggerManual},
					Status: RunStatusCompleted, QueuedAt: startedAt, StartedAt: startedAt,
					CompletedAt: startedAt.Add(time.Minute),
				}); err != nil {
					t.Fatalf("log run %s: %v", runID, err)
				}
			}
			oldRunID := "retention-old-run"
			logRun(oldRunID, now.Add(-48*time.Hour))
			if mode == "count" {
				logRun("retention-new-run", now.Add(-time.Hour))
			}
			parent := database.ToolInvocation{
				UUIDModel: database.UUIDModel{ID: "retention-parent"}, UserID: "retention-owner", ToolCatalogID: tool.ID,
				OriginType: toolinvocations.OriginJobRun, OriginID: oldRunID, Status: toolinvocations.StatusSucceeded,
				QueuedAt: now.Add(-48 * time.Hour),
			}
			if err := db.Create(&parent).Error; err != nil {
				t.Fatal(err)
			}
			child := database.ToolInvocation{
				UUIDModel: database.UUIDModel{ID: "retention-child"}, UserID: "retention-owner", ToolCatalogID: tool.ID,
				OriginType: toolinvocations.OriginChat, OriginID: "surviving-subagent", ParentInvocationID: &parent.ID,
				Status: toolinvocations.StatusSucceeded, QueuedAt: now.Add(-time.Hour),
			}
			if err := db.Create(&child).Error; err != nil {
				t.Fatal(err)
			}
			if err := db.Exec(`CREATE TRIGGER reject_retention_parent_delete BEFORE DELETE ON tool_invocations
				WHEN OLD.id = 'retention-parent' BEGIN SELECT RAISE(ABORT, 'reject retention parent delete'); END`).Error; err != nil {
				t.Fatal(err)
			}
			clean := func() (int, error) {
				if mode == "age" {
					return repo.CleanOldRuns(ctx, 24*time.Hour)
				}
				return repo.CleanRunsExceedingCount(ctx, 1)
			}
			if _, err := clean(); err == nil {
				t.Fatal("retenção deveria falhar com trigger de regressão")
			}
			var storedChild database.ToolInvocation
			if err := db.First(&storedChild, "id = ?", child.ID).Error; err != nil {
				t.Fatal(err)
			}
			if storedChild.ParentInvocationID == nil || *storedChild.ParentInvocationID != parent.ID {
				t.Fatalf("rollback alterou o vínculo da filha: parent=%v", storedChild.ParentInvocationID)
			}
			var run database.JobRun
			if err := db.First(&run, "id = ?", oldRunID).Error; err != nil {
				t.Fatalf("rollback removeu o run: %v", err)
			}
			if err := db.Exec("DROP TRIGGER reject_retention_parent_delete").Error; err != nil {
				t.Fatal(err)
			}
			deleted, err := clean()
			if err != nil {
				t.Fatalf("retenção: %v", err)
			}
			if deleted != 1 {
				t.Fatalf("runs deleted=%d, want 1", deleted)
			}
			if err := db.First(&storedChild, "id = ?", child.ID).Error; err != nil {
				t.Fatal(err)
			}
			if storedChild.ParentInvocationID != nil {
				t.Fatalf("filha sobrevivente ainda vinculada ao pai removido: %v", *storedChild.ParentInvocationID)
			}
		})
	}
}

func TestDBRepositoryCleanRunsExceedingCountBatchesDeletes(t *testing.T) {
	repo, userA, _ := setupJobsRepositoryTest(t)

	if err := repo.SaveJob(userA, testRepositoryJob("freq-job", "Freq")); err != nil {
		t.Fatalf("save freq-job: %v", err)
	}

	base := time.Now().Add(-time.Hour)
	const totalRuns = sqliteDeleteBatchSize*2 + 25
	for i := 0; i < totalRuns; i++ {
		runID := fmt.Sprintf("batch-run-%04d", i)
		if err := repo.LogRun(userA, &RunLog{
			RunID:     runID,
			JobID:     "freq-job",
			Status:    "completed",
			Trigger:   TriggerInfo{Type: TriggerManual},
			StartedAt: base.Add(time.Duration(i) * time.Second),
		}); err != nil {
			t.Fatalf("log run %s: %v", runID, err)
		}
		if err := repo.db.Create(&database.JobRunEvent{
			UserID:     "user-a",
			JobRunID:   runID,
			Sequence:   1,
			OccurredAt: base.Add(time.Duration(i) * time.Second),
			Type:       "completed",
			Message:    "done",
		}).Error; err != nil {
			t.Fatalf("seed run event %s: %v", runID, err)
		}
	}

	deleted, err := repo.CleanRunsExceedingCount(userA, 2)
	if err != nil {
		t.Fatalf("clean batched runs: %v", err)
	}
	if deleted != totalRuns-2 {
		t.Fatalf("deleted = %d, want %d", deleted, totalRuns-2)
	}

	runs, err := repo.GetRuns(userA, "freq-job", totalRuns)
	if err != nil {
		t.Fatalf("get remaining runs: %v", err)
	}
	if len(runs) != 2 {
		t.Fatalf("remaining runs = %d, want 2", len(runs))
	}

	var remainingEvents int64
	if err := repo.db.Model(&database.JobRunEvent{}).Count(&remainingEvents).Error; err != nil {
		t.Fatalf("count run events: %v", err)
	}
	if remainingEvents != 2 {
		t.Fatalf("remaining run events = %d, want 2", remainingEvents)
	}
}

func TestDBRepositoryCleanOldRunsBatchesDeletes(t *testing.T) {
	repo, userA, _ := setupJobsRepositoryTest(t)

	if err := repo.SaveJob(userA, testRepositoryJob("old-job", "Old")); err != nil {
		t.Fatalf("save old-job: %v", err)
	}

	base := time.Now().Add(-48 * time.Hour)
	const oldRuns = sqliteDeleteBatchSize*2 + 25
	for i := 0; i < oldRuns; i++ {
		runID := fmt.Sprintf("old-batch-run-%04d", i)
		if err := repo.LogRun(userA, &RunLog{
			RunID:     runID,
			JobID:     "old-job",
			Status:    "completed",
			Trigger:   TriggerInfo{Type: TriggerManual},
			StartedAt: base.Add(time.Duration(i) * time.Second),
		}); err != nil {
			t.Fatalf("log old run %s: %v", runID, err)
		}
		if err := repo.db.Create(&database.JobRunEvent{
			UserID:     "user-a",
			JobRunID:   runID,
			Sequence:   1,
			OccurredAt: base.Add(time.Duration(i) * time.Second),
			Type:       "completed",
			Message:    "done",
		}).Error; err != nil {
			t.Fatalf("seed old run event %s: %v", runID, err)
		}
	}

	const recentRuns = 2
	for i := 0; i < recentRuns; i++ {
		runID := fmt.Sprintf("recent-run-%d", i)
		if err := repo.LogRun(userA, &RunLog{
			RunID:     runID,
			JobID:     "old-job",
			Status:    "completed",
			Trigger:   TriggerInfo{Type: TriggerManual},
			StartedAt: time.Now().Add(time.Duration(i) * time.Second),
		}); err != nil {
			t.Fatalf("log recent run %s: %v", runID, err)
		}
		if err := repo.db.Create(&database.JobRunEvent{
			UserID:     "user-a",
			JobRunID:   runID,
			Sequence:   1,
			OccurredAt: time.Now().Add(time.Duration(i) * time.Second),
			Type:       "completed",
			Message:    "done",
		}).Error; err != nil {
			t.Fatalf("seed recent run event %s: %v", runID, err)
		}
	}

	deleted, err := repo.CleanOldRuns(userA, 24*time.Hour)
	if err != nil {
		t.Fatalf("clean old runs in batches: %v", err)
	}
	if deleted != oldRuns {
		t.Fatalf("deleted = %d, want %d", deleted, oldRuns)
	}

	runs, err := repo.GetRuns(userA, "old-job", oldRuns+recentRuns)
	if err != nil {
		t.Fatalf("get remaining runs: %v", err)
	}
	if len(runs) != recentRuns {
		t.Fatalf("remaining runs = %d, want %d", len(runs), recentRuns)
	}

	var remainingEvents int64
	if err := repo.db.Model(&database.JobRunEvent{}).Where("user_id = ?", "user-a").Count(&remainingEvents).Error; err != nil {
		t.Fatalf("count run events: %v", err)
	}
	if remainingEvents != recentRuns {
		t.Fatalf("remaining run events = %d, want %d", remainingEvents, recentRuns)
	}
}

func TestDBRepositoryCleanOldRunsBatchLimitsRowsAndResumes(t *testing.T) {
	repo, userA, _ := setupJobsRepositoryTest(t)
	if err := repo.SaveJob(userA, testRepositoryJob("bounded-old-job", "Bounded old")); err != nil {
		t.Fatal(err)
	}
	base := time.Now().Add(-48 * time.Hour)
	for i := 0; i < retentionBatchSize+7; i++ {
		if err := repo.LogRun(userA, &RunLog{RunID: fmt.Sprintf("bounded-old-%03d", i), JobID: "bounded-old-job", Status: RunStatusCompleted, Trigger: TriggerInfo{Type: TriggerManual}, StartedAt: base.Add(time.Duration(i) * time.Second)}); err != nil {
			t.Fatal(err)
		}
	}
	deleted, more, err := repo.CleanOldRunsBatch(userA, 24*time.Hour, retentionBatchSize)
	if err != nil || deleted != retentionBatchSize || !more {
		t.Fatalf("first retention batch=(%d,%v,%v), want (%d,true,nil)", deleted, more, err, retentionBatchSize)
	}
	var remaining int64
	if err := repo.db.Model(&database.JobRun{}).Where("user_id = ?", "user-a").Count(&remaining).Error; err != nil {
		t.Fatal(err)
	}
	if remaining != 7 {
		t.Fatalf("remaining after first batch=%d, want 7", remaining)
	}
	deleted, more, err = repo.CleanOldRunsBatch(userA, 24*time.Hour, retentionBatchSize)
	if err != nil || deleted != 7 || more {
		t.Fatalf("final retention batch=(%d,%v,%v), want (7,false,nil)", deleted, more, err)
	}
}

func TestDBRepositoryEventRetentionBatchesAreScopedCancelableAndAtomic(t *testing.T) {
	repo, userA, _ := setupJobsRepositoryTest(t)
	old := time.Now().Add(-48 * time.Hour)
	tests := []struct {
		name  string
		table string
		batch func(context.Context, int) (int, bool, error)
		seed  func(string, string, time.Time) error
		count func(string) int64
	}{
		{
			name: "job events", table: "job_events",
			batch: func(ctx context.Context, limit int) (int, bool, error) {
				return repo.CleanOldEventsBatch(ctx, 24*time.Hour, limit)
			},
			seed: func(user, id string, at time.Time) error {
				return repo.db.Create(&database.JobEvent{UUIDModel: database.UUIDModel{ID: id}, UserID: user, OccurredAt: at, Type: "test"}).Error
			},
			count: func(user string) int64 {
				var n int64
				_ = repo.db.Model(&database.JobEvent{}).Where("user_id = ?", user).Count(&n).Error
				return n
			},
		},
		{
			name: "job run events", table: "job_run_events",
			batch: func(ctx context.Context, limit int) (int, bool, error) {
				return repo.CleanOldRunEventsBatch(ctx, 24*time.Hour, limit)
			},
			seed: func(user, id string, at time.Time) error {
				return repo.db.Create(&database.JobRunEvent{UUIDModel: database.UUIDModel{ID: id}, UserID: user, JobRunID: "source-" + id, Sequence: 1, OccurredAt: at, Type: "test"}).Error
			},
			count: func(user string) int64 {
				var n int64
				_ = repo.db.Model(&database.JobRunEvent{}).Where("user_id = ?", user).Count(&n).Error
				return n
			},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			for i := 0; i < 5; i++ {
				if err := tc.seed("user-a", fmt.Sprintf("%s-a-%d", strings.ReplaceAll(tc.name, " ", "-"), i), old.Add(time.Duration(i)*time.Second)); err != nil {
					t.Fatal(err)
				}
			}
			if err := tc.seed("user-b", strings.ReplaceAll(tc.name, " ", "-")+"-b", old); err != nil {
				t.Fatal(err)
			}
			deleted, more, err := tc.batch(userA, 2)
			if err != nil || deleted != 2 || !more {
				t.Fatalf("first batch=(%d,%v,%v), want (2,true,nil)", deleted, more, err)
			}
			if got := tc.count("user-a"); got != 3 {
				t.Fatalf("user-a remaining=%d, want 3", got)
			}
			if got := tc.count("user-b"); got != 1 {
				t.Fatalf("user-b rows=%d, want 1", got)
			}
			deleted, more, err = tc.batch(userA, 2)
			if err != nil || deleted != 2 || !more {
				t.Fatalf("second batch=(%d,%v,%v), want (2,true,nil)", deleted, more, err)
			}
			deleted, more, err = tc.batch(userA, 2)
			if err != nil || deleted != 1 || more {
				t.Fatalf("final batch=(%d,%v,%v), want (1,false,nil)", deleted, more, err)
			}

			if err := tc.seed("user-a", strings.ReplaceAll(tc.name, " ", "-")+"-cancel", old); err != nil {
				t.Fatal(err)
			}
			canceled, cancel := context.WithCancel(userA)
			cancel()
			if _, _, err := tc.batch(canceled, 2); !errors.Is(err, context.Canceled) {
				t.Fatalf("canceled batch error=%v, want context.Canceled", err)
			}
			if got := tc.count("user-a"); got != 1 {
				t.Fatalf("canceled cleanup changed rows; remaining=%d, want 1", got)
			}

			if err := tc.seed("user-a", strings.ReplaceAll(tc.name, " ", "-")+"-rollback", old); err != nil {
				t.Fatal(err)
			}
			trigger := "reject_" + strings.ReplaceAll(tc.name, " ", "_")
			if err := repo.db.Exec("CREATE TRIGGER " + trigger + " BEFORE DELETE ON " + tc.table + " BEGIN SELECT RAISE(ABORT, 'retention rollback'); END").Error; err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = repo.db.Exec("DROP TRIGGER " + trigger).Error })
			deleted, _, err = tc.batch(userA, 2)
			if err == nil || deleted != 0 {
				t.Fatalf("failed delete=(%d,%v), want zero confirmed rows and error", deleted, err)
			}
			if got := tc.count("user-a"); got != 2 {
				t.Fatalf("failed delete changed rows; remaining=%d, want 2", got)
			}
		})
	}
}

func TestDBRepositoryCleanRunsExceedingCountBatchLimitsAndResumes(t *testing.T) {
	repo, userA, userB := setupJobsRepositoryTest(t)
	if err := repo.SaveJob(userA, testRepositoryJob("count-batch-job", "Count batch")); err != nil {
		t.Fatal(err)
	}
	if err := repo.SaveJob(userB, testRepositoryJob("count-batch-job", "Count batch B")); err != nil {
		t.Fatal(err)
	}
	base := time.Now().Add(-time.Hour)
	for i, ctx := range []context.Context{userA, userB} {
		count := 7
		if i == 1 {
			count = 3
		}
		for n := 0; n < count; n++ {
			if err := repo.LogRun(ctx, &RunLog{RunID: fmt.Sprintf("count-batch-%d-%d", i, n), JobID: "count-batch-job", Status: RunStatusCompleted, Trigger: TriggerInfo{Type: TriggerManual}, StartedAt: base.Add(time.Duration(n) * time.Minute)}); err != nil {
				t.Fatal(err)
			}
		}
	}
	deleted, more, err := repo.CleanRunsExceedingCountBatch(userA, 2, 2)
	if err != nil || deleted != 2 || !more {
		t.Fatalf("first count batch=(%d,%v,%v), want (2,true,nil)", deleted, more, err)
	}
	deleted, more, err = repo.CleanRunsExceedingCountBatch(userA, 2, 2)
	if err != nil || deleted != 2 || !more {
		t.Fatalf("second count batch=(%d,%v,%v), want (2,true,nil)", deleted, more, err)
	}
	deleted, more, err = repo.CleanRunsExceedingCountBatch(userA, 2, 2)
	if err != nil || deleted != 1 || more {
		t.Fatalf("final count batch=(%d,%v,%v), want (1,false,nil)", deleted, more, err)
	}
	for _, item := range []struct {
		ctx  context.Context
		want int
	}{{userA, 2}, {userB, 3}} {
		runs, err := repo.GetRuns(item.ctx, "count-batch-job", 20)
		if err != nil || len(runs) != item.want {
			t.Fatalf("retained runs=%d err=%v, want %d", len(runs), err, item.want)
		}
	}
	if err := repo.LogRun(userA, &RunLog{RunID: "count-batch-cancel", JobID: "count-batch-job", Status: RunStatusCompleted, Trigger: TriggerInfo{Type: TriggerManual}, StartedAt: base.Add(-time.Hour)}); err != nil {
		t.Fatal(err)
	}
	canceled, cancel := context.WithCancel(userA)
	cancel()
	if _, _, err := repo.CleanRunsExceedingCountBatch(canceled, 2, 2); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled count batch error=%v, want context.Canceled", err)
	}
	if err := repo.db.Create(&database.JobRunEvent{UserID: "user-a", JobRunID: "count-batch-cancel", Sequence: 1, OccurredAt: base, Type: "preserved-on-rollback"}).Error; err != nil {
		t.Fatal(err)
	}
	if err := repo.db.Exec("CREATE TRIGGER reject_count_batch_run BEFORE DELETE ON job_runs BEGIN SELECT RAISE(ABORT, 'retention rollback'); END").Error; err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = repo.db.Exec("DROP TRIGGER reject_count_batch_run").Error })
	deleted, _, err = repo.CleanRunsExceedingCountBatch(userA, 2, 2)
	if err == nil || deleted != 0 {
		t.Fatalf("rolled back count batch=(%d,%v), want zero confirmed runs and error", deleted, err)
	}
	var preserved int64
	if err := repo.db.Model(&database.JobRunEvent{}).Where("job_run_id = ?", "count-batch-cancel").Count(&preserved).Error; err != nil {
		t.Fatal(err)
	}
	if preserved != 1 {
		t.Fatalf("dependency rows after rollback=%d, want 1", preserved)
	}
}

func testRepositoryJob(id, name string) *Job {
	return &Job{
		ID:      id,
		Name:    name,
		Enabled: true,
		Tool:    "test_tool",
		Triggers: []Trigger{
			{Type: TriggerManual},
		},
	}
}
