package database

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"fmt"
	"os"
	"os/user"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"assistente/internal/commandinstance"
	"assistente/internal/desktopinstance"
	"assistente/internal/sqlite"
	"gorm.io/gorm"
	modern "modernc.org/sqlite"
)

// O arquivo de controle usa rollback journal. Uma transação de leitura permite
// vários pools no mesmo caminho; mudar o caminho requer posse exclusiva.
var sqlitePoolGuards sync.Map // *sql.DB -> *guardedConnector, até o último fechamento.

type guardedConnector struct {
	registryPath string
	path         string
	mu           sync.Mutex
	driver.Connector
	pool     *sql.DB
	registry *sql.DB
	lease    *sql.Tx
}

func (c *guardedConnector) Close() error {
	if c.pool.Stats().OpenConnections == 0 {
		return c.release()
	}
	// sql.DB.Close pode voltar enquanto uma conexão emprestada ainda usa o WAL.
	go func() {
		for c.pool.Stats().OpenConnections != 0 {
			time.Sleep(10 * time.Millisecond)
		}
		_ = c.release()
	}()
	return nil
}

func (c *guardedConnector) release() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	sqlitePoolGuards.Delete(c.pool)
	var err error
	if c.lease != nil {
		err = c.lease.Rollback()
		c.lease = nil
	}
	return errors.Join(err, c.registry.Close())
}

// Enquanto o reset detém a admissão, nenhuma superfície abre um novo pool.
type sqliteAdmission struct {
	path, registry string
	gate           *commandinstance.Lock
}

