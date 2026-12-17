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
// ask's options unfold in the chat, as chatAnswer unfolds a question.

// inboxCard is one item of the inbox: open while its record places it For
// you, else cleared, folded to one line with its outcome (§5).
type inboxCard struct {
	key     string // the item's source key (attnItem.Key), prefixed by its kind
	kind    string // the word its head names (inboxLabel)
	agent   string
	subject string
	say     string // the plain words under the head; never terminal text
	at      time.Time
	row     nowRow
	askID   string // an ask's card: the ask, its question unfolds in the chat
	open    bool
	outcome string    // a cleared card's: "answered "B" by you", "left the queue", "resumed", "resolved"
	cleared time.Time // when the outcome came: the answer's, else when busmon saw the card go
}

// inboxSeen is a card this busmon saw open, kept while it runs (§5, Q3: not
// after a restart): its first sight's time keeps its place in the thread,
// and the poll that no longer placed it is when it cleared.
type inboxSeen struct {
	card    inboxCard
	cleared time.Time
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
			if it.Kind == "chat" {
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
				say: inboxSay(rec, c.Row, agent), at: it.Since, row: c.Row, open: true}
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
// cleared at now. A card back again is open again. A wait gone because its
// agent now asks is forgotten, not cleared: an agent that asks publishes
// "waiting" with it, the tail brings that status before the poll reads the
// ask, and the ask's card is the same wait, not a resumed one.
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
		if !here[k] && s.cleared.IsZero() {
			if a := m.snap.agents[s.card.agent]; s.card.kind == "wait" && a != nil && a.openAsk > 0 {
				delete(m.ui.inbox, k)
				continue
			}
			s.cleared = now
			m.ui.inbox[k] = s
		}
	}
}

