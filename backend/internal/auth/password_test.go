package auth

import (
	"fmt"
	"net/http/httptest"
	"strings"
	"testing"

	"golang.org/x/crypto/argon2"
)

func TestPasswordHash(t *testing.T) {
	h, err := hashPassword("correct horse battery")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(h, "$argon2id$v=19$m=19456,t=2,p=1$") {
		t.Errorf("hash %q does not carry the default parameters", h)
	}
	ok, stale, err := verifyPassword("correct horse battery", h)
	if err != nil || !ok || stale {
		t.Errorf("verify right password = %v, %v, %v; want true, false, nil", ok, stale, err)
	}
	if ok, _, _ := verifyPassword("wrong horse battery", h); ok {
		t.Error("verify accepted a wrong password")
	}
	h2, _ := hashPassword("correct horse battery")
	if h == h2 {
		t.Error("two hashes of one password are equal: the salt is not random")
	}
}

// A hash keeps its own parameters: one made with other settings still
// verifies, and is reported stale so it can be upgraded.
func TestPasswordOwnParameters(t *testing.T) {
	h := oldHash("correct horse battery")
	ok, stale, err := verifyPassword("correct horse battery", h)
	if err != nil || !ok || !stale {
		t.Errorf("verify = %v, %v, %v; want true, true, nil", ok, stale, err)
	}
}

// oldHash hashes pw with weaker parameters than the default.
func oldHash(pw string) string {
	salt := []byte("0123456789abcdef")
	key := argon2.IDKey([]byte(pw), salt, 1, 8*1024, 1, 32)
	return fmt.Sprintf("$argon2id$v=19$m=%d,t=1,p=1$%s$%s", 8*1024, b64.EncodeToString(salt), b64.EncodeToString(key))
}

func TestPasswordMalformedHash(t *testing.T) {
	for _, h := range []string{
		"",
		"plain",
		"$argon2i$v=19$m=19456,t=2,p=1$c2FsdHNhbHQ$a2V5a2V5a2V5a2V5a2V5a2V5",
		"$argon2id$v=16$m=19456,t=2,p=1$c2FsdHNhbHQ$a2V5a2V5a2V5a2V5a2V5a2V5",
		"$argon2id$v=19$m=99999999,t=2,p=1$c2FsdHNhbHQ$a2V5a2V5a2V5a2V5a2V5a2V5",
		"$argon2id$v=19$m=19456,t=2,p=1$!!$a2V5a2V5a2V5a2V5a2V5a2V5",
	} {
		if _, _, err := verifyPassword("whatever123", h); err == nil {
			t.Errorf("verify(%q) gave no error", h)
		}
	}
}

func TestCheckPassword(t *testing.T) {
	if checkPassword("123456789") == "" {
		t.Error("9 characters accepted")
	}
	if msg := checkPassword("1234567890"); msg != "" {
		t.Errorf("10 characters refused: %s", msg)
	}
	if checkPassword("ééééééééé") == "" {
		t.Error("9 characters (18 bytes) accepted: length must count characters")
	}
	if checkPassword(strings.Repeat("a", maxPasswordLength+1)) == "" {
		t.Error("an overlong password was accepted")
	}
}

func TestNormalizeEmail(t *testing.T) {
	tests := []struct {
		in, want string
		ok       bool
	}{
		{"  Ada@Example.COM ", "ada@example.com", true},
		{"ada@example", "", false},
		{"Ada <ada@example.com>", "", false},
		{"not an email", "", false},
		{"", "", false},
	}
	for _, tt := range tests {
		got, problem := normalizeEmail(tt.in)
		if (problem == "") != tt.ok || (tt.ok && got != tt.want) {
			t.Errorf("normalizeEmail(%q) = %q, %q", tt.in, got, problem)
		}
	}
}

func TestClientIP(t *testing.T) {
	tests := []struct {
		name, remote string
		xff          []string
		want         string
	}{
		{"remote address", "192.0.2.1:1234", nil, "192.0.2.1"},
		{"one entry from Caddy", "10.0.0.2:1234", []string{"203.0.113.7"}, "203.0.113.7"},
		{"last entry wins", "10.0.0.2:1234", []string{"198.51.100.1, 203.0.113.7"}, "203.0.113.7"},
		{"last header wins", "10.0.0.2:1234", []string{"198.51.100.1", "203.0.113.7"}, "203.0.113.7"},
		{"mapped IPv4", "[::ffff:192.0.2.1]:1234", nil, "192.0.2.1"},
		{"bad header falls back", "192.0.2.1:1234", []string{"junk"}, "192.0.2.1"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := httptest.NewRequest("GET", "/", nil)
			r.RemoteAddr = tt.remote
			for _, v := range tt.xff {
				r.Header.Add("X-Forwarded-For", v)
			}
			got, ok := ClientIP(r)
			if !ok || got.String() != tt.want {
				t.Errorf("ClientIP = %v, %v; want %s", got, ok, tt.want)
			}
		})
	}
}
