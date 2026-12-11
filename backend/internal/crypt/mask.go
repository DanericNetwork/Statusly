package crypt

import "strings"

// maskMark stands for the hidden part of a secret. Real secrets don't hold
// it, so a write that does is a mask sent back.
const maskMark = "…"

// Mask hides a secret but leaves enough to recognise it: a short prefix such
// as "sk_live_" and the last four characters, as in "sk_live_…a1b2". Secrets
// under 16 characters show nothing but the mark. An empty secret stays empty,
// which means "not set".
func Mask(secret string) string {
	r := []rune(secret)
	switch {
	case len(r) == 0:
		return ""
	case len(r) < 16:
		return maskMark
	}
	prefix := ""
	if i := strings.LastIndexAny(string(r[:len(r)/2]), "_-"); i >= 0 && i < 12 {
		prefix = secret[:i+1]
	}
	return prefix + maskMark + string(r[len(r)-4:])
}

// IsMasked reports whether a value sent in holds a mask. The API refuses
// one, so a mask sent back is never stored as the secret.
func IsMasked(value string) bool { return strings.Contains(value, maskMark) }
