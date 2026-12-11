package push

import (
	"bytes"
	"crypto/ecdh"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"io"
	"log/slog"
	"maps"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"slices"
	"strconv"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/DanericNetwork/statusly/backend/internal/auth"
	"github.com/DanericNetwork/statusly/backend/internal/crypt"
	"github.com/DanericNetwork/statusly/backend/internal/dbtest"
	"github.com/DanericNetwork/statusly/backend/internal/notify/webpush"
	"github.com/DanericNetwork/statusly/backend/internal/settings"
)

// env is the push routes and the auth routes on a fresh database, with the
// VAPID key generated.
type env struct {
	t    *testing.T
	pool *pgxpool.Pool
	s    *Service
	srv  *httptest.Server
}

func newEnv(t *testing.T, vars map[string]string) *env {
	t.Helper()
	discard := slog.New(slog.NewTextHandler(io.Discard, nil))
	pool := dbtest.EmptyDB(t)
	box, err := crypt.New(bytes.Repeat([]byte{7}, crypt.KeySize))
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := settings.Open(t.Context(), pool, box, func(k string) string { return vars[k] }, discard)
	if err != nil {
		t.Fatal(err)
	}
	e := &env{t: t, pool: pool, s: New(pool, cfg, discard)}
	e.s.now = func() time.Time { return time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC) }
	if err := e.s.EnsureKey(t.Context()); err != nil {
		t.Fatal(err)
	}
	a := auth.New(pool, auth.Config{SignupOpen: func() bool { return true }, Logger: discard})
	mux := http.NewServeMux()
	routes := a.Routes()
	maps.Copy(routes, e.s.Routes(a))
	for pattern, h := range routes {
		mux.Handle(pattern, h)
	}
	e.srv = httptest.NewServer(mux)
	t.Cleanup(e.srv.Close)
	return e
}

// user is a signed-in browser.
type user struct {
	e      *env
	id     int64
	client *http.Client
	csrf   string
}

type answer struct {
	status int
	body   map[string]any
}

// signUp makes an account with the role given and signs it in.
func (e *env) signUp(email, role string) *user {
	e.t.Helper()
	jar, _ := cookiejar.New(nil)
	u := &user{e: e, client: &http.Client{Jar: jar}}
	got := u.do(http.MethodGet, "/api/auth/csrf", nil)
	u.csrf = got.body["csrf_token"].(string)
	got = u.do(http.MethodPost, "/api/auth/signup", map[string]string{"email": email, "password": "correct horse battery"})
	want(e.t, got, http.StatusCreated)
	u.csrf = got.body["csrf_token"].(string)
	u.id = int64(got.body["user"].(map[string]any)["id"].(float64))
	if _, err := e.pool.Exec(e.t.Context(), "UPDATE users SET role = $1 WHERE id = $2", role, u.id); err != nil {
		e.t.Fatal(err)
	}
	return u
}

func (u *user) do(method, path string, body any) answer {
	t := u.e.t
	t.Helper()
	var rd io.Reader = http.NoBody
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			t.Fatal(err)
		}
		rd = bytes.NewReader(raw)
	}
	req, err := http.NewRequestWithContext(t.Context(), method, u.e.srv.URL+path, rd)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("User-Agent", "Mozilla/5.0 (iPhone; CPU iPhone OS 18_0 like Mac OS X)")
	if u.csrf != "" {
		req.Header.Set(auth.CSRFHeader, u.csrf)
	}
	res, err := u.client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	raw, _ := io.ReadAll(res.Body)
	a := answer{status: res.StatusCode}
	_ = json.Unmarshal(raw, &a.body)
	return a
}

func want(t *testing.T, a answer, status int) {
	t.Helper()
	if a.status != status {
		t.Fatalf("status %d, want %d; body %v", a.status, status, a.body)
	}
}

// subscription is what a browser's PushSubscription.toJSON() gives.
func subscription(t *testing.T, endpoint string) map[string]any {
	t.Helper()
	key, err := ecdh.P256().GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	secret := make([]byte, 16)
	_, _ = rand.Read(secret)
	enc := base64.RawURLEncoding
	return map[string]any{
		"endpoint":       endpoint,
		"expirationTime": nil,
		"keys":           map[string]string{"p256dh": enc.EncodeToString(key.PublicKey().Bytes()), "auth": enc.EncodeToString(secret)},
	}
}

