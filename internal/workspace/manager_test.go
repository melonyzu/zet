package workspace

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"zet/internal/config"
	"zet/internal/git"
	"zet/internal/store"
)

func setupManager(t *testing.T, sources map[string]config.LocalSource) (*Manager, *store.Store) {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "data")
	db, err := store.Open(context.Background(), dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	return New(config.Config{DataDir: dir, LocalSources: sources}, db), db
}

func write(t *testing.T, path, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0600); err != nil {
		t.Fatal(err)
	}
}

func read(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestFolderSnapshotsIndependentAndReview(t *testing.T) {
	ctx := context.Background()
	src := t.TempDir()
	write(t, filepath.Join(src, "notes.txt"), "original\n")
	write(t, filepath.Join(src, "delete.txt"), "remove\n")
	if err := os.Mkdir(filepath.Join(src, ".git"), 0700); err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(src, ".git", "secret"), "ignored")
	m, db := setupManager(t, map[string]config.LocalSource{"notes": {Kind: "folder", Path: src}})
	s, err := m.Create(ctx, CreateRequest{Name: "Notes", Kind: "folder", Location: "notes"})
	if err != nil {
		t.Fatal(err)
	}
	// A folder import is an immutable snapshot; later edits to the original
	// are not silently substituted into competing runs.
	write(t, filepath.Join(src, "notes.txt"), "new personal version\n")
	a, err := m.Prepare(ctx, s.ID, PrepareRequest{})
	if err != nil {
		t.Fatal(err)
	}
	b, err := m.Prepare(ctx, s.ID, PrepareRequest{})
	if err != nil {
		t.Fatal(err)
	}
	ap, err := m.Path(ctx, a.ID)
	if err != nil {
		t.Fatal(err)
	}
	bp, err := m.Path(ctx, b.ID)
	if err != nil {
		t.Fatal(err)
	}
	if read(t, filepath.Join(ap, "notes.txt")) != "original\n" {
		t.Fatal("not the imported snapshot")
	}
	if _, err := os.Stat(filepath.Join(ap, ".git")); !os.IsNotExist(err) {
		t.Fatal("Git metadata copied into folder")
	}
	write(t, filepath.Join(ap, "notes.txt"), "agent A\n")
	write(t, filepath.Join(ap, "new.txt"), "added\n")
	if err := os.Remove(filepath.Join(ap, "delete.txt")); err != nil {
		t.Fatal(err)
	}
	if read(t, filepath.Join(bp, "notes.txt")) != "original\n" || read(t, filepath.Join(src, "notes.txt")) != "new personal version\n" {
		t.Fatal("workspace modified another tree")
	}
	changes, err := m.Changes(ctx, a.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(changes) != 3 || changes[0].Kind != "deleted" || changes[1].Kind != "added" || changes[2].Kind != "modified" {
		t.Fatalf("%+v", changes)
	}
	if _, err := exec.LookPath("diff"); err == nil {
		d, err := m.Diff(ctx, a.ID, "notes.txt")
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(d.Patch, "-original") || !strings.Contains(d.Patch, "+agent A") {
			t.Fatalf("%+v", d)
		}
		d, err = m.Diff(ctx, a.ID, "new.txt")
		if err != nil || d.Kind != "added" || !strings.Contains(d.Patch, "/dev/null") {
			t.Fatalf("%+v %v", d, err)
		}
	}
	if _, err := m.Diff(ctx, a.ID, "../../zet.db"); !errors.Is(err, ErrUnsafeTree) {
		t.Fatalf("traversal: %v", err)
	}
	write(t, filepath.Join(ap, "binary"), "\x00\x01")
	d, err := m.Diff(ctx, a.ID, "binary")
	if err != nil || !d.Binary {
		t.Fatalf("%+v %v", d, err)
	}
	if err := m.Cleanup(ctx, a.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(ap); !os.IsNotExist(err) {
		t.Fatal("workspace not removed")
	}
	saved, err := db.GetWorkspace(ctx, a.ID)
	if err != nil || saved.CleanedAt == nil {
		t.Fatalf("%+v %v", saved, err)
	}
	if err := m.Cleanup(ctx, a.ID); err != nil {
		t.Fatal("cleanup not idempotent", err)
	}
	if _, err := m.Path(ctx, a.ID); !errors.Is(err, ErrCleaned) {
		t.Fatal(err)
	}
	if _, err := m.Path(ctx, b.ID); err != nil {
		t.Fatal("other workspace removed", err)
	}
}

func TestBlankAndFolderWithoutGit(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	write(t, filepath.Join(dir, "personal.txt"), "hello")
	m, _ := setupManager(t, map[string]config.LocalSource{"personal": {Kind: "folder", Path: dir}})
	t.Setenv("PATH", "/nonexistent")
	for _, req := range []CreateRequest{{Name: "Empty", Kind: "blank"}, {Name: "Folder", Kind: "folder", Location: "personal"}} {
		s, err := m.Create(ctx, req)
		if err != nil {
			t.Fatal(err)
		}
		w, err := m.Prepare(ctx, s.ID, PrepareRequest{})
		if err != nil {
			t.Fatal(err)
		}
		if w.BaseCommit != "" || w.Branch != "" {
			t.Fatal("invented Git metadata")
		}
		changes, err := m.Changes(ctx, w.ID)
		if err != nil || len(changes) != 0 {
			t.Fatalf("%+v %v", changes, err)
		}
		if _, err := m.Prepare(ctx, s.ID, PrepareRequest{Branch: "main"}); !errors.Is(err, ErrInvalid) {
			t.Fatal(err)
		}
	}
}

func TestSourceAuthorizationAndSymlink(t *testing.T) {
	ctx := context.Background()
	src := t.TempDir()
	outside := t.TempDir()
	write(t, filepath.Join(outside, "secret"), "outside")
	if err := os.Symlink(filepath.Join(outside, "secret"), filepath.Join(src, "link")); err != nil {
		t.Fatal(err)
	}
	m, _ := setupManager(t, map[string]config.LocalSource{"local": {Kind: "folder", Path: src}})
	for _, req := range []CreateRequest{
		{Name: "Forbidden", Kind: "folder", Location: outside},
		{Name: "Forbidden", Kind: "folder", Location: "../local"},
		{Name: "Forbidden", Kind: "git", Location: "https://example.com/a.git"},
		{Name: "Forbidden", Kind: "git", Location: "local"},
	} {
		if _, err := m.Create(ctx, req); !errors.Is(err, ErrDenied) {
			t.Fatalf("%+v: %v", req, err)
		}
	}
	if _, err := m.Create(ctx, CreateRequest{Name: "Unsafe", Kind: "folder", Location: "local"}); !errors.Is(err, ErrUnsafeTree) {
		t.Fatalf("symlink accepted: %v", err)
	}
	if err := os.Remove(filepath.Join(src, "link")); err != nil {
		t.Fatal(err)
	}
	s, err := m.Create(ctx, CreateRequest{Name: "Safe", Kind: "folder", Location: "local"})
	if err != nil {
		t.Fatal(err)
	}
	w, err := m.Prepare(ctx, s.ID, PrepareRequest{})
	if err != nil {
		t.Fatal(err)
	}
	tree, err := m.Path(ctx, w.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(outside, "secret"), filepath.Join(tree, "escape")); err != nil {
		t.Fatal(err)
	}
	if _, err := m.Changes(ctx, w.ID); !errors.Is(err, ErrUnsafeTree) {
		t.Fatal(err)
	}
	if _, err := m.Diff(ctx, w.ID, "escape"); !errors.Is(err, ErrUnsafeTree) {
		t.Fatal(err)
	}
}

func gitCommand(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GIT_AUTHOR_NAME=Zet Test", "GIT_AUTHOR_EMAIL=zet@example.invalid", "GIT_COMMITTER_NAME=Zet Test", "GIT_COMMITTER_EMAIL=zet@example.invalid", "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=/dev/null")
	b, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v: %s", args, err, b)
	}
	return strings.TrimSpace(string(b))
}

func TestGitPinFetchIsolationAndConflict(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("Git not installed")
	}
	ctx := context.Background()
	src := t.TempDir()
	gitCommand(t, src, "init", "--initial-branch=main")
	write(t, filepath.Join(src, "main.txt"), "base\n")
	gitCommand(t, src, "add", "main.txt")
	gitCommand(t, src, "commit", "-m", "base")
	base := gitCommand(t, src, "rev-parse", "HEAD")
	write(t, filepath.Join(src, "main.txt"), "main\n")
	gitCommand(t, src, "commit", "-am", "main change")
	tip := gitCommand(t, src, "rev-parse", "HEAD")
	gitCommand(t, src, "switch", "-c", "alternative", base)
	write(t, filepath.Join(src, "main.txt"), "other\n")
	gitCommand(t, src, "commit", "-am", "alternative change")
	other := gitCommand(t, src, "rev-parse", "HEAD")
	gitCommand(t, src, "switch", "main")
	m, db := setupManager(t, map[string]config.LocalSource{"repo": {Kind: "git", Path: src}})
	s, err := m.Create(ctx, CreateRequest{Name: "Repo", Kind: "git", Location: "repo"})
	if err != nil {
		t.Fatal(err)
	}
	branches, err := m.Branches(ctx, s.ID)
	if err != nil || len(branches) != 2 {
		t.Fatalf("%+v %v", branches, err)
	}
	commits, err := m.Commits(ctx, s.ID, "main")
	if err != nil || len(commits) != 2 || commits[0].ID != tip {
		t.Fatalf("%+v %v", commits, err)
	}
	for _, req := range []PrepareRequest{{Branch: "--help"}, {Branch: "main", BaseCommit: "HEAD~1"}, {Branch: "main", BaseCommit: other}} {
		if _, err := m.Prepare(ctx, s.ID, req); !errors.Is(err, git.ErrRef) {
			t.Fatalf("%+v: %v", req, err)
		}
	}
	a, err := m.Prepare(ctx, s.ID, PrepareRequest{Branch: "main", BaseCommit: base})
	if err != nil {
		t.Fatal(err)
	}
	b, err := m.Prepare(ctx, s.ID, PrepareRequest{Branch: "main", BaseCommit: base})
	if err != nil {
		t.Fatal(err)
	}
	ap, _ := m.Path(ctx, a.ID)
	bp, _ := m.Path(ctx, b.ID)
	if a.BaseCommit != base || gitCommand(t, ap, "rev-parse", "HEAD") != base || gitCommand(t, bp, "rev-parse", "HEAD") != base {
		t.Fatal("incorrect base")
	}
	if got := gitCommand(t, ap, "remote"); got != "" {
		t.Fatalf("remote retained: %s", got)
	}
	write(t, filepath.Join(ap, "main.txt"), "agent version\n")
	write(t, filepath.Join(ap, "untracked.txt"), "new file\n")
	if read(t, filepath.Join(bp, "main.txt")) != "base\n" || read(t, filepath.Join(src, "main.txt")) != "main\n" {
		t.Fatal("isolation broken")
	}
	changes, err := m.Changes(ctx, a.ID)
	if err != nil || len(changes) != 2 {
		t.Fatalf("%+v %v", changes, err)
	}
	conflict, err := git.MergeConflict(ctx, filepath.Join(m.sourceDir(s.ID), "repo.git"), tip, other)
	if err != nil || !conflict {
		t.Fatalf("conflict=%v error=%v", conflict, err)
	}
	write(t, filepath.Join(src, "third.txt"), "third")
	gitCommand(t, src, "add", "third.txt")
	gitCommand(t, src, "commit", "-m", "third")
	newTip := gitCommand(t, src, "rev-parse", "HEAD")
	if err := m.Fetch(ctx, s.ID); err != nil {
		t.Fatal(err)
	}
	commits, err = m.Commits(ctx, s.ID, "main")
	if err != nil || len(commits) != 3 || commits[0].ID != newTip {
		t.Fatalf("%+v %v", commits, err)
	}
	persisted, err := db.GetWorkspace(ctx, a.ID)
	if err != nil || persisted.BaseCommit != base {
		t.Fatalf("%+v %v", persisted, err)
	}
	if gitCommand(t, ap, "rev-parse", "HEAD") != base {
		t.Fatal("fetch moved workspace")
	}
}

