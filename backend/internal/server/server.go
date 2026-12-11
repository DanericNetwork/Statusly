// Package server owns the HTTP server: the health probes, the request log,
// the middleware that wraps every route and a clean shutdown on SIGTERM.
//
// Area packages never start their own server. They hand their routes to New
// as a map keyed by ServeMux pattern, so every route gets the same logging,
// timeouts and middleware.
package server

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"time"
)

const (
	// readHeaderTimeout stops slow clients from holding a connection open
	// while they trickle in headers (Slowloris).
	readHeaderTimeout = 10 * time.Second

	// idleTimeout closes keep-alive connections nobody uses any more.
	idleTimeout = 2 * time.Minute

	// shutdownTimeout is how long open requests get to finish after SIGTERM.
	// It stays below the 30 s stop_grace_period in docker compose, so Docker
	// never has to kill the process.
	shutdownTimeout = 20 * time.Second
)

// ReadyFunc reports whether the server's dependencies can be reached.
// /readyz answers 503 when it returns an error.
type ReadyFunc func(ctx context.Context) error

// Config holds what the server needs to start.
type Config struct {
	// Addr is the address to listen on, for example ":8080".
	Addr string
	// Version is reported by /healthz, so a deploy can be checked.
	Version string
	// Ready checks the dependencies for /readyz. Nil means always ready.
	Ready ReadyFunc
	// Logger receives one line per request. Nil means slog.Default().
	Logger *slog.Logger
	// Gate wraps every route, the probes included, inside the request log.
	// The setup gate goes here. Nil means no gate.
	Gate func(http.Handler) http.Handler
}

// Server serves the API routes and the health probes.
type Server struct {
	cfg     Config
	log     *slog.Logger
	handler http.Handler
}

// New builds a server with the probes and the given routes. Each key of routes
// is a ServeMux pattern such as "GET /api/items/{id}".
func New(cfg Config, routes map[string]http.Handler) *Server {
	s := &Server{cfg: cfg, log: cfg.Logger}
	if s.log == nil {
		s.log = slog.Default()
	}

	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", s.serveHealthz)
	mux.HandleFunc("GET /readyz", s.serveReadyz)
	for pattern, h := range routes {
		mux.Handle(pattern, h)
	}

	s.handler = s.logRequests(s.wrap(mux))
	return s
}

// wrap is the one place where middleware for every route goes. The setup
// gate sits inside the request log, so its answers are logged too.
func (s *Server) wrap(h http.Handler) http.Handler {
	if s.cfg.Gate != nil {
		h = s.cfg.Gate(h)
	}
	return h
}

// Handler returns the full handler, with middleware, for tests and embedding.
func (s *Server) Handler() http.Handler {
	return s.handler
}

// Run listens on cfg.Addr and serves until ctx is cancelled, then gives open
// requests shutdownTimeout to finish.
func (s *Server) Run(ctx context.Context) error {
	var lc net.ListenConfig
	ln, err := lc.Listen(ctx, "tcp", s.cfg.Addr)
	if err != nil {
		return fmt.Errorf("listen on %s: %w", s.cfg.Addr, err)
	}
	return s.Serve(ctx, ln)
}

// Serve is Run on a listener the caller opened. Tests use it with port 0.
func (s *Server) Serve(ctx context.Context, ln net.Listener) error {
	srv := &http.Server{
		Handler:           s.handler,
		ReadHeaderTimeout: readHeaderTimeout,
		IdleTimeout:       idleTimeout,
		ErrorLog:          slog.NewLogLogger(s.log.Handler(), slog.LevelWarn),
		// Handlers see a context that ends at shutdown, so long requests
		// (such as event streams later) can stop on their own.
		BaseContext: func(net.Listener) context.Context { return ctx },
	}

	errc := make(chan error, 1)
	go func() { errc <- srv.Serve(ln) }()
	s.log.Info("server started", "addr", ln.Addr().String(), "version", s.cfg.Version)

	select {
	case err := <-errc:
		return fmt.Errorf("serve: %w", err)
	case <-ctx.Done():
	}

	s.log.Info("server stopping")
	// The parent context is already cancelled, so the timeout needs its own.
	shutdownCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), shutdownTimeout)
	defer cancel()
	if err := srv.Shutdown(shutdownCtx); err != nil {
		return fmt.Errorf("shutdown: %w", err)
	}
	if err := <-errc; err != nil && !errors.Is(err, http.ErrServerClosed) {
		return fmt.Errorf("serve: %w", err)
	}
	s.log.Info("server stopped")
	return nil
}
