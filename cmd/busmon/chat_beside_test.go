package main

import (
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/netbja/agent-bus-monitor/bus"
)

// chatEdge is the first cell of the chat drawn now, 0 with none.
func chatEdge(m Model) int {
	for _, l := range strings.Split(screen(m), "\n") {
		if i := strings.Index(l, "Chat   @"); i >= 0 {
			if j := strings.LastIndex(l[:i], "│"); j >= 0 {
				return Width(l[:j])
			}
		}
	}
	return 0
}

// chatCells is the chat drawn now, as text.
func chatCells(m Model) string {
	x, g, out := chatEdge(m), m.grid(), []string{}
	if x == 0 {
		return ""
	}
	for y := range m.height {
		out = append(out, g.textIn(Rect{x, y, m.width - x, 1}))
	}
	return strings.Join(out, "\n")
}

// besideClick clicks the first cell of text in the chat.
func besideClick(t *testing.T, m Model, text string) (Model, tea.Cmd) {
	t.Helper()
	x := chatEdge(m)
	for y, l := range strings.Split(chatCells(m), "\n") {
		if at := strings.Index(l, text); at >= 0 {
			return clickCmd(t, m, x+Width(l[:at]), y)
		}
	}
	t.Fatalf("no %q in the chat:\n%s", text, screen(m))
	return m, nil
}

// sends is keys with the commands run: an answer or a message goes out in one.
func sends(t *testing.T, m Model, ks ...any) Model {
	t.Helper()
	for _, k := range ks {
		n, cmd := pressCmd(t, m, k)
		for _, msg := range runAll(t, cmd, 20*time.Millisecond) { // a write answers at once; a timer is left out
			if r, ok := msg.(sendResultMsg); ok {
				n = step(t, n, r)
			}
		}
		m = n
	}
	return m
}

func resized(t *testing.T, m Model, w, h int) Model {
	t.Helper()
	return step(t, m, tea.WindowSizeMsg{Width: w, Height: h})
}

// From 151 columns the chat is beside the page, chat.width percent wide, 40
// cells at least, 111 left to the page, which keeps its four columns.
func TestBesideWidth(t *testing.T) {
	for _, c := range []struct{ w, pct, want int }{
		{151, 0, 40}, {151, 80, 40}, {160, 0, 49}, {160, 40, 49}, {190, 0, 76}, {190, 50, 79}, {236, 0, 94}, {236, 60, 125}, {236, 80, 125}, {300, 50, 150},
	} {
		m, _ := boardShell(t, c.w, 45, nil)
		m.cfg.settings.ChatWidth = c.pct
		m = keys(t, m, 'c')
		if got := c.w - chatEdge(m); got != c.want {
			t.Errorf("%d columns, chat.width %d: the chat is %d cells, want %d", c.w, c.pct, got, c.want)
		}
		if n := len(m.boardV.cols); n != 4 {
			t.Errorf("%d columns: %d columns of the Board beside the chat, want 4", c.w, n)
		}
		for _, tab := range []rune{'2', '3', '1'} {
			if m = keys(t, m, tab); chatEdge(m) == 0 {
				t.Errorf("%d columns: no chat beside tab %c", c.w, tab)
			}
		}
	}
}

// Over the page the chat keeps its 40 cells too: 40 percent of 80 columns is 32.
func TestChatOverThePageKeeps40Cells(t *testing.T) {
	for _, c := range []struct{ w, want int }{{80, 40}, {99, 40}, {120, 48}, {150, 60}} {
		if got := chatRect(c.w, 45, 2, 40).W; got != c.want {
			t.Errorf("%d columns: the chat is %d cells, want %d", c.w, got, c.want)
		}
	}
}

// Nothing of the page is drawn in the chat's cells, nor of the chat in the
// page's, on each tab, with a page open and with the input line open.
func TestBesideSharesNoCell(t *testing.T) {
	for _, w := range []int{151, 160, 236} {
		for _, open := range [][]any{{'1'}, {'2'}, {'3'}, {tea.Key{Code: tea.KeyF5}}, {'@'}, {'/'}, {'2', 'P'}, {'1', 'v'}, {kEnter}} {
			m, _ := boardShell(t, w, 45, nil)
			m = keys(t, m, 'c')
			chat, x := chatCells(m), chatEdge(m)
			m = keys(t, m, open...)
			if chatEdge(m) != x {
				t.Fatalf("%d columns, %v: the chat moved from %d to %d", w, open, x, chatEdge(m))
			}
			if got := chatCells(m); got != chat {
				t.Errorf("%d columns, %v: the page draws in the chat:\n%s\nbefore\n%s", w, open, got, chat)
			}
		}
	}
}

