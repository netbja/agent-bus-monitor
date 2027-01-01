package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/history"
)

// chat-v3-plan §2.1, §5 and §8, step C1: the chat session, drafts by
// recipient, the wheel.

// keepDraft is a draft the person left earlier, in its recipient's slot.
func keepDraft(m *Model, d composeDraft) { m.putDraft(d) }

// draftKept: body is kept as a draft, in a slot or held.
func draftKept(m *Model, body string) bool {
	for _, d := range m.ui.drafts {
		if d.body == body {
			return true
		}
	}
	for _, d := range m.ui.heldDrafts {
		if d.body == body {
			return true
		}
	}
	return false
}

// inboxCaseNamed is the inbox case of that name.
func inboxCaseNamed(t *testing.T, name string) inboxCase {
	t.Helper()
	for _, c := range inboxCases() {
		if c.name == name {
			return c
		}
	}
	t.Fatalf("no inbox case %q", name)
	return inboxCase{}
}

// cursorTail is the cursor as runes before the text's end.
func cursorTail(c *composeState) int { return len(c.area.text) - c.area.cur }

// (5, 7) A card's page opened from master's chat, then Esc: the same window
// comes back, its scroll, its draft field and its cursor as they were.
func TestChatPageThenEscRestoresTheChat(t *testing.T) {
	m := inboxShell(t, inboxCaseNamed(t, "a report --needs"))
	card, ok := inboxCardOf(&m, "report", "")
	if !ok {
		t.Fatalf("no report card: %+v", m.inboxOpen())
	}
	m = inboxFocusOn(t, m, card.key)
	before := m.ui.compose
	id, _ := strings.CutPrefix(card.key, "report:report:")
	m = pickReport(t, m, id)
	back, focus := before.chat.back, before.chat.focus
	m = keys(t, m, kEnter) // its page
	if m.ui.compose != nil || !m.rd.open() {
		t.Fatalf("the card's page did not open over the chat: compose %v, reader %v", m.ui.compose != nil, m.rd.open())
	}
	m = keys(t, m, kEsc)
	if m.ui.compose != before || m.rd.open() {
		t.Fatalf("Esc: compose %p, want the same window %p; reader %v", m.ui.compose, before, m.rd.open())
	}
	if ch := m.ui.compose.chat; ch.back != back || ch.focus != focus {
		t.Errorf("the thread moved: back %d focus %q, was %d %q", ch.back, ch.focus, back, focus)
	}
}

// (16) From the Board and from the Plan tab, a merge card's page opened from
// the chat, then Esc: the chat, not the tab under it.
func TestChatMergePageReturnsToTheChat(t *testing.T) {
	for _, tab := range []rune{'1', '2'} {
		m := inboxShell(t, inboxCaseNamed(t, "a merge the person's m may do"))
		m = openChat(t, keys(t, m, kEsc, tab), "master") // the chat opened from that tab
		card, ok := inboxCardOf(&m, "merge", "")
		if !ok || m.ui.compose == nil {
			t.Fatalf("tab %c: no merge card or no chat: %+v", tab, m.inboxOpen())
		}
		m = inboxFocusOn(t, m, card.key)
		before := m.ui.compose
		m = tap(t, cardPick(t, m, "Details"), kEnter)
		if m.ui.compose != nil || !m.rd.open() {
			t.Fatalf("tab %c: no page over the chat", tab)
		}
		if m = keys(t, m, kEsc); m.ui.compose != before {
			t.Errorf("tab %c: Esc left the chat (compose %v)", tab, m.ui.compose != nil)
		}
	}
}

// (7) Closing and reopening the chat keeps the draft and its cursor.
func TestChatReopenKeepsTheCursor(t *testing.T) {
	m := openChat(t, chatShell(t, 150, 45, &fakeWriter{}, t.TempDir()), "master")
	m = typeText(t, m, "hello there")
	m = keys(t, m, kLeftPlain, kLeftPlain, kLeftPlain)
	m = keys(t, toPage(t, m), 'T')
	c := m.ui.compose
	if c == nil || c.recipient() != "master" || c.area.value() != "hello there" || cursorTail(c) != 3 {
		t.Fatalf("reopened: %+v, cursor %d from the end", c, cursorTail(c))
	}
}

