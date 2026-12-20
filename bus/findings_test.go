package bus

import (
	"context"
	"reflect"
	"strings"
	"testing"

	"github.com/redis/go-redis/v9"
)

// code-intel-suggest §4.1 (reject-finding): every reject carries its
// findings, from a fixed list of kinds; the rule is in bus/, so every writer
// is held to it.

func TestParseFindings(t *testing.T) {
	got, err := ParseFindings("logic,missed-reference,logic")
	if err != nil || !reflect.DeepEqual(got, []string{"missed-reference", "logic"}) {
		t.Fatalf("ParseFindings = %q, %v; want the list's order, a duplicate once", got, err)
	}
	for _, in := range []string{"", "nope", "logic,", ",logic", "logic,,design", " "} {
		if got, err := ParseFindings(in); err == nil || !strings.Contains(err.Error(), FindingsUsage()) {
			t.Errorf("ParseFindings(%q) = %q, %v; want the usage with the list", in, got, err)
		}
	}
	want := "verdict reject needs --finding <kind>[,<kind>...]: missed-reference, compile/type, test-failure, logic, design, style, other"
	if FindingsUsage() != want {
		t.Errorf("usage %q", FindingsUsage())
	}
}

func TestVerdictValidateFindings(t *testing.T) {
	base := Verdict{Subject: "s1", Author: "coder", Reviewer: "foureyes"}
	for _, c := range []struct {
		name     string
		decision string
		findings []string
		msg      string
		why      string
	}{
		{"reject, none", "reject", nil, "", "needs --finding"},
		{"reject, unknown", "reject", []string{"typo"}, "", "needs --finding"},
		{"reject, empty kind", "reject", []string{""}, "", "needs --finding"},
		{"reject, one good one unknown", "reject", []string{"logic", "typo"}, "", "needs --finding"},
		{"approve with findings", "approve", []string{"logic"}, "", "--finding is for a reject only"},
		{"inconclusive with findings", Inconclusive, []string{"logic"}, "cause", "--finding is for a reject only"},
	} {
		v := base
		v.Decision, v.Findings, v.Message = c.decision, c.findings, c.msg
		if err := v.validate(); err == nil || !strings.Contains(err.Error(), c.why) {
			t.Errorf("%s: validate = %v, want %q", c.name, err, c.why)
		}
	}
	v := base
	v.Decision, v.Findings = "reject", []string{"style", "compile/type"}
	if err := v.validate(); err != nil {
		t.Errorf("a good reject: %v", err)
	}
	v.Decision, v.Findings = "approve", nil
	if err := v.validate(); err != nil {
		t.Errorf("an approve: %v", err)
	}
}

