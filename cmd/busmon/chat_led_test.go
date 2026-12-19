package main

import (
	"strings"
	"testing"

	"github.com/netbja/agent-bus-monitor/internal/finedraw"
)

// chat-led-spinner-2: the chat's working mark is the agents' LED, the glyph
// cell an agent's row draws (stateLook's glyph and role, the fade while
// pulsing), never an animation of the chat's own.

// chatMark is the status line's mark segment: its text without the gap.
func chatMark(t *testing.T, m Model, agent string) Seg {
	t.Helper()
	l := m.chatAgentStatus(agent)
	if len(l) < 2 {
		t.Fatalf("status %q has no mark", lineText(l))
	}
	s := l[1]
	s.Text = strings.TrimRight(s.Text, " ")
	return s
}

// rowLED is the glyph cell of agent's row on the Agents panel at now.
func rowLED(t *testing.T, m Model, agent string) Seg {
	t.Helper()
	l, _ := agentRowCell("", agent, m.snap.agents[agent], false, TierWide, 120, m.now)
	s := l[0]
	s.Text = strings.TrimRight(s.Text, " ")
	return s
}

// The mark is the row's LED, glyph, colour and fade, on every path into it:
// pulsing (declared working and its pane seen busy), working with no fresh
// busy observation (still), the blocks not drawn, animations off.
func TestChatLEDIsTheAgentsLED(t *testing.T) {
	busy := func(a *agentState) { a.state, a.obsBusy, a.obsAt, a.paused = "working", true, shellNow, false } // the fixture's coder is paused: its row would say so
	for _, c := range []struct {
		name  string
		set   func(t *testing.T, m *Model)
		edit  func(a *agentState)
		fades bool
	}{
		{"pulsing", func(*testing.T, *Model) {}, busy, true},
		{"working, its pane not seen busy", func(*testing.T, *Model) {}, func(a *agentState) { a.state, a.obsBusy, a.paused = "working", false, false }, false},
		{"ASCII", func(t *testing.T, m *Model) { withRendering(t, finedraw.ModeASCII) }, busy, true},
		{"animations off", func(_ *testing.T, m *Model) { m.cfg.settings.Animations = false }, busy, true},
	} {
		t.Run(c.name, func(t *testing.T) {
			m := animChatShell(t)
			c.set(t, &m)
			m = openChat(t, m, "coder")
			m = withAgent(t, m, "coder", c.edit)
			got, want := chatMark(t, m, "coder"), rowLED(t, m, "coder")
			if got.Text != GlyphWorking || got.Text != want.Text || got.Role != want.Role || got.Fade != want.Fade || got.Bold {
				t.Fatalf("mark %+v, want the row's LED %+v", got, want)
			}
			if fades := got.Fade > 0; fades != c.fades || c.fades && got.Fade != fadeLevel(m.now) {
				t.Fatalf("fade %d at %v, want fading %v (level %d)", got.Fade, m.now, c.fades, fadeLevel(m.now))
			}
			if s := lineText(m.chatAgentStatus("coder")); !strings.Contains(s, GlyphWorking+" coder "+GlyphNone+" working") {
				t.Fatalf("status %q, want the LED, one space, the agent", s)
			}
		})
	}
}

// The LED moves on the agents' fade frame, the one tick their rows already
// take: a fade frame is scheduled while the chat is open on a pulsing agent,
// and the next one redraws the chat's mark at its new level.
func TestChatLEDMovesOnTheFadeFrame(t *testing.T) {
	withPalette(t, "dark", false, 1<<24)
	m := animChatShell(t)
	m.cfg.settings.Fade = true
	m = openChat(t, m, "coder")
	m = withAgent(t, m, "coder", func(a *agentState) { a.state, a.obsBusy, a.obsAt = "working", true, shellNow })
	if !m.sig.fading {
		t.Fatalf("no fade frame scheduled with the chat open on a pulsing agent")
	}
	drawn := func() gridCell { // the LED's cell on the status line, as the screen draws it
		lines := paneText(m)
		i := paneRow(lines, " coder "+GlyphNone+" working")
		if i < 0 {
			t.Fatalf("no status line:\n%s", strings.Join(lines, "\n"))
		}
		x := strings.Index(lines[i], GlyphWorking+" coder")
		if x < 0 {
			t.Fatalf("no LED on the status line %q", lines[i])
		}
		return paneCell(m, i, len([]rune(lines[i][:x])))
	}
	before := drawn()
	at := m.now.Add(fadePeriod / 2) // half a breath: the level differs
	m = step(t, m, fadeMsg(at))
	after := drawn()
	if before.text != GlyphWorking || after.text != GlyphWorking {
		t.Fatalf("cells %q then %q, want the LED %q", before.text, after.text, GlyphWorking)
	}
	if after.st.Fade == before.st.Fade || after.st.Fade != fadeLevel(at) || after.st.Role != RoleOK {
		t.Fatalf("drawn fade %d then %d (role %v), want %d in RoleOK after the frame", before.st.Fade, after.st.Fade, after.st.Role, fadeLevel(at))
	}
}