// (P) Every path into chatAway == nil keeps the draft: resume, a tab
// change, a project switch, another window, quit.
func TestChatAwayKeepsTheDraftOnEveryPath(t *testing.T) {
	suspended := func(t *testing.T) Model {
		m := inboxShell(t, inboxCaseNamed(t, "a report --needs"))
		card, _ := inboxCardOf(&m, "report", "")
		m = inboxFocusOn(t, m, card.key)
		m = typeText(t, m, "my draft")
		m = keys(t, pickReport(t, m, strings.TrimPrefix(card.key, "report:report:")), kEnter) // the report in the chat, then its page, a draft typed (C3)
		if m.ui.chatAway == nil {
			t.Fatalf("the chat is not suspended: compose %v", m.ui.compose != nil)
		}
		return m
	}
	t.Run("resume", func(t *testing.T) {
		m := keys(t, suspended(t), kEsc)
		if m.ui.chatAway != nil || m.ui.compose == nil || m.ui.compose.area.value() != "my draft" {
			t.Fatalf("resume: %+v", m.ui.compose)
		}
	})
	for _, c := range []struct {
		name string
		act  func(t *testing.T, m Model) Model
	}{
		{"tab change", func(t *testing.T, m Model) Model { m.focusTab(PanelActivity); return m }},
		{"another window", func(t *testing.T, m Model) Model { m.openMessageCompose("", "docs"); return m }},
		{"project switch", func(t *testing.T, m Model) Model { m.switchProject("trading"); return m }},
		{"idea window", func(t *testing.T, m Model) Model { m.openIdeaCompose(); return m }},
		{"answer window", func(t *testing.T, m Model) Model {
			m.openAnswerCompose(bus.Ask{ID: "a9", From: "coder", Questions: []bus.AskQuestionState{{AskQuestion: bus.AskQuestion{ID: "q1", Question: "go?"}}}},
				bus.AskQuestionState{AskQuestion: bus.AskQuestion{ID: "q1", Question: "go?"}}, "")
			return m
		}},
		{"memory window reopened", func(t *testing.T, m Model) Model {
			m.gotPersonMemory(personMemoryMsg{add: true, err: errors.New("refused")})
			return m
		}},
		{"quit", func(t *testing.T, m Model) Model {
			next, _ := m.Update(tea.KeyPressMsg{Code: 'c', Mod: tea.ModCtrl})
			return next.(Model)
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			m := c.act(t, suspended(t))
			if m.ui.chatAway != nil {
				t.Fatalf("%s: still suspended", c.name)
			}
			if d := m.draftOf("master"); d.body != "my draft" && (m.ui.compose == nil || m.ui.compose.area.value() != "my draft") {
				t.Errorf("%s: the draft is lost: slot %+v, window %+v", c.name, d, m.ui.compose)
			}
		})
	}
}

// (15, 15b) Drafts by recipient: a draft to coder never takes master's
// place; master's thread opens with master's draft; coder's stays.
func TestChatDraftsByRecipient(t *testing.T) {
	m := openChat(t, chatShell(t, 150, 45, &fakeWriter{}, t.TempDir()), "coder")
	m = typeText(t, m, "for coder")
	m = openChat(t, toPage(t, keys(t, m, kLeftPlain)), "master")
	if c := m.ui.compose; c == nil || c.recipient() != "master" || c.area.value() != "" {
		t.Fatalf("T with a draft to coder: %+v", c)
	}
	m = typeText(t, m, "for master")
	m = openChat(t, toPage(t, keys(t, m, kLeftPlain, kLeftPlain)), "master")
	if c := m.ui.compose; c.recipient() != "master" || c.area.value() != "for master" || cursorTail(c) != 2 {
		t.Fatalf("master's draft: %q, cursor %d from the end", c.area.value(), cursorTail(c))
	}
	m = toPage(t, m)
	if d := m.draftOf("coder"); d.body != "for coder" || d.tail != 1 {
		t.Errorf("coder's draft: %+v", d)
	}
	// c off a card (a filter that shows none) opens master's too.
	m = keys(t, m, '1', 'f')
	m = typeText(t, m, "zzz-no-such-card")
	m = keys(t, m, kEnter, 'c')
	if c := m.ui.compose; c == nil || c.recipient() != "master" || c.area.value() != "for master" {
		t.Errorf("c off a card: %+v", c)
	}
}

