package store

import (
	"context"
	"crypto/sha256"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

func openTest(t *testing.T, dir string) *Store {
	t.Helper()
	s, err := Open(context.Background(), dir)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestMigrationAndPersistence(t *testing.T) {
	ctx := context.Background()
	dir := filepath.Join(t.TempDir(), "state")
	s := openTest(t, dir)
	now := time.Now().UTC().Truncate(time.Second)
	if err := s.SetupUser(ctx, "user-1", "admin", "hash", now); err != nil {
		t.Fatal(err)
	}
	digest := sha256.Sum256([]byte("opaque-token"))
	csrf := "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	if err := s.CreateSession(ctx, digest[:], nil, "user-1", csrf, now, now.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	s = openTest(t, dir)
	defer s.Close()
	user, err := s.UserByName(ctx, "admin")
	if err != nil || user.ID != "user-1" || user.PasswordHash != "hash" {
		t.Fatalf("user not persisted: %+v %v", user, err)
	}
	session, err := s.SessionByHash(ctx, digest[:], now)
	if err != nil || session.Username != "admin" || session.CSRFToken != csrf {
		t.Fatalf("session not persisted: %+v %v", session, err)
	}
	if _, err := s.SessionByHash(ctx, digest[:], now.Add(time.Hour)); !errors.Is(err, ErrNotFound) {
		t.Fatalf("expired session accepted: %v", err)
	}
	if err := s.PruneSessions(ctx, now.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	if _, err := s.SessionByHash(ctx, digest[:], now); !errors.Is(err, ErrNotFound) {
		t.Fatal("expired session was not pruned")
	}
	var count int
	if err := s.db.QueryRowContext(ctx, "SELECT count(*) FROM schema_migrations").Scan(&count); err != nil || count != 3 {
		t.Fatalf("migration journal: %d %v", count, err)
	}
	var mode string
	var fk int
	if err := s.db.QueryRowContext(ctx, "PRAGMA journal_mode").Scan(&mode); err != nil || mode != "wal" {
		t.Fatalf("journal mode: %s %v", mode, err)
	}
	if err := s.db.QueryRowContext(ctx, "PRAGMA foreign_keys").Scan(&fk); err != nil || fk != 1 {
		t.Fatalf("foreign keys: %d %v", fk, err)
	}
	if err := s.CreateSession(ctx, digest[:], nil, "missing", csrf, now, now.Add(time.Hour)); err == nil {
		t.Fatal("foreign key constraint not enforced")
	}
}

func TestInitialSetupRace(t *testing.T) {
	ctx := context.Background()
	s := openTest(t, filepath.Join(t.TempDir(), "data"))
	defer s.Close()
	var wg sync.WaitGroup
	results := make(chan error, 2)
	for _, id := range []string{"a", "b"} {
		wg.Add(1)
		go func(id string) {
			defer wg.Done()
			results <- s.SetupUser(ctx, id, id, "hash", time.Now())
		}(id)
	}
	wg.Wait()
	close(results)
	var success, refused int
	for err := range results {
		switch {
		case err == nil:
			success++
		case errors.Is(err, ErrAlreadySetup):
			refused++
		default:
			t.Fatal(err)
		}
	}
	if success != 1 || refused != 1 {
		t.Fatalf("success %d, refused %d", success, refused)
	}
}

func TestMigrationHistoryMismatch(t *testing.T) {
	ctx := context.Background()
	dir := filepath.Join(t.TempDir(), "data")
	s := openTest(t, dir)
	if _, err := s.db.ExecContext(ctx, "UPDATE schema_migrations SET checksum = 'modified'"); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	if s, err := Open(ctx, dir); err == nil {
		s.Close()
		t.Fatal("accepted tampered migration history")
	}
}

func TestRejectInsecureData(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "state")
	if err := os.Mkdir(dir, 0755); err != nil {
		t.Fatal(err)
	}
	if s, err := Open(context.Background(), dir); err == nil {
		s.Close()
		t.Fatal("opened public data directory")
	}
	if err := os.Chmod(dir, 0700); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(t.TempDir(), "other")
	if err := os.WriteFile(target, nil, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, filepath.Join(dir, "zet.db")); err != nil {
		t.Fatal(err)
	}
	if s, err := Open(context.Background(), dir); err == nil {
		s.Close()
		t.Fatal("followed database symlink")
	}
}
