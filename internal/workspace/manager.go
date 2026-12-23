// Package workspace manages immutable imported sources and per-attempt
// working copies. Git is a source kind, not a requirement for a workspace.
package workspace

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/google/uuid"
	"zet/internal/config"
	"zet/internal/git"
	"zet/internal/store"
)

var (
	ErrInvalid = errors.New("invalid source or workspace request")
	ErrDenied  = errors.New("source is not explicitly authorized by the configuration")
	ErrBusy    = errors.New("another workspace operation is in progress")
	ErrLimit   = errors.New("source or workspace limit reached")
	ErrCleaned = errors.New("workspace has been cleaned up")
)

const maxSources = 32
const maxWorkspaces = 64

type Manager struct {
	cfg  config.Config
	db   *store.Store
	gate chan struct{}
}

func New(cfg config.Config, db *store.Store) *Manager {
	return &Manager{cfg: cfg, db: db, gate: make(chan struct{}, 1)}
}

func (m *Manager) enter() bool {
	select {
	case m.gate <- struct{}{}:
		return true
	default:
		return false
	}
}
func (m *Manager) leave() { <-m.gate }

type Option struct {
	Kind     string `json:"kind"`
	Location string `json:"location"`
}

func (m *Manager) Options() []Option {
	out := []Option{{Kind: "blank"}}
	for alias, source := range m.cfg.LocalSources {
		out = append(out, Option{source.Kind, alias})
	}
	for _, url := range m.cfg.RemoteGitURLs {
		out = append(out, Option{"git", url})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Kind != out[j].Kind {
			return out[i].Kind < out[j].Kind
		}
		return out[i].Location < out[j].Location
	})
	return out
}

var idPattern = regexp.MustCompile(`^[a-f0-9]{8}-[a-f0-9]{4}-[a-f0-9]{4}-[a-f0-9]{4}-[a-f0-9]{12}$`)

func validID(id string) bool { return idPattern.MatchString(id) }

func newID() (string, error) { id, err := uuid.NewRandom(); return id.String(), err }

func ensurePrivate(dir string) error {
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	info, err := os.Lstat(dir)
	if err != nil {
		return err
	}
	if !info.IsDir() || info.Mode().Perm()&0077 != 0 {
		return errors.New("workspace storage must be a private real directory")
	}
	return nil
}

func (m *Manager) sourceDir(id string) string { return filepath.Join(m.cfg.DataDir, "sources", id) }
func (m *Manager) workDir(id string) string   { return filepath.Join(m.cfg.DataDir, "workspaces", id) }

func validName(s string) bool {
	if s == "" || len(s) > 100 || !utf8.ValidString(s) {
		return false
	}
	for _, r := range s {
		if unicode.IsControl(r) {
			return false
		}
	}
	return true
}

type CreateRequest struct {
	Name     string `json:"name"`
	Kind     string `json:"kind"`
	Location string `json:"location,omitempty"`
}

func (m *Manager) Create(ctx context.Context, req CreateRequest) (store.Source, error) {
	if !m.enter() {
		return store.Source{}, ErrBusy
	}
	defer m.leave()
	req.Name = strings.TrimSpace(req.Name)
	if !validName(req.Name) {
		return store.Source{}, ErrInvalid
	}
	location, transport, err := m.resolve(ctx, req.Kind, req.Location)
	if err != nil {
		return store.Source{}, err
	}
	list, err := m.db.ListSources(ctx)
	if err != nil {
		return store.Source{}, err
	}
	if len(list) >= maxSources {
		return store.Source{}, ErrLimit
	}
	id, err := newID()
	if err != nil {
		return store.Source{}, err
	}
	if err := ensurePrivate(filepath.Join(m.cfg.DataDir, "sources")); err != nil {
		return store.Source{}, err
	}
	dir := m.sourceDir(id)
	if err := os.Mkdir(dir, 0700); err != nil {
		return store.Source{}, err
	}
	ok := false
	defer func() {
		if !ok {
			_ = os.RemoveAll(dir)
		}
	}()
	switch req.Kind {
	case "folder":
		if err := copyTree(ctx, location, filepath.Join(dir, "tree")); err != nil {
			return store.Source{}, err
		}
	case "git":
		if err := git.CloneBare(ctx, location, filepath.Join(dir, "repo.git"), transport); err != nil {
			return store.Source{}, err
		}
		if err := checkGitSize(ctx, filepath.Join(dir, "repo.git")); err != nil {
			return store.Source{}, err
		}
	case "blank":
		if err := os.Mkdir(filepath.Join(dir, "tree"), 0700); err != nil {
			return store.Source{}, err
		}
	}
	now := time.Now().UTC().Truncate(time.Second)
	source := store.Source{ID: id, Name: req.Name, Kind: req.Kind, Location: req.Location, CreatedAt: now, UpdatedAt: now}
	if err := m.db.InsertSource(ctx, source); err != nil {
		return store.Source{}, err
	}
	ok = true
	return source, nil
}

