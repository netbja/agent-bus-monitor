package main

import (
	"strings"
	"testing"
)

// chat-ui-v2-plan C1 (T§2): one compact header row inside the pane, the
// mint "Chat" badge, then @agent │ client │ ctx N%, the mode right-aligned;
// a thin rule under it, the messages' title on it (busmon-chat-ease §2). The frame's title and the "to:" row no longer
// repeat the agent or the mode. What is unknown is not drawn.

// chatHeadRows are the pane's first three rows: its top border, then the
// header and the rule under it inside the side borders, trimmed.
func chatHeadRows(m Model) (top, header, rule string) {
	p := paneText(m)
	inner := func(s string) string {
		rs := []rune(s)
		return strings.TrimSpace(string(rs[1 : len(rs)-1]))
	}
	return p[0], inner(p[1]), inner(p[2])
}

func TestChatHeaderIsOneRowWithAgentClientCtxAndMode(t *testing.T) {
	m := chatShell(t, 150, 45, &fakeWriter{}, t.TempDir())
	m.snap.agents["coder"].client = "claude-code" // as the launcher writes it; people say Claude
	m.snap.agents["coder"].ctxFill = freshFill(54)
	m = openChat(t, m, "coder")
	top, header, rule := chatHeadRows(m)
	for _, want := range []string{"Chat", "@coder", "Claude", "ctx 54%", "Directive " + GlyphDown} {
		if !strings.Contains(header, want) {
			t.Errorf("header %q lacks %q", header, want)
		}
	}
	if i, j, k := strings.Index(header, "@coder"), strings.Index(header, "Claude"), strings.Index(header, "ctx 54%"); !(i < j && j < k) {
		t.Errorf("header %q: want @agent, client, ctx from left to right", header)
	}
	if !strings.Contains(header, glyphVertical+"  Claude  "+glyphVertical) {
		t.Errorf("header %q: the client is not named as people call it (Claude)", header)
	}
	if strings.Count(header, glyphVertical) != 2 {
		t.Errorf("header %q: want two separators between three groups", header)
	}
	if !strings.HasSuffix(header, "Directive "+GlyphDown+" "+GlyphRemove) {
		t.Errorf("header %q: the mode is not right-aligned", header)
	}
	if strings.Contains(top, "@coder") || strings.Contains(top, "directive") || strings.Contains(top, "Chat") {
		t.Errorf("the frame's top %q repeats the header", top)
	}
	if rest, ok := strings.CutPrefix(rule, glyphHorizontal+" Messages "); !ok || rest == "" || strings.Trim(rest, glyphHorizontal) != "" {
		t.Errorf("the row under the header %q is not a thin rule with the messages' title", rule)
	}
	for _, l := range paneText(m) {
		if strings.Contains(l, "to: ") {
			t.Errorf("a redundant recipient row %q", l)
		}
	}
	f, _ := m.composeRects()
	g := m.grid()
	x := f.X + len([]rune(paneText(m)[1][:strings.Index(paneText(m)[1], "Chat")]))
	if c := g.at(x, f.Y+1); !c.st.Pill || c.st.Role != RoleOK {
		t.Errorf("the Chat badge's cell %+v: want a mint pill", c.st)
	}
}

func TestChatHeaderHidesWhatIsUnknown(t *testing.T) {
	m := chatShell(t, 150, 45, &fakeWriter{}, t.TempDir())
	a := m.snap.agents["coder"]
	a.client, a.provider, a.ctxFill, a.ctxRaw = "", "", nil, ""
	m = openChat(t, m, "coder")
	_, header, _ := chatHeadRows(m)
	if !strings.Contains(header, "@coder") || strings.Contains(header, "ctx") || strings.Contains(header, glyphVertical) {
		t.Errorf("header %q: an unknown client or ctx is drawn, or a separator with nothing after it", header)
	}
}

func TestChatHeaderModeFollowsCtrlN(t *testing.T) {
	m := openChat(t, chatShell(t, 150, 45, &fakeWriter{}, t.TempDir()), "coder")
	m = keys(t, m, kCtrlN)
	_, header, _ := chatHeadRows(m)
	if !strings.HasSuffix(header, "Question "+GlyphDown+" "+GlyphRemove) {
		t.Fatalf("header %q after Ctrl+N: want the question mode, right-aligned", header)
	}
}

// A click on the header's row opens the agent selector (C5, Q3: the way
// in when a multiplexer swallows Ctrl+A), as it focused the recipient's
// field before; a click in the text gives the composer back, the agent
// unchanged.
func TestChatHeaderClickOpensTheSelector(t *testing.T) {
	m := openChat(t, chatShell(t, 150, 45, &fakeWriter{}, t.TempDir()), "coder")
	f, _ := m.composeRects()
	m = clickAt(t, m, f.X+4, f.Y+1)
	if m.ui.compose.focus != chatPick || !strings.Contains(strings.Join(paneText(m), "\n"), "to: @") {
		t.Fatalf("a click on the header: state %v", m.ui.compose.focus)
	}
	_, _, _, in := m.chatZones(m.ui.compose)
	m = clickAt(t, m, in.X, in.Y)
	if _, header, _ := chatHeadRows(m); m.ui.compose.focus != chatCompose || m.ui.compose.recipient() != "coder" || !strings.Contains(header, "Chat") {
		t.Fatalf("a click in the text: state %v, header %q", m.ui.compose.focus, header)
	}
}

