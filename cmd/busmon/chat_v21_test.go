package main

import (
	"strings"
	"testing"
	"time"

	"github.com/netbja/agent-bus-monitor/history"
)

// board-plan-chat-r3 §1.6: no message bar, band or box in the thread; the
// composer's left border is U+2502, thin (chat v2.1 §1), and with the keyboard
// the heavy U+2503 (busmon-chat-ease §2).
func TestChatNoBarsInTheThread(t *testing.T) {
	if GlyphChatBar != "│" || GlyphChatBarOn != "┃" {
		t.Fatalf("GlyphChatBar %q, GlyphChatBarOn %q, want U+2502 and U+2503", GlyphChatBar, GlyphChatBarOn)
	}
	at := time.Now()
	word := strings.Repeat("word ", 60)
	dir := t.TempDir()
	writeArchive(t, dir,
		history.Entry{Stream: "cmd", ID: histID(at.Add(-3 * time.Minute)), F: map[string]string{"from": "master", "target": "charlie", "type": "reply", "command": word}},
		history.Entry{Stream: "cmd", ID: histID(at.Add(-2 * time.Minute)), F: map[string]string{"from": "charlie", "target": "master", "type": "directive", "command": "mine " + word}},
		history.Entry{Stream: "report", ID: histID(at.Add(-time.Minute)), F: map[string]string{"agent": "master", "kind": "note", "message": "a report", "to": "charlie"}},
	)
	m := openChat(t, chatShell(t, 120, 50, &fakeWriter{}, dir), "master")
	pane := paneText(m)
	if j := strings.Join(pane, "\n"); strings.Contains(threadRows(m), GlyphEighth4) || !strings.Contains(j, "a report") || strings.Count(j, "word word") < 4 {
		t.Fatalf("a ▌ is left, or the fixture is not drawn:\n%s", j)
	}
	_, tr, _, _ := m.chatZones(m.ui.compose)
	g := m.grid()
	for y := tr.Y; y < tr.Y+tr.H; y++ {
		for x := tr.X; x < tr.X+tr.W; x++ {
			if c := g.at(x, y); strings.ContainsAny(c.text, "│╭╮╰╯├┤") || c.st.Block != BlockNone {
				t.Fatalf("a bar, box or band at (%d,%d): %q block %d", x, y, c.text, c.st.Block)
			}
		}
	}
	_, _, _, box := m.chatZones(m.ui.compose)
	f, _ := m.composeRects()
	for y := box.Y; y < box.Y+box.H; y++ { // the composer's left accent
		if c := paneCell(m, y-f.Y, 2); c.text != "┃" || c.st.Role != RoleOK || c.st.Bold {
			t.Errorf("composer row %d: cell %q role %v bold %v, want a mint heavy bar", y, c.text, c.st.Role, c.st.Bold)
		}
	}
}
