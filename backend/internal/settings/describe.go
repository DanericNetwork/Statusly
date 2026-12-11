package settings

import (
	"fmt"

	"github.com/DanericNetwork/statusly/backend/internal/crypt"
)

// Info describes one setting for the admin API. A secret's Value and Default
// are masked; its real value never leaves the package.
type Info struct {
	Key     string `json:"key"`
	Env     string `json:"env"`
	Value   any    `json:"value"`
	Default any    `json:"default"`
	Options []any  `json:"options,omitempty"`
	Source  Source `json:"source"`
	Locked  bool   `json:"locked"`
	Secret  bool   `json:"secret"`
}

// List describes every setting, in catalog order.
func (s *Store) List() []Info {
	out := make([]Info, len(catalog))
	for i, e := range catalog {
		out[i] = s.describe(e)
	}
	return out
}

// Describe describes one setting, or returns ErrUnknown.
func (s *Store) Describe(key string) (Info, error) {
	e, ok := byName[key]
	if !ok {
		return Info{}, fmt.Errorf("%w: %s", ErrUnknown, key)
	}
	return s.describe(e), nil
}

func (s *Store) describe(e entry) Info {
	v, src := s.lookup(e)
	def := e.defaultValue()
	if e.secret() {
		v, def = crypt.Mask(v.(string)), crypt.Mask(def.(string))
	}
	return Info{
		Key:     e.name(),
		Env:     e.envVar(),
		Value:   v,
		Default: def,
		Options: e.options(),
		Source:  src,
		Locked:  src == SourceEnv,
		Secret:  e.secret(),
	}
}
