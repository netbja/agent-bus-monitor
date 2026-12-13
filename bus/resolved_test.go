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
