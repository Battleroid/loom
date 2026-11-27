package tickets

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Battleroid/loom/internal/synckey"
)

type vectorFile struct {
	Secret         string `json:"secret"`
	InternalBearer string `json:"internalBearer"`
	Vectors        []struct {
		Name    string  `json:"name"`
		Payload *Claims `json:"payload"`
		Ticket  string  `json:"ticket"`
		Valid   bool    `json:"valid"`
	} `json:"vectors"`
}

func loadVectors(t *testing.T) vectorFile {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("..", "..", "docs", "testdata", "ticket-vectors.json"))
	if err != nil {
		t.Fatal(err)
	}
	var v vectorFile
	if err := json.Unmarshal(b, &v); err != nil {
		t.Fatal(err)
	}
	if len(v.Vectors) == 0 {
		t.Fatal("no vectors")
	}
	return v
}

// The clock the contract pins verifiers to for the vectors.
var vectorNow = time.Unix(1899999000, 0)

func TestInternalBearerVector(t *testing.T) {
	v := loadVectors(t)
	if got := synckey.Bearer([]byte(v.Secret)); got != v.InternalBearer {
		t.Fatalf("bearer %s, want %s", got, v.InternalBearer)
	}
}

func TestVectors(t *testing.T) {
	v := loadVectors(t)
	key := synckey.Ticket([]byte(v.Secret))
	for _, vec := range v.Vectors {
		t.Run(vec.Name, func(t *testing.T) {
			c, err := Verify(key, vec.Ticket, vectorNow)
			if vec.Valid != (err == nil) {
				t.Fatalf("Verify valid=%v, err=%v", vec.Valid, err)
			}
			if !vec.Valid || vec.Payload == nil {
				return
			}
			if c != *vec.Payload {
				t.Errorf("claims %+v, want %+v", c, *vec.Payload)
			}
			// Encode reproduces the vector byte for byte.
			got, err := Encode(key, *vec.Payload)
			if err != nil || got != vec.Ticket {
				t.Errorf("Encode:\n got %s\nwant %s (%v)", got, vec.Ticket, err)
			}
		})
	}
	// wrong-version is correctly signed: it must fail on the version, not the signature.
	for _, vec := range v.Vectors {
		if vec.Name == "wrong-version" {
			if _, err := Verify(key, vec.Ticket, vectorNow); !errors.Is(err, ErrVersion) {
				t.Errorf("wrong-version: %v", err)
			}
		}
		if vec.Name == "bad-signature" {
			if _, err := Verify(key, vec.Ticket, vectorNow); !errors.Is(err, ErrSignature) {
				t.Errorf("bad-signature: %v", err)
			}
		}
	}
}

func TestMintVerifyRoundTrip(t *testing.T) {
	key := synckey.Ticket([]byte(strings.Repeat("s", 32)))
	now := time.Unix(1_800_000_000, 0)
	tok, c, err := Mint(key, Claims{B: "aaaabbbbccccdddd", U: "uuuuvvvvwwwwxxxx", R: "editor", N: "Ann <&>", C: Color("u")}, now)
	if err != nil {
		t.Fatal(err)
	}
	if c.V != 1 || c.Exp != now.Unix()+20 || c.SE != now.Add(12*time.Hour).Unix() || len(c.J) != 32 {
		t.Fatalf("claims %+v", c)
	}
	got, err := Verify(key, tok, now.Add(19*time.Second))
	if err != nil || got != c {
		t.Fatalf("verify: %+v %v", got, err)
	}
	if _, err := Verify(key, tok, now.Add(20*time.Second)); !errors.Is(err, ErrExpired) {
		t.Errorf("expired ticket: %v", err)
	}
	if _, err := Verify(synckey.Ticket([]byte(strings.Repeat("x", 32))), tok, now); !errors.Is(err, ErrSignature) {
		t.Errorf("other key: %v", err)
	}
	// A link expiry sooner than 12 h caps se.
	_, c2, err := Mint(key, Claims{B: "b", L: "l", R: "viewer", N: "Guest", C: GuestColor, SE: now.Unix() + 100}, now)
	if err != nil || c2.SE != now.Unix()+100 {
		t.Errorf("se cap: %+v %v", c2, err)
	}
	// Two mints never share j.
	_, c3, _ := Mint(key, Claims{B: "b", U: "u", R: "owner", N: "n", C: "#000000"}, now)
	_, c4, _ := Mint(key, Claims{B: "b", U: "u", R: "owner", N: "n", C: "#000000"}, now)
	if c3.J == c4.J {
		t.Error("j repeated")
	}
}

func TestMintRejectsBadClaims(t *testing.T) {
	key := []byte("k")
	now := time.Now()
	for name, c := range map[string]Claims{
		"no board":      {U: "u", R: "editor"},
		"user and link": {B: "b", U: "u", L: "l", R: "viewer"},
		"neither":       {B: "b", R: "viewer"},
		"bad role":      {B: "b", U: "u", R: "admin"},
		"link editor":   {B: "b", L: "l", R: "editor"},
	} {
		if _, _, err := Mint(key, c, now); !errors.Is(err, ErrClaims) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestVerifyMalformed(t *testing.T) {
	key := []byte("k")
	for _, s := range []string{"", ".", "abc", "abc.", ".abc", "a.b.c", "!!.!!"} {
		if _, err := Verify(key, s, time.Now()); err == nil {
			t.Errorf("%q accepted", s)
		}
	}
}

func TestColorIsStable(t *testing.T) {
	a, b := Color("aaaabbbbccccdddd"), Color("aaaabbbbccccdddd")
	if a != b || !strings.HasPrefix(a, "#") || len(a) != 7 {
		t.Fatalf("%s %s", a, b)
	}
	seen := map[string]bool{}
	for _, id := range []string{"a", "b", "c", "d", "e", "f", "g", "h", "i", "j", "k", "l"} {
		seen[Color(id)] = true
	}
	if len(seen) < 3 {
		t.Errorf("palette barely used: %v", seen)
	}
}
