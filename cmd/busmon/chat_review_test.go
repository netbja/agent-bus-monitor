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

// chat-v3-plan §2.2, §2.3 and §8, step C3: the chat's states (Compose,
// History, Review), reports as inline cards, Ctrl+R, and the send key on an
// empty input that no longer acts.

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

// (11) The send key on an empty input acts on nothing: no page, no options,
// a flash that names Ctrl+R.
func TestChatSendOnEmptyDoesNothing(t *testing.T) {
	for _, name := range []string{"a report --needs", "an open ask"} {
		t.Run(name, func(t *testing.T) {
			m := inboxShell(t, inboxCaseNamed(t, name))
			c, decide := m.ui.compose, m.ui.compose.chat.decide
			m = keys(t, m, kCtrlS)
			if m.ui.compose != c || m.rd.open() || m.ui.compose.chat.decide != decide || m.ui.compose.focus != chatCompose {
				t.Fatalf("send on an empty input acted: compose %v reader %v decide %q state %v", m.ui.compose == c, m.rd.open(), m.ui.compose.chat.decide, m.ui.compose.focus)
			}
			if !strings.Contains(m.ui.flash, "Ctrl+R") {
				t.Errorf("flash %q does not name Ctrl+R", m.ui.flash)
			}
		})
	}
}

// (2, 12) Ctrl+R on the pending report: the same window, Review, the card
// unfolded in the thread with its body once, its keys in the footer.
func TestChatCtrlRReviewsTheReportInline(t *testing.T) {
	m, id := reviewShell(t)
	c := m.ui.compose
	if n := count(paneText(m), "Board v3 B1"); n != 0 {
		t.Fatalf("a folded report shows its body (%d rows)", n)
	}
	if count(paneText(m), "REPORT") != 1 {
		t.Fatalf("no folded report card:\n%s", strings.Join(paneText(m), "\n"))
	}
	m = keys(t, m, kCtrlR)
	if m.ui.compose != c || c.focus != chatReview || !c.chat.open[id] || m.rd.open() {
		t.Fatalf("Ctrl+R: same window %v, state %v, open %v, reader %v", m.ui.compose == c, c.focus, c.chat.open, m.rd.open())
	}
	pane := paneText(m)
	if count(pane, "Board v3 B1") != 1 || count(pane, GlyphDown+" REPORT") != 1 {
		t.Fatalf("the unfolded report, its body once:\n%s", strings.Join(pane, "\n"))
	}
	for _, s := range []string{"1 source", "Technical details", "R reply", "V full page"} {
		if count(pane, s) == 0 {
			t.Errorf("Review shows no %q:\n%s", s, strings.Join(pane, "\n"))
		}
	}
}

// (3, 4) Esc closes one level at a time: the technical details, then the
// report, back to Compose with the scroll it had.
func TestChatReviewEscLadder(t *testing.T) {
	m, id := reviewShell(t)
	c := m.ui.compose
	back := c.chat.back
	m = keys(t, m, kCtrlR, 't')
	if !c.chat.details[id] || count(paneText(m), "Message ID") != 1 {
		t.Fatalf("t did not unfold the details:\n%s", strings.Join(paneText(m), "\n"))
	}
	m = keys(t, m, kEsc)
	if c.chat.details[id] || c.focus != chatReview || !c.chat.open[id] {
		t.Fatalf("Esc on the details: details %v state %v open %v", c.chat.details[id], c.focus, c.chat.open[id])
	}
	m = keys(t, m, kEsc)
	if m.ui.compose != c || c.focus != chatCompose || c.chat.open[id] || c.chat.back != back {
		t.Fatalf("Esc on the report: same window %v state %v open %v back %d (was %d)", m.ui.compose == c, c.focus, c.chat.open[id], c.chat.back, back)
	}
	m = keys(t, m, kEsc)
	if m.ui.compose != nil {
		t.Fatalf("Esc in Compose did not close the chat")
	}
}

