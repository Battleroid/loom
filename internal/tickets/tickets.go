// Package tickets mints and verifies the short-lived socket tickets a browser
// presents to the sync sidecar (docs/contracts.md, "Socket ticket"):
//
//	base64url(payloadJSON) + "." + base64url(HMAC-SHA256(ticketKey, base64url(payloadJSON)))
//
// without padding. The signature covers the base64url payload string, so a
// verifier never needs to re-encode the JSON.
package tickets

import (
	"bytes"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"hash/fnv"
	"strings"
	"time"
)

// Lifetimes from the contract.
const (
	TTL        = 20 * time.Second // exp: the socket must open within this (see share.Recheck)
	SessionTTL = 12 * time.Hour   // se: the socket is closed at this point
)

// Claims is the ticket payload. Field order matches the contract (and the
// vectors), so Mint reproduces them byte for byte.
type Claims struct {
	V   int    `json:"v"`
	B   string `json:"b"`   // board id
	U   string `json:"u"`   // user id, or ""
	L   string `json:"l"`   // view-link id, or "" (anonymous viewer when set)
	R   string `json:"r"`   // viewer | editor | owner
	N   string `json:"n"`   // display name
	C   string `json:"c"`   // #rrggbb
	A   string `json:"a"`   // avatar URL or ""
	Exp int64  `json:"exp"` // unix seconds
	SE  int64  `json:"se"`  // unix seconds: socket session end
	J   string `json:"j"`   // 16 random bytes, hex
}

// Errors from Verify.
var (
	ErrMalformed = errors.New("tickets: malformed ticket")
	ErrSignature = errors.New("tickets: bad signature")
	ErrVersion   = errors.New("tickets: unsupported version")
	ErrExpired   = errors.New("tickets: expired")
	ErrClaims    = errors.New("tickets: invalid claims")
)

var b64 = base64.RawURLEncoding

func sign(key []byte, payload string) []byte {
	m := hmac.New(sha256.New, key)
	m.Write([]byte(payload))
	return m.Sum(nil)
}

// Encode serialises and signs c as is. Mint fills in the times and nonce first.
func Encode(key []byte, c Claims) (string, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false) // as JSON.stringify
	if err := enc.Encode(c); err != nil {
		return "", err
	}
	payload := b64.EncodeToString(bytes.TrimSuffix(buf.Bytes(), []byte("\n")))
	return payload + "." + b64.EncodeToString(sign(key, payload)), nil
}

// Mint issues a ticket for c at now: v=1, exp=now+TTL, se=now+SessionTTL
// (or c.SE when that is set and sooner, for view links that expire), and a
// fresh j. c must carry the board, exactly one of user and link id, the
// role, name and colour.
func Mint(key []byte, c Claims, now time.Time) (string, Claims, error) {
	c.V = 1
	c.Exp = now.Add(TTL).Unix()
	se := now.Add(SessionTTL).Unix()
	if c.SE == 0 || c.SE > se {
		c.SE = se
	}
	var j [16]byte
	if _, err := rand.Read(j[:]); err != nil {
		return "", Claims{}, err
	}
	c.J = hex.EncodeToString(j[:])
	if err := c.check(); err != nil {
		return "", Claims{}, err
	}
	t, err := Encode(key, c)
	return t, c, err
}

// Verify checks the signature, the version and the claims, and that exp is
// after now. It does not track j (the sidecar keeps the seen set).
func Verify(key []byte, ticket string, now time.Time) (Claims, error) {
	payload, sig, ok := strings.Cut(ticket, ".")
	if !ok || payload == "" || sig == "" || strings.Contains(sig, ".") {
		return Claims{}, ErrMalformed
	}
	got, err := b64.DecodeString(sig)
	if err != nil {
		return Claims{}, ErrMalformed
	}
	if !hmac.Equal(got, sign(key, payload)) {
		return Claims{}, ErrSignature
	}
	raw, err := b64.DecodeString(payload)
	if err != nil {
		return Claims{}, ErrMalformed
	}
	var c Claims
	if err := json.Unmarshal(raw, &c); err != nil {
		return Claims{}, ErrMalformed
	}
	if c.V != 1 {
		return Claims{}, ErrVersion
	}
	if err := c.check(); err != nil {
		return Claims{}, err
	}
	if now.Unix() >= c.Exp {
		return Claims{}, ErrExpired
	}
	return c, nil
}

func (c Claims) check() error {
	switch {
	case c.B == "":
		return ErrClaims
	case (c.U == "") == (c.L == ""): // exactly one of them
		return ErrClaims
	case c.R != "viewer" && c.R != "editor" && c.R != "owner":
		return ErrClaims
	case c.L != "" && c.R != "viewer":
		return ErrClaims
	}
	return nil
}

// Palette is the set of presence colours. A user's colour is picked from it
// by hashing their id, so it stays the same across boards and sessions.
var Palette = []string{
	"#d9822b", // ochre
	"#2b7bb9", // blue
	"#3c9a6b", // green
	"#b8475f", // rose
	"#7a5fc2", // violet
	"#1f9aa0", // teal
	"#c25e2e", // rust
	"#8a8a2e", // olive
}

// GuestColor is the colour anonymous viewers get.
const GuestColor = "#7a8b99"

// Color returns the presence colour for a user id.
func Color(userID string) string {
	h := fnv.New32a()
	_, _ = h.Write([]byte(userID))
	return Palette[h.Sum32()%uint32(len(Palette))]
}
