package main

import (
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/plan"
)

// workShared is the Work tab's shell fixture: a plan with a task in hand, a
// person's task, a next one; a request in hand and one not in the plan; a
// review gate; an idle agent; a really open idea (the DeepSeek one).
func workShared() *shared {
	now := shellNow
	task := func(id, title, owner, board string) plan.Task {
		return plan.Task{ID: id, Title: title, Owner: owner, Board: board}
	}
	st := &shared{agents: map[string]*agentState{
		"coder":    {state: "working", message: "compose-at-file step 2", lastSeen: now},
		"foureyes": {state: "working", lastSeen: now, gates: map[string]string{msID(now.Add(-12 * time.Minute)): "coder|[subject compose-at-file-home] review"}},
		"sentinel": {state: "idle", lastSeen: now},
	}, person: "charlie"}
	st.plan = planState{loaded: true, file: plan.File{Plan: "v0.29"}, in: plan.Inputs{Board: map[string]bus.BoardEntry{}},
		rows: []plan.Row{
			{Task: task("t6", "idle-breathing", "coder", "idle-breathing"), State: plan.Done},
			{Task: task("t7", "compose-at-file", "coder", "compose-at-file"), State: plan.InProgress},
			{Task: task("t5", "Decide: notifications order", plan.Person, ""), State: plan.Waiting},
			{Task: task("t8", "requests-plan redesign", "coder", "requests-plan"), State: plan.Upcoming, WaitingOn: []string{"t7"}},
		}}
	st.requests = []request{
		{Task: "compose-at-file", Tracked: true, State: "accepted", From: "master", Target: "coder", Accepted: now.Add(-50 * time.Minute)},
		{Task: "requests-plan", Tracked: true, State: "requested", From: "master", Target: "coder", Created: now.Add(-time.Hour)},
		{Task: "kimi-quota", Tracked: true, State: "requested", From: "master", Target: "coder", Created: now.Add(-2 * time.Hour)},
	}
	st.cmdHistory = []bus.Event{{ID: msID(now.Add(-3 * time.Hour)), Kind: "cmd", Type: bus.CmdDirective, From: "master", Target: "charlie", Message: "which tag?"}}
	st.ideas = []bus.Idea{{ID: "i7", IdeaDef: bus.IdeaDef{Title: "Three ideas from DeepSeek's Super-Agent prototype", By: "master", Source: "docs/memory/open-questions/2026-11-03-deepseek-superagent-ideas.md"},
		State: bus.IdeaToDiscuss}}
	return st
}

func tabText(l Line) string {
	s := ""
	for _, sg := range l {
		s += sg.Text
	}
	return s
}

func workShell(t *testing.T, w, h int) Model {
	t.Helper()
	return workShellOf(t, workShared(), w, h)
}

func workShellOf(t *testing.T, st *shared, w, h int) Model {
	t.Helper()
	m := newShell(shellConfig{project: "demo", self: "charlie", st: st})
	m = step(t, m, tea.WindowSizeMsg{Width: w, Height: h})
	return step(t, m, pollMsg{snap: takeSnapshot(st, shellNow), at: shellNow})
}

// The page reads top-down: YOU, TEAM (the reviewers and the gate's age, the
// idle line), NEXT, IDEAS, the folded lines; the label counts them.
func TestWorkTabRows(t *testing.T) {
	pinLocal(t)
	m := workShell(t, 140, 40)
	m.cfg.settings.WorkLayout = "list" // layout A at any width (the Kanban has its own tests)
	m = keys(t, m, '3')
	var text []string
	for _, it := range m.lists.work.items {
		text = append(text, it.Line.text())
	}
	page := strings.Join(text, "\n")
	order := []string{"YOU  2", "answer", "which tag?", "decide", "Decide: notifications order", "TEAM  2", "coder", "review: foureyes 12m",
		"reviewing compose-at-file-home for coder", "sentinel", "NEXT  2", "requests-plan redesign", "waits on t7", "kimi-quota", "not in the plan",
		"IDEAS  1", "Three ideas from DeepSeek", "between agents", "done " + GlyphNone + " 1"}
	at := 0
	for _, w := range order {
		i := strings.Index(page[at:], w)
		if i < 0 {
			t.Fatalf("%q missing or out of order:\n%s", w, page)
		}
		at += i
	}
	if got := m.lists.work.label.text(); got != "2 for you "+GlyphNone+" 2 at work "+GlyphNone+" 2 next "+GlyphNone+" 1 ideas" {
		t.Fatalf("label %q", got)
	}
}

