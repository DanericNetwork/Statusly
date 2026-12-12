package agentapi

import (
	"crypto/ed25519"
	"crypto/rand"
	"errors"
	"testing"
	"time"
)

func TestSignatures(t *testing.T) {
	_, key, _ := ed25519.GenerateKey(rand.Reader)
	_, other, _ := ed25519.GenerateKey(rand.Reader)
	id := Identity{InstanceID: "instance-1", PublicKey: EncodePublicKey(key.Public().(ed25519.PublicKey))}

	m := SignMoved(key, MovedTo{InstanceID: id.InstanceID, URL: "https://new.example.com", IssuedAt: time.Now()})
	if err := VerifyMoved(id, m); err != nil {
		t.Errorf("a good move: %v", err)
	}
	for name, bad := range map[string]MovedTo{
		"other key":      SignMoved(other, MovedTo{InstanceID: id.InstanceID, URL: m.URL, IssuedAt: m.IssuedAt}),
		"changed URL":    {InstanceID: m.InstanceID, URL: "https://evil.example.com", IssuedAt: m.IssuedAt, Signature: m.Signature},
		"changed time":   {InstanceID: m.InstanceID, URL: m.URL, IssuedAt: m.IssuedAt.Add(time.Second), Signature: m.Signature},
		"other instance": SignMoved(key, MovedTo{InstanceID: "instance-2", URL: m.URL, IssuedAt: m.IssuedAt}),
		"no signature":   {InstanceID: m.InstanceID, URL: m.URL, IssuedAt: m.IssuedAt},
	} {
		if err := VerifyMoved(id, bad); err == nil {
			t.Errorf("%s: verified", name)
		}
	}

	challenge, err := NewChallenge(rand.Read)
	if err != nil || !CheckChallenge(challenge) {
		t.Fatalf("challenge %q: %v", challenge, err)
	}
	a := SignChallenge(key, id.InstanceID, challenge)
	if err := VerifyChallenge(id, challenge, a); err != nil {
		t.Errorf("a good answer: %v", err)
	}
	if err := VerifyChallenge(id, challenge, SignChallenge(other, id.InstanceID, challenge)); err == nil {
		t.Error("an answer with another key verified")
	}
	again, _ := NewChallenge(rand.Read)
	if err := VerifyChallenge(id, again, a); !errors.Is(err, ErrBadSignature) {
		t.Errorf("an answer to another challenge = %v, want ErrBadSignature", err)
	}
	// A signed challenge can never pass as a move: the messages differ in
	// their purpose.
	forged := MovedTo{InstanceID: id.InstanceID, URL: "x", Signature: a.Signature}
	if err := VerifyMoved(id, forged); err == nil {
		t.Error("a challenge signature passed as a move")
	}
}
