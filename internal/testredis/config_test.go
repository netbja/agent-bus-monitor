package testredis

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/netbja/agent-bus-monitor/config"
)

func TestAmbientRedisDoesNotOptIn(t *testing.T) {
	t.Setenv("AGENTBUS_TEST_REDIS_URL", "")
	t.Setenv("REDIS_URL", "redis://production.invalid:6380")
	var probe *testing.T
	reached := false
	t.Run("requires_explicit_endpoint", func(t *testing.T) {
		probe = t
		Configure(t)
		reached = true
	})
	if reached || !probe.Skipped() {
		t.Fatal("ambient REDIS_URL authorized integration tests")
	}
	if os.Getenv("REDIS_URL") != "redis://production.invalid:6380" {
		t.Fatal("skip modified ambient configuration")
	}
}

func TestDedicatedEndpointOverridesAmbient(t *testing.T) {
	t.Setenv("REDIS_URL", "redis://production.invalid:6380")
	t.Setenv("AGENTBUS_TEST_REDIS_URL", "unix:///tmp/isolated-test.sock")
	Configure(t)
	if os.Getenv("REDIS_URL") != "unix:///tmp/isolated-test.sock" {
		t.Fatal("dedicated endpoint did not override ambient configuration")
	}
}

// A disposable broker has no ACL users: with broker.acl on in this host's
// config.toml (or the environment), Connect logged in as a role user the
// throwaway redis-server does not have, and every Redis test failed with
// WRONGPASS. Configure turns the ACL off for the test process; a test that
// exercises the ACL sets it on itself, after Configure.
func TestDedicatedEndpointTurnsBrokerACLOff(t *testing.T) {
	for _, where := range []string{"config.toml", "environment"} {
		t.Run(where, func(t *testing.T) {
			dir := t.TempDir()
			t.Setenv("XDG_CONFIG_HOME", dir)
			t.Setenv(config.EnvName("broker.acl"), "")
			if where == "config.toml" {
				if err := os.MkdirAll(filepath.Join(dir, "agentbus"), 0o700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(dir, "agentbus", "config.toml"), []byte("[broker]\nacl = \"on\"\n"), 0o600); err != nil {
					t.Fatal(err)
				}
			} else {
				t.Setenv(config.EnvName("broker.acl"), "on")
			}
			if got := config.Machine(os.Getenv).String("broker.acl"); got != "on" {
				t.Fatalf("setup: broker.acl = %q before Configure, want on", got)
			}
			t.Setenv("AGENTBUS_TEST_REDIS_URL", "unix:///tmp/isolated-test.sock")
			Configure(t)
			if got := config.Machine(os.Getenv).String("broker.acl"); got != "off" {
				t.Fatalf("broker.acl = %q after Configure, want off", got)
			}
		})
	}
}

// A skipped test leaves the ACL setting as it was, like REDIS_URL.
func TestSkipLeavesBrokerACL(t *testing.T) {
	t.Setenv("AGENTBUS_TEST_REDIS_URL", "")
	t.Setenv(config.EnvName("broker.acl"), "on")
	t.Run("skipped", func(t *testing.T) { Configure(t) })
	if got := os.Getenv(config.EnvName("broker.acl")); got != "on" {
		t.Fatalf("skip changed the ACL setting to %q", got)
	}
}
