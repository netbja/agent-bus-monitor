package main

import (
	"strings"
	"testing"
	"time"

	"github.com/netbja/agent-bus-monitor/bus"
)

// board-plan K3b (refinements §7, §3.2 row 2): master's reply to the
// person while the chat is closed puts a c item on the card the exchange
// names (the context of the person's message, the chip's task); opening
// the chat reads it, never an ask's item.

// k3bShell is the Board with chipCard's card (coder's, In progress), an
// open ask on it when ask, and chat_seen an hour before the fixture's now.
func k3bShell(t *testing.T, ask bool) Model {
	t.Helper()
	pinLocal(t)
	m, _ := boardShell(t, 160, 45, func(s *snapshot) {
		if ask {
			s.asks = append(s.asks, bus.Ask{ID: "a9", From: "master", Title: "go?", State: "open", Task: "busmon-charm-b",
				Questions: []bus.AskQuestionState{{}}})
		}
	})
	m.cfg.cachePath = t.TempDir() + "/agent-bus-monitor.json"
	m.cache_().ChatSeen = idAt(shellNow, -time.Hour)
	return m
}

// chatItems are the board's c items from master's replies, by card key.
func chatItems(m Model) map[string][]attnItem {
	out := map[string][]attnItem{}
	add := func(cs []boardCard) {
		for _, c := range cs {
			for _, a := range c.Attn {
				if a.Kind == "chat" {
					out[c.Row.Key] = append(out[c.Row.Key], a)
				}
			}
		}
	}
	for _, col := range m.board.Cols {
		for _, it := range col {
			add(it.Cards)
		}
	}
	add(m.board.Queued)
	add(m.board.Other)
	return out
}

// inForYou says whether key's card carries an item: it counts in the
// header's "for you" (board-redesign §3.1: no column holds it).
func inForYou(m Model, key string) bool {
	for _, c := range m.board.You {
		if c.Row.Key == key {
			return true
		}
	}
	return false
}

func (m Model) person() string { return m.cfg.self }

// The person's message from the card's chat carries the card's context;
// master's reply on it puts one c item on that card, and only there.
func TestChatReplyPutsAnItemOnTheCardItNames(t *testing.T) {
	m := k3bShell(t, false)
	master, me := m.masterName(), m.person()
	asked := idAt(shellNow, -10*time.Minute)
	reply := idAt(shellNow, -5*time.Minute)
	m = step(t, m, tailMsg{events: []bus.Event{
		{ID: asked, Kind: "cmd", Type: bus.CmdDirective, From: me, Target: master, Message: "is this one stuck?", Context: chipCard},
		{ID: reply, Kind: "cmd", Type: bus.CmdReply, From: master, Target: me, Ref: asked, Message: "no, it waits on review"},
	}})
	items := chatItems(m)
	if len(items) != 1 || len(items[chipCard]) != 1 {
		t.Fatalf("the c items %+v, want one on %s", items, chipCard)
	}
	if it := items[chipCard][0]; it.Jump != "c" || it.Key != reply || it.Agent != master {
		t.Fatalf("the item %+v", it)
	}
	if !inForYou(m, chipCard) {
		t.Fatalf("the card has no item")
	}
	if !strings.Contains(boardColText(m, boardInProgress), GlyphGate+" answer") {
		t.Fatalf("the card does not say master replied:\n%s", screen(m))
	}
}

