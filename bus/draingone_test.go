package bus

import (
	"context"
	"errors"
	"os"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/redis/go-redis/v9"
)

// stale-queue-drain §3, step 2: a gone agent's queue is acknowledged under
// the lease when nothing ties it, every id named; any tie keeps it whole.

const drainT = 50 * time.Millisecond // the tests' T: the seeded entries are older once seeded

// goneFixture is a gone agent's queue: one entry delivered and pending, one
// unread, both addressed to it and older than drainT; an escalation recorded
// in its wake record. reg: registered as pid 42 start 4200 (case a), else not
// registered (case b).
type goneFixture struct {
	b                 *Bus
	agent             string
	pending, unread   string
	high              string
	esc               string
	was               *RetiredAs
	cmdLen            int64
	pendingN          int64
	lastDeliveredSeen string
}

func newGone(t *testing.T, reg bool) *goneFixture {
	t.Helper()
	b := dialTest(t)
	ctx := context.Background()
	p := b.Project()
	f := &goneFixture{b: b, agent: "sec"}
	if ok, err := b.AcquireDispatch(ctx, "tok", 30*time.Second); err != nil || !ok {
		t.Fatalf("AcquireDispatch = %v, %v", ok, err)
	}
	cmd := StreamKey(p, "cmd")
	t.Cleanup(func() {
		c := context.Background()
		b.r.Del(c, DispatchKey(p), WakeKey(p, f.agent), QuotaKey(p), AsksKey(p), GateKey(p, f.agent),
			GateKey(p, "other"), SwapKey(p, f.agent), MissionsKey(p, "chg"))
	})
	if reg {
		if _, err := b.Status(ctx, f.agent, "idle", "x", AgentIdent{Pane: "p-sec", PID: 42, PIDStart: 4200}); err != nil {
			t.Fatal(err)
		}
		f.was = &RetiredAs{PID: 42, PIDStart: 4200}
	}
	if err := b.r.XGroupCreateMkStream(ctx, cmd, f.agent, "$").Err(); err != nil && !strings.HasPrefix(err.Error(), "BUSYGROUP") { // Status made it
		t.Fatal(err)
	}
	var err error
	if f.pending, err = b.Cmd(ctx, "master", f.agent, "directive", "", "review this"); err != nil {
		t.Fatal(err)
	}
	if err := b.r.XReadGroup(ctx, &redis.XReadGroupArgs{Group: f.agent, Consumer: f.agent, Streams: []string{cmd, ">"}, Count: 1}).Err(); err != nil {
		t.Fatal(err)
	}
	if f.unread, err = b.Cmd(ctx, "master", f.agent, "directive", "", "and this"); err != nil {
		t.Fatal(err)
	}
	f.high = f.unread
	f.esc, err = b.FencedEscalation(ctx, "tok", "dispatch", "master", f.agent, f.agent+": pane gone, escalating")
	if err != nil {
		t.Fatal(err)
	}
	if err := b.PutWake(ctx, f.agent, "tok", WakeRecord{State: "deferred", At: 1, Tries: 2, HighID: f.high, Escalated: "true",
		EscCause: "pane gone", EscID: f.esc, Reason: "pane gone, escalating", LastDelivered: f.pending, PendingTotal: 1}); err != nil {
		t.Fatal(err)
	}
	time.Sleep(2 * drainT)
	f.snapshot(t)
	return f
}

// snapshot remembers what a refused drain must leave unchanged.
func (f *goneFixture) snapshot(t *testing.T) {
	t.Helper()
	f.cmdLen, f.pendingN, f.lastDeliveredSeen = f.state(t)
}

func (f *goneFixture) state(t *testing.T) (int64, int64, string) {
	t.Helper()
	ctx := context.Background()
	cmd := StreamKey(f.b.Project(), "cmd")
	n, err := f.b.r.XLen(ctx, cmd).Result()
	if err != nil {
		t.Fatal(err)
	}
	pend, err := f.b.r.XPending(ctx, cmd, f.agent).Result()
	if err != nil {
		t.Fatal(err)
	}
	return n, pend.Count, groupLast(t, f.b, f.agent)
}

func groupLast(t *testing.T, b *Bus, group string) string {
	t.Helper()
	gs, err := b.r.XInfoGroups(context.Background(), StreamKey(b.Project(), "cmd")).Result()
	if err != nil {
		t.Fatal(err)
	}
	for _, g := range gs {
		if g.Name == group {
			return g.LastDeliveredID
		}
	}
	t.Fatalf("no group %s", group)
	return ""
}