// c opens the chat with no keyboard and closes it, whatever card is selected,
// always on master; i and a click in its input give it the keyboard; Esc and a
// click on the page give it back, the draft on screen. Nothing is sent.
func TestBesideKeyboard(t *testing.T) {
	m, fw := boardShell(t, 236, 60, nil)
	if !m.selectCardKey("task:spec-review") {
		t.Fatal("no card spec-review")
	}
	m = sends(t, m, 'c')
	if m.ui.compose != nil || !strings.Contains(chatCells(m), "@master") {
		t.Fatalf("c gave the chat the keyboard, or opened another's:\n%s", chatCells(m))
	}
	if m = sends(t, m, '2'); m.ui.tab != PanelPlan {
		t.Error("the page does not take the keys with the chat beside it")
	}
	m = typeText(t, sends(t, m, '1', 'i'), "half a c")
	if !strings.Contains(chatCells(m), "half a c") {
		t.Fatalf("i did not give the chat the keyboard:\n%s", chatCells(m))
	}
	m = sends(t, m, kEsc)
	if m.ui.compose != nil || !strings.Contains(chatCells(m), "half a c") {
		t.Fatalf("Esc: keyboard kept %v, or the draft gone:\n%s", m.ui.compose != nil, chatCells(m))
	}
	m, _ = besideClick(t, m, "half a c")
	if m = typeText(t, m, "X"); !strings.Contains(chatCells(m), "X") {
		t.Fatalf("a click in the input gave no keyboard:\n%s", chatCells(m))
	}
	m = clickAt(t, m, 5, 58) // the page
	if m.ui.compose != nil || chatEdge(m) == 0 {
		t.Error("a click on the page did not take the keyboard back, or closed the chat")
	}
	m = sends(t, m, 'c')
	if chatEdge(m) != 0 {
		t.Error("c did not close the chat")
	}
	if m = sends(t, m, 'c'); !strings.Contains(chatCells(m), "half a c") {
		t.Errorf("the draft is gone after c twice:\n%s", chatCells(m))
	}
	if len(fw.sent) != 0 {
		t.Errorf("sent %q", fw.sent)
	}
}

// A mode chosen for a message is kept with its draft when the keyboard goes
// back to the page: what is drawn is what a send would send.
func TestBesideKeepsTheMode(t *testing.T) {
	m, _ := boardShell(t, 236, 60, nil)
	m = typeText(t, keys(t, m, 'c', 'i'), "why")
	m.composeKey(ActComposeMode, Key{})
	want := m.ui.compose.mode
	m = keys(t, m, kEsc, 'i')
	if m.ui.compose == nil || m.ui.compose.mode != want || want == "" {
		t.Errorf("the mode went from %q", want)
	}
}

// Under 151 columns the chat opens over the page with the keyboard, as before;
// a resize under 151 closes the one beside, with the keyboard or without, its
// draft kept, and a wide screen has it back.
func TestBesideUnder151(t *testing.T) {
	m, _ := boardShell(t, 150, 45, nil)
	m = typeText(t, sends(t, m, 'c'), "at once")
	if !strings.Contains(chatCells(m), "at once") {
		t.Fatalf("on 150 columns the chat takes no keyboard:\n%s", screen(m))
	}
	for _, typing := range []bool{false, true} {
		m, fw := boardShell(t, 236, 60, nil)
		m = typeText(t, sends(t, m, 'c', 'i'), "a draft")
		if !typing {
			m = sends(t, m, kEsc)
		}
		m = resized(t, m, 150, 60)
		if chatEdge(m) != 0 || m.ui.compose != nil {
			t.Errorf("typing %v: the chat is still open on 150 columns", typing)
		}
		if o := sends(t, m, 'c'); !strings.Contains(chatCells(o), "a draft") {
			t.Errorf("typing %v: the draft is not there over the page:\n%s", typing, screen(o))
		}
		if m = resized(t, m, 236, 60); !strings.Contains(chatCells(m), "a draft") || m.ui.compose != nil {
			t.Errorf("typing %v: wide again, the chat or its draft is not back, or it took the keyboard:\n%s", typing, screen(m))
		}
		if len(fw.sent) != 0 {
			t.Errorf("sent %q", fw.sent)
		}
	}
}

// w writes to the selected card's owner, with the keyboard, the nudge of a
// blocked card written in and an earlier draft to that agent held, not lost;
// nothing is sent.
func TestBesideWWritesToTheOwner(t *testing.T) {
	m, fw := boardShell(t, 236, 60, nil)
	if !m.selectCardKey("task:spec-review") {
		t.Fatal("no card spec-review")
	}
	r, _ := m.nowRowByKey("task:spec-review")
	m = sends(t, m, 'c', 'w')
	if m.ui.compose == nil || m.ui.compose.recipient() != r.Owner || !strings.Contains(chatCells(m), "@"+r.Owner) {
		t.Fatalf("w opened no chat with %s:\n%s", r.Owner, screen(m))
	}
	if len(fw.sent) != 0 {
		t.Errorf("sent %q", fw.sent)
	}
}

