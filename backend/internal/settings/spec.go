// Package settings holds every setting Statusly has, in one typed catalog.
//
// A setting comes from its environment variable (it is then locked), else the
// settings table, else its default. Reads come from an in-memory cache, and a
// change made through one backend reaches the others through Postgres
// NOTIFY, so settings change without a restart. Code therefore reads a
// setting when it needs it, never once at startup.
//
// Secret settings are encrypted at rest with package crypt and only ever
// leave this package masked.
package settings

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
)

// Source says where a setting's current value comes from.
type Source string

// The sources, from strongest to weakest.
const (
	SourceEnv     Source = "env"
	SourceDB      Source = "db"
	SourceDefault Source = "default"
)

var (
	// ErrLocked means the setting comes from its environment variable, so a
	// write would be undone at the next restart.
	ErrLocked = errors.New("setting is set in the environment and can't be changed here")
	// ErrUnknown means no setting has that name.
	ErrUnknown = errors.New("unknown setting")
	// ErrMasked means a secret was sent back in its masked form.
	ErrMasked = errors.New("send the new secret, not the masked one")
	// ErrInvalid matches every *InvalidError.
	ErrInvalid = errors.New("invalid value")
)

// InvalidError is a value that fails a setting's type, options or check.
type InvalidError struct {
	Key string
	Err error
}

func (e *InvalidError) Error() string { return e.Key + ": " + e.Err.Error() }
func (e *InvalidError) Unwrap() error { return e.Err }

// Is makes errors.Is(err, ErrInvalid) true for every InvalidError.
func (e *InvalidError) Is(target error) bool { return target == ErrInvalid }

// spec declares one setting. Name is its row key in the settings table, so it
// never changes once released. Check validates a value, Options limits it to
// a list; neither applies to Default. Secret settings must be strings.
type spec[T comparable] struct {
	Name    string
	Env     string
	Default T
	Check   func(T) error
	Options []T
	Secret  bool
}

// Setting is the typed handle that Get takes.
type Setting[T comparable] struct {
	spec spec[T]
}

// Name returns the setting's key.
func (s Setting[T]) Name() string { return s.spec.Name }

// entry is the untyped view of a Setting that the Store works with.
type entry interface {
	name() string
	envVar() string
	secret() bool
	defaultValue() any
	options() []any
	fromEnv(raw string) (any, error)
	fromJSON(raw []byte) (any, error)
}

var (
	catalog []entry
	byName  = map[string]entry{}
)

// define adds a setting to the catalog. It panics on a mistake in the
// declaration, which every test run catches.
func define[T comparable](s spec[T]) Setting[T] {
	if s.Name == "" || s.Env == "" {
		panic("settings: a setting needs a Name and an Env")
	}
	if _, dup := byName[s.Name]; dup {
		panic("settings: duplicate setting " + s.Name)
	}
	if _, ok := any(s.Default).(string); s.Secret && !ok {
		panic("settings: secret setting " + s.Name + " must be a string")
	}
	set := Setting[T]{spec: s}
	catalog = append(catalog, set)
	byName[s.Name] = set
	return set
}

func (s Setting[T]) name() string      { return s.spec.Name }
func (s Setting[T]) envVar() string    { return s.spec.Env }
func (s Setting[T]) secret() bool      { return s.spec.Secret }
func (s Setting[T]) defaultValue() any { return s.spec.Default }

func (s Setting[T]) options() []any {
	if len(s.spec.Options) == 0 {
		return nil
	}
	out := make([]any, len(s.spec.Options))
	for i, o := range s.spec.Options {
		out[i] = o
	}
	return out
}

// fromEnv parses an environment value: plain text, not JSON, so SIGNUP_OPEN=1
// and SITE_NAME=My status both work.
func (s Setting[T]) fromEnv(raw string) (any, error) {
	var v T
	var err error
	switch p := any(&v).(type) {
	case *string:
		*p = raw
	case *bool:
		*p, err = strconv.ParseBool(raw)
	case *int:
		*p, err = strconv.Atoi(raw)
	default:
		err = json.Unmarshal([]byte(raw), &v)
	}
	if err != nil {
		return nil, &InvalidError{Key: s.spec.Name, Err: fmt.Errorf("%q is not a %T", raw, v)}
	}
	return s.validate(v)
}

// fromJSON parses a value sent through the API or stored in the table.
func (s Setting[T]) fromJSON(raw []byte) (any, error) {
	var v T
	if err := json.Unmarshal(raw, &v); err != nil {
		return nil, &InvalidError{Key: s.spec.Name, Err: fmt.Errorf("must be a %T", v)}
	}
	return s.validate(v)
}

func (s Setting[T]) validate(v T) (any, error) {
	if len(s.spec.Options) > 0 && !slices.Contains(s.spec.Options, v) {
		return nil, &InvalidError{Key: s.spec.Name, Err: fmt.Errorf("must be one of %v", s.spec.Options)}
	}
	if s.spec.Check != nil {
		if err := s.spec.Check(v); err != nil {
			return nil, &InvalidError{Key: s.spec.Name, Err: err}
		}
	}
	return v, nil
}
