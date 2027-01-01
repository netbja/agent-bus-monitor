package main

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/netbja/agent-bus-monitor/bus"
)

// The person's review of dev, §C: the envelope counts what is addressed to
// the person, opens the chat on it, and a report is read once unfolded
// (docs/superpowers/specs/2026-12-22-dev-review-design.md).

// envShell is the shell with master and coder on the bus and only evs
// unread, on the Plan tab.
func envShell(t *testing.T, w, h int, evs ...bus.Event) Model {
	t.Helper()
	m := chatShell(t, w, h, &fakeWriter{}, t.TempDir())
	st := bnShared(t)
	st.agents["coder"] = &agentState{state: "idle", stateAt: shellNow, lastSeen: shellNow, registered: true}
	m = step(t, m, pollMsg{snap: takeSnapshot(st, shellNow), at: shellNow})
	for id := range m.feed.unread.forPerson {
		m.feed.unread.read[id] = true
	}
	m = step(t, m, tailMsg{events: evs})
	return keys(t, m, '2')
}

// envReport is a report to the person from agent, d after the shell's now.
func envReport(d time.Duration, agent, head string) bus.Event {
	return bus.Event{ID: idAt(shellNow, d), Kind: "report", Agent: agent, RKind: "note", To: "charlie",
		Message: head, Full: head + "\n\nhidden-" + head}
}

// envPlain is a plain message to the person from agent.
func envPlain(d time.Duration, agent, text string) bus.Event {
	return bus.Event{ID: idAt(shellNow, d), Kind: "cmd", Type: bus.CmdReply, From: agent, Target: "charlie", Message: text}
}

// envNext presses the envelope's way in: u with the chat closed, else a click
// on the header's envelope; the thread's load runs.
func envNext(t *testing.T, m Model, how string) Model {
	t.Helper()
	if how == "u" {
		if m.ui.compose != nil {
			m = keys(t, m, kEsc)
		}
		m, cmd := pressCmd(t, m, 'u')
		return chatRun(t, m, cmd)
	}
	x, y := chipX(t, m, hitUnread)
	m, cmd := update(t, m, clickMsg(x, y))
	return chatRun(t, m, cmd)
}

// chatShows: the chat is open on agent and its pane draws text.
func chatShows(m Model, agent, text string) bool {
	c := m.ui.compose
	return c != nil && c.kind == composeMessage && c.recipient() == agent && count(paneText(m), text) > 0
}

// clickMsg is the left button pressed at (x, y).
func clickMsg(x, y int) tea.MouseClickMsg {
	return tea.MouseClickMsg{X: x, Y: y, Button: tea.MouseLeft}
}

// textAt is where the screen draws text, the last time on it (the chat's
// pane is on the right).
func textAt(t *testing.T, m Model, text string) (x, y int) {
	t.Helper()
	x = -1
	for i, row := range strings.Split(screen(m), "\n") {
		if at := strings.LastIndex(row, text); at >= 0 && len([]rune(row[:at])) >= x {
			x, y = len([]rune(row[:at])), i
		}
	}
	if x < 0 {
		t.Fatalf("%q is not on screen:\n%s", text, screen(m))
	}
	return x, y
}

func clickText(t *testing.T, m Model, text string) Model {
	t.Helper()
	return step(t, m, clickMsg(textAt(t, m, text)))
}

// §C 1: one space between the envelope and its count, the word in the wide
// tier only, in every icon set.
func TestEnvelopeHasOneSpace(t *testing.T) {
	for _, icons := range []string{"off", "nerd", "agent-font"} {
		for wide, want := range map[bool]string{false: "✉ 2", true: "✉ 2 unread"} {
			if got := stripLine(queueStrip{unread: 2}, icons, wide).text(); got != want {
				t.Errorf("icons %s wide %v: %q, want %q", icons, wide, got, want)
			}
		}
	}
	for _, w := range []int{60, 100, 160} {
		m := envShell(t, w, 40, envReport(time.Minute, "master", "one"), envReport(2*time.Minute, "master", "two"))
		if h := shellHeader(m); !strings.Contains(h, "✉ 2") {
			t.Errorf("%d columns: the header has no \"✉ 2\":\n%s", w, h)
		}
	}
}

