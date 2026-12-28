package mocks

import (
	"context"

	"github.com/jmoiron/sqlx"
)

// Store keeps mocks in SQLite. Looking up something that isn't there gives
// sql.ErrNoRows; removing it is not an error.
type Store struct{ db *sqlx.DB }

func NewStore(db *sqlx.DB) *Store { return &Store{db} }

const (
	insertProject  = `INSERT INTO project (name, cors) VALUES (:name, :cors) RETURNING id`
	insertEndpoint = `INSERT INTO endpoint (project_id, method, path) VALUES (:project_id, :method, :path) RETURNING id`
	insertResponse = `
		INSERT INTO response (endpoint_id, position, name, conditions, match_mode, match_body,
			status, content_type, headers, body, template, delay_ms)
		VALUES (:endpoint_id, :position, :name, :conditions, :match_mode, :match_body,
			:status, :content_type, :headers, :body, :template, :delay_ms) RETURNING id`
)

func (s *Store) Projects(ctx context.Context) ([]Project, error) {
	return rows[Project](ctx, s.db, `SELECT * FROM project ORDER BY id`)
}

func (s *Store) Project(ctx context.Context, id int) (Project, error) {
	return row[Project](ctx, s.db, `SELECT * FROM project WHERE id = ?`, id)
}

func (s *Store) AddProject(ctx context.Context, p Project) (id int, err error) {
	err = s.tx(ctx, func(tx *sqlx.Tx) error {
		id, err = insert(ctx, tx, insertProject, p)
		return err
	})
	return id, err
}

func (s *Store) SaveProject(ctx context.Context, p Project) error {
	return s.change(ctx, `UPDATE project SET name = ?, cors = ? WHERE id = ?`, p.Name, p.CORS, p.ID)
}

// RemoveProject also removes its endpoints and their responses.
func (s *Store) RemoveProject(ctx context.Context, id int) error {
	return s.change(ctx, `DELETE FROM project WHERE id = ?`, id)
}

func (s *Store) AllEndpoints(ctx context.Context) ([]Endpoint, error) {
	return rows[Endpoint](ctx, s.db, `SELECT * FROM endpoint ORDER BY id`)
}

// Endpoints lists one project's endpoints by path.
func (s *Store) Endpoints(ctx context.Context, projectID int) ([]Endpoint, error) {
	return rows[Endpoint](ctx, s.db, `SELECT * FROM endpoint WHERE project_id = ? ORDER BY path, method, id`, projectID)
}

func (s *Store) Endpoint(ctx context.Context, id int) (Endpoint, error) {
	return row[Endpoint](ctx, s.db, `SELECT * FROM endpoint WHERE id = ?`, id)
}

// AddEndpoint stores e with its first responses, or nothing at all. It returns
// the ids of the endpoint and of the last response.
func (s *Store) AddEndpoint(ctx context.Context, e Endpoint, responses ...Response) (endpointID, responseID int, err error) {
	err = s.tx(ctx, func(tx *sqlx.Tx) error {
		if endpointID, err = insert(ctx, tx, insertEndpoint, e); err != nil {
			return err
		}
		for _, r := range responses {
			r.EndpointID = endpointID
			if responseID, err = place(ctx, tx, r); err != nil {
				return err
			}
		}
		return nil
	})
	return endpointID, responseID, err
}

func (s *Store) SaveEndpoint(ctx context.Context, e Endpoint) error {
	return s.change(ctx, `UPDATE endpoint SET method = ?, path = ? WHERE id = ?`, e.Method, e.Path, e.ID)
}

// PutEndpoint makes the endpoint have exactly these responses, in this order.
// It adds the endpoint when e has no id.
func (s *Store) PutEndpoint(ctx context.Context, e Endpoint, responses []Response) error {
	return s.tx(ctx, func(tx *sqlx.Tx) error {
		if e.ID != 0 {
			if _, err := tx.ExecContext(ctx, `UPDATE endpoint SET path = ? WHERE id = ?`, e.Path, e.ID); err != nil {
				return err
			}
			if _, err := tx.ExecContext(ctx, `DELETE FROM response WHERE endpoint_id = ?`, e.ID); err != nil {
				return err
			}
			return fill(ctx, tx, e.ID, responses)
		}
		id, err := insert(ctx, tx, insertEndpoint, e)
		if err != nil {
			return err
		}
		return fill(ctx, tx, id, responses)
	})
}

func (s *Store) RemoveEndpoint(ctx context.Context, id int) error {
	return s.change(ctx, `DELETE FROM endpoint WHERE id = ?`, id)
}

func (s *Store) AllResponses(ctx context.Context) ([]Response, error) {
	return rows[Response](ctx, s.db, `SELECT * FROM response ORDER BY endpoint_id, position, id`)
}

// Responses lists one endpoint's responses in the order they are tried.
func (s *Store) Responses(ctx context.Context, endpointID int) ([]Response, error) {
	return responses(ctx, s.db, endpointID)
}

func responses(ctx context.Context, q sqlx.QueryerContext, endpointID int) ([]Response, error) {
	return rows[Response](ctx, q, `SELECT * FROM response WHERE endpoint_id = ? ORDER BY position, id`, endpointID)
}

func (s *Store) Response(ctx context.Context, id int) (Response, error) {
	return row[Response](ctx, s.db, `SELECT * FROM response WHERE id = ?`, id)
}

