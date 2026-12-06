package database

import (
	"assistente/internal/logging"
	"context"
	"errors"
	"fmt"
	"io"
	stdlog "log"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"assistente/internal/configdir"

	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

var db *gorm.DB

// Fixtures isoladas substituem a raiz do registro junto com o singleton.
var testRegistryRoot string

// A adoção e a retomada de migrações formam uma única sequência de bootstrap.
var legacyAdoptionMu sync.Mutex

// dbPath guarda o caminho absoluto do arquivo SQLite resolvido em Init().
// Usado pela manutenção física (maintenance.go) para medir tamanho em disco.
var dbPath string

// gormLogLevel controla o nível de log do GORM. Padrão: Warn.
// Use SetLogLevel(logger.Silent) para silenciar completamente (ex.: CLI sem --verbose).
var gormLogLevel = logger.Warn
var gormLogOutput io.Writer

// SetLogLevel define o nível de log do GORM antes de Init().
func SetLogLevel(level logger.LogLevel) {
	gormLogLevel = level
}

// SetLogOutput duplica os logs do GORM no writer informado sem remover stdout.
// Passe nil para restaurar somente a saída padrão.
func SetLogOutput(output io.Writer) {
	gormLogOutput = output
}

func configuredGORMLogger() logger.Interface {
	output := io.Writer(os.Stdout)
	if gormLogOutput != nil {
		output = logging.DuplicateTo(output, gormLogOutput)
	}
	base := logger.New(
		stdlog.New(output, "\r\n", stdlog.LstdFlags),
		logger.Config{
			SlowThreshold: 200 * time.Millisecond,
			LogLevel:      gormLogLevel,
			// Ausência é resultado normal de consultas de polling. O erro
			// continua retornando ao chamador; queries lentas continuam no log.
			IgnoreRecordNotFoundError: true,
			// Colorful=false: o logger do GORM escreve também no arquivo de log
			// (via gormLogOutput), e códigos ANSI de cor sujavam o arquivo.
			Colorful: false,
		},
	)
	return busyQuietLogger{Interface: base}
}

// busyQuietLogger envolve o logger do GORM para NÃO repassar erros de
// SQLITE_BUSY/"database is locked". Esses erros são transitórios e já tratados
// por WithSQLiteBusyRetry (que loga WARN apenas quando o lock é persistente);
// sem esta guarda, cada tentativa retentada rendia uma linha de erro do GORM —
// centenas por sessão sob contenção do pipeline de jobs.
type busyQuietLogger struct {
	logger.Interface
}

// LogMode preserva o wrapper ao trocar de nível (GORM chama LogMode em
// db.Debug()/Session). Sem isso, a supressão se perderia.
func (l busyQuietLogger) LogMode(level logger.LogLevel) logger.Interface {
	return busyQuietLogger{Interface: l.Interface.LogMode(level)}
}

// Trace é onde o GORM registra a query e eventual erro. Para busy transitório,
// repassamos com err=nil: a query só aparece se for lenta (SLOW SQL), sem a
// linha de erro falso-positivo. Erros reais seguem inalterados.
func (l busyQuietLogger) Trace(ctx context.Context, begin time.Time, fc func() (string, int64), err error) {
	if IsSQLiteBusyError(err) {
		l.Interface.Trace(ctx, begin, fc, nil)
		return
	}
	l.Interface.Trace(ctx, begin, fc, err)
}

// ErrConversationDeleted é retornado quando se tenta salvar mensagem em conversa que foi deletada
// Os chamadores devem verificar esse erro e abortar o processamento graciosamente
var ErrConversationDeleted = errors.New("conversa foi deletada")

// ErrParentMessageDeleted é retornado quando se tenta criar mensagem com parentId que não existe mais
// Isso acontece quando a conversa foi limpa (clear) - as mensagens foram deletadas mas a conversa ainda existe
var ErrParentMessageDeleted = errors.New("mensagem pai foi deletada")

// DB retorna a instância do banco de dados
func DB() *gorm.DB {
	return db
}

// SetDB define a instância do banco de dados (usado em testes). O retorno
// restaura também o caminho, caso a fixture inicialize outro banco depois.
// Não fecha conexões: a fixture permanece responsável por sua vida útil.
func SetDB(database *gorm.DB, isolatedRoot ...string) func() {
	previousRoot := testRegistryRoot
	if len(isolatedRoot) > 0 {
		testRegistryRoot = isolatedRoot[0]
	}
	previousDB, previousPath := db, dbPath
	db = database
	return func() { db, dbPath, testRegistryRoot = previousDB, previousPath, previousRoot }
}

// Close fecha a conexão com o banco de dados
func Close() error {
	if db == nil {
		return nil
	}

	sqlDB, err := db.DB()
	if err != nil {
		return err
	}

	return sqlDB.Close()
}

// ResolvePath seleciona o banco sem abri-lo ou executar migrações.
// A prioridade é workdir > home > exe; um banco novo usa o home.
func ResolvePath() (string, error) {
	return resolvePath(configdir.NewResolver(""), configdir.GetHomeDir())
}

func resolvePath(rootResolver interface {
	Resolve(string) (*configdir.ResolvedFile, error)
}, homeDir string) (string, error) {
	resolved, err := rootResolver.Resolve("conversations.db")
	if err == nil {
		return filepath.Abs(resolved.Path)
	}
	if !errors.Is(err, os.ErrNotExist) {
		return "", err
	}
	if homeDir == "" {
		return "", errors.New("diretório de dados do usuário indisponível")
	}
	return filepath.Abs(filepath.Join(homeDir, "conversations.db"))
}

// Init preserva a resolução padrão para CLI e testes.
func Init() error {
	path, err := ResolvePath()
	if err != nil {
		return err
	}
	return InitPath(path)
}

// OpenPath abre e configura as conexões do banco, sem criar ou migrar schema.
// O bootstrap do aplicativo usa InitPath. A abertura separada permite reabrir
// imagens de schema já inicializadas com a mesma política de SQLite e pool.
func OpenPath(path string) error {
	return openPath(path, nil)
}

func openPath(path string, admission *sqliteAdmission) (resultErr error) {
	if !filepath.IsAbs(path) {
		return errors.New("caminho do banco deve ser absoluto")
	}
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return err
	}
	var resolved string
	var opened *gorm.DB
	var err error
	if admission == nil {
		resolved, opened, err = guardedSQLite(filepath.Clean(path), testRegistryRoot)
	} else {
		resolved, opened, err = admission.open()
	}
	if err != nil {
		return err
	}
	defer func() {
		if resultErr != nil {
			if pool, e := opened.DB(); e == nil {
				_ = pool.Close()
			}
		}
	}()
	sqlDB, err := opened.DB()
	if err != nil {
		return fmt.Errorf("obter conexão SQL para configurar pool SQLite: %w", err)
	}
	configureSQLitePool(sqlDB)

	// auto_vacuum=INCREMENTAL: bancos NOVOS nascem podendo devolver páginas
	// livres ao SO via incremental_vacuum, sem reescrever o arquivo inteiro.
	// DEVE ser definido antes de qualquer tabela existir (e antes do WAL, para
	// não escrever páginas que fixem o modo none). Em bancos legados o pragma é
	// no-op aqui; a conversão ocorre no primeiro VACUUM da manutenção
	// (maintenance.go, AEP-0074).
	if err := configureInitialAutoVacuum(opened); err != nil {
		return fmt.Errorf("configurar auto_vacuum inicial: %w", err)
	}
	// Ativa modo WAL para melhor performance com arquivos grandes
	opened.Exec("PRAGMA journal_mode=WAL")
	opened.Exec("PRAGMA synchronous=NORMAL")
	// busy_timeout também é aplicado via DSN para cobrir todas as conexões do
	// pool; este PRAGMA mantém compatibilidade com a conexão inicial.
	opened.Exec(fmt.Sprintf("PRAGMA busy_timeout=%d", sqliteBusyTimeout.Milliseconds()))

	dbPath, db = resolved, opened
	return nil
}

