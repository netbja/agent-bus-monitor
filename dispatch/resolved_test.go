package dispatch

import (
	"context"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/redis/go-redis/v9"
)

// stale-queue-drain §2, step 1: the dispatcher sends one `resolved` (wake=no,
// to the escalation target, ref = the escalation's id, field agent) when a
// write drops an escalation that has ended, and keeps the escalation's id in
// the wake record (esc_id) until then.

// resolveds is every resolved cmd about agent.
func resolveds(t *testing.T, r *redis.Client, b *bus.Bus, agent string) []redis.XMessage {
	t.Helper()
	var out []redis.XMessage
	for _, m := range entries(t, r, b, "cmd") {
		if m.Values["type"] == bus.CmdResolved && m.Values["agent"] == agent {
			out = append(out, m)
		}
	}
	return out
}

// checkResolved: exactly the escalations refs, in order, each from dispatch
// to master, wake=no.
func checkResolved(t *testing.T, r *redis.Client, b *bus.Bus, agent string, refs ...string) {
	t.Helper()
	got := resolveds(t, r, b, agent)
	if len(got) != len(refs) {
		t.Fatalf("resolved about %s: %d %+v, want refs %v", agent, len(got), got, refs)
	}
	for i, m := range got {
		v := m.Values
		if v["ref"] != refs[i] || v["target"] != "master" || v["from"] != dispatchFrom || v["wake"] != "no" {
			t.Errorf("resolved %d = %+v, want ref %s from dispatch to master, wake=no", i, v, refs[i])
		}
	}
}

// seedWake writes rec for agent under a lease taken and released before the
// dispatcher starts.
func seedWake(t *testing.T, b *bus.Bus, agent string, rec bus.WakeRecord) {
	t.Helper()
	ctx := context.Background()
	if ok, err := b.AcquireDispatch(ctx, "seed", 10*time.Second); err != nil || !ok {
		t.Fatalf("AcquireDispatch = %v, %v", ok, err)
	}
	if err := b.PutWake(ctx, agent, "seed", rec); err != nil {
		t.Fatal(err)
	}
	if err := b.ReleaseDispatch(ctx, "seed"); err != nil {
		t.Fatal(err)
	}
}

// Rule 1: the queue read, the record cleared, one resolved for its escalation.
func TestRunClearAfterEscalationResolves(t *testing.T) {
	b, r := dialRun(t)
	ctx := context.Background()
	id := send(t, b, "ghost", "hello?")
	cfg := fastConfig()
	cfg.EscalateAfter = 100 * time.Millisecond
	start(t, b, newFakeRT(alwaysReady), cfg)
	waitFor(t, 3*time.Second, "escalation", func() bool { return len(escalations(t, r, b, "ghost")) == 1 })
	esc := escalations(t, r, b, "ghost")[0].ID
	waitFor(t, 2*time.Second, "esc_id recorded", func() bool {
		w, _ := wakeOf(t, b, "ghost")
		return w.Escalated == "true" && w.EscID == esc
	})
	if n := len(resolveds(t, r, b, "ghost")); n != 0 {
		t.Fatalf("resolved before the end: %d", n)
	}
	if err := r.XGroupSetID(ctx, bus.StreamKey(b.Project(), "cmd"), "ghost", id).Err(); err != nil {
		t.Fatal(err)
	}
	waitFor(t, 3*time.Second, "cleared", func() bool {
		w, _ := wakeOf(t, b, "ghost")
		return w.State == "clear"
	})
	time.Sleep(200 * time.Millisecond) // more passes: still one
	checkResolved(t, r, b, "ghost", esc)
	if w, _ := wakeOf(t, b, "ghost"); w.EscID != "" {
		t.Fatalf("esc_id kept after the clear: %+v", w)
	}
}

