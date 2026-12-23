package store

import (
	"context"
	"database/sql"
	"time"
)

// Claim changes the oldest eligible queued run in the same transaction
// that records its state event. Unconfirmed stops block new executions.
func (s *Store) Claim(ctx context.Context) (Run, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return Run{}, err
	}
	defer tx.Rollback()
	r, err := scanRun(tx.QueryRowContext(ctx, "SELECT "+runColumns+runFrom+` WHERE r.status='queued' AND NOT EXISTS (SELECT 1 FROM runs WHERE stopped=0 AND status='interrupted') ORDER BY r.queued_at,r.rowid LIMIT 1`))
	if err != nil {
		return Run{}, err
	}
	res, err := tx.ExecContext(ctx, "UPDATE runs SET status='starting',stopped=0 WHERE id=? AND status='queued'", r.ID)
	if err := changed(res, err); err != nil {
		return Run{}, err
	}
	if err := stateEvent(ctx, tx, r.ID, Starting, "", time.Now()); err != nil {
		return Run{}, err
	}
	if err := tx.Commit(); err != nil {
		return Run{}, err
	}
	r.Status = Starting
	r.Stopped = false
	r.LastSeq++
	return r, nil
}
func changed(res sql.Result, err error) error {
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n != 1 {
		return ErrState
	}
	return nil
}
func (s *Store) MarkRunning(ctx context.Context, id string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	now := time.Now()
	res, err := tx.ExecContext(ctx, `UPDATE runs SET status='running',started_at=? WHERE id=? AND status='starting'`, millis(now), id)
	if err := changed(res, err); err != nil {
		return err
	}
	if err := stateEvent(ctx, tx, id, Running, "", now); err != nil {
		return err
	}
	return tx.Commit()
}
func (s *Store) CancelRun(ctx context.Context, id string) (Run, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return Run{}, err
	}
	defer tx.Rollback()
	r, err := scanRun(tx.QueryRowContext(ctx, "SELECT "+runColumns+runFrom+" WHERE r.id=?", id))
	if err != nil {
		return Run{}, err
	}
	if Terminal(r.Status) || r.Status == Cancelling {
		return r, nil
	}
	now := time.Now()
	status, reason := Cancelling, ""
	var finished any
	if r.Status == Queued {
		status, reason = Cancelled, "cancelled"
		finished = millis(now)
	}
	res, err := tx.ExecContext(ctx, `UPDATE runs SET status=?,reason=?,cancellation_requested_at=?,finished_at=? WHERE id=? AND status=?`, status, reason, millis(now), finished, id, r.Status)
	if err := changed(res, err); err != nil {
		return Run{}, err
	}
	if err := stateEvent(ctx, tx, id, status, reason, now); err != nil {
		return Run{}, err
	}
	if err := tx.Commit(); err != nil {
		return Run{}, err
	}
	return s.GetRun(ctx, id)
}

type Completion struct {
	Status        string
	Reason        string
	ExitCode      *int
	Stopped       bool
	LogsTruncated bool
}

// Finish is the sole normal terminal transition for a claimed run. An
// accepted cancellation wins over an exit racing with the request.
func (s *Store) Finish(ctx context.Context, id string, c Completion) error {
	if c.Status != Succeeded && c.Status != Failed && c.Status != Interrupted {
		return ErrState
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	r, err := scanRun(tx.QueryRowContext(ctx, "SELECT "+runColumns+runFrom+" WHERE r.id=?", id))
	if err != nil {
		return err
	}
	if r.Status != Starting && r.Status != Running && r.Status != Cancelling {
		return ErrState
	}
	if c.Status == Succeeded && c.Stopped && r.Status != Cancelling && (r.Status != Running || c.ExitCode == nil || *c.ExitCode != 0) {
		return ErrState
	}
	if !c.Stopped {
		c.Status = Interrupted
		c.Reason = "cleanup_unconfirmed"
	} else if r.Status == Cancelling {
		c.Status = Cancelled
		c.Reason = "cancelled"
	}
	now := time.Now()
	res, err := tx.ExecContext(ctx, `UPDATE runs SET status=?,reason=?,exit_code=?,stopped=?,logs_truncated=max(logs_truncated,?),finished_at=? WHERE id=? AND status=?`, c.Status, c.Reason, c.ExitCode, c.Stopped, c.LogsTruncated, millis(now), id, r.Status)
	if err := changed(res, err); err != nil {
		return err
	}
	if err := stateEvent(ctx, tx, id, c.Status, c.Reason, now); err != nil {
		return err
	}
	return tx.Commit()
}

// ConfirmStopped is used only after explicit administrative verification or
// a successful controller recovery of a previously interrupted container.
func (s *Store) ConfirmStopped(ctx context.Context, id string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	res, err := tx.ExecContext(ctx, `UPDATE runs SET stopped=1,reason='recovery_confirmed' WHERE id=? AND status='interrupted' AND stopped=0`, id)
	if err := changed(res, err); err != nil {
		return err
	}
	if err := stateEvent(ctx, tx, id, Interrupted, "recovery_confirmed", time.Now()); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) HasUnconfirmed(ctx context.Context) (bool, error) {
	var exists bool
	err := s.db.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM runs WHERE stopped=0 AND status='interrupted')").Scan(&exists)
	return exists, err
}