// §C 2: an agent that waits adds nothing to the envelope with a report to
// another agent or to nobody; the agent stays in For you. One to the person
// counts, its notice there or not.
func TestEnvelopeCountsNoReportBetweenAgents(t *testing.T) {
	for _, c := range []struct {
		name string
		to   string
		want int
	}{{"to master", "master", 0}, {"to nobody", "", 0}, {"to the person", "charlie", 1}, {"to both", "master,charlie", 1}} {
		t.Run(c.name, func(t *testing.T) {
			rep := envReport(time.Minute, "coder", "which base")
			rep.To = c.to
			m := envShell(t, 150, 45, rep)
			st := bnShared(t)
			st.agents["coder"] = atPrompt(&agentState{state: "waiting", message: "which base?", stateAt: shellNow, lastSeen: shellNow, registered: true}, shellNow, shellNow)
			m = step(t, m, pollMsg{snap: takeSnapshot(st, shellNow), at: shellNow})
			if got := activityUnread(m.feed.feed); got != c.want || m.headerData().strip.unread != c.want {
				t.Errorf("unread %d, the header's %d, want %d", got, m.headerData().strip.unread, c.want)
			}
			if !slices.ContainsFunc(m.forYou, func(it attentionItem) bool { return it.Rank == rankWait && it.Agent == "coder" }) {
				t.Errorf("the waiting agent left For you: %+v", m.forYou)
			}
		})
	}
}

// Master's line quotes only what is for the person: a waiting master's
// report to an agent is not.
func TestMasterLineSkipsItsReportToAnAgent(t *testing.T) {
	rep := envReport(2*time.Minute, "master", "for-the-coder")
	rep.To = "coder"
	m := envShell(t, 150, 45, envPlain(time.Minute, "master", "for-the-person"), rep)
	st := bnShared(t)
	st.agents["master"].state = "waiting"
	m = step(t, m, pollMsg{snap: takeSnapshot(st, shellNow), at: shellNow})
	if l := m.masterLine(160).text(); !strings.Contains(l, "for-the-person") {
		t.Errorf("master's line %q, want its words to the person", l)
	}
}

// §C 3: the envelope and u open the chat on the sender of the oldest unread
// entry, scrolled to it; again goes to the next one, in another agent's chat
// too, and past the last comes the first. Nothing is read by it, and
// Activity's filter is left as it was.
func TestEnvelopeWalksTheUnreadInTheChats(t *testing.T) {
	for _, c := range []struct{ how, filter string }{{"click", ""}, {"u", "@coder"}, {"click", "is:unread"}} {
		how, filter := c.how, c.filter
		t.Run(how+"/"+filter, func(t *testing.T) {
			evs := []bus.Event{envReport(time.Minute, "master", "first-one"), envReport(2*time.Minute, "coder", "second-one")}
			for i := range 40 { // the first is far above master's newest
				evs = append(evs, envPlain(time.Duration(3+i)*time.Minute, "master", fmt.Sprintf("line-%02d", i)))
			}
			evs = append(evs, envReport(time.Hour, "master", "third-one"))
			m := envShell(t, 150, 45, evs...)
			m.ui.filter = parseFilter(filter)
			m.refresh()
			for i, want := range []struct{ agent, text string }{{"master", "first-one"}, {"coder", "second-one"}, {"master", "third-one"}, {"master", "first-one"}} {
				m = envNext(t, m, how)
				if !chatShows(m, want.agent, want.text) {
					t.Fatalf("step %d: want %s's chat at %q:\n%s", i, want.agent, want.text, screen(m))
				}
				if !m.ui.compose.chat.loaded {
					t.Errorf("step %d: the thread was never read from the bus", i)
				}
			}
			if got := activityUnread(m.feed.feed); got != 3 {
				t.Errorf("unread %d after the walk, want the 3 reports nobody unfolded", got)
			}
			if m.ui.filter.raw != filter {
				t.Errorf("filter %q, want %q as it was", m.ui.filter.raw, filter)
			}
		})
	}
}

