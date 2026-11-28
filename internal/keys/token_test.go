package keys

import (
	"encoding/base64"
	"strings"
	"testing"
)

func TestNewTokenShape(t *testing.T) {
	seen := map[string]bool{}
	for range 200 {
		tok, hash := newToken()
		if len(tok) != TokenLen || TokenLen != 48 || !strings.HasPrefix(tok, "loom_") {
			t.Fatalf("token %q (%d)", tok, len(tok))
		}
		b, err := base64.RawURLEncoding.DecodeString(tok[5:])
		if err != nil || len(b) != 32 {
			t.Fatalf("body %q: %v %d", tok[5:], err, len(b))
		}
		if !WellFormed(tok) || !matchHash(hash, tok) || len(hash) != 32 {
			t.Fatalf("token %q does not verify", tok)
		}
		if seen[tok] {
			t.Fatal("repeated token")
		}
		seen[tok] = true
		if hint(tok) != tok[44:] {
			t.Fatalf("hint %q", hint(tok))
		}
	}
}

func TestWellFormedRejects(t *testing.T) {
	good, _ := newToken()
	for name, tok := range map[string]string{
		"empty":       "",
		"prefix only": "loom_",
		"short":       good[:len(good)-1],
		"long":        good + "A",
		"prefix":      "snap_" + good[5:],
		"upper":       "LOOM_" + good[5:],
		"std alpha":   "loom_" + strings.Repeat("+", 43),
		"padding":     "loom_" + strings.Repeat("A", 42) + "=",
		"space":       "loom_" + strings.Repeat("A", 42) + " ",
		"loose bits":  "loom_" + strings.Repeat("A", 42) + "B", // trailing bits set: not canonical
		"bearer word": "Bearer " + good[:41],
	} {
		if WellFormed(tok) {
			t.Errorf("%s: %q accepted", name, tok)
		}
	}
}

// The comparison is constant time over the hash, and an unknown token is
// compared against the dummy hash (see TestVerifyBearer for the count).
func TestMatchHash(t *testing.T) {
	tok, hash := newToken()
	other, _ := newToken()
	if !matchHash(hash, tok) || matchHash(hash, other) || matchHash(dummyHash[:], tok) || matchHash(nil, tok) {
		t.Fatal("matchHash")
	}
}
