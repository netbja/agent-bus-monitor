package mergequeue

import (
	"reflect"
	"strings"
	"testing"

	"github.com/netbja/agent-bus-monitor/bus"
)

const (
	oldHead = "1111111111111111111111111111111111111111"
	newHead = "2222222222222222222222222222222222222222"
)

func approve(subject, reviewer, head string, ts int64) bus.Verdict {
	return bus.Verdict{ID: "x", Subject: subject, Author: "coder2", Reviewer: reviewer, Decision: "approve", Head: head, TS: ts}
}

// The person's Q3: an approval is linked to an open PR by its request's
// branch AND subject on the board, never the branch alone. Only a PR whose
// own head no approval names is judged; the newest approved head of a linked
// subject is the one named.
func TestOlderApprovals(t *testing.T) {
	vs := []bus.Verdict{approve("mr-1b", "foureyes", oldHead, 1), approve("mr-1b", "reviewer-codex", oldHead, 2)}
	pr := PR{Number: 907, Title: "1b", Branch: "coder2/merge-ready-1b", Head: newHead}
	board := map[string]bus.BoardEntry{"mr-1b": {Owner: "coder2", Branch: "coder2/merge-ready-1b"}}
	got := OlderApprovals(vs, []PR{pr}, board)
	if len(got) != 1 || got[0].PR.Number != 907 || got[0].Subject != "mr-1b" || got[0].Head != oldHead ||
		!reflect.DeepEqual(got[0].Approvers, []string{"foureyes", "reviewer-codex"}) {
		t.Fatalf("linked: %+v", got)
	}
	// The request's own branch fields link it too (review --branch, work_branch).
	for name, e := range map[string]bus.BoardEntry{
		"review branch": {Request: &bus.RequestInfo{Branch: "coder2/merge-ready-1b"}},
		"work branch":   {Request: &bus.RequestInfo{WorkBranch: "coder2/merge-ready-1b"}},
	} {
		if got := OlderApprovals(vs, []PR{pr}, map[string]bus.BoardEntry{"mr-1b": e}); len(got) != 1 {
			t.Errorf("%s: %+v", name, got)
		}
	}
	// Two linked subjects (the task and pr-<task>) on two heads: the newest
	// approval's head is named.
	third := "3333333333333333333333333333333333333333"
	two := append(append([]bus.Verdict{}, vs...), approve("pr-mr-1b", "foureyes", third, 9))
	if got := OlderApprovals(two, []PR{pr}, board); len(got) != 1 || got[0].Head != third || got[0].Subject != "pr-mr-1b" {
		t.Fatalf("the newest: %+v", got)
	}
	two = append([]bus.Verdict{approve("pr-mr-1b", "foureyes", third, 0)}, vs...) // pr-<task> the older now
	if got := OlderApprovals(two, []PR{pr}, board); len(got) != 1 || got[0].Head != oldHead {
		t.Fatalf("the newest, the other way: %+v", got)
	}
	// reviewer-codex r1: the choice uses each linked subject's own deciding
	// time, never a head's newest time across every subject on it. The task
	// approved at H1 (time 1), an unrelated subject also at H1 (time 100),
	// pr-<task> at H2 (time 2): H2 is the newest linked approval.
	h1, h2 := "4444444444444444444444444444444444444444", "5555555555555555555555555555555555555555"
	mixed := []bus.Verdict{approve("mr-1b", "foureyes", h1, 1), approve("unrelated", "reviewer-codex", h1, 100), approve("pr-mr-1b", "reviewer-codex", h2, 2)}
	if got := OlderApprovals(mixed, []PR{pr}, board); len(got) != 1 || got[0].Head != h2 || got[0].Subject != "pr-mr-1b" || got[0].At != 2 ||
		!reflect.DeepEqual(got[0].Approvers, []string{"reviewer-codex"}) {
		t.Fatalf("per-subject time: %+v", got)
	}
	// The mirror: the task at H2 (time 2), pr-<task> at H1 (time 1) beside the
	// unrelated subject at H1 (time 100): H2 still wins, whichever is read first.
	mixed = []bus.Verdict{approve("mr-1b", "foureyes", h2, 2), approve("pr-mr-1b", "foureyes", h1, 1), approve("unrelated", "reviewer-codex", h1, 100)}
	if got := OlderApprovals(mixed, []PR{pr}, board); len(got) != 1 || got[0].Head != h2 || got[0].Subject != "mr-1b" {
		t.Fatalf("per-subject time, mirrored: %+v", got)
	}
	// The approvers are the linked subject's, never another subject's on that head.
	mixed = []bus.Verdict{approve("mr-1b", "foureyes", h1, 1), approve("unrelated", "reviewer-codex", h1, 3)}
	if got := OlderApprovals(mixed, []PR{pr}, board); len(got) != 1 || got[0].Head != h1 || got[0].At != 1 ||
		!reflect.DeepEqual(got[0].Approvers, []string{"foureyes"}) {
		t.Fatalf("the subject's own approvers: %+v", got)
	}
	// A docs subject pr-<task> names the task too.
	docs := []bus.Verdict{approve("pr-mr-1b", "foureyes", oldHead, 1)}
	if got := OlderApprovals(docs, []PR{pr}, board); len(got) != 1 || got[0].Subject != "pr-mr-1b" {
		t.Fatalf("pr- subject: %+v", got)
	}
	for name, c := range map[string]struct {
		vs    []bus.Verdict
		prs   []PR
		board map[string]bus.BoardEntry
	}{
		// The branch matches, the subject is another task's: no link (Q3).
		"branch alone":     {[]bus.Verdict{approve("other-task", "foureyes", oldHead, 1)}, []PR{pr}, board},
		"subject alone":    {vs, []PR{pr}, map[string]bus.BoardEntry{"mr-1b": {Branch: "coder2/elsewhere"}}},
		"current approved": {append(vs, approve("mr-1b", "foureyes", newHead, 3)), []PR{pr}, board},
		// The current head approved under another subject: an item, never an older row.
		"current approved elsewhere": {append(vs, approve("other", "foureyes", newHead, 3)), []PR{pr}, board},
		"a draft":                    {vs, []PR{{Number: 907, Branch: pr.Branch, Head: newHead, Draft: true}}, board},
		"no board entry":             {vs, []PR{pr}, nil},
		"a reject decides":           {append(vs, bus.Verdict{ID: "y", Subject: "mr-1b", Author: "coder2", Reviewer: "foureyes", Decision: "reject", Head: oldHead, TS: 5}), []PR{pr}, board},
	} {
		if got := OlderApprovals(c.vs, c.prs, c.board); len(got) != 0 {
			t.Errorf("%s: %+v", name, got)
		}
	}
}

