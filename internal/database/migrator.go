package database

import (
	"assistente/internal/logging"
	"context"
	"errors"
	"fmt"
	"time"

	"gorm.io/gorm"
)

// errMigrationDeferred sinaliza que uma migração não conseguiu concluir seu
// efeito neste boot mas é SEGURA para retentar: ela NÃO é registrada em
// `schema_migrations` e NÃO aborta o boot — roda de novo no próximo startup.
//
// Usada por passos de limpeza tolerantes a falha que, antes do versionamento,
// rodavam a cada boot até ter sucesso (ex.: `ALTER TABLE ... DROP COLUMN` de
// uma coluna legada num SQLite sem suporte ao comando). Sem este sinal, a
// migração seria gravada na primeira execução e o efeito pendente nunca mais
// seria tentado. Não use para falhas que exigem abortar o boot (ex.: dedup que
// precisa preceder um índice unique) — nesses casos retorne o erro real.
var errMigrationDeferred = errors.New("migração adiada para o próximo boot")

// deferIfErr converte um erro de passo best-effort (ex.: criação/limpeza de
// índice, que NÃO deve abortar o boot) num adiamento: a migração não é
// registrada e é retentada no próximo startup, preservando o comportamento
// pré-versionamento desses passos (rodavam a cada boot até ter sucesso).
// Retorna nil quando não há erro.
//
// Usa errors.Join para preservar TANTO o sentinela `errMigrationDeferred`
// (para `errors.Is`) QUANTO o erro original na cadeia de unwrap (para
// inspeção/`errors.As`).
func deferIfErr(err error) error {
	if err == nil {
		return nil
	}
	return errors.Join(err, errMigrationDeferred)
}

// Versionamento de schema (AEP-0076).
//
// Este arquivo implementa o mecanismo de migrações versionadas do banco.
// Antes dele, o histórico de schema era implícito: AutoMigrate + um punhado
// de migrações custom (UUIDv7, refresh_url→enc, dedup de credenciais, vários
// ensure*Index) rodavam/checavam a CADA boot. Isso reexecutava verificações
// pesadas (ex.: a checagem de UUIDv7) em todo startup e tornava o estado do
// schema difícil de auditar.
//
// Agora cada mudança estrutural é uma `migration` numerada e idempotente,
// registrada na tabela `schema_migrations` (e espelhada em
// `PRAGMA user_version`). Cada migração roda no máximo uma vez por banco.
// `AutoMigrate` permanece responsável por ADIÇÃO de colunas/tabelas novas;
// mudanças estruturais (conversões de tipo, índices, normalizações de dados)
// passam a ser versionadas aqui.

// migrationPhase indica quando uma migração roda em relação ao AutoMigrate.
//
// Algumas migrações precisam rodar ANTES do AutoMigrate (ex.: a conversão
// UUIDv7 reescreve tabelas inteiras e precisa preceder a criação de colunas
// novas; o dedup de credential_entries precisa rodar antes do AutoMigrate
// criar o índice unique (user_id, pattern), senão a criação do índice falha).
// As demais rodam DEPOIS, quando todas as tabelas/colunas já existem (ex.:
// criação de índices auxiliares, normalizações de dados legados).
type migrationPhase int

const (
	phasePreAutoMigrate  migrationPhase = iota // antes do AutoMigrate
	phasePostAutoMigrate                       // depois do AutoMigrate
)

