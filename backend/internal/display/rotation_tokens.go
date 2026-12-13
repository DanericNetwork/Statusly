package display

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/DanericNetwork/statusly/backend/internal/store"
)

// Rotation tokens open a rotation whose access is "token", at
// /rotation/t/{token}, as display tokens do a display: random, kept only
// as their SHA-256, up to MaxTokens per rotation, each with a label.

// createRotationToken makes a token for a rotation and returns it, with
// the token itself to show once.
func (s *Service) createRotationToken(ctx context.Context, rotationID int64, label string) (Token, string, error) {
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
		if _, err := lockRotation(ctx, q, rotationID); err != nil {
			return err
		}
		n, err := q.CountRotationTokens(ctx, rotationID)
		if err != nil {
			return err
		}
		if n >= MaxTokens {
			return errTooManyTokens
		}
		row, err := q.CreateRotationToken(ctx, store.CreateRotationTokenParams{
			RotationID: rotationID, Label: label, TokenHash: tokenHash(secret), Now: s.now(),
		})
		out = Token{ID: row.ID, Label: row.Label, CreatedAt: row.CreatedAt, LastUsedAt: row.LastUsedAt}
		return err
	})
	if err != nil {
		return Token{}, "", err
	}
	return out, secret, nil
}

// revokeRotationToken deletes a rotation's token, which ends its open
// streams.
func (s *Service) revokeRotationToken(ctx context.Context, rotationID, tokenID int64) error {
	return s.inTx(ctx, func(q *store.Queries) error {
		n, err := q.DeleteRotationToken(ctx, store.DeleteRotationTokenParams{ID: tokenID, RotationID: rotationID})
		if err != nil {
			return err
		}
		if n == 0 {
			return errNotFound
		}
		return notifyRotationChanged(ctx, q, rotationID, tokenID)
	})
}

// rotationByToken reads the rotation a token opens and the token's id, and
// records the use. An unknown token is errNotFound.
func (s *Service) rotationByToken(ctx context.Context, token string) (store.DisplayRotation, int64, error) {
	if token == "" || len(token) > maxTokenLength {
		return store.DisplayRotation{}, 0, errNotFound
	}
	row, err := s.q.GetRotationByToken(ctx, tokenHash(token))
	if err != nil {
		return store.DisplayRotation{}, 0, notFound(err)
	}
	now := s.now()
	if err := s.q.TouchRotationToken(ctx, store.TouchRotationTokenParams{ID: row.TokenID, Now: now, Since: now.Add(-touchEvery)}); err != nil {
		// The rotation still opens; only its last use is out of date.
		s.log.WarnContext(ctx, "can't record a rotation token's use", "token_id", row.TokenID, "error", err)
	}
	return row.DisplayRotation, row.TokenID, nil
}

func (s *Service) serveRotationTokens(w http.ResponseWriter, r *http.Request) {
	id, ok := rotationID(w, r)
	if !ok {
		return
	}
	if _, err := s.q.GetRotation(r.Context(), id); err != nil {
		s.writeRotationFailure(w, r, notFound(err))
		return
	}
	rows, err := s.q.ListRotationTokens(r.Context(), id)
	if err != nil {
		s.internalError(w, r, fmt.Errorf("list rotation tokens: %w", err))
		return
	}
	tokens := make([]Token, len(rows))
	for i, row := range rows {
		tokens[i] = Token{ID: row.ID, Label: row.Label, CreatedAt: row.CreatedAt, LastUsedAt: row.LastUsedAt}
	}
	writeJSON(w, http.StatusOK, map[string][]Token{"tokens": tokens})
}

// serveCreateRotationToken makes a token. The answer holds the token
// itself, the only time it is shown.
func (s *Service) serveCreateRotationToken(w http.ResponseWriter, r *http.Request) {
	id, ok := rotationID(w, r)
	if !ok {
		return
	}
	var in struct {
		Label string `json:"label"`
	}
	if !readJSON(w, r, &in) {
		return
	}
	tok, secret, err := s.createRotationToken(r.Context(), id, in.Label)
	if errors.Is(err, errTooManyTokens) {
		writeError(w, http.StatusConflict, apiError{Error: fmt.Sprintf("A rotation can have at most %d links. Revoke one first.", MaxTokens)})
		return
	}
	if s.writeRotationFailure(w, r, err) {
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"token": tok, "secret": secret})
}

func (s *Service) serveRevokeRotationToken(w http.ResponseWriter, r *http.Request) {
	id, ok := rotationID(w, r)
	if !ok {
		return
	}
	tokenID, err := strconv.ParseInt(r.PathValue("token"), 10, 64)
	if err != nil || tokenID <= 0 {
		writeTokenNotFound(w)
		return
	}
	err = s.revokeRotationToken(r.Context(), id, tokenID)
	if errors.Is(err, errNotFound) {
		writeTokenNotFound(w)
		return
	}
	if s.writeRotationFailure(w, r, err) {
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
