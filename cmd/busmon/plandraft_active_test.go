package main

import (
	"slices"
	"strings"
	"testing"

	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/plan"
)

// onboarding §12.2 (step c2, spec
// docs/superpowers/specs/2026-11-27-project-onboarding-design.md): a draft
// over an active plan. The active plan is shown as today with the draft's
// diff banner under its header, the rows the draft stops or carries marked;
// D switches to the draft and back, only when both exist.

// overDraftFile is a v1 draft over activeOver's v0.29: api-schema kept done,
// web-notes carried, web-ci kept, three added; api-auth (done) left out,
// api-limits (in progress) stopped, old (not started) dropped.
const overDraftFile = `{"plan":"v1","goal":"notes",
 "tasks":[
 {"id":"api-schema","title":"Schema","owner":"coder"},
 {"id":"web-notes","title":"Notes page","owner":"coder","check":"npx playwright test notes.spec.ts"},
 {"id":"web-ci","title":"CI","owner":"coder"},
 {"id":"web-login","title":"Login page","owner":"coder","check":"npx playwright test login.spec.ts"},
 {"id":"demo","title":"Try the app on your phone","owner":"person"},
 {"id":"api-quota","title":"Quota per user","owner":"coder"}]}`

func overDraftRecord() bus.PlanDraft {
	r := draftRecord()
	r.Plan, r.Path, r.File = "v1", "docs/plans/v1.json", overDraftFile
	return r
}

// activeOver is the active plan v0.29 with the v1 draft folded over it, its
// ask a (as draftState: the poller's fold of the draft, then its diff).
func activeOver(t *testing.T, a bus.Ask) planState {
	t.Helper()
	p := boardPlan(
		boardRow("api-schema", plan.Done, "coder"),
		boardRow("api-auth", plan.Done, "coder"),
		boardRow("api-limits", plan.InProgress, "coder"),
		boardRow("web-notes", plan.InReview, "coder"),
		boardRow("web-ci", plan.Upcoming, "coder"),
		boardRow("old", plan.Upcoming, "coder"))
	p.failed = map[string]bool{}
	p.foldDraft(planReads{draftPolled: true, draft: overDraftRecord(), hasDraft: true}, []bus.Ask{a}, nil)
	p.foldDraftDiff()
	if !p.draft.has || !p.draft.fileOK || !p.draft.diffOK {
		t.Fatalf("no draft diff: %+v", p.draft)
	}
	return p
}

func overShell(t *testing.T, a bus.Ask, w, h int) Model {
	t.Helper()
	m := planShellWith(t, activeOver(t, a), w, h, func(st *shared) { st.asks = []bus.Ask{a} })
	if w < 80 {
		return keys(t, m, '2')
	}
	return keys(t, m, '2')
}

// The diff is the partition of plan.DraftDiff, derived on every fold.
func TestPlanDraftOverDiff(t *testing.T) {
	d := activeOver(t, draftAsk("", "")).draft.diff
	want := plan.StateDiff{Done: []string{"api-schema", "api-auth"}, Carried: []string{"web-notes"}, Stops: []string{"api-limits"},
		Kept: []string{"web-ci"}, Dropped: []string{"old"}, Added: []string{"web-login", "demo", "api-quota"}}
	for _, c := range []struct {
		name      string
		got, want []string
	}{{"done", d.Done, want.Done}, {"carried", d.Carried, want.Carried}, {"stops", d.Stops, want.Stops}, {"kept", d.Kept, want.Kept}, {"dropped", d.Dropped, want.Dropped}, {"added", d.Added, want.Added}} {
		if !slices.Equal(c.got, c.want) {
			t.Errorf("%s: %v, want %v", c.name, c.got, c.want)
		}
	}
	// A row whose read failed: the diff is unknown, said, never guessed.
	p := activeOver(t, draftAsk("", ""))
	p.rows[2].State = plan.Unknown
	p.foldDraftDiff()
	if p.draft.diffOK || p.draft.diffErr == "" {
		t.Fatalf("an unknown row: %+v", p.draft)
	}
	if b := draftOverBanner(p.draft, 200).text(); !strings.Contains(b, "the diff is unknown") || strings.Contains(b, "STOPS") {
		t.Fatalf("banner %q", b)
	}
	if _, ok := draftMark(p, "api-limits"); ok {
		t.Fatal("a mark from an unknown diff")
	}
	// No plan loaded, or no draft: no diff.
	p.loaded = false
	p.foldDraftDiff()
	if p.draft.diffOK || p.draft.diffErr != "" {
		t.Fatalf("a diff with no plan loaded: %+v", p.draft)
	}
	// The poller's fold derives it: a loaded plan and a draft read on one tick.
	var q planState
	q.fold(planReads{polled: true, has: true, rec: bus.PlanRecord{File: `{"plan":"v0","tasks":[{"id":"web-ci","title":"CI","owner":"coder"},{"id":"gone","title":"g","owner":"coder"}]}`},
		caughtUp: true, draftPolled: true, draft: overDraftRecord(), hasDraft: true}, map[string]bus.BoardEntry{}, nil, nil, nil)
	if !q.loaded || !q.draft.diffOK || !slices.Equal(q.draft.diff.Kept, []string{"web-ci"}) || !slices.Equal(q.draft.diff.Dropped, []string{"gone"}) {
		t.Fatalf("the fold's diff: loaded %v %+v", q.loaded, q.draft)
	}
}

