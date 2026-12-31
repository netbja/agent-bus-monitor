package main

import (
	"fmt"
	"strings"
	"testing"
)

// chat-ui-v2-plan slice C4 (chat-busmon-ui_v2 T§8, T§9): the composer and
// the chat's one footer.

// chatRows is the screen's rows from y0 to y1 (excluded), inside the pane's
// frame, trailing spaces cut.
func chatRows(m Model, y0, y1 int) []string {
	f, _ := m.composeRects()
	rows := strings.Split(screen(m), "\n")
	var out []string
	for y := y0; y < y1; y++ {
		rs := []rune(rows[y])
		out = append(out, strings.TrimRight(string(rs[min(f.X+1, len(rs)):min(f.X+f.W-1, len(rs))]), " "))
	}
	return out
}

// chatFoot is the chat's footer rows: under the composer's box and the
// agent's status, above the frame's bottom border.
func chatFoot(m Model) []string {
	f, in := m.composeRects()
	return chatRows(m, in.Y+in.H+2, f.Y+f.H-1)
}

// T§8: the input sits in a box, a mint bar on its left while it has the
// focus, the ❯ prompt on its first row, a muted placeholder naming the mode
// and the agent.
func TestChatComposerBox(t *testing.T) {
	m := openChat(t, chatShell(t, 120, 35, &fakeWriter{}, t.TempDir()), "coder")
	f, in := m.composeRects()
	box := chatRows(m, in.Y-1, in.Y+in.H+1)
	if top, bot := strings.TrimSpace(box[0]), strings.TrimSpace(box[len(box)-1]); !strings.HasPrefix(top, "╭▸ WRITE ─") || !strings.HasSuffix(top, "─╮") || !strings.HasPrefix(bot, "╰─") || !strings.HasSuffix(bot, "─╯") {
		t.Fatalf("no box around the input:\n%s", strings.Join(box, "\n"))
	}
	first := strings.TrimSpace(box[1])
	if !strings.HasPrefix(first, GlyphChatBarOn+" ❯  Send a directive to @coder…") { // the cursor's cell between them

		t.Fatalf("first input row %q", first)
	}
	g := m.grid()
	bar := strings.Index(box[1], GlyphChatBarOn)
	barX := f.X + 1 + len([]rune(box[1][:bar]))
	if st := g.at(barX, in.Y).st; st.Role != RoleOK {
		t.Errorf("the focus bar's role %v, want mint (RoleOK)", st.Role)
	}
	prompt := barX + 2
	if st := g.at(prompt, in.Y).st; g.at(prompt, in.Y).text != "❯" || st.Role != RoleOK {
		t.Errorf("the prompt %q role %v", g.at(prompt, in.Y).text, st.Role)
	}
	if st := g.at(prompt+3, in.Y).st; st.Role != RoleMuted {
		t.Errorf("the placeholder's role %v, want muted", st.Role)
	}
	// The mode follows Ctrl+N; the text replaces the placeholder.
	m = keys(t, m, kCtrlN)
	if row := chatRows(m, in.Y, in.Y+1)[0]; !strings.Contains(row, "❯  Send a question to @coder…") {
		t.Errorf("question mode: %q", row)
	}
	m = typeText(t, m, "hello")
	if row := chatRows(m, in.Y, in.Y+1)[0]; !strings.Contains(row, "❯ hello") || strings.Contains(row, "Send a") {
		t.Errorf("typed: %q", row)
	}
	// The agent selector holding the keyboard (C5, where the recipient field
	// was): the bar is the box's plain border, the thin │, in the line's
	// colour, not the heavy mint one (busmon-chat-ease §2).
	m = keys(t, m, kCtrlA)
	_, in = m.composeRects() // the selector's footer is its own: the input may have moved
	if row := chatRows(m, in.Y, in.Y+1)[0]; strings.Contains(row, "▌") || !strings.HasPrefix(strings.TrimSpace(row), "│ ❯ hello") {
		t.Errorf("the field focused: %q", row)
	}
	if st := m.grid().at(barX, in.Y).st; st.Role != RoleLine {
		t.Errorf("the field focused: the bar's role %v, want the box's line colour", st.Role)
	}
}

// T§8: two lines at least, eight at most; past eight the input scrolls,
// the cursor's line in view. Replaces the old three-to-six rule.
func TestChatComposerGrowsFromTwoToSixLines(t *testing.T) {
	m := openChat(t, chatShell(t, 120, 40, &fakeWriter{}, t.TempDir()), "coder")
	if _, in := m.composeRects(); in.H != 2 {
		t.Fatalf("empty input %d lines, want 2", in.H)
	}
	m = keys(t, m, '1', kAltEnter, '2', kAltEnter, '3', kAltEnter, '4', kAltEnter, '5')
	if _, in := m.composeRects(); in.H != 5 {
		t.Fatalf("5 lines: %d", in.H)
	}
	for _, r := range "6789" {
		m = keys(t, m, kAltEnter, r)
	}
	m = keys(t, m, kAltEnter, 'X')
	_, in := m.composeRects()
	if in.H != 6 {
		t.Fatalf("10 lines: %d, want 6", in.H)
	}
	rows := strings.Join(chatRows(m, in.Y, in.Y+in.H), "\n")
	if !strings.Contains(rows, "X") || strings.Contains(rows, "❯ 1") {
		t.Errorf("past eight lines the input scrolls to the cursor:\n%s", rows)
	}
}