// The walk keeps the draft being written, in the chat it stays in and in
// the one it leaves.
func TestEnvelopeKeepsTheDraft(t *testing.T) {
	m := envShell(t, 150, 45, envReport(time.Minute, "master", "first-one"), envReport(2*time.Minute, "master", "second-one"), envReport(3*time.Minute, "coder", "third-one"))
	m = envNext(t, m, "click")
	m = keys(t, typeText(t, m, "half a thought"), kCtrlN)
	mode := m.ui.compose.mode
	m = envNext(t, m, "click")
	if mode == "" || !chatShows(m, "master", "second-one") || m.ui.compose.area.value() != "half a thought" || m.ui.compose.mode != mode {
		t.Fatalf("the draft is not kept in the same chat:\n%s", screen(m))
	}
	m = envNext(t, m, "click")
	if !chatShows(m, "coder", "third-one") || m.ui.compose.area.value() != "" {
		t.Fatalf("not coder's chat, or with master's draft:\n%s", screen(m))
	}
	if m = openChat(t, m, "master"); m.ui.compose.area.value() != "half a thought" {
		t.Errorf("master's draft is %q, want it kept", m.ui.compose.area.value())
	}
}

// A plain message the envelope goes to is read: another agent's too, whose
// chat reads nothing otherwise, or the envelope would never go down.
func TestEnvelopeReadsThePlainMessageItOpens(t *testing.T) {
	for _, agent := range []string{"master", "coder"} {
		m := envShell(t, 150, 45, envPlain(time.Minute, agent, "plain-one"))
		m = envNext(t, m, "click")
		if !chatShows(m, agent, "plain-one") || activityUnread(m.feed.feed) != 0 {
			t.Errorf("%s: unread %d\n%s", agent, activityUnread(m.feed.feed), screen(m))
		}
	}
}

// A kept thread goes back as far as when it was first opened, whatever
// chat.history_days says since: an entry it does not reach opens its page.
func TestEnvelopeKnowsHowFarAKeptThreadGoes(t *testing.T) {
	old := envPlain(-5*24*time.Hour, "master", "words-of-it")
	m := keys(t, openChat(t, envShell(t, 150, 45, old), "master"), kEsc) // 3 days
	m.cfg.settings.ChatHistoryDays = 7
	if m = envNext(t, m, "click"); m.ui.compose != nil || m.rd.top() == nil || m.rd.top().ev.ID != old.ID {
		t.Errorf("a thread of 3 days: chat %v page %+v, want its page", m.ui.compose != nil, m.rd.top())
	}
	m = envShell(t, 150, 45, old)
	m.cfg.settings.ChatHistoryDays = 7
	if m = envNext(t, m, "click"); !chatShows(m, "master", "words-of-it") {
		t.Errorf("a thread of 7 days: not master's chat on it:\n%s", screen(m))
	}
}

// From an open chat, to a page: the chat closes, its draft kept. In the
// same chat, from an unfolded report: the chat is back in Compose, the
// report folded, so the next message shows whole.
func TestEnvelopeLeavesWhatTheChatShowed(t *testing.T) {
	notice := bus.Event{ID: idAt(shellNow, 2*time.Minute), Kind: "notify", From: "dispatch", Message: "words-of-it", For: bus.ForPerson}
	m := typeText(t, envNext(t, envShell(t, 150, 45, envReport(time.Minute, "master", "first-one"), notice), "click"), "half")
	if m = envNext(t, m, "click"); m.ui.compose != nil || m.rd.top() == nil || m.rd.top().ev.ID != notice.ID {
		t.Fatalf("not the notice's page alone: chat %v page %+v", m.ui.compose != nil, m.rd.top())
	}
	if m = openChat(t, keys(t, m, kEsc), "master"); m.ui.compose.area.value() != "half" {
		t.Errorf("the draft is %q", m.ui.compose.area.value())
	}

	first := envReport(time.Minute, "master", "first-one")
	m = envNext(t, envShell(t, 150, 45, first, envReport(2*time.Minute, "master", "second-one")), "click")
	if m = pickReport(t, m, first.ID); m.ui.compose.focus != chatHistory || !chatShows(m, "master", "hidden-") {
		t.Fatalf("fixture: no report selected:\n%s", screen(m))
	}
	if m = envNext(t, m, "click"); !chatShows(m, "master", "second-one") || m.ui.compose.focus != chatCompose || m.ui.compose.chat.sel != "" {
		t.Errorf("state %v selected %q:\n%s", m.ui.compose.focus, m.ui.compose.chat.sel, screen(m))
	}
}

