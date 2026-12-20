package main

import (
	"strconv"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/netbja/agent-bus-monitor/bus"
)

// chat v2.1 §3 (the person's directive 1797544720844-0): master's thread
// draws an open card as ONE pending line above the status rule, not as a
// card in the thread plus a "N waiting" band. Presentation only: the cards,
// their semantics and their keys stay as they were.

// masterReport is master's report to the person, sent with needs ("" for a
// plain one), id at d before shellNow.
func masterReport(text, needs string, d time.Duration) bus.Event {
	return bus.Event{Kind: "report", ID: msID(shellNow.Add(-d)), Agent: "master", RKind: "note", Message: text, Needs: needs, To: "charlie"}
}

// pendingRow is the pane's row holding the pending line, -1 none; and how
// many rows hold one.
func pendingRow(pane []string) (int, int) {
	at, n := -1, 0
	for i, l := range pane {
		if strings.Contains(l, GlyphGate+" ") && strings.Contains(l, " pending") {
			if at < 0 {
				at = i
			}
			n++
		}
	}
	return at, n
}

// The report kinds the person's directive keeps: master's plain report and
// a --needs one stay pending (one line each time), another agent's plain
// report makes none. The plain report's body is drawn once, as its message.
func TestChatInboxPendingLineByReportKind(t *testing.T) {
	const body = "Compris : pas d'épinglage, on attend la fin de la revue."
	for _, c := range []struct {
		name string
		ev   bus.Event
		line string // "" no pending line
	}{
		{"master's plain report", masterReport(body, "", 40*time.Second), GlyphGate + " 1 pending report · master"},
		{"master's --needs read", masterReport(body, bus.NeedsRead, 40*time.Second), GlyphGate + " 1 pending report · master"},
		{"master's --needs answer", masterReport(body, bus.NeedsAnswer, 40*time.Second), GlyphGate + " 1 pending report · master"},
		{"docs' plain report", bus.Event{Kind: "report", ID: msID(shellNow.Add(-40 * time.Second)), Agent: "docs", RKind: "note", Message: body, To: "charlie"}, ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			m := inboxShell(t, inboxCase{evs: []bus.Event{c.ev}})
			pane := paneText(m)
			at, n := pendingRow(pane)
			if c.line == "" {
				if n != 0 || len(m.inboxOpen()) != 0 {
					t.Fatalf("a pending line or card for %s: %+v\n%s", c.name, m.inboxOpen(), strings.Join(pane, "\n"))
				}
				return
			}
			if len(m.inboxOpen()) != 1 {
				t.Fatalf("%d open cards, want the report's one (it stays pending): %+v", len(m.inboxOpen()), m.inboxOpen())
			}
			if n != 1 || !strings.Contains(pane[at], c.line) || !strings.Contains(pane[at], "Ctrl+R review") {
				t.Fatalf("%d pending lines, want one %q with Ctrl+R's \"review\":\n%s", n, c.line, strings.Join(pane, "\n"))
			}
			joined := strings.Join(pane, "\n")
			for _, gone := range []string{"needs you", "waiting:", "send on an empty input", "Ctrl+T"} {
				if strings.Contains(joined, gone) {
					t.Errorf("the pane still says %q:\n%s", gone, joined)
				}
			}
			if k := strings.Count(joined, "Compris"); k != 1 {
				t.Errorf("the report's words drawn %d times, want once (its message):\n%s", k, joined)
			}
			_, _, ruleY, _ := m.chatZones(m.ui.compose)
			f, _ := m.composeRects()
			if f.Y+at != ruleY-1 {
				t.Errorf("the pending line at row %d, want right above the status rule at %d", f.Y+at, ruleY)
			}
			if msg := paneRow(pane, "Compris"); msg < 0 || msg >= at {
				t.Errorf("the message (row %d) is not above the pending line (row %d)", msg, at)
			}
		})
	}
}

