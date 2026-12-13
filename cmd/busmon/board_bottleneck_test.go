package main

import (
	"strings"
	"testing"
	"time"

	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/plan"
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

// bnScreen is the Board drawn from st: the panel's first inner row, and the
// row under it.
func bnScreen(t *testing.T, st *shared) (Model, string, string) {
	t.Helper()
	m := step(t, fixtureShell(t, 200, 45), pollMsg{snap: takeSnapshot(st, shellNow), at: shellNow})
	m = keys(t, m, '1')
	lines := strings.Split(m.grid().plain(), "\n")
	y := m.layout.Lower.Y + 1
	return m, strings.Trim(lines[y], "│ "), strings.Trim(lines[y+1], "│ ")
}

func TestStuckLine(t *testing.T) {
	pinLocal(t)
	for _, c := range []struct {
		name string
		st   func(t *testing.T) *shared
		want string
	}{
		{"review: its reviewers, the oldest, the idle ones", func(t *testing.T) *shared {
			st := bnShared(t, "coder/review", "coder2/review", "coder/accepted")
			gateOn(st, "foureyes", "idle", "ta")
			gateOn(st, "reviewer-codex", "working", "tb")
			return st
		}, "Stuck on review · 2 PRs wait for foureyes, reviewer-codex, oldest 4h · foureyes idle"},
		{"review: no gate open", func(t *testing.T) *shared {
			return bnShared(t, "coder/review", "coder/accepted", "coder2/accepted")
		}, "Stuck on review · 1 PR waits, no gate open, oldest 3h"},
		{"review: the tasks behind it, transitively, once each", func(t *testing.T) *shared {
			st := bnShared(t) // the plan's row alone: a request of the same name is a card of its own
			st.plan = boardPlan(boardRow("ta", plan.InReview, "coder"), boardRow("x", plan.Upcoming, "coder", "ta"),
				boardRow("y", plan.Upcoming, "coder", "x"), boardRow("z", plan.Upcoming, "coder", "ta", "x"), boardRow("free", plan.Upcoming, "coder"))
			return st
		}, "Stuck on review · 1 PR waits, no gate open · 3 tasks wait behind them"},
		{"review: a cycle behind it ends", func(t *testing.T) *shared {
			st := bnShared(t)
			st.plan = boardPlan(boardRow("ta", plan.InReview, "coder"), boardRow("c1", plan.Upcoming, "coder", "ta", "c2"),
				boardRow("c2", plan.Upcoming, "coder", "c1"))
			return st
		}, "Stuck on review · 1 PR waits, no gate open · 2 tasks wait behind them"},
		{"merge queue: next to land", func(t *testing.T) *shared {
			st := bnShared(t, "coder/accepted")
			st.mergeQ = bus.MergeQueueRecord{Items: []bus.MergeItem{
				{Head: "a" + strings.Repeat("0", 39), Subjects: []string{"one"}, Mergeable: true, Branch: "coder/one"},
				{Head: "b" + strings.Repeat("0", 39), Subjects: []string{"two"}, Reasons: []string{"CI not read"}, Branch: "coder/two"}}}
			st.mergeQRead = true
			st.plan = boardPlan(boardRow("free", plan.Upcoming, "coder"), boardRow("w", plan.Upcoming, "coder", "free"))
			return st
		}, "Next to land · 2 PRs in the merge queue · 1 task ready to start"},
		{"moving", func(t *testing.T) *shared {
			st := bnShared(t, "coder/accepted", "coder2/accepted", "coder/blocked")
			st.plan = boardPlan(boardRow("p", plan.Upcoming, "coder"), boardRow("q", plan.Upcoming, "coder"))
			return st
		}, "Moving · 2 in progress · 2 ready"},
	} {
		t.Run(c.name, func(t *testing.T) {
			m, first, second := bnScreen(t, c.st(t))
			if first != c.want {
				t.Fatalf("the Board's first row\n %q, want\n %q\n%s", first, c.want, m.grid().plain())
			}
			if !strings.HasPrefix(second, "For you") {
				t.Fatalf("the column headers are not under the line: %q", second)
			}
		})
	}
}

// Nothing moves and nothing waits: no line, the column headers first as
// before.
func TestStuckLineNone(t *testing.T) {
	pinLocal(t)
	m, first, _ := bnScreen(t, bnShared(t, "coder/blocked"))
	if s := m.grid().plain(); strings.Contains(s, "Stuck on") || strings.Contains(s, "Moving ·") || !strings.HasPrefix(first, "For you") {
		t.Fatalf("a line drawn, or the headers lost: %q", first)
	}
	if m.boardV.head != nil {
		t.Fatalf("head %v", m.boardV.head)
	}
}

// A click under the line still lands on the card it draws; one on the line
// selects nothing.
func TestStuckLineClickUnderIt(t *testing.T) {
	pinLocal(t)
	m, _, _ := bnScreen(t, bnShared(t, "coder/review", "coder2/review"))
	in := Rect{m.layout.Lower.X + 1, m.layout.Lower.Y + 1, m.layout.Lower.W - 2, m.layout.Lower.H - 2}
	var rv boardColView
	for _, cv := range m.boardV.cols {
		if cv.col == boardReview {
			rv = cv
		}
	}
	x := in.X + rv.x + 2
	if _, _, ok := m.boardAt(in, x, in.Y); ok {
		t.Fatal("a click on the Stuck line selected something")
	}
	if _, key, ok := m.boardAt(in, x, in.Y+2); ok && key != "" { // the rule under the header, one row lower for the line (foureyes r2)
		t.Fatalf("a click on the header's rule selected %q", key)
	}
	c, key, ok := m.boardAt(in, x, in.Y+3) // the line, the header, the rule, then the first card
	if !ok || c != boardReview || key != rv.rows[0].key || key == "" {
		t.Fatalf("a click on the first card gave %v %q %v, want review %q", c, key, ok, rv.rows[0].key)
	}
}

// The Board draws inside its frame: with the plan drawer open the panel is
// shorter than the rows the fill gave the columns, and nothing of the Board
// is drawn on its bottom border or under it (foureyes, board-bottleneck r1).
func TestBoardStaysInsideItsFrame(t *testing.T) {
	for _, state := range []string{"plan", "plan-groups", "plan+drawer"} {
		m := inState(t, fixtureShell(t, 140, 40), strings.TrimSuffix(state, "+drawer"))
		if strings.HasSuffix(state, "+drawer") { // the Board's own drawer, sized from the fill's rect (foureyes r2): open, then the plan drawer
			snap := shellFixture(shellNow)
			snap.planState = goldenPlan()
			m = step(t, fixtureShell(t, 140, 40), pollMsg{snap: snap, at: shellNow})
			if !m.selectCardKey("plan:drawer") {
				t.Fatal("no plan:drawer card")
			}
			m = keys(t, m, kEnter)
			if m.ui.now.drawer == "" {
				t.Fatalf("%s: enter opened no drawer", state)
			}
			m = keys(t, m, 'p')
			if len(m.boardV.drawer) == 0 {
				t.Fatalf("%s: the plan drawer closed the Board's", state)
			}
		}
		fr := m.lists.now.rect
		lines := strings.Split(m.grid().plain(), "\n")
		bottom := []rune(lines[fr.Y+fr.H-1])
		if string(bottom[fr.X:fr.X+2]) != "╰─" {
			t.Errorf("%s: the Board's bottom border is drawn over: %q", state, string(bottom))
		}
		if below := lines[fr.Y+fr.H]; strings.Contains(below, "enter open") {
			t.Errorf("%s: a card row under the Board's frame: %q", state, below)
		}
		for _, dl := range m.boardV.drawer { // a drawer line's words on the border or under it (its rule looks like the border)
			words := strings.Trim(dl.text(), "─ ")
			for y := fr.Y + fr.H - 1; y < len(lines) && words != ""; y++ {
				if strings.Contains(lines[y], words) {
					t.Errorf("%s: the drawer's %q drawn at row %d, the frame ends at %d", state, words, y, fr.Y+fr.H-1)
				}
			}
		}
	}
}
