package main

import (
	"fmt"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
)

// chat-v3-plan step C5: the agent selector (Ctrl+A, the header's click, a
// chat opened with no recipient) and Tab's cycle through the chat's states.

// agentPickShell is a chat with coder, its thread read.
func agentPickShell(t *testing.T, fw *fakeWriter) Model {
	t.Helper()
	m := chatShell(t, 140, 40, fw, t.TempDir())
	none := filepath.Join(t.TempDir(), "roles.toml") // no roles.toml: the order never follows the session's (master, then by name)
	m.cfg.getenv = func(k string) string {
		if k == "ROLES_TOML" {
			return none
		}
		return ""
	}
	return openChat(t, m, "coder")
}

// pickRowsDrawn are the selector's drawn rows (after its filter line).
func pickRowsDrawn(m Model) []string {
	c := m.ui.compose
	_, tr, _, _ := m.chatZones(c)
	rows := strings.Split(screen(m), "\n")
	var out []string
	for y := tr.Y + 1; y < tr.Y+tr.H; y++ {
		rs := []rune(rows[y])
		s := strings.TrimSpace(string(rs[min(tr.X, len(rs)):min(tr.X+tr.W, len(rs))]))
		if s != "" {
			out = append(out, s)
		}
	}
	return out
}

// pickEnter presses Enter in the selector and runs the thread's load.
func pickEnter(t *testing.T, m Model) Model {
	t.Helper()
	m, cmd := pressCmd(t, m, kEnter)
	return chatRun(t, m, cmd)
}

// (K2) Ctrl+A lists the team with each agent's state and unread, then
// @all; the selected row is marked; the composer's draft is untouched.
func TestChatPickListsTheTeamWithStateAndUnread(t *testing.T) {
	m := chatShell(t, 140, 40, &fakeWriter{}, t.TempDir())
	m = step(t, m, tailMsg{events: append(mrReport(60_000, "foureyes", "", "tagged v1"), mrReport(50_000, "foureyes", "", "tagged v2")...)})
	m = typeText(t, openChat(t, m, "coder"), "my draft")
	m = keys(t, m, kCtrlA)
	c := m.ui.compose
	if c.focus != chatPick || chatMode(c) != ModeChatPick {
		t.Fatalf("Ctrl+A: state %v", c.focus)
	}
	team := m.chatTeam()
	drawn := pickRowsDrawn(m)
	if len(drawn) < len(team)+1 {
		t.Fatalf("rows %q, want the team %q and @all", drawn, team)
	}
	for i, name := range team {
		row := drawn[i]
		if st := strings.TrimSpace(m.chatAgentStatus(name).text()); !strings.Contains(row, name+" "+GlyphNone+" ") || !strings.Contains(row, st) {
			t.Errorf("row %d %q: want %s and its state %q", i, row, name, st)
		}
		n := m.chatPickUnread(name)
		if got := strings.Contains(row, "unread"); got != (n > 0) || n > 0 && !strings.Contains(row, fmt.Sprintf("%d unread", n)) {
			t.Errorf("row %q: unread %d", row, n)
		}
	}
	if !strings.Contains(drawn[len(team)], "@all") {
		t.Errorf("the last row %q is not the broadcast", drawn[len(team)])
	}
	if !strings.HasPrefix(drawn[0], GlyphPrompt) {
		t.Errorf("the first row is not selected: %q", drawn[0])
	}
	if c.area.value() != "my draft" || c.recipient() != "coder" {
		t.Fatalf("draft %q to %q", c.area.value(), c.recipient())
	}
	if n := m.chatPickUnread("foureyes"); n != 2 || !strings.Contains(strings.Join(drawn, "\n"), "2 unread") {
		t.Fatalf("foureyes's two unread reports: %d, rows %q", n, drawn)
	}
}

