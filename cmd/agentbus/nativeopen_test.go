package main

import (
	"io"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/netbja/agent-bus-monitor/service"
)

// On a machine with a native project, a Redis that does not answer is still told:
// its projects' services are started again later, and up waits for it.
func TestRedisDownBesideANativeProject(t *testing.T) {
	home := t.TempDir()
	for _, k := range []string{"XDG_DATA_HOME", "XDG_STATE_HOME", "XDG_CONFIG_HOME", "XDG_CACHE_HOME"} {
		t.Setenv(k, "")
	}
	t.Setenv("HOME", home)
	t.Setenv("REDIS_URL", "redis://127.0.0.1:1")
	paths, err := service.PathsFrom(os.Getenv)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(paths.BrokerDir(), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(paths.BrokerFile("nat"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := service.WriteEnvFile(paths.EnvFile("demo"), map[string]string{"PATH": os.Getenv("PATH")}); err != nil {
		t.Fatal(err)
	}
	if code := mainServiceRun("demo", "", []string{service.Dispatch}); code != 1 {
		t.Errorf("the service ends with %d: its manager does not start it again", code)
	}
	log, err := os.ReadFile(paths.LogFile("demo", service.Dispatch))
	if err != nil || !strings.Contains(string(log), "broker unreachable: Redis does not answer") {
		t.Errorf("%s %v", log, err)
	}
	if err := realUpDeps(io.Discard, io.Discard).Ping(5 * time.Second); err == nil {
		t.Error("up takes Redis for started")
	}
}
