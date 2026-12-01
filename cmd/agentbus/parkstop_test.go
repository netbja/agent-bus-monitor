package main

import (
	"context"
	"testing"
	"time"

	"github.com/netbja/agent-bus-monitor/bus"
)

// cleaning-up-agents §4.3: the dispatcher's stop of a parking agent, in
// retire --forget's world (security, pid 6161/61, pane p-sec), the dispatch
// lease held as "tok". parkWorld gives security a real intent.
func parkWorld(t *testing.T) (*swapWorld, swapDeps, bus.Park) {
	t.Helper()
	w, d, _, _, _ := popEndWorld(t)
	ctx := context.Background()
	if err := w.b.ProveSession(ctx, "security", 6161, 61, "session-0001", 1); err != nil {
		t.Fatal(err)
	}
	if err := w.b.RecordResume(ctx, "security", []bus.ProcID{{PID: 6161, Start: 61}}, "", "session-0001"); err != nil {
		t.Fatal(err)
	}
	rep, err := w.b.Report(ctx, "security", bus.ReportNote, "hand-off: nothing open")
	if err != nil {
		t.Fatal(err)
	}
	p, err := w.b.ParkIntent(ctx, "security", rep, bus.AgentIdent{PID: 6161, PIDStart: 61, Session: "session-0001"}, bus.ParkBySelf, "v")
	if err != nil {
		t.Fatal(err)
	}
	return w, d, p
}

func parkOf(t *testing.T, w *swapWorld) *bus.Park {
	t.Helper()
	p, err := w.b.ParkOf(context.Background(), "security")
	if err != nil {
		t.Fatal(err)
	}
	return p
}

// Both re-checks hold: the terminal is closed, the process waited for, the
// record marked parked; the registration and its group stay.
func TestParkStopParksAnIdleAgent(t *testing.T) {
	w, d, p := parkWorld(t)
	r := parkStop(context.Background(), w.b, d, "tok", "security", p)
	if !r.Parked || r.Wait != "" || r.Failed != "" || len(r.Dropped) != 0 {
		t.Fatalf("parkStop %+v", r)
	}
	if !w.closed() || !w.registered(t, "security") {
		t.Fatalf("closed %v registered %v", w.closed(), w.registered(t, "security"))
	}
	if got := parkOf(t, w); got == nil || !got.Parked {
		t.Fatalf("record %+v, want parked", got)
	}
}

// foureyes' r3 reject: a request accepted, or an entry arrived, between the
// intent and the stop drops the intent and closes nothing; the agent is told
// what came in.
func TestParkStopDropsWhatCameIn(t *testing.T) {
	ctx := context.Background()
	for name, arrive := range map[string]func(*swapWorld){
		"a request accepted": func(w *swapWorld) {
			w.b.Request(ctx, "late", "master", "security", "", "came in", time.Hour)
			w.b.AcceptRequest(ctx, "late", "security")
			w.b.EnsureGroup(ctx, "security", bus.DefaultHorizon)
			drainGroup(t, w.b, "security")
		},
		"an entry": func(w *swapWorld) { w.b.Cmd(ctx, "master", "security", "directive", "", "one more") },
	} {
		w, d, p := parkWorld(t)
		arrive(w)
		r := parkStop(ctx, w.b, d, "tok", "security", p)
		if r.Parked || len(r.Dropped) == 0 || !r.Tell || w.closed() {
			t.Errorf("%s: %+v closed=%v", name, r, w.closed())
		}
		if got := parkOf(t, w); got != nil {
			t.Errorf("%s: the intent stays: %+v", name, got)
		}
	}
}

// Not yet idle, a running turn, or a wake being typed: a wait, nothing
// written or closed.
func TestParkStopWaitsForAnIdleAgent(t *testing.T) {
	ctx := context.Background()
	w, d, p := parkWorld(t)
	if _, err := w.b.Status(ctx, "security", "working", "still writing", bus.AgentIdent{Pane: "p-sec", PID: 6161, PIDStart: 61}); err != nil {
		t.Fatal(err)
	}
	r := parkStop(ctx, w.b, d, "tok", "security", p)
	if r.Wait == "" || r.Parked || w.closed() || parkOf(t, w) == nil || parkOf(t, w).Stopping {
		t.Fatalf("working: %+v", r)
	}
}

// A process that died after its intent: its re-check holds, so it is parked
// without a close.
func TestParkStopParksADeadProcessWithoutAClose(t *testing.T) {
	w, d, p := parkWorld(t)
	w.mu.Lock()
	delete(w.procs, 6161)
	w.mu.Unlock()
	r := parkStop(context.Background(), w.b, d, "tok", "security", p)
	if !r.Parked || w.closed() || !parkOf(t, w).Parked {
		t.Fatalf("dead process: %+v closed=%v", r, w.closed())
	}
}

// A close that fails, or a process that outlives it: a failure (master is
// told); the record stays stopping, so the next pass tries again.
func TestParkStopFailures(t *testing.T) {
	for name, set := range map[string]func(*swapDeps){
		"close fails":     func(d *swapDeps) { d.ClosePane = func(context.Context, string) error { return context.DeadlineExceeded } },
		"pid outlives it": func(d *swapDeps) { d.ClosePane = func(context.Context, string) error { return nil }; d.PIDGone = 50 * time.Millisecond },
	} {
		w, d, p := parkWorld(t)
		set(&d)
		r := parkStop(context.Background(), w.b, d, "tok", "security", p)
		if r.Parked || r.Failed == "" {
			t.Errorf("%s: %+v", name, r)
		}
		if got := parkOf(t, w); got == nil || !got.Stopping || got.Parked {
			t.Errorf("%s: record %+v, want stopping", name, got)
		}
	}
}

// Without the lease nothing is judged or closed.
func TestParkStopWithoutTheLease(t *testing.T) {
	w, d, p := parkWorld(t)
	r := parkStop(context.Background(), w.b, d, "other", "security", p)
	if r.Parked || r.Wait == "" || w.closed() {
		t.Fatalf("no lease: %+v", r)
	}
}

// drainGroup reads and acknowledges everything waiting for agent.
func drainGroup(t *testing.T, b *bus.Bus, agent string) {
	t.Helper()
	if _, err := b.DrainCmd(context.Background(), agent, agent, bus.DefaultHorizon, func(bus.Event) error { return nil }); err != nil {
		t.Fatal(err)
	}
}