// The active plan with the draft over it (§12.2, the fourth mock-up): the
// banner under the header, the stopped and carried rows marked, the frame
// saying a draft waits and D its key.
func TestPlanDraftOverTab(t *testing.T) {
	pinLocal(t)
	m := keys(t, overShell(t, draftAsk("", ""), 160, 40), 'L') // the rows alone: no inspector naming a task too
	screen := m.grid().plain()
	for _, w := range []string{
		"DRAFT v1 · inactive · awaiting typed=yes · done 2 · carried 1 · kept 1 · dropped 1 · added 3 · STOPS 1 (api-limits)",
		"v1 draft waiting", "D draft v1"} {
		if !strings.Contains(screen, w) {
			t.Fatalf("lacks %q:\n%s", w, screen)
		}
	}
	line := func(id string) string {
		for _, l := range strings.Split(screen, "\n") {
			if strings.Contains(l, "title "+id+" ") {
				return l
			}
		}
		t.Fatalf("no row %s:\n%s", id, screen)
		return ""
	}
	if l := line("api-limits"); !strings.Contains(l, "◆ dropped by the v1 draft") {
		t.Errorf("the stopped row: %q", l)
	}
	if l := line("web-notes"); !strings.Contains(l, "carried to v1") || strings.Contains(l, "dropped") {
		t.Errorf("the carried row: %q", l)
	}
	for _, id := range []string{"web-ci", "old"} { // kept or dropped before it started: no mark
		if l := line(id); strings.Contains(l, "v1") {
			t.Errorf("%s marked: %q", id, l)
		}
	}
	if strings.Contains(screen, "◇ ") {
		t.Fatalf("proposed rows drawn over the active plan:\n%s", screen)
	}
	// Enter on the banner opens the draft's ask (fresh shells: a page pushed
	// is shared by the copies of a model).
	sel := overShell(t, draftAsk("", ""), 160, 40)
	for range 6 {
		if sel.lists.plan.Selected() == planTabDraftAsk {
			break
		}
		sel = keys(t, sel, kUp)
	}
	if p := keys(t, sel, kEnter).rd.top(); sel.lists.plan.Selected() != planTabDraftAsk || p == nil || p.kind != ovAsk || p.key != draftAskID {
		t.Fatalf("enter on the banner (selected %q): %+v", sel.lists.plan.Selected(), p)
	}
	// The keys on an active task still act: + on api-limits is not refused as proposed.
	if f := keys(t, selectPlanRow(t, overShell(t, draftAsk("", ""), 160, 40), "api-limits"), '+').ui.flash; strings.Contains(f, proposedWhy) {
		t.Fatalf("+ on an active task over a draft: %q", f)
	}
}

// selectPlanRow moves the Plan tab's selection to task id.
func selectPlanRow(t *testing.T, m Model, id string) Model {
	t.Helper()
	m.lists.plan.First()
	for range 40 {
		if m.lists.plan.Selected() == planTabTask+id {
			return m
		}
		m = keys(t, m, kDown)
	}
	t.Fatalf("no row %s (at %q)", id, m.lists.plan.Selected())
	return m
}

// After an answer (§12.3) the banner over the active plan says it too.
func TestPlanDraftOverBannerByAnswer(t *testing.T) {
	pinLocal(t)
	for _, c := range []struct{ choice, want string }{{"yes", "approved: master loads it"}, {"no", "the architect is revising it"}, {"later", "postponed (later)"}} {
		screen := overShell(t, draftAsk(c.choice, ""), 160, 40).grid().plain()
		if !strings.Contains(screen, "DRAFT v1 · "+c.want+" · done 2") || strings.Contains(screen, "awaiting typed=yes") {
			t.Errorf("%s: lacks %q:\n%s", c.choice, c.want, screen)
		}
	}
}