// The agent's own progress ends the escalation, before the next one.
func TestRunProgressResolvesTheEscalation(t *testing.T) {
	b, r := dialRun(t)
	ctx := context.Background()
	register(t, b, "coder", "p-coder")
	first := send(t, b, "coder", "one")
	send(t, b, "coder", "two")
	cfg := fastConfig()
	cfg.EscalateAfter = 100 * time.Millisecond
	start(t, b, newFakeRT(errIn), cfg)
	waitFor(t, 3*time.Second, "first escalation", func() bool { return len(escalations(t, r, b, "coder")) == 1 })
	esc := escalations(t, r, b, "coder")[0].ID
	if err := r.XGroupSetID(ctx, bus.StreamKey(b.Project(), "cmd"), "coder", first).Err(); err != nil {
		t.Fatal(err)
	}
	waitFor(t, 3*time.Second, "second escalation", func() bool { return len(escalations(t, r, b, "coder")) == 2 })
	time.Sleep(200 * time.Millisecond)
	checkResolved(t, r, b, "coder", esc)
	if w, _ := wakeOf(t, b, "coder"); w.EscID != escalations(t, r, b, "coder")[1].ID {
		t.Fatalf("esc_id = %q, want the second escalation's", w.EscID)
	}
}

// Another process behind the agent (an identity change) ends it.
func TestRunIdentityChangeResolvesTheEscalation(t *testing.T) {
	b, r := dialRun(t)
	register(t, b, "coder", "p-coder")
	send(t, b, "coder", "one")
	cfg := fastConfig()
	cfg.MaxTries = 1 // one prompt records the process, then rule 4 escalates
	rt := newFakeRT(alwaysReady)
	start(t, b, rt, cfg)
	waitFor(t, 3*time.Second, "escalation", func() bool {
		w, _ := wakeOf(t, b, "coder")
		return w.Escalated == "true" && w.EscID != "" && w.PID == testPID
	})
	esc := escalations(t, r, b, "coder")[0].ID
	if _, err := b.Status(context.Background(), "coder", "idle", "", bus.AgentIdent{Pane: "p-coder", PID: testPID + 1, PIDStart: testStart}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, 3*time.Second, "resolved", func() bool { return len(resolveds(t, r, b, "coder")) >= 1 })
	time.Sleep(200 * time.Millisecond)
	checkResolved(t, r, b, "coder", esc)
}

// A pane cause that ends (the re-arm) ends the escalation.
func TestRunReArmResolvesTheEscalation(t *testing.T) {
	b, r := dialRun(t)
	register(t, b, "coder", "p-coder")
	send(t, b, "coder", "one")
	var back atomic.Bool
	rt := newFakeRT(func(string, int) Inspection {
		in := readyIn()
		if !back.Load() {
			in.State, in.Ready = "blocked", false
		}
		return in
	})
	cfg := fastConfig()
	cfg.EscalateAfter = 100 * time.Millisecond
	start(t, b, rt, cfg)
	waitFor(t, 3*time.Second, "escalated", func() bool {
		w, _ := wakeOf(t, b, "coder")
		return w.Escalated == "true" && w.EscCause == "agent blocked" && w.EscID != ""
	})
	esc := escalations(t, r, b, "coder")[0].ID
	back.Store(true)
	waitFor(t, 3*time.Second, "a wake once the tab is back", func() bool { return len(rt.Prompts()) == 1 })
	time.Sleep(200 * time.Millisecond)
	checkResolved(t, r, b, "coder", esc)
}

