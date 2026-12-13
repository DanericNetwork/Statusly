package agent

import (
	"context"
	"errors"
	"log/slog"
)

// TokenEnv holds an enrollment token for "statusly agent run", for places
// where running "enroll" first is awkward, such as a Kubernetes pod.
const TokenEnv = "STATUSLY_AGENT_TOKEN" //nolint:gosec // the variable's name, not a token

// RunWithToken runs the agent until ctx ends, as Run does, enrolling with
// token first when it has to: without a credential, or once the master
// refuses the one it has. The token works once, so it stays set across
// restarts and is only used when there is nothing else; a new token after a
// revoke enrolls the agent again. master is the master's URL to enroll
// with.
func RunWithToken(ctx context.Context, opts Options, master, token string) error {
	log := opts.Logger
	if log == nil {
		log = slog.Default()
	}
	used := false
	for {
		err := Run(ctx, opts)
		if ctx.Err() != nil || used || (!errors.Is(err, errNotEnrolled) && !errors.Is(err, errUnauthorized)) {
			return err
		}
		used = true
		a, enrollErr := Enroll(ctx, EnrollOptions{
			StateDir: opts.StateDir, Master: master, Token: token, Version: opts.Version,
			Logger: opts.Logger, HTTPClient: opts.HTTPClient,
		})
		if enrollErr != nil {
			// Both say why: the refused credential and the used token.
			return errors.Join(err, enrollErr)
		}
		log.Info("enrolled", "agent_id", a.ID, "name", a.Name)
	}
}
