package main

import (
	"fmt"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/config"
	"github.com/netbja/agent-bus-monitor/history"
	"github.com/netbja/agent-bus-monitor/quota"
)

// The chat's messages (busmon-chat-simple-design §3): where each stands says
// whose it is.

// messagesChat is a chat with coder over three messages: one busmon sent
// (mine), one a person entry it did not send, and the agent's reply.
func messagesChat(t *testing.T, name string, set func(*busmonSettings)) (Model, time.Time) {
	t.Helper()
	return messagesChatClient(t, name, set, "")
}

// messagesChatClient is messagesChat with coder's client as the launcher
// writes it ("" none), set before the thread is drawn.
func messagesChatClient(t *testing.T, name string, set func(*busmonSettings), client string) (Model, time.Time) {
	t.Helper()
	dir := t.TempDir()
	pinLocal(t)
	now := time.Now().In(time.Local)
	at := now.Add(-50 * time.Minute)
	mine := histID(at)
	writeArchive(t, dir,
		history.Entry{Stream: "cmd", ID: mine, F: map[string]string{"from": "charlie", "target": "coder", "type": "directive", "command": "start step two"}},
		history.Entry{Stream: "cmd", ID: histID(at.Add(time.Minute)), F: map[string]string{"from": "charlie", "target": "coder", "type": "directive", "command": "skip the tests", "human": "yes", "typed": "yes"}},
		history.Entry{Stream: "cmd", ID: histID(at.Add(2 * time.Minute)), F: map[string]string{"from": "coder", "target": "charlie", "type": "reply", "command": "on it"}},
	)
	m := chatShell(t, 140, 45, &fakeWriter{}, dir, mine)
	m.cfg.settings.PersonName = name
	if set != nil {
		set(&m.cfg.settings)
	}
	m.snap.agents["coder"].client = client
	return openChat(t, m, "coder"), at
}

// paneRow is the pane row holding s, its index in paneText; -1 if none.
func paneRow(lines []string, s string) int {
	for i, l := range lines {
		if strings.Contains(l, s) {
			return i
		}
	}
	return -1
}

// headOf is the row that says whose the message of text s is: its own at the
// person's side, else the row above.
func headOf(t *testing.T, lines []string, s string) string {
	t.Helper()
	i := paneRow(lines, s)
	if i < 1 {
		t.Fatalf("%q not in the thread:\n%s", s, strings.Join(lines, "\n"))
	}
	if atPersonsSide(lines[i]) {
		return lines[i]
	}
	return lines[i-1]
}

// atPersonsSide: a pane row's words start past what an agent's ever do, under
// the sign of the person's own.
func atPersonsSide(row string) bool {
	in := strings.TrimLeft(row, "│")
	return strings.HasPrefix(in, "      ") && strings.HasPrefix(strings.TrimLeft(in, " "), GlyphPrompt+" ")
}

// Where a message stands says whose it is: this busmon's own send at the right
// edge, any other in the person's name at the left under words that say so,
// the agent's at the left; no row has a time, a name or a mark, whatever
// person.name and the client are.
func TestChatMessagesSayWhoseTheyAre(t *testing.T) {
	for _, name := range []string{"Charlie", ""} {
		for _, client := range []string{"", "claude-code"} {
			m, _ := messagesChatClient(t, name, nil, client)
			_, tr, _, _ := m.chatZones(m.ui.compose)
			lines := threadLines(m)
			own := lines[max(0, paneRow(lines, "start step two"))]
			if Width(own) != tr.W || !strings.HasSuffix(own, "  "+GlyphPrompt+" start step two "+GlyphSaidYou) {
				t.Errorf("%q: busmon's own send %q", name, own)
			}
			if i := paneRow(lines, "skip the tests"); i < 1 || lines[i] != "  skip the tests" || lines[i-1] != "  "+notOurs {
				t.Errorf("%q: an entry not sent from here:\n%s", name, strings.Join(lines, "\n"))
			}
			if i := paneRow(lines, "on it"); i < 1 || lines[i] != "  on it" || lines[i-1] != "" {
				t.Errorf("%q: the agent's:\n%s", name, strings.Join(lines, "\n"))
			}
			if j := strings.Join(lines, "\n"); strings.Contains(j, "verified") || strings.Contains(j, " ?") {
				t.Errorf("%q: a mark or its legend is left:\n%s", name, j)
			}
		}
	}
}

