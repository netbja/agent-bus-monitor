package main

import (
	"bytes"
	"context"
	"errors"
	"testing"
	"time"

	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/internal/dispatchsvc"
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

// A recorded process whose start cannot be read for another reason than
// its absence proves nothing (foureyes, 5b): a wait, nothing marked or closed.
func TestParkStopWaitsOnAnUnreadableProcess(t *testing.T) {
	w, d, p := parkWorld(t)
	d.ProcStart = func(int) (uint64, error) { return 0, errors.New("permission denied") }
	r := parkStop(context.Background(), w.b, d, "tok", "security", p)
	if r.Wait == "" || r.Parked || r.Failed != "" || len(r.Dropped) != 0 || w.closed() {
		t.Fatalf("unreadable process: %+v closed=%v", r, w.closed())
	}
	if got := parkOf(t, w); got == nil || got.Stopping || got.Parked {
		t.Fatalf("record %+v, want the bare intent", got)
	}
}

// A close that fails, or a process that outlives it: a failure (master is
// told); the record stays stopping, so the next pass tries again.
func TestParkStopFailures(t *testing.T) {
	for name, set := range map[string]func(*swapDeps){
		"close fails": func(d *swapDeps) {
			d.ClosePane = func(context.Context, string) error { return context.DeadlineExceeded }
		},
		"pid outlives it": func(d *swapDeps) {
			d.ClosePane = func(context.Context, string) error { return nil }
			d.PIDGone = 50 * time.Millisecond
		},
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

// A turn running in its pane, or a wake being typed into it: a wait, nothing
// written or closed (the conditions popEnd waits on).
func TestParkStopWaitsForATurnOrAWake(t *testing.T) {
	ctx := context.Background()
	w, d, p := parkWorld(t)
	now, err := w.b.ServerTime(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err := w.b.FencedPutObserved(ctx, "tok", map[string]bus.Observation{"security": {Busy: true, State: "working", At: now.UnixMilli(), PID: 6161}}); err != nil {
		t.Fatal(err)
	}
	d.Now = func() time.Time { return now }
	if r := parkStop(ctx, w.b, d, "tok", "security", p); r.Wait == "" || w.closed() || parkOf(t, w).Stopping {
		t.Fatalf("a turn running: %+v", r)
	}
	w2, d2, p2 := parkWorld(t)
	if err := w2.b.PutWake(ctx, "security", "tok", bus.WakeRecord{State: "prompting", Tries: 1}); err != nil {
		t.Fatal(err)
	}
	if r := parkStop(ctx, w2.b, d2, "tok", "security", p2); r.Wait == "" || w2.closed() || parkOf(t, w2).Stopping {
		t.Fatalf("a wake being typed: %+v", r)
	}
}

// An intent whose process died, with something come in since: dropped, and
// nobody is told (no process to read it; the agent is lost, §4.3).
func TestParkStopTellsNobodyOfADeadProcess(t *testing.T) {
	ctx := context.Background()
	w, d, p := parkWorld(t)
	w.mu.Lock()
	delete(w.procs, 6161)
	w.mu.Unlock()
	w.b.Cmd(ctx, "master", "security", "directive", "", "one more")
	r := parkStop(ctx, w.b, d, "tok", "security", p)
	if len(r.Dropped) == 0 || r.Tell || r.Parked || w.closed() {
		t.Fatalf("dead process, an entry: %+v", r)
	}
}

// reviewer-codex on cleaning-5b: a retry after a failed close (the record
// stopping) re-checks everything before closing again: an agent working
// again is a wait; something accepted since drops the intent; nothing closed.
func TestParkStopRetryReChecks(t *testing.T) {
	ctx := context.Background()
	failClose := func(d *swapDeps) {
		d.ClosePane = func(context.Context, string) error { return context.DeadlineExceeded }
	}

	w, d, p := parkWorld(t)
	failClose(&d)
	if r := parkStop(ctx, w.b, d, "tok", "security", p); r.Failed == "" {
		t.Fatalf("first stop: %+v", r)
	}
	if _, err := w.b.Status(ctx, "security", "working", "back at it", bus.AgentIdent{Pane: "p-sec", PID: 6161, PIDStart: 61}); err != nil {
		t.Fatal(err)
	}
	if r := parkStop(ctx, w.b, d, "tok", "security", *parkOf(t, w)); r.Wait == "" || w.closed() {
		t.Fatalf("retry, working again: %+v closed=%v", r, w.closed())
	}

	w, d, p = parkWorld(t)
	failClose(&d)
	if r := parkStop(ctx, w.b, d, "tok", "security", p); r.Failed == "" {
		t.Fatalf("first stop: %+v", r)
	}
	w.b.Request(ctx, "late", "master", "security", "", "came in", time.Hour)
	w.b.AcceptRequest(ctx, "late", "security")
	drainGroup(t, w.b, "security")
	r := parkStop(ctx, w.b, d, "tok", "security", *parkOf(t, w))
	if len(r.Dropped) == 0 || !r.Tell || w.closed() {
		t.Fatalf("retry, a request accepted since: %+v closed=%v", r, w.closed())
	}
	if got := parkOf(t, w); got != nil {
		t.Fatalf("the intent stays: %+v", got)
	}
}

// agentbus park end to end on the test broker: the real ParkIntent through
// runPark records the intent and the agent's idle "parked"; the dispatcher's
// stop then parks it.
func TestParkCommandThenTheStop(t *testing.T) {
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
	who := bus.AgentIdent{Pane: "p-sec", PID: 6161, PIDStart: 61, Session: "session-0001"}
	pd := parkDeps{
		Getenv: func(k string) string {
			if k == "AGENT_BUS_AGENT" {
				return "security"
			}
			return ""
		},
		Work:   func(context.Context, string) (dispatchsvc.ParkWork, error) { return dispatchsvc.ParkWork{}, nil },
		Ident:  func(context.Context) bus.AgentIdent { return who },
		Intent: w.b.ParkIntent,
		Status: func(ctx context.Context, agent, state, msg string, who bus.AgentIdent) error {
			_, err := w.b.Status(ctx, agent, state, msg, who)
			return err
		},
		Build: "v0.36.0",
	}
	var out, errb bytes.Buffer
	if code := runPark(ctx, pd, []string{"security", "--report", rep}, &out, &errb); code != 0 {
		t.Fatalf("park: %d %s", code, errb.String())
	}
	p := parkOf(t, w)
	if p == nil || p.Parked || p.Report != rep || p.By != bus.ParkBySelf {
		t.Fatalf("intent %+v", p)
	}
	snaps, _ := w.b.Agents(ctx)
	if s := snaps["security"]; s.State != "idle" || s.Message != "parked" || s.PID != 6161 {
		t.Fatalf("snapshot %+v", s)
	}
	if r := parkStop(ctx, w.b, d, "tok", "security", *p); !r.Parked || !parkOf(t, w).Parked {
		t.Fatalf("stop %+v", r)
	}
}
