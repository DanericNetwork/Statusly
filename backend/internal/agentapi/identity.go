package agentapi

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"time"
)

// The instance identity: an Ed25519 key pair the master makes at setup and
// an export carries, so a master restored on a new server signs with the
// same key. An agent keeps the public key from enrollment and follows a
// move only when the old master signed it, and the new master proves it
// holds the same key by signing a random challenge.

// IdentityPath is the agent route that names the instance and its public
// key, for agents enrolled before the key existed.
const IdentityPath = "/api/agent/v1/identity"

// ChallengePath is where a master signs a challenge with its instance key.
// It takes no credential: the old master calls it on the new one before it
// tells agents to move, and an agent calls it before it follows.
const ChallengePath = "/api/instance/challenge"

// MovedCode is the error code of an agent call answered by a master that
// moved: the answer carries a MovedTo.
const MovedCode = "moved"

// ChallengeSize is the size of a challenge, in bytes.
const ChallengeSize = 32

// Identity is the answer of GET /api/agent/v1/identity, and part of an
// enrollment's answer.
type Identity struct {
	InstanceID string `json:"instance_id"`
	// PublicKey is the Ed25519 public key, base64url without padding.
	PublicKey string `json:"public_key"`
}

// Challenge is the body of POST /api/instance/challenge.
type Challenge struct {
	// Challenge is ChallengeSize random bytes, base64url without padding.
	Challenge string `json:"challenge"`
}

// ChallengeAnswer is the answer of POST /api/instance/challenge.
type ChallengeAnswer struct {
	Identity
	// Signature signs ChallengeMessage, base64url without padding.
	Signature string `json:"signature"`
}

// MovedTo tells an agent that its master moved to URL. The old master
// signs it with the instance key.
type MovedTo struct {
	InstanceID string    `json:"instance_id"`
	URL        string    `json:"url"`
	IssuedAt   time.Time `json:"issued_at"`
	// Signature signs MovedMessage, base64url without padding.
	Signature string `json:"signature"`
}

// Moved is the body of an agent call answered by a master that moved:
// 503 with code MovedCode, so an agent that doesn't know it keeps its
// results and tries again.
type Moved struct {
	Error   string  `json:"error"`
	Code    string  `json:"code"`
	MovedTo MovedTo `json:"moved_to"`
}

// The signed messages start with their purpose, so a signature on one can
// never pass as the other.
const (
	movedPrefix     = "statusly moved_to v1\n"
	challengePrefix = "statusly challenge v1\n"
)

// MovedMessage is the message a MovedTo signs.
func MovedMessage(m MovedTo) []byte {
	return []byte(movedPrefix + m.InstanceID + "\n" + m.URL + "\n" + m.IssuedAt.UTC().Format(time.RFC3339Nano))
}

// ChallengeMessage is the message a ChallengeAnswer signs.
func ChallengeMessage(instanceID, challenge string) []byte {
	return []byte(challengePrefix + instanceID + "\n" + challenge)
}

// SignMoved signs m with key.
func SignMoved(key ed25519.PrivateKey, m MovedTo) MovedTo {
	m.IssuedAt = m.IssuedAt.UTC()
	m.Signature = encode(ed25519.Sign(key, MovedMessage(m)))
	return m
}

// SignChallenge answers challenge with key.
func SignChallenge(key ed25519.PrivateKey, instanceID, challenge string) ChallengeAnswer {
	return ChallengeAnswer{
		Identity:  Identity{InstanceID: instanceID, PublicKey: EncodePublicKey(key.Public().(ed25519.PublicKey))},
		Signature: encode(ed25519.Sign(key, ChallengeMessage(instanceID, challenge))),
	}
}

// ErrBadSignature means a signature doesn't match the instance key.
var ErrBadSignature = errors.New("the signature doesn't match the instance key")