// paneCell is the grid cell at the pane's row i (paneText's index) and the
// rune column col of that row's text.
func paneCell(m Model, i, col int) gridCell {
	f, _ := m.composeRects()
	return m.grid().at(f.X+col, f.Y+i)
}

// paneCol is the pane column of s on row i.
func paneCol(t *testing.T, lines []string, i int, s string) int {
	t.Helper()
	if i < 0 || !strings.Contains(lines[i], s) {
		t.Fatalf("no %q on row %d:\n%s", s, i, strings.Join(lines, "\n"))
	}
	return len([]rune(lines[i][:strings.Index(lines[i], s)]))
}

// The person's › in the accent blue; the words that say an entry was not sent
// from here muted, and so is busmon's line on what the person did.
func TestChatMessageColours(t *testing.T) {
	m, _ := messagesChat(t, "Charlie", nil)
	lines := paneText(m)
	i := paneRow(lines, "start step two")
	if st := paneCell(m, i, paneCol(t, lines, i, GlyphPrompt)).st; st.Role != RoleAccent || !st.Bold {
		t.Errorf("the person's › %+v, want bold RoleAccent", st)
	}
	j := paneRow(lines, notOurs)
	if st := paneCell(m, j, paneCol(t, lines, j, "not sent")).st; st.Role != RoleMuted {
		t.Errorf("%q: role %v, want muted", lines[j], st.Role)
	}
	k := paneRow(lines, "on it")
	if st := paneCell(m, k, paneCol(t, lines, k, "on it")).st; st.Role != RoleText {
		t.Errorf("the agent's words: role %v, want the text's", st.Role)
	}
}

// §3 C8: no block by default; chat.backgrounds on puts the person's words, to
// the thread's right edge, on the person background, never the agent's.
// display.animations changes neither.
func TestChatPersonBlockBackground(t *testing.T) {
	for _, c := range []struct {
		name       string
		set        func(*busmonSettings)
		background bool
	}{
		{"default", func(s *busmonSettings) {
			k, _ := config.Lookup("chat.backgrounds")
			s.ChatBackgrounds = k.Default.(bool)
		}, false},
		{"backgrounds on", func(s *busmonSettings) { s.ChatBackgrounds = true }, true},
		{"on, animations off", func(s *busmonSettings) { s.ChatBackgrounds, s.Animations = true, false }, true},
	} {
		t.Run(c.name, func(t *testing.T) {
			m, _ := messagesChat(t, "Charlie", c.set)
			lines := paneText(m)
			f, _ := m.composeRects()
			_, tr, _, _ := m.chatZones(m.ui.compose)
			i, a := paneRow(lines, "start step two"), paneRow(lines, "on it")
			from := tr.X + tr.W - f.X - Width(" start step two ")
			for col := 2; col < tr.X+tr.W-f.X; col++ {
				if got := paneCell(m, i, col).st.Block == BlockPerson; got != (c.background && col >= from) {
					t.Fatalf("row %q col %d: person background %v, want %v", lines[i], col, got, c.background)
				}
				if paneCell(m, a, col).st.Block != BlockNone {
					t.Fatalf("the agent's row %q is on a background at col %d", lines[a], col)
				}
			}
		})
	}
}

// T§8 with T§11: the composer's inside on its own background, the pair of
// the person's; chat.backgrounds off takes both.
func TestChatComposerBackground(t *testing.T) {
	for _, on := range []bool{true, false} {
		m := chatShell(t, 120, 35, &fakeWriter{}, t.TempDir())
		m.cfg.settings.ChatBackgrounds = on
		m = openChat(t, m, "coder")
		f, in := m.composeRects()
		g := m.grid()
		x0, x1 := f.X+3, f.X+f.W-3 // inside the box's two borders
		for y := in.Y; y < in.Y+in.H; y++ {
			for x := x0; x < x1; x++ {
				if got := g.at(x, y).st.Block == BlockComposer; got != on {
					t.Fatalf("backgrounds %v: composer cell (%d,%d) %q composer background %v", on, x, y, g.at(x, y).text, got)
				}
			}
		}
		if g.at(f.X+2, in.Y).st.Block != BlockNone || g.at(x1, in.Y).st.Block != BlockNone {
			t.Errorf("backgrounds %v: the box's borders are on the background", on)
		}
	}
}

