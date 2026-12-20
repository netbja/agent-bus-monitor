package dispatch

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/redis/go-redis/v9"

	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/health"
)

// no-silent-wait S2, §6 D1: a pop the dispatcher retired as done, with a gate
// still open on it, is started again by auto-pop, whatever its challenge's id
// against end:<role>, within auto-pop's caps and the person's hold. The
// gate-owed health check names the role (AutoPopConfig.GateStarts); the
// loop re-reads the gate before it acts.

func TestDecideGateStart(t *testing.T) {
	for _, c := range []struct {
		name string
		x    Input
		act  Action
		rule int
	}{
		{"a gate starts a retired pop with nothing owed", Input{Retired: true, AutoPop: true, Trigger: "1000-0", GateTrigger: true}, ActStart, 6},
		{"without the gate, no obligation is rule 1", Input{Retired: true, AutoPop: true, Trigger: "1000-0"}, ActNone, 1},
		{"a gate never starts a registered role", Input{Snap: snap(), AutoPop: true, Trigger: "1000-0", GateTrigger: true}, ActNone, 1},
		{"a gate never starts a role not retired", Input{AutoPop: true, Trigger: "1000-0", GateTrigger: true}, ActNone, 1},
		{"a gate never starts a role that is not a pop of the team", Input{Retired: true, Trigger: "1000-0", GateTrigger: true}, ActNone, 1},
	} {
		t.Run(c.name, func(t *testing.T) {
			if d := Decide(testPolicy, c.x); d.Action != c.act || d.Rule != c.rule {
				t.Fatalf("Decide = %+v, want %v rule %d", d, c.act, c.rule)
			}
		})
	}
}

// gateWorld: architect retired by the dispatcher as done, its challenge read
// and acknowledged before the retire (end:<role> past it), its gate open.
type gateStarts struct {
	mu sync.Mutex
	m  map[string]health.GateStart
}

func (g *gateStarts) get() map[string]health.GateStart {
	g.mu.Lock()
	defer g.mu.Unlock()
	out := map[string]health.GateStart{}
	for k, v := range g.m {
		out[k] = v
	}
	return out
}

func gateWorld(t *testing.T) (*bus.Bus, *redis.Client, string, *fakePops, Config, *gateStarts) {
	t.Helper()
	b, r := dialRun(t)
	ctx := context.Background()
	if err := b.OpenChallenge(ctx, "architect", "g1", bus.FormatGateMeta("coder2", "nsw-s2", "review it")); err != nil {
		t.Fatal(err)
	}
	id, err := b.Cmd(ctx, "coder2", "architect", bus.CmdChallenge, "g1", "review it")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := b.DrainCmd(ctx, "architect", "test", bus.DefaultHorizon, func(bus.Event) error { return nil }); err != nil {
		t.Fatal(err)
	}
	retire(t, b, "architect")
	r.HSet(ctx, bus.AutoPopKey(b.Project()), "end:architect", id)
	f := newFakePops(t, b)
	cfg := fastConfig()
	gs := &gateStarts{m: map[string]health.GateStart{"architect": {ChallengeID: id, Author: "coder2", Ref: "g1"}}}
	cfg.AutoPop = f.config()
	cfg.AutoPop.GateStarts = gs.get
	return b, r, id, f, cfg, gs
}

// The K2 regression: nothing is owed (the challenge was read before the
// retire), yet the open gate starts the role once, and master is told which
// challenge it was for.
func TestAutoPopStartsARetiredReviewerOwingAGate(t *testing.T) {
	b, r, id, f, cfg, _ := gateWorld(t)
	o, err := b.Obligation(context.Background(), "architect", bus.DefaultHorizon)
	if err != nil || o.Wakes() {
		t.Fatalf("the fixture owes something: %+v %v", o, err)
	}
	run := start(t, b, newFakeRT(alwaysReady), cfg)
	waitForRun(t, run, cfg.Log.(*syncBuf), 5*time.Second, "the start for the gate", func() bool { return len(f.Runs()) == 1 })
	time.Sleep(200 * time.Millisecond) // more passes: registered now, no second start
	if runs := f.Runs(); len(runs) != 1 || runs[0] != "architect claude-opus " {
		t.Fatalf("starts = %q, want one, fresh", runs)
	}
	ns := autoPopNotices(t, r, b, "architect")
	if len(ns) != 1 || !strings.Contains(ns[0].Values["command"].(string), id) || !strings.Contains(ns[0].Values["command"].(string), "challenge, from coder2") {
		t.Fatalf("notices %+v", ns)
	}
}

// The person's hold: no start; the decline is recorded, for gate-owed's rung 2.
func TestAutoPopGateStartHeldByThePerson(t *testing.T) {
	b, r, id, f, cfg, _ := gateWorld(t)
	ctx := context.Background()
	r.HSet(ctx, bus.PopHoldKey(b.Project()), "architect", `{"at":1,"note":"not now"}`)
	run := start(t, b, newFakeRT(alwaysReady), cfg)
	waitForRun(t, run, cfg.Log.(*syncBuf), 5*time.Second, "the declined record", func() bool {
		st, _ := b.AutoPop(ctx, "architect")
		return st.Record.State == bus.AutoPopDeclined
	})
	st, _ := b.AutoPop(ctx, "architect")
	if st.Record.Reason != "held by the person" || st.Record.Trigger != id || len(f.Runs()) != 0 {
		t.Fatalf("record %+v, starts %q", st.Record, f.Runs())
	}
}

// The gate closed after the health pass named it: the loop re-reads it and
// starts nothing; a role the check does not name is never started by a gate.
func TestAutoPopGateClosedSinceTheCheck(t *testing.T) {
	b, _, _, f, cfg, gs := gateWorld(t)
	ctx := context.Background()
	if ok, err := b.CloseGate(ctx, "architect", "g1", bus.FormatGateMeta("coder2", "nsw-s2", "review it"), "coder2", "test", false); err != nil || !ok {
		t.Fatalf("close: %v %v", ok, err)
	}
	start(t, b, newFakeRT(alwaysReady), cfg)
	time.Sleep(400 * time.Millisecond)
	if runs := f.Runs(); len(runs) != 0 {
		t.Fatalf("a closed gate started it: %q", runs)
	}
	st, _ := b.AutoPop(ctx, "architect")
	if st.Record.State != "" {
		t.Fatalf("a closed gate wrote a record: %+v", st.Record)
	}
	_ = gs
}

func TestAutoPopGateNotNamedStartsNothing(t *testing.T) {
	b, _, _, f, cfg, gs := gateWorld(t)
	gs.mu.Lock()
	gs.m = nil
	gs.mu.Unlock()
	start(t, b, newFakeRT(alwaysReady), cfg)
	time.Sleep(400 * time.Millisecond)
	if runs := f.Runs(); len(runs) != 0 {
		t.Fatalf("started without the check naming it: %q", runs)
	}
}
