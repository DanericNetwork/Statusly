package httpcheck

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"log/slog"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/DanericNetwork/statusly/backend/internal/check"
)

var discard = slog.New(slog.NewTextHandler(io.Discard, nil))

// run validates cfg and checks it the way the check engine does.
func run(t *testing.T, c *Checker, cfg map[string]any, timeout time.Duration) check.Result {
	t.Helper()
	raw, err := json.Marshal(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if err := c.Validate(raw); err != nil {
		t.Fatalf("Validate(%s): %v", raw, err)
	}
	return check.Run(t.Context(), c, raw, timeout, discard)
}

// target serves the pages the checks request.
func target(t *testing.T) *httptest.Server {
	t.Helper()
	mux := http.NewServeMux()
	mux.HandleFunc("/ok", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, "all good here")
	})
	mux.HandleFunc("/status/{code}", func(w http.ResponseWriter, r *http.Request) {
		code, _ := strconv.Atoi(r.PathValue("code"))
		w.WriteHeader(code)
	})
	mux.HandleFunc("/redirect/{n}", func(w http.ResponseWriter, r *http.Request) {
		n, _ := strconv.Atoi(r.PathValue("n"))
		if n == 0 {
			_, _ = io.WriteString(w, "arrived")
			return
		}
		http.Redirect(w, r, fmt.Sprintf("/redirect/%d", n-1), http.StatusFound)
	})
	mux.HandleFunc("/loop/a", func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, "/loop/b", http.StatusFound) })
	mux.HandleFunc("/loop/b", func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, "/loop/a", http.StatusFound) })
	mux.HandleFunc("/json", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"status": "ok", "version": 1.0, "tags": ["eu", "prod"],
			"data": {"items": [{"name": "db", "up": true, "lag": null}]}}`)
	})
	mux.HandleFunc("/text", func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, "status: ok") })
	mux.HandleFunc("/big", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, strings.Repeat("a", MaxBody)+"needle")
	})
	mux.HandleFunc("/bigjson", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, `{"status": "ok", "pad": "`+strings.Repeat("a", MaxBody)+`"}`)
	})
	mux.HandleFunc("/hangup", func(w http.ResponseWriter, _ *http.Request) {
		conn, _, err := http.NewResponseController(w).Hijack()
		if err == nil {
			_ = conn.Close()
		}
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv
}

func TestCheck(t *testing.T) {
	srv := target(t)
	c := New("test")
	refused := httptest.NewServer(http.NotFoundHandler())
	refused.Close()

	tests := []struct {
		name    string
		path    string // on srv, or a full URL
		cfg     map[string]any
		status  check.Status
		message string
	}{
		{"ok", "/ok", nil, check.Up, "status 200"},
		{"server error", "/status/503", nil, check.Down, "status 503"},
		{"not found", "/status/404", nil, check.Down, "status 404"},
		{"accepted code", "/status/404", map[string]any{"accepted_statuses": []string{"200-299", "404"}}, check.Up, "status 404"},
		{"accepted range", "/status/503", map[string]any{"accepted_statuses": []string{"500-599"}}, check.Up, "status 503"},
		{"outside the accepted range", "/status/204", map[string]any{"accepted_statuses": []string{"200"}}, check.Down, "status 204"},

		{"redirects are followed", "/redirect/3", nil, check.Up, "status 200"},
		{"10 redirects", "/redirect/10", nil, check.Up, "status 200"},
		{"11 redirects", "/redirect/11", nil, check.Down, "more than 10 redirects"},
		{"redirect loop", "/loop/a", nil, check.Down, "redirect loop at " + srv.URL + "/loop/a"},
		{"redirect not followed", "/redirect/1", map[string]any{"follow_redirects": false}, check.Down, "status 302"},
		{"redirect not followed, accepted", "/redirect/1",
			map[string]any{"follow_redirects": false, "accepted_statuses": []string{"300-399"}}, check.Up, "status 302"},

		{"keyword found", "/ok", map[string]any{"keyword": map[string]any{"value": "good"}}, check.Up, "status 200"},
		{"keyword not found", "/ok", map[string]any{"keyword": map[string]any{"value": "Good"}}, check.Down, `keyword "Good" not found`},
		{"absent keyword found", "/ok", map[string]any{"keyword": map[string]any{"value": "good", "absent": true}}, check.Down, `keyword "good" found`},
		{"absent keyword not found", "/ok", map[string]any{"keyword": map[string]any{"value": "error", "absent": true}}, check.Up, "status 200"},
		{"keyword past the first MB", "/big", map[string]any{"keyword": map[string]any{"value": "needle"}}, check.Down, `keyword "needle" not found`},
		{"status before keyword", "/status/500", map[string]any{"keyword": map[string]any{"value": "x"}}, check.Down, "status 500"},

		{"JSON equals", "/json", jsonCfg("status", "", "ok"), check.Up, "status 200"},
		{"JSON differs", "/json", jsonCfg("$.status", "equals", "down"), check.Down, `JSON path "$.status" is "ok", not "down"`},
		{"JSON number", "/json", jsonCfg("version", "", "1"), check.Up, "status 200"},
		{"JSON number differs", "/json", jsonCfg("version", "", "2"), check.Down, `JSON path "version" is 1.0, not "2"`},
		{"JSON in an array", "/json", jsonCfg("data.items[0].up", "", "true"), check.Up, "status 200"},
		{"JSON index as a step", "/json", jsonCfg("data.items.0.name", "", "db"), check.Up, "status 200"},
		{"JSON null", "/json", jsonCfg("data.items[0].lag", "", "null"), check.Up, "status 200"},
		{"JSON string contains", "/json", jsonCfg("status", "contains", "o"), check.Up, "status 200"},
		{"JSON array contains", "/json", jsonCfg("tags", "contains", "prod"), check.Up, "status 200"},
		{"JSON array lacks", "/json", jsonCfg("tags", "contains", "pro"), check.Down, `JSON path "tags" doesn't contain "pro"`},
		{"JSON path missing", "/json", jsonCfg("data.nope", "", "x"), check.Down, `JSON path "data.nope" not found`},
		{"JSON index out of range", "/json", jsonCfg("data.items[1].name", "", "db"), check.Down, `JSON path "data.items[1].name" not found`},
		{"JSON path through a string", "/json", jsonCfg("status.x", "", "ok"), check.Down, `JSON path "status.x" not found`},
		{"not JSON", "/text", jsonCfg("status", "", "ok"), check.Down, "body is not JSON"},
		{"JSON over 1 MB", "/bigjson", jsonCfg("status", "", "ok"), check.Down, "body is over 1 MB, too large for the JSON check"},

		{"connection refused", refused.URL, nil, check.Down, "connection refused"},
		{"hang-up", "/hangup", nil, check.Down, "the server closed the connection without an answer"},
		{"unknown host", "http://statusly-test.invalid/", nil, check.Down, "DNS: no such host statusly-test.invalid"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg := map[string]any{"url": tt.path}
			if strings.HasPrefix(tt.path, "/") {
				cfg["url"] = srv.URL + tt.path
			}
			for k, v := range tt.cfg {
				cfg[k] = v
			}
			got := run(t, c, cfg, 5*time.Second)
			if got.Status != tt.status || got.Message != tt.message {
				t.Errorf("got %s %q, want %s %q", got.Status, got.Message, tt.status, tt.message)
			}
		})
	}
}

