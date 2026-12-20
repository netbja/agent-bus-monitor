package main

import (
	"fmt"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/history"
	"github.com/netbja/agent-bus-monitor/quota"
)

// chat-ui-v2-plan slice C2 (chat-busmon-ui_v2 T§3, T§4, T§11): each message
// a left bar in its author's colour, the person's block on its own
// background, the identity as a compact mark.

// chatFixtureClock is messagesChatClient's clock: the real one, which a
// test replaces to put two fixtures on either side of a minute.
var chatFixtureClock = time.Now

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
	now := chatFixtureClock().In(time.Local)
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

// headOf is the row above the message whose text is s: its head.
func headOf(t *testing.T, lines []string, s string) string {
	t.Helper()
	i := paneRow(lines, s)
	if i < 1 {
		t.Fatalf("%q not in the thread:\n%s", s, strings.Join(lines, "\n"))
	}
	return lines[i-1]
}

// chat-v3-plan §2.4 (T§3, T§4): the head is the bar, the bold name and its
// kind, "<person.name> · You" or "<agent> · <client>", then the time at the
// right edge and the mark after it: a dim ? on every agent line and every
// person line busmon did not send; empty person.name leaves "You" alone.
func TestChatMessageHeads(t *testing.T) {
	for _, c := range []struct{ name, want string }{{"Charlie", "Charlie · You"}, {"", "You"}} {
		chatHeadsCheck(t, c.name, c.want)
	}
}

// Two fixtures a minute apart (the real clock crossing a minute between
// them, chat-heads-flake): each head's time is read against the fixture
// whose thread is drawn.
func TestChatMessageHeadsAcrossAMinute(t *testing.T) {
	base := time.Now().Truncate(time.Minute)
	calls := 0
	chatFixtureClock = func() time.Time {
		calls++
		if calls%2 == 1 {
			return base.Add(-100 * time.Millisecond) // the first fixture, the minute before
		}
		return base.Add(100 * time.Millisecond)
	}
	t.Cleanup(func() { chatFixtureClock = time.Now })
	chatHeadsCheck(t, "Charlie", "Charlie · You")
	if calls < 2 {
		t.Fatalf("the check built %d fixture(s): nothing crossed a minute", calls)
	}
}

// chatHeadsCheck is TestChatMessageHeads for one person.name.
func chatHeadsCheck(t *testing.T, name, want string) {
	t.Helper()
	for _, c := range []struct{ name, want string }{{name, want}} {
		m, at := messagesChat(t, c.name, nil)
		if h := headOf(t, paneText(m), "on it"); strings.Contains(h, "·") { // no client known: the name alone
			t.Errorf("%q: an agent with no client: %q", c.name, h)
		}
		m, at = messagesChatClient(t, c.name, nil, "claude-code") // as the launcher writes it (chat_header_test.go); its own times: the clock may have crossed a minute since the first (chat-heads-flake)
		lines := paneText(m)
		bar := GlyphChatBar + " "
		client := chatClientOf(m.snap.agents["coder"])
		for _, h := range []struct {
			text, who string
			at        time.Time
			mark      bool
		}{
			{"start step two", c.want, at, false},                 // busmon's own send
			{"skip the tests", c.want, at.Add(time.Minute), true}, // a person entry busmon did not send
			{"on it", "coder · " + client, at.Add(2 * time.Minute), true},
		} {
			head := headOf(t, lines, h.text)
			right := h.at.Format("15:04")
			if h.mark {
				right += " ?"
			}
			row := strings.TrimRight(head, " │")
			if !strings.Contains(row, bar+h.who+"  ") || !strings.HasSuffix(row, "  "+right) || strings.Contains(head, "unverified") {
				t.Errorf("%q: head of %q is %q, want %q then %q at the right edge", c.name, h.text, head, bar+h.who, right)
			}
			if !h.mark && strings.Contains(head, "?") {
				t.Errorf("%q: busmon's own send is marked: %q", c.name, head)
			}
			if strings.Contains(head, "you · You") {
				t.Errorf("%q: the default name doubled: %q", c.name, head)
			}
		}
		// The time is right-aligned: its last cell is the thread's last.
		if a, b := headOf(t, lines, "start step two"), headOf(t, lines, "on it"); len([]rune(strings.TrimRight(a, " │")))+2 != len([]rune(strings.TrimRight(b, " │"))) || len([]rune(a)) != len([]rune(b)) {
			t.Errorf("%q: the times do not end in one column:\n%q\n%q", c.name, a, b)
		}
		// T§4 "keep verification details accessible": the mark is explained.
		if paneRow(lines, "? sender not verified") < 0 {
			t.Errorf("%q: no legend for the mark:\n%s", c.name, strings.Join(lines, "\n"))
		}
	}
}