// (P2) A reply from coder's page with a draft to master opens coder's slot;
// master's draft is unchanged and nothing is held.
func TestReplyLeavesAnotherAgentsDraft(t *testing.T) {
	m := fixtureShell(t, 140, 40)
	keepDraft(&m, composeDraft{to: "@master", body: "half an answer"})
	m.pushMessage(bus.Event{Kind: "report", Agent: "coder", ID: "9-0", Message: "Review ready"}, shellNow)
	m = keys(t, m, 'r')
	if c := m.ui.compose; c == nil || c.recipient() != "coder" || c.area.value() != "re: Review ready\n" {
		t.Fatalf("r opened %+v", c)
	}
	if d := m.draftOf("master"); d.body != "half an answer" || len(m.ui.heldDrafts) != 0 {
		t.Errorf("master's draft %+v, held %+v", d, m.ui.heldDrafts)
	}
}

// (P2) A merge problem to master with a draft only to foureyes: the problem
// is written in; foureyes' draft is unchanged.
func TestMergeProblemWithADraftToAnother(t *testing.T) {
	m, _ := mkShell(t, nil, "", nil)
	keepDraft(&m, composeDraft{to: "@foureyes", body: "half a thought"})
	m = keys(t, onMergePage(t, m, mrGreen), 'p', kEnter)
	c := m.ui.compose
	if c == nil || c.recipient() != "master" || !strings.HasPrefix(c.area.value(), "[problem: ") {
		t.Fatalf("the problem's window: %+v", c)
	}
	if d := m.draftOf("foureyes"); d.body != "half a thought" {
		t.Errorf("foureyes' draft: %+v", d)
	}
}

// (P2) Two drafts to one recipient: the second is held and opens once the
// first is sent.
func TestTwoDraftsToOneRecipientQueue(t *testing.T) {
	m := fixtureShell(t, 140, 40)
	keepDraft(&m, composeDraft{to: "@docs", body: "to docs"})
	m.keepMessageDraft(composeDraft{to: "@docs", body: "docs again"}) // held first, for docs
	keepDraft(&m, composeDraft{to: "@coder", body: "first"})
	m.keepMessageDraft(composeDraft{to: "@coder", body: "second"})
	if d := m.draftOf("coder"); d.body != "first" || len(m.ui.heldDrafts) != 2 || m.draftOf("docs").body != "to docs" {
		t.Fatalf("slots %+v held %+v", m.ui.drafts, m.ui.heldDrafts)
	}
	m.openMessageCompose("", "coder")
	m.sentCompose()
	if d := m.draftOf("coder"); d.body != "second" || len(m.ui.heldDrafts) != 1 || m.ui.heldDrafts[0].body != "docs again" || m.draftOf("docs").body != "to docs" {
		t.Errorf("after the send: coder's %+v, held %+v", d, m.ui.heldDrafts)
	}
}

// (W1) The wheel over the chat scrolls the thread three lines; the draft,
// its cursor and the Board's list under it do not move.
func TestChatWheelScrollsTheThread(t *testing.T) {
	m := chatHistoryShell(t)
	m = typeText(t, m, "draft")
	m = keys(t, m, kLeftPlain)
	top := m.lists.now.top
	p := m.chatPane()
	m = wheelAt(t, m, p.X+p.W/2, p.Y+1, true)
	c := m.ui.compose
	if c.chat.back != 3 {
		t.Fatalf("wheel up: back %d, want 3", c.chat.back)
	}
	if c.area.value() != "draft" || cursorTail(c) != 1 || m.lists.now.top != top {
		t.Errorf("the draft %q cursor %d, the list's top %d (was %d)", c.area.value(), cursorTail(c), m.lists.now.top, top)
	}
	if m = wheelAt(t, m, p.X+p.W/2, p.Y+1, false); m.ui.compose.chat.back != 0 {
		t.Errorf("wheel down: back %d", m.ui.compose.chat.back)
	}
}