// A withdrawn yes (foureyes on c1) approves nothing: the ask open again,
// the banner awaits the typed yes, over a plan and alone.
func TestPlanDraftWithdrawnYes(t *testing.T) {
	pinLocal(t)
	a := draftAsk("yes", "")
	a.State, a.Questions[0].Answer.Withdrawn = "open", true
	for name, screen := range map[string]string{
		"alone": draftShell(t, a, 120, 40).grid().plain(),
		"over":  overShell(t, a, 160, 40).grid().plain(),
	} {
		if strings.Contains(screen, "approved") || !strings.Contains(screen, "awaiting typed=yes") {
			t.Errorf("%s:\n%s", name, screen)
		}
	}
}

// D switches between the active plan and the draft, only when both exist
// (§12.2); the frame says which plan is shown. On the draft the keys are a
// draft's: + - d inert, Enter a proposed task's page that acts on nothing.
func TestPlanDraftToggle(t *testing.T) {
	pinLocal(t)
	draft := func() Model { return keys(t, overShell(t, draftAsk("", ""), 160, 40), 'D') } // fresh: a page pushed is shared by a model's copies
	dm := draft()
	screen := dm.grid().plain()
	for _, w := range []string{"DRAFT v1", "◇ web-login", "◇ api-quota", "D active v0.29", proposedWhy} {
		if !strings.Contains(screen, w) {
			t.Fatalf("the draft view lacks %q:\n%s", w, screen)
		}
	}
	if strings.Contains(screen, "◆ dropped") || strings.Contains(screen, "title api-limits") {
		t.Fatalf("the active plan drawn in the draft view:\n%s", screen)
	}
	for _, k := range []rune{'+', '-', 'd'} {
		got := keys(t, selectPlanRow(t, draft(), "web-ci"), k)
		if got.ui.flash != proposedWhy || got.ui.planDone || got.ui.prioBusy {
			t.Errorf("%c on the draft: flash %q done %v busy %v", k, got.ui.flash, got.ui.planDone, got.ui.prioBusy)
		}
	}
	// Enter: the proposed task's page, never the active task of the same id.
	page := keys(t, selectPlanRow(t, draft(), "web-ci"), kEnter)
	p := page.rd.top()
	if p == nil || p.kind != ovPlanTask || !strings.Contains(p.title, "DRAFT v1") {
		t.Fatalf("enter on a draft row: %+v", p)
	}
	if text := page.grid().plain(); !strings.Contains(text, "proposed") || strings.Contains(text, "upcoming") {
		t.Fatalf("the draft task's page:\n%s", text)
	}
	if got := keys(t, page, '+'); got.ui.flash != proposedWhy || got.ui.prioBusy {
		t.Fatalf("+ on a proposed task's page: %q", got.ui.flash)
	}
	// D again: the active plan.
	back := keys(t, draft(), 'D').grid().plain()
	if !strings.Contains(back, "◆ dropped by the v1 draft") || strings.Contains(back, "◇ web-login") {
		t.Fatalf("D back:\n%s", back)
	}
	// A draft alone is shown directly: D changes nothing and says why.
	alone := draftShell(t, draftAsk("", ""), 120, 40)
	if got := keys(t, alone, 'D'); got.ui.planDraft || !strings.Contains(got.grid().plain(), "◇ api-schema") || !strings.Contains(got.ui.flash, "no active plan") {
		t.Fatalf("D on a draft alone: %q", got.ui.flash)
	}
	// A plan alone: D changes nothing.
	plain := planShell(t, 160, 40)
	plain = keys(t, plain, '2')
	if got := keys(t, plain, 'D'); !strings.Contains(got.ui.flash, "no draft") || strings.Contains(got.grid().plain(), "DRAFT") {
		t.Fatalf("D on a plan alone: %q", got.ui.flash)
	}
	// The draft gone (master's load deleted it) while shown: the active plan again.
	st := &shared{agents: map[string]*agentState{}, person: "charlie"}
	st.plan = activeOver(t, draftAsk("yes", ""))
	st.plan.draft = draftView{}
	gone := step(t, draft(), pollMsg{snap: takeSnapshot(st, shellNow), at: shellNow})
	if screen := gone.grid().plain(); strings.Contains(screen, "◇ ") || strings.Contains(screen, "DRAFT") {
		t.Fatalf("the draft gone, still shown:\n%s", screen)
	}
	// A new draft read later starts on the active plan: D's choice was the old one's.
	st.plan = activeOver(t, draftAsk("", ""))
	again := step(t, gone, pollMsg{snap: takeSnapshot(st, shellNow), at: shellNow})
	if screen := again.grid().plain(); strings.Contains(screen, "◇ ") || !strings.Contains(screen, "◆ dropped by the v1 draft") {
		t.Fatalf("a new draft shown in place of the active plan:\n%s", screen)
	}
	// A proposed task's page whose draft is gone says so, never a stale proposal.
	if title, body, _ := planTaskDetail(planState{}, planDraftPage+"web-ci", shellNow); !strings.Contains(title, "web-ci") || !strings.Contains(linesText(body), "the draft is gone") {
		t.Fatalf("a gone draft's page: %q %q", title, linesText(body))
	}
}

