package main

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/plan"
)

// winAsk is an open ask on spec-review with n options.
func winAsk(from string, n int) bus.Ask {
	q := bus.AskQuestion{ID: "q1", Header: "Way", Question: "Which way now?"}
	for i := range n {
		q.Options = append(q.Options, bus.AskOption{Label: fmt.Sprintf("way-%d", i+1), Recommended: i == 0})
	}
	return bus.Ask{ID: msID(shellNow.Add(-time.Minute)), From: from, Title: "which way?", Task: "spec-review", State: "open",
		CreatedAt: shellNow.Add(-time.Minute).UnixMilli(), Questions: []bus.AskQuestionState{{AskQuestion: q}}}
}

// winShell is a Board with a on spec-review, that card's window open, and what
// was sent.
func winShell(t *testing.T, w, h int, a bus.Ask, edit func(*snapshot)) (Model, *fakeWriter) {
	t.Helper()
	pinLocal(t)
	m, fw := boardShell(t, w, h, func(s *snapshot) {
		s.asks = []bus.Ask{a}
		if edit != nil {
			edit(s)
		}
	})
	if !m.selectCardKey("task:spec-review") {
		t.Fatal("fixture: no card spec-review")
	}
	m = keys(t, m, kEnter)
	if p := m.rd.top(); p == nil || !p.win || p.kind != ovAsk {
		t.Fatalf("fixture: enter opened %+v", p)
	}
	return m, fw
}

// winText is the top window as drawn.
func winText(m Model) string {
	g, r, out := m.grid(), m.readerRect(), []string{}
	for y := r.Y; y < r.Y+r.H; y++ {
		out = append(out, g.textIn(Rect{r.X, y, r.W, 1}))
	}
	return strings.Join(out, "\n")
}

// winClick clicks the first cell of text in the window.
func winClick(t *testing.T, m Model, text string) (Model, tea.Cmd) {
	t.Helper()
	r := m.readerRect()
	for i, l := range strings.Split(winText(m), "\n") {
		if at := strings.Index(l, text); at >= 0 {
			return clickCmd(t, m, r.X+Width(l[:at]), r.Y+i)
		}
	}
	t.Fatalf("no %q in the window:\n%s", text, winText(m))
	return m, nil
}

// pressEnter presses enter and runs what it returns.
func pressEnter(t *testing.T, m Model) Model {
	t.Helper()
	m, cmd := pressCmd(t, m, kEnter)
	return run(t, m, cmd)
}

// A question's window opens with no option chosen, the recommended one
// neither; a digit, an arrow, o or a click only chooses; enter sends it, once.
func TestWindowChoosesThenSends(t *testing.T) {
	for _, c := range []struct {
		name string
		how  func(*testing.T, Model) (Model, tea.Cmd)
		want string // "": the free answer's window
	}{
		{"digit", func(t *testing.T, m Model) (Model, tea.Cmd) { return pressCmd(t, m, '2') }, "way-2"},
		{"down", func(t *testing.T, m Model) (Model, tea.Cmd) { return pressCmd(t, m, kDown) }, "way-1"},
		{"up", func(t *testing.T, m Model) (Model, tea.Cmd) { return pressCmd(t, m, kUp) }, "way-1"},
		{"click", func(t *testing.T, m Model) (Model, tea.Cmd) { return winClick(t, m, "way-3") }, "way-3"},
		{"other", func(t *testing.T, m Model) (Model, tea.Cmd) { return pressCmd(t, m, 'o') }, ""},
		{"other's digit", func(t *testing.T, m Model) (Model, tea.Cmd) { return pressCmd(t, m, '4') }, ""},
		{"end", func(t *testing.T, m Model) (Model, tea.Cmd) { return pressCmd(t, m, tea.Key{Code: tea.KeyEnd}) }, ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			m, fw := winShell(t, 160, 45, winAsk("coder", 3), nil)
			if m.rd.top().ask.opt != noOption || strings.Contains(winText(m), GlyphSelect) {
				t.Fatalf("an option is chosen when it opens:\n%s", winText(m))
			}
			for range 12 {
				m = pressEnter(t, m)
			}
			m, cmd := c.how(t, m)
			if cmd != nil || len(fw.sent) != 0 || !m.inWindow() || m.ui.compose != nil {
				t.Fatalf("choosing did more: command %v, sent %q", cmd != nil, fw.sent)
			}
			if n := strings.Count(winText(m), GlyphSelect); n != 1 {
				t.Fatalf("%d options are drawn chosen, want one:\n%s", n, winText(m))
			}
			m = pressEnter(t, m)
			if c.want == "" {
				if len(fw.sent) != 0 || m.ui.compose == nil || m.ui.compose.kind != composeAnswer {
					t.Fatalf("enter on Other: sent %q, compose %v", fw.sent, m.ui.compose != nil)
				}
				return
			}
			m = pressEnter(t, m) // a second enter
			if len(fw.sent) != 1 || !strings.HasSuffix(fw.sent[0], " q1 "+c.want) {
				t.Errorf("sent %q, want one answer %s", fw.sent, c.want)
			}
		})
	}
}