// The legend is drawn only when a mark is: a thread of busmon's own sends
// alone has none.
func TestChatLegendOnlyWithAMark(t *testing.T) {
	dir := t.TempDir()
	mine := histID(time.Now().Add(-time.Minute))
	writeArchive(t, dir, history.Entry{Stream: "cmd", ID: mine, F: map[string]string{"from": "charlie", "target": "architect", "type": "directive", "command": "only mine"}})
	m := openChat(t, chatShell(t, 140, 45, &fakeWriter{}, dir, mine), "architect") // the shell's fixture writes to coder
	if lines := paneText(m); paneRow(lines, "only mine") < 0 || paneRow(lines, "sender not verified") >= 0 {
		t.Fatalf("legend without a mark:\n%s", strings.Join(lines, "\n"))
	}
}

// paneCell is the grid cell at the pane's row i (paneText's index) and the
// rune column col of that row's text.
func paneCell(m Model, i, col int) gridCell {
	f, _ := m.composeRects()
	return m.grid().at(f.X+col, f.Y+i)
}

// barCol is the column of the bar on pane row i.
func barCol(t *testing.T, lines []string, i int) int {
	t.Helper()
	rs := []rune(lines[i])
	for x := 1; x < len(rs); x++ { // past the pane's own left border, a │ too since chat v2.1 §1
		if string(rs[x]) == GlyphChatBar {
			return x
		}
	}
	t.Fatalf("no bar on %q", lines[i])
	return -1
}

// T§3: the person's bar and name in the accent blue, the agent's in its
// colour (master mint, T§3 "Master messages"), the time muted, the mark dim.
func TestChatMessageColours(t *testing.T) {
	m, _ := messagesChat(t, "Charlie", nil)
	lines := paneText(m)
	i := paneRow(lines, "start step two") - 1
	x := barCol(t, lines, i)
	if st := paneCell(m, i, x).st; st.Role != RoleAccent {
		t.Errorf("the person's bar role %v, want RoleAccent", st.Role)
	}
	if st := paneCell(m, i, x+2).st; st.Role != RoleAccent || !st.Bold {
		t.Errorf("the person's name %+v, want bold RoleAccent", st)
	}
	if st := paneCell(m, i, x+2+len([]rune("Charlie · You"))-3).st; st.Role != RoleAccent || !st.Bold {
		t.Errorf("the person's kind (· You) %+v, want bold RoleAccent", st)
	}
	if st := paneCell(m, i, len([]rune(strings.TrimRight(lines[i], " │")))-1).st; st.Role != RoleMuted {
		t.Errorf("the time's role %v, want muted", st.Role)
	}
	j := paneRow(lines, "skip the tests") - 1
	q := strings.LastIndex(lines[j], "?")
	if st := paneCell(m, j, len([]rune(lines[j][:max(0, q)]))).st; !markedHead(lines[j]) || st.Role != RoleDim {
		t.Errorf("the mark on %q: role %v, want a dim ?", lines[j], st.Role)
	}
	// Master's lines are mint, whatever its provider.
	dir := t.TempDir()
	writeArchive(t, dir, history.Entry{Stream: "cmd", ID: histID(time.Now().Add(-time.Minute)), F: map[string]string{"from": "master", "target": "charlie", "type": "reply", "command": "noted"}})
	mm := openChat(t, chatShell(t, 140, 45, &fakeWriter{}, dir), "master")
	ml := paneText(mm)
	k := paneRow(ml, "noted") - 1
	xb := barCol(t, ml, k)
	for _, c := range []int{xb, xb + 2} {
		if st := paneCell(mm, k, c).st; st.Role != RoleOK {
			t.Errorf("master's head cell %d role %v, want mint (RoleOK)", c, st.Role)
		}
	}
	if st := paneCell(mm, k+1, xb).st; ml[k+1] == "" || paneCell(mm, k+1, xb).text != GlyphChatBar || st.Role != RoleOK {
		t.Errorf("master's body row %q has no mint bar", ml[k+1])
	}
}

