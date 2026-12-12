package crypt

import (
	"encoding/json"
	"maps"
	"testing"
)

func testSecrets(t *testing.T, context string) ConfigSecrets {
	t.Helper()
	box, err := New(testKey(1))
	if err != nil {
		t.Fatal(err)
	}
	return ConfigSecrets{Box: box, Context: context, Paths: []string{"token", "auth.password"}}
}

func decode(t *testing.T, raw json.RawMessage) map[string]any {
	t.Helper()
	doc, err := decodeObject(raw)
	if err != nil {
		t.Fatal(err)
	}
	return doc
}

func TestConfigSecretsSeal(t *testing.T) {
	c := testSecrets(t, "test:")
	prev, fields, err := c.Seal(json.RawMessage(`{"token":"old","auth":{"password":"oldpw"}}`), nil)
	if err != nil || fields != nil {
		t.Fatalf("sealing prev: %v %v", fields, err)
	}
	tests := []struct {
		name   string
		config string
		prev   json.RawMessage
		fields map[string]string
		// want maps a path to its expected plain value; "" means absent.
		want map[string]string
	}{
		{"new secret encrypted", `{"token":"abc","n":1.50}`, nil, nil, map[string]string{"token": "abc"}},
		{"left out keeps prev", `{"auth":{}}`, prev, nil, map[string]string{"token": "old", "auth.password": "oldpw"}},
		{"empty removes", `{"token":"","auth":{"password":null}}`, prev, nil, map[string]string{"token": "", "auth.password": ""}},
		{"mask refused", `{"token":"` + Mask("abcdef") + `"}`, prev, map[string]string{"token": "Enter the secret itself, not its mask. Leave it out to keep the stored one."}, nil},
		{"non-string refused", `{"token":5}`, nil, map[string]string{"token": "Use text."}, nil},
		{"missing parent skipped", `{"token":"abc"}`, prev, nil, map[string]string{"token": "abc", "auth.password": ""}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			sealed, fields, err := c.Seal(json.RawMessage(tt.config), tt.prev)
			if err != nil {
				t.Fatal(err)
			}
			if !maps.Equal(fields, tt.fields) {
				t.Fatalf("fields = %v, want %v", fields, tt.fields)
			}
			if tt.fields != nil {
				return
			}
			doc := decode(t, sealed)
			if tok, ok := doc["token"].(string); ok && tok == "abc" {
				t.Fatal("token stored in plain text")
			}
			opened, err := c.Open(sealed)
			if err != nil {
				t.Fatal(err)
			}
			plain := decode(t, opened)
			for path, want := range tt.want {
				parent, key := locate(plain, path)
				got, _ := parent[key].(string)
				if got != want {
					t.Errorf("%s = %q, want %q", path, got, want)
				}
			}
			if n, ok := plain["n"]; ok && n.(json.Number).String() != "1.50" {
				t.Errorf("n = %v, want 1.50 as written", n)
			}
		})
	}
}

func TestConfigSecretsResolve(t *testing.T) {
	c := testSecrets(t, "test:")
	prev, fields, err := c.Seal(json.RawMessage(`{"token":"old","auth":{"password":"oldpw"}}`), nil)
	if err != nil || fields != nil {
		t.Fatalf("sealing prev: %v %v", fields, err)
	}
	mask := "Enter the secret itself, not its mask. Leave it out to keep the stored one."
	tests := []struct {
		name   string
		config string
		prev   json.RawMessage
		want   string // the plain config
		fields map[string]string
	}{
		{"sent as is", `{"token":"abc","n":1.50}`, prev, `{"n":1.50,"token":"abc"}`, nil},
		{"left out keeps prev", `{"auth":{}}`, prev, `{"auth":{"password":"oldpw"},"token":"old"}`, nil},
		{"left out without prev", `{"auth":{}}`, nil, `{"auth":{}}`, nil},
		{"empty removes", `{"token":"","auth":{"password":null}}`, prev, `{"auth":{}}`, nil},
		{"missing parent skipped", `{"token":"abc"}`, prev, `{"token":"abc"}`, nil},
		{"mask refused", `{"token":"` + Mask("abcdef") + `"}`, prev, "", map[string]string{"token": mask}},
		{"non-string refused", `{"token":5}`, nil, "", map[string]string{"token": "Use text."}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			plain, fields, err := c.Resolve(json.RawMessage(tt.config), tt.prev)
			if err != nil {
				t.Fatal(err)
			}
			if !maps.Equal(fields, tt.fields) {
				t.Fatalf("fields = %v, want %v", fields, tt.fields)
			}
			if string(plain) != tt.want {
				t.Errorf("plain = %s, want %s", plain, tt.want)
			}
		})
	}

	// A kept secret that doesn't decrypt is an error, not a removed secret.
	other := c
	other.Context = "other:"
	if _, _, err := other.Resolve(json.RawMessage(`{}`), prev); err == nil {
		t.Error("resolved a secret sealed under another context")
	}
}

