package workspace

import (
	"archive/zip"
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"zet/internal/config"
	"zet/internal/git"
	"zet/internal/store"
)

func resultRun(t *testing.T, m *Manager, db *store.Store, source store.Source, id, runID, branch string) string {
	t.Helper()
	ctx := context.Background()
	task := store.Task{ID: id, SourceID: source.ID, UserID: "user", Title: "Result", Prompt: "Observe", Branch: branch, CreatedAt: time.Now()}
	var err error
	task.BaseCommit, err = m.PinTask(ctx, source.ID, id, PrepareRequest{Branch: branch})
	if err != nil {
		t.Fatal(err)
	}
	run := store.Run{ID: runID, TaskID: id, Kind: "agent", Execution: "local", ProfileID: "fixture", QueuedAt: time.Now()}
	if err := db.CreateTask(ctx, task, []store.Run{run}); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Claim(ctx); err != nil {
		t.Fatal(err)
	}
	dir, err := m.PrepareRun(ctx, task, runID)
	if err != nil {
		t.Fatal(err)
	}
	if err := db.MarkRunning(ctx, runID); err != nil {
		t.Fatal(err)
	}
	return dir
}
func finishResult(t *testing.T, m *Manager, db *store.Store, id string) {
	t.Helper()
	if err := m.Release(id, id); err != nil {
		t.Fatal(err)
	}
	zero := 0
	if err := db.Finish(context.Background(), id, store.Completion{Status: store.Succeeded, Stopped: true, ExitCode: &zero}); err != nil {
		t.Fatal(err)
	}
}
func TestCapturedFolderIsImmutableAndExportSafe(t *testing.T) {
	ctx := context.Background()
	m, db := setupManager(t, nil)
	if err := db.SetupUser(ctx, "user", "user", "hash", time.Now()); err != nil {
		t.Fatal(err)
	}
	source, err := m.Create(ctx, CreateRequest{Kind: "blank", Name: "Blank"})
	if err != nil {
		t.Fatal(err)
	}
	id := "00000000-0000-4000-8000-000000000002"
	dir := resultRun(t, m, db, source, "00000000-0000-4000-8000-000000000001", id, "")
	write(t, filepath.Join(dir, "result.txt"), "frozen\n")
	if _, err := m.Capture(ctx, id); !errors.Is(err, store.ErrState) {
		t.Fatalf("active capture: %v", err)
	}
	finishResult(t, m, db, id)
	if err := os.Symlink("/etc/passwd", filepath.Join(dir, "outside")); err != nil {
		t.Fatal(err)
	}
	if _, err := m.Capture(ctx, id); !errors.Is(err, ErrUnsafeTree) {
		t.Fatalf("symlink capture: %v", err)
	}
	if err := os.Remove(filepath.Join(dir, "outside")); err != nil {
		t.Fatal(err)
	}
	r, err := m.Capture(ctx, id)
	if err != nil || r.Commit != "" || r.FileCount != 1 {
		t.Fatalf("%+v %v", r, err)
	}
	write(t, filepath.Join(dir, "result.txt"), "changed after capture\n")
	same, err := m.Capture(ctx, id)
	if err != nil || same.Digest != r.Digest {
		t.Fatalf("%+v %v", same, err)
	}
	p, err := m.Preview(ctx, id, "result.txt")
	if err != nil || p.Text != "frozen\n" {
		t.Fatalf("%+v %v", p, err)
	}
	f, err := m.Export(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	defer os.Remove(f.Name())
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		t.Fatal(err)
	}
	z, err := zip.NewReader(f, info.Size())
	if err != nil || len(z.File) != 1 {
		t.Fatalf("%v %v", z, err)
	}
	in, err := z.File[0].Open()
	if err != nil {
		t.Fatal(err)
	}
	b, err := io.ReadAll(in)
	in.Close()
	if err != nil || z.File[0].Name != "result.txt" || string(b) != "frozen\n" {
		t.Fatalf("%s %v", b, err)
	}
}
func TestGitCaptureApprovalConflictAndOriginalUnchanged(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("Git unavailable")
	}
	ctx := context.Background()
	src := t.TempDir()
	gitCommand(t, src, "init", "--initial-branch=main")
	write(t, filepath.Join(src, "file.txt"), "base\n")
	gitCommand(t, src, "add", ".")
	gitCommand(t, src, "commit", "-m", "base")
	original := gitCommand(t, src, "rev-parse", "HEAD")
	m, db := setupManager(t, map[string]config.LocalSource{"repo": {Kind: "git", Path: src}})
	if err := db.SetupUser(ctx, "user", "user", "hash", time.Now()); err != nil {
		t.Fatal(err)
	}
	source, err := m.Create(ctx, CreateRequest{Kind: "git", Name: "Repo", Location: "repo"})
	if err != nil {
		t.Fatal(err)
	}
	a, b := "00000000-0000-4000-8000-000000000004", "00000000-0000-4000-8000-000000000006"
	for i, id := range []string{a, b} {
		task := []string{"00000000-0000-4000-8000-000000000003", "00000000-0000-4000-8000-000000000005"}[i]
		dir := resultRun(t, m, db, source, task, id, "main")
		write(t, filepath.Join(dir, "file.txt"), []string{"one\n", "two\n"}[i])
		// Agent metadata is deliberately corrupted. Capture must not access it.
		write(t, filepath.Join(dir, ".git", "config"), "INVALID CONFIG")
		finishResult(t, m, db, id)
		result, err := m.Capture(ctx, id)
		if err != nil || result.Commit == "" {
			t.Fatalf("%+v %v", result, err)
		}
	}
	p, err := m.MergePreview(ctx, a)
	if err != nil || p.Conflict || p.Target != original {
		t.Fatalf("%+v %v", p, err)
	}
	if _, err := m.Approve(ctx, a, p.Candidate, strings.Repeat("a", len(original)), p.Tree); !errors.Is(err, git.ErrStale) {
		t.Fatalf("stale: %v", err)
	}
	merged, err := m.Approve(ctx, a, p.Candidate, p.Target, p.Tree)
	if err != nil {
		t.Fatal(err)
	}
	p, err = m.MergePreview(ctx, a)
	if err != nil || p.ApprovedCommit != merged {
		t.Fatalf("%+v %v", p, err)
	}
	conflict, err := m.MergePreview(ctx, b)
	if err != nil || !conflict.Conflict || conflict.Target != merged {
		t.Fatalf("%+v %v", conflict, err)
	}
	if gitCommand(t, src, "rev-parse", "HEAD") != original || read(t, filepath.Join(src, "file.txt")) != "base\n" {
		t.Fatal("original changed")
	}
	commits, err := m.ResultCommits(ctx, a)
	if err != nil || len(commits) != 2 {
		t.Fatalf("%+v %v", commits, err)
	}
}
