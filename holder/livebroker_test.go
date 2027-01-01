package holder

import (
	"errors"
	"strings"
	"testing"

	"github.com/netbja/agent-bus-monitor/internal/livebroker"
	"github.com/netbja/agent-bus-monitor/internal/pidlock"
	"github.com/netbja/agent-bus-monitor/service"
)

// A test neither starts nor ends the live broker's supervisor.
func TestATestNeverTouchesTheLiveBrokersSupervisor(t *testing.T) {
	home := t.TempDir()
	p := service.Paths{Home: home, StateHome: home + "/.local/state", DataHome: home + "/.local/share"}
	v := livebroker.Paths(func(k string) string { return map[string]string{"HOME": home}[k] }, false)
	if lock := BrokerSupervisorLock(p); !strings.Contains(v, `"`+lock+`"`) {
		t.Errorf("no %s in %s", lock, v)
	}
	spawned := 0
	m := Supervised{Paths: p, Spawn: func([]string, string, string) (int, error) { spawned++; return 1, nil }}
	start := func() error { return m.StartBroker(service.BrokerSpec{Exe: "/x", Paths: p}) }
	t.Setenv(livebroker.Env, livebroker.Value(BrokerSupervisorLock(p)))
	for verb, do := range map[string]func() error{"start": start, "stop": m.StopBroker, "remove": m.RemoveBroker} {
		if err := do(); !errors.Is(err, livebroker.ErrLive) {
			t.Errorf("%s: %v", verb, err)
		}
	}
	t.Setenv(livebroker.Env, livebroker.Value(p.BrokerDir()))
	if err := start(); !errors.Is(err, livebroker.ErrLive) {
		t.Errorf("for the live folder: %v", err)
	}
	if pid, err := pidlock.Holder(BrokerSupervisorLock(p)); spawned != 0 || pid != 0 || err != nil {
		t.Errorf("spawned %d, pid %d %v", spawned, pid, err)
	}
}
