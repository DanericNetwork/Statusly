package agent

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"time"

	"github.com/DanericNetwork/statusly/backend/internal/agentapi"
)

// Following the master to a new address. After a move the old master
// answers every call with a MovedTo signed by the instance key. The agent
// follows only when the signature matches the key it kept at enrollment,
// and only to a server that proves it holds that key (a signed random
// challenge) and takes this agent's credential. The new URL then goes in
// the credential file, so it outlasts a restart.

// identityRetry is how long the agent waits before it asks again for an
// identity the master didn't give, such as a master older than the key.
const identityRetry = time.Hour

// MasterURLEnv names the environment variable with the master's URL, as
// the agent was set up with. A URL in the state directory wins over it,
// since the agent may have followed the master to a new address.
const MasterURLEnv = "STATUSLY_MASTER_URL"

// fetchIdentity asks the master for the instance identity when the agent
// has none yet: agents enrolled before the key existed get it over their
// own authenticated connection. It runs on the poller.
func (r *runner) fetchIdentity(ctx context.Context) {
	if _, ok := r.identity(); ok || time.Now().Before(r.identityAt) {
		return
	}
	r.identityAt = time.Now().Add(identityRetry)
	id, err := r.client.identity(ctx)
	if err == nil {
		_, err = agentapi.DecodePublicKey(id.PublicKey)
	}
	if err == nil && id.InstanceID == "" {
		err = errors.New("no instance id")
	}
	if err != nil {
		r.log.Warn("can't get the instance key from the master yet; this agent can't follow a move until it has it", "error", err)
		return
	}
	err = r.updateCredential(func(c *credential) {
		c.InstanceID, c.PublicKey = id.InstanceID, id.PublicKey
	})
	if err != nil {
		r.log.Error("keeping the instance key failed", "error", err)
		return
	}
	r.ident = &id
	r.log.Info("got the instance key from the master", "instance_id", id.InstanceID)
}

// identity is the instance identity the agent kept.
func (r *runner) identity() (agentapi.Identity, bool) {
	if r.ident == nil {
		return agentapi.Identity{}, false
	}
	return *r.ident, true
}

// follow checks a MovedTo and, when it holds, points the agent at the new
// master. It reports whether the agent now calls the new master. It runs
// on the poller.
func (r *runner) follow(ctx context.Context, m agentapi.MovedTo) bool {
	id, ok := r.identity()
	if !ok {
		if !r.warnedNoIdentity {
			r.warnedNoIdentity = true
			r.log.Warn("the master moved, but this agent has no instance key to check that with, so it stays; "+
				"point it at the new master with: statusly agent set-master <url>", "url", m.URL)
		}
		return false
	}
	if err := agentapi.VerifyMoved(id, m); err != nil {
		r.log.Warn("ignored a moved_to that isn't signed with the instance key", "url", m.URL, "error", err)
		return false
	}
	to, err := masterURL(m.URL)
	from := r.client.base()
	if err != nil || to == from {
		r.log.Warn("ignored a moved_to with a URL the agent can't use", "url", m.URL)
		return false
	}
	if err := verifyMaster(ctx, r.client, id, r.cred.AgentID, to); err != nil {
		r.log.Warn("the master moved, but the new one can't be used yet; trying again", "url", to, "error", err)
		return false
	}
	now := time.Now().UTC()
	err = r.updateCredential(func(c *credential) {
		c.FollowedFrom, c.Master, c.FollowedAt = c.Master, to, &now
	})
	if err != nil {
		// Following without keeping the URL would lose it at the next
		// restart, with the old master maybe gone by then.
		r.log.Error("keeping the new master URL failed; staying with the old master", "url", to, "error", err)
		return false
	}
	r.client.follow(to)
	if insecure(to) {
		r.log.Warn("the new master URL is plain http: the credential and monitor secrets travel unencrypted", "master", to)
	}
	r.log.Warn("followed the master to its new address", "from", from, "to", to)
	warnMasterEnv(r.log, r.masterEnv, to)
	return true
}

// updateCredential changes the credential file, read again first so a
// change made by "statusly agent set-master" meanwhile isn't undone.
func (r *runner) updateCredential(change func(*credential)) error {
	c, err := loadCredential(r.dir)
	if err != nil {
		return err
	}
	change(&c)
	return saveCredential(r.dir, c)
}

// verifyMaster checks that the server at to is the instance id names,
// with its key, and takes this agent's credential.
func verifyMaster(ctx context.Context, c *client, id agentapi.Identity, agentID int64, to string) error {
	ctx, cancel := context.WithTimeout(ctx, 2*callTimeout)
	defer cancel()
	if err := agentapi.CheckIdentity(ctx, c.http, to, id); err != nil {
		return err
	}
	me, err := c.me(ctx, to)
	if errors.Is(err, errUnauthorized) {
		return errors.New("the new master doesn't know this agent's credential")
	}
	if err != nil {
		return err
	}
	if me.ID != agentID {
		return fmt.Errorf("the new master knows this credential as agent %d, not %d", me.ID, agentID)
	}
	return nil
}

// warnMasterEnv warns when STATUSLY_MASTER_URL names another master than
// the one in the state directory, which wins.
func warnMasterEnv(log *slog.Logger, env, master string) {
	if env == "" {
		return
	}
	if u, err := masterURL(env); err == nil && u == master {
		return
	}
	log.Warn(MasterURLEnv+" is ignored: the agent uses the master URL in its state directory, which it may have followed after a move; update or remove "+MasterURLEnv,
		"env", env, "master", master)
}

// SetMasterOptions configures SetMaster.
type SetMasterOptions struct {
	StateDir string
	// Master is the new master's URL.
	Master  string
	Version string
	Logger  *slog.Logger
	// HTTPClient makes the calls; nil means a default client.
	HTTPClient *http.Client
}

// SetMaster points an enrolled agent at a new master by hand, for when the
// old master is gone before the agent followed it. The new master must
// prove it is the same instance, with the key the agent kept, and take the
// agent's credential. A running agent picks it up when it restarts.
func SetMaster(ctx context.Context, opts SetMasterOptions) error {
	log := opts.Logger
	if log == nil {
		log = slog.Default()
	}
	to, err := masterURL(opts.Master)
	if err != nil {
		return err
	}
	cred, err := loadCredential(opts.StateDir)
	if err != nil {
		return err
	}
	c := &client{http: opts.HTTPClient, master: cred.Master, bearer: cred.Credential, userAgent: agentapi.UserAgent(opts.Version)}
	if c.http == nil {
		c.http = newHTTPClient()
	}
	id, ok := cred.identity()
	if !ok {
		// An agent enrolled before the key existed: the old master may
		// still be there to ask.
		id, err = c.identity(ctx)
		if err == nil {
			_, err = agentapi.DecodePublicKey(id.PublicKey)
		}
		if err != nil || id.InstanceID == "" {
			return errors.New("this agent has no instance key to check the new master with, and the old master can't give it; enroll again")
		}
		cred.InstanceID, cred.PublicKey = id.InstanceID, id.PublicKey
	}
	if err := verifyMaster(ctx, c, id, cred.AgentID, to); err != nil {
		return fmt.Errorf("check %s: %w", to, err)
	}
	if insecure(to) {
		log.Warn("the master URL is plain http: the credential and monitor secrets travel unencrypted", "master", to)
	}
	if to != cred.Master {
		now := time.Now().UTC()
		cred.FollowedFrom, cred.Master, cred.FollowedAt = cred.Master, to, &now
	}
	return saveCredential(opts.StateDir, cred)
}