// InitPath abre exatamente o banco previamente reservado pelo desktop e
// executa o bootstrap completo, inclusive migrações e FTS.
func InitPath(path string) error { return initPath(path, nil) }

func initPath(path string, admission *sqliteAdmission) (resultErr error) {
	if err := openPath(path, admission); err != nil {
		return err
	}
	defer func() {
		if resultErr != nil {
			_ = Close()
		}
	}()
	sqlDB, err := db.DB()
	if err != nil {
		return err
	}

	// Versionamento de schema (AEP-0076): migrações da fase PRÉ-AutoMigrate.
	// Inclui a conversão de IDs INTEGER → UUIDv7 (AEP-0046) e o dedup de
	// credential_entries (que precisa preceder a criação do índice unique
	// (user_id, pattern) pelo AutoMigrate). Em bancos já migrados estas são
	// apenas marcadas como aplicadas, sem reexecutar trabalho pesado.
	if err := runMigrations(db, phasePreAutoMigrate); err != nil {
		return fmt.Errorf("erro nas migrações pré-AutoMigrate: %w", err)
	}

	// Auto migrate das tabelas persistidas no SQLite; perfis continuam
	// gerenciados via arquivos JSON em .assistente/profiles/.
	// AutoMigrate permanece responsável por ADIÇÃO de colunas/tabelas; mudanças
	// estruturais são versionadas via runMigrations (AEP-0076).
	if err := db.AutoMigrate(
		&ContextRule{}, &PluginInstallation{}, &PluginMCPData{}, &PluginRepository{}, &PluginProject{},
		&PluginRevision{},
		&PluginSkillActivation{},
		&PluginAgentActivation{},
		&PluginProfileActivation{},
		&PluginMCPBinding{},
		&PluginProviderBinding{},
		&PluginTemplateBinding{},
		&PluginListReceipt{},
		&PluginJobCopyReceipt{},
		&PluginJobBinding{},
		&AuthorizationRule{},
		&AuthorizationImport{},
		&AuthorizationPolicy{},
		&AuthorizationPolicyBinding{},
		&DesktopWorkspaceEntry{},
		&DesktopWorkspaceState{},
		&User{},
		&Session{},
		&Conversation{},
		&ChatMessage{},
		&MemoryRecord{},
		&CredentialEntry{},
		&CredentialKeyWrap{},
		&LLMProvider{},
		&ACPSession{},
		&TaskListWorkflow{},
		&TaskList{},
		&Task{},
		&TaskNote{},
		&MCPServer{},
		&MCPServerLog{},
		&ToolCatalog{},
		&Tag{},
		&TagAssignment{},
		&JobPipeline{},
		&Job{},
		&JobProfileGrant{},
		&JobProfileGrantEpoch{},
		&ProfileGrantRevocationIntent{},
		&JobTrigger{},
		&JobRun{},
		&JobEvent{},
		&JobRunEvent{},
		&ToolInvocation{},
		&ToolLedgerMigrationState{},
		&SubAgentRun{},
		&ChannelResponsePending{},
		&Channel{},
		&ChannelContact{},
		&ChannelContactConversation{},
	); err != nil {
		return err
	}

	// Versionamento de schema (AEP-0076): migrações da fase PÓS-AutoMigrate.
	// Criação de índices auxiliares/unique, limpeza de índices legados,
	// normalização de usernames case-insensitive, normalização de booleanos e
	// migração refresh_url → refresh_token_enc. Cada uma roda no máximo uma vez
	// por banco.
	if err := runMigrations(db, phasePostAutoMigrate); err != nil {
		return fmt.Errorf("erro nas migrações pós-AutoMigrate: %w", err)
	}
	if err := initializeChatTurnsBeforeWorkers(db); err != nil {
		return fmt.Errorf("erro ao recuperar turnos de chat: %w", err)
	}
	// Se a v18 concluiu mas a v19 foi adiada pelo gate, um boot posterior retoma
	// o backfill antes de tentar novamente o cutover. Depois da v19 este caminho
	// fica definitivamente inativo.
	appliedMigrations, err := appliedMigrationVersions(db)
	if err != nil {
		return fmt.Errorf("erro ao verificar ativação do backfill contínuo: %w", err)
	}
	if appliedMigrations[18] && !appliedMigrations[19] {
		if err := migrateToolLedgerBackfill(db); err != nil {
			if errors.Is(err, errMigrationDeferred) {
				logging.Warnf(context.Background(), "database.tool-ledger.backfill", "backfill permanece pendente; será retomado no próximo boot")
			} else {
				return fmt.Errorf("erro no backfill contínuo do ledger: %w", err)
			}
		}
	}
	if diagnostic, err := GetUpgradeDiagnostic(); err != nil {
		logging.Warnf(context.Background(), "database.upgrade-diagnostic", "falha ao inspecionar migrações: %v", err)
	} else {
		logging.Infof(
			context.Background(),
			"database.upgrade-diagnostic",
			"schema=%d latest=%d applied=%d pending=%v",
			diagnostic.SchemaVersion,
			diagnostic.LatestVersion,
			diagnostic.AppliedCount,
			diagnostic.PendingVersions,
		)
	}

	// Inicializa FTS5 (full-text search) para busca em mensagens
	if err := initFTS5(); err != nil {
		return fmt.Errorf("erro ao inicializar FTS5: %w", err)
	}

	// Verifica se o índice FTS5 está desatualizado e precisa de rebuild
	var ftsCount, msgCount int
	_ = sqlDB.QueryRow(`SELECT count(*) FROM chat_messages_fts`).Scan(&ftsCount)
	_ = sqlDB.QueryRow(`SELECT count(*) FROM chat_messages WHERE role IN ('user','assistant') AND content != ''`).Scan(&msgCount)
	if msgCount > 0 && ftsCount < msgCount {
		logging.Infof(context.Background(), "database.database", "[Database] Índice FTS5 desatualizado (%d/%d), reconstruindo...", ftsCount, msgCount)
		if err := RebuildFTSIndex(context.Background()); err != nil {
			logging.Errorf(context.Background(), "database.database", "[Database] ERRO: falha ao reconstruir FTS5 — busca de histórico pode estar incompleta. Será retentado no próximo startup. Erro: %v", err)
		} else {
			logging.Infof(context.Background(), "database.database", "[Database] Índice FTS5 reconstruído (%d mensagens)", msgCount)
		}
	}

	return nil
}

