package agent

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/DanericNetwork/statusly/backend/internal/agentapi"
)

// credential is what enrolling stores in the state directory, mode 0600:
// the master and the credential to call it with. Anyone who can read it
// can act as this agent, so only the agent's own user may.
type credential struct {
	// Master is the master's URL, without a trailing slash.
	Master     string    `json:"master"`
	AgentID    int64     `json:"agent_id"`
	AgentName  string    `json:"agent_name"`
	Credential string    `json:"credential"`
	EnrolledAt time.Time `json:"enrolled_at"`
	// InstanceID and PublicKey are the instance identity
	// (agentapi.Identity): the agent follows a move only when it is signed
	// with this key. Empty for an agent enrolled before the key existed,
	// until it fetches them from the master.
	InstanceID string `json:"instance_id,omitempty"`
	PublicKey  string `json:"public_key,omitempty"`
	// FollowedFrom is the master's URL before the agent last followed it to
	// Master, and FollowedAt when.
	FollowedFrom string     `json:"followed_from,omitempty"`
	FollowedAt   *time.Time `json:"followed_at,omitempty"`
}

// identity is the instance identity kept, ok false when there is none.
func (c credential) identity() (agentapi.Identity, bool) {
	if c.InstanceID == "" || c.PublicKey == "" {
		return agentapi.Identity{}, false
	}
	return agentapi.Identity{InstanceID: c.InstanceID, PublicKey: c.PublicKey}, true
}

// errNotEnrolled means the state directory holds no credential.
var errNotEnrolled = errors.New(`this agent isn't enrolled: run "statusly agent enroll --master <url> --token <token>" first`)

func loadCredential(dir string) (credential, error) {
	path := filepath.Join(dir, credentialFile)
	raw, err := os.ReadFile(path) //nolint:gosec // the agent's own state directory
	if errors.Is(err, os.ErrNotExist) {
		return credential{}, errNotEnrolled
	}
	if err != nil {
		return credential{}, err
	}
	var c credential
	if err := json.Unmarshal(raw, &c); err != nil {
		return credential{}, fmt.Errorf("read %s: %w", path, err)
	}
	if c.Master == "" || c.Credential == "" {
		return credential{}, fmt.Errorf("%s has no master or credential: enroll again", path)
	}
	return c, nil
}

func saveCredential(dir string, c credential) error {
	raw, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return err
	}
	return writeFile(filepath.Join(dir, credentialFile), append(raw, '\n'))
}

// prepareStateDir creates the state directory (mode 0700) if needed and
// checks that a file can be written in it, before a one-time token is used
// up on a credential that couldn't be kept.
func prepareStateDir(dir string) error {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("create the state directory: %w", err)
	}
	probe, err := os.CreateTemp(dir, ".probe-*")
	if err != nil {
		return fmt.Errorf("the state directory %s isn't writable: %w", dir, err)
	}
	_ = probe.Close()
	return os.Remove(probe.Name())
}