func (f *goneFixture) drain(t *testing.T) DrainResult {
	t.Helper()
	res, err := f.b.DrainGoneQueue(context.Background(), "tok", GoneQueue{Agent: f.agent, HighID: f.high, Was: f.was,
		Why: "pane gone", EscalateTo: "master", After: drainT})
	if err != nil {
		t.Fatalf("DrainGoneQueue: %v", err)
	}
	return res
}

// kept: the drain refused with a tie naming want, and wrote nothing.
func (f *goneFixture) kept(t *testing.T, want string) {
	t.Helper()
	res := f.drain(t)
	if res.Drained || !strings.Contains(res.Tie, want) {
		t.Fatalf("drain = %+v, want kept by a tie naming %q", res, want)
	}
	n, pend, last := f.state(t)
	if n != f.cmdLen || pend != f.pendingN || last != f.lastDeliveredSeen {
		t.Fatalf("a kept queue was written: cmd %d→%d, pending %d→%d, last %s→%s", f.cmdLen, n, f.pendingN, pend, f.lastDeliveredSeen, last)
	}
	w, _, err := f.b.Wake(context.Background(), f.agent)
	if err != nil || w.EscID != f.esc || w.Escalated != "true" {
		t.Fatalf("a kept queue's wake record changed: %+v, %v", w, err)
	}
}

// newCmds is every cmd entry after id.
func newCmds(t *testing.T, b *Bus, after string) []redis.XMessage {
	t.Helper()
	ms, err := b.r.XRange(context.Background(), StreamKey(b.Project(), "cmd"), "("+after, "+").Result()
	if err != nil {
		t.Fatal(err)
	}
	return ms
}

func checkDrained(t *testing.T, f *goneFixture, res DrainResult, want []string, why string) {
	t.Helper()
	ctx := context.Background()
	if !res.Drained || res.Tie != "" {
		t.Fatalf("drain = %+v, want drained", res)
	}
	if !slices.Equal(res.Acked, want) {
		t.Fatalf("acked %v, want exactly %v", res.Acked, want)
	}
	cmd := StreamKey(f.b.Project(), "cmd")
	for _, id := range want { // acknowledged, never deleted
		if ms, err := f.b.r.XRange(ctx, cmd, id, id).Result(); err != nil || len(ms) != 1 {
			t.Fatalf("entry %s gone from the stream: %v %v", id, ms, err)
		}
	}
	if pend, _ := f.b.r.XPending(ctx, cmd, f.agent).Result(); pend.Count != 0 {
		t.Fatalf("pending after the drain: %d", pend.Count)
	}
	if last := groupLast(t, f.b, f.agent); last != f.high {
		t.Fatalf("cursor %s, want the high id %s", last, f.high)
	}
	w, _, err := f.b.Wake(ctx, f.agent)
	if err != nil || w.State != "clear" || w.Escalated != "" || w.EscID != "" || w.Tries != 0 || w.HighID != "" || w.At != 1 {
		t.Fatalf("wake record not cleared (at kept): %+v, %v", w, err)
	}
	// Exactly two new entries: the escalation's resolved and the notice.
	got := newCmds(t, f.b, f.high)
	var others []redis.XMessage
	for _, m := range got {
		if m.ID != f.esc {
			others = append(others, m)
		}
	}
	if len(others) != 2 {
		t.Fatalf("new cmds %d %+v, want resolved + notice", len(others), others)
	}
	r, n := others[0].Values, others[1].Values
	if r["type"] != CmdResolved || r["ref"] != f.esc || r["target"] != "master" || r["agent"] != f.agent || r["from"] != "dispatch" || r["wake"] != "no" {
		t.Fatalf("resolved = %+v", r)
	}
	text, _ := n["command"].(string)
	if n["type"] != "directive" || n["target"] != "master" || n["from"] != "dispatch" || n["wake"] != "no" ||
		!strings.Contains(text, "drained "+strconv.Itoa(len(want))+" message(s) for "+f.agent+", gone ("+why+"), nothing tied: "+strings.Join(want, " ")) {
		t.Fatalf("notice = %+v", n)
	}
	if !res.Resolved || res.EscID != f.esc {
		t.Fatalf("result resolved %v esc %q, want %s", res.Resolved, res.EscID, f.esc)
	}
	// Once: a second drain finds nothing to drain and writes nothing more.
	before := len(newCmds(t, f.b, f.high))
	res2 := f.drain(t)
	if res2.Drained || len(newCmds(t, f.b, f.high)) != before {
		t.Fatalf("second drain = %+v and wrote %d entries", res2, len(newCmds(t, f.b, f.high))-before)
	}
}

