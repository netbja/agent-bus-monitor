package dispatch

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/termhost"
	"github.com/redis/go-redis/v9"
)

// stale-queue-drain §3, step 2: where Decide escalates a gone agent (rule 7
// "pane gone" with its process ended, rule 6 unregistered and not retired),
// an untied queue is drained instead: acked, named in a notice, no
// escalation. Any tie, or a failed read, escalates as today.

// drainNotices is every drain notice about agent.
func drainNotices(t *testing.T, r *redis.Client, b *bus.Bus, agent string) []redis.XMessage {
	t.Helper()
	var out []redis.XMessage
	for _, m := range entries(t, r, b, "cmd") {
		if c, _ := m.Values["command"].(string); m.Values["from"] == dispatchFrom && strings.HasPrefix(c, "drained ") && m.Values["agent"] == agent {
			out = append(out, m)
		}
	}
	return out
}

func noTerms(context.Context) ([]termhost.Term, error) { return nil, nil }

func drainConfig() Config {
	cfg := fastConfig()
	cfg.EscalateAfter = 100 * time.Millisecond
	cfg.Drain = DrainConfig{ProcStart: func(int) (uint64, error) { return 0, ErrNoProcess }, Terms: noTerms}
	return cfg
}

func groupCursor(t *testing.T, b *bus.Bus, r *redis.Client, agent string) string {
	t.Helper()
	gs, err := r.XInfoGroups(context.Background(), bus.StreamKey(b.Project(), "cmd")).Result()
	if err != nil {
		t.Fatal(err)
	}
	for _, g := range gs {
		if g.Name == agent {
			return g.LastDeliveredID
		}
	}
	return ""
}

// olderThanT waits, by Redis TIME, until id is older than drainConfig's T
// (EscalateAfter): the drain refuses an entry younger than T by Redis TIME
// (tie 11), while the dispatcher escalates at T by its own clock, so a queue
// sent just before start could be escalated instead of drained, then never
// drained ("already escalated"): dispatch-drain-wait, 1 in 20 runs.
func olderThanT(t *testing.T, r *redis.Client, id string) {
	t.Helper()
	ms, err := strconv.ParseInt(strings.SplitN(id, "-", 2)[0], 10, 64)
	if err != nil {
		t.Fatalf("id %q: %v", id, err)
	}
	T := drainConfig().EscalateAfter
	waitFor(t, 5*time.Second, "the queue older than T", func() bool {
		now, err := r.Time(context.Background()).Result()
		return err == nil && now.UnixMilli()-ms > T.Milliseconds()
	})
}

// checkOneDrain: exactly one notice to master naming ids, no escalation, the
// group's cursor at the last id, and still so after more passes.
func checkOneDrain(t *testing.T, r *redis.Client, b *bus.Bus, agent, why string, ids ...string) {
	t.Helper()
	waitFor(t, 3*time.Second, "drain notice", func() bool { return len(drainNotices(t, r, b, agent)) == 1 })
	time.Sleep(300 * time.Millisecond) // more passes: still one, never an escalation
	got := drainNotices(t, r, b, agent)
	if len(got) != 1 {
		t.Fatalf("drain notices %d %+v, want 1", len(got), got)
	}
	v := got[0].Values
	want := "drained " + strconv.Itoa(len(ids)) + " message(s) for " + agent + ", gone (" + why + "), nothing tied: " + strings.Join(ids, " ")
	if v["command"] != want || v["target"] != "master" || v["wake"] != "no" {
		t.Fatalf("notice = %+v, want %q to master, wake=no", v, want)
	}
	if e := escalations(t, r, b, agent); len(e) != 0 {
		t.Fatalf("escalated anyway: %+v", e)
	}
	if c := groupCursor(t, b, r, agent); c != ids[len(ids)-1] {
		t.Fatalf("cursor %s, want %s", c, ids[len(ids)-1])
	}
	for _, id := range ids { // never deleted
		if ms, _ := r.XRange(context.Background(), bus.StreamKey(b.Project(), "cmd"), id, id).Result(); len(ms) != 1 {
			t.Fatalf("entry %s deleted", id)
		}
	}
}

