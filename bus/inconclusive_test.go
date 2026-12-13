package bus

import (
	"context"
	"reflect"
	"slices"
	"strings"
	"testing"
)

// verdict-inconclusive §2-§3: an inconclusive verdict (a review that could
// not finish) counts for nothing: it never approves, never rejects, never
// replaces the reviewer's earlier verdict.

func inc(reviewer, decision, head string) Verdict {
	return Verdict{Subject: "s", Author: "coder", Reviewer: reviewer, Decision: decision, Head: head, Message: decision}
}

func TestConclusiveDropsOnlyInconclusive(t *testing.T) {
	vs := []Verdict{inc("a", "approve", "H"), inc("b", "inconclusive", "H"), inc("b", "reject", "H"), inc("a", "inconclusive", ""), inc("c", "changes", "H")}
	want := []Verdict{vs[0], vs[2], vs[4]}
	if got := Conclusive(vs); !reflect.DeepEqual(got, want) {
		t.Fatalf("Conclusive = %+v, want %+v", got, want)
	}
	if got := Conclusive(nil); len(got) != 0 {
		t.Fatalf("Conclusive(nil) = %+v", got)
	}
	in := []Verdict{inc("a", "inconclusive", "H"), inc("a", "approve", "H")}
	_ = Conclusive(in)
	if in[0].Decision != "inconclusive" || in[1].Decision != "approve" {
		t.Fatalf("Conclusive changed its input: %+v", in)
	}
}

func TestInconclusiveCountsForNothing(t *testing.T) {
	cases := []struct {
		name      string
		vs        []Verdict
		state     string
		decider   int
		approvers []string
	}{
		{"approve then inconclusive at the head", []Verdict{inc("a", "approve", "H"), inc("a", "inconclusive", "H")}, "APPROVED", 0, []string{"a"}},
		{"approve then inconclusive, no head", []Verdict{inc("a", "approve", "H"), inc("a", "inconclusive", "")}, "APPROVED", 0, []string{"a"}},
		{"approve then inconclusive at another head", []Verdict{inc("a", "approve", "H"), inc("a", "inconclusive", "H2")}, "APPROVED", 0, []string{"a"}},
		{"reject then inconclusive", []Verdict{inc("a", "reject", "H"), inc("a", "inconclusive", "H")}, "REJECTED", 0, nil},
		{"approve, reject, inconclusive", []Verdict{inc("a", "approve", "H"), inc("b", "reject", "H"), inc("b", "inconclusive", "H")}, "REJECTED", 1, []string{"a"}},
		{"inconclusive only", []Verdict{inc("a", "inconclusive", "H")}, "PENDING", -1, nil},
		{"inconclusive then approve", []Verdict{inc("a", "inconclusive", "H"), inc("a", "approve", "H")}, "APPROVED", 1, []string{"a"}},
		// §1 as it happened: both approve h, then reviewer-codex's re-run is refused by its sandbox.
		{"§1", []Verdict{inc("foureyes", "approve", "H"), inc("reviewer-codex", "approve", "H"), inc("reviewer-codex", "inconclusive", "H")}, "APPROVED", 1, []string{"foureyes", "reviewer-codex"}},
	}
	for _, c := range cases {
		if st, i := RollUp(c.vs); st != c.state || i != c.decider {
			t.Errorf("%s: RollUp = %s %d, want %s %d", c.name, st, i, c.state, c.decider)
		}
		if got := CurrentApprovers(c.vs, "H"); !reflect.DeepEqual(got, c.approvers) {
			t.Errorf("%s: CurrentApprovers = %v, want %v", c.name, got, c.approvers)
		}
	}
}

// AppendVerdict takes inconclusive, with its cause required, and audits it.
func TestAppendVerdictInconclusive(t *testing.T) {
	b := dialTest(t)
	ctx := context.Background()
	t.Cleanup(func() { b.r.Del(ctx, AuditKey(b.project), VerdictsKey(b.project)) })
	if !slices.Contains(AuditActions, "inconclusive") {
		t.Fatal("inconclusive is not an audit action")
	}
	for _, msg := range []string{"", "  \n\t"} {
		if _, err := b.AppendVerdict(ctx, Verdict{Subject: "vi", Author: "coder2", Reviewer: "reviewer-codex", Decision: "inconclusive", Message: msg}); err == nil {
			t.Fatalf("an inconclusive with message %q accepted", msg)
		}
	}
	// A reject with no message stays accepted, as today.
	if _, err := b.AppendVerdict(ctx, Verdict{Subject: "vi", Author: "coder2", Reviewer: "foureyes", Decision: "reject", Findings: []string{"logic"}}); err != nil {
		t.Fatal(err)
	}
	head := strings.Repeat("cd", 20)
	id, err := b.AppendVerdict(ctx, Verdict{Subject: "vi", Author: "coder2", Reviewer: "reviewer-codex", Decision: "inconclusive",
		Message: "bus-refused: the sandbox denied the disposable socket", Head: head, Ref: "dn9x"})
	if err != nil {
		t.Fatal(err)
	}
	vs, err := b.Verdicts(ctx, "vi")
	if err != nil || len(vs) != 2 {
		t.Fatalf("verdicts %+v %v", vs, err)
	}
	if v := vs[1]; v.ID != id || v.Decision != "inconclusive" || v.Head != head || v.Ref != "dn9x" || !strings.Contains(v.Message, "bus-refused") {
		t.Fatalf("the entry %+v", v)
	}
	es, _ := b.AuditEntries(ctx, 0)
	if len(es) != 2 || es[0].Action != "inconclusive" || es[0].Actor != "reviewer-codex" || es[0].Ref != id || es[0].Detail != "on coder2's work, head cdcdcdcd" {
		t.Fatalf("audit %+v", es)
	}
}