func TestGitRejectSymlinksAndRedirectedMetadata(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("Git not installed")
	}
	ctx := context.Background()
	src := t.TempDir()
	gitCommand(t, src, "init", "--initial-branch=main")
	if err := os.Symlink("/etc/passwd", filepath.Join(src, "link")); err != nil {
		t.Fatal(err)
	}
	gitCommand(t, src, "add", "link")
	gitCommand(t, src, "commit", "-m", "link")
	other := t.TempDir()
	write(t, filepath.Join(other, ".git"), "gitdir: "+filepath.Join(src, ".git")+"\n")
	m, _ := setupManager(t, map[string]config.LocalSource{"repo": {Kind: "git", Path: src}, "other": {Kind: "git", Path: other}})
	if _, err := m.Create(ctx, CreateRequest{Name: "Redirect", Kind: "git", Location: "other"}); !errors.Is(err, ErrDenied) {
		t.Fatal(err)
	}
	s, err := m.Create(ctx, CreateRequest{Name: "Repo", Kind: "git", Location: "repo"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := m.Prepare(ctx, s.ID, PrepareRequest{Branch: "main"}); !errors.Is(err, git.ErrTree) {
		t.Fatal(err)
	}
}

func TestWorkspacePersistenceAfterReopen(t *testing.T) {
	ctx := context.Background()
	m, db := setupManager(t, nil)
	s, err := m.Create(ctx, CreateRequest{Name: "Blank", Kind: "blank"})
	if err != nil {
		t.Fatal(err)
	}
	w, err := m.Prepare(ctx, s.ID, PrepareRequest{})
	if err != nil {
		t.Fatal(err)
	}
	tree, err := m.Path(ctx, w.ID)
	if err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(tree, "result.txt"), "result")
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := store.Open(ctx, m.cfg.DataDir)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	next := New(m.cfg, reopened)
	changes, err := next.Changes(ctx, w.ID)
	if err != nil || len(changes) != 1 || changes[0].Kind != "added" {
		t.Fatalf("%+v %v", changes, err)
	}
}

