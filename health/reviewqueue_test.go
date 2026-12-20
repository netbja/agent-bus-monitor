package health

import (
	"strings"
	"testing"
	"time"
)

var rqNow = time.Date(2026, 11, 4, 12, 0, 0, 0, time.UTC)

const (
	headA = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	headB = "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
)

// rqIdle is a team idle for an hour, every pane seen not busy.
func rqIdle() ReviewQueueInput {
	at := rqNow.Add(-time.Hour)
	return ReviewQueueInput{Now: rqNow, After: 15 * time.Minute, Agents: []StallAgent{
		{Name: "master", State: "idle", DeclaredAt: at, Pane: PaneIdle},
		{Name: "coder", State: "idle", DeclaredAt: at, Pane: PaneIdle},
		{Name: "foureyes", State: "idle", DeclaredAt: at, Pane: PaneIdle},
		{Name: "reviewer-codex", State: "idle", DeclaredAt: at, Pane: PaneIdle},
	}}
}

func rqVerdict(subject, reviewer, decision, head, ref string, ago time.Duration) ReviewVerdict {
	return ReviewVerdict{Subject: subject, Author: "coder", Reviewer: reviewer, Decision: decision, Head: head, Ref: ref, At: rqNow.Add(-ago)}
}

func TestReviewQueueOffUnknownAndOk(t *testing.T) {
	half := func(in ReviewQueueInput) ReviewQueueInput {
		in.Verdicts = []ReviewVerdict{
			rqVerdict("s", "reviewer-codex", "approve", headA, "", 3*time.Hour),
			rqVerdict("s", "foureyes", "approve", headB, "", 2*time.Hour),
		}
		return in
	}
	cases := []struct {
		name string
		in   func() ReviewQueueInput
		want Status
		has  string
	}{
		{"off", func() ReviewQueueInput { in := half(rqIdle()); in.After = 0; return in }, Unknown, "off"},
		{"read error", func() ReviewQueueInput { in := half(rqIdle()); in.ReadErr = "gates unavailable"; return in }, Unknown, "gates unavailable"},
		{"no agent", func() ReviewQueueInput { in := half(rqIdle()); in.Agents = nil; return in }, Unknown, "no registered agent"},
		{"someone works", func() ReviewQueueInput { in := half(rqIdle()); in.Agents[1].State = "working"; return in }, OK, "coder working"},
		{"idle not long", func() ReviewQueueInput {
			in := half(rqIdle())
			in.Agents[2].DeclaredAt = rqNow.Add(-5 * time.Minute)
			return in
		}, OK, "idle only"},
		{"pane busy", func() ReviewQueueInput { in := half(rqIdle()); in.Agents[3].Pane = PaneBusy; return in }, OK, "busy"},
		{"pane unseen", func() ReviewQueueInput { in := half(rqIdle()); in.Agents[3].Pane = PaneUnseen; return in }, Unknown, "cannot see"},
		{"dormant ignored", func() ReviewQueueInput {
			in := half(rqIdle())
			in.Agents = append(in.Agents, StallAgent{Name: "old", State: "working", Dormant: true})
			return in
		}, Warn, "s"},
		{"other work open", func() ReviewQueueInput { in := half(rqIdle()); in.Open.Requests = 1; return in }, OK, "work is open"},
		{"gates do not count as open", func() ReviewQueueInput { in := half(rqIdle()); in.Open.Gates = 3; return in }, Warn, "s"},
		{"nothing owed", rqIdle, OK, "no review owed"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			out := EvaluateReviewQueue(c.in())
			if out.Status != c.want || !strings.Contains(out.Detail, c.has) {
				t.Fatalf("got %s %q, want %s containing %q", out.Status, out.Detail, c.want, c.has)
			}
		})
	}
}

