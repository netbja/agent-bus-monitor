package main

import (
	"strings"
	"testing"
	"time"

	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/plan"
)

// plan-lifecycle §B4 (6b): the task page adds Spec, Unblocks and Last.
func TestPlanTaskPageFields(t *testing.T) {
	now := time.UnixMilli(1_800_000_000_000)
	at := now.Add(-20 * time.Minute).UnixMilli()
	p := planState{loaded: true, ledger: map[string][]bus.Verdict{},
		file: plan.File{Plan: "v0.36", Groups: []plan.Group{{ID: "pl", Title: "Plan lifecycle"}}},
		in: plan.Inputs{Facts: map[string]plan.Fact{}, Board: map[string]bus.BoardEntry{
			"a-impl": {Owner: "coder", State: "working", Request: &bus.RequestInfo{Provenance: "plan:a", From: "master", Target: "coder", CreatedAt: at - 60_000, AcceptedAt: at}},
		}, Verdicts: map[string][]bus.Verdict{}},
		rows: []plan.Row{
			{Task: plan.Task{ID: "a", Title: "Plan lifecycle step 1: links", Owner: "coder", Group: "pl", Spec: "docs/specs/pl.md"}, State: plan.InProgress},
			{Task: plan.Task{ID: "b", Title: "Plan lifecycle step 2: unplanned", Owner: "coder", Group: "pl", After: []string{"a"}}, State: plan.Upcoming, WaitingOn: []string{"a"}},
			{Task: plan.Task{ID: "c", Title: "Plan lifecycle step 3: draft", Owner: "coder", Group: "pl", After: []string{"b"}}, State: plan.Upcoming, WaitingOn: []string{"b"}},
		}}
	collapse := func(s string) string { return strings.Join(strings.Fields(s), " ") }
	_, body, copied := planTaskDetail(p, "a", now)
	for _, want := range []string{"Spec: docs/specs/pl.md", "Unblocks: 2 " + GlyphArrowR + " 3", "Last: accepted by coder, 20m ago"} {
		if !strings.Contains(collapse(plainOf(body)), want) || !strings.Contains(collapse(copied), want) {
			t.Errorf("no %q:\n%s", want, plainOf(body))
		}
	}
	_, body, _ = planTaskDetail(p, "c", now)
	for _, absent := range []string{"Spec:", "Unblocks:", "Last:"} {
		if strings.Contains(plainOf(body), absent) {
			t.Errorf("c shows %q with none:\n%s", absent, plainOf(body))
		}
	}
	// Agent-written text on the page is escaped (a hostile spec cannot be
	// loaded, Validate refuses it; the reviewer's name comes from the ledger).
	p.ledger["a-impl"] = []bus.Verdict{{ID: "1-0", Subject: "a-impl", Reviewer: "x\x1b[31m\u202e", Decision: "approve", TS: at + 1000}}
	p.rows[0].Task.Board = "a-impl"
	_, body, _ = planTaskDetail(p, "a", now)
	if s := plainOf(body); strings.ContainsAny(s, "\x1b\u202e") {
		t.Fatalf("raw control on the page:\n%q", s)
	}
}

