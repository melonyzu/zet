package jobs

import (
	"context"
	"zet/internal/store"
	"zet/internal/workspace"
)

func (s *Service) recover(ctx context.Context) error {
	runs, err := s.db.ActiveRuns(ctx)
	if err != nil {
		return err
	}
	for _, r := range runs {
		reserved, err := s.wm.ReservedFor(r.ID, r.ID)
		stopped := err == nil && !reserved
		if err == nil && reserved && r.Execution == "docker" {
			stopped = s.runner.RecoverDocker(r.ID, r.DockerHost)
			if stopped {
				stopped = s.wm.Release(r.ID, r.ID) == nil
			}
		}
		if r.Status == store.Interrupted {
			if stopped {
				if err := s.db.ConfirmStopped(ctx, r.ID); err != nil {
					return err
				}
			}
		} else if err := s.db.Finish(ctx, r.ID, store.Completion{Status: store.Interrupted, Reason: "server_restart", Stopped: stopped}); err != nil {
			return err
		}
		if !stopped {
			s.log.Warn("execution stop unconfirmed; queue paused", "run_id", r.ID)
		}
	}
	return nil
}

// ConfirmRecovery must only be used by the local operator with the server
// stopped and all processes/containers for the attempt verified gone.
func ConfirmRecovery(ctx context.Context, db *store.Store, wm *workspace.Manager, id string) error {
	r, err := db.GetRun(ctx, id)
	if err != nil {
		return err
	}
	if r.Status != store.Interrupted || r.Stopped {
		return store.ErrState
	}
	reserved, err := wm.ReservedFor(id, id)
	if err != nil {
		return err
	}
	if reserved {
		if err := wm.Release(id, id); err != nil {
			return err
		}
	}
	return db.ConfirmStopped(ctx, id)
}
