package main

import (
	"strings"
	"testing"
	"time"

	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/plan"
)

// board-plan-refinements §5: one diagnosis, the Board's for the project and
// the Plan's for the plan, through takeSnapshot and both views. The same
// tasks give the same sentence; the Plan's carries its scope.

// diagShared is bnShared's project with a plan: ta in review (the board's
// request ta, its plan row joined by its board field), x waiting on it,
// free ready.
func diagShared(t *testing.T, req string, ta plan.State) *shared {
	t.Helper()
	st := bnShared(t, req)
	row := boardRow("ta", ta, "coder")
	row.Task.Board = "ta"
	st.plan = boardPlan(row, boardRow("x", plan.Upcoming, "coder", "ta"), boardRow("free", plan.Upcoming, "coder"))
	return st
}

// freshGate opens a gate on reviewer for ta, its terminal seen now.
func freshGate(st *shared, reviewer, state string) {
	gateOn(st, reviewer, state, "ta")
	st.agents[reviewer].obsAt, st.agents[reviewer].obsState = shellNow, "idle"
}

// diagLines are the Board's first row and the Plan's diagnosis row, drawn
// from st at at, with board.stall_after stall.
func diagLines(t *testing.T, st *shared, at time.Time, stall time.Duration) (board, plan string) {
	t.Helper()
	m := fixtureShell(t, 140, 45)
	m.cfg.settings.StallAfter = stall
	m = step(t, m, pollMsg{snap: takeSnapshot(st, at), at: at})
	m.now = at
	m = keys(t, m, '1')
	board = topText(m)
	m = keys(t, m, '2')
	// The Plan draws the Board's diagnosis (redesign build plan §5.1), and the
	// attention banner for a stall of its own that line does not say
	// (board-v3-plan §5.2).
	d := planDiagnosis(m.diagInputOf())
	planSt := planStall(m.diagInputOf()) // the banner's source: a stall, whatever outranks it
	in := m.diagInputOf()
	if say := diagText(boardDiagnosis(in)); in.plan.loaded && say != "" && !strings.Contains(m.grid().plain(), say) {
		t.Fatalf("the Plan does not draw the Board's %q:\n%s", say, m.grid().plain())
	}
	stalls := planSt.Cause == "Stalled" && boardDiagnosis(in).Cause != "Stalled"
	banner := ""
	for _, l := range strings.Split(m.grid().plain(), "\n") {
		if i := strings.Index(l, GlyphWarn+" v0.29 · "); i >= 0 {
			banner = l[i:]
		}
	}
	if stalls != (banner != "") || d.Cause == "Stalled" && planSt.Cause != "Stalled" {
		t.Fatalf("the Plan's diagnosis %q, its stall %q, its banner %q: a banner for a stall the first line does not say", d.Cause, planSt.Cause, banner)
	}
	return board, strings.TrimRight(diagLine(d, 400).text(), " ")
}

func TestDiagnosisBoardAndPlanAlike(t *testing.T) {
	pinLocal(t)
	for _, c := range []struct {
		name  string
		st    func(t *testing.T) *shared
		stall time.Duration
		want  string
	}{
		{"no reviewer dispatched", func(t *testing.T) *shared { return diagShared(t, "coder/review", plan.InReview) }, 0,
			"No eligible reviewer · ta title ta: review asked, no reviewer dispatched · 1 task wait behind it · w nudge coder"},
		{"reviewing, a fresh reviewer holding the gate", func(t *testing.T) *shared {
			st := diagShared(t, "coder/review", plan.InReview)
			freshGate(st, "foureyes", "idle")
			return st
		}, 0, "Reviewing · 1 with foureyes, oldest 3h · 1 task wait behind it"},
		{"busy and unknown reviewers", func(t *testing.T) *shared {
			st := diagShared(t, "coder/review", plan.InReview)
			freshGate(st, "foureyes", "working")
			st.agents["foureyes"].gates = map[string]string{"g-other": bus.FormatGateMeta("coder2", "other", "review other")} // its gate is another task's
			gateOn(st, "reviewer-codex", "idle", "ta")                                                                        // never observed
			return st
		}, 0, "No eligible reviewer · ta title ta waits for reviewer-codex (unknown) · 1 task wait behind it · w nudge reviewer-codex"}, // foureyes holds no gate on ta: not an expected reviewer
		{"a stall: no progress past the threshold", func(t *testing.T) *shared {
			st := diagShared(t, "coder/accepted", plan.InProgress)
			st.agents["coder"] = &agentState{state: "working", lastSeen: shellNow.Add(-20 * time.Minute), registered: true}
			return st
		}, 2 * time.Hour, "Stalled · ta title ta no progress for 3h · last activity coder 20m ago · 1 task wait behind it · w nudge coder"},
	} {
		t.Run(c.name, func(t *testing.T) {
			board, planLine := diagLines(t, c.st(t), shellNow, c.stall)
			if c.want != "" && board != c.want {
				t.Fatalf("the Board's line\n %q, want\n %q", board, c.want)
			}
			// The same sentence, the scope before it (diagLines checks that
			// the Plan draws the Board's).
			if board == "" || "v0.29 · "+board != planLine {
				t.Fatalf("the Plan's line\n %q, the Board's\n %q", planLine, board)
			}
		})
	}
}

