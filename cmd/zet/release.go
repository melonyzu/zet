package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"zet/internal/agent"
	"zet/internal/backup"
	"zet/internal/config"
	"zet/internal/store"
)

const version = "0.1.0"

func backupCommand(args []string) error {
	f := flag.NewFlagSet("backup", flag.ContinueOnError)
	path := f.String("config", "zet.json", "Configuration file")
	output := f.String("output", "", "New archive path outside data directory")
	if err := f.Parse(args); err != nil {
		return err
	}
	if f.NArg() != 0 || *output == "" {
		return errors.New("backup requires --output")
	}
	cfg, err := config.Load(*path)
	if err != nil {
		return err
	}
	if _, err = os.Lstat(filepath.Join(cfg.DataDir, "zet.db")); err != nil {
		return err
	}
	cfg, db, unlock, err := open(*path)
	if err != nil {
		return err
	}
	defer unlock()
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	active, err := db.ActiveRuns(ctx)
	cancel()
	closeErr := db.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	if len(active) > 0 {
		return errors.New("resolve interrupted or active runs before backup")
	}
	if err = backup.Write(context.Background(), cfg.DataDir, *output); err != nil {
		return err
	}
	fmt.Println("Backup written:", *output)
	return nil
}

func restoreCommand(args []string) error {
	f := flag.NewFlagSet("restore", flag.ContinueOnError)
	archive := f.String("archive", "", "Trusted Zet backup archive")
	dir := f.String("data-dir", "", "New data directory (must not exist)")
	if err := f.Parse(args); err != nil {
		return err
	}
	if f.NArg() != 0 || *archive == "" || *dir == "" {
		return errors.New("restore requires --archive and --data-dir")
	}
	if err := backup.Restore(context.Background(), *archive, *dir, func(path string) error {
		path, err := filepath.Abs(path)
		if err != nil {
			return err
		}
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		defer cancel()
		db, err := store.Open(ctx, path)
		if err != nil {
			return err
		}
		err = db.ValidateRestore(ctx)
		closeErr := db.Close()
		if err != nil {
			return err
		}
		return closeErr
	}); err != nil {
		return err
	}
	fmt.Println("Restored data; old sessions revoked. Set data_dir in your configuration to the new directory.")
	return nil
}

func doctor(args []string) error {
	f := flag.NewFlagSet("doctor", flag.ContinueOnError)
	path := f.String("config", "zet.json", "Configuration file")
	if err := f.Parse(args); err != nil {
		return err
	}
	if f.NArg() != 0 {
		return errors.New("unexpected arguments")
	}
	cfg, err := config.Load(*path)
	if err != nil {
		return err
	}
	fmt.Printf("Zet %s\nConfiguration: valid\nOrigin: %s\n", version, cfg.PublicOrigin)
	for _, name := range []string{"git", "diff", "docker"} {
		_, e := exec.LookPath(name)
		status := "found"
		if e != nil {
			status = "not found"
		}
		fmt.Printf("%s: %s\n", name, status)
	}
	if exe, e := exec.LookPath("docker"); e == nil {
		tmp, e := os.MkdirTemp("", "zet-doctor-")
		if e != nil {
			return e
		}
		defer os.RemoveAll(tmp)
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		cmd := exec.CommandContext(ctx, exe, "--host", cfg.Agents.Host(), "--config", tmp, "info", "--format", "{{.ServerVersion}}")
		cmd.Env = []string{"PATH=" + os.Getenv("PATH"), "HOME=" + tmp, "LANG=C"}
		if out, e := cmd.Output(); e == nil {
			fmt.Printf("Docker daemon: %s\n", strings.TrimSpace(string(out)))
		} else {
			fmt.Println("Docker daemon: unavailable")
		}
	}
	for _, p := range cfg.Agents.Profiles {
		spec, e := agent.Build(p, "diagnostic")
		if e != nil {
			return e
		}
		fmt.Printf("%s (%s): ", p.ID, p.Mode())
		if p.Mode() == "local" {
			if _, e = exec.LookPath(spec.Executable); e != nil {
				fmt.Print("executable missing")
			} else {
				fmt.Print("executable found")
			}
		} else {
			fmt.Print("image configured (not executed)")
		}
		for _, key := range p.Credentials {
			if os.Getenv(key) == "" {
				fmt.Printf("; %s missing", key)
			} else {
				fmt.Printf("; %s set", key)
			}
		}
		fmt.Println()
	}
	fmt.Println("Doctor does not run agents or validate provider authentication.")
	return nil
}