// T§9: one footer, the keys bold in the accent colour, their words muted:
// send and new line as input.enter_sends has them, Ctrl+A agent, Tab focus, Esc page (over the page Esc close), Esc Esc close, the
// context key as compose.context_key names it, Ctrl+N mode (the binding
// table's order). Narrower than it needs, it takes a second row; no hint is
// cut.
func TestChatFooter(t *testing.T) {
	want := []string{"Ctrl+S send", "Enter new line", "Ctrl+A agent", "Tab focus", "Esc page", "Esc Esc close", "Ctrl+O context", "Ctrl+N mode"}
	m := openChat(t, chatShell(t, 260, 60, &fakeWriter{}, t.TempDir()), "coder")
	foot := chatFoot(m)
	if len(foot) != 1 {
		t.Fatalf("at 260 columns the footer is one row: %q", foot)
	}
	last := -1
	for _, h := range want {
		i := strings.Index(foot[0], h)
		if i <= last {
			t.Fatalf("%q missing or out of order in %q", h, foot[0])
		}
		last = i
	}
	f, in := m.composeRects()
	g := m.grid()
	y := in.Y + in.H + 2
	x := f.X + 1 + len([]rune(foot[0][:strings.Index(foot[0], "Tab focus")]))
	if k, w := g.at(x, y).st, g.at(x+4, y).st; k.Role != RoleAccent || !k.Bold || w.Role != RoleMuted || w.Bold {
		t.Errorf("Tab: key %+v, word %+v", k, w)
	}
	// 120x35: the pane is 72 wide; two rows, every hint whole.
	m = openChat(t, chatShell(t, 120, 35, &fakeWriter{}, t.TempDir()), "coder")
	foot = chatFoot(m)
	all := strings.Join(foot, "\n")
	if len(foot) != 2 || strings.Contains(all, "…") {
		t.Fatalf("at 120 columns: %q", foot)
	}
	over := []string{"Ctrl+S send", "Enter new line", "Ctrl+A agent", "Tab focus", "Esc close", "Ctrl+O context", "Ctrl+N mode"} // over the page one Esc closes
	for _, h := range over {
		if !strings.Contains(all, h) {
			t.Errorf("%q missing at 120 columns: %q", h, foot)
		}
	}
	// The settings: Enter sends, the chip on Ctrl+G.
	m = chatShell(t, 220, 60, &fakeWriter{}, t.TempDir())
	m.cfg.settings.EnterSends = true // as loadBusmonSettings read them
	setEnterSends(true)
	setContextKey("ctrl+g")
	t.Cleanup(func() { setEnterSends(false); setContextKey("ctrl+o") })
	all = strings.Join(chatFoot(openChat(t, m, "coder")), "\n")
	for _, h := range []string{"Enter send", "Alt+Enter new line", "Ctrl+G context"} {
		if !strings.Contains(all, h) {
			t.Errorf("%q missing with enter_sends on and ctrl+g: %q", h, all)
		}
	}
}

// T§9: a click on a hint of the footer's second row does its key: Ctrl+N
// there turns the mode.
func TestChatFooterSecondRowClick(t *testing.T) {
	m := openChat(t, chatShell(t, 120, 35, &fakeWriter{}, t.TempDir()), "coder")
	foot := chatFoot(m)
	f, in := m.composeRects()
	if len(foot) != 2 {
		t.Fatalf("at 120 columns the footer is two rows: %q", foot)
	}
	i := strings.Index(foot[1], "Ctrl+N mode")
	if i < 0 {
		t.Fatalf("Ctrl+N mode not on the second row: %q", foot)
	}
	m.composeClick(f.X+1+len([]rune(foot[1][:i]))+1, in.Y+in.H+3)
	if c := m.ui.compose; c == nil || c.mode != composeModes[1] {
		t.Fatalf("a click on Ctrl+N mode: %+v", c)
	}
}

