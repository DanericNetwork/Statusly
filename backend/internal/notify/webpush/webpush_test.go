package webpush

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/ecdh"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/hkdf"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"math/big"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/DanericNetwork/statusly/backend/internal/check"
	"github.com/DanericNetwork/statusly/backend/internal/notify"
)

func mustDecode(t *testing.T, s string) []byte {
	t.Helper()
	b, err := decodeKey(s)
	if err != nil {
		t.Fatalf("decode %q: %v", s, err)
	}
	return b
}

// TestEncryptRFC8291 checks the example of RFC 8291, section 5 and
// appendix A.
func TestEncryptRFC8291(t *testing.T) {
	plaintext := mustDecode(t, "V2hlbiBJIGdyb3cgdXAsIEkgd2FudCB0byBiZSBhIHdhdGVybWVsb24")
	as, err := ecdh.P256().NewPrivateKey(mustDecode(t, "yfWPiYE-n46HLnH0KqZOF1fJJU3MYrct3AELtAQ-oRw"))
	if err != nil {
		t.Fatal(err)
	}
	uaPublic := mustDecode(t, "BCVxsr7N_eNgVRqvHtD0zTZsEc6-VV-JvLexhqUzORcxaOzi6-AYWXvTBHm4bjyPjs7Vd8pZGH6SRpkNtoIAiw4")
	auth := mustDecode(t, "BTBZMqHH6r4Tts7J_aSIgg")
	salt := mustDecode(t, "DGv6ra1nlYgDCS1FRnbzlw")
	want := mustDecode(t, "DGv6ra1nlYgDCS1FRnbzlwAAEABBBP4z9KsN6nGRTbVYI_c7VJSPQTBtkgcy27mlmlMoZIIgDll6e3vCYLocInmYWAmS6TlzAC8wEqKK6PBru3jl7A_yl95bQpu6cVPTpK4Mqgkf1CXztLVBSt2Ks3oZwbuwXPXLWyouBWLVWGNWQexSgSxsj_Qulcy4a-fN")

	got, err := encryptWith(plaintext, uaPublic, auth, as, salt)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, want) {
		t.Fatalf("encrypted\n got %s\nwant %s", b64.EncodeToString(got), b64.EncodeToString(want))
	}
}

func TestEncryptTooLarge(t *testing.T) {
	ua := newBrowser(t)
	if _, err := encrypt(make([]byte, maxPlaintext+1), ua.p256dh, ua.auth); !errors.Is(err, errTooLarge) {
		t.Fatalf("err = %v, want errTooLarge", err)
	}
	body, err := encrypt(make([]byte, maxPlaintext), ua.p256dh, ua.auth)
	if err != nil {
		t.Fatal(err)
	}
	if len(body) != 4096 {
		t.Fatalf("largest body is %d bytes, want 4096", len(body))
	}
}

func TestCheckKeys(t *testing.T) {
	ua := newBrowser(t)
	tests := []struct {
		name, p256dh, auth string
		wantP256dh         bool
		wantAuth           bool
	}{
		{"valid", ua.p256dh, ua.auth, false, false},
		{"padded", ua.p256dh + "=", ua.auth + "==", false, false},
		{"not base64", "not base64!", "%%%", true, true},
		{"not a point", b64.EncodeToString(make([]byte, 65)), ua.auth, true, false},
		{"short auth", ua.p256dh, b64.EncodeToString(make([]byte, 8)), false, true},
		{"empty", "", "", true, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p, a := CheckKeys(tt.p256dh, tt.auth)
			if (p != "") != tt.wantP256dh || (a != "") != tt.wantAuth {
				t.Fatalf("CheckKeys = %q, %q", p, a)
			}
		})
	}
}