// (a) registered, pane gone: the pending and the unread acknowledged, both named.
func TestDrainGoneQueueRegistered(t *testing.T) {
	f := newGone(t, true)
	checkDrained(t, f, f.drain(t), []string{f.pending, f.unread}, "pane gone")
}

// (a) on macOS ProcStart is µs since the epoch, 16 digits: the script's
// re-check compares it exactly (cjson decodes a double, tostring prints
// 14 digits), so the same start drains and one differing in the last
// digit keeps the queue.
func TestDrainGoneQueueRegisteredSixteenDigitStart(t *testing.T) {
	const start = 1797156424930123
	reg := func(t *testing.T) *goneFixture {
		f := newGone(t, true)
		if _, err := f.b.Status(context.Background(), f.agent, "idle", "x", AgentIdent{Pane: "p-sec", PID: 42, PIDStart: start}); err != nil {
			t.Fatal(err)
		}
		f.snapshot(t)
		return f
	}
	t.Run("same start drains", func(t *testing.T) {
		f := reg(t)
		f.was = &RetiredAs{PID: 42, PIDStart: start}
		checkDrained(t, f, f.drain(t), []string{f.pending, f.unread}, "pane gone")
	})
	t.Run("another start ties", func(t *testing.T) {
		f := reg(t)
		f.was = &RetiredAs{PID: 42, PIDStart: start + 1}
		f.kept(t, "another process")
	})
}

// (b) not registered: the same drain.
func TestDrainGoneQueueNotRegistered(t *testing.T) {
	f := newGone(t, false)
	res, err := f.b.DrainGoneQueue(context.Background(), "tok", GoneQueue{Agent: f.agent, HighID: f.high,
		Why: "not registered", EscalateTo: "master", After: drainT})
	if err != nil {
		t.Fatal(err)
	}
	checkDrained(t, f, res, []string{f.pending, f.unread}, "not registered")
}

// A pending entry for another target is acknowledged with the rest (the
// group is the agent's own: forget counts any pending), and named.
func TestDrainGoneQueueAcksAnotherTargetsPending(t *testing.T) {
	f := newGone(t, true)
	ctx := context.Background()
	cmd := StreamKey(f.b.Project(), "cmd")
	// Re-seed: the agent's group delivered another target's entry too.
	f.b.r.XGroupSetID(ctx, cmd, f.agent, f.pending)
	other, err := f.b.Cmd(ctx, "master", "coder", "directive", "", "not for sec")
	if err != nil {
		t.Fatal(err)
	}
	// deliver the unread (sec's) and the other one: both pending now
	if err := f.b.r.XReadGroup(ctx, &redis.XReadGroupArgs{Group: f.agent, Consumer: f.agent, Streams: []string{cmd, ">"}, Count: 10}).Err(); err != nil {
		t.Fatal(err)
	}
	f.high = f.unread // the pass judged up to sec's newest: other, above it, is another target's
	time.Sleep(2 * drainT)
	res := f.drain(t)
	if !res.Drained {
		t.Fatalf("drain = %+v", res)
	}
	// other is above the high id: not acked, still pending; the two below are.
	if slices.Contains(res.Acked, other) || !slices.Equal(res.Acked, []string{f.pending, f.unread}) {
		t.Fatalf("acked %v, want %s %s only", res.Acked, f.pending, f.unread)
	}
	pend, _ := f.b.r.XPendingExt(ctx, &redis.XPendingExtArgs{Stream: cmd, Group: f.agent, Start: "-", End: "+", Count: 10}).Result()
	// the escalation (to master) was delivered with them, above the high id too
	if len(pend) != 2 || pend[0].ID != f.esc || pend[1].ID != other {
		t.Fatalf("pending after: %+v, want only %s %s", pend, f.esc, other)
	}
}

