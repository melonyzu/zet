package auth

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"time"

	"zet/internal/store"
)

var (
	ErrCredentials = errors.New("invalid username or password")
	ErrSession     = errors.New("invalid or expired session")
	ErrBusy        = errors.New("authentication busy")
)

// Same KDF parameters as real hashes; the dummy hash avoids the fast
// nonexistent-user path. It is never accepted as a credential.
const dummyHash = hashPrefix + "AAAAAAAAAAAAAAAAAAAAAA$AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA"

type Service struct {
	store *store.Store
	ttl   time.Duration
	kdf   chan struct{}
}

func New(s *store.Store, ttl time.Duration) *Service {
	return &Service{store: s, ttl: ttl, kdf: make(chan struct{}, 2)}
}

func (s *Service) Setup(ctx context.Context, username, password string) error {
	if err := ValidateUsername(username); err != nil {
		return err
	}
	exists, err := s.store.HasUser(ctx)
	if err != nil {
		return err
	}
	if exists {
		return store.ErrAlreadySetup
	}
	hash, err := HashPassword(password)
	if err != nil {
		return err
	}
	id, err := uuid()
	if err != nil {
		return err
	}
	return s.store.SetupUser(ctx, id, username, hash, time.Now().UTC())
}

func (s *Service) Login(ctx context.Context, username, password, previousToken string) (string, store.Session, error) {
	if !ValidUsername(username) || len(password) > maxPasswordBytes {
		return "", store.Session{}, ErrCredentials
	}
	select {
	case s.kdf <- struct{}{}:
		defer func() { <-s.kdf }()
	default:
		return "", store.Session{}, ErrBusy
	}

	u, err := s.store.UserByName(ctx, username)
	missing := errors.Is(err, store.ErrNotFound)
	if err != nil && !missing {
		return "", store.Session{}, err
	}
	hash := u.PasswordHash
	if missing {
		hash = dummyHash
	}
	if !VerifyPassword(password, hash) || missing {
		return "", store.Session{}, ErrCredentials
	}
	token, err := randomToken()
	if err != nil {
		return "", store.Session{}, err
	}
	csrf, err := randomToken()
	if err != nil {
		return "", store.Session{}, err
	}
	now := time.Now().UTC().Truncate(time.Second)
	expiry := now.Add(s.ttl).Truncate(time.Second)
	if err := s.store.CreateSession(ctx, tokenDigest(token), tokenDigest(previousToken), u.ID, csrf, now, expiry); err != nil {
		return "", store.Session{}, fmt.Errorf("create session: %w", err)
	}
	return token, store.Session{UserID: u.ID, Username: u.Username, CSRFToken: csrf, ExpiresAt: expiry}, nil
}

func (s *Service) Session(ctx context.Context, token string) (store.Session, error) {
	digest := tokenDigest(token)
	if digest == nil {
		return store.Session{}, ErrSession
	}
	session, err := s.store.SessionByHash(ctx, digest, time.Now().UTC())
	if errors.Is(err, store.ErrNotFound) {
		return store.Session{}, ErrSession
	}
	return session, err
}

func (s *Service) Logout(ctx context.Context, token string) error {
	digest := tokenDigest(token)
	if digest == nil {
		return ErrSession
	}
	return s.store.RevokeSession(ctx, digest)
}

func NewCSRFToken() (string, error) { return randomToken() }

func ValidCSRF(expected, actual string) bool {
	return validToken(expected) && validToken(actual) &&
		subtle.ConstantTimeCompare([]byte(expected), []byte(actual)) == 1
}

func validToken(token string) bool {
	if len(token) != base64.RawURLEncoding.EncodedLen(32) {
		return false
	}
	raw, err := base64.RawURLEncoding.Strict().DecodeString(token)
	return err == nil && len(raw) == 32
}

func tokenDigest(token string) []byte {
	if !validToken(token) {
		return nil
	}
	sum := sha256.Sum256([]byte(token))
	return sum[:]
}