func TestCheckEndpoint(t *testing.T) {
	tests := []struct {
		endpoint string
		ok       bool
	}{
		{"https://fcm.googleapis.com/fcm/send/abc:def", true},
		{"https://web.push.apple.com/QGx3", true},
		{"http://fcm.googleapis.com/fcm/send/abc", false},
		{"https://user@push.example.com/x", false},
		{"https:///no-host", false},
		{"not a url", false},
		{"https://push.example.com/" + strings.Repeat("a", MaxEndpoint), false},
	}
	for _, tt := range tests {
		if got := CheckEndpoint(tt.endpoint); (got == "") != tt.ok {
			t.Errorf("CheckEndpoint(%q) = %q", tt.endpoint, got)
		}
	}
}

func TestValidate(t *testing.T) {
	tests := []struct {
		config string
		field  string // "" for valid, "-" for an error about the whole config
	}{
		{`{}`, ""},
		{`{"user_ids": []}`, ""},
		{`{"user_ids": [1, 2, 3]}`, ""},
		{`{"user_ids": [1, 1]}`, "user_ids"},
		{`{"user_ids": [0]}`, "user_ids"},
		{`{"user_ids": ["1"]}`, "user_ids"},
		{`{"user_ids": [` + strings.Repeat("1,", maxUsers) + `1]}`, "user_ids"},
		{`{"users": [1]}`, "-"},
	}
	n := New(&fakeStore{}, options(t))
	for _, tt := range tests {
		err := n.Validate(json.RawMessage(tt.config))
		fields, isFields := errors.AsType[check.FieldErrors](err)
		switch {
		case tt.field == "" && err != nil:
			t.Errorf("Validate(%s) = %v", tt.config, err)
		case tt.field == "-" && (err == nil || isFields):
			t.Errorf("Validate(%s) = %v, want a config error", tt.config, err)
		case tt.field != "" && tt.field != "-" && fields[tt.field] == "":
			t.Errorf("Validate(%s) = %v, want an error on %s", tt.config, err, tt.field)
		}
	}
}

func TestPublicKey(t *testing.T) {
	private, err := GenerateKey()
	if err != nil {
		t.Fatal(err)
	}
	public, err := PublicKey(private)
	if err != nil {
		t.Fatal(err)
	}
	raw := mustDecode(t, public)
	if len(raw) != 65 || raw[0] != 4 {
		t.Fatalf("public key is %d bytes starting %x, want an uncompressed point", len(raw), raw[0])
	}
	if _, err := PublicKey(""); err == nil {
		t.Fatal("PublicKey of no key worked")
	}
	if _, err := PublicKey("bm90IGEga2V5"); err == nil {
		t.Fatal("PublicKey of a bad key worked")
	}
}

// browser is a subscribed browser: it holds the private key and decrypts
// what it gets, as a real one would.
type browser struct {
	key    *ecdh.PrivateKey
	p256dh string
	auth   string
	secret []byte
}

func newBrowser(t *testing.T) browser {
	t.Helper()
	key, err := ecdh.P256().GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	secret := make([]byte, authSize)
	_, _ = rand.Read(secret)
	return browser{key: key, p256dh: b64.EncodeToString(key.PublicKey().Bytes()), auth: b64.EncodeToString(secret), secret: secret}
}

