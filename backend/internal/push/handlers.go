package push

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"time"
	"unicode/utf8"

	"github.com/DanericNetwork/statusly/backend/internal/auth"
	"github.com/DanericNetwork/statusly/backend/internal/notify/webpush"
	"github.com/DanericNetwork/statusly/backend/internal/store"
)

const (
	// maxBody bounds a request body. A subscription is well under 1 KB.
	maxBody = 16 << 10
	// maxUserAgent bounds the stored User-Agent; it only names the device.
	maxUserAgent = 300
)

// Routes returns the /api/push routes, signed in with CSRF on writes. The
// literal paths win over the push monitors' /api/push/{token}, and a push
// token (26 base32 characters) can't be one of them.
func (s *Service) Routes(a *auth.Auth) map[string]http.Handler {
	member := func(h func(http.ResponseWriter, *http.Request, auth.User)) http.Handler {
		return a.RequireUser(func(w http.ResponseWriter, r *http.Request, u auth.User) {
			w.Header().Set("Cache-Control", "no-store")
			a.RequireCSRF(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { h(w, r, u) })).ServeHTTP(w, r)
		})
	}
	return map[string]http.Handler{
		"GET /api/push/vapid-key":             member(s.serveKey),
		"GET /api/push/subscriptions":         member(s.serveList),
		"POST /api/push/subscriptions":        member(s.serveSubscribe),
		"DELETE /api/push/subscriptions/{id}": member(s.serveRemove),
		"GET /api/push/recipients":            member(s.serveRecipients),
	}
}

// serveKey answers the public key browsers subscribe with.
func (s *Service) serveKey(w http.ResponseWriter, r *http.Request, _ auth.User) {
	key, err := webpush.PublicKey(s.PrivateKey())
	if err != nil {
		s.internalError(w, r, fmt.Errorf("vapid public key: %w", err))
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"public_key": key})
}

// Subscription is a device as the API returns it. The keys stay in the
// database.
type Subscription struct {
	ID        int64     `json:"id"`
	Endpoint  string    `json:"endpoint"`
	UserAgent string    `json:"user_agent"`
	CreatedAt time.Time `json:"created_at"`
}

func subscriptionFrom(row store.PushSubscription) Subscription {
	return Subscription{ID: row.ID, Endpoint: row.Endpoint, UserAgent: row.UserAgent, CreatedAt: row.CreatedAt}
}

// serveList answers the user's own devices, newest first.
func (s *Service) serveList(w http.ResponseWriter, r *http.Request, u auth.User) {
	rows, err := s.q.ListUserPushSubscriptions(r.Context(), u.ID)
	if err != nil {
		s.internalError(w, r, fmt.Errorf("list subscriptions: %w", err))
		return
	}
	out := make([]Subscription, len(rows))
	for i, row := range rows {
		out[i] = subscriptionFrom(row)
	}
	writeJSON(w, http.StatusOK, map[string][]Subscription{"subscriptions": out})
}

// subscribeInput is PushSubscription.toJSON(). Its other fields, such as
// expirationTime, are ignored.
type subscribeInput struct {
	Endpoint string `json:"endpoint"`
	Keys     struct {
		P256dh string `json:"p256dh"`
		Auth   string `json:"auth"`
	} `json:"keys"`
}

// serveSubscribe stores the device of the request for the user. An
// endpoint that is already stored moves to this user with the new keys.
func (s *Service) serveSubscribe(w http.ResponseWriter, r *http.Request, u auth.User) {
	var in subscribeInput
	if !readJSON(w, r, &in) {
		return
	}
	fields := map[string]string{}
	if msg := webpush.CheckEndpoint(in.Endpoint); msg != "" {
		fields["endpoint"] = msg
	}
	p256dhErr, authErr := webpush.CheckKeys(in.Keys.P256dh, in.Keys.Auth)
	if p256dhErr != "" {
		fields["keys.p256dh"] = p256dhErr
	}
	if authErr != "" {
		fields["keys.auth"] = authErr
	}
	if len(fields) > 0 {
		writeError(w, http.StatusUnprocessableEntity, apiError{Error: "This is not a valid push subscription.", Fields: fields})
		return
	}
	row, err := s.q.UpsertPushSubscription(r.Context(), store.UpsertPushSubscriptionParams{
		UserID:    u.ID,
		Endpoint:  in.Endpoint,
		P256dh:    in.Keys.P256dh,
		Auth:      in.Keys.Auth,
		UserAgent: truncate(r.UserAgent(), maxUserAgent),
		Now:       s.now(),
	})
	if err != nil {
		s.internalError(w, r, fmt.Errorf("store subscription: %w", err))
		return
	}
	writeJSON(w, http.StatusCreated, map[string]Subscription{"subscription": subscriptionFrom(row)})
}

// serveRemove deletes one of the user's devices. Another user's answers
// 404, like one that doesn't exist.
func (s *Service) serveRemove(w http.ResponseWriter, r *http.Request, u auth.User) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		writeNotFound(w)
		return
	}
	n, err := s.q.DeleteUserPushSubscription(r.Context(), store.DeleteUserPushSubscriptionParams{ID: id, UserID: u.ID})
	if err != nil {
		s.internalError(w, r, fmt.Errorf("delete subscription: %w", err))
		return
	}
	if n == 0 {
		writeNotFound(w)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// Recipient is a user a webpush channel can send to.
type Recipient struct {
	ID    int64  `json:"id"`
	Email string `json:"email"`
	Role  string `json:"role"`
	// Devices is how many devices of theirs have push on.
	Devices int32 `json:"devices"`
}

// serveRecipients answers every active user, for the channel form. Every
// signed-in user can edit every channel, so every one may see this list.
func (s *Service) serveRecipients(w http.ResponseWriter, r *http.Request, _ auth.User) {
	rows, err := s.q.ListPushRecipients(r.Context())
	if err != nil {
		s.internalError(w, r, fmt.Errorf("list recipients: %w", err))
		return
	}
	out := make([]Recipient, len(rows))
	for i, row := range rows {
		out[i] = Recipient{ID: row.ID, Email: row.Email, Role: row.Role, Devices: row.Devices}
	}
	writeJSON(w, http.StatusOK, map[string][]Recipient{"users": out})
}

// truncate cuts s to at most n characters, on a character boundary.
func truncate(s string, n int) string {
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	return string([]rune(s)[:n])
}

// apiError is the API error format: {"error": "message"}, plus "fields" for
// validation errors per field.
type apiError struct {
	Error  string            `json:"error"`
	Fields map[string]string `json:"fields,omitempty"`
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, status int, e apiError) {
	writeJSON(w, status, e)
}

func writeNotFound(w http.ResponseWriter) {
	writeError(w, http.StatusNotFound, apiError{Error: "This device doesn't exist."})
}

func (s *Service) internalError(w http.ResponseWriter, r *http.Request, err error) {
	s.log.ErrorContext(r.Context(), "push request failed", "method", r.Method, "path", r.URL.Path, "error", err)
	writeError(w, http.StatusInternalServerError, apiError{Error: "Something went wrong. Try again."})
}

// readJSON decodes the body into v, or answers 400 and returns false.
func readJSON(w http.ResponseWriter, r *http.Request, v any) bool {
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxBody))
	if err := dec.Decode(v); err != nil {
		msg := "The request body is not valid JSON."
		if _, ok := errors.AsType[*http.MaxBytesError](err); ok {
			msg = "The request body is too large."
		}
		writeError(w, http.StatusBadRequest, apiError{Error: msg})
		return false
	}
	return true
}