// Stored as a JSON array in the list's order; read back on every reader; an
// old entry with no field, or one that does not parse, reads as none.
func TestFindingsLedger(t *testing.T) {
	b := dialTest(t)
	ctx := context.Background()
	if _, err := b.AppendVerdict(ctx, Verdict{Subject: "s1", Author: "coder", Reviewer: "foureyes", Decision: "reject"}); err == nil {
		t.Fatal("a reject with no finding was written")
	}
	if n, _ := b.r.XLen(ctx, VerdictsKey(b.project)).Result(); n != 0 {
		t.Fatalf("the refused reject left %d entries", n)
	}
	if _, err := b.AppendVerdict(ctx, Verdict{Subject: "s1", Author: "coder", Reviewer: "foureyes", Decision: "reject",
		Findings: []string{"logic", "missed-reference", "logic"}}); err != nil {
		t.Fatal(err)
	}
	if _, err := b.AppendVerdict(ctx, Verdict{Subject: "s1", Author: "coder", Reviewer: "foureyes", Decision: "approve"}); err != nil {
		t.Fatal(err)
	}
	for _, raw := range []map[string]any{
		{"subject": "s1", "author": "coder", "reviewer": "foureyes", "decision": "reject"},
		{"subject": "s1", "author": "coder", "reviewer": "foureyes", "decision": "reject", "findings": "logic,design"},
	} {
		if err := b.r.XAdd(ctx, &redis.XAddArgs{Stream: VerdictsKey(b.project), Values: raw}).Err(); err != nil {
			t.Fatal(err)
		}
	}
	es, _ := b.r.XRange(ctx, VerdictsKey(b.project), "-", "+").Result()
	if len(es) != 4 {
		t.Fatalf("%d entries, want 4", len(es))
	}
	if got := es[0].Values["findings"]; got != `["missed-reference","logic"]` {
		t.Errorf("stored findings %q", got)
	}
	if _, ok := es[1].Values["findings"]; ok {
		t.Errorf("an approve stored findings: %v", es[1].Values)
	}
	want := [][]string{{"missed-reference", "logic"}, nil, nil, nil}
	all, err := b.Verdicts(ctx, "")
	if err != nil || len(all) != 4 {
		t.Fatalf("Verdicts = %d, %v", len(all), err)
	}
	after, err := b.VerdictsAfter(ctx, "", 10)
	if err != nil || len(after) != 4 {
		t.Fatalf("VerdictsAfter = %d, %v", len(after), err)
	}
	for i := range want {
		if !reflect.DeepEqual(all[i].Findings, want[i]) || !reflect.DeepEqual(after[i].Findings, want[i]) {
			t.Errorf("entry %d: Verdicts %q, VerdictsAfter %q, want %q", i, all[i].Findings, after[i].Findings, want[i])
		}
	}
}

// The relay: a raw outbox entry, not built by relayedEntry, is held to the
// same rule; a good one is stored like the direct path's.
func TestRelayVerdictFindings(t *testing.T) {
	b, ref := relayWorld(t)
	id := outbox(t, b, relayOwner, "verdict", map[string]string{"subject": "s1", "author": "coder", "decision": "reject", "ref": ref,
		"message": "missed a caller", "findings": `["logic","missed-reference"]`})
	if res, err := relayOne(t, b, relayOwner, id, "tok"); err != nil || res.State != RelayApplied {
		t.Fatalf("relay = %+v, %v", res, err)
	}
	vs := ledger(t, b)
	if len(vs) != 1 || !reflect.DeepEqual(vs[0].Findings, []string{"missed-reference", "logic"}) {
		t.Fatalf("ledger %+v", vs)
	}
}

func TestRelayVerdictFindingsRefused(t *testing.T) {
	for name, c := range map[string]struct {
		decision, findings, message, why string
	}{
		"reject, no findings":        {"reject", "", "", "needs --finding"},
		"reject, unknown kind":       {"reject", `["typo"]`, "", "needs --finding"},
		"reject, empty kind":         {"reject", `[""]`, "", "needs --finding"},
		"reject, empty list":         {"reject", `[]`, "", "needs --finding"},
		"reject, not JSON":           {"reject", "logic", "", "findings"},
		"approve with findings":      {"approve", `["logic"]`, "", "--finding is for a reject only"},
		"inconclusive with findings": {Inconclusive, `["logic"]`, "the socket was denied", "--finding is for a reject only"},
	} {
		t.Run(name, func(t *testing.T) {
			b, ref := relayWorld(t)
			args := map[string]string{"subject": "s1", "author": "coder", "decision": c.decision, "ref": ref, "head": relayHead, "message": c.message}
			if c.findings != "" {
				args["findings"] = c.findings
			}
			id := outbox(t, b, relayOwner, "verdict", args)
			before := len(cmdEntries(t, b))
			res, err := relayOne(t, b, relayOwner, id, "tok")
			if err != nil || res.State != RelayRefused || !strings.Contains(res.Text, c.why) {
				t.Fatalf("relay = %+v, %v; want refused with %q", res, err, c.why)
			}
			if len(ledger(t, b)) != 0 || len(cmdEntries(t, b)) != before {
				t.Error("something written")
			}
			if open, _ := b.OpenChallenges(context.Background(), relayOwner); len(open) != 1 {
				t.Error("the gate closed")
			}
		})
	}
}
