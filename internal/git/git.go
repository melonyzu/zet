// Package git invokes Git for controller-owned repositories. No command is
// constructed through a shell, and agent-controlled .git directories are
// never used as inputs to these operations.
package git

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"time"
)

var (
	ErrMissing = errors.New("Git is not installed")
	ErrRef     = errors.New("invalid branch or commit")
	ErrTree    = errors.New("symlinks and submodules are not supported in Git workspaces")
	ErrOutput  = errors.New("Git output limit exceeded")
)

const maxOutput = 4 << 20

type commandError struct {
	code   int
	err    error
	stderr string
}

func (e *commandError) Error() string {
	return fmt.Sprintf("git failed (exit %d): %s", e.code, e.stderr)
}
func (e *commandError) Unwrap() error { return e.err }
func exitCode(err error, code int) bool {
	var e *commandError
	return errors.As(err, &e) && e.code == code
}

type limitedBuffer struct {
	bytes.Buffer
	limit    int
	overflow bool
}

func (b *limitedBuffer) Write(p []byte) (int, error) {
	n := len(p)
	room := b.limit - b.Len()
	if room < n {
		b.overflow = true
	}
	if room > 0 {
		if room > n {
			room = n
		}
		_, _ = b.Buffer.Write(p[:room])
	}
	return n, nil
}

// run sets the Git config/environment from scratch. Only the requested
// transport is allowed. No credential helper, hooks, redirects or lazy fetch.
func run(ctx context.Context, dir, transport string, args ...string) ([]byte, error) {
	return runInput(ctx, dir, transport, nil, "", args...)
}

func runInput(ctx context.Context, dir, transport string, input io.Reader, index string, args ...string) ([]byte, error) {
	bin, err := exec.LookPath("git")
	if err != nil {
		return nil, ErrMissing
	}
	ctx, cancel := context.WithTimeout(ctx, 90*time.Second)
	defer cancel()
	opts := []string{
		"-c", "protocol.allow=never",
		"-c", "core.hooksPath=/dev/null",
		"-c", "core.fsmonitor=false",
		"-c", "credential.helper=",
		"-c", "http.followRedirects=false",
		"-c", "submodule.recurse=false",
		"-c", "fetch.fsckObjects=true",
		"-c", "transfer.fsckObjects=true",
		"-c", "gc.auto=0",
		"-c", "maintenance.auto=false",
		"-c", "core.protectNTFS=true",
		"-c", "core.protectHFS=true",
	}
	if transport == "file" || transport == "https" {
		opts = append(opts, "-c", "protocol."+transport+".allow=always")
	}
	cmd := exec.CommandContext(ctx, bin, append(opts, args...)...)
	cmd.Dir = dir
	cmd.Env = []string{
		"PATH=" + os.Getenv("PATH"),
		"LC_ALL=C",
		"HOME=/nonexistent",
		"GIT_CONFIG_NOSYSTEM=1",
		"GIT_CONFIG_GLOBAL=/dev/null",
		"GIT_TEMPLATE_DIR=/nonexistent",
		"GIT_TERMINAL_PROMPT=0",
		"GIT_NO_LAZY_FETCH=1",
		"GIT_OPTIONAL_LOCKS=0",
	}
	cmd.Stdin = input
	if index != "" {
		cmd.Env = append(cmd.Env, "GIT_INDEX_FILE="+index)
	}
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error {
		err := syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		if errors.Is(err, syscall.ESRCH) {
			return os.ErrProcessDone
		}
		return err
	}
	cmd.WaitDelay = 2 * time.Second
	out, diagnostics := &limitedBuffer{limit: maxOutput}, &limitedBuffer{limit: 16384}
	cmd.Stdout, cmd.Stderr = out, diagnostics
	err = cmd.Run()
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if out.overflow {
		return nil, ErrOutput
	}
	if err != nil {
		var ee *exec.ExitError
		if errors.As(err, &ee) {
			return out.Bytes(), &commandError{ee.ExitCode(), err, strings.TrimSpace(diagnostics.String())}
		}
		return nil, err
	}
	return out.Bytes(), nil
}

