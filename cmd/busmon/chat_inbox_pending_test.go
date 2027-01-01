package main

import (
	"strconv"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/netbja/agent-bus-monitor/bus"
)

// What master's reports leave in the chat: a card when they ask something, and one
// message each, never two.

// masterReport is master's report to the person, sent with needs ("" for a
// plain one), id at d before shellNow.
func masterReport(text, needs string, d time.Duration) bus.Event {
	return bus.Event{Kind: "report", ID: msID(shellNow.Add(-d)), Agent: "master", RKind: "note", Message: text, Needs: needs, To: "charlie"}
}

// A report with needs has a card, its words in the thread once; a plain one, master's
// or another agent's, is a message alone.
func TestChatCardByReportKind(t *testing.T) {
	const body = "Compris : pas d'épinglage, on attend la fin de la revue."
	for _, c := range []struct {
		name   string
		ev     bus.Event
		button string // "" no card
	}{
		{"master's plain report", masterReport(body, "", 40*time.Second), ""},
		{"master's --needs read", masterReport(body, bus.NeedsRead, 40*time.Second), "[ I have read it ]"},
		{"master's --needs answer", masterReport(body, bus.NeedsAnswer, 40*time.Second), "[ Reply ]"},
		{"docs' plain report", bus.Event{Kind: "report", ID: msID(shellNow.Add(-40 * time.Second)), Agent: "docs", RKind: "note", Message: body, To: "charlie"}, ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			m := inboxShell(t, inboxCase{evs: []bus.Event{c.ev}})
			p := strings.Join(chatCardText(m), "\n")
			if c.button == "" {
				if p != "" || foldedLine(m) != "" {
					t.Fatalf("a card for it:\n%s", screen(m))
				}
				return
			}
			if !strings.Contains(p, c.button) || !strings.Contains(p, "Compris") || strings.Count(threadRows(m), "Compris") != 1 {
				t.Fatalf("want %q on its card, its message once:\n%s", c.button, screen(m))
			}
		})
	}
}

// A report whose card ended elsewhere stays in the thread, whole and once, with no
// outcome on it: master's in its thread, another agent's where its card was.
func TestChatInboxClearedReportOnceInTheThread(t *testing.T) {
	m := inboxShell(t, inboxCase{evs: []bus.Event{masterReport("Correction: the incident is real.", bus.NeedsAnswer, 2*time.Minute),
		{Kind: "report", ID: msID(shellNow.Add(-time.Minute)), Agent: "docs", RKind: "note", Message: "Which order for the notes?", Needs: bus.NeedsAnswer, To: "charlie"}}})
	if n := len(m.inboxOpen()); n != 2 {
		t.Fatalf("%d open cards, want 2: %+v", n, m.inboxOpen())
	}
	for _, c := range m.inboxOpen() { // both answered: each card's sender written to
		m.ui.inbox[c.key] = inboxSeen{card: c, gone: true}
	}
	m.board.You = nil // the poll that no longer places them
	m.ui.compose.chat.dirty = true
	m.layoutCompose()
	pane := strings.Join(paneText(m), "\n")
	for _, words := range []string{"Correction: the incident", "Which order for the notes?"} {
		if strings.Count(pane, words) != 1 {
			t.Errorf("%q is not there once:\n%s", words, pane)
		}
	}
	if got := doneLines(m); len(got) != 0 || strings.Contains(pane, "resolved") || chatCardText(m) != nil {
		t.Errorf("an outcome or a card: %q\n%s", got, pane)
	}
}

// The card has a report's first line alone: given the keyboard, it scrolls to the whole
// message.
func TestChatCardScrollsToTheReportsMessage(t *testing.T) {
	m := inboxShell(t, inboxCase{evs: []bus.Event{{Kind: "report", ID: msID(shellNow.Add(-time.Minute)), Agent: "master", RKind: "note",
		Message: "the report", Full: "the report\n\nits second line", Needs: bus.NeedsAnswer, To: "charlie"}}})
	var evs []bus.Event
	for i := range 40 {
		evs = append(evs, bus.Event{Kind: "cmd", ID: msID(shellNow.Add(time.Duration(i-50) * time.Second)), Type: bus.CmdReply,
			From: "master", Target: "charlie", Message: "line " + strconv.Itoa(i)})
	}
	m = step(t, m, tailMsg{events: evs})
	if strings.Contains(threadRows(m), "its second line") {
		t.Fatalf("the fixture's report is in view:\n%s", threadRows(m))
	}
	if m = tap(t, m, kDown); !strings.Contains(threadRows(m), "its second line") || cardPicked(m) != "Reply" {
		t.Fatalf("↓ did not scroll to the report:\n%s", screen(m))
	}
}

// A pane too short for the thread still says that something waits, right above the
// input.
func TestChatCardFoldedLineInAShortPane(t *testing.T) {
	m := inboxShell(t, inboxCaseNamed(t, "an open ask"))
	for h := 24; h >= 6; h-- {
		m = step(t, m, tea.WindowSizeMsg{Width: 140, Height: h})
		_, _, ruleY, in := m.chatZones(m.ui.compose)
		r, ok := m.chatBandRow(m.ui.compose)
		if ruleY >= 0 || !ok {
			continue
		}
		if r.Y != in.Y-1 || !strings.HasPrefix(foldedLine(m), "1 thing waits for you") {
			t.Fatalf("height %d: the line at %d, the input at %d:\n%s", h, r.Y, in.Y, screen(m))
		}
		return
	}
	t.Fatal("no height gave a pane with no rule and room for the line")
}