// (K2) Typing filters, @ optional, Backspace erases; Enter switches to the
// selected agent, its thread read, Compose again.
func TestChatPickFiltersAndEnterSwitches(t *testing.T) {
	m := keys(t, agentPickShell(t, &fakeWriter{}), kCtrlA)
	m = typeText(t, m, "@fx")
	if rows := m.chatPickRows(m.ui.compose); len(rows) != 0 || !strings.Contains(strings.Join(paneText(m), "\n"), "no agent matches") {
		t.Fatalf("@fx: rows %q", rows)
	}
	m = typeText(t, keys(t, m, kBackspce), "oureyes")
	if rows := m.chatPickRows(m.ui.compose); !slices.Equal(rows, []string{"foureyes"}) {
		t.Fatalf("foureyes: rows %q", rows)
	}
	m = pickEnter(t, m)
	c := m.ui.compose
	if c.focus != chatCompose || c.recipient() != "foureyes" || c.chat == nil || c.chat.agent != "foureyes" || !c.chat.loaded {
		t.Fatalf("Enter: state %v recipient %q thread %+v", c.focus, c.recipient(), c.chat)
	}
}

// Down moves the selection, Enter takes it; a name no row matches is taken
// as typed (the recipient field took any name); @all is a broadcast.
func TestChatPickSelectsByArrowsAndTakesATypedName(t *testing.T) {
	m := keys(t, agentPickShell(t, &fakeWriter{}), kCtrlA, kDown)
	want := m.chatTeam()[1]
	if m = pickEnter(t, m); m.ui.compose.recipient() != want {
		t.Fatalf("Down Enter: %q, want %q", m.ui.compose.recipient(), want)
	}
	m = pickEnter(t, typeText(t, keys(t, m, kCtrlA), "nobody"))
	if c := m.ui.compose; c.recipient() != "nobody" || c.focus != chatCompose {
		t.Fatalf("a typed name: %q state %v", c.recipient(), c.focus)
	}
	m = pickEnter(t, typeText(t, keys(t, m, kCtrlA), "al"))
	if c := m.ui.compose; c.recipient() != "all" || c.chat != nil {
		t.Fatalf("@all: %q thread %+v", c.recipient(), c.chat)
	}
	m = pickEnter(t, typeText(t, keys(t, m, kCtrlA), "no such!"))
	if c := m.ui.compose; c.focus != chatPick || !strings.Contains(m.ui.flash, "no agent matches") {
		t.Fatalf("an invalid name: state %v flash %q", c.focus, m.ui.flash)
	}
}

// (K2) Esc keeps the conversation: the agent, the thread, the draft and
// its cursor.
func TestChatPickEscKeepsTheConversation(t *testing.T) {
	m := keys(t, typeText(t, agentPickShell(t, &fakeWriter{}), "hello"), kLeft)
	c := m.ui.compose
	ch, cur := c.chat, c.area.cur
	m = keys(t, typeText(t, keys(t, m, kCtrlA, kDown), "fo"), kEsc)
	if c := m.ui.compose; c.focus != chatCompose || c.recipient() != "coder" || c.chat != ch || c.area.value() != "hello" || c.area.cur != cur {
		t.Fatalf("Esc: state %v to %q draft %q cursor %d", c.focus, c.recipient(), c.area.value(), c.area.cur)
	}
}

// (15) Independent drafts per agent: a draft to master, Ctrl+A coder, a
// draft, back to master: master's draft and cursor; coder's kept.
func TestChatPickKeepsADraftPerAgent(t *testing.T) {
	m := openChat(t, chatShell(t, 140, 40, &fakeWriter{}, t.TempDir()), "master")
	m = keys(t, typeText(t, m, "to master"), kLeft, kLeft)
	cur := m.ui.compose.area.cur
	m = pickEnter(t, typeText(t, keys(t, m, kCtrlA), "coder"))
	if c := m.ui.compose; c.recipient() != "coder" || c.area.value() != "" {
		t.Fatalf("coder: %q draft %q", c.recipient(), c.area.value())
	}
	m = typeText(t, m, "to coder")
	m = pickEnter(t, typeText(t, keys(t, m, kCtrlA), "master"))
	c := m.ui.compose
	if c.recipient() != "master" || c.area.value() != "to master" || c.area.cur != cur {
		t.Fatalf("back to master: %q draft %q cursor %d, want %d", c.recipient(), c.area.value(), c.area.cur, cur)
	}
	if d := m.draftOf("coder"); d.body != "to coder" {
		t.Fatalf("coder's draft %q", d.body)
	}
}

