package notification

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/DanericNetwork/statusly/backend/internal/store"
)

// The config file (internal/configdoc) writes channels through the
// functions here, in its own transaction, so a channel it imports is
// validated and sealed exactly like one saved in the settings.

// Settings are everything a config file says about a channel. Config holds
// plain secrets; a secret left out keeps its stored value on an update and
// is unset on a create.
type Settings struct {
	Name      string
	Type      string
	Config    json.RawMessage
	IsDefault bool
	Enabled   bool
}

// DefaultSettings are the settings of a new channel the file says nothing
// more about.
func DefaultSettings() Settings {
	d := defaults()
	return Settings{Config: d.config, IsDefault: d.isDefault, Enabled: d.enabled}
}

func (st Settings) input() input {
	return input{Name: &st.Name, Type: &st.Type, Config: st.Config, IsDefault: &st.IsDefault, Enabled: &st.Enabled}
}

// SecretPaths returns the secret settings of a channel type, or nil.
func (s *Service) SecretPaths(typ string) []string { return s.secrets(typ).Paths }

// PlainSecrets decrypts the secrets of a stored config, by path.
func (s *Service) PlainSecrets(typ string, config json.RawMessage) (map[string]string, error) {
	return s.secrets(typ).Plain(config)
}

// CreateIn stores a new channel from st, in q's transaction. A validation
// problem is an error FieldProblems reads.
func (s *Service) CreateIn(ctx context.Context, q *store.Queries, st Settings) (store.NotificationChannel, error) {
	v := defaults()
	v.apply(st.input())
	return s.createIn(ctx, q, v)
}

// UpdateIn gives the channel id the settings st, in q's transaction. A
// validation problem is an error FieldProblems reads.
func (s *Service) UpdateIn(ctx context.Context, q *store.Queries, id int64, st Settings) (store.NotificationChannel, error) {
	return s.updateIn(ctx, q, id, st.input())
}

// FieldProblems returns the problems per field of a refused CreateIn or
// UpdateIn, or nil for any other error.
func FieldProblems(err error) map[string]string {
	if e, ok := errors.AsType[*invalidError](err); ok {
		return e.fields
	}
	return nil
}

// Unavailable returns why a new channel of type typ would be refused now,
// such as email before the SMTP settings are filled in, or "".
func (s *Service) Unavailable(typ string) string {
	return s.unavailable(typ)["type"]
}
