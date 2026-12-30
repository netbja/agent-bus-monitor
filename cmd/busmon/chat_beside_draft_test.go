package main

import (
	"context"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/netbja/agent-bus-monitor/bus"
)

const ownWords = "my own words"

// draftHeld: s is in a chat on this screen, in a slot or held.
func draftHeld(m *Model, s string) bool {
	for _, c := range []*composeState{m.ui.compose, m.ui.beside} {
		if c != nil && c.kind == composeMessage && strings.Contains(c.area.value(), s) {
			return true
		}
	}
	for _, d := range m.ui.drafts {
		if strings.Contains(d.body, s) {
			return true
		}
	}
	for _, d := range m.ui.heldDrafts {
		if strings.Contains(d.body, s) {
			return true
		}
	}
	return false
}

// leaveDraft types ownWords to who and gives the page the keyboard.
func leaveDraft(t *testing.T, m Model, who string) Model {
	t.Helper()
	m.openMessageCompose("", who)
	m = keys(t, typeText(t, m, ownWords), kEsc)
	if m.ui.compose != nil || !draftHeld(&m, ownWords) {
		t.Fatal("fixture: no draft left")
	}
	return m
}

// draftsStand: each text is kept now, and still is once the chat was left,
// closed and opened again.
func draftsStand(t *testing.T, m Model, texts ...string) {
	t.Helper()
	for _, when := range []string{"at once", "the chat left", "the chat closed", "the chat open again"} {
		switch when {
		case "the chat left":
			for range 3 {
				if m.ui.compose != nil {
					m = keys(t, m, kEsc)
				}
			}
		case "the chat closed", "the chat open again":
			m = keys(t, m, 'c')
		}
		for _, s := range texts {
			if !draftHeld(&m, s) {
				t.Errorf("%s: %q is lost", when, s)
			}
		}
	}
}

// A draft left in the chat beside the page is that agent's draft for all that
// writes to it, as one left in its slot is over the page: it opens, busmon says
// so, and nothing is put over it.
func TestBesideDraftIsNeverWrittenOver(t *testing.T) {
	paths := map[string]func(t *testing.T, w int) Model{
		"reply to a report": func(t *testing.T, w int) Model {
			m := leaveDraft(t, shellWith(t, w, 50, shellConfig{w: &fakeWriter{left: 1}}, false), "coder")
			m.pushMessage(bus.Event{Kind: "report", Agent: "coder", ID: "9-1", Message: "preview", Full: "Done: the parser\n"}, shellNow)
			return keys(t, m, 'r')
		},
		"a waiting agent's page": func(t *testing.T, w int) Model {
			m := shellWith(t, w, 50, shellConfig{w: &fakeWriter{left: 1}}, false)
			who := ""
			for n, a := range m.snap.agents {
				if _, _, ok := lastReport(n, m.feed.feed); ok && a.openAsk == 0 {
					a.state, who = "waiting", n
					break
				}
			}
			if who == "" {
				t.Fatal("fixture: no agent with a report")
			}
			m = leaveDraft(t, m, who)
			m.pushAgent(who)
			if m.needQuote(who) == "" {
				t.Fatal("fixture: nothing to quote")
			}
			return keys(t, m, 'r')
		},
		"a merge problem": func(t *testing.T, w int) Model {
			m := leaveDraft(t, shellWith(t, w, 50, shellConfig{w: &fakeWriter{left: 1}}, false), "master")
			m.mergeProblemCompose(bus.MergeItem{Number: 7, Head: "abc"}, "other")
			return m
		},
		"a plan task's start": func(t *testing.T, w int) Model {
			f := newPlanFake(true)
			done := time.Now().Add(-time.Hour).UnixMilli()
			f.facts = map[string]bus.PlanFact{"roles": {Done: done}, "reload": {Done: done}}
			st := newPlanShared()
			pollOnce(context.Background(), f, st, 1)
			m := leaveDraft(t, shellOf(t, st, w, 40, &fakeWriter{}), "master")
			m = run(t, m, m.push(page{kind: ovPlanTask, key: "release"}))
			return keys(t, m, kEnter)
		},
	}
	for name, path := range paths {
		for _, w := range []int{140, 236} {
			t.Run(name, func(t *testing.T) {
				pinLocal(t)
				m := path(t, w)
				if c := m.ui.compose; c == nil || c.area.value() != ownWords || name != "a waiting agent's page" && !strings.Contains(m.ui.flash, "your unsent draft is open") {
					t.Errorf("%d columns: the draft is not the one open: %+v, flash %q", w, c, m.ui.flash)
				}
				draftsStand(t, m, ownWords)
			})
		}
	}
}

