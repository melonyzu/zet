package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"

	"github.com/google/uuid"
	"zet/internal/agent"
	"zet/internal/runner"
	"zet/internal/workspace"
)

// Lock prevents the diagnostic command and the HTTP controller from
// concurrently managing different instances of the same data directory.
func lockController(dir string) (func(), error) {
	if err := os.MkdirAll(dir, 0700); err != nil {
		return nil, err
	}
	info, err := os.Lstat(dir)
	if err != nil {
		return nil, err
	}
	if !info.IsDir() || info.Mode().Perm()&0077 != 0 {
		return nil, errors.New("data directory must be a real private directory (0700)")
	}
	f, err := os.OpenFile(filepath.Join(dir, "controller.lock"), os.O_CREATE|os.O_RDWR|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0600)
	if err != nil {
		return nil, err
	}
	info, err = f.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0077 != 0 {
		f.Close()
		return nil, errors.New("controller lock must be a private regular file")
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		f.Close()
		return nil, errors.New("another Zet controller is using this data directory")
	}
	return func() { _ = syscall.Flock(int(f.Fd()), syscall.LOCK_UN); _ = f.Close() }, nil
}

func runOnce(args []string) error {
	if os.Geteuid() == 0 {
		return errors.New("run Zet as an unprivileged user")
	}
	f := flag.NewFlagSet("run-once", flag.ContinueOnError)
	configPath := f.String("config", "zet.json", "Configuration file")
	profileID := f.String("profile", "", "Configured agent profile ID")
	sourceID := f.String("source", "", "Imported source ID; omit to create a blank source")
	branch := f.String("branch", "", "Source Git branch")
	commit := f.String("commit", "", "Source Git commit")
	confirmLocal := f.Bool("confirm-local", false, "Acknowledge trusted local execution is not sandboxed")
	if err := f.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if f.NArg() != 0 || *profileID == "" {
		return errors.New("run-once requires --profile and a prompt on stdin")
	}
	cfg, db, unlock, err := open(*configPath)
	if err != nil {
		return err
	}
	defer unlock()
	defer db.Close()
	p, ok := cfg.Agents.Find(*profileID)
	if !ok {
		return errors.New("unknown agent profile")
	}
	if p.Mode() == "local" && !*confirmLocal {
		return errors.New("local execution requires --confirm-local")
	}
	prompt, err := io.ReadAll(io.LimitReader(os.Stdin, agent.MaxPrompt+1))
	if err != nil {
		return err
	}
	if _, err = agent.Build(p, string(prompt)); err != nil {
		return err
	}
	r, err := runner.New(cfg.Agents)
	if err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	m := workspace.New(cfg, db)
	if *sourceID == "" {
		if *branch != "" || *commit != "" {
			return errors.New("branch/commit require a Git source")
		}
		s, err := m.Create(ctx, workspace.CreateRequest{Name: "Scratch", Kind: "blank"})
		if err != nil {
			return err
		}
		*sourceID = s.ID
	}
	w, err := m.Prepare(ctx, *sourceID, workspace.PrepareRequest{Branch: *branch, BaseCommit: *commit})
	if err != nil {
		return err
	}
	runID, err := uuid.NewRandom()
	if err != nil {
		return err
	}
	dir, err := m.Reserve(ctx, w.ID, runID.String())
	if err != nil {
		return err
	}
	fmt.Fprintf(os.Stderr, "Workspace: %s\nRun: %s\n", w.ID, runID)
	if p.Mode() == "local" {
		fmt.Fprintln(os.Stderr, "Trusted local run: filesystem, network and resource limits are not enforced.")
	}
	// Stream text to its corresponding stream, with secrets removed first.
	res := r.Run(ctx, runID.String(), p.ID, dir, string(prompt), func(e runner.Event) {
		dst := os.Stdout
		if e.Stream != "stdout" {
			dst = os.Stderr
		}
		fmt.Fprint(dst, e.Text)
	})
	if res.Stopped {
		if err = m.Release(w.ID, runID.String()); err != nil {
			return err
		}
	}
	fmt.Fprintln(os.Stderr)
	if err = json.NewEncoder(os.Stderr).Encode(res); err != nil {
		return err
	}
	if res.Reason != "succeeded" {
		return fmt.Errorf("execution ended: %s", res.Reason)
	}
	return nil
}
