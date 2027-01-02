// Package testredis requires an explicit, dedicated broker for integration tests.
package testredis

import (
	"os"
	"testing"

	"github.com/netbja/agent-bus-monitor/config"
	"github.com/netbja/agent-bus-monitor/internal/livebroker"
)

// Configure overrides ambient production connection settings before any dial.
// Setting AGENTBUS_TEST_REDIS_URL asserts that this endpoint is isolated and
// disposable. Neither REDIS_URL nor the application's default broker opts in.
//
// It also turns broker.acl off for the test: a disposable broker has none of
// the host's ACL users, so with the ACL on in this host's config.toml Connect
// failed with WRONGPASS. A test that exercises the ACL sets it on itself, after
// Configure (bus/acluser_entry_test.go, cmd/agentbus/connectentry_test.go).
//
// And it gives the test an empty data home in place of the account's, whose native
// broker no test may use (internal/livebroker): its projects are then on Redis.
// broker.redis is on for it too: a host without Redis still tests on this one.
func Configure(t testing.TB) {
	t.Helper()
	endpoint := os.Getenv("AGENTBUS_TEST_REDIS_URL")
	if endpoint == "" {
		t.Skip("Redis integration test: set AGENTBUS_TEST_REDIS_URL to an isolated disposable broker")
	}
	t.Setenv("REDIS_URL", endpoint)
	t.Setenv(config.EnvName("broker.acl"), "off")
	if livebroker.Home(os.Getenv) {
		t.Setenv("XDG_DATA_HOME", t.TempDir())
	}
	t.Setenv(config.EnvName("broker.redis"), "on")
}
