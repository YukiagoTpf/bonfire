package hub

import (
	"database/sql"
	"path/filepath"
	"testing"
)

func TestLedgerMigratesExistingStore(t *testing.T) {
	path := filepath.Join(t.TempDir(), "old.db")
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	_, err = db.Exec(`CREATE TABLE meta (key TEXT PRIMARY KEY, value TEXT NOT NULL);
		INSERT INTO meta (key, value) VALUES ('rev', '41')`)
	closeErr := db.Close()
	if err != nil || closeErr != nil {
		t.Fatal(err, closeErr)
	}
	store, err := OpenStore(path)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	if rev, err := store.Rev(); err != nil || rev != 41 {
		t.Fatalf("existing rev = %d, %v", rev, err)
	}
	for _, table := range []string{"projects", "project_keys", "tasks", "ledger_entries", "ledger_notes", "ledger_note_history"} {
		var name string
		if err := store.db.QueryRow("SELECT name FROM sqlite_master WHERE type = 'table' AND name = ?", table).Scan(&name); err != nil {
			t.Errorf("migration for %s: %v", table, err)
		}
	}
}