// A digit past the options, and one with Alt (Esc and a key in one write),
// choose nothing; Alt+Enter sends nothing.
func TestWindowRefusesKeysThatAreNone(t *testing.T) {
	m, fw := winShell(t, 160, 45, winAsk("coder", 2), nil)
	m = keys(t, m, '7')
	if m.rd.top().ask.opt != noOption || m.ui.flash == "" {
		t.Errorf("7 of 3: option %d, flash %q", m.rd.top().ask.opt, m.ui.flash)
	}
	m = keys(t, m, tea.Key{Code: '2', Mod: tea.ModAlt})
	if m.rd.top().ask.opt != noOption {
		t.Error("Alt+2 chose an option")
	}
	m = keys(t, m, '2')
	m, cmd := pressCmd(t, m, tea.Key{Code: tea.KeyEnter, Mod: tea.ModAlt})
	if m = run(t, m, cmd); len(fw.sent) != 0 {
		t.Errorf("Alt+Enter sent %q", fw.sent)
	}
	m = keys(t, m, '3', tea.Key{Code: tea.KeyF2}) // no tab, no other page
	if m.ui.tab != PanelNow || !m.inWindow() {
		t.Errorf("a digit left the window or the tab: tab %v", m.ui.tab)
	}
}

// The next question, and an ask that replaced this one, start with no option.
func TestWindowNextQuestionStartsUnchosen(t *testing.T) {
	a := winAsk("coder", 2)
	second := a.Questions[0]
	second.ID, second.Question = "q2", "And then?"
	a.Questions = append(a.Questions, second)
	m, fw := winShell(t, 160, 45, a, nil)
	fw.left = 1
	m = pressEnter(t, keys(t, m, '1'))
	if p := m.rd.top(); p == nil || p.ask.q != 1 || p.ask.opt != noOption {
		t.Fatalf("after the first answer: %+v", p)
	}
	for range 3 {
		m = pressEnter(t, m)
	}
	if len(fw.sent) != 1 {
		t.Errorf("enter held answered the next question: %q", fw.sent)
	}
	m = keys(t, m, '1', tea.Key{Code: tea.KeyRight})
	if p := m.rd.top(); p.ask.q != 0 || p.ask.opt != noOption {
		t.Errorf("another question starts at option %d", p.ask.opt)
	}

	old := winAsk("coder", 2)
	m, fw = winShell(t, 160, 45, old, nil)
	m = keys(t, m, '2')
	next := winAsk("coder", 2)
	next.ID = msID(shellNow)
	next.Questions[0].Question = "Which way after all?"
	old.State, old.ReplacedBy = "replaced", next.ID
	s := m.snap
	s.asks = []bus.Ask{old, next}
	m = step(t, m, pollMsg{snap: s, at: shellNow.Add(time.Second)})
	if m = pressEnter(t, m); len(fw.sent) != 0 || !strings.Contains(winText(m), "after all?") {
		t.Errorf("enter answered the question that took its place: %q\n%s", fw.sent, winText(m))
	}
}