// An open question goes to where it is answered: its agent's chat, on it.
func TestEnvelopeOpensAQuestion(t *testing.T) {
	for _, agent := range []string{"master", "coder"} {
		t.Run(agent, func(t *testing.T) {
			at := shellNow.Add(-time.Minute)
			ev := bus.Event{ID: msID(at), Kind: "cmd", Type: bus.CmdAsk, From: agent, Target: "people", Message: "Which way?"}
			m := envShell(t, 150, 45)
			st := bnShared(t)
			st.agents["coder"] = &agentState{state: "idle", stateAt: shellNow, lastSeen: shellNow, registered: true}
			s := takeSnapshot(st, shellNow)
			s.asks = []bus.Ask{{ID: ev.ID, From: agent, Title: "way", State: "open", CreatedAt: at.UnixMilli(),
				Questions: []bus.AskQuestionState{{AskQuestion: bus.AskQuestion{ID: "q1", Question: "Which way?", Options: []bus.AskOption{{Label: "left"}, {Label: "right"}}}}}}}
			evs := []bus.Event{ev}
			for i := range 30 { // the thread goes on after it: the person's own messages
				evs = append(evs, bus.Event{ID: idAt(shellNow, time.Duration(i+1)*time.Millisecond), Kind: "cmd", Type: bus.CmdDirective, From: "charlie", Target: agent, Message: fmt.Sprintf("after it %d", i)})
			}
			m = step(t, step(t, m, tailMsg{events: evs}), pollMsg{snap: s, at: shellNow})
			if n := activityUnread(m.feed.feed); n != 1 {
				t.Fatalf("fixture: %d unread", n)
			}
			m = envNext(t, m, "click")
			if !chatShows(m, agent, "Which way?") || !chatShows(m, agent, "left") {
				t.Fatalf("not %s's chat on its question:\n%s", agent, screen(m))
			}
			if n := activityUnread(m.feed.feed); n != 1 {
				t.Errorf("a question shown is read (%d unread), want it to wait for its answer", n)
			}
		})
	}
}

// What no chat can show as itself opens its page, which reads it: a
// dispatcher's notice, a message from an agent with no status, one older
// than the thread, a notice whose report is gone.
func TestEnvelopeOpensAPageWhereNoChatShowsIt(t *testing.T) {
	gone := idAt(shellNow, -time.Hour)
	for name, ev := range map[string]bus.Event{
		"a notice":            {ID: idAt(shellNow, time.Minute), Kind: "notify", From: "dispatch", Message: "words-of-it", For: bus.ForPerson},
		"an unknown agent":    envPlain(time.Minute, "stranger", "words-of-it"),
		"its question":        {ID: idAt(shellNow, time.Minute), Kind: "cmd", Type: bus.CmdAsk, From: "stranger", Target: "people", Message: "words-of-it"},
		"older than the chat": envPlain(-10*24*time.Hour, "master", "words-of-it"),
		"a notice alone": {ID: idAt(shellNow, time.Minute), Kind: "cmd", Type: bus.CmdDirective, From: "master", Target: "charlie", Ref: gone,
			Message: "Report " + gone + " for you (full text: agentbus reports " + gone + "): words-of-it"},
	} {
		t.Run(name, func(t *testing.T) {
			m := envShell(t, 150, 45, ev)
			if ev.Type == bus.CmdAsk {
				s := takeSnapshot(bnShared(t), shellNow)
				s.asks = []bus.Ask{{ID: ev.ID, From: ev.From, State: "open", CreatedAt: shellNow.UnixMilli(), Questions: []bus.AskQuestionState{{AskQuestion: bus.AskQuestion{ID: "q1", Question: ev.Message}}}}}
				m = step(t, m, pollMsg{snap: s, at: shellNow})
			}
			if n := activityUnread(m.feed.feed); n != 1 {
				t.Fatalf("fixture: %d unread", n)
			}
			m = envNext(t, m, "click")
			if top := m.rd.top(); m.ui.compose != nil || top == nil || top.kind != ovMessage || top.ev.ID != ev.ID {
				t.Fatalf("no page of it: compose %v page %+v", m.ui.compose != nil, top)
			}
			if n := activityUnread(m.feed.feed); n != 0 {
				t.Errorf("its page is open, %d unread", n)
			}
		})
	}
}