func (m *Manager) Source(ctx context.Context, id string) (store.Source, error) {
	if !validID(id) {
		return store.Source{}, ErrInvalid
	}
	return m.db.GetSource(ctx, id)
}

func (m *Manager) Fetch(ctx context.Context, id string) error {
	if !m.enter() {
		return ErrBusy
	}
	defer m.leave()
	s, err := m.Source(ctx, id)
	if err != nil {
		return err
	}
	if s.Kind != "git" {
		return ErrInvalid
	}
	loc, transport, err := m.resolve(ctx, s.Kind, s.Location)
	if err != nil {
		return err
	}
	repo := filepath.Join(m.sourceDir(id), "repo.git")
	if err := git.Fetch(ctx, repo, loc, transport); err != nil {
		return err
	}
	if err := checkGitSize(ctx, repo); err != nil {
		return err
	}
	return m.db.TouchSource(ctx, id, time.Now().UTC())
}

func (m *Manager) Branches(ctx context.Context, id string) ([]git.Branch, error) {
	if !m.enter() {
		return nil, ErrBusy
	}
	defer m.leave()
	s, err := m.Source(ctx, id)
	if err != nil {
		return nil, err
	}
	if s.Kind != "git" {
		return nil, ErrInvalid
	}
	return git.Branches(ctx, filepath.Join(m.sourceDir(id), "repo.git"))
}

func (m *Manager) Commits(ctx context.Context, id, branch string) ([]git.Commit, error) {
	if !m.enter() {
		return nil, ErrBusy
	}
	defer m.leave()
	s, err := m.Source(ctx, id)
	if err != nil {
		return nil, err
	}
	if s.Kind != "git" {
		return nil, ErrInvalid
	}
	return git.Commits(ctx, filepath.Join(m.sourceDir(id), "repo.git"), branch)
}

type PrepareRequest struct {
	Branch     string `json:"branch,omitempty"`
	BaseCommit string `json:"base_commit,omitempty"`
}

func (m *Manager) Prepare(ctx context.Context, sourceID string, req PrepareRequest) (store.Workspace, error) {
	id, err := newID()
	if err != nil {
		return store.Workspace{}, err
	}
	return m.prepare(ctx, sourceID, req, id, "", "")
}

// PinTask runs at submission, not at job start. All variants share the
// exact protected commit even if the source is fetched while queued.
func (m *Manager) PinTask(ctx context.Context, sourceID, taskID string, req PrepareRequest) (string, error) {
	if !validID(taskID) {
		return "", ErrInvalid
	}
	if !m.enter() {
		return "", ErrBusy
	}
	defer m.leave()
	s, err := m.Source(ctx, sourceID)
	if err != nil {
		return "", err
	}
	if s.Kind != "git" {
		if req.Branch != "" || req.BaseCommit != "" {
			return "", ErrInvalid
		}
		return "", nil
	}
	return git.PinTask(ctx, filepath.Join(m.sourceDir(sourceID), "repo.git"), taskID, req.Branch, req.BaseCommit)
}

// PrepareRun uses the run ID itself as the workspace ID. A reservation is
// created before the workspace record becomes visible to the API.
func (m *Manager) PrepareRun(ctx context.Context, t store.Task, runID string) (string, error) {
	w, err := m.prepare(ctx, t.SourceID, PrepareRequest{Branch: t.Branch, BaseCommit: t.BaseCommit}, runID, t.ID, "")
	if err != nil {
		return "", err
	}
	return filepath.Join(m.workDir(w.ID), "tree"), nil
}