// y copies a row's text, an idea's title.
func TestWorkTabCopy(t *testing.T) {
	m := keys(t, workShell(t, 140, 40), '3')
	if text, what := m.workCopy("idea:i7"); what != "title" || text != "Three ideas from DeepSeek's Super-Agent prototype" {
		t.Fatalf("idea: %q %q", text, what)
	}
	if text, _ := m.workCopy("plan:t5"); text != "Decide: notifications order" {
		t.Fatalf("decide row: %q", text)
	}
}

// foureyes: the decide chip counts the person's plan tasks too; with no
// For you row to select, its click selects Now's first Needs you row
// (busmon-three-tabs §9).
func TestDecideChipSelectsNow(t *testing.T) {
	pinLocal(t)
	m := workShell(t, 140, 40)
	if m.forYouHas(isDecide) {
		t.Fatal("fixture: For you has a decide row")
	}
	m.headerClick(0, 0) // ensure no panic off a chip
	var x int
	_, spans := headerLayout(m.headerData(), m.width, m.layout.Tier, m.layout.Header.H)
	found := false
	for _, s := range spans {
		if s.hit == hitDecide {
			x, found = s.x, true
		}
	}
	if !found {
		t.Fatal("no decide chip")
	}
	m.headerClick(x, 0)
	// Now's first Needs you row that is no merge (busmon-three-tabs §9: Work's YOU is Needs you)
	r, ok := m.nowRowByKey(m.lists.now.Selected())
	if m.ui.focus != PanelNow || !ok || r.Section != nowNeedsYou || nowMerge(r) {
		t.Fatalf("decide chip: focus %v selected %q", m.ui.focus, m.lists.now.Selected())
	}
	for _, o := range m.nowM.Rows { // the first such row
		if o.Section == nowNeedsYou && !nowMerge(o) {
			if o.Key != r.Key {
				t.Fatalf("decide chip selected %q, the first is %q", r.Key, o.Key)
			}
			break
		}
	}
}

// A gate whose ref is no stream id has no age (never "106751d"); the
// person's own rows say you once.
func TestWorkTabGateAgeAndYou(t *testing.T) {
	if got := teamReviewers(teamRow{Reviewers: []teamGate{{Who: "foureyes"}}}, shellNow); got != "  review: foureyes" {
		t.Fatalf("undated gate: %q", got)
	}
	m := keys(t, workShell(t, 140, 40), '3')
	for _, it := range m.lists.work.items {
		if strings.Contains(it.Line.text(), GlyphHuman+" decide "+GlyphHuman) || strings.Contains(it.Line.text(), "decide   "+GlyphHuman+" you") {
			t.Fatalf("doubled mark: %q", it.Line.text())
		}
	}
}

// reviewer-codex: an agent with a task in hand and a gate shows both, the
// task and its plan task on its row, the gate under it.
func TestWorkTabTaskAndGateBoth(t *testing.T) {
	w := workModel{Team: []teamRow{{Agent: "coder", Word: "working",
		Task:      &request{Task: "compose-at-file", Tracked: true, State: "accepted"},
		Plan:      "t7",
		Reviewing: []teamGate{{Who: "master", Subject: "lot-1", Since: shellNow.Add(-5 * time.Minute)}}}}}
	var page []string
	for _, it := range workRows(w, workDraw{now: shellNow, width: 140}) {
		page = append(page, it.Line.text())
	}
	all := strings.Join(page, "\n")
	if !strings.Contains(all, "compose-at-file  "+GlyphNone+" plan #t7") || !strings.Contains(all, "reviewing lot-1 for master") {
		t.Fatalf("task or gate missing:\n%s", all)
	}
}