// Nothing unread: u says so, opens nothing and leaves the filter.
func TestEnvelopeWithNothingUnread(t *testing.T) {
	m := envShell(t, 150, 45)
	m.ui.filter = parseFilter("@coder")
	m = keys(t, m, 'u')
	if m.ui.flash != "nothing unread" || m.ui.compose != nil || m.ui.filter.raw != "@coder" {
		t.Errorf("flash %q, chat open %v, filter %q", m.ui.flash, m.ui.compose != nil, m.ui.filter.raw)
	}
}

// §C 4: every way the chat unfolds a long report that asks nothing reads it, with its
// notice's receipt; folding it again leaves it read. Selecting it reads nothing. One
// that waits for the person is a card: unfolding it reads nothing.
func TestChatUnfoldingReadsTheReport(t *testing.T) {
	for name, c := range map[string]struct {
		sel    []any
		unfold func(*testing.T, Model) Model
	}{
		"a click":          {nil, func(t *testing.T, m Model) Model { return clickText(t, m, "report-one") }},
		"enter in history": {[]any{kTab}, nil},
	} {
		t.Run(name, func(t *testing.T) {
			rep := envReport(time.Minute, "master", "report-one")
			rep.Full = rep.Full + "\n\n" + manyLines(30)
			notice := bus.Event{ID: idAt(shellNow, 2*time.Minute), Kind: "cmd", Type: bus.CmdDirective, From: "master", Target: "charlie", Ref: rep.ID,
				Message: "Report " + rep.ID + " for you (full text: agentbus reports " + rep.ID + "): report-one"}
			m := openChat(t, envShell(t, 150, 45, rep, notice), "master")
			key := reportRowKey(m.ui.compose.chat, rep.ID)
			if c.sel != nil {
				m = keys(t, m, c.sel...)
				if m.ui.compose.focus != chatHistory || m.ui.compose.chat.sel != key {
					t.Fatalf("not selected: state %v on %q\n%s", m.ui.compose.focus, m.ui.compose.chat.sel, screen(m))
				}
			}
			if n := activityUnread(m.feed.feed); n != 1 {
				t.Fatalf("folded in the open chat: %d unread, want 1", n)
			}
			if c.unfold == nil {
				m = keys(t, m, kEnter)
			} else {
				m = c.unfold(t, m)
			}
			if ch := m.ui.compose; ch.focus != chatHistory || !ch.chat.whole[key] {
				t.Fatalf("not unfolded: state %v\n%s", ch.focus, screen(m))
			}
			if r := m.feed.unread.read; !r[rep.ID] || !r[notice.ID] || activityUnread(m.feed.feed) != 0 {
				t.Errorf("unfolded, not read: the report %v, its notice %v, %d unread", r[rep.ID], r[notice.ID], activityUnread(m.feed.feed))
			}
			if acts := m.cache_().Acts; len(acts) != 0 {
				t.Errorf("a report that asks nothing left a line: %+v", acts)
			}
			if m = clickText(t, m, "report-one"); m.ui.compose.chat.whole[key] || activityUnread(m.feed.feed) != 0 {
				t.Errorf("folded again: unfolded %v, %d unread", m.ui.compose.chat.whole[key], activityUnread(m.feed.feed))
			}
		})
	}
}

func TestChatUnfoldingAReportThatWaitsReadsNothing(t *testing.T) {
	for _, needs := range []string{bus.NeedsRead, bus.NeedsAnswer} {
		for _, agent := range []string{"master", "docs"} {
			rep := envReport(-time.Minute, agent, "report-one")
			rep.Needs, rep.Full = needs, rep.Full+"\n\n"+manyLines(30)
			m := openChat(t, envShell(t, 150, 45, rep), "master")
			m = keys(t, pickReport(t, m, rep.ID), kEnter)
			if c := m.ui.compose; !c.chat.whole[c.chat.sel] || activityUnread(m.feed.feed) != 1 || len(m.chatItems(c.chat)) != 1 {
				t.Errorf("%s's, needs %s: unfolded %v, %d unread, %d on the card", agent, needs, c.chat.whole[c.chat.sel], activityUnread(m.feed.feed), len(m.chatItems(c.chat)))
			}
		}
	}
}

