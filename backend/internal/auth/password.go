package auth

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"

	"golang.org/x/crypto/argon2"
)

const (
	// MinPasswordLength is the shortest password accepted, in characters.
	MinPasswordLength = 10
	// maxPasswordLength bounds the work one request can ask of argon2.
	maxPasswordLength = 1024
)

// argonParams are the argon2id parameters of a hash. New hashes use
// defaultParams; a stored hash keeps its own, so they can change later.
type argonParams struct {
	memory  uint32 // KiB
	passes  uint32
	threads uint8
	saltLen int
	keyLen  uint32
}

// defaultParams follow the OWASP minimum for argon2id: 19 MiB, 2 passes.
var defaultParams = argonParams{memory: 19 * 1024, passes: 2, threads: 1, saltLen: 16, keyLen: 32}

var errBadHash = errors.New("auth: malformed password hash")

var b64 = base64.RawStdEncoding

// checkPassword returns a message for the password field, or "" when the
// password is acceptable.
func checkPassword(pw string) string {
	n := utf8.RuneCountInString(pw)
	switch {
	case n < MinPasswordLength:
		return fmt.Sprintf("Use at least %d characters.", MinPasswordLength)
	case n > maxPasswordLength:
		return fmt.Sprintf("Use at most %d characters.", maxPasswordLength)
	}
	return ""
}

// hashPassword hashes pw with defaultParams into a PHC string:
// $argon2id$v=19$m=19456,t=2,p=1$<salt>$<hash>.
func hashPassword(pw string) (string, error) {
	p := defaultParams
	salt := make([]byte, p.saltLen)
	if _, err := rand.Read(salt); err != nil {
		return "", fmt.Errorf("auth: salt: %w", err)
	}
	key := argon2.IDKey([]byte(pw), salt, p.passes, p.memory, p.threads, p.keyLen)
	return fmt.Sprintf("$argon2id$v=%d$m=%d,t=%d,p=%d$%s$%s",
		argon2.Version, p.memory, p.passes, p.threads, b64.EncodeToString(salt), b64.EncodeToString(key)), nil
}

// verifyPassword reports whether pw matches the stored hash, using the
// hash's own parameters. stale is true when those differ from
// defaultParams, so the caller can store a fresh hash.
func verifyPassword(pw, encoded string) (ok, stale bool, err error) {
	p, salt, key, err := parseHash(encoded)
	if err != nil {
		return false, false, err
	}
	got := argon2.IDKey([]byte(pw), salt, p.passes, p.memory, p.threads, p.keyLen)
	ok = subtle.ConstantTimeCompare(got, key) == 1
	stale = p.memory != defaultParams.memory || p.passes != defaultParams.passes ||
		p.threads != defaultParams.threads || p.keyLen != defaultParams.keyLen || len(salt) != defaultParams.saltLen
	return ok, stale, nil
}

func parseHash(encoded string) (p argonParams, salt, key []byte, err error) {
	parts := strings.Split(encoded, "$")
	// "", "argon2id", "v=19", "m=…,t=…,p=…", salt, key
	if len(parts) != 6 || parts[0] != "" || parts[1] != "argon2id" {
		return p, nil, nil, errBadHash
	}
	var version int
	if _, err := fmt.Sscanf(parts[2], "v=%d", &version); err != nil || version != argon2.Version {
		return p, nil, nil, errBadHash
	}
	if _, err := fmt.Sscanf(parts[3], "m=%d,t=%d,p=%d", &p.memory, &p.passes, &p.threads); err != nil {
		return p, nil, nil, errBadHash
	}
	// Refuse parameters that would make a single check absurdly expensive
	// or trivially weak; a hash like that was never written by this code.
	if p.memory < 8 || p.memory > 1<<21 || p.passes < 1 || p.passes > 64 || p.threads < 1 {
		return p, nil, nil, errBadHash
	}
	if salt, err = b64.DecodeString(parts[4]); err != nil || len(salt) < 8 {
		return p, nil, nil, errBadHash
	}
	if key, err = b64.DecodeString(parts[5]); err != nil || len(key) < 16 || len(key) > 64 {
		return p, nil, nil, errBadHash
	}
	p.saltLen = len(salt)
	p.keyLen = uint32(len(key)) //nolint:gosec // bounded to 16..64 above
	return p, salt, key, nil
}
