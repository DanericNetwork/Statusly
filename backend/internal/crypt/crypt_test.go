package crypt

import (
	"bytes"
	"encoding/base64"
	"errors"
	"strings"
	"testing"
)

func testKey(fill byte) []byte { return bytes.Repeat([]byte{fill}, KeySize) }

func TestFromEnv(t *testing.T) {
	tests := []struct {
		name    string
		value   string
		wantErr string
	}{
		{"missing", "", "is not set"},
		{"blank", "   ", "is not set"},
		{"not base64", "not base64!", "not valid base64"},
		{"too short", base64.StdEncoding.EncodeToString(make([]byte, 16)), "is 16 bytes, want 32"},
		{"ok", base64.StdEncoding.EncodeToString(testKey(1)), ""},
		{"ok with newline", base64.StdEncoding.EncodeToString(testKey(1)) + "\n", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := FromEnv(func(k string) string {
				if k == KeyEnv {
					return tt.value
				}
				return ""
			})
			switch {
			case tt.wantErr == "" && err != nil:
				t.Fatalf("FromEnv: %v", err)
			case tt.wantErr != "" && (err == nil || !strings.Contains(err.Error(), tt.wantErr)):
				t.Fatalf("FromEnv error = %v, want it to contain %q", err, tt.wantErr)
			}
		})
	}
}

func TestRoundTrip(t *testing.T) {
	box, err := New(testKey(1))
	if err != nil {
		t.Fatal(err)
	}
	ct, err := box.Encrypt([]byte("sk_live_secret"), "settings:x")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(ct, "sk_live") {
		t.Fatalf("ciphertext %q holds the plaintext", ct)
	}
	again, _ := box.Encrypt([]byte("sk_live_secret"), "settings:x")
	if again == ct {
		t.Error("two encryptions of one value are equal: the nonce is not random")
	}
	got, err := box.Decrypt(ct, "settings:x")
	if err != nil || string(got) != "sk_live_secret" {
		t.Fatalf("Decrypt = %q, %v", got, err)
	}
}

func TestDecryptRefuses(t *testing.T) {
	box, _ := New(testKey(1))
	other, _ := New(testKey(2))
	ct, _ := box.Encrypt([]byte("secret"), "settings:x")
	sealed, _ := base64.StdEncoding.DecodeString(ct)
	sealed[len(sealed)-1] ^= 1
	tampered := base64.StdEncoding.EncodeToString(sealed)

	tests := []struct {
		name    string
		box     *Box
		ct, ctx string
	}{
		{"other key", other, ct, "settings:x"},
		{"other context", box, ct, "settings:y"},
		{"tampered", box, tampered, "settings:x"},
		{"not base64", box, "%%%", "settings:x"},
		{"too short", box, "AAAA", "settings:x"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if _, err := tt.box.Decrypt(tt.ct, tt.ctx); !errors.Is(err, ErrDecrypt) {
				t.Errorf("Decrypt error = %v, want ErrDecrypt", err)
			}
		})
	}
}
