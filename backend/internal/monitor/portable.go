package monitor

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/DanericNetwork/statusly/backend/internal/store"
)

// The config file (internal/configdoc) writes monitors through the
// functions here, in its own transaction, so a monitor it imports is
// validated, sealed and scheduled exactly like one saved in the editor.

// Settings are everything a config file says about a monitor, with names
// already resolved to ids. Config holds plain secrets; a secret left out
// keeps its stored value on an update and is unset on a create.
type Settings struct {
	Name            string
	Type            string
	Config          json.RawMessage
	IntervalSeconds int32
	TimeoutSeconds  int32
	Retries         int32
	Paused          bool
	Tags            []string
	// Locations are LocationMaster and agents' ids (AgentLocation).
	Locations    []string
	Confirmation string
	// PublicURL is the address status pages show, or "" for none.
	PublicURL string
	// ChannelIDs are the channels to link; nil takes the default channels
	// on a create and keeps the links on an update.
	ChannelIDs *[]int64
}

// DefaultSettings are the settings of a new monitor the file says nothing
// more about.
func DefaultSettings() Settings {
	d := defaults()
	return Settings{
		Config: d.config, IntervalSeconds: d.interval, TimeoutSeconds: d.timeout, Tags: []string{},
		Locations: []string{LocationMaster}, Confirmation: string(d.confirmation),
	}
}

func (st Settings) input() input {
	return input{
		Name: &st.Name, Type: &st.Type, Config: st.Config,
		IntervalSeconds: &st.IntervalSeconds, TimeoutSeconds: &st.TimeoutSeconds, Retries: &st.Retries,
		Tags: &st.Tags, ChannelIDs: st.ChannelIDs, Locations: &st.Locations, Confirmation: &st.Confirmation,
		PublicURL: &st.PublicURL,
	}
}

// SecretPaths returns the secret settings of a monitor type, or nil.
func (s *Service) SecretPaths(typ string) []string { return s.secretPaths(typ) }

// PlainSecrets decrypts the secrets of a stored config, by path.
func (s *Service) PlainSecrets(typ string, config json.RawMessage) (map[string]string, error) {
	return s.secrets(typ).Plain(config)
}

// CreateIn stores a new monitor from st, in q's transaction. A validation
// problem is an error FieldProblems reads.
func (s *Service) CreateIn(ctx context.Context, q *store.Queries, st Settings) (store.Monitor, error) {
	v := defaults()
	v.apply(st.input())
	if fields := s.validate(v); fields != nil {
		return store.Monitor{}, &invalidError{fields: fields}
	}
	now := s.now()
	row, err := s.createIn(ctx, q, v, now)
	if err != nil || !st.Paused {
		return row, err
	}
	return s.pauseIn(ctx, q, row, now)
}

// UpdateIn gives the monitor id the settings st, in q's transaction. A
// validation problem is an error FieldProblems reads; a monitor that
// checks an agent's host is refused, as its agent owns it.
func (s *Service) UpdateIn(ctx context.Context, q *store.Queries, id int64, st Settings) (store.Monitor, error) {
	now := s.now()
	old, err := lock(ctx, q, id)
	if err != nil {
		return old, err
	}
	if old.HostOfAgent != nil {
		return old, &invalidError{fields: map[string]string{"name": "This monitor checks an agent's host; change it in the agent's settings."}}
	}
	row, err := s.updateIn(ctx, q, old, st.input(), now)
	if err != nil {
		return row, err
	}
	if row, err = lock(ctx, q, id); err != nil {
		return row, err
	}
	switch {
	case st.Paused && !row.Paused:
		return s.pauseIn(ctx, q, row, now)
	case !st.Paused && row.Paused:
		return s.resumeIn(ctx, q, row, now)
	}
	return row, nil
}

// FieldProblems returns the problems per field of a refused CreateIn or
// UpdateIn, or nil for any other error.
func FieldProblems(err error) map[string]string {
	if e, ok := errors.AsType[*invalidError](err); ok {
		return e.fields
	}
	return nil
}