// The other ways in: a click on the header's agent name (Q3), a chat
// opened with no recipient, and a text that is only @prefix seeds the
// filter (Tab did it before).
func TestChatPickOtherWaysIn(t *testing.T) {
	m := agentPickShell(t, &fakeWriter{})
	f, _ := m.composeRects()
	m, _ = clickCmd(t, m, f.X+14, f.Y+1)
	if c := m.ui.compose; c.focus != chatPick {
		t.Fatalf("the header's click: state %v", c.focus)
	}
	m = keys(t, m, kEsc)
	m = keys(t, typeText(t, m, "@fou"), kCtrlA)
	if c := m.ui.compose; c.focus != chatPick || c.agentQ != "fou" || c.area.value() != "" {
		t.Fatalf("@fou Ctrl+A: state %v filter %q text %q", c.focus, c.agentQ, c.area.value())
	}
	fresh := keys(t, chatShell(t, 140, 40, &fakeWriter{}, t.TempDir()), 'I')
	if c := fresh.ui.compose; c == nil || c.focus != chatPick {
		t.Fatalf("a chat with no recipient: %+v", c)
	}
}

// A paste while the selector is open goes in its filter, one line.
func TestChatPickPasteIsTheFilter(t *testing.T) {
	m := keys(t, typeText(t, agentPickShell(t, &fakeWriter{}), "draft"), kCtrlA)
	m = step(t, m, tea.PasteMsg{Content: "four\nignored"})
	if c := m.ui.compose; c.agentQ != "four" || c.area.value() != "draft" {
		t.Fatalf("filter %q text %q", c.agentQ, c.area.value())
	}
}

// (W2) The wheel over the selector scrolls its own list, the thread's
// scroll and the selection unchanged.
func TestChatPickWheelScrollsItsList(t *testing.T) {
	m := agentPickShell(t, &fakeWriter{})
	m = step(t, m, tea.WindowSizeMsg{Width: 140, Height: 16})
	m = keys(t, m, kCtrlA)
	c := m.ui.compose
	if len(m.chatPickRows(c)) <= m.chatPickVisible(c) {
		t.Fatalf("%d rows fit in %d: the wheel has nothing to scroll", len(m.chatPickRows(c)), m.chatPickVisible(c))
	}
	back := c.chat.back
	first := pickRowsDrawn(m)[0]
	_, tr, _, _ := m.chatZones(c)
	m = step(t, m, tea.MouseWheelMsg{X: tr.X + 2, Y: tr.Y + 2, Button: tea.MouseWheelDown})
	if c.agentTop == 0 || pickRowsDrawn(m)[0] == first || c.chat.back != back || c.agentRow != 0 {
		t.Fatalf("wheel: top %d, first row %q, thread back %d, row %d", c.agentTop, pickRowsDrawn(m)[0], c.chat.back, c.agentRow)
	}
}

// (20) A resize keeps the selector: its filter and its selection.
func TestChatPickResizeKeepsState(t *testing.T) {
	m := keys(t, agentPickShell(t, &fakeWriter{}), kCtrlA)
	m = keys(t, typeText(t, m, "@"), kDown) // the @ is optional: the filter stays empty
	c := m.ui.compose
	for _, sz := range [][2]int{{120, 35}, {220, 60}, {160, 45}, {190, 50}} {
		m = step(t, m, tea.WindowSizeMsg{Width: sz[0], Height: sz[1]})
		if m.ui.compose != c || c.focus != chatPick || c.agentQ != "" || c.agentRow != 1 {
			t.Fatalf("%dx%d: state %v filter %q row %d", sz[0], sz[1], c.focus, c.agentQ, c.agentRow)
		}
	}
}