// migration descreve uma mudança estrutural versionada do schema.
type migration struct {
	// Version é o número sequencial e único da migração (>= 1). Define a ordem
	// de aplicação e a chave em `schema_migrations`. NUNCA reutilize ou
	// renumere versões já liberadas — apenas adicione novas ao final.
	Version int
	// Name é um identificador estável e legível (snake_case) registrado em
	// `schema_migrations.name` para auditoria.
	Name string
	// Phase indica se roda antes ou depois do AutoMigrate.
	Phase migrationPhase
	// Run aplica a migração. DEVE ser idempotente: rodar de novo num banco já
	// migrado não pode causar dano (a tabela schema_migrations evita a
	// reexecução no caminho feliz, mas idempotência é a rede de segurança
	// contra crash entre aplicar e registrar).
	Run func(*gorm.DB) error
	// DetectApplied (opcional) inspeciona o banco e retorna true quando um
	// banco LEGADO (anterior ao versionamento) já possui esta migração
	// aplicada. Quando retorna true e a migração ainda não está registrada,
	// ela é marcada como aplicada SEM reexecutar `Run`. É o que evita
	// reexecutar migrações pesadas/destrutivas (ex.: UUIDv7) em bancos que já
	// passaram por elas no fluxo antigo de boot. Para migrações idempotentes
	// e baratas, pode ser deixada nil — elas simplesmente rodam uma vez sob o
	// novo mecanismo e são registradas.
	DetectApplied func(*gorm.DB) (bool, error)
}

