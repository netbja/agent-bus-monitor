package dispatch

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	"github.com/redis/go-redis/v9"

	"github.com/netbja/agent-bus-monitor/bus"
)

// The person's follow-up does not wait for the 60 s window once the agent has
// drained since its last wake (latency-1). fastConfig's window is an hour: a
// second prompt in these tests can only be the early one.

func humanSend(t *testing.T, b *bus.Bus, target, body string) string {
	t.Helper()
	id, err := b.HumanCmd(context.Background(), "pat", target, body)
	if err != nil {
		t.Fatal(err)
	}
	return id
}

// drain moves the agent's cursor to id, as its drain does.
func drain(t *testing.T, r redis.Cmdable, b *bus.Bus, agent, id string) {
	t.Helper()
	if err := r.XGroupSetID(context.Background(), bus.StreamKey(b.Project(), "cmd"), agent, id).Err(); err != nil {
		t.Fatal(err)
	}
}

// drainThenSend does both in one transaction: no pass sees the queue empty.
func drainThenSend(t *testing.T, r *redis.Client, b *bus.Bus, agent, id string, human bool) {
	t.Helper()
	ctx, stream := context.Background(), bus.StreamKey(b.Project(), "cmd")
	f := map[string]interface{}{"from": "pat", "target": agent, "type": bus.CmdDirective, "command": "and this?"}
	if human {
		f["human"] = "yes"
	}
	if _, err := r.TxPipelined(ctx, func(p redis.Pipeliner) error {
		p.XGroupSetID(ctx, stream, agent, id)
		p.XAdd(ctx, &redis.XAddArgs{Stream: stream, Values: f})
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

// woken starts a dispatcher and returns once coder was prompted for a first
// message, whose id it returns.
func woken(t *testing.T, b *bus.Bus, rt *fakeRT) string {
	t.Helper()
	register(t, b, "coder", "p-coder")
	id := send(t, b, "coder", "one") // any wake opens the window, an agent's message included
	start(t, b, rt, fastConfig())
	waitFor(t, 3*time.Second, "the first wake recorded", func() bool {
		w, _ := wakeOf(t, b, "coder")
		return len(rt.Prompts()) == 1 && w.State == "prompted"
	})
	return id
}

func wantState(t *testing.T, b *bus.Bus, state string) {
	t.Helper()
	waitFor(t, 2*time.Second, "state "+state, func() bool {
		w, _ := wakeOf(t, b, "coder")
		return w.State == state
	})
}

func wantPrompts(t *testing.T, rt *fakeRT, n int, why string) {
	t.Helper()
	time.Sleep(300 * time.Millisecond) // 15 ticks
	if got := len(rt.Prompts()); got != n {
		t.Fatalf("%d prompts, want %d: %s", got, n, why)
	}
}

func wantEarly(t *testing.T, b *bus.Bus, rt *fakeRT, n int) {
	t.Helper()
	waitFor(t, time.Second, "the early wake", func() bool { return len(rt.Prompts()) == n })
	waitFor(t, time.Second, "its record", func() bool {
		w, _ := wakeOf(t, b, "coder")
		return w.State == "prompted" && w.Tries == 1
	})
}

func TestPersonFollowUpAfterAClearedRecord(t *testing.T) {
	b, r := dialRun(t)
	rt := newFakeRT(alwaysReady)
	one := woken(t, b, rt)
	drain(t, r, b, "coder", one)
	wantState(t, b, "clear")
	two := humanSend(t, b, "coder", "and this?")
	wantEarly(t, b, rt, 2)
	// One early wake per drain: the next one waits for the next drain.
	humanSend(t, b, "coder", "hello?")
	wantPrompts(t, rt, 2, "no drain since the early wake")
	drain(t, r, b, "coder", two)
	wantEarly(t, b, rt, 3)
}

func TestPersonFollowUpWithNoClearInBetween(t *testing.T) {
	b, r := dialRun(t)
	rt := newFakeRT(alwaysReady)
	one := woken(t, b, rt)
	drainThenSend(t, r, b, "coder", one, true)
	wantEarly(t, b, rt, 2)
}

// The message comes during the turn that drained: held while the agent works,
// reserved at the tick after the turn ends.
func TestPersonFollowUpDuringATurn(t *testing.T) {
	b, r := dialRun(t)
	var working atomic.Bool
	rt := newFakeRT(func(string, int) Inspection {
		in := readyIn()
		if working.Load() {
			in.State = "working"
		}
		return in
	})
	one := woken(t, b, rt)
	working.Store(true)
	drainThenSend(t, r, b, "coder", one, true)
	wantState(t, b, "deferred")
	wantPrompts(t, rt, 1, "the agent works")
	working.Store(false)
	wantEarly(t, b, rt, 2)
}

// An agent's message keeps the window on both paths, and holding it does not
// forget the drain: the person's message behind it is still early.
func TestAgentFollowUpKeepsTheWindow(t *testing.T) {
	t.Run("no clear in between", func(t *testing.T) {
		b, r := dialRun(t)
		rt := newFakeRT(alwaysReady)
		one := woken(t, b, rt)
		drainThenSend(t, r, b, "coder", one, false)
		wantState(t, b, "deferred")
		wantPrompts(t, rt, 1, "an agent's message inside the window")
		humanSend(t, b, "coder", "and this?")
		wantEarly(t, b, rt, 2)
	})
	t.Run("cleared", func(t *testing.T) {
		b, r := dialRun(t)
		rt := newFakeRT(alwaysReady)
		one := woken(t, b, rt)
		drain(t, r, b, "coder", one)
		wantState(t, b, "clear")
		send(t, b, "coder", "two")
		wantPrompts(t, rt, 1, "an agent's message inside the window")
	})
}

func TestPersonFollowUpWithoutADrainKeepsTheWindow(t *testing.T) {
	b, _ := dialRun(t)
	rt := newFakeRT(alwaysReady)
	woken(t, b, rt)
	humanSend(t, b, "coder", "and this?")
	wantPrompts(t, rt, 1, "nothing drained since the wake")
}

// The early reservation keeps the script's own guards: each case changes the
// broker between the pass's reads and the reservation.
func TestEarlyWakeKeepsTheReservationsGuards(t *testing.T) {
	ctx := context.Background()
	for name, meanwhile := range map[string]func(*redis.Client, *bus.Bus){
		"paused": func(r *redis.Client, b *bus.Bus) {
			r.Set(ctx, bus.PauseKey(b.Project()), `{"until":99999999999999,"reason":"x","by":"master","at":1}`, 0)
		},
		"another dispatcher's lease": func(r *redis.Client, b *bus.Bus) {
			r.Set(ctx, bus.DispatchKey(b.Project()), "other", 0)
		},
		"a newer wake": func(r *redis.Client, b *bus.Bus) {
			r.HSet(ctx, bus.WakeKey(b.Project(), "coder"), "at", time.Now().UnixMilli())
		},
	} {
		t.Run(name, func(t *testing.T) {
			b, r := dialRun(t)
			var armed atomic.Bool
			rt := newFakeRT(func(string, int) Inspection {
				if armed.Load() {
					meanwhile(r, b)
				}
				return readyIn()
			})
			one := woken(t, b, rt)
			drain(t, r, b, "coder", one)
			wantState(t, b, "clear")
			time.Sleep(50 * time.Millisecond) // the newer wake is then clearly newer
			n := rt.Inspections("p-coder")
			armed.Store(true)
			humanSend(t, b, "coder", "and this?")
			waitFor(t, time.Second, "the early wake's look at the pane", func() bool { return rt.Inspections("p-coder") > n })
			wantPrompts(t, rt, 1, name)
		})
	}
}

func TestDecidePersonInsideTheWindow(t *testing.T) {
	person := func(progress bool) bus.Obligation {
		o := owed()
		o.Owed = []bus.OwedEntry{{ID: "999-0", From: "peer"}, {ID: "1000-0", From: "pat", Human: true}}
		if progress {
			o.LastDelivered = "950-0"
		}
		return o
	}
	drained := func(w *bus.WakeRecord) *bus.WakeRecord { w.Drained = true; return w }
	other := mark(1, "", 1)
	other.PID = 99
	for _, c := range []struct {
		name  string
		o     bus.Obligation
		w     *bus.WakeRecord
		since time.Duration
		act   Action
		rule  int
		early bool
	}{
		{"drained, recorded", person(false), drained(mark(0, "", 1)), 10 * time.Second, ActPrompt, 9, true},
		{"drained, seen now", person(true), mark(1, "", 1), 10 * time.Second, ActPrompt, 9, true},
		{"not drained", person(false), mark(1, "", 1), 10 * time.Second, ActNone, 5, false},
		{"not drained, tries spent", person(false), mark(3, "", 1), 10 * time.Second, ActEscalate, 4, false},
		{"an agent's, drained", owed(), drained(mark(0, "", 1)), 10 * time.Second, ActNone, 5, false},
		{"another process, not drained", person(false), other, 10 * time.Second, ActPrompt, 9, false},
		{"past the window", person(false), drained(mark(0, "", 1)), time.Minute, ActPrompt, 9, false},
		{"never woken", person(false), drained(mark(0, "", 0)), 0, ActPrompt, 9, false},
	} {
		d := Decide(testPolicy, Input{Obligation: c.o, Snap: snap(), In: ready(), Wake: c.w, SinceWake: c.since})
		if d.Action != c.act || d.Rule != c.rule || d.Early != c.early {
			t.Errorf("%s: %v rule %d early %v (%s), want %v rule %d early %v", c.name, d.Action, d.Rule, d.Early, d.Reason, c.act, c.rule, c.early)
		}
	}
}
