package agent

import (
	"context"
	"errors"
	"net/http"
	"sync"
	"time"

	"github.com/DanericNetwork/statusly/backend/internal/agentapi"
)

// test long-polls the master for tests of monitor drafts, which someone in
// the monitor editor waits for, runs each at once beside the scheduled
// checks and sends its result straight back. Nothing of a test is kept:
// no state, no buffer, no alert. A failed poll is retried with backoff and
// logged only at debug, since the config poller already says when the
// master is unreachable, and stops when the credential is refused, which
// the config poller reports. A master older than tests answers 404: it is
// asked again once a poll's wait later.
func (r *runner) test(ctx context.Context) {
	var running sync.WaitGroup
	defer running.Wait()
	var bo backoff
	log := r.log.With("call", "tests")
	for ctx.Err() == nil {
		tests, err := r.client.tests(ctx, r.pollWait)
		var refused *statusError
		switch {
		case errors.Is(err, errUnauthorized):
			return
		case errors.As(err, &refused) && refused.status == http.StatusNotFound:
			log.Debug("the master doesn't hand out tests; it is older than this agent")
			sleep(ctx, r.pollWait)
			continue
		case err != nil:
			if ctx.Err() != nil {
				return
			}
			log.Debug("polling for tests failed", "error", err)
			sleep(ctx, bo.next())
			continue
		}
		bo = backoff{}
		for _, t := range tests {
			running.Go(func() { r.runTest(ctx, t) })
		}
	}
}

// runTest runs one test and sends what it found. A test cut off because
// the agent stops says nothing about the target and is dropped; the
// master gives up on it.
func (r *runner) runTest(ctx context.Context, t agentapi.Test) {
	log := r.log.With("test_id", t.ID, "type", t.Type)
	res := runCheck(ctx, r.checks, t.Type, t.Config, time.Duration(t.TimeoutSeconds)*time.Second, log)
	if ctx.Err() != nil {
		return
	}
	log.Info("tested a monitor draft", "status", res.Status, "latency_ms", res.Latency.Milliseconds())
	err := r.client.testResult(ctx, t.ID, agentapi.TestResult{Status: string(res.Status), LatencyMs: latencyMs(res), Message: res.Message})
	if err != nil && ctx.Err() == nil {
		log.Warn("sending a test result failed", "error", err)
	}
}
