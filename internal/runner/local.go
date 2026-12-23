package runner

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"syscall"
	"time"

	"zet/internal/agent"
)

func envList(values map[string]string) []string {
	out := make([]string, 0, len(values))
	for k, v := range values {
		out = append(out, k+"="+v)
	}
	sort.Strings(out)
	return out
}

func (r *Runner) local(ctx context.Context, p agent.Profile, s agent.Spec, dir string, values map[string]string, o *output, result *Result) {
	// This mode is an explicit opt-in for trusted installed tools. A
	// process group is useful for cancellation, not a host sandbox.
	exe, err := exec.LookPath(s.Executable)
	if err != nil {
		result.Reason = "missing_executable"
		return
	}
	home, err := os.MkdirTemp("", "zet-cli-")
	if err != nil {
		result.Reason = "runner_error"
		return
	}
	defer os.RemoveAll(home)
	tmp := home
	if p.HostHome {
		home, err = os.UserHomeDir()
		if err != nil {
			result.Reason = "runner_error"
			return
		}
	}
	// Discard relative PATH entries; they would resolve in the run tree.
	var paths []string
	for _, part := range filepath.SplitList(os.Getenv("PATH")) {
		if filepath.IsAbs(part) {
			paths = append(paths, part)
		}
	}
	env := map[string]string{"PATH": strings.Join(paths, string(os.PathListSeparator)), "HOME": home, "TMPDIR": tmp, "LANG": "C.UTF-8", "TERM": "dumb"}
	for k, v := range s.Env {
		env[k] = v
	}
	for k, v := range values {
		env[k] = v
	}
	cmd := exec.CommandContext(ctx, exe, s.Args...)
	cmd.Dir = dir
	cmd.Env = envList(env)
	cmd.Stdin = strings.NewReader(s.Stdin)
	cmd.Stdout = o.stdout
	cmd.Stderr = o.stderr
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	cmd.WaitDelay = 2 * time.Second
	if err = cmd.Start(); err != nil {
		if ctx.Err() != nil {
			result.Reason = contextReason(ctx)
		} else {
			result.Reason = "start_failed"
		}
		return
	}
	result.Stopped = false
	err = cmd.Wait()
	// Kill ordinary background descendants still in the process group.
	killErr := syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
	result.Stopped = killErr == nil || errors.Is(killErr, syscall.ESRCH)
	if !result.Stopped {
		result.Reason = "cleanup_unconfirmed"
		return
	}
	if errors.Is(err, exec.ErrWaitDelay) && ctx.Err() == nil {
		result.Reason = "runner_error"
		return
	}
	if cmd.ProcessState != nil {
		code := cmd.ProcessState.ExitCode()
		if code >= 0 {
			classify(result, ctx, code)
			return
		}
	}
	if ctx.Err() != nil {
		result.Reason = contextReason(ctx)
		return
	}
	if err != nil {
		result.Reason = "process_failed"
		return
	}
	result.Reason = "runner_error"
}
