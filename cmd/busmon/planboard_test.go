package main

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/plan"
)

// home-inbox-drawer §4, step 2 (plan-board): one board for the Plan tab and
// the drawer (p, P), NOW · NEXT · LATER · DONE, the progress, a side panel.

func boardRow(id string, st plan.State, owner string, waitingOn ...string) plan.Row {
	return plan.Row{Task: plan.Task{ID: id, Title: "title " + id, Owner: owner}, State: st, WaitingOn: waitingOn}
}

func boardPlan(rows ...plan.Row) planState {
	f := plan.File{Plan: "v0.29", Goal: "the inbox"}
	for _, r := range rows {
		f.Tasks = append(f.Tasks, r.Task)
	}
	return planState{loaded: true, file: f, rows: rows, rec: bus.PlanRecord{LoadedAt: shellNow.UnixMilli(), Commit: "abcdef0123"}}
}

func planShell(t *testing.T, w, h int) Model {
	t.Helper()
	st := &shared{agents: map[string]*agentState{}, person: "charlie"}
	st.plan = boardPlan(boardRow("w", plan.Waiting, plan.Person), boardRow("r", plan.InReview, "coder"), boardRow("d", plan.Done, "coder"))
	st.plan.rows[1].Verdict, st.plan.rows[1].PR = "approved", 338
	st.plan.in = plan.Inputs{Board: map[string]bus.BoardEntry{}}
	m := newShell(shellConfig{project: "demo", self: "charlie", st: st})
	m = step(t, m, tea.WindowSizeMsg{Width: w, Height: h})
	return step(t, m, pollMsg{snap: takeSnapshot(st, shellNow), at: shellNow})
}

// §9 Keys: the main screen's footer holds enter, T, p, F1 and F5 at the
// narrow width before any other key; p follows T.
func TestFooterKeepsPlanAfterTriage(t *testing.T) {
	f := footerHintsOn(ModeShell, PanelAgents, TierNarrow, 80, nil, nil).text() // For you's view is gone (board-redesign §6): a view with one key of its own
	for _, w := range []string{"enter", "T inbox", "p P plan", "F1", "F5"} {
		if !strings.Contains(f, w) {
			t.Errorf("narrow footer lacks %q: %q", w, f)
		}
	}
	if strings.Index(f, "p P plan") < strings.Index(f, "T inbox") {
		t.Errorf("p before T: %q", f)
	}
}

// foureyes on step 1 (home-inbox): the label with one decision reads
// "1 decide".
func TestForYouLabelOneDecide(t *testing.T) {
	if got := forYouLabel(queueStrip{decide: 1, merge: 1}); got != "1 decide "+GlyphNone+" 1 merge" {
		t.Errorf("label %q", got)
	}
}

// §7 The tour's Useful keys page names p, and a person who saw version 4
// sees it again.
func TestTourUsefulKeysNamesThePlanDrawer(t *testing.T) {
	for _, i := range pagesSince(tourBook, 4) {
		if tourBook[i].title == "Useful keys" {
			return
		}
	}
	t.Fatal("Useful keys (with p) is not shown again after version 4")
}

// planShellOf is the shell with plan p loaded, at w×h.
func planShellOf(t *testing.T, p planState, w, h int) Model {
	t.Helper()
	st := &shared{agents: map[string]*agentState{}, person: "charlie"}
	st.plan = p
	st.plan.in = plan.Inputs{Board: map[string]bus.BoardEntry{}}
	m := newShell(shellConfig{project: "demo", self: "charlie", st: st})
	m = step(t, m, tea.WindowSizeMsg{Width: w, Height: h})
	return step(t, m, pollMsg{snap: takeSnapshot(st, shellNow), at: shellNow})
}
