// Package database opens the SQLite file and keeps its tables up to date.
package database

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/jmoiron/sqlx"
	_ "modernc.org/sqlite" // pure Go, so releases build for every system
)

// firstVersion is the version after steps[0]. Lower ones belong to private
// builds from before the first release, which had other tables.
const firstVersion = 8

// steps bring a database up to date; PRAGMA user_version tells which ran.
// Never edit one that was released, append another.
var steps = []string{
	`
	CREATE TABLE project (
		id   INTEGER PRIMARY KEY AUTOINCREMENT,
		name TEXT NOT NULL UNIQUE,
		cors INTEGER NOT NULL DEFAULT 0
	);
	CREATE TABLE endpoint (
		id         INTEGER PRIMARY KEY AUTOINCREMENT,
		project_id INTEGER NOT NULL REFERENCES project ON DELETE CASCADE,
		method     TEXT NOT NULL,
		path       TEXT NOT NULL
	);
	CREATE INDEX endpoint_project ON endpoint (project_id);

	-- A rule and the answer it leads to. conditions and headers are JSON lists.
	CREATE TABLE response (
		id           INTEGER PRIMARY KEY AUTOINCREMENT,
		endpoint_id  INTEGER NOT NULL REFERENCES endpoint ON DELETE CASCADE,
		position     INTEGER NOT NULL,
		name         TEXT NOT NULL,
		conditions   TEXT NOT NULL DEFAULT '[]',
		match_mode   TEXT NOT NULL DEFAULT 'any',
		match_body   TEXT NOT NULL DEFAULT '',
		status       INTEGER NOT NULL DEFAULT 200,
		content_type TEXT NOT NULL DEFAULT '',
		headers      TEXT NOT NULL DEFAULT '[]',
		body         TEXT NOT NULL DEFAULT '',
		template     INTEGER NOT NULL DEFAULT 0,
		delay_ms     INTEGER NOT NULL DEFAULT 0
	);
	CREATE INDEX response_endpoint ON response (endpoint_id, position);

	-- Passwords, sessions, tokens and invites are stored as hashes only.
	CREATE TABLE user (
		id       INTEGER PRIMARY KEY AUTOINCREMENT,
		name     TEXT NOT NULL UNIQUE COLLATE NOCASE,
		password TEXT NOT NULL,
		admin    INTEGER NOT NULL,
		created  INTEGER NOT NULL
	);
	CREATE TABLE session (
		hash    TEXT PRIMARY KEY,
		user_id INTEGER NOT NULL REFERENCES user ON DELETE CASCADE,
		expires INTEGER NOT NULL
	);
	CREATE TABLE token (
		id        INTEGER PRIMARY KEY AUTOINCREMENT,
		user_id   INTEGER NOT NULL REFERENCES user ON DELETE CASCADE,
		name      TEXT NOT NULL,
		hash      TEXT NOT NULL UNIQUE,
		created   INTEGER NOT NULL,
		last_used INTEGER NOT NULL DEFAULT 0
	);
	-- user_id is set when the link is for a new password, not a new account.
	CREATE TABLE invite (
		id      INTEGER PRIMARY KEY AUTOINCREMENT,
		hash    TEXT NOT NULL UNIQUE,
		admin   INTEGER NOT NULL DEFAULT 0,
		user_id INTEGER REFERENCES user ON DELETE CASCADE,
		created INTEGER NOT NULL,
		expires INTEGER NOT NULL
	);`,
}

// Open opens the database at path, creating or updating it as needed. Before
// an update, a copy is saved next to it.
func Open(ctx context.Context, path string) (*sqlx.DB, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, fmt.Errorf("create the data folder: %w", err)
	}
	db, err := sqlx.Open("sqlite", path+"?_pragma=foreign_keys(1)&_pragma=busy_timeout(5000)")
	if err != nil {
		return nil, fmt.Errorf("open %s: %w", path, err)
	}
	// SQLite has a single writer; one connection avoids "database is locked".
	db.SetMaxOpenConns(1)
	if err := update(ctx, db, path); err != nil {
		db.Close()
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return db, nil
}

func update(ctx context.Context, db *sqlx.DB, path string) error {
	var is struct{ Version, Tables int }
	if err := db.GetContext(ctx, &is.Version, `PRAGMA user_version`); err != nil {
		return err
	}
	if err := db.GetContext(ctx, &is.Tables, `SELECT COUNT(*) FROM sqlite_master`); err != nil {
		return err
	}

	newest := firstVersion + len(steps) - 1
	done := is.Version - firstVersion + 1 // steps already taken
	switch {
	case is.Version == newest:
		return nil
	case is.Version > newest:
		return errors.New("this database was made by a newer Mocker. Update this one to open it")
	case is.Tables == 0:
		done = 0
	case is.Version < firstVersion:
		return errors.New("this database is from before Mocker 1.0 and can't be opened. It was not changed")
	default:
		copyTo := path + ".backup-" + time.Now().Format("20060102-150405")
		if _, err := db.ExecContext(ctx, `VACUUM INTO ?`, copyTo); err != nil {
			return fmt.Errorf("back up before the update: %w", err)
		}
	}

	tx, err := db.BeginTxx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for i, step := range steps[done:] {
		if _, err := tx.ExecContext(ctx, step); err != nil {
			return fmt.Errorf("update to version %d: %w", firstVersion+done+i, err)
		}
	}
	if _, err := tx.ExecContext(ctx, fmt.Sprintf(`PRAGMA user_version = %d`, newest)); err != nil {
		return err
	}
	return tx.Commit()
}
