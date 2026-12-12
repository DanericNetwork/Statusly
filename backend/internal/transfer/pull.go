package transfer

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/DanericNetwork/statusly/backend/internal/database"
)

// LocalhostEnv names a host that "localhost" in a transfer code stands for
// when this server dials it. The dev stack sets host.docker.internal, so a
// backend in a container reaches a second dev stack on the same machine.
const LocalhostEnv = "STATUSLY_TRANSFER_LOCALHOST"

// The timings of a pull from the old master.
const (
	connectTimeout = 15 * time.Second
	// streamIdle is how long the stream may send nothing before the pull
	// gives up. The old master writes all the time while it exports.
	streamIdle = 2 * time.Minute
	// reportTries reports to the old master this many times before giving
	// up, reportGap apart.
	reportTries = 4
	reportGap   = 5 * time.Second
)

// The states of a pull, besides the restore's own.
const (
	stateConnected = "connected" // the old master answered; the admin confirms
	stateReceiving = "receiving" // the export streams in
)

// pullJob is what a restore job holds when it pulls from an old master.
type pullJob struct {
	code   Code
	newURL string
	source SourceInfo
	// received counts the bytes of the stream so far.
	received atomic.Int64
	// reportFailed is set when the old master didn't hear of a finished
	// restore: it then leaves move mode by itself at its deadline.
	reportFailed bool
}

// pullError is a failure of the pull with a code the page knows.
type pullError struct {
	Code string
	Msg  string
	// RetryAfter is set for transfer_locked, in seconds.
	RetryAfter string
}

func (e *pullError) Error() string { return e.Msg }

var errUnreachable = "The old server can't be reached at %s: %v. Check that this server can connect to it."

type connectForm struct {
	Code string `json:"code"`
	// NewURL is the URL this server's admin opened it at; the old master
	// shows it after the move.
	NewURL string `json:"new_url"`
}

// serveConnect reads the code, and asks the old master what it is. Nothing
// changes there yet.
func (s *Restorer) serveConnect(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	var in connectForm
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16<<10)).Decode(&in); err != nil {
		writeError(w, http.StatusBadRequest, apiError{Error: "Send the code as JSON."})
		return
	}
	code, err := ParseCode(in.Code)
	if err != nil {
		writeError(w, http.StatusUnprocessableEntity, apiError{
			Error: err.Error(), Code: "code_invalid", Fields: map[string]string{"code": err.Error()},
		})
		return
	}
	newURL := strings.TrimRight(strings.TrimSpace(in.NewURL), "/")
	if err := checkURLs(code.URL, newURL); err != nil {
		writeError(w, http.StatusUnprocessableEntity, apiError{Error: err.Error(), Code: "insecure_url"})
		return
	}

	s.mu.Lock()
	if s.running() {
		s.mu.Unlock()
		writeError(w, http.StatusConflict, errRunning)
		return
	}
	s.uploading = true // holds off other uploads and connects meanwhile
	s.discard()
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		s.uploading = false
		s.mu.Unlock()
	}()

	if has, err := HasData(ctx, s.pool); err != nil {
		s.internalError(w, r, err)
		return
	} else if has {
		writeError(w, http.StatusConflict, notEmpty)
		return
	}

	info, err := s.fetchInfo(ctx, code)
	if err != nil {
		s.writePullError(w, err)
		return
	}
	known, err := database.Versions()
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	if info.SchemaVersion > known[len(known)-1] {
		writeJSON(w, http.StatusConflict, statusView{
			State: stateFailed, Code: "export_too_new", Version: info.Version,
			Error: fmt.Sprintf("The old server runs a newer Statusly (%s). Update this server to %s first.", info.Version, info.Version),
		})
		return
	}

	s.mu.Lock()
	s.job = &restoreJob{token: tokenHash(r), state: stateConnected, pull: &pullJob{code: code, newURL: newURL, source: info}}
	v := s.view()
	s.mu.Unlock()
	s.log.InfoContext(ctx, "connected to the old server for a transfer", "source", info.URL, "version", info.Version)
	writeJSON(w, http.StatusOK, v)
}

// servePull starts the transfer: the old master enters move mode and
// streams its export, which is checked and restored as one run.
func (s *Restorer) servePull(w http.ResponseWriter, _ *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	switch {
	case s.running():
		writeError(w, http.StatusConflict, errRunning)
		return
	case s.job == nil || s.job.pull == nil || s.job.state != stateConnected:
		writeError(w, http.StatusConflict, apiError{Error: "Connect to the old server with a transfer code first.", Code: "not_connected"})
		return
	}
	j := s.job
	j.state, j.err = stateReceiving, nil
	go s.pull(j)
	writeJSON(w, http.StatusAccepted, s.view())
}

