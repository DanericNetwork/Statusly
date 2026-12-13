package display

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/DanericNetwork/statusly/backend/internal/store"
)

// Display tokens open a display whose access is "token": the screen loads
// /display/t/{token}. A token is random (rand.Text, 26 characters), kept
// only as its SHA-256, read-only, and opens one display. An admin makes one
// per screen, or as many as they like up to MaxTokens, each with a label,
// and revokes them one by one. Revoking one ends its open streams at once.

// Token limits.
const (
	MaxTokens           = 50
	MaxTokenLabelLength = 100
	// maxTokenLength bounds the token in a path; a longer one is unknown
	// without a lookup.
	maxTokenLength = 64
	// touchEvery is how stale a token's last use may get before a use
	// records it again, so a screen that reads often writes rarely.
	touchEvery = time.Minute
)

// ChangedChannel is the NOTIFY channel that tells open display streams a
// display changed (changeNotice).
const ChangedChannel = "display_changed"

// changeNotice is the payload of NOTIFY display_changed, about a display
// or, with RotationID, a rotation. TokenID names a revoked token, whose
// streams end while the others go on; 0 means the display or rotation
// itself changed or is gone, which ends all of its streams. A rotation's
// streams also end when one of its displays changes.
type changeNotice struct {
	DisplayID  int64 `json:"display_id,omitempty"`
	RotationID int64 `json:"rotation_id,omitempty"`
	TokenID    int64 `json:"token_id,omitempty"`
}

// notifyChanged sends NOTIFY display_changed in q's transaction.
func notifyChanged(ctx context.Context, q *store.Queries, displayID, tokenID int64) error {
	payload, err := json.Marshal(changeNotice{DisplayID: displayID, TokenID: tokenID})
	if err != nil {
		return err
	}
	return q.NotifyDisplayChanged(ctx, string(payload))
}

// notifyRotationChanged sends NOTIFY display_changed about a rotation in
// q's transaction.
func notifyRotationChanged(ctx context.Context, q *store.Queries, rotationID, tokenID int64) error {
	payload, err := json.Marshal(changeNotice{RotationID: rotationID, TokenID: tokenID})
	if err != nil {
		return err
	}
	return q.NotifyDisplayChanged(ctx, string(payload))
}

// Token is a display token as the admin API shows it: never the token
// itself, which is only shown when it is made. LastUsedAt is null before
// its first use.
type Token struct {
	ID         int64      `json:"id"`
	Label      string     `json:"label"`
	CreatedAt  time.Time  `json:"created_at"`
	LastUsedAt *time.Time `json:"last_used_at"`
}

func tokenHash(token string) []byte {
	h := sha256.Sum256([]byte(token))
	return h[:]
}

// errTooManyTokens means a display has MaxTokens tokens already.
var errTooManyTokens = errors.New("display: too many tokens")

// createToken makes a token for a display and returns it, with the token
// itself to show once.
func (s *Service) createToken(ctx context.Context, displayID int64, label string) (Token, string, error) {
	label = strings.TrimSpace(label)
	switch {
	case label == "":
		return Token{}, "", &invalidError{fields: map[string]string{"label": "Enter a label."}}
	case utf8.RuneCountInString(label) > MaxTokenLabelLength:
		return Token{}, "", &invalidError{fields: map[string]string{"label": fmt.Sprintf("Use at most %d characters.", MaxTokenLabelLength)}}
	}
	secret := rand.Text()
	var out Token
	err := s.inTx(ctx, func(q *store.Queries) error {
		// Locked, so two at once can't pass the limit together.
		if _, err := lock(ctx, q, displayID); err != nil {
			return err
		}
		n, err := q.CountDisplayTokens(ctx, displayID)
		if err != nil {
			return err
		}
		if n >= MaxTokens {
			return errTooManyTokens
		}
		row, err := q.CreateDisplayToken(ctx, store.CreateDisplayTokenParams{
			DisplayID: displayID, Label: label, TokenHash: tokenHash(secret), Now: s.now(),
		})
		out = Token{ID: row.ID, Label: row.Label, CreatedAt: row.CreatedAt, LastUsedAt: row.LastUsedAt}
		return err
	})
	if err != nil {
		return Token{}, "", err
	}
	return out, secret, nil
}

// revokeToken deletes a display's token, which ends its open streams.
func (s *Service) revokeToken(ctx context.Context, displayID, tokenID int64) error {
	return s.inTx(ctx, func(q *store.Queries) error {
		n, err := q.DeleteDisplayToken(ctx, store.DeleteDisplayTokenParams{ID: tokenID, DisplayID: displayID})
		if err != nil {
			return err
		}
		if n == 0 {
			return errNotFound
		}
		return notifyChanged(ctx, q, displayID, tokenID)
	})
}

// byToken reads the display a token opens and the token's id, and records
// the use. An unknown token is errNotFound.
func (s *Service) byToken(ctx context.Context, token string) (store.Display, int64, error) {
	if token == "" || len(token) > maxTokenLength {
		return store.Display{}, 0, errNotFound
	}
	row, err := s.q.GetDisplayByToken(ctx, tokenHash(token))
	if err != nil {
		return store.Display{}, 0, notFound(err)
	}
	now := s.now()
	if err := s.q.TouchDisplayToken(ctx, store.TouchDisplayTokenParams{ID: row.TokenID, Now: now, Since: now.Add(-touchEvery)}); err != nil {
		// The display still opens; only its last use is out of date.
		s.log.WarnContext(ctx, "can't record a display token's use", "token_id", row.TokenID, "error", err)
	}
	return row.Display, row.TokenID, nil
}

func (s *Service) serveTokens(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	if _, err := s.q.GetDisplay(r.Context(), id); err != nil {
		s.writeFailure(w, r, notFound(err))
		return
	}
	rows, err := s.q.ListDisplayTokens(r.Context(), id)
	if err != nil {
		s.internalError(w, r, fmt.Errorf("list display tokens: %w", err))
		return
	}
	tokens := make([]Token, len(rows))
	for i, row := range rows {
		tokens[i] = Token{ID: row.ID, Label: row.Label, CreatedAt: row.CreatedAt, LastUsedAt: row.LastUsedAt}
	}
	writeJSON(w, http.StatusOK, map[string][]Token{"tokens": tokens})
}

// serveCreateToken makes a token. The answer holds the token itself, the
// only time it is shown.
func (s *Service) serveCreateToken(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	var in struct {
		Label string `json:"label"`
	}
	if !readJSON(w, r, &in) {
		return
	}
	tok, secret, err := s.createToken(r.Context(), id, in.Label)
	if errors.Is(err, errTooManyTokens) {
		writeError(w, http.StatusConflict, apiError{Error: fmt.Sprintf("A display can have at most %d links. Revoke one first.", MaxTokens)})
		return
	}
	if s.writeFailure(w, r, err) {
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"token": tok, "secret": secret})
}

func (s *Service) serveRevokeToken(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	tokenID, err := strconv.ParseInt(r.PathValue("token"), 10, 64)
	if err != nil || tokenID <= 0 {
		writeTokenNotFound(w)
		return
	}
	err = s.revokeToken(r.Context(), id, tokenID)
	if errors.Is(err, errNotFound) {
		writeTokenNotFound(w)
		return
	}
	if s.writeFailure(w, r, err) {
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func writeTokenNotFound(w http.ResponseWriter) {
	writeError(w, http.StatusNotFound, apiError{Error: "This link doesn't exist."})
}