// (5, 6, 7, 13) A draft, Ctrl+R, V: the report's page; Esc: the same window
// in Review, its draft and cursor as they were. V marks the report read,
// Ctrl+R alone never does.
func TestChatReviewFullPageThenEsc(t *testing.T) {
	m, id := reviewShell(t)
	m = typeText(t, m, "half a thought")
	m = keys(t, m, kLeft, kLeft)
	c := m.ui.compose
	tail := cursorTail(c)
	m = keys(t, m, kCtrlR)
	if m.feed.unread.read[id] || len(m.sig.seenPending) > 0 {
		t.Fatalf("unfolding marked the report read")
	}
	m = keys(t, m, 'V')
	if m.ui.compose != nil || !m.rd.open() || m.rd.top().ev.ID != id {
		t.Fatalf("V: compose %v, page %+v", m.ui.compose != nil, m.rd.top())
	}
	if !m.feed.unread.read[id] {
		t.Errorf("V did not mark the report read, as its page does")
	}
	m = keys(t, m, kEsc)
	if m.ui.compose != c || c.focus != chatReview || !c.chat.open[id] {
		t.Fatalf("Esc on the page: same window %v, state %v", m.ui.compose == c, m.ui.compose)
	}
	if c.area.value() != "half a thought" || cursorTail(c) != tail {
		t.Errorf("draft %q cursor %d, want %q %d", c.area.value(), cursorTail(c), "half a thought", tail)
	}
}

// (13) m in Review marks the report read; unfolding and folding never do.
func TestChatReviewMarkRead(t *testing.T) {
	m, id := reviewShell(t)
	m = keys(t, m, kCtrlR, kEsc, kCtrlR)
	if m.feed.unread.read[id] {
		t.Fatalf("unfold and fold marked the report read")
	}
	m = keys(t, m, 'm')
	if !m.feed.unread.read[id] {
		t.Fatalf("m did not mark the report read")
	}
	if c := m.ui.compose; c.focus != chatReview || c.area.value() != "" {
		t.Errorf("m: state %v, text %q", c.focus, c.area.value())
	}
}

// R, V and m are typed in Compose; t and s too.
func TestChatReviewLettersTypeInCompose(t *testing.T) {
	m, id := reviewShell(t)
	m = keys(t, m, 'R', 'V', 'm', 't', 's')
	c := m.ui.compose
	if c.area.value() != "RVmts" || c.focus != chatCompose || m.rd.open() || c.chat.open[id] || m.feed.unread.read[id] {
		t.Fatalf("Compose: text %q state %v reader %v open %v read %v", c.area.value(), c.focus, m.rd.open(), c.chat.open[id], m.feed.unread.read[id])
	}
}

// R in Review: the reply prefilled into an empty composer; a draft is kept,
// never replaced.
func TestChatReviewReply(t *testing.T) {
	m, _ := reviewShell(t)
	m = keys(t, m, kCtrlR, 'R')
	c := m.ui.compose
	if c.focus != chatCompose || !strings.HasPrefix(c.area.value(), "re: ") {
		t.Fatalf("R on an empty composer: state %v text %q", c.focus, c.area.value())
	}
	m, _ = reviewShell(t)
	m = typeText(t, m, "mine")
	m = keys(t, m, kCtrlR, 'R')
	c = m.ui.compose
	if c.area.value() != "mine" || m.ui.flash == "" {
		t.Fatalf("R with a draft: text %q flash %q", c.area.value(), m.ui.flash)
	}
}

// A printable key Review does not bind returns to Compose and is typed.
func TestChatReviewUnboundKeyIsTyped(t *testing.T) {
	m, _ := reviewShell(t)
	m = keys(t, m, kCtrlR, 'x')
	if c := m.ui.compose; c.focus != chatCompose || c.area.value() != "x" {
		t.Fatalf("x in Review: state %v text %q", c.focus, c.area.value())
	}
}

// (8) A message arriving while the report is unfolded and scrolled: the rows
// shown stay, the arrival is counted.
func TestChatReviewArrivalKeepsTheRows(t *testing.T) {
	m, _ := reviewShell(t)
	m = step(t, m, tea.WindowSizeMsg{Width: 120, Height: 35})
	m = keys(t, m, kCtrlR, 's', 't') // taller than the thread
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
	if got := thread(m); !slices.Equal(got, before) || c.chat.fresh != fresh+1 || c.focus != chatReview {
		t.Fatalf("an arrival moved the reader: fresh %d (was %d) state %v\nbefore:\n%s\nafter:\n%s", c.chat.fresh, fresh, c.focus, strings.Join(before, "\n"), strings.Join(got, "\n"))
	}
}

// (20) A resize in Review keeps the state, the report unfolded and the
// details as they were.
func TestChatReviewResizeKeepsState(t *testing.T) {
	m, id := reviewShell(t)
	m = keys(t, m, kCtrlR, 't')
	c := m.ui.compose
	for _, sz := range [][2]int{{120, 35}, {220, 60}, {160, 45}} {
		m = step(t, m, tea.WindowSizeMsg{Width: sz[0], Height: sz[1]})
		if m.ui.compose != c || c.focus != chatReview || !c.chat.open[id] || !c.chat.details[id] {
			t.Fatalf("%dx%d: state %v open %v details %v", sz[0], sz[1], c.focus, c.chat.open[id], c.chat.details[id])
		}
	}
}

