package workspace

import (
	"context"
	"errors"
	"os"
	"path/filepath"
)

func (m *Manager) reservation(id string) string {
	return filepath.Join(m.workDir(id), "active-run")
}
func (m *Manager) unreserved(id string) error {
	_, err := os.Lstat(m.reservation(id))
	if err == nil {
		return ErrBusy
	}
	if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}

// Reserve persists the run ID outside the writable tree. A crash or
// unconfirmed stop leaves the marker in place rather than allowing review
// or deletion while an execution may still be active.
func (m *Manager) Reserve(ctx context.Context, id, runID string) (string, error) {
	if !validID(runID) {
		return "", ErrInvalid
	}
	if !m.enter() {
		return "", ErrBusy
	}
	defer m.leave()
	dir, err := m.Path(ctx, id)
	if err != nil {
		return "", err
	}
	if err := m.writeReservation(id, runID); err != nil {
		return "", err
	}
	return dir, nil
}

func (m *Manager) writeReservation(id, runID string) error {
	f, err := os.OpenFile(m.reservation(id), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if errors.Is(err, os.ErrExist) {
		return ErrBusy
	}
	if err != nil {
		return err
	}
	_, writeErr := f.WriteString(runID + "\n")
	syncErr := f.Sync()
	closeErr := f.Close()
	if err := errors.Join(writeErr, syncErr, closeErr); err != nil {
		return err
	}
	// Persist the directory entry before starting a process.
	d, err := os.Open(m.workDir(id))
	if err != nil {
		return err
	}
	defer d.Close()
	return d.Sync()
}

// Release is only called by the controller after execution termination has
// been confirmed. It does not make a decision about the run's outcome.
func (m *Manager) Release(id, runID string) error {
	if !validID(id) || !validID(runID) {
		return ErrInvalid
	}
	if !m.enter() {
		return ErrBusy
	}
	defer m.leave()
	p := m.reservation(id)
	data, err := os.ReadFile(p)
	if err != nil {
		return err
	}
	if string(data) != runID+"\n" {
		return ErrBusy
	}
	return os.Remove(p)
}

// ReservedFor distinguishes an absent marker from corrupt or foreign content.
// It is used under the controller lock during restart reconciliation.
func (m *Manager) ReservedFor(id, runID string) (bool, error) {
	if !validID(id) || !validID(runID) {
		return false, ErrInvalid
	}
	b, err := os.ReadFile(m.reservation(id))
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if string(b) != runID+"\n" {
		return false, ErrBusy
	}
	return true, nil
}
