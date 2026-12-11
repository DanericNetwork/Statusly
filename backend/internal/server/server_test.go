package server

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func newTestServer(t *testing.T, ready ReadyFunc, routes map[string]http.Handler) (*Server, *bytes.Buffer) {
	t.Helper()
	var logs bytes.Buffer
	logger := slog.New(slog.NewJSONHandler(&logs, &slog.HandlerOptions{Level: slog.LevelInfo}))
	return New(Config{Version: "test", Ready: ready, Logger: logger}, routes), &logs
}

func TestProbes(t *testing.T) {
	down := func(context.Context) error { return errors.New("connection refused") }
	up := func(context.Context) error { return nil }

	tests := []struct {
		name       string
		ready      ReadyFunc
		path       string
		wantStatus int
		wantBody   map[string]string
	}{
		{"healthz", nil, "/healthz", 200, map[string]string{"status": "ok", "version": "test"}},
		{"healthz ignores dependencies", down, "/healthz", 200, map[string]string{"status": "ok", "version": "test"}},
		{"readyz without check", nil, "/readyz", 200, map[string]string{"status": "ok"}},
		{"readyz up", up, "/readyz", 200, map[string]string{"status": "ok"}},
		{"readyz down", down, "/readyz", 503, map[string]string{"error": "not ready"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s, _ := newTestServer(t, tt.ready, nil)
			rec := httptest.NewRecorder()
			s.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, tt.path, http.NoBody))

			if rec.Code != tt.wantStatus {
				t.Fatalf("status = %d, want %d", rec.Code, tt.wantStatus)
			}
			if ct := rec.Header().Get("Content-Type"); !strings.HasPrefix(ct, "application/json") {
				t.Errorf("Content-Type = %q, want JSON", ct)
			}
			var got map[string]string
			if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
				t.Fatalf("body %q: %v", rec.Body, err)
			}
			if len(got) != len(tt.wantBody) {
				t.Fatalf("body = %v, want %v", got, tt.wantBody)
			}
			for k, v := range tt.wantBody {
				if got[k] != v {
					t.Errorf("body[%q] = %q, want %q", k, got[k], v)
				}
			}
		})
	}
}

func TestRoutesAreRegistered(t *testing.T) {
	routes := map[string]http.Handler{
		"GET /api/items/{id}": http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			writeJSON(w, http.StatusOK, map[string]string{"id": r.PathValue("id")})
		}),
	}
	s, _ := newTestServer(t, nil, routes)

	tests := []struct {
		method, path string
		wantStatus   int
	}{
		{http.MethodGet, "/api/items/42", http.StatusOK},
		{http.MethodPost, "/api/items/42", http.StatusMethodNotAllowed},
		{http.MethodGet, "/api/other", http.StatusNotFound},
	}
	for _, tt := range tests {
		rec := httptest.NewRecorder()
		s.Handler().ServeHTTP(rec, httptest.NewRequest(tt.method, tt.path, http.NoBody))
		if rec.Code != tt.wantStatus {
			t.Errorf("%s %s: status = %d, want %d", tt.method, tt.path, rec.Code, tt.wantStatus)
		}
	}
}

func TestWriteError(t *testing.T) {
	tests := []struct {
		name string
		err  apiError
		want string
	}{
		{"message only", apiError{Error: "not found"}, `{"error":"not found"}`},
		{"fields", apiError{Error: "invalid input", Fields: map[string]string{"email": "required"}}, `{"error":"invalid input","fields":{"email":"required"}}`},
		{"code", apiError{Error: "limit reached", Code: "limit_reached"}, `{"error":"limit reached","code":"limit_reached"}`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rec := httptest.NewRecorder()
			writeError(rec, http.StatusBadRequest, tt.err)
			if rec.Code != http.StatusBadRequest {
				t.Errorf("status = %d, want 400", rec.Code)
			}
			if got := strings.TrimSpace(rec.Body.String()); got != tt.want {
				t.Errorf("body = %s, want %s", got, tt.want)
			}
		})
	}
}

func TestRequestLog(t *testing.T) {
	routes := map[string]http.Handler{
		"POST /api/things": http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			writeError(w, http.StatusTeapot, apiError{Error: "no"})
		}),
	}
	s, logs := newTestServer(t, nil, routes)

	// Probes log at debug, so at info level they leave no line.
	s.Handler().ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/healthz", http.NoBody))
	s.Handler().ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/readyz", http.NoBody))
	if logs.Len() != 0 {
		t.Fatalf("probes logged at info: %s", logs)
	}

	s.Handler().ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodPost, "/api/things", http.NoBody))
	lines := strings.Split(strings.TrimSpace(logs.String()), "\n")
	if len(lines) != 1 {
		t.Fatalf("got %d log lines, want 1: %s", len(lines), logs)
	}
	var entry map[string]any
	if err := json.Unmarshal([]byte(lines[0]), &entry); err != nil {
		t.Fatalf("log line is not JSON: %v", err)
	}
	if entry["msg"] != "request" || entry["method"] != "POST" || entry["path"] != "/api/things" || entry["status"] != float64(http.StatusTeapot) {
		t.Errorf("log line = %v", entry)
	}
}

func TestServeStopsOnCancel(t *testing.T) {
	s, _ := newTestServer(t, nil, nil)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() { done <- s.Serve(ctx, ln) }()

	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, "http://"+ln.Addr().String()+"/healthz", http.NoBody)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = io.Copy(io.Discard, resp.Body)
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want 200", resp.StatusCode)
	}

	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("Serve returned %v, want nil", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Serve did not stop after cancel")
	}
}

func TestGateWrapsEveryRouteInsideTheLog(t *testing.T) {
	var logs bytes.Buffer
	logger := slog.New(slog.NewJSONHandler(&logs, &slog.HandlerOptions{Level: slog.LevelInfo}))
	gate := func(http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			writeError(w, http.StatusServiceUnavailable, apiError{Error: "gated"})
		})
	}
	h := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusOK) })
	s := New(Config{Version: "test", Logger: logger, Gate: gate}, map[string]http.Handler{"GET /api/a": h})

	rec := httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/a", http.NoBody))
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want 503", rec.Code)
	}
	if !strings.Contains(logs.String(), `"status":503`) {
		t.Errorf("the gate's answer was not logged: %s", logs.String())
	}
}