func TestRejectControllerStorage(t *testing.T) {
	ctx := context.Background()
	m, _ := setupManager(t, nil)
	m.cfg.LocalSources = map[string]config.LocalSource{"parent": {Kind: "folder", Path: filepath.Dir(m.cfg.DataDir)}, "data": {Kind: "folder", Path: m.cfg.DataDir}}
	for _, alias := range []string{"data", "parent"} {
		if _, err := m.Create(ctx, CreateRequest{Name: "Unauthorized", Kind: "folder", Location: alias}); !errors.Is(err, ErrDenied) {
			t.Fatal(err)
		}
	}
}

func TestReservationSurvivesManagerRecreation(t *testing.T) {
	m, db := setupManager(t, nil)
	s, err := m.Create(t.Context(), CreateRequest{Name: "Scratch", Kind: "blank"})
	if err != nil {
		t.Fatal(err)
	}
	w, err := m.Prepare(t.Context(), s.ID, PrepareRequest{})
	if err != nil {
		t.Fatal(err)
	}
	run := "11111111-1111-4111-8111-111111111111"
	if _, err = m.Reserve(t.Context(), w.ID, run); err != nil {
		t.Fatal(err)
	}
	next := New(m.cfg, db)
	if _, err = next.Changes(t.Context(), w.ID); !errors.Is(err, ErrBusy) {
		t.Fatalf("review active run: %v", err)
	}
	if err = next.Cleanup(t.Context(), w.ID); !errors.Is(err, ErrBusy) {
		t.Fatalf("cleanup active run: %v", err)
	}
	if err = next.Release(w.ID, "22222222-2222-4222-8222-222222222222"); !errors.Is(err, ErrBusy) {
		t.Fatalf("wrong run release: %v", err)
	}
	if err = next.Release(w.ID, run); err != nil {
		t.Fatal(err)
	}
	if err = next.Cleanup(t.Context(), w.ID); err != nil {
		t.Fatal(err)
	}
}

