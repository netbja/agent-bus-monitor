package main

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/history"
)

// board-plan-chat-r3 §1.6, §7.3 (PR 8): the question panel above the input,
// long messages folded, the rows a click acts on highlighted.

// panelText is the panel's rows as drawn, nil when it is not.
func panelText(m Model) []string {
	r, ok := m.chatPanelRect(m.ui.compose)
	if !ok {
		return nil
	}
	return chatRows(m, r.Y, r.Y+r.H)
}

// clockAt pins the clock the panel's arming reads, m's panel just drawn; past
// moves it on. Set after the typing helpers, which run a clock of their own.
func clockAt(t *testing.T, m Model) (past func(time.Duration)) {
	t.Helper()
	old, at := inputClock, time.Unix(1_700_000_000, 0)
	inputClock = func() time.Time { return at }
	t.Cleanup(func() { inputClock = old })
	m.ui.compose.chat.panelAt = at
	return func(d time.Duration) { at = at.Add(d) }
}

// panelClick clicks the panel's row holding s and runs what it starts.
func panelClick(t *testing.T, m Model, s string) Model {
	t.Helper()
	r, ok := m.chatPanelRect(m.ui.compose)
	i := slices.IndexFunc(panelText(m), func(l string) bool { return strings.Contains(l, s) })
	if !ok || i < 0 {
		t.Fatalf("no %q in the panel:\n%s", s, screen(m))
	}
	next, cmd := m.Update(clickMsg(r.X+4, r.Y+i))
	return fireAnswer(t, next.(Model), []tea.Cmd{cmd})
}

// In master's thread the panel is the focused item's question, found by its
// ask, not the oldest one's; Ctrl+T moves it on, and with a focused item that
// is no question there is no panel.
func TestChatPanelIsTheFocusedItemsQuestion(t *testing.T) {
	cs := inboxCases()
	m := inboxShell(t, inboxCase{build: func(t *testing.T, s *snapshot, m *Model) {
		for i, q := range []string{"The oldest?", "The newer?"} {
			s.asks = append(s.asks, bus.Ask{ID: fmt.Sprintf("170000000050%d-0", i), From: "coder", Title: q, State: "open", CreatedAt: shellNow.Add(time.Duration(i-9) * time.Minute).UnixMilli(),
				Questions: []bus.AskQuestionState{{AskQuestion: bus.AskQuestion{ID: "q1", Question: q, Options: []bus.AskOption{{Label: "yes"}, {Label: "no"}}}}}})
		}
		cs[5].build(t, s, m) // and a merge
	}})
	for _, c := range []struct{ key, want string }{{"ask:1700000000501-0", "The newer?"}, {"ask:1700000000500-0", "The oldest?"}} {
		m = inboxFocusOn(t, m, c.key)
		p := strings.Join(panelText(m), "\n")
		if !strings.Contains(p, c.want) || strings.Count(p, "?") != 1 {
			t.Fatalf("focus %s: want the panel on %q:\n%s", c.key, c.want, p)
		}
	}
	for _, card := range m.inboxOpen() {
		if card.askID == "" {
			if m = inboxFocusOn(t, m, card.key); panelText(m) != nil {
				t.Fatalf("a %s has a question panel:\n%s", card.kind, strings.Join(panelText(m), "\n"))
			}
			return
		}
	}
	t.Fatal("fixture: no item but questions")
}