// chat.width (chat-ui-v2-plan §10, moved from C0b): the pane is that share
// of the screen, and at 40 and 80 what is left of it at 120x35 is the
// screen as drawn without the chat: the Board stays readable, untouched.
func TestChatWidthSettingSizesThePane(t *testing.T) {
	for _, pct := range []int{40, 60, 80} {
		m := chatShell(t, 120, 35, &fakeWriter{}, t.TempDir())
		m.cfg.settings.ChatWidth = pct
		closed := strings.Split(screen(m), "\n")
		m = openChat(t, m, "coder")
		f, _ := m.composeRects()
		if want := 120 * pct / 100; f.W != want || f.X+f.W != 120 {
			t.Errorf("chat.width %d: pane %+v, want the right %d columns", pct, f, want)
			continue
		}
		for y, row := range strings.Split(screen(m), "\n") {
			if y < f.Y || y == 34 { // the screen's hint row says the chat's keys
				continue
			}
			if got, want := string([]rune(row)[:f.X]), string([]rune(closed[y])[:f.X]); got != want {
				t.Errorf("chat.width %d, row %d left of the pane: %q, without the chat %q", pct, y, got, want)
				break
			}
		}
	}
}

// The mode never leaves the header (reviewer-codex, C1 r1): on a narrow
// pane the optional groups give way first, ctx then the client, then the
// agent's name is cut; the mode stays right-aligned and whole.
func TestChatHeaderKeepsTheModeOnANarrowPane(t *testing.T) {
	for w := 100; w <= 160; w += 4 {
		m := chatShell(t, w, 35, &fakeWriter{}, t.TempDir())
		m.cfg.settings.ChatWidth = 40
		m.snap.agents["coder"].client = "claude-code"
		m.snap.agents["coder"].ctxFill = freshFill(54)
		m = openChat(t, m, "coder")
		_, header, _ := chatHeadRows(m)
		if !strings.HasSuffix(header, "Directive "+GlyphDown+" "+GlyphRemove) || !strings.HasPrefix(header, "Chat") || !strings.Contains(header, "@") {
			t.Errorf("%d columns at chat.width 40: header %q lost the badge, the agent or the mode", w, header)
		}
		if strings.Contains(header, "ctx") && !strings.Contains(header, "Claude") {
			t.Errorf("%d columns: header %q dropped the client before ctx", w, header)
		}
	}
}

// Every width, down to the mode alone: the row never overflows w, ends with
// the mode whenever the mode fits, and keeps the badge and "@" while they fit.
func TestChatHeaderFitsEveryWidth(t *testing.T) {
	m := chatShell(t, 150, 45, &fakeWriter{}, t.TempDir())
	m.snap.agents["coder"].client = "claude-code"
	m.snap.agents["coder"].ctxFill = freshFill(54)
	m = openChat(t, m, "coder")
	mode := "Directive " + GlyphDown
	for w := 1; w <= 70; w++ {
		l := m.chatHeader(m.ui.compose, w)
		got := l.text()
		if l.Width() > w {
			t.Errorf("w %d: %q is %d cells wide", w, got, l.Width())
		}
		if w > Width(mode) && !strings.HasSuffix(got, mode) {
			t.Errorf("w %d: %q lost the mode", w, got)
		}
		if w >= Width(mode)+1+len(" Chat ")+2+2 && !strings.Contains(got, "@") {
			t.Errorf("w %d: %q lost the agent with room for its first letter", w, got)
		}
		if w >= Width(mode)+1+len(" Chat ") && !strings.HasPrefix(got, " Chat ") {
			t.Errorf("w %d: %q lost the badge with room for it", w, got)
		}
	}
}

// A broadcast (no agent: Esc from the selector of a fresh window) keeps
// the recipient's row in the header, which says how to pick an agent:
// "Chat @" alone would leave no way to one (foureyes, C1 nit).
func TestChatEmptyRecipientKeepsItsRow(t *testing.T) {
	m := keys(t, chatShell(t, 150, 45, &fakeWriter{}, t.TempDir()), 'I', kEsc)
	if c := m.ui.compose; c == nil || c.focus != chatCompose || c.recipient() != "" {
		t.Fatalf("a broadcast window: %+v", c)
	}
	if _, header, _ := chatHeadRows(m); !strings.HasPrefix(header, "to: ") || !strings.Contains(header, "Ctrl+A") {
		t.Fatalf("an empty recipient: header row %q, want its to: row naming Ctrl+A", header)
	}
}

// ctx never shows without the client, even when the client's group is the
// wider one (foureyes, C1 r1 nit: "Claude" was narrower than "ctx 54%").
func TestChatHeaderDropsCtxBeforeAWiderClient(t *testing.T) {
	m := chatShell(t, 150, 45, &fakeWriter{}, t.TempDir())
	a := m.snap.agents["coder"]
	a.client, a.provider, a.ctxFill = "verylongclient", "", freshFill(54) // no provider known: the raw client, wider than ctx
	m = openChat(t, m, "coder")
	for w := 20; w <= 70; w++ {
		got := m.chatHeader(m.ui.compose, w).text()
		if strings.Contains(got, "ctx") && !strings.Contains(got, "Verylongclient") {
			t.Errorf("w %d: %q shows ctx without the client", w, got)
		}
	}
}