// A text w writes in never replaces a draft to the same agent.
func TestPrefilledTextHoldsTheDraft(t *testing.T) {
	for _, w := range []int{120, 236} {
		m, _ := boardShell(t, w, 45, nil)
		m.putDraft(composeDraft{to: "@coder", body: "my own words"})
		m.openMessageCompose("@coder nudge: it waits", "")
		if !draftKept(&m, "my own words") && !slices.ContainsFunc(m.ui.heldDrafts, func(d composeDraft) bool { return d.body == "my own words" }) {
			t.Errorf("%d columns: the draft is lost", w)
		}
		if m.ui.compose.area.value() != "nudge: it waits" {
			t.Errorf("%d columns: %q written in", w, m.ui.compose.area.value())
		}
	}
}

// Open or closed is remembered in the local file, open where nothing says.
func TestBesideIsRemembered(t *testing.T) {
	no, yes := false, true
	for _, c := range []struct {
		file *bool
		open bool
	}{{nil, true}, {&no, false}, {&yes, true}} {
		cache := &busmonCache{Project: "agent-bus-monitor", ChatOpen: c.file}
		path := filepath.Join(t.TempDir(), "demo.json")
		m := shellWith(t, 236, 60, shellConfig{w: &fakeWriter{}, cache: cache, cachePath: path}, false)
		m = step(t, m, pollMsg{snap: nowSnap(shellNow), at: shellNow})
		if (chatEdge(m) != 0) != c.open || m.ui.compose != nil {
			t.Fatalf("file %v: the chat is open %v, with the keyboard %v", c.file, chatEdge(m) != 0, m.ui.compose != nil)
		}
		m, cmd := pressCmd(t, m, 'c')
		run(t, m, cmd)
		got, err := loadBusmonCache(path, "agent-bus-monitor")
		if err != nil || got.ChatOpen == nil || *got.ChatOpen == c.open {
			t.Errorf("file %v: after c the file says %v (%v), want %v", c.file, got.ChatOpen, err, !c.open)
		}
	}
}

// With a question's window open c changes nothing and says why.
func TestBesideCWithAQuestionOpen(t *testing.T) {
	for _, open := range []bool{false, true} {
		m, fw := winShell(t, 236, 60, winAsk("coder", 3), nil)
		if open {
			m = sends(t, sends(t, m, kEsc), 'c', kEnter)
		}
		was, left := winText(m), chatEdge(m)
		if (left != 0) != open {
			t.Fatalf("fixture: chat open %v", left != 0)
		}
		m = sends(t, m, 'c')
		if winText(m) != was || chatEdge(m) != left || m.ui.flash == "" || !m.inWindow() {
			t.Errorf("chat open %v: c changed the screen, or said nothing (%q)", open, m.ui.flash)
		}
		if len(fw.sent) != 0 {
			t.Errorf("sent %q", fw.sent)
		}
	}
}

// besideAsk is a wide Board with a question on spec-review and the chat open.
func besideAsk(t *testing.T, w, h int, a bus.Ask) (Model, *fakeWriter) {
	t.Helper()
	pinLocal(t)
	m, fw := boardShell(t, w, h, func(s *snapshot) { s.asks = []bus.Ask{a} })
	m = keys(t, m, 'c')
	for _, c := range m.inboxOpen() { // the pending card in focus: the question's, as Ctrl+T gives it
		if c.askID == a.ID {
			m.chatOf().focus = c.key
		}
	}
	m.chatOf().dirty = true
	m.refresh()
	return m, fw
}

const questionLine = "A question waits for you about spec-review"

