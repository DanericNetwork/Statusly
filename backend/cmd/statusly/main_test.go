package main

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/DanericNetwork/statusly/backend/internal/crypt"
	"github.com/DanericNetwork/statusly/backend/internal/database"
	"github.com/DanericNetwork/statusly/backend/internal/dbtest"
	"github.com/DanericNetwork/statusly/backend/internal/server"
	"github.com/DanericNetwork/statusly/backend/internal/settings"
)

func env(vars map[string]string) func(string) string {
	return func(k string) string { return vars[k] }
}

func TestHealthcheck(t *testing.T) {
	ok := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/healthz" {
			http.NotFound(w, r)
		}
	}))
	defer ok.Close()
	failing := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer failing.Close()
	// A listener that was closed leaves a port where nothing answers.
	gone := httptest.NewServer(http.NotFoundHandler())
	goneAddr := gone.Listener.Addr().String()
	gone.Close()

	tests := []struct {
		name string
		addr string
		want int
	}{
		{"server up", ok.Listener.Addr().String(), 0},
		{"server unhealthy", failing.Listener.Addr().String(), 1},
		{"server down", goneAddr, 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var stderr bytes.Buffer
			got := run([]string{"healthcheck"}, env(map[string]string{"LISTEN_ADDR": tt.addr}), &bytes.Buffer{}, &stderr)
			if got != tt.want {
				t.Errorf("exit code = %d, want %d (stderr: %s)", got, tt.want, stderr.String())
			}
		})
	}
}

func TestHealthzURL(t *testing.T) {
	tests := []struct {
		addr    string
		want    string
		wantErr bool
	}{
		{":8080", "http://127.0.0.1:8080/healthz", false},
		{"0.0.0.0:9000", "http://127.0.0.1:9000/healthz", false},
		{"[::]:9000", "http://127.0.0.1:9000/healthz", false},
		{"10.0.0.5:8080", "http://10.0.0.5:8080/healthz", false},
		{"[::1]:8080", "http://[::1]:8080/healthz", false},
		{"8080", "", true},
		{"localhost:", "", true},
	}
	for _, tt := range tests {
		got, err := healthzURL(tt.addr)
		if (err != nil) != tt.wantErr || got != tt.want {
			t.Errorf("healthzURL(%q) = %q, %v; want %q, error %v", tt.addr, got, err, tt.want, tt.wantErr)
		}
	}
}

func TestRunArguments(t *testing.T) {
	tests := []struct {
		name       string
		args       []string
		vars       map[string]string
		want       int
		wantStdout string
	}{
		{"no command", nil, nil, 2, ""},
		{"unknown command", []string{"nope"}, nil, 2, ""},
		{"version", []string{"version"}, nil, 0, "dev\n"},
		{"bad log level", []string{"version"}, map[string]string{"LOG_LEVEL": "loud"}, 2, ""},
		{"log level", []string{"version"}, map[string]string{"LOG_LEVEL": "debug"}, 0, "dev\n"},
		{"agent without a command", []string{"agent"}, nil, 2, ""},
		{"unknown agent command", []string{"agent", "nope"}, nil, 2, ""},
		{"enroll with an extra argument", []string{"agent", "enroll", "--master", "https://status.example.com", "extra"}, nil, 2, ""},
		{"bad buffer limit", []string{"agent", "run"}, map[string]string{"STATUSLY_AGENT_BUFFER_MB": "0"}, 2, ""},
		{"export without --out", []string{"export"}, nil, 2, ""},
		{"export with an extra argument", []string{"export", "--out", "x.statusly", "extra"}, nil, 2, ""},
		{"export with a short passphrase", []string{"export", "--out", "x.statusly"}, map[string]string{
			"APP_SECRET_KEY": base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{1}, 32)), "STATUSLY_EXPORT_PASSPHRASE": "short",
		}, 1, ""},
		{"import without a file", []string{"import"}, nil, 2, ""},
		{"import with two files", []string{"import", "a.statusly", "b.statusly"}, nil, 2, ""},
		{"import with a flag", []string{"import", "--yes"}, nil, 2, ""},
		{"import without a key", []string{"import", "x.statusly"}, nil, 1, ""},
		{"agent healthcheck without a running agent", []string{"agent", "healthcheck"},
			map[string]string{"STATUSLY_AGENT_STATE_DIR": "/nonexistent/statusly-agent"}, 1, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var stdout, stderr bytes.Buffer
			if got := run(tt.args, env(tt.vars), &stdout, &stderr); got != tt.want {
				t.Errorf("exit code = %d, want %d (stderr: %s)", got, tt.want, stderr.String())
			}
			if tt.wantStdout != "" && stdout.String() != tt.wantStdout {
				t.Errorf("stdout = %q, want %q", stdout.String(), tt.wantStdout)
			}
		})
	}
}