// plan-lifecycle §B7, three-tabs §10 (6b): from 160 columns the strip is 6
// lines, the selected task's timeline between its facts and the keys:
// newest at the bottom, "… N earlier" when it overflows, the wait on the
// person in attention with its duration; it follows the selection.
func TestPlanTabTimeline(t *testing.T) {
	now := time.UnixMilli(1_800_000_000_000)
	ms := func(d time.Duration) int64 { return now.Add(-d).UnixMilli() }
	evs := []plan.Event{
		{At: ms(5 * time.Hour), Kind: plan.EventRequested, Who: "master"},
		{At: ms(4 * time.Hour), Kind: plan.EventAccepted, Who: "coder"},
		{At: ms(3 * time.Hour), Kind: plan.EventPR, Text: "#12"},
		{At: ms(2 * time.Hour), Kind: plan.EventApproved, Who: "foureyes"},
		{At: ms(20 * time.Hour), Kind: plan.EventWaiting},
	}
	got := planTimelineLines(evs, now, 60, 3)
	want := []string{GlyphEllipsis + " 3 earlier", GlyphDone + " approved by foureyes  2h", "! waiting on you 20h"}
	if len(got) != 3 {
		t.Fatalf("%d lines", len(got))
	}
	for i, l := range got {
		if strings.TrimRight(l.text(), " ") != want[i] {
			t.Errorf("line %d: %q, want %q", i, l.text(), want[i])
		}
	}
	for _, s := range got[2] {
		if strings.TrimSpace(s.Text) != "" && s.Role != RoleAttention {
			t.Errorf("the wait's %q is %v", s.Text, s.Role)
		}
	}
	for _, s := range got[1] {
		if s.Role == RoleAttention || s.Role == RoleOK || s.Role == RoleAccent {
			t.Errorf("an event line in %v: %q", s.Role, s.Text)
		}
	}
	if got := planTimelineLines(evs[:2], now, 60, 3); strings.TrimRight(got[0].text(), " ") != GlyphSmallDot+" requested by master  5h" || got[2] != nil {
		t.Errorf("fits: %v", got)
	}
	if got := planTimelineLines(evs[:4], now, 60, 3); strings.TrimRight(got[0].text(), " ") != GlyphEllipsis+" 2 earlier" { // n+1 events: the first two fold
		t.Errorf("n+1: %v", got)
	}
	if got := planTimelineLines(evs[:3], now, 60, 3); !strings.HasPrefix(got[0].text(), GlyphSmallDot+" requested") { // exactly n: none folds
		t.Errorf("n: %v", got)
	}
	if got := planTimelineLines(nil, now, 60, 3); got[0] == nil || !strings.Contains(got[0].text(), "no event yet") {
		t.Errorf("none: %v", got)
	}

	pinLocal(t)
	m := v6Shell(t, 160, 45)
	r := m.layout.rect(PanelPlan)
	if b := m.lists.plan.BottomRect(); b.H != 5 { // rule, facts, timeline; the keys in the footer (busmon-agy-p2-8)
		t.Fatalf("the strip at 160: %d lines", b.H)
	}
	m.lists.plan.Select(planTabTask + "plan-3")
	d := stripAt(m.grid().plain(), r, 5)
	if !strings.HasPrefix(d[1], "3 "+GlyphNone+" coder2") || !strings.Contains(strings.Join(d[2:5], "\n"), "approved by foureyes") {
		t.Fatalf("plan-3's strip: %q", d)
	}
	m.lists.plan.Select(planTabTask + "plan-5")
	d = stripAt(m.grid().plain(), r, 6)
	if !strings.Contains(strings.Join(d[2:5], "\n"), "! waiting on you") {
		t.Fatalf("plan-5's strip follows the selection: %q", d)
	}
	// CI from the merge queue reaches the strip through the snapshot (6b,
	// foureyes): plan-3 reviewed under its board subject, its CI red.
	p := v6Plan()
	for i := range p.rows {
		if p.rows[i].Task.ID == "plan-3" {
			p.rows[i].Task.Board = "plan-3-impl"
		}
	}
	p.in.Merge = map[string]bus.MergeItem{"plan-3-impl": {CI: "red", CIRed: []string{"test"}, ApprovedAt: shellNow.Add(-time.Hour).UnixMilli()}}
	m = keys(t, planShellWith(t, p, 160, 45, releasesFixture), '2')
	m.lists.plan.Select(planTabTask + "plan-3")
	if d := stripAt(m.grid().plain(), m.layout.rect(PanelPlan), 5); !strings.Contains(d[4], "CI red: test") {
		t.Fatalf("CI on the snapshot's timeline: %q", d)
	}
	if b := v6Shell(t, 159, 45).lists.plan.BottomRect(); b.H != planDetailRows-1 {
		t.Fatalf("at 159: %d lines", b.H)
	}
}

// stripAt is the n strip lines at the bottom of the frame r.
func stripAt(screen string, r Rect, n int) []string {
	lines := strings.Split(screen, "\n")
	var out []string
	for y := r.Y + r.H - 1 - n; y < r.Y+r.H-1; y++ {
		out = append(out, strings.TrimSpace(string([]rune(lines[y])[r.X+1:r.X+r.W-1])))
	}
	return out
}
