// Package tokens makes, hashes and checks the secrets callers send:
// personal API tokens and webhook tokens. Only hashes are ever stored.
package tokens

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"strings"
)

// Prefix marks taskfleets API tokens, so secret scanners and people can
// tell them apart.
const Prefix = "tft_"

// HashPrefix starts every stored hash.
const HashPrefix = "sha256:"

// ErrMalformed means the string is not a taskfleets API token.
var ErrMalformed = errors.New("not a taskfleets token")

// Hash is the stored form of a token: sha256:<hex>.
func Hash(token string) string {
	sum := sha256.Sum256([]byte(token))
	return HashPrefix + hex.EncodeToString(sum[:])
}

// Matches reports whether token hashes to hash, in constant time.
func Matches(token, hash string) bool {
	if token == "" || !strings.HasPrefix(hash, HashPrefix) {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(Hash(token)), []byte(hash)) == 1
}

// randomHex is n random bytes as hex.
func randomHex(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// NewSecret is a random token with no id, for webhooks.
func NewSecret() string {
	return randomHex(32)
}

// NewAPIToken makes a personal API token, tft_<id>_<secret>, and its id.
// The id finds the token's record without a search; the secret proves it.
func NewAPIToken() (token, id string) {
	id = randomHex(6)
	return Prefix + id + "_" + randomHex(24), id
}

// ParseAPIToken returns the id of an API token.
func ParseAPIToken(token string) (id string, err error) {
	rest, ok := strings.CutPrefix(token, Prefix)
	if !ok {
		return "", ErrMalformed
	}
	id, secret, ok := strings.Cut(rest, "_")
	if !ok || len(id) != 12 || len(secret) != 48 || !isHex(id) || !isHex(secret) {
		return "", ErrMalformed
	}
	return id, nil
}

func isHex(s string) bool {
	for _, c := range s {
		if (c < '0' || c > '9') && (c < 'a' || c > 'f') {
			return false
		}
	}
	return true
}
