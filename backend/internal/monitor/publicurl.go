package monitor

import (
	"encoding/json"
	"net/url"

	"github.com/DanericNetwork/statusly/backend/internal/check/httpcheck"
)

// PublicURL is the address of a monitor as a status page may show it: the
// URL an http monitor checks, without its user, password, query and
// fragment, which can hold secrets. It is nil for other types, which have
// no URL.
func PublicURL(typ string, config []byte) *string {
	if typ != httpcheck.Type {
		return nil
	}
	var c struct {
		URL string `json:"url"`
	}
	if json.Unmarshal(config, &c) != nil {
		return nil
	}
	u, err := url.Parse(c.URL)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return nil
	}
	s := (&url.URL{Scheme: u.Scheme, Host: u.Host, Path: u.Path, RawPath: u.RawPath}).String()
	return &s
}