// Another agent's report, unfolded in master's chat and then read on its card, stays on
// screen, whole, though its card goes.
func TestChatUnfoldedReportOfAnotherAgentStays(t *testing.T) {
	rep := envReport(-time.Minute, "docs", "notes-to-read")
	rep.Needs, rep.Full = bus.NeedsRead, rep.Full+"\n\n"+manyLines(30)
	m := openChat(t, envShell(t, 150, 45, rep), "master")
	m = keys(t, pickReport(t, m, rep.ID), kEnter)
	m = tap(t, m, kTab, kEnter) // from the messages to its card, then its button
	st := bnShared(t)
	m = step(t, m, pollMsg{snap: takeSnapshot(st, shellNow), at: shellNow}) // the poll after it
	if pane := strings.Join(threadLines(m), "\n"); !m.feed.unread.read[rep.ID] || chatCardText(m) != nil || !strings.Contains(pane, "line30") {
		t.Fatalf("read %v, state %v:\n%s", m.feed.unread.read[rep.ID], m.ui.compose.focus, screen(m))
	}
}

// With a question's card under the thread, a report unfolded is read and its head
// placed over that card at once: the next poll moves nothing, however it was
// unfolded, for a report the thread has room for and for one it has not.
// Nor does it move a plain message the envelope goes to.
func TestChatWhatIsOpenedStaysOverTheNextPoll(t *testing.T) {
	history := func(t *testing.T, m Model, id string) Model {
		for m = keys(t, m, kTab); m.ui.compose.focus == chatHistory; m = keys(t, m, kUp) {
			if got, _ := chatReportOfKey(m.ui.compose.chat.sel); got == id {
				return keys(t, m, kEnter)
			}
		}
		t.Fatalf("History never came to the report:\n%s", screen(m))
		return m
	}
	click := func(t *testing.T, m Model, _ string) Model { return clickText(t, m, "the-one") }
	for _, c := range []struct {
		name, agent, asks string
		envelope          bool
		open              func(*testing.T, Model, string) Model // nil: the envelope is the whole gesture
	}{
		{"enter in history", "master", "master", false, history},
		{"a click on its head", "master", "master", false, click},
		{"the envelope, then a click", "master", "master", true, click},
		{"a plain message, the envelope", "master", "coder", true, nil},
	} {
		t.Run(c.name, func(t *testing.T) {
			for _, lines := range []int{12, 30} {
				body, want := "", "the-one"
				for i := range lines {
					body += fmt.Sprintf("\n\nbody %02d", i)
				}
				ev := envReport(-10*time.Minute, c.agent, "the-one")
				ev.Full += body
				if c.open == nil {
					ev, want = envPlain(-10*time.Minute, c.agent, "the-one"+body), "the-one"
				}
				ask := bus.Ask{ID: idAt(shellNow, -5*time.Minute), From: c.asks, Title: "way", State: "open", CreatedAt: shellNow.Add(-5 * time.Minute).UnixMilli(),
					Questions: []bus.AskQuestionState{{AskQuestion: bus.AskQuestion{ID: "q1", Question: "Which way?", Options: []bus.AskOption{{Label: "left"}, {Label: "right"}}}}}}
				st := bnShared(t)
				st.agents["coder"] = &agentState{state: "idle", stateAt: shellNow, lastSeen: shellNow, registered: true}
				poll := func(m Model, d time.Duration) Model {
					s := takeSnapshot(st, shellNow.Add(d))
					s.asks = []bus.Ask{ask}
					return step(t, m, pollMsg{snap: s, at: shellNow.Add(d)})
				}
				head := func(m Model) int {
					return slices.IndexFunc(paneText(m), func(l string) bool { return strings.Contains(l, want) })
				}
				m := envShell(t, 150, 45, ev, bus.Event{ID: ask.ID, Kind: "cmd", Type: bus.CmdAsk, From: c.asks, Target: "people", Message: "Which way?"})
				m = poll(m, time.Second)
				if c.envelope {
					m = envNext(t, m, "click")
				} else {
					m = openChat(t, m, "master")
				}
				if c.open != nil {
					m = c.open(t, poll(m, 2*time.Second), ev.ID)
				}
				at := head(m)
				if at < 0 || !m.feed.unread.read[ev.ID] {
					t.Fatalf("%d paragraphs: opened at row %d, read %v:\n%s", lines, at, m.feed.unread.read[ev.ID], screen(m))
				}
				if m = poll(m, 3*time.Second); head(m) != at {
					t.Errorf("%d paragraphs: at row %d once opened, row %d after the poll (-1: gone)", lines, at, head(m))
				}
				if f := shownItem(m); c.asks == c.agent && f != "ask:"+ask.ID {
					t.Errorf("%d paragraphs: %q waits next, want the question", lines, f)
				}
			}
		})
	}
}

