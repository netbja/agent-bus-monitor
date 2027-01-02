package main

import (
	"fmt"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/netbja/agent-bus-monitor/history"
)

// busmon-chat-ease §3: the ✕, Esc Esc, c and the header's chevron close the
// chat by one path, the draft kept.

var (
	kAltEsc = tea.Key{Code: tea.KeyEscape, Mod: tea.ModAlt} // two Esc within 50 ms, as the terminal library joins them
	kAltC   = tea.Key{Code: 'c', Mod: tea.ModAlt}
)

// escTime makes Esc's clock the test's, and returns what moves it.
func escTime(t *testing.T) func(time.Duration) {
	t.Helper()
	old, at := escClock, time.Unix(1_700_000_000, 0)
	escClock = func() time.Time { return at }
	t.Cleanup(func() { escClock = old })
	return func(d time.Duration) { at = at.Add(d) }
}

const closeDraft = "my draft"

// closeShell is coder's chat of three messages at w columns, on the Board, its
// input with the keyboard and a draft in it.
func closeShell(t *testing.T, w int) Model {
	t.Helper()
	now, dir := time.Now(), t.TempDir()
	var es []history.Entry
	for i := range 3 {
		es = append(es, history.Entry{Stream: "cmd", ID: histID(now.Add(time.Duration(i-5) * time.Minute)),
			F: map[string]string{"from": "coder", "target": "charlie", "type": "reply", "command": fmt.Sprintf("message %d", i)}})
	}
	writeArchive(t, dir, es...)
	return typeText(t, openChat(t, chatShell(t, w, 45, &fakeWriter{}, dir), "coder"), closeDraft)
}

// wantNoChat: no chat on the screen, the draft kept for coder.
func wantNoChat(t *testing.T, m Model, when string) {
	t.Helper()
	if m.chatState() != nil || strings.Contains(screen(m), "@coder  ") {
		t.Errorf("%s: the chat is still open:\n%s", when, screen(m))
	}
	if d := m.draftOf("coder"); d.body != closeDraft {
		t.Errorf("%s: the draft is %q", when, d.body)
	}
	if m.chatWide() && m.ui.chatOpen {
		t.Errorf("%s: closed, but remembered as open", when)
	}
}

// wantChat: the chat is on the screen, with the keyboard or without it.
func wantChat(t *testing.T, m Model, when string, typing bool) {
	t.Helper()
	if c := m.chatState(); c == nil || (m.ui.compose == c) != typing {
		t.Errorf("%s: open %v, with the keyboard %v, want open and %v", when, c != nil, c != nil && m.ui.compose == c, typing)
	}
}

// escPair sends two Esc gap apart; 0 is one alt+esc.
func escPair(t *testing.T, m Model, pass func(time.Duration), gap time.Duration) Model {
	t.Helper()
	if gap == 0 {
		return keys(t, m, kAltEsc)
	}
	m = keys(t, m, kEsc)
	pass(gap)
	return keys(t, m, kEsc)
}

const pageFilter = "zzz"

// Esc Esc from the input: beside, the second closes the chat and the page does
// not get it; slower, the page does. Over the page the first closed it, and
// a fast second one is dropped.
func TestEscEscFromTheInput(t *testing.T) {
	for _, w := range []int{236, 151, 150, 80} {
		for _, gap := range []time.Duration{0, 100 * time.Millisecond, 500 * time.Millisecond, 600 * time.Millisecond} {
			when := fmt.Sprintf("%d columns, %v", w, gap)
			pass := escTime(t)
			m := closeShell(t, w)
			m.ui.now.setFilter(pageFilter)
			fast := gap <= 500*time.Millisecond
			m = escPair(t, m, pass, gap)
			if fast || w < besideMin {
				wantNoChat(t, m, when)
			} else {
				wantChat(t, m, when, false)
			}
			if kept := m.ui.now.filter == pageFilter; kept != fast {
				t.Errorf("%s: the page's filter kept %v, want %v", when, kept, fast)
			}
			pass(100 * time.Millisecond)
			if m = keys(t, m, kEsc); m.ui.now.filter != "" {
				t.Errorf("%s: a third Esc did not reach the page", when)
			}
		}
	}
}