func TestMergeRoutes(t *testing.T) {
	h := http.NotFoundHandler()
	got := mergeRoutes(
		map[string]http.Handler{"GET /api/a": h},
		map[string]http.Handler{"GET /api/b": h, "POST /api/b": h},
	)
	if len(got) != 3 {
		var keys []string
		for k := range got {
			keys = append(keys, k)
		}
		t.Errorf("merged routes = %s, want 3", strings.Join(keys, ", "))
	}
}

// TestReadyzFollowsPostgres wires /readyz to a real pool, as serve does.
func TestReadyzFollowsPostgres(t *testing.T) {
	readyz := func(pool *pgxpool.Pool) int {
		srv := server.New(server.Config{
			Version: "test",
			Logger:  slog.New(slog.NewTextHandler(io.Discard, nil)),
			Ready:   pool.Ping,
		}, nil)
		rec := httptest.NewRecorder()
		srv.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/readyz", http.NoBody))
		return rec.Code
	}

	t.Run("down", func(t *testing.T) {
		// A port that was free a moment ago: nothing answers there.
		ln, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		addr := ln.Addr().String()
		_ = ln.Close()

		pool, err := database.Open(t.Context(), env(map[string]string{
			"DATABASE_URL": "postgres://statusly@" + addr + "/statusly?connect_timeout=1",
		}))
		if err != nil {
			t.Fatal(err)
		}
		defer pool.Close()
		if code := readyz(pool); code != http.StatusServiceUnavailable {
			t.Errorf("status = %d, want 503", code)
		}
	})

	t.Run("up", func(t *testing.T) {
		if code := readyz(dbtest.EmptyDB(t)); code != http.StatusOK {
			t.Errorf("status = %d, want 200", code)
		}
	})
}

// Acceptance: serve exits with a clear error when APP_SECRET_KEY is missing
// or malformed, before it touches the database.
func TestServeRefusesBadKey(t *testing.T) {
	tests := []struct {
		name, key, want string
	}{
		{"missing", "", "APP_SECRET_KEY is not set"},
		{"malformed", "too-short", "APP_SECRET_KEY is not valid base64"},
		{"wrong size", base64.StdEncoding.EncodeToString([]byte("sixteen bytes!!!")), "APP_SECRET_KEY is 16 bytes, want 32"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var stderr bytes.Buffer
			code := run([]string{"serve"}, env(map[string]string{"APP_SECRET_KEY": tt.key}), io.Discard, &stderr)
			if code != 1 || !strings.Contains(stderr.String(), tt.want) {
				t.Errorf("exit %d, stderr %s; want 1 and %q", code, stderr.String(), tt.want)
			}
		})
	}
}

func testBox(t *testing.T, fill byte) *crypt.Box {
	t.Helper()
	box, err := crypt.New(bytes.Repeat([]byte{fill}, crypt.KeySize))
	if err != nil {
		t.Fatal(err)
	}
	return box
}

// Acceptance: serve refuses a key other than the one the database was set
// up with.
func TestLoadSettingsRefusesWrongKey(t *testing.T) {
	pool := dbtest.EmptyDB(t)
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	if _, err := loadSettings(t.Context(), pool, testBox(t, 1), new(slog.LevelVar), env(nil), logger); err != nil {
		t.Fatal(err)
	}
	_, err := loadSettings(t.Context(), pool, testBox(t, 2), new(slog.LevelVar), env(nil), logger)
	if !errors.Is(err, crypt.ErrDecrypt) {
		t.Fatalf("error = %v, want ErrDecrypt", err)
	}
}

func TestLogLevelFollowsSetting(t *testing.T) {
	pool := dbtest.EmptyDB(t)
	level := new(slog.LevelVar)
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	cfg, err := loadSettings(t.Context(), pool, testBox(t, 1), level, env(nil), logger)
	if err != nil {
		t.Fatal(err)
	}
	if level.Level() != slog.LevelInfo {
		t.Errorf("level = %s, want INFO", level.Level())
	}
	if err := cfg.Set(t.Context(), settings.LogLevel.Name(), json.RawMessage(`"debug"`)); err != nil {
		t.Fatal(err)
	}
	if level.Level() != slog.LevelDebug {
		t.Errorf("level = %s after the change, want DEBUG", level.Level())
	}
}