// decrypt reverses encrypt from the browser's side (RFC 8291, section 3).
func (b browser) decrypt(t *testing.T, body []byte) []byte {
	t.Helper()
	if len(body) < 86 {
		t.Fatalf("body of %d bytes has no header", len(body))
	}
	salt, rs, idlen := body[:16], binary.BigEndian.Uint32(body[16:20]), int(body[20])
	if rs != recordSize || idlen != 65 {
		t.Fatalf("rs %d, idlen %d", rs, idlen)
	}
	asPublic, err := ecdh.P256().NewPublicKey(body[21 : 21+idlen])
	if err != nil {
		t.Fatal(err)
	}
	shared, err := b.key.ECDH(asPublic)
	if err != nil {
		t.Fatal(err)
	}
	info := slices.Concat([]byte("WebPush: info\x00"), b.key.PublicKey().Bytes(), asPublic.Bytes())
	ikm, _ := hkdf.Key(sha256.New, shared, b.secret, string(info), 32)
	prk, _ := hkdf.Extract(sha256.New, ikm, salt)
	cek, _ := hkdf.Expand(sha256.New, prk, "Content-Encoding: aes128gcm\x00", 16)
	nonce, _ := hkdf.Expand(sha256.New, prk, "Content-Encoding: nonce\x00", 12)
	block, _ := aes.NewCipher(cek)
	gcm, _ := cipher.NewGCM(block)
	plain, err := gcm.Open(nil, nonce, body[21+idlen:], nil)
	if err != nil {
		t.Fatalf("decrypt: %v", err)
	}
	if len(plain) == 0 || plain[len(plain)-1] != 2 {
		t.Fatal("no last-record delimiter")
	}
	return plain[:len(plain)-1]
}

// fakeStore holds subscriptions by user and records what expired.
type fakeStore struct {
	mu      sync.Mutex
	byUser  map[int64][]Subscription
	admins  []int64
	asked   [][]int64
	expired []int64
}

func (f *fakeStore) Subscriptions(_ context.Context, ids []int64) ([]Subscription, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.asked = append(f.asked, ids)
	if len(ids) == 0 {
		ids = f.admins
	}
	var out []Subscription
	for _, id := range ids {
		out = append(out, f.byUser[id]...)
	}
	return out, nil
}

func (f *fakeStore) Expire(_ context.Context, id int64) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.expired = append(f.expired, id)
	return nil
}

var vapidKey = func() string {
	k, err := GenerateKey()
	if err != nil {
		panic(err)
	}
	return k
}()

func options(t *testing.T) Options {
	t.Helper()
	return Options{
		Version:    "1.2.3",
		PrivateKey: func() string { return vapidKey },
		Subject:    func() string { return "https://status.example.com" },
		SiteName:   func() string { return "Acme Status" },
		Logger:     slog.New(slog.NewTextHandler(io.Discard, nil)),
	}
}

type received struct {
	path   string
	header http.Header
	body   []byte
}

// toServer sends every request to a test server, keeping its path, so the
// notifier can be pointed at push service URLs.
type toServer struct{ target *url.URL }

func (s toServer) RoundTrip(req *http.Request) (*http.Response, error) {
	req = req.Clone(req.Context())
	req.URL.Scheme, req.URL.Host = s.target.Scheme, s.target.Host
	return http.DefaultTransport.RoundTrip(req)
}

// pushService fakes the push services: answer gives the status for a
// request's path, and every request is recorded.
func pushService(t *testing.T, store Store, answer func(path string) int) (*Notifier, chan received) {
	t.Helper()
	got := make(chan received, 10)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		got <- received{r.URL.Path, r.Header.Clone(), body}
		w.WriteHeader(answer(r.URL.Path))
	}))
	t.Cleanup(srv.Close)
	target, err := url.Parse(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	n := New(store, options(t))
	n.client.Transport = toServer{target}
	n.now = func() time.Time { return time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC) }
	return n, got
}

func created(string) int { return http.StatusCreated }

func down() notify.Message {
	return notify.Render(notify.Event{
		Kind: notify.MonitorDown, At: time.Now(), Monitor: &notify.Monitor{ID: 12, Name: "API"}, Reason: "connection refused",
	}, notify.Site{Name: "Acme Status", Language: "en"})
}