// (§2.1) Each agent's thread is kept while busmon runs: closed and opened
// again, the chat with coder is where the person left it.
func TestChatThreadKeptAcrossReopen(t *testing.T) {
	m := chatHistoryShell(t)
	p := m.chatPane()
	m = wheelAt(t, m, p.X+p.W/2, p.Y+1, true)
	m = keys(t, m, kEsc)
	m = openChat(t, m, "coder")
	if back := m.ui.compose.chat.back; back != 3 {
		t.Fatalf("reopened at back %d, want 3", back)
	}
}

// (W3) Scrolled up, an arrival does not move the thread and counts in
// "↓ 1 new"; a click on it goes to the bottom, follow on.
func TestChatWheelFollowAndNewClick(t *testing.T) {
	m := chatHistoryShell(t)
	p := m.chatPane()
	m = wheelAt(t, m, p.X+p.W/2, p.Y+1, true)
	back := m.ui.compose.chat.back
	m = step(t, m, tailMsg{events: []bus.Event{cmdAt(msID(shellNow), bus.CmdReply, "coder", "charlie", "", "one more")}})
	ch := m.ui.compose.chat
	if ch.fresh != 1 || ch.back < back {
		t.Fatalf("arrival: fresh %d back %d (was %d)", ch.fresh, ch.back, back)
	}
	x, y, ok := m.chatNewAt()
	if !ok || !strings.Contains(screen(m), GlyphDownArrow+" 1 new") {
		t.Fatalf("no ↓ 1 new to click:\n%s", screen(m))
	}
	m = clickAt(t, m, x, y)
	if ch := m.ui.compose.chat; ch.back != 0 || ch.fresh != 0 {
		t.Errorf("the click: back %d fresh %d", ch.back, ch.fresh)
	}
}

// chatHistoryShell is the chat on coder with a thread taller than its pane.
func chatHistoryShell(t *testing.T) Model {
	t.Helper()
	m := chatShell(t, 150, 45, &fakeWriter{}, t.TempDir())
	var evs []bus.Event
	for i := range 40 {
		evs = append(evs, cmdAt(msID(shellNow.Add(-time.Duration(40-i)*time.Minute)), bus.CmdReply, "coder", "charlie", "", "line "+strings.Repeat("x", i%7)))
	}
	m = step(t, m, tailMsg{events: evs})
	return openChat(t, m, "coder")
}

// (17) No chat file starts a timer of its own (the chat has no animation,
// chat_status.go); the card has one, the short wait of an Enter (compose_enter.go).
func TestChatFilesStartNoTick(t *testing.T) {
	files, _ := filepath.Glob("chat*.go")
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		if n := strings.Count(string(b), "tea.Tick"); n > map[string]int{"chat_card.go": 1}[f] {
			t.Errorf("%s starts a tea.Tick", f)
		}
	}
}

// (P2) planStart with a draft only to coder: master's prefill is put in;
// coder's draft stays.
func TestPlanStartWithADraftToAnother(t *testing.T) {
	f := newPlanFake(true)
	done := time.Now().Add(-time.Hour).UnixMilli()
	f.facts = map[string]bus.PlanFact{"roles": {Done: done}, "reload": {Done: done}}
	st := newPlanShared()
	pollOnce(context.Background(), f, st, 1)
	m := shellOf(t, st, 140, 40, &fakeWriter{})
	keepDraft(&m, composeDraft{to: "@coder", body: "for coder"})
	m = run(t, m, m.push(page{kind: ovPlanTask, key: "release"}))
	m = keys(t, m, kEnter)
	if c := m.ui.compose; c == nil || c.recipient() != "master" || c.area.value() == "" || c.area.value() == "for coder" {
		t.Fatalf("the start's window: %+v", c)
	}
	if d := m.draftOf("coder"); d.body != "for coder" {
		t.Errorf("coder's draft: %+v", d)
	}
}

// (P2) An orphaned answer made a message holds only a draft to that same
// agent; another agent's stays in its slot, nothing held.
func TestAnswerToMessageHoldsOnlyThatAgentsDraft(t *testing.T) {
	m := fixtureShell(t, 100, 30)
	keepDraft(&m, composeDraft{to: "@docs", body: "to docs"})
	m.answerToMessage(&composeState{kind: composeAnswer, agent: "coder", area: newField("my answer", answerMaxRunes)})
	if len(m.ui.heldDrafts) != 0 || m.draftOf("docs").body != "to docs" || m.ui.compose.recipient() != "coder" {
		t.Fatalf("held %+v, docs %+v", m.ui.heldDrafts, m.draftOf("docs"))
	}
}