// PrepareTest copies the stopped candidate, excluding its untrusted Git
// metadata. Tests cannot change the candidate workspace.
func (m *Manager) PrepareTest(ctx context.Context, t store.Task, runID, parentID string) (string, error) {
	w, err := m.prepare(ctx, t.SourceID, PrepareRequest{Branch: t.Branch, BaseCommit: t.BaseCommit}, runID, t.ID, parentID)
	if err != nil {
		return "", err
	}
	return filepath.Join(m.workDir(w.ID), "tree"), nil
}
func (m *Manager) prepare(ctx context.Context, sourceID string, req PrepareRequest, id, taskID, parentID string) (store.Workspace, error) {
	if !validID(id) || taskID != "" && !validID(taskID) || parentID != "" && !validID(parentID) {
		return store.Workspace{}, ErrInvalid
	}
	if !m.enter() {
		return store.Workspace{}, ErrBusy
	}
	defer m.leave()
	s, err := m.Source(ctx, sourceID)
	if err != nil {
		return store.Workspace{}, err
	}
	if s.Kind != "git" && (req.Branch != "" || req.BaseCommit != "") {
		return store.Workspace{}, ErrInvalid
	}
	n, err := m.db.CountWorkspaces(ctx)
	if err != nil {
		return store.Workspace{}, err
	}
	if n >= maxWorkspaces {
		return store.Workspace{}, ErrLimit
	}
	if err := ensurePrivate(filepath.Join(m.cfg.DataDir, "workspaces")); err != nil {
		return store.Workspace{}, err
	}
	dir := m.workDir(id)
	if err := os.Mkdir(dir, 0700); err != nil {
		return store.Workspace{}, err
	}
	ok := false
	defer func() {
		if !ok {
			_ = os.RemoveAll(dir)
		}
	}()
	tree := filepath.Join(dir, "tree")
	var sha string
	if parentID != "" {
		parent, err := m.Get(ctx, parentID)
		if err != nil {
			return store.Workspace{}, err
		}
		if parent.SourceID != sourceID {
			return store.Workspace{}, ErrInvalid
		}
		if err := m.unreserved(parentID); err != nil {
			return store.Workspace{}, err
		}
		source, err := m.reviewPath(ctx, parentID)
		if err != nil {
			return store.Workspace{}, err
		}
		if err := copyTree(ctx, source, tree); err != nil {
			return store.Workspace{}, err
		}
		sha = parent.BaseCommit
	} else if s.Kind == "git" {
		repo := filepath.Join(m.sourceDir(sourceID), "repo.git")
		if err := checkGitSize(ctx, repo); err != nil {
			return store.Workspace{}, err
		}
		if taskID != "" {
			sha = req.BaseCommit
			if err := git.CheckoutTask(ctx, repo, tree, id, taskID, sha); err != nil {
				return store.Workspace{}, err
			}
		} else {
			sha, err = git.Pin(ctx, repo, req.Branch, req.BaseCommit)
			if err != nil {
				return store.Workspace{}, err
			}
			if err := git.Checkout(ctx, repo, tree, id, sha); err != nil {
				return store.Workspace{}, err
			}
		}
		if err := checkGitSize(ctx, filepath.Join(tree, ".git")); err != nil {
			return store.Workspace{}, err
		}
	} else {
		if err := copyTree(ctx, filepath.Join(m.sourceDir(sourceID), "tree"), tree); err != nil {
			return store.Workspace{}, err
		}
	}
	if err := copyTree(ctx, tree, filepath.Join(dir, "baseline")); err != nil {
		return store.Workspace{}, err
	}
	w := store.Workspace{ID: id, SourceID: sourceID, Branch: req.Branch, BaseCommit: sha, CreatedAt: time.Now().UTC().Truncate(time.Second)}
	if taskID != "" {
		if err := m.writeReservation(id, id); err != nil {
			return store.Workspace{}, err
		}
	}
	if err := m.db.InsertWorkspace(ctx, w); err != nil {
		return store.Workspace{}, err
	}
	ok = true
	return w, nil
}