// T§9: while the chat is open the shell's footer carries none of its keys;
// closed, the shell's footer is back.
func TestChatHidesTheShellsChatHints(t *testing.T) {
	m := chatShell(t, 120, 35, &fakeWriter{}, t.TempDir())
	before := strings.Split(screen(m), "\n")[m.layout.Footer.Y]
	m = openChat(t, m, "coder")
	f, _ := m.composeRects()
	under := string([]rune(strings.Split(screen(m), "\n")[m.layout.Footer.Y])[:f.X])
	for _, h := range []string{"send", "agent", "draft", "context", "mode"} {
		if strings.Contains(under, h) {
			t.Errorf("the shell's footer repeats %q under the chat: %q", h, under)
		}
	}
	m = keys(t, m, kEsc)
	if after := strings.Split(screen(m), "\n")[m.layout.Footer.Y]; after != before {
		t.Errorf("closed, the footer is not back:\n%q\n%q", after, before)
	}
}

// The chat with a three-line draft at T§13's sizes: the box, the bar, the
// prompt, the footer on one row or two.
func TestChatComposerGoldens(t *testing.T) {
	for _, size := range [][2]int{{120, 35}, {160, 45}, {190, 50}, {220, 60}} {
		t.Run(fmt.Sprintf("%dx%d", size[0], size[1]), func(t *testing.T) {
			withPalette(t, "dark", false, 1<<24)
			m := openChat(t, chatShell(t, size[0], size[1], &fakeWriter{}, t.TempDir()), "coder")
			m = keys(t, typeText(t, m, "first line"), kAltEnter)
			m = keys(t, typeText(t, m, "second line"), kAltEnter)
			m = typeText(t, m, "third")
			m.paint = newPainter(th)
			base := fmt.Sprintf("chat-composer-%dx%d-dark", size[0], size[1])
			checkGolden(t, base+".txt", m.grid().plain()+"\n")
			checkGolden(t, base+".ansi", m.View().Content+"\n")
		})
	}
}

// T§9 "do not truncate essential shortcuts" (reviewer-codex, C4 merge r1):
// on a narrow terminal the footer wraps to as many rows as its hints need,
// every hint whole, and a click on a hint of its last row still does its
// key.
func TestChatFooterKeepsEveryHintOnANarrowScreen(t *testing.T) {
	want := []string{"Ctrl+S send", "Enter new line", "Ctrl+A agent", "Tab focus", "Esc close", "Ctrl+O context", "Ctrl+N mode"}
	for _, sz := range [][2]int{{40, 24}, {60, 20}, {80, 24}} {
		m := openChat(t, chatShell(t, sz[0], sz[1], &fakeWriter{}, t.TempDir()), "coder")
		foot := chatFoot(m)
		all := strings.Join(foot, "\n")
		for _, h := range want {
			if !strings.Contains(all, h) {
				t.Errorf("%dx%d: %q not whole in the footer %q", sz[0], sz[1], h, foot)
			}
		}
		if sz[0] != 40 {
			continue
		}
		f, in := m.composeRects()
		last := len(foot) - 1
		i := strings.Index(foot[last], "Ctrl+N mode")
		if i < 0 {
			t.Fatalf("40x24: Ctrl+N mode not on the last row %q", foot)
		}
		m.composeClick(f.X+1+len([]rune(foot[last][:i]))+1, in.Y+in.H+2+last)
		if c := m.ui.compose; c == nil || c.mode != composeModes[1] {
			t.Fatalf("40x24: a click on Ctrl+N mode on the footer's last row: %+v", c)
		}
	}
}

// The footer never takes the text's row (foureyes, C4 r2): on the smallest
// panes busmon draws (layout's minWidth 30, minHeight 6) it keeps the rows
// left under the top border, the header's row and its rule and one text
// row, folds what does not fit into "…", and never reaches the header.
func TestChatFooterNeverCoversTheText(t *testing.T) {
	for _, sz := range [][2]int{{30, 6}, {30, 8}, {40, 8}, {30, 12}} {
		m := openChat(t, chatShell(t, sz[0], sz[1], &fakeWriter{}, t.TempDir()), "coder")
		f, in := m.composeRects()
		n := m.chatFootN()
		top := f.Y + f.H - 1 - n
		if n > 0 && in.Y+in.H > top {
			t.Errorf("%dx%d: the text (rows %d to %d) runs under the footer from row %d", sz[0], sz[1], in.Y, in.Y+in.H-1, top)
		}
		if top < f.Y+chatTop {
			t.Errorf("%dx%d: the footer starts at row %d, over the header or its rule (the thread's first row is %d)", sz[0], sz[1], top, f.Y+chatTop)
		}
		if in.H < 1 {
			t.Errorf("%dx%d: no text row", sz[0], sz[1])
		}
		g := m.grid() // the footer's drawn rows: a pane this short has no box for chatFoot to skip
		var foot string
		for y := top; y < f.Y+f.H-1; y++ {
			foot += g.rowText(y) + "\n"
		}
		if sz == [2]int{30, 8} && !strings.Contains(foot, GlyphEllipsis) { // at 30x6 C1's header rule leaves no footer row (busmon says the terminal is too small there)
			t.Errorf("30x8: the footer %q does not say hints are hidden", foot)
		}
	}
}
