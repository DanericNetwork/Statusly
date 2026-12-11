package settings

import (
	"errors"
	"testing"
)

// testSecret exists only in tests: the first catalog has no secret yet.
var testSecret = define(spec[string]{Name: "test_api_key", Env: "STATUSLY_TEST_API_KEY", Secret: true})

func TestCatalog(t *testing.T) {
	envs := map[string]string{}
	for _, e := range catalog {
		if other, dup := envs[e.envVar()]; dup {
			t.Errorf("%s and %s share %s", other, e.name(), e.envVar())
		}
		envs[e.envVar()] = e.name()
	}
	if SignupOpen.spec.Default {
		t.Error("signup_open defaults to true; a shared instance must start closed")
	}
}

func TestDefineRefuses(t *testing.T) {
	tests := []struct {
		name   string
		define func()
	}{
		{"no name", func() { define(spec[string]{Env: "X_NO_NAME"}) }},
		{"no env", func() { define(spec[string]{Name: "x_no_env"}) }},
		{"duplicate", func() { define(spec[string]{Name: "site_name", Env: "X_DUP"}) }},
		{"secret bool", func() { define(spec[bool]{Name: "x_secret_bool", Env: "X_SB", Secret: true}) }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			defer func() {
				if recover() == nil {
					t.Error("define did not panic")
				}
			}()
			tt.define()
		})
	}
}

func TestFromEnv(t *testing.T) {
	tests := []struct {
		name    string
		e       entry
		raw     string
		want    any
		invalid bool
	}{
		{"string", SiteName, "My status", "My status", false},
		{"blank site name", SiteName, "   ", nil, true},
		{"bool 1", SignupOpen, "1", true, false},
		{"bool false", NoIndex, "false", false, false},
		{"bool junk", SignupOpen, "maybe", nil, true},
		{"option", DefaultLanguage, "de", "de", false},
		{"not an option", DefaultLanguage, "fr", nil, true},
		{"url", PublicURL, "https://status.example.com", "https://status.example.com", false},
		{"url no scheme", PublicURL, "status.example.com", nil, true},
		{"url with query", PublicURL, "https://x.example?a=1", nil, true},
		{"zone", TimeZone, "America/New_York", "America/New_York", false},
		{"zone Local", TimeZone, "Local", nil, true},
		{"zone junk", TimeZone, "Mars/Olympus", nil, true},
		{"log level", LogLevel, "debug", "debug", false},
		{"log level junk", LogLevel, "loud", nil, true},
		{"check concurrency", CheckConcurrency, "64", 64, false},
		{"check concurrency zero", CheckConcurrency, "0", nil, true},
		{"check concurrency too high", CheckConcurrency, "1001", nil, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := tt.e.fromEnv(tt.raw)
			if tt.invalid {
				if !errors.Is(err, ErrInvalid) {
					t.Fatalf("fromEnv(%q) error = %v, want ErrInvalid", tt.raw, err)
				}
				return
			}
			if err != nil || got != tt.want {
				t.Fatalf("fromEnv(%q) = %v, %v; want %v", tt.raw, got, err, tt.want)
			}
		})
	}
}

func TestFromJSON(t *testing.T) {
	tests := []struct {
		name    string
		e       entry
		raw     string
		want    any
		invalid bool
	}{
		{"bool", SignupOpen, `true`, true, false},
		{"bool as string", SignupOpen, `"true"`, nil, true},
		{"string", SiteName, `"Ops"`, "Ops", false},
		{"string as number", SiteName, `7`, nil, true},
		{"option", DefaultLanguage, `"en"`, "en", false},
		{"not an option", DefaultLanguage, `"fr"`, nil, true},
		{"smtp host", SMTPHost, `"smtp.example.com"`, "smtp.example.com", false},
		{"smtp host as IP", SMTPHost, `"::1"`, "::1", false},
		{"smtp host empty", SMTPHost, `""`, "", false},
		{"smtp host with port", SMTPHost, `"smtp.example.com:587"`, nil, true},
		{"smtp host as URL", SMTPHost, `"smtp://smtp.example.com"`, nil, true},
		{"smtp port", SMTPPort, `465`, 465, false},
		{"smtp port zero", SMTPPort, `0`, nil, true},
		{"smtp port too high", SMTPPort, `65536`, nil, true},
		{"smtp from", SMTPFrom, `"status@example.com"`, "status@example.com", false},
		{"smtp from with a name", SMTPFrom, `"Status <status@example.com>"`, nil, true},
		{"smtp from not an address", SMTPFrom, `"status"`, nil, true},
		{"smtp tls", SMTPTLS, `"tls"`, "tls", false},
		{"smtp tls unknown", SMTPTLS, `"ssl"`, nil, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := tt.e.fromJSON([]byte(tt.raw))
			if tt.invalid {
				if !errors.Is(err, ErrInvalid) {
					t.Fatalf("fromJSON(%s) error = %v, want ErrInvalid", tt.raw, err)
				}
				return
			}
			if err != nil || got != tt.want {
				t.Fatalf("fromJSON(%s) = %v, %v; want %v", tt.raw, got, err, tt.want)
			}
		})
	}
}

func TestMask(t *testing.T) {
	tests := []struct{ in, want string }{
		{"", ""},
		{"short", "…"},
		{"fifteen-chars!!", "…"},
		{"sk_live_51HxYzAbCdEfa1b2", "sk_live_…a1b2"},
		{"re_AbCdEfGhIjKlMnOp", "re_…MnOp"},
		{"abcdefghijklmnopqrstuvwxyz", "…wxyz"},
		{"tok-ünïcödé-sêcrêt-välüé", "…älüé"}, // prefix too long in bytes: none shown
	}
	for _, tt := range tests {
		if got := Mask(tt.in); got != tt.want {
			t.Errorf("Mask(%q) = %q, want %q", tt.in, got, tt.want)
		}
		if tt.in != "" && !isMasked(Mask(tt.in)) {
			t.Errorf("isMasked(Mask(%q)) = false", tt.in)
		}
	}
}
