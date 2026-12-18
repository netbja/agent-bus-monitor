package main

import (
	"strings"
	"testing"
	"time"

	"github.com/netbja/agent-bus-monitor/history"
)

// chat v2.1 §1, §2 (the person's directive 1797544720844-0): thin message
// bars, and the Neural Wave in place of the Braille spinner.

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

// §2: the frames in order, five cells each, one every 140 ms (1.12 s a turn).
func TestChatNeuralWaveFrames(t *testing.T) {
	want := []string{"▁▂▄▂▁", "▂▄▆▄▂", "▄▆█▆▄", "▆█▆▄▂", "█▆▄▂▁", "▆▄▂▁▂", "▄▂▁▂▄", "▂▁▂▄▆"}
	if strings.Join(chatSpinFrames, ",") != strings.Join(want, ",") {
		t.Fatalf("frames %q, want %q", chatSpinFrames, want)
	}
	for _, f := range chatSpinFrames {
		if Width(f) != 5 {
			t.Errorf("frame %q is %d cells, want 5", f, Width(f))
		}
	}
	if chatSpinFrame != 140*time.Millisecond || time.Duration(len(chatSpinFrames))*chatSpinFrame != 1120*time.Millisecond {
		t.Fatalf("a frame every %v, want 140ms (a turn of 1.12s)", chatSpinFrame)
	}
}

// §2: the wave, two spaces, the agent; mint, not bold; the line keeps its
// width from frame to frame (no shift).
func TestChatNeuralWaveOnTheStatusLine(t *testing.T) {
	arms := spinArms(t)
	m := openChat(t, spinShell(t), "coder")
	m = withAgent(t, m, "coder", func(a *agentState) { a.state, a.stateAt = "working", shellNow.Add(-12*time.Second) })
	l := m.chatAgentStatus("coder")
	if s := lineText(l); !strings.Contains(s, chatSpinFrames[0]+"  coder "+GlyphNone+" working") {
		t.Fatalf("status %q, want the wave, two spaces, the agent", s)
	}
	for _, sg := range l {
		if strings.Contains(sg.Text, chatSpinFrames[0]) && (sg.Role != RoleOK || sg.Bold) {
			t.Fatalf("the wave's segment %+v, want mint (RoleOK) and not bold", sg)
		}
	}
	w := l.Width()
	for range len(chatSpinFrames) {
		m = step(t, m, (*arms)[len(*arms)-1].msg)
		if got := m.chatAgentStatus("coder").Width(); got != w {
			t.Fatalf("frame %d: the status line is %d cells, was %d", m.spin.frame, got, w)
		}
	}
}