// schemaMigrations é a lista ORDENADA (por Version crescente) de todas as
// migrações versionadas. Para adicionar uma migração nova, acrescente uma
// entrada ao final com a próxima Version livre.
//
// IMPORTANTE — bancos pré-existentes: as migrações v1..v9 abaixo encapsulam
// as migrações custom que JÁ existiam no boot antigo. Todas são idempotentes
// e auto-detectam seu estado, então rodar uma vez sob o novo mecanismo num
// banco legado é seguro. A migração mais pesada (UUIDv7) ainda traz um
// DetectApplied para ser apenas MARCADA como aplicada em bancos que já
// estavam em UUID, sem reexecutar a reescrita de tabelas.
var schemaMigrations = []migration{
	{
		Version: 1,
		Name:    "uuidv7_id_migration",
		Phase:   phasePreAutoMigrate,
		Run:     func(*gorm.DB) error { return migrateToUUIDv7() },
		// Banco legado já em UUIDv7 (id TEXT) é marcado sem reexecutar a
		// reescrita big-bang. Banco novo (sem a tabela) deixa `Run` rodar,
		// onde a conversão é no-op.
		DetectApplied: uuidMigrationAlreadyApplied,
	},
	{
		Version: 2,
		Name:    "dedup_credential_entries_pre_unique",
		Phase:   phasePreAutoMigrate,
		Run:     func(*gorm.DB) error { return dedupCredentialEntriesBeforeMigrate() },
	},
	{
		Version: 3,
		Name:    "task_note_external_unique_index",
		Phase:   phasePostAutoMigrate,
		Run:     func(*gorm.DB) error { return deferIfErr(ensureTaskNoteExternalUniqueIndex()) },
	},
	{
		Version: 4,
		Name:    "task_list_user_slug_unique_index",
		Phase:   phasePostAutoMigrate,
		Run:     func(*gorm.DB) error { return deferIfErr(ensureTaskListSlugUniqueIndex()) },
	},
	{
		Version: 5,
		Name:    "chat_message_window_indexes",
		Phase:   phasePostAutoMigrate,
		Run:     func(*gorm.DB) error { return deferIfErr(ensureChatMessageWindowIndex()) },
	},
	{
		Version: 6,
		Name:    "credential_entry_legacy_index_cleanup",
		Phase:   phasePostAutoMigrate,
		Run:     func(*gorm.DB) error { return deferIfErr(ensureCredentialEntryUserPatternIndex()) },
	},
	{
		Version: 7,
		Name:    "username_case_insensitive",
		Phase:   phasePostAutoMigrate,
		// A função decide a severidade: erros de NORMALIZAÇÃO de dados (scan,
		// colisão, UPDATE) são reais e abortam o boot (não registram → retry);
		// apenas a falha de CREATE INDEX vem como errMigrationDeferred (adia
		// sem abortar). Por isso NÃO usamos deferIfErr aqui.
		Run: func(*gorm.DB) error { return ensureUsernameCaseInsensitive() },
	},
	{
		Version: 8,
		Name:    "normalize_summarizing_in_progress_bool",
		Phase:   phasePostAutoMigrate,
		Run: func(database *gorm.DB) error {
			// SQLite guarda bool como INTEGER; valores corrompidos (ex.: 4)
			// quebram o Scan do GORM. Normaliza para 0/1.
			return database.Exec(`UPDATE conversations SET summarizing_in_progress = CASE WHEN summarizing_in_progress > 0 THEN 1 ELSE 0 END WHERE summarizing_in_progress NOT IN (0, 1)`).Error
		},
	},
	{
		Version: 9,
		Name:    "refresh_url_to_enc",
		Phase:   phasePostAutoMigrate,
		Run:     func(*gorm.DB) error { return migrateRefreshURLToEnc() },
	},
	{
		Version: 10,
		Name:    "acp_session_user_id_not_null",
		// PRÉ: o AutoMigrate aplica o NOT NULL recriando a tabela, e a cópia
		// das linhas quebra se alguma tiver user_id nulo.
		Phase: phasePreAutoMigrate,
		Run:   normalizeACPSessionUserID,
	},
	{
		Version: 11,
		Name:    "drop_acp_session_prompt_prefix_hash",
		// PÓS: o campo saiu do model, então o AutoMigrate não recria a coluna
		// e o drop pode acontecer com a tabela já no formato novo.
		Phase: phasePostAutoMigrate,
		Run:   dropACPSessionPromptPrefixHash,
	},
	{
		Version: 12,
		Name:    "acp_providers_single_type",
		// PÓS: a conversão grava na coluna acp_agent_id, que é o AutoMigrate
		// quem acrescenta.
		Phase: phasePostAutoMigrate,
		Run:   migrateAgentProvidersToSingleType,
	},
	{
		Version: 13,
		Name:    "chat_message_pinned_index",
		// PÓS: AutoMigrate cria a coluna pinned antes do índice de listagem.
		Phase: phasePostAutoMigrate,
		Run: func(database *gorm.DB) error {
			return deferIfErr(database.Exec(`CREATE INDEX IF NOT EXISTS idx_chat_messages_conversation_pinned_created ON chat_messages (conversation_id, pinned, created_at, id)`).Error)
		},
	},
	{
		Version: 14,
		Name:    "task_pagination_indexes",
		Phase:   phasePostAutoMigrate,
		Run: func(database *gorm.DB) error {
			return deferIfErr(ensureTaskPaginationIndexes(database))
		},
	},
	{
		Version: 15,
		Name:    "task_note_pagination_indexes",
		Phase:   phasePostAutoMigrate,
		Run: func(database *gorm.DB) error {
			return deferIfErr(ensureTaskNotePaginationIndexes(database))
		},
	},
	{
		Version: 16,
		Name:    "job_profile_grants_epochs_and_reconciliation",
		Phase:   phasePostAutoMigrate,
		Run: func(database *gorm.DB) error {
			statements := []string{
				`DROP INDEX IF EXISTS ux_job_profile_grants_exact`,
				`CREATE UNIQUE INDEX IF NOT EXISTS ux_job_profile_grants_generation ON job_profile_grants (user_id, job_id, target_profile_slug, delegation_fingerprint, generation)`,
				`CREATE UNIQUE INDEX IF NOT EXISTS ux_job_profile_grants_active ON job_profile_grants (user_id, job_id, target_profile_slug, delegation_fingerprint) WHERE revoked_at IS NULL`,
				`UPDATE jobs
				    SET enabled = 0
				  WHERE enabled = 1
				    AND (
				      trim(tool_name) = 'subagent'
				      OR (
				        trim(tool_name) = ''
				        AND EXISTS (
				          SELECT 1 FROM tool_catalog
				           WHERE tool_catalog.id = jobs.tool_catalog_id
				             AND trim(tool_catalog.name) = 'subagent'
				        )
				      )
				    )
				    AND json_type(CASE WHEN json_valid(inputs) THEN inputs ELSE '{}' END, '$.profile') = 'text'
				    AND trim(json_extract(CASE WHEN json_valid(inputs) THEN inputs ELSE '{}' END, '$.profile')) <> ''`,
			}
			for _, statement := range statements {
				if err := database.Exec(statement).Error; err != nil {
					return err
				}
			}
			return nil
		},
	},
	{
		Version: 17,
		Name:    "hydration_tasklist_query_indexes",
		Phase:   phasePostAutoMigrate,
		Run: func(database *gorm.DB) error {
			return deferIfErr(ensureHydrationAndTaskListIndexes(database))
		},
	},
	{
		Version: 18,
		Name:    "tool_invocations_canonical_backfill",
		Phase:   phasePostAutoMigrate,
		Run:     migrateToolLedgerBackfill,
	},
	{
		Version: 19,
		Name:    "tool_invocations_physical_cutover",
		Phase:   phasePostAutoMigrate,
		Run:     migrateToolLedgerPhysicalCutover,
	},
	{
		Version: 20,
		Name:    "tool_invocations_model_call_projection",
		// PÓS: AutoMigrate adiciona as colunas materializadas antes do backfill
		// e da criação dos índices parciais.
		Phase: phasePostAutoMigrate,
		Run:   migrateToolModelCallProjection,
	},
	{
		Version: 21,
		Name:    "command_storage_initial",
		Phase:   phasePostAutoMigrate,
		// O host compõe os repositories sem criar ciclo database → credentials
		// → database. Sem essa composição, comandos permanecem indisponíveis.
		Run: func(*gorm.DB) error { return errMigrationDeferred },
	},
	{
		Version: 22,
		Name:    "command_envelope_ownership",
		Phase:   phasePostAutoMigrate,
		Run:     func(*gorm.DB) error { return errMigrationDeferred },
	},
	{
		Version: 23,
		Name:    "command_config_complete",
		Phase:   phasePostAutoMigrate,
		Run:     func(*gorm.DB) error { return errMigrationDeferred },
	},
	{
		Version: 24,
		Name:    "command_activation_durable",
		Phase:   phasePostAutoMigrate,
		Run:     func(*gorm.DB) error { return errMigrationDeferred },
	},
	{
		Version: 25,
		Name:    "command_job_queued_at_backfill",
		Phase:   phasePreAutoMigrate,
		Run:     migrateCommandJobQueuedAt,
	},
	{
		Version: 26,
		Name:    "external_identity_mapping",
		Phase:   phasePostAutoMigrate,
		Run:     migrateExternalIdentityMapping,
	},
	{
		Version: 27,
		Name:    "command_job_activation_consumer",
		Phase:   phasePostAutoMigrate,
		Run:     func(*gorm.DB) error { return errMigrationDeferred },
	},
	{
		Version: 28,
		Name:    "command_config_import_audit",
		Phase:   phasePostAutoMigrate,
		Run:     func(*gorm.DB) error { return errMigrationDeferred },
	},
	{
		Version: 29,
		Name:    "command_process_generations",
		Phase:   phasePostAutoMigrate,
		Run:     func(*gorm.DB) error { return errMigrationDeferred },
	},
	{
		Version: 30,
		Name:    "chat_message_durable_revisions",
		Phase:   phasePostAutoMigrate,
		Run: func(database *gorm.DB) error {
			// The deferred v19 cutover rebuilds chat_messages. Installing
			// triggers before it completes would silently lose them later.
			applied, err := appliedMigrationVersions(database)
			if err != nil {
				return err
			}
			if !applied[19] {
				return errMigrationDeferred
			}
			return MigrateMessageRevisions(database)
		},
	},
	{
		Version: 31,
		Name:    "external_identity_admin_audit",
		Phase:   phasePostAutoMigrate,
		Run:     MigrateExternalIdentityAdminAudit,
	},
	{
		Version: 32,
		Name:    "command_decision_external_token_context",
		Phase:   phasePostAutoMigrate,
		// commandbootstrap valida/reconstrói as receipts e confirma a migração
		// pela porta transacional, depois que o host compõe os repositories.
		Run: func(*gorm.DB) error { return errMigrationDeferred },
	},
	{
		Version: 33,
		Name:    "llm_model_compatibility_state",
		Phase:   phasePostAutoMigrate,
		Run:     MigrateLLMModelCapabilities,
	},
	{
		Version: 34,
		Name:    "llm_provider_error_family_compatibility_revision",
		Phase:   phasePostAutoMigrate,
		Run:     MigrateLLMProviderErrorFamilyRevisionGuard,
	},
	{
		Version: 35,
		Name:    "llm_provider_legacy_error_families",
		Phase:   phasePostAutoMigrate,
		Run:     MigrateLLMProviderLegacyErrorFamilies,
	},
	{
		Version: 36,
		Name:    "tool_invocation_parent_retention_index",
		Phase:   phasePostAutoMigrate,
		Run: func(database *gorm.DB) error {
			return deferIfErr(ensureToolInvocationParentRetentionIndex(database))
		},
	},
	{
		Version: 37,
		Name:    "job_run_retention_index",
		Phase:   phasePostAutoMigrate,
		Run: func(database *gorm.DB) error {
			return deferIfErr(ensureJobRunRetentionIndex(database))
		},
	},
	{
		Version: 38,
		Name:    "tool_invocation_orphan_scan_index",
		Phase:   phasePostAutoMigrate,
		Run: func(db *gorm.DB) error {
			return deferIfErr(ensureToolInvocationOrphanScanIndex(db))
		},
	},
	{
		Version: 39,
		Name:    "chat_tool_invocation_links",
		Phase:   phasePostAutoMigrate,
		Run:     migrateChatToolLinks,
	},
	{Version: 40, Name: "llm_model_exact_remote_ids", Phase: phasePostAutoMigrate, Run: migrateLLMModelExactIDs},
	{Version: 41, Name: "chat_turns_and_attempts", Phase: phasePostAutoMigrate, Run: func(database *gorm.DB) error {
		// A v19 pode aguardar adoção do usuário e reconstruir chat_messages.
		// Não instalar FKs/gatilhos nem capturar representantes antes desse corte.
		applied, err := appliedMigrationVersions(database)
		if err != nil {
			return err
		}
		if !applied[19] {
			return errMigrationDeferred
		}
		return MigrateChatTurns(database)
	}},
	{Version: 42, Name: "chat_turn_execution_leases", Phase: phasePostAutoMigrate, Run: func(database *gorm.DB) error {
		applied, err := appliedMigrationVersions(database)
		if err != nil {
			return err
		}
		if !applied[41] {
			return errMigrationDeferred
		}
		return migrateChatTurnLeases(database)
	}},
	{Version: 43, Name: "chat_timeline_storage_versions", Phase: phasePostAutoMigrate, Run: func(database *gorm.DB) error {
		applied, err := appliedMigrationVersions(database)
		if err != nil {
			return err
		}
		if !applied[42] {
			return errMigrationDeferred
		}
		return migrateChatTimelineVersions(database)
	}},
	{Version: 44, Name: "chat_execution_content_provenance", Phase: phasePostAutoMigrate, Run: func(database *gorm.DB) error {
		applied, err := appliedMigrationVersions(database)
		if err != nil {
			return err
		}
		if !applied[43] {
			return errMigrationDeferred
		}
		return MigrateChatExecutionContent(database)
	}},
	{Version: 45, Name: "chat_audio_attachments", Phase: phasePostAutoMigrate, Run: func(database *gorm.DB) error {
		applied, err := appliedMigrationVersions(database)
		if err != nil {
			return err
		}
		if !applied[44] {
			return errMigrationDeferred
		}
		return MigrateChatAudioAttachments(database)
	}},
	{Version: 46, Name: "chat_media_attachments", Phase: phasePostAutoMigrate, Run: func(database *gorm.DB) error {
		applied, err := appliedMigrationVersions(database)
		if err != nil {
			return err
		}
		if !applied[45] {
			return errMigrationDeferred
		}
		return MigrateChatMediaAttachments(database)
	}},
	{Version: 47, Name: "llm_provider_slugs", Phase: phasePostAutoMigrate, Run: migrateProviderSlugs},
	{Version: 48, Name: "plugin_provider_delete_binding", Phase: phasePostAutoMigrate, Run: installProviderBindingCleanup},
	{Version: 49, Name: "command_outbox_retention_indexes", Phase: phasePostAutoMigrate, Run: func(*gorm.DB) error { return errMigrationDeferred }},
	{Version: 50, Name: "shared_plugin_provider_bindings", Phase: phasePostAutoMigrate, Run: func(db *gorm.DB) error {
		// AutoMigrate já criou o índice único parcial para o fornecedor. Liberar múltiplos consumidores.
		if !db.Migrator().HasIndex(&PluginProviderBinding{}, "ux_plugin_provider_source") {
			return errMigrationDeferred
		}
		return db.Exec("DROP INDEX IF EXISTS idx_plugin_provider_bindings_provider_id").Error
	}},
	{Version: 51, Name: "shared_plugin_mcp_bindings", Phase: phasePostAutoMigrate, Run: func(db *gorm.DB) error {
		if !db.Migrator().HasIndex(&PluginMCPBinding{}, "ux_plugin_mcp_source") {
			return errMigrationDeferred
		}
		return db.Exec("DROP INDEX IF EXISTS idx_plugin_mcp_bindings_server_id").Error
	}},
	{Version: 52, Name: "plugin_manifest_descriptions", Phase: phasePostAutoMigrate, Run: backfillPluginDescriptions},
	{Version: 53, Name: "plugin_mcp_data", Phase: phasePostAutoMigrate, Run: func(db *gorm.DB) error {
		if !db.Migrator().HasTable(&PluginMCPData{}) || !db.Migrator().HasTable(&PluginMCPBinding{}) || !db.Migrator().HasTable(&MCPServer{}) || !db.Migrator().HasTable(&PluginInstallation{}) {
			return errMigrationDeferred
		}
		return db.Exec(`INSERT INTO plugin_mcp_data (installation_id,component_key,user_id,origin,package_name,volume_id,state)
			SELECT b.installation_id,b.component_key,p.user_id,p.origin,p.name,s.id,'bound'
			FROM plugin_mcp_bindings b JOIN plugin_installations p ON p.id=b.installation_id JOIN mcp_servers s ON s.id=b.server_id AND s.user_id=p.user_id
			WHERE s.transport='plugin-stdio' ON CONFLICT(installation_id,component_key) DO NOTHING`).Error
	}},
	{Version: 54, Name: "task_status_updated_at_index", Phase: phasePostAutoMigrate, Run: func(db *gorm.DB) error {
		if !db.Migrator().HasTable(&Task{}) {
			return errMigrationDeferred
		}
		return deferIfErr(db.Exec(`CREATE INDEX IF NOT EXISTS idx_tasks_list_status_updated_id ON tasks (task_list_id, status_id, updated_at, id)`).Error)
	}},
	{Version: 55, Name: "chat_conversation_writers", Phase: phasePostAutoMigrate, Run: migrateChatConversationWriters},
	{Version: 56, Name: "subagent_delivery_message_guard", Phase: phasePostAutoMigrate, Run: migrateSubagentDeliveryMessageGuard},
	{Version: 57, Name: "chat_message_activity_index", Phase: phasePostAutoMigrate, Run: migrateChatMessageActivityIndex},
}

