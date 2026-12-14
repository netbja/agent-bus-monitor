package bus

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
)

// auto-pop step 2 (spec docs/superpowers/specs/2026-12-08-auto-pop-design.md §3, §4, §6): what the
// dispatcher's rule reads and writes on the bus: each owed entry's type (an
// approve verdict told from a reject, never the text), a decline it makes
// before the begin (a quota or login hold), and the reset of the failure
// stop by a verified registration.

func TestObligationOwedEntries(t *testing.T) {
	b := dialTest(t)
	ctx := context.Background()
	_ = b.EnsureGroup(ctx, "docs", DefaultHorizon)
	d, _ := b.Cmd(ctx, "master", "docs", CmdDirective, "", "write the notes --profile codex-x")
	deliverOne(t, b, "docs") // pending, its body read through XPENDING
	a, _ := b.Cmd(ctx, "foureyes", "docs", CmdVerdict, "r1", "approve: fine")
	r, _ := b.Cmd(ctx, "foureyes", "docs", CmdVerdict, "r2", "reject: no")
	b.CmdNoWake(ctx, "dispatch", "docs", CmdDirective, "", "quiet")
	b.Cmd(ctx, "master", "other", CmdDirective, "", "not docs'")
	o, err := b.Obligation(ctx, "docs", DefaultHorizon)
	if err != nil {
		t.Fatal(err)
	}
	want := []OwedEntry{{ID: d, Type: CmdDirective, From: "master"}, {ID: a, Type: CmdVerdict, From: "foureyes", Decision: "approve"},
		{ID: r, Type: CmdVerdict, From: "foureyes", Decision: "reject"}}
	if len(o.Owed) != len(want) {
		t.Fatalf("Owed = %+v, want %+v", o.Owed, want)
	}
	for i := range want {
		if o.Owed[i] != want[i] {
			t.Errorf("Owed[%d] = %+v, want %+v", i, o.Owed[i], want[i])
		}
	}
}

func TestObligationOwedTrimmedBodyHasNoType(t *testing.T) {
	b := dialTest(t)
	ctx := context.Background()
	_ = b.EnsureGroup(ctx, "docs", DefaultHorizon)
	id, _ := b.Cmd(ctx, "master", "docs", CmdDirective, "", "x")
	deliverOne(t, b, "docs")
	b.r.XTrimMaxLen(ctx, StreamKey(b.project, "cmd"), 0)
	o, err := b.Obligation(ctx, "docs", DefaultHorizon)
	if err != nil {
		t.Fatal(err)
	}
	if len(o.Owed) != 1 || o.Owed[0] != (OwedEntry{ID: id}) {
		t.Fatalf("Owed = %+v, want the trimmed entry with no type", o.Owed)
	}
}

func TestAutoPopDecline(t *testing.T) {
	b := dialTest(t)
	ctx := context.Background()
	tok := apLease(t, b)
	if err := b.AutoPopDecline(ctx, "stale", "architect", "quota hold: anthropic", "1796000000000-0", 2); !errors.Is(err, ErrNotHolder) {
		t.Fatalf("stale lease: %v", err)
	}
	if b.r.Exists(ctx, AutoPopKey(b.project)).Val() != 0 {
		t.Fatal("a stale lease wrote the record")
	}
	if err := b.AutoPopDecline(ctx, tok, "architect", "quota hold: anthropic", "1796000000000-0", 2); err != nil {
		t.Fatal(err)
	}
	st, err := b.AutoPop(ctx, "architect")
	if err != nil || st.Record.State != AutoPopDeclined || st.Record.Reason != "quota hold: anthropic" ||
		st.Record.Trigger != "1796000000000-0" || st.Record.Waiting != 2 || st.Record.At == 0 || len(st.Starts) != 0 {
		t.Fatalf("record %+v %v", st, err)
	}
	if err := b.AutoPopDecline(ctx, tok, "Bad Role", "x", "1796000000000-0", 1); err == nil {
		t.Fatal("an invalid role was accepted")
	}
	if err := b.AutoPopDecline(ctx, tok, "architect", "x", "not an id", 1); err == nil {
		t.Fatal("an invalid trigger was accepted")
	}
}

