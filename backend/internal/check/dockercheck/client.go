package dockercheck

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/DanericNetwork/statusly/backend/internal/check"
)

// DefaultHost is where Docker listens when DOCKER_HOST is unset.
const DefaultHost = "unix:///var/run/docker.sock"

// defaultTCPPort is Docker's plain-HTTP port, which a socket proxy such as
// tecnativa/docker-socket-proxy listens on too.
const defaultTCPPort = "2375"

// composeProxy is the socket proxy's host name in the agent's compose file
// (deploy/agent/compose.yml), which points DOCKER_HOST at it.
const composeProxy = "docker-proxy"

// proxyNotRunning says what to do when the compose file's socket proxy
// doesn't resolve: Docker's DNS knows a service's name only while its
// container runs. Before the proxy ran by default it took the profile
// "docker"; the command starts it with the old compose file and the new.
// It fits check.MaxMessage.
const proxyNotRunning = "Docker monitoring isn't enabled on this agent: the docker-proxy service isn't running. " +
	"Start it with: docker compose --profile docker up -d (or set COMPOSE_PROFILES=docker in .env)"

// ComposeProxy reports whether a DOCKER_HOST value names the compose
// file's socket proxy, so the agent runs from that compose file.
func ComposeProxy(dockerHost string) bool {
	u, err := url.Parse(dockerHost)
	return err == nil && u.Scheme == "tcp" && u.Hostname() == composeProxy
}

// maxAnswer bounds an answer read from Docker. An inspect answer is a few
// KB; one with thousands of labels or mounts still fits.
const maxAnswer = 4 << 20

// client calls the Docker Engine API: plain HTTP over the unix socket, or
// over TCP to a socket proxy. The paths carry no API version, so Docker
// answers with its own: the few fields read here have been in every
// version since 1.24.
type client struct {
	http *http.Client
	// base is the URL the paths go under; for the socket, any host works.
	base string
	// where names Docker in messages: the socket's path or host:port.
	where string
	// composeProxy is set for tcp://docker-proxy, the compose file's proxy.
	composeProxy bool
}

// newClient parses a DOCKER_HOST value: unix:///path/to/docker.sock, or
// tcp://host[:port] for a socket proxy. "" is DefaultHost. TLS (Docker's
// tcp with DOCKER_TLS_VERIFY) is not supported: a socket proxy runs on the
// same host or network.
func newClient(host string) (*client, error) {
	if host == "" {
		host = DefaultHost
	}
	u, err := url.Parse(host)
	if err != nil {
		return nil, fmt.Errorf("DOCKER_HOST %q: %w", host, err)
	}
	transport := &http.Transport{
		Proxy:                 nil, // Docker is local; HTTP_PROXY is for the master
		MaxIdleConns:          4,
		IdleConnTimeout:       90 * time.Second,
		ResponseHeaderTimeout: 30 * time.Second,
	}
	c := &client{http: &http.Client{Transport: transport}}
	switch u.Scheme {
	case "unix":
		if u.Path == "" || u.Host != "" {
			return nil, fmt.Errorf("DOCKER_HOST %q: use unix:///path/to/docker.sock", host)
		}
		path := u.Path
		var d net.Dialer
		transport.DialContext = func(ctx context.Context, _, _ string) (net.Conn, error) {
			return d.DialContext(ctx, "unix", path)
		}
		c.base, c.where = "http://docker", path
	case "tcp":
		if u.Host == "" || (u.Path != "" && u.Path != "/") || u.RawQuery != "" || u.User != nil {
			return nil, fmt.Errorf("DOCKER_HOST %q: use tcp://host:port", host)
		}
		hostPort := u.Host
		if u.Port() == "" {
			hostPort = net.JoinHostPort(u.Hostname(), defaultTCPPort)
		}
		c.base, c.where = "http://"+hostPort, hostPort
		c.composeProxy = u.Hostname() == composeProxy
	default:
		return nil, fmt.Errorf("DOCKER_HOST %q: use unix:///path/to/docker.sock or tcp://host:port", host)
	}
	return c, nil
}

