// Package check holds the monitor types: each type is a Checker in Go code,
// registered by name in a Registry. A monitor stores its type's name and a
// JSON config that only that type's Checker understands.
//
// The package imports no database code, so the agent binary can use the
// same checkers without Postgres.
package check

import (
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"
)

// Checker is one monitor type.
type Checker interface {
	// Validate checks a monitor's config for this type. A problem with one
	// setting is a FieldErrors keyed by the setting's name in the config;
	// any other error is about the config as a whole.
	Validate(config json.RawMessage) error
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