// Another target's entry below the high id, delivered and pending, is acked.
func TestDrainGoneQueueAcksOtherTargetBelowHigh(t *testing.T) {
	f := newGone(t, true)
	ctx := context.Background()
	cmd := StreamKey(f.b.Project(), "cmd")
	f.b.r.XGroupSetID(ctx, cmd, f.agent, f.pending)
	other, err := f.b.Cmd(ctx, "master", "coder", "directive", "", "not for sec")
	if err != nil {
		t.Fatal(err)
	}
	mine, err := f.b.Cmd(ctx, "master", f.agent, "directive", "", "for sec, newest")
	if err != nil {
		t.Fatal(err)
	}
	if err := f.b.r.XReadGroup(ctx, &redis.XReadGroupArgs{Group: f.agent, Consumer: f.agent, Streams: []string{cmd, ">"}, Count: 10}).Err(); err != nil {
		t.Fatal(err)
	}
	f.high = mine
	time.Sleep(2 * drainT)
	res := f.drain(t)
	// the escalation (to master) was delivered too: another target's, below the high id, acked
	if !res.Drained || !slices.Equal(res.Acked, []string{f.pending, f.unread, f.esc, other, mine}) {
		t.Fatalf("drain = %+v, want acked %s %s %s %s %s", res, f.pending, f.unread, f.esc, other, mine)
	}
}

// Forward only: a group whose last-delivered id is above the high id keeps it.
func TestDrainGoneQueueCursorForwardOnly(t *testing.T) {
	f := newGone(t, true)
	ctx := context.Background()
	cmd := StreamKey(f.b.Project(), "cmd")
	above, err := f.b.Cmd(ctx, "master", "coder", "directive", "", "another target's, above the high id")
	if err != nil {
		t.Fatal(err)
	}
	f.b.r.XGroupSetID(ctx, cmd, f.agent, above)
	time.Sleep(2 * drainT)
	res := f.drain(t)
	if !res.Drained {
		t.Fatalf("drain = %+v", res)
	}
	if last := groupLast(t, f.b, f.agent); last != above {
		t.Fatalf("cursor moved back to %s, want %s kept", last, above)
	}
}

// Each tie keeps the whole queue and writes nothing (§3.2).

func TestDrainGoneQueueTieHuman(t *testing.T) {
	f := newGone(t, true)
	ctx := context.Background()
	cmd := StreamKey(f.b.Project(), "cmd")
	f.b.r.XGroupSetID(ctx, cmd, f.agent, f.pending)
	id, err := f.b.r.XAdd(ctx, &redis.XAddArgs{Stream: cmd, Values: []any{"from", "charlie", "target", f.agent, "type", "directive",
		"command", "from the person", "human", "yes"}}).Result()
	if err != nil {
		t.Fatal(err)
	}
	f.high = id
	time.Sleep(2 * drainT)
	f.snapshot(t)
	f.kept(t, "the person")
}

func TestDrainGoneQueueTieOpenAsk(t *testing.T) {
	f := newGone(t, true)
	f.b.r.HSet(context.Background(), AsksKey(f.b.Project()), "open:"+f.agent, `{"q":"?"}`)
	f.kept(t, "an open ask")
}

func TestDrainGoneQueueTieBoardTask(t *testing.T) {
	f := newGone(t, true)
	f.b.r.HSet(context.Background(), BoardKey(f.b.Project()), "t1", `{"owner":"sec","state":"accepted"}`)
	f.kept(t, "board task t1")
}

// An unreadable board record is a tie (forget skips it: the drain is stricter).
func TestDrainGoneQueueTieUnreadableBoard(t *testing.T) {
	f := newGone(t, true)
	f.b.r.HSet(context.Background(), BoardKey(f.b.Project()), "t1", `{not json`)
	f.kept(t, "unreadable board record t1")
}

func TestDrainGoneQueueTieRequest(t *testing.T) {
	for name, req := range map[string]string{
		"target": `{"owner":"master","state":"accepted","request":{"id":"9-0","thread":"9-0","from":"master","target":"sec"}}`,
		"from":   `{"owner":"coder","state":"accepted","request":{"id":"9-0","thread":"9-0","from":"sec","target":"coder"}}`,
	} {
		t.Run(name, func(t *testing.T) {
			f := newGone(t, false)
			f.b.r.HSet(context.Background(), BoardKey(f.b.Project()), "r1", req)
			f.kept(t, "request r1")
		})
	}
	t.Run("thread", func(t *testing.T) {
		f := newGone(t, false)
		f.b.r.HSet(context.Background(), BoardKey(f.b.Project()), "r1",
			`{"owner":"coder","state":"accepted","request":{"id":"9-0","thread":"`+f.pending+`","from":"master","target":"coder"}}`)
		f.kept(t, "request r1")
	})
	t.Run("done is no tie", func(t *testing.T) {
		f := newGone(t, false)
		f.b.r.HSet(context.Background(), BoardKey(f.b.Project()), "r1",
			`{"owner":"master","state":"done","request":{"id":"9-0","thread":"9-0","from":"master","target":"sec"}}`)
		if res := f.drain(t); !res.Drained {
			t.Fatalf("a done request held the drain: %+v", res)
		}
	})
}

