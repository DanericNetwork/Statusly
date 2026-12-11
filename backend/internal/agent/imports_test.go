package agent

import (
	"os/exec"
	"strings"
	"testing"
)

// The agent runs without Postgres: nothing it is built from may import
// database code. This lists every package the agent's code and its monitor
// types depend on, and fails on any that needs Postgres.
func TestAgentImportsNoDatabaseCode(t *testing.T) {
	const module = "github.com/DanericNetwork/statusly/backend/"
	roots := []string{
		module + "internal/agent/...",
		module + "internal/agentapi",
		module + "internal/check/httpcheck",
		module + "internal/check/tcpcheck",
		module + "internal/check/pingcheck",
		module + "internal/check/dnscheck",
		module + "internal/check/dockercheck",
		module + "internal/check/servercheck",
	}
	out, err := exec.CommandContext(t.Context(), "go", append([]string{"list", "-deps", "-f", "{{.ImportPath}}"}, roots...)...).Output()
	if err != nil {
		t.Fatalf("go list: %v", err)
	}
	if !strings.Contains(string(out), module+"internal/agent/buffer\n") {
		t.Fatalf("go list didn't list the agent's packages:\n%s", out)
	}
	forbidden := []string{
		"github.com/jackc/",
		module + "internal/store",
		module + "internal/database",
		module + "internal/dbtest",
	}
	for dep := range strings.Lines(string(out)) {
		dep = strings.TrimSpace(dep)
		for _, f := range forbidden {
			if strings.HasPrefix(dep, f) {
				t.Errorf("the agent depends on %s", dep)
			}
		}
	}
}