// Esc Esc from the messages and from a report: the first goes back a step, the
// second closes the chat, in both layouts.
func TestEscEscFromTheMessagesAndAReport(t *testing.T) {
	for _, w := range []int{236, 151, 150, 80} {
		for _, gap := range []time.Duration{0, 100 * time.Millisecond, 600 * time.Millisecond} {
			when := fmt.Sprintf("%d columns, %v", w, gap)
			pass := escTime(t)
			m := keys(t, closeShell(t, w), kTab)
			m = escPair(t, m, pass, gap)
			switch {
			case gap <= 500*time.Millisecond:
				wantNoChat(t, m, when)
			case w >= besideMin:
				wantChat(t, m, when, false) // back to the input, then to the page
			default:
				wantNoChat(t, m, when)
			}
		}
	}
	for _, w := range []int{236, 150} {
		pass := escTime(t)
		report := func() Model {
			m, id := reviewShell(t)
			m = pickReport(t, resized(t, m, w, 45), id)
			if m.ui.compose == nil || m.ui.compose.focus != chatHistory {
				t.Fatalf("%d: fixture: no report selected:\n%s", w, screen(m))
			}
			return m
		}
		m := report()
		if m = escPair(t, m, pass, 100*time.Millisecond); m.chatState() != nil {
			t.Errorf("%d: Esc Esc in a report left the chat open:\n%s", w, screen(m))
		}
	}
}

// An Esc that only closed a list or the selector, or cleared a selection, does
// not count: the next is a first Esc, joined or not. It counts itself.
func TestEscThatDoesNotCount(t *testing.T) {
	for name, open := range map[string]func(Model) Model{
		"the @ list":         func(m Model) Model { return keys(t, m, ' ', '@') },
		"the agent selector": func(m Model) Model { return keys(t, m, kCtrlA) },
		"a selection":        func(m Model) Model { return keys(t, m, kShiftLeft, kShiftLeft) },
	} {
		for _, gap := range []time.Duration{0, 100 * time.Millisecond} {
			when := fmt.Sprintf("%s, %v", name, gap)
			pass := escTime(t)
			m := open(closeShell(t, 236))
			m = escPair(t, m, pass, gap)
			wantChat(t, m, when+": Esc Esc", false)
			pass(100 * time.Millisecond)
			if m = keys(t, m, kEsc); m.chatState() != nil {
				t.Errorf("%s: a third fast Esc did not close it", when)
			}
		}
	}
}

// §4.4: Esc on the card, and the one that folds it, are each the first of a pair: Esc
// Esc closes the chat from both, over the page and beside it, and sends nothing.
func TestEscEscClosesFromTheCard(t *testing.T) {
	for _, w := range []int{236, 140} {
		for name, at := range map[string][]any{"the card": {kCtrlR}, "the input over it": {}} {
			for _, gap := range []time.Duration{0, 100 * time.Millisecond} {
				fw := &fakeWriter{}
				m := resized(t, decisionChat(t, fw, closeDraft), w, 45)
				m = keys(t, m, at...)
				if chatCardText(m) == nil {
					t.Fatalf("fixture: %d: no card:\n%s", w, screen(m))
				}
				pass := escTime(t)
				one := keys(t, m, kEsc)
				wantChat(t, one, fmt.Sprint(w, ", ", name, ": one Esc"), true)
				m = escPair(t, one, pass, gap)
				wantNoChat(t, m, fmt.Sprint(w, ", ", name, ": Esc Esc"))
				if len(sentOf(fw)) != 0 {
					t.Errorf("sent %q", sentOf(fw))
				}
			}
		}
	}
}

// A key, a click or a paste between two Esc makes the second a first one.
func TestEscEscWithSomethingBetween(t *testing.T) {
	for name, between := range map[string]func(Model) Model{
		"a key":   func(m Model) Model { return keys(t, m, kDown) },
		"a click": func(m Model) Model { return clickAt(t, m, 5, 44) },
		"a paste": func(m Model) Model { return step(t, m, tea.PasteMsg{Content: "x"}) },
	} {
		pass := escTime(t)
		m := keys(t, closeShell(t, 236), kEsc)
		pass(100 * time.Millisecond)
		m = between(m)
		pass(100 * time.Millisecond)
		m = keys(t, m, kEsc)
		wantChat(t, m, name, false)
	}
}