// (K1) Tab cycles the chat's states and never switches agent: Compose →
// History → the pending card (Decision) → Compose; Shift+Tab backwards.
// Without a card, History ↔ Compose. On the Board, Tab is the next frame.
func TestChatTabCyclesTheStates(t *testing.T) {
	for _, on := range []bool{false, true} {
		setEnterSends(on)
		m := decisionChat(t, &fakeWriter{}, "draft")
		m.cfg.settings.EnterSends = on
		tab := func(m Model, k any) Model {
			var cmds []tea.Cmd
			return fire(t, burst(t, m, &cmds, k), cmds)
		}
		var got []chatFocus
		for range 4 {
			m = tab(m, kTab)
			got = append(got, m.ui.compose.focus)
		}
		if want := []chatFocus{chatHistory, chatDecision, chatCompose, chatHistory}; !slices.Equal(got, want) {
			t.Errorf("enter_sends %v: Tab %v, want %v", on, got, want)
		}
		m = tab(m, kBacktab) // History → Compose
		got = nil
		for range 3 {
			m = tab(m, kBacktab)
			got = append(got, m.ui.compose.focus)
		}
		if want := []chatFocus{chatDecision, chatHistory, chatCompose}; !slices.Equal(got, want) {
			t.Errorf("enter_sends %v: Shift+Tab %v, want %v", on, got, want)
		}
		if c := m.ui.compose; c.recipient() != "coder" || c.area.value() != "draft" {
			t.Errorf("enter_sends %v: Tab switched to %q, draft %q", on, c.recipient(), c.area.value())
		}
		setEnterSends(false)
	}
	m := agentPickShell(t, &fakeWriter{}) // no question: History ↔ Compose
	m = keys(t, m, kTab, kTab)
	if c := m.ui.compose; c.focus != chatCompose || c.recipient() != "coder" {
		t.Fatalf("no card: state %v to %q", c.focus, c.recipient())
	}
	board := shellWith(t, 140, 40, shellConfig{}, false)
	before := board.ui.focus
	if board = keys(t, board, kTab); board.ui.focus == before || board.ui.compose != nil {
		t.Fatalf("Tab on the Board: focus %v (was %v)", board.ui.focus, before)
	}
}

// (K1) In master's thread the pending card Tab reaches is the focused
// inbox card: a report opens inline as Review, an ask as Decision; any
// other card (a merge) is never opened by Tab: no page, no dialog.
func TestChatTabOpensMastersFocusedCard(t *testing.T) {
	want := map[string]chatFocus{"report": chatReview, "ask": chatDecision, "merge": -1}
	for _, c := range inboxCases() {
		w, ok := want[c.kind]
		if !ok {
			continue
		}
		t.Run(c.name, func(t *testing.T) {
			m := inboxShell(t, c)
			card, ok := inboxCardOf(&m, c.kind, "")
			if !ok {
				t.Fatalf("no single %s card: %+v", c.kind, m.inboxOpen())
			}
			m = inboxFocusOn(t, m, card.key)
			before := pageSig(m)
			var cmds []tea.Cmd
			m = fire(t, burst(t, m, &cmds, kBacktab), cmds) // Compose → the pending card
			got := m.ui.compose.focus
			switch {
			case w >= 0 && got != w:
				t.Errorf("Shift+Tab on %s: focus %v, want %v", card.key, got, w)
			case w < 0 && (got == chatReview || got == chatDecision):
				t.Errorf("Shift+Tab on %s opened a card inline: focus %v", card.key, got)
			}
			if pageSig(m) != before {
				t.Errorf("Shift+Tab on %s opened a page or dialog: %q, was %q", card.key, pageSig(m), before)
			}
			if r := m.ui.compose.recipient(); r != "master" {
				t.Errorf("Shift+Tab switched agent to %q", r)
			}
		})
	}
}

