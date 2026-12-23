package store

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

const (
	Queued      = "queued"
	Starting    = "starting"
	Running     = "running"
	Cancelling  = "cancelling"
	Cancelled   = "cancelled"
	Succeeded   = "succeeded"
	Failed      = "failed"
	Interrupted = "interrupted"
)

var (
	ErrJobLimit = errors.New("task or run limit reached")
	ErrState    = errors.New("run state changed or operation not allowed")
)

func Terminal(status string) bool {
	return status == Cancelled || status == Succeeded || status == Failed || status == Interrupted
}

type Task struct {
	ID         string    `json:"id"`
	SourceID   string    `json:"source_id"`
	UserID     string    `json:"-"`
	Title      string    `json:"title"`
	Prompt     string    `json:"prompt,omitempty"`
	Branch     string    `json:"branch,omitempty"`
	BaseCommit string    `json:"base_commit,omitempty"`
	CreatedAt  time.Time `json:"created_at"`
}

type Run struct {
	ID                string     `json:"id"`
	TaskID            string     `json:"task_id"`
	ParentRunID       string     `json:"parent_run_id,omitempty"`
	Kind              string     `json:"kind"`
	ProfileID         string     `json:"profile_id"`
	ProfileName       string     `json:"profile_name"`
	Provider          string     `json:"provider"`
	Model             string     `json:"model,omitempty"`
	Execution         string     `json:"execution"`
	ProfileDigest     string     `json:"-"`
	DockerHost        string     `json:"-"`
	Status            string     `json:"status"`
	Reason            string     `json:"reason,omitempty"`
	ExitCode          *int       `json:"exit_code,omitempty"`
	Stopped           bool       `json:"stopped"`
	LogsTruncated     bool       `json:"logs_truncated"`
	LastSeq           int64      `json:"last_seq"`
	WorkspaceID       string     `json:"workspace_id,omitempty"`
	QueuedAt          time.Time  `json:"queued_at"`
	StartedAt         *time.Time `json:"started_at,omitempty"`
	FinishedAt        *time.Time `json:"finished_at,omitempty"`
	CancelRequestedAt *time.Time `json:"cancellation_requested_at,omitempty"`
}

type TaskDetail struct {
	Task Task  `json:"task"`
	Runs []Run `json:"runs"`
}

const taskColumns = "id,source_id,user_id,title,prompt,branch,base_commit,created_at"
const runColumns = "r.id,r.task_id,COALESCE(r.parent_run_id,''),r.kind,r.profile_id,r.profile_name,r.provider,r.model,r.execution,r.profile_digest,r.docker_host,r.status,r.reason,r.exit_code,r.stopped,r.logs_truncated,r.last_seq,COALESCE(w.id,''),r.queued_at,r.started_at,r.finished_at,r.cancellation_requested_at"
const runFrom = " FROM runs r LEFT JOIN workspaces w ON w.id=r.id"

func millis(t time.Time) int64         { return t.UnixMilli() }
func timeFromMillis(n int64) time.Time { return time.UnixMilli(n).UTC() }
func nullableTime(n sql.NullInt64) *time.Time {
	if !n.Valid {
		return nil
	}
	t := timeFromMillis(n.Int64)
	return &t
}
func scanTask(row scanner) (Task, error) {
	var t Task
	var ts int64
	err := row.Scan(&t.ID, &t.SourceID, &t.UserID, &t.Title, &t.Prompt, &t.Branch, &t.BaseCommit, &ts)
	if errors.Is(err, sql.ErrNoRows) {
		return Task{}, ErrNotFound
	}
	t.CreatedAt = timeFromMillis(ts)
	return t, err
}
func scanRun(row scanner) (Run, error) {
	var r Run
	var queued int64
	var code, started, finished, cancelled sql.NullInt64
	err := row.Scan(&r.ID, &r.TaskID, &r.ParentRunID, &r.Kind, &r.ProfileID, &r.ProfileName, &r.Provider, &r.Model, &r.Execution, &r.ProfileDigest, &r.DockerHost, &r.Status, &r.Reason, &code, &r.Stopped, &r.LogsTruncated, &r.LastSeq, &r.WorkspaceID, &queued, &started, &finished, &cancelled)
	if errors.Is(err, sql.ErrNoRows) {
		return Run{}, ErrNotFound
	}
	if err != nil {
		return Run{}, err
	}
	r.QueuedAt = timeFromMillis(queued)
	r.StartedAt = nullableTime(started)
	r.FinishedAt = nullableTime(finished)
	r.CancelRequestedAt = nullableTime(cancelled)
	if code.Valid {
		v := int(code.Int64)
		r.ExitCode = &v
	}
	return r, nil
}