// The context is the exchange's: a reply on the person's reply on master's
// message, the chip on the person's first message, two hops back; or
// master's own message's context; one card holds one item, the newest.
func TestChatReplyFollowsTheExchangeToItsContext(t *testing.T) {
	m := k3bShell(t, false)
	master, me := m.masterName(), m.person()
	root := idAt(shellNow, -20*time.Minute)
	first := idAt(shellNow, -15*time.Minute)
	again := idAt(shellNow, -12*time.Minute)
	second := idAt(shellNow, -8*time.Minute)
	m = step(t, m, tailMsg{events: []bus.Event{
		{ID: root, Kind: "cmd", Type: bus.CmdDirective, From: me, Target: master, Message: "status?", Context: chipCard},
		{ID: first, Kind: "cmd", Type: bus.CmdReply, From: master, Target: me, Ref: root, Message: "in review"},
		{ID: again, Kind: "cmd", Type: bus.CmdReply, From: me, Target: master, Ref: first, Message: "by whom?"},
		{ID: second, Kind: "cmd", Type: bus.CmdReply, From: master, Target: me, Ref: again, Message: "foureyes"},
	}})
	items := chatItems(m)
	if len(items) != 1 || len(items[chipCard]) != 1 || items[chipCard][0].Key != second {
		t.Fatalf("the c items %+v, want one on %s, the newest reply %s", items, chipCard, second)
	}

	m = k3bShell(t, false)
	own := idAt(shellNow, -3*time.Minute)
	m = step(t, m, tailMsg{events: []bus.Event{
		{ID: own, Kind: "cmd", Type: bus.CmdDirective, From: master, Target: me, Message: "look at this card", Context: chipCard},
	}})
	if items := chatItems(m); len(items) != 1 || len(items[chipCard]) != 1 || items[chipCard][0].Key != own {
		t.Fatalf("master's own context: %+v", items)
	}
}

// What makes no item: master's reply read before (not after chat_seen), a
// reply on an exchange naming no card, master's message to an agent,
// another agent's reply to the person on a card's exchange, a report's
// notice, a context on another agent's message up the refs, refs in a
// loop, a context naming no card on the board (and no row made for it).
func TestChatReplyNoItem(t *testing.T) {
	base := k3bShell(t, false)
	master, me := base.masterName(), base.person()
	rows := len(base.nowM.Rows)
	asked := idAt(shellNow, -2*time.Hour)
	rep := idAt(shellNow, -4*time.Minute)
	for name, evs := range map[string][]bus.Event{
		"read before chat_seen": {
			{ID: asked, Kind: "cmd", Type: bus.CmdDirective, From: me, Target: master, Message: "?", Context: chipCard},
			{ID: idAt(shellNow, -90*time.Minute), Kind: "cmd", Type: bus.CmdReply, From: master, Target: me, Ref: asked, Message: "old"},
		},
		"no context": {
			{ID: idAt(shellNow, -10*time.Minute), Kind: "cmd", Type: bus.CmdDirective, From: me, Target: master, Message: "?"},
			{ID: idAt(shellNow, -5*time.Minute), Kind: "cmd", Type: bus.CmdReply, From: master, Target: me, Ref: idAt(shellNow, -10*time.Minute), Message: "a"},
		},
		"to an agent": {
			{ID: idAt(shellNow, -5*time.Minute), Kind: "cmd", Type: bus.CmdDirective, From: master, Target: "coder", Message: "go", Context: chipCard},
		},
		"another agent's reply": {
			{ID: idAt(shellNow, -10*time.Minute), Kind: "cmd", Type: bus.CmdDirective, From: me, Target: "coder", Message: "?", Context: chipCard},
			{ID: idAt(shellNow, -5*time.Minute), Kind: "cmd", Type: bus.CmdReply, From: "coder", Target: me, Ref: idAt(shellNow, -10*time.Minute), Message: "a"},
		},
		"a report's notice": {
			{ID: rep, Kind: "report", Agent: master, To: me, Message: "a report", Full: "a report"},
			{ID: idAt(shellNow, -3*time.Minute), Kind: "cmd", Type: bus.CmdDirective, From: master, Target: me, Ref: rep, Context: chipCard,
				Message: "Report " + rep + " for you (full text: agentbus reports " + rep + "): a report"},
		},
		"a notice whose report is not at hand": { // a report's notice is For you's own (§3.2 row 1)
			{ID: idAt(shellNow, -3*time.Minute), Kind: "cmd", Type: bus.CmdDirective, From: master, Target: me, Ref: rep, Context: chipCard,
				Message: "Report " + rep + " for you (full text: agentbus reports " + rep + "): a report"},
		},
		"a ref on another agent's message": { // only the person's and master's messages name the exchange
			{ID: idAt(shellNow, -10*time.Minute), Kind: "cmd", Type: bus.CmdReply, From: "coder", Target: master, Message: "?", Context: chipCard},
			{ID: idAt(shellNow, -5*time.Minute), Kind: "cmd", Type: bus.CmdReply, From: master, Target: me, Ref: idAt(shellNow, -10*time.Minute), Message: "a"},
		},
		"refs in a loop": { // the walk ends
			{ID: idAt(shellNow, -10*time.Minute), Kind: "cmd", Type: bus.CmdReply, From: me, Target: master, Ref: idAt(shellNow, -9*time.Minute), Message: "x"},
			{ID: idAt(shellNow, -9*time.Minute), Kind: "cmd", Type: bus.CmdReply, From: me, Target: master, Ref: idAt(shellNow, -10*time.Minute), Message: "y"},
			{ID: idAt(shellNow, -5*time.Minute), Kind: "cmd", Type: bus.CmdReply, From: master, Target: me, Ref: idAt(shellNow, -10*time.Minute), Message: "a"},
		},
		"a card not on the board": {
			{ID: idAt(shellNow, -5*time.Minute), Kind: "cmd", Type: bus.CmdDirective, From: master, Target: me, Message: "x", Context: "task:not-on-board"},
		},
	} {
		m := step(t, k3bShell(t, false), tailMsg{events: evs}) // its own feed: the Model's feed is shared by copies
		if items := chatItems(m); len(items) != 0 {
			t.Errorf("%s: c items %+v", name, items)
		}
		if len(m.nowM.Rows) != rows {
			t.Errorf("%s: %d rows, want %d (no row made)", name, len(m.nowM.Rows), rows)
		}
	}
}

