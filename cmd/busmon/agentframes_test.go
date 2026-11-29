package main

import (
	"fmt"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/netbja/agent-bus-monitor/termhost/fake"
)

// agentFramesShell is the fixture at w x h with foureyes' page open on a
// terminal of 80 numbered lines, read once.
func agentFramesShell(t *testing.T, w, h int) Model {
	t.Helper()
	m := fixtureShell(t, w, h)
	host := fake.New()
	tm := startTerm(t, host, m.cfg.project, "foureyes")
	var ls []string
	for i := 1; i <= 80; i++ {
		ls = append(ls, fmt.Sprintf("row %02d", i))
	}
	host.SetScreen(tm.ID, ls...)
	m.cfg.terms = host
	msg, ok := m.pushAgent("foureyes")().(termViewMsg)
	if !ok || !msg.view.found {
		t.Fatalf("read %+v", msg)
	}
	next, _ := m.Update(msg)
	return next.(Model)
}

// plainRowOf is the index of the first screen row holding s, -1 when none.
func plainRowOf(rows []string, s string) int {
	for i, r := range rows {
		if strings.Contains(r, s) {
			return i
		}
	}
	return -1
}

// The agent page is two frames (agent-detail-frames §1): the terminal on
// top, about 60 % of the rows, its last line on the frame's last row; Info
// under it with the status message and the facts.
func TestAgentPageIsTwoFrames(t *testing.T) {
	for _, size := range [][2]int{{120, 40}, {200, 60}} {
		m := agentFramesShell(t, size[0], size[1])
		rows := strings.Split(m.grid().plain(), "\n")
		last, info := plainRowOf(rows, "row 80"), plainRowOf(rows, " Info ")
		if last < 0 || info != last+2 { // the screen's bottom border, then Info's top border
			t.Fatalf("%v: row 80 at %d, Info at %d:\n%s", size, last, info, strings.Join(rows, "\n"))
		}
		r := m.readerRect()
		if top := info - r.Y; top < r.H*55/100 || top > r.H*65/100 {
			t.Errorf("%v: the screen frame is %d of %d rows", size, top, r.H)
		}
		if plainRowOf(rows[info:], "Status message") < 0 || plainRowOf(rows[:info], "Status message") >= 0 {
			t.Errorf("%v: the status message is not in Info", size)
		}
		if plainRowOf(rows[:info], "t attaches") < 0 {
			t.Errorf("%v: the screen frame does not say t attaches", size)
		}
	}
}

// Each frame scrolls on its own: Info has the focus first; tab gives it to
// the screen, whose k shows the line before at its bottom, and j back; the
// other frame never moves.
func TestAgentFramesScrollApart(t *testing.T) {
	m := agentFramesShell(t, 120, 40)
	p := m.rd.top()
	if p.focusScreen {
		t.Fatal("the screen has the focus at open")
	}
	m, _ = pressCmd(t, m, 'j')
	if p = m.rd.top(); p.top != 1 || p.screenUp != 0 {
		t.Fatalf("j in Info: top %d, screen %d", p.top, p.screenUp)
	}
	m, _ = pressCmd(t, m, tea.Key{Code: tea.KeyTab})
	if p = m.rd.top(); !p.focusScreen {
		t.Fatal("tab does not give the screen the focus")
	}
	m, _ = pressCmd(t, m, 'k')
	rows := strings.Split(m.grid().plain(), "\n")
	if last, info := plainRowOf(rows, "row 79"), plainRowOf(rows, " Info "); last < 0 || info != last+2 || plainRowOf(rows, "row 80") >= 0 {
		t.Fatalf("k on the screen: row 79 at %d, Info at %d:\n%s", last, info, strings.Join(rows, "\n"))
	}
	if p = m.rd.top(); p.top != 1 {
		t.Fatalf("Info moved with the screen: top %d", p.top)
	}
	m, _ = pressCmd(t, m, 'j')
	m, _ = pressCmd(t, m, 'j') // past the tail: it stays there
	if p = m.rd.top(); p.screenUp != 0 {
		t.Fatalf("j back: screen %d", p.screenUp)
	}
	m, _ = pressCmd(t, m, tea.Key{Code: tea.KeyTab})
	if p = m.rd.top(); p.focusScreen {
		t.Fatal("tab again does not give Info the focus")
	}
}

// The goldens of the two frames, dark, at 80x24, 120x40 and 200x60.
func TestAgentFramesGoldens(t *testing.T) {
	pinLocal(t)
	for _, size := range [][2]int{{80, 24}, {120, 40}, {200, 60}} {
		withPalette(t, "dark", false, 1<<24)
		m := agentFramesShell(t, size[0], size[1])
		m.paint = newPainter(th)
		checkGolden(t, fmt.Sprintf("agent-frames-%dx%d-dark.txt", size[0], size[1]), m.grid().plain()+"\n")
	}
}

// A page too short for both frames is one body, its Screen section first,
// as before (80x24: the reader has 8 rows).
func TestAgentPageTooShortIsOneBody(t *testing.T) {
	m := agentFramesShell(t, 80, 24)
	if m.framesFit() {
		t.Fatalf("80x24 fits both frames (reader %+v)", m.readerRect())
	}
	plain := m.grid().plain()
	if !strings.Contains(plain, "Screen") || !strings.Contains(plain, "row 01") || strings.Contains(plain, " Info ") {
		t.Fatalf("not one body with its Screen first:\n%s", plain)
	}
	if p := m.rd.top(); p.screen != nil {
		t.Fatal("a screen frame kept where none fits")
	}
}
