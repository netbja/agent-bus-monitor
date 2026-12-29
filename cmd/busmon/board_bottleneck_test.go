package main

import (
	"strings"
	"testing"
	"time"

	"github.com/netbja/agent-bus-monitor/bus"
)

// Board round 2, point 3, as the plan matrix's shared stuckLine (§2.1 line
// 2): one line under the Board's title, the first rule that holds. Every
// case goes through takeSnapshot and the view.

// bnShared is a project whose board holds the given tracked requests, each
// "owner/state", named ta, tb… and 3h, 4h… old.
func bnShared(t *testing.T, reqs ...string) *shared {
	t.Helper()
	st := newShared("charlie", busmonSettings{})
	st.pilot = "master"
	st.lastPollAt = shellNow // polled: what the poll reads is read
	st.mergeQ, st.mergeQRead = bus.MergeQueueRecord{ItemsAt: shellNow.UnixMilli()}, true
	st.agents["master"] = &agentState{state: "working", stateAt: shellNow, lastSeen: shellNow, registered: true}
	st.board = map[string]bus.BoardEntry{}
	for i, r := range reqs {
		owner, state, _ := strings.Cut(r, "/")
		at := shellNow.Add(-time.Duration(3+i) * time.Hour)
		st.board["t"+string(rune('a'+i))] = bus.BoardEntry{Owner: owner, State: state, Updated: at.Unix(), Request: &bus.RequestInfo{
			ID: msID(at), From: "master", Target: owner, CreatedAt: at.UnixMilli(), AcceptedAt: at.UnixMilli()}}
	}
	st.requests = boardRequests(st.board)
	return st
}

// gateOn opens a gate on reviewer for task, its state given.
func gateOn(st *shared, reviewer, state, task string) {
	st.agents[reviewer] = &agentState{state: state, gated: 1, stateAt: shellNow, lastSeen: shellNow, registered: true,
		gates: map[string]string{"g-" + task: bus.FormatGateMeta("coder", task, "review "+task)}}
}

// bnScreen is the Board drawn from st, and the diagnosis over its columns: the
// For you line when there is none.
func bnScreen(t *testing.T, st *shared) (Model, string) {
	t.Helper()
	m := step(t, fixtureShell(t, 200, 45), pollMsg{snap: takeSnapshot(st, shellNow), at: shellNow})
	m = keys(t, m, '1')
	return m, topText(m)
}

// topText is the diagnosis the Board draws, the For you line when there is none:
// the first row over the columns that is not master's sentence.
func topText(m Model) string {
	in := m.layout.Lower
	rows := strings.Split(m.grid().plain(), "\n")[in.Y+1:]
	for i := range m.boardV.top {
		if l := strings.Trim(rows[i], "│ "); l != "" && !strings.HasPrefix(l, m.masterName()+":") && !strings.HasPrefix(l, m.masterName()+" "+GlyphUnread) {
			return l
		}
	}
	return ""
}

// TestStuckLine's cases moved to TestDiagnoseCauses (the rules), and
// TestDiagnosisBoardAndPlanAlike (through the views), when §5's diagnosis
// replaced the Stuck line's rules (board-plan-refinements §1.4 conflict 4).

// No task: no line, the For you line first. (A blocked task
// alone is a cause now: §5.1's cause 2.)
func TestStuckLineNone(t *testing.T) {
	pinLocal(t)
	m, first := bnScreen(t, bnShared(t))
	if s := m.grid().plain(); strings.Contains(s, "Blocked ·") || strings.Contains(s, "Moving ·") || first != "Nothing waits for you" {
		t.Fatalf("a line drawn, or the For you line lost: %q", first)
	}
}

// A click under the line still lands on the card it draws; one on the line
// selects nothing.
func TestStuckLineClickUnderIt(t *testing.T) {
	pinLocal(t)
	m, _ := bnScreen(t, bnShared(t, "coder/review", "coder2/review"))
	in := Rect{m.layout.Lower.X + 1, m.layout.Lower.Y + 1, m.layout.Lower.W - 2, m.layout.Lower.H - 2}
	var rv boardColView
	for _, cv := range m.boardV.cols {
		if cv.col == boardReview {
			rv = cv
		}
	}
	x := in.X + rv.x + 2
	head := in.Y + m.boardV.y0() // the headers, under the rows over the columns
	if _, _, _, ok := m.boardAt(in, x, head-1); ok {
		t.Fatal("a click on the Stuck line selected something")
	}
	if _, key, _, ok := m.boardAt(in, x, head+1); ok && key != "" { // the rule under the header, one row lower for the line (foureyes r2)
		t.Fatalf("a click on the header's rule selected %q", key)
	}
	if c, key, _, ok := m.boardAt(in, x, head+2); !ok || c != boardReview || key != "" { // the spacer over the first card: the column, no card
		t.Fatalf("a click on the first spacer gave %v %q %v", c, key, ok)
	}
	if c, key, _, ok := m.boardAt(in, x, head+5); !ok || c != boardReview || key != "" { // the spacer two cards share
		t.Fatalf("a click between two cards gave %v %q %v", c, key, ok)
	}
	c, key, _, ok := m.boardAt(in, x, head+3) // the line, the header, the rule, the spacer, then the first card
	if !ok || c != boardReview || key != rv.rows[0].key || key == "" {
		t.Fatalf("a click on the first card gave %v %q %v, want review %q", c, key, ok, rv.rows[0].key)
	}
}

// The Board draws inside its frame: with the plan drawer open the panel is
// shorter than the rows the fill gave the columns, and nothing of the Board
// is drawn on its bottom border or under it (foureyes, board-bottleneck r1).
func TestBoardStaysInsideItsFrame(t *testing.T) {
	for _, state := range []string{"plan+drawer"} { // p no longer opens a drawer under the Board: the Plan full screen hides it (r7 §B10.5)
		m := inState(t, fixtureShell(t, 140, 40), strings.TrimSuffix(state, "+drawer"))
		if strings.HasSuffix(state, "+drawer") { // the Board's own drawer, sized from the fill's rect (foureyes r2); the plan drawer that went over it is gone (r7 §B10.5)
			snap := shellFixture(shellNow)
			snap.planState = goldenPlan()
			m = step(t, fixtureShell(t, 140, 40), pollMsg{snap: snap, at: shellNow})
			if !m.selectCardKey("plan:drawer") {
				t.Fatal("no plan:drawer card")
			}
			if len(m.boardV.pane) == 0 {
				t.Fatalf("%s: no Board drawer drawn", state)
			}
		}
		fr := m.lists.now.rect
		lines := strings.Split(m.grid().plain(), "\n")
		bottom := []rune(lines[fr.Y+fr.H-1])
		if string(bottom[fr.X:fr.X+2]) != "╰─" {
			t.Errorf("%s: the Board's bottom border is drawn over: %q", state, string(bottom))
		}
		if below := lines[fr.Y+fr.H]; strings.Contains(below, "v page") {
			t.Errorf("%s: a card row under the Board's frame: %q", state, below)
		}
		for _, dl := range m.boardV.pane { // a drawer line's words on the border or under it (its rule looks like the border)
			words := strings.Trim(dl.text(), "─ ")
			for y := fr.Y + fr.H - 1; y < len(lines) && words != ""; y++ {
				if strings.Contains(lines[y], words) {
					t.Errorf("%s: the drawer's %q drawn at row %d, the frame ends at %d", state, words, y, fr.Y+fr.H-1)
				}
			}
		}
	}
}