// runMigrations aplica, na ordem de Version, todas as migrações da fase
// indicada que ainda não constam em `schema_migrations`. Usa a lista global
// `schemaMigrations`.
func runMigrations(database *gorm.DB, phase migrationPhase) error {
	return runMigrationList(database, phase, schemaMigrations)
}

// runMigrationList é a implementação testável de runMigrations: recebe a lista
// de migrações explicitamente para permitir testes determinísticos do
// mecanismo (ordem, idempotência, DetectApplied, parada em erro).
//
// Contrato de atomicidade: a aplicação de uma migração e o seu registro em
// `schema_migrations` NÃO compartilham uma transação única (várias migrações
// — ex.: UUIDv7 — gerenciam transações próprias). Como toda migração é
// idempotente, um crash entre aplicar e registrar apenas faz a migração rodar
// de novo no próximo boot, sem dano.
func runMigrationList(database *gorm.DB, phase migrationPhase, migrations []migration) error {
	if database == nil {
		return nil
	}
	// Validação barata: a lista DEVE estar com Version estritamente crescente
	// (logo, sem duplicatas). O loop aplica na ordem do slice; sem esta checagem,
	// editar `schemaMigrations` fora de ordem (ou passar uma lista arbitrária)
	// aplicaria versões fora de sequência silenciosamente, quebrando a premissa
	// de aplicação sequencial (e a contiguidade de user_version).
	for i := 1; i < len(migrations); i++ {
		if migrations[i].Version <= migrations[i-1].Version {
			return fmt.Errorf("lista de migrações fora de ordem ou com versão duplicada: v%d (índice %d) não é maior que v%d (índice %d)",
				migrations[i].Version, i, migrations[i-1].Version, i-1)
		}
	}
	if err := ensureSchemaMigrationsTable(database); err != nil {
		return err
	}
	applied, err := appliedMigrationVersions(database)
	if err != nil {
		return err
	}

	for _, m := range migrations {
		if m.Phase != phase {
			continue
		}
		if applied[m.Version] {
			continue
		}

		if m.DetectApplied != nil {
			alreadyApplied, derr := m.DetectApplied(database)
			if derr != nil {
				return fmt.Errorf("detectar estado da migração %d (%s): %w", m.Version, m.Name, derr)
			}
			if alreadyApplied {
				if rerr := recordMigration(database, m); rerr != nil {
					return rerr
				}
				logging.Infof(context.Background(), "database.migrator", "[Migration] v%d %q já presente em banco legado — marcada como aplicada sem reexecutar", m.Version, m.Name)
				continue
			}
		}

		if m.Run != nil {
			if rerr := m.Run(database); rerr != nil {
				// Adiamento: efeito incompleto mas seguro para retentar. NÃO
				// registra nem aborta o boot — a migração roda de novo no
				// próximo startup. Versões seguintes ainda rodam (continue), o
				// que pode deixar um buraco no prefixo registrado; por isso
				// user_version reflete a maior versão CONTÍGUA (ver
				// syncUserVersion), não saltando à frente da pendente.
				if errors.Is(rerr, errMigrationDeferred) {
					logging.Warnf(context.Background(), "database.migrator", "[Migration] v%d %q adiada — será retentada no próximo boot: %v", m.Version, m.Name, rerr)
					continue
				}
				return fmt.Errorf("aplicar migração %d (%s): %w", m.Version, m.Name, rerr)
			}
		}
		if rerr := recordMigration(database, m); rerr != nil {
			return rerr
		}
		logging.Infof(context.Background(), "database.migrator", "[Migration] v%d %q aplicada", m.Version, m.Name)
	}

	return nil
}

