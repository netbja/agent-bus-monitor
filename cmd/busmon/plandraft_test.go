package main

import (
	"context"
	"errors"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/plan"
)

// onboarding §12.1, §12.3, §12.4 (step c1, spec
// docs/superpowers/specs/2026-11-27-project-onboarding-design.md): a draft
// with no active plan, in the Plan tab.

const draftFixtureFile = `{"plan":"v0","goal":"notes","checks":"required",
 "groups":[{"id":"api","title":"Notes API"},{"id":"you","title":"Your steps"}],
 "tasks":[
 {"id":"api-schema","title":"Schema and migrations for users and notes","owner":"coder","group":"api","check":"go test ./store/..."},
 {"id":"api-auth","title":"Login and sessions","owner":"coder","group":"api","after":["api-schema"],"review":"foureyes","check":"scripts/check.sh auth"},
 {"id":"host-account","title":"Create the hosting account and give its token","owner":"person","group":"you"},
 {"id":"demo","title":"Try the app on your phone","owner":"person","group":"you","after":["api-auth"]}]}`

const draftFixtureBuild = `# notes: build sheet (v0)
## Goal
A private notes app for one person, reachable from a phone.
## Users
## Constraints
## Stack
## Definition of done
- [dod-1] sign in — check: scripts/check.sh auth
- [dod-2] notes survive a restart — check: go test ./store/...
## Out of scope
sharing, offline mode
## How to run
scripts/check.sh
## How to verify
## Risks
## Decisions
`

const draftAskID = "1795901234567-0"

func draftRecord() bus.PlanDraft {
	return bus.PlanDraft{Plan: "v0", Path: "docs/plans/v0.json", Commit: "3f9c2ab0123456789", File: draftFixtureFile, Build: draftFixtureBuild,
		BuildPath: "BUILD.md", QID: "plan-5be0aa11bb22cc33", Ask: draftAskID, By: "architect"}
}

// draftAsk is the record's ask, open, or answered with choice (text for free text).
func draftAsk(choice, text string) bus.Ask {
	q := bus.AskQuestionState{AskQuestion: bus.AskQuestion{ID: "plan-5be0aa11bb22cc33", Header: "Adopt v0",
		Question: "Adopt plan v0 (docs/plans/v0.json, 4 tasks) as the active plan? id plan-5be0aa11bb22cc33",
		Options:  []bus.AskOption{{Label: "yes"}, {Label: "no"}, {Label: "later"}}}}
	a := bus.Ask{ID: draftAskID, From: "architect", Title: "Adopt plan v0", Task: "onboarding", State: "open", Questions: []bus.AskQuestionState{q}}
	if choice != "" || text != "" {
		a.State = "answered"
		a.Questions[0].Answer = &bus.AskAnswer{Choice: choice, Text: text, By: "charlie", At: 1}
	}
	return a
}

// draftState is a planState holding only the draft, folded as the poller would.
func draftState(t *testing.T, a bus.Ask) planState {
	t.Helper()
	var p planState
	p.fold(planReads{polled: true, draftPolled: true, draft: draftRecord(), hasDraft: true}, nil, nil, []bus.Ask{a}, nil)
	if !p.draft.has {
		t.Fatalf("no draft after the fold: %+v", p.draft)
	}
	return p
}

func draftShell(t *testing.T, a bus.Ask, w, h int) Model {
	t.Helper()
	st := &shared{agents: map[string]*agentState{}, person: "charlie", asks: []bus.Ask{a}}
	st.plan = draftState(t, a)
	m := newShell(shellConfig{project: "demo", self: "charlie", st: st})
	m = step(t, m, tea.WindowSizeMsg{Width: w, Height: h})
	return keys(t, step(t, m, pollMsg{snap: takeSnapshot(st, shellNow), at: shellNow}), '4')
}

func TestPlanDraftFold(t *testing.T) {
	p := draftState(t, draftAsk("", ""))
	d := p.draft
	if d.file.Plan != "v0" || len(d.file.Tasks) != 4 || !d.buildOK || !strings.HasPrefix(d.build.Goal, "A private notes app") || d.ask == nil || d.ask.ID != draftAskID {
		t.Fatalf("draft %+v", d)
	}
	if p.loaded {
		t.Fatal("a draft alone made a plan loaded")
	}
	// A failed read keeps the draft; a read that finds none clears it.
	p.fold(planReads{polled: true, draftPolled: true, draftErr: errors.New("timeout")}, nil, nil, nil, nil)
	if !p.draft.has || !p.failed["draft"] || !p.draft.stale {
		t.Fatalf("a failed read: %+v %v", p.draft, p.failed)
	}
	p.fold(planReads{polled: true, draftPolled: true}, nil, nil, nil, nil)
	if p.draft.has {
		t.Fatal("the draft kept after a read that found none")
	}
	// A record whose file does not parse is shown as unreadable, never as rows.
	bad := draftRecord()
	bad.File = "{"
	p.fold(planReads{polled: true, draftPolled: true, draft: bad, hasDraft: true}, nil, nil, nil, nil)
	if !p.draft.has || p.draft.fileOK {
		t.Fatalf("an unparsable draft: %+v", p.draft)
	}
}

