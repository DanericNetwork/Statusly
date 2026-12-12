package crypt

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"
)

// ConfigSecrets are the secret settings of a JSON config object, such as an
// http monitor's basic auth password or a webhook's signing secret. They are
// stored encrypted, shown only as a mask, and decrypted right before use. A
// client that edits a config leaves a secret out to keep it, and sends ""
// or null to remove it.
type ConfigSecrets struct {
	Box *Box
	// Context is prefixed to each secret's path to form its encryption
	// context, e.g. "monitor_config:" -> "monitor_config:basic_auth.password".
	// It binds a ciphertext to its setting, so it only decrypts as that.
	Context string
	// Paths are dot-separated paths to string settings, e.g.
	// "basic_auth.password".
	Paths []string
}

// Seal encrypts the secrets of a config that passed validation, for
// storing. A secret left out keeps its value from prev, the stored config it
// replaces (nil for none). A mask sent back is refused, so a mask is never
// stored as the secret. fields is keyed by the secret's path and nil when
// all is well.
func (c ConfigSecrets) Seal(config, prev json.RawMessage) (sealed json.RawMessage, fields map[string]string, err error) {
	if len(c.Paths) == 0 {
		return config, nil, nil
	}
	doc, err := decodeObject(config)
	if err != nil {
		return nil, nil, err
	}
	var old map[string]any
	if prev != nil {
		if old, err = decodeObject(prev); err != nil {
			return nil, nil, err
		}
	}
	for _, path := range c.Paths {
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
		case v == nil || (isString && str == ""):
			delete(parent, key)
		case !isString:
			fields = addField(fields, path, "Use text.")
		case IsMasked(str):
			fields = addField(fields, path, "Enter the secret itself, not its mask. Leave it out to keep the stored one.")
		default:
			if parent[key], err = c.Box.Encrypt([]byte(str), c.Context+path); err != nil {
				return nil, nil, err
			}
		}
	}
	if fields != nil {
		return nil, fields, nil
	}
	out, err := json.Marshal(doc)
	return out, nil, err
}

// Resolve completes a config that was sent, so that validation sees the
// secrets a save would store, which matters for a required secret such as
// a webhook URL that holds a token. A secret left out is decrypted from
// prev, the stored config it replaces (nil for none); "" or null removes
// it; a mask sent back is refused, as in Seal. The result holds plain
// secrets: Seal it with a nil prev to store it.
func (c ConfigSecrets) Resolve(config, prev json.RawMessage) (plain json.RawMessage, fields map[string]string, err error) {
	if len(c.Paths) == 0 {
		return config, nil, nil
	}
	doc, err := decodeObject(config)
	if err != nil {
		return nil, nil, err
	}
	var old map[string]any
	if prev != nil {
		if old, err = decodeObject(prev); err != nil {
			return nil, nil, err
		}
	}
	for _, path := range c.Paths {
		parent, key := locate(doc, path)
		if parent == nil {
			continue // the object that would hold it isn't there
		}
		v, sent := parent[key]
		switch str, isString := v.(string); {
		case !sent:
			oldParent, _ := locate(old, path)
			sealed, _ := oldParent[key].(string)
			if sealed == "" {
				continue
			}
			kept, err := c.Box.Decrypt(sealed, c.Context+path)
			if err != nil {
				return nil, nil, fmt.Errorf("%s: %w", path, err)
			}
			parent[key] = string(kept)
		case v == nil || (isString && str == ""):
			delete(parent, key)
		case !isString:
			fields = addField(fields, path, "Use text.")
		case IsMasked(str):
			fields = addField(fields, path, "Enter the secret itself, not its mask. Leave it out to keep the stored one.")
		}
	}
	if fields != nil {
		return nil, fields, nil
	}
	out, err := json.Marshal(doc)
	return out, nil, err
}

func addField(fields map[string]string, path, msg string) map[string]string {
	if fields == nil {
		fields = map[string]string{}
	}
	fields[path] = msg
	return fields
}

// Open decrypts the secrets of a stored config, for use.
func (c ConfigSecrets) Open(config json.RawMessage) (json.RawMessage, error) {
	return c.mapSecrets(config, func(path, sealed string) (string, error) {
		plain, err := c.Box.Decrypt(sealed, c.Context+path)
		if err != nil {
			return "", fmt.Errorf("%s: %w", path, err)
		}
		return string(plain), nil
	})
}

// Plain decrypts the secrets of a stored config and returns them by path,
// without the rest of the config. It is nil when the config holds none. An
// export carries them, so another server can encrypt them under its key.
func (c ConfigSecrets) Plain(config json.RawMessage) (map[string]string, error) {
	var out map[string]string
	_, err := c.mapSecrets(config, func(path, sealed string) (string, error) {
		plain, err := c.Box.Decrypt(sealed, c.Context+path)
		if err != nil {
			return "", fmt.Errorf("%s: %w", path, err)
		}
		if out == nil {
			out = map[string]string{}
		}
		out[path] = string(plain)
		return sealed, nil
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// Reseal encrypts a stored config's secrets again, from plain: their
// values by path, as Plain returns them. A restore uses it, with the Box of
// the server it restores onto, on a config that came from another server.
// Every secret the config holds must be in plain, and only those.
func (c ConfigSecrets) Reseal(config json.RawMessage, plain map[string]string) (json.RawMessage, error) {
	used := 0
	out, err := c.mapSecrets(config, func(path, _ string) (string, error) {
		v, ok := plain[path]
		if !ok {
			return "", fmt.Errorf("%s: no value for this secret", path)
		}
		used++
		return c.Box.Encrypt([]byte(v), c.Context+path)
	})
	if err != nil {
		return nil, err
	}
	if used != len(plain) {
		return nil, fmt.Errorf("%d secret values for %d secrets", len(plain), used)
	}
	return out, nil
}

// Mask replaces the secrets of a stored config with their masks, for
// showing. A secret that can't be decrypted shows as the bare mask mark.
func (c ConfigSecrets) Mask(config json.RawMessage) (json.RawMessage, error) {
	return c.mapSecrets(config, func(path, sealed string) (string, error) {
		plain, err := c.Box.Decrypt(sealed, c.Context+path)
		if err != nil {
			return Mask("x"), nil
		}
		return Mask(string(plain)), nil
	})
}

// mapSecrets replaces every stored secret of a config with f's answer.
func (c ConfigSecrets) mapSecrets(config json.RawMessage, f func(path, sealed string) (string, error)) (json.RawMessage, error) {
	if len(c.Paths) == 0 {
		return config, nil
	}
	doc, err := decodeObject(config)
	if err != nil {
		return nil, err
	}
	changed := false
	for _, path := range c.Paths {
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
		return nil, fmt.Errorf("config: %w", err)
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