// Only what the screen draws now is answered: not a window a resize clips,
// nor one with something over it, whichever way the send comes.
func TestWindowClippedAnswersNothing(t *testing.T) {
	clipped := 0
	for h := 3; h <= 45; h++ {
		m, fw := winShell(t, 160, 45, winAsk("coder", 3), nil)
		m = step(t, keys(t, m, '2'), tea.WindowSizeMsg{Width: 160, Height: h})
		text := m.grid().plain()
		whole := true
		for _, want := range []string{"Which way now?", "1. way-1", "2. way-2", "3. way-3", "4. Other"} {
			whole = whole && strings.Contains(text, want)
		}
		m = pressEnter(t, m)
		if !whole {
			clipped++
		}
		if !whole && len(fw.sent) != 0 {
			t.Errorf("%d rows: sent %q, the screen was\n%s", h, fw.sent, text)
		}
		if !whole && h > 5 && m.inWindow() && !strings.Contains(m.ui.flash, "not sent") {
			t.Errorf("%d rows: nothing says why: %q", h, m.ui.flash)
		}
		if h == 45 && len(fw.sent) != 1 {
			t.Errorf("whole: sent %q", fw.sent)
		}
		m = step(t, m, tea.WindowSizeMsg{Width: 160, Height: 45})
		if n := len(fw.sent); !whole && n != 0 {
			t.Errorf("%d rows: large again sent %q", h, fw.sent)
		}
	}
	if clipped < 5 {
		t.Fatalf("fixture: %d sizes clip the window", clipped)
	}
	m, fw := winShell(t, 160, 45, winAsk("coder", 3), nil)
	m = keys(t, m, '2')
	m.ui.about = &aboutModal{} // anything drawn over it
	if m.windowDrawn() {
		t.Error("a window under another is said drawn")
	}
	m.ui.about = nil
	m = step(t, m, tea.WindowSizeMsg{Width: 160, Height: 12}) // a send that waited for the pause's answer
	if m = run(t, m, m.replay(pauseRetry{kind: retryAnswer, opt: 1})); len(fw.sent) != 0 {
		t.Errorf("the send after a pause: %q from a clipped window", fw.sent)
	}
}

// A long context is cut, and says so: the question and every option stay on
// screen, and are answered.
func TestWindowCutsALongContext(t *testing.T) {
	a := winAsk("coder", 3)
	var ctx []string
	for i := range 90 {
		ctx = append(ctx, fmt.Sprintf("- context line %d", i))
	}
	a.Questions[0].Context = strings.Join(ctx, "\n")
	m, fw := winShell(t, 160, 45, a, nil)
	text := winText(m)
	for _, want := range []string{"Which way now?", "context line 0", "of context: v reads them", "1. way-1", "4. Other"} {
		if !strings.Contains(text, want) {
			t.Errorf("no %q in\n%s", want, text)
		}
	}
	if m = pressEnter(t, keys(t, m, '3')); len(fw.sent) != 1 {
		t.Errorf("sent %q", fw.sent)
	}
}

// A retro question is answered by the letter typed, y, n or x, then enter; a
// digit, an arrow and a click choose nothing.
func TestWindowRetroIsTyped(t *testing.T) {
	a := winAsk(bus.RetroSender, 0)
	a.Questions[0].Options = []bus.AskOption{{Label: "yes", Recommended: true}, {Label: "no"}, {Label: "later"}}
	m, fw := winShell(t, 160, 45, a, nil)
	for _, k := range []any{'1', '2', kDown, kUp, 'o', tea.Key{Code: tea.KeyHome}, tea.Key{Code: tea.KeyEnd}} {
		m = pressEnter(t, keys(t, m, k))
		if m.rd.top().ask.opt != noOption || len(fw.sent) != 0 || m.ui.compose != nil {
			t.Fatalf("%v chose option %d, sent %q", k, m.rd.top().ask.opt, fw.sent)
		}
	}
	if m, _ = winClick(t, m, "2. no"); m.rd.top().ask.opt != noOption {
		t.Fatal("a click chose an option")
	}
	for i, k := range []rune{'y', 'n', 'x'} {
		if m = keys(t, m, k); m.rd.top().ask.opt != i || len(fw.sent) != 0 {
			t.Fatalf("%c: option %d, sent %q", k, m.rd.top().ask.opt, fw.sent)
		}
	}
	if m = pressEnter(t, keys(t, m, 'n')); len(fw.sent) != 1 || !strings.HasSuffix(fw.sent[0], " no") {
		t.Errorf("n then enter sent %q", fw.sent)
	}
	// y on the card opens the same window, yes chosen, and sends nothing
	m, fw = winShell(t, 160, 45, a, nil)
	m = keys(t, m, kEsc, 'y')
	if p := m.rd.top(); p == nil || !p.win || p.ask.opt != 0 || len(fw.sent) != 0 {
		t.Errorf("y on the card: %+v, sent %q", p, fw.sent)
	}
}

