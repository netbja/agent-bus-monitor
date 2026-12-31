package main

import (
	"slices"
	"strings"
	"testing"
)

// openedShell is a w x h screen on "at work", an agent opened, its three
// lines drawn.
func openedShell(t *testing.T, w, h int) Model {
	t.Helper()
	snap := queueSnap(nil) // cards in the Board's columns
	snap.pause, snap.agents, snap.pilot = nil, stripAgents(), ""
	m := keys(t, step(t, stripShell(t, w, h, nil), pollMsg{snap: snap, at: shellNow}), 'E', 'g', kUp, kEnter)
	if !openedDrawn(m) {
		t.Fatalf("no agent is open:\n%s", m.grid().plain())
	}
	return m
}

func openedDrawn(m Model) bool {
	s := m.grid().plain()
	return strings.Contains(s, "Write to it") || strings.Contains(s, "In this state for") || strings.Contains(s, "Its whole page")
}

// An opened agent's lines and buttons are drawn while the strip has the
// keyboard: each way out of it closes them, and the page has its rows back.
func TestLeavingTheStripClosesTheAgent(t *testing.T) {
	for _, c := range []struct {
		name  string
		leave func(m Model) Model
		to    PanelID
	}{
		{"tab", func(m Model) Model { return keys(t, m, kTab) }, PanelNow},
		{"1", func(m Model) Model { return keys(t, m, '1') }, PanelNow},
		{"2", func(m Model) Model { return keys(t, m, '2') }, PanelPlan},
		{"3", func(m Model) Model { return keys(t, m, '3') }, PanelActivity},
		{"a click on a tab", func(m Model) Model {
			y := m.layout.Lower.Y
			l := screenLine(m, y)
			return clickAt(t, m, Width(l[:strings.Index(l, "2 Plan")]), y)
		}, PanelPlan},
		{"a click in the page", func(m Model) Model {
			r := m.layout.Lower
			return clickAt(t, m, r.X+r.W/2, r.Y+r.H-3)
		}, PanelNow},
	} {
		t.Run(c.name, func(t *testing.T) {
			m := openedShell(t, 236, 60)
			sel, page := m.lists.agents.Selected(), m.layout.Lower
			m = c.leave(m)
			if m.ui.focus != c.to {
				t.Fatalf("focus %v, want %v", m.ui.focus, c.to)
			}
			if m.ui.agentOpen != "" || openedDrawn(m) {
				t.Errorf("%q is still open:\n%s", m.ui.agentOpen, m.grid().plain())
			}
			if l := m.layout.Lower; l.Y != page.Y-agentOpenRows || l.H != page.H+agentOpenRows {
				t.Errorf("the page has %+v, had %+v", l, page)
			}
			if m.lists.agents.Selected() != sel || !slices.Contains(listedAgents(m), sel) {
				t.Errorf("%s lost its row or the selection: %q", sel, m.lists.agents.Selected())
			}
		})
	}
}

// The click that leaves the strip acts on what was drawn under the pointer,
// not on what the closing agent moves there.
func TestTheClickThatLeavesTheStripHitsWhatIsDrawn(t *testing.T) {
	m := openedShell(t, 236, 60)
	type spot struct {
		key  string
		x, y int
	}
	var spots []spot // a point of each card drawn
	r := m.layout.Lower
	in := Rect{r.X + 1, r.Y + 1, r.W - 2, r.H - 2}
	for y := in.Y; y < in.Y+in.H; y++ {
		for x := in.X; x < in.X+in.W; x++ {
			_, key, mark, ok := m.boardAt(in, x, y)
			if ok && !mark && key != "" && !strings.HasPrefix(key, nowGroupKey) && !slices.ContainsFunc(spots, func(s spot) bool { return s.key == key }) {
				spots = append(spots, spot{key, x, y})
			}
		}
	}
	if len(spots) < 2 {
		t.Fatalf("%d cards drawn, want two at least:\n%s", len(spots), m.grid().plain())
	}
	for _, s := range spots {
		n := clickAt(t, openedShell(t, 236, 60), s.x, s.y)
		if got := n.lists.now.Selected(); got != s.key {
			t.Errorf("a click on %q selects %q", s.key, got)
		}
		if openedDrawn(n) {
			t.Errorf("a click on %q leaves the agent open", s.key)
		}
	}
	m = keys(t, openedShell(t, 236, 60), '3', 'g', kUp, kEnter) // Activity's rows, by the list's own hit test
	if !openedDrawn(m) {
		t.Fatal("no agent is open over Activity")
	}
	act := &m.lists.activity
	y, want := 0, ""
	for at := act.rect.Y + 1; at < act.rect.Y+act.rect.H-1 && want == ""; at++ { // a row not selected yet
		if i, ok := act.itemAt(act.rect.X+4, at); ok && act.items[i].Selectable && act.items[i].Key != act.Selected() {
			y, want = at, act.items[i].Key
		}
	}
	if want == "" {
		t.Fatalf("no row of Activity to click:\n%s", m.grid().plain())
	}
	if n := clickAt(t, m, act.rect.X+4, y); n.lists.activity.Selected() != want || openedDrawn(n) {
		t.Errorf("a click on Activity's %q selects %q, agent open %v", want, n.lists.activity.Selected(), openedDrawn(n))
	}
}

// The chat beside the page takes the keyboard: the strip has it no more. A
// click in the chat that leaves the keyboard to the strip closes nothing.
func TestTheChatClosesTheAgent(t *testing.T) {
	m := keys(t, openedShell(t, 236, 60), 'w')
	if !m.chatTyping() || openedDrawn(m) {
		t.Fatalf("w: chat typing %v, agent open %v", m.chatTyping(), openedDrawn(m))
	}
	m = keys(t, openedShell(t, 236, 60), 'c')
	if m.ui.beside == nil || m.ui.focus != PanelAgents || !openedDrawn(m) {
		t.Fatalf("c: beside %v focus %v open %v, want the chat drawn, the strip with the keyboard", m.ui.beside != nil, m.ui.focus, openedDrawn(m))
	}
	_, tr, _, in := m.chatZones(m.ui.beside)
	x, thread, input := tr.X+2, tr.Y+1, in.Y
	m = clickAt(t, m, x, thread)
	if m.chatTyping() || !openedDrawn(m) {
		t.Errorf("a click in the thread: chat typing %v, agent open %v", m.chatTyping(), openedDrawn(m))
	}
	if m = clickAt(t, m, x, input); !m.chatTyping() || openedDrawn(m) {
		t.Errorf("a click in the input: chat typing %v, agent open %v", m.chatTyping(), openedDrawn(m))
	}
}

// With the keyboard in the strip nothing closes it: a poll, its page and
// back, the wheel over the page.
func TestTheAgentStaysOpenInTheStrip(t *testing.T) {
	m := openedShell(t, 236, 60)
	if m = step(t, m, pollMsg{snap: m.snap, at: shellNow}); !openedDrawn(m) {
		t.Error("a poll closed it")
	}
	if m = keys(t, m, 'v', kEsc); m.rd.open() || !openedDrawn(m) {
		t.Errorf("its page and back: page open %v, agent open %v", m.rd.open(), openedDrawn(m))
	}
	r := m.layout.Lower
	if m = wheelAt(t, m, r.X+5, r.Y+5, false); !openedDrawn(m) {
		t.Error("the wheel over the page closed it")
	}
}