// (P2) A chat send spends the chat agent's slot only.
func TestChatSentSpendsOnlyItsSlot(t *testing.T) {
	f := &fakeWriter{}
	m := chatShell(t, 150, 45, f, t.TempDir())
	keepDraft(&m, composeDraft{to: "@docs", body: "to docs"})
	m = openChat(t, m, "coder")
	m, cmd := pressCmd(t, typeText(t, m, "hello"), kCtrlS)
	m = chatRun(t, m, cmd)
	if len(f.sent) != 1 || m.draftOf("docs").body != "to docs" || !m.draftOf("coder").empty() {
		t.Fatalf("sent %q, docs %+v, coder %+v", f.sent, m.draftOf("docs"), m.draftOf("coder"))
	}
}

// (§1.1 site 5) The ask hint's Ctrl+T in the chat: the answer window opens
// on the text, the chat suspended (not dropped), its slot spent; once the
// answer window and the ask's page are closed, the same chat is back.
func TestChatAskPanelKeepsTheChat(t *testing.T) {
	m := fixtureShell(t, 140, 40)
	m.openMessageCompose("", "master")
	before := m.ui.compose
	m = typeText(t, m, "yes")
	m.ui.askDraft = draftKey("master", "yes")
	m = keys(t, m, kCtrlT)
	if c := m.ui.compose; c == nil || c.kind != composeAnswer || c.area.value() != "yes" {
		t.Fatalf("Ctrl+T: %+v", c)
	}
	if m.ui.chatAway == nil || m.ui.chatAway.state != before || !m.draftOf("master").empty() {
		t.Fatalf("the chat: away %+v, master's slot %+v", m.ui.chatAway, m.draftOf("master"))
	}
	for i := 0; i < 4 && m.ui.compose != before; i++ {
		m = keys(t, m, kEsc)
	}
	if m.ui.compose != before || before.area.value() != "" {
		t.Errorf("the chat did not come back empty: compose %+v", m.ui.compose)
	}
}

// (§2.1) A draft whose recipient was changed leaves the slot it came from:
// opened to coder, sent to docs instead, closed: coder's slot is empty.
func TestDraftMovedToAnotherRecipient(t *testing.T) {
	m := fixtureShell(t, 140, 40)
	keepDraft(&m, composeDraft{to: "@coder", body: "for whom?"})
	m.openMessageCompose("", "coder")
	m.ui.compose.to.set("@docs")
	m = keys(t, m, kEsc)
	if !m.draftOf("coder").empty() || m.draftOf("docs").body != "for whom?" {
		t.Fatalf("coder %+v, docs %+v", m.draftOf("coder"), m.draftOf("docs"))
	}
}

// (F1, foureyes) A draft moved onto a recipient whose slot holds another
// draft is held, never written over it; the draft it came from is freed.
func TestDraftMovedOntoATakenSlotIsHeld(t *testing.T) {
	m := fixtureShell(t, 140, 40)
	keepDraft(&m, composeDraft{to: "@docs", body: "docs own draft"})
	keepDraft(&m, composeDraft{to: "@coder", body: "for whom?"})
	m.openMessageCompose("", "coder")
	m.ui.compose.to.set("@docs")
	m = keys(t, m, kEsc)
	if d := m.draftOf("docs"); d.body != "docs own draft" || !m.draftOf("coder").empty() {
		t.Fatalf("docs %+v, coder %+v", d, m.draftOf("coder"))
	}
	if len(m.ui.heldDrafts) != 1 || m.ui.heldDrafts[0].body != "for whom?" {
		t.Fatalf("held %+v", m.ui.heldDrafts)
	}
	m.openMessageCompose("", "docs")
	m.sentCompose()
	if d := m.draftOf("docs"); d.body != "for whom?" || len(m.ui.heldDrafts) != 0 {
		t.Errorf("after docs' send: docs %+v, held %+v", d, m.ui.heldDrafts)
	}
}