// c is a letter everywhere in the chat (the person's answer, 2027-01-02): with a
// message or a report selected it goes to the input, as every free letter. With Esc
// joined to it, it is neither typed nor a close.
func TestCIsTypedFromTheMessages(t *testing.T) {
	for _, w := range []int{236, 151, 150, 80} {
		m := keys(t, closeShell(t, w), kTab)
		joined := keys(t, m, kAltC)
		if wantChat(t, joined, "alt+c", true); joined.ui.compose.area.value() != closeDraft {
			t.Errorf("%d, alt+c: %q", w, joined.ui.compose.area.value())
		}
		m = keys(t, m, 'c', 'o')
		if wantChat(t, m, fmt.Sprint(w, ": c in the messages"), true); m.ui.compose.focus != chatCompose || m.ui.compose.area.value() != closeDraft+"co" {
			t.Errorf("%d, c in the messages: focus %v, %q", w, m.ui.compose.focus, m.ui.compose.area.value())
		}
	}
	m, id := reviewShell(t)
	m = pickReport(t, m, id)
	before := m.ui.compose.area.value()
	if m = keys(t, m, 'c'); m.ui.compose == nil || m.ui.compose.area.value() != before+"c" {
		t.Errorf("c in a report is not typed:\n%s", screen(m))
	}
	m = keys(t, closeShell(t, 150), 'c')
	if wantChat(t, m, "c in the input", true); m.ui.compose.area.value() != closeDraft+"c" {
		t.Errorf("c in the input: %q", m.ui.compose.area.value())
	}
	m = keys(t, closeShell(t, 150), kCtrlA, 'c')
	if wantChat(t, m, "c in the selector", true); m.ui.compose.agentQ != "c" {
		t.Errorf("c in the selector's filter: %q", m.ui.compose.agentQ)
	}
}

// closeAt is the ✕'s cell on the screen drawn now.
func closeAt(t *testing.T, m Model) (x, y int) {
	t.Helper()
	f := m.chatPane()
	x, y = f.X+f.W-3, f.Y+1
	if got := m.grid().at(x, y).text; got != GlyphRemove {
		t.Fatalf("no ✕ at the end of the chat's header, %q:\n%s", got, screen(m))
	}
	return x, y
}

// The ✕ closes the chat, whoever has the keyboard, one cell beside it too; the
// rest of the row is the agent selector, as before.
func TestChatCloseButton(t *testing.T) {
	for _, w := range []int{236, 151, 150, 80} {
		states := map[string][]any{"the input": nil, "the messages": {kTab}, "the selector": {kCtrlA}}
		if w >= besideMin {
			states["the page"] = []any{kEsc}
		}
		for name, ks := range states {
			for dx := -1; dx <= 1; dx++ {
				m := keys(t, closeShell(t, w), ks...)
				x, y := closeAt(t, m)
				wantNoChat(t, clickAt(t, m, x+dx, y), fmt.Sprintf("%d columns, %s, %+d", w, name, dx))
			}
			m := keys(t, closeShell(t, w), ks...)
			x, y := closeAt(t, m)
			m = clickAt(t, m, x-2, y)
			if m.ui.compose == nil || m.ui.compose.focus != chatPick {
				t.Errorf("%d columns, %s: a click beside the ✕ did not open the selector", w, name)
			}
		}
	}
}

// The ✕ follows a resize, is on a broadcast's row too, and is nowhere on a
// screen too small to draw the chat.
func TestChatCloseButtonAfterAResize(t *testing.T) {
	m := resized(t, closeShell(t, 236), 190, 30)
	x, y := closeAt(t, m)
	wantNoChat(t, clickAt(t, m, x, y), "after a resize")

	m = chatShell(t, 150, 45, &fakeWriter{}, t.TempDir())
	m.openMessageCompose("", "")
	x, y = closeAt(t, m)
	if m = clickAt(t, m, x, y); m.chatState() != nil {
		t.Error("the ✕ of a broadcast did nothing")
	}

	m = resized(t, closeShell(t, 100), 30, 5)
	if strings.Contains(screen(m), GlyphRemove) {
		t.Fatalf("fixture: the chat is drawn:\n%s", screen(m))
	}
	f := m.chatPane()
	m = clickAt(t, m, f.X+f.W-3, f.Y+1)
	wantChat(t, m, "a click where no ✕ is drawn", true)
}

