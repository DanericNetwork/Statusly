package main

import (
	"bytes"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/DanericNetwork/statusly/backend/internal/database"
	"github.com/DanericNetwork/statusly/backend/internal/dbtest"
	"github.com/DanericNetwork/statusly/backend/internal/server"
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