// Several open cards: the count, the focused card's agent and kind and its
// place, its subject in grey when no message of the thread says it; Ctrl+T
// moves the focus; Ctrl+R runs the focused card's action (an ask's options
// unfold, drawn under its card; chat-v3-plan C3).
func TestChatInboxPendingLineSeveralCards(t *testing.T) {
	cs := inboxCases()
	m := inboxShell(t, inboxCase{build: func(t *testing.T, s *snapshot, m *Model) {
		cs[0].build(t, s, m) // coder's ask
		cs[5].build(t, s, m) // the merge
		s.asks[len(s.asks)-1].CreatedAt = shellNow.Add(-2 * time.Minute).UnixMilli()
	}})
	line := func(m Model) string {
		pane := paneText(m)
		at, n := pendingRow(pane)
		if n != 1 {
			t.Fatalf("%d pending lines, want 1:\n%s", n, strings.Join(pane, "\n"))
		}
		return pane[at]
	}
	if l := line(m); !strings.Contains(l, GlyphGate+" 2 pending · coder · ask (1/2) · go?") || !strings.Contains(l, "Ctrl+R decide") || !strings.Contains(l, "Ctrl+T next") {
		t.Fatalf("the oldest card first, its action and the cycle key: %q", l)
	}
	m = keys(t, m, kCtrlT)
	if l := line(m); !strings.Contains(l, GlyphGate+" 2 pending · coder · merge (2/2) · x change") || !strings.Contains(l, "Ctrl+R review") {
		t.Fatalf("Ctrl+T: %q, want the merge's line", l)
	}
	if pane := strings.Join(paneText(m), "\n"); strings.Contains(pane, "DECISION · coder") || strings.Contains(pane, "waiting:") {
		t.Fatalf("the ask's card (not focused) or the band is still drawn:\n%s", pane)
	}
	m = keys(t, m, kCtrlT)
	m = keys(t, m, kCtrlR) // Ctrl+R: the ask's card takes the keyboard (Decision, C4)
	pane := strings.Join(paneText(m), "\n")
	if !strings.Contains(pane, GlyphGate+" DECISION · coder") || !strings.Contains(pane, GlyphPrompt+" "+GlyphRadioOn+" yes") || !strings.Contains(pane, "Enter answers") {
		t.Fatalf("Ctrl+R on the ask: its card under Decision, want it drawn:\n%s", pane)
	}
}

// A narrow pane keeps the line on one row; what stays longest: the count,
// the send key, Ctrl+T, then the card's words, cut first.
func TestChatInboxPendingLineNarrow(t *testing.T) {
	cs := inboxCases()
	b := func(t *testing.T, s *snapshot, m *Model) { cs[0].build(t, s, m); cs[5].build(t, s, m) }
	cards := []inboxCard{{key: "a", kind: "ask", agent: "coder", subject: "go? " + strings.Repeat("x", 80), open: true},
		{key: "b", kind: "merge", agent: "coder", subject: "x change", open: true}}
	for _, c := range []struct {
		w          int
		want, gone []string
	}{
		{200, []string{"2 pending · coder · ask (1/2) · go? x", "x    Enter options · Ctrl+T next"}, nil}, // fits: no padding before the keys
		{60, []string{"2 pending", "Enter options · Ctrl+T next"}, []string{"xxxxxxxxxx"}},
		{40, []string{"2 pending", "Enter options · Ctrl+T next"}, []string{"coder"}},
		{36, []string{"2 pending", "Enter options"}, []string{"Ctrl+T"}},
		{30, []string{"2 pending", "Enter options"}, []string{"Ctrl+T"}},
		{12, []string{"2 pending"}, []string{"Enter"}},
	} {
		l := inboxPendingLine(cards, "a", nil, "its options", "Enter", c.w, nil)
		s := lineText(l)
		if got := l.Width(); got > c.w {
			t.Errorf("width %d: the line is %d cells: %q", c.w, got, s)
		}
		if !strings.HasPrefix(s, GlyphGate+" 2 pending") {
			t.Errorf("width %d: %q lost its count", c.w, s)
		}
		for _, want := range c.want {
			if !strings.Contains(s, want) {
				t.Errorf("width %d: %q lacks %q", c.w, s, want)
			}
		}
		for _, gone := range c.gone {
			if strings.Contains(s, gone) {
				t.Errorf("width %d: %q still holds %q", c.w, s, gone)
			}
		}
	}
	m := inboxShell(t, inboxCase{build: b})
	m = step(t, m, tea.WindowSizeMsg{Width: 80, Height: 24})
	if _, n := pendingRow(paneText(m)); n != 1 {
		t.Fatalf("80x24: %d pending lines, want 1:\n%s", n, strings.Join(paneText(m), "\n"))
	}
}