// chat.timestamps relative says a gap's time in display.date_format's words,
// read against the model's clock (m.now, the clock every age in busmon reads),
// never a second time.Now (chat-heads-flake: the two cross midnight apart): with
// the model a day and a half on, it names the day. TestSimpleTimes has the others.
func TestChatRelativeTimeReadsTheModelClock(t *testing.T) {
	m, at := messagesChat(t, "Charlie", func(s *busmonSettings) { s.ChatTimestamps = "relative" })
	if got := m.chatTimeRows(at, at.Add(time.Second), 80); got != nil {
		t.Fatalf("a time a second after the last: %q", got[0].text())
	}
	noon := time.Date(at.Year(), at.Month(), at.Day(), 12, 0, 0, 0, time.Local)
	m.now = noon.Add(36 * time.Hour)
	want := quota.ResetLabel(noon, m.now, dateFormat)
	if got := m.chatTimeRows(noon.Add(-chatGapMin), noon, 80); len(got) != 1 || strings.TrimSpace(got[0].text()) != want {
		t.Fatalf("a gap's time %v, want %q", got, want)
	}
}

// The thread at T§13's four sizes: the person's sends (one busmon sent, one
// it did not), master's Markdown reply, on the fixture's fixed day.
func TestChatMessagesGolden(t *testing.T) {
	for _, size := range [][2]int{{120, 35}, {160, 45}, {190, 50}, {220, 60}} {
		t.Run(fmt.Sprintf("%dx%d", size[0], size[1]), func(t *testing.T) {
			at := func(m int) string { return histID(shellNow.Add(time.Duration(m) * time.Minute)) }
			m := chatShell(t, size[0], size[1], &fakeWriter{}, t.TempDir(), at(1))
			m.cfg.settings.PersonName = "Charlie"
			m = openChat(t, m, "master")
			m = step(t, m, tailMsg{events: []bus.Event{
				{ID: at(1), Kind: "cmd", Type: bus.CmdDirective, From: "charlie", Target: "master", Message: "Start with the Board. Keep the blue edge as in Agents."},
				{ID: at(2), Kind: "cmd", Type: bus.CmdReply, From: "master", Target: "charlie", Message: "**Planned**\n\n- @coder: the Board in blue\n- @architect: the specs\n\nFive choices left for the chat."},
				{ID: at(3), Kind: "cmd", Type: bus.CmdDirective, From: "charlie", Target: "master", Message: "A long line that wraps: " + strings.Repeat("word ", 40)},
			}})
			// chat-v3-plan §8: Dark, Light and 16 colours (the text is one, the
			// colours three); without colour the kind is still in the words.
			for _, p := range []struct {
				name, theme string
				colors      int
			}{{"dark", "dark", 1 << 24}, {"light", "light", 1 << 24}, {"16", "dark", 256}} {
				pt, err := ResolveTheme(p.theme, "", "", false, p.colors)
				if err != nil {
					t.Fatal(err)
				}
				m.paint = newPainter(pt)
				base := fmt.Sprintf("chat-messages-%dx%d-%s", size[0], size[1], p.name)
				if p.name == "dark" {
					checkGolden(t, base+".txt", m.grid().plain()+"\n")
				}
				checkGolden(t, base+".ansi", m.View().Content+"\n")
			}
			none, _ := ResolveTheme("dark", "", "", true, 1<<24)
			m.paint = newPainter(none)
			if v := regexp.MustCompile("\x1b\\[[0-9;]*m").ReplaceAllString(m.View().Content, ""); !strings.Contains(v, GlyphPrompt+" Start with the Board.") {
				t.Errorf("no colour: the person's sign is gone:\n%s", v)
			}
		})
	}
}