// CloneBare imports refs and objects, without checking out source contents.
func CloneBare(ctx context.Context, location, destination, transport string) error {
	_, err := run(ctx, filepath.Dir(destination), transport, "clone", "--bare", "--no-local", "--no-hardlinks", "--no-tags", "--no-recurse-submodules", "--", location, destination)
	return err
}

func Fetch(ctx context.Context, repo, location, transport string) error {
	_, err := run(ctx, repo, transport, "fetch", "--atomic", "--prune", "--no-tags", "--no-recurse-submodules", "--", location, "+refs/heads/*:refs/heads/*")
	return err
}

type Branch struct {
	Name   string `json:"name"`
	Commit string `json:"commit"`
}

func Branches(ctx context.Context, repo string) ([]Branch, error) {
	raw, err := run(ctx, repo, "", "for-each-ref", "--format=%(refname)%09%(objectname)", "refs/heads/")
	if err != nil {
		return nil, err
	}
	out := []Branch{}
	for _, line := range strings.Split(strings.TrimSpace(string(raw)), "\n") {
		if line == "" {
			continue
		}
		ref, oid, ok := strings.Cut(line, "\t")
		if !ok || !strings.HasPrefix(ref, "refs/heads/") || !validOID(oid) {
			return nil, fmt.Errorf("unexpected Git ref output")
		}
		out = append(out, Branch{strings.TrimPrefix(ref, "refs/heads/"), oid})
	}
	return out, nil
}

var oidPattern = regexp.MustCompile(`^(?:[a-f0-9]{40}|[a-f0-9]{64})$`)

func validOID(oid string) bool { return oidPattern.MatchString(oid) }

func resolveBranch(ctx context.Context, repo, branch string) (string, error) {
	if branch == "" || len(branch) > 256 || strings.HasPrefix(branch, "-") {
		return "", ErrRef
	}
	ref := "refs/heads/" + branch
	if _, err := run(ctx, repo, "", "check-ref-format", ref); err != nil {
		return "", fmt.Errorf("%w: branch name", ErrRef)
	}
	raw, err := run(ctx, repo, "", "rev-parse", "--verify", "--end-of-options", ref+"^{commit}")
	if err != nil {
		return "", fmt.Errorf("%w: branch not found", ErrRef)
	}
	oid := strings.TrimSpace(string(raw))
	if !validOID(oid) {
		return "", ErrRef
	}
	return oid, nil
}

// Pin resolves the branch and checks that a requested full commit is a
// reachable commit, not an arbitrary revision expression or tag.
func Pin(ctx context.Context, repo, branch, requested string) (string, error) {
	tip, err := resolveBranch(ctx, repo, branch)
	if err != nil {
		return "", err
	}
	if requested == "" || requested == tip {
		return tip, nil
	}
	if !validOID(requested) {
		return "", ErrRef
	}
	raw, err := run(ctx, repo, "", "rev-parse", "--verify", "--end-of-options", requested+"^{commit}")
	if err != nil || strings.TrimSpace(string(raw)) != requested {
		return "", ErrRef
	}
	_, err = run(ctx, repo, "", "merge-base", "--is-ancestor", requested, tip)
	if exitCode(err, 1) {
		return "", fmt.Errorf("%w: commit is not reachable from branch", ErrRef)
	}
	if err != nil {
		return "", err
	}
	return requested, nil
}

type Commit struct {
	ID          string    `json:"id"`
	CommittedAt time.Time `json:"committed_at"`
	Subject     string    `json:"subject"`
}

func Commits(ctx context.Context, repo, branch string) ([]Commit, error) {
	tip, err := resolveBranch(ctx, repo, branch)
	if err != nil {
		return nil, err
	}
	return CommitHistory(ctx, repo, tip)
}

