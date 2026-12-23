package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"time"

	"zet/internal/jobs"
	"zet/internal/workspace"
)

func recoverRun(args []string) error {
	f := flag.NewFlagSet("recover-run", flag.ContinueOnError)
	path := f.String("config", "zet.json", "Configuration file")
	id := f.String("run", "", "Interrupted run ID")
	confirmed := f.Bool("confirm-stopped", false, "I verified the run and all descendants are gone")
	if err := f.Parse(args); err != nil {
		return err
	}
	if !*confirmed || *id == "" || f.NArg() != 0 {
		return errors.New("stop the server, verify all processes and containers for the run are gone, then supply --run ID --confirm-stopped")
	}
	cfg, db, unlock, err := open(*path)
	if err != nil {
		return err
	}
	defer unlock()
	defer db.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	if err := jobs.ConfirmRecovery(ctx, db, workspace.New(cfg, db), *id); err != nil {
		return err
	}
	fmt.Println("Stop confirmed. Restart Zet to resume the queue.")
	return nil
}
