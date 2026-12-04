package main

import (
	"strings"
	"testing"

	"github.com/netbja/agent-bus-monitor/plan"
)

// progress-line §2.3: the task in hand is the first in progress or in
// review, else waiting for the person, answered or blocked; next is the
// first upcoming one.
func TestPlanInHand(t *testing.T) {
	p := boardPlan(boardRow("up", plan.Upcoming, "coder"), boardRow("w", plan.Waiting, plan.Person),
		boardRow("r", plan.InReview, "coder"), boardRow("i", plan.InProgress, "coder"))
	now, next, ok := planInHand(p)
	if !ok || now == nil || now.Task.ID != "r" || next == nil || next.Task.ID != "up" {
		t.Fatalf("in hand %v, next %v", now, next)
	}
	p = boardPlan(boardRow("b", plan.Blocked, "coder"), boardRow("d", plan.Done, "coder"))
	if now, next, _ := planInHand(p); now == nil || now.Task.ID != "b" || next != nil {
		t.Fatalf("blocked only: %v %v", now, next)
	}
	if now, next, _ := planInHand(boardPlan(boardRow("d", plan.Done, "coder"))); now != nil || next != nil {
		t.Fatalf("all done: %v %v", now, next)
	}
	if _, _, ok := planInHand(planState{}); ok {
		t.Fatal("no plan read as loaded")
	}
}

// §2.3 the header: "N of M done", the bar, now: and next:, next dropped
// first, then now; narrow keeps "N/M P%"; all done says so.
func TestPlanProgressHeader(t *testing.T) {
	p := boardPlan(boardRow("d", plan.Done, "coder"), boardRow("i", plan.InProgress, "coder"),
		boardRow("up", plan.Upcoming, "master"), boardRow("w", plan.Waiting, plan.Person))
	wide := planProgress(p, 140, TierWide).text()
	for _, want := range []string{"v0.29", "1 of 4 done", GlyphThinBar, "25%", "now: title i (coder)", "next: title up"} {
		if !strings.Contains(wide, want) {
			t.Errorf("wide header %q: no %q", wide, want)
		}
	}
	mid := planProgress(p, 80, TierMedium).text()
	if !strings.Contains(mid, "now: title i") || strings.Contains(mid, "next:") || Width(mid) > 80 {
		t.Errorf("80 cells: next goes first: %q", mid)
	}
	tight := planProgress(p, 45, TierMedium).text()
	if strings.Contains(tight, "now:") || strings.Contains(tight, "next:") || !strings.Contains(tight, "1 of 4 done") || Width(tight) > 45 {
		t.Errorf("45 cells: now goes next: %q", tight)
	}
	if narrow := planProgress(p, 40, TierNarrow).text(); narrow != "1/4 25%" {
		t.Errorf("narrow %q", narrow)
	}
	done := planProgress(boardPlan(boardRow("d", plan.Done, "coder")), 140, TierWide).text()
	if !strings.Contains(done, "every task is done") || strings.Contains(done, "now:") {
		t.Errorf("all done %q", done)
	}
	none := planProgress(boardPlan(boardRow("up", plan.Upcoming, "coder")), 140, TierWide).text()
	if strings.Contains(none, "now:") || !strings.Contains(none, "next: title up") {
		t.Errorf("nothing in hand %q", none)
	}
}

// §2.4: the task in hand's title is bold in the accent colour; no other row.
func TestPlanInHandHighlighted(t *testing.T) {
	p := boardPlan(boardRow("i", plan.InProgress, "coder"), boardRow("r", plan.InReview, "coder"), boardRow("up", plan.Upcoming, "coder"))
	title := func(id string) Seg {
		for _, r := range p.rows {
			if r.Task.ID == id {
				for _, s := range planR2Row(p, r, false, shellNow, 120, planR2ColsOf(p)) {
					if strings.Contains(s.Text, "title "+id) {
						return s
					}
				}
			}
		}
		t.Fatalf("no row %s", id)
		return Seg{}
	}
	if s := title("i"); s.Role != RoleAccent || !s.Bold {
		t.Errorf("the task in hand: %+v", s)
	}
	for _, id := range []string{"r", "up"} {
		if s := title(id); s.Role == RoleAccent || s.Bold {
			t.Errorf("%s highlighted too: %+v", id, s)
		}
	}
}

// §2.2: the request's page names its plan task.
func TestRequestPagePlanLine(t *testing.T) {
	p := boardPlan(plan.Row{Task: plan.Task{ID: "t4", Title: "the thread", Board: "idle-animation"}, State: plan.InReview})
	l, ok := planLinkLine(planLinks(p), "idle-animation")
	if !ok || !strings.Contains(l.text(), "#t4") || !strings.Contains(l.text(), "the thread") || !strings.Contains(l.text(), "in review") {
		t.Fatalf("page line %q %v", l.text(), ok)
	}
	if _, ok := planLinkLine(planLinks(p), "nothing"); ok {
		t.Fatal("a line for an unlinked request")
	}
}

// reviewer-codex: an answered task (master to record) is not in hand: §2.3
// names in progress or in review, else waiting for the person, else blocked.
func TestPlanInHandSkipsAnswered(t *testing.T) {
	p := boardPlan(boardRow("a", plan.Answered, plan.Person), boardRow("up", plan.Upcoming, "coder"))
	if now, next, _ := planInHand(p); now != nil || next == nil || next.Task.ID != "up" {
		t.Fatalf("answered read as in hand: %v, next %v", now, next)
	}
	if got := planProgress(p, 140, TierWide).text(); strings.Contains(got, "now:") {
		t.Fatalf("header %q", got)
	}
	p = boardPlan(boardRow("a", plan.Answered, plan.Person), boardRow("b", plan.Blocked, "coder"))
	if now, _, _ := planInHand(p); now == nil || now.Task.ID != "b" {
		t.Fatalf("blocked after answered: %v", now)
	}
}

// foureyes P3: a header derived from a kept value after a failed read says
// so with '?', at every width.
func TestPlanProgressPartial(t *testing.T) {
	p := boardPlan(boardRow("d", plan.Done, "coder"), boardRow("i", plan.InProgress, "coder"))
	p.partial = true
	if got := planProgress(p, 140, TierWide).text(); !strings.Contains(got, "1 of 2? done") {
		t.Errorf("wide %q", got)
	}
	if got := planProgress(p, 40, TierNarrow).text(); got != "1/2? 50%" {
		t.Errorf("narrow %q", got)
	}
}

// §2.3's order: waiting for the person comes before blocked, whatever the
// file order.
func TestPlanInHandWaitingBeforeBlocked(t *testing.T) {
	p := boardPlan(boardRow("b", plan.Blocked, "coder"), boardRow("w", plan.Waiting, plan.Person))
	if now, _, _ := planInHand(p); now == nil || now.Task.ID != "w" {
		t.Fatalf("in hand %v, want the waiting one", now)
	}
}
