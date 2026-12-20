package main

import (
	"strings"
	"testing"
	"time"

	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/internal/finedraw"
	"github.com/netbja/agent-bus-monitor/plan"
)

// board-plan-k K2b (board-plan-refinements §7, §8): a message the person
// sends from a card (its chip's context) puts ‹ on that card's strip, and
// the card's drawer shows its last exchange, two messages.

// A person's message with a card's context joins that card as ‹; its
// context wins over the thread it replies on. An agent's message saying a
// context, or a context no card is drawn for, joins as before.
func TestMotionMessageFromACard(t *testing.T) {
	msg := func(id, ctx string, human bool) bus.Event {
		return bus.Event{ID: id, Kind: "cmd", Type: bus.CmdDirective, From: "charlie", Target: "coder", Human: human, Context: ctx, Ref: "r1"}
	}
	for _, c := range []struct {
		e    bus.Event
		key  string
		kind motionKind
	}{
		{msg("1-0", "task:t1", true), "task:t1", motionMessage},
		{msg("2-0", "pr:42", true), "merge:pr:42", motionMessage},
		{msg("3-0", "board:t2", true), "req:t2", motionMessage},
		{msg("4-0", "thread:9-0", true), "thr:9-0", motionMessage},
		{msg("5-0", "task:t1", false), "thr:r1", motionDirective},    // an agent's: not the person's
		{msg("6-0", "agent:coder", true), "thr:r1", motionDirective}, // no card for an agent
		{msg("7-0", "", true), "thr:r1", motionDirective},
		{bus.Event{ID: "8-0", Kind: "cmd", Type: bus.CmdReply, Human: true, Context: "task:t1", Task: "t3"}, "task:t3", motionMessage},
		{bus.Event{ID: "9-0", Kind: "status", Human: true, Context: "task:t1"}, "", motionStatus},
	} {
		if k, kind := motionKeyOf(c.e), motionKindOf(c.e); k != c.key || kind != c.kind {
			t.Errorf("%s: key %q kind %v, want %q %v", c.e.ID, k, kind, c.key, c.kind)
		}
	}
	withRendering(t, finedraw.ModeASCII)
	if g := motionGlyph(motionMessage); g != "<" {
		t.Errorf("ASCII ‹ is %q", g)
	}
	withRendering(t, finedraw.ModeFine)
	if g := motionGlyph(motionMessage); g != GlyphChoiceL {
		t.Errorf("‹ is %q", g)
	}
}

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
	m, _ := boardShell(t, 160, 45, nil)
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
	m.refresh() // the pane rebuilt on the selected card (board-redesign §3.2)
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
	m, _ := boardShell(t, 160, 45, nil)
	mm, _ := m.Update(tailMsg{events: []bus.Event{{ID: msID(shellNow.Add(-time.Second)), Kind: "cmd", Type: bus.CmdDirective,
		From: "charlie", Target: "coder", Human: true, Context: "task:spec-review", Message: "ping"}}, backfill: true})
	m = mm.(Model)
	m.selectCardKey("task:spec-review")
	if d, i := exchangeOf(m, "you? (unverified): ping"); i < 0 || strings.Contains(d, "coder (unverified):") {
		t.Fatalf("drawer:\n%s", d)
	}
}

// The strip as busmon draws it: the person's message from spec-review's card
// puts ‹ on that card's strip, after the reply's ›.
func TestStripShowsAMessageFromTheCard(t *testing.T) {
	pinLocal(t)
	withRendering(t, finedraw.ModeFine)
	m, _ := boardShell(t, 236, 60, nil)
	m.motion.clock = func() time.Time { return shellNow }
	evs := []bus.Event{
		{ID: msID(shellNow.Add(-3 * time.Second)), Kind: "cmd", Type: bus.CmdDirective, From: "master", Target: "coder", Task: "spec-review", Message: "go"},
		{ID: msID(shellNow.Add(-2 * time.Second)), Kind: "cmd", Type: bus.CmdDirective, From: "charlie", Target: "coder", Human: true, Context: "task:spec-review", Message: "how is it?"},
	}
	mm, _ := m.Update(tailMsg{events: evs, backfill: true})
	m = mm.(Model)
	if got := m.motion.Strip("task:spec-review"); len(got) != 2 || got[1].Kind != motionMessage {
		t.Fatalf("spec-review's history %v", got)
	}
	if plain := m.grid().plain(); !strings.Contains(plain, GlyphPrompt+"──"+GlyphChoiceL+"─") {
		t.Fatalf("no › then ‹ on the screen:\n%s", plain)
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
// drawerMax lines, the exchange whole, the keys line last.
func TestDrawerExchangeKeepsTheCap(t *testing.T) {
	pinLocal(t)
	long := strings.Repeat("a question that goes on and on about the width rule ", 12) + "QEND?"
	m, _ := boardShell(t, 80, 45, func(s *snapshot) {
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
	if len(d) > paneMost(m)+1 || i < 0 || j != i+1 || !strings.Contains(d[len(d)-1], "v page") { // the keys line last: the box closes the drawer, no blank under it (board-v3-plan §3.3)
		t.Fatalf("drawer %d lines (exchange at %d, %d):\n%s", len(d), i, j, all)
	}
}

// The feed keeps arrival order: an older exchange read after a newer one
// (a backfill behind the live tail) is still the older; the drawer shows
// the newest two by id.
func TestDrawerExchangeIsByIDNotArrival(t *testing.T) {
	pinLocal(t)
	m, _ := boardShell(t, 160, 45, nil)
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