func TestReviewQueueHalfApproved(t *testing.T) {
	cases := []struct {
		name     string
		verdicts []ReviewVerdict
		gates    []ReviewGate
		chall    map[string][]string
		done     map[string]bool
		owed     bool
	}{
		{name: "other reviewer approved an older head", owed: true, verdicts: []ReviewVerdict{
			rqVerdict("s", "reviewer-codex", "approve", headA, "", 3*time.Hour),
			rqVerdict("s", "foureyes", "approve", headB, "", 2*time.Hour)}},
		{name: "other reviewer approved the same head", verdicts: []ReviewVerdict{
			rqVerdict("s", "reviewer-codex", "approve", headB, "", 3*time.Hour),
			rqVerdict("s", "foureyes", "approve", headB, "", 2*time.Hour)}},
		{name: "an approve with no head settles", verdicts: []ReviewVerdict{
			rqVerdict("s", "reviewer-codex", "approve", "", "", 3*time.Hour),
			rqVerdict("s", "foureyes", "approve", headB, "", 2*time.Hour)}},
		{name: "decider with no head settles every approve", verdicts: []ReviewVerdict{
			rqVerdict("s", "reviewer-codex", "approve", headA, "", 3*time.Hour),
			rqVerdict("s", "foureyes", "approve", "", "", 2*time.Hour)}},
		{name: "other reviewer's reject before the approve", owed: true, verdicts: []ReviewVerdict{
			rqVerdict("s", "reviewer-codex", "reject", headA, "", 3*time.Hour),
			rqVerdict("s", "foureyes", "approve", headB, "", 2*time.Hour)}},
		{name: "other reviewer rejected the same head", owed: true, verdicts: []ReviewVerdict{
			rqVerdict("s", "reviewer-codex", "reject", headB, "", 3*time.Hour),
			rqVerdict("s", "foureyes", "approve", headB, "", 2*time.Hour)}},
		{name: "other reviewer rejected with no head", owed: true, verdicts: []ReviewVerdict{
			rqVerdict("s", "reviewer-codex", "reject", "", "", 3*time.Hour),
			rqVerdict("s", "foureyes", "approve", headB, "", 2*time.Hour)}},
		{name: "its later approve settles its reject", verdicts: []ReviewVerdict{
			rqVerdict("s", "reviewer-codex", "reject", headA, "", 4*time.Hour),
			rqVerdict("s", "reviewer-codex", "approve", headB, "", 3*time.Hour),
			rqVerdict("s", "foureyes", "approve", headB, "", 2*time.Hour)}},
		{name: "challenged under the decider's ref, no verdict", owed: true,
			chall:    map[string][]string{"r1": {"foureyes", "reviewer-codex"}},
			verdicts: []ReviewVerdict{rqVerdict("s", "foureyes", "approve", headB, "r1", 2*time.Hour)}},
		{name: "challenged on a ref of another subject", chall: map[string][]string{"r1": {"reviewer-codex"}, "r2": {"foureyes"}},
			verdicts: []ReviewVerdict{
				rqVerdict("other", "reviewer-codex", "approve", headA, "r1", 5*time.Hour),
				rqVerdict("s", "foureyes", "approve", headB, "r2", 2*time.Hour)}},
		{name: "one reviewer only", verdicts: []ReviewVerdict{rqVerdict("s", "foureyes", "approve", headB, "", 2*time.Hour)}},
		{name: "rejected subject is not half-approved", verdicts: []ReviewVerdict{
			rqVerdict("s", "foureyes", "approve", headB, "", 3*time.Hour),
			rqVerdict("s", "reviewer-codex", "reject", headB, "", 2*time.Hour)}},
		{name: "self-approval is not a decider", verdicts: []ReviewVerdict{
			rqVerdict("s", "reviewer-codex", "approve", headA, "", 3*time.Hour),
			{Subject: "s", Author: "coder", Reviewer: "coder", Decision: "approve", Head: headB, At: rqNow.Add(-2 * time.Hour)}}},
		{name: "older than the window", verdicts: []ReviewVerdict{
			rqVerdict("s", "reviewer-codex", "approve", headA, "", 80*time.Hour),
			rqVerdict("s", "foureyes", "approve", headB, "", 73*time.Hour)}},
		{name: "plan done", done: map[string]bool{"s": true}, verdicts: []ReviewVerdict{
			rqVerdict("s", "reviewer-codex", "approve", headA, "", 3*time.Hour),
			rqVerdict("s", "foureyes", "approve", headB, "", 2*time.Hour)}},
		// verdict-inconclusive §3: an inconclusive owes the review still, and
		// leaves the reviewer's earlier verdict standing.
		{name: "an inconclusive at the decider's head is still owed", owed: true, verdicts: []ReviewVerdict{
			rqVerdict("s", "foureyes", "approve", headB, "", 3*time.Hour),
			rqVerdict("s", "reviewer-codex", "inconclusive", headB, "", 2*time.Hour)}},
		{name: "an inconclusive alone engages and is owed", owed: true, verdicts: []ReviewVerdict{
			rqVerdict("s", "reviewer-codex", "inconclusive", "", "", 3*time.Hour),
			rqVerdict("s", "foureyes", "approve", headB, "", 2*time.Hour)}},
		{name: "a reject then an inconclusive with no head is still owed", owed: true, verdicts: []ReviewVerdict{
			rqVerdict("s", "reviewer-codex", "reject", headA, "", 4*time.Hour),
			rqVerdict("s", "foureyes", "approve", headB, "", 3*time.Hour),
			rqVerdict("s", "reviewer-codex", "inconclusive", "", "", 2*time.Hour)}},
		{name: "an approve of the head then an inconclusive elsewhere settles", verdicts: []ReviewVerdict{
			rqVerdict("s", "reviewer-codex", "approve", headB, "", 4*time.Hour),
			rqVerdict("s", "foureyes", "approve", headB, "", 3*time.Hour),
			rqVerdict("s", "reviewer-codex", "inconclusive", headA, "", 2*time.Hour)}},
		{name: "the decider's own inconclusive keeps it the decider", owed: true, verdicts: []ReviewVerdict{
			rqVerdict("s", "reviewer-codex", "approve", headA, "", 4*time.Hour),
			rqVerdict("s", "foureyes", "approve", headB, "", 3*time.Hour),
			rqVerdict("s", "foureyes", "inconclusive", headB, "", 2*time.Hour)}},
		{name: "an open gate on the subject is gate-owed's, not half-approved",
			gates: []ReviewGate{{Reviewer: "reviewer-codex", Ref: "r9", Subject: "s"}},
			verdicts: []ReviewVerdict{
				rqVerdict("s", "reviewer-codex", "approve", headA, "", 3*time.Hour),
				rqVerdict("s", "foureyes", "approve", headB, "", 2*time.Hour)}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			in := rqIdle()
			in.Verdicts, in.Gates, in.Challenges, in.DoneSubjects = c.verdicts, c.gates, c.chall, c.done
			out := EvaluateReviewQueue(in)
			if got := out.Status == Warn; got != c.owed {
				t.Fatalf("owed = %v (%s %q), want %v", got, out.Status, out.Detail, c.owed)
			}
			if c.owed && !strings.Contains(out.Detail, "s approved by foureyes, not by reviewer-codex") {
				t.Fatalf("detail %q", out.Detail)
			}
		})
	}
}

