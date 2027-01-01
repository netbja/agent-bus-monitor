package main

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/netbja/agent-bus-monitor/bus"
)

// The chat's states (Compose, History), its reports, whole in the thread
// (busmon-chat-simple-design §3), Ctrl+R, and the send key on an empty input
// that acts on nothing.

var kCtrlR = tea.Key{Code: 'r', Mod: tea.ModCtrl}

const reviewBody = "**Board v3 B1** merged into dev"

// reviewShell is master's chat with one report from master to the person,
// which the person must read: its card is open, its message in the thread.
func reviewShell(t *testing.T) (Model, string) {
	t.Helper()
	id := msID(shellNow.Add(-40 * time.Second))
	m := inboxShell(t, inboxCase{name: "master's report", evs: []bus.Event{{Kind: "report", ID: id, Agent: "master", RKind: "note",
		Message: "B1 merged", Full: "B1 merged\n\n" + reviewBody + "\n\nsee #1230", Needs: bus.NeedsRead, To: "charlie"}}})
	if _, ok := inboxCardOf(&m, "report", ""); !ok {
		t.Fatalf("no report card: %+v", m.inboxOpen())
	}
	if inboxMsgKey(m.ui.compose.chat, inboxCard{key: "report:report:" + id}) == "" {
		t.Fatalf("the report is not in master's thread: %+v", m.ui.compose.chat.entries)
	}
	return m, id
}

// count is how many of the pane's rows hold s.
func count(lines []string, s string) int {
	n := 0
	for _, l := range lines {
		if strings.Contains(l, s) {
			n++
		}
	}
	return n
}

// (11) The send key on an empty input acts on nothing: no page, no button, a flash
// that names the key that goes to the card.
func TestChatSendOnEmptyDoesNothing(t *testing.T) {
	for _, name := range []string{"a report --needs", "an open ask"} {
		t.Run(name, func(t *testing.T) {
			m := inboxShell(t, inboxCaseNamed(t, name))
			c := m.ui.compose
			m = tap(t, m, kCtrlS)
			if m.ui.compose != c || m.rd.open() || c.focus != chatCompose || chatCardText(m) == nil {
				t.Fatalf("send on an empty input acted: compose %v reader %v state %v", m.ui.compose == c, m.rd.open(), c.focus)
			}
			if !strings.Contains(m.ui.flash, GlyphDownArrow+" goes to what waits for you") {
				t.Errorf("flash %q does not name the key", m.ui.flash)
			}
		})
	}
}

// pickReport selects report id among the messages, as Tab and the arrows do.
func pickReport(t *testing.T, m Model, id string) Model {
	t.Helper()
	m = keys(t, m, kTab)
	c := m.ui.compose
	for range 60 {
		if c.chat.sel == reportRowKey(c.chat, id) {
			return m
		}
		m = keys(t, m, kUp)
	}
	t.Fatalf("the report is never selected: %q", c.chat.sel)
	return m
}

// (2, 12) The report selected among the messages: the same window, its body once, its
// keys in the footer, not read, though its card waits.
func TestChatSelectedReportHasItsKeys(t *testing.T) {
	m, id := reviewShell(t)
	c := m.ui.compose
	m = pickReport(t, m, id)
	if m.ui.compose != c || c.focus != chatHistory || m.rd.open() || m.feed.unread.read[id] {
		t.Fatalf("same window %v, state %v, reader %v, read %v", m.ui.compose == c, c.focus, m.rd.open(), m.feed.unread.read[id])
	}
	pane := paneText(m)
	if count(pane, "Board v3 B1") != 1 {
		t.Fatalf("the report, its body once:\n%s", strings.Join(pane, "\n"))
	}
	for _, k := range []string{"Enter open", "y copy", "R reply"} {
		if count(pane, k) == 0 {
			t.Errorf("the footer has no %q:\n%s", k, strings.Join(pane, "\n"))
		}
	}
}