// The mode gives way to the ✕ on a narrow header, never the ✕.
func TestChatHeaderKeepsTheClose(t *testing.T) {
	for _, w := range []int{60, 80, 99, 151} {
		m := resized(t, closeShell(t, 120), w, 40)
		if m.chatState() == nil {
			m = keys(t, m, 'c')
		}
		closeAt(t, m)
	}
}

// chevronX is where a click finds the header's chevron.
func chevronX(t *testing.T, m Model) (x, y int) {
	t.Helper()
	for y := range m.layout.Header.H {
		for x := range m.width {
			if m.headerAt(x, y).hit == hitChevron {
				return x, m.layout.Header.Y + y
			}
		}
	}
	t.Fatalf("no chevron in the header:\n%s", screen(m))
	return 0, 0
}

// chevronAt is the header's chevron, drawn.
func chevronAt(t *testing.T, m Model, glyph string) (x, y int) {
	t.Helper()
	x, y = chevronX(t, m)
	if got := m.grid().at(x, y).text; got != glyph {
		t.Fatalf("the chevron is %q, want %q:\n%s", got, glyph, screenLine(m, y))
	}
	if rest := strings.TrimSpace(m.grid().textIn(Rect{x + 1, y, m.width - x - 1, 1})); rest != "" {
		t.Errorf("%q comes after the chevron", rest)
	}
	return x, y
}

// The chevron at the end of busmon's header shows which way the chat will move,
// and does what c does on the page, in both layouts, whoever has the keyboard.
func TestHeaderChevron(t *testing.T) {
	for _, w := range []int{236, 151, 150, 100} {
		for _, k := range []any{nil, kTab, kEsc} {
			m := closeShell(t, w)
			if k != nil {
				m = keys(t, m, k)
			}
			if m.chatState() != nil { // over the page Esc closed it
				x, y := chevronAt(t, m, "›")
				m = clickAt(t, m, x, y)
			}
			wantNoChat(t, m, fmt.Sprint(w, ": the chevron after ", k))
			x, y := chevronAt(t, m, "‹")
			m = clickAt(t, m, x, y)
			if s := m.chatState(); s == nil || s.recipient() != "master" || (m.ui.compose == s) != (w < besideMin) {
				t.Errorf("%d: the chevron did not open master's chat as c does", w)
			}
			chevronAt(t, m, "›")
		}
	}
}

// Its label on hover; a narrow header drops it before the theme's switch and the
// clock; it is on no screen too small for it.
func TestHeaderChevronLabelAndRoom(t *testing.T) {
	m := keys(t, closeShell(t, 160), kEsc) // the page has the keyboard: no header label shows over a window
	for _, want := range []string{"close the chat (c)", "open the chat (c)"} {
		x, y := chevronX(t, m)
		n, _ := m.Update(tea.MouseMotionMsg{X: x, Y: y})
		if s := screen(n.(Model)); !strings.Contains(s, want) {
			t.Errorf("no label %q:\n%s", want, s)
		}
		m = clickAt(t, m, x, y)
	}
	d := headerData{project: "p", shell: true, theme: "dark", chevron: "‹", pilot: "master", now: shellNow}
	had := false
	for w := 80; w > 8; w-- {
		_, spans := headerLayout(d, w, TierNarrow, 2)
		var chev, theme bool
		for _, s := range spans {
			chev, theme = chev || s.hit == hitChevron, theme || s.hit == hitTheme
		}
		if had = had || chev; chev && !theme {
			t.Errorf("%d columns: the chevron without the theme's switch", w)
		}
	}
	if !had {
		t.Error("no chevron at any width")
	}
}