func TestSendDelivers(t *testing.T) {
	ua := newBrowser(t)
	store := &fakeStore{byUser: map[int64][]Subscription{
		7: {{ID: 1, Endpoint: "https://fcm.googleapis.com/fcm/send/dev1", P256dh: ua.p256dh, Auth: ua.auth}},
	}}
	n, got := pushService(t, store, created)

	if err := n.Send(t.Context(), json.RawMessage(`{"user_ids": [7]}`), down()); err != nil {
		t.Fatal(err)
	}
	r := <-got
	if r.path != "/fcm/send/dev1" {
		t.Errorf("path %q", r.path)
	}
	for header, want := range map[string]string{
		"Content-Encoding": "aes128gcm",
		"Content-Type":     "application/octet-stream",
		"TTL":              "86400",
		"Urgency":          "high",
		"Topic":            "monitor-12",
		"User-Agent":       "Statusly/1.2.3",
	} {
		if r.header.Get(header) != want {
			t.Errorf("%s = %q, want %q", header, r.header.Get(header), want)
		}
	}
	checkVAPID(t, r.header.Get("Authorization"), "https://fcm.googleapis.com", "https://status.example.com")

	var p payload
	if err := json.Unmarshal(ua.decrypt(t, r.body), &p); err != nil {
		t.Fatal(err)
	}
	want := payload{Title: "API", Body: "API is down: connection refused", URL: "/monitors/12", Tag: "monitor-12"}
	if p != want {
		t.Errorf("payload %+v, want %+v", p, want)
	}
	if !slices.Equal(store.asked[0], []int64{7}) {
		t.Errorf("asked for users %v", store.asked)
	}
}

// checkVAPID checks an Authorization header: the token is for aud, signed
// with the VAPID key, and carries that key.
func checkVAPID(t *testing.T, header, aud, sub string) {
	t.Helper()
	token, key, ok := strings.Cut(strings.TrimPrefix(header, "vapid t="), ", k=")
	if !ok || !strings.HasPrefix(header, "vapid t=") {
		t.Fatalf("Authorization %q", header)
	}
	public, err := PublicKey(vapidKey)
	if err != nil {
		t.Fatal(err)
	}
	if key != public {
		t.Errorf("k = %q, want the VAPID public key", key)
	}
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		t.Fatalf("token %q", token)
	}
	pub, err := ecdsa.ParseUncompressedPublicKey(elliptic.P256(), mustDecode(t, public))
	if err != nil {
		t.Fatal(err)
	}
	sig := mustDecode(t, parts[2])
	digest := sha256.Sum256([]byte(parts[0] + "." + parts[1]))
	if len(sig) != 64 || !ecdsa.Verify(pub, digest[:], new(big.Int).SetBytes(sig[:32]), new(big.Int).SetBytes(sig[32:])) {
		t.Fatal("the VAPID signature doesn't verify")
	}
	var head struct{ Typ, Alg string }
	var claims struct {
		Aud string `json:"aud"`
		Exp int64  `json:"exp"`
		Sub string `json:"sub"`
	}
	_ = json.Unmarshal(mustDecode(t, parts[0]), &head)
	_ = json.Unmarshal(mustDecode(t, parts[1]), &claims)
	if head.Alg != "ES256" || head.Typ != "JWT" {
		t.Errorf("header %+v", head)
	}
	wantExp := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC).Add(tokenLifetime).Unix()
	if claims.Aud != aud || claims.Sub != sub || claims.Exp != wantExp {
		t.Errorf("claims %+v, want aud %s, sub %s, exp %d", claims, aud, sub, wantExp)
	}
}

