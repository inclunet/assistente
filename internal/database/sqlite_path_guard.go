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
	"time"

	"assistente/internal/desktopinstance"
	"assistente/internal/sqlite"
	"gorm.io/gorm"
	modern "modernc.org/sqlite"
)

// O arquivo de controle usa rollback journal. Uma transação de leitura permite
// vários pools no mesmo caminho; mudar o caminho requer posse exclusiva.
type guardedConnector struct {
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
	return errors.Join(c.lease.Rollback(), c.registry.Close())
}

func guardedSQLite(path, root string) (string, *gorm.DB, error) {
	// O_EXCL evita fechar outro descritor de um banco já aberto neste processo:
	// em Unix esse close pode invalidar locks POSIX pertencentes ao SQLite.
	f, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE|os.O_EXCL, 0600)
	if err == nil {
		err = f.Close()
	}
	if err != nil && !errors.Is(err, os.ErrExist) {
		return "", nil, err
	}
	path, err = filepath.EvalSymlinks(path)
	if err != nil {
		return "", nil, err
	}
	identity, err := desktopinstance.DatabaseFileIdentity(path)
	if err != nil {
		return "", nil, err
	}
	if root == "" {
		account, err := user.Current()
		if err != nil {
			return "", nil, err
		}
		if !filepath.IsAbs(account.HomeDir) {
			return "", nil, errors.New("diretório da conta do sistema indisponível")
		}
		root = filepath.Join(account.HomeDir, ".assistente", "sqlite-paths")
	}
	if err := os.MkdirAll(root, 0700); err != nil {
		return "", nil, err
	}
	registry, err := sql.Open("sqlite", SQLiteDSN(filepath.Join(root, strings.ReplaceAll(identity, ":", "-")+".db")))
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
	c := &guardedConnector{Connector: base, registry: registry, lease: lease}
	c.pool = sql.OpenDB(c)
	dial.Conn = c.pool
	db, err := gorm.Open(dial, &gorm.Config{Logger: configuredGORMLogger()})
	if err != nil {
		_ = c.pool.Close()
		return "", nil, err
	}
	return path, db, nil
}

func acquireSQLitePath(registry *sql.DB, path string) (*sql.Tx, error) {
	// A transação compartilhada é também a confirmação da eleição. Dois
	// candidatos podem disputar o intervalo entre COMMIT e sua primeira leitura.
	var electionErr error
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
		if electionErr != nil {
			return nil, electionErr
		}
		electionErr = electSQLitePath(registry, path)
		if electionErr != nil && !IsSQLiteBusyError(electionErr) {
			return nil, electionErr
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