// no-silent-wait S2: a gate read and left open is gate-owed's now, not
// review-queue's (one owner per fact, one wake not two): an old delivered
// gate, with or without a subject, warns nothing here and wakes nobody.
func TestReviewQueueLeavesGatesToGateOwed(t *testing.T) {
	for _, g := range []ReviewGate{{Reviewer: "reviewer-codex", Ref: "r1", Subject: "focus-notice"}, {Reviewer: "reviewer-codex", Ref: "r1"}} {
		in := rqIdle()
		in.Gates = []ReviewGate{g}
		if out := EvaluateReviewQueue(in); out.Status != OK || out.Detail != "no review owed" {
			t.Errorf("gate %+v: %s %q", g, out.Status, out.Detail)
		}
		if w := ReviewQueueWakes(in, "master"); len(w) != 0 {
			t.Errorf("gate %+v woke master: %+v", g, w)
		}
	}
}

func TestReviewQueueWakes(t *testing.T) {
	in := rqIdle()
	in.Verdicts = []ReviewVerdict{
		rqVerdict("s", "reviewer-codex", "approve", headA, "", 3*time.Hour),
		rqVerdict("s", "foureyes", "approve", headB, "", 2*time.Hour)}
	w := ReviewQueueWakes(in, "master")
	if len(w) != 1 || w[0].Target != "master" || w[0].Mark != "stall-review" || w[0].Episode == "" ||
		!strings.Contains(w[0].Text, "s approved by foureyes, not by reviewer-codex") {
		t.Fatalf("wakes %+v", w)
	}
	again := ReviewQueueWakes(in, "master")
	if again[0].Episode != w[0].Episode {
		t.Fatal("the same owed set must keep its episode")
	}
	in.Verdicts = append(in.Verdicts,
		rqVerdict("t", "reviewer-codex", "approve", headA, "", 3*time.Hour),
		rqVerdict("t", "foureyes", "approve", headB, "", 2*time.Hour))
	if more := ReviewQueueWakes(in, "master"); more[0].Episode == w[0].Episode {
		t.Fatal("a new owed review must be a new episode")
	}
	in.Agents[0].State = "working"
	if none := ReviewQueueWakes(in, "master"); len(none) != 0 {
		t.Fatalf("no wake unless the check warns: %+v", none)
	}
}

// A half-approved subject is told whatever the gates are: no "not judged"
// line any more (a trimmed challenge's gate is gate-owed's).
func TestReviewQueueHalfApprovedBesideAGate(t *testing.T) {
	in := rqIdle()
	in.Gates = []ReviewGate{{Reviewer: "reviewer-codex", Ref: "r1", Subject: "x"}}
	in.Verdicts = []ReviewVerdict{
		rqVerdict("s", "reviewer-codex", "approve", headA, "", 3*time.Hour),
		rqVerdict("s", "foureyes", "approve", headB, "", 2*time.Hour)}
	out := EvaluateReviewQueue(in)
	if out.Status != Warn || !strings.Contains(out.Detail, "s approved by foureyes") || strings.Contains(out.Detail, "not judged") || strings.Contains(out.Detail, "owes") {
		t.Fatalf("half-approved beside a gate: %s %q", out.Status, out.Detail)
	}
}
