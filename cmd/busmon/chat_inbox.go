package main

import (
	"cmp"
	"fmt"
	"slices"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/netbja/agent-bus-monitor/bus"
)

// The chat as the inbox (board-redesign §4.1, §5, §8 step 3): every item a
// Board card asks of the person is a card in master's thread, drawn from its
// record at its time; busmon sends nothing for it. A card is not a message.
// Its action is the one Now's v runs on the row it came from (nowPage); an
// ask is answered on the card over the input (chat_card.go).

// inboxCard is one item of the inbox: open while its record places it For
// you, else what the thread keeps of it: an ask's question and answers, a report's message.
type inboxCard struct {
	key     string // the item's source key (attnItem.Key), prefixed by its kind
	kind    string // the word its head names (inboxLabel)
	agent   string
	subject string
	say     string // the plain words under the head; never terminal text
	at      time.Time
	row     nowRow
	item    attnItem // an open card's: the entry it is (youKey, the For you line)
	askID   string   // an ask's card: the ask, its question unfolds in the chat
	open    bool
}

// inboxSeen is a card this busmon saw open, kept while it runs (§5, Q3: not
// after a restart): its first sight's time keeps its place, and a report's
// message stays in the thread once its card is gone.
type inboxSeen struct {
	card inboxCard
	gone bool
}

// inboxLabel is the one word a card's head names its kind by (§4.1).
func inboxLabel(rec nowRecord) string {
	switch {
	case rec.Kind == "foryou" && rec.Word == "wait":
		return "wait"
	case rec.Kind == "foryou":
		return "gate"
	}
	return rec.Kind
}

// inboxSay is the card's line under its head: the record's own words, else
// its kind's (§4.1). A wait's names the agent alone: no terminal text in the
// chat (refinements §3.3).
func inboxSay(rec nowRecord, r nowRow, agent string) string {
	switch {
	case rec.Kind == "foryou" && rec.Word == "wait":
		return agent + " waits on its terminal"
	case rec.say != "":
		return rec.say
	case rec.Kind == "request":
		return "request to you · " + cmp.Or(rec.From, r.Owner) + " · " + r.Subject
	case rec.Kind == "plan":
		_, id, _ := strings.Cut(r.Key, ":")
		return "plan task " + id + " waits for you, no question asked"
	case rec.Kind == "acl":
		return "ACL: " + cmp.Or(r.Phrase, r.Subject)
	}
	return cmp.Or(r.Phrase, r.Subject)
}

// inboxOpen are the open cards, oldest first: each item of the Board's
// cards with an item, master's reply on an exchange left out (a message of
// the thread already, §4.1's last row).
func (m *Model) inboxOpen() []inboxCard {
	var out []inboxCard
	for _, c := range m.board.You {
		for _, it := range c.Attn {
			if !it.entry() {
				continue
			}
			i := slices.IndexFunc(c.Row.Records, func(r nowRecord) bool { return r.ID == it.Key && r.Kind == it.Kind })
			if i < 0 {
				continue
			}
			rec := c.Row.Records[i]
			agent := cmp.Or(it.Agent, c.Row.Owner)
			if inboxLabel(rec) == "gate" { // a gate's item names its challenger, the person often: the card names the gated agent
				agent = cmp.Or(rec.To, c.Row.Owner, agent)
			}
			card := inboxCard{key: it.Kind + ":" + it.Key, kind: inboxLabel(rec), agent: agent, subject: c.Row.Subject,
				say: inboxSay(rec, c.Row, agent), at: it.Since, row: c.Row, item: it, open: true}
			if rec.Kind == "ask" {
				card.askID = rec.ID
			}
			if card.kind == "wait" {
				card.subject = "" // its subject may be the agent's status; the card names the agent only
			}
			if s, ok := m.ui.inbox[card.key]; ok && !s.card.at.IsZero() { // its first sight: a record stamped each poll stays put
				card.at = s.card.at
			}
			out = append(out, card)
		}
	}
	slices.SortStableFunc(out, func(x, y inboxCard) int { return x.at.Compare(y.at) })
	return out
}

// inboxSeeOpen records the poll's open cards; one seen before and gone is
// gone, and back again open again.
//
// Before the first poll lands nothing is recorded: busmon knows only the
// tail's statuses then, not the asks or their answers, and a card drawn
// from them was never open.
func (m *Model) inboxSeeOpen(now time.Time) {
	if !m.snap.polled {
		return
	}
	open := m.inboxOpen()
	if m.ui.inbox == nil {
		m.ui.inbox = map[string]inboxSeen{}
	}
	here := map[string]bool{}
	for _, c := range open {
		here[c.key] = true
		if c.at.IsZero() {
			c.at = now
		}
		m.ui.inbox[c.key] = inboxSeen{card: c}
	}
	for k, s := range m.ui.inbox {
		if !here[k] && !s.gone {
			s.gone = true
			m.ui.inbox[k] = s
		}
	}
}