// T§3, Q2 A: the person's block (head and body, the thread's whole width) on
// the person background; the agent's not; chat.backgrounds off takes it
// away and keeps the bar; display.animations off does not (the directive:
// the blue never depends on it).
func TestChatPersonBlockBackground(t *testing.T) {
	for _, c := range []struct {
		name       string
		set        func(*busmonSettings)
		background bool
	}{
		{"default", nil, true},
		{"animations off", func(s *busmonSettings) { s.Animations = false }, true},
		{"backgrounds off", func(s *busmonSettings) { s.ChatBackgrounds = false }, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			m, _ := messagesChat(t, "Charlie", c.set)
			lines := paneText(m)
			f, _ := m.composeRects()
			i := paneRow(lines, "start step two")
			x := barCol(t, lines, i-1)
			for _, row := range []int{i - 1, i} {
				if paneCell(m, row, x).text != GlyphChatBar {
					t.Errorf("row %q lost its bar", lines[row])
				}
				for col := x; col < f.W-2; col++ { // the thread's width, up to the scrollbar
					if got := paneCell(m, row, col).st.Block == BlockPerson; got != c.background {
						t.Fatalf("row %q col %d: person background %v, want %v", lines[row], col, got, c.background)
					}
				}
			}
			a := paneRow(lines, "on it")
			for col := x; col < f.W-2; col++ {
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

// chat.timestamps: clock (15:04), relative (display.date_format's words,
// quota.ResetLabel), off (no time).
func TestChatTimestamps(t *testing.T) {
	for _, c := range []struct {
		mode string
		want func(time.Time) string
	}{
		{"clock", func(at time.Time) string { return "  " + at.Format("15:04") }},
		{"", func(at time.Time) string { return "  " + at.Format("15:04") }}, // unset: the default
		{"relative", nil}, // against the model's clock, below
		{"off", func(time.Time) string { return GlyphChatBar + " Charlie · You" }},
	} {
		m, at := messagesChat(t, "Charlie", func(s *busmonSettings) { s.ChatTimestamps = c.mode })
		h := headOf(t, paneText(m), "start step two")
		if c.want == nil {
			now := m.now
			c.want = func(at time.Time) string { return "  " + quota.ResetLabel(at, now, dateFormat) }
		}
		if !strings.HasSuffix(strings.TrimRight(h, " │"), c.want(at)) {
			t.Errorf("chat.timestamps %q: head %q, want %q", c.mode, h, c.want(at))
		}
		if c.mode == "off" && (strings.Contains(h, at.Format("15:04")) || strings.TrimRight(h, " │") != "│ "+GlyphChatBar+" Charlie · You") {
			t.Errorf("off still has a time: %q", h)
		}
	}
}

// chat.timestamps relative reads the model's clock (m.now, the clock every
// age in busmon reads), never a second time.Now (chat-heads-flake: the two
// cross midnight apart): with the model a day and a half on, the head names
// the day, not "today".
func TestChatRelativeTimeReadsTheModelClock(t *testing.T) {
	m, at := messagesChat(t, "Charlie", func(s *busmonSettings) { s.ChatTimestamps = "relative" })
	m.now = at.Add(36 * time.Hour)
	m.ui.compose.chat.dirty = true
	m.layoutCompose()
	want := "  " + quota.ResetLabel(at, m.now, dateFormat)
	if h := headOf(t, paneText(m), "start step two"); !strings.HasSuffix(strings.TrimRight(h, " │"), want) {
		t.Fatalf("head %q, want %q at the right edge", h, want)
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
			if v := regexp.MustCompile("\x1b\\[[0-9;]*m").ReplaceAllString(m.View().Content, ""); !strings.Contains(v, GlyphChatBar+" Charlie · You") || !strings.Contains(v, GlyphChatBar+" master") {
				t.Errorf("no colour: the person's kind or the bars are gone:\n%s", v)
			}
		})
	}
}

// markedHead: a message head (a paneText row) ends with the ? mark.
func markedHead(row string) bool {
	return strings.HasSuffix(strings.TrimRight(row, " │"), " ?")
}
