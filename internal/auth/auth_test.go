package auth

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"zet/internal/store"
)

func TestPasswordHash(t *testing.T) {
	const pass = "unique-test-password"
	first, err := HashPassword(pass)
	if err != nil {
		t.Fatal(err)
	}
	second, err := HashPassword(pass)
	if err != nil {
		t.Fatal(err)
	}
	if first == second || !VerifyPassword(pass, first) || VerifyPassword("wrong", first) {
		t.Fatal("password hash or verification is incorrect")
	}
	for _, invalid := range []string{"", "garbage", strings.Replace(first, "m=65536", "m=99999999", 1), hashPrefix + "a$b"} {
		if VerifyPassword(pass, invalid) {
			t.Fatal("invalid hash accepted")
		}
	}
	if _, err := HashPassword("short"); err == nil {
		t.Fatal("short password accepted")
	}
	if _, err := HashPassword(strings.Repeat("x", 257)); err == nil {
		t.Fatal("oversized password accepted")
	}
}

func TestServiceSessionRotation(t *testing.T) {
	ctx := context.Background()
	db, err := store.Open(ctx, filepath.Join(t.TempDir(), "data"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	s := New(db, time.Hour)
	if err := s.Setup(ctx, "admin", "password-for-test"); err != nil {
		t.Fatal(err)
	}
	if err := s.Setup(ctx, "other", "password-for-test"); !errors.Is(err, store.ErrAlreadySetup) {
		t.Fatalf("second account setup: %v", err)
	}
	for _, u := range []string{"admin", "unknown"} {
		if _, _, err := s.Login(ctx, u, "incorrect", ""); !errors.Is(err, ErrCredentials) {
			t.Fatalf("wrong credentials: %v", err)
		}
	}
	token, session, err := s.Login(ctx, "admin", "password-for-test", "")
	if err != nil {
		t.Fatal(err)
	}
	if token == session.CSRFToken || len(token) != 43 || session.Username != "admin" {
		t.Fatal("insecure or invalid token")
	}
	if _, err := s.Session(ctx, token); err != nil {
		t.Fatal(err)
	}
	next, _, err := s.Login(ctx, "admin", "password-for-test", token)
	if err != nil || next == token {
		t.Fatalf("session rotation failed: %v", err)
	}
	if _, err := s.Session(ctx, token); !errors.Is(err, ErrSession) {
		t.Fatal("rotated session still valid")
	}
	if err := s.Logout(ctx, next); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Session(ctx, next); !errors.Is(err, ErrSession) {
		t.Fatal("revoked session still valid")
	}
}

func TestCSRF(t *testing.T) {
	a, err := NewCSRFToken()
	if err != nil {
		t.Fatal(err)
	}
	b, err := NewCSRFToken()
	if err != nil {
		t.Fatal(err)
	}
	if !ValidCSRF(a, a) || ValidCSRF(a, b) || ValidCSRF("", "") || ValidCSRF("invalid", "invalid") {
		t.Fatal("incorrect CSRF validation")
	}
}