func TestQueuedGitRunUsesPinnedCommitAfterForceFetch(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("Git not installed")
	}
	ctx := context.Background()
	src := t.TempDir()
	gitCommand(t, src, "init", "--initial-branch=main")
	write(t, filepath.Join(src, "file.txt"), "first\n")
	gitCommand(t, src, "add", ".")
	gitCommand(t, src, "commit", "-m", "first")
	initial := gitCommand(t, src, "rev-parse", "HEAD")
	write(t, filepath.Join(src, "file.txt"), "pinned\n")
	gitCommand(t, src, "commit", "-am", "old tip")
	tip := gitCommand(t, src, "rev-parse", "HEAD")
	m, _ := setupManager(t, map[string]config.LocalSource{"repo": {Kind: "git", Path: src}})
	source, err := m.Create(ctx, CreateRequest{Kind: "git", Name: "Repo", Location: "repo"})
	if err != nil {
		t.Fatal(err)
	}
	task := store.Task{ID: "77777777-7777-4777-8777-777777777777", SourceID: source.ID, Branch: "main"}
	task.BaseCommit, err = m.PinTask(ctx, source.ID, task.ID, PrepareRequest{Branch: "main"})
	if err != nil || task.BaseCommit != tip {
		t.Fatalf("%s %v", task.BaseCommit, err)
	}
	gitCommand(t, src, "reset", "--hard", initial)
	write(t, filepath.Join(src, "file.txt"), "replacement\n")
	gitCommand(t, src, "commit", "-am", "replacement")
	if err := m.Fetch(ctx, source.ID); err != nil {
		t.Fatal(err)
	}
	id := "88888888-8888-4888-8888-888888888888"
	dir, err := m.PrepareRun(ctx, task, id)
	if err != nil {
		t.Fatal(err)
	}
	if gitCommand(t, dir, "rev-parse", "HEAD") != tip || read(t, filepath.Join(dir, "file.txt")) != "pinned\n" {
		t.Fatal("queued base moved")
	}
	if err := m.Release(id, id); err != nil {
		t.Fatal(err)
	}
}
