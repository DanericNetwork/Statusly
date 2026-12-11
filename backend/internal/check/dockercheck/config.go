package dockercheck

import (
	"encoding/json"
	"strconv"
	"strings"

	"github.com/DanericNetwork/statusly/backend/internal/check"
)

// Config is a docker monitor's config. Only container is required.
type Config struct {
	// Container is the container's name or ID (or a unique prefix of the
	// ID), as `docker inspect` takes it. A leading "/", as Docker writes
	// names in its API, is allowed.
	Container string `json:"container"`
	// RequireHealthy makes the monitor down unless Docker reports the
	// container healthy: unhealthy, still starting, or without a health
	// check at all is down then.
	RequireHealthy bool `json:"require_healthy"`
}

// MaxContainer is the longest container name or ID accepted. Docker sets
// no limit of its own; real names stay far below it.
const MaxContainer = 255

// parse decodes and checks a config. A problem with one setting is a
// check.FieldErrors.
func parse(raw json.RawMessage) (Config, error) {
	var c Config
	if err := check.Decode(raw, &c); err != nil {
		return c, err
	}
	c.Container = strings.TrimPrefix(strings.TrimSpace(c.Container), "/")
	if msg := checkContainer(c.Container); msg != "" {
		return c, check.FieldErrors{"container": msg}
	}
	return c, nil
}

// checkContainer says what is wrong with a container name or ID, or "".
// Docker names and IDs both match [a-zA-Z0-9][a-zA-Z0-9_.-]*, so anything
// else can't name a container, and the name is safe in a URL path.
func checkContainer(name string) string {
	switch {
	case name == "":
		return "Enter the container's name or ID."
	case len(name) > MaxContainer:
		return "Use at most " + strconv.Itoa(MaxContainer) + " characters."
	case !validName(name):
		return "Enter a container name or ID, such as web or 3f2a9c1b7d4e."
	}
	return ""
}

func validName(s string) bool {
	if !isAlnum(s[0]) {
		return false
	}
	for i := 1; i < len(s); i++ {
		if c := s[i]; !isAlnum(c) && c != '_' && c != '.' && c != '-' {
			return false
		}
	}
	return true
}

func isAlnum(c byte) bool {
	return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9'
}
