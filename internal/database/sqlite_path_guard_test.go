package database

import (
	"context"
	"database/sql"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

func openAliasTestPool(t *testing.T, path, root string) *sql.DB {
	t.Helper()
	_, db, err := guardedSQLite(path, root)
	if err != nil {
		t.Fatal(err)
	}
	pool, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = pool.Close() })
	var mode string
	if err := pool.QueryRow("PRAGMA journal_mode=WAL").Scan(&mode); err != nil || mode != "wal" {
		t.Fatalf("modo=%s erro=%v", mode, err)
	}
	return pool
}

func TestSQLiteAliasRespeitaPosseDoPool(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "origem.db")
	alias := filepath.Join(root, "alias.db")
	first := openAliasTestPool(t, path, root)
	if err := os.Link(path, alias); err != nil {
		t.Skipf("hardlink: %v", err)
	}
	second := openAliasTestPool(t, path, root)
	conn, err := first.Conn(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close() }()
	if err := first.Close(); err != nil {
		t.Fatal(err)
	}
	for _, pool := range []*sql.DB{nil, second} {
		if pool != nil {
			if err := pool.Close(); err != nil {
				t.Fatal(err)
			}
		}
		if _, other, err := guardedSQLite(alias, root); err == nil {
			p, _ := other.DB()
			_ = p.Close()
			t.Fatal("alias admitido com conexão viva")
		}
	}
	if err := conn.Close(); err != nil {
		t.Fatal(err)
	}
	until := time.Now().Add(3 * time.Second)
	for {
		_, other, err := guardedSQLite(alias, root)
		if err == nil {
			p, _ := other.DB()
			_ = p.Close()
			break
		}
		if time.Now().After(until) {
			t.Fatal(err)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestSQLiteAliasMesmoCaminhoConcorrente(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "shared.db")
	var wg sync.WaitGroup
	start := make(chan struct{})
	pools := make(chan *sql.DB, 8)
	for i := 0; i < cap(pools); i++ {
		wg.Go(func() {
			<-start
			_, db, err := guardedSQLite(path, root)
			if err != nil {
				t.Error(err)
				return
			}
			p, _ := db.DB()
			pools <- p
		})
	}
	close(start)
	wg.Wait()
	close(pools)
	for pool := range pools {
		_ = pool.Close()
	}
}

func TestSQLiteAliasRecuperaCommitAposQueda(t *testing.T) {
	const variable = "ASSISTENTE_TEST_WAL_ALIAS_CHILD"
	if root := os.Getenv(variable); root != "" {
		pool := openAliasTestPool(t, filepath.Join(root, "original.db"), root)
		pool.SetMaxOpenConns(1)
		for _, q := range []string{"PRAGMA wal_autocheckpoint=0", "CREATE TABLE proof(n INTEGER)", "PRAGMA wal_checkpoint(TRUNCATE)", "INSERT INTO proof VALUES (41)"} {
			if _, err := pool.Exec(q); err != nil {
				t.Fatal(err)
			}
		}
		os.Exit(0) // simula uma queda antes do fechamento do pool e do checkpoint.
	}
	root := t.TempDir()
	path := filepath.Join(root, "original.db")
	child := exec.Command(os.Args[0], "-test.run=^TestSQLiteAliasRecuperaCommitAposQueda$")
	child.Env = append(os.Environ(), variable+"="+root)
	if out, err := child.CombinedOutput(); err != nil {
		t.Fatalf("filho: %v %s", err, out)
	}
	if st, err := os.Stat(path + "-wal"); err != nil || st.Size() == 0 {
		t.Fatal("fixture sem WAL pendente", err)
	}
	alias := filepath.Join(root, "alias.db")
	if err := os.Link(path, alias); err != nil {
		t.Skipf("hardlink: %v", err)
	}
	pool := openAliasTestPool(t, alias, root)
	var n int
	if err := pool.QueryRow("SELECT n FROM proof").Scan(&n); err != nil || n != 41 {
		t.Fatalf("commit recuperado=%d erro=%v", n, err)
	}
}

func TestSQLiteResetExcluiOutrasSuperficies(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "original.db")
	alias := filepath.Join(root, "alias.db")
	restore := SetDB(nil, root)
	defer restore()
	if err := OpenPath(path); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = Close() }()
	if err := os.Link(path, alias); err != nil {
		t.Skipf("hardlink: %v", err)
	}
	cli := openAliasTestPool(t, path, root)
	drain := func() error { return nil }
	before := DB()
	if err := ResetPath(path, func() error { t.Fatal("drenou com outro leitor vivo"); return nil }, func() error { t.Fatal("reset admitido com outro leitor vivo"); return nil }); err == nil {
		t.Fatal("reset deveria recusar cliente vivo")
	}
	if before != DB() {
		t.Fatal("reset recusado trocou o handle usado pelos repositórios")
	}
	sqlDB, err := before.DB()
	if err != nil || sqlDB.Ping() != nil {
		t.Fatal("pool indisponível após recusar reset")
	}
	if err := cli.Close(); err != nil {
		t.Fatal(err)
	}
	if err := ResetPath(alias, func() error { t.Fatal("drenou o pool original por outro hardlink"); return nil }, func() error { t.Fatal("substituiu o alias"); return nil }); err == nil {
		t.Fatal("reset por alias deveria ser recusado enquanto o original está aberto")
	}
	if _, other, err := guardedSQLite(alias, root); err == nil {
		p, _ := other.DB()
		_ = p.Close()
		t.Fatal("reset recusado liberou o alias")
	}
	if err := sqlDB.Ping(); err != nil {
		t.Fatal(err)
	}
	if err := ResetPath(path, drain, func() error {
		if _, other, err := guardedSQLite(alias, root); err == nil {
			p, _ := other.DB()
			_ = p.Close()
			t.Fatal("alias admitido durante reset")
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

func useTestSQLiteRegistry(t *testing.T) {
	t.Helper()
	previous := testRegistryRoot
	testRegistryRoot = t.TempDir()
	t.Cleanup(func() { testRegistryRoot = previous })
}