func TestDrainGoneQueueTieGateOn(t *testing.T) {
	f := newGone(t, true)
	f.b.r.HSet(context.Background(), GateKey(f.b.Project(), f.agent), "c1", "coder|review")
	f.kept(t, "a review gate holds it")
}

func TestDrainGoneQueueTieGateBy(t *testing.T) {
	f := newGone(t, true)
	f.b.r.HSet(context.Background(), GateKey(f.b.Project(), "other"), "c1", f.agent+"|review this")
	f.kept(t, "a gate it opened")
}

func TestDrainGoneQueueTieMission(t *testing.T) {
	for name, rec := range map[string]string{
		"held":        `{"id":"m1","state":"checking","current":{"agent":"sec"}}`,
		"undecodable": `{nope`,
	} {
		t.Run(name, func(t *testing.T) {
			f := newGone(t, true)
			f.b.r.HSet(context.Background(), MissionsKey(f.b.Project(), "chg"), "m1", rec)
			f.kept(t, "mission")
		})
	}
	for name, rec := range map[string]string{
		"another agent's": `{"id":"m1","state":"checking","current":{"agent":"coder"}}`,
		"closed":          `{"id":"m1","state":"done","current":{"agent":"sec"}}`,
	} {
		t.Run(name, func(t *testing.T) {
			f := newGone(t, true)
			f.b.r.HSet(context.Background(), MissionsKey(f.b.Project(), "chg"), "m1", rec)
			if res := f.drain(t); !res.Drained {
				t.Fatalf("%s mission held the drain: %+v", name, res)
			}
		})
	}
}

// Tie 7: an entry for the agent above the high id the pass judged.
func TestDrainGoneQueueTieNewerEntry(t *testing.T) {
	f := newGone(t, true)
	if _, err := f.b.Cmd(context.Background(), "master", f.agent, "directive", "", "landed meanwhile"); err != nil {
		t.Fatal(err)
	}
	f.snapshot(t)
	f.kept(t, "newer than the high id")
}

func TestDrainGoneQueueTieSwapIntent(t *testing.T) {
	f := newGone(t, false)
	f.b.r.Set(context.Background(), SwapKey(f.b.Project(), f.agent), `{"by":"master"}`, 0)
	f.kept(t, "swap or retire intent")
}

// Tie 9: a pending id whose body is gone.
func TestDrainGoneQueueTieMissingBody(t *testing.T) {
	f := newGone(t, true)
	f.b.r.XDel(context.Background(), StreamKey(f.b.Project(), "cmd"), f.pending)
	f.snapshot(t)
	f.kept(t, "body is gone")
}

// Tie 11: a waking entry younger than T, by Redis TIME.
func TestDrainGoneQueueTieYoung(t *testing.T) {
	f := newGone(t, true)
	res, err := f.b.DrainGoneQueue(context.Background(), "tok", GoneQueue{Agent: f.agent, HighID: f.high, Was: f.was,
		Why: "pane gone", EscalateTo: "master", After: time.Hour})
	if err != nil || res.Drained || !strings.Contains(res.Tie, "younger than") {
		t.Fatalf("drain = %+v, %v; want kept by a young entry", res, err)
	}
}

// The oldest older than T, the newest younger: kept.
func TestDrainGoneQueueTieNewestYoung(t *testing.T) {
	f := newGone(t, true)
	ctx := context.Background()
	id, err := f.b.Cmd(ctx, "master", f.agent, "directive", "", "fresh")
	if err != nil {
		t.Fatal(err)
	}
	f.high = id
	f.snapshot(t)
	res, err := f.b.DrainGoneQueue(ctx, "tok", GoneQueue{Agent: f.agent, HighID: f.high, Was: f.was,
		Why: "pane gone", EscalateTo: "master", After: 2 * time.Second})
	if err != nil || res.Drained || !strings.Contains(res.Tie, "younger than") {
		t.Fatalf("drain = %+v, %v", res, err)
	}
}

