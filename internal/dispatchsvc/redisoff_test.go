package dispatchsvc

import (
	"context"
	"strings"
	"testing"

	"github.com/netbja/agent-bus-monitor/health"
)

// Redis's own checks ask nothing of a host that has none, and are well.
func TestHealthWithoutRedis(t *testing.T) {
	asked := 0
	check := unlessRedisOff(func(context.Context) (health.Status, string, error) { asked++; return health.Fail, "down", nil })
	t.Setenv("AGENT_BUS_BROKER_REDIS", "on")
	if st, _, _ := check(context.Background()); st != health.Fail || asked != 1 {
		t.Errorf("with Redis: %v, asked %d", st, asked)
	}
	t.Setenv("AGENT_BUS_BROKER_REDIS", "off")
	if st, says, err := check(context.Background()); st != health.OK || err != nil || asked != 1 || !strings.Contains(says, "no Redis") {
		t.Errorf("without: %v %q %v, asked %d", st, says, err, asked)
	}
	d := diskDeps{Getenv: func(k string) string { return map[string]string{"AGENT_BUS_BROKER_REDIS": "off"}[k] }} // no program to ask
	if got := brokerData(context.Background(), d, nil); got != nil {
		t.Errorf("docker's disk: %v", got)
	}
}
