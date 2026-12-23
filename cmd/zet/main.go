package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"golang.org/x/term"

	"zet/internal/agent"
	"zet/internal/api"
	"zet/internal/auth"
	"zet/internal/config"
	"zet/internal/store"
)

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "zet:", err)
		os.Exit(1)
	}
}

func run(args []string) error {
	if len(args) == 0 || args[0] == "help" || args[0] == "--help" || args[0] == "-h" {
		fmt.Fprintln(os.Stdout, "Usage: zet <init-user|serve|migrate|providers|run-once|recover-run|doctor|backup|restore|version> [--config zet.json]")
		return nil
	}
	switch args[0] {
	case "version", "--version":
		if len(args) != 1 {
			return errors.New("unexpected arguments")
		}
		fmt.Println(version)
		return nil
	case "doctor":
		return doctor(args[1:])
	case "backup":
		return backupCommand(args[1:])
	case "restore":
		return restoreCommand(args[1:])
	case "providers":
		if len(args) != 1 {
			return errors.New("unexpected arguments")
		}
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		return enc.Encode(agent.Catalog())
	case "recover-run":
		return recoverRun(args[1:])
	case "run-once":
		return runOnce(args[1:])
	case "init-user":
		f := flag.NewFlagSet("init-user", flag.ContinueOnError)
		path := f.String("config", "zet.json", "Configuration file")
		username := f.String("username", "", "Initial account name")
		stdin := f.Bool("password-stdin", false, "Read one password line from stdin (automation)")
		if err := f.Parse(args[1:]); err != nil {
			if errors.Is(err, flag.ErrHelp) {
				return nil
			}
			return err
		}
		if f.NArg() != 0 {
			return errors.New("unexpected arguments")
		}
		if err := auth.ValidateUsername(*username); err != nil {
			return err
		}
		return setup(*path, *username, *stdin)
	case "serve", "migrate":
		f := flag.NewFlagSet(args[0], flag.ContinueOnError)
		path := f.String("config", "zet.json", "Configuration file")
		if err := f.Parse(args[1:]); err != nil {
			if errors.Is(err, flag.ErrHelp) {
				return nil
			}
			return err
		}
		if f.NArg() != 0 {
			return errors.New("unexpected arguments")
		}
		if args[0] == "migrate" {
			return migrate(*path)
		}
		return serve(*path)
	default:
		return fmt.Errorf("unknown command %q (run zet help)", args[0])
	}
}

func open(path string) (config.Config, *store.Store, func(), error) {
	cfg, err := config.Load(path)
	if err != nil {
		return config.Config{}, nil, nil, err
	}
	unlock, err := lockController(cfg.DataDir)
	if err != nil {
		return config.Config{}, nil, nil, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	db, err := store.Open(ctx, cfg.DataDir)
	if err != nil {
		unlock()
		return config.Config{}, nil, nil, err
	}
	return cfg, db, unlock, nil
}

func setup(path, username string, stdin bool) error {
	cfg, db, unlock, err := open(path)
	if err != nil {
		return err
	}
	defer unlock()
	defer db.Close()
	exists, err := db.HasUser(context.Background())
	if err != nil {
		return err
	}
	if exists {
		return store.ErrAlreadySetup
	}

	password, err := readPassword(stdin)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if err := auth.New(db, cfg.TTL()).Setup(ctx, username, password); err != nil {
		return err
	}
	fmt.Fprintln(os.Stdout, "Initial account created.")
	return nil
}

func readPassword(fromStdin bool) (string, error) {
	if fromStdin {
		// Only a bounded, single line is read; do not put secrets in argv.
		r := bufio.NewReader(io.LimitReader(os.Stdin, 258))
		line, err := r.ReadString('\n')
		if err != nil && err != io.EOF {
			return "", err
		}
		if len(line) >= 258 || (len(line) == 257 && !strings.HasSuffix(line, "\n")) {
			return "", errors.New("password exceeds maximum length")
		}
		return strings.TrimSuffix(strings.TrimSuffix(line, "\n"), "\r"), nil
	}
	fd := int(os.Stdin.Fd())
	if !term.IsTerminal(fd) {
		return "", errors.New("a terminal is required; use --password-stdin to read from a secure pipe")
	}
	fmt.Fprint(os.Stderr, "Password: ")
	first, err := term.ReadPassword(fd)
	fmt.Fprintln(os.Stderr)
	if err != nil {
		return "", err
	}
	fmt.Fprint(os.Stderr, "Confirm password: ")
	second, err := term.ReadPassword(fd)
	fmt.Fprintln(os.Stderr)
	if err != nil {
		return "", err
	}
	if string(first) != string(second) {
		return "", errors.New("passwords do not match")
	}
	return string(first), nil
}

func migrate(path string) error {
	_, db, unlock, err := open(path)
	if err != nil {
		return err
	}
	defer unlock()
	if err := db.Close(); err != nil {
		return err
	}
	fmt.Fprintln(os.Stdout, "Migrations applied.")
	return nil
}

func serve(path string) error {
	if os.Geteuid() == 0 {
		return errors.New("run Zet as an unprivileged personal user, not root")
	}
	cfg, db, unlock, err := open(path)
	if err != nil {
		return err
	}
	defer unlock()
	defer db.Close()
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	exists, err := db.HasUser(ctx)
	if err != nil {
		return err
	}
	if !exists {
		return errors.New("run zet init-user before starting the server")
	}
	logger := slog.New(slog.NewTextHandler(os.Stderr, nil))
	handler, err := api.New(cfg, db, logger)
	if err != nil {
		return err
	}
	defer handler.Close()
	listener, err := net.Listen("tcp", cfg.Listen)
	if err != nil {
		return err
	}
	defer listener.Close()
	if err = handler.Start(ctx); err != nil {
		return err
	}
	server := &http.Server{
		Addr: cfg.Listen, Handler: hostGuard(cfg.PublicOrigin, handler),
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       15 * time.Second,
		WriteTimeout:      110 * time.Second,
		IdleTimeout:       60 * time.Second,
		MaxHeaderBytes:    16 << 10,
	}
	done := make(chan error, 1)
	go func() { done <- server.Serve(listener) }()
	logger.Info("starting controller", "listen", cfg.Listen, "origin", cfg.PublicOrigin)
	ticker := time.NewTicker(time.Hour)
	defer ticker.Stop()
	for {
		select {
		case err := <-done:
			if errors.Is(err, http.ErrServerClosed) {
				return nil
			}
			return err
		case <-ticker.C:
			pruneCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
			if err := db.PruneSessions(pruneCtx, time.Now().UTC()); err != nil {
				logger.Warn("session pruning failed")
			}
			cancel()
		case <-ctx.Done():
			shutdown, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			err := server.Shutdown(shutdown)
			cancel()
			if err != nil {
				_ = server.Close()
				return err
			}
			err = <-done
			if !errors.Is(err, http.ErrServerClosed) {
				return err
			}
			return nil
		}
	}
}

// An explicit authority check blocks requests to an attacker-controlled
// hostname resolving to loopback, including browser DNS rebinding.
func hostGuard(origin string, next http.Handler) http.Handler {
	u, _ := url.Parse(origin) // Config validation guarantees an absolute origin.
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.EqualFold(r.Host, u.Host) {
			http.Error(w, "Unrecognized request host", http.StatusForbidden)
			return
		}
		next.ServeHTTP(w, r)
	})
}
