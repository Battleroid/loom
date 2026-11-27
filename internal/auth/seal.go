package auth

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/hkdf"
	"crypto/rand"
	"crypto/sha256"
	"errors"
	"fmt"
)

// ErrUnsealable means the key does not open a sealed value: LOOM_SECRET_KEY
// changed, or the value was sealed for another subject or purpose.
var ErrUnsealable = errors.New("sealed value cannot be decrypted")

// Sealer encrypts small values at rest with AES-256-GCM under a key derived
// (HKDF-SHA256, the label as info) from LOOM_SECRET_KEY. The label and the
// subject (a user, board or link id) are the associated data, so a value
// copied to another row, or to another purpose, does not open.
type Sealer struct {
	label string
	aead  cipher.AEAD
}

// NewSealer derives the key for label from secret.
func NewSealer(label string, secret []byte) (*Sealer, error) {
	if len(secret) == 0 {
		return nil, errors.New("auth: secret key is required")
	}
	dk, err := hkdf.Key(sha256.New, secret, nil, label, 32)
	if err != nil {
		return nil, err
	}
	block, err := aes.NewCipher(dk)
	if err != nil {
		return nil, err
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	return &Sealer{label: label, aead: aead}, nil
}

func (s *Sealer) ad(subject string) []byte {
	return append([]byte(s.label+"\x00"), subject...)
}

// Seal returns nonce || ciphertext, with a fresh random nonce.
func (s *Sealer) Seal(subject string, plaintext []byte) ([]byte, error) {
	n := s.aead.NonceSize()
	nonce := make([]byte, n, n+len(plaintext)+s.aead.Overhead())
	if _, err := rand.Read(nonce); err != nil {
		return nil, fmt.Errorf("auth: nonce: %w", err)
	}
	return s.aead.Seal(nonce, nonce, plaintext, s.ad(subject)), nil
}

// Open decrypts a value from Seal for the same subject.
func (s *Sealer) Open(subject string, sealed []byte) ([]byte, error) {
	n := s.aead.NonceSize()
	if len(sealed) < n+s.aead.Overhead() {
		return nil, ErrUnsealable
	}
	pt, err := s.aead.Open(nil, sealed[:n], sealed[n:], s.ad(subject))
	if err != nil {
		return nil, ErrUnsealable
	}
	return pt, nil
}
