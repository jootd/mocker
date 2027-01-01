package socket

import (
	"context"
	"database/sql"

	"github.com/jmoiron/sqlx"
)

// Created here and not as a step in package database: that would raise the
// database version, and a Mocker without this package could not open the file.
const tables = `
	CREATE TABLE IF NOT EXISTS socket_endpoint (
		id         INTEGER PRIMARY KEY AUTOINCREMENT,
		project_id INTEGER NOT NULL REFERENCES project ON DELETE CASCADE,
		path       TEXT NOT NULL
	);
	CREATE INDEX IF NOT EXISTS socket_endpoint_project ON socket_endpoint (project_id);
	CREATE TABLE IF NOT EXISTS socket_rule (
		id           INTEGER PRIMARY KEY AUTOINCREMENT,
		endpoint_id  INTEGER NOT NULL REFERENCES socket_endpoint ON DELETE CASCADE,
		position     INTEGER NOT NULL,
		name         TEXT NOT NULL,
		event        TEXT NOT NULL,
		conditions   TEXT NOT NULL,
		match_mode   TEXT NOT NULL,
		match_body   TEXT NOT NULL,
		format       TEXT NOT NULL,
		template     INTEGER NOT NULL,
		messages     TEXT NOT NULL,
		repeat_ms    INTEGER NOT NULL,
		close_code   INTEGER NOT NULL,
		close_reason TEXT NOT NULL,
		status       INTEGER NOT NULL,
		body         TEXT NOT NULL
	);
	CREATE INDEX IF NOT EXISTS socket_rule_endpoint ON socket_rule (endpoint_id, position);`

const insertRule = `
	INSERT INTO socket_rule (endpoint_id, position, name, event, conditions, match_mode, match_body, format,
		template, messages, repeat_ms, close_code, close_reason, status, body)
	VALUES (:endpoint_id, :position, :name, :event, :conditions, :match_mode, :match_body, :format,
		:template, :messages, :repeat_ms, :close_code, :close_reason, :status, :body) RETURNING id`

// store gives sql.ErrNoRows for something that isn't there.
type store struct{ db *sqlx.DB }

func (s store) endpoints(ctx context.Context, projectID int) (out []Endpoint, err error) {
	err = s.db.SelectContext(ctx, &out, `SELECT * FROM socket_endpoint WHERE project_id = ? ORDER BY path, id`, projectID)
	return out, err
}

func (s store) allEndpoints(ctx context.Context) (out []Endpoint, err error) {
	err = s.db.SelectContext(ctx, &out, `SELECT * FROM socket_endpoint ORDER BY id`)
	return out, err
}

func (s store) endpoint(ctx context.Context, id int) (out Endpoint, err error) {
	err = s.db.GetContext(ctx, &out, `SELECT * FROM socket_endpoint WHERE id = ?`, id)
	return out, err
}

func (s store) saveEndpoint(ctx context.Context, e Endpoint) error {
	return s.change(ctx, `UPDATE socket_endpoint SET path = ? WHERE id = ?`, e.Path, e.ID)
}

func (s store) removeEndpoint(ctx context.Context, id int) error {
	return s.change(ctx, `DELETE FROM socket_endpoint WHERE id = ?`, id)
}

// branch is an endpoint with all its rules.
type branch struct {
	Endpoint
	rules []Content
}

// put stores all endpoints or none. One with an id gets its rules replaced.
func (s store) put(ctx context.Context, list ...branch) (ids []int, err error) {
	err = s.tx(ctx, func(tx *sqlx.Tx) error {
		for _, b := range list {
			id := b.ID
			if id == 0 {
				if err := tx.GetContext(ctx, &id, `INSERT INTO socket_endpoint (project_id, path) VALUES (?, ?) RETURNING id`, b.ProjectID, b.Path); err != nil {
					return err
				}
			} else {
				if _, err := tx.ExecContext(ctx, `UPDATE socket_endpoint SET path = ? WHERE id = ?`, b.Path, id); err != nil {
					return err
				}
				if _, err := tx.ExecContext(ctx, `DELETE FROM socket_rule WHERE endpoint_id = ?`, id); err != nil {
					return err
				}
			}
			for i, c := range b.rules {
				if _, err := insert(ctx, tx, Rule{EndpointID: id, Position: i, Content: c}); err != nil {
					return err
				}
			}
			ids = append(ids, id)
		}
		return nil
	})
	return ids, err
}