// container is the part of GET /containers/{id}/json a check reads.
type container struct {
	Name         string `json:"Name"`
	RestartCount int    `json:"RestartCount"`
	State        struct {
		// Status is created, running, paused, restarting, removing,
		// exited or dead.
		Status    string `json:"Status"`
		ExitCode  int    `json:"ExitCode"`
		OOMKilled bool   `json:"OOMKilled"`
		Error     string `json:"Error"`
		// Health is missing for a container without a health check.
		Health *struct {
			// Status is none, starting, healthy or unhealthy.
			Status string `json:"Status"`
			Log    []struct {
				Output string `json:"Output"`
			} `json:"Log"`
		} `json:"Health"`
	} `json:"State"`
}

// errNoContainer means Docker has no container by that name or ID.
var errNoContainer = errors.New("no such container")

// inspect reads a container's state.
func (c *client) inspect(ctx context.Context, name string) (container, error) {
	var out container
	err := c.get(ctx, "/containers/"+url.PathEscape(name)+"/json", &out)
	var apiErr *apiError
	if errors.As(err, &apiErr) && apiErr.status == http.StatusNotFound {
		return out, errNoContainer
	}
	return out, err
}

// names lists every container on the host, running or not, by name,
// sorted.
func (c *client) names(ctx context.Context) ([]string, error) {
	var list []struct {
		Names []string `json:"Names"`
	}
	if err := c.get(ctx, "/containers/json?all=1", &list); err != nil {
		return nil, err
	}
	names := make([]string, 0, len(list))
	for _, item := range list {
		// Names has the container's own name first; older Dockers add
		// the names of legacy links, which have a second "/".
		for _, n := range item.Names {
			if n = strings.TrimPrefix(n, "/"); n != "" && !strings.Contains(n, "/") {
				names = append(names, n)
				break
			}
		}
	}
	slices.Sort(names)
	return slices.Compact(names), nil
}

// apiError is an answer other than 200, with Docker's message if it sent
// one.
type apiError struct {
	status  int
	message string
}

func (e *apiError) Error() string {
	if e.message == "" {
		return fmt.Sprintf("Docker answered %d %s", e.status, http.StatusText(e.status))
	}
	return fmt.Sprintf("Docker answered %d: %s", e.status, e.message)
}

// get decodes the JSON answer of a GET into v.
func (c *client) get(ctx context.Context, path string, v any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.base+path, http.NoBody)
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "application/json")
	res, err := c.http.Do(req)
	if err != nil {
		return &dialError{where: c.where, err: err, composeProxy: c.composeProxy}
	}
	defer func() {
		_, _ = io.Copy(io.Discard, io.LimitReader(res.Body, maxAnswer))
		_ = res.Body.Close()
	}()
	body := io.LimitReader(res.Body, maxAnswer)
	if res.StatusCode != http.StatusOK {
		// Docker's errors are {"message": "..."}; a proxy may send HTML.
		var msg struct {
			Message string `json:"message"`
		}
		_ = json.NewDecoder(body).Decode(&msg)
		return &apiError{status: res.StatusCode, message: strings.TrimSpace(msg.Message)}
	}
	if err := json.NewDecoder(body).Decode(v); err != nil {
		return fmt.Errorf("unexpected answer from Docker: %w", err)
	}
	return nil
}

// dialError is a call that got no answer from Docker.
type dialError struct {
	where        string
	err          error
	composeProxy bool
}

// Error names where Docker was and why it didn't answer. When the compose
// file's proxy isn't found, it says how to start the proxy instead: the
// DNS error alone ("server misbehaving" from Docker's DNS) hides that.
func (e *dialError) Error() string {
	var dnsErr *net.DNSError
	if e.composeProxy && errors.As(e.err, &dnsErr) {
		return proxyNotRunning
	}
	return "can't reach Docker at " + e.where + ": " + reason(e.err)
}

func (e *dialError) Unwrap() error { return e.err }

// reason names why a call got no answer in a few words, such as
// "permission denied" for a socket the agent may not use.
func reason(err error) string {
	if r := check.NetReason(err); r != "" {
		return r
	}
	var errno syscall.Errno
	if errors.As(err, &errno) {
		return errno.Error()
	}
	if errors.Is(err, os.ErrNotExist) {
		return "no such file or directory"
	}
	var urlErr *url.Error
	if errors.As(err, &urlErr) {
		return urlErr.Err.Error()
	}
	return err.Error()
}
