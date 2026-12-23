package store

import (
	"database/sql"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestT32_StateMigration(t *testing.T) {
	root := filepath.Join(t.TempDir(), "private")
	if err := os.Mkdir(root, 0700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(root, "state.sqlite")
	if err := os.WriteFile(path, nil, 0600); err != nil {
		t.Fatal(err)
	}
	raw, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer raw.Close()
	if _, err := raw.Exec(migration + migration2 + `
INSERT INTO runs(id,request,state) VALUES('r','key','finished');`); err != nil {
		t.Fatal(err)
	}
	checkVersion := func(want int) {
		t.Helper()
		var got int
		if err := raw.QueryRow("PRAGMA user_version").Scan(&got); err != nil || got != want {
			t.Fatal(got, err)
		}
	}
	checkVersion(2)
	for range 2 {
		db, err := Open(root, time.Now)
		if err != nil {
			t.Fatal(err)
		}
		checkVersion(3)
		var state string
		if err := db.db.QueryRow("SELECT state FROM runs WHERE id='r'").Scan(&state); err != nil || state != "finished" {
			t.Fatal(state, err)
		}
		if _, err := db.db.Exec("SELECT digest FROM checkpoints"); err != nil {
			t.Fatal(err)
		}
		if err := db.Close(); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := raw.Exec("PRAGMA user_version=4"); err != nil {
		t.Fatal(err)
	}
	if db, err := Open(root, time.Now); db != nil || err == nil || err.Error() != "unsupported: state schema" {
		t.Fatal(db, err)
	}
	checkVersion(4)
}