func (m *Manager) Get(ctx context.Context, id string) (store.Workspace, error) {
	if !validID(id) {
		return store.Workspace{}, ErrInvalid
	}
	return m.db.GetWorkspace(ctx, id)
}

// Path is for the runner; the HTTP layer must never return host paths.
// Only tree is eligible for a mount, not the protected baseline or parent.
func (m *Manager) Path(ctx context.Context, id string) (string, error) {
	w, err := m.Get(ctx, id)
	if err != nil {
		return "", err
	}
	if w.CleanedAt != nil {
		return "", ErrCleaned
	}
	if err := m.unreserved(id); err != nil {
		return "", err
	}
	p := filepath.Join(m.workDir(id), "tree")
	fi, err := os.Lstat(p)
	if err != nil {
		return "", err
	}
	if !fi.IsDir() {
		return "", ErrUnsafeTree
	}
	return p, nil
}

func (m *Manager) Changes(ctx context.Context, id string) ([]Change, error) {
	if !m.enter() {
		return nil, ErrBusy
	}
	defer m.leave()
	tree, err := m.reviewPath(ctx, id)
	if err != nil {
		return nil, err
	}
	before, err := scan(ctx, filepath.Join(m.workDir(id), "baseline"), nil)
	if err != nil {
		return nil, err
	}
	after, err := scan(ctx, tree, nil)
	if err != nil {
		return nil, err
	}
	return compare(before, after), nil
}

func (m *Manager) Diff(ctx context.Context, id, name string) (Diff, error) {
	if !m.enter() {
		return Diff{}, ErrBusy
	}
	defer m.leave()
	tree, err := m.reviewPath(ctx, id)
	if err != nil {
		return Diff{}, err
	}
	return diffFile(ctx, filepath.Join(m.workDir(id), "baseline"), tree, name)
}

// Cleanup refuses reserved workspaces. It
// removes the generated workspace, retaining its database history and base
// ref. The source directory and original local folder are never modified.
func (m *Manager) Cleanup(ctx context.Context, id string) error {
	if !m.enter() {
		return ErrBusy
	}
	defer m.leave()
	w, err := m.Get(ctx, id)
	if err != nil {
		return err
	}
	if w.CleanedAt != nil {
		return nil
	}
	if err := m.unreserved(id); err != nil {
		return err
	}
	if err := ensurePrivate(filepath.Join(m.cfg.DataDir, "workspaces")); err != nil {
		return err
	}
	if err := os.RemoveAll(m.workDir(id)); err != nil {
		return fmt.Errorf("cleanup workspace: %w", err)
	}
	return m.db.MarkWorkspaceCleaned(ctx, id, time.Now().UTC())
}

// File describes a regular file in the working tree, excluding .git metadata.
type File struct {
	Path       string `json:"path"`
	Size       int64  `json:"size"`
	Executable bool   `json:"executable"`
}

func (m *Manager) Files(ctx context.Context, id string) ([]File, error) {
	if !m.enter() {
		return nil, ErrBusy
	}
	defer m.leave()
	tree, err := m.reviewPath(ctx, id)
	if err != nil {
		return nil, err
	}
	manifest, err := scan(ctx, tree, nil)
	if err != nil {
		return nil, err
	}
	out := make([]File, 0, len(manifest))
	for p, f := range manifest {
		out = append(out, File{p, f.Size, f.Executable})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Path < out[j].Path })
	return out, nil
}

type Preview struct {
	Path   string `json:"path"`
	Size   int    `json:"size"`
	Binary bool   `json:"binary"`
	Text   string `json:"text,omitempty"`
}

func (m *Manager) Preview(ctx context.Context, id, name string) (Preview, error) {
	if !m.enter() {
		return Preview{}, ErrBusy
	}
	defer m.leave()
	tree, err := m.reviewPath(ctx, id)
	if err != nil {
		return Preview{}, err
	}
	contents, exists, err := readSmall(ctx, tree, name)
	if err != nil {
		return Preview{}, err
	}
	if !exists {
		return Preview{}, os.ErrNotExist
	}
	p := Preview{Path: name, Size: len(contents), Binary: !utf8.Valid(contents) || strings.ContainsRune(string(contents), 0)}
	if !p.Binary {
		p.Text = string(contents)
	}
	return p, nil
}