// Beside the page a question is one line of the thread, with none of its
// options and no panel, with the keyboard or without; its "← open", and Ctrl+R,
// open the card's window. No digit answers there. Over the page its panel stays.
func TestBesideQuestionIsOneLine(t *testing.T) {
	for _, w := range []int{151, 236} {
		m, fw := besideAsk(t, w, 60, winAsk("coder", 3))
		for _, kb := range []bool{false, true} {
			if kb {
				m = sends(t, m, 'i')
			}
			text := strings.Join(strings.Fields(strings.ReplaceAll(chatCells(m), "│", " ")), " ")
			if strings.Contains(text, "way-1") || strings.Contains(text, "Which way now?") || strings.Count(text, questionLine) != 1 || !strings.Contains(text, GlyphArrowL+" open") {
				t.Errorf("%d columns, keyboard %v:\n%s", w, kb, chatCells(m))
			}
		}
		m = sends(t, m, kDown, '1', kDown, kEnter)
		if len(fw.sent) != 0 {
			t.Fatalf("answered from the chat beside the page: %q", fw.sent)
		}
		m = sends(t, m, tea.Key{Code: 'r', Mod: tea.ModCtrl})
		if !m.inWindow() || m.rd.top().kind != ovAsk || m.ui.compose != nil {
			t.Errorf("%d columns: Ctrl+R did not open the question's window", w)
		}
		if p := m.rd.top(); p == nil || p.card != "task:spec-review" || len(m.windowActs(p)) < 2 {
			t.Errorf("%d columns: Ctrl+R's window is not its card's: %+v", w, p)
		}
		m = sends(t, m, kEsc)
		for range 12 {
			n, cmd := besideClick(t, m, GlyphArrowL+" open")
			m = chatRun(t, n, cmd)
		}
		if !m.inWindow() || !strings.Contains(winText(m), "way-1") || len(m.rd.pages) != 1 || len(fw.sent) != 0 {
			t.Errorf("%d columns: \"← open\" opened %d pages, sent %q:\n%s", w, len(m.rd.pages), fw.sent, screen(m))
		}
	}
	m, _ := besideAsk(t, 140, 60, winAsk("coder", 3))
	if !strings.Contains(chatCells(m), "way-1") {
		t.Errorf("over the page the question's panel is gone:\n%s", screen(m))
	}
}

// An answered question, or one closed elsewhere, leaves the line.
func TestBesideQuestionLineGoes(t *testing.T) {
	m, _ := besideAsk(t, 236, 60, winAsk("coder", 3))
	s := m.snap
	a := winAsk("coder", 3)
	a.State = "closed"
	s.asks = []bus.Ask{a}
	m = step(t, m, pollMsg{snap: s, at: shellNow.Add(time.Second)})
	if strings.Contains(chatCells(m), "waits for you") {
		t.Errorf("the closed question is still there:\n%s", chatCells(m))
	}
}

// besideThread is the chat on master, n messages in its thread.
func besideThread(t *testing.T, w, n int, asks ...bus.Ask) Model {
	t.Helper()
	pinLocal(t)
	m, _ := boardShell(t, w, 60, func(s *snapshot) { s.asks = asks })
	m = keys(t, m, 'c')
	return step(t, m, tailMsg{events: masterSays(shellNow.Add(-time.Hour), n, "older-line")})
}

// masterSays are n messages of master to the person, from at.
func masterSays(at time.Time, n int, text string) []bus.Event {
	var out []bus.Event
	for i := range n {
		id := msID(at.Add(time.Duration(i) * time.Second))
		out = append(out, bus.ParseEntry(bus.StreamKey("agent-bus-monitor", "cmd"), id,
			map[string]string{"from": "master", "target": "charlie", "type": "directive", "command": fmt.Sprintf("%s-%d", text, i)}))
	}
	return out
}

func hideOlderTyped(t *testing.T, m Model) Model {
	t.Helper()
	m = typeText(t, m, "/hide-older")
	if m.ui.compose != nil { // typed in the chat: the key that sends
		return keys(t, m, kCtrlS)
	}
	return keys(t, m, kEnter)
}

// /hide-older takes the thread's messages off this screen and says how many,
// and that a question still waits; again, the thread is as before. What comes
// after is drawn. In the chat's own input it is the command, never a message.
func TestHideOlder(t *testing.T) {
	for _, w := range []int{140, 236} {
		m := besideThread(t, w, 4, winAsk("coder", 3))
		before := chatCells(m)
		if !strings.Contains(before, "older-line-3") {
			t.Fatalf("fixture:\n%s", before)
		}
		h := hideOlderTyped(t, m)
		text := chatCells(h)
		if strings.Contains(text, "older-line") || !strings.Contains(text, "older messages hidden") || !strings.Contains(text, "question still waits for you") {
			t.Fatalf("%d columns:\n%s", w, text)
		}
		if h.ui.compose != nil && strings.TrimSpace(h.ui.compose.area.value()) != "" {
			t.Errorf("%d columns: the command is left in the input", w)
		}
		again := hideOlderTyped(t, h)
		again.ui.flash = "" // it says what was done, under the chat with the keyboard
		if got := chatCells(again); got != before {
			t.Errorf("%d columns, twice:\n%s\nbefore\n%s", w, got, before)
		}
		n := step(t, hideOlderTyped(t, again), tailMsg{events: masterSays(shellNow.Add(time.Minute), 1, "newer-line")})
		if !strings.Contains(chatCells(n), "newer-line-0") || strings.Contains(chatCells(n), "older-line") {
			t.Errorf("%d columns, a message after:\n%s", w, chatCells(n))
		}
	}
}