// pull receives the export, checks it, restores it and tells the old master
// how it went. After a failure the database is empty and the file gone, so
// the admin can try again with a new code.
func (s *Restorer) pull(j *restoreJob) {
	p := j.pull
	start := time.Now()
	err := s.receive(j)
	if err == nil {
		s.mu.Lock()
		j.state, j.passphrase = stateChecking, p.code.Secret
		s.mu.Unlock()
		var c *Contents
		if c, err = s.verify(j); err == nil {
			s.mu.Lock()
			j.contents, j.state = c, stateRestoring
			j.progress = &Progress{Step: StepPrepare, Tables: len(c.Manifest.Tables)}
			s.mu.Unlock()
			err = s.run(j)
		}
	}
	if j.file != "" {
		_ = os.Remove(j.file)
	}

	rep := report{OK: err == nil, NewURL: p.newURL}
	if err != nil {
		rep.Error = err.Error()
	}
	reportErr := s.report(p.code, rep)

	s.mu.Lock()
	defer s.mu.Unlock()
	j.passphrase, j.file = "", ""
	if err != nil {
		j.state, j.err, j.contents = stateFailed, s.failure(err), nil
		if tooNew, ok := errors.AsType[*TooNewError](err); ok {
			j.tooNew = tooNew.AppVersion
		}
		s.log.Error("transfer failed", "source", p.source.URL, "error", err, "report_error", reportErr)
		return
	}
	j.state = stateDone
	if reportErr != nil {
		p.reportFailed = true
		s.log.Error("transfer finished, but the old server didn't hear of it: it leaves move mode by itself",
			"source", p.source.URL, "error", reportErr)
	}
	s.log.Info("transfer finished", "source", p.source.URL, "bytes", p.received.Load(), "tables", len(j.contents.Manifest.Tables),
		"rows", j.contents.Rows(), "duration", time.Since(start).Round(time.Millisecond))
}

// receive streams the export into a file in the transfer directory.
func (s *Restorer) receive(j *restoreJob) error {
	p := j.pull
	f, err := os.CreateTemp(s.dir, uploadPattern)
	if err != nil {
		return fmt.Errorf("make the transfer file: %w", err)
	}
	s.mu.Lock()
	j.file = f.Name()
	s.mu.Unlock()

	ctx, cancel := context.WithCancel(s.ctx)
	defer cancel()
	idle := time.AfterFunc(streamIdle, cancel)
	defer idle.Stop()

	req, err := s.request(ctx, http.MethodGet, p.code, "/api/transfer/stream", nil)
	if err != nil {
		_ = f.Close()
		return err
	}
	resp, err := s.client(0).Do(req)
	if err != nil {
		_ = f.Close()
		return &pullError{Code: "unreachable", Msg: fmt.Sprintf(errUnreachable, p.code.URL, err)}
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		_ = f.Close()
		return answerError(resp, p.code.URL)
	}

	body := &pullReader{r: resp.Body, n: &p.received, idle: idle}
	n, err := io.Copy(f, body)
	if err == nil {
		err = f.Sync()
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		if ctx.Err() != nil && s.ctx.Err() == nil {
			err = fmt.Errorf("nothing arrived for %s", streamIdle)
		}
		return &pullError{Code: "transfer_broken", Msg: "The connection to the old server broke during the transfer: " + err.Error()}
	}
	s.mu.Lock()
	j.size = n
	s.mu.Unlock()
	return nil
}

// pullReader counts what arrives, and resets the idle timer on every read.
type pullReader struct {
	r    io.Reader
	n    *atomic.Int64
	idle *time.Timer
}

func (p *pullReader) Read(b []byte) (int, error) {
	n, err := p.r.Read(b)
	if n > 0 {
		p.n.Add(int64(n))
		p.idle.Reset(streamIdle)
	}
	return n, err
}

// fetchInfo asks the old master what it is.
func (s *Restorer) fetchInfo(ctx context.Context, code Code) (SourceInfo, error) {
	var info SourceInfo
	req, err := s.request(ctx, http.MethodGet, code, "/api/transfer", nil)
	if err != nil {
		return info, err
	}
	resp, err := s.client(connectTimeout).Do(req)
	if err != nil {
		return info, &pullError{Code: "unreachable", Msg: fmt.Sprintf(errUnreachable, code.URL, err)}
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return info, answerError(resp, code.URL)
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 64<<10)).Decode(&info); err != nil {
		return info, &pullError{Code: "unreachable", Msg: fmt.Sprintf("%s doesn't answer like a Statusly server: %v", code.URL, err)}
	}
	return info, nil
}

