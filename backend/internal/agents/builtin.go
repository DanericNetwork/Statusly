package agents

import (
	"context"
	"crypto/subtle"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/DanericNetwork/statusly/backend/internal/agent"
	"github.com/DanericNetwork/statusly/backend/internal/store"
)

// The built-in agent runs next to the master, from the master's own compose
// file, so the master's server can be monitored without installing an
// agent on it. The master makes it and keeps it enrolled: the agent's
// state directory is a volume the master mounts too (Builtin.Dir), and
// whenever the credential there isn't this agent's, the master leaves an
// enrollment token next to it, which the agent enrolls with
// (agent.RunBuiltin). That also covers a restore on a new server: its
// volume is empty, so the agent there enrolls in place of the old one.
//
// After that it is an agent like any other, except that the master hands
// out its tokens, local alerts are off (it goes down with the master), and
// it isn't told to follow a move (it belongs to the server, not the
// instance). Revoking it sticks: the master doesn't make it again until an
// admin adds it back.

// BuiltinName is the built-in agent's name, unless an agent has it already.
// The master's own location is "This server" in the UI.
const BuiltinName = "Master server"

// builtinEvery is how often the master checks on the built-in agent.
const builtinEvery = 10 * time.Second

// Builtin configures the built-in agent.
type Builtin struct {
	// Dir is the built-in agent's state directory, mounted here too. Empty
	// means this master has no built-in agent.
	Dir string
	// Paused says when to leave the agent alone, such as in move mode,
	// when the database takes no writes. Nil never pauses.
	Paused func() bool
}

// errBuiltin means an admin asked for something the master does itself for
// the built-in agent, or that it can't do.
type errBuiltin struct{ msg string }

func (e *errBuiltin) Error() string { return "agents: " + e.msg }

// RunBuiltin keeps the built-in agent made and enrolled until ctx ends. It
// does nothing without Builtin.Dir.
func (s *Service) RunBuiltin(ctx context.Context) {
	if s.builtin.Dir == "" {
		return
	}
	tick := time.NewTicker(builtinEvery)
	defer tick.Stop()
	for {
		if s.builtin.Paused == nil || !s.builtin.Paused() {
			if err := s.ensureBuiltin(ctx); err != nil && ctx.Err() == nil {
				s.log.ErrorContext(ctx, "keeping the built-in agent enrolled failed", "error", err)
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
	}
}

// ensureBuiltin makes the built-in agent unless an admin removed it, and
// leaves a token for it in its directory when the credential there isn't
// the agent's and no valid token waits already. The token is written once
// the transaction committed; one that never gets written is replaced on the
// next round, since none waits.
func (s *Service) ensureBuiltin(ctx context.Context) error {
	dir := s.builtin.Dir
	var offer string
	settled := false
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.q.WithTx(tx)
		// One round at a time, also with an admin adding the agent back.
		if err := q.LockBuiltinAgent(ctx); err != nil {
			return fmt.Errorf("lock: %w", err)
		}
		// Not before setup: a restore in the setup wizard runs only on a
		// server without data, and the agent is data. A restored agent is
		// enrolled again here afterwards, since its credential is the old
		// server's. The master refuses enrollment before setup anyway.
		finished, err := q.SetupFinished(ctx)
		if err != nil {
			return fmt.Errorf("read whether setup is finished: %w", err)
		}
		if !finished {
			return nil
		}
		removed, err := q.BuiltinAgentRemoved(ctx)
		if err != nil {
			return fmt.Errorf("read whether it was removed: %w", err)
		}
		if removed {
			settled = true
			return nil
		}
		now := s.now()
		row, err := q.GetBuiltinAgentForUpdate(ctx)
		if errors.Is(err, pgx.ErrNoRows) {
			name, err := builtinName(ctx, q)
			if err != nil {
				return err
			}
			token, hash := newSecret()
			row, err = q.CreateBuiltinAgent(ctx, store.CreateBuiltinAgentParams{
				Name: name, TokenHash: hash, ExpiresAt: now.Add(EnrollmentTTL), Now: now,
			})
			if err != nil {
				return fmt.Errorf("create: %w", err)
			}
			s.log.InfoContext(ctx, "made the built-in agent", "agent_id", row.ID, "name", row.Name)
			offer = token
			return nil
		}
		if err != nil {
			return fmt.Errorf("read: %w", err)
		}
		if s.enrolledHere(ctx, row) {
			settled = true
			return nil
		}
		if waiting := agent.BuiltinToken(dir); waiting != "" && row.EnrollmentTokenHash != nil &&
			subtle.ConstantTimeCompare(secretHash(waiting), row.EnrollmentTokenHash) == 1 &&
			row.EnrollmentExpiresAt != nil && row.EnrollmentExpiresAt.After(now) {
			return nil
		}
		token, hash := newSecret()
		if _, err := q.SetAgentEnrollmentToken(ctx, store.SetAgentEnrollmentTokenParams{
			ID: row.ID, TokenHash: hash, ExpiresAt: now.Add(EnrollmentTTL), Now: now,
		}); err != nil {
			return fmt.Errorf("set a token: %w", err)
		}
		offer = token
		return nil
	})
	switch {
	case err != nil:
		return err
	case offer != "":
		if err := agent.OfferBuiltinToken(dir, offer); err != nil {
			return fmt.Errorf("leave the enrollment token in %s: %w", dir, err)
		}
	case settled:
		// A used or unwanted token is of no use to anyone.
		if err := agent.RemoveBuiltinToken(dir); err != nil {
			return fmt.Errorf("remove the enrollment token from %s: %w", dir, err)
		}
	}
	return nil
}