func (u *user) subscribe(endpoint string) int64 {
	u.e.t.Helper()
	got := u.do(http.MethodPost, "/api/push/subscriptions", subscription(u.e.t, endpoint))
	want(u.e.t, got, http.StatusCreated)
	return int64(got.body["subscription"].(map[string]any)["id"].(float64))
}

// endpoints lists the endpoints of u's devices, newest first.
func (u *user) endpoints() []string {
	u.e.t.Helper()
	got := u.do(http.MethodGet, "/api/push/subscriptions", nil)
	want(u.e.t, got, http.StatusOK)
	var out []string
	for _, s := range got.body["subscriptions"].([]any) {
		out = append(out, s.(map[string]any)["endpoint"].(string))
	}
	return out
}

func TestEnsureKeyKeepsTheKey(t *testing.T) {
	e := newEnv(t, nil)
	first := e.s.PrivateKey()
	if first == "" {
		t.Fatal("no key was generated")
	}
	if err := e.s.EnsureKey(t.Context()); err != nil {
		t.Fatal(err)
	}
	if e.s.PrivateKey() != first {
		t.Fatal("a second start replaced the key")
	}

	u := e.signUp("ada@example.com", "member")
	got := u.do(http.MethodGet, "/api/push/vapid-key", nil)
	want(t, got, http.StatusOK)
	public, err := webpush.PublicKey(first)
	if err != nil {
		t.Fatal(err)
	}
	if got.body["public_key"] != public {
		t.Fatalf("public_key %v, want %s", got.body["public_key"], public)
	}
}

func TestEnsureKeyFromEnv(t *testing.T) {
	key, err := webpush.GenerateKey()
	if err != nil {
		t.Fatal(err)
	}
	e := newEnv(t, map[string]string{"VAPID_PRIVATE_KEY": key})
	if e.s.PrivateKey() != key {
		t.Fatal("the key from VAPID_PRIVATE_KEY was not used")
	}
	var stored int
	if err := e.pool.QueryRow(t.Context(), "SELECT count(*) FROM settings WHERE key = 'vapid_private_key'").Scan(&stored); err != nil {
		t.Fatal(err)
	}
	if stored != 0 {
		t.Fatal("a key was generated next to the one from VAPID_PRIVATE_KEY")
	}
}

func TestSubscribeListRemove(t *testing.T) {
	e := newEnv(t, nil)
	ada := e.signUp("ada@example.com", "member")
	bob := e.signUp("bob@example.com", "member")

	phone := ada.subscribe("https://web.push.apple.com/phone")
	ada.subscribe("https://fcm.googleapis.com/fcm/send/laptop")
	if got := ada.endpoints(); len(got) != 2 {
		t.Fatalf("ada's devices %v", got)
	}
	got := ada.do(http.MethodGet, "/api/push/subscriptions", nil)
	first := got.body["subscriptions"].([]any)[0].(map[string]any)
	createdAt, _ := time.Parse(time.RFC3339, first["created_at"].(string))
	if first["user_agent"] != "Mozilla/5.0 (iPhone; CPU iPhone OS 18_0 like Mac OS X)" || !createdAt.Equal(e.s.now()) {
		t.Errorf("device %v", first)
	}
	if _, ok := first["keys"]; ok {
		t.Error("the list shows the keys")
	}
	if bob.endpoints() != nil {
		t.Fatal("bob sees ada's devices")
	}

	// Another user's device is not found, and stays.
	want(t, bob.do(http.MethodDelete, "/api/push/subscriptions/"+strconv.FormatInt(phone, 10), nil), http.StatusNotFound)
	want(t, ada.do(http.MethodDelete, "/api/push/subscriptions/"+strconv.FormatInt(phone, 10), nil), http.StatusNoContent)
	want(t, ada.do(http.MethodDelete, "/api/push/subscriptions/"+strconv.FormatInt(phone, 10), nil), http.StatusNotFound)
	want(t, ada.do(http.MethodDelete, "/api/push/subscriptions/abc", nil), http.StatusNotFound)
	if got := ada.endpoints(); !slices.Equal(got, []string{"https://fcm.googleapis.com/fcm/send/laptop"}) {
		t.Fatalf("ada's devices %v", got)
	}

	// The same browser, signed in as bob, moves to bob.
	bob.subscribe("https://fcm.googleapis.com/fcm/send/laptop")
	if ada.endpoints() != nil || len(bob.endpoints()) != 1 {
		t.Fatalf("ada %v, bob %v", ada.endpoints(), bob.endpoints())
	}

	// Signed out, and without CSRF, nothing works.
	jar, _ := cookiejar.New(nil)
	anon := &user{e: e, client: &http.Client{Jar: jar}}
	want(t, anon.do(http.MethodGet, "/api/push/subscriptions", nil), http.StatusUnauthorized)
	ada.csrf = ""
	want(t, ada.do(http.MethodPost, "/api/push/subscriptions", subscription(t, "https://push.example.com/x")), http.StatusForbidden)
}

