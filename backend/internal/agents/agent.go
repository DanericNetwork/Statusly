package agents

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/netip"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/DanericNetwork/statusly/backend/internal/agentapi"
	"github.com/DanericNetwork/statusly/backend/internal/clientip"
	"github.com/DanericNetwork/statusly/backend/internal/store"
)

// maxBearer bounds the token in an Authorization header. A token from
// newSecret is 26 characters.
const maxBearer = 256

// Routes returns the /api/agent/v1 routes that agents call. They take the
// enrollment token or the credential in "Authorization: Bearer", never a
// cookie, so they need no CSRF token.
func (s *Service) Routes() map[string]http.Handler {
	return map[string]http.Handler{
		"POST " + agentapi.EnrollPath: http.HandlerFunc(s.serveEnroll),
		"GET " + agentapi.MePath: s.RequireAgent(func(w http.ResponseWriter, _ *http.Request, a agentapi.Agent) {
			writeJSON(w, http.StatusOK, agentapi.Me{Agent: a})
		}),
		"GET " + agentapi.ConfigPath:           s.RequireAgent(s.serveConfig),
		"POST " + agentapi.ResultsPath:         s.RequireAgent(s.serveResults),
		"PUT " + agentapi.ContainersPath:       s.RequireAgent(s.serveContainers),
		"GET " + agentapi.IdentityPath:         s.RequireAgent(s.serveIdentity),
		"GET " + agentapi.TestsPath:            s.RequireAgent(s.serveTests),
		"POST " + agentapi.TestsPath + "/{id}": s.RequireAgent(s.serveTestResult),
	}
}

// serveEnroll trades the enrollment token in the Authorization header for
// a credential. The body is the agent's agentapi.Report. An unknown, used
// or expired token gets 401; more than a few tries a minute from one IP
// get 429.
func (s *Service) serveEnroll(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	ip, hasIP := clientip.From(r)
	if hasIP {
		if allowed, wait := s.enrollByIP.Allow(ip.String()); !allowed {
			writeThrottled(w, wait)
			return
		}
	}
	token, ok := bearer(r)
	if !ok {
		writeUnauthorized(w, "Send the enrollment token as a bearer token.")
		return
	}
	var rep agentapi.Report
	if !readJSON(w, r, &rep) {
		return
	}
	var addr *netip.Addr
	if hasIP {
		addr = &ip
	}
	agent, credential, err := s.enroll(r.Context(), token, rep, addr)
	if errors.Is(err, errBadToken) {
		writeUnauthorized(w, "This enrollment token is unknown, used or expired. Ask an admin for a new one.")
		return
	}
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	s.log.InfoContext(r.Context(), "agent enrolled", "agent_id", agent.ID, "name", agent.Name, "version", reported(rep.Version))
	writeJSON(w, http.StatusOK, agentapi.Enrolled{Agent: agent, Credential: credential, Identity: s.identity(r.Context())})
}

// RequireAgent calls h with the agent whose credential is in the
// Authorization header, or answers 401. Each call records when and from
// where the agent was last seen, which brings an offline agent back
// online, and the version in its User-Agent (agentapi.UserAgent), so an
// upgraded agent shows its new version. A revoked agent's row is gone, so
// its next call gets 401.
func (s *Service) RequireAgent(h func(http.ResponseWriter, *http.Request, agentapi.Agent)) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		credential, ok := bearer(r)
		if !ok {
			writeUnauthorized(w, "Send the agent credential as a bearer token.")
			return
		}
		agent, err := s.authenticate(r.Context(), credential, r)
		if errors.Is(err, errNotFound) {
			writeUnauthorized(w, "This agent credential is unknown or revoked.")
			return
		}
		if err != nil {
			s.internalError(w, r, err)
			return
		}
		h(w, r, agent)
	})
}

func (s *Service) authenticate(ctx context.Context, credential string, r *http.Request) (agentapi.Agent, error) {
	var ip *netip.Addr
	if addr, ok := clientip.From(r); ok {
		ip = &addr
	}
	var version *string
	if v, ok := agentapi.VersionFrom(r.UserAgent()); ok {
		v = reported(v)
		version = &v
	}
	var agent agentapi.Agent
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.q.WithTx(tx)
		now := s.now()
		row, err := q.TouchAgentByCredential(ctx, store.TouchAgentByCredentialParams{
			Now: now, LastIp: ip, Version: version, CredentialHash: secretHash(credential),
		})
		if errors.Is(err, pgx.ErrNoRows) {
			return errNotFound
		}
		if err != nil {
			return fmt.Errorf("find agent: %w", err)
		}
		agent = agentapi.Agent{ID: row.ID, Name: row.Name}
		return s.changed(ctx, q, agent, row.PreviousStatus, StatusOnline, now, spell{since: row.PreviousOfflineSince, hostProbe: row.PreviousHostProbe})
	})
	return agent, err
}

// bearer returns the token of an "Authorization: Bearer <token>" header.
func bearer(r *http.Request) (string, bool) {
	scheme, token, ok := strings.Cut(r.Header.Get("Authorization"), " ")
	token = strings.TrimSpace(token)
	if !ok || !strings.EqualFold(scheme, "Bearer") || token == "" || len(token) > maxBearer {
		return "", false
	}
	return token, true
}

func writeUnauthorized(w http.ResponseWriter, msg string) {
	w.Header().Set("WWW-Authenticate", `Bearer realm="statusly-agent"`)
	writeError(w, http.StatusUnauthorized, apiError{Error: msg, Code: "unauthenticated"})
}

// writeThrottled answers 429 with Retry-After in whole seconds, rounded up.
func writeThrottled(w http.ResponseWriter, wait time.Duration) {
	secs := int64((wait + time.Second - 1) / time.Second)
	w.Header().Set("Retry-After", strconv.FormatInt(max(secs, 1), 10))
	writeError(w, http.StatusTooManyRequests, apiError{Error: "Too many tries. Wait and try again.", Code: "too_many_requests"})
}