func jsonCfg(path, op, value string) map[string]any {
	return map[string]any{"json": map[string]any{"path": path, "op": op, "value": value}}
}

// The request carries the configured method, headers, body and basic auth,
// and a User-Agent that names Statusly and its version.
func TestRequest(t *testing.T) {
	type seen struct {
		method, ua, test, host, body, user, pass string
		auth                                     bool
	}
	got := make(chan seen, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		user, pass, auth := r.BasicAuth()
		got <- seen{r.Method, r.UserAgent(), r.Header.Get("X-Test"), r.Host, string(body), user, pass, auth}
	}))
	t.Cleanup(srv.Close)

	tests := []struct {
		name string
		cfg  map[string]any
		want seen
	}{
		{"defaults", map[string]any{}, seen{method: "GET", ua: "Statusly/1.2.3", host: hostOf(srv.URL)}},
		{"everything", map[string]any{
			"method":     "post",
			"headers":    map[string]string{"X-Test": "yes", "Host": "status.example"},
			"body":       `{"ping": true}`,
			"basic_auth": map[string]string{"username": "ada", "password": "s3cret"},
		}, seen{method: "POST", ua: "Statusly/1.2.3", test: "yes", host: "status.example", body: `{"ping": true}`, user: "ada", pass: "s3cret", auth: true}},
		{"own User-Agent", map[string]any{"headers": map[string]string{"user-agent": "probe/1"}},
			seen{method: "GET", ua: "probe/1", host: hostOf(srv.URL)}},
		{"empty basic auth sends none", map[string]any{"basic_auth": map[string]string{}},
			seen{method: "GET", ua: "Statusly/1.2.3", host: hostOf(srv.URL)}},
	}
	c := New("1.2.3")
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tt.cfg["url"] = srv.URL
			if res := run(t, c, tt.cfg, 5*time.Second); res.Status != check.Up {
				t.Fatalf("check: %+v", res)
			}
			if s := <-got; s != tt.want {
				t.Errorf("server saw %+v, want %+v", s, tt.want)
			}
		})
	}
}