// The tab with the draft alone (§12.1): the DRAFT frame and banner, every
// row ◇ proposed, the person's steps ♙ you, the keys inert, and no toggle.
func TestPlanDraftTab(t *testing.T) {
	pinLocal(t)
	m := draftShell(t, draftAsk("", ""), 120, 40)
	screen := m.grid().plain()
	for _, w := range []string{"DRAFT v0", "DRAFT · inactive · awaiting typed=yes", "♙ ask " + draftAskID, "Notes API", "0/2",
		"◇ api-schema", "Schema and migrations", "coder", "go test ./store/...", "♙ you", "proposed tasks cannot be prioritised or marked done"} {
		if !strings.Contains(screen, w) {
			t.Fatalf("lacks %q:\n%s", w, screen)
		}
	}
	if strings.Contains(screen, "no plan loaded") {
		t.Fatalf("the draft not shown:\n%s", screen)
	}
	// + - and d do nothing on a draft, and say why.
	for _, k := range []rune{'+', '-', 'd'} {
		m2 := keys(t, m, kDown, k)
		if !strings.Contains(m2.ui.flash, "proposed tasks cannot be prioritised or marked done") || m2.ui.planDone {
			t.Errorf("%c: flash %q, planDone %v", k, m2.ui.flash, m2.ui.planDone)
		}
	}
	// Enter on the banner opens the ask; on a row, the task's page with its
	// check and the build sheet.
	first := draftShell(t, draftAsk("", ""), 120, 40) // fresh: the keys above moved the selection
	if first.lists.plan.Selected() != planTabDraftAsk {
		t.Fatalf("first selected %q, want the banner", first.lists.plan.Selected())
	}
	if p := keys(t, first, kEnter).rd.top(); p == nil || p.kind != ovAsk || p.key != draftAskID {
		t.Fatalf("enter on the banner: %+v", p)
	}
	row := keys(t, draftShell(t, draftAsk("", ""), 120, 40), kDown, kDown)
	if row.lists.plan.Selected() != planTabTask+"api-auth" {
		t.Fatalf("selected %q", row.lists.plan.Selected())
	}
	page := keys(t, row, kEnter)
	if p := page.rd.top(); p == nil || p.kind != ovPlanTask || p.key != planDraftPage+"api-auth" {
		t.Fatalf("enter on a row: %+v", p)
	}
	text := page.grid().plain()
	for _, w := range []string{"proposed", "scripts/check.sh auth", "api-schema", "Notes API", "foureyes", "BUILD.md", "A private notes app", "2 checks", "sharing, offline mode", "scripts/check.sh"} {
		if !strings.Contains(text, w) {
			t.Fatalf("the task page lacks %q:\n%s", w, text)
		}
	}
}

// After an answer (§12.3): the banner says what happens next.
func TestPlanDraftBannerByAnswer(t *testing.T) {
	pinLocal(t)
	for _, c := range []struct {
		choice, text, want string
	}{
		{"yes", "", "approved: master loads it"},
		{"no", "", "the architect is revising it"},
		{"", "drop the web client", "the architect is revising it"},
		{"later", "", "postponed (later)"},
	} {
		screen := draftShell(t, draftAsk(c.choice, c.text), 120, 40).grid().plain()
		if !strings.Contains(screen, c.want) || strings.Contains(screen, "awaiting typed=yes") {
			t.Errorf("%s%s: lacks %q:\n%s", c.choice, c.text, c.want, screen)
		}
	}
	// An ask no longer read (swept, or replaced by a newer record): said, not guessed.
	a := draftAsk("", "")
	a.ID = "1-1"
	if screen := draftShell(t, a, 120, 40).grid().plain(); !strings.Contains(screen, "ask "+draftAskID+" not found") {
		t.Errorf("a missing ask:\n%s", screen)
	}
}

