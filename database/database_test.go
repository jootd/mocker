package database

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jmoiron/sqlx"
)

func TestUpdateKeepsDataAndACopy(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "m.db")
	copies := func() int {
		found, _ := filepath.Glob(path + ".backup-*")
		return len(found)
	}
	db, err := Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	db.MustExec(`INSERT INTO project (name) VALUES ('shop')`)
	db.Close()
	if copies() != 0 {
		t.Error("a new database was backed up")
	}

	released := steps
	defer func() { steps = released }()
	steps = append(steps[:1:1], `ALTER TABLE project ADD COLUMN note TEXT NOT NULL DEFAULT 'x'`)
	for range 2 { // the second time there is nothing to do
		if db, err = Open(ctx, path); err != nil {
			t.Fatal(err)
		}
		var got string
		if err := db.Get(&got, `SELECT name || note FROM project`); err != nil || got != "shopx" {
			t.Errorf("got %q, %v", got, err)
		}
		db.Close()
	}
	if copies() != 1 {
		t.Errorf("got %d backups, want 1", copies())
	}

	steps = released
	if _, err := Open(ctx, path); err == nil || !strings.Contains(err.Error(), "newer") {
		t.Errorf("opened a database from a newer version: %v", err)
	}
}

func TestOldDatabaseIsLeftAlone(t *testing.T) {
	for _, version := range []string{"0", "7"} {
		path := filepath.Join(t.TempDir(), "m.db")
		db := sqlx.MustOpen("sqlite", path)
		db.MustExec(`CREATE TABLE project (id INTEGER, base_addr TEXT); PRAGMA user_version = ` + version)
		db.Close()
		before, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := Open(context.Background(), path); err == nil || !strings.Contains(err.Error(), "before Mocker 1.0") {
			t.Errorf("version %s: %v", version, err)
		}
		if after, _ := os.ReadFile(path); !bytes.Equal(before, after) {
			t.Errorf("version %s was changed", version)
		}
	}
}