// Esc hides the panel only: nothing is sent, the question stays open, on the
// pending line and in the header's count. A second Esc closes the chat; Ctrl+R
// and Ctrl+T bring the panel back, and so does opening the chat again.
func TestChatPanelEscLeavesTheQuestionPending(t *testing.T) {
	m := inboxFocusOn(t, inboxShell(t, inboxCaseNamed(t, "an open ask")), "ask:1700000000500-0")
	fw := innerWriter(m.cfg.w).(*fakeWriter)
	count, open := m.headerData().strip, len(m.inboxOpen())
	if panelText(m) == nil || !strings.Contains(strings.Join(chatFoot(m), " "), "Esc later") {
		t.Fatalf("fixture: no panel, or its Esc is not named: %q", chatFoot(m))
	}
	hidden := keys(t, m, kEsc)
	if hidden.ui.compose == nil || panelText(hidden) != nil {
		t.Fatalf("Esc: want the chat open and the panel hidden:\n%s", screen(hidden))
	}
	if got := hidden.headerData().strip; got != count || len(hidden.inboxOpen()) != open || len(sentOf(fw)) != 0 {
		t.Errorf("Esc changed the count %+v to %+v, %d open to %d, or sent %q", count, got, open, len(hidden.inboxOpen()), sentOf(fw))
	}
	if _, n := pendingRow(paneText(hidden)); n != 1 {
		t.Errorf("the question left the pending line:\n%s", screen(hidden))
	}
	if !strings.Contains(strings.Join(chatFoot(hidden), " "), "Esc close") {
		t.Errorf("with the panel hidden Esc is still %q", chatFoot(hidden))
	}
	m = hidden // one chat, stepped on
	for _, back := range []any{kCtrlR, kCtrlT} {
		if m = keys(t, m, back); panelText(m) == nil {
			t.Errorf("%v does not bring the panel back:\n%s", back, screen(m))
		}
		m = keys(t, m, kEsc)
	}
	if m = keys(t, m, kEsc); m.ui.compose != nil {
		t.Fatal("Esc with the panel hidden does not close the chat")
	}
	if m = keys(t, m, 'T'); panelText(m) == nil {
		t.Errorf("the chat opened again hides the question still")
	}
}

// Esc in the panel (Decision) puts the question off the same way.
func TestChatPanelEscFromDecisionHidesIt(t *testing.T) {
	fw := &fakeWriter{}
	m := keys(t, decisionChat(t, fw, "mine"), kCtrlR, kDown, kEsc)
	if c := m.ui.compose; panelText(m) != nil || c == nil || c.focus != chatCompose || c.area.value() != "mine" || len(sentOf(fw)) != 0 {
		t.Fatalf("Esc in the panel: sent %q\n%s", sentOf(fw), screen(m))
	}
}

// Down on the empty input takes the panel, one option down, and sends
// nothing; Enter then answers. With a text in the input Down is the text's;
// Up stays the last message's; Enter alone answers nothing.
func TestChatPanelDownTakesTheKeyboard(t *testing.T) {
	fw := &fakeWriter{}
	m := keys(t, decisionChat(t, fw, ""), kDown)
	if c := m.ui.compose; c.focus != chatDecision || c.chat.pick != 1 || len(sentOf(fw)) != 0 {
		t.Fatalf("Down: state %v pick %d sent %q", c.focus, c.chat.pick, sentOf(fw))
	}
	m = decidePress(t, m, kEnter)
	if got := answersOf(fw); !slices.Equal(got, []string{"answer a1 qa All 253"}) {
		t.Fatalf("Enter sent %q", got)
	}
	for name, c := range map[string]struct {
		draft string
		key   any
	}{"down in a text": {"a draft", kDown}, "up": {"", kUp}, "enter": {"", kEnter}} {
		fw := &fakeWriter{}
		if m := decidePress(t, decisionChat(t, fw, c.draft), c.key); m.ui.compose.focus != chatCompose || len(answersOf(fw)) != 0 {
			t.Errorf("%s: state %v sent %q", name, m.ui.compose.focus, answersOf(fw))
		}
	}
}

// A typed-proof question, and one with no options, leave Down to the text.
func TestChatPanelDownLeavesOtherQuestions(t *testing.T) {
	free := chatAsk("a2", "coder", time.Now().Add(-time.Minute), "What should the notes say?")
	free.Questions[0].Options = nil
	for _, a := range []bus.Ask{free, chatAsk("ar", bus.RetroSender, time.Now().Add(-time.Minute), "apply the retro row?")} {
		fw := &fakeWriter{}
		m := answerChat(t, fw, a.From, a)
		if panelText(m) == nil {
			t.Fatalf("%s: no panel:\n%s", a.ID, screen(m))
		}
		if m = keys(t, m, kDown); m.ui.compose.focus != chatCompose || len(sentOf(fw)) != 0 {
			t.Errorf("%s: Down gave the panel the keyboard (state %v), sent %q", a.ID, m.ui.compose.focus, sentOf(fw))
		}
	}
}

