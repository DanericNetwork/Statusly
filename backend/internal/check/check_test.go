package check

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"strings"
	"testing"
	"time"
	"unicode/utf8"
)

// funcChecker checks with a function.
type funcChecker func(ctx context.Context) Result

func (funcChecker) Validate(json.RawMessage) error { return nil }

func (f funcChecker) Check(ctx context.Context, _ json.RawMessage) Result { return f(ctx) }

func TestRun(t *testing.T) {
	discard := slog.New(slog.NewTextHandler(io.Discard, nil))
	long := strings.Repeat("é", MaxMessage+50)
	tests := []struct {
		name  string
		check funcChecker
		want  Result // Latency 0 means: any positive latency
	}{
		{"up", func(context.Context) Result { return Result{Status: Up, Latency: 42 * time.Millisecond} },
			Result{Status: Up, Latency: 42 * time.Millisecond}},
		{"down keeps its message", func(context.Context) Result { return Result{Status: Down, Message: " refused \n"} },
			Result{Status: Down, Message: "refused"}},
		{"panic is down", func(context.Context) Result { panic("boom") },
			Result{Status: Down, Message: "the check crashed: boom"}},
		{"no status is down", func(context.Context) Result { return Result{Message: "hm"} },
			Result{Status: Down, Message: `the check gave no valid status ("")`}},
		{"long message is cut", func(context.Context) Result { return Result{Status: Down, Message: long} },
			Result{Status: Down, Message: strings.Repeat("é", MaxMessage-1) + "…"}},
		{"timeout reaches the checker", func(ctx context.Context) Result {
			<-ctx.Done()
			return Result{Status: Down, Message: ctx.Err().Error()}
		}, Result{Status: Down, Message: "context deadline exceeded"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := Run(t.Context(), tt.check, nil, 20*time.Millisecond, discard)
			if got.Latency <= 0 || (tt.want.Latency > 0 && got.Latency != tt.want.Latency) {
				t.Errorf("latency %v, want %v", got.Latency, tt.want.Latency)
			}
			if got.Status != tt.want.Status || got.Message != tt.want.Message {
				t.Errorf("got %+v, want %+v", got, tt.want)
			}
			if n := utf8.RuneCountInString(got.Message); n > MaxMessage {
				t.Errorf("message has %d characters", n)
			}
		})
	}
}