// AdoptLegacyData vincula registros single-user existentes (user_id IS NULL
// ou user_id vazio) ao usuário ativo. A operação é idempotente.
//
// PONTOS DE CHAMADA (P0-4 do re-review da Fatia 1):
//   - Login (`app_auth.go` em `adoptLegacyDataForUser`): roda em TODO
//     login bem-sucedido. Idempotente após o primeiro: a partir do
//     segundo login do mesmo usuário, o WHERE não casa nada.
//   - RefreshAuth (`app_auth.go` em `adoptLegacyDataForUser`): roda em
//     TODO refresh bem-sucedido. Mesma idempotência.
//
// (`CreateAdminUser` por si só NÃO chama AdoptLegacyData — quem adota
// é o primeiro Login após a criação do admin, exatamente como descrito
// nos call sites acima.)
//
// SECURITY: instance-wide — varre TODAS as tabelas que carregam
// `user_id`. O WHERE é restrito a registros sem dono,
// portanto registros legitimamente atribuídos a outro usuário NÃO são
// re-atribuídos. Concretamente: User B logando depois de User A NÃO
// herda dados de A — o A já adotou tudo no primeiro login dele e o
// WHERE da B não casa mais nada.
//
// PREMISSA CRÍTICA: nenhum caminho produz registros órfãos (user_id
// vazio) DEPOIS do bootstrap. Se alguma migração futura (import legacy,
// fix de schema, restore de backup pré-AEP-0052) introduzir órfãos em
// runtime, o próximo login a executar AdoptLegacyData os atribuirá ao
// caller — possivelmente ao usuário errado. Validar essa premissa
// antes de qualquer mudança que produza órfãos em runtime.
func AdoptLegacyData(userID string) error {
	legacyAdoptionMu.Lock()
	defer legacyAdoptionMu.Unlock()
	if db == nil {
		return errors.New("banco de dados não inicializado")
	}
	if strings.TrimSpace(userID) == "" {
		return errors.New("userID obrigatório")
	}

	applied, err := appliedMigrationVersions(db)
	if err != nil {
		return err
	}
	audioSchemaReady := applied[45]
	mediaSchemaReady := applied[46]
	err = db.Transaction(func(tx *gorm.DB) error {
		adoptedConversations := false
		tables := []string{
			"llm_providers",
			"conversations",
			"task_lists",
			"memory_records",
		}
		for _, table := range tables {
			if !tx.Migrator().HasTable(table) {
				continue
			}
			result := tx.Exec(
				fmt.Sprintf("UPDATE %s SET user_id = ? WHERE user_id IS NULL OR user_id = ''", table), userID)
			if result.Error != nil {
				return result.Error
			}
			if table == "conversations" {
				adoptedConversations = result.RowsAffected > 0
			}
		}
		if audioSchemaReady && !mediaSchemaReady && adoptedConversations {
			if err := migrateOwnedMessageAudio(tx, userID); err != nil {
				return err
			}
		}
		if applied[47] {
			if err := fillProviderSlugs(tx, userID); err != nil {
				return err
			}
		}
		// Antes do UPDATE genérico de credential_entries, removemos órfãs
		// (user_id IS NULL/'') cujo `pattern` JÁ está reivindicado pelo
		// userID corrente. Sem isso o UPDATE viola
		// `ux_credential_entries_user_pattern` (user_id, pattern) e a
		// transação inteira aborta, deixando o login do admin recém-criado
		// em estado inconsistente: o User existe no banco, mas a sessão
		// nunca completa e a próxima tentativa de CreateAdminUser bate em
		// "admin inicial já foi criado".
		//
		// O `dedupCredentialEntriesBeforeMigrate` que roda antes do
		// AutoMigrate só dedupa pares EXATAMENTE iguais em (user_id,
		// pattern), então não pega o cenário órfã+claimed do mesmo pattern.
		// A versão claimed é sempre canônica (foi escrita pelo user real,
		// possui chave wrap atualizada); a órfã é resíduo de boots antigos
		// e pode ser descartada sem perda de dados.
		if err := tx.Exec(
			`DELETE FROM credential_entries
			 WHERE (user_id IS NULL OR user_id = '')
			   AND pattern NOT LIKE 'internal-auth:%'
			   AND pattern NOT LIKE 'internal-tls:%'
			   AND EXISTS (
			     SELECT 1 FROM credential_entries claimed
			     WHERE claimed.pattern = credential_entries.pattern
			       AND claimed.user_id = ?
			   )`,
			userID,
		).Error; err != nil {
			return err
		}
		if err := tx.Exec(
			"UPDATE credential_entries SET user_id = ? WHERE (user_id IS NULL OR user_id = '') AND pattern NOT LIKE 'internal-auth:%' AND pattern NOT LIKE 'internal-tls:%'",
			userID,
		).Error; err != nil {
			return err
		}
		if err := tx.Exec(
			`DELETE FROM credential_entries
			 WHERE (pattern LIKE 'internal-auth:%' OR pattern LIKE 'internal-tls:%')
			   AND user_id != ''
			   AND EXISTS (
			     SELECT 1 FROM credential_entries existing
			     WHERE existing.pattern = credential_entries.pattern
			       AND (existing.user_id IS NULL OR existing.user_id = '')
			   )`,
		).Error; err != nil {
			return err
		}
		if err := tx.Exec(
			`UPDATE credential_entries
			 SET user_id = ''
			 WHERE (pattern LIKE 'internal-auth:%' OR pattern LIKE 'internal-tls:%')
			   AND user_id != ''`,
		).Error; err != nil {
			return err
		}
		return nil
	})
	if err != nil || mediaSchemaReady {
		return err
	}
	// O corte v19 pode aguardar o primeiro dono. Retome a cadeia antes de liberar
	// autenticação; backups e rebuilds não podem executar dentro da adoção.
	if err := runMigrations(db, phasePostAutoMigrate); err != nil {
		return err
	}
	applied, err = appliedMigrationVersions(db)
	if err != nil {
		return err
	}
	if !applied[46] {
		var pending []struct {
			LastErrorCode string
			Resources     int64
		}
		if err := db.Model(&ToolLedgerMigrationState{}).Select("last_error_code, COUNT(*) AS resources").Where("state = ?", toolLedgerStatePending).Group("last_error_code").Order("last_error_code").Scan(&pending).Error; err != nil {
			return err
		}
		resources, err := legacyToolLedgerResources(db)
		if err != nil {
			return err
		}
		ownerless := map[string]int{}
		for _, resource := range resources {
			if strings.TrimSpace(resource.UserID) == "" {
				ownerless[resource.ResourceType]++
			}
		}
		return fmt.Errorf("migração bloqueada após adoção: %v; recursos sem proprietário: %v; diagnóstico e reconciliação offline em docs/operations/tool-invocation-ledger-migration.md; repetir login sem corrigir a causa não resolve", pending, ownerless)
	}
	return nil

}