// The cleared line of a report whose message the thread draws names no
// subject: the message says it (v2.1 §3, the ids correlate, not the text).
// Another agent's --needs report, not in master's thread, keeps its subject.
func TestChatInboxClearedReportOnceInTheThread(t *testing.T) {
	m := inboxShell(t, inboxCase{evs: []bus.Event{masterReport("Correction: the incident is real.", bus.NeedsAnswer, 2*time.Minute),
		{Kind: "report", ID: msID(shellNow.Add(-time.Minute)), Agent: "docs", RKind: "note", Message: "Which order for the notes?", Needs: bus.NeedsAnswer, To: "charlie"}}})
	if n := len(m.inboxOpen()); n != 2 {
		t.Fatalf("%d open cards, want 2: %+v", n, m.inboxOpen())
	}
	later := shellNow.Add(3 * time.Minute)
	for _, c := range m.inboxOpen() { // both answered: each card's sender written to
		m.ui.inbox[c.key] = inboxSeen{card: c, cleared: later}
	}
	m.ui.compose.chat.dirty = true
	m.chatLayout(m.ui.compose)
	got := doneLines(m)
	at := later.In(time.Local).Format("15:04")
	// master's report is drawn in the thread: its outcome is a word on its
	// card's head, no line of its own (chat-v3-plan §2.3); docs' keeps its line.
	want := map[string]bool{GlyphDone + " report · docs · Which order for the notes? · resolved " + at: false}
	if strings.Contains(strings.Join(got, "\n"), "report · master") {
		t.Errorf("master's report has a cleared line of its own: %q", got)
	}
	if row := paneRow(paneText(m), "REPORT · Correction"); row < 0 || !strings.Contains(paneText(m)[row], "resolved "+at) {
		t.Errorf("master's report card's head does not say resolved %s:\n%s", at, strings.Join(paneText(m), "\n"))
	}
	for _, l := range got {
		for w := range want {
			if strings.Contains(l, w) {
				want[w] = true
			}
		}
	}
	for w, ok := range want {
		if !ok {
			t.Errorf("no cleared line %q in %q", w, got)
		}
	}
	if k := strings.Count(strings.Join(paneText(m), "\n"), "Correction"); k != 1 {
		t.Errorf("master's report drawn %d times, want once", k)
	}
}

// Ctrl+T on a report whose message scrolled out of view scrolls to the
// message: the card has no row of its own any more.
func TestChatInboxCtrlTScrollsToTheReportsMessage(t *testing.T) {
	m := inboxShell(t, inboxCase{evs: []bus.Event{masterReport("the report to reach", "", 60*time.Second)}})
	var evs []bus.Event
	for i := range 40 {
		evs = append(evs, bus.Event{Kind: "cmd", ID: msID(shellNow.Add(time.Duration(i-50) * time.Second)), Type: bus.CmdReply,
			From: "master", Target: "charlie", Message: "line " + strconv.Itoa(i)})
	}
	m = step(t, m, tailMsg{events: evs})
	if pane := strings.Join(paneText(m), "\n"); strings.Contains(pane, "the report to reach") {
		t.Fatalf("the fixture's report is in view:\n%s", pane)
	}
	m = keys(t, m, kCtrlT)
	if pane := strings.Join(paneText(m), "\n"); !strings.Contains(pane, "REPORT · the report to reach") {
		t.Fatalf("Ctrl+T did not scroll to the report's card:\n%s", pane)
	}
}

// Ctrl+R on an ask scrolled out of view unfolds it where it is drawn,
// at its time, and scrolls there: the expanded card is in view.
func TestChatInboxUnfoldScrollsToTheAsk(t *testing.T) {
	cs := inboxCases()
	m := inboxShell(t, inboxCase{build: func(t *testing.T, s *snapshot, m *Model) { cs[0].build(t, s, m) }})
	var evs []bus.Event
	for i := range 40 { // master's messages after the ask: it is far above the bottom
		evs = append(evs, bus.Event{Kind: "cmd", ID: msID(shellNow.Add(time.Duration(i-50) * time.Second)), Type: bus.CmdReply,
			From: "master", Target: "charlie", Message: "line " + strconv.Itoa(i)})
	}
	m = step(t, m, tailMsg{events: evs})
	m = keys(t, m, kCtrlR)
	if pane := strings.Join(paneText(m), "\n"); !strings.Contains(pane, GlyphRadioOn+" yes") || !strings.Contains(pane, "DECISION · coder") {
		t.Fatalf("the ask's card under Decision is not in view:\n%s", pane)
	}
}

// A pane too short for the thread (no status rule) still draws the pending
// line, on the row above the input, the count kept.
func TestChatInboxPendingLineInAShortPane(t *testing.T) {
	cs := inboxCases()
	m := inboxShell(t, inboxCase{build: func(t *testing.T, s *snapshot, m *Model) { cs[0].build(t, s, m) }})
	for h := 24; h >= 6; h-- {
		m = step(t, m, tea.WindowSizeMsg{Width: 140, Height: h})
		_, _, ruleY, in := m.chatZones(m.ui.compose)
		if ruleY >= 0 {
			continue
		}
		r, ok := m.chatBandRow(m.ui.compose)
		if !ok {
			continue // no room left for it
		}
		if r.Y != in.Y-1 {
			t.Fatalf("height %d: the pending line at %d, the input at %d", h, r.Y, in.Y)
		}
		pane := paneText(m)
		f, _ := m.composeRects()
		if at, n := pendingRow(pane); n != 1 || f.Y+at != r.Y || !strings.Contains(pane[at], GlyphGate+" 1 pending ask") {
			t.Fatalf("height %d: want one pending line at %d:\n%s", h, r.Y, strings.Join(pane, "\n"))
		}
		return
	}
	t.Fatal("no height gave a pane with no rule and room for the pending line")
}