// (3, 4) Esc closes one level at a time: the selected report, the card, the chat.
func TestChatReviewEscLadder(t *testing.T) {
	m, id := reviewShell(t)
	c := m.ui.compose
	m = keys(t, pickReport(t, m, id), kEsc)
	if m.ui.compose != c || c.focus != chatCompose || c.chat.sel != "" || c.chat.back != 0 {
		t.Fatalf("Esc on the report: same window %v state %v sel %q back %d", m.ui.compose == c, c.focus, c.chat.sel, c.chat.back)
	}
	m = keys(t, m, kEsc, kEsc)
	if m.ui.compose != nil {
		t.Fatalf("Esc in Compose, then on the folded card, did not close the chat")
	}
}

// (5, 6, 7, 13) A draft, the report selected, Enter: the report's page, which reads it;
// Esc: the same window, the report selected, its draft and cursor as they were.
func TestChatReviewFullPageThenEsc(t *testing.T) {
	m, id := reviewShell(t)
	m = typeText(t, m, "half a thought")
	m = keys(t, m, kLeft, kLeft)
	c := m.ui.compose
	tail := cursorTail(c)
	m = pickReport(t, m, id)
	if m.feed.unread.read[id] {
		t.Fatalf("selecting the report read it")
	}
	m = keys(t, m, kEnter)
	if m.ui.compose != nil || !m.rd.open() || m.rd.top().ev.ID != id || !m.feed.unread.read[id] {
		t.Fatalf("Enter: compose %v, page %+v", m.ui.compose != nil, m.rd.top())
	}
	m = keys(t, m, kEsc)
	if m.ui.compose != c || c.focus != chatHistory || c.chat.sel != "e:report:"+id {
		t.Fatalf("Esc on the page: same window %v, state %v", m.ui.compose == c, m.ui.compose)
	}
	if c.area.value() != "half a thought" || cursorTail(c) != tail {
		t.Errorf("draft %q cursor %d, want %q %d", c.area.value(), cursorTail(c), "half a thought", tail)
	}
}

// (13) m on a selected report marks it read; on any other message it is a
// letter, typed.
func TestChatReviewMarkRead(t *testing.T) {
	m, id := reviewShell(t)
	m = keys(t, pickReport(t, m, id), 'm')
	if !m.feed.unread.read[id] {
		t.Fatalf("m did not mark the report read")
	}
	if c := m.ui.compose; c.focus != chatHistory || c.area.value() != "" {
		t.Errorf("m: state %v, text %q", c.focus, c.area.value())
	}
	m = clickRow(t, m, firstKey(t, m.ui.compose.chat, "e:cmd:"), 0)
	if c := keys(t, m, 'm').ui.compose; c.focus != chatCompose || c.area.value() != "m" {
		t.Errorf("m on a plain message: state %v, text %q", c.focus, c.area.value())
	}
}

// R, y and m are typed in Compose.
func TestChatReviewLettersTypeInCompose(t *testing.T) {
	m, id := reviewShell(t)
	m = keys(t, m, 'R', 'y', 'm')
	c := m.ui.compose
	if c.area.value() != "Rym" || c.focus != chatCompose || m.rd.open() || m.feed.unread.read[id] {
		t.Fatalf("Compose: text %q state %v reader %v read %v", c.area.value(), c.focus, m.rd.open(), m.feed.unread.read[id])
	}
}

// R on a selected report: the reply prefilled into an empty composer; a draft is kept,
// never replaced.
func TestChatReviewReply(t *testing.T) {
	m, id := reviewShell(t)
	m = keys(t, pickReport(t, m, id), 'R')
	c := m.ui.compose
	if c.focus != chatCompose || !strings.HasPrefix(c.area.value(), "re: ") {
		t.Fatalf("R on an empty composer: state %v text %q", c.focus, c.area.value())
	}
	m, id = reviewShell(t)
	m = typeText(t, m, "mine")
	m = keys(t, pickReport(t, m, id), 'R')
	c = m.ui.compose
	if c.area.value() != "mine" || m.ui.flash == "" {
		t.Fatalf("R with a draft: text %q flash %q", c.area.value(), m.ui.flash)
	}
}

// A printable key the messages do not bind returns to Compose and is typed.
func TestChatReviewUnboundKeyIsTyped(t *testing.T) {
	m, id := reviewShell(t)
	m = keys(t, pickReport(t, m, id), 'x')
	if c := m.ui.compose; c.focus != chatCompose || c.area.value() != "x" {
		t.Fatalf("x on a report: state %v text %q", c.focus, c.area.value())
	}
}