// A new message alone re-opens the wake but ends nothing: no resolved, the
// id carried; the agent's progress later resolves the carried one.
func TestRunNewMessageCarriesTheEscalation(t *testing.T) {
	b, r := dialRun(t)
	ctx := context.Background()
	register(t, b, "coder", "p-coder")
	first := send(t, b, "coder", "one")
	const carried = "1000-0"
	seedWake(t, b, "coder", bus.WakeRecord{State: "deferred", PID: testPID, PIDStart: testStart,
		Escalated: "true", EscID: carried, HighID: first})
	rt := newFakeRT(alwaysReady)
	start(t, b, rt, fastConfig())
	time.Sleep(200 * time.Millisecond) // the same obligation: rule 3, nothing
	if n := len(rt.Prompts()); n != 0 {
		t.Fatalf("prompted the same escalated obligation: %d", n)
	}
	second := send(t, b, "coder", "two")
	waitFor(t, 3*time.Second, "prompt on the new message", func() bool { return len(rt.Prompts()) == 1 })
	waitFor(t, 2*time.Second, "re-opened record", func() bool {
		w, _ := wakeOf(t, b, "coder")
		return w.Escalated == "" && w.State == "prompted"
	})
	if w, _ := wakeOf(t, b, "coder"); w.EscID != carried {
		t.Fatalf("esc_id = %q, want %q carried", w.EscID, carried)
	}
	checkResolved(t, r, b, "coder")
	if err := r.XGroupSetID(ctx, bus.StreamKey(b.Project(), "cmd"), "coder", second).Err(); err != nil {
		t.Fatal(err)
	}
	waitFor(t, 3*time.Second, "resolved", func() bool { return len(resolveds(t, r, b, "coder")) >= 1 })
	time.Sleep(200 * time.Millisecond)
	checkResolved(t, r, b, "coder", carried)
	if w, _ := wakeOf(t, b, "coder"); w.EscID != "" {
		t.Fatalf("esc_id kept: %+v", w)
	}
}

// A new escalation replaces a carried id: the carried one is resolved then.
func TestRunNewEscalationResolvesTheCarriedOne(t *testing.T) {
	b, r := dialRun(t)
	send(t, b, "ghost", "hello?")
	const carried = "1000-0"
	seedWake(t, b, "ghost", bus.WakeRecord{State: "deferred", EscID: carried})
	cfg := fastConfig()
	cfg.EscalateAfter = 100 * time.Millisecond
	start(t, b, newFakeRT(alwaysReady), cfg)
	waitFor(t, 3*time.Second, "escalation", func() bool { return len(escalations(t, r, b, "ghost")) == 1 })
	esc := escalations(t, r, b, "ghost")[0].ID
	waitFor(t, 2*time.Second, "new esc_id", func() bool {
		w, _ := wakeOf(t, b, "ghost")
		return w.EscID == esc
	})
	time.Sleep(200 * time.Millisecond)
	checkResolved(t, r, b, "ghost", carried)
	if m := resolveds(t, r, b, "ghost")[0]; !bus.IDLess(m.ID, esc) {
		t.Errorf("the carried escalation was resolved after the new one was sent")
	}
}

// An escalation only notified (the target cannot act: it is the agent
// itself) has no cmd, so no id and nothing to resolve.
func TestRunNotifyOnlyEscalationHasNoID(t *testing.T) {
	b, r := dialRun(t)
	ctx := context.Background()
	id := send(t, b, "master", "wake up")
	cfg := fastConfig()
	cfg.EscalateAfter = 100 * time.Millisecond
	start(t, b, newFakeRT(alwaysReady), cfg)
	waitFor(t, 3*time.Second, "escalated", func() bool {
		w, _ := wakeOf(t, b, "master")
		return w.Escalated == "true"
	})
	if w, _ := wakeOf(t, b, "master"); w.EscID != "" {
		t.Fatalf("esc_id with no escalation cmd: %+v", w)
	}
	if err := r.XGroupSetID(ctx, bus.StreamKey(b.Project(), "cmd"), "master", id).Err(); err != nil {
		t.Fatal(err)
	}
	waitFor(t, 3*time.Second, "cleared", func() bool {
		w, _ := wakeOf(t, b, "master")
		return w.State == "clear"
	})
	checkResolved(t, r, b, "master")
}

// The dispatcher's pop end gets the escalation target, for its forget to
// write the resolved there (the forget's own script: bus
// TestForgetIfClearFencedResolves; the loop sends nothing after End).
func TestPopEndGetsTheEscalationTarget(t *testing.T) {
	w := newPopWorld(t, "pop")
	var to []string
	w.l.cfg.PopRetire.End = func(_ context.Context, _, _ string, _ int64, escalateTo string) PopEnd {
		to = append(to, escalateTo)
		return PopEnd{Ended: true, Detail: "pane w1:p3 closed"}
	}
	w.pass()
	if len(to) != 1 || to[0] != w.l.cfg.EscalateTo || to[0] == "" {
		t.Fatalf("End got escalation targets %q, want [%q]", to, w.l.cfg.EscalateTo)
	}
	checkResolved(t, w.r, w.b, "security")
}