func CommitHistory(ctx context.Context, repo, tip string) ([]Commit, error) {
	if !validOID(tip) {
		return nil, ErrRef
	}
	raw, err := run(ctx, repo, "", "log", "-n", "50", "--format=%H%x09%ct%x09%s", tip, "--")
	if err != nil {
		return nil, err
	}
	out := []Commit{}
	for _, line := range strings.Split(strings.TrimSuffix(string(raw), "\n"), "\n") {
		if line == "" {
			continue
		}
		parts := strings.SplitN(line, "\t", 3)
		if len(parts) != 3 || !validOID(parts[0]) {
			return nil, fmt.Errorf("unexpected Git log output")
		}
		unix, err := strconv.ParseInt(parts[1], 10, 64)
		if err != nil {
			return nil, err
		}
		out = append(out, Commit{parts[0], time.Unix(unix, 0).UTC(), strings.ToValidUTF8(parts[2], "\uFFFD")})
	}
	return out, nil
}

func supportedTree(ctx context.Context, repo, oid string) error {
	raw, err := run(ctx, repo, "", "ls-tree", "-r", "-z", "--full-tree", oid)
	if err != nil {
		return err
	}
	for _, entry := range bytes.Split(raw, []byte{0}) {
		if len(entry) == 0 {
			continue
		}
		if bytes.HasPrefix(entry, []byte("120000 ")) || bytes.HasPrefix(entry, []byte("160000 ")) {
			return ErrTree
		}
	}
	return nil
}

// Checkout copies objects over normal Git transport. The agent is given
// only destination, with no origin and no link to the managed object store.
func Checkout(ctx context.Context, repo, destination, id, oid string) error {
	return checkout(ctx, repo, destination, id, oid, "")
}

// PinTask protects the selected object even after a force-fetch moves its branch.
func PinTask(ctx context.Context, repo, taskID, branch, requested string) (string, error) {
	if len(taskID) != 36 {
		return "", ErrRef
	}
	oid, err := Pin(ctx, repo, branch, requested)
	if err != nil {
		return "", err
	}
	_, err = run(ctx, repo, "", "update-ref", "refs/zet/tasks/"+taskID, oid)
	return oid, err
}
func CheckoutTask(ctx context.Context, repo, destination, id, taskID, oid string) error {
	if len(taskID) != 36 || !validOID(oid) {
		return ErrRef
	}
	ref := "refs/zet/tasks/" + taskID
	raw, err := run(ctx, repo, "", "rev-parse", "--verify", "--end-of-options", ref+"^{commit}")
	if err != nil || strings.TrimSpace(string(raw)) != oid {
		return ErrRef
	}
	return checkout(ctx, repo, destination, id, oid, ref)
}
func checkout(ctx context.Context, repo, destination, id, oid, pinRef string) error {
	if !validOID(oid) || len(id) != 36 {
		return ErrRef
	}
	if err := supportedTree(ctx, repo, oid); err != nil {
		return err
	}
	if _, err := run(ctx, filepath.Dir(destination), "file", "clone", "--no-local", "--no-hardlinks", "--no-checkout", "--no-tags", "--no-recurse-submodules", "--", repo, destination); err != nil {
		return err
	}
	if pinRef != "" {
		// A pinned task may be unreachable from all current source heads.
		if _, err := run(ctx, destination, "file", "fetch", "--no-tags", "--no-recurse-submodules", "origin", pinRef); err != nil {
			return err
		}
	}
	if _, err := run(ctx, destination, "", "switch", "-c", "zet/"+id, oid); err != nil {
		return err
	}
	if _, err := run(ctx, destination, "", "remote", "remove", "origin"); err != nil {
		return err
	}
	if _, err := os.Lstat(filepath.Join(destination, ".git", "objects", "info", "alternates")); !os.IsNotExist(err) {
		return errors.New("workspace unexpectedly shares Git objects")
	}
	_, err := run(ctx, repo, "", "update-ref", "refs/zet/bases/"+id, oid)
	return err
}

// MergeConflict previews a merge of two full commits already present in a
// managed repository. It never updates a ref or checkout. Object writes
// performed by merge-tree remain in the controller's repository.
func MergeConflict(ctx context.Context, repo, target, candidate string) (bool, error) {
	if !validOID(target) || !validOID(candidate) {
		return false, ErrRef
	}
	_, err := run(ctx, repo, "", "merge-tree", "--write-tree", target, candidate)
	if exitCode(err, 1) {
		return true, nil
	}
	return false, err
}