// (14) Ctrl+T walks the open cards, Ctrl+R reviews the focused one, Esc
// returns, Ctrl+T walks on.
func TestChatCtrlTThenCtrlR(t *testing.T) {
	m, id := reviewShell(t)
	m = step(t, m, tailMsg{events: []bus.Event{{Kind: "report", ID: msID(shellNow.Add(-30 * time.Second)), Agent: "docs", RKind: "note",
		Message: "Which order for the notes?", Needs: bus.NeedsAnswer, To: "charlie"}}})
	m = step(t, m, pollMsg{snap: m.snap, at: shellNow})
	m = inboxFocusOn(t, m, "report:report:"+id)
	m = keys(t, m, kCtrlR)
	if c := m.ui.compose; c.focus != chatReview || !c.chat.open[id] {
		t.Fatalf("Ctrl+R on the focused card: state %v open %v", c.focus, c.chat.open)
	}
	m = keys(t, m, kEsc, kCtrlT)
	if f := inboxFocus(m.ui.compose.chat, m.inboxOpen()); f == "report:report:"+id {
		t.Fatalf("Ctrl+T after Esc did not move on: %q", f)
	}
}

// The pending line names Ctrl+R, whichever key sends.
func TestChatPendingLineNamesCtrlR(t *testing.T) {
	for _, on := range []bool{false, true} {
		m, _ := reviewShell(t)
		m.cfg.settings.EnterSends = on
		setEnterSends(on)
		t.Cleanup(func() { setEnterSends(false) })
		l := m.inboxPending(m.ui.compose.chat, 140).text()
		if !strings.Contains(l, "Ctrl+R review") {
			t.Errorf("enter_sends %v: pending line %q", on, l)
		}
	}
}

// clickRow clicks row off of the message key names (a report's head is its
// box's second row, 1).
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