// reviewer-codex r1 finding 1: an escalation only notified (the target is the
// agent itself) replaces a carried id too: the carried one is resolved, and
// the record keeps no id (the notice wrote no cmd).
func TestRunNotifyOnlyEscalationResolvesTheCarriedOne(t *testing.T) {
	b, r := dialRun(t)
	send(t, b, "master", "wake up")
	const carried = "1000-0"
	seedWake(t, b, "master", bus.WakeRecord{State: "deferred", EscID: carried})
	cfg := fastConfig()
	cfg.EscalateAfter = 100 * time.Millisecond
	start(t, b, newFakeRT(alwaysReady), cfg)
	waitFor(t, 3*time.Second, "escalated", func() bool {
		w, _ := wakeOf(t, b, "master")
		return w.Escalated == "true"
	})
	time.Sleep(200 * time.Millisecond)
	if n := len(escalations(t, r, b, "master")); n != 0 {
		t.Fatalf("self-escalation cmds = %d, want 0", n)
	}
	checkResolved(t, r, b, "master", carried)
	if w, _ := wakeOf(t, b, "master"); w.EscID != "" {
		t.Fatalf("esc_id = %q after a notify-only escalation, want none", w.EscID)
	}
}

// foureyes r2: the send comes before the write that drops esc_id, so a failed
// resolved write keeps the id for the next pass. {p}:quota of the wrong type
// fails FencedResolvedOnce's script alone (WRONGTYPE on its HGET) while the
// wake record's writes still work: no resolved, esc_id kept, the error logged
// for the agent's reconcile; once {p}:quota is fixed, exactly one resolved.
func breakQuota(t *testing.T, r *redis.Client, b *bus.Bus) func() {
	t.Helper()
	ctx := context.Background()
	key := bus.QuotaKey(b.Project())
	if err := r.Del(ctx, key).Err(); err != nil {
		t.Fatal(err)
	}
	if err := r.Set(ctx, key, "x", 0).Err(); err != nil {
		t.Fatal(err)
	}
	return func() {
		if err := r.Del(ctx, key).Err(); err != nil {
			t.Fatal(err)
		}
	}
}

// failedResolve waits for the agent's reconcile to log the resolved write's
// error, then checks nothing was resolved and the id is still recorded.
func failedResolve(t *testing.T, r *redis.Client, b *bus.Bus, cfg Config, agent, escID string) {
	t.Helper()
	log := cfg.Log.(*syncBuf)
	waitFor(t, 3*time.Second, "the resolve error logged", func() bool {
		for _, line := range strings.Split(log.String(), "\n") {
			if strings.Contains(line, `"agent":"`+agent+`"`) && strings.Contains(line, `"op":"reconcile agent"`) &&
				strings.Contains(line, "WRONGTYPE") {
				return true
			}
		}
		return false
	})
	time.Sleep(200 * time.Millisecond) // more failing passes
	checkResolved(t, r, b, agent)
	if w, _ := wakeOf(t, b, agent); w.EscID != escID {
		t.Fatalf("esc_id = %q after a failed resolve, want %q kept", w.EscID, escID)
	}
}

func TestRunFailedResolveKeepsTheIDOnClear(t *testing.T) {
	b, r := dialRun(t)
	ctx := context.Background()
	id := send(t, b, "ghost", "hello?")
	cfg := fastConfig()
	cfg.EscalateAfter = 100 * time.Millisecond
	start(t, b, newFakeRT(alwaysReady), cfg)
	waitFor(t, 3*time.Second, "escalation recorded", func() bool {
		w, _ := wakeOf(t, b, "ghost")
		return w.Escalated == "true" && w.EscID != ""
	})
	esc := escalations(t, r, b, "ghost")[0].ID
	fix := breakQuota(t, r, b)
	if err := r.XGroupSetID(ctx, bus.StreamKey(b.Project(), "cmd"), "ghost", id).Err(); err != nil {
		t.Fatal(err)
	}
	failedResolve(t, r, b, cfg, "ghost", esc)
	if w, _ := wakeOf(t, b, "ghost"); w.State == "clear" {
		t.Fatalf("cleared although its resolved failed: %+v", w)
	}
	fix()
	waitFor(t, 3*time.Second, "resolved after the fix", func() bool { return len(resolveds(t, r, b, "ghost")) >= 1 })
	time.Sleep(200 * time.Millisecond)
	checkResolved(t, r, b, "ghost", esc)
}

