// Package jobs owns durable scheduling and execution lifecycle.
package jobs

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/google/uuid"
	"zet/internal/agent"
	"zet/internal/runner"
	"zet/internal/store"
	"zet/internal/workspace"
)

var (
	ErrInvalid      = errors.New("invalid task or profile")
	ErrLocalConsent = errors.New("trusted local execution requires explicit consent")
)

type Service struct {
	settings agent.Settings
	db       *store.Store
	wm       *workspace.Manager
	runner   *runner.Runner
	log      *slog.Logger
	mu       sync.Mutex
	active   map[string]context.CancelFunc
	stop     context.CancelFunc
	wg       sync.WaitGroup
}

func New(settings agent.Settings, db *store.Store, wm *workspace.Manager, log *slog.Logger) (*Service, error) {
	r, err := runner.New(settings)
	if err != nil {
		return nil, err
	}
	return &Service{settings: settings, db: db, wm: wm, runner: r, log: log, active: map[string]context.CancelFunc{}}, nil
}

// Start is called once while holding the exclusive controller lock.
func (s *Service) Start(ctx context.Context) error {
	if err := s.recover(ctx); err != nil {
		return err
	}
	ctx, s.stop = context.WithCancel(ctx)
	for i := 0; i < s.settings.Concurrency(); i++ {
		s.wg.Add(1)
		go func() { defer s.wg.Done(); s.worker(ctx) }()
	}
	return nil
}
func (s *Service) Close() {
	if s.stop != nil {
		s.stop()
		s.wg.Wait()
	}
}

type TaskRequest struct {
	SourceID     string   `json:"source_id"`
	Title        string   `json:"title"`
	Prompt       string   `json:"prompt"`
	Branch       string   `json:"branch,omitempty"`
	BaseCommit   string   `json:"base_commit,omitempty"`
	ProfileIDs   []string `json:"profile_ids"`
	ConfirmLocal bool     `json:"confirm_local,omitempty"`
}
type TestRequest struct {
	ProfileID    string `json:"profile_id"`
	ConfirmLocal bool   `json:"confirm_local,omitempty"`
}

const testPrompt = "Run the configured tests."