// Hidden messages stay hidden when busmon starts again; another agent's thread
// is not touched.
func TestHideOlderIsRemembered(t *testing.T) {
	m := besideThread(t, 236, 4)
	m = hideOlderTyped(t, m)
	c := m.cacheSnapshot()
	if len(c.ChatHidden) != 1 || c.ChatHidden["master"] == (chatHide{}) {
		t.Fatalf("saved %+v", c.ChatHidden)
	}
	m.cache_().ChatHidden["coder"] = chatHide{}
	if len(c.ChatHidden) != 1 {
		t.Error("the snapshot being written shares the live map")
	}
}

// The footer says what c does: open it, with what came since, or close it.
func TestFooterSaysChat(t *testing.T) {
	m, _ := boardShell(t, 236, 60, nil)
	last := func(m Model) string { return m.grid().textIn(Rect{0, 59, 236, 1}) }
	if !strings.Contains(last(m), "c chat") {
		t.Errorf("closed: %q", last(m))
	}
	m.cache_().ChatSeen = msID(shellNow.Add(-6 * time.Minute))
	m = step(t, m, tailMsg{events: masterSays(shellNow.Add(-5*time.Minute), 2, "news")})
	if !strings.Contains(last(m), "c chat · 2 new") {
		t.Errorf("closed, two came: %q", last(m))
	}
	m = keys(t, m, 'c')
	if t58 := m.grid().textIn(Rect{0, 58, 236, 1}); !strings.Contains(t58, "c close") || strings.Contains(last(m), "new") {
		t.Errorf("open: %q\n%q", t58, last(m))
	}
}

// Behind the idle view the chat shows nothing: what comes is not read, and is
// once the view is left.
func TestBesideReadsNothingUnderTheIdleView(t *testing.T) {
	m, _ := boardShell(t, 236, 60, nil)
	m = keys(t, m, 'c')
	m.ui.idle = true
	e := masterSays(shellNow.Add(time.Minute), 1, "while-away")
	m.cache_().ChatSeen = msID(shellNow.Add(-2 * time.Hour))
	m = step(t, m, tailMsg{events: e})
	if m.feed.unread.read[e[0].ID] || m.chatUnseen() == 0 {
		t.Error("a message was read behind the idle view")
	}
	m = keys(t, m, 'j')
	if !m.feed.unread.read[e[0].ID] || m.chatUnseen() != 0 {
		t.Error("the message shown once the view is left is not read")
	}
}

// One pane at the right: the inspector with the chat closed, as wide as before,
// none with the chat open, on the Board and on the Plan.
func TestOnePaneAtTheRight(t *testing.T) {
	m := planSelectByKeys(t, matrixShell(t, 236, 60), "k5")
	if w := m.lists.plan.RightRect().W; w < 36 || w > 57 {
		t.Errorf("the Plan's inspector is %d cells wide", w)
	}
	m = keys(t, m, 'c')
	if w := m.lists.plan.RightRect().W; w != 0 {
		t.Errorf("the Plan's inspector is drawn beside the chat, %d cells", w)
	}
	if h := m.lists.plan.BottomRect().H; h != planDetailRows {
		t.Errorf("beside the chat the Plan's strip is %d rows", h)
	}
	m = keys(t, m, '1')
	if m.boardV.paneW != 0 {
		t.Error("the Board's inspector is drawn beside the chat")
	}
	if m = keys(t, m, 'c'); m.boardV.paneW < 36 || m.boardV.paneW > 56 {
		t.Errorf("chat closed, the Board's inspector is %d cells", m.boardV.paneW)
	}
}

// The wheel over the chat moves its thread, over the page its list, whichever
// has the keyboard.
func TestBesideWheel(t *testing.T) {
	m := besideThread(t, 236, 60)
	m = step(t, m, tea.MouseWheelMsg{X: 200, Y: 20, Button: tea.MouseWheelUp})
	if m.ui.beside.chat.back == 0 {
		t.Error("the wheel over the chat does not scroll it")
	}
	m = keys(t, m, '3', 'i')
	was := m.ui.compose.chat.back
	if strings.Contains(screen(m), "auto-scroll off") {
		t.Fatal("fixture: Activity is scrolled already")
	}
	m = step(t, m, tea.MouseWheelMsg{X: 20, Y: 30, Button: tea.MouseWheelUp})
	if m.ui.compose.chat.back != was {
		t.Error("the wheel over the page scrolls the chat")
	}
	if !strings.Contains(screen(m), "auto-scroll off") {
		t.Errorf("the wheel over the page does not scroll its list while the chat has the keyboard:\n%s", screen(m))
	}
}

