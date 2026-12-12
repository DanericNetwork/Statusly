package configdoc

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"
)

// decodeObject decodes a JSON object and keeps its numbers as written.
func decodeObject(raw json.RawMessage) (map[string]any, error) {
	d := json.NewDecoder(bytes.NewReader(raw))
	d.UseNumber()
	var out map[string]any
	if err := d.Decode(&out); err != nil {
		return nil, err
	}
	if out == nil {
		return nil, fmt.Errorf("configdoc: config is not an object")
	}
	return out, nil
}

// locate returns the object that holds a dot-separated path's last key,
// and that key. The object is nil when a step on the way is missing or
// not an object.
func locate(doc map[string]any, path string) (map[string]any, string) {
	keys := strings.Split(path, ".")
	obj := doc
	for _, k := range keys[:len(keys)-1] {
		next, ok := obj[k].(map[string]any)
		if !ok {
			return nil, ""
		}
		obj = next
	}
	return obj, keys[len(keys)-1]
}

// stripSecrets returns a stored config without its secret settings, which
// are sealed, so two seals of one secret differ. With wrap, each secret
// that has a value is replaced by a Secret without one, as an export
// writes it; otherwise it is left out.
func stripSecrets(config json.RawMessage, paths []string, wrap bool) (map[string]any, error) {
	doc, err := decodeObject(config)
	if err != nil {
		return nil, err
	}
	for _, p := range paths {
		obj, key := locate(doc, p)
		if obj == nil {
			continue
		}
		v, ok := obj[key]
		if !ok {
			continue
		}
		if s, isString := v.(string); wrap && isString && s != "" {
			obj[key] = Secret{Secret: true}
		} else {
			delete(obj, key)
		}
	}
	return doc, nil
}

// unwrapSecrets turns a config from a file into one a write takes. A
// Secret with a value, or a plain string, is the value; a Secret without
// one, or null, is left out, so a matched object keeps its stored secret.
// open lists the secrets left out that way. A Secret at a setting that
// isn't secret is a problem, keyed by its path.
func unwrapSecrets(config json.RawMessage, paths []string) (out json.RawMessage, open []string, fields map[string]string, err error) {
	if len(config) == 0 || bytes.Equal(bytes.TrimSpace(config), []byte("null")) {
		return json.RawMessage("{}"), nil, nil, nil
	}
	doc, err := decodeObject(config)
	if err != nil {
		return nil, nil, map[string]string{"": "Write the settings as a JSON object."}, nil
	}
	secret := make(map[string]bool, len(paths))
	for _, p := range paths {
		secret[p] = true
		obj, key := locate(doc, p)
		if obj == nil {
			continue
		}
		v, ok := obj[key]
		if !ok {
			continue
		}
		switch v := v.(type) {
		case nil:
			delete(obj, key)
			open = append(open, p)
		case string:
		case map[string]any:
			value, isSecret := secretValue(v)
			switch {
			case !isSecret:
				fields = addField(fields, p, `Write the secret as a string or as {"secret": true, "value": "..."}.`)
			case value == nil:
				delete(obj, key)
				open = append(open, p)
			default:
				obj[key] = *value
			}
		default:
			fields = addField(fields, p, "Write the secret as a string.")
		}
	}
	walkSecrets(doc, "", func(path string) {
		if !secret[path] {
			fields = addField(fields, path, "This setting isn't a secret; write its value.")
		}
	})
	if fields != nil {
		return nil, nil, fields, nil
	}
	out, err = json.Marshal(doc)
	return out, open, nil, err
}

// secretValue reads an object as a Secret: whether it is one, and its
// value, nil for none.
func secretValue(obj map[string]any) (*string, bool) {
	if obj["secret"] != true || len(obj) > 2 {
		return nil, false
	}
	v, ok := obj["value"]
	if len(obj) == 2 && !ok {
		return nil, false
	}
	switch v := v.(type) {
	case nil:
		return nil, true
	case string:
		return &v, true
	}
	return nil, false
}

// walkSecrets calls f with the path of every Secret left in doc.
func walkSecrets(doc map[string]any, prefix string, f func(path string)) {
	for k, v := range doc {
		obj, ok := v.(map[string]any)
		if !ok {
			continue
		}
		if _, isSecret := secretValue(obj); isSecret {
			f(prefix + k)
			continue
		}
		walkSecrets(obj, prefix+k+".", f)
	}
}

func addField(fields map[string]string, path, msg string) map[string]string {
	if fields == nil {
		fields = map[string]string{}
	}
	fields[path] = msg
	return fields
}