// (8) A message arriving while a long report is unfolded and scrolled: the rows
// shown stay, the arrival is counted.
func TestChatReviewArrivalKeepsTheRows(t *testing.T) {
	m, id := tallReportShell(t)
	m = step(t, m, tea.WindowSizeMsg{Width: 120, Height: 35})
	m = keys(t, pickReport(t, m, id), kEnter) // taller than the thread
	m = step(t, m, tea.MouseWheelMsg{X: m.chatPane().X + 4, Y: m.chatPane().Y + 8, Button: tea.MouseWheelDown})
	m = step(t, m, tea.MouseWheelMsg{X: m.chatPane().X + 4, Y: m.chatPane().Y + 8, Button: tea.MouseWheelUp})
	c := m.ui.compose
	if c.chat.back == 0 {
		t.Fatalf("the report is not scrolled: the fixture no longer exceeds the thread")
	}
	f, _ := m.composeRects()
	_, tr, _, _ := m.chatZones(c)
	thread := func(m Model) []string { // the thread's rows alone, without the scrollbar (the thread grew)
		var out []string
		for _, r := range paneText(m)[tr.Y-f.Y : tr.Y-f.Y+tr.H] {
			rs := []rune(r)
			out = append(out, string(rs[:min(len(rs), tr.X-f.X+tr.W)]))
		}
		return out
	}
	before, fresh := slices.Clone(thread(m)), c.chat.fresh
	m = step(t, m, tailMsg{events: []bus.Event{cmdAt(msID(shellNow), bus.CmdReply, "master", "charlie", "", "one more thing")}})
	if got := thread(m); !slices.Equal(got, before) || c.chat.fresh != fresh+1 || c.focus != chatHistory {
		t.Fatalf("an arrival moved the reader: fresh %d (was %d) state %v\nbefore:\n%s\nafter:\n%s", c.chat.fresh, fresh, c.focus, strings.Join(before, "\n"), strings.Join(got, "\n"))
	}
}

// (20) A resize keeps the report selected and unfolded.
func TestChatReviewResizeKeepsState(t *testing.T) {
	m, id := tallReportShell(t)
	m = keys(t, pickReport(t, m, id), kEnter)
	c, key := m.ui.compose, "e:report:"+id
	for _, sz := range [][2]int{{120, 35}, {220, 60}, {160, 45}} {
		m = step(t, m, tea.WindowSizeMsg{Width: sz[0], Height: sz[1]})
		if m.ui.compose != c || c.focus != chatHistory || c.chat.sel != key || !c.chat.whole[key] {
			t.Fatalf("%dx%d: state %v sel %q unfolded %v", sz[0], sz[1], c.focus, c.chat.sel, c.chat.whole[key])
		}
	}
}

// tallReportShell is reviewShell with a report of 41 paragraphs.
func tallReportShell(t *testing.T) (Model, string) {
	t.Helper()
	var body []string
	for i := range 40 {
		body = append(body, fmt.Sprintf("line %d of the recap", i+1))
	}
	id := msID(shellNow.Add(-40 * time.Second))
	return inboxShell(t, inboxCase{name: "a tall report", evs: []bus.Event{{Kind: "report", ID: id, Agent: "master", RKind: "note",
		Message: "B1 merged", Full: "B1 merged\n\n" + strings.Join(body, "\n\n") + "\n\nsee #1230", Needs: bus.NeedsRead, To: "charlie"}}}), id
}

// clickRow clicks row off of the message key names (0 its first).
func clickRow(t *testing.T, m Model, key string, off int) Model {
	t.Helper()
	c := m.ui.compose
	_, tr, _, _ := m.chatZones(c)
	top := max(0, len(c.chat.keys)-c.chat.back-tr.H)
	at := slices.Index(c.chat.keys, key)
	if at < top || at-top+off >= tr.H {
		t.Fatalf("%s's row is not shown", key)
	}
	return step(t, m, tea.MouseClickMsg{X: tr.X + 4, Y: tr.Y + at - top + off, Button: tea.MouseLeft})
}