// A click on an option is its answer, once, and the draft stays; a click on
// the panel's other rows gives it the keyboard; one in its first moments, a
// double click on the question before it, answers nothing.
func TestChatPanelClickAnswers(t *testing.T) {
	fw := &fakeWriter{}
	m := decisionChat(t, fw, "my draft")
	past := clockAt(t, m)
	if m = panelClick(t, m, "2. All 253"); len(sentOf(fw)) != 0 {
		t.Fatalf("a click as the panel appears sent %q", sentOf(fw))
	}
	past(panelArm)
	if m = panelClick(t, m, "Sample of 60 or all 253?"); m.ui.compose.focus != chatDecision || len(sentOf(fw)) != 0 {
		t.Fatalf("a click on the question: state %v sent %q", m.ui.compose.focus, sentOf(fw))
	}
	m = panelClick(t, m, "2. All 253")
	if got := sentOf(fw); !slices.Equal(got, []string{"answer a1 qa All 253"}) || m.ui.compose.area.value() != "my draft" {
		t.Fatalf("sent %q, draft %q", got, m.ui.compose.area.value())
	}
}

// A typed-proof question is never answered from the chat: a click on its
// option opens its page.
func TestChatPanelClickOnTypedProofOpensItsPage(t *testing.T) {
	fw := &fakeWriter{}
	m := answerChat(t, fw, bus.RetroSender, chatAsk("ar", bus.RetroSender, time.Now().Add(-time.Minute), "apply the retro row?"))
	past := clockAt(t, m)
	past(panelArm)
	m = panelClick(t, m, "2. All 253")
	if p := m.rd.top(); p == nil || p.kind != ovAsk || p.key != "ar" || len(sentOf(fw)) != 0 {
		t.Fatalf("page %+v, sent %q", p, sentOf(fw))
	}
}

// Ctrl+T goes to the agent's next question and wraps, in Compose and in the
// panel, where the keyboard stays; the answer goes to the one shown.
func TestChatPanelCtrlTIsTheNextQuestion(t *testing.T) {
	now := time.Now()
	fw := &fakeWriter{}
	open := func() Model {
		return answerChat(t, fw, "coder", chatAsk("a1", "coder", now.Add(-3*time.Minute), "the older?"), chatAsk("a2", "coder", now.Add(-time.Minute), "the newer?"))
	}
	shown := func(m Model) string { return strings.Join(panelText(m), "\n") }
	m := open()
	for i, want := range []string{"the newer?", "the older?", "the newer?"} {
		if i > 0 {
			m = keys(t, m, kCtrlT)
		}
		if !strings.Contains(shown(m), want) || m.ui.compose.focus != chatCompose {
			t.Fatalf("Ctrl+T %d: want %q:\n%s", i, want, shown(m))
		}
	}
	m = keys(t, open(), kCtrlR, kDown, kCtrlT)
	if c := m.ui.compose; c.focus != chatDecision || !strings.Contains(shown(m), "the older?") || c.chat.pick != 0 || len(sentOf(fw)) != 0 {
		t.Fatalf("Ctrl+T in the panel: state %v pick %d sent %q\n%s", c.focus, c.chat.pick, sentOf(fw), shown(m))
	}
	m = decidePress(t, m, kEnter)
	if got := answersOf(fw); !slices.Equal(got, []string{"answer a1 qa Sample of 60"}) {
		t.Fatalf("sent %q", got)
	}
}

// §7.4: the cleanup ask's questions are its own table's: no panel, and
// neither Down nor Ctrl+T gives one.
func TestChatPanelLeavesOutCleanupQuestions(t *testing.T) {
	a := chatAsk("ac", "coder", time.Now().Add(-time.Minute), "close the thread?")
	a.Questions[0].ID = cleanupQuestion + "1"
	fw := &fakeWriter{}
	m := answerChat(t, fw, "coder", a)
	if m = keys(t, m, kDown, kCtrlT); panelText(m) != nil || m.ui.compose.focus != chatCompose || len(sentOf(fw)) != 0 {
		t.Fatalf("a cleanup question's panel, or an answer %q:\n%s", sentOf(fw), screen(m))
	}
}

