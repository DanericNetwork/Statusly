// Package check holds the monitor types: each type is a Checker in Go code,
// registered by name in a Registry. A monitor stores its type's name and a
// JSON config that only that type's Checker understands.
//
// The package imports no database code, so the agent binary can use the
// same checkers without Postgres.
package check

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"reflect"
	"runtime/debug"
	"slices"
	"strings"
	"time"
	"unicode/utf8"
)

// Status is the outcome of one check.
type Status string

// The outcomes. A check that can't tell is down.
const (
	Up   Status = "up"
	Down Status = "down"
)

// MaxMessage is the longest Result.Message that is kept, in characters.
// Results stay small: a short reason, never a response body.
const MaxMessage = 200

// Result is what one check found.
type Result struct {
	Status Status
	// Latency is how long the target took to answer. A checker that can
	// measure it more precisely than Run (for example without the DNS
	// lookup) sets it; otherwise Run sets how long Check took.
	Latency time.Duration
	// Message says why a check is down, or anything else worth a line.
	Message string
}

// Checker is one monitor type.
type Checker interface {
	// Validate checks a monitor's config for this type. A problem with one
	// setting is a FieldErrors keyed by the setting's name in the config;
	// any other error is about the config as a whole.
	Validate(config json.RawMessage) error
	// Check checks the target once with a config that passed Validate. It
	// must return by ctx's deadline, the monitor's timeout.
	Check(ctx context.Context, config json.RawMessage) Result
}

// SecretHolder is implemented by a Checker whose config holds secrets, such
// as a password. Secrets names them as dot-separated paths to string
// settings, such as "basic_auth.password". The monitor service stores them
// encrypted, never returns them (only a mask), and hands Check the config
// with the plain values, so a checker never deals with encryption.
type SecretHolder interface {
	Secrets() []string
}

// Run runs one check with a timeout and cleans up its result: a panic
// becomes a down result (and is logged with its stack), an unknown status
// counts as down, the message is cut to MaxMessage and a missing latency
// is filled in. A nil logger means slog.Default().
func Run(ctx context.Context, c Checker, config json.RawMessage, timeout time.Duration, logger *slog.Logger) (res Result) {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	start := time.Now()
	defer func() {
		if p := recover(); p != nil {
			if logger == nil {
				logger = slog.Default()
			}
			logger.ErrorContext(ctx, "check panicked", "panic", p, "stack", string(debug.Stack()))
			res = Result{Status: Down, Message: fmt.Sprintf("the check crashed: %v", p)}
		}
		if res.Status != Up && res.Status != Down {
			res = Result{Status: Down, Message: fmt.Sprintf("the check gave no valid status (%q)", res.Status)}
		}
		if res.Latency <= 0 {
			res.Latency = time.Since(start)
		}
		res.Message = shorten(strings.TrimSpace(res.Message), MaxMessage)
	}()
	return c.Check(ctx, config)
}

// shorten cuts s to at most n characters, ending in "…" when it cut.
func shorten(s string, n int) string {
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	r := []rune(s)
	return string(r[:n-1]) + "…"
}

// FieldErrors maps a config setting to what is wrong with it.
type FieldErrors map[string]string

func (f FieldErrors) Error() string {
	keys := slices.Sorted(maps.Keys(f))
	parts := make([]string, len(keys))
	for i, k := range keys {
		parts[i] = k + ": " + f[k]
	}
	return "invalid config: " + strings.Join(parts, "; ")
}

// DecodeConfig decodes a config into v, a pointer to the type's config
// struct, and refuses unknown settings. A setting of the wrong kind is a
// FieldErrors.
func DecodeConfig(raw json.RawMessage, v any) error {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	err := dec.Decode(v)
	if err == nil {
		return nil
	}
	var typeErr *json.UnmarshalTypeError
	if errors.As(err, &typeErr) && typeErr.Field != "" {
		return FieldErrors{typeErr.Field: "Use " + kindName(typeErr.Type) + "."}
	}
	if name, ok := strings.CutPrefix(err.Error(), "json: unknown field "); ok {
		return fmt.Errorf("unknown setting %s", name)
	}
	return fmt.Errorf("check the settings: %w", err)
}

func kindName(t reflect.Type) string {
	switch t.Kind() {
	case reflect.String:
		return "text"
	case reflect.Bool:
		return "true or false"
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
		reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		return "a whole number"
	case reflect.Slice:
		return "a list"
	default:
		return "an object"
	}
}

// Registry maps type names to their checkers. It is filled once at start
// and only read after that, so it needs no lock.
type Registry struct {
	types map[string]Checker
}

// NewRegistry returns an empty registry.
func NewRegistry() *Registry {
	return &Registry{types: map[string]Checker{}}
}

// Register adds a type. Types are fixed in code, so an empty or duplicate
// name is a programming error and panics.
func (r *Registry) Register(name string, c Checker) {
	if name == "" {
		panic("check: empty type name")
	}
	if _, dup := r.types[name]; dup {
		panic(fmt.Sprintf("check: type %q registered twice", name))
	}
	r.types[name] = c
}

// Lookup returns the checker for a type name.
func (r *Registry) Lookup(name string) (Checker, bool) {
	c, ok := r.types[name]
	return c, ok
}