// History: a click on a message selects it; Enter on a report opens its page;
// Esc there comes back to it, then to Compose; a letter is typed.
func TestChatHistoryClickEnterEsc(t *testing.T) {
	m, id := reviewShell(t)
	c := m.ui.compose
	msg := firstKey(t, c.chat, "e:cmd:")
	m = clickRow(t, m, msg, 0)
	if c.focus != chatHistory || c.chat.sel != msg {
		t.Fatalf("click on a message: state %v sel %q", c.focus, c.chat.sel)
	}
	for c.chat.sel != "e:report:"+id {
		before := c.chat.sel
		m = keys(t, m, kDown)
		if c.chat.sel == before {
			t.Fatalf("Down never reached the report: %q", before)
		}
	}
	m = keys(t, m, kEnter)
	if m.ui.compose != nil || m.rd.top() == nil || m.rd.top().ev.ID != id {
		t.Fatalf("Enter in History on a report: page %+v", m.rd.top())
	}
	m = keys(t, m, kEsc)
	if m.ui.compose != c || c.focus != chatHistory || c.chat.sel != "e:report:"+id {
		t.Fatalf("Esc on its page: state %v sel %q", c.focus, c.chat.sel)
	}
	m = keys(t, m, 'x')
	if c.focus != chatCompose || c.area.value() != "x" {
		t.Fatalf("x in History: state %v text %q", c.focus, c.area.value())
	}
	m = clickRow(t, m, msg, 0)
	m = keys(t, m, kEsc)
	if m.ui.compose != c || c.focus != chatCompose {
		t.Fatalf("Esc in History: state %v", c.focus)
	}
}

// Up and Down in History move the selection from message to message.
func TestChatHistorySelects(t *testing.T) {
	m, _ := reviewShell(t)
	c := m.ui.compose
	msg := firstKey(t, c.chat, "e:cmd:")
	m = clickRow(t, m, msg, 0)
	m = keys(t, m, kDown)
	if c.chat.sel == msg || c.chat.sel == "" {
		t.Fatalf("Down: sel %q", c.chat.sel)
	}
	m = keys(t, m, kUp)
	if c.chat.sel != msg {
		t.Fatalf("Up: sel %q, want %q", c.chat.sel, msg)
	}
}

// A click on a short report selects it, and reads nothing.
func TestChatClickOnAReport(t *testing.T) {
	m, id := reviewShell(t)
	c := m.ui.compose
	m = clickRow(t, m, "e:report:"+id, 1)
	if c.focus != chatHistory || c.chat.sel != "e:report:"+id || m.feed.unread.read[id] {
		t.Fatalf("click on the report: state %v sel %q read %v", c.focus, c.chat.sel, m.feed.unread.read[id])
	}
	m = keys(t, m, kEsc)
	if c.focus != chatCompose {
		t.Fatalf("Esc: state %v, want Compose", c.focus)
	}
}

// firstKey is the thread's first row key with prefix p.
func firstKey(t *testing.T, ch *chatView, p string) string {
	t.Helper()
	for _, k := range ch.keys {
		if strings.HasPrefix(k, p) {
			return k
		}
	}
	t.Fatalf("no row key %s*: %q", p, ch.keys)
	return ""
}

// The goldens of a report in the thread, then selected, at the four sizes, in
// Dark, Light and 16 colours; without colour, the bar and the words say it.
func TestChatReviewGoldens(t *testing.T) {
	for _, size := range [][2]int{{120, 35}, {160, 45}, {190, 50}, {220, 60}} {
		t.Run(fmt.Sprintf("%dx%d", size[0], size[1]), func(t *testing.T) {
			m, id := reviewShell(t)
			m = step(t, m, tea.WindowSizeMsg{Width: size[0], Height: size[1]})
			for _, st := range []struct {
				name string
				pick bool
			}{{"folded", false}, {"review", true}} {
				if st.pick {
					m = pickReport(t, m, id)
				}
				for _, p := range []struct {
					name, theme string
					colors      int
				}{{"dark", "dark", 1 << 24}, {"light", "light", 1 << 24}, {"16", "dark", 256}} {
					pt, err := ResolveTheme(p.theme, "", "", false, p.colors)
					if err != nil {
						t.Fatal(err)
					}
					m.paint = newPainter(pt)
					base := fmt.Sprintf("chat-report-%s-%dx%d-%s", st.name, size[0], size[1], p.name)
					if p.name == "dark" {
						checkGolden(t, base+".txt", m.grid().plain()+"\n")
					}
					checkGolden(t, base+".ansi", m.View().Content+"\n")
				}
				none, _ := ResolveTheme("dark", "", "", true, 1<<24)
				m.paint = newPainter(none)
				v := regexp.MustCompile("\x1b\\[[0-9;]*m").ReplaceAllString(m.View().Content, "")
				if picked := strings.Contains(v, GlyphChatBarOn+"  B1 merged") && strings.Contains(v, "sender not verified"); picked != (st.name == "review") {
					t.Errorf("%s, no colour: selected %v:\n%s", st.name, picked, v)
				}
			}
		})
	}
}