// inboxCards are master's thread's cards, oldest first: the open ones, the
// cleared ones this busmon saw, and the asks the hash still holds closed
// inside the thread's window (§5), drawn whole from it whatever the stream
// kept. skip: the asks whose answers the thread draws as a block already.
func (m *Model) inboxCards(ch *chatView, skip map[string]bool) []inboxCard {
	out := m.inboxOpen()
	fromHash := map[string]bool{}
	floor := m.chatFloor(ch.days)
	for _, a := range m.snap.asks {
		if a.Open() > 0 || a.ReplacedBy != "" || skip[a.ID] || time.UnixMilli(a.CreatedAt).Before(floor) {
			continue
		}
		fromHash[a.ID] = true
		out = append(out, m.inboxAskCleared(a))
	}
	for _, s := range m.ui.inbox {
		c := s.card
		if s.cleared.IsZero() || fromHash[c.askID] || fromHash[c.row.askOf()] || (c.askID != "" && skip[c.askID]) {
			continue
		}
		c.open, c.cleared = false, s.cleared
		switch c.kind {
		case "merge":
			c.outcome = "left the queue" // no record says merged (bus/mergequeue.go): never "merged"
		case "wait":
			c.outcome = "resumed"
		default:
			c.outcome = "resolved"
		}
		out = append(out, c)
	}
	slices.SortStableFunc(out, func(x, y inboxCard) int {
		return cmp.Or(x.at.Compare(y.at), strings.Compare(x.key, y.key))
	})
	return out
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

// inboxAskCleared is a closed ask's card from the hash: its title, its
// agent and its answers (§5).
func (m *Model) inboxAskCleared(a bus.Ask) inboxCard {
	c := inboxCard{key: "ask:" + a.ID, kind: "ask", agent: a.From, subject: a.Title, at: time.UnixMilli(a.CreatedAt), askID: a.ID}
	if slices.ContainsFunc(a.Questions, func(q bus.AskQuestionState) bool { return bus.PromoteQuestion(q.ID) }) {
		c.kind = "promote"
	} else if d := m.snap.planState.draft; d.has && d.rec.Ask == a.ID {
		c.kind = "draft"
	}
	n, said, by, last := 0, "", "", int64(0)
	for _, q := range a.Questions {
		if q.Answer == nil || q.Answer.Withdrawn {
			continue
		}
		n++
		said, by = cmp.Or(q.Answer.Choice, q.Answer.Text), q.Answer.By
		last = max(last, q.Answer.At)
	}
	switch {
	case n == 0:
		c.outcome = "closed"
	case len(a.Questions) == 1:
		c.outcome = `answered "` + nowFirstLine(said) + `"`
	default:
		c.outcome = fmt.Sprintf("answered %d/%d", n, len(a.Questions))
	}
	if n > 0 {
		if by == m.cfg.self || by == "" {
			by = "you"
		}
		c.outcome += " by " + by
	}
	if last > 0 {
		c.cleared = time.UnixMilli(last)
	}
	return c
}

// inboxFocus is the focused open card: the one the person chose while it is
// open, else the oldest (§4.1); "" when none is open.
func inboxFocus(ch *chatView, cards []inboxCard) string {
	first := ""
	for _, c := range cards {
		if !c.open {
			continue
		}
		if c.key == ch.focus {
			return c.key
		}
		if first == "" {
			first = c.key
		}
	}
	return first
}

// chatInbox: the thread is master's, the one the inbox's cards are drawn in.
func chatInbox(ch *chatView) bool { return ch != nil && ch.agent == "master" }

// chatQuestions are the questions the thread's input answers: the agent's
// own pending ones, and in master's thread every ask card's (§4.1).
func (m *Model) chatQuestions(ch *chatView) []chatQuestion {
	if !chatInbox(ch) {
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

// inboxSig names what master's thread draws of the inbox: every field a
// card's rows show (inboxRows: kind, agent, subject, words, outcome, cleared
// time; its time places it), and the focus. An ask's unfolded options are
// in askSigOf's part of the signature.
func (m *Model) inboxSig(ch *chatView) string {
	if !chatInbox(ch) {
		return ""
	}
	cards := m.inboxCards(ch, chatFormAsks(ch))
	var b strings.Builder
	b.WriteString("\x02" + inboxFocus(ch, cards))
	for _, c := range cards {
		fmt.Fprintf(&b, "\x01%s\x00%t\x00%s\x00%s\x00%s\x00%s\x00%s\x00%d\x00%d", c.key, c.open, c.kind, c.agent, c.subject, c.say, c.outcome, c.at.UnixMilli(), c.cleared.UnixMilli())
	}
	return b.String()
}

// chatFormAsks are the asks the thread draws the person's answers to as a
// block (chatForm): their cleared card would say it twice.
func chatFormAsks(ch *chatView) map[string]bool {
	out := map[string]bool{}
	for _, e := range ch.entries {
		if e.qid != "" {
			out[e.ref] = true
		}
	}
	return out
}

// inboxCardKey prefixes a card's rows in chatView.keys.
const inboxCardKey = "k:"

// inboxRows draws card c at width w. Open: "▸ ◆ kind · agent · subject" (▸
// on the focused one), its words, and on the focused one what the send key
// on an empty input does; an ask's unfolded options under it. Cleared: one
// line, "✓ kind · agent · subject · outcome time".
func (m *Model) inboxRows(ch *chatView, c inboxCard, focus string, w int) []Line {
	head := []string{c.kind}
	if c.agent != "" {
		head = append(head, Preview(c.agent))
	}
	if c.subject != "" {
		head = append(head, Preview(nowFirstLine(c.subject)))
	}
	if !c.open {
		words := strings.Join(head, " · ") + " · " + c.outcome
		if !c.cleared.IsZero() {
			words += " " + c.cleared.Local().Format("15:04")
		}
		return []Line{FitLine(Line{{Text: "  " + GlyphDone + " ", Role: RoleOK}, {Text: words, Role: RoleMuted}}, w)}
	}
	mark := "  "
	if c.key == focus {
		mark = GlyphCardFocus + " "
	}
	out := []Line{
		FitLine(Line{{Text: mark, Role: RoleAccent, Bold: true}, {Text: GlyphGate + " ", Role: RoleAttention}, {Text: strings.Join(head, " · "), Role: RoleAttention, Bold: true}}, w),
		FitLine(Line{{Text: "    "}, {Text: Preview(c.say), Role: RoleText}}, w),
	}
	if c.key != focus {
		return out
	}
	hint := func(s string) { out = append(out, FitLine(Line{{Text: "    "}, {Text: s, Role: RoleMuted}}, w)) }
	if c.askID != "" {
		if q, ok := m.askQuestion(c.askID); ok && q.key() == ch.unfold {
			for i, o := range q.options { // as the ask panel numbers them (askPanelLayout)
				out = append(out, FitLine(Line{{Text: "    "}, {Text: Preview(askOptionLine(i, o)), Role: RoleText}}, w))
				if o.Description != "" {
					out = append(out, FitLine(Line{{Text: "       "}, {Text: Preview(o.Description), Role: RoleMuted}}, w))
				}
			}
			if len(q.options) > 0 {
				hint(fmt.Sprintf("1-%d then send answers · any other text is your answer · send on an empty input folds", min(len(q.options), 9)))
			} else {
				hint("type your answer then send · send on an empty input folds")
			}
			return out
		}
	}
	hint("send on an empty input: " + m.inboxWhat(c) + " · Ctrl+T the next card")
	return out
}

// inboxWhat names what the send key on an empty input does to open card c.
func (m *Model) inboxWhat(c inboxCard) string {
	if c.askID != "" {
		if q, ok := m.askQuestion(c.askID); ok {
			if a, ok := findAsk(m.snap.asks, q.askID); ok && typedProofQuestion(a, q.qid) {
				return "its ask page"
			}
			return "its options"
		}
	}
	return "its page"
}

// inboxBand is the pending band's line (§4.1): the open cards, oldest
// first, "2 waiting: ask coder · merge <PR>"; nil with none.
func inboxBand(cards []inboxCard, w int) Line {
	var words []string
	for _, c := range cards {
		if !c.open {
			continue
		}
		who := c.agent
		if c.kind == "merge" || who == "" {
			who = nowFirstLine(c.subject)
		}
		words = append(words, strings.TrimSpace(c.kind+" "+Preview(who)))
	}
	if len(words) == 0 {
		return nil
	}
	return FitLine(Line{{Text: fmt.Sprintf("%d waiting: ", len(words)), Role: RoleAttention, Bold: true}, {Text: strings.Join(words, " · "), Role: RoleText}}, w)
}

// chatBandOn: master's thread has an open card, the band's row is drawn.
func (m *Model) chatBandOn(c *composeState) bool {
	return chatInbox(c.chat) && len(m.inboxOpen()) > 0
}

// inboxAct is the send key on an empty input in master's thread on the
// focused card (§4.1): an ask's options unfold (a typed-proof question opens
// its ask page or the promotion's dialog, as chatAnswer does); any other
// card runs nowPage on its row, the chat closing with its draft kept.
// handled false: no open card.
func (m *Model) inboxAct(c *composeState) (tea.Cmd, bool) {
	ch := c.chat
	cards := m.inboxOpen()
	focus := inboxFocus(ch, cards)
	i := slices.IndexFunc(cards, func(x inboxCard) bool { return x.key == focus })
	if i < 0 {
		return nil, false
	}
	card := cards[i]
	if card.askID != "" {
		if q, ok := m.askQuestion(card.askID); ok {
			a, _ := findAsk(m.snap.asks, q.askID)
			if !typedProofQuestion(a, q.qid) {
				ch.unfold, ch.dirty = q.key(), true
				m.chatLayout(c)
				return nil, true
			}
			if bus.PromoteQuestion(q.qid) {
				cmd := m.promoteFromAsk(a, q.qid)
				if m.ui.promote != nil {
					m.saveMessageCompose()
					m.ui.compose = nil
				}
				return cmd, true
			}
		}
	}
	m.saveMessageCompose()
	m.ui.compose = nil
	return m.nowPage(card.row), true
}

// inboxNext is Ctrl+T in master's thread (Q4): the next open card after the
// focused one, wrapping, focused and scrolled to. false: none is open.
func (m *Model) inboxNext(c *composeState) bool {
	ch := c.chat
	if !chatInbox(ch) || m.chatAgent(c) != ch.agent {
		return false
	}
	cards := m.inboxOpen()
	if len(cards) == 0 {
		return false
	}
	i := slices.IndexFunc(cards, func(x inboxCard) bool { return x.key == inboxFocus(ch, cards) })
	ch.focus = cards[(i+1)%len(cards)].key
	ch.unfold, ch.dirty = "", true
	m.chatLayout(c)
	m.chatShow(c, inboxCardKey+ch.focus)
	return true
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

// openInbox is the chat on master focused on its oldest open card and
// scrolled to it (board-redesign §4.2, §6): T, and the header's count.
func (m *Model) openInbox() tea.Cmd {
	m.openMasterChat()
	cmd := m.chatSync()
	c := m.ui.compose
	if c == nil || !chatInbox(c.chat) {
		return cmd
	}
	m.chatLayout(c) // a new window, a new thread (chatSync): no focus yet, the oldest card is the focus
	if k := inboxFocus(c.chat, m.inboxOpen()); k != "" {
		m.chatShow(c, inboxCardKey+k)
	}
	return cmd
}

// chatShow scrolls the thread so key's first row is in view.
func (m *Model) chatShow(c *composeState, key string) {
	ch := c.chat
	at := slices.Index(ch.keys, key)
	if at < 0 {
		return
	}
	_, tr, _, _ := m.chatZones(c)
	top := max(0, len(ch.keys)-ch.back-tr.H)
	if at >= top && at < len(ch.keys)-ch.back {
		return
	}
	ch.back = max(0, len(ch.keys)-at-tr.H)
	m.chatLayout(c)
}