// Esc or a click outside closes the window and keeps the free answer's draft,
// which the window shows when it opens again.
func TestWindowKeepsTheDraft(t *testing.T) {
	for _, how := range []string{"esc", "outside", "outside the answer"} {
		m, fw := winShell(t, 160, 45, winAsk("coder", 2), nil)
		m = typeText(t, keys(t, m, 'o', kEnter), "neither of them")
		switch how {
		case "esc":
			m = keys(t, m, kEsc)
			if !m.inWindow() || !strings.Contains(winText(m), "neither of them") {
				t.Fatalf("%s: the window lacks the draft:\n%s", how, winText(m))
			}
			m = keys(t, m, kEsc)
		case "outside":
			m, _ = clickCmd(t, keys(t, m, kEsc), 150, 0)
		default:
			m, _ = clickCmd(t, m, 150, 0)
		}
		if m.rd.open() || m.ui.compose != nil || len(fw.sent) != 0 || m.ui.line != lineNone {
			t.Fatalf("%s: page %v, compose %v, sent %q", how, m.rd.open(), m.ui.compose != nil, fw.sent)
		}
		if m = keys(t, m, kEnter); !strings.Contains(winText(m), "neither of them") {
			t.Errorf("%s: opened again without the draft:\n%s", how, winText(m))
		}
	}
}

// A click outside only closes the window: what is under it does not act.
func TestWindowClickOutsideOnlyCloses(t *testing.T) {
	m, _ := winShell(t, 160, 45, winAsk("coder", 2), nil)
	x, y := m.layout.Lower.X+18, m.layout.Lower.Y // the Plan's tab
	m, cmd := clickCmd(t, m, x, y)
	if m.rd.open() || m.ui.tab != PanelNow || cmd != nil {
		t.Errorf("page %v, tab %v, command %v", m.rd.open(), m.ui.tab, cmd != nil)
	}
	if n, _ := clickCmd(t, m, x, y); n.ui.tab == PanelNow {
		t.Error("fixture: that cell is no tab")
	}
}

// The window's buttons are the actions What to do lists for the card, each
// once, by key and by click, on that card.
func TestWindowActsAreTheCards(t *testing.T) {
	m, _ := boardShell(t, 160, 50, func(s *snapshot) { blockedCard(s, "stuck", "docs", "blocked", time.Hour) })
	for _, key := range []string{"task:stuck", "task:spec-review", "task:busmon-charm-b"} {
		if !m.selectCardKey(key) {
			t.Fatalf("no card %s", key)
		}
		m.refresh()
		want := []string{}
		for _, b := range m.boardTodo() {
			want = append(want, b.Keys)
		}
		m = keys(t, m, kEnter)
		text, n := winText(m), 0
		for _, k := range want {
			if strings.Count(text, "["+k+" ") != 1 {
				t.Errorf("%s: %q is not one button of\n%s", key, k, text)
			}
			n++
		}
		if got := len(m.rd.top().btns); got != n || n == 0 {
			t.Errorf("%s: %d buttons, want %d", key, got, n)
		}
		byKey := keys(t, m, 'v')
		if p := byKey.rd.top(); p == nil || p.win {
			t.Errorf("%s: v opened %+v, want the whole page", key, p)
		}
		byKey.closeReader()
		m = keys(t, m, kEnter)
		if m, _ = winClick(t, m, "v page"); m.rd.top() == nil || m.rd.top().win {
			t.Errorf("%s: a click on v page opened %+v", key, m.rd.top())
		}
		m.closeReader()
	}
}

// The window says what a card is: title, id, group, owner, state, why it waits.
func TestWindowNamesTheCard(t *testing.T) {
	m, _ := boardShell(t, 160, 50, func(s *snapshot) {
		reviewCard(s, "net-1", time.Hour)
		s.planState = planState{loaded: true, file: plan.File{Plan: "v9", Groups: []plan.Group{{ID: "g1", Title: "The sandbox"}}},
			rows: []plan.Row{{Task: plan.Task{ID: "p7", Title: "Network for the reviewers", Board: "net-1", Group: "g1"}}}}
	})
	if !m.selectCardKey("task:net-1") {
		t.Fatal("no card net-1")
	}
	if g := m.grid().plain(); !strings.Contains(g, " Network for the review") {
		t.Errorf("the card has not its plan's title:\n%s", g)
	}
	text := winText(keys(t, m, kEnter))
	for _, want := range []string{"Network for the reviewers", "net-1", "The sandbox", "coder", "review", "What it waits for"} {
		if !strings.Contains(text, want) {
			t.Errorf("no %q in\n%s", want, text)
		}
	}
}

// A card that leaves the Board closes its window; no key reaches another card.
func TestWindowOfACardThatLeft(t *testing.T) {
	m, poll := selKeyShell(t, func(s *snapshot) { reviewCard(s, "zzz", time.Hour) })
	m.selectCardKey("task:zzz")
	m = poll(keys(t, m, kEnter), nil)
	if m.rd.open() {
		t.Fatalf("the window stays: %+v", m.rd.top())
	}
	if !strings.Contains(m.ui.flash, "left the board") {
		t.Errorf("flash %q", m.ui.flash)
	}
}