// ensureSchemaMigrationsTable cria a tabela de controle de versões, se ausente.
func ensureSchemaMigrationsTable(database *gorm.DB) error {
	if err := database.Exec(`CREATE TABLE IF NOT EXISTS schema_migrations (
		version    INTEGER PRIMARY KEY,
		name       TEXT NOT NULL,
		applied_at DATETIME NOT NULL
	)`).Error; err != nil {
		return fmt.Errorf("criar tabela schema_migrations: %w", err)
	}
	return nil
}

// appliedMigrationVersions lê o conjunto de versões já aplicadas.
func appliedMigrationVersions(database *gorm.DB) (map[int]bool, error) {
	var versions []int
	if err := database.Raw(`SELECT version FROM schema_migrations`).Scan(&versions).Error; err != nil {
		return nil, fmt.Errorf("ler schema_migrations: %w", err)
	}
	set := make(map[int]bool, len(versions))
	for _, v := range versions {
		set[v] = true
	}
	return set, nil
}

// recordMigration registra a migração como aplicada e espelha a maior versão
// CONTÍGUA em PRAGMA user_version (inspeção rápida via `sqlite3 ... 'PRAGMA
// user_version'` sem precisar ler a tabela). INSERT OR IGNORE torna o registro
// idempotente caso a versão já exista.
func recordMigration(database *gorm.DB, m migration) error {
	if err := database.Exec(
		`INSERT OR IGNORE INTO schema_migrations (version, name, applied_at) VALUES (?, ?, ?)`,
		m.Version, m.Name, time.Now().UTC(),
	).Error; err != nil {
		return fmt.Errorf("registrar migração %d (%s): %w", m.Version, m.Name, err)
	}
	return syncUserVersion(database)
}