func TestSubscribeRefusesBadInput(t *testing.T) {
	e := newEnv(t, nil)
	ada := e.signUp("ada@example.com", "member")
	good := subscription(t, "https://push.example.com/x")
	keys := good["keys"].(map[string]string)

	tests := []struct {
		name   string
		body   map[string]any
		fields []string
	}{
		{"http endpoint", map[string]any{"endpoint": "http://push.example.com/x", "keys": keys}, []string{"endpoint"}},
		{"no keys", map[string]any{"endpoint": "https://push.example.com/x"}, []string{"keys.auth", "keys.p256dh"}},
		{"bad auth", map[string]any{"endpoint": "https://push.example.com/x", "keys": map[string]string{"p256dh": keys["p256dh"], "auth": "AAAA"}}, []string{"keys.auth"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := ada.do(http.MethodPost, "/api/push/subscriptions", tt.body)
			want(t, got, http.StatusUnprocessableEntity)
			fields, _ := got.body["fields"].(map[string]any)
			if names := slices.Sorted(maps.Keys(fields)); !slices.Equal(names, tt.fields) {
				t.Fatalf("fields %v, want %v", fields, tt.fields)
			}
		})
	}
	if ada.endpoints() != nil {
		t.Fatal("a bad subscription was stored")
	}
}

func TestSubscriptionsForChannels(t *testing.T) {
	e := newEnv(t, nil)
	admin := e.signUp("admin@example.com", "admin")
	gone := e.signUp("gone@example.com", "admin")
	member := e.signUp("member@example.com", "member")
	admin.subscribe("https://push.example.com/admin")
	gone.subscribe("https://push.example.com/gone")
	member.subscribe("https://push.example.com/member1")
	member.subscribe("https://push.example.com/member2")
	if _, err := e.pool.Exec(t.Context(), "UPDATE users SET disabled_at = now() WHERE id = $1", gone.id); err != nil {
		t.Fatal(err)
	}

	endpoints := func(ids []int64) []string {
		t.Helper()
		subs, err := e.s.Subscriptions(t.Context(), ids)
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, s := range subs {
			out = append(out, s.Endpoint)
		}
		return out
	}
	if got := endpoints(nil); !slices.Equal(got, []string{"https://push.example.com/admin"}) {
		t.Errorf("all admins: %v", got)
	}
	if got := endpoints([]int64{member.id, gone.id, 9999}); !slices.Equal(got, []string{"https://push.example.com/member1", "https://push.example.com/member2"}) {
		t.Errorf("member, disabled and unknown: %v", got)
	}

	// An expired subscription is gone for good.
	subs, err := e.s.Subscriptions(t.Context(), []int64{admin.id})
	if err != nil {
		t.Fatal(err)
	}
	if err := e.s.Expire(t.Context(), subs[0].ID); err != nil {
		t.Fatal(err)
	}
	if got := endpoints([]int64{admin.id}); got != nil || admin.endpoints() != nil {
		t.Errorf("after expiry: %v", got)
	}

	got := member.do(http.MethodGet, "/api/push/recipients", nil)
	want(t, got, http.StatusOK)
	var users []Recipient
	raw, _ := json.Marshal(got.body["users"])
	if err := json.Unmarshal(raw, &users); err != nil {
		t.Fatal(err)
	}
	wantUsers := []Recipient{
		{ID: admin.id, Email: "admin@example.com", Role: "admin", Devices: 0},
		{ID: member.id, Email: "member@example.com", Role: "member", Devices: 2},
	}
	if !slices.Equal(users, wantUsers) {
		t.Errorf("recipients %+v, want %+v", users, wantUsers)
	}
}