// With a question's window open none of the four changes the chat, and each says
// why, as c did.
func TestCloseWithAQuestionOpen(t *testing.T) {
	pass := escTime(t)
	click := func(find func(*testing.T, Model) (int, int)) func(Model) Model {
		return func(m Model) Model { x, y := find(t, m); return clickAt(t, m, x, y) }
	}
	for name, act := range map[string]func(Model) Model{
		"the ✕":               click(closeAt),
		"the chevron":         click(chevronX),
		"c":                   func(m Model) Model { return keys(t, m, 'c') },
		"typing: the ✕":       click(closeAt),
		"typing: the chevron": click(chevronX),
		"typing: Esc Esc":     func(m Model) Model { return escPair(t, m, pass, 100*time.Millisecond) },
		"typing: alt+esc":     func(m Model) Model { return escPair(t, m, pass, 0) },
	} {
		m, fw := winShell(t, 236, 60, winAsk("coder", 3), nil)
		m = sends(t, sends(t, m, kEsc), 'c', kEnter)
		if !m.questionWindow() || m.chatState() == nil {
			t.Fatal("fixture: no window beside the chat")
		}
		if strings.HasPrefix(name, "typing") {
			_, _, _, in := m.chatZones(m.chatState())
			if m = clickAt(t, m, in.X+2, in.Y); !m.chatTyping() || !m.questionWindow() {
				t.Fatal("fixture: the chat has no keyboard beside the window")
			}
		}
		n := act(m)
		if esc := strings.Contains(strings.ToLower(name), "esc"); !esc && n.chatTyping() != m.chatTyping() { // the first Esc did give the page the keyboard
			t.Errorf("%s: refused, but the chat has the keyboard %v, had it %v", name, n.chatTyping(), m.chatTyping())
		}
		if n.chatState() == nil || !n.questionWindow() || !strings.Contains(n.ui.flash, "a question is open") || len(fw.sent) != 0 {
			t.Errorf("%s: chat open %v, window %v, said %q, sent %q", name, n.chatState() != nil, n.questionWindow(), n.ui.flash, fw.sent)
		}
		pass(time.Second)
	}
}

// Each way to close is remembered for the next start, as c's is, and so is a
// chat opened again by the chevron.
func TestCloseIsRemembered(t *testing.T) {
	pass := escTime(t)
	for name, act := range map[string]func(Model) Model{
		"the ✕":       func(m Model) Model { x, y := closeAt(t, m); return clickAt(t, m, x, y) },
		"the chevron": func(m Model) Model { x, y := chevronX(t, m); return clickAt(t, m, x, y) },
		"Esc Esc":     func(m Model) Model { return escPair(t, m, pass, 100*time.Millisecond) },
		"c":           func(m Model) Model { return keys(t, m, kEsc, 'c') }, // on the page
	} {
		m := act(closeShell(t, 236))
		if o := m.cache_().ChatOpen; o == nil || *o {
			t.Errorf("%s: closed, the local file says %v", name, o)
		}
		m = keys(t, m, 'c')
		if o := m.cache_().ChatOpen; o == nil || !*o {
			t.Errorf("%s: open again, the local file says %v", name, o)
		}
		pass(time.Second)
	}
}

// The hints say it: beside, the input's one Esc goes to the page and two close;
// over the page one closes. Clicking Esc Esc's hint closes.
func TestCloseHints(t *testing.T) {
	foot := func(m Model) string { return strings.Join(chatFoot(m), " ") }
	for _, w := range []int{236, 151} {
		m := closeShell(t, w)
		if s := foot(m); !strings.Contains(s, "Esc page") || !strings.Contains(s, "Esc Esc close") || strings.Contains(s, "Esc draft") {
			t.Errorf("%d, the input: %q", w, s)
		}
		if s := foot(keys(t, m, kTab)); !strings.Contains(s, "Esc back to compose") || !strings.Contains(s, "Esc Esc close") {
			t.Errorf("%d, the messages: %q", w, s)
		}
		f := m.chatPane()
		g := m.grid()
		for y := f.Y; y < f.Y+f.H; y++ {
			if l := g.textIn(Rect{f.X, y, f.W, 1}); strings.Contains(l, "Esc Esc close") {
				m = clickAt(t, m, f.X+Width(l[:strings.Index(l, "Esc Esc close")])+1, y)
				break
			}
		}
		wantNoChat(t, m, fmt.Sprint(w, ": the hint clicked"))
	}
	for _, w := range []int{150, 80} {
		m := closeShell(t, w)
		if s := foot(m); !strings.Contains(s, "Esc close") || strings.Contains(s, "Esc Esc") || strings.Contains(s, "Esc draft") {
			t.Errorf("%d, the input: %q", w, s)
		}
		if s := foot(keys(t, m, kTab)); !strings.Contains(s, "Esc Esc close") {
			t.Errorf("%d, the messages: %q", w, s)
		}
	}
}
