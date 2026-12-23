// Package auth implements local account authentication and opaque sessions.
package auth

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"regexp"
	"strings"

	"golang.org/x/crypto/argon2"
)

const (
	minPasswordBytes = 12
	maxPasswordBytes = 256
	memoryKiB        = 65536
	iterations       = 3
	parallelism      = 1
	keyBytes         = 32
	saltBytes        = 16
	hashPrefix       = "$argon2id$v=19$m=65536,t=3,p=1$"
)

var usernamePattern = regexp.MustCompile(`^[a-z0-9][a-z0-9_.-]{2,31}$`)

func ValidUsername(s string) bool { return usernamePattern.MatchString(s) }

func ValidatePassword(password string) error {
	if len(password) < minPasswordBytes || len(password) > maxPasswordBytes {
		return fmt.Errorf("password must contain %d–%d bytes", minPasswordBytes, maxPasswordBytes)
	}
	return nil
}

func HashPassword(password string) (string, error) {
	if err := ValidatePassword(password); err != nil {
		return "", err
	}
	salt := make([]byte, saltBytes)
	if _, err := rand.Read(salt); err != nil {
		return "", fmt.Errorf("generate password salt: %w", err)
	}
	key := derive(password, salt)
	return hashPrefix + base64.RawStdEncoding.EncodeToString(salt) + "$" + base64.RawStdEncoding.EncodeToString(key), nil
}

func derive(password string, salt []byte) []byte {
	return argon2.IDKey([]byte(password), salt, iterations, memoryKiB, parallelism, keyBytes)
}

// VerifyPassword accepts only known, bounded parameters. A corrupted database
// must not be able to trigger an arbitrarily expensive KDF.
func VerifyPassword(password, encoded string) bool {
	if len(password) > maxPasswordBytes || !strings.HasPrefix(encoded, hashPrefix) {
		return false
	}
	saltText, keyText, ok := strings.Cut(strings.TrimPrefix(encoded, hashPrefix), "$")
	if !ok || len(saltText) != base64.RawStdEncoding.EncodedLen(saltBytes) ||
		len(keyText) != base64.RawStdEncoding.EncodedLen(keyBytes) {
		return false
	}
	salt, err := base64.RawStdEncoding.DecodeString(saltText)
	if err != nil || len(salt) != saltBytes {
		return false
	}
	key, err := base64.RawStdEncoding.DecodeString(keyText)
	if err != nil || len(key) != keyBytes {
		return false
	}
	return subtle.ConstantTimeCompare(derive(password, salt), key) == 1
}

func randomToken() (string, error) {
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(raw), nil
}

func uuid() (string, error) {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	b[6] = (b[6] & 0x0f) | 0x40
	b[8] = (b[8] & 0x3f) | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[:4], b[4:6], b[6:8], b[8:10], b[10:]), nil
}

func ValidateUsername(username string) error {
	if !ValidUsername(username) {
		return errors.New("username must be 3–32 lowercase letters, digits, dots, underscores or hyphens, starting with a letter or digit")
	}
	return nil
}