// T in a window goes to the entry after the window's card's, wherever T last went.
func TestWindowNextFollowsItsCard(t *testing.T) {
	m, fw := winShell(t, 160, 45, winAsk("coder", 2), nil)
	cards := m.inboxOpen()
	at := slices.IndexFunc(cards, func(c inboxCard) bool { return c.row.Key == "task:spec-review" })
	if at < 0 || len(cards) < 2 {
		t.Fatalf("fixture: entry %d of %d", at, len(cards))
	}
	for i := range cards {
		n := m
		n.ui.now.youAt, n.ui.now.youIdx = youKey(cards[i]), i
		n.openCard("task:spec-review")
		n = keys(t, n, 'T')
		if want := youKey(cards[(at+1)%len(cards)]); n.ui.now.youAt != want || n.inWindow() || len(fw.sent) != 0 {
			t.Errorf("T last at %d: went to %q, want %q", i, n.ui.now.youAt, want)
		}
		n.closeReader()
	}
}

// A card's title is its plan task's, else its request's first line, which
// stays when it leaves the feed; else its id. Ids, SHAs and controls are out.
func TestCardTitle(t *testing.T) {
	at := shellNow.Add(-time.Hour)
	m, _ := boardShell(t, 160, 50, func(s *snapshot) {
		s.board["asked"] = bus.BoardEntry{Owner: "coder", State: "review", Updated: at.Unix(), Request: &bus.RequestInfo{ID: msID(at), From: "master", Target: "coder",
			CreatedAt: at.UnixMilli(), AcceptedAt: at.UnixMilli()}}
	})
	name := func(m Model, key string) string {
		r, ok := m.nowRowByKey(key)
		if !ok {
			t.Fatalf("no row %s", key)
		}
		return m.cardName(r)
	}
	if got := name(m, "task:asked"); got != "asked" {
		t.Errorf("no title: %q, want the id", got)
	}
	m = step(t, m, tailMsg{events: []bus.Event{{ID: msID(at), Kind: "cmd", Type: bus.CmdDirective, From: "master", Target: "coder",
		Message: "\n  Rewrite \x1b[31mit at 5dab9035ff\nthe rest"}}})
	got := name(m, "task:asked")
	if !strings.HasPrefix(got, "Rewrite ") || strings.Contains(got, "5dab9035") || strings.Contains(got, "\x1b") || strings.Contains(got, "rest") {
		t.Errorf("the request's first line: %q", got)
	}
	m.feed.feed = nil
	m.refresh()
	if again := name(m, "task:asked"); again != got {
		t.Errorf("out of the feed: %q, was %q", again, got)
	}
}

// Where no inspector is drawn the selected card is in full on one line: its id
// stays whatever the width, and the Queue's line is where its click is.
func TestSelectedCardLine(t *testing.T) {
	line := func(m Model) string {
		for _, l := range strings.Split(m.grid().plain(), "\n") {
			if strings.Contains(l, GlyphSelect+" ") && strings.Contains(l, " "+GlyphNone+" ") && !strings.Contains(l, "‹") {
				return strings.Trim(l, "│ ")
			}
		}
		return ""
	}
	for _, w := range []int{40, 60, 78} {
		m, _ := boardShell(t, w, 34, nil)
		m.selectCardKey("task:spec-review")
		m.refresh()
		if m.layout.Tier != TierNarrow {
			t.Fatalf("fixture: %d is %v", w, m.layout.Tier)
		}
		if got := line(m); !strings.Contains(got, "coder "+GlyphNone+" review") || !strings.Contains(got, "spec-review") {
			t.Errorf("%d: %q", w, got)
		}
		x, y := queueLineAt(t, m)
		if n := clickAt(t, m, x, y); n.ui.now.queue == queueClosed {
			t.Errorf("%d: a click on the Queue's line did not open it", w)
		}
		if m = keys(t, m, kEnter); line(m) != "" && m.boardV.selY != 0 {
			t.Errorf("%d: the line is drawn over the detail", w)
		}
	}
	m, _ := boardShell(t, 120, 40, nil)
	m.selectCardKey("task:spec-review")
	if m.refresh(); m.boardV.selY != 0 || m.boardV.paneW == 0 {
		t.Errorf("the inspector is drawn and the line too: row %d", m.boardV.selY)
	}
}