// An older approval's row (§4, Q3): stale when the approved head is an
// ancestor of the current one or was dropped as superseded, rewritten
// otherwise, unknown with git's why; amber, m disabled, the approved head and
// its reviewers named.
func TestOlderApprovalRow(t *testing.T) {
	o := OlderApproval{PR: PR{Number: 907, Title: "1b", URL: "u", Branch: "b", Head: newHead, Checks: []Check{{Name: "t"}}},
		Subject: "mr-1b", Head: oldHead, Approvers: []string{"foureyes", "reviewer-codex"}, At: 9}
	for _, c := range []struct {
		name, state, why, reason string
	}{
		{"stale", ApprovalStale, "", "stale approval: approved at 1111111, now 2222222 (foureyes, reviewer-codex)"},
		{"rewritten", ApprovalRewritten, "", "approval on rewritten head: approved at 1111111 (foureyes, reviewer-codex)"},
		{"unknown", ApprovalOlder, "git: no such commit", "approval on an older head: approved at 1111111 (foureyes, reviewer-codex); ancestry not checked: git: no such commit"},
	} {
		it := OlderApprovalRow(o, c.state, c.why, true)
		if it.Number != 907 || it.Head != newHead || it.ApprovedHead != oldHead || it.Approval != c.state || it.CI != CIGreen ||
			!reflect.DeepEqual(it.Approvers, o.Approvers) || !reflect.DeepEqual(it.Subjects, []string{"mr-1b"}) || it.ApprovedAt != 9 {
			t.Fatalf("%s: the row %+v", c.name, it)
		}
		v := Readiness(it, "dev")
		if v.Ready || v.Mergeable || len(v.Reasons) == 0 || v.Reasons[0] != c.reason {
			t.Fatalf("%s: verdict %+v", c.name, v)
		}
		// Its conflict was never judged and its approvers are the old head's:
		// neither is a reason of its own on such a row.
		for _, r := range v.Reasons {
			if strings.HasPrefix(r, "conflict not checked") || strings.HasSuffix(r, "approval") || strings.HasSuffix(r, "approvals") {
				t.Fatalf("%s: noise %q in %q", c.name, r, v.Reasons)
			}
		}
	}
	// One older approver: no "1 approval" beside the stale reason.
	one := o
	one.Approvers = []string{"foureyes"}
	if v := Readiness(OlderApprovalRow(one, ApprovalStale, "", true), "dev"); len(v.Reasons) != 1 {
		t.Fatalf("one older approver: %q", v.Reasons)
	}
	// The rollup not read: the row's CI is "not read", as Derive's.
	if it := OlderApprovalRow(o, ApprovalStale, "", false); it.CI != CIUnread || it.CIWhy != "ci.loop off" {
		t.Fatalf("checks not read: %+v", it)
	}
	// CI red and [wip] still show beside it.
	o.PR.Checks, o.PR.Title = []Check{{Name: "t", Failed: true}}, "[wip] 1b"
	v := Readiness(OlderApprovalRow(o, ApprovalStale, "", true), "dev")
	if len(v.Reasons) != 3 || !strings.HasPrefix(v.Reasons[0], "CI red") || !strings.HasPrefix(v.Reasons[1], "stale approval") || v.Reasons[2] != "[wip] in the title" {
		t.Fatalf("beside CI red and wip: %q", v.Reasons)
	}
}

// Superseded: a head master dropped with a reason naming it.
func TestSupersededDrop(t *testing.T) {
	for reason, want := range map[string]bool{"superseded by #908": true, "Superseded": true, "abandoned": false, "": false} {
		if got := SupersededDrop(bus.MergeDrop{Reason: reason}); got != want {
			t.Errorf("%q: %v", reason, got)
		}
	}
}