// One click on the page while the chat has the keyboard does what it does
// there, and gives the page the keyboard.
func TestBesideOneClickOnThePage(t *testing.T) {
	m, _ := boardShell(t, 236, 60, nil)
	m = keys(t, m, 'c', 'i')
	r := m.layout.Chat
	if r.W == 0 || m.ui.compose == nil {
		t.Fatal("fixture: the chat has no keyboard")
	}
	const key = "task:spec-review"
	if m.lists.now.Selected() == key {
		t.Fatal("fixture: the card is selected already")
	}
	x, y, _, _ := cardCells(t, m, key)
	if m = clickAt(t, m, x+2, y); m.ui.compose != nil || m.lists.now.Selected() != key {
		t.Errorf("one click on the card: the chat has the keyboard %v, selected %q", m.ui.compose != nil, m.lists.now.Selected())
	}
}

// The composer grows to six lines, then scrolls.
func TestComposerGrowsToSix(t *testing.T) {
	for _, w := range []int{140, 236} {
		m, _ := boardShell(t, w, 60, nil)
		m = keys(t, m, 'c')
		if w > 150 {
			m = keys(t, m, 'i')
		}
		for i := range 9 {
			m = keys(t, m, rune('a'+i), tea.Key{Code: 'j', Mod: tea.ModCtrl})
		}
		if _, tr := m.composeRects(); tr.H != 6 {
			t.Errorf("%d columns: the input is %d lines, want 6", w, tr.H)
		}
	}
}

// noCardAsks are n questions no card holds, about no task or about one with no
// record, each with an option of its own.
func noCardAsks(n int, task string) []bus.Ask {
	var out []bus.Ask
	for i := range n {
		a := winAsk("coder", 1)
		a.ID, a.Task = msID(shellNow.Add(time.Duration(i-n)*time.Minute)), task
		a.Questions[0].Options[0].Label = fmt.Sprintf("choice-%d", i)
		out = append(out, a)
	}
	return out
}

// pageT is T on the page: Esc first, as the person does, when the entry before
// left the keyboard with the chat.
func pageT(t *testing.T, m Model) Model {
	t.Helper()
	for i := 0; m.ui.compose != nil; i++ {
		if i == 4 {
			t.Fatal("Esc does not give the page the keyboard")
		}
		m = sends(t, m, kEsc)
	}
	return sends(t, m, 'T')
}

// With the chat beside the page, T, a click on the For you line and the thread's
// "← open" open the window of a question no card holds, its options on screen
// and none chosen: twelve Enters send nothing, one answer goes out once chosen.
// The chat stays as it was, open or closed, and the page keeps the keyboard.
func TestBesideQuestionWithNoCardOpensItsWindow(t *testing.T) {
	for _, w := range []int{151, 236} {
		for _, task := range []string{"", "no-record"} {
			for _, how := range []string{"T", "click", "T, chat closed", "Ctrl+R", "thread"} {
				t.Run(fmt.Sprintf("%d/%s/%s", w, task, how), func(t *testing.T) {
					a := noCardAsks(1, task)[0]
					m, fw := besideAsk(t, w, 60, a)
					i := slices.IndexFunc(m.inboxOpen(), func(c inboxCard) bool { return c.askID == a.ID })
					if i < 0 {
						t.Fatal("fixture: the question is not on the For you line")
					}
					if _, card := m.boardCardOf(m.inboxOpen()[i].row.Key); card {
						t.Fatal("fixture: a card holds the question")
					}
					closed := strings.HasSuffix(how, "closed")
					if closed {
						m = keys(t, m, 'c')
					}
					switch how {
					case "click":
						m = clickEntry(t, m, m.inboxOpen()[i].row.Key)
					case "Ctrl+R":
						m = keys(t, m, 'i', tea.Key{Code: 'r', Mod: tea.ModCtrl})
					case "thread":
						m, _ = besideClick(t, m, GlyphArrowL+" open")
					default:
						for n := range i + 1 {
							if m = pageT(t, m); n < i && closed && m.chatBeside() { // an entry before it opened the chat
								m = keys(t, m, kEsc, 'c')
							}
						}
					}
					if !m.inWindow() || !strings.Contains(winText(m), "choice-0") || !strings.Contains(winText(m), "Which way now?") {
						t.Fatalf("no window with the question and its option:\n%s", screen(m))
					}
					if m.chatBeside() == closed || m.ui.compose != nil {
						t.Errorf("the chat is beside the page: %v, has the keyboard: %v", m.chatBeside(), m.ui.compose != nil)
					}
					again := m
					again.refresh()
					if screen(again) != screen(m) {
						t.Errorf("the next frame differs:\n%s\nthen\n%s", screen(m), screen(again))
					}
					enterSendsOnlyAChoice(t, m, fw, a)
				})
			}
		}
	}
}

