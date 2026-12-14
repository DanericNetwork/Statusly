package transfer

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"log"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/DanericNetwork/statusly/backend/internal/crypt"
	"github.com/DanericNetwork/statusly/backend/internal/dbtest"
	"github.com/DanericNetwork/statusly/backend/internal/move"
)

func TestCodeRoundTrip(t *testing.T) {
	c, err := newCode("https://old.example.com/")
	if err != nil {
		t.Fatal(err)
	}
	if c.URL != "https://old.example.com" {
		t.Errorf("URL = %q, want it without the trailing slash", c.URL)
	}
	s := c.String()
	// Copying from a page can break the line or add spaces.
	pasted := "  " + s[:10] + "\n" + s[10:] + " "
	got, err := ParseCode(pasted)
	if err != nil || got != c {
		t.Errorf("ParseCode = %+v, %v; want %+v", got, err, c)
	}
	for _, bad := range []string{"", "hello", "ST1.", "ST1.!!!", codePrefix + "eyJ1IjoiZnRwOi8veCIsInMiOiJ4In0"} {
		if _, err := ParseCode(bad); !errors.Is(err, ErrCodeInvalid) {
			t.Errorf("ParseCode(%q) = %v, want ErrCodeInvalid", bad, err)
		}
	}
}

func TestCheckURLs(t *testing.T) {
	for _, tc := range []struct {
		old, new string
		ok       bool
	}{
		{"https://old.example.com", "https://new.example.com", true},
		{"https://old.example.com", "http://new.example.com", true},
		{"http://old.example.com", "https://new.example.com", false},
		{"http://localhost", "http://localhost:8081", true},
		{"http://127.0.0.1:8080", "http://[::1]:8081", true},
		{"http://status.localhost", "http://localhost:3000", true},
		{"http://localhost", "http://new.example.com", false},
		{"http://old.example.com", "http://localhost", false},
	} {
		err := checkURLs(tc.old, tc.new)
		if (err == nil) != tc.ok {
			t.Errorf("checkURLs(%q, %q) = %v, want ok %v", tc.old, tc.new, err, tc.ok)
		}
	}
}

// oldMaster is the old side of a transfer: a seeded database, move mode and
// the sender's routes on a real HTTP server.
type oldMaster struct {
	pool   *pgxpool.Pool
	box    *crypt.Box
	src    Source
	moving *move.Mode
	sender *Sender
	srv    *httptest.Server
}

func newOldMaster(t *testing.T) *oldMaster {
	t.Helper()
	o := &oldMaster{pool: dbtest.EmptyDB(t), box: newBox(t)}
	seed(t, o.pool, o.box)
	o.src = source(o.box, map[string]string{"SITE_NAME": "Acme Status"})
	logger := slog.New(slog.DiscardHandler)
	var err error
	if o.moving, err = move.Load(t.Context(), o.pool, logger); err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	o.srv = httptest.NewServer(o.moving.Gate(mux))
	t.Cleanup(o.srv.Close)
	o.sender = NewSender(o.pool, o.src, o.moving, SenderConfig{
		PublicURL: func() string { return o.srv.URL },
		SiteName:  func() string { return "Acme Status" },
		Logger:    logger,
	})
	for pattern, h := range o.sender.Routes() {
		mux.Handle(pattern, h)
	}
	return o
}