func hostOf(raw string) string {
	u, _ := url.Parse(raw)
	return u.Host
}

// A slow server fails with a clear message once the timeout passes, whether
// it is slow to answer or slow to send the body.
func TestTimeout(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/body" {
			w.WriteHeader(http.StatusOK)
			_, _ = io.WriteString(w, "partial")
			_ = http.NewResponseController(w).Flush()
		}
		select {
		case <-r.Context().Done():
		case <-time.After(5 * time.Second):
		}
	}))
	t.Cleanup(srv.Close)
	c := New("test")
	tests := []struct {
		name, path string
		cfg        map[string]any
		want       string
	}{
		{"slow answer", "/", nil, "timed out after 200ms"},
		{"slow body", "/body", map[string]any{"keyword": map[string]any{"value": "ok"}}, "timed out after 200ms while reading the body"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg := map[string]any{"url": srv.URL + tt.path}
			for k, v := range tt.cfg {
				cfg[k] = v
			}
			start := time.Now()
			got := run(t, c, cfg, 200*time.Millisecond)
			if took := time.Since(start); took > time.Second {
				t.Errorf("took %v with a 200ms timeout", took)
			}
			if got.Status != check.Down || got.Message != tt.want {
				t.Errorf("got %s %q, want down %q", got.Status, got.Message, tt.want)
			}
		})
	}
}

func TestTLS(t *testing.T) {
	ok := http.HandlerFunc(func(http.ResponseWriter, *http.Request) {})
	// The servers log every refused handshake; those are what is tested.
	quiet := log.New(io.Discard, "", 0)
	good := httptest.NewUnstartedServer(ok)
	good.Config.ErrorLog = quiet
	good.StartTLS()
	t.Cleanup(good.Close)
	expired := httptest.NewUnstartedServer(ok)
	expired.Config.ErrorLog = quiet
	expired.TLS = &tls.Config{Certificates: []tls.Certificate{expiredCert(t)}}
	expired.StartTLS()
	t.Cleanup(expired.Close)
	plain := httptest.NewServer(ok)
	t.Cleanup(plain.Close)

	trusting := x509.NewCertPool()
	trusting.AddCert(good.Certificate())
	trusting.AddCert(expired.Certificate())
	trusted := newChecker("test", trusting)
	system := New("test")

	tests := []struct {
		name    string
		c       *Checker
		url     string
		ignore  bool
		status  check.Status
		message string
	}{
		{"valid", trusted, good.URL, false, check.Up, "status 200"},
		{"unknown authority", system, good.URL, false, check.Down, "TLS: certificate signed by an unknown authority"},
		{"unknown authority ignored", system, good.URL, true, check.Up, "status 200"},
		{"wrong host", trusted, strings.Replace(good.URL, "127.0.0.1", "localhost", 1), false, check.Down,
			"TLS: certificate is not valid for localhost"},
		{"expired", trusted, expired.URL, false, check.Down, "TLS: certificate expired"},
		{"expired ignored", trusted, expired.URL, true, check.Up, "status 200"},
		{"no TLS", trusted, strings.Replace(plain.URL, "http:", "https:", 1), false, check.Down,
			"TLS: the server didn't answer with TLS"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := run(t, tt.c, map[string]any{"url": tt.url, "ignore_tls_errors": tt.ignore}, 5*time.Second)
			if got.Status != tt.status || got.Message != tt.message {
				t.Errorf("got %s %q, want %s %q", got.Status, got.Message, tt.status, tt.message)
			}
		})
	}
}

// expiredCert is a self-signed certificate for 127.0.0.1 that expired
// yesterday.
func expiredCert(t *testing.T) tls.Certificate {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{
		SerialNumber:          big.NewInt(1),
		Subject:               pkix.Name{CommonName: "expired"},
		NotBefore:             time.Now().Add(-48 * time.Hour),
		NotAfter:              time.Now().Add(-24 * time.Hour),
		IPAddresses:           []net.IP{net.IPv4(127, 0, 0, 1)},
		KeyUsage:              x509.KeyUsageDigitalSignature | x509.KeyUsageCertSign,
		ExtKeyUsage:           []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		BasicConstraintsValid: true,
		IsCA:                  true,
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key}
}

