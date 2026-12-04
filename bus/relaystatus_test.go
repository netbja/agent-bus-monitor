package bus

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
)

// reviewer-acl-user §3 (PR 2b): status, the turn hooks' flip and the
// session proof, relayed to the owner's own snapshot. A pid and its start
// count as verified only when /proc on the dispatcher's host (same boot id)
// shows that process; one another agent's snapshot holds is refused.

// fakeHost: the processes alive on the host, and which owner's terminal
// (its pane) each runs in.
type fakeHost struct {
	boot   string
	starts map[int]uint64
	terms  map[string]map[int]string // owner → pid → pane
}

func (h fakeHost) BootID() string { return h.boot }
func (h fakeHost) OwnerTerm(_ context.Context, owner string, pid int, start uint64) (string, string) {
	if s, ok := h.starts[pid]; !ok || s != start {
		return "", "no such process"
	}
	if pane := h.terms[owner][pid]; pane != "" {
		return pane, ""
	}
	return "", "not in " + owner + "'s terminal"
}

// 4242 runs in the owner's terminal; 5000 is alive, in master's.
var relayHost = fakeHost{boot: "boot-1", starts: map[int]uint64{4242: 99, 5000: 7},
	terms: map[string]map[int]string{relayOwner: {4242: "t-own"}, "master": {5000: "t-master"}}}

func relayOn(t *testing.T, b *Bus, verb string, args map[string]string, extra ...string) RelayResult {
	t.Helper()
	ctx := context.Background()
	id := outbox(t, b, relayOwner, verb, args, extra...)
	es, _, err := b.OutboxAfter(ctx, relayOwner, "0-0", 1000)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range es {
		if e.ID == id {
			res, err := b.Relay(ctx, "tok", e, relayHost)
			if err != nil {
				t.Fatal(err)
			}
			return res
		}
	}
	t.Fatalf("entry %s not read", id)
	return RelayResult{}
}

func snapshotOf(t *testing.T, b *Bus, agent string) *AgentSnapshot {
	t.Helper()
	raw, err := b.r.HGet(context.Background(), AgentsKey(b.project), agent).Result()
	if err != nil {
		return nil
	}
	var s AgentSnapshot
	if err := json.Unmarshal([]byte(raw), &s); err != nil {
		t.Fatal(err)
	}
	return &s
}

func statusArgs(state, msg, pid, start, boot string) map[string]string {
	return map[string]string{"state": state, "message": msg, "pid": pid, "pid_start": start, "boot_id": boot, "client": "codex", "pane": "t1"}
}

func TestRelayStatus(t *testing.T) {
	b, _ := relayWorld(t)
	ctx := context.Background()
	b.r.HSet(ctx, HandoffKey(b.project), relayOwner, `{"report":"1-1"}`)
	// Verified: the identity counts; the hand-off voided (not idle); a
	// payload's agent is ignored.
	res := relayOn(t, b, "status", statusArgs("working", "reviewing s1", "4242", "99", "boot-1"), "agent", "master")
	if res.State != RelayApplied || strings.Contains(res.Text, "not verified") {
		t.Fatalf("verified: %+v", res)
	}
	s := snapshotOf(t, b, relayOwner)
	if s == nil || s.State != "working" || s.Message != "reviewing s1" || s.PID != 4242 || s.PIDStart != 99 || s.BootID != "boot-1" || s.Client != "codex" || s.Pane != "t-own" {
		t.Fatalf("snapshot %+v", s)
	}
	if snapshotOf(t, b, "master") != nil {
		t.Error("master's snapshot written")
	}
	if n, _ := b.r.HExists(ctx, HandoffKey(b.project), relayOwner).Result(); n {
		t.Error("the hand-off stands")
	}
	sts, _, _ := b.Recent(ctx, []string{"status"}, 10)
	if len(sts) != 1 || sts[0].Agent != relayOwner || sts[0].State != "working" {
		t.Errorf("status stream %+v", sts)
	}
	// Unverified (another boot, a wrong start, no process, a live process
	// outside the owner's terminal, security r1): applied without the
	// identity; the verified one, and its pane, stay.
	for _, a := range []map[string]string{
		statusArgs("idle", "x", "5000", "7", "boot-2"),
		statusArgs("idle", "y", "5000", "8", "boot-1"),
		statusArgs("idle", "z", "6000", "1", "boot-1"),
		statusArgs("idle", "w", "5000", "7", "boot-1"),
	} {
		res := relayOn(t, b, "status", a)
		if res.State != RelayApplied || !strings.Contains(res.Text, "not verified") {
			t.Errorf("%v: %+v", a, res)
		}
		if s := snapshotOf(t, b, relayOwner); s.PID != 4242 || s.State != "idle" || s.Pane != "t-own" {
			t.Errorf("%v: snapshot %+v", a, s)
		}
	}
	// idle keeps a hand-off.
	b.r.HSet(ctx, HandoffKey(b.project), relayOwner, `{"report":"1-1"}`)
	relayOn(t, b, "status", statusArgs("idle", "done", "", "", ""))
	if n, _ := b.r.HExists(ctx, HandoffKey(b.project), relayOwner).Result(); !n {
		t.Error("idle voided the hand-off")
	}
	// Refusals: a state, a message too long, another agent's process.
	putSnap(t, b, "master", AgentSnapshot{State: "working", PID: 5000, PIDStart: 7, BootID: "boot-1"})
	before := snapshotOf(t, b, relayOwner)
	for _, a := range []map[string]string{
		statusArgs("sleeping", "x", "", "", ""),
		statusArgs("working", strings.Repeat("x", CmdMaxRunes+1), "", "", ""),
		statusArgs("working", "x", "5000", "7", "boot-1"),
		statusArgs("working", "x", "-3", "7", "boot-1"),
	} {
		if res := relayOn(t, b, "status", a); res.State != RelayRefused {
			t.Errorf("%v: %+v", a["state"]+"/"+a["pid"], res)
		}
	}
	if s := snapshotOf(t, b, "master"); s.PID != 5000 || s.State != "working" {
		t.Errorf("master's snapshot changed: %+v", s)
	}
	if after := snapshotOf(t, b, relayOwner); *after != *before {
		t.Errorf("a refused status changed the owner's snapshot: %+v", after)
	}
}

