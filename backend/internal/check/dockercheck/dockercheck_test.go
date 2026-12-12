package dockercheck

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/DanericNetwork/statusly/backend/internal/check"
)

// The answers in testdata were saved from Docker Engine 29.8 (API 1.56):
// testdata/inspect/<state>.json is GET /containers/statusly-golden-<state>/json
// of a container in that state, testdata/not-found.json the 404 for an unknown
// one, and testdata/list.json GET /containers/json?all=1 for those containers
// (the host's other containers left out). How they were made:
//
//	docker run -d --name statusly-golden-running alpine:3 sleep 3600
//	docker run -d --name statusly-golden-healthy --health-cmd true --health-interval 1s alpine:3 sleep 3600
//	docker run -d --name statusly-golden-unhealthy --health-cmd 'echo "db: connection refused"; exit 1' \
//	  --health-interval 1s --health-retries 1 alpine:3 sleep 3600
//	docker run -d --name statusly-golden-starting --health-cmd 'sleep 3600' --health-timeout 1h \
//	  --health-interval 1h alpine:3 sleep 3600
//	docker run -d --name statusly-golden-exited alpine:3 sh -c 'exit 3'
//	docker run -d --name statusly-golden-paused alpine:3 sleep 3600 && docker pause statusly-golden-paused
//	docker run -d --name statusly-golden-restarting --restart always alpine:3 sh -c 'sleep 1; exit 1'
//	docker create --name statusly-golden-created alpine:3 sleep 1
//	curl --unix-socket /var/run/docker.sock http://docker/containers/statusly-golden-<state>/json

const prefix = "statusly-golden-"

// fakeDocker answers the saved responses like Docker would, and records
// the paths it was asked for.
type fakeDocker struct {
	t     *testing.T
	paths []string
}

func (f *fakeDocker) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.paths = append(f.paths, r.URL.RequestURI())
	w.Header().Set("Content-Type", "application/json")
	if r.URL.Path == "/containers/json" && r.URL.Query().Get("all") == "1" {
		_, _ = w.Write(f.saved("list.json"))
		return
	}
	// Only the saved containers exist; any other name gets Docker's 404.
	name, saved := strings.CutPrefix(r.URL.Path, "/containers/"+prefix)
	name, inspect := strings.CutSuffix(name, "/json")
	if !inspect {
		http.NotFound(w, r)
		return
	}
	body, err := os.ReadFile(filepath.Join("testdata", "inspect", name+".json"))
	if !saved || errors.Is(err, os.ErrNotExist) {
		w.WriteHeader(http.StatusNotFound)
		_, _ = w.Write(f.saved("not-found.json"))
		return
	}
	if err != nil {
		f.t.Error(err)
	}
	_, _ = w.Write(body)
}

func (f *fakeDocker) saved(name string) []byte {
	raw, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		f.t.Error(err)
	}
	return raw
}

// socketDir is a short directory for a unix socket: a socket path may
// have at most 104 bytes on macOS, which t.TempDir can pass.
func socketDir(t *testing.T) string {
	t.Helper()
	dir, err := os.MkdirTemp("", "dck")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	return dir
}

// serveUnix serves h on a unix socket and returns its DOCKER_HOST.
func serveUnix(t *testing.T, h http.Handler) string {
	t.Helper()
	path := filepath.Join(socketDir(t), "docker.sock")
	var lc net.ListenConfig
	ln, err := lc.Listen(t.Context(), "unix", path)
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewUnstartedServer(h)
	srv.Listener = ln
	srv.Start()
	t.Cleanup(srv.Close)
	return "unix://" + path
}