// syncUserVersion ajusta PRAGMA user_version para a maior versão CONTÍGUA
// aplicada (o maior N tal que 1..N estão todos registrados em
// schema_migrations, sem buracos). user_version é um espelho informativo; a
// fonte de verdade é a tabela schema_migrations.
//
// Por que contíguo (e não MAX): uma migração adiada (errMigrationDeferred) não
// é registrada, mas as versões seguintes seguem rodando e SÃO registradas — o
// que pode deixar um buraco (ex.: v4 registrada com v3 pendente). Espelhar
// MAX(version) faria user_version "pular" à frente de uma migração anterior
// ainda pendente, enfraquecendo a leitura rápida de "schema está na versão N".
// Refletindo apenas o prefixo contíguo, user_version trava na maior versão sem
// buraco, sinalizando que há migração anterior pendente; ele avança assim que o
// adiamento é resolvido no próximo boot. Buracos permanecem visíveis (e
// auditáveis) na tabela schema_migrations.
func syncUserVersion(database *gorm.DB) error {
	var versions []int
	if err := database.Raw(`SELECT version FROM schema_migrations ORDER BY version`).Scan(&versions).Error; err != nil {
		return fmt.Errorf("ler versões aplicadas: %w", err)
	}
	contiguous := 0
	for _, v := range versions {
		if v == contiguous+1 {
			contiguous = v
		} else if v > contiguous+1 {
			break // buraco: para no fim do prefixo contíguo
		}
	}
	// user_version não aceita placeholder; contiguous é int controlado por nós,
	// então a interpolação é segura.
	if err := database.Exec(fmt.Sprintf("PRAGMA user_version = %d", contiguous)).Error; err != nil {
		return fmt.Errorf("atualizar user_version: %w", err)
	}
	return nil
}

// uuidMigrationAlreadyApplied detecta se um banco legado já está em UUIDv7,
// permitindo marcar a migração v1 como aplicada sem reexecutar a reescrita de
// tabelas. Retorna:
//   - false quando a tabela `conversations` não existe (banco novo): deixa o
//     Run rodar — a conversão é no-op nesse caso e registra a versão;
//   - false quando `conversations.id` ainda é INTEGER (banco legado por
//     migrar): o Run executa a conversão real;
//   - true quando `conversations.id` já é TEXT (banco já migrado): marca como
//     aplicada sem trabalho pesado.
func uuidMigrationAlreadyApplied(database *gorm.DB) (bool, error) {
	sqlDB, err := database.DB()
	if err != nil {
		return false, err
	}
	var count int
	if err := sqlDB.QueryRow(`SELECT count(*) FROM sqlite_master WHERE type='table' AND name='conversations'`).Scan(&count); err != nil {
		return false, err
	}
	if count == 0 {
		return false, nil
	}
	needed, err := isUUIDMigrationNeeded(sqlDB)
	if err != nil {
		return false, err
	}
	return !needed, nil
}