func TestConfigSecretsMask(t *testing.T) {
	c := testSecrets(t, "test:")
	sealed, _, err := c.Seal(json.RawMessage(`{"token":"abcdefgh","auth":{"password":"pw"}}`), nil)
	if err != nil {
		t.Fatal(err)
	}
	doc := decode(t, sealed)
	doc["auth"].(map[string]any)["password"] = "garbage"
	broken, err := json.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}
	masked, err := c.Mask(broken)
	if err != nil {
		t.Fatal(err)
	}
	got := decode(t, masked)
	if got["token"] != Mask("abcdefgh") {
		t.Errorf("token = %v, want %q", got["token"], Mask("abcdefgh"))
	}
	if pw := got["auth"].(map[string]any)["password"]; pw != Mask("x") {
		t.Errorf("password = %v, want %q", pw, Mask("x"))
	}
}

func TestConfigSecretsContextBinding(t *testing.T) {
	a := testSecrets(t, "a:")
	sealed, _, err := a.Seal(json.RawMessage(`{"token":"abc"}`), nil)
	if err != nil {
		t.Fatal(err)
	}
	b := a
	b.Context = "b:"
	if _, err := b.Open(sealed); err == nil {
		t.Fatal("opened a secret under another context")
	}
}

func TestConfigSecretsNoPaths(t *testing.T) {
	c := ConfigSecrets{}
	config := json.RawMessage(`not json`)
	sealed, fields, err := c.Seal(config, nil)
	if err != nil || fields != nil || string(sealed) != string(config) {
		t.Errorf("Seal = %s %v %v", sealed, fields, err)
	}
	if opened, err := c.Open(config); err != nil || string(opened) != string(config) {
		t.Errorf("Open = %s %v", opened, err)
	}
	if masked, err := c.Mask(config); err != nil || string(masked) != string(config) {
		t.Errorf("Mask = %s %v", masked, err)
	}
}

func TestConfigSecretsReseal(t *testing.T) {
	old := testSecrets(t, "test:")
	sealed, _, err := old.Seal(json.RawMessage(`{"url":"x","token":"tk","auth":{"password":"pw"}}`), nil)
	if err != nil {
		t.Fatal(err)
	}
	plain, err := old.Plain(sealed)
	if err != nil {
		t.Fatal(err)
	}

	box, err := New(testKey(2))
	if err != nil {
		t.Fatal(err)
	}
	other := ConfigSecrets{Box: box, Context: "test:", Paths: old.Paths}
	resealed, err := other.Reseal(sealed, plain)
	if err != nil {
		t.Fatalf("Reseal: %v", err)
	}
	opened, err := other.Open(resealed)
	if err != nil {
		t.Fatalf("Open under the new key: %v", err)
	}
	doc := decode(t, opened)
	if doc["url"] != "x" || doc["token"] != "tk" || doc["auth"].(map[string]any)["password"] != "pw" {
		t.Errorf("opened = %s", opened)
	}

	if _, err := other.Reseal(sealed, map[string]string{"token": "tk"}); err == nil {
		t.Error("Reseal passed with a secret missing")
	}
	extra := maps.Clone(plain)
	extra["other"] = "x"
	if _, err := other.Reseal(sealed, extra); err == nil {
		t.Error("Reseal passed with a value for a secret the config doesn't hold")
	}
	if out, err := other.Reseal(json.RawMessage(`{"url":"x"}`), nil); err != nil || string(out) != `{"url":"x"}` {
		t.Errorf("Reseal without secrets = %s, %v", out, err)
	}
}
