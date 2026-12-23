package store

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

type Source struct {
	ID        string    `json:"id"`
	Name      string    `json:"name"`
	Kind      string    `json:"kind"`
	Location  string    `json:"location,omitempty"` // Approved alias or HTTPS URL, never a host path.
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

type Workspace struct {
	ID         string     `json:"id"`
	SourceID   string     `json:"source_id"`
	Branch     string     `json:"branch,omitempty"`
	BaseCommit string     `json:"base_commit,omitempty"`
	CreatedAt  time.Time  `json:"created_at"`
	CleanedAt  *time.Time `json:"cleaned_at,omitempty"`
}

func (s *Store) InsertSource(ctx context.Context, source Source) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO sources(id,name,kind,location,created_at,updated_at) VALUES(?,?,?,?,?,?)`,
		source.ID, source.Name, source.Kind, source.Location, source.CreatedAt.Unix(), source.UpdatedAt.Unix())
	return err
}

func (s *Store) GetSource(ctx context.Context, id string) (Source, error) {
	return scanSource(s.db.QueryRowContext(ctx, "SELECT id,name,kind,location,created_at,updated_at FROM sources WHERE id=?", id))
}

func (s *Store) ListSources(ctx context.Context) ([]Source, error) {
	rows, err := s.db.QueryContext(ctx, "SELECT id,name,kind,location,created_at,updated_at FROM sources ORDER BY created_at,id")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Source{}
	for rows.Next() {
		v, err := scanSource(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}

type scanner interface{ Scan(...any) error }

func scanSource(row scanner) (Source, error) {
	var v Source
	var created, updated int64
	err := row.Scan(&v.ID, &v.Name, &v.Kind, &v.Location, &created, &updated)
	if errors.Is(err, sql.ErrNoRows) {
		return Source{}, ErrNotFound
	}
	if err != nil {
		return Source{}, err
	}
	v.CreatedAt, v.UpdatedAt = time.Unix(created, 0).UTC(), time.Unix(updated, 0).UTC()
	return v, nil
}

func (s *Store) TouchSource(ctx context.Context, id string, at time.Time) error {
	_, err := s.db.ExecContext(ctx, "UPDATE sources SET updated_at=? WHERE id=?", at.Unix(), id)
	return err
}

func (s *Store) InsertWorkspace(ctx context.Context, w Workspace) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO workspaces(id,source_id,branch,base_commit,created_at) VALUES(?,?,?,?,?)`,
		w.ID, w.SourceID, w.Branch, w.BaseCommit, w.CreatedAt.Unix())
	return err
}

func (s *Store) GetWorkspace(ctx context.Context, id string) (Workspace, error) {
	return scanWorkspace(s.db.QueryRowContext(ctx, "SELECT id,source_id,branch,base_commit,created_at,cleaned_at FROM workspaces WHERE id=?", id))
}

func (s *Store) ListWorkspaces(ctx context.Context, sourceID string) ([]Workspace, error) {
	rows, err := s.db.QueryContext(ctx, "SELECT id,source_id,branch,base_commit,created_at,cleaned_at FROM workspaces WHERE source_id=? ORDER BY created_at DESC,id DESC LIMIT 200", sourceID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Workspace{}
	for rows.Next() {
		w, err := scanWorkspace(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, w)
	}
	return out, rows.Err()
}

func scanWorkspace(row scanner) (Workspace, error) {
	var w Workspace
	var created int64
	var cleaned sql.NullInt64
	err := row.Scan(&w.ID, &w.SourceID, &w.Branch, &w.BaseCommit, &created, &cleaned)
	if errors.Is(err, sql.ErrNoRows) {
		return Workspace{}, ErrNotFound
	}
	if err != nil {
		return Workspace{}, err
	}
	w.CreatedAt = time.Unix(created, 0).UTC()
	if cleaned.Valid {
		t := time.Unix(cleaned.Int64, 0).UTC()
		w.CleanedAt = &t
	}
	return w, nil
}

func (s *Store) CountWorkspaces(ctx context.Context) (int, error) {
	var n int
	err := s.db.QueryRowContext(ctx, "SELECT count(*) FROM workspaces WHERE cleaned_at IS NULL").Scan(&n)
	return n, err
}

func (s *Store) MarkWorkspaceCleaned(ctx context.Context, id string, at time.Time) error {
	_, err := s.db.ExecContext(ctx, "UPDATE workspaces SET cleaned_at=COALESCE(cleaned_at,?) WHERE id=?", at.Unix(), id)
	return err
}