const rulesInOrder = `SELECT * FROM socket_rule WHERE endpoint_id = ? ORDER BY position, id`

func (s store) rules(ctx context.Context, endpointID int) (out []Rule, err error) {
	err = s.db.SelectContext(ctx, &out, rulesInOrder, endpointID)
	return out, err
}

func (s store) allRules(ctx context.Context) (out []Rule, err error) {
	err = s.db.SelectContext(ctx, &out, `SELECT * FROM socket_rule ORDER BY endpoint_id, position, id`)
	return out, err
}

func (s store) rule(ctx context.Context, id int) (out Rule, err error) {
	err = s.db.GetContext(ctx, &out, `SELECT * FROM socket_rule WHERE id = ?`, id)
	return out, err
}

// addRule puts c last, but above a catch-all it would otherwise never get past.
func (s store) addRule(ctx context.Context, endpointID int, c Content) (id int, err error) {
	err = s.tx(ctx, func(tx *sqlx.Tx) error {
		var existing []Rule
		if err := tx.SelectContext(ctx, &existing, rulesInOrder, endpointID); err != nil {
			return err
		}
		position := 0
		if n := len(existing); n > 0 {
			position = existing[n-1].Position + 1
		}
		for _, r := range existing {
			if r.catchAll() && r.samePhase(c) && !c.catchAll() {
				position = r.Position
				break
			}
		}
		id, err = squeezeIn(ctx, tx, Rule{EndpointID: endpointID, Position: position, Content: c})
		return err
	})
	return id, err
}

// copyRule puts a copy directly below the original.
func (s store) copyRule(ctx context.Context, id int) (copyID int, err error) {
	err = s.tx(ctx, func(tx *sqlx.Tx) error {
		var r Rule
		if err := tx.GetContext(ctx, &r, `SELECT * FROM socket_rule WHERE id = ?`, id); err != nil {
			return err
		}
		r.Name += " copy"
		r.Position++
		copyID, err = squeezeIn(ctx, tx, r)
		return err
	})
	return copyID, err
}

func (s store) saveRule(ctx context.Context, r Rule) error {
	res, err := s.db.NamedExecContext(ctx, `
		UPDATE socket_rule SET name = :name, event = :event, conditions = :conditions, match_mode = :match_mode,
			match_body = :match_body, format = :format, template = :template, messages = :messages, repeat_ms = :repeat_ms,
			close_code = :close_code, close_reason = :close_reason, status = :status, body = :body
		WHERE id = :id`, r)
	if err != nil {
		return err
	}
	if n, err := res.RowsAffected(); err == nil && n == 0 {
		return sql.ErrNoRows
	}
	return nil
}

func (s store) removeRule(ctx context.Context, id int) error {
	return s.change(ctx, `DELETE FROM socket_rule WHERE id = ?`, id)
}

func (s store) arrange(ctx context.Context, endpointID int, ids []int) error {
	return s.tx(ctx, func(tx *sqlx.Tx) error {
		for i, id := range ids {
			if _, err := tx.ExecContext(ctx, `UPDATE socket_rule SET position = ? WHERE id = ? AND endpoint_id = ?`, i, id, endpointID); err != nil {
				return err
			}
		}
		return nil
	})
}

// squeezeIn inserts r at its position and moves the ones after it down.
func squeezeIn(ctx context.Context, tx *sqlx.Tx, r Rule) (int, error) {
	if _, err := tx.ExecContext(ctx, `UPDATE socket_rule SET position = position + 1 WHERE endpoint_id = ? AND position >= ?`, r.EndpointID, r.Position); err != nil {
		return 0, err
	}
	return insert(ctx, tx, r)
}

func insert(ctx context.Context, tx *sqlx.Tx, r Rule) (id int, err error) {
	query, args, err := tx.BindNamed(insertRule, r)
	if err != nil {
		return 0, err
	}
	err = tx.GetContext(ctx, &id, query, args...)
	return id, err
}

func (s store) tx(ctx context.Context, do func(*sqlx.Tx) error) error {
	tx, err := s.db.BeginTxx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := do(tx); err != nil {
		return err
	}
	return tx.Commit()
}

func (s store) change(ctx context.Context, query string, args ...any) error {
	_, err := s.db.ExecContext(ctx, query, args...)
	return err
}
