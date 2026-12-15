package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/DanericNetwork/statusly/backend/internal/agentapi"
)

const (
	// callTimeout bounds a call that doesn't wait on purpose.
	callTimeout = 30 * time.Second
	// maxAnswer bounds an answer the agent reads. A config with many
	// monitors stays far below it.
	maxAnswer = 8 << 20
)

// errUnauthorized means the master doesn't know the credential: the agent
// was revoked, or enrolled again with another install.
var errUnauthorized = errors.New("the master refused this agent's credential: it was revoked or enrolled again elsewhere; enroll again")

// statusError is an answer other than the one asked for.
type statusError struct {
	status int
	msg    string
	// code is the master's error code, such as "moving".
	code string
	// movedTo is the signed new address of a master that moved (code
	// "moved").
	movedTo *agentapi.MovedTo
}

// movingCode is the code of an answer from a master in move mode.
const movingCode = "moving"

// moving reports whether err says the master is moving to a new server.
func moving(err error) bool {
	var se *statusError
	return errors.As(err, &se) && se.code == movingCode
}

// movedTo returns the signed new address in err, from a master that moved.
func movedTo(err error) (agentapi.MovedTo, bool) {
	var se *statusError
	if errors.As(err, &se) && se.code == agentapi.MovedCode && se.movedTo != nil {
		return *se.movedTo, true
	}
	return agentapi.MovedTo{}, false
}

// isMoved reports whether err comes from a master that moved.
func isMoved(err error) bool {
	var se *statusError
	return errors.As(err, &se) && se.code == agentapi.MovedCode
}

func (e *statusError) Error() string {
	if e.msg == "" {
		return fmt.Sprintf("the master answered %d", e.status)
	}
	return fmt.Sprintf("the master answered %d: %s", e.status, e.msg)
}

// permanent reports whether sending the same request again can't help:
// the master refused what was sent. A timeout, a rate limit and any 5xx
// (the master or a proxy in front of it is down) can pass.
func (e *statusError) permanent() bool {
	return e.status >= 400 && e.status < 500 &&
		e.status != http.StatusRequestTimeout && e.status != http.StatusTooManyRequests
}

// client calls the master's agent API.
type client struct {
	http *http.Client
	// master is the master's URL at the start; followed replaces it once
	// the agent followed the master to a new address.
	master    string
	followed  atomic.Pointer[string]
	bearer    string
	userAgent string
}

// base is the master's URL now.
func (c *client) base() string {
	if p := c.followed.Load(); p != nil {
		return *p
	}
	return c.master
}

// follow points every later call at the master's new URL.
func (c *client) follow(master string) { c.followed.Store(&master) }

// do sends a request with a JSON body (when body isn't nil) and returns
// the answer. The caller closes its body.
func (c *client) do(ctx context.Context, method, path string, body any, header http.Header) (*http.Response, error) {
	return c.doAt(ctx, c.base(), method, path, body, header)
}

// doAt is do at the master at base.
func (c *client) doAt(ctx context.Context, base, method, path string, body any, header http.Header) (*http.Response, error) {
	var rd io.Reader = http.NoBody
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			return nil, err
		}
		rd = bytes.NewReader(raw)
	}
	req, err := http.NewRequestWithContext(ctx, method, base+path, rd)
	if err != nil {
		return nil, err
	}
	for k, v := range header {
		req.Header[k] = v
	}
	req.Header.Set("Accept", "application/json")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	req.Header.Set("Authorization", "Bearer "+c.bearer)
	req.Header.Set("User-Agent", c.userAgent)
	return c.http.Do(req)
}

// config asks for the agent's monitors. With known set to the revision the
// agent has, it waits up to wait for a change; changed is false when there
// was none.
func (c *client) config(ctx context.Context, known string, wait time.Duration) (cfg agentapi.Config, changed bool, err error) {
	ctx, cancel := context.WithTimeout(ctx, wait+callTimeout)
	defer cancel()
	header := http.Header{}
	if known != "" {
		header.Set("If-None-Match", `"`+known+`"`)
	}
	path := agentapi.ConfigPath + "?wait=" + url.QueryEscape(wait.String())
	res, err := c.do(ctx, http.MethodGet, path, nil, header)
	if err != nil {
		return agentapi.Config{}, false, err
	}
	defer drain(res)
	if res.StatusCode == http.StatusNotModified {
		return agentapi.Config{}, false, nil
	}
	if err := answer(res, http.StatusOK, &cfg); err != nil {
		return agentapi.Config{}, false, err
	}
	return cfg, true, nil
}

