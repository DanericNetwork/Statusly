// Package crypt encrypts the secrets Statusly keeps in Postgres (API keys,
// passwords, tokens) with AES-256-GCM under APP_SECRET_KEY. Every area that
// stores a secret goes through it, so one key and one format cover them all
// and a database dump alone gives none of them away.
package crypt

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"strings"
)

// KeyEnv is the environment variable that holds the key.
const KeyEnv = "APP_SECRET_KEY"

// KeySize is the key length in bytes: AES-256.
const KeySize = 32

// ErrDecrypt means a ciphertext was not made with this key and context, or
// was changed since. The cause is almost always a different APP_SECRET_KEY.
var ErrDecrypt = errors.New("can't decrypt with this APP_SECRET_KEY")

// Box encrypts and decrypts with one key. It is safe for concurrent use.
type Box struct {
	aead cipher.AEAD
}

// FromEnv reads the key from APP_SECRET_KEY, with an error that says how to
// make one when it is missing or malformed.
func FromEnv(getenv func(string) string) (*Box, error) {
	raw := strings.TrimSpace(getenv(KeyEnv))
	if raw == "" {
		return nil, fmt.Errorf("%s is not set: generate one with `openssl rand -base64 32`", KeyEnv)
	}
	key, err := base64.StdEncoding.DecodeString(raw)
	if err != nil {
		return nil, fmt.Errorf("%s is not valid base64: generate one with `openssl rand -base64 32`", KeyEnv)
	}
	if len(key) != KeySize {
		return nil, fmt.Errorf("%s is %d bytes, want %d: generate one with `openssl rand -base64 32`", KeyEnv, len(key), KeySize)
	}
	return New(key)
}

// New returns a Box for a 32-byte key.
func New(key []byte) (*Box, error) {
	if len(key) != KeySize {
		return nil, fmt.Errorf("key is %d bytes, want %d", len(key), KeySize)
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	return &Box{aead: aead}, nil
}

// Encrypt returns base64(nonce || ciphertext) for plaintext. context binds
// the ciphertext to where it is stored, such as "settings:smtp_password": it
// only decrypts with the same context, so a value copied to another row fails.
func (b *Box) Encrypt(plaintext []byte, context string) (string, error) {
	nonce := make([]byte, b.aead.NonceSize(), b.aead.NonceSize()+len(plaintext)+b.aead.Overhead())
	if _, err := rand.Read(nonce); err != nil {
		return "", err
	}
	sealed := b.aead.Seal(nonce, nonce, plaintext, []byte(context))
	return base64.StdEncoding.EncodeToString(sealed), nil
}

// Decrypt reverses Encrypt. It returns ErrDecrypt when the key or context
// differs or the ciphertext was changed.
func (b *Box) Decrypt(ciphertext, context string) ([]byte, error) {
	sealed, err := base64.StdEncoding.DecodeString(ciphertext)
	if err != nil || len(sealed) < b.aead.NonceSize()+b.aead.Overhead() {
		return nil, ErrDecrypt
	}
	n := b.aead.NonceSize()
	plain, err := b.aead.Open(nil, sealed[:n], sealed[n:], []byte(context))
	if err != nil {
		return nil, ErrDecrypt
	}
	return plain, nil
}
