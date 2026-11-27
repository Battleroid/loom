package auth

import (
	"bytes"
	"errors"
	"strings"
	"testing"
)

func TestSealer(t *testing.T) {
	s, err := NewSealer("loom test v1", []byte(strings.Repeat("k", 32)))
	if err != nil {
		t.Fatal(err)
	}
	box, err := s.Seal("user-a", []byte("hello"))
	if err != nil {
		t.Fatal(err)
	}
	if pt, err := s.Open("user-a", box); err != nil || !bytes.Equal(pt, []byte("hello")) {
		t.Fatalf("open: %q %v", pt, err)
	}
	if _, err := s.Open("user-b", box); !errors.Is(err, ErrUnsealable) {
		t.Errorf("other subject: %v", err)
	}
	other, _ := NewSealer("loom other v1", []byte(strings.Repeat("k", 32)))
	if _, err := other.Open("user-a", box); !errors.Is(err, ErrUnsealable) {
		t.Errorf("other label: %v", err)
	}
	if _, err := s.Open("user-a", box[:5]); !errors.Is(err, ErrUnsealable) {
		t.Errorf("short: %v", err)
	}
	if _, err := NewSealer("x", nil); err == nil {
		t.Error("empty secret accepted")
	}
}