// inboxCards are what master's thread draws of the inbox, oldest first: the open
// cards; the asks answered inside the thread's window, from the hash, whatever the
// stream kept; and the reports whose card is gone. Nothing else that ended leaves a
// line (busmon-chat-simple-design §4.8): what the person did is drawn from chatRows.
func (m *Model) inboxCards(ch *chatView) []inboxCard {
	out := m.inboxOpen()
	floor := m.chatFloor(ch.days)
	for _, a := range m.snap.asks {
		if a.Open() > 0 || a.ReplacedBy != "" || time.UnixMilli(a.CreatedAt).Before(floor) || !m.askKept(a) {
			continue
		}
		out = append(out, inboxCard{key: "ask:" + a.ID, kind: "ask", agent: a.From, subject: a.Title, at: time.UnixMilli(a.CreatedAt), askID: a.ID})
	}
	for _, s := range m.ui.inbox {
		if c := s.card; s.gone && strings.HasPrefix(c.key, "report:report:") {
			c.open = false
			out = append(out, c)
		}
	}
	slices.SortStableFunc(out, func(x, y inboxCard) int {
		return cmp.Or(x.at.Compare(y.at), strings.Compare(x.key, y.key))
	})
	return out
}

// askKept: the closed ask a stays in the thread: a question somebody answered; a
// promotion's or a draft's, which is a card and no message, only when it was answered from here.
func (m *Model) askKept(a bus.Ask) bool {
	d := m.snap.planState.draft
	card := d.has && d.rec.Ask == a.ID || slices.ContainsFunc(a.Questions, func(q bus.AskQuestionState) bool { return bus.PromoteQuestion(q.ID) })
	return slices.ContainsFunc(a.Questions, func(q bus.AskQuestionState) bool {
		return q.Answer != nil && !q.Answer.Withdrawn && (!card || m.cache_().sentAnswer(a.ID, q.ID, q.Answer.Value()))
	})
}

// askOf is the ask a draft's or promotion's card stands for: its record's
// id, the ask's (now_model.go addAsks).
func (r nowRow) askOf() string {
	for _, rec := range r.Records {
		if rec.Kind == "ask" || rec.Kind == "draft" || rec.Kind == "promote" {
			return rec.ID
		}
	}
	return ""
}

// chatInbox: the thread is master's, the one the inbox's cards are drawn in:
// the pilot's, whatever its name (masterName).
func (m *Model) chatInbox(ch *chatView) bool { return ch != nil && ch.agent == m.masterName() }

// chatQuestions are the questions the thread's input answers: the agent's
// own pending ones, and in master's thread every ask card's (§4.1).
func (m *Model) chatQuestions(ch *chatView) []chatQuestion {
	if !m.chatInbox(ch) {
		return m.chatAsks(ch.agent)
	}
	var out []chatQuestion
	for _, c := range m.inboxOpen() {
		if c.askID == "" {
			continue
		}
		if q, ok := m.askQuestion(c.askID); ok {
			out = append(out, q)
		}
	}
	return out
}

// askQuestion is ask id's first unanswered question, an answer sent from
// here counted.
func (m *Model) askQuestion(id string) (chatQuestion, bool) {
	a, ok := findAsk(m.snap.asks, id)
	if !ok || a.Open() == 0 {
		return chatQuestion{}, false
	}
	for _, q := range m.withLocalAnswers(a).Questions {
		if q.Answer == nil {
			return chatQuestion{at: time.UnixMilli(a.CreatedAt), askID: a.ID, qid: q.ID, text: q.Question, options: q.Options}, true
		}
	}
	return chatQuestion{}, false
}

// inboxSig names what master's thread draws of the inbox: its reports. An ask's
// question is in chatAskSig's part of the signature.
func (m *Model) inboxSig(ch *chatView) string {
	if !m.chatInbox(ch) {
		return ""
	}
	var b strings.Builder
	b.WriteString("\x02")
	for _, c := range m.inboxCards(ch) {
		fmt.Fprintf(&b, "\x01%s\x00%t", c.key, c.open)
	}
	return b.String()
}

// inboxCardKey prefixes a card's rows in chatView.keys.
const inboxCardKey = "k:"