// Opening the chat on master, by c, "master N new" or T, leaves its last
// line unread when it is a report; a plain last line is read, as before.
func TestOpeningMastersChatReadsNoReport(t *testing.T) {
	open := map[string]func(*testing.T, Model) Model{
		"c": func(t *testing.T, m Model) Model { return openMasterChatShell(t, m) },
		"T": func(t *testing.T, m Model) Model {
			m, cmd := pressCmd(t, m, 'T')
			return chatRun(t, m, cmd)
		},
		"master N new": func(t *testing.T, m Model) Model {
			x, y := chipX(t, m, hitChat)
			m, cmd := update(t, m, clickMsg(x, y))
			return chatRun(t, m, cmd)
		},
	}
	gone := idAt(shellNow, -time.Hour)
	for how, do := range open {
		for what, c := range map[string]struct {
			ev   bus.Event
			want int
		}{
			"a report": {envReport(time.Minute, "master", "last-line"), 1},
			"a notice alone": {bus.Event{ID: idAt(shellNow, time.Minute), Kind: "cmd", Type: bus.CmdDirective, From: "master", Target: "charlie", Ref: gone,
				Message: "Report " + gone + " for you (full text: agentbus reports " + gone + "): last-line"}, 1},
			"a message": {envPlain(time.Minute, "master", "last-line"), 0},
		} {
			if how == "T" && what != "a report" {
				continue // T opens the chat on an open card: neither of the others is one
			}
			t.Run(how+"/"+what, func(t *testing.T) {
				m := envShell(t, 150, 45)
				m.cache_().ChatSeen = idAt(shellNow, -time.Second)
				m = do(t, step(t, m, tailMsg{events: []bus.Event{c.ev}}))
				if !chatShows(m, "master", "last-line") {
					t.Fatalf("the chat does not show it:\n%s", screen(m))
				}
				if n := activityUnread(m.feed.feed); n != c.want {
					t.Errorf("%d unread, want %d", n, c.want)
				}
			})
		}
	}
}

// A long report answers a click wherever it stands: first in the thread, first
// of a day, after a message of its day; again, which folds it back; the row
// above it unfolds nothing.
func TestChatReportAnswersWhereverItStands(t *testing.T) {
	day := 24 * time.Hour
	long := func(d time.Duration, words string) bus.Event {
		ev := envReport(d, "coder", words)
		ev.Full += "\n\n" + manyLines(30)
		return ev
	}
	for name, evs := range map[string][]bus.Event{
		"first in the thread":  {long(-2*day, "the-report")},
		"first of its day":     {envPlain(-2*day, "coder", "a message"), long(-day, "the-report")},
		"after a message":      {envPlain(-2*time.Minute, "coder", "a message"), long(-time.Minute, "the-report")},
		"after another report": {envReport(-2*time.Minute, "coder", "another"), long(-time.Minute, "the-report")},
	} {
		t.Run(name, func(t *testing.T) {
			m := openChat(t, envShell(t, 150, 45, evs...), "coder")
			key := "e:report:" + evs[len(evs)-1].ID
			x, y := textAt(t, m, "· the-report")
			m = step(t, m, clickMsg(x, y-1)) // the row above holds nothing, or the time
			if c := m.ui.compose; c == nil || c.chat.whole[key] {
				t.Fatalf("a click above the report: chat %+v", c)
			}
			for _, want := range []bool{true, false} {
				m = clickText(t, m, "the-report")
				if c := m.ui.compose; c.focus != chatHistory || c.chat.sel != key || c.chat.whole[key] != want {
					t.Fatalf("a click: state %v sel %q unfolded %v, want %v\n%s", c.focus, c.chat.sel, c.chat.whole[key], want, screen(m))
				}
			}
		})
	}
}