// A question's window has no button for answering it: the window is the answer.
func TestWindowOfAQuestionHasNoAnswerButton(t *testing.T) {
	retro := winAsk(bus.RetroSender, 0)
	retro.Questions[0].Options = []bus.AskOption{{Label: "yes"}, {Label: "no"}, {Label: "later"}}
	for _, a := range []bus.Ask{winAsk("coder", 2), retro} {
		m, _ := winShell(t, 160, 45, a, nil)
		text := winText(m)
		if !strings.Contains(text, "[v page]") {
			t.Errorf("%s: no buttons in\n%s", a.From, text)
		}
		for _, b := range m.rd.top().btns {
			if b.act == ActAsk || b.act == ActRetro {
				t.Errorf("%s: a button answers the question the window holds:\n%s", a.From, text)
			}
		}
	}
}

// The Board stays drawn under a window: its columns where it does not cover
// them, the inspector (its What to do is the window's buttons) and the Queue.
func TestWindowLeavesTheBoardDrawn(t *testing.T) {
	m, _ := boardShell(t, 160, 45, nil)
	m.selectCardKey("task:spec-review")
	m.refresh()
	before := m.grid()
	m = keys(t, m, kEnter)
	after, r, low := m.grid(), m.readerRect(), m.layout.Lower
	if !m.inWindow() || r.W >= low.W && r.H >= low.H {
		t.Fatalf("fixture: the window %v covers the Board %v", r, low)
	}
	for y := low.Y; y < low.Y+low.H; y++ {
		if y >= r.Y && y < r.Y+r.H {
			continue
		}
		row := Rect{low.X, y, r.X + r.W - low.X, 1}
		if was, is := before.textIn(row), after.textIn(row); was != is {
			t.Errorf("row %d: %q, was %q", y, is, was)
		}
	}
	for _, want := range []string{"Task inspector", "Progress", " Queue  "} {
		if text := after.plain(); !strings.Contains(text, want) {
			t.Errorf("no %q in\n%s", want, text)
		}
	}
}

// With the Queue's line selected, a click on the card selected before it only
// selects it again.
func TestBoardClickFromTheQueueOnlySelects(t *testing.T) {
	m, _ := boardShell(t, 160, 45, nil)
	key := m.lists.now.Selected()
	x, y, _, _ := cardCells(t, m, key)
	m.ui.now.qFocus = true
	m.refresh()
	m, cmd := clickCmd(t, m, x, y)
	if m.ui.now.qFocus || m.lists.now.Selected() != key || !nothingOpened(m, cmd) {
		t.Errorf("queue focus %v, selected %q, or more than a selection", m.ui.now.qFocus, m.lists.now.Selected())
	}
}

// A long title is cut before the owner, the state and the id are.
func TestSelectedCardLineCutsTheTitle(t *testing.T) {
	m, _ := boardShell(t, 78, 34, func(s *snapshot) {
		reviewCard(s, "net-1", time.Hour)
		s.planState = planState{loaded: true, file: plan.File{Plan: "v9"},
			rows: []plan.Row{{Task: plan.Task{ID: "p7", Title: strings.Repeat("Network for reviewers ", 8), Board: "net-1"}}}}
	})
	m.selectCardKey("task:net-1")
	for w := 40; w <= 78; w++ {
		got := m.selectedLine(w)
		text := ""
		for _, s := range got {
			text += s.Text
		}
		if Width(text) > w || !strings.Contains(text, "Netw") || !strings.Contains(text, "\u2026") || !strings.HasSuffix(strings.TrimSpace(text), "net-1") {
			t.Errorf("%d: %q", w, text)
		}
	}
}

// An action of a window is on the window's card, whatever the Board has
// selected by then.
func TestWindowActsOnItsOwnCard(t *testing.T) {
	m, _ := boardShell(t, 160, 45, nil)
	m.selectCardKey("task:spec-review")
	m = keys(t, m, kEnter)
	if !m.selectCardKey("task:busmon-charm-b") {
		t.Fatal("fixture: no other card")
	}
	m = keys(t, m, 'v')
	if p := m.rd.top(); p == nil || p.win || p.key != "req:spec-review" || m.lists.now.Selected() != "task:spec-review" {
		t.Errorf("v acted on %q: %+v", m.lists.now.Selected(), p)
	}
}