// A report taller than the thread: selected, unfolded and folded again, its
// first line stays in view.
func TestChatReviewKeepsTheHeadInView(t *testing.T) {
	m, id := tallReportShell(t)
	m = step(t, m, tea.WindowSizeMsg{Width: 120, Height: 35})
	for i, act := range []func() Model{func() Model { return pickReport(t, m, id) }, func() Model { return keys(t, m, kEnter) }} {
		m = act()
		if count(strings.Split(threadRows(m), "\n"), "B1 merged") != 1 {
			t.Fatalf("after key %d the report's first line is out of view:\n%s", i, screen(m))
		}
	}
	x, y := textCell(t, m, "B1 merged")
	m = clickAt(t, m, x, y)
	if rows := strings.Split(threadRows(m), "\n"); count(rows, "B1 merged") != 1 || count(rows, "more lines") != 1 {
		t.Fatalf("folded again:\n%s", screen(m))
	}
}

// (19) Ctrl+R goes to the report's card whichever key sends and whatever key attaches context.
func TestChatCtrlRUnderEverySendSetting(t *testing.T) {
	for _, on := range []bool{false, true} {
		for _, ctx := range []string{"ctrl+o", "ctrl+g", "ctrl+k"} {
			m, id := reviewShell(t)
			m.cfg.settings.EnterSends = on
			setEnterSends(on)
			setContextKey(ctx)
			t.Cleanup(func() { setEnterSends(false); setContextKey("ctrl+o") })
			m = keys(t, m, kCtrlR)
			if c := m.ui.compose; c.focus != chatDecision || shownItem(m) != "report:report:"+id {
				t.Errorf("enter_sends %v, context %s: Ctrl+R state %v", on, ctx, c.focus)
			}
		}
	}
}

// Opening the chat is Compose: closed from History by a click outside it, the
// chat comes back with nothing selected.
func TestChatReopenIsCompose(t *testing.T) {
	m, id := reviewShell(t)
	m = pickReport(t, m, id)
	m = step(t, m, tea.MouseClickMsg{X: 1, Y: m.chatPane().Y + 3, Button: tea.MouseLeft})
	if m.ui.compose != nil {
		t.Fatalf("a click outside the chat did not close it")
	}
	m = openChat(t, m, "master")
	if c := m.ui.compose; c.focus != chatCompose || c.chat.sel != "" || m.mode() != ModeCompose {
		t.Fatalf("reopened: state %v sel %q", c.focus, c.chat.sel)
	}
}

// The same through a suspended chat dropped (Enter, then another tab): the
// chat opens again in Compose, nothing selected.
func TestChatDroppedFromReviewReopensInCompose(t *testing.T) {
	m, id := reviewShell(t)
	m = keys(t, pickReport(t, m, id), kEnter)
	if m.ui.chatAway == nil {
		t.Fatalf("Enter did not suspend the chat")
	}
	m.focusTab(PanelActivity) // another tab: the suspended chat is dropped (chat-v3-plan §2.1)
	if m.ui.chatAway != nil {
		t.Fatalf("the tab change kept the chat suspended")
	}
	m = openChat(t, keys(t, m, kEsc), "master")
	if c := m.ui.compose; c.focus != chatCompose || c.chat.sel != "" {
		t.Fatalf("reopened: state %v sel %q", c.focus, c.chat.sel)
	}
}
