package workspace

import (
	"archive/zip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"time"

	"zet/internal/git"
	"zet/internal/store"
)

type Result struct {
	Digest     string    `json:"digest"`
	Commit     string    `json:"commit,omitempty"`
	CapturedAt time.Time `json:"captured_at"`
	FileCount  int       `json:"file_count"`
}

func (m *Manager) resultDir(id string) string { return filepath.Join(m.workDir(id), "result") }
func (m *Manager) result(ctx context.Context, id string) (Result, error) {
	if _, err := m.Path(ctx, id); err != nil {
		return Result{}, err
	}
	b, err := os.ReadFile(filepath.Join(m.resultDir(id), "metadata.json"))
	if err != nil {
		return Result{}, err
	}
	var result Result
	err = json.Unmarshal(b, &result)
	if err != nil {
		return Result{}, err
	}
	return result, nil
}
func (m *Manager) Result(ctx context.Context, id string) (Result, error) {
	if !m.enter() {
		return Result{}, ErrBusy
	}
	defer m.leave()
	return m.result(ctx, id)
}
func (m *Manager) reviewPath(ctx context.Context, id string) (string, error) {
	tree, err := m.Path(ctx, id)
	if err != nil {
		return "", err
	}
	captured := filepath.Join(m.resultDir(id), "tree")
	info, err := os.Lstat(captured)
	if errors.Is(err, os.ErrNotExist) {
		return tree, nil
	}
	if err != nil {
		return "", err
	}
	if !info.IsDir() {
		return "", ErrUnsafeTree
	}
	return captured, nil
}

// Capture is idempotent after a successful freeze. The protected tree is
// never the working directory or container mount of any execution attempt.
func (m *Manager) Capture(ctx context.Context, id string) (Result, error) {
	if !m.enter() {
		return Result{}, ErrBusy
	}
	defer m.leave()
	run, err := m.db.GetRun(ctx, id)
	if err != nil {
		return Result{}, err
	}
	if run.Kind != "agent" || !store.Terminal(run.Status) || !run.Stopped || run.WorkspaceID != id {
		return Result{}, store.ErrState
	}
	if r, err := m.result(ctx, id); err == nil {
		return r, nil
	} else if !errors.Is(err, os.ErrNotExist) {
		return Result{}, err
	}
	tree, err := m.Path(ctx, id)
	if err != nil {
		return Result{}, err
	}
	temp, err := os.MkdirTemp(m.workDir(id), ".capture-")
	if err != nil {
		return Result{}, err
	}
	defer os.RemoveAll(temp)
	saved := filepath.Join(temp, "tree")
	if err := copyTree(ctx, tree, saved); err != nil {
		return Result{}, err
	}
	manifest, err := scan(ctx, saved, nil)
	if err != nil {
		return Result{}, err
	}
	data, err := json.Marshal(manifest)
	if err != nil {
		return Result{}, err
	}
	sum := sha256.Sum256(data)
	result := Result{Digest: hex.EncodeToString(sum[:]), CapturedAt: time.Now().UTC(), FileCount: len(manifest)}
	task, err := m.db.GetTask(ctx, run.TaskID)
	if err != nil {
		return Result{}, err
	}
	if task.BaseCommit != "" {
		repo := filepath.Join(m.sourceDir(task.SourceID), "repo.git")
		if err := checkGitSize(ctx, repo); err != nil {
			return Result{}, err
		}
		files := make([]git.SnapshotFile, 0, len(manifest))
		for name, rec := range manifest {
			files = append(files, git.SnapshotFile{Path: name, Executable: rec.Executable})
		}
		sort.Slice(files, func(i, j int) bool { return files[i].Path < files[j].Path })
		result.Commit, err = git.Capture(ctx, repo, saved, task.BaseCommit, id, files)
		if err != nil {
			return Result{}, err
		}
		if err := checkGitSize(ctx, repo); err != nil {
			return Result{}, err
		}
	}
	b, err := json.Marshal(result)
	if err != nil {
		return Result{}, err
	}
	if err := os.WriteFile(filepath.Join(temp, "metadata.json"), b, 0600); err != nil {
		return Result{}, err
	}
	if err := os.Rename(temp, m.resultDir(id)); err != nil {
		return Result{}, err
	}
	return result, nil
}
func (m *Manager) mergeContext(ctx context.Context, id string) (Result, store.Task, string, error) {
	r, err := m.result(ctx, id)
	if err != nil {
		return r, store.Task{}, "", err
	}
	run, err := m.db.GetRun(ctx, id)
	if err != nil {
		return r, store.Task{}, "", err
	}
	task, err := m.db.GetTask(ctx, run.TaskID)
	if err != nil {
		return r, task, "", err
	}
	if r.Commit == "" || task.BaseCommit == "" {
		return r, task, "", ErrInvalid
	}
	return r, task, filepath.Join(m.sourceDir(task.SourceID), "repo.git"), nil
}
func (m *Manager) MergePreview(ctx context.Context, id string) (git.MergePreview, error) {
	if !m.enter() {
		return git.MergePreview{}, ErrBusy
	}
	defer m.leave()
	r, t, repo, err := m.mergeContext(ctx, id)
	if err != nil {
		return git.MergePreview{}, err
	}
	return git.PreviewMerge(ctx, repo, t.Branch, r.Commit, id)
}
func (m *Manager) Approve(ctx context.Context, id, candidate, target, tree string) (string, error) {
	if !m.enter() {
		return "", ErrBusy
	}
	defer m.leave()
	r, t, repo, err := m.mergeContext(ctx, id)
	if err != nil {
		return "", err
	}
	if r.Commit != candidate {
		return "", git.ErrStale
	}
	return git.Approve(ctx, repo, t.Branch, candidate, id, target, tree)
}
func (m *Manager) ResultCommits(ctx context.Context, id string) ([]git.Commit, error) {
	if !m.enter() {
		return nil, ErrBusy
	}
	defer m.leave()
	r, _, repo, err := m.mergeContext(ctx, id)
	if err != nil {
		return nil, err
	}
	return git.CommitHistory(ctx, repo, r.Commit)
}