// An empty chat is no draft: opened, left empty and brought back by a resize, a
// reply puts its quote in.
func TestBesideEmptyChatIsNoDraft(t *testing.T) {
	pinLocal(t)
	m := keys(t, shellWith(t, 236, 50, shellConfig{w: &fakeWriter{left: 1}}, false), 'c', 'i', kEsc)
	for _, w := range []int{140, 236} {
		m = step(t, m, tea.WindowSizeMsg{Width: w, Height: 50})
	}
	if c := m.ui.beside; c == nil || c.recipient() != "master" || c.area.value() != "" {
		t.Fatalf("fixture: no empty chat with master: %+v", c)
	}
	m.pushMessage(bus.Event{Kind: "report", Agent: "master", ID: "9-1", Message: "preview", Full: "Done: the parser\n"}, shellNow)
	m = keys(t, m, 'r')
	if c := m.ui.compose; c == nil || c.area.value() == "" || strings.Contains(m.ui.flash, "unsent draft") {
		t.Errorf("no quote: %+v, flash %q", c, m.ui.flash)
	}
}

// closedAnswer types a free answer to master's question, which then closes.
func closedAnswer(t *testing.T, m Model, text string) Model {
	t.Helper()
	m = typeText(t, keys(t, m, '!', 'o'), text)
	if m.ui.compose == nil || m.ui.compose.kind != composeAnswer {
		t.Fatal("fixture: no free answer")
	}
	a := m.snap.asks[0]
	a.State = "withdrawn"
	m.snap.asks = append([]bus.Ask{a}, m.snap.asks[1:]...)
	m, cmd := pressCmd(t, m, kCtrlS)
	return run(t, m, cmd)
}

// A free answer whose question closed, made a message or left with Esc, keeps
// both texts, whoever the chat beside the page is with, its input empty or not.
func TestBesideOrphanAnswerKeepsBothTexts(t *testing.T) {
	const answer = "a long considered answer"
	for _, w := range []int{140, 236} {
		for _, who := range []string{"master", "coder"} {
			for _, empty := range []bool{false, true} {
				for _, send := range []bool{false, true} {
					pinLocal(t)
					m := shellWith(t, w, 50, shellConfig{w: &fakeWriter{left: 1}}, false)
					texts := []string{answer}
					if empty {
						m.openMessageCompose("", who)
						m = keys(t, m, kEsc)
					} else {
						m, texts = leaveDraft(t, m, who), append(texts, ownWords)
					}
					m = closedAnswer(t, m, answer)
					if send { // the second Ctrl+S makes it a message
						n, cmd := pressCmd(t, m, kCtrlS)
						m = run(t, n, cmd)
					} else {
						m = keys(t, m, kEsc)
						if c := m.ui.beside; empty && c != nil && c.recipient() == "master" && c.area.value() != answer {
							t.Errorf("the empty chat with its agent does not show the text kept: %q", c.area.value())
						}
					}
					t.Logf("%d columns, chat with %s, empty %v, made a message %v", w, who, empty, send)
					draftsStand(t, m, texts...)
				}
			}
		}
	}
}

// A send that failed gives its text back whatever the chat holds by then: a new
// text to the same agent, or another agent's empty input.
func TestBesideFailedSendKeepsBothTexts(t *testing.T) {
	const sent = "the first message"
	for _, w := range []int{140, 236} {
		for _, typing := range []bool{true, false} {
			pinLocal(t)
			m := shellWith(t, w, 50, shellConfig{w: &fakeWriter{left: 1}}, false)
			m.openMessageCompose("", "coder")
			m = typeText(t, m, ownWords) // written since the send
			if !typing {
				m = keys(t, m, kEsc)
			}
			m.chatSendDone(1, sendResultMsg{plan: sendPlan{tgt: "coder", body: sent}}, true)
			t.Logf("%d columns, typing %v", w, typing)
			draftsStand(t, m, ownWords, sent)
		}
	}
}

// Left empty, the chat beside the page shows the draft held for its agent, as
// it opens next over the page.
func TestBesideHeldDraftOpensNext(t *testing.T) {
	for _, w := range []int{140, 236} {
		pinLocal(t)
		m := shellWith(t, w, 50, shellConfig{w: &fakeWriter{left: 1}}, false)
		m.openMessageCompose("", "coder")
		m.ui.heldDrafts = []composeDraft{{to: "@coder", body: ownWords}}
		m = keys(t, m, kEsc, 'i')
		if c := m.ui.compose; c == nil || c.recipient() != "coder" || c.area.value() != ownWords || len(m.ui.heldDrafts) != 0 {
			t.Errorf("%d columns: %+v, held %+v", w, c, m.ui.heldDrafts)
		}
		draftsStand(t, m, ownWords)
	}
}
