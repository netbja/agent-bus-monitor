package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/netbja/agent-bus-monitor/internal/testhomes"
)

// TestMain stubs the guided setup's agent check, which reads the broker's
// agents: no test may reach the production broker (CLAUDE.md). A test that
// needs another answer replaces it and puts this one back.
func TestMain(m *testing.M) {
	nsAgentCaller = func(context.Context) (string, error) { return "", errors.New("no broker in tests") }
	// No test touches the host's own folders: a delete moves a project's files
	// under them (lifecycle-l1).
	homes, remove, err := testhomes.New("busmon-test-homes-")
	if err != nil {
		fmt.Fprintln(os.Stderr, "no folder for the tests' homes:", err)
		os.Exit(1)
	}
	for name, dir := range map[string]string{"XDG_CONFIG_HOME": "config", "XDG_STATE_HOME": "state", "XDG_CACHE_HOME": "cache", "CODEX_HOME": "codex"} {
		os.Setenv(name, filepath.Join(homes, dir))
	}
	code := m.Run()
	if err := remove(); err != nil {
		fmt.Fprintln(os.Stderr, "the tests' folder is left behind:", err)
		code = max(code, 1)
	}
	os.Exit(code)
}

// stubAgentCaller answers the agent check with caller and err for one test.
func stubAgentCaller(t *testing.T, caller string, err error) {
	t.Helper()
	old := nsAgentCaller
	nsAgentCaller = func(context.Context) (string, error) { return caller, err }
	t.Cleanup(func() { nsAgentCaller = old })
}
