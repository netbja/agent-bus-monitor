package bus

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"testing"
	"time"
)

// handoff-clear spec D1: ReviewsOfSince lists the gates on the agent and the
// gates it opened apart; only the first hold its clear.
func TestReviewsOfSinceSplitsGatingFromOpened(t *testing.T) {
	b := dialTest(t)
	ctx := context.Background()
	if err := b.OpenChallenge(ctx, "coder", "on-1", "foureyes|review coder's spec"); err != nil { // gates coder
		t.Fatal(err)
	}
	for _, g := range []struct{ gated, ref string }{{"foureyes", "by-1"}, {"security", "by-2"}} { // coder opened them
		if err := b.OpenChallenge(ctx, g.gated, g.ref, "coder|review x at abc1234"); err != nil {
			t.Fatal(err)
		}
	}
	if err := b.OpenChallenge(ctx, "docs", "other", "master|review y"); err != nil { // not coder's
		t.Fatal(err)
	}
	r, err := b.ReviewsOfSince(ctx, "coder", DefaultHorizon)
	if err != nil {
		t.Fatal(err)
	}
	if len(r.Gating) != 1 || r.Gating[0] != (GateRef{Ref: "on-1", Gated: "coder", Challenger: "foureyes"}) {
		t.Fatalf("gating: %+v", r.Gating)
	}
	if len(r.Opened) != 2 || r.Opened[0] != (GateRef{Ref: "by-1", Gated: "foureyes", Challenger: "coder"}) ||
		r.Opened[1] != (GateRef{Ref: "by-2", Gated: "security", Challenger: "coder"}) {
		t.Fatalf("opened: %+v", r.Opened)
	}
	if all, _ := b.ReviewsOf(ctx, "coder"); len(all) != 3 { // ReviewsOf keeps both sides (its five callers)
		t.Fatalf("ReviewsOf: %v", all)
	}
}

// D3: a ref is printed only when it is a token.
func TestValidRef(t *testing.T) {
	for ref, want := range map[string]bool{
		"dnjp04kn4p96": true, "1797173515297-0": true, "a.b_c:d-e": true, strings.Repeat("a", 64): true,
		"": false, "bad ref": false, "x\ny": false, strings.Repeat("a", 65): false, "é": false, "a;b": false,
	} {
		if got := ValidRef(ref); got != want {
			t.Errorf("ValidRef(%q) = %v, want %v", ref, got, want)
		}
	}
}

// D3: a gate prints only when every part is a token.
func TestGateRefPrintable(t *testing.T) {
	ok := GateRef{Ref: "r1", Gated: "foureyes", Challenger: "coder"}
	if !ok.Printable() || ok.Line("coder") != "challenge r1 on foureyes" {
		t.Fatalf("%v %q", ok.Printable(), ok.Line("coder"))
	}
	if on := (GateRef{Ref: "r2", Gated: "coder", Challenger: "foureyes"}); on.Line("coder") != "challenge r2 from foureyes" {
		t.Fatalf("a gate on the agent: %q", on.Line("coder"))
	}
	for _, g := range []GateRef{{Ref: "bad ref", Gated: "foureyes", Challenger: "coder"}, {Ref: "r", Gated: "foureyes", Challenger: "Not A Name"}} {
		if g.Printable() {
			t.Errorf("printable: %+v", g)
		}
	}
}

// D6: the reservation re-checks the record's report as the declaration
// does: missing or trimmed, another agent's, or a record dated after Redis
// TIME, and nothing is reserved.
func TestFencedReserveClearChecksTheReport(t *testing.T) {
	ctx := context.Background()
	for _, c := range []struct {
		name string
		rec  func(b *Bus, own string) Handoff
	}{
		{"missing", func(b *Bus, own string) Handoff {
			return Handoff{Report: "1-0", Session: "session-0001", PID: 42, PIDStart: 7, At: 1}
		}},
		{"not a stream id", func(b *Bus, own string) Handoff {
			return Handoff{Report: "x", Session: "session-0001", PID: 42, PIDStart: 7, At: 1}
		}},
		{"past uint64", func(b *Bus, own string) Handoff { // the regex's 20 digits, which XRANGE refuses
			return Handoff{Report: "18446744073709551616-0", Session: "session-0001", PID: 42, PIDStart: 7, At: 1}
		}},
		{"another agent's", func(b *Bus, own string) Handoff {
			r, err := b.Report(ctx, "foureyes", ReportNote, "mine")
			if err != nil {
				t.Fatal(err)
			}
			return Handoff{Report: r, Session: "session-0001", PID: 42, PIDStart: 7, At: 1}
		}},
		{"dated after TIME", func(b *Bus, own string) Handoff {
			return Handoff{Report: own, Session: "session-0001", PID: 42, PIDStart: 7, At: time.Now().Add(time.Hour).UnixMilli()}
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			b := dialDispatch(t)
			if ok, err := b.AcquireDispatch(ctx, "tok", 15*time.Second); err != nil || !ok {
				t.Fatalf("AcquireDispatch = %v, %v", ok, err)
			}
			own, err := b.Report(ctx, "coder", ReportNote, "hand-off")
			if err != nil {
				t.Fatal(err)
			}
			h := c.rec(b, own)
			raw := `{"report":"` + h.Report + `","session":"session-0001","pid":42,"pid_start":7,"at":` + strconv.FormatInt(h.At, 10) + `}`
			if err := b.r.HSet(ctx, HandoffKey(b.project), "coder", raw).Err(); err != nil { // a record written directly, as an agent user can
				t.Fatal(err)
			}
			if _, ok, err := b.FencedReserveClear(ctx, "tok", "coder", h); ok || !errors.Is(err, ErrHandoffNotOwnReport) {
				t.Fatalf("reserved %v, err %v", ok, err)
			}
			if m, _ := b.QuotaMarks(ctx); m[ClearMark("coder")] != "" {
				t.Fatalf("a mark was set: %q", m[ClearMark("coder")])
			}
		})
	}
}