// More options than the pane has room for: the selected one is always in
// view, the title counts what is hidden, the thread keeps its rows, and what
// is not on screen is never answered.
func TestChatPanelTallerThanItsRoom(t *testing.T) {
	a := chatAsk("a1", "coder", time.Now().Add(-time.Minute), "Which one?")
	a.Questions[0].Options = nil
	for i := range 40 {
		a.Questions[0].Options = append(a.Questions[0].Options, bus.AskOption{Label: fmt.Sprintf("option-%02d", i+1), Description: "what it does"})
	}
	fw := &fakeWriter{}
	m := keys(t, answerChat(t, fw, "coder", a), kCtrlR)
	for i := range 40 {
		p := panelText(m)
		if !strings.Contains(strings.Join(p, "\n"), fmt.Sprintf("%s %d. option-%02d", GlyphPrompt, i+1, i+1)) {
			t.Fatalf("option %d selected is out of the panel:\n%s", i+1, strings.Join(p, "\n"))
		}
		if _, tr, _, _ := m.chatZones(m.ui.compose); tr.H < chatPanelThread-1 { // the pending line's row aside
			t.Fatalf("the panel leaves the thread %d rows", tr.H)
		}
		if up, down := strings.Contains(p[0], GlyphUp), strings.Contains(p[0], GlyphDownArrow); !up && !down {
			t.Fatalf("the title does not count what is hidden: %q", p[0])
		}
		m = keys(t, m, kDown)
	}
	for _, h := range []int{12, 14, 16, 20} {
		fw := &fakeWriter{}
		m := answerChat(t, fw, "coder", a)
		m = keys(t, step(t, m, tea.WindowSizeMsg{Width: 60, Height: h}), kCtrlR)
		drawn := panelText(m) != nil
		m = decidePress(t, m, kEnter)
		if sent := len(answersOf(fw)); sent > 0 && !drawn {
			t.Errorf("at 60x%d a question not on screen was answered", h)
		}
	}
}

// An agent's words reach the panel inert.
func TestChatPanelIsInert(t *testing.T) {
	a := chatAsk("a1", "coder", time.Now().Add(-time.Minute), "go\x1b]52;c;ZXZpbA==\x07 on\nnow?")
	a.Questions[0].Options[0].Label = "ye\x1b[2Js\nor so"
	a.Questions[0].Options[0].Description = "it\x1b]52;c;ZXZpbA==\x07 runs"
	m := answerChat(t, &fakeWriter{}, "coder", a)
	if v := m.View().Content; panelText(m) == nil || strings.Contains(v, "\x1b]52") || strings.Contains(v, "\x1b[2J") || strings.Contains(v, "\x07") {
		t.Fatalf("an escape reached the terminal:\n%s", screen(m))
	}
	if p := strings.Join(panelText(m), "\n"); !strings.Contains(p, "s or so") || !strings.Contains(p, " on now?") {
		t.Fatalf("a newline in the agent's words is not a space:\n%s", p)
	}
}

// The agent's status is right over the input's box, and the box's rule says
// nothing of it (busmon-chat-simple-design §5).
func TestChatStatusIsOverTheInput(t *testing.T) {
	m := openChat(t, chatShell(t, 140, 45, &fakeWriter{}, t.TempDir()), "coder")
	_, _, ruleY, in := m.chatZones(m.ui.compose)
	if over := chatRows(m, ruleY-1, ruleY)[0]; !strings.HasPrefix(strings.TrimSpace(over), "● ● ●  ") {
		t.Errorf("no status over the input: %q", over)
	}
	for _, y := range []int{ruleY, in.Y + in.H + 1} {
		if row := chatRows(m, y, y+1)[0]; strings.Contains(row, "● ●") {
			t.Errorf("row %d says the status too: %q", y, row)
		}
	}
}

