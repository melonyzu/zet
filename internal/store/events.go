package store

import (
	"context"
	"database/sql"
	"time"
	"unicode/utf8"
)

const (
	MaxLogBytes  = 16 << 20
	MaxLogEvents = 8192
	MaxEventText = 16 << 10
)

type Event struct {
	RunID     string    `json:"run_id"`
	Seq       int64     `json:"seq"`
	CreatedAt time.Time `json:"at"`
	Kind      string    `json:"kind"`
	Stream    string    `json:"stream,omitempty"`
	Text      string    `json:"text,omitempty"`
	Status    string    `json:"status,omitempty"`
}
type Log struct{ Stream, Text string }

func appendEvent(ctx context.Context, tx *sql.Tx, id, kind, stream, text, status string, now time.Time) error {
	var seq int64
	err := tx.QueryRowContext(ctx, "UPDATE runs SET last_seq=last_seq+1 WHERE id=? RETURNING last_seq", id).Scan(&seq)
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, "INSERT INTO run_events(run_id,seq,created_at,kind,stream,text,status) VALUES(?,?,?,?,?,?,?)", id, seq, millis(now), kind, stream, text, status)
	return err
}
func stateEvent(ctx context.Context, tx *sql.Tx, id, status, reason string, now time.Time) error {
	return appendEvent(ctx, tx, id, "state", "", reason, status, now)
}

// AppendLogs commits a bounded batch. Readers can only see durable events.
func (s *Store) AppendLogs(ctx context.Context, id string, logs []Log) error {
	if len(logs) == 0 {
		return nil
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var status string
	var used, count int
	var truncated bool
	if err := tx.QueryRowContext(ctx, "SELECT status,log_bytes,log_events,logs_truncated FROM runs WHERE id=?", id).Scan(&status, &used, &count, &truncated); err != nil {
		return err
	}
	if status != Running && status != Cancelling {
		return ErrState
	}
	if truncated {
		return tx.Commit()
	}
	now := time.Now()
	for _, log := range logs {
		if log.Stream != "stdout" && log.Stream != "stderr" && log.Stream != "system" {
			return ErrState
		}
		if len(log.Text) > MaxEventText || !utf8.ValidString(log.Text) {
			return ErrState
		}
		if count >= MaxLogEvents || len(log.Text) > MaxLogBytes-used {
			truncated = true
			if err := appendEvent(ctx, tx, id, "log", "system", "Output limit reached; further output discarded.\n", "", now); err != nil {
				return err
			}
			break
		}
		if err := appendEvent(ctx, tx, id, "log", log.Stream, log.Text, "", now); err != nil {
			return err
		}
		used += len(log.Text)
		count++
	}
	if _, err := tx.ExecContext(ctx, "UPDATE runs SET log_bytes=?,log_events=?,logs_truncated=? WHERE id=?", used, count, truncated, id); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) Events(ctx context.Context, id string, after int64, limit int) ([]Event, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT seq,created_at,kind,stream,text,status FROM run_events WHERE run_id=? AND seq>? ORDER BY seq LIMIT ?`, id, after, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Event{}
	for rows.Next() {
		var e Event
		var ts int64
		e.RunID = id
		if err := rows.Scan(&e.Seq, &ts, &e.Kind, &e.Stream, &e.Text, &e.Status); err != nil {
			return nil, err
		}
		e.CreatedAt = timeFromMillis(ts)
		out = append(out, e)
	}
	return out, rows.Err()
}