// Export prepares a bounded complete archive before sending response headers.
// Only already captured trees can be exported; no original paths are exposed.
func (m *Manager) Export(ctx context.Context, id string) (*os.File, error) {
	if !m.enter() {
		return nil, ErrBusy
	}
	defer m.leave()
	if _, err := m.result(ctx, id); err != nil {
		return nil, err
	}
	tree := filepath.Join(m.resultDir(id), "tree")
	if _, err := scan(ctx, tree, nil); err != nil {
		return nil, err
	}
	root, err := os.OpenRoot(tree)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	f, err := os.CreateTemp("", "zet-export-*.zip")
	if err != nil {
		return nil, err
	}
	ok := false
	defer func() {
		if !ok {
			f.Close()
			os.Remove(f.Name())
		}
	}()
	zw := zip.NewWriter(f)
	var total int64
	err = fs.WalkDir(root.FS(), ".", func(name string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if name == "." {
			return nil
		}
		if !validPath(name) {
			return ErrUnsafeTree
		}
		info, err := root.Lstat(name)
		if err != nil {
			return err
		}
		h, err := zip.FileInfoHeader(info)
		if err != nil {
			return err
		}
		h.Name = name
		if info.IsDir() {
			h.Name += "/"
			_, err = zw.CreateHeader(h)
			return err
		}
		if !info.Mode().IsRegular() {
			return ErrUnsafeTree
		}
		in, err := openRegular(root, name, info)
		if err != nil {
			return err
		}
		defer in.Close()
		h.Method = zip.Deflate
		w, err := zw.CreateHeader(h)
		if err != nil {
			return err
		}
		n, err := io.Copy(w, io.LimitReader(contextReader{ctx, in}, maxTreeBytes-total+1))
		total += n
		if err != nil {
			return err
		}
		if total > maxTreeBytes || n != info.Size() {
			return ErrTreeLimit
		}
		return nil
	})
	if closeErr := zw.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return nil, err
	}
	if _, err = f.Seek(0, io.SeekStart); err != nil {
		return nil, err
	}
	ok = true
	return f, nil
}
