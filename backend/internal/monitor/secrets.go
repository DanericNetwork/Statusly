package monitor

import (
	"encoding/json"

	"github.com/DanericNetwork/statusly/backend/internal/check"
	"github.com/DanericNetwork/statusly/backend/internal/crypt"
)

// Secrets in a config, such as an http monitor's basic auth password, are
// the settings a check.SecretHolder names. They are stored encrypted, the
// API shows only a mask, and the check engine decrypts them right before a
// check. A client that edits a monitor leaves a secret out to keep it, and
// sends "" or null to remove it.

// ConfigSecretContext prefixes the encryption context of a config's secrets.
// It binds a stored secret to its setting; it must not change, or stored
// secrets won't open.
const ConfigSecretContext = "monitor_config:" //nolint:gosec // an encryption context, not a credential

// secrets returns a type's secret settings.
func (s *Service) secrets(typ string) crypt.ConfigSecrets {
	return crypt.ConfigSecrets{Box: s.box, Context: ConfigSecretContext, Paths: s.secretPaths(typ)}
}

// secretPaths returns a type's secret settings, or nil.
func (s *Service) secretPaths(typ string) []string {
	c, ok := s.checks.Lookup(typ)
	if !ok {
		return nil
	}
	if h, ok := c.(check.SecretHolder); ok {
		return h.Secrets()
	}
	return nil
}

// seal encrypts the secrets of a config that passed validation, for
// storing. A secret left out keeps its value from prev, the stored config
// it replaces, when that is of the same type. A mask sent back is refused,
// under its field, so a mask is never stored as the secret.
func (s *Service) seal(typ string, config json.RawMessage, prevType string, prev json.RawMessage) (json.RawMessage, map[string]string, error) {
	if prevType != typ {
		prev = nil
	}
	sealed, fields, err := s.secrets(typ).Seal(config, prev)
	if fields != nil {
		prefixed := make(map[string]string, len(fields))
		for path, msg := range fields {
			prefixed["config."+path] = msg
		}
		return nil, prefixed, err
	}
	return sealed, nil, err
}

// open decrypts the secrets of a stored config, for a check.
func (s *Service) open(typ string, config json.RawMessage) (json.RawMessage, error) {
	return s.secrets(typ).Open(config)
}

// masked replaces the secrets of a stored config with their masks, for the
// API. A secret that can't be decrypted shows as the bare mask mark.
func (s *Service) masked(typ string, config json.RawMessage) json.RawMessage {
	out, err := s.secrets(typ).Mask(config)
	if err != nil {
		// A stored config is a JSON object, so this doesn't happen; if it
		// does, show none of it rather than a secret.
		s.log.Error("masking a monitor config failed", "type", typ, "error", err)
		return json.RawMessage("{}")
	}
	return out
}