func TestAutoPopRegistered(t *testing.T) {
	b := dialTest(t)
	ctx := context.Background()
	tok := apLease(t, b)
	b.r.HSet(ctx, AutoPopKey(b.project), "fails:architect", "2")
	if err := b.AutoPopRegistered(ctx, "stale", "architect"); !errors.Is(err, ErrNotHolder) {
		t.Fatalf("stale lease: %v", err)
	}
	if st, _ := b.AutoPop(ctx, "architect"); st.Fails != 2 {
		t.Fatalf("a stale lease reset the streak: %+v", st)
	}
	if err := b.AutoPopRegistered(ctx, tok, "architect"); err != nil {
		t.Fatal(err)
	}
	if st, _ := b.AutoPop(ctx, "architect"); st.Fails != 0 {
		t.Fatalf("streak kept: %+v", st)
	}
	// The begin starts it again.
	if err := b.BeginAutoPop(ctx, tok, "n", apBegin("architect")); err != nil && strings.Contains(err.Error(), "twice") {
		t.Fatalf("still stopped: %v", err)
	}
}

// reviewer-codex r4: the live count holds across a lease handoff. A begun
// start is pending in {p}:autopop (the dispatcher's, fenced) until its end,
// counted with the holder's live roles (each role once) by any dispatcher's
// next begin; a pending start older than the swap intent's TTL is abandoned
// and counts no more.
func TestBeginAutoPopCountsPendingStarts(t *testing.T) {
	b := dialTest(t)
	ctx := context.Background()
	tok := apLease(t, b)
	one := func(role string, live ...string) AutoPopBegin {
		a := apBegin(role)
		a.Live, a.LiveMax = live, 1
		return a
	}
	if err := b.BeginAutoPop(ctx, tok, "n1", one("architect")); err != nil {
		t.Fatal(err)
	}
	// Another dispatcher (the lease handed over): architect's terminal not listed yet.
	b.r.Set(ctx, DispatchKey(b.project), "other", 0)
	if err := b.BeginAutoPop(ctx, "other", "n2", one("docs")); !errors.Is(err, ErrAutoPopDeclined) || !strings.Contains(err.Error(), "1 pops live, the limit is 1") {
		t.Fatalf("a pending start not counted: %v", err)
	}
	// Listed now and still pending: counted once.
	a := one("docs", "architect")
	a.LiveMax = 2
	if err := b.BeginAutoPop(ctx, "other", "n2", a); err != nil {
		t.Fatalf("architect counted twice: %v", err)
	}
	b.r.Set(ctx, DispatchKey(b.project), tok, 0)
	if err := b.EndAutoPop(ctx, tok, "architect", "n1", false, "no proof"); err != nil {
		t.Fatal(err)
	}
	if b.r.HExists(ctx, AutoPopKey(b.project), "pend:architect").Val() {
		t.Fatal("the end left architect pending")
	}
	if err := b.EndAutoPop(ctx, tok, "docs", "n2", true, ""); err != nil {
		t.Fatal(err)
	}
	// An abandoned start (its dispatcher died before the end) counts no more past the TTL.
	b.r.HSet(ctx, AutoPopKey(b.project), "pend:ui-grok", time.Now().Add(-SwapTTL-time.Second).UnixMilli())
	if err := b.BeginAutoPop(ctx, tok, "n3", one("security")); err != nil {
		t.Fatalf("an abandoned start counted: %v", err)
	}
	twice := one("ui-kimi", "docs", "docs") // a role listed twice is one role
	twice.LiveMax = 3 // docs, and security still pending
	if err := b.BeginAutoPop(ctx, tok, "n5", twice); err != nil {
		t.Fatalf("a role counted twice: %v", err)
	}
	if err := b.BeginAutoPop(ctx, tok, "n4", AutoPopBegin{Role: "infra", Profile: "claude-opus", AutoPop: "any", LiveMax: 3,
		Live: []string{"Bad Name"}, TriggerID: "1796000000000-0", TriggerType: "directive"}); err == nil || errors.Is(err, ErrAutoPopDeclined) {
		t.Fatalf("an invalid live role was accepted: %v", err)
	}
}