// History: a click on a message selects it; Enter on a report reviews it;
// Esc goes back where it came from, then to Compose; a letter is typed.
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
	if c.focus != chatReview || !c.chat.open[id] {
		t.Fatalf("Enter in History on a report: state %v open %v", c.focus, c.chat.open[id])
	}
	m = keys(t, m, kEsc)
	if c.focus != chatHistory || c.chat.open[id] {
		t.Fatalf("Esc in Review from History: state %v open %v", c.focus, c.chat.open[id])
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

// A click on a report's head reviews it: Review, from Compose.
func TestChatClickOnAReportHead(t *testing.T) {
	m, id := reviewShell(t)
	c := m.ui.compose
	m = clickRow(t, m, "e:report:"+id, 1)
	if c.focus != chatReview || !c.chat.open[id] {
		t.Fatalf("click on the report's head: state %v open %v", c.focus, c.chat.open[id])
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

// An ask's card: Ctrl+R gives it the keyboard (Decision, C4).
func TestChatCtrlRUnfoldsTheQuestion(t *testing.T) {
	m := inboxShell(t, inboxCaseNamed(t, "an open ask"))
	m = keys(t, m, kCtrlR)
	if c := m.ui.compose; c.chat.decide == "" || c.focus != chatDecision {
		t.Fatalf("Ctrl+R on an ask card: Decision not entered (%v)", c.focus)
	}
}

// formToggle opens or folds ask's answers' block as the person does: a
// click selects it (History), Enter toggles it, Esc back to Compose.
func formToggle(t *testing.T, m Model, ask string) Model {
	t.Helper()
	m = clickRow(t, m, chatFormKey+ask, 0)
	if c := m.ui.compose; c.focus != chatHistory || c.chat.sel != chatFormKey+ask {
		t.Fatalf("the click did not select %s's block: state %v sel %q", ask, c.focus, c.chat.sel)
	}
	return keys(t, m, kEnter, kEsc)
}

// C3's goldens (chat-v3-plan §8): a report folded, then under Review with
// its sources and technical details open, at the four sizes, in Dark, Light
// and 16 colours; without colour, the kind is still in the words.
func TestChatReviewGoldens(t *testing.T) {
	for _, size := range [][2]int{{120, 35}, {160, 45}, {190, 50}, {220, 60}} {
		t.Run(fmt.Sprintf("%dx%d", size[0], size[1]), func(t *testing.T) {
			m, _ := reviewShell(t)
			m = step(t, m, tea.WindowSizeMsg{Width: size[0], Height: size[1]})
			for _, st := range []struct {
				name string
				keys []any
			}{{"folded", nil}, {"review", []any{kCtrlR, 's', 't'}}} {
				m = keys(t, m, st.keys...)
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
				if want := GlyphCardFocus + " REPORT · "; st.name == "review" {
					want = GlyphDown + " REPORT · master"
					if !strings.Contains(v, want) || !strings.Contains(v, GlyphDown+" Technical details") {
						t.Errorf("%s, no colour: %q or the details' fold are gone:\n%s", st.name, want, v)
					}
				} else if !strings.Contains(v, want) {
					t.Errorf("%s, no colour: %q is gone:\n%s", st.name, want, v)
				}
			}
		})
	}
}

// A report taller than the thread: Review shows its head, and what unfolds
// under it (sources, details) never pushes the head out of view.
func TestChatReviewKeepsTheHeadInView(t *testing.T) {
	var body []string
	for i := range 40 {
		body = append(body, fmt.Sprintf("line %d of the recap", i+1))
	}
	id := msID(shellNow.Add(-40 * time.Second))
	m := inboxShell(t, inboxCase{name: "a tall report", evs: []bus.Event{{Kind: "report", ID: id, Agent: "master", RKind: "note",
		Message: "B1 merged", Full: "B1 merged\n\n" + strings.Join(body, "\n\n") + "\n\nsee #1230", Needs: bus.NeedsRead, To: "charlie"}}})
	m = step(t, m, tea.WindowSizeMsg{Width: 120, Height: 35})
	for _, k := range []any{kCtrlR, 's', 't'} {
		m = keys(t, m, k)
		if count(paneText(m), GlyphDown+" REPORT · master") != 1 {
			t.Fatalf("after %v the report's head is out of view:\n%s", k, strings.Join(paneText(m), "\n"))
		}
	}
}

// (19) Ctrl+R reviews whichever key sends and whatever key attaches context.
func TestChatCtrlRUnderEverySendSetting(t *testing.T) {
	for _, on := range []bool{false, true} {
		for _, ctx := range []string{"ctrl+o", "ctrl+g", "ctrl+k"} {
			m, id := reviewShell(t)
			m.cfg.settings.EnterSends = on
			setEnterSends(on)
			setContextKey(ctx)
			t.Cleanup(func() { setEnterSends(false); setContextKey("ctrl+o") })
			m = keys(t, m, kCtrlR)
			if c := m.ui.compose; c.focus != chatReview || !c.chat.open[id] {
				t.Errorf("enter_sends %v, context %s: Ctrl+R state %v", on, ctx, c.focus)
			}
		}
	}
}

// Opening the chat is Compose: closed from Review or History by a click
// outside it, the chat comes back with the report folded, nothing selected.
func TestChatReopenIsCompose(t *testing.T) {
	m, id := reviewShell(t)
	m = keys(t, m, kCtrlR)
	m = step(t, m, tea.MouseClickMsg{X: 1, Y: m.chatPane().Y + 3, Button: tea.MouseLeft})
	if m.ui.compose != nil {
		t.Fatalf("a click outside the chat did not close it")
	}
	m = openChat(t, m, "master")
	if c := m.ui.compose; c.focus != chatCompose || c.chat.open[id] || c.chat.sel != "" || m.mode() != ModeCompose {
		t.Fatalf("reopened: state %v open %v sel %q", c.focus, c.chat.open[id], c.chat.sel)
	}
}

// The same through a suspended chat dropped (V, then another tab): the chat
// opens again in Compose, the report folded.
func TestChatDroppedFromReviewReopensInCompose(t *testing.T) {
	m, id := reviewShell(t)
	m = keys(t, m, kCtrlR, 'V')
	if m.ui.chatAway == nil {
		t.Fatalf("V did not suspend the chat")
	}
	m.focusTab(PanelActivity) // another tab: the suspended chat is dropped (chat-v3-plan §2.1)
	if m.ui.chatAway != nil {
		t.Fatalf("the tab change kept the chat suspended")
	}
	m = openChat(t, keys(t, m, kEsc), "master")
	if c := m.ui.compose; c.focus != chatCompose || c.chat.open[id] {
		t.Fatalf("reopened: state %v open %v", c.focus, c.chat.open[id])
	}
}