func putSnap(t *testing.T, b *Bus, agent string, s AgentSnapshot) {
	t.Helper()
	raw, _ := json.Marshal(s)
	if err := b.r.HSet(context.Background(), AgentsKey(b.project), agent, raw).Err(); err != nil {
		t.Fatal(err)
	}
}

// The turn flip: only the stored verified process, only between idle and
// working; the session proof: only that process, a newer stamp.
func TestRelayTurnAndProveSession(t *testing.T) {
	b, _ := relayWorld(t)
	relayOn(t, b, "status", statusArgs("idle", "ready", "4242", "99", "boot-1"))
	turn := func(state, pid string) RelayResult {
		return relayOn(t, b, "turn", map[string]string{"state": state, "pid": pid, "pid_start": "99"})
	}
	if res := turn("working", "4242"); res.State != RelayApplied {
		t.Fatalf("flip: %+v", res)
	}
	if s := snapshotOf(t, b, relayOwner); s.State != "working" || s.Auto != AutoTurn || s.Message != "ready" {
		t.Errorf("flipped %+v", s)
	}
	if res := turn("idle", "5000"); res.State != RelayRefused {
		t.Errorf("another pid: %+v", res)
	}
	if res := turn("working", "4242"); res.State != RelayRefused {
		t.Errorf("no flip: %+v", res)
	}
	relayOn(t, b, "status", statusArgs("blocked", "gate", "", "", ""))
	if res := turn("idle", "4242"); res.State != RelayRefused || snapshotOf(t, b, relayOwner).State != "blocked" {
		t.Errorf("a declared state flipped: %+v", res)
	}
	prove := func(pid, session, at string) RelayResult {
		return relayOn(t, b, "prove-session", map[string]string{"pid": pid, "pid_start": "99", "session": session, "at": at})
	}
	sess := "0199d2b4-1c2e-7a00-9a1b-0123456789ab"
	if res := prove("4242", sess, "100"); res.State != RelayApplied {
		t.Fatalf("prove: %+v", res)
	}
	if s := snapshotOf(t, b, relayOwner); s.IdentSession != sess || s.IdentSessionAt != 100 {
		t.Errorf("proved %+v", s)
	}
	for _, c := range [][3]string{{"5000", sess, "200"}, {"4242", sess, "100"}, {"4242", "not a session", "300"}} {
		if res := prove(c[0], c[1], c[2]); res.State != RelayRefused {
			t.Errorf("%v: %+v", c, res)
		}
	}
}

// The snapshot moved between the plan and the script: refused, nothing
// written over the newer entry.
func TestRelaySnapshotMovedMeanwhile(t *testing.T) {
	b, _ := relayWorld(t)
	ctx := context.Background()
	relayOn(t, b, "status", statusArgs("idle", "ready", "4242", "99", "boot-1"))
	id := outbox(t, b, relayOwner, "turn", map[string]string{"state": "working", "pid": "4242", "pid_start": "99"})
	es, _, _ := b.OutboxAfter(ctx, relayOwner, "0-0", 100)
	e := es[len(es)-1]
	if e.ID != id {
		t.Fatal("entry")
	}
	plan, err := b.relayPlan(ctx, e, relayHost)
	if err != nil || plan.Refuse != "" {
		t.Fatalf("plan %+v %v", plan, err)
	}
	putSnap(t, b, relayOwner, AgentSnapshot{State: "blocked", Message: "declared meanwhile", PID: 4242, PIDStart: 99})
	res, err := b.applyRelay(ctx, "tok", e, plan)
	if err != nil || res.State != RelayRefused {
		t.Fatalf("%+v %v", res, err)
	}
	if s := snapshotOf(t, b, relayOwner); s.State != "blocked" {
		t.Errorf("overwritten: %+v", s)
	}
}

// security r1: a reviewer claiming a live process that is not its own
// (an ancestor of everything, another agent's) gets no identity, and no
// pane from its payload, on a first status.
func TestRelayStatusAdoptsNoProcess(t *testing.T) {
	b, _ := relayWorld(t)
	res := relayOn(t, b, "status", statusArgs("working", "x", "5000", "7", "boot-1"))
	if res.State != RelayApplied || !strings.Contains(res.Text, "not verified as "+relayOwner+"'s own") {
		t.Fatalf("%+v", res)
	}
	if s := snapshotOf(t, b, relayOwner); s.PID != 0 || s.PIDStart != 0 || s.BootID != "" || s.Pane != "" {
		t.Errorf("adopted: %+v", s)
	}
	// The owner's own pid and start, but another boot's: not this process.
	relayOn(t, b, "status", statusArgs("working", "x", "4242", "99", "boot-2"))
	if s := snapshotOf(t, b, relayOwner); s.PID != 0 || s.Pane != "" {
		t.Errorf("another boot's process adopted: %+v", s)
	}
	// No process named: no pane either.
	relayOn(t, b, "status", statusArgs("idle", "y", "", "", ""))
	if s := snapshotOf(t, b, relayOwner); s.Pane != "" {
		t.Errorf("payload pane taken: %+v", s)
	}
}