// v in a question's window opens the ask's whole page: the context the window
// cut is there to its last line, and the question is answered there. A card
// without a question keeps v for its own page (TestWindowActsAreTheCards).
func TestWindowVOpensTheWholeQuestion(t *testing.T) {
	a := winAsk("coder", 3)
	var ctx []string
	for i := range 60 {
		ctx = append(ctx, fmt.Sprintf("- context line %d.", i))
	}
	a.Questions[0].Context = strings.Join(ctx, "\n")
	second := a.Questions[0]
	second.ID, second.Question = "q2", "And then?"
	a.Questions = append(a.Questions, second)
	for _, how := range []string{"key", "click"} {
		m, fw := winShell(t, 160, 45, a, nil)
		m = keys(t, m, tea.Key{Code: tea.KeyRight}) // the second question: v stays on it
		if how == "key" {
			m = keys(t, m, 'v')
		} else {
			m, _ = winClick(t, m, "v page")
		}
		p := m.rd.top()
		if p == nil || p.win || p.kind != ovAsk || p.ask.id != a.ID || p.ask.q != 1 || len(fw.sent) != 0 {
			t.Fatalf("%s: v opened %+v, sent %q", how, p, fw.sent)
		}
		body := ""
		for _, l := range p.body {
			for _, s := range l {
				body += s.Text
			}
			body += "\n"
		}
		if !strings.Contains(body, "context line 59.") || !strings.Contains(body, "And then?") {
			t.Errorf("%s: the page lacks the context's end:\n%s", how, body)
		}
		if m = pressRun(t, m, tea.Key{Code: '2', Text: "2"}); len(fw.sent) != 1 || !strings.HasSuffix(fw.sent[0], " q2 way-2") {
			t.Errorf("%s: answered there: %q", how, fw.sent)
		}
	}
	// the way out a refused window names
	m, fw := winShell(t, 160, 45, a, nil)
	m = step(t, m, tea.WindowSizeMsg{Width: 160, Height: 12})
	m = pressEnter(t, keys(t, m, '3'))
	if len(fw.sent) != 0 || !strings.Contains(m.ui.flash, "v opens its page") {
		t.Fatalf("fixture: sent %q, flash %q", fw.sent, m.ui.flash)
	}
	if m = pressRun(t, keys(t, m, 'v'), tea.Key{Code: '3', Text: "3"}); len(fw.sent) != 1 || !strings.HasSuffix(fw.sent[0], " q1 way-3") {
		t.Errorf("answered on the page: %q", fw.sent)
	}
}

// On a short terminal the window drops its first line, then its buttons,
// before it refuses: at 24 rows three options are whole and answered.
func TestWindowOnAShortTerminal(t *testing.T) {
	for _, size := range [][2]int{{160, 24}, {120, 24}, {100, 24}, {80, 24}} {
		m, fw := winShell(t, size[0], size[1], winAsk("coder", 3), nil)
		text := winText(m)
		for _, want := range []string{"Which way now?", "1. way-1", "4. Other"} {
			if !strings.Contains(text, want) {
				t.Errorf("%v: no %q in\n%s", size, want, text)
			}
		}
		if m = pressEnter(t, keys(t, m, '2')); len(fw.sent) != 1 {
			t.Errorf("%v: sent %q, flash %q\n%s", size, fw.sent, m.ui.flash, text)
		}
	}
	m, _ := winShell(t, 160, 45, winAsk("coder", 3), nil) // room: nothing dropped
	if text := winText(m); !strings.Contains(text, "[v page]") || !strings.Contains(text, "spec-review "+GlyphNone+" coder") {
		t.Errorf("a tall window lacks its head or its buttons:\n%s", text)
	}
}

// At every height: the first line goes before the buttons, neither while a
// larger place is left, and what is whole is answered.
func TestWindowDropsInOrder(t *testing.T) {
	seen := map[string]int{}
	for h := 14; h <= 45; h++ {
		m, fw := winShell(t, 160, 45, winAsk("coder", 3), nil)
		m = step(t, m, tea.WindowSizeMsg{Width: 160, Height: h})
		if !m.inWindow() {
			continue
		}
		text := winText(m)
		head, btns := strings.Contains(text, "spec-review "+GlyphNone+" coder"), strings.Contains(text, "[v page]")
		whole := strings.Contains(text, "Which way now?") && strings.Contains(text, "enter sends the choice")
		over := m.readerRect().W < m.width // over the columns alone
		if head && !btns && whole {
			t.Errorf("%d rows: the buttons went before the first line:\n%s", h, text)
		}
		if over && (!head || !btns) {
			t.Errorf("%d rows: cut with a larger place left:\n%s", h, text)
		}
		if btns != (len(m.rd.top().btns) > 0) {
			t.Errorf("%d rows: buttons drawn %v, clickable %d", h, btns, len(m.rd.top().btns))
		}
		m = pressEnter(t, keys(t, m, '2'))
		if whole != (len(fw.sent) == 1) {
			t.Errorf("%d rows: whole %v, sent %q\n%s", h, whole, fw.sent, text)
		}
		if whole {
			seen[fmt.Sprint(over, head, btns)]++
		}
	}
	for _, want := range []string{"true true true", "false false true", "false false false"} {
		if seen[want] == 0 {
			t.Errorf("no height shows columns only, head, buttons = %s: %v", want, seen)
		}
	}
}

