package sqlite

import (
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func open(t *testing.T, path string) *Store {
	t.Helper()
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s
}

func TestOpenMigratesAndIsReopenable(t *testing.T) {
	path := filepath.Join(t.TempDir(), "with space?&#", "aradgate.db")
	s := open(t, path)
	for _, table := range []string{"admins", "sessions", "cli_device_codes", "api_tokens", "settings",
		"pvf_versions", "pvf_items", "pvf_items_fts", "bot_registry", "audit_logs",
		"cdk_batches", "cdk_codes", "cdk_redemptions"} {
		var n int
		if err := s.DB().QueryRow("SELECT count(*) FROM sqlite_master WHERE type='table' AND name=?", table).Scan(&n); err != nil || n != 1 {
			t.Errorf("table %s missing (n=%d err=%v)", table, n, err)
		}
	}
	var mode string
	var fk int
	if err := s.DB().QueryRow("PRAGMA journal_mode").Scan(&mode); err != nil || mode != "wal" {
		t.Errorf("journal_mode=%q err=%v", mode, err)
	}
	if err := s.DB().QueryRow("PRAGMA foreign_keys").Scan(&fk); err != nil || fk != 1 {
		t.Errorf("foreign_keys=%d err=%v", fk, err)
	}
	if err := s.SetSetting(context.Background(), "k", map[string]int{"a": 1}); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("database not created at the requested path: %v", err)
	}
	if runtime.GOOS != "windows" && info.Mode().Perm() != 0o600 {
		t.Errorf("db mode = %v, want 0600", info.Mode().Perm())
	}
	_ = s.Close()

	s = open(t, path)
	got := map[string]int{}
	if ok, err := s.GetSetting(context.Background(), "k", &got); err != nil || !ok || got["a"] != 1 {
		t.Fatalf("setting lost after reopen: %v %v %v", ok, err, got)
	}
}

func TestForeignKeysEnforced(t *testing.T) {
	s := open(t, filepath.Join(t.TempDir(), "a.db"))
	if _, err := s.DB().Exec("INSERT INTO sessions(id, admin_id, token_hash, expires_at, created_at) VALUES ('x', 99, 'h', 1, 1)"); err == nil {
		t.Fatal("session for a missing admin was accepted")
	}
}

func TestItemFTSStaysInSync(t *testing.T) {
	db := open(t, filepath.Join(t.TempDir(), "a.db")).DB()
	count := func(where, arg string) (n int) {
		t.Helper()
		if err := db.QueryRow("SELECT count(*) FROM pvf_items_fts WHERE "+where, arg).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	if _, err := db.Exec("INSERT INTO pvf_items(item_id, name, norm_name, category) VALUES (27098, '无影剑艾雷诺', '无影剑艾雷诺', 'equipment')"); err != nil {
		t.Fatal(err)
	}
	if count("pvf_items_fts MATCH ?", "艾雷诺") != 1 || count("name LIKE ?", "%影剑%") != 1 {
		t.Fatal("substring search failed")
	}
	if _, err := db.Exec("UPDATE pvf_items SET name='天空套装', norm_name='天空套装'"); err != nil {
		t.Fatal(err)
	}
	if count("pvf_items_fts MATCH ?", "艾雷诺") != 0 || count("pvf_items_fts MATCH ?", "天空套") != 1 {
		t.Fatal("update not reflected")
	}
	if _, err := db.Exec("DELETE FROM pvf_items"); err != nil {
		t.Fatal(err)
	}
	if count("pvf_items_fts MATCH ?", "天空套") != 0 {
		t.Fatal("delete not reflected")
	}
}

func TestUpgradeFromFirstSchema(t *testing.T) {
	path := filepath.Join(t.TempDir(), "a.db")
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(appendOnlyMigrations[0] + "; PRAGMA user_version = 1; INSERT INTO settings VALUES ('k', '7', 1)"); err != nil {
		t.Fatal(err)
	}
	_ = db.Close()
	s := open(t, path)
	n := 0
	if ok, err := s.GetSetting(context.Background(), "k", &n); err != nil || !ok || n != 7 {
		t.Fatalf("%v %v %d", ok, err, n)
	}
	if err := s.DB().QueryRow("SELECT count(*) FROM cdk_batches").Scan(&n); err != nil || n != 0 {
		t.Fatal(n, err)
	}
}
