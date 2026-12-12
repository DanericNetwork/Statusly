package main

import (
	"strings"
	"testing"
)

// In the compose file the agent starts with compose, which brings up the
// socket proxy; elsewhere with statusly agent run.
func TestStartHint(t *testing.T) {
	tests := []struct{ dockerHost, want string }{
		{"tcp://docker-proxy:2375", "docker compose --profile docker up -d"},
		{"", "statusly agent run"},
		{"unix:///var/run/docker.sock", "statusly agent run"},
		{"tcp://10.0.0.5:2375", "statusly agent run"},
	}
	for _, tt := range tests {
		if got := startHint(tt.dockerHost); !strings.Contains(got, tt.want) {
			t.Errorf("startHint(%q) = %q, want it to contain %q", tt.dockerHost, got, tt.want)
		}
	}
}
