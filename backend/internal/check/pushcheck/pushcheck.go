// Package pushcheck is the "push" monitor type, a heartbeat: a cron job, a
// backup or a service behind a firewall calls the monitor's push URL, and
// the monitor goes down when the calls stop. Recording a push is the
// monitor service's work; this type only holds the config and reports a
// missing push.
package pushcheck

import (
	"context"
	"encoding/json"
	"strconv"
	"time"

	"github.com/DanericNetwork/statusly/backend/internal/check"
)

// Type is the type name monitors store.
const Type = "push"

// Grace limits, in seconds. The grace is the slack after the interval
// before a missing push counts: a cron job doesn't call to the second.
const (
	DefaultGrace = 60
	MaxGrace     = 24 * 60 * 60
)

// MissedMessage is the result's message when no push arrived in time.
const MissedMessage = "No push arrived in time."

// Config is a push monitor's config. Every setting is optional.
type Config struct {
	// GraceSeconds defaults to DefaultGrace.
	GraceSeconds *int64 `json:"grace_seconds"`
}

// Checker is the push type. It is stateless.
type Checker struct{}

// New returns the push type.
func New() Checker { return Checker{} }

// parse decodes and checks a config and fills in the defaults.
func parse(raw json.RawMessage) (Config, error) {
	var c Config
	if err := check.Decode(raw, &c); err != nil {
		return c, err
	}
	if c.GraceSeconds == nil {
		grace := int64(DefaultGrace)
		c.GraceSeconds = &grace
	}
	if g := *c.GraceSeconds; g < 0 || g > MaxGrace {
		return c, check.FieldErrors{"grace_seconds": "Use 0 to " + strconv.Itoa(MaxGrace) + " seconds."}
	}
	return c, nil
}

// Validate checks a push monitor's config.
func (Checker) Validate(config json.RawMessage) error {
	_, err := parse(config)
	return err
}

// Check runs only when a push is overdue (see check.Pushed), so it is
// always down.
func (Checker) Check(context.Context, json.RawMessage) check.Result {
	return check.Result{Status: check.Down, Message: MissedMessage}
}

// Grace is how long after the interval a push may be late. A config that
// doesn't parse, which validation keeps out, gets the default.
func (Checker) Grace(config json.RawMessage) time.Duration {
	c, err := parse(config)
	if err != nil {
		return DefaultGrace * time.Second
	}
	return time.Duration(*c.GraceSeconds) * time.Second
}
