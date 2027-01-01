package service

import (
	"errors"
	"testing"

	"github.com/netbja/agent-bus-monitor/internal/livebroker"
)

func TestATestNeverListsTheLiveBrokersProjects(t *testing.T) {
	p := Paths{DataHome: t.TempDir()}
	t.Setenv(livebroker.Env, p.BrokerDir())
	if got, err := p.BrokerProjects(); !errors.Is(err, livebroker.ErrLive) {
		t.Errorf("%v %v", got, err)
	}
}