// AddResponse puts r last, except that one with a real rule goes above a
// trailing catch-all: below it, it could never be reached.
func (s *Store) AddResponse(ctx context.Context, r Response) (id int, err error) {
	err = s.tx(ctx, func(tx *sqlx.Tx) error {
		id, err = place(ctx, tx, r)
		return err
	})
	return id, err
}

// CopyResponse puts a copy directly below the original.
func (s *Store) CopyResponse(ctx context.Context, id int) (copyID int, err error) {
	err = s.tx(ctx, func(tx *sqlx.Tx) error {
		r, err := row[Response](ctx, tx, `SELECT * FROM response WHERE id = ?`, id)
		if err != nil {
			return err
		}
		r.Name += " copy"
		r.Position++
		copyID, err = squeezeIn(ctx, tx, r)
		return err
	})
	return copyID, err
}

// SaveResponse changes everything but the response's place.
func (s *Store) SaveResponse(ctx context.Context, r Response) error {
	_, err := s.db.NamedExecContext(ctx, `
		UPDATE response SET name = :name, conditions = :conditions, match_mode = :match_mode,
			match_body = :match_body, status = :status, content_type = :content_type,
			headers = :headers, body = :body, template = :template, delay_ms = :delay_ms
		WHERE id = :id`, r)
	return err
}

func (s *Store) RemoveResponse(ctx context.Context, id int) error {
	return s.change(ctx, `DELETE FROM response WHERE id = ?`, id)
}

// Arrange orders an endpoint's responses as in ids.
func (s *Store) Arrange(ctx context.Context, endpointID int, ids []int) error {
	return s.tx(ctx, func(tx *sqlx.Tx) error {
		for i, id := range ids {
			if _, err := tx.ExecContext(ctx, `UPDATE response SET position = ? WHERE id = ? AND endpoint_id = ?`, i, id, endpointID); err != nil {
				return err
			}
		}
		return nil
	})
}

// Tree is a project with everything in it. Ids in it are ignored.
type Tree struct {
	Project
	Endpoints []Branch
}

type Branch struct {
	Endpoint
	Responses []Response
}

// Import writes all projects or none and returns their ids. A project whose
// name is taken keeps its id but has its settings and endpoints replaced.
func (s *Store) Import(ctx context.Context, trees []Tree) ([]int, error) {
	var ids []int
	err := s.tx(ctx, func(tx *sqlx.Tx) error {
		for _, t := range trees {
			same, err := rows[Project](ctx, tx, `SELECT * FROM project WHERE name = ?`, t.Name)
			if err != nil {
				return err
			}
			var id int
			if len(same) == 0 {
				if id, err = insert(ctx, tx, insertProject, t.Project); err != nil {
					return err
				}
			} else {
				id = same[0].ID
				if _, err := tx.ExecContext(ctx, `UPDATE project SET cors = ? WHERE id = ?`, t.CORS, id); err != nil {
					return err
				}
				if _, err := tx.ExecContext(ctx, `DELETE FROM endpoint WHERE project_id = ?`, id); err != nil {
					return err
				}
			}
			ids = append(ids, id)
			for _, b := range t.Endpoints {
				b.ProjectID = id
				endpointID, err := insert(ctx, tx, insertEndpoint, b.Endpoint)
				if err != nil {
					return err
				}
				if err := fill(ctx, tx, endpointID, b.Responses); err != nil {
					return err
				}
			}
		}
		return nil
	})
	return ids, err
}

// fill gives an endpoint without responses these ones.
func fill(ctx context.Context, tx *sqlx.Tx, endpointID int, list []Response) error {
	for i, r := range list {
		r.EndpointID, r.Position = endpointID, i
		if _, err := insert(ctx, tx, insertResponse, r); err != nil {
			return err
		}
	}
	return nil
}

func place(ctx context.Context, tx *sqlx.Tx, r Response) (int, error) {
	existing, err := responses(ctx, tx, r.EndpointID)
	if err != nil {
		return 0, err
	}
	r.Position = 0
	if n := len(existing); n > 0 {
		last := existing[n-1]
		r.Position = last.Position + 1
		if last.CatchAll() && !r.CatchAll() {
			r.Position = last.Position
		}
	}
	return squeezeIn(ctx, tx, r)
}

// squeezeIn inserts r at its position and moves the ones after it down.
func squeezeIn(ctx context.Context, tx *sqlx.Tx, r Response) (int, error) {
	if _, err := tx.ExecContext(ctx, `UPDATE response SET position = position + 1 WHERE endpoint_id = ? AND position >= ?`, r.EndpointID, r.Position); err != nil {
		return 0, err
	}
	return insert(ctx, tx, insertResponse, r)
}

func (s *Store) tx(ctx context.Context, do func(*sqlx.Tx) error) error {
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

func (s *Store) change(ctx context.Context, query string, args ...any) error {
	_, err := s.db.ExecContext(ctx, query, args...)
	return err
}

func rows[T any](ctx context.Context, q sqlx.QueryerContext, query string, args ...any) ([]T, error) {
	var out []T
	err := sqlx.SelectContext(ctx, q, &out, query, args...)
	return out, err
}

func row[T any](ctx context.Context, q sqlx.QueryerContext, query string, args ...any) (T, error) {
	var out T
	err := sqlx.GetContext(ctx, q, &out, query, args...)
	return out, err
}

// insert runs a named INSERT ... RETURNING id with the fields of v.
func insert(ctx context.Context, tx *sqlx.Tx, query string, v any) (id int, err error) {
	bound, args, err := tx.BindNamed(query, v)
	if err != nil {
		return 0, err
	}
	err = tx.GetContext(ctx, &id, bound, args...)
	return id, err
}