// send posts a batch and returns the highest batch number the master has
// stored.
func (c *client) send(ctx context.Context, batch agentapi.Batch) (int64, error) {
	ctx, cancel := context.WithTimeout(ctx, callTimeout)
	defer cancel()
	res, err := c.do(ctx, http.MethodPost, agentapi.ResultsPath, batch, nil)
	if err != nil {
		return 0, err
	}
	defer drain(res)
	var ack agentapi.Ack
	if err := answer(res, http.StatusOK, &ack); err != nil {
		return 0, err
	}
	return ack.AckedSeq, nil
}

// reportContainers tells the master the Docker containers on this host.
func (c *client) reportContainers(ctx context.Context, report agentapi.Containers) error {
	ctx, cancel := context.WithTimeout(ctx, callTimeout)
	defer cancel()
	res, err := c.do(ctx, http.MethodPut, agentapi.ContainersPath, report, nil)
	if err != nil {
		return err
	}
	defer drain(res)
	return answer(res, http.StatusNoContent, nil)
}

// tests asks for the tests queued for this agent, waiting up to wait for
// one.
func (c *client) tests(ctx context.Context, wait time.Duration) ([]agentapi.Test, error) {
	ctx, cancel := context.WithTimeout(ctx, wait+callTimeout)
	defer cancel()
	res, err := c.do(ctx, http.MethodGet, agentapi.TestsPath+"?wait="+url.QueryEscape(wait.String()), nil, nil)
	if err != nil {
		return nil, err
	}
	defer drain(res)
	var out agentapi.Tests
	if err := answer(res, http.StatusOK, &out); err != nil {
		return nil, err
	}
	return out.Tests, nil
}

// testResult sends what a test found.
func (c *client) testResult(ctx context.Context, id int64, result agentapi.TestResult) error {
	ctx, cancel := context.WithTimeout(ctx, callTimeout)
	defer cancel()
	res, err := c.do(ctx, http.MethodPost, agentapi.TestsPath+"/"+strconv.FormatInt(id, 10), result, nil)
	if err != nil {
		return err
	}
	defer drain(res)
	return answer(res, http.StatusNoContent, nil)
}

// identity asks the master for the instance identity.
func (c *client) identity(ctx context.Context) (agentapi.Identity, error) {
	ctx, cancel := context.WithTimeout(ctx, callTimeout)
	defer cancel()
	res, err := c.do(ctx, http.MethodGet, agentapi.IdentityPath, nil, nil)
	if err != nil {
		return agentapi.Identity{}, err
	}
	defer drain(res)
	var id agentapi.Identity
	err = answer(res, http.StatusOK, &id)
	return id, err
}

// me checks that the master at base takes this agent's credential.
func (c *client) me(ctx context.Context, base string) (agentapi.Agent, error) {
	ctx, cancel := context.WithTimeout(ctx, callTimeout)
	defer cancel()
	res, err := c.doAt(ctx, base, http.MethodGet, agentapi.MePath, nil, nil)
	if err != nil {
		return agentapi.Agent{}, err
	}
	defer drain(res)
	var me agentapi.Me
	err = answer(res, http.StatusOK, &me)
	return me.Agent, err
}

// answer decodes a JSON answer with the status wanted into v (unless v is
// nil), or turns any other into an error: errUnauthorized for 401, else a
// statusError with the master's message.
func answer(res *http.Response, want int, v any) error {
	body := io.LimitReader(res.Body, maxAnswer)
	if res.StatusCode == want {
		if v == nil {
			return nil
		}
		if err := json.NewDecoder(body).Decode(v); err != nil {
			return fmt.Errorf("read the master's answer: %w", err)
		}
		return nil
	}
	if res.StatusCode == http.StatusUnauthorized {
		return errUnauthorized
	}
	var e struct {
		Error   string            `json:"error"`
		Code    string            `json:"code"`
		MovedTo *agentapi.MovedTo `json:"moved_to"`
	}
	_ = json.NewDecoder(body).Decode(&e)
	se := &statusError{status: res.StatusCode, msg: strings.TrimSpace(e.Error), code: e.Code}
	if e.Code == agentapi.MovedCode {
		se.movedTo = e.MovedTo
	}
	return se
}

// drain reads what is left of an answer and closes it, so the connection
// can be used again.
func drain(res *http.Response) {
	_, _ = io.Copy(io.Discard, io.LimitReader(res.Body, maxAnswer))
	_ = res.Body.Close()
}

// newHTTPClient is the client for calls to the master. It has no overall
// timeout, since a config poll waits on purpose; each call sets its own.
func newHTTPClient() *http.Client {
	t := http.DefaultTransport.(*http.Transport).Clone()
	t.ResponseHeaderTimeout = agentapi.PollInterval + callTimeout
	return &http.Client{Transport: t}
}
