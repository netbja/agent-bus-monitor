package main

import (
	"strings"
	"testing"
	"time"

	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/plan"
)

// board-plan-k K2b (board-plan-refinements §7): the card's drawer shows its
// last exchange, two messages, from a card (its chip's context). The ‹ on
// the card's strip went with the strip (board-plan-chat-r3 §1.3).

// exchangeEvents: on spec-review's card, an old exchange, then the person's
// message (sent by busmon), coder's reply on it; around them a message
// without the context and an agent's reply to a message not from the card.
func exchangeEvents() (evs []bus.Event, mine string) {
	at := func(d time.Duration) string { return msID(shellNow.Add(-d)) }
	mine = at(20 * time.Second)
	evs = []bus.Event{
		{ID: at(50 * time.Second), Kind: "cmd", Type: bus.CmdDirective, From: "charlie", Target: "coder", Human: true, Context: "task:spec-review", Message: "older question"},
		{ID: at(40 * time.Second), Kind: "cmd", Type: bus.CmdReply, From: "coder", Target: "charlie", Ref: at(50 * time.Second), Message: "older answer"},
		{ID: at(30 * time.Second), Kind: "cmd", Type: bus.CmdDirective, From: "charlie", Target: "coder", Human: true, Message: "no card here"},
		{ID: mine, Kind: "cmd", Type: bus.CmdDirective, From: "charlie", Target: "coder", Human: true, Context: "task:spec-review", Message: "is the review\nmerged?"},
		{ID: at(10 * time.Second), Kind: "cmd", Type: bus.CmdReply, From: "coder", Target: "charlie", Ref: mine, Message: "yes\x1b[2J \u202eit is"},
		{ID: at(5 * time.Second), Kind: "cmd", Type: bus.CmdReply, From: "coder", Target: "charlie", Ref: at(30 * time.Second), Message: "unrelated"},
	}
	return evs, mine
}

// exchangeOf is the drawer's text, and the index of its line holding s (-1).
func exchangeOf(m Model, s string) (string, int) {
	lines := drawerText(m)
	for i, l := range lines {
		if strings.Contains(l, s) {
			return strings.Join(lines, "\n"), i
		}
	}
	return strings.Join(lines, "\n"), -1
}

func TestBoardDrawerShowsTheCardsLastExchange(t *testing.T) {
	pinLocal(t)
	m, _ := boardShell(t, 160, 55, nil) // 55 rows: the progress steps (board-plan-chat-r3 D§PR5) took 45's room
	evs, mine := exchangeEvents()
	m.cache_().Sent = []string{mine}
	mm, _ := m.Update(tailMsg{events: evs, backfill: true})
	m = mm.(Model)
	if !m.selectCardKey("task:spec-review") {
		t.Fatal("no spec-review card")
	}
	d, i := exchangeOf(m, "you: is the review merged?")
	if _, j := exchangeOf(m, "coder (unverified): yes"); i < 1 || j != i+1 {
		t.Fatalf("the drawer has not the last exchange, the person's then coder's (%d, %d):\n%s", i, j, d)
	}
	for _, not := range []string{"older", "no card here", "unrelated", "\x1b", "\u202e"} {
		if strings.Contains(d, not) {
			t.Errorf("the drawer holds %q:\n%s", not, d)
		}
	}
	if plain := m.grid().plain(); !strings.Contains(plain, "you: is the review merged?") || strings.Contains(plain, "\x1b") {
		t.Fatalf("the exchange is not drawn inert on the screen:\n%s", plain)
	}

	// A line busmon did not send is the person's only as said: unverified.
	m.cache_().Sent = nil
	m.refresh()                                                    // the pane rebuilt on the selected card (board-redesign §3.2)
	if d, i := exchangeOf(m, "you? (unverified): is the"); i < 0 { // the pane is a quarter now (board-v3-plan §3.1): the line cut sooner
		t.Fatalf("an unsent line drawn as you:\n%s", d)
	}

	// Another card's drawer, with no exchange, has none.
	m = keys(t, m, kEsc)
	for col := range m.board.Cols {
		for _, it := range m.board.Cols[col] {
			for _, c := range it.Cards {
				if c.Row.Key != "task:spec-review" && m.selectCardKey(c.Row.Key) {
					if d, i := exchangeOf(m, "(unverified):"); i >= 0 || strings.Contains(d, "is the review") {
						t.Fatalf("%s's drawer shows spec-review's exchange:\n%s", c.Row.Key, d)
					}
					return
				}
			}
		}
	}
	t.Fatal("no other card on the Board")
}

