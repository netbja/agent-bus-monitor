package main

import (
	"strings"
	"testing"
	"time"

	"github.com/netbja/agent-bus-monitor/history"
)

// chat v2.1 §1 (the person's directive 1797544720844-0): thin message bars.

// §1: every bar of the chat is U+2502, in its colour, never bold: the
// person's and the agent's messages (a wrapped one continuous), and the
// composer's left accent; no ▌ is left in the pane.
func TestChatBarsAreThin(t *testing.T) {
	if GlyphChatBar != "│" {
		t.Fatalf("GlyphChatBar %q, want U+2502", GlyphChatBar)
	}
	dir := t.TempDir()
	long := strings.Repeat("word ", 60)
	writeArchive(t, dir, history.Entry{Stream: "cmd", ID: histID(time.Now().Add(-time.Minute)), F: map[string]string{"from": "master", "target": "charlie", "type": "reply", "command": long}})
	m := openChat(t, chatShell(t, 120, 40, &fakeWriter{}, dir), "master")
	pane := paneText(m)
	if j := strings.Join(pane, "\n"); strings.Contains(j, GlyphEighth4) {
		t.Fatalf("a ▌ is left in the chat:\n%s", j)
	}
	k := paneRow(pane, "word word") - 1
	xb := barCol(t, pane, k)
	for i := k; i < len(pane) && strings.Contains(pane[i], "word"); i++ { // the head and every wrapped row
		if c := paneCell(m, i, xb); c.text != "│" || c.st.Role != RoleOK || c.st.Bold {
			t.Errorf("row %d of master's message: cell %q role %v bold %v, want a mint thin bar", i, c.text, c.st.Role, c.st.Bold)
		}
	}
	if rows := strings.Count(strings.Join(pane, "\n"), "word word"); rows < 2 {
		t.Fatalf("the message did not wrap (%d rows): no continuity to check", rows)
	}
	_, _, _, box := m.chatZones(m.ui.compose)
	f, _ := m.composeRects()
	for y := box.Y; y < box.Y+box.H; y++ { // the composer's left accent
		if c := paneCell(m, y-f.Y, 2); c.text != "│" || c.st.Role != RoleOK || c.st.Bold {
			t.Errorf("composer row %d: cell %q role %v bold %v, want a mint thin bar", y, c.text, c.st.Role, c.st.Bold)
		}
	}
}
