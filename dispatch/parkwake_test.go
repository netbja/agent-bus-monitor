package dispatch

import (
	"context"
	"strconv"
	"testing"
	"time"

	"github.com/netbja/agent-bus-monitor/bus"
)

// parkRecord is a park record of pid/start, written as ParkIntent writes it.
func parkRecord(pid int, start uint64, extra string) string {
	return `{"session":"session-0001","profile":"","client":"claude-code","build":"v","report":"1-0","pid":` +
		strconv.Itoa(pid) + `,"pid_start":` + strconv.FormatUint(start, 10) + `,"at":1,"by":"self"` + extra + `}`
}

// cleaning-up-agents §4.3: while a park intent of the registered process
// stands, the dispatcher types no wake line and escalates nothing (the stop
// judges what came in); an intent of another process, or none, wakes as
// usual.
func TestRunParkIntentBlocksPrompting(t *testing.T) {
	b, r := dialRun(t)
	ctx := context.Background()
	register(t, b, "coder", "p-coder")
	if err := r.HSet(ctx, bus.ParkKey(b.Project()), "coder", parkRecord(testPID, testStart, "")).Err(); err != nil {
		t.Fatal(err)
	}
	send(t, b, "coder", "build it")
	rt := newFakeRT(alwaysReady)
	cfg := fastConfig()
	cfg.EscalateAfter = 50 * time.Millisecond
	start(t, b, rt, cfg)
	time.Sleep(300 * time.Millisecond)
	if n := len(rt.Prompts()); n != 0 {
		t.Fatalf("prompted under a park intent: %d", n)
	}
	if w, _ := wakeOf(t, b, "coder"); w.Escalated != "" {
		t.Fatalf("escalated under a park intent: %+v", w)
	}
	// Another process's intent (a respawn since) is no intent of this one.
	r.HSet(ctx, bus.ParkKey(b.Project()), "coder", parkRecord(testPID+1, testStart, ""))
	waitFor(t, 3*time.Second, "a wake past another process's intent", func() bool { return len(rt.Prompts()) == 1 })
}

// An intent removed (the stop dropped it) wakes the agent as usual.
func TestRunParkIntentDroppedWakes(t *testing.T) {
	b, r := dialRun(t)
	ctx := context.Background()
	register(t, b, "coder", "p-coder")
	r.HSet(ctx, bus.ParkKey(b.Project()), "coder", parkRecord(testPID, testStart, `,"stopping":true`))
	send(t, b, "coder", "build it")
	rt := newFakeRT(alwaysReady)
	start(t, b, rt, fastConfig())
	time.Sleep(300 * time.Millisecond)
	if n := len(rt.Prompts()); n != 0 {
		t.Fatalf("prompted while stopping: %d", n)
	}
	r.HDel(ctx, bus.ParkKey(b.Project()), "coder")
	waitFor(t, 3*time.Second, "a wake once the intent is dropped", func() bool { return len(rt.Prompts()) == 1 })
}

// A record already parked is no intent: the agent's process is gone, and what
// lands for it is judged as before (§5 is its own step): the wake goes on.
func TestRunParkedRecordDoesNotHoldTheWake(t *testing.T) {
	b, r := dialRun(t)
	ctx := context.Background()
	register(t, b, "coder", "p-coder")
	r.HSet(ctx, bus.ParkKey(b.Project()), "coder", parkRecord(testPID, testStart, `,"stopping":true,"parked":true`))
	send(t, b, "coder", "build it")
	rt := newFakeRT(alwaysReady)
	start(t, b, rt, fastConfig())
	waitFor(t, 3*time.Second, "a wake past a parked record", func() bool { return len(rt.Prompts()) == 1 })
}