func newChecker(t *testing.T, host string) *Checker {
	t.Helper()
	c, err := New(host)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func config(container string, requireHealthy bool) json.RawMessage {
	raw, _ := json.Marshal(Config{Container: container, RequireHealthy: requireHealthy})
	return raw
}

// TestCheckSavedAnswers runs the check on every saved container state,
// with and without "healthy required".
func TestCheckSavedAnswers(t *testing.T) {
	fake := &fakeDocker{t: t}
	c := newChecker(t, serveUnix(t, fake))
	tests := []struct {
		state          string
		requireHealthy bool
		want           check.Status
		message        string
	}{
		{"running", false, check.Up, "running, no health check, 0 restarts"},
		{"running", true, check.Down, "not healthy: running, no health check, 0 restarts"},
		{"healthy", false, check.Up, "running, healthy, 0 restarts"},
		{"healthy", true, check.Up, "running, healthy, 0 restarts"},
		{"unhealthy", false, check.Up, "running, unhealthy, 0 restarts"},
		{"unhealthy", true, check.Down, "not healthy: running, unhealthy, 0 restarts; last health check: db: connection refused"},
		{"starting", false, check.Up, "running, health starting, 0 restarts"},
		{"starting", true, check.Down, "not healthy: running, health starting, 0 restarts"},
		{"exited", false, check.Down, "not running: exited (code 3), no health check, 0 restarts"},
		{"paused", false, check.Down, "not running: paused, no health check, 0 restarts"},
		{"restarting", false, check.Down, "not running: restarting, no health check, 8 restarts"},
		{"created", true, check.Down, "not running: created, no health check, 0 restarts"},
		{"missing", false, check.Down, "no such container: statusly-golden-missing"},
	}
	for _, tt := range tests {
		res := check.Run(t.Context(), c, config(prefix+tt.state, tt.requireHealthy), 5*time.Second, nil)
		if res.Status != tt.want || res.Message != tt.message {
			t.Errorf("%s (healthy required %v): %s %q, want %s %q", tt.state, tt.requireHealthy, res.Status, res.Message, tt.want, tt.message)
		}
	}
	if got, want := fake.paths[0], "/containers/"+prefix+"running/json"; got != want {
		t.Errorf("asked for %s, want %s", got, want)
	}
}

// A name as Docker writes it, with a leading "/", finds the container.
func TestCheckLeadingSlash(t *testing.T) {
	fake := &fakeDocker{t: t}
	c := newChecker(t, serveUnix(t, fake))
	res := c.Check(t.Context(), config("/"+prefix+"healthy", true))
	if res.Status != check.Up || fake.paths[0] != "/containers/"+prefix+"healthy/json" {
		t.Errorf("%s %q from %v", res.Status, res.Message, fake.paths)
	}
}

func TestCheckOverTCP(t *testing.T) {
	srv := httptest.NewServer(&fakeDocker{t: t})
	t.Cleanup(srv.Close)
	c := newChecker(t, "tcp://"+srv.Listener.Addr().String())
	if res := c.Check(t.Context(), config(prefix+"exited", false)); res.Status != check.Down ||
		!strings.HasPrefix(res.Message, "not running: exited") {
		t.Errorf("%s %q", res.Status, res.Message)
	}
}

func TestCheckDockerErrors(t *testing.T) {
	missing := filepath.Join(socketDir(t), "docker.sock")
	refused := httptest.NewServer(http.NotFoundHandler())
	refusedHost := refused.Listener.Addr().String()
	refused.Close()
	// A socket proxy refuses what it wasn't allowed with HAProxy's page.
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		w.WriteHeader(http.StatusForbidden)
		_, _ = w.Write([]byte("<html><body><h1>403 Forbidden</h1>\nRequest forbidden by administrative rules.\n</body></html>\n"))
	}))
	t.Cleanup(proxy.Close)
	garbled := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("not json"))
	}))
	t.Cleanup(garbled.Close)
	hang := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) { <-r.Context().Done() }))
	t.Cleanup(hang.Close)

	tests := []struct {
		host string
		want string
	}{
		{"unix://" + missing, "can't reach Docker at " + missing + ": no such file or directory"},
		{"tcp://" + refusedHost, "can't reach Docker at " + refusedHost + ": connection refused"},
		{"tcp://" + proxy.Listener.Addr().String(), "Docker answered 403 Forbidden"},
		{"tcp://" + garbled.Listener.Addr().String(), "unexpected answer from Docker: invalid character 'o' in literal null (expecting 'u')"},
		{"tcp://" + hang.Listener.Addr().String(), "Docker didn't answer: timed out after 200ms"},
	}
	for _, tt := range tests {
		c := newChecker(t, tt.host)
		res := check.Run(t.Context(), c, config("web", false), 200*time.Millisecond, nil)
		if res.Status != check.Down || res.Message != tt.want {
			t.Errorf("%s: %s %q, want down %q", tt.host, res.Status, res.Message, tt.want)
		}
	}
}

// The agent may not use a socket it has no permission on: Docker's socket
// belongs to root and the docker group.
func TestCheckSocketPermission(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root may use any socket")
	}
	host := serveUnix(t, &fakeDocker{t: t})
	path := strings.TrimPrefix(host, "unix://")
	if err := os.Chmod(path, 0); err != nil {
		t.Fatal(err)
	}
	res := newChecker(t, host).Check(t.Context(), config("web", false))
	if want := "can't reach Docker at " + path + ": permission denied"; res.Message != want {
		t.Errorf("%q, want %q", res.Message, want)
	}
}

