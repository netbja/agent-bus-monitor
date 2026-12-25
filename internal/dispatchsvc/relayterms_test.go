package dispatchsvc

import (
	"context"
	"testing"

	"github.com/netbja/agent-bus-monitor/dispatch"
	"github.com/netbja/agent-bus-monitor/termhost"
)

// listOnly is a holder whose terminals are listed, per project.
type listOnly struct {
	termhost.Host
	terms map[string][]termhost.Term
}

func (l listOnly) List(_ context.Context, project string) ([]termhost.Term, error) {
	return l.terms[project], nil
}

// The foreground agentbus dispatch runs the relay too (foureyes' nit on
// 2b): it proves a reviewer's process by the runtime's holder, its own
// project's terminals; with no holder runtime, no proof.
func TestForegroundRelayReadsTheHolder(t *testing.T) {
	b := notifyBus(t)
	h := &dispatch.HostRuntime{Host: listOnly{terms: map[string][]termhost.Term{
		b.Project(): {{ID: "t1", Name: "reviewer-codex"}}, "other": {{ID: "t9"}}}}, Project: b.Project()}
	end := func(c dispatch.PopRetireConfig, _ dispatch.Runtime) dispatch.PopRetireConfig { return c }
	var cfg dispatch.Config
	ForegroundConfig(Deps{Bus: b, PopEnd: end}, &cfg, h)
	if cfg.Relay.Terms == nil {
		t.Fatal("no holder for the relay's proof")
	}
	terms, err := cfg.Relay.Terms(context.Background())
	if err != nil || len(terms) != 1 || terms[0].ID != "t1" {
		t.Errorf("terms %v %v", terms, err)
	}
	var none dispatch.Config
	ForegroundConfig(Deps{Bus: b, PopEnd: end}, &none, nil)
	if none.Relay.Terms != nil {
		t.Error("a proof without a holder")
	}
}

// stale-queue-drain §3: the foreground dispatch drains a gone agent's queue
// too, reading its own project's terminals (tie 10) and the process table
// (case a); with no holder runtime, no terminal list, so no case (b) drain.
func TestForegroundDrainReadsTheHolder(t *testing.T) {
	b := notifyBus(t)
	h := &dispatch.HostRuntime{Host: listOnly{terms: map[string][]termhost.Term{
		b.Project(): {{ID: "t1", Name: "sec"}}, "other": {{ID: "t9", Name: "x"}}}}, Project: b.Project()}
	end := func(c dispatch.PopRetireConfig, _ dispatch.Runtime) dispatch.PopRetireConfig { return c }
	var cfg dispatch.Config
	ForegroundConfig(Deps{Bus: b, PopEnd: end}, &cfg, h)
	if cfg.Drain.ProcStart == nil || cfg.Drain.Terms == nil {
		t.Fatalf("drain readers missing: %+v", cfg.Drain)
	}
	terms, err := cfg.Drain.Terms(context.Background())
	if err != nil || len(terms) != 1 || terms[0].Name != "sec" {
		t.Errorf("terms %v %v", terms, err)
	}
	var none dispatch.Config
	ForegroundConfig(Deps{Bus: b, PopEnd: end}, &none, nil)
	if none.Drain.Terms != nil {
		t.Error("a terminal list without a holder")
	}
}

// cleaning-up-agents §5: the foreground dispatch relaunches a parked agent
// too, on its holder; with none, nothing can be started.
func TestForegroundWakesAParkedAgent(t *testing.T) {
	b := notifyBus(t)
	end := func(c dispatch.PopRetireConfig, _ dispatch.Runtime) dispatch.PopRetireConfig { return c }
	var cfg, none dispatch.Config
	ForegroundConfig(Deps{Bus: b, PopEnd: end}, &cfg, &dispatch.HostRuntime{Host: listOnly{}, Project: b.Project()})
	ForegroundConfig(Deps{Bus: b, PopEnd: end}, &none, nil)
	if cfg.ParkWake == nil || none.ParkWake != nil {
		t.Fatalf("with a holder %v, without %v", cfg.ParkWake != nil, none.ParkWake != nil)
	}
}