// report tells the old master how the restore went, a few times if it has
// to.
func (s *Restorer) report(code Code, rep report) error {
	body, err := json.Marshal(rep)
	if err != nil {
		return err
	}
	var last error
	for try := range reportTries {
		if try > 0 {
			select {
			case <-s.ctx.Done():
				return last
			case <-time.After(reportGap):
			}
		}
		last = s.reportOnce(code, body)
		var pe *pullError
		// A refused report won't work the next time either.
		if last == nil || (errors.As(last, &pe) && pe.Code != "unreachable") {
			return last
		}
	}
	return last
}

func (s *Restorer) reportOnce(code Code, body []byte) error {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(s.ctx), connectTimeout)
	defer cancel()
	req, err := s.request(ctx, http.MethodPost, code, "/api/transfer/report", bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := s.client(connectTimeout).Do(req)
	if err != nil {
		return &pullError{Code: "unreachable", Msg: fmt.Sprintf(errUnreachable, code.URL, err)}
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode/100 != 2 {
		return answerError(resp, code.URL)
	}
	return nil
}

func (s *Restorer) request(ctx context.Context, method string, code Code, path string, body io.Reader) (*http.Request, error) {
	req, err := http.NewRequestWithContext(ctx, method, code.URL+path, body)
	if err != nil {
		return nil, &pullError{Code: "code_invalid", Msg: ErrCodeInvalid.Error()}
	}
	req.Header.Set("Authorization", "Bearer "+code.Secret)
	req.Header.Set("Accept", "application/json, application/octet-stream")
	req.Header.Set("User-Agent", "statusly/"+s.src.Version+" (transfer)")
	return req, nil
}

// client returns an HTTP client for the old master. timeout 0 means none,
// for the stream. It never follows a redirect: the bearer token goes to the
// URL in the code, nowhere else.
func (s *Restorer) client(timeout time.Duration) *http.Client {
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.ResponseHeaderTimeout = time.Minute
	if alias := s.src.Getenv(LocalhostEnv); alias != "" {
		dialer := &net.Dialer{Timeout: connectTimeout}
		transport.DialContext = func(ctx context.Context, network, addr string) (net.Conn, error) {
			if host, port, err := net.SplitHostPort(addr); err == nil && isLocalhost(host) {
				addr = net.JoinHostPort(alias, port)
			}
			return dialer.DialContext(ctx, network, addr)
		}
	}
	return &http.Client{
		Timeout:   timeout,
		Transport: transport,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
}

// answerError turns a refusal of the old master into a pullError.
func answerError(resp *http.Response, oldURL string) error {
	var e apiError
	_ = json.NewDecoder(io.LimitReader(resp.Body, 64<<10)).Decode(&e)
	switch e.Code {
	case "code_wrong", "code_expired", "code_used", "transfer_over":
		return &pullError{Code: e.Code, Msg: e.Error}
	case "transfer_locked":
		return &pullError{Code: e.Code, Msg: e.Error, RetryAfter: resp.Header.Get("Retry-After")}
	}
	if resp.StatusCode == http.StatusServiceUnavailable || resp.StatusCode == http.StatusNotFound {
		return &pullError{Code: "unreachable", Msg: fmt.Sprintf(
			"%s answers %d: it is not a Statusly server with transfers, or its setup isn't finished", oldURL, resp.StatusCode)}
	}
	msg := e.Error
	if msg == "" {
		msg = resp.Status
	}
	return &pullError{Code: "unreachable", Msg: fmt.Sprintf("the old server answers %d: %s", resp.StatusCode, msg)}
}

func (s *Restorer) writePullError(w http.ResponseWriter, err error) {
	var pe *pullError
	if !errors.As(err, &pe) {
		s.log.Error("transfer connect failed", "error", err)
		writeError(w, http.StatusInternalServerError, apiError{Error: "Something went wrong. Try again."})
		return
	}
	status := http.StatusBadGateway
	switch pe.Code {
	case "code_wrong", "code_expired", "code_used", "transfer_over", "code_invalid":
		status = http.StatusUnprocessableEntity
	case "transfer_locked":
		// Not 429: the wizard reads that as its own token's lock.
		status = http.StatusConflict
		if _, err := strconv.Atoi(pe.RetryAfter); err == nil {
			w.Header().Set("Retry-After", pe.RetryAfter)
		}
	}
	writeError(w, status, apiError{Error: pe.Msg, Code: pe.Code})
}