// Without the compose file's socket proxy running, Docker's DNS doesn't know
// docker-proxy and answers "server misbehaving". The check and the
// container list say how to start the proxy instead; any other host keeps
// the DNS error.
func TestComposeProxyNotRunning(t *testing.T) {
	if n := len([]rune(proxyNotRunning)); n > check.MaxMessage {
		t.Fatalf("message is %d characters, more than check.MaxMessage", n)
	}
	unresolved := func(c *Checker) {
		c.docker.http.Transport.(*http.Transport).DialContext = func(_ context.Context, _, addr string) (net.Conn, error) {
			host, _, _ := net.SplitHostPort(addr)
			return nil, &net.OpError{Op: "dial", Net: "tcp", Err: &net.DNSError{Err: "server misbehaving", Name: host, Server: "127.0.0.11:53"}}
		}
	}
	tests := []struct {
		host string
		want string
	}{
		{"tcp://docker-proxy:2375", proxyNotRunning},
		{"tcp://docker-proxy", proxyNotRunning},
		{"tcp://docker.internal:2375", "can't reach Docker at docker.internal:2375: DNS: server misbehaving"},
	}
	for _, tt := range tests {
		c := newChecker(t, tt.host)
		unresolved(c)
		if res := c.Check(t.Context(), config("web", false)); res.Status != check.Down || res.Message != tt.want {
			t.Errorf("%s: check %s %q, want down %q", tt.host, res.Status, res.Message, tt.want)
		}
		if _, err := c.Containers(t.Context()); err == nil || err.Error() != tt.want {
			t.Errorf("%s: containers %v, want %q", tt.host, err, tt.want)
		}
	}

	// The proxy found but refusing still names the address.
	c := newChecker(t, "tcp://docker-proxy:2375")
	c.docker.http.Transport.(*http.Transport).DialContext = func(context.Context, string, string) (net.Conn, error) {
		return nil, &net.OpError{Op: "dial", Net: "tcp", Err: syscall.ECONNREFUSED}
	}
	if want := "can't reach Docker at docker-proxy:2375: connection refused"; c.Check(t.Context(), config("web", false)).Message != want {
		t.Errorf("refused: want %q", want)
	}
}

func TestContainers(t *testing.T) {
	fake := &fakeDocker{t: t}
	names, err := newChecker(t, serveUnix(t, fake)).Containers(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	want := []string{}
	for _, s := range []string{"created", "exited", "healthy", "paused", "restarting", "running", "starting", "unhealthy"} {
		want = append(want, prefix+s)
	}
	if !slices.Equal(names, want) {
		t.Errorf("names %v, want %v", names, want)
	}
}

// Older Dockers list the names of legacy links after the container's own
// name; only the container's own name counts, once.
func TestContainersSkipsLinkNames(t *testing.T) {
	host := serveUnix(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`[{"Names":["/web/db","/db"]},{"Names":["/web"]},{"Names":["/db"]}]`))
	}))
	names, err := newChecker(t, host).Containers(t.Context())
	if err != nil || !slices.Equal(names, []string{"db", "web"}) {
		t.Errorf("names %v, %v", names, err)
	}
}

func TestNewDockerHost(t *testing.T) {
	tests := []struct {
		host  string
		where string // "" for a refused host
	}{
		{"", "/var/run/docker.sock"},
		{"unix:///run/user/1000/docker.sock", "/run/user/1000/docker.sock"},
		{"tcp://docker-proxy:2375", "docker-proxy:2375"},
		{"tcp://docker-proxy", "docker-proxy:2375"},
		{"tcp://[::1]:2375/", "[::1]:2375"},
		{"unix://docker.sock", ""},
		{"tcp://", ""},
		{"tcp://proxy:2375/v1.41", ""},
		{"tcp://user:pass@proxy:2375", ""},
		{"http://proxy:2375", ""},
		{"ssh://me@host", ""},
		{"/var/run/docker.sock", ""},
	}
	for _, tt := range tests {
		c, err := New(tt.host)
		switch {
		case tt.where == "" && err == nil:
			t.Errorf("%q: accepted, want refused", tt.host)
		case tt.where != "" && err != nil:
			t.Errorf("%q: %v", tt.host, err)
		case err == nil && c.docker.where != tt.where:
			t.Errorf("%q: Docker at %q, want %q", tt.host, c.docker.where, tt.where)
		}
	}
}

func TestValidate(t *testing.T) {
	c := newChecker(t, "")
	tests := []struct {
		config string
		field  string // "" when valid, "-" for an error about the whole config
	}{
		{`{"container":"web"}`, ""},
		{`{"container":" /my_app-1.web ","require_healthy":true}`, ""},
		{`{"container":"3f2a9c1b7d4e"}`, ""},
		{`{"container":""}`, "container"},
		{`{}`, "container"},
		{`{"container":"-web"}`, "container"},
		{`{"container":"web/db"}`, "container"},
		{`{"container":"we b"}`, "container"},
		{`{"container":"` + strings.Repeat("a", MaxContainer+1) + `"}`, "container"},
		{`{"container":"web","require_healthy":"yes"}`, "require_healthy"},
		{`{"container":"web","healthy":true}`, "-"},
	}
	for _, tt := range tests {
		err := c.Validate(json.RawMessage(tt.config))
		fields, isFields := errors.AsType[check.FieldErrors](err)
		switch {
		case tt.field == "" && err != nil:
			t.Errorf("%s: %v", tt.config, err)
		case tt.field == "-" && (err == nil || isFields):
			t.Errorf("%s: %v, want an error about the config", tt.config, err)
		case tt.field != "" && tt.field != "-" && fields[tt.field] == "":
			t.Errorf("%s: %v, want an error for %s", tt.config, err, tt.field)
		}
	}
}
