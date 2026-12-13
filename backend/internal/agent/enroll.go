package agent

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"os"
	"runtime"
	"strings"
	"time"

	"github.com/DanericNetwork/statusly/backend/internal/agentapi"
)

// EnrollOptions is what Enroll needs.
type EnrollOptions struct {
	// StateDir is where the credential is stored.
	StateDir string
	// Master is the master's URL, as the admin page shows it.
	Master string
	// Token is the one-time enrollment token.
	Token   string
	Version string
	Logger  *slog.Logger
	// HTTPClient calls the master; nil means a default one.
	HTTPClient *http.Client
	// Local says the master runs on this host, as for the built-in agent:
	// plain http to it never leaves the host, so it isn't warned about.
	Local bool
	// Hostname is the name reported to the master; empty means this
	// machine's (or container's) own.
	Hostname string
}

// Enroll trades a one-time enrollment token for the agent's credential and
// stores it in the state directory, mode 0600, replacing any credential
// from before. It checks that the directory is writable first, so the
// token isn't used up on a credential that couldn't be kept.
func Enroll(ctx context.Context, opts EnrollOptions) (agentapi.Agent, error) {
	log := opts.Logger
	if log == nil {
		log = slog.Default()
	}
	master, err := masterURL(opts.Master)
	if err != nil {
		return agentapi.Agent{}, err
	}
	token := strings.TrimSpace(opts.Token)
	if token == "" {
		return agentapi.Agent{}, errors.New("--token is required: the enrollment token from the agents page")
	}
	if insecure(master) && !opts.Local {
		log.Warn("the master URL is plain http: the credential and monitor secrets travel unencrypted", "master", master)
	}
	if err := prepareStateDir(opts.StateDir); err != nil {
		return agentapi.Agent{}, err
	}

	hostname := opts.Hostname
	if hostname == "" {
		hostname, _ = os.Hostname()
	}
	c := &client{http: opts.HTTPClient, master: master, bearer: token, userAgent: agentapi.UserAgent(opts.Version)}
	if c.http == nil {
		c.http = newHTTPClient()
	}
	ctx, cancel := context.WithTimeout(ctx, callTimeout)
	defer cancel()
	res, err := c.do(ctx, http.MethodPost, agentapi.EnrollPath, agentapi.Report{
		Version: opts.Version, Hostname: hostname, OS: runtime.GOOS, Arch: runtime.GOARCH,
	}, nil)
	if err != nil {
		return agentapi.Agent{}, fmt.Errorf("reach the master: %w", err)
	}
	defer drain(res)
	var enrolled agentapi.Enrolled
	err = answer(res, http.StatusOK, &enrolled)
	if errors.Is(err, errUnauthorized) {
		return agentapi.Agent{}, errors.New("the master refused the enrollment token: it is unknown, used or expired; ask an admin for a new one")
	}
	if err != nil {
		return agentapi.Agent{}, err
	}
	if enrolled.Credential == "" {
		return agentapi.Agent{}, errors.New("the master's answer has no credential")
	}

	cred := credential{
		Master:     master,
		AgentID:    enrolled.Agent.ID,
		AgentName:  enrolled.Agent.Name,
		Credential: enrolled.Credential,
		EnrolledAt: time.Now().UTC(),
	}
	if id := enrolled.Identity; id != nil {
		if _, err := agentapi.DecodePublicKey(id.PublicKey); err == nil && id.InstanceID != "" {
			cred.InstanceID, cred.PublicKey = id.InstanceID, id.PublicKey
		}
	}
	err = saveCredential(opts.StateDir, cred)
	if err != nil {
		return agentapi.Agent{}, fmt.Errorf("store the credential (the token is used up; ask an admin for a new one): %w", err)
	}
	return enrolled.Agent, nil
}

// masterURL checks the master's URL and drops a trailing slash: an http or
// https URL with a host, without a query or fragment.
func masterURL(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", errors.New("--master is required: the master's URL, such as https://status.example.com")
	}
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.RawQuery != "" || u.Fragment != "" || u.User != nil {
		return "", fmt.Errorf("--master %q: use the master's URL, such as https://status.example.com", raw)
	}
	return strings.TrimRight(u.String(), "/"), nil
}

// insecure reports whether calls to master travel unencrypted over a
// network: plain http to anything but the loopback interface.
func insecure(master string) bool {
	u, err := url.Parse(master)
	if err != nil || u.Scheme != "http" {
		return false
	}
	host := u.Hostname()
	if host == "localhost" {
		return false
	}
	ip := net.ParseIP(host)
	return ip == nil || !ip.IsLoopback()
}