// VerifyMoved checks that m is signed by the instance id names with key.
func VerifyMoved(id Identity, m MovedTo) error {
	pub, err := DecodePublicKey(id.PublicKey)
	if err != nil {
		return err
	}
	if m.InstanceID != id.InstanceID {
		return fmt.Errorf("the move names instance %q, not %q", m.InstanceID, id.InstanceID)
	}
	sig, err := decode(m.Signature)
	if err != nil || !ed25519.Verify(pub, MovedMessage(m), sig) {
		return ErrBadSignature
	}
	return nil
}

// VerifyChallenge checks that a answers challenge with the key and
// instance id names.
func VerifyChallenge(id Identity, challenge string, a ChallengeAnswer) error {
	pub, err := DecodePublicKey(id.PublicKey)
	if err != nil {
		return err
	}
	if a.InstanceID != id.InstanceID {
		return fmt.Errorf("the server is instance %q, not %q", a.InstanceID, id.InstanceID)
	}
	if a.PublicKey != id.PublicKey {
		return errors.New("the server has another instance key")
	}
	sig, err := decode(a.Signature)
	if err != nil || !ed25519.Verify(pub, ChallengeMessage(id.InstanceID, challenge), sig) {
		return ErrBadSignature
	}
	return nil
}

// EncodePublicKey writes a public key as base64url without padding.
func EncodePublicKey(pub ed25519.PublicKey) string { return encode(pub) }

// DecodePublicKey reads a public key written by EncodePublicKey.
func DecodePublicKey(s string) (ed25519.PublicKey, error) {
	raw, err := decode(s)
	if err != nil || len(raw) != ed25519.PublicKeySize {
		return nil, errors.New("not an Ed25519 public key")
	}
	return ed25519.PublicKey(raw), nil
}

// NewChallenge returns ChallengeSize random bytes, encoded.
func NewChallenge(random func([]byte) (int, error)) (string, error) {
	b := make([]byte, ChallengeSize)
	if _, err := random(b); err != nil {
		return "", err
	}
	return encode(b), nil
}

// CheckChallenge reports whether s is a well-formed challenge.
func CheckChallenge(s string) bool {
	raw, err := decode(s)
	return err == nil && len(raw) == ChallengeSize
}

// ErrOtherInstance means a server is not the instance asked for, or can't
// prove it holds its key.
var ErrOtherInstance = errors.New("that server is not this instance")

// maxChallengeAnswer bounds the answer to a challenge.
const maxChallengeAnswer = 64 << 10

// CheckIdentity asks the server at master (a URL without a trailing slash)
// to sign a random challenge, and checks that it is the instance id names,
// with its key. An unreachable server or an unexpected answer is an error;
// another instance is ErrOtherInstance.
func CheckIdentity(ctx context.Context, client *http.Client, master string, id Identity) error {
	challenge, err := NewChallenge(rand.Read)
	if err != nil {
		return err
	}
	body, err := json.Marshal(Challenge{Challenge: challenge})
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, master+ChallengePath, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	res, err := client.Do(req)
	if err != nil {
		return err
	}
	defer func() {
		_, _ = io.Copy(io.Discard, io.LimitReader(res.Body, maxChallengeAnswer))
		_ = res.Body.Close()
	}()
	if res.StatusCode != http.StatusOK {
		return fmt.Errorf("%s answered %d", master+ChallengePath, res.StatusCode)
	}
	var a ChallengeAnswer
	if err := json.NewDecoder(io.LimitReader(res.Body, maxChallengeAnswer)).Decode(&a); err != nil {
		return fmt.Errorf("read the answer of %s: %w", master, err)
	}
	if err := VerifyChallenge(id, challenge, a); err != nil {
		return fmt.Errorf("%w: %w", ErrOtherInstance, err)
	}
	return nil
}

func encode(b []byte) string { return base64.RawURLEncoding.EncodeToString(b) }

func decode(s string) ([]byte, error) { return base64.RawURLEncoding.DecodeString(s) }