// P1 (§5.2): six reviews whose gates opened 5 minutes ago are progress,
// not a stall, though the requests are hours old; with no progress past
// the threshold they read stalled; approved and queued, next to land.
func TestDiagnosisP1Sequence(t *testing.T) {
	pinLocal(t)
	six := func() *shared {
		st := bnShared(t, "coder/review", "coder/review", "coder/review", "coder/review", "coder/review", "coder/review")
		gates := map[string]string{}
		for i, task := range []string{"ta", "tb", "tc", "td", "te", "tf"} {
			gates[msID(shellNow.Add(-5*time.Minute-time.Duration(i)*time.Second))] = bus.FormatGateMeta("coder", task, "review "+task)
		}
		st.agents["foureyes"] = &agentState{state: "idle", gated: 6, gates: gates, stateAt: shellNow, lastSeen: shellNow, registered: true,
			obsAt: shellNow, obsState: "idle"}
		return st
	}
	if board, _ := diagLines(t, six(), shellNow, 2*time.Hour); board != "Reviewing · 6 with foureyes, oldest 8h" {
		t.Fatalf("six reviews, gates 5 minutes old: %q", board)
	}
	later := shellNow.Add(3 * time.Hour)
	if board, _ := diagLines(t, six(), later, 2*time.Hour); !strings.HasPrefix(board, "Stalled · ") || !strings.Contains(board, "no progress for 3h") {
		t.Fatalf("three hours on, no progress: %q", board)
	}
	st := six()
	st.agents["foureyes"].gates, st.agents["foureyes"].gated = nil, 0
	for i, task := range []string{"ta", "tb", "tc", "td", "te", "tf"} {
		e := st.board[task]
		e.State = "done"
		st.board[task] = e
		st.mergeQ.Items = append(st.mergeQ.Items, bus.MergeItem{Head: strings.Repeat(string(rune('a'+i)), 40), Subjects: []string{task}, Mergeable: true, Branch: "coder/" + task})
	}
	st.mergeQRead = true
	st.requests = boardRequests(st.board)
	if board, _ := diagLines(t, st, later, 2*time.Hour); board != "Waits on you · coder needs a merge · m" {
		t.Fatalf("approved and queued, mergeable: the person's merge first: %q", board)
	}
	for i := range st.mergeQ.Items { // not mergeable yet: nothing for the person, next to land
		st.mergeQ.Items[i].Mergeable, st.mergeQ.Items[i].Reasons = false, []string{"CI not read"}
	}
	if board, _ := diagLines(t, st, later, 2*time.Hour); board != "Next to land · 6" {
		t.Fatalf("approved and queued, CI not read: %q", board)
	}
}

// The Plan's scope is the plan's tasks only (§5.1): an item on a task
// outside the plan makes the Board's line a human dependency, while the
// Plan reads its reviewer as awaiting approval; and a working reviewer
// whose gates include another task's reads busy.
func TestDiagnosisPlanScopeAndReviewerStates(t *testing.T) {
	pinLocal(t)
	st := diagShared(t, "coder/review", plan.InReview)
	freshGate(st, "foureyes", "idle")
	st.asks = append(st.asks, bus.Ask{ID: msID(shellNow.Add(-time.Minute)), From: "foureyes", Title: "which width?", Task: "outside", State: "open", Questions: []bus.AskQuestionState{{}}})
	board, planLine := diagLines(t, st, shellNow, 0)
	// foureyes's ask names no Board task: master's chat's card, no Board card (board-redesign §3.1);
	// the Board says what the Plan says, foureyes awaiting the person's answer.
	if !strings.HasPrefix(board, "No eligible reviewer · ta title ta waits for foureyes (awaiting approval)") {
		t.Fatalf("the Board: %q", board)
	}
	if !strings.HasPrefix(planLine, "v0.29 · No eligible reviewer · ta title ta waits for foureyes (awaiting approval)") {
		t.Fatalf("the Plan: %q", planLine)
	}

	st = diagShared(t, "coder/review", plan.InReview)
	freshGate(st, "foureyes", "working")
	st.agents["foureyes"].gates["g-elsewhere"] = bus.FormatGateMeta("coder2", "elsewhere", "review elsewhere")
	st.agents["foureyes"].gated = 2
	if _, planLine = diagLines(t, st, shellNow, 0); !strings.HasPrefix(planLine, "v0.29 · No eligible reviewer · ta title ta waits for foureyes (busy)") {
		t.Fatalf("the Plan, a busy reviewer: %q", planLine)
	}
	st = diagShared(t, "coder/review", plan.InReview)
	freshGate(st, "foureyes", "working") // working, its one gate this task's: reviewing it
	if _, planLine = diagLines(t, st, shellNow, 0); !strings.HasPrefix(planLine, "v0.29 · Reviewing · 1 with foureyes") {
		t.Fatalf("the Plan, a reviewer working on this review: %q", planLine)
	}
}

// A verdict is progress for any card, a plan task or not (foureyes on
// board-plan-c r1, §5.2): a request in review whose request is 3h old and
// whose verdict came a minute ago is not stalled. The ledger is read
// while a plan is loaded.
func TestDiagnosisVerdictIsProgress(t *testing.T) {
	pinLocal(t)
	st := bnShared(t, "coder/review")
	st.plan = boardPlan(boardRow("free", plan.Upcoming, "coder")) // ta is not a plan task
	stalled, _ := diagLines(t, st, shellNow, 2*time.Hour)
	if !strings.HasPrefix(stalled, "Stalled · ta") {
		t.Fatalf("fixture: no verdict, 3h old: %q", stalled)
	}
	st.plan.ledger = map[string][]bus.Verdict{"ta": {{Subject: "ta", Reviewer: "foureyes", Decision: "reject", TS: shellNow.Add(-time.Minute).UnixMilli()}}}
	if board, _ := diagLines(t, st, shellNow, 2*time.Hour); strings.HasPrefix(board, "Stalled") {
		t.Fatalf("a verdict a minute ago: %q", board)
	}
}
