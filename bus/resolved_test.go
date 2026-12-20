package bus

import (
	"context"
	"errors"
	"testing"
	"time"
)

// FencedResolvedOnce (stale-queue-drain §2): one wake=no resolved cmd per
// escalation, ref = the escalation's id, field agent = the agent; a second
// call for the same escalation writes nothing, another escalation of the same
// agent writes again; a lost lease writes nothing; a swap of the target does
// not hold it (an informational entry, nothing for a swap to replay).
func TestFencedResolvedOnce(t *testing.T) {
	b := dialDispatch(t)
	ctx := context.Background()
	if ok, err := b.AcquireDispatch(ctx, "tok", 15*time.Second); err != nil || !ok {
		t.Fatalf("AcquireDispatch = %v, %v", ok, err)
	}
	if err := b.BeginSwap(ctx, "master", SwapIntent{ToProfile: "opus", By: "master"}); err != nil {
		t.Fatal(err)
	}
	const esc1, esc2 = "1797066677494-0", "1797070000000-0"
	if sent, err := b.FencedResolvedOnce(ctx, "tok", "dispatch", "master", "security", esc1, "security: escalation over"); err != nil || !sent {
		t.Fatalf("first = %v, %v; want sent", sent, err)
	}
	if sent, err := b.FencedResolvedOnce(ctx, "tok", "dispatch", "master", "security", esc1, "security: escalation over"); err != nil || sent {
		t.Fatalf("again = %v, %v; want not sent", sent, err)
	}
	if sent, err := b.FencedResolvedOnce(ctx, "tok", "dispatch", "master", "security", esc2, "security: escalation over"); err != nil || !sent {
		t.Fatalf("another escalation = %v, %v; want sent", sent, err)
	}
	if _, err := b.FencedResolvedOnce(ctx, "lost", "dispatch", "master", "security", "1797080000000-0", "x"); !errors.Is(err, ErrNotHolder) {
		t.Fatalf("lost lease err = %v, want ErrNotHolder", err)
	}
	for _, bad := range [][3]string{{"Master", "security", esc1}, {"master", "", esc1}, {"master", "security", ""}} {
		if _, err := b.FencedResolvedOnce(ctx, "tok", "dispatch", bad[0], bad[1], bad[2], "x"); err == nil {
			t.Errorf("FencedResolvedOnce(%q) accepted", bad)
		}
	}
	entries, err := b.r.XRange(ctx, StreamKey(b.project, "cmd"), "-", "+").Result()
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 2 {
		t.Fatalf("%d entries, want 2: %+v", len(entries), entries)
	}
	for i, want := range []string{esc1, esc2} {
		v := entries[i].Values
		if v["type"] != CmdResolved || v["ref"] != want || v["agent"] != "security" || v["target"] != "master" ||
			v["from"] != "dispatch" || v["wake"] != "no" {
			t.Errorf("entry %d = %+v", i, v)
		}
		if e := ParseEntry(StreamKey(b.project, "cmd"), entries[i].ID, toStrings(v)); e.Type != CmdResolved || e.Ref != want || e.Agent != "security" || !e.NoWake {
			t.Errorf("parsed %d = %+v", i, e)
		}
	}
}

func toStrings(v map[string]interface{}) map[string]string {
	out := make(map[string]string, len(v))
	for k, x := range v {
		out[k], _ = x.(string)
	}
	return out
}

// The wake record keeps the escalation's id (esc_id) across a write and a read.
func TestWakeRecordKeepsEscID(t *testing.T) {
	b := dialDispatch(t)
	ctx := context.Background()
	if ok, err := b.AcquireDispatch(ctx, "tok", 15*time.Second); err != nil || !ok {
		t.Fatalf("AcquireDispatch = %v, %v", ok, err)
	}
	rec := WakeRecord{State: "deferred", Escalated: "true", EscID: "1797066677494-0"}
	if err := b.PutWake(ctx, "security", "tok", rec); err != nil {
		t.Fatal(err)
	}
	got, ok, err := b.Wake(ctx, "security")
	if err != nil || !ok || got.EscID != rec.EscID || got.Escalated != "true" {
		t.Fatalf("Wake = %+v, %v, %v", got, ok, err)
	}
}

// ForgetIfClear returns the escalation id of the wake record it deletes
// (stale-queue-drain §2): the dispatcher's pop end resolves it; none when the
// record holds none, or when nothing is forgotten.
func TestForgetIfClearReturnsTheEscalationID(t *testing.T) {
	b := dialTest(t)
	ctx := context.Background()
	p := b.Project()
	for _, c := range []struct{ name, escID string }{{"escalated", "1797066677494-0"}, {"no escalation", ""}} {
		t.Run(c.name, func(t *testing.T) {
			own := retiredPop(t, b, "pop-e")
			b.r.HSet(ctx, WakeKey(p, "pop-e"), "escalated", "true", "esc_id", c.escID)
			t.Cleanup(func() { b.r.Del(context.Background(), WakeKey(p, "pop-e")) })
			res, err := b.ForgetIfClear(ctx, "pop-e", own, retiredAs(t, b, "pop-e"))
			if err != nil || !res.Forgot || res.EscID != c.escID || len(res.Held) != 0 {
				t.Fatalf("ForgetIfClear = %+v, %v; want forgot with esc %q", res, err, c.escID)
			}
			if n, _ := b.r.Exists(ctx, WakeKey(p, "pop-e")).Result(); n != 0 {
				t.Fatal("the wake record was kept")
			}
		})
	}
	t.Run("held", func(t *testing.T) {
		own := retiredPop(t, b, "pop-e")
		b.r.HSet(ctx, WakeKey(p, "pop-e"), "escalated", "true", "esc_id", "1797066677494-0")
		b.r.HSet(ctx, AsksKey(p), "open:pop-e", "1-0")
		t.Cleanup(func() { b.r.Del(context.Background(), WakeKey(p, "pop-e")) })
		res, err := b.ForgetIfClear(ctx, "pop-e", own, retiredAs(t, b, "pop-e"))
		if err != nil || res.Forgot || res.EscID != "" || len(res.Held) != 1 {
			t.Fatalf("ForgetIfClear = %+v, %v; want held, no esc", res, err)
		}
	})
}

