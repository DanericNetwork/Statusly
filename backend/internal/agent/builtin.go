package agent

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// The built-in agent runs next to the master, from the master's own compose
// file, so the master's server can be monitored without installing an
// agent on it. Its state directory is a volume that the master mounts too.
// The master puts an enrollment token there whenever the agent isn't
// enrolled as its built-in agent, and reads the credential back to see
// that it is. RunBuiltin enrolls with that token and runs, and waits for a
// new token when the master refuses its credential: after an admin revoked
// it, or after a restore on another server.

// BuiltinTokenFile is the file in the state directory where the master
// leaves the built-in agent's enrollment token.
const BuiltinTokenFile = "enroll-token" //nolint:gosec // a file name, not a token

// builtinWait is how often a built-in agent that isn't enrolled looks for a
// token; a variable so tests can shorten it.
var builtinWait = 5 * time.Second

// BuiltinCredential returns the agent id and the credential enrolled in dir,
// ok false when there is none or it can't be read.
func BuiltinCredential(dir string) (id int64, credential string, ok bool, err error) {
	c, err := loadCredential(dir)
	if errors.Is(err, errNotEnrolled) {
		return 0, "", false, nil
	}
	if err != nil {
		return 0, "", false, err
	}
	return c.AgentID, c.Credential, true, nil
}

// OfferBuiltinToken leaves an enrollment token in dir for the built-in agent.
func OfferBuiltinToken(dir, token string) error {
	return writeFile(filepath.Join(dir, BuiltinTokenFile), []byte(token+"\n"))
}

// BuiltinToken returns the token waiting in dir, "" when there is none.
func BuiltinToken(dir string) string {
	raw, err := os.ReadFile(filepath.Join(dir, BuiltinTokenFile)) //nolint:gosec // the agent's own state directory
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(raw))
}

// RemoveBuiltinToken removes the token waiting in dir, if any.
func RemoveBuiltinToken(dir string) error {
	err := os.Remove(filepath.Join(dir, BuiltinTokenFile))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return err
}

// RunBuiltin runs the built-in agent until ctx ends. master is the master's
// URL on this host. Without a credential, or once the master refuses it, it
// waits for the master's token and enrolls with it, then runs again.
func RunBuiltin(ctx context.Context, opts Options, master string) error {
	if opts.Logger == nil {
		return errors.New("agent: RunBuiltin needs a logger")
	}
	log := opts.Logger.With("builtin", true)
	opts.Logger = log
	for {
		err := Run(ctx, opts)
		if ctx.Err() != nil {
			return nil
		}
		if !errors.Is(err, errNotEnrolled) && !errors.Is(err, errUnauthorized) {
			return err
		}
		log.Info("waiting for the master to enroll this built-in agent")
		if err := enrollBuiltin(ctx, opts, master); err != nil {
			return nil //nolint:nilerr // only ctx ends the wait
		}
	}
}

// enrollBuiltin waits for a token in the state directory and enrolls with
// it. It keeps the heartbeat going meanwhile, so the container stays
// healthy while the master hasn't offered a token yet, for instance after
// an admin revoked the built-in agent. It returns only once enrolled or
// when ctx ends.
func enrollBuiltin(ctx context.Context, opts Options, master string) error {
	tick := time.NewTicker(builtinWait)
	defer tick.Stop()
	failed := ""
	for {
		if err := writeHeartbeat(opts.StateDir, time.Now()); err != nil {
			opts.Logger.Error("writing the heartbeat failed", "error", err)
		}
		if token := BuiltinToken(opts.StateDir); token != "" {
			a, err := Enroll(ctx, EnrollOptions{
				StateDir: opts.StateDir, Master: master, Token: token, Version: opts.Version,
				Logger: opts.Logger, HTTPClient: opts.HTTPClient, Local: true, Hostname: opts.HostHostname,
			})
			if err == nil {
				if err := RemoveBuiltinToken(opts.StateDir); err != nil {
					opts.Logger.Warn("removing the used enrollment token failed", "error", err)
				}
				opts.Logger.Info("enrolled as the built-in agent", "agent_id", a.ID, "name", a.Name)
				return nil
			}
			// Said once per token: the master may not be up yet.
			if token != failed {
				opts.Logger.Warn("enrolling the built-in agent failed; trying again", "error", err)
				failed = token
			}
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-tick.C:
		}
	}
}