// One message alone is the exchange: the drawer shows it, and no reply.
func TestBoardDrawerExchangeOfOneMessage(t *testing.T) {
	pinLocal(t)
	m, _ := boardShell(t, 160, 55, nil) // 55 rows: the progress steps (board-plan-chat-r3 D§PR5) took 45's room
	mm, _ := m.Update(tailMsg{events: []bus.Event{{ID: msID(shellNow.Add(-time.Second)), Kind: "cmd", Type: bus.CmdDirective,
		From: "charlie", Target: "coder", Human: true, Context: "task:spec-review", Message: "ping"}}, backfill: true})
	m = mm.(Model)
	m.selectCardKey("task:spec-review")
	if d, i := exchangeOf(m, "you? (unverified): ping"); i < 0 || strings.Contains(d, "coder (unverified):") {
		t.Fatalf("drawer:\n%s", d)
	}
}

// cardKeyOfContext reads chipOf back: each card kind's chip names that card
// again; a chip of any other kind names none.
func TestCardKeyOfContextReadsTheChipBack(t *testing.T) {
	for _, key := range []string{"task:spec-review", "merge:pr:42", "req:t2", "thr:9-0"} {
		ch, ok := chipOf(PanelNow, key)
		if !ok || cardKeyOfContext(ch.ctx) != key {
			t.Errorf("%s: chip %q (%v) reads back as %q", key, ch.ctx, ok, cardKeyOfContext(ch.ctx))
		}
	}
	for _, ctx := range []string{"agent:coder", "ask:1-0", "plan:t1", "challenge:x", "task:", "task:a b", ""} {
		if k := cardKeyOfContext(ctx); k != "" {
			t.Errorf("%q names card %q", ctx, k)
		}
	}
}

// The exchange counts in the drawer's lines: beside a long "needs you", a
// merge item, a plan task and a long last message, the drawer stays at most
// drawerMax lines, the exchange whole, the keys in What to do.
func TestDrawerExchangeKeepsTheCap(t *testing.T) {
	pinLocal(t)
	long := strings.Repeat("a question that goes on and on about the width rule ", 12) + "QEND?"
	m, _ := boardShell(t, 80, 55, func(s *snapshot) { // 55 rows: the progress steps (board-plan-chat-r3 D§PR5) took 45's room
		a := s.asks[0]
		a.Task = "spec-review"
		a.Questions = []bus.AskQuestionState{{AskQuestion: bus.AskQuestion{ID: "q", Header: "q", Question: long,
			Options: []bus.AskOption{{Label: "yes"}, {Label: "no"}}}}}
		s.asks = []bus.Ask{a}
		s.mergeQ = bus.MergeQueueRecord{Items: []bus.MergeItem{{Number: 9, Title: "t", Branch: "coder/x", Head: specHead,
			Subjects: []string{"spec-review"}, CI: "green"}}}
		s.planState = planState{loaded: true, file: plan.File{Plan: "v0.40"},
			rows: []plan.Row{{Task: plan.Task{ID: "k2", Title: "t k2", Owner: "coder", Board: "spec-review"}, State: plan.InReview}}}
		s.cmdHistory = append(s.cmdHistory, threadReply(time.Minute, strings.Repeat("a reply line ", 40)))
	})
	evs, mine := exchangeEvents()
	m.cache_().Sent = []string{mine}
	mm, _ := m.Update(tailMsg{events: evs, backfill: true})
	m = mm.(Model)
	if !m.selectCardKey("task:spec-review") {
		t.Fatal("no spec-review card")
	}
	d := drawerText(m) // the detail pane on the selected card (board-redesign §3.2)
	all, i := exchangeOf(m, "you: is the review")
	_, j := exchangeOf(m, "coder (unverified): yes")
	if len(d) > paneMost(m)+1 || i < 0 || j != i+1 || !strings.Contains(todoOf(d), "v page") { // the keys in What to do, on top (board-plan-chat-r3 §1.2)
		t.Fatalf("drawer %d lines (exchange at %d, %d):\n%s", len(d), i, j, all)
	}
}

// The feed keeps arrival order: an older exchange read after a newer one
// (a backfill behind the live tail) is still the older; the drawer shows
// the newest two by id.
func TestDrawerExchangeIsByIDNotArrival(t *testing.T) {
	pinLocal(t)
	m, _ := boardShell(t, 160, 55, nil) // 55 rows: the progress steps (board-plan-chat-r3 D§PR5) took 45's room
	evs, _ := exchangeEvents()
	for _, part := range [][]bus.Event{evs[3:5], evs[:2]} { // the newer pair, then the older one
		mm, _ := m.Update(tailMsg{events: part, backfill: true})
		m = mm.(Model)
	}
	m.selectCardKey("task:spec-review")
	all, i := exchangeOf(m, "is the") // one line each, cut to the pane (a quarter, board-v3-plan §3.1)
	if _, j := exchangeOf(m, "coder (unverified): yes"); i < 0 || j != i+1 || strings.Contains(all, "older") {
		t.Fatalf("not the newest two by id (%d, %d):\n%s", i, j, all)
	}
}
