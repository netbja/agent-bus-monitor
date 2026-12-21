package main

import (
	"errors"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/netbja/agent-bus-monitor/termhost/fake"
)

// Board round 2 item 1, the person's answer to "Pas prêt": an agent whose
// screen is not ready and unchanged (the stuck screen, attention.ScreenStuck)
// is an item on the task its agent holds ("◆ prompt" on that card), with the
// last terminal lines read live from this machine's holder (memory only), and
// t attaches.

// waitShared is a project where coder's screen has stood unrecognised for
// 5 minutes, read just now.
func waitShared() *shared {
	now := shellNow
	st := newShared("charlie", busmonSettings{StuckAfter: 2 * time.Minute})
	st.pilot = "master"
	st.agents["master"] = &agentState{state: "working", stateAt: now, lastSeen: now, registered: true}
	st.agents["coder"] = &agentState{state: "working", stateAt: now, lastSeen: now, registered: true, pid: 10,
		obsState: "unknown", obsAt: now, obsSince: now.Add(-5 * time.Minute), obsScreenSince: now.Add(-5 * time.Minute), obsOwnPID: true}
	// the task coder holds: its wait is that card's item, the card in For you (board-plan-chat-r3 §6 Q1 A)
	st.requests = []request{tracked("waits-here", "accepted", "coder", now.Add(-time.Hour))}
	return st
}

// waitCard is the Board drawn from st with the fake holder h (nil: none on
// this machine), its terminal reads done: For you's text, where the held
// task's card carries the wait.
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
	for _, c := range m.board.Cols[boardForYou] { // the wait card selected: its screen lines are the pane's (board-v3-plan §3.2)
		if !c.group() && cardWaitAgent(c.Cards[0]) != "" {
			m.selectCardKey(c.Cards[0].Row.Key)
			m = keys(t, m)
		}
	}
	var col []string
	for _, cv := range m.boardV.cols {
		if cv.col == boardForYou {
			for _, r := range cv.rows {
				col = append(col, strings.TrimSpace(plainOf(r.line)))
			}
		}
	}
	return m, strings.Join(append(col, drawerText(m)...), "\n")
}

func TestForYouWaitCardShowsTheTerminal(t *testing.T) {
	pinLocal(t)
	h := fake.New()
	tm := startTerm(t, h, "agent-bus-monitor", "coder")
	h.SetScreen(tm.ID, "Allow this command?", "  rm -rf build", "", "  1. Yes  2. No", "\x1b[31m> \x1b[0m", "")
	m, col := waitCard(t, waitShared(), h)
	for _, want := range []string{GlyphGate + " prompt", "rm -rf build", "1. Yes  2. No", "t terminal"} { // the item's word on the head (board-redesign §3.1), its body the chat's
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
	if !strings.Contains(col, GlyphGate+" prompt") || !strings.Contains(col, "screen not readable here") {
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

// A secret on the screen never reaches the card or the grid: each line goes
// through guardian.Redact, whole (foureyes r1, noredact).
func TestForYouWaitCardRedactsSecrets(t *testing.T) {
	pinLocal(t)
	h := fake.New()
	tm := startTerm(t, h, "agent-bus-monitor", "coder")
	h.SetScreen(tm.ID, "deploying", "export GH_TOKEN=ghx123456789", "Continue? [y/N]")
	m, col := waitCard(t, waitShared(), h)
	if strings.Contains(col, "ghx123456789") || strings.Contains(m.grid().plain(), "ghx123456789") {
		t.Fatalf("the token reached the screen:\n%s", col)
	}
	if !strings.Contains(col, "[redacted]") || !strings.Contains(col, "Continue? [y/N]") {
		t.Fatalf("the card does not show the redacted line beside the others:\n%s", col)
	}
}

// The read runs after each poll, with no other call: Update(pollMsg), then
// the commands it returns (foureyes r1, noread).
func TestForYouWaitScreensReadAfterEachPoll(t *testing.T) {
	pinLocal(t)
	h := fake.New()
	tm := startTerm(t, h, "agent-bus-monitor", "coder")
	h.SetScreen(tm.ID, "Allow this command?", "  1. Yes  2. No")
	m := fixtureShell(t, 200, 45)
	m.cfg.terms = h
	next, cmd := m.Update(pollMsg{snap: takeSnapshot(waitShared(), shellNow), at: shellNow})
	m = next.(Model)
	msgs := runAll(t, cmd, 3*time.Second)
	got := false
	for _, msg := range msgs {
		if w, ok := msg.(waitScreensMsg); ok {
			m = step(t, m, w)
			got = true
		}
	}
	if !got {
		t.Fatalf("no terminal read after the poll; messages: %T", msgs)
	}
	m = keys(t, m, '1')
	m.selectCardKey("task:waits-here") // the wait card selected: its screen lines are the pane's (board-v3-plan §3.2)
	if s := m.grid().plain(); !strings.Contains(s, "1. Yes  2. No") {
		t.Fatalf("the card lacks the screen read after the poll:\n%s", s)
	}
}

// The two fail-closed lines (foureyes r1, errbranch and notfound): a read
// that fails says so; a holder with no terminal for the agent says so.
func TestForYouWaitCardReadFailures(t *testing.T) {
	pinLocal(t)
	h := fake.New()
	tm := startTerm(t, h, "agent-bus-monitor", "coder")
	h.SetScreenErr(tm.ID, errors.New("holder: deadline exceeded"))
	if _, col := waitCard(t, waitShared(), h); !strings.Contains(col, "screen not read: holder: deadline") { // the column cuts the rest
		t.Errorf("a failed read:\n%s", col)
	}
	if _, col := waitCard(t, waitShared(), fake.New()); !strings.Contains(col, "no live terminal on this machine") {
		t.Errorf("no terminal for the agent:\n%s", col)
	}
}

// runAll runs cmd and every command a batch holds, each in its own
// goroutine, and returns the messages that arrived within d (a tick that
// sleeps longer is left behind).
func runAll(t *testing.T, cmd tea.Cmd, d time.Duration) []tea.Msg {
	t.Helper()
	out := make(chan tea.Msg, 64)
	var start func(c tea.Cmd)
	start = func(c tea.Cmd) {
		if c == nil {
			return
		}
		go func() {
			msg := c()
			if b, ok := msg.(tea.BatchMsg); ok {
				for _, s := range b {
					start(s)
				}
				return
			}
			out <- msg
		}()
	}
	start(cmd)
	var msgs []tea.Msg
	deadline := time.After(d)
	for {
		select {
		case msg := <-out:
			msgs = append(msgs, msg)
		case <-deadline:
			return msgs
		}
	}
}
