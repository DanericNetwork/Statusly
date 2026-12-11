package webpush

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/url"
	"time"
)

// VAPID (RFC 8292): every push carries a JWT signed with the server's key,
// and the key itself. Push services only accept pushes to a subscription
// that were signed with the key the browser subscribed with.

// tokenLifetime is how long a VAPID token is valid. The RFC allows at most
// 24 hours; a token is made for every push, so a short one costs nothing.
const tokenLifetime = 12 * time.Hour

var b64 = base64.RawURLEncoding

// GenerateKey returns a new VAPID private key, base64url without padding.
func GenerateKey() (string, error) {
	k, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return "", err
	}
	raw, err := k.Bytes()
	if err != nil {
		return "", err
	}
	return b64.EncodeToString(raw), nil
}

// parseKey reads a private key made by GenerateKey.
func parseKey(s string) (*ecdsa.PrivateKey, error) {
	if s == "" {
		return nil, errors.New("there is no VAPID key yet")
	}
	raw, err := b64.DecodeString(s)
	if err != nil {
		return nil, errors.New("the VAPID key is not base64url")
	}
	k, err := ecdsa.ParseRawPrivateKey(elliptic.P256(), raw)
	if err != nil {
		return nil, errors.New("the VAPID key is not a P-256 private key")
	}
	return k, nil
}

// PublicKey returns the public key of a private key made by GenerateKey:
// the applicationServerKey browsers subscribe with, base64url without
// padding.
func PublicKey(private string) (string, error) {
	k, err := parseKey(private)
	if err != nil {
		return "", err
	}
	raw, err := k.PublicKey.Bytes()
	if err != nil {
		return "", err
	}
	return b64.EncodeToString(raw), nil
}

// authorization is the Authorization header of a push to endpoint: a token
// for the push service's origin, signed with key, and the public key.
// subject is a contact for the push service, a mailto: or https: URL, or "".
func authorization(key *ecdsa.PrivateKey, endpoint *url.URL, subject string, now time.Time) (string, error) {
	claims := struct {
		Aud string `json:"aud"`
		Exp int64  `json:"exp"`
		Sub string `json:"sub,omitempty"`
	}{
		Aud: endpoint.Scheme + "://" + endpoint.Host,
		Exp: now.Add(tokenLifetime).Unix(),
		Sub: subject,
	}
	body, err := json.Marshal(claims)
	if err != nil {
		return "", err
	}
	unsigned := b64.EncodeToString([]byte(`{"typ":"JWT","alg":"ES256"}`)) + "." + b64.EncodeToString(body)
	digest := sha256.Sum256([]byte(unsigned))
	r, s, err := ecdsa.Sign(rand.Reader, key, digest[:])
	if err != nil {
		return "", err
	}
	// ES256 is the two 32-byte integers back to back (RFC 7518, 3.4), not
	// the ASN.1 form.
	sig := make([]byte, 64)
	r.FillBytes(sig[:32])
	s.FillBytes(sig[32:])
	public, err := key.PublicKey.Bytes()
	if err != nil {
		return "", err
	}
	return "vapid t=" + unsigned + "." + b64.EncodeToString(sig) + ", k=" + b64.EncodeToString(public), nil
}