func TestRunFailedResolveKeepsTheIDOnProgress(t *testing.T) {
	b, r := dialRun(t)
	ctx := context.Background()
	register(t, b, "coder", "p-coder")
	first := send(t, b, "coder", "one")
	send(t, b, "coder", "two")
	cfg := fastConfig()
	cfg.EscalateAfter = 100 * time.Millisecond
	start(t, b, newFakeRT(errIn), cfg)
	waitFor(t, 3*time.Second, "escalation recorded", func() bool {
		w, _ := wakeOf(t, b, "coder")
		return w.Escalated == "true" && w.EscID != ""
	})
	esc := escalations(t, r, b, "coder")[0].ID
	fix := breakQuota(t, r, b)
	if err := r.XGroupSetID(ctx, bus.StreamKey(b.Project(), "cmd"), "coder", first).Err(); err != nil {
		t.Fatal(err)
	}
	failedResolve(t, r, b, cfg, "coder", esc)
	if n := len(escalations(t, r, b, "coder")); n != 1 {
		t.Fatalf("escalations = %d while the resolve fails, want 1", n)
	}
	fix()
	waitFor(t, 3*time.Second, "resolved after the fix", func() bool { return len(resolveds(t, r, b, "coder")) >= 1 })
	time.Sleep(200 * time.Millisecond)
	checkResolved(t, r, b, "coder", esc)
}

func TestRunFailedResolveKeepsTheCarriedIDOnANewEscalation(t *testing.T) {
	b, r := dialRun(t)
	send(t, b, "ghost", "hello?")
	const carried = "1000-0"
	seedWake(t, b, "ghost", bus.WakeRecord{State: "deferred", EscID: carried})
	fix := breakQuota(t, r, b)
	cfg := fastConfig()
	cfg.EscalateAfter = 100 * time.Millisecond
	start(t, b, newFakeRT(alwaysReady), cfg)
	failedResolve(t, r, b, cfg, "ghost", carried)
	if n := len(escalations(t, r, b, "ghost")); n != 0 {
		t.Fatalf("a new escalation was sent although the carried one was not resolved: %d", n)
	}
	fix()
	waitFor(t, 3*time.Second, "the new escalation", func() bool { return len(escalations(t, r, b, "ghost")) == 1 })
	time.Sleep(200 * time.Millisecond)
	checkResolved(t, r, b, "ghost", carried)
	if w, _ := wakeOf(t, b, "ghost"); w.EscID != escalations(t, r, b, "ghost")[0].ID {
		t.Fatalf("esc_id = %q, want the new escalation's", w.EscID)
	}
}

func TestRunFailedResolveKeepsTheCarriedIDOnANotifyOnlyEscalation(t *testing.T) {
	b, r := dialRun(t)
	send(t, b, "master", "wake up")
	const carried = "1000-0"
	seedWake(t, b, "master", bus.WakeRecord{State: "deferred", EscID: carried})
	fix := breakQuota(t, r, b)
	cfg := fastConfig()
	cfg.EscalateAfter = 100 * time.Millisecond
	start(t, b, newFakeRT(alwaysReady), cfg)
	failedResolve(t, r, b, cfg, "master", carried)
	if n := len(notifies(t, r, b, "master")); n != 0 {
		t.Fatalf("notified although the carried escalation was not resolved: %d", n)
	}
	fix()
	waitFor(t, 3*time.Second, "the notice", func() bool { return len(notifies(t, r, b, "master")) == 1 })
	time.Sleep(200 * time.Millisecond)
	checkResolved(t, r, b, "master", carried)
	if w, _ := wakeOf(t, b, "master"); w.EscID != "" {
		t.Fatalf("esc_id = %q after a notify-only escalation, want none", w.EscID)
	}
}