// foldChat is coder's chat on a message of n lines and a short one.
func foldChat(t *testing.T, from string, n int) Model {
	t.Helper()
	var b strings.Builder
	for i := range n {
		fmt.Fprintf(&b, "- item-%02d\n", i+1)
	}
	to := map[string]string{"coder": "charlie", "charlie": "coder"}[from]
	dir := t.TempDir()
	now := time.Now()
	writeArchive(t, dir,
		history.Entry{Stream: "cmd", ID: histID(now.Add(-3 * time.Minute)), F: map[string]string{"from": from, "target": to, "type": "reply", "command": b.String()}},
		history.Entry{Stream: "cmd", ID: histID(now.Add(-2 * time.Minute)), F: map[string]string{"from": "coder", "target": "charlie", "type": "reply", "command": "short"}},
	)
	return openChat(t, chatShell(t, 140, 60, &fakeWriter{}, dir), "coder")
}

// A long message, an agent's or the person's, shows its first lines and
// "▸ n more lines", which add up; a click on any of its rows, or Enter on it
// in History, unfolds it and folds it back. A short one is whole.
func TestChatLongMessageFolds(t *testing.T) {
	const n = 30
	more := fmt.Sprintf("%s %d more lines", GlyphCardFocus, n-chatFoldShow)
	items := func(m Model) int { return strings.Count(threadRows(m), "item-") }
	for _, from := range []string{"coder", "charlie"} {
		m := foldChat(t, from, n)
		if !strings.Contains(threadRows(m), more) || items(m) != chatFoldShow {
			t.Fatalf("%s: %d items and no %q:\n%s", from, items(m), more, threadRows(m))
		}
		for _, on := range []string{"item-02", more} {
			w := clickText(t, m, on)
			if items(w) != n || strings.Contains(threadRows(w), "more lines") {
				t.Fatalf("%s: a click on %q shows %d of %d", from, on, items(w), n)
			}
			if w = clickText(t, w, "item-09"); items(w) != chatFoldShow {
				t.Fatalf("%s: a second click shows %d", from, items(w))
			}
		}
		w := keys(t, clickText(t, m, "item-02"), kEnter) // unfolded by the click, folded by Enter
		if items(w) != chatFoldShow || w.ui.compose.focus != chatHistory {
			t.Fatalf("%s: Enter in History shows %d", from, items(w))
		}
		if w = keys(t, w, kEnter); items(w) != n {
			t.Fatalf("%s: Enter again shows %d", from, items(w))
		}
	}
	for _, c := range []struct{ n, shown int }{{chatFoldOver, chatFoldOver}, {chatFoldOver + 1, chatFoldShow}} {
		if m := foldChat(t, "coder", c.n); items(m) != c.shown || strings.Contains(threadRows(m), "more lines") != (c.shown < c.n) {
			t.Errorf("a message of %d lines shows %d, want %d", c.n, items(m), c.shown)
		}
	}
}

// The row a click acts on is highlighted under the pointer: a long message's,
// a report's, a question's, an option's. A short message's is not, nor any
// row while a dialog is over the chat; the screen is drawn again only when
// the row changes.
func TestChatHoverHighlightsClickableRows(t *testing.T) {
	lit := func(m Model, y int) bool {
		_, tr, _, _ := m.chatZones(m.ui.compose)
		return m.grid().at(tr.X+3, y).st.Selected
	}
	move := func(m Model, x, y int) (Model, bool) {
		redraw, _ := m.hoverMove(tea.Mouse{X: x, Y: y})
		return m, redraw
	}
	m := foldChat(t, "coder", 30)
	x, y := textAt(t, m, "item-02")
	on, redraw := move(m, x, y)
	if !redraw || !lit(on, y) || lit(on, y+1) {
		t.Fatalf("a long message's row: redraw %v, lit %v, the next one %v", redraw, lit(on, y), lit(on, y+1))
	}
	if _, redraw = move(on, x+1, y); redraw {
		t.Error("a move inside the row draws the screen again")
	}
	sx, sy := textAt(t, m, "short")
	if off, redraw := move(on, sx, sy); !redraw || lit(off, sy) || lit(off, y) {
		t.Errorf("a short message is highlighted, or the row left still is")
	}
	d := decisionChat(t, &fakeWriter{}, "")
	r, _ := d.chatPanelRect(d.ui.compose)
	for i, l := range panelText(d) {
		n, _ := move(d, r.X+3, r.Y+i)
		if want := strings.Contains(l, "Sample of 60  ") || strings.Contains(l, "2. All 253"); lit(n, r.Y+i) != want {
			t.Errorf("the panel's row %q lit %v, want %v", l, !want, want)
		}
	}
	n, _ := move(d, r.X+3, r.Y+2)
	n.ui.dialog = &confirmDialog{}
	if n.chatHoverRow() != -1 {
		t.Error("a row is highlighted under a dialog")
	}
}

