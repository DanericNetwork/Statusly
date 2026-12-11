package monitor

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/DanericNetwork/statusly/backend/internal/check"
	"github.com/DanericNetwork/statusly/backend/internal/crypt"
)

// Secrets in a config, such as an http monitor's basic auth password, are
// the settings a check.SecretHolder names. They are stored encrypted, the
// API shows only a mask, and the check engine decrypts them right before a
// check. A client that edits a monitor leaves a secret out to keep it, and
// sends "" or null to remove it.

// secretContext binds a stored secret to its setting, so a ciphertext only
// decrypts as the setting it was made for.
func secretContext(path string) string { return "monitor_config:" + path }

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
	paths := s.secretPaths(typ)
	if len(paths) == 0 {
		return config, nil, nil
	}
	doc, err := decodeObject(config)
	if err != nil {
		return nil, nil, err
	}
	var old map[string]any
	if prevType == typ && prev != nil {
		if old, err = decodeObject(prev); err != nil {
			return nil, nil, err
		}
	}
	fields := map[string]string{}
	for _, path := range paths {
		parent, key := locate(doc, path)
		if parent == nil {
			continue // the object that would hold it isn't there
		}
		v, sent := parent[key]
		switch str, isString := v.(string); {
		case !sent:
			if oldParent, _ := locate(old, path); oldParent != nil {
				if kept, ok := oldParent[key]; ok {
					parent[key] = kept
				}
			}
		case v == nil || str == "":
			delete(parent, key)
		case !isString:
			fields["config."+path] = "Use text."
		case crypt.IsMasked(str):
			fields["config."+path] = "Enter the secret itself, not its mask. Leave it out to keep the stored one."
		default:
			if parent[key], err = s.box.Encrypt([]byte(str), secretContext(path)); err != nil {
				return nil, nil, err
			}
		}
	}
	if len(fields) > 0 {
		return nil, fields, nil
	}
	out, err := json.Marshal(doc)
	return out, nil, err
}

// open decrypts the secrets of a stored config, for a check.
func (s *Service) open(typ string, config json.RawMessage) (json.RawMessage, error) {
	return s.mapSecrets(typ, config, func(path, sealed string) (string, error) {
		plain, err := s.box.Decrypt(sealed, secretContext(path))
		if err != nil {
			return "", fmt.Errorf("%s: %w", path, err)
		}
		return string(plain), nil
	})
}

// masked replaces the secrets of a stored config with their masks, for the
// API. A secret that can't be decrypted shows as the bare mask mark.
func (s *Service) masked(typ string, config json.RawMessage) json.RawMessage {
	out, err := s.mapSecrets(typ, config, func(path, sealed string) (string, error) {
		plain, err := s.box.Decrypt(sealed, secretContext(path))
		if err != nil {
			return crypt.Mask("x"), nil
		}
		return crypt.Mask(string(plain)), nil
	})
	if err != nil {
		// A stored config is a JSON object, so this doesn't happen; if it
		// does, show none of it rather than a secret.
		s.log.Error("masking a monitor config failed", "type", typ, "error", err)
		return json.RawMessage("{}")
	}
	return out
}

// mapSecrets replaces every stored secret of a config with f's answer.
func (s *Service) mapSecrets(typ string, config json.RawMessage, f func(path, sealed string) (string, error)) (json.RawMessage, error) {
	paths := s.secretPaths(typ)
	if len(paths) == 0 {
		return config, nil
	}
	doc, err := decodeObject(config)
	if err != nil {
		return nil, err
	}
	changed := false
	for _, path := range paths {
		parent, key := locate(doc, path)
		sealed, _ := parent[key].(string)
		if sealed == "" {
			continue
		}
		if parent[key], err = f(path, sealed); err != nil {
			return nil, err
		}
		changed = true
	}
	if !changed {
		return config, nil
	}
	return json.Marshal(doc)
}

// decodeObject decodes a JSON object and keeps its numbers as written.
func decodeObject(raw json.RawMessage) (map[string]any, error) {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var doc map[string]any
	if err := dec.Decode(&doc); err != nil {
		return nil, fmt.Errorf("monitor config: %w", err)
	}
	return doc, nil
}

// locate returns the object that holds a dot-separated path's last key,
// and that key. The object is nil when a step on the way is missing or not
// an object.
func locate(doc map[string]any, path string) (map[string]any, string) {
	steps := strings.Split(path, ".")
	cur := doc
	for _, step := range steps[:len(steps)-1] {
		next, ok := cur[step].(map[string]any)
		if !ok {
			return nil, ""
		}
		cur = next
	}
	return cur, steps[len(steps)-1]
}