func (s *Store) GetTask(ctx context.Context, id string) (Task, error) {
	return scanTask(s.db.QueryRowContext(ctx, "SELECT "+taskColumns+" FROM tasks WHERE id=?", id))
}
func (s *Store) ListTasks(ctx context.Context, limit, offset int) ([]Task, error) {
	rows, err := s.db.QueryContext(ctx, "SELECT "+taskColumns+" FROM tasks ORDER BY created_at DESC,rowid DESC LIMIT ? OFFSET ?", limit, offset)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Task{}
	for rows.Next() {
		t, err := scanTask(rows)
		if err != nil {
			return nil, err
		}
		t.Prompt = ""
		out = append(out, t)
	}
	return out, rows.Err()
}
func (s *Store) GetRun(ctx context.Context, id string) (Run, error) {
	return scanRun(s.db.QueryRowContext(ctx, "SELECT "+runColumns+runFrom+" WHERE r.id=?", id))
}
func queryRuns(ctx context.Context, q interface {
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
}, where string, args ...any) ([]Run, error) {
	rows, err := q.QueryContext(ctx, "SELECT "+runColumns+runFrom+where, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Run{}
	for rows.Next() {
		r, err := scanRun(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}
func (s *Store) TaskDetail(ctx context.Context, id string) (TaskDetail, error) {
	t, err := s.GetTask(ctx, id)
	if err != nil {
		return TaskDetail{}, err
	}
	runs, err := queryRuns(ctx, s.db, " WHERE r.task_id=? ORDER BY r.queued_at,r.rowid", id)
	return TaskDetail{t, runs}, err
}
func (s *Store) ActiveRuns(ctx context.Context) ([]Run, error) {
	return queryRuns(ctx, s.db, " WHERE r.status IN ('starting','running','cancelling') OR r.stopped=0 ORDER BY r.queued_at")
}
func jobCapacity(ctx context.Context, tx *sql.Tx, newTasks, newRuns int) error {
	var tasks, runs, active int
	if err := tx.QueryRowContext(ctx, "SELECT (SELECT count(*) FROM tasks),(SELECT count(*) FROM runs),(SELECT count(*) FROM runs WHERE status IN ('queued','starting','running','cancelling'))").Scan(&tasks, &runs, &active); err != nil {
		return err
	}
	if tasks+newTasks > 128 || runs+newRuns > 256 || active+newRuns > 64 {
		return ErrJobLimit
	}
	return nil
}

// CheckTaskCapacity avoids creating a Git pin for a request already over
// the history or queue limit. CreateTask still checks within its transaction.
func (s *Store) CheckTaskCapacity(ctx context.Context, count int) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	return jobCapacity(ctx, tx, 1, count)
}

func insertRun(ctx context.Context, tx *sql.Tx, r Run) error {
	_, err := tx.ExecContext(ctx, `INSERT INTO runs(id,task_id,parent_run_id,kind,profile_id,profile_name,provider,model,execution,profile_digest,docker_host,status,queued_at) VALUES(?,?,NULLIF(?,''),?,?,?,?,?,?,?,?,?,?)`,
		r.ID, r.TaskID, r.ParentRunID, r.Kind, r.ProfileID, r.ProfileName, r.Provider, r.Model, r.Execution, r.ProfileDigest, r.DockerHost, Queued, millis(r.QueuedAt))
	if err != nil {
		return err
	}
	return stateEvent(ctx, tx, r.ID, Queued, "", r.QueuedAt)
}
func (s *Store) CreateTask(ctx context.Context, t Task, runs []Run) error {
	if len(runs) < 1 || len(runs) > 8 {
		return ErrJobLimit
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := jobCapacity(ctx, tx, 1, len(runs)); err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO tasks(id,source_id,user_id,title,prompt,branch,base_commit,created_at) VALUES(?,?,?,?,?,?,?,?)`, t.ID, t.SourceID, t.UserID, t.Title, t.Prompt, t.Branch, t.BaseCommit, millis(t.CreatedAt))
	if err != nil {
		return err
	}
	for _, r := range runs {
		if r.Kind != "agent" || r.TaskID != t.ID || r.ParentRunID != "" {
			return ErrState
		}
		if err := insertRun(ctx, tx, r); err != nil {
			return err
		}
	}
	return tx.Commit()
}
func (s *Store) CreateTest(ctx context.Context, r Run) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := jobCapacity(ctx, tx, 0, 1); err != nil {
		return err
	}
	parent, err := scanRun(tx.QueryRowContext(ctx, "SELECT "+runColumns+runFrom+" WHERE r.id=?", r.ParentRunID))
	if err != nil {
		return err
	}
	if parent.Kind != "agent" || parent.TaskID != r.TaskID || !Terminal(parent.Status) || !parent.Stopped || parent.WorkspaceID == "" || r.Kind != "test" {
		return ErrState
	}
	var cleaned sql.NullInt64
	if err := tx.QueryRowContext(ctx, "SELECT cleaned_at FROM workspaces WHERE id=?", parent.WorkspaceID).Scan(&cleaned); err != nil {
		return err
	}
	if cleaned.Valid {
		return ErrState
	}
	if err := insertRun(ctx, tx, r); err != nil {
		return err
	}
	return tx.Commit()
}
