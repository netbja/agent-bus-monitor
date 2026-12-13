package main

import (
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/netbja/agent-bus-monitor/termhost/fake"
)

// Board round 2 item 1, the person's answer to "Pas prêt": an agent whose
// screen is not ready and unchanged (the stuck screen, attention.ScreenStuck)
// is a For you card "may be waiting for you", with the last terminal lines
// read live from this machine's holder (memory only), and t attaches.

// waitShared is a project where coder's screen has stood unrecognised for
// 5 minutes, read just now.
func waitShared() *shared {
	now := shellNow
	st := newShared("charlie", busmonSettings{StuckAfter: 2 * time.Minute})
	st.pilot = "master"
	st.agents["master"] = &agentState{state: "working", stateAt: now, lastSeen: now, registered: true}
	st.agents["coder"] = &agentState{state: "working", stateAt: now, lastSeen: now, registered: true, pid: 10,
		obsState: "unknown", obsAt: now, obsSince: now.Add(-5 * time.Minute), obsScreenSince: now.Add(-5 * time.Minute), obsOwnPID: true}
	return st
}

// waitCard is the Board drawn from st with the fake holder h (nil: none on
// this machine), its terminal reads done: the For you column's text.
func waitCard(t *testing.T, st *shared, h *fake.Host) (Model, string) {
	t.Helper()
	m := fixtureShell(t, 200, 45)
	if h != nil {
		m.cfg.terms = h
	} else {
		m.cfg.terms = nil
	}
	m = step(t, m, pollMsg{snap: takeSnapshot(st, shellNow), at: shellNow})
	if cmd := m.readWaitScreens(); cmd != nil {
		m = step(t, m, cmd())
	}
	m = keys(t, m, '1')
	var col []string
	for _, cv := range m.boardV.cols {
		if cv.col == boardForYou {
			for _, r := range cv.rows {
				col = append(col, strings.TrimSpace(plainOf(r.line)))
			}
		}
	}
	return m, strings.Join(col, "\n")
}

func TestForYouWaitCardShowsTheTerminal(t *testing.T) {
	pinLocal(t)
	h := fake.New()
	tm := startTerm(t, h, "agent-bus-monitor", "coder")
	h.SetScreen(tm.ID, "Allow this command?", "  rm -rf build", "", "  1. Yes  2. No", "\x1b[31m> \x1b[0m", "")
	m, col := waitCard(t, waitShared(), h)
	for _, want := range []string{"may be waiting for you", "rm -rf build", "1. Yes  2. No", "t terminal"} {
		if !strings.Contains(col, want) {
			t.Fatalf("the For you card lacks %q:\n%s", want, col)
		}
	}
	if strings.Contains(col, "Allow this command?") { // the last 3 non-blank lines only
		t.Fatalf("more than the last 3 lines:\n%s", col)
	}
	if strings.ContainsRune(col, '\x1b') {
		t.Fatalf("a control byte reached the card:\n%q", col)
	}
	if v, ok := m.ui.waitScreens["coder"]; !ok || !v.found {
		t.Fatalf("the read is not kept for the draw: %+v", m.ui.waitScreens)
	}
}

// No holder on this machine (a busmon over a tunnel): the card says so,
// with no lines.
func TestForYouWaitCardWithoutAHolder(t *testing.T) {
	pinLocal(t)
	_, col := waitCard(t, waitShared(), nil)
	if !strings.Contains(col, "may be waiting for you") || !strings.Contains(col, "screen not readable here") {
		t.Fatalf("the card without a holder:\n%s", col)
	}
}

// Once the screen is no longer stuck, its card and its read go.
func TestForYouWaitCardGoesWhenReady(t *testing.T) {
	pinLocal(t)
	h := fake.New()
	tm := startTerm(t, h, "agent-bus-monitor", "coder")
	h.SetScreen(tm.ID, "a", "b", "c")
	st := waitShared()
	m, _ := waitCard(t, st, h)
	st.agents["coder"].obsState = "idle" // the next observation reads it ready
	m = step(t, m, pollMsg{snap: takeSnapshot(st, shellNow), at: shellNow})
	if cmd := m.readWaitScreens(); cmd != nil {
		m = step(t, m, cmd())
	}
	if _, ok := m.ui.waitScreens["coder"]; ok {
		t.Fatalf("a read kept for an agent no longer waiting: %+v", m.ui.waitScreens)
	}
	if s := m.grid().plain(); strings.Contains(s, "may be waiting for you") {
		t.Fatalf("the card stayed:\n%s", s)
	}
}

// t on the card attaches to its agent's terminal; on another card it
// attaches nothing.
func TestForYouWaitCardTAttaches(t *testing.T) {
	pinLocal(t)
	h := fake.New()
	startTerm(t, h, "agent-bus-monitor", "coder")
	st := waitShared()
	m, _ := waitCard(t, st, h)
	m.cfg.agentbusBin = "/nonexistent/agentbus"
	key := ""
	for _, cv := range m.boardV.cols {
		if cv.col == boardForYou {
			for _, r := range cv.rows {
				if r.key != "" {
					key = r.key
					break
				}
			}
		}
	}
	if key == "" || !m.selectCardKey(key) {
		t.Fatalf("no wait card to select (%q)", key)
	}
	if c, ok := m.boardCardOf(key); !ok || cardWaitAgent(c) != "coder" {
		t.Fatalf("the card's agent: %+v", c)
	}
	_, cmd := m.Update(tea.KeyPressMsg(tea.Key{Code: 't', Text: "t"}))
	if cmd == nil {
		t.Fatal("t on the wait card attached nothing")
	}
}
