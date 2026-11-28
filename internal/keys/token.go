package keys

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"strings"
)

// Token layout (docs/contracts.md): "loom_" plus 32 random bytes in
// base64url without padding, 48 characters in all. Only the SHA-256 of the
// whole token is stored, and the last four characters as a hint.
const (
	tokenPrefix = "loom_"
	secretBytes = 32
	secretLen   = 43 // base64url of 32 bytes, unpadded
	// TokenLen is the length of every key.
	TokenLen = len(tokenPrefix) + secretLen
	hintLen  = 4
)

// newToken returns a fresh key and its hash.
func newToken() (token string, hash []byte) {
	var b [secretBytes]byte
	_, _ = rand.Read(b[:]) // crypto/rand never fails on supported platforms
	token = tokenPrefix + base64.RawURLEncoding.EncodeToString(b[:])
	return token, hashToken(token)
}

func hashToken(token string) []byte {
	h := sha256.Sum256([]byte(token))
	return h[:]
}

// WellFormed reports whether token has the shape of a key: the prefix, then
// exactly 43 base64url characters that decode to 32 bytes. Anything else is
// refused before the database is asked.
func WellFormed(token string) bool {
	if len(token) != TokenLen || !strings.HasPrefix(token, tokenPrefix) {
		return false
	}
	b, err := base64.RawURLEncoding.Strict().DecodeString(token[len(tokenPrefix):])
	return err == nil && len(b) == secretBytes
}

// hint is the part of a key shown after creation: its last four characters.
func hint(token string) string { return token[len(token)-hintLen:] }

// matchHash reports, in constant time, whether token hashes to want.
func matchHash(want []byte, token string) bool {
	return subtle.ConstantTimeCompare(want, hashToken(token)) == 1
}

// dummyHash is compared against when no key has the token's hash, so an
// unknown token costs the same work as a known one.
var dummyHash = sha256.Sum256([]byte("loom unknown key"))