// The dispatcher's fenced forget writes the resolved of the escalation its
// deleted wake record names, in the same script (reviewer-codex r1 finding 2:
// nothing is left for a later pass, whose snapshot is gone): exactly one
// entry, to the escalation target; none when that escalation is already
// resolved (its mark), none for master's unfenced retire, none without an id.
func TestForgetIfClearFencedResolves(t *testing.T) {
	b := dialTest(t)
	ctx := context.Background()
	p := b.Project()
	if ok, err := b.AcquireDispatch(ctx, "tok", 15*time.Second); err != nil || !ok {
		t.Fatalf("AcquireDispatch = %v, %v", ok, err)
	}
	t.Cleanup(func() { b.r.Del(context.Background(), QuotaKey(p), DispatchKey(p)) })
	resolvedCmds := func() []map[string]interface{} {
		t.Helper()
		msgs, err := b.r.XRange(ctx, StreamKey(p, "cmd"), "-", "+").Result()
		if err != nil {
			t.Fatal(err)
		}
		var out []map[string]interface{}
		for _, m := range msgs {
			if m.Values["type"] == CmdResolved {
				out = append(out, m.Values)
			}
		}
		return out
	}
	forget := func(fenced bool, escID string) ForgetResult {
		t.Helper()
		own := retiredPop(t, b, "pop-r")
		b.r.HSet(ctx, WakeKey(p, "pop-r"), "escalated", "true", "esc_id", escID)
		t.Cleanup(func() { b.r.Del(context.Background(), WakeKey(p, "pop-r")) })
		var res ForgetResult
		var err error
		if fenced {
			res, err = b.ForgetIfClearFenced(ctx, "tok", "pop-r", own, retiredAs(t, b, "pop-r"), "master")
		} else {
			res, err = b.ForgetIfClear(ctx, "pop-r", own, retiredAs(t, b, "pop-r"))
		}
		if err != nil || !res.Forgot || res.EscID != escID {
			t.Fatalf("forget = %+v, %v", res, err)
		}
		b.r.Del(ctx, SwapKey(p, "pop-r")) // the next retiredPop begins its own
		return res
	}

	if res := forget(false, "1797066677494-0"); res.Resolved || len(resolvedCmds()) != 0 {
		t.Fatalf("master's unfenced retire wrote a resolved: %+v %v", res, resolvedCmds())
	}
	if res := forget(true, ""); res.Resolved || len(resolvedCmds()) != 0 {
		t.Fatalf("a forget with no escalation wrote a resolved: %+v", res)
	}
	if res := forget(true, "1797066677494-0"); !res.Resolved {
		t.Fatalf("fenced forget of an escalated record: %+v", res)
	}
	got := resolvedCmds()
	if len(got) != 1 {
		t.Fatalf("%d resolved, want 1: %v", len(got), got)
	}
	v := got[0]
	if v["ref"] != "1797066677494-0" || v["target"] != "master" || v["agent"] != "pop-r" || v["from"] != "dispatch" || v["wake"] != "no" {
		t.Fatalf("resolved = %v", v)
	}
	if m, _ := b.QuotaMarks(ctx); m[ResolvedMark("pop-r")] != "1797066677494-0" {
		t.Fatalf("mark = %q", m[ResolvedMark("pop-r")])
	}
	// Resolved already (a clear sent it): the forget writes none again.
	if res := forget(true, "1797066677494-0"); res.Resolved || len(resolvedCmds()) != 1 {
		t.Fatalf("an escalation resolved already was resolved again: %+v %d", res, len(resolvedCmds()))
	}
	if _, err := b.ForgetIfClearFenced(ctx, "tok", "pop-r", "x", RetiredAs{}, "Not A Name"); err == nil {
		t.Fatal("an invalid escalation target was accepted")
	}
}

// reviewer-codex r2: resolved is not a type the generic writers take (Cmd,
// FencedCmd, FencedCmdOnce): only FencedResolvedOnce and the dispatcher's
// fenced forget write one. A raw XADD by an agent user stays possible (spec
// §4, the known limit: parity with a status that hides an escalation).
func TestResolvedIsNotAGenericCmdType(t *testing.T) {
	b := dialDispatch(t)
	ctx := context.Background()
	if ok, err := b.AcquireDispatch(ctx, "tok", 15*time.Second); err != nil || !ok {
		t.Fatalf("AcquireDispatch = %v, %v", ok, err)
	}
	if _, err := b.Cmd(ctx, "coder", "master", CmdResolved, "1797066677494-0", "resolved"); err == nil {
		t.Error("Cmd wrote a resolved")
	}
	if _, err := b.FencedCmd(ctx, "tok", "dispatch", "master", CmdResolved, "resolved"); err == nil {
		t.Error("FencedCmd wrote a resolved")
	}
	if _, err := b.FencedCmdOnce(ctx, "tok", "m", "1", "dispatch", "master", CmdResolved, "resolved", true); err == nil {
		t.Error("FencedCmdOnce wrote a resolved")
	}
	if n, _ := b.r.XLen(ctx, StreamKey(b.project, "cmd")).Result(); n != 0 {
		t.Fatalf("%d entries written", n)
	}
}