// (F1, foureyes) A send of a draft moved to another recipient spends its
// own slot only: the other recipient's draft stays.
func TestSendOfAMovedDraftKeepsTheTargetsDraft(t *testing.T) {
	m := fixtureShell(t, 140, 40)
	keepDraft(&m, composeDraft{to: "@docs", body: "docs own draft"})
	keepDraft(&m, composeDraft{to: "@coder", body: "for whom?"})
	m.openMessageCompose("", "coder")
	m.ui.compose.to.set("@docs")
	m.sentCompose()
	if d := m.draftOf("docs"); d.body != "docs own draft" || !m.draftOf("coder").empty() {
		t.Errorf("docs %+v, coder %+v", d, m.draftOf("coder"))
	}
}

// (F2, foureyes) A kept thread whose newer lines left the feed (feedCap)
// is read again on reopen: a reply that arrived while it was closed is in
// it, though the feed no longer holds it.
func TestKeptThreadPastTheFeedCap(t *testing.T) {
	f := &fakeWriter{}
	dir := t.TempDir()
	m := openChat(t, chatShell(t, 150, 45, f, dir), "coder")
	m = keys(t, m, kEsc)
	reply := cmdAt(msID(time.Now().Add(-time.Minute)), bus.CmdReply, "coder", "charlie", "", "the reply while closed")
	writeArchive(t, dir, history.Entry{Stream: "cmd", ID: reply.ID, F: map[string]string{"from": "coder", "target": "charlie", "type": "reply", "command": reply.Message}}) // as the history service keeps it
	m = step(t, m, tailMsg{events: []bus.Event{reply}})
	var noise []bus.Event
	for i := range feedCap + 100 {
		noise = append(noise, cmdAt(msID(shellNow.Add(time.Duration(2+i)*time.Second)), bus.CmdDirective, "master", "docs", "", "noise"))
	}
	m = step(t, m, tailMsg{events: noise})
	m, cmd := pressCmd(t, m, 'I') // the window closed last: coder's
	m = chatRun(t, m, cmd)
	if c := m.ui.compose; c == nil || c.chat == nil || c.chat.agent != "coder" {
		t.Fatalf("I did not reopen coder's chat: %+v", c)
	}
	if !slices.ContainsFunc(m.ui.compose.chat.entries, func(e chatEntry) bool { return e.id == reply.ID }) {
		t.Fatalf("the reply is not in the reopened thread (in feed %v)", slices.ContainsFunc(m.feed.feed, func(l feedLine) bool { return l.ev.ID == reply.ID }))
	}
}

// A suspended chat's thread still takes in what arrives: the same window
// comes back with it.
func TestSuspendedChatTakesInArrivals(t *testing.T) {
	m := inboxShell(t, inboxCaseNamed(t, "a report --needs"))
	card, _ := inboxCardOf(&m, "report", "")
	m = inboxFocusOn(t, m, card.key)
	m = keys(t, pickReport(t, m, strings.TrimPrefix(card.key, "report:report:")), kEnter)
	if m.ui.chatAway == nil {
		t.Fatal("not suspended")
	}
	ev := cmdAt(msID(shellNow.Add(time.Second)), bus.CmdReply, "master", "charlie", "", "while the page was open")
	m = step(t, m, tailMsg{events: []bus.Event{ev}})
	m = keys(t, m, kEsc)
	if m.ui.compose == nil || !slices.ContainsFunc(m.ui.compose.chat.entries, func(e chatEntry) bool { return e.id == ev.ID }) {
		t.Fatalf("the arrival is not in the chat that came back")
	}
}

// A thread open while the feed rolls past feedCap: reopened, it is the kept
// one, scroll and all.
func TestOpenThreadFollowsTheFeed(t *testing.T) {
	m := chatHistoryShell(t)
	p := m.chatPane()
	m = wheelAt(t, m, p.X+p.W/2, p.Y+1, true)
	var noise []bus.Event
	for i := range feedCap + 100 {
		noise = append(noise, cmdAt(msID(shellNow.Add(time.Duration(2+i)*time.Second)), bus.CmdDirective, "master", "docs", "", "noise"))
	}
	m = step(t, m, tailMsg{events: noise})
	kept := m.ui.compose.chat
	m = keys(t, m, kEsc)
	m, cmd := pressCmd(t, m, 'I')
	m = chatRun(t, m, cmd)
	if m.ui.compose == nil || m.ui.compose.chat != kept || kept.back != 3 {
		t.Fatalf("not the kept thread: same %v, back %d", m.ui.compose != nil && m.ui.compose.chat == kept, kept.back)
	}
}

