package main

import (
	"strings"
	"testing"

	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/plan"
)

// sibling-enforce §3: the person sees every parallel exception, in Now's
// note (busmon-three-tabs §9: the Board row's) and under the plan task whose
// board field names the request.
func TestParallelIsShown(t *testing.T) {
	board := map[string]bus.BoardEntry{
		"build-a": {Owner: "coder", State: "accepted", Updated: boardNow.Unix(), Request: &bus.RequestInfo{ID: "1-0", From: "master", Target: "coder",
			CreatedAt: boardNow.UnixMilli(), AcceptedAt: boardNow.UnixMilli(), Parallel: &bus.ParallelMark{By: "master", Reason: "2 and 3 share no file"}}},
		"build-b": {Owner: "coder", State: "accepted", Updated: boardNow.Unix(), Request: &bus.RequestInfo{ID: "2-0", From: "master", Target: "coder",
			CreatedAt: boardNow.UnixMilli(), AcceptedAt: boardNow.UnixMilli()}},
	}
	reqs := boardRequests(board)
	in := nowIn(boardNow)
	in.requests = reqs
	nm := nowOf(grouped(in))
	if a, b := nowRowOf(t, nm, "task:build-a"), nowRowOf(t, nm, "task:build-b"); a.Note != "parallel: 2 and 3 share no file" || strings.Contains(b.Note, "parallel") {
		t.Fatalf("Now's notes: %q, %q", a.Note, b.Note)
	}
	if got := planParallel(plan.Row{Task: plan.Task{ID: "t1", Board: "build-a"}}, reqs); got != "2 and 3 share no file" {
		t.Fatalf("plan task of build-a: %q", got)
	}
	for _, r := range []plan.Row{{Task: plan.Task{ID: "t2", Board: "build-b"}}, {Task: plan.Task{ID: "t3"}}} {
		if got := planParallel(r, reqs); got != "" {
			t.Fatalf("%s: %q", r.Task.ID, got)
		}
	}
	// Drawn under its task on the Plan tab (moved from the drawer, r7 §B10.5).
	a, other := boardRow("a1", plan.InProgress, "coder"), boardRow("b1", plan.InProgress, "coder")
	a.Task.Board, other.Task.Board = "build-a", "build-b"
	m := tabShellReqs(t, boardPlan(a, other), reqs)
	if u := strings.Join(tabUnder(t, m, "a1"), "\n"); !strings.Contains(u, "parallel: 2 and 3 share no file") {
		t.Errorf("under a1: %q", u)
	}
	if u := tabUnder(t, m, "b1"); strings.Contains(strings.Join(u, "\n"), "parallel:") {
		t.Errorf("under b1: %q", u)
	}
	if n := strings.Count(strings.Join(planListText(m), "\n"), "parallel:"); n != 1 {
		t.Fatalf("%d parallel lines:\n%s", n, strings.Join(planListText(m), "\n"))
	}
}
