// Package synckey derives the per-purpose keys loom and the sync sidecar
// share from LOOM_SYNC_SECRET (docs/contracts.md, "Shared secret"):
//
//	ticketKey   = HMAC-SHA256(LOOM_SYNC_SECRET, "loom ticket v1")
//	internalKey = HMAC-SHA256(LOOM_SYNC_SECRET, "loom internal v1")
//
// Internal HTTP calls in either direction carry
// "Authorization: Bearer <lowercase hex of internalKey>".
package synckey

import (
	"crypto/hmac"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"net/http"
	"strings"
)

// Labels from the contract.
const (
	ticketLabel   = "loom ticket v1"
	internalLabel = "loom internal v1"
)

func derive(secret []byte, label string) []byte {
	m := hmac.New(sha256.New, secret)
	m.Write([]byte(label))
	return m.Sum(nil)
}

// Ticket returns ticketKey, the key socket tickets are signed with.
func Ticket(secret []byte) []byte { return derive(secret, ticketLabel) }

// Bearer returns the internal bearer token: lowercase hex of internalKey.
func Bearer(secret []byte) string { return hex.EncodeToString(derive(secret, internalLabel)) }

// Check reports whether r carries exactly "Authorization: Bearer <want>".
// The comparison is constant time. Cookies are never consulted.
func Check(r *http.Request, want string) bool {
	hs := r.Header.Values("Authorization")
	if len(hs) != 1 {
		return false
	}
	scheme, tok, ok := strings.Cut(hs[0], " ")
	if !ok || !strings.EqualFold(scheme, "Bearer") {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(strings.TrimSpace(tok)), []byte(want)) == 1
}