// §C 5: a filter is named in the accent with a cross, whole at every width;
// a click on any of its cells clears it, one beside it does not; Esc clears
// it last, after the selection.
func TestActivityFilterIsClickedAway(t *testing.T) {
	for _, w := range []int{60, 80, 100, 120, 160, 236} {
		for _, f := range []string{"is:unread", "@coder", "é-" + strings.Repeat("long words ", 30)} {
			t.Run(fmt.Sprintf("%d/%.9s", w, f), func(t *testing.T) {
				m := envShell(t, w, 40, envReport(time.Minute, "coder", "é-"+strings.Repeat("long words ", 30)))
				m = keys(t, m, '3', 'f')
				m = keys(t, typeText(t, m, f), kEnter)
				x, y := textAt(t, m, "filter: ")
				row := []rune(strings.Split(screen(m), "\n")[y])
				n := strings.IndexRune(string(row[x:]), '×')
				if n < 0 {
					t.Fatalf("no cross: %q", string(row))
				}
				n = len([]rune(string(row[x:])[:n])) + 1 // filter: … ×
				if want := "filter: " + strings.TrimSpace(f) + "  ×"; len(f) < 20 && strings.ReplaceAll(string(row[x:x+n]), "\"", "") != want {
					t.Errorf("drawn %q, want %q", string(row[x:x+n]), want)
				}
				g := m.grid()
				for i := range n {
					if r := g.cells[y*g.w+x+i].st.Role; r != RoleAccent {
						t.Errorf("cell %d of the filter has role %v, want the accent", i, r)
						break
					}
				}
				for dx := -1; dx <= n; dx++ { // a cell before it, its own, a cell after
					m.ui.filter = parseFilter(f)
					m.refresh()
					m = step(t, m, clickMsg(x+dx, y))
					if on := dx >= 0 && dx < n; m.ui.filter.empty() != on || m.ui.focus != PanelActivity {
						t.Errorf("a click on cell %d of the filter's %d: cleared %v, want %v", dx, n, m.ui.filter.empty(), on)
					}
				}
			})
		}
	}
	for _, w := range []int{100, 120, 160} { // a long filter leaves the title its words: auto-scroll off, and what is new
		m := keys(t, envShell(t, w, 40, envReport(time.Minute, "coder", "one")), '3', 'f')
		m = keys(t, typeText(t, m, strings.Repeat("long words ", 30)), kEnter)
		m.ui.pause.Pause(0)
		m.refresh()
		row := strings.Split(screen(m), "\n")[m.layout.rect(PanelActivity).Y]
		if !strings.Contains(row, "auto-scroll off "+GlyphNone+" 0 new") || !strings.Contains(row, "filter: ") || !strings.Contains(row, "…  ×") {
			t.Errorf("%d: %q, want auto-scroll off and the filter's cross", w, row)
		}
	}
	m := keys(t, envShell(t, 150, 45, envReport(time.Minute, "coder", "one")), '3')
	if s := screen(m); !strings.Contains(s, "filter: none") || strings.Contains(s, "filter: none  ×") {
		t.Errorf("no filter: want \"filter: none\" without a cross")
	}
	m = keys(t, typeText(t, keys(t, m, 'f'), "@coder"), kEnter, kDown)
	if m.lists.activity.Selected() == "" {
		t.Fatal("fixture: no selection")
	}
	if m = keys(t, m, kEsc); m.ui.filter.empty() || m.lists.activity.Selected() != "" {
		t.Errorf("the first Esc: filter %q, selected %q; want the selection gone first", m.ui.filter.raw, m.lists.activity.Selected())
	}
	if m = keys(t, m, kEsc); !m.ui.filter.empty() {
		t.Errorf("the second Esc left the filter %q", m.ui.filter.raw)
	}
}