// Q2 A: a code block has its own background across the width, inline code its
// own colour, bold stays bold.
func TestMarkdownCodeStyles(t *testing.T) {
	ls := renderMarkdown("a `word` and **bold**\n```\nx := 1\n\ny\n```", 20)
	role := func(l Line, s string) Seg {
		for _, g := range l {
			if strings.Contains(g.Text, s) {
				return g
			}
		}
		t.Fatalf("no %q in %+v", s, l)
		return Seg{}
	}
	if g := role(ls[0], "word"); g.Role != RoleCode || g.Block != BlockNone {
		t.Errorf("inline code %+v", g)
	}
	if g := role(ls[0], "bold"); !g.Bold {
		t.Errorf("bold %+v", g)
	}
	if len(ls) != 4 {
		t.Fatalf("%d lines, want 4", len(ls))
	}
	for _, l := range ls[1:] {
		if l.Width() != 20 || l[0].Block != BlockCode {
			t.Errorf("a code row %+v is not on the code's background across the width", l)
		}
	}
}

// A question put off is shown again when the chat is opened again, however
// it is opened.
func TestChatPanelIsBackWhenTheChatReopens(t *testing.T) {
	m := decisionChat(t, &fakeWriter{}, "")
	if m = keys(t, m, kEsc); panelText(m) != nil {
		t.Fatalf("fixture: Esc left the panel:\n%s", screen(m))
	}
	if m = openChat(t, closeChat(t, m), "coder"); panelText(m) == nil {
		t.Fatalf("the question put off stays hidden in the chat opened again:\n%s", screen(m))
	}
}

// The person's lines share their row with the time, whose width varies with
// chat.timestamps' words; they still wrap at one width, so a thread asks the
// Markdown cache for no more widths than it keeps: drawn again, nothing is
// rendered again.
func TestChatThreadIsDrawnAgainFromTheCache(t *testing.T) {
	now := time.Now()
	dir := t.TempDir()
	var es []history.Entry
	for i, ago := range []time.Duration{70 * time.Hour, 50 * time.Hour, 26 * time.Hour, 3 * time.Hour, time.Minute} { // each its own words for the time
		for j, from := range []string{"charlie", "coder"} {
			to := map[string]string{"coder": "charlie", "charlie": "coder"}[from]
			es = append(es, history.Entry{Stream: "cmd", ID: histID(now.Add(-ago + time.Duration(j)*time.Second)), F: map[string]string{"from": from, "target": to, "type": "reply", "command": fmt.Sprintf("line %d of %s", i, from)}})
		}
	}
	writeArchive(t, dir, es...)
	m := chatShell(t, 140, 60, &fakeWriter{}, dir)
	m.cfg.settings.ChatTimestamps = "relative"
	m = openChat(t, m, "coder")
	if n := strings.Count(threadRows(m), "line "); n < 8 {
		t.Fatalf("fixture: %d of the 10 lines drawn:\n%s", n, threadRows(m))
	}
	before := m.cache.mdRenders
	m.ui.compose.chat.dirty = true
	m.layoutCompose()
	if d := m.cache.mdRenders - before; d != 0 {
		t.Errorf("the thread drawn again renders %d messages again", d)
	}
}