func reserveSQLiteAdmission(path, root string) (*sqliteAdmission, error) {
	// O_EXCL evita fechar outro descritor de um banco já aberto neste processo:
	// em Unix esse close pode invalidar locks POSIX pertencentes ao SQLite.
	f, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE|os.O_EXCL, 0600)
	if err == nil {
		err = f.Close()
	}
	if err != nil && !errors.Is(err, os.ErrExist) {
		return nil, err
	}
	path, err = filepath.EvalSymlinks(path)
	if err != nil {
		return nil, err
	}
	identity, err := desktopinstance.DatabaseFileIdentity(path)
	if err != nil {
		return nil, err
	}
	if root == "" {
		account, err := user.Current()
		if err != nil {
			return nil, err
		}
		if !filepath.IsAbs(account.HomeDir) {
			return nil, errors.New("diretório da conta do sistema indisponível")
		}
		root = filepath.Join(account.HomeDir, ".assistente", "sqlite-paths")
	}
	if err := os.MkdirAll(root, 0700); err != nil {
		return nil, err
	}
	name := filepath.Join(root, strings.ReplaceAll(identity, ":", "-"))
	gate, err := os.OpenFile(name+".gate", os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return nil, err
	}
	if err = gate.Close(); err != nil {
		return nil, err
	}
	deadline := time.Now().Add(2 * time.Second)
	for {
		lock, err := commandinstance.Acquire(context.Background(), name+".gate")
		if err == nil {
			return &sqliteAdmission{path: path, registry: name + ".db", gate: lock}, nil
		}
		if !errors.Is(err, commandinstance.ErrBusy) || time.Now().After(deadline) {
			return nil, err
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func guardedSQLite(path, root string) (string, *gorm.DB, error) {
	adm, err := reserveSQLiteAdmission(path, root)
	if err != nil {
		return "", nil, err
	}
	defer func() { _ = adm.gate.Close() }()
	return adm.open()
}

func (a *sqliteAdmission) open() (string, *gorm.DB, error) {
	path := a.path
	registry, err := sql.Open("sqlite", SQLiteDSN(a.registry))
	if err != nil {
		return "", nil, err
	}
	registry.SetMaxOpenConns(1)
	lease, err := acquireSQLitePath(registry, path)
	if err != nil {
		_ = registry.Close()
		return "", nil, err
	}
	dial := sqlite.Open(SQLiteDSN(path)).(*sqlite.Dialector)
	base, err := modern.NewConnector(dial.DSN)
	if err != nil {
		_ = lease.Rollback()
		_ = registry.Close()
		return "", nil, err
	}
	c := &guardedConnector{Connector: base, registry: registry, lease: lease, registryPath: a.registry, path: path}
	c.pool = sql.OpenDB(c)
	sqlitePoolGuards.Store(c.pool, c)
	dial.Conn = c.pool
	db, err := gorm.Open(dial, &gorm.Config{Logger: configuredGORMLogger()})
	if err != nil {
		_ = c.pool.Close()
		return "", nil, err
	}
	return path, db, nil
}

func acquireSQLitePath(registry *sql.DB, path string) (*sql.Tx, error) {
	// A admissão serializa eleições; a leitura continua durante a vida do pool.
	for {
		tx, err := registry.Begin()
		if err != nil {
			return nil, err
		}
		var exists int
		err = tx.QueryRow("SELECT count(*) FROM sqlite_schema WHERE type='table' AND name='owner'").Scan(&exists)
		var owner string
		if err == nil && exists != 0 {
			err = tx.QueryRow("SELECT path FROM owner WHERE id=1").Scan(&owner)
		}
		if err == nil && owner == path {
			return tx, nil
		}
		_ = tx.Rollback()
		if err != nil {
			return nil, err
		}
		if err = electSQLitePath(registry, path); err != nil {
			return nil, err
		}
	}

}

func electSQLitePath(registry *sql.DB, path string) error {
	ctx := context.Background()
	conn, err := registry.Conn(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = conn.Close() }()
	if _, err = conn.ExecContext(ctx, "BEGIN EXCLUSIVE"); err != nil {
		return fmt.Errorf("não foi possível reservar o caminho do banco; outra abertura pode estar usando um hardlink: %w", err)
	}
	defer func() { _, _ = conn.ExecContext(ctx, "ROLLBACK") }()
	if _, err = conn.ExecContext(ctx, "CREATE TABLE IF NOT EXISTS owner(id INTEGER PRIMARY KEY CHECK(id=1), path TEXT NOT NULL)"); err != nil {
		return err
	}
	var previous string
	err = conn.QueryRowContext(ctx, "SELECT path FROM owner WHERE id=1").Scan(&previous)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	if previous != "" && previous != path {
		if err := recoverPreviousSQLitePath(previous, path); err != nil {
			return err
		}
	}
	if _, err = conn.ExecContext(ctx, "INSERT INTO owner(id,path) VALUES(1,?) ON CONFLICT(id) DO UPDATE SET path=excluded.path", path); err != nil {
		return err
	}
	_, err = conn.ExecContext(ctx, "COMMIT")
	return err
}

// Somente após o último pool fechar. Se houve queda, o WAL pode conter
// commits exclusivos do nome anterior. Faz checkpoint usando esse mesmo nome.
func recoverPreviousSQLitePath(previous, path string) error {
	for _, suffix := range []string{"-wal", "-journal"} {
		info, err := os.Stat(previous + suffix)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return err
		}
		if info.Size() == 0 {
			continue
		}
		old, err := os.Stat(previous)
		if err != nil {
			return fmt.Errorf("recuperar o banco pelo caminho anterior %q: %w", previous, err)
		}
		current, err := os.Stat(path)
		if err != nil {
			return err
		}
		if !os.SameFile(old, current) {
			return fmt.Errorf("o journal pendente em %q pertence a uma identidade que precisa ser verificada", previous)
		}
		db, err := sql.Open("sqlite", SQLiteDSN(previous)+"&mode=rw")
		if err != nil {
			return err
		}
		var busy, logPages, checkpointed int
		err = db.QueryRow("PRAGMA wal_checkpoint(TRUNCATE)").Scan(&busy, &logPages, &checkpointed)
		err = errors.Join(err, db.Close())
		if err != nil {
			return err
		}
		if busy != 0 {
			return fmt.Errorf("checkpoint pendente no caminho anterior %q", previous)
		}
		break
	}
	return nil
}

// ResetPath permite truncar somente após drenar o dono local e provar que
// nenhuma outra conexão ainda usa o arquivo. A reserva inclui o novo bootstrap.
func ResetPath(path string, drain, replace func() error) error {
	adm, err := reserveSQLiteAdmission(path, testRegistryRoot)
	if err != nil {
		return err
	}
	defer func() { _ = adm.gate.Close() }()
	// Recusar outro participante antes de encerrar comandos ou fechar o pool
	// que os repositórios já capturaram. A admissão impede novos participantes
	// durante a sondagem e até a abertura do novo banco.
	var pool *sql.DB
	if DB() != nil {
		pool, err = DB().DB()
		if err != nil {
			return err
		}
	}
	if local, ok := sqlitePoolGuards.Load(pool); ok {
		guard := local.(*guardedConnector)
		if guard.registryPath != adm.registry || guard.path != adm.path {
			return errors.New("o banco reservado para reset difere do pool ativo")
		}
		if err = guard.probeExclusive(); err != nil {
			return err
		}
	} else {
		registry, err := sql.Open("sqlite", SQLiteDSN(adm.registry))
		if err != nil {
			return err
		}
		err = errors.Join(electSQLitePath(registry, adm.path), registry.Close())
		if err != nil {
			return err
		}
	}
	if err = drain(); err != nil {
		return err
	}
	if err = Close(); err != nil {
		return err
	}
	for pool != nil && pool.Stats().OpenConnections != 0 {
		time.Sleep(10 * time.Millisecond)
	}
	if err = replace(); err != nil {
		return err
	}
	return initPath(path, adm)
}

func (c *guardedConnector) probeExclusive() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.lease == nil {
		return sql.ErrConnDone
	}
	if err := c.lease.Rollback(); err != nil {
		return err
	}
	c.lease = nil
	err := electSQLitePath(c.registry, c.path)
	var restoreErr error
	c.lease, restoreErr = acquireSQLitePath(c.registry, c.path)
	return errors.Join(err, restoreErr)
}