func TestSendTestToAdmins(t *testing.T) {
	ua := newBrowser(t)
	store := &fakeStore{admins: []int64{1}, byUser: map[int64][]Subscription{
		1: {{ID: 3, Endpoint: "https://updates.push.services.mozilla.com/wpush/v2/x", P256dh: ua.p256dh, Auth: ua.auth}},
	}}
	n, got := pushService(t, store, created)

	msg := notify.Render(notify.Event{Kind: notify.Test, At: time.Now()}, notify.Site{Name: "Acme Status", Language: "en"})
	if err := n.Send(t.Context(), json.RawMessage(`{}`), msg); err != nil {
		t.Fatal(err)
	}
	r := <-got
	if r.header.Get("Urgency") != "normal" || r.header.Get("Topic") != "" {
		t.Errorf("Urgency %q, Topic %q", r.header.Get("Urgency"), r.header.Get("Topic"))
	}
	var p payload
	if err := json.Unmarshal(ua.decrypt(t, r.body), &p); err != nil {
		t.Fatal(err)
	}
	if p.Title != "Acme Status" || p.URL != "/" || p.Tag != "test" || p.Body == "" {
		t.Errorf("payload %+v", p)
	}
	if len(store.asked[0]) != 0 {
		t.Errorf("asked for users %v, want the admins", store.asked[0])
	}
}

func TestSendOutcomes(t *testing.T) {
	ua := newBrowser(t)
	sub := func(id int64, path string) Subscription {
		return Subscription{ID: id, Endpoint: "https://push.example.com/" + path, P256dh: ua.p256dh, Auth: ua.auth}
	}
	answers := func(path string) int {
		switch path {
		case "/gone":
			return http.StatusGone
		case "/unknown":
			return http.StatusNotFound
		case "/broken":
			return http.StatusInternalServerError
		}
		return http.StatusCreated
	}
	tests := []struct {
		name        string
		subs        []Subscription
		wantErr     string // "" for success
		wantExpired []int64
	}{
		{"no devices", nil, "nobody it sends to has turned on push", nil},
		{"one of two expired", []Subscription{sub(1, "gone"), sub(2, "ok")}, "", []int64{1}},
		{"all expired", []Subscription{sub(1, "gone"), sub(2, "unknown")}, "every device (2) had turned push off", []int64{1, 2}},
		{"one fails, one delivers", []Subscription{sub(1, "broken"), sub(2, "ok")}, "", nil},
		{"one fails", []Subscription{sub(1, "broken")}, "status 500", nil},
		{"two fail", []Subscription{sub(1, "broken"), sub(2, "broken")}, "2 devices failed: status 500", nil},
		{"fails and expired", []Subscription{sub(1, "broken"), sub(2, "gone")}, "status 500", []int64{2}},
		{"plain http endpoint", []Subscription{{ID: 1, Endpoint: "http://push.example.com/x", P256dh: ua.p256dh, Auth: ua.auth}}, "not an https URL", nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			store := &fakeStore{byUser: map[int64][]Subscription{5: tt.subs}}
			n, _ := pushService(t, store, answers)
			err := n.Send(t.Context(), json.RawMessage(`{"user_ids": [5]}`), down())
			switch {
			case tt.wantErr == "" && err != nil:
				t.Fatalf("Send = %v", err)
			case tt.wantErr != "" && (err == nil || !strings.Contains(err.Error(), tt.wantErr)):
				t.Fatalf("Send = %v, want %q", err, tt.wantErr)
			}
			slices.Sort(store.expired)
			if !slices.Equal(store.expired, tt.wantExpired) {
				t.Errorf("expired %v, want %v", store.expired, tt.wantExpired)
			}
		})
	}
}

func TestSendWithoutKey(t *testing.T) {
	opts := options(t)
	opts.PrivateKey = func() string { return "" }
	n := New(&fakeStore{}, opts)
	if err := n.Send(t.Context(), json.RawMessage(`{}`), down()); err == nil || !strings.Contains(err.Error(), "VAPID") {
		t.Fatalf("Send = %v, want a VAPID key error", err)
	}
}

func TestPayloadBodyIsCut(t *testing.T) {
	n := New(&fakeStore{}, options(t))
	msg := down()
	msg.Text = strings.Repeat("é", maxBody+50)
	p := n.payloadFor(msg)
	if got := []rune(p.Body); len(got) != maxBody || got[len(got)-1] != '…' {
		t.Fatalf("body is %d runes, ends %q", len(got), got[len(got)-1])
	}
}