// (§9) A Tab inside a paste is text, never a focus move.
func TestChatPastedTabIsText(t *testing.T) {
	setEnterSends(true)
	t.Cleanup(func() { setEnterSends(false) })
	m := agentPickShell(t, &fakeWriter{})
	m.cfg.settings.EnterSends = true
	var cmds []tea.Cmd
	m = fire(t, burst(t, m, &cmds, 'x', kTab, 'y'), cmds)
	if c := m.ui.compose; c.area.value() != "x    y" || c.focus != chatCompose {
		t.Fatalf("text %q state %v", c.area.value(), c.focus)
	}
	m = step(t, m, tea.PasteMsg{Content: "a\tb"})
	if c := m.ui.compose; !strings.Contains(c.area.value(), "a") || c.focus != chatCompose {
		t.Fatalf("a bracketed paste: text %q state %v", c.area.value(), c.focus)
	}
}

// (19) Ctrl+A opens the selector whatever input.enter_sends and
// compose.context_key say, and the configured send still sends.
func TestChatPickWithKeyboardConfigurations(t *testing.T) {
	for _, on := range []bool{false, true} {
		for _, ctx := range []string{"ctrl+o", "ctrl+g", "ctrl+k"} {
			setEnterSends(on)
			setContextKey(ctx)
			fw := &fakeWriter{}
			m := agentPickShell(t, fw)
			m.cfg.settings.EnterSends = on
			if m = keys(t, m, kCtrlA); m.ui.compose.focus != chatPick {
				t.Fatalf("enter_sends %v %s: Ctrl+A state %v", on, ctx, m.ui.compose.focus)
			}
			m = typeText(t, keys(t, m, kEsc), "hi")
			m, cmd := pressCmd(t, m, kCtrlS)
			chatRun(t, m, cmd)
			if !slices.ContainsFunc(sentOf(fw), func(s string) bool { return strings.Contains(s, "hi") }) {
				t.Errorf("enter_sends %v %s: Ctrl+S sent %q", on, ctx, sentOf(fw))
			}
			setEnterSends(false)
			setContextKey("ctrl+o")
		}
	}
}

// C5's goldens (§8): the selector open at the four sizes, in Dark, Light
// and 16 colours; without colour the selection is still its glyph.
func TestChatPickGoldens(t *testing.T) {
	for _, size := range [][2]int{{120, 35}, {160, 45}, {190, 50}, {220, 60}} {
		t.Run(fmt.Sprintf("%dx%d", size[0], size[1]), func(t *testing.T) {
			m := agentPickShell(t, &fakeWriter{})
			m = step(t, m, tea.WindowSizeMsg{Width: size[0], Height: size[1]})
			m = keys(t, m, kCtrlA, kDown)
			for _, p := range []struct {
				name, theme string
				colors      int
			}{{"dark", "dark", 1 << 24}, {"light", "light", 1 << 24}, {"16", "dark", 256}} {
				pt, err := ResolveTheme(p.theme, "", "", false, p.colors)
				if err != nil {
					t.Fatal(err)
				}
				m.paint = newPainter(pt)
				base := fmt.Sprintf("chat-pick-%dx%d-%s", size[0], size[1], p.name)
				if p.name == "dark" {
					checkGolden(t, base+".txt", m.grid().plain()+"\n")
				}
				checkGolden(t, base+".ansi", m.View().Content+"\n")
			}
			none, _ := ResolveTheme("dark", "", "", true, 1<<24)
			m.paint = newPainter(none)
			v := regexp.MustCompile("\x1b\\[[0-9;]*m").ReplaceAllString(m.View().Content, "")
			if want := GlyphPrompt + " "; !strings.Contains(v, want+GlyphIdle) && !strings.Contains(v, want) {
				t.Errorf("no colour: the selection's %q is gone", want)
			}
		})
	}
}
