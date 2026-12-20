package main

import (
	"strings"
	"testing"
	"time"

	"github.com/netbja/agent-bus-monitor/history"
)

// chat-recall-previous: Up on an empty chat composer brings back the
// person's previous message in that thread, to edit and send again as a new
// message; the sent one stays.

// recallChat is a chat with coder whose thread holds two person messages
// (the newer one last) and the agent's reply after them.
func recallChat(t *testing.T, f *fakeWriter) Model {
	t.Helper()
	dir := t.TempDir()
	now := time.Now()
	older, newer := histID(now.Add(-30*time.Minute)), histID(now.Add(-20*time.Minute))
	writeArchive(t, dir,
		history.Entry{Stream: "cmd", ID: older, F: map[string]string{"from": "charlie", "target": "coder", "type": "directive", "command": "the older ask"}},
		history.Entry{Stream: "cmd", ID: newer, F: map[string]string{"from": "charlie", "target": "coder", "type": "directive", "command": "run the suite\nthen report"}},
		history.Entry{Stream: "cmd", ID: histID(now.Add(-10 * time.Minute)), F: map[string]string{"from": "coder", "target": "charlie", "type": "reply", "command": "on it"}},
	)
	return openChat(t, chatShell(t, 140, 45, f, dir, older, newer), "coder")
}

func TestChatUpRecallsThePreviousMessage(t *testing.T) {
	f := &fakeWriter{}
	m := keys(t, recallChat(t, f), kUp)
	if got := m.ui.compose.area.value(); got != "run the suite\nthen report" {
		t.Fatalf("Up on the empty composer: %q, want the person's newest message", got)
	}
	// Edited and sent: a new message; the old one is still in the thread.
	m = typeText(t, m, " twice")
	m, cmd := pressCmd(t, m, kCtrlS)
	m = chatRun(t, m, cmd)
	// One new send, as any chat send goes (here a reply on coder's message, §8.3).
	if len(f.sent) != 1 || !strings.Contains(f.sent[0], "coder run the suite\nthen report twice") {
		t.Fatalf("sent %q", f.sent)
	}
	pane := strings.Join(paneText(m), "\n")
	if strings.Count(pane, "run the suite") != 2 {
		t.Fatalf("the recalled message is not kept beside the new one:\n%s", pane)
	}
}

// One undo step: Ctrl+Z empties the composer again.
func TestChatRecallIsOneUndoStep(t *testing.T) {
	m := keys(t, recallChat(t, &fakeWriter{}), kUp, kCtrlZ)
	if got := m.ui.compose.area.value(); got != "" {
		t.Fatalf("after Ctrl+Z: %q, want empty", got)
	}
}

// Up keeps its old behaviour elsewhere: in typed text it moves the cursor up
// a line; on a thread without a message of the person's it does nothing.
func TestChatUpKeepsItsMoveOtherwise(t *testing.T) {
	m := recallChat(t, &fakeWriter{})
	m = keys(t, typeText(t, m, "line one"), kAltEnter)
	m = keys(t, typeText(t, m, "two"), kUp)
	if got := m.ui.compose.area.value(); got != "line one\ntwo" {
		t.Fatalf("Up over typed text changed it: %q", got)
	}
	if c := m.ui.compose.area.cur; c > len([]rune("line one")) {
		t.Fatalf("Up did not move the cursor to the first line: %d", c)
	}
	dir := t.TempDir()
	writeArchive(t, dir, history.Entry{Stream: "cmd", ID: histID(time.Now().Add(-time.Minute)), F: map[string]string{"from": "architect", "target": "charlie", "type": "reply", "command": "a note"}})
	empty := keys(t, openChat(t, chatShell(t, 140, 45, &fakeWriter{}, dir), "architect"), kUp)
	if got := empty.ui.compose.area.value(); got != "" {
		t.Fatalf("no message of the person's, yet Up wrote %q", got)
	}
}

// Up in the agent selector (C5, where the recipient field was) moves its
// selection and recalls nothing into the text, whatever its filter.
func TestChatUpInTheSelectorRecallsNothing(t *testing.T) {
	m := keys(t, recallChat(t, &fakeWriter{}), kCtrlA, kDown)
	before := m.ui.compose.to.value()
	m = keys(t, m, kUp)
	if c := m.ui.compose; c.area.value() != "" || c.to.value() != before || c.agentRow != 0 || c.focus != chatPick {
		t.Fatalf("Up in the selector: text %q, recipient %q, row %d", c.area.value(), c.to.value(), c.agentRow)
	}
	m = keys(t, typeText(t, m, "zz"), kUp) // a filter no row matches: Up still leaves both alone
	if c := m.ui.compose; c.area.value() != "" || c.to.value() != before {
		t.Fatalf("Up on an empty list: text %q, recipient %q", c.area.value(), c.to.value())
	}
}
