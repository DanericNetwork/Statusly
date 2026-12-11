package webpush

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/ecdh"
	"crypto/hkdf"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"strings"
)

// Message encryption for web push (RFC 8291) with the aes128gcm content
// coding (RFC 8188), in one record.

const (
	// recordSize is the rs field of the header. The whole message is one
	// record, so it only has to be larger than the message.
	recordSize = 4096
	// saltSize and authSize are fixed by the RFCs.
	saltSize = 16
	authSize = 16
	// publicKeySize is an uncompressed P-256 point: the key id.
	publicKeySize = 65
	// maxPlaintext keeps the body within the 4096 bytes every push service
	// takes: 86 bytes of header, the padding delimiter and the 16-byte tag.
	maxPlaintext = 4096 - 86 - 1 - 16
)

// errTooLarge means the payload doesn't fit in one push message.
var errTooLarge = errors.New("the message is too large for web push")

// decodeKey reads a base64url key as browsers send it (without padding), and
// also takes the padded form.
func decodeKey(s string) ([]byte, error) {
	return base64.RawURLEncoding.DecodeString(strings.TrimRight(s, "="))
}

// CheckKeys reports what is wrong with a subscription's keys, as
// PushSubscription.toJSON() gives them: p256dh, the browser's P-256 public
// key, and auth, its 16-byte secret. It returns "" and "" when both are fine.
func CheckKeys(p256dh, auth string) (p256dhErr, authErr string) {
	if raw, err := decodeKey(p256dh); err != nil {
		p256dhErr = "Use a base64url key."
	} else if _, err := ecdh.P256().NewPublicKey(raw); err != nil {
		p256dhErr = "Use an uncompressed P-256 public key."
	}
	if raw, err := decodeKey(auth); err != nil {
		authErr = "Use a base64url secret."
	} else if len(raw) != authSize {
		authErr = "Use a 16-byte secret."
	}
	return p256dhErr, authErr
}

// encrypt encrypts plaintext for a subscription with a new key pair and salt,
// as RFC 8291 asks for each message.
func encrypt(plaintext []byte, p256dh, auth string) ([]byte, error) {
	uaPublic, err := decodeKey(p256dh)
	if err != nil {
		return nil, errors.New("the subscription's p256dh key is not base64url")
	}
	secret, err := decodeKey(auth)
	if err != nil {
		return nil, errors.New("the subscription's auth secret is not base64url")
	}
	as, err := ecdh.P256().GenerateKey(rand.Reader)
	if err != nil {
		return nil, err
	}
	salt := make([]byte, saltSize)
	if _, err := rand.Read(salt); err != nil {
		return nil, err
	}
	return encryptWith(plaintext, uaPublic, secret, as, salt)
}

// encryptWith is encrypt with the application server's key pair and the salt
// given, so the RFC's example can be checked.
func encryptWith(plaintext, uaPublic, authSecret []byte, as *ecdh.PrivateKey, salt []byte) ([]byte, error) {
	if len(plaintext) > maxPlaintext {
		return nil, errTooLarge
	}
	if len(authSecret) != authSize {
		return nil, errors.New("the subscription's auth secret is not 16 bytes")
	}
	ua, err := ecdh.P256().NewPublicKey(uaPublic)
	if err != nil {
		return nil, errors.New("the subscription's p256dh key is not a P-256 public key")
	}
	shared, err := as.ECDH(ua)
	if err != nil {
		return nil, err
	}
	asPublic := as.PublicKey().Bytes()

	// The input keying material mixes the shared secret with the auth
	// secret, bound to both public keys (RFC 8291, section 3.4).
	keyInfo := make([]byte, 0, 14+len(uaPublic)+len(asPublic))
	keyInfo = append(keyInfo, "WebPush: info\x00"...)
	keyInfo = append(keyInfo, uaPublic...)
	keyInfo = append(keyInfo, asPublic...)
	ikm, err := hkdf.Key(sha256.New, shared, authSecret, string(keyInfo), 32)
	if err != nil {
		return nil, err
	}
	// The content encryption key and nonce come from the IKM and the salt
	// (RFC 8188, section 2.2 and 2.3).
	prk, err := hkdf.Extract(sha256.New, ikm, salt)
	if err != nil {
		return nil, err
	}
	cek, err := hkdf.Expand(sha256.New, prk, "Content-Encoding: aes128gcm\x00", 16)
	if err != nil {
		return nil, err
	}
	nonce, err := hkdf.Expand(sha256.New, prk, "Content-Encoding: nonce\x00", 12)
	if err != nil {
		return nil, err
	}
	block, err := aes.NewCipher(cek)
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}

	// Header: salt, record size, key id length, key id (the server's public
	// key); then the one record: the plaintext and the delimiter 0x02 that
	// marks the last record, without further padding.
	out := make([]byte, 0, saltSize+4+1+publicKeySize+len(plaintext)+1+gcm.Overhead())
	out = append(out, salt...)
	out = binary.BigEndian.AppendUint32(out, recordSize)
	out = append(out, publicKeySize)
	out = append(out, asPublic...)
	record := make([]byte, 0, len(plaintext)+1)
	record = append(record, plaintext...)
	record = append(record, 2)
	return gcm.Seal(out, nonce, record, nil), nil
}