// (F3, foureyes) An @all the person sent while the chat was closed: the
// feed folds its copies into one line, the reopened thread still has its
// agent's copy (merged from the archive, one entry per agent).
func TestKeptThreadGetsAFannedOutDirective(t *testing.T) {
	dir := t.TempDir()
	m := openChat(t, chatShell(t, 150, 45, &fakeWriter{}, dir), "coder")
	m = keys(t, m, kEsc)
	now := time.Now()
	toArch := cmdAt(msID(now.Add(-2*time.Second)), bus.CmdDirective, "charlie", "architect", "", "everyone: freeze")
	toCoder := cmdAt(msID(now.Add(-2*time.Second+100*time.Millisecond)), bus.CmdDirective, "charlie", "coder", "", "everyone: freeze")
	toArch.Human, toCoder.Human = true, true // busmon's @all: the feed folds only the person's (sameFanOut)
	for _, e := range []bus.Event{toArch, toCoder} {
		writeArchive(t, dir, history.Entry{Stream: "cmd", ID: e.ID, F: map[string]string{"from": "charlie", "target": e.Target, "type": "directive", "command": e.Message, "human": "yes", "typed": "yes"}})
	}
	m = step(t, m, tailMsg{events: []bus.Event{toArch, toCoder}})
	if l := m.feed.feed[len(m.feed.feed)-1]; len(l.to) != 2 {
		t.Fatalf("the feed did not fold the @all: to %v", l.to)
	}
	kept := m.chatViewOf("coder")
	m, cmd := pressCmd(t, m, 'I')
	m = chatRun(t, m, cmd)
	ch := m.ui.compose.chat
	if ch != kept || !slices.ContainsFunc(ch.entries, func(e chatEntry) bool { return e.id == toCoder.ID }) {
		t.Fatalf("kept %v, the @all's copy to coder in the thread: %v", ch == kept, slices.ContainsFunc(ch.entries, func(e chatEntry) bool { return e.id == toCoder.ID }))
	}
}

// (F3, foureyes) A report to the person and its notice while the chat was
// closed: the feed joins them on one line, in either arrival order. The
// reopened kept thread has the report once and not its notice.
func TestKeptThreadGetsAFoldedReportNotice(t *testing.T) {
	for _, noticeFirst := range []bool{false, true} {
		dir := t.TempDir()
		m := openChat(t, chatShell(t, 150, 45, &fakeWriter{}, dir), "coder")
		m = keys(t, m, kEsc)
		now := time.Now()
		rid := msID(now.Add(-2 * time.Second))
		rep := bus.Event{ID: rid, Kind: "report", Agent: "coder", RKind: "note", To: "charlie", Message: "step three done", Full: "step three done"}
		notice := cmdAt(msID(now.Add(-2*time.Second+50*time.Millisecond)), bus.CmdDirective, "coder", "charlie", rid, reportPrefix(rid)+"step three done")
		writeArchive(t, dir,
			history.Entry{Stream: "report", ID: rid, F: map[string]string{"agent": "coder", "kind": "note", "to": "charlie", "message": rep.Message, "full": rep.Full}},
			history.Entry{Stream: "cmd", ID: notice.ID, F: map[string]string{"from": "coder", "target": "charlie", "type": "directive", "ref": rid, "command": notice.Message}})
		evs := []bus.Event{rep, notice}
		if noticeFirst {
			evs = []bus.Event{notice, rep}
		}
		m = step(t, m, tailMsg{events: evs})
		kept := m.chatViewOf("coder")
		m, cmd := pressCmd(t, m, 'I')
		m = chatRun(t, m, cmd)
		ch := m.ui.compose.chat
		var reps, notices int
		for _, e := range ch.entries {
			switch {
			case e.stream == "report" && e.id == rid:
				reps++
			case e.notice == rid:
				notices++
			}
		}
		if ch != kept || reps != 1 || notices != 0 {
			t.Fatalf("notice first %v: kept %v, report %d times, notice %d times", noticeFirst, ch == kept, reps, notices)
		}
	}
}