// enrolledHere reports whether the credential in the built-in agent's
// directory is row's.
func (s *Service) enrolledHere(ctx context.Context, row store.Agent) bool {
	id, credential, ok, err := agent.BuiltinCredential(s.builtin.Dir)
	if err != nil {
		s.log.WarnContext(ctx, "reading the built-in agent's credential failed", "error", err)
		return false
	}
	return ok && id == row.ID && row.CredentialHash != nil &&
		subtle.ConstantTimeCompare(secretHash(credential), row.CredentialHash) == 1
}

// builtinName is BuiltinName, or BuiltinName with a number when another
// agent has that name already.
func builtinName(ctx context.Context, q *store.Queries) (string, error) {
	rows, err := q.ListAgents(ctx)
	if err != nil {
		return "", fmt.Errorf("list agents: %w", err)
	}
	taken := make(map[string]bool, len(rows))
	for _, r := range rows {
		taken[strings.ToLower(r.Name)] = true
	}
	name := BuiltinName
	for n := 2; taken[strings.ToLower(name)]; n++ {
		name = BuiltinName + " " + strconv.Itoa(n)
	}
	return name, nil
}

// BuiltinState is what the agents page shows about the built-in agent:
// whether this master has one, and whether an admin removed it.
type BuiltinState struct {
	Available bool `json:"available"`
	Removed   bool `json:"removed"`
}

func (s *Service) builtinState(ctx context.Context) (BuiltinState, error) {
	if s.builtin.Dir == "" {
		return BuiltinState{}, nil
	}
	removed, err := s.q.BuiltinAgentRemoved(ctx)
	if err != nil {
		return BuiltinState{}, fmt.Errorf("read whether the built-in agent was removed: %w", err)
	}
	return BuiltinState{Available: true, Removed: removed}, nil
}

// serveRestoreBuiltin adds the built-in agent back after an admin removed
// it, and answers with it.
func (s *Service) serveRestoreBuiltin(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	if s.builtin.Dir == "" {
		writeError(w, http.StatusNotFound, apiError{Error: "This server has no built-in agent: its compose file doesn't run one."})
		return
	}
	if err := s.q.ClearBuiltinAgentRemoved(ctx); err != nil {
		s.internalError(w, r, fmt.Errorf("clear the removal of the built-in agent: %w", err))
		return
	}
	if err := s.ensureBuiltin(ctx); err != nil {
		s.internalError(w, r, fmt.Errorf("make the built-in agent: %w", err))
		return
	}
	row, err := s.q.GetBuiltinAgent(ctx)
	if err != nil {
		s.internalError(w, r, fmt.Errorf("read the built-in agent: %w", err))
		return
	}
	s.writeAgentStatus(w, r, row, http.StatusCreated)
}
