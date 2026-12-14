package monitor

import "testing"

func TestPublicURL(t *testing.T) {
	for _, c := range []struct{ typ, config, want string }{
		{"http", `{"url":"https://example.com"}`, "https://example.com"},
		{"http", `{"url":"http://example.com:8080/health"}`, "http://example.com:8080/health"},
		{"http", `{"url":"https://user:secret@example.com/a%2Fb?token=secret#secret"}`, "https://example.com/a%2Fb"},
		{"http", `{"url":"ftp://example.com"}`, ""},
		{"http", `{"url":"example.com"}`, ""},
		{"http", `{}`, ""},
		{"tcp", `{"url":"https://example.com"}`, ""},
	} {
		got := ""
		if u := PublicURL(c.typ, []byte(c.config)); u != nil {
			got = *u
		}
		if got != c.want {
			t.Errorf("PublicURL(%q, %s) = %q, want %q", c.typ, c.config, got, c.want)
		}
	}
}