// The click guard counts from the moment the panel is seen: a question long
// pending in a window too short for its panel is not answered by the first
// click once the window grows, nor one under a page that covered the chat.
func TestChatPanelClickGuardStartsWhenItIsSeen(t *testing.T) {
	fw := &fakeWriter{}
	m := decisionChat(t, fw, "")
	past := clockAt(t, m)
	past(time.Hour)
	m = step(t, m, tea.WindowSizeMsg{Width: 140, Height: 14})
	if panelText(m) != nil {
		t.Fatalf("fixture: the short window still has the panel:\n%s", screen(m))
	}
	past(time.Hour)
	m = step(t, m, tea.WindowSizeMsg{Width: 140, Height: 45})
	if m = panelClick(t, m, "2. All 253"); len(sentOf(fw)) != 0 {
		t.Fatalf("the first click after the window grew sent %q", sentOf(fw))
	}
	past(panelArm)
	c := m.ui.compose
	m.chatSuspend(awayPage)
	past(time.Hour)
	m = step(t, m, fadeMsg(m.now)) // an update with nothing over the screen brings the chat back
	if m.ui.compose != c || panelText(m) == nil {
		t.Fatalf("fixture: the chat did not come back:\n%s", screen(m))
	}
	if m = panelClick(t, m, "2. All 253"); len(sentOf(fw)) != 0 {
		t.Fatalf("the first click after the chat came back sent %q", sentOf(fw))
	}
	past(panelArm)
	if m = panelClick(t, m, "2. All 253"); len(answersOf(fw)) != 1 {
		t.Fatalf("a click past the guard sent %q", sentOf(fw))
	}
}

// Every path to the panel leaves a cleanup question out: none makes it the
// held one, and nothing is sent. Ctrl+R and Enter in History open its page.
func TestChatNoPathHoldsACleanupQuestion(t *testing.T) {
	for _, agent := range []string{"coder", "master"} {
		for name, c := range map[string]struct {
			act  func(Model) Model
			page bool
		}{
			"ctrl+r": {func(m Model) Model { return keys(t, m, kCtrlR) }, true},
			"tab":    {func(m Model) Model { return keys(t, m, kTab, kTab) }, false},
			"down":   {func(m Model) Model { return keys(t, m, kDown) }, false},
			"ctrl+t": {func(m Model) Model { return keys(t, m, kCtrlT) }, false},
			"click":  {func(m Model) Model { return clickText(t, m, "close the thread?") }, false},
			"history enter": {func(m Model) Model {
				return keys(t, clickText(t, m, "close the thread?"), kEnter)
			}, true},
		} {
			a := chatAsk("ac", agent, time.Now().Add(-time.Minute), "close the thread?")
			a.Questions[0].ID = cleanupQuestion + "1"
			fw := &fakeWriter{}
			m := answerChat(t, fw, agent, a)
			if agent == "master" {
				m = inboxFocusOn(t, m, "ask:ac")
			}
			ch := m.ui.compose.chat
			m = c.act(m)
			if ch.decide != "" || len(sentOf(fw)) != 0 || m.ui.compose != nil && m.ui.compose.focus == chatDecision {
				t.Errorf("%s in %s's thread: held %q, sent %q", name, agent, ch.decide, sentOf(fw))
			}
			p := m.rd.top()
			opened := p != nil && p.kind == ovAsk && p.key == "ac"
			if agent == "master" { // master's cleanup ask: its page is the table (cleanup.go)
				opened = p == nil && m.ui.cleanup != nil
			}
			if c.page != opened {
				t.Errorf("%s in %s's thread: page %+v, table %v, want it open %v", name, agent, p, m.ui.cleanup, c.page)
			}
			if name == "tab" && m.ui.compose.focus != chatCompose { // skipped: the cycle goes on
				t.Errorf("Tab in %s's thread stops on state %v", agent, m.ui.compose.focus)
			}
			if !c.page {
				if m = decidePress(t, m, kEnter); len(answersOf(fw)) != 0 {
					t.Errorf("%s then Enter in %s's thread sent %q", name, agent, sentOf(fw))
				}
			}
		}
	}
}

