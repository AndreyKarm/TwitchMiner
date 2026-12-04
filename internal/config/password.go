package config

import (
	"crypto/pbkdf2"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"fmt"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/AndreyKarm/TwitchMiner/internal/i18n"
)

// MinPasswordLength is the shortest dashboard password accepted.
const MinPasswordLength = 8

// passwordIterations is the PBKDF2 work factor: OWASP's figure for
// PBKDF2-HMAC-SHA256. A check takes a fraction of a second, and only
// logging in to the dashboard checks a password. Tests lower it; the count
// is stored in each hash, so checking doesn't depend on it.
var passwordIterations = 600_000

var b64 = base64.RawStdEncoding

// HashPassword returns a salted PBKDF2-SHA256 hash of pw, encoded as
// "pbkdf2-sha256$iterations$salt$key".
func HashPassword(pw string) (string, error) {
	salt := make([]byte, 16)
	rand.Read(salt)
	return hashWithSalt(pw, salt, passwordIterations)
}

// fixedPasswordHash hashes a password given on the command line or in the
// environment. Its salt comes from the password itself, so the hash, and
// with it dashboard sign-ins, stays the same across restarts. The hash is
// never stored or shown, so a per-install salt adds nothing.
func fixedPasswordHash(pw string) (string, error) {
	sum := sha256.Sum256([]byte("twitchminer fixed password salt\x00" + pw))
	return hashWithSalt(pw, sum[:16], passwordIterations)
}

func hashWithSalt(pw string, salt []byte, iterations int) (string, error) {
	key, err := pbkdf2.Key(sha256.New, pw, salt, iterations, 32)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("pbkdf2-sha256$%d$%s$%s", iterations, b64.EncodeToString(salt), b64.EncodeToString(key)), nil
}

// CheckPassword reports whether pw matches a hash from HashPassword.
func CheckPassword(encoded, pw string) bool {
	parts := strings.Split(encoded, "$")
	if len(parts) != 4 || parts[0] != "pbkdf2-sha256" {
		return false
	}
	iterations, err := strconv.Atoi(parts[1])
	if err != nil || iterations < 1 || iterations > 10_000_000 {
		return false
	}
	salt, err1 := b64.DecodeString(parts[2])
	want, err2 := b64.DecodeString(parts[3])
	if err1 != nil || err2 != nil || len(want) == 0 {
		return false
	}
	got, err := pbkdf2.Key(sha256.New, pw, salt, iterations, len(want))
	return err == nil && subtle.ConstantTimeCompare(got, want) == 1
}

// validPasswordHash reports whether encoded looks like a HashPassword hash.
func validPasswordHash(encoded string) bool {
	parts := strings.Split(encoded, "$")
	return len(parts) == 4 && parts[0] == "pbkdf2-sha256"
}

func checkNewPassword(pw string) error {
	if utf8.RuneCountInString(pw) < MinPasswordLength {
		return i18n.E("server.error.password_short", "n", MinPasswordLength)
	}
	if len(pw) > 1024 {
		return i18n.E("server.error.password_long")
	}
	return nil
}