// The mock-ups of §12.4 as goldens: 160, 120 and 80 columns.
func TestPlanDraftGoldens(t *testing.T) {
	pinLocal(t)
	for _, c := range []struct {
		name string
		w    int
	}{{"plan-draft-160x34.txt", 160}, {"plan-draft-120x34.txt", 120}, {"plan-draft-80x34.txt", 80}} {
		m := draftShell(t, draftAsk("", ""), c.w, 34)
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

// Proposed rows are muted and italic (the person's answer to Q1).
func TestPlanDraftRowsAreItalic(t *testing.T) {
	p := draftState(t, draftAsk("", ""))
	l := draftRow(p.draft, p.draft.file.Tasks[0], false, 120, TierWide, draftColsOf(p.draft, 120, TierWide))
	italic := false
	for _, s := range l {
		if strings.Contains(s.Text, "Schema") {
			italic = s.Italic && s.Role == RoleMuted
		}
	}
	if !italic {
		t.Fatalf("row %+v", l)
	}
	if st := th.termStyle(cellStyle{Role: RoleMuted, Italic: true}); func() bool { _, _, a := st.Decompose(); return a&attrItalic == 0 }() {
		t.Fatal("cellStyle Italic not carried to the style")
	}
	_ = plan.Person
}

// draftFake is planFake with the draft's read, counted like the others.
type draftFake struct {
	*planFake
	draft *bus.PlanDraft
	fail  bool
}

func (f *draftFake) PlanDraft(context.Context) (bus.PlanDraft, bool, error) {
	f.n("PlanDraft")
	if f.fail {
		return bus.PlanDraft{}, false, errors.New("timeout")
	}
	if f.draft == nil {
		return bus.PlanDraft{}, false, nil
	}
	return *f.draft, true, nil
}

// The poller reads the draft on the plan's tick (the same cadence and
// error rule), keeps it between, and resolves its ask from every tick's
// asks (§12).
func TestPlanDraftPolled(t *testing.T) {
	rec := draftRecord()
	f := &draftFake{planFake: newPlanFake(false), draft: &rec}
	f.asks = []bus.Ask{draftAsk("", "")}
	st := newPlanShared()
	pollOnce(context.Background(), f, st, 1)
	if f.calls["PlanDraft"] != 1 || !st.plan.draft.has || st.plan.draft.ask == nil || st.plan.loaded {
		t.Fatalf("calls %v, draft %+v", f.calls, st.plan.draft)
	}
	f.calls = map[string]int{}
	f.asks = []bus.Ask{draftAsk("yes", "")}
	pollOnce(context.Background(), f, st, 2) // a light tick: no draft read, the ask read again
	if f.calls["PlanDraft"] != 0 || !st.plan.draft.has {
		t.Fatalf("light tick: calls %v, draft %+v", f.calls, st.plan.draft)
	}
	if text, _ := draftBanner(st.plan.draft); text != "approved: master loads it" {
		t.Fatalf("the ask's answer not followed: %q", text)
	}
	f.fail = true
	pollOnce(context.Background(), f, st, 1)
	if !st.plan.draft.has || !st.plan.draft.stale {
		t.Fatalf("a failed read: %+v", st.plan.draft)
	}
	f.fail, f.draft = false, nil
	pollOnce(context.Background(), f, st, 1)
	if st.plan.draft.has {
		t.Fatal("the draft kept once its record is gone (master's load deleted it)")
	}
}

// The narrow tier (§12.4, 80 columns there): no check column and no strip;
// Enter opens the task's page, with its check and the build sheet.
func TestPlanDraftNarrow(t *testing.T) {
	pinLocal(t)
	st := &shared{agents: map[string]*agentState{}, person: "charlie", asks: []bus.Ask{draftAsk("", "")}}
	st.plan = draftState(t, draftAsk("", ""))
	m := newShell(shellConfig{project: "demo", self: "charlie", st: st})
	m = step(t, m, tea.WindowSizeMsg{Width: 60, Height: 30})
	m = keys(t, step(t, m, pollMsg{snap: takeSnapshot(st, shellNow), at: shellNow}), '6')
	if m.layout.Tier != TierNarrow || m.layout.Active != PanelPlan {
		t.Fatalf("tier %v active %v", m.layout.Tier, m.layout.Active)
	}
	screen := m.grid().plain()
	if !strings.Contains(screen, "◇ api-schema") || strings.Contains(screen, "go test ./store/...") || !strings.Contains(screen, "enter task (check, BUILD.md)") {
		t.Fatalf("narrow:\n%s", screen)
	}
}

// A re-draft into a new ask, read on a tick whose asks read failed, never
// pairs the new record with the old ask's answer (reviewer-codex on c1):
// the ask is unresolved until an asks read succeeds.
func TestPlanDraftNewAskWithAFailedAsksRead(t *testing.T) {
	p := draftState(t, draftAsk("yes", "")) // ask A, answered yes
	if text, _ := draftBanner(p.draft); text != "approved: master loads it" {
		t.Fatalf("A: %q", text)
	}
	next := draftRecord()
	next.Ask = "1795909999999-0" // the same bytes (same qid), asked again as B
	p.fold(planReads{polled: true, draftPolled: true, draft: next, hasDraft: true}, nil, nil, nil, errors.New("timeout"))
	if p.draft.ask != nil {
		t.Fatalf("B's record paired with ask %s", p.draft.ask.ID)
	}
	if text, waiting := draftBanner(p.draft); strings.Contains(text, "approved") || waiting || !strings.Contains(text, "not read yet") {
		t.Fatalf("B unresolved: %q %v", text, waiting)
	}
	// The same record and ask, the asks read failing: the ask read before is kept.
	q := draftState(t, draftAsk("", ""))
	q.fold(planReads{polled: true, draftPolled: true, draft: draftRecord(), hasDraft: true}, nil, nil, nil, errors.New("timeout"))
	if q.draft.ask == nil || q.draft.ask.ID != draftAskID {
		t.Fatalf("the same ask not kept: %+v", q.draft.ask)
	}
	// B's ask read: resolved.
	b := draftAsk("", "")
	b.ID = next.Ask
	p.fold(planReads{}, nil, nil, []bus.Ask{b}, nil)
	if p.draft.ask == nil || p.draft.ask.ID != next.Ask {
		t.Fatalf("B not resolved once read: %+v", p.draft.ask)
	}
}
