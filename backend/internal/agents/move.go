package agents

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/DanericNetwork/statusly/backend/internal/agentapi"
	"github.com/DanericNetwork/statusly/backend/internal/store"
)

// reconnectWindow is how long after a restore the agents page shows which
// agents reconnected.
const reconnectWindow = 30 * 24 * time.Hour

// IdentitySource is the instance identity (internal/identity).
type IdentitySource interface {
	// Identity is the instance id and public key, which agents keep.
	Identity(ctx context.Context) (agentapi.Identity, error)
	// SignMoved signs the message that tells agents the instance moved.
	SignMoved(ctx context.Context, url string, now time.Time) (agentapi.MovedTo, error)
}

// identity is the instance identity, or nil when there is no source or no
// key yet. Agents enrolled without it fetch it later.
func (s *Service) identity(ctx context.Context) *agentapi.Identity {
	if s.ident == nil {
		return nil
	}
	id, err := s.ident.Identity(ctx)
	if err != nil {
		s.log.WarnContext(ctx, "can't read the instance identity", "error", err)
		return nil
	}
	return &id
}

// serveIdentity answers GET /api/agent/v1/identity: agents enrolled before
// the instance key existed fetch it over their own authenticated
// connection.
func (s *Service) serveIdentity(w http.ResponseWriter, r *http.Request, _ agentapi.Agent) {
	id := s.identity(r.Context())
	if id == nil {
		writeError(w, http.StatusServiceUnavailable, apiError{Error: "This server has no instance key yet.", Code: "no_identity"})
		return
	}
	writeJSON(w, http.StatusOK, id)
}

// ServeMoved answers an agent's call on a master that moved to url: 503
// with code "moved" and a MovedTo signed with the instance key. An agent
// that knows it checks the signature and follows; an older one keeps its
// results and tries again, as during the move. It records that the agent
// was told, for the agents page; an unknown credential gets 401.
func (s *Service) ServeMoved(w http.ResponseWriter, r *http.Request, url string) {
	w.Header().Set("Cache-Control", "no-store")
	credential, ok := bearer(r)
	if !ok {
		writeUnauthorized(w, "Send the agent credential as a bearer token.")
		return
	}
	ctx := r.Context()
	now := s.now()
	row, err := s.q.MarkAgentToldMoved(ctx, store.MarkAgentToldMovedParams{Now: &now, CredentialHash: secretHash(credential)})
	if errors.Is(err, pgx.ErrNoRows) {
		writeUnauthorized(w, "This agent credential is unknown or revoked.")
		return
	}
	if err != nil {
		s.internalError(w, r, fmt.Errorf("mark the agent told: %w", err))
		return
	}
	if row.Builtin {
		// It runs on this server, which the move leaves behind; the new
		// server has a built-in agent of its own. It keeps its results, as
		// before the new URL was announced.
		w.Header().Set("Retry-After", "60")
		writeError(w, http.StatusServiceUnavailable, apiError{
			Error: "This server is moving to a new one. The built-in agent stays here.",
			Code:  "moving",
		})
		return
	}
	if s.ident == nil {
		s.internalError(w, r, errors.New("no instance identity to sign the move with"))
		return
	}
	moved, err := s.ident.SignMoved(ctx, url, now)
	if err != nil {
		s.internalError(w, r, fmt.Errorf("sign the move: %w", err))
		return
	}
	if row.First {
		s.log.InfoContext(ctx, "agent told where the master moved", "agent_id", row.ID, "name", row.Name, "url", url)
	}
	w.Header().Set("Retry-After", "60")
	writeJSON(w, http.StatusServiceUnavailable, agentapi.Moved{
		Error:   "This master moved to " + url + ". Follow it there.",
		Code:    agentapi.MovedCode,
		MovedTo: moved,
	})
}

// restoredAt is when an export was restored on this server, if that was
// within reconnectWindow.
func (s *Service) restoredAt(ctx context.Context) (*time.Time, error) {
	var at *time.Time
	if err := s.pool.QueryRow(ctx, `SELECT restored_at FROM instance`).Scan(&at); err != nil {
		return nil, fmt.Errorf("read when this server was restored: %w", err)
	}
	if at == nil || s.now().Sub(*at) > reconnectWindow {
		return nil, nil
	}
	return at, nil
}

// reconnected says whether an agent called this server since it was
// restored, or nil when it wasn't restored lately.
func reconnected(row store.Agent, restored *time.Time) *bool {
	if restored == nil || row.CredentialHash == nil {
		return nil
	}
	ok := row.LastSeenAt != nil && !row.LastSeenAt.Before(*restored)
	return &ok
}