// enterSendsOnlyAChoice: in the window of question a, twelve Enters answer
// nothing, their commands run; then 1 and Enter answer it once.
func enterSendsOnlyAChoice(t *testing.T, m Model, fw *fakeWriter, a bus.Ask) {
	t.Helper()
	for range 12 {
		n, cmd := pressCmd(t, m, kEnter)
		m = run(t, n, cmd)
	}
	if len(fw.sent) != 0 || !m.inWindow() {
		t.Fatalf("twelve Enters: in a window %v, sent %q", m.inWindow(), fw.sent)
	}
	m, cmd := pressCmd(t, keys(t, m, '1'), kEnter)
	m = run(t, m, cmd)
	if len(fw.sent) != 1 || !strings.Contains(fw.sent[0], a.ID) {
		t.Errorf("1 then Enter sent %q, want one answer to %s", fw.sent, a.ID)
	}
}

// A question that is no entry of its own, a plan draft's, opens in its window
// too, from Ctrl+R and the thread's line: no option chosen, v alone offered.
func TestBesideDraftQuestionOpensItsWindow(t *testing.T) {
	for _, w := range []int{151, 236} {
		for _, how := range []string{"Ctrl+R", "thread"} {
			pinLocal(t)
			a := noCardAsks(1, "")[0]
			a.From = "architect"
			m, fw := boardShell(t, w, 60, func(s *snapshot) {
				s.asks = []bus.Ask{a}
				s.planState.draft = draftView{has: true, rec: bus.PlanDraft{Plan: "v9", Ask: a.ID, QID: "q1"}, ask: &s.asks[0]}
			})
			m = keys(t, m, 'c')
			if slices.ContainsFunc(m.inboxOpen(), func(c inboxCard) bool { return c.askID == a.ID }) {
				t.Fatal("fixture: the question is an entry of its own")
			}
			m.openMessageCompose("", "architect") // drawn in its asker's own thread
			m = keys(t, m, 'x', kBackspce)
			if how == "thread" {
				m, _ = besideClick(t, keys(t, m, kEsc), GlyphArrowL+" open")
			} else {
				m = keys(t, m, tea.Key{Code: 'r', Mod: tea.ModCtrl})
			}
			if !m.inWindow() || !strings.Contains(winText(m), "choice-0") {
				t.Fatalf("%d columns, %s: no window with the question:\n%s", w, how, screen(m))
			}
			if acts := m.windowActs(m.rd.top()); len(acts) != 1 || acts[0].Act != ActNowPage {
				t.Errorf("%d columns, %s: it offers %+v", w, how, acts)
			}
			enterSendsOnlyAChoice(t, m, fw, a)
		}
	}
}

// A typed-proof question, a retro's or the updater's, opens in its window too,
// on a card or not: twelve Enters answer nothing.
func TestBesideTypedProofQuestionOpensItsWindow(t *testing.T) {
	for _, from := range []string{bus.RetroSender, bus.UpdaterSender} {
		for _, task := range []string{"", "spec-review"} {
			for _, how := range []string{"T", "Ctrl+R", "thread"} {
				t.Run(from+"/"+task+"/"+how, func(t *testing.T) {
					a := winAsk(from, 0)
					a.Task = task
					a.Questions[0].Options = []bus.AskOption{{Label: "yes", Recommended: true}, {Label: "no"}, {Label: "later"}}
					m, fw := besideAsk(t, 236, 60, a)
					switch how {
					case "T":
						i := slices.IndexFunc(m.inboxOpen(), func(c inboxCard) bool { return c.askID == a.ID })
						for range i + 1 {
							m = pageT(t, m)
						}
						if task != "" { // its card selected: Enter opens it
							m = sends(t, m, kEnter)
						}
					case "Ctrl+R":
						m = sends(t, m, 'i', tea.Key{Code: 'r', Mod: tea.ModCtrl})
					case "thread":
						n, cmd := besideClick(t, m, GlyphArrowL+" open")
						m = chatRun(t, n, cmd)
					}
					if !m.inWindow() || m.rd.top().kind != ovAsk || m.rd.top().ask.opt != noOption {
						t.Fatalf("not its window with no option chosen: %+v\n%s", m.rd.top(), screen(m))
					}
					for range 12 {
						m = sends(t, m, kEnter)
					}
					if len(fw.sent) != 0 {
						t.Errorf("twelve Enters sent %q", fw.sent)
					}
				})
			}
		}
	}
}