// D is the Plan tab's in the shell mode, and free on every other panel
// there; the settings page keeps its own D (reset group).
func TestPlanDraftKey(t *testing.T) {
	d := Key{Code: keyRune, Rune: 'D'}
	if a := lookup(ModeShell, PanelPlan, TierWide, d); a != ActPlanDraft {
		t.Fatalf("D on Plan: %v", a)
	}
	if a := lookup(ModeShell, PanelPlan, TierNarrow, d); a != ActPlanDraft {
		t.Fatalf("D on Plan, narrow: %v", a)
	}
	for _, p := range []PanelID{PanelActivity, PanelNow, PanelAgents} {
		if a := lookup(ModeShell, p, TierWide, d); a != ActNone {
			t.Errorf("D on %v: %v, want it free", p, a)
		}
	}
	if a := lookup(ModeSettings, PanelPlan, TierWide, d); a != ActResetGroup {
		t.Fatalf("settings D: %v", a)
	}
}

// §12.4's fourth mock-up as goldens at 160, 120 and 80 columns, and a plan
// without a draft unchanged (the plan goldens of today hold that).
func TestPlanDraftOverGoldens(t *testing.T) {
	pinLocal(t)
	for _, c := range []struct {
		name string
		w    int
	}{{"plan-over-draft-160x34.txt", 160}, {"plan-over-draft-120x34.txt", 120}, {"plan-over-draft-80x34.txt", 80}} {
		m := overShell(t, draftAsk("", ""), c.w, 34)
		r := m.layout.rect(PanelPlan)
		if m.ui.focus != PanelPlan || r.W == 0 {
			t.Fatalf("%s: no Plan (focus %v, rect %+v)", c.name, m.ui.focus, r)
		}
		lines := strings.Split(m.grid().plain(), "\n")
		var frame []string
		for y := r.Y; y < r.Y+r.H && y < len(lines); y++ {
			frame = append(frame, strings.TrimRight(string([]rune(lines[y])[r.X:r.X+r.W]), " "))
		}
		checkGolden(t, c.name, strings.Join(frame, "\n")+"\n")
	}
}

// The narrow tier: no strip, the keys on the frame, D's among them.
func TestPlanDraftOverNarrow(t *testing.T) {
	pinLocal(t)
	m := overShell(t, draftAsk("", ""), 60, 30)
	if m.layout.Tier != TierNarrow {
		t.Fatalf("tier %v", m.layout.Tier)
	}
	if screen := m.grid().plain(); !strings.Contains(screen, "D draft v1") || !strings.Contains(screen, "STOPS 1") {
		t.Fatalf("narrow:\n%s", screen)
	}
	checkDraftPair(t, m)
}

// checkDraftPair: the footer says D's pair once, as "D draft <plan>" (the
// key, then the word: never the key twice), on the shell's footer line.
func checkDraftPair(t *testing.T, m Model) {
	t.Helper()
	lines := strings.Split(m.grid().plain(), "\n")
	footer := lines[len(lines)-1] + " "
	if !strings.Contains(footer, "   D draft v1   ") || strings.Contains(footer, "D D draft") || strings.Count(footer, "draft v1") != 1 {
		t.Errorf("%d: the footer %q, want the pair \"D draft v1\" once", m.width, footer)
	}
}

// The draft's strip keeps its three lines (the rule, the task, the build
// sheet) when the plan's strip drops its keys line (busmon-agy-p2-8).
func TestPlanDraftStripKeepsThreeLines(t *testing.T) {
	pinLocal(t)
	m := keys(t, overShell(t, draftAsk("", ""), 140, 40), 'D') // over the active plan: D shows the draft
	if !m.planDraftShown() {
		t.Fatal("no draft shown")
	}
	if d, b := m.planTabDetail(m.layout.rect(PanelPlan).W-2), m.lists.plan.BottomRect(); len(d) != planDetailRows || b.H != planDetailRows {
		t.Fatalf("draft strip %d lines in %d rows", len(d), b.H)
	}
	for _, w := range []int{120, 160} { // the active plan shown, the draft waiting: D's pair
		checkDraftPair(t, overShell(t, draftAsk("", ""), w, 40))
	}
}