// checkEscalatedNotDrained: the escalation goes out as today, no notice.
func checkEscalatedNotDrained(t *testing.T, r *redis.Client, b *bus.Bus, agent string) {
	t.Helper()
	waitFor(t, 3*time.Second, "escalation", func() bool { return len(escalations(t, r, b, agent)) == 1 })
	time.Sleep(200 * time.Millisecond)
	if n := drainNotices(t, r, b, agent); len(n) != 0 {
		t.Fatalf("drained: %+v", n)
	}
}

// (b) not registered, not retired, no terminal named for it: drained.
func TestRunDrainsAnUnregisteredGoneQueue(t *testing.T) {
	b, r := dialRun(t)
	one := send(t, b, "ghost", "one")
	two := send(t, b, "ghost", "two")
	olderThanT(t, r, two)
	start(t, b, newFakeRT(alwaysReady), drainConfig())
	checkOneDrain(t, r, b, "ghost", "not registered", one, two)
}

// (a) registered, pane gone, its process ended: drained.
func TestRunDrainsAGonePanesQueue(t *testing.T) {
	b, r := dialRun(t)
	register(t, b, "sec", "p-sec")
	one := send(t, b, "sec", "review")
	olderThanT(t, r, one)
	start(t, b, newFakeRT(func(string, int) Inspection { return Inspection{Gone: true} }), drainConfig())
	checkOneDrain(t, r, b, "sec", "pane gone", one)
}

// A carried escalation (a new message re-opened the wake) is resolved by
// the drain, once.
func TestRunDrainResolvesTheCarriedEscalation(t *testing.T) {
	b, r := dialRun(t)
	one := send(t, b, "ghost", "one")
	seedWake(t, b, "ghost", bus.WakeRecord{State: "deferred", At: 1, HighID: one, Escalated: "true", EscID: "1-1", Reason: "no snapshot, escalating"})
	two := send(t, b, "ghost", "two")
	olderThanT(t, r, two)
	start(t, b, newFakeRT(alwaysReady), drainConfig())
	checkOneDrain(t, r, b, "ghost", "not registered", one, two)
	checkResolved(t, r, b, "ghost", "1-1")
	if w, _ := wakeOf(t, b, "ghost"); w.EscID != "" || w.State != "clear" {
		t.Fatalf("wake record after the drain: %+v", w)
	}
}

// (a) with its process alive, or unprovable: not gone, the escalation as today.
func TestRunGonePaneWithLiveProcessEscalates(t *testing.T) {
	for name, ps := range map[string]func(int) (uint64, error){
		"alive":      func(int) (uint64, error) { return testStart, nil },
		"unreadable": func(int) (uint64, error) { return 0, errors.New("proc: permission denied") },
		"no reader":  nil,
	} {
		t.Run(name, func(t *testing.T) {
			b, r := dialRun(t)
			register(t, b, "sec", "p-sec")
			send(t, b, "sec", "review")
			cfg := drainConfig()
			cfg.Drain.ProcStart = ps
			start(t, b, newFakeRT(func(string, int) Inspection { return Inspection{Gone: true} }), cfg)
			checkEscalatedNotDrained(t, r, b, "sec")
		})
	}
}

// An inspection error is not "pane gone": the escalation as today.
func TestRunInspectionErrorIsNotDrained(t *testing.T) {
	b, r := dialRun(t)
	register(t, b, "sec", "p-sec")
	send(t, b, "sec", "review")
	start(t, b, newFakeRT(errIn), drainConfig())
	checkEscalatedNotDrained(t, r, b, "sec")
}

// Tie 10 (case b): a terminal named for the role, a failed list, or none to
// read keeps the queue.
func TestRunUnregisteredWithATerminalEscalates(t *testing.T) {
	for name, terms := range map[string]func(context.Context) ([]termhost.Term, error){
		"named for it": func(context.Context) ([]termhost.Term, error) {
			return []termhost.Term{{ID: "t1", Name: "coder"}, {ID: "t2", Name: "ghost"}}, nil
		},
		"unreadable": func(context.Context) ([]termhost.Term, error) { return nil, errors.New("holder down") },
		"no reader":  nil,
	} {
		t.Run(name, func(t *testing.T) {
			b, r := dialRun(t)
			send(t, b, "ghost", "one")
			cfg := drainConfig()
			cfg.Drain.Terms = terms
			start(t, b, newFakeRT(alwaysReady), cfg)
			checkEscalatedNotDrained(t, r, b, "ghost")
		})
	}
}

