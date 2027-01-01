package bus

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/netbja/agent-bus-monitor/internal/livebroker"
	"github.com/netbja/agent-bus-monitor/internal/testredis"
	"github.com/netbja/agent-bus-monitor/service"
)

// standIn is a live broker's folder with the project demo, and the home it is in. A
// test that gets in there has reached what it must not.
func standIn(t *testing.T) (home string) {
	t.Helper()
	home = t.TempDir()
	dir := service.Paths{DataHome: filepath.Join(home, ".local", "share")}.BrokerDir()
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "demo.db"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv(livebroker.Env, livebroker.Value(dir))
	return home
}

// No project of the live broker opens in a test, and none that only looks as if it were
// on Redis: every way to the folder is refused.
func TestATestNeverOpensTheLiveBroker(t *testing.T) {
	testredis.Configure(t)
	home := standIn(t)
	old := accountHome
	t.Cleanup(func() { accountHome = old })
	accountHome = func() (string, error) { return home, nil }
	redis := os.Getenv("REDIS_URL")
	for name, env := range map[string]map[string]string{
		"its home":            {"HOME": home},
		"its data home":       {"HOME": t.TempDir(), "XDG_DATA_HOME": filepath.Join(home, ".local", "share")},
		"a home that is none": {"HOME": "here"},
	} {
		t.Run(name, func(t *testing.T) {
			env["REDIS_URL"] = redis
			c, err := connectAs(context.Background(), func(k string) string { return env[k] }, "", "")
			if err != nil {
				t.Fatal(err)
			}
			defer c.Close()
			for _, p := range []string{"demo", "other"} {
				if b, err := Open(c, p); !errors.Is(err, livebroker.ErrLive) {
					t.Errorf("%s: %+v %v", p, b, err)
				}
			}
			if ps, err := ProjectNames(context.Background(), c); !errors.Is(err, livebroker.ErrLive) {
				t.Errorf("the list: %v %v", ps, err)
			}
		})
	}
}

// An environment without HOME leads to the account's own folder: the real one here.
func TestNoHomeIsNotTheAccountsInATest(t *testing.T) {
	t.Setenv("HOME", "") // as os.UserHomeDir reads it
	n := nativeHostOf(func(string) string { return "" }, "")
	if !errors.Is(n.lost, livebroker.ErrLive) {
		t.Errorf("%s: %v", n.paths.BrokerDir(), n.lost)
	}
}
