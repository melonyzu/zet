// Package runner owns execution, bounded output and process termination.
// The caller must reserve an independent workspace until Stopped is true.
package runner

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/google/uuid"
	"zet/internal/agent"
)

type Event struct {
	Stream string `json:"stream"`
	Text   string `json:"text"`
}

type Result struct {
	RunID      string    `json:"run_id"`
	Reason     string    `json:"reason"`
	ExitCode   *int      `json:"exit_code,omitempty"`
	StartedAt  time.Time `json:"started_at"`
	FinishedAt time.Time `json:"finished_at"`
	Stopped    bool      `json:"stopped"`
	Truncated  bool      `json:"truncated"`
}

type Runner struct {
	settings agent.Settings
	slots    chan struct{}
}

func New(settings agent.Settings) (*Runner, error) {
	if err := settings.Validate(); err != nil {
		return nil, err
	}
	return &Runner{settings: settings, slots: make(chan struct{}, settings.Concurrency())}, nil
}

// Run uses an administrator-configured profile. A new ID identifies the
// attempt, not the source or task. Never pass an arbitrary browser path.
func (r *Runner) Run(ctx context.Context, runID, profileID, dir, prompt string, emit func(Event)) (result Result) {
	result = Result{StartedAt: time.Now().UTC(), Stopped: true}
	defer func() { result.FinishedAt = time.Now().UTC() }()
	id, err := uuid.Parse(runID)
	if err != nil || id.String() != runID || id.Version() != 4 {
		result.Reason = "invalid_run_id"
		return
	}
	result.RunID = runID
	profile, ok := r.settings.Find(profileID)
	if !ok {
		result.Reason = "invalid_profile"
		return
	}
	spec, err := agent.Build(profile, prompt)
	if err != nil {
		result.Reason = "invalid_request"
		return
	}
	if err := validDir(dir); err != nil {
		result.Reason = "invalid_workspace"
		return
	}
	select {
	case r.slots <- struct{}{}:
		defer func() { <-r.slots }()
	case <-ctx.Done():
		result.Reason = contextReason(ctx)
		return
	}
	ctx, cancel := context.WithTimeout(ctx, profile.Duration())
	defer cancel()
	values, err := credentials(profile)
	if err != nil {
		result.Reason = "missing_credentials"
		return
	}
	output := newOutput(values, emit)
	defer func() {
		output.close()
		if result.Reason == "process_failed" {
			result.Reason = output.failureReason()
		}
		result.Truncated = output.truncated
	}()
	result.StartedAt = time.Now().UTC()
	if ctx.Err() != nil {
		result.Reason = contextReason(ctx)
		return
	}
	if profile.Mode() == "local" {
		r.local(ctx, profile, spec, dir, values, output, &result)
	} else {
		r.docker(ctx, profile, spec, dir, values, output, &result)
	}
	return
}

func validDir(dir string) error {
	if !filepath.IsAbs(dir) || filepath.Clean(dir) != dir || dir == "/" ||
		strings.ContainsAny(dir, ",\r\n\x00") {
		return errors.New("invalid workspace directory")
	}
	resolved, err := filepath.EvalSymlinks(dir)
	if err != nil || resolved != dir {
		return errors.New("workspace directory contains a symlink")
	}
	fi, err := os.Lstat(dir)
	if err != nil || !fi.IsDir() {
		return errors.New("workspace directory unavailable")
	}
	return nil
}

func credentials(p agent.Profile) (map[string]string, error) {
	values := map[string]string{}
	for dest, source := range p.Credentials {
		v, ok := os.LookupEnv(source)
		if !ok || v == "" || len(v) > 4096 || strings.ContainsAny(v, "\x00\r\n") {
			return nil, errors.New("credential variable unavailable or invalid")
		}
		values[dest] = v
	}
	return values, nil
}

func contextReason(ctx context.Context) string {
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return "timeout"
	}
	return "cancelled"
}
func classify(result *Result, ctx context.Context, code int) {
	result.ExitCode = &code
	switch {
	case ctx.Err() != nil:
		result.Reason = contextReason(ctx)
	case code == 0:
		result.Reason = "succeeded"
	case code == 126 || code == 127:
		result.Reason = "missing_executable"
	default:
		result.Reason = "process_failed"
	}
}
