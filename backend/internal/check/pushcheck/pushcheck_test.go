package pushcheck

import (
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/DanericNetwork/statusly/backend/internal/check"
)

func TestConfig(t *testing.T) {
	for _, c := range []struct {
		config string
		grace  time.Duration
		field  string // the setting with a problem, "" for none
		bad    bool   // a problem with the config as a whole
	}{
		{config: `{}`, grace: DefaultGrace * time.Second},
		{config: `{"grace_seconds": 0}`, grace: 0},
		{config: `{"grace_seconds": 300}`, grace: 5 * time.Minute},
		{config: `{"grace_seconds": 86400}`, grace: 24 * time.Hour},
		{config: `{"grace_seconds": null}`, grace: DefaultGrace * time.Second},
		{config: `{"grace_seconds": -1}`, field: "grace_seconds"},
		{config: `{"grace_seconds": 86401}`, field: "grace_seconds"},
		{config: `{"grace_seconds": 2.5}`, field: "grace_seconds"},
		{config: `{"grace_seconds": "60"}`, field: "grace_seconds"},
		{config: `{"url": "https://example.com"}`, bad: true},
	} {
		err := New().Validate(json.RawMessage(c.config))
		fe, isField := errors.AsType[check.FieldErrors](err)
		switch {
		case c.field != "":
			if !isField || fe[c.field] == "" {
				t.Errorf("%s: %v, want a problem with %s", c.config, err, c.field)
			}
		case c.bad:
			if err == nil || isField {
				t.Errorf("%s: %v, want a problem with the config", c.config, err)
			}
		default:
			if err != nil {
				t.Errorf("%s: %v", c.config, err)
			}
			if got := New().Grace(json.RawMessage(c.config)); got != c.grace {
				t.Errorf("%s: grace %v, want %v", c.config, got, c.grace)
			}
		}
	}
}

// The engine only runs a push monitor's check when a push is overdue.
func TestCheckIsAMissedPush(t *testing.T) {
	res := check.Run(t.Context(), New(), json.RawMessage(`{}`), time.Second, nil)
	if res.Status != check.Down || res.Message != MissedMessage {
		t.Errorf("%+v", res)
	}
	var _ check.Pushed = New()
}