// The one opener refuses a cleanup question itself, whoever calls it.
func TestChatOpenDecisionRefusesACleanupQuestion(t *testing.T) {
	a := chatAsk("ac", "coder", time.Now().Add(-time.Minute), "close the thread?")
	a.Questions[0].ID = cleanupQuestion + "1"
	m := answerChat(t, &fakeWriter{}, "coder", a)
	c := m.ui.compose
	qs := m.chatQuestions(c.chat)
	if len(qs) != 1 {
		t.Fatalf("fixture: %d questions", len(qs))
	}
	if m.chatOpenDecision(c, qs[0], chatCompose); c.focus != chatCompose || c.chat.decide != "" {
		t.Fatalf("held: state %v, %q", c.focus, c.chat.decide)
	}
}

// Scrolled up inside a long message, the first row stays where it is at
// every relayout after the panel came, and after it went.
func TestChatPanelKeepsTheReadingRowAcrossRelayouts(t *testing.T) {
	m := clickText(t, foldChat(t, "coder", 120), "item-02")
	c := m.ui.compose
	m.chatScrollBy(c, 30)
	m.chatLayout(c)
	first := func(m Model) string { return strings.TrimSpace(strings.SplitN(threadRows(m), "\n", 2)[0]) }
	want := first(m)
	if !strings.Contains(want, "item-") {
		t.Fatalf("fixture: the first row is %q", want)
	}
	a, b := chatAsk("a1", "coder", time.Now(), "ship it?"), chatAsk("a2", "coder", time.Now().Add(time.Second), "and this?")
	for _, s := range []struct {
		name string
		asks []bus.Ask
	}{{"a question", []bus.Ask{a}}, {"a second", []bus.Ask{a, b}}, {"one left", []bus.Ask{b}}, {"none", nil}, {"one again", []bus.Ask{a}}, {"none again", nil}} {
		m = withAsks(t, m, s.asks...)
		if (panelText(m) != nil) != (len(s.asks) > 0) {
			t.Fatalf("%s: fixture: panel %v", s.name, panelText(m))
		}
		for range 2 { // the poll's relayout, then one more
			if got := first(m); got != want {
				t.Fatalf("%s: the first row went from %q to %q", s.name, want, got)
			}
			c.chat.dirty = true
			m.layoutCompose()
		}
	}
}

// An answered promotion or plan draft whose answer is in the thread is drawn
// once: its question with the answer, no cleared line beside it.
func TestChatAnsweredPromotionAndDraftDrawnOnce(t *testing.T) {
	at := shellNow.Add(-5 * time.Minute)
	for _, kind := range []string{"promote", "draft"} {
		id := histID(at)
		a := bus.Ask{ID: id, From: "master", Title: "the-title", State: "answered", CreatedAt: at.UnixMilli(), Questions: []bus.AskQuestionState{{
			AskQuestion: bus.AskQuestion{ID: "q1", Question: "the-question?", Options: []bus.AskOption{{Label: "yes-word"}, {Label: "no"}}},
			Answer:      &bus.AskAnswer{Choice: "yes-word", By: "charlie", At: at.Add(time.Minute).UnixMilli()}}}}
		if kind == "promote" {
			a.Questions[0].ID = bus.PromoteQID(strings.Repeat("b", 40))
		}
		m := chatShell(t, 150, 45, &fakeWriter{}, t.TempDir())
		s := takeSnapshot(bnShared(t), shellNow)
		s.asks = []bus.Ask{a}
		if kind == "draft" {
			s.planState.draft.has, s.planState.draft.rec.Ask = true, id
		}
		m = openChat(t, step(t, m, pollMsg{snap: s, at: shellNow}), "master")
		if got := m.inboxAskCleared(a).kind; got != kind {
			t.Fatalf("fixture: the ask is a %q, want %q", got, kind)
		}
		m = step(t, m, tailMsg{events: []bus.Event{{ID: histID(at.Add(time.Minute)), Kind: "cmd", Type: bus.CmdReply, From: "charlie", Target: "master",
			Ref: id, QID: a.Questions[0].ID, Said: "yes-word", Message: "Answer: yes-word"}}})
		rows := threadRows(m)
		if strings.Count(rows, "yes-word") != 1 || strings.Count(rows, "the-question?") != 1 || !strings.Contains(rows, "↳ charlie?") || strings.Contains(rows, GlyphDone+" "+kind) {
			t.Errorf("%s: want its question and its answer once:\n%s", kind, rows)
		}
	}
}