func (o *oldMaster) code(t *testing.T) Code {
	t.Helper()
	c, _, err := o.sender.CreateCode(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func (o *oldMaster) state(t *testing.T) SendStatus {
	t.Helper()
	c, err := o.sender.read(t.Context(), o.pool)
	if err != nil {
		t.Fatal(err)
	}
	return o.sender.view(c)
}

// newServer is the new side: a fresh install under another key, with the
// wizard's routes.
func newServer(t *testing.T) (restoreAPI, *pgxpool.Pool, *crypt.Box) {
	t.Helper()
	pool := dbtest.EmptyDB(t)
	box := otherBox(t)
	freshInstall(t, pool, box)
	return newRestoreAPI(t, pool, t.TempDir()), pool, box
}

const newURL = "http://localhost:8081"

// TestDirectTransferSameDomain: the new server reports its own public URL,
// not the address its wizard was opened at (often a tunnel). When that is
// the old master's URL, the move kept the domain.
func TestDirectTransferSameDomain(t *testing.T) {
	old := newOldMaster(t)
	api, _, _ := newServer(t)
	api.r.UsePublicURL(func() string { return old.srv.URL + "/" })
	code := old.code(t)
	if status, v := connect(t, api, code.String()); status != http.StatusOK {
		t.Fatalf("connect = %d %+v", status, v)
	}
	if status, v := api.call(http.MethodPost, "/api/setup/transfer/start", wizardToken, nil); status != http.StatusAccepted {
		t.Fatalf("start = %d %+v", status, v)
	}
	if v := api.wait(wizardToken); v.State != stateDone || v.ReportFailed {
		t.Fatalf("transfer ended in %+v", v)
	}
	s := old.state(t)
	if s.State != sendDone || s.NewURL != old.srv.URL || !s.SameURL {
		t.Errorf("code state = %+v, want done at %s with same_url", s, old.srv.URL)
	}
	if got := old.moving.MovedTo(); got != old.srv.URL {
		t.Errorf("moved to %q, want %q", got, old.srv.URL)
	}
}

func connect(t *testing.T, api restoreAPI, code string) (int, statusView) {
	t.Helper()
	body, _ := json.Marshal(connectForm{Code: code, NewURL: newURL})
	return api.call(http.MethodPost, "/api/setup/transfer/connect", wizardToken, body)
}

func TestDirectTransfer(t *testing.T) {
	old := newOldMaster(t)
	api, pool, box := newServer(t)
	code := old.code(t)
	if s := old.state(t); s.State != sendReady || s.ExpiresAt == nil {
		t.Fatalf("after CreateCode: %+v", s)
	}

	status, v := connect(t, api, code.String())
	if status != http.StatusOK || v.State != stateConnected {
		t.Fatalf("connect = %d %+v", status, v)
	}
	if v.Source == nil || v.Source.Name != "Acme Status" || v.Source.Version != "1.2.3" || v.Source.DatabaseBytes <= 0 {
		t.Errorf("source = %+v", v.Source)
	}
	// Connecting changes nothing on the old master.
	if old.moving.Moving() || old.state(t).State != sendReady {
		t.Fatal("connecting started the move")
	}

	if status, v = api.call(http.MethodPost, "/api/setup/transfer/start", wizardToken, nil); status != http.StatusAccepted {
		t.Fatalf("start = %d %+v", status, v)
	}
	v = api.wait(wizardToken)
	if v.State != stateDone || v.ReportFailed {
		t.Fatalf("transfer ended in %+v", v)
	}
	if v.Received <= 0 || v.Summary == nil || !v.Summary.Final || !v.Summary.History {
		t.Errorf("received %d, summary %+v; want a final export with history", v.Received, v.Summary)
	}

	t.Run("old master moved", func(t *testing.T) {
		s := old.state(t)
		if s.State != sendDone || s.NewURL != newURL {
			t.Errorf("code state = %+v", s)
		}
		if !old.moving.Moving() || old.moving.MovedTo() != newURL {
			t.Errorf("moving %v, moved to %q", old.moving.Moving(), old.moving.MovedTo())
		}
	})

	t.Run("other domain", func(t *testing.T) {
		if s := old.state(t); s.SameURL {
			t.Errorf("same_url for another domain: %+v", s)
		}
	})

	t.Run("identical instance", func(t *testing.T) {
		before := open(t, export(t, old.pool, old.src, true), testPassphrase)
		after := open(t, export(t, pool, source(box, nil), true), testPassphrase)
		var bs, as Secrets
		_ = json.Unmarshal(before.entries[SecretsName], &bs)
		_ = json.Unmarshal(after.entries[SecretsName], &as)
		for _, table := range before.manifest.Tables {
			if table.Name == "settings" {
				continue // the secrets below hold the ones that matter
			}
			got, want := withoutCiphertext(t, after.table(t, table.Name), bs), withoutCiphertext(t, before.table(t, table.Name), bs)
			if !slices.EqualFunc(got, want, slices.Equal) {
				t.Errorf("table %s differs:\n got %v\nwant %v", table.Name, got, want)
			}
		}
		// The secrets, decrypted, are the same under the new key.
		bm, _ := json.Marshal(bs)
		am, _ := json.Marshal(as)
		if !bytes.Equal(am, bm) {
			t.Errorf("secrets differ:\n got %s\nwant %s", am, bm)
		}
	})

	t.Run("the code works once", func(t *testing.T) {
		api2, _, _ := newServer(t)
		if status, v := connect(t, api2, code.String()); status != http.StatusUnprocessableEntity || v.Code != "code_used" {
			t.Errorf("second connect = %d %+v", status, v)
		}
	})
}

func TestTransferRefusesBadCodes(t *testing.T) {
	old := newOldMaster(t)
	api, _, _ := newServer(t)
	code := old.code(t)

	exec(t, old.pool, `UPDATE transfer_code SET expires_at = now() - interval '1 second'`)
	if s := old.state(t); s.State != sendExpired {
		t.Errorf("state = %s, want expired", s.State)
	}
	if status, v := connect(t, api, code.String()); status != http.StatusUnprocessableEntity || v.Code != "code_expired" {
		t.Errorf("expired code: %d %+v", status, v)
	}

	code = old.code(t)
	wrong := Code{URL: code.URL, Secret: strings.Repeat("A", 43)}
	// The expired code counted once; three more wrong ones make four.
	for i := range 3 {
		if status, v := connect(t, api, wrong.String()); status != http.StatusUnprocessableEntity || v.Code != "code_wrong" {
			t.Fatalf("wrong code %d: %d %+v", i, status, v)
		}
	}
	// The fifth locks the routes.
	if status, v := connect(t, api, wrong.String()); status != http.StatusConflict || v.Code != "transfer_locked" {
		t.Fatalf("fifth wrong code: %d %+v", status, v)
	}
	// Even the right code is refused now.
	if status, v := connect(t, api, code.String()); status != http.StatusConflict || v.Code != "transfer_locked" {
		t.Errorf("right code while locked: %d %+v", status, v)
	}
	// Straight to the old master: 429 with Retry-After.
	req, _ := http.NewRequestWithContext(t.Context(), http.MethodGet, old.srv.URL+"/api/transfer/stream", nil)
	req.Header.Set("Authorization", "Bearer "+code.Secret)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusTooManyRequests || resp.Header.Get("Retry-After") == "" {
		t.Errorf("stream while locked = %d, Retry-After %q", resp.StatusCode, resp.Header.Get("Retry-After"))
	}
	if old.moving.Moving() {
		t.Error("a refused code started the move")
	}

	// Once the lock is over, the right code works.
	exec(t, old.pool, `UPDATE transfer_code SET locked_until = now() - interval '1 second'`)
	if status, v := connect(t, api, code.String()); status != http.StatusOK {
		t.Errorf("after the lock: %d %+v", status, v)
	}
}

func TestTransferRefusesPlainHTTP(t *testing.T) {
	api, _, _ := newServer(t)
	c, _ := newCode("http://old.example.com")
	if status, v := connect(t, api, c.String()); status != http.StatusUnprocessableEntity || v.Code != "insecure_url" {
		t.Errorf("connect = %d %+v", status, v)
	}
}

// cutAfter forwards to target, and breaks every answer after n bytes.
func cutAfter(t *testing.T, target string, n int64) string {
	t.Helper()
	u, _ := url.Parse(target)
	proxy := httputil.NewSingleHostReverseProxy(u)
	proxy.ModifyResponse = func(resp *http.Response) error {
		if strings.HasSuffix(resp.Request.URL.Path, "/stream") {
			resp.Body = &cutBody{r: resp.Body, left: n}
		}
		return nil
	}
	proxy.ErrorLog = log.New(io.Discard, "", 0)
	srv := httptest.NewServer(proxy)
	t.Cleanup(srv.Close)
	return srv.URL
}

type cutBody struct {
	r    io.ReadCloser
	left int64
}

func (c *cutBody) Read(b []byte) (int, error) {
	if c.left <= 0 {
		return 0, errors.New("cut")
	}
	if int64(len(b)) > c.left {
		b = b[:c.left]
	}
	n, err := c.r.Read(b)
	c.left -= int64(n)
	return n, err
}

func (c *cutBody) Close() error { return c.r.Close() }

func TestBrokenTransferCanBeRetried(t *testing.T) {
	old := newOldMaster(t)
	api, pool, _ := newServer(t)

	code := old.code(t)
	code.URL = cutAfter(t, old.srv.URL, 2000)
	if status, v := connect(t, api, code.String()); status != http.StatusOK {
		t.Fatalf("connect = %d %+v", status, v)
	}
	if status, v := api.call(http.MethodPost, "/api/setup/transfer/start", wizardToken, nil); status != http.StatusAccepted {
		t.Fatalf("start = %d %+v", status, v)
	}
	v := api.wait(wizardToken)
	if v.State != stateFailed || v.Code != "transfer_broken" {
		t.Fatalf("broken transfer ended in %+v", v)
	}
	if has, err := HasData(t.Context(), pool); err != nil || has {
		t.Errorf("HasData = %v, %v; want the new database empty", has, err)
	}

	// The old master heard of the failure: the transfer failed, and the
	// move it started ended at once.
	waitFor(t, "the old master to leave move mode", func() bool { return !old.moving.Moving() })
	if s := old.state(t); s.State != sendFailed || s.Error == "" {
		t.Errorf("old state = %+v", s)
	}

	// A new code, and the same new server tries again.
	code = old.code(t)
	if status, v := connect(t, api, code.String()); status != http.StatusOK {
		t.Fatalf("connect again = %d %+v", status, v)
	}
	api.call(http.MethodPost, "/api/setup/transfer/start", wizardToken, nil)
	if v := api.wait(wizardToken); v.State != stateDone {
		t.Fatalf("retry ended in %+v", v)
	}
	if !old.moving.Moving() || old.moving.MovedTo() != newURL {
		t.Errorf("after the retry: moving %v, moved to %q", old.moving.Moving(), old.moving.MovedTo())
	}
}

func waitFor(t *testing.T, what string, ok func() bool) {
	t.Helper()
	deadline := time.Now().Add(30 * time.Second)
	for !ok() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// A stream that stops without a word, from a new server that is gone for
// good, leaves move mode on until the deadline; an admin can cancel sooner.
func TestSilentFailureEndsMoveModeAtTheDeadline(t *testing.T) {
	old := newOldMaster(t)
	ctx := t.Context()
	code := old.code(t)
	// The new server takes the stream, then disappears.
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, old.srv.URL+"/api/transfer/stream", nil)
	req.Header.Set("Authorization", "Bearer "+code.Secret)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = io.CopyN(io.Discard, resp.Body, 100)
	_ = resp.Body.Close()
	if !old.moving.Moving() {
		t.Fatal("the stream didn't start move mode")
	}

	old.sender.Sweep(ctx)
	if !old.moving.Moving() {
		t.Fatal("move mode ended before the deadline")
	}
	// The old server may still be writing the export into the closed
	// connection's buffers; once done it sets a new deadline. Wait for it,
	// so that deadline isn't the one moved below.
	for deadline := time.Now().Add(5 * time.Second); old.state(t).State == sendSending && time.Now().Before(deadline); {
		time.Sleep(10 * time.Millisecond)
	}
	exec(t, old.pool, `UPDATE transfer_code SET deadline = now() - interval '1 second'`)
	old.sender.Sweep(ctx)
	if old.moving.Moving() {
		t.Error("move mode outlived the deadline")
	}
	if s := old.state(t); s.State != sendFailed {
		t.Errorf("state = %+v, want failed", s)
	}
	// A later move an admin starts by hand is left alone.
	if _, err := old.moving.Start(ctx); err != nil {
		t.Fatal(err)
	}
	old.sender.Sweep(ctx)
	if !old.moving.Moving() {
		t.Error("the sweep ended a move it didn't start")
	}
}

func TestCancellingTheMoveFailsTheTransfer(t *testing.T) {
	old := newOldMaster(t)
	ctx := t.Context()
	code := old.code(t)
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, old.srv.URL+"/api/transfer/stream", nil)
	req.Header.Set("Authorization", "Bearer "+code.Secret)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = io.Copy(io.Discard, resp.Body)
	_ = resp.Body.Close()
	if s := old.state(t); s.State != sendWaiting || s.Deadline == nil {
		t.Fatalf("after the stream: %+v", s)
	}

	// The admin cancels the move on the move card.
	if err := old.moving.Cancel(ctx); err != nil {
		t.Fatal(err)
	}
	old.sender.Sweep(ctx)
	if s := old.state(t); s.State != sendFailed || s.Error != "the move was cancelled" {
		t.Errorf("state = %+v", s)
	}
	// The new server's late report is refused.
	body, _ := json.Marshal(report{OK: true, NewURL: newURL})
	req, _ = http.NewRequestWithContext(ctx, http.MethodPost, old.srv.URL+"/api/transfer/report", bytes.NewReader(body))
	req.Header.Set("Authorization", "Bearer "+code.Secret)
	resp, err = http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusConflict {
		t.Errorf("late report = %d, want 409", resp.StatusCode)
	}
	if old.moving.Moving() {
		t.Error("the late report started the move again")
	}
}

// withoutCiphertext blanks what each server encrypts under its own key, so
// two copies of a table compare equal: push tokens, status page passwords,
// and the secret paths of configs, which the export's secrets hold in plain
// text.
func withoutCiphertext(t *testing.T, rows [][]string, secrets Secrets) [][]string {
	t.Helper()
	if len(rows) == 0 {
		return rows
	}
	paths := map[string][]string{}
	for _, m := range secrets.Monitors {
		for p := range m.Config {
			paths[strconv.FormatInt(m.ID, 10)] = append(paths[strconv.FormatInt(m.ID, 10)], p)
		}
	}
	for _, c := range secrets.Channels {
		for p := range c.Config {
			paths["c"+strconv.FormatInt(c.ID, 10)] = append(paths["c"+strconv.FormatInt(c.ID, 10)], p)
		}
	}
	header := rows[0]
	isChannel := slices.Contains(header, "is_default")
	isPagePassword := slices.Contains(header, "status_page_id") && slices.Contains(header, "password")
	out := [][]string{header}
	for _, row := range rows[1:] {
		row = slices.Clone(row)
		for i, col := range header {
			switch col {
			case "push_token":
				row[i] = ""
			case "password":
				if isPagePassword {
					row[i] = ""
				}
			case "config":
				key := row[0]
				if isChannel {
					key = "c" + key
				}
				var v map[string]any
				if err := json.Unmarshal([]byte(row[i]), &v); err != nil {
					t.Fatalf("config %s: %v", row[i], err)
				}
				for _, p := range paths[key] {
					dropPath(v, strings.Split(p, "."))
				}
				b, _ := json.Marshal(v)
				row[i] = string(b)
			}
		}
		out = append(out, row)
	}
	return out
}

func dropPath(v map[string]any, path []string) {
	if len(path) == 1 {
		delete(v, path[0])
		return
	}
	if next, ok := v[path[0]].(map[string]any); ok {
		dropPath(next, path[1:])
	}
}