// The other keys of a question's window act on the card: only v opens the
// question's page.
func TestWindowOfAQuestionKeepsTheCardsKeys(t *testing.T) {
	m, fw := winShell(t, 160, 45, winAsk("coder", 3), nil)
	acts := m.rd.top().btns
	if len(acts) < 2 {
		t.Fatalf("fixture: %d buttons", len(acts))
	}
	if m = keys(t, m, '+'); m.rd.open() && m.rd.top().kind == ovAsk || len(fw.sent) != 0 && strings.HasPrefix(fw.sent[0], "answer") {
		t.Errorf("+ opened %+v, sent %q", m.rd.top(), fw.sent)
	}
}

// An id is one stream's: a status, a report or a notify with the request's id
// gives no title, whichever comes first.
func TestCardTitleIsTheRequestsOwn(t *testing.T) {
	at := shellNow.Add(-time.Hour)
	entry := func(kind string) bus.Event {
		e := bus.Event{ID: msID(at), Kind: kind, From: "architect", Agent: "architect", Message: "said in " + kind}
		if kind == "cmd" {
			e.Type, e.From, e.Target = bus.CmdDirective, "master", "coder"
		}
		return e
	}
	for _, other := range []string{"status", "report", "notify"} {
		for _, c := range []struct {
			kinds []string
			want  string
		}{{[]string{other}, "asked"}, {[]string{other, "cmd"}, "said in cmd"}, {[]string{"cmd", other}, "said in cmd"}} {
			m, _ := boardShell(t, 160, 50, func(s *snapshot) {
				s.board["asked"] = bus.BoardEntry{Owner: "coder", State: "review", Updated: at.Unix(), Request: &bus.RequestInfo{ID: msID(at), From: "master", Target: "coder",
					CreatedAt: at.UnixMilli(), AcceptedAt: at.UnixMilli()}}
			})
			for _, k := range c.kinds { // apart, as two reads give them
				m = step(t, m, tailMsg{events: []bus.Event{entry(k)}})
			}
			r, ok := m.nowRowByKey("task:asked")
			if got := m.cardName(r); !ok || got != c.want {
				t.Errorf("%v: %q, want %q", c.kinds, got, c.want)
			}
		}
	}
}

// The window's actions do not depend on what the footer has room for: v opens
// the whole question at every width, and every button is there.
func TestWindowActsAtEveryWidth(t *testing.T) {
	ask := winAsk("coder", 3)
	retro := winAsk(bus.RetroSender, 0)
	retro.Questions[0].Options = []bus.AskOption{{Label: "yes"}, {Label: "no"}, {Label: "later"}}
	for _, a := range []bus.Ask{ask, retro} {
		var ctx []string
		for i := range 60 {
			ctx = append(ctx, fmt.Sprintf("- context line %d.", i))
		}
		a.Questions[0].Context = strings.Join(ctx, "\n")
		wide, _ := winShell(t, 236, 45, a, nil)
		want := []string{}
		for _, b := range wide.windowActs(wide.rd.top()) {
			want = append(want, b.Keys)
		}
		for w := 30; w <= 236; w += 3 {
			m, fw := winShell(t, 160, 45, a, nil)
			m = step(t, m, tea.WindowSizeMsg{Width: w, Height: 24})
			if !m.inWindow() {
				t.Fatalf("%s, %d columns: no window", a.From, w)
			}
			got := []string{}
			for _, b := range m.windowActs(m.rd.top()) {
				got = append(got, b.Keys)
			}
			if !slices.Equal(got, want) {
				t.Errorf("%s, %d columns: actions %v, want %v", a.From, w, got, want)
			}
			m = keys(t, m, 'v')
			if p := m.rd.top(); p == nil || p.win || p.kind != ovAsk || len(fw.sent) != 0 {
				t.Errorf("%s, %d columns: v opened %+v", a.From, w, p)
			}
		}
	}
}