// inboxMsgKey is the thread's row key of the message card c stands for: a
// report's, when the thread draws it; "" none. The ids correlate, never the
// text (chat v2.1 §3).
func inboxMsgKey(ch *chatView, c inboxCard) string {
	id, ok := strings.CutPrefix(c.key, "report:report:")
	if !ok || ch == nil {
		return ""
	}
	for _, e := range ch.entries {
		if e.stream == "report" && e.id == id {
			return "e:report:" + id
		}
	}
	return ""
}

// composeSendKey is the key that sends in the chat, as its footer names it:
// Ctrl+S, or Enter while input.enter_sends is on (setEnterSends).
func composeSendKey() string {
	for _, b := range composeBindings {
		if b.Act == ActSend {
			return keyCap(b.Keys)
		}
	}
	return "Ctrl+S"
}

// chatAgentRole is an agent's name colour in the chat: master's mint, else
// its provider's (chatRows).
func (m *Model) chatAgentRole(name string) Role {
	if name == "master" {
		return RoleOK
	}
	if st := m.snap.agents[name]; st != nil {
		return providerRole(st.provider, RoleText)
	}
	return RoleText
}

// inboxStrip is the header's strip from master's chat's open cards
// (board-redesign §4.2): the merges, the rest to decide; decide + merge is
// the one count, "◆ N for you".
func (m *Model) inboxStrip(unread int) queueStrip {
	q := queueStrip{unread: unread}
	for _, c := range m.inboxOpen() {
		if c.kind == "merge" {
			q.merge++
		} else {
			q.decide++
		}
	}
	return q
}

// openItemChat is the chat at it, an item of the Board card keyed key (dev-review
// §B): a question in master's thread, which lists every open one and draws
// the focused one's options. In its agent's own thread instead, where it is a
// message and the answer goes to who asked: a report from another agent, and
// master's reply on the card, whose chip goes on as c does.
func (m *Model) openItemChat(key string, it attnItem) tea.Cmd {
	row := ""
	switch it.Kind {
	case "report":
		if it.Agent != m.masterName() {
			row = "e:" + it.Key // report:<id>
		}
	case "chat":
		row = "e:cmd:" + it.Key
	}
	if row != "" {
		if it.Kind == "chat" {
			m.openMasterChat()
		} else {
			m.openMessageCompose("", it.Agent)
		}
		cmd := m.chatSync()
		if c := m.ui.compose; c.chat != nil && slices.Contains(c.chat.keys, row) {
			if it.Kind == "chat" {
				m.attachCardChip(key)
			}
			m.chatShowWhole(c, row)
			return cmd
		} // else not in that thread (an agent with no status, a report older than it): master's names it
	}
	return m.openInboxAt(it.Kind + ":" + it.Key)
}

// openInboxAt is the chat on master focused on its open card keyed key (""
// the oldest) and scrolled to it.
func (m *Model) openInboxAt(key string) tea.Cmd {
	m.openMasterChat()
	cmd := m.chatSync()
	c := m.ui.compose
	if c == nil || !m.chatInbox(c.chat) {
		return cmd
	}
	c.chat.cardShut = false // asked for
	c.chat.focus = key      // "": T goes back to the oldest card, even on a kept thread (chat-v3-plan §2.1)
	m.chatLayout(c)
	if d, ok := m.chatCardOf(c); ok {
		m.chatShowWhole(c, inboxCardKey+d.item.key)
	}
	return cmd
}

// chatShow scrolls the thread so key's first row is in view.
func (m *Model) chatShow(c *composeState, key string) { m.chatScrollTo(c, key, false) }

// chatShowWhole scrolls the thread so all of key's rows are in view (the
// first ones, of more than fit): what was opened to be read, wherever the
// thread was left.
func (m *Model) chatShowWhole(c *composeState, key string) { m.chatScrollTo(c, key, true) }

func (m *Model) chatScrollTo(c *composeState, key string, whole bool) {
	ch := c.chat
	at := slices.Index(ch.keys, key)
	if k, ok := strings.CutPrefix(key, inboxCardKey); ok && at < 0 { // a pending card has no row: its report's message has (chat v2.1 §3)
		if mk := inboxMsgKey(ch, inboxCard{key: k}); mk != "" {
			at = slices.Index(ch.keys, mk)
		}
	}
	if at < 0 {
		return
	}
	last := at
	for whole && last+1 < len(ch.keys) && ch.keys[last+1] == ch.keys[at] {
		last++
	}
	_, tr, _, _ := m.chatZones(c)
	top := max(0, len(ch.keys)-ch.back-tr.H)
	if at >= top && last < len(ch.keys)-ch.back {
		return
	}
	ch.back = max(0, len(ch.keys)-at-tr.H)
	m.chatLayout(c)
}