// The registration judged must still hold: another process (a), or one
// registered since (b), keeps the queue.
func TestDrainGoneQueueRegistrationChanged(t *testing.T) {
	t.Run("another process", func(t *testing.T) {
		f := newGone(t, true)
		f.was = &RetiredAs{PID: 43, PIDStart: 4300}
		f.kept(t, "another process")
	})
	t.Run("registered since", func(t *testing.T) {
		f := newGone(t, false)
		if _, err := f.b.Status(context.Background(), f.agent, "idle", "x", AgentIdent{Pane: "p", PID: 7, PIDStart: 70}); err != nil {
			t.Fatal(err)
		}
		f.snapshot(t)
		f.kept(t, "registered since")
	})
}

func TestDrainGoneQueueLostLease(t *testing.T) {
	f := newGone(t, true)
	_, err := f.b.DrainGoneQueue(context.Background(), "other-token", GoneQueue{Agent: f.agent, HighID: f.high, Was: f.was,
		Why: "pane gone", EscalateTo: "master", After: drainT})
	if !errors.Is(err, ErrNotHolder) {
		t.Fatalf("err = %v, want ErrNotHolder", err)
	}
	n, pend, last := f.state(t)
	if n != f.cmdLen || pend != f.pendingN || last != f.lastDeliveredSeen {
		t.Fatal("a lost lease wrote")
	}
}

func TestDrainGoneQueueRefusesBadInput(t *testing.T) {
	b := dialTest(t)
	for _, q := range []GoneQueue{
		{Agent: "Bad Name", HighID: "1-0", EscalateTo: "master", Why: "x", After: time.Second},
		{Agent: "sec", HighID: "", EscalateTo: "master", Why: "x", After: time.Second},
		{Agent: "sec", HighID: "1-0", EscalateTo: "", Why: "x", After: time.Second},
		{Agent: "sec", HighID: "1-0", EscalateTo: "master", Why: "x", After: 0},
	} {
		if _, err := b.DrainGoneQueue(context.Background(), "tok", q); err == nil {
			t.Errorf("DrainGoneQueue(%+v) accepted", q)
		}
	}
	if _, err := b.DrainGoneQueue(context.Background(), "", GoneQueue{Agent: "sec", HighID: "1-0", EscalateTo: "master", Why: "x", After: time.Second}); err == nil {
		t.Error("no token accepted")
	}
}

// The scans (gate and mission keys) run under the dispatcher's ACL user.
func TestDrainGoneQueueUnderDispatcherACL(t *testing.T) {
	f := newGone(t, true)
	ctx := context.Background()
	p := f.b.Project()
	f.b.r.HSet(ctx, GateKey(p, "other"), "c1", "coder|review") // something to scan, no tie
	f.b.r.HSet(ctx, MissionsKey(p, "chg"), "m1", `{"id":"m1","state":"done","current":{"agent":"sec"}}`)
	name := "drain-dispatcher-" + p
	args := []any{"ACL", "SETUSER", name, "reset", "on", "nopass"}
	for _, r := range ACLRules(ACLDispatcher) {
		args = append(args, r)
	}
	if err := f.b.r.Do(ctx, args...).Err(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { f.b.r.Do(context.Background(), "ACL", "DELUSER", name) })
	opt, err := redis.ParseURL(os.Getenv("AGENTBUS_TEST_REDIS_URL"))
	if err != nil {
		t.Fatal(err)
	}
	opt.Username, opt.Password = name, "x"
	c := redis.NewClient(opt)
	t.Cleanup(func() { c.Close() })
	d, err := Open(OnRedis(c), p)
	if err != nil {
		t.Fatal(err)
	}
	res, err := d.DrainGoneQueue(ctx, "tok", GoneQueue{Agent: f.agent, HighID: f.high, Was: f.was, Why: "pane gone", EscalateTo: "master", After: drainT})
	if err != nil {
		t.Fatalf("as the dispatcher's user: %v", err)
	}
	if !res.Drained || res.Scanned < 2 {
		t.Fatalf("drain = %+v, want drained with the gate and mission keys scanned", res)
	}
}