func TestValidate(t *testing.T) {
	tests := []struct {
		name   string
		config string
		field  string // the one field in error; "" for valid
		whole  string // a part of a whole-config error
	}{
		{"minimal", `{"url": "https://example.com"}`, "", ""},
		{"everything", `{"url": "http://example.com:8080/health?x=1", "method": "post", "headers": {"Accept": "application/json"},
			"body": "{}", "follow_redirects": false, "accepted_statuses": ["200-299", " 301 "], "ignore_tls_errors": true,
			"basic_auth": {"username": "ada", "password": "pw"}, "keyword": {"value": "ok", "absent": true},
			"json": {"path": "$.data[0].status", "op": "contains", "value": "ok"}}`, "", ""},
		{"no url", `{}`, "url", ""},
		{"not http", `{"url": "ftp://example.com"}`, "url", ""},
		{"no host", `{"url": "https://"}`, "url", ""},
		{"credentials in the url", `{"url": "https://ada:pw@example.com"}`, "url", ""},
		{"url too long", `{"url": "https://example.com/` + strings.Repeat("a", maxURL) + `"}`, "url", ""},
		{"unknown method", `{"url": "https://example.com", "method": "TRACE"}`, "method", ""},
		{"bad header name", `{"url": "https://example.com", "headers": {"X Test": "1"}}`, "headers", ""},
		{"header with a line break", `{"url": "https://example.com", "headers": {"X-Test": "a\r\nb"}}`, "headers", ""},
		{"header twice", `{"url": "https://example.com", "headers": {"accept": "a", "Accept": "b"}}`, "headers", ""},
		{"body too large", `{"url": "https://example.com", "body": "` + strings.Repeat("a", maxRequestBody+1) + `"}`, "body", ""},
		{"no accepted status", `{"url": "https://example.com", "accepted_statuses": []}`, "accepted_statuses", ""},
		{"status out of range", `{"url": "https://example.com", "accepted_statuses": ["200-600"]}`, "accepted_statuses", ""},
		{"range backwards", `{"url": "https://example.com", "accepted_statuses": ["299-200"]}`, "accepted_statuses", ""},
		{"status not a number", `{"url": "https://example.com", "accepted_statuses": ["2xx"]}`, "accepted_statuses", ""},
		{"empty keyword", `{"url": "https://example.com", "keyword": {"value": ""}}`, "keyword.value", ""},
		{"keyword on HEAD", `{"url": "https://example.com", "method": "HEAD", "keyword": {"value": "ok"}}`, "keyword.value", ""},
		{"empty JSON path", `{"url": "https://example.com", "json": {"path": "", "value": "ok"}}`, "json.path", ""},
		{"empty JSON step", `{"url": "https://example.com", "json": {"path": "a..b", "value": "ok"}}`, "json.path", ""},
		{"bad JSON index", `{"url": "https://example.com", "json": {"path": "a[x]", "value": "ok"}}`, "json.path", ""},
		{"unclosed JSON index", `{"url": "https://example.com", "json": {"path": "a[0", "value": "ok"}}`, "json.path", ""},
		{"JSON on HEAD", `{"url": "https://example.com", "method": "HEAD", "json": {"path": "a", "value": "ok"}}`, "json.path", ""},
		{"unknown JSON op", `{"url": "https://example.com", "json": {"path": "a", "op": "like", "value": "ok"}}`, "json.op", ""},
		{"url not text", `{"url": 5}`, "url", ""},
		{"password not text", `{"url": "https://example.com", "basic_auth": {"password": 5}}`, "basic_auth.password", ""},
		{"unknown setting", `{"url": "https://example.com", "timeout": 5}`, "", `unknown setting "timeout"`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := (&Checker{}).Validate(json.RawMessage(tt.config))
			fe, isFields := errors.AsType[check.FieldErrors](err)
			switch {
			case tt.field == "" && tt.whole == "":
				if err != nil {
					t.Errorf("Validate: %v", err)
				}
			case tt.whole != "":
				if err == nil || isFields || !strings.Contains(err.Error(), tt.whole) {
					t.Errorf("Validate = %v, want an error about %q", err, tt.whole)
				}
			default:
				if _, ok := fe[tt.field]; !ok || len(fe) != 1 {
					t.Errorf("Validate = %v, want only %s", err, tt.field)
				}
			}
		})
	}
}