// T in the window of a question no card holds goes to the next entry, two
// questions of one agent on no task included, and round to the first.
func TestBesideTWalksTheQuestionsWithNoCard(t *testing.T) {
	for _, task := range []string{"", "no-record"} {
		pinLocal(t)
		m, fw := boardShell(t, 236, 60, func(s *snapshot) { s.asks = noCardAsks(3, task) })
		n, seen := len(m.inboxOpen()), map[string]int{}
		for range 2 * n {
			m = pageT(t, m)
			if m.inWindow() {
				for i := range 3 {
					if c := fmt.Sprintf("choice-%d", i); strings.Contains(winText(m), c) {
						seen[c]++
					}
				}
			}
		}
		if seen["choice-0"] != 2 || seen["choice-1"] != 2 || seen["choice-2"] != 2 || len(fw.sent) != 0 {
			t.Errorf("task %q: %d T over %d entries opened %v, sent %q", task, 2*n, n, seen, fw.sent)
		}
	}
}

// The window of a question no card holds offers no other card's actions: the one
// selected under it stays as it was. v opens the question's whole page.
func TestBesideWindowWithNoCardActsOnNone(t *testing.T) {
	a := noCardAsks(1, "")[0]
	m, fw := besideAsk(t, 236, 60, a)
	m.selectCardKey("task:spec-review")
	m.refresh()
	if len(m.boardTodo()) == 0 {
		t.Fatal("fixture: the selected card has no action")
	}
	m = sends(t, m, 'i', tea.Key{Code: 'r', Mod: tea.ModCtrl})
	if got := m.windowActs(m.rd.top()); !m.inWindow() || len(got) != 1 || got[0].Act != ActNowPage || !strings.Contains(winText(m), "["+got[0].Keys+" ") {
		t.Fatalf("in a window %v, its actions %+v:\n%s", m.inWindow(), got, winText(m))
	}
	for _, k := range []rune{'w', 'm', '+', '-', 'y', 'n', 'x', 'a'} {
		if n := sends(t, m, k); !n.inWindow() || len(fw.sent) != 0 || n.ui.compose != nil || n.lists.now.Selected() != "task:spec-review" {
			t.Errorf("%c acted: in a window %v, sent %q", k, n.inWindow(), fw.sent)
		}
	}
	if m = sends(t, m, 'v'); m.rd.top() == nil || m.rd.top().win || m.rd.top().ask.id != a.ID {
		t.Errorf("v: not the question's page:\n%s", screen(m))
	}
}

// Under 151 columns T opens the chat over the page at the question no card
// holds, its options in the panel, as before.
func TestOverThePageQuestionWithNoCardOpensTheChat(t *testing.T) {
	pinLocal(t)
	m, _ := boardShell(t, 150, 60, func(s *snapshot) { s.asks = noCardAsks(1, "") })
	i := slices.IndexFunc(m.inboxOpen(), func(c inboxCard) bool { return c.askID != "" })
	m = clickEntry(t, m, m.inboxOpen()[i].row.Key)
	if m.inWindow() || m.ui.compose == nil || !strings.Contains(chatCells(m), "choice-0") {
		t.Errorf("not the chat at the question:\n%s", screen(m))
	}
}

// The chat beside the page: the page with the keyboard, the chat with it, the
// older messages hidden, on the Board and on the Plan.
func TestBesideGoldens(t *testing.T) {
	for _, size := range [][2]int{{151, 45}, {190, 50}, {236, 60}} {
		m, _ := besideAsk(t, size[0], size[1], winAsk("coder", 3))
		m = step(t, m, tailMsg{events: masterSays(shellNow.Add(-time.Hour), 3, "a message of master")})
		m.paint = newPainter(th)
		for _, st := range []struct {
			name string
			keys []any
		}{{"page", nil}, {"typing", []any{'i', 'h', 'i'}}, {"plan", []any{kEsc, '2'}}} {
			m = keys(t, m, st.keys...)
			base := fmt.Sprintf("chat-beside-%s-%dx%d", st.name, size[0], size[1])
			checkGolden(t, base+".txt", m.grid().plain()+"\n")
			checkGolden(t, base+".ansi", m.View().Content+"\n")
		}
		m = keys(t, m, '1', 'i', kBackspce, kBackspce)
		m = keys(t, hideOlderTyped(t, m), kEsc)
		checkGolden(t, fmt.Sprintf("chat-beside-hidden-%dx%d.txt", size[0], size[1]), m.grid().plain()+"\n")
	}
}