// c on the card opens the chat on master with the card's chip, and reads
// the item: it goes at once, with the badge; the ask's item stays.
func TestChatOpenReadsTheCardItemNotTheAsk(t *testing.T) {
	m := k3bShell(t, true)
	master, me := m.masterName(), m.person()
	asked := idAt(shellNow, -10*time.Minute)
	reply := idAt(shellNow, -5*time.Minute)
	m = step(t, m, tailMsg{events: []bus.Event{
		{ID: asked, Kind: "cmd", Type: bus.CmdDirective, From: me, Target: master, Message: "?", Context: chipCard},
		{ID: reply, Kind: "cmd", Type: bus.CmdReply, From: master, Target: me, Ref: asked, Message: "answered"},
	}})
	card, ok := m.boardCardOf(chipCard)
	if !ok || len(chatItems(m)[chipCard]) != 1 || !hasAttn(card, "ask") {
		t.Fatalf("before: %+v", card.Attn)
	}
	if !m.selectCardKey(chipCard) {
		t.Fatal("no card to select")
	}
	m, cmd := pressCmd(t, m, 'c')
	m = chatRun(t, m, cmd)
	m = runSaves(t, m, cmd)
	c := m.ui.compose
	if c == nil || c.recipient() != master || c.chip == nil || c.chip.ctx != chipCard {
		t.Fatalf("c on a card with master's reply: %+v", c)
	}
	if items := chatItems(m); len(items) != 0 {
		t.Fatalf("the item stays with the chat open: %+v", items)
	}
	if m.cache_().ChatSeen != reply || m.chatUnseen() != 0 {
		t.Fatalf("chat_seen %q unseen %d", m.cache_().ChatSeen, m.chatUnseen())
	}
	m = keys(t, m, kEsc)
	card, _ = m.boardCardOf(chipCard)
	if !hasAttn(card, "ask") || len(chatItems(m)) != 0 || !inForYou(m, chipCard) {
		t.Fatalf("after: %+v (the ask's item must stay)", card.Attn)
	}
}

func hasAttn(c boardCard, kind string) bool {
	for _, a := range c.Attn {
		if a.Kind == kind {
			return true
		}
	}
	return false
}
