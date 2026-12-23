package store

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

var (
	ErrNotFound     = errors.New("record not found")
	ErrAlreadySetup = errors.New("an account already exists")
)

type User struct {
	ID           string
	Username     string
	PasswordHash string
}

type Session struct {
	UserID    string
	Username  string
	CSRFToken string
	ExpiresAt time.Time
}

// SetupUser inserts the initial account only if the database is empty. The
// single statement makes concurrent initial setup attempts mutually exclusive.
func (s *Store) SetupUser(ctx context.Context, id, username, hash string, now time.Time) error {
	result, err := s.db.ExecContext(ctx, `
		INSERT INTO users(id, username, password_hash, created_at)
		SELECT ?, ?, ?, ? WHERE NOT EXISTS (SELECT 1 FROM users)`, id, username, hash, now.Unix())
	if err != nil {
		return err
	}
	n, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if n != 1 {
		return ErrAlreadySetup
	}
	return nil
}

func (s *Store) UserByName(ctx context.Context, username string) (User, error) {
	var u User
	err := s.db.QueryRowContext(ctx, "SELECT id, username, password_hash FROM users WHERE username = ?", username).
		Scan(&u.ID, &u.Username, &u.PasswordHash)
	if errors.Is(err, sql.ErrNoRows) {
		return User{}, ErrNotFound
	}
	return u, err
}

func (s *Store) HasUser(ctx context.Context) (bool, error) {
	var exists bool
	err := s.db.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM users)").Scan(&exists)
	return exists, err
}

// CreateSession also revokes the session presented during login, if any.
// Expired sessions are pruned in the same transaction.
func (s *Store) CreateSession(ctx context.Context, tokenHash, previousHash []byte, userID string, csrf string, now, expiry time.Time) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, "DELETE FROM sessions WHERE expires_at <= ?", now.Unix()); err != nil {
		return err
	}
	if len(previousHash) == 32 {
		if _, err := tx.ExecContext(ctx, "DELETE FROM sessions WHERE token_hash = ?", previousHash); err != nil {
			return err
		}
	}
	_, err = tx.ExecContext(ctx, `
		INSERT INTO sessions(token_hash, user_id, csrf_token, created_at, expires_at)
		VALUES (?, ?, ?, ?, ?)`, tokenHash, userID, csrf, now.Unix(), expiry.Unix())
	if err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) SessionByHash(ctx context.Context, tokenHash []byte, now time.Time) (Session, error) {
	var session Session
	var expires int64
	err := s.db.QueryRowContext(ctx, `
		SELECT sessions.user_id, users.username, sessions.csrf_token, sessions.expires_at
		FROM sessions JOIN users ON users.id = sessions.user_id
		WHERE sessions.token_hash = ? AND sessions.expires_at > ?`, tokenHash, now.Unix()).
		Scan(&session.UserID, &session.Username, &session.CSRFToken, &expires)
	if errors.Is(err, sql.ErrNoRows) {
		return Session{}, ErrNotFound
	}
	if err != nil {
		return Session{}, err
	}
	session.ExpiresAt = time.Unix(expires, 0).UTC()
	return session, nil
}

func (s *Store) RevokeSession(ctx context.Context, tokenHash []byte) error {
	_, err := s.db.ExecContext(ctx, "DELETE FROM sessions WHERE token_hash = ?", tokenHash)
	return err
}

func (s *Store) PruneSessions(ctx context.Context, now time.Time) error {
	_, err := s.db.ExecContext(ctx, "DELETE FROM sessions WHERE expires_at <= ?", now.Unix())
	return err
}
