package bus

import (
	"context"
	"errors"
	"strings"
	"testing"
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