func (s *Service) digest(p agent.Profile) string {
	b, _ := json.Marshal(struct {
		Profile agent.Profile
		Host    string
	}{p, s.settings.Host()})
	return fmt.Sprintf("%x", sha256.Sum256(b))
}
func (s *Service) profile(id, prompt string, test, consent bool) (agent.Profile, error) {
	p, ok := s.settings.Find(id)
	if !ok || p.TestOnly != test {
		return p, ErrInvalid
	}
	if p.Mode() == "local" && !consent {
		return p, ErrLocalConsent
	}
	if _, err := agent.Build(p, prompt); err != nil {
		return p, ErrInvalid
	}
	return p, nil
}
func (s *Service) newRun(taskID, parent string, p agent.Profile) (store.Run, error) {
	id, err := uuid.NewRandom()
	if err != nil {
		return store.Run{}, err
	}
	kind := "agent"
	if parent != "" {
		kind = "test"
	}
	host := ""
	if p.Mode() == "docker" {
		host = s.settings.Host()
	}
	return store.Run{ID: id.String(), TaskID: taskID, ParentRunID: parent, Kind: kind, ProfileID: p.ID, ProfileName: p.Name, Provider: p.Provider, Model: p.Model, Execution: p.Mode(), ProfileDigest: s.digest(p), DockerHost: host, QueuedAt: time.Now().UTC()}, nil
}
func (s *Service) CreateTask(ctx context.Context, user string, req TaskRequest) (store.TaskDetail, error) {
	req.Title = strings.TrimSpace(req.Title)
	if req.Title == "" || len(req.Title) > 100 || strings.IndexFunc(req.Title, unicode.IsControl) >= 0 || len(req.ProfileIDs) < 1 || len(req.ProfileIDs) > 8 {
		return store.TaskDetail{}, ErrInvalid
	}
	id, err := uuid.NewRandom()
	if err != nil {
		return store.TaskDetail{}, err
	}
	t := store.Task{ID: id.String(), UserID: user, SourceID: req.SourceID, Title: req.Title, Prompt: req.Prompt, Branch: req.Branch, CreatedAt: time.Now().UTC()}
	runs := make([]store.Run, 0, len(req.ProfileIDs))
	seen := map[string]bool{}
	for _, pid := range req.ProfileIDs {
		if seen[pid] {
			return store.TaskDetail{}, ErrInvalid
		}
		seen[pid] = true
		p, err := s.profile(pid, req.Prompt, false, req.ConfirmLocal)
		if err != nil {
			return store.TaskDetail{}, err
		}
		r, err := s.newRun(t.ID, "", p)
		if err != nil {
			return store.TaskDetail{}, err
		}
		runs = append(runs, r)
	}
	if err := s.db.CheckTaskCapacity(ctx, len(runs)); err != nil {
		return store.TaskDetail{}, err
	}
	t.BaseCommit, err = s.wm.PinTask(ctx, t.SourceID, t.ID, workspace.PrepareRequest{Branch: req.Branch, BaseCommit: req.BaseCommit})
	if err != nil {
		return store.TaskDetail{}, err
	}
	if err = s.db.CreateTask(ctx, t, runs); err != nil {
		return store.TaskDetail{}, err
	}
	return s.db.TaskDetail(ctx, t.ID)
}
func (s *Service) CreateTest(ctx context.Context, id string, req TestRequest) (store.Run, error) {
	p, err := s.profile(req.ProfileID, testPrompt, true, req.ConfirmLocal)
	if err != nil {
		return store.Run{}, err
	}
	parent, err := s.db.GetRun(ctx, id)
	if err != nil {
		return store.Run{}, err
	}
	r, err := s.newRun(parent.TaskID, id, p)
	if err != nil {
		return store.Run{}, err
	}
	if err = s.db.CreateTest(ctx, r); err != nil {
		return store.Run{}, err
	}
	return s.db.GetRun(ctx, r.ID)
}
func (s *Service) Cancel(ctx context.Context, id string) (store.Run, error) {
	r, err := s.db.CancelRun(ctx, id)
	if err == nil && r.Status == store.Cancelling {
		s.mu.Lock()
		if cancel := s.active[id]; cancel != nil {
			cancel()
		}
		s.mu.Unlock()
	}
	return r, err
}
func (s *Service) worker(ctx context.Context) {
	for ctx.Err() == nil {
		r, err := s.db.Claim(ctx)
		if err == nil {
			s.execute(ctx, r)
			continue
		}
		if !errors.Is(err, store.ErrNotFound) && ctx.Err() == nil {
			s.log.Error("claim run failed")
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(200 * time.Millisecond):
		}
	}
}
func (s *Service) execute(parent context.Context, r store.Run) {
	ctx, cancel := context.WithCancel(parent)
	s.mu.Lock()
	s.active[r.ID] = cancel
	s.mu.Unlock()
	defer func() { cancel(); s.mu.Lock(); delete(s.active, r.ID); s.mu.Unlock() }()
	c := store.Completion{Status: store.Failed, Reason: "preparation_failed", Stopped: true}
	defer func() {
		if parent.Err() != nil && c.Stopped {
			c.Status = store.Interrupted
			c.Reason = "server_shutdown"
		}
		finishCtx, stop := context.WithTimeout(context.Background(), 15*time.Second)
		defer stop()
		if c.Stopped {
			reserved, err := s.wm.ReservedFor(r.ID, r.ID)
			if err == nil && reserved {
				err = retryBusy(finishCtx, func() error { return s.wm.Release(r.ID, r.ID) })
			}
			if err != nil {
				c.Stopped = false
			}
		}
		if err := s.db.Finish(finishCtx, r.ID, c); err != nil {
			s.log.Error("persist terminal run state failed", "run_id", r.ID)
			// Do not execute more jobs when durable state is unavailable.
			s.stop()
		}
	}()
	current, err := s.db.GetRun(ctx, r.ID)
	if err != nil {
		return
	}
	if current.Status == store.Cancelling {
		cancel()
		return
	}
	p, ok := s.settings.Find(r.ProfileID)
	if !ok || s.digest(p) != r.ProfileDigest {
		c.Reason = "profile_changed"
		return
	}
	t, err := s.db.GetTask(ctx, r.TaskID)
	if err != nil {
		return
	}
	var dir string
	prep, stop := context.WithTimeout(ctx, 90*time.Second)
	err = retryBusy(prep, func() error {
		var err error
		if r.Kind == "test" {
			dir, err = s.wm.PrepareTest(prep, t, r.ID, r.ParentRunID)
		} else {
			dir, err = s.wm.PrepareRun(prep, t, r.ID)
		}
		return err
	})
	stop()
	if err != nil {
		return
	}
	if ctx.Err() != nil {
		return
	}
	if err = s.db.MarkRunning(ctx, r.ID); err != nil {
		return
	}
	if ctx.Err() != nil {
		return
	}
	prompt := t.Prompt
	if r.Kind == "test" {
		prompt = testPrompt
	}
	logs := newCollector(s.db, r.ID, cancel)
	result := s.runner.Run(ctx, r.ID, r.ProfileID, dir, prompt, logs.emit)
	c = store.Completion{Status: store.Failed, Reason: result.Reason, Stopped: result.Stopped, ExitCode: result.ExitCode, LogsTruncated: result.Truncated}
	if result.Reason == "succeeded" && result.Stopped && result.ExitCode != nil && *result.ExitCode == 0 {
		c.Status = store.Succeeded
	}
	if err := logs.close(); err != nil {
		c.Status = store.Failed
		c.Reason = "log_persistence_failed"
		c.LogsTruncated = true
	}
}
func retryBusy(ctx context.Context, op func() error) error {
	for ctx.Err() == nil {
		err := op()
		if !errors.Is(err, workspace.ErrBusy) {
			return err
		}
		select {
		case <-ctx.Done():
		case <-time.After(100 * time.Millisecond):
		}
	}
	return ctx.Err()
}