// A terminal of another role does not keep it.
func TestRunUnregisteredWithOthersTerminalsDrains(t *testing.T) {
	b, r := dialRun(t)
	one := send(t, b, "ghost", "one")
	cfg := drainConfig()
	cfg.Drain.Terms = func(context.Context) ([]termhost.Term, error) { return []termhost.Term{{ID: "t1", Name: "coder"}}, nil }
	olderThanT(t, r, one)
	start(t, b, newFakeRT(alwaysReady), cfg)
	checkOneDrain(t, r, b, "ghost", "not registered", one)
}

// A retired-and-forgotten role is never drained: its kept group waits for a
// respawn (retire-forget-roster).
func TestRunRetiredForgottenIsNotDrained(t *testing.T) {
	b, r := dialRun(t)
	if err := b.RetireSwap(context.Background(), bus.SwapEvent{Role: "gone", By: "master", Forgot: "true", Kind: bus.SwapKindRetire}); err != nil {
		t.Fatal(err)
	}
	one := send(t, b, "gone", "after its retire")
	start(t, b, newFakeRT(alwaysReady), drainConfig())
	waitFor(t, 3*time.Second, "gone group", func() bool { return hasGroup(t, b, "gone") })
	time.Sleep(500 * time.Millisecond)
	if n := drainNotices(t, r, b, "gone"); len(n) != 0 {
		t.Fatalf("a retired role was drained: %+v", n)
	}
	if c := groupCursor(t, b, r, "gone"); c == one {
		t.Fatal("its cursor moved")
	}
}

// A gate or a mission written between the pass's reading and the script
// still keeps the queue: the script reads it.
func TestRunTieWrittenBeforeTheScriptKeeps(t *testing.T) {
	for name, write := range map[string]func(r *redis.Client, p string){
		"gate by it": func(r *redis.Client, p string) {
			r.HSet(context.Background(), bus.GateKey(p, "foureyes"), "c1", "ghost|review this")
		},
		"mission": func(r *redis.Client, p string) {
			r.HSet(context.Background(), bus.MissionsKey(p, "chg"), "m1", `{"id":"m1","state":"accepted","current":{"agent":"ghost"}}`)
		},
	} {
		t.Run(name, func(t *testing.T) {
			b, r := dialRun(t)
			p := b.Project()
			t.Cleanup(func() { r.Del(context.Background(), bus.GateKey(p, "foureyes"), bus.MissionsKey(p, "chg")) })
			send(t, b, "ghost", "one")
			withHooks(t, hooks{beforeDrain: func() { write(r, p) }})
			start(t, b, newFakeRT(alwaysReady), drainConfig())
			checkEscalatedNotDrained(t, r, b, "ghost")
		})
	}
}

// A drain that errors (not a lost lease) is unknown, never untied: (a) pane
// gone with the process ended, the board made unreadable just before the
// script (HGETALL fails WRONGTYPE), and the escalation goes out as today.
func TestRunDrainErrorEscalates(t *testing.T) {
	b, r := dialRun(t)
	p := b.Project()
	board := p + ":board"
	t.Cleanup(func() { r.Del(context.Background(), board) })
	register(t, b, "sec", "p-sec")
	one := send(t, b, "sec", "review")
	withHooks(t, hooks{beforeDrain: func() {
		r.Del(context.Background(), board)
		r.Set(context.Background(), board, "not a hash", 0)
	}})
	start(t, b, newFakeRT(func(string, int) Inspection { return Inspection{Gone: true} }), drainConfig())
	checkEscalatedNotDrained(t, r, b, "sec")
	if c := groupCursor(t, b, r, "sec"); c == one {
		t.Fatal("its cursor moved")
	}
}

// The escalation threshold still holds: a queue younger than T is deferred,
// neither drained nor escalated.
func TestRunYoungGoneQueueWaits(t *testing.T) {
	b, r := dialRun(t)
	send(t, b, "ghost", "one")
	cfg := drainConfig()
	cfg.EscalateAfter = time.Hour
	start(t, b, newFakeRT(alwaysReady), cfg)
	waitFor(t, 3*time.Second, "deferred", func() bool {
		w, ok := wakeOf(t, b, "ghost")
		return ok && w.State == "deferred"
	})
	time.Sleep(200 * time.Millisecond)
	if n, e := drainNotices(t, r, b, "ghost"), escalations(t, r, b, "ghost"); len(n)+len(e) != 0 {
		t.Fatalf("young queue: notices %v escalations %v", n, e)
	}
}
