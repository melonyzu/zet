package store

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

func TestJobTransitionsAndLogBudget(t *testing.T) {
	ctx := context.Background()
	s := openTest(t, filepath.Join(t.TempDir(), "data"))
	defer s.Close()
	now := time.Now()
	if err := s.SetupUser(ctx, "u", "admin", "hash", now); err != nil {
		t.Fatal(err)
	}
	if err := s.InsertSource(ctx, Source{ID: "source", Name: "Blank", Kind: "blank", CreatedAt: now}); err != nil {
		t.Fatal(err)
	}
	task := Task{ID: "task", SourceID: "source", UserID: "u", Title: "task", Prompt: "prompt", CreatedAt: now}
	var runs []Run
	for i := range 8 {
		runs = append(runs, Run{ID: fmt.Sprint(i), TaskID: task.ID, Kind: "agent", Execution: "local", ProfileID: "p", QueuedAt: now})
	}
	if err := s.CreateTask(ctx, task, runs); err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	claims := make(chan Run, 8)
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			r, err := s.Claim(ctx)
			if err != nil {
				t.Error(err)
				return
			}
			claims <- r
		}()
	}
	wg.Wait()
	close(claims)
	seen := map[string]bool{}
	for r := range claims {
		if seen[r.ID] || r.Status != Starting {
			t.Fatal("duplicate claim")
		}
		seen[r.ID] = true
	}
	if len(seen) != 8 {
		t.Fatal("missing claims")
	}
	if _, err := s.Claim(ctx); !errors.Is(err, ErrNotFound) {
		t.Fatal(err)
	}
	zero := 0
	if err := s.Finish(ctx, "0", Completion{Status: Succeeded, Stopped: true, ExitCode: &zero}); !errors.Is(err, ErrState) {
		t.Fatal("starting succeeded")
	}
	if err := s.MarkRunning(ctx, "0"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.CancelRun(ctx, "0"); err != nil {
		t.Fatal(err)
	}
	if err := s.Finish(ctx, "0", Completion{Status: Succeeded, Stopped: true, ExitCode: &zero}); err != nil {
		t.Fatal(err)
	}
	if r, err := s.GetRun(ctx, "0"); err != nil || r.Status != Cancelled {
		t.Fatalf("%+v %v", r, err)
	}
	if err := s.MarkRunning(ctx, "1"); err != nil {
		t.Fatal(err)
	}
	batch := make([]Log, MaxLogEvents+1)
	for i := range batch {
		batch[i] = Log{"stdout", "x"}
	}
	if err := s.AppendLogs(ctx, "1", batch); err != nil {
		t.Fatal(err)
	}
	r, err := s.GetRun(ctx, "1")
	if err != nil || !r.LogsTruncated || r.LastSeq != int64(3+MaxLogEvents+1) {
		t.Fatalf("%+v %v", r, err)
	}
	if err := s.Finish(ctx, "1", Completion{Status: Failed, Stopped: false}); err != nil {
		t.Fatal(err)
	}
	if blocked, err := s.HasUnconfirmed(ctx); err != nil || !blocked {
		t.Fatalf("%v %v", blocked, err)
	}
}
