package jobs

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"zet/internal/agent"
	"zet/internal/config"
	"zet/internal/store"
	"zet/internal/workspace"
)

type harness struct {
	db       *store.Store
	wm       *workspace.Manager
	service  *Service
	source   store.Source
	settings agent.Settings
	dir      string
}

func setup(t *testing.T, concurrency int) *harness {
	t.Helper()
	ctx := context.Background()
	root := t.TempDir()
	script := filepath.Join(root, "fixture")
	// Real child process, not a canned runner result.
	if err := os.WriteFile(script, []byte(`#!/bin/sh
case "$1" in
  a|b)
    printf 'started %s\n' "$1"
    printf 'diagnostic %s\n' "$1" >&2
    cat >/dev/null
    sleep 0.8
    printf '%s\n' "$1" > answer.txt
    ;;
  slow)
    echo waiting
    sleep 30
    ;;
  test)
    test -f answer.txt || exit 7
    echo tested
    printf 'modified by test\n' > answer.txt
    ;;
  *) exit 2 ;;
esac
`), 0700); err != nil {
		t.Fatal(err)
	}
	settings := agent.Settings{AllowTrustedLocal: true, MaxConcurrent: concurrency}
	for _, name := range []string{"a", "b", "slow", "timeout", "test"} {
		arg := name
		duration := "10s"
		if name == "timeout" {
			arg = "slow"
			duration = "1s"
		}
		settings.Profiles = append(settings.Profiles, agent.Profile{ID: name, Name: name, Provider: "custom", Execution: "local", Executable: script, Args: []string{arg}, PromptMode: "stdin", Timeout: duration, TestOnly: name == "test"})
	}
	dir := filepath.Join(root, "data")
	db, err := store.Open(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	if err := db.SetupUser(ctx, "user", "admin", "hash", time.Now()); err != nil {
		t.Fatal(err)
	}
	wm := workspace.New(config.Config{DataDir: dir}, db)
	source, err := wm.Create(ctx, workspace.CreateRequest{Kind: "blank", Name: "Scratch"})
	if err != nil {
		t.Fatal(err)
	}
	s, err := New(settings, db, wm, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Close)
	return &harness{db, wm, s, source, settings, dir}
}
func (h *harness) task(t *testing.T, profiles ...string) store.TaskDetail {
	t.Helper()
	d, err := h.service.CreateTask(context.Background(), "user", TaskRequest{SourceID: h.source.ID, Title: "A task", Prompt: "Write an answer", ProfileIDs: profiles, ConfirmLocal: true})
	if err != nil {
		t.Fatal(err)
	}
	return d
}
func (h *harness) wait(t *testing.T, id string, pred func(store.Run) bool) store.Run {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	for {
		r, err := h.db.GetRun(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		if pred(r) {
			return r
		}
		select {
		case <-ctx.Done():
			t.Fatalf("run did not reach expected state: %+v", r)
		case <-time.After(20 * time.Millisecond):
		}
	}
}
func terminal(r store.Run) bool { return store.Terminal(r.Status) }
func running(r store.Run) bool  { return r.Status == store.Running }
func (h *harness) start(t *testing.T) {
	t.Helper()
	if err := h.service.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
}
func TestConcurrentVariantsAndIndependentTests(t *testing.T) {
	h := setup(t, 2)
	ctx := context.Background()
	task := h.task(t, "a", "b")
	h.start(t)
	a := h.wait(t, task.Runs[0].ID, running)
	b := h.wait(t, task.Runs[1].ID, running)
	if a.WorkspaceID == b.WorkspaceID {
		t.Fatal("shared workspace")
	}
	if _, err := h.wm.Changes(ctx, a.ID); !errors.Is(err, workspace.ErrBusy) {
		t.Fatalf("live review: %v", err)
	}
	for _, r := range []store.Run{a, b} {
		done := h.wait(t, r.ID, terminal)
		if done.Status != store.Succeeded || !done.Stopped || done.ExitCode == nil || *done.ExitCode != 0 {
			t.Fatalf("%+v", done)
		}
		events, err := h.db.Events(ctx, r.ID, 0, 100)
		if err != nil {
			t.Fatal(err)
		}
		var stdout, stderr string
		for i, e := range events {
			if e.Seq != int64(i+1) {
				t.Fatal("sequence gap")
			}
			if e.Stream == "stdout" {
				stdout += e.Text
			}
			if e.Stream == "stderr" {
				stderr += e.Text
			}
		}
		if !strings.Contains(stdout, "started "+r.ProfileID) || !strings.Contains(stderr, "diagnostic "+r.ProfileID) {
			t.Fatalf("missing output %q %q", stdout, stderr)
		}
		d, err := h.wm.Diff(ctx, r.ID, "answer.txt")
		if err != nil || !strings.Contains(d.Patch, "+"+r.ProfileID) {
			t.Fatalf("diff %+v %v", d, err)
		}
	}
	test, err := h.service.CreateTest(ctx, a.ID, TestRequest{ProfileID: "test", ConfirmLocal: true})
	if err != nil {
		t.Fatal(err)
	}
	test = h.wait(t, test.ID, terminal)
	if test.Status != store.Succeeded || test.ParentRunID != a.ID {
		t.Fatalf("%+v", test)
	}
	d, err := h.wm.Diff(ctx, a.ID, "answer.txt")
	if err != nil || !strings.Contains(d.Patch, "+a") || strings.Contains(d.Patch, "modified by test") {
		t.Fatalf("candidate changed: %+v %v", d, err)
	}
}
func TestQueueCancellationTimeoutAndShutdown(t *testing.T) {
	h := setup(t, 1)
	ctx := context.Background()
	task := h.task(t, "slow", "a", "timeout", "b")
	h.start(t)
	h.wait(t, task.Runs[0].ID, running)
	queued, err := h.db.GetRun(ctx, task.Runs[1].ID)
	if err != nil || queued.Status != store.Queued {
		t.Fatalf("%+v %v", queued, err)
	}
	if r, err := h.service.Cancel(ctx, queued.ID); err != nil || r.Status != store.Cancelled {
		t.Fatalf("%+v %v", r, err)
	}
	if _, err := h.service.Cancel(ctx, task.Runs[0].ID); err != nil {
		t.Fatal(err)
	}
	if r := h.wait(t, task.Runs[0].ID, terminal); r.Status != store.Cancelled || !r.Stopped {
		t.Fatalf("%+v", r)
	}
	if r := h.wait(t, task.Runs[2].ID, terminal); r.Status != store.Failed || r.Reason != "timeout" || !r.Stopped {
		t.Fatalf("%+v", r)
	}
	h.wait(t, task.Runs[3].ID, running)
	h.service.Close()
	if r := h.wait(t, task.Runs[3].ID, terminal); r.Status != store.Interrupted || !r.Stopped {
		t.Fatalf("%+v", r)
	}
}
func TestRestartRecoveryAndPersistedQueue(t *testing.T) {
	h := setup(t, 1)
	ctx := context.Background()
	task := h.task(t, "a", "b")
	first, err := h.db.Claim(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := h.wm.PrepareRun(ctx, task.Task, first.ID); err != nil {
		t.Fatal(err)
	}
	if err := h.db.MarkRunning(ctx, first.ID); err != nil {
		t.Fatal(err)
	}
	if err := h.db.AppendLogs(ctx, first.ID, []store.Log{{Stream: "stdout", Text: "persist me"}}); err != nil {
		t.Fatal(err)
	}
	// Simulate controller death after the reservation was created.
	if err := h.db.Close(); err != nil {
		t.Fatal(err)
	}
	db, err := store.Open(ctx, h.dir)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	wm := workspace.New(config.Config{DataDir: h.dir}, db)
	s, err := New(h.settings, db, wm, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Start(ctx); err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	h.db = db
	h.wm = wm
	r := h.wait(t, first.ID, terminal)
	if r.Status != store.Interrupted || r.Stopped {
		t.Fatalf("%+v", r)
	}
	events, err := db.Events(ctx, r.ID, 0, 100)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, e := range events {
		found = found || e.Text == "persist me"
	}
	if !found {
		t.Fatal("lost durable output")
	}
	time.Sleep(300 * time.Millisecond)
	second, err := db.GetRun(ctx, task.Runs[1].ID)
	if err != nil || second.Status != store.Queued {
		t.Fatalf("%+v %v", second, err)
	}
	s.Close()
	if err := ConfirmRecovery(ctx, db, wm, first.ID); err != nil {
		t.Fatal(err)
	}
	s, err = New(h.settings, db, wm, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	if err = s.Start(ctx); err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if r := h.wait(t, second.ID, terminal); r.Status != store.Succeeded {
		t.Fatalf("%+v", r)
	}
}
func TestProfileValidationAndChangedConfig(t *testing.T) {
	h := setup(t, 1)
	ctx := context.Background()
	req := TaskRequest{SourceID: h.source.ID, Title: "Task", Prompt: "Prompt", ProfileIDs: []string{"a"}}
	if _, err := h.service.CreateTask(ctx, "user", req); !errors.Is(err, ErrLocalConsent) {
		t.Fatal(err)
	}
	req.ConfirmLocal = true
	req.ProfileIDs = []string{"test"}
	if _, err := h.service.CreateTask(ctx, "user", req); !errors.Is(err, ErrInvalid) {
		t.Fatal(err)
	}
	req.ProfileIDs = []string{"a", "a"}
	if _, err := h.service.CreateTask(ctx, "user", req); !errors.Is(err, ErrInvalid) {
		t.Fatal(err)
	}
	task := h.task(t, "a")
	h.settings.Profiles[0].Name = "changed"
	s, err := New(h.settings, h.db, h.wm, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	if err = s.Start(ctx); err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if r := h.wait(t, task.Runs[0].ID, terminal); r.Status != store.Failed || r.Reason != "profile_changed" {
		t.Fatalf("%+v", r)
	}
}
