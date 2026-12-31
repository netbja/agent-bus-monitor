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
// ask is the question panel in the chat (chat_panel.go, chat-v3-plan C4).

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
	item    attnItem // an open card's: the entry it is (youKey, the For you line)
	askID   string   // an ask's card: the ask, its question unfolds in the chat
	open    bool
	outcome string    // a cleared card's, busmon's words alone and never who: "answered", "left the queue", "a yes is recorded"
	answer  string    // a cleared ask's of one question: what was answered, an agent's words or anyone's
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
// cleared at now. A card back again is open again. A wait gone because its
// agent now asks is forgotten, not cleared: the open ask hides its prompt
// (attention.PromptBlocked), nobody saw it resume, and the ask has its card.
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
// kept. skip: the asks whose answers the thread draws; one past its record has
// no cleared card besides them.
func (m *Model) inboxCards(ch *chatView, skip map[string]bool) []inboxCard {
	out := m.inboxOpen()
	fromHash := map[string]bool{}
	floor := m.chatFloor(ch.days)
	for _, a := range m.snap.asks {
		if a.Open() > 0 || a.ReplacedBy != "" || time.UnixMilli(a.CreatedAt).Before(floor) {
			continue
		}
		fromHash[a.ID] = true
		c := m.inboxAskCleared(a)
		if skip[a.ID] && !m.askCard(c) { // a promotion's or a draft's: its question and answer are drawn from the thread's entry
			continue
		}
		out = append(out, c)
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
			if it, ok := m.mergeItemOf(strings.TrimPrefix(c.key, "merge:")); ok && m.yesRefusal(it) != "" {
				c.outcome = "a yes is recorded" // still in the queue, with master (dev-review §F)
			}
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
	n, said, last := 0, "", int64(0)
	for _, q := range a.Questions {
		if q.Answer == nil || q.Answer.Withdrawn {
			continue
		}
		n++
		said = cmp.Or(q.Answer.Choice, q.Answer.Text)
		last = max(last, q.Answer.At)
	}
	switch {
	case n == 0:
		c.outcome = "closed"
	case len(a.Questions) == 1:
		c.outcome, c.answer = "answered", nowFirstLine(said)
	default:
		c.outcome = fmt.Sprintf("answered %d/%d", n, len(a.Questions))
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

// inboxSig names what master's thread draws of the inbox: every field a
// card's rows show (inboxRows: kind, agent, subject, words, outcome, answer, cleared
// time; its time places it), and the focus. An ask's question is in
// chatAskSig's part of the signature.
func (m *Model) inboxSig(ch *chatView) string {
	if !m.chatInbox(ch) {
		return ""
	}
	cards := m.inboxCards(ch, chatFormAsks(ch))
	var b strings.Builder
	b.WriteString("\x02" + inboxFocus(ch, cards))
	for _, c := range cards {
		fmt.Fprintf(&b, "\x01%s\x00%t\x00%s\x00%s\x00%s\x00%s\x00%s\x00%s\x00%d\x00%d", c.key, c.open, c.kind, c.agent, c.subject, c.say, c.outcome, c.answer, c.at.UnixMilli(), c.cleared.UnixMilli())
	}
	return b.String()
}

// chatFormAsks are the asks the thread's messages answer: past its record, a
// cleared card would say the answer twice.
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

// inboxRows draws card c in w cells: open, nothing, the pending line above the
// panel or the rule says it (chat v2.1 §3); cleared, "✓ outcome time", busmon's
// words alone and signed, over "kind · agent · subject · "answer"", which an
// agent wrote and which stops before the edge (chat-simple §3.3). The subject is
// left out when a message of the thread says it. A question is drawn by chatAskRows.
func (m *Model) inboxRows(ch *chatView, c inboxCard, w int) []Line {
	said := inboxMsgKey(ch, c) != ""
	if c.open || said && strings.HasPrefix(c.key, "report:report:") { // a report's outcome is a word on its own head (chat-v3-plan §2.3, acceptance 12)
		return nil
	}
	head := []string{c.kind}
	if c.agent != "" {
		head = append(head, Preview(c.agent))
	}
	if c.subject != "" && !said {
		head = append(head, Preview(nowFirstLine(c.subject)))
	}
	if c.answer != "" {
		head = append(head, `"`+Preview(c.answer)+`"`)
	}
	return []Line{
		signedLeft(Line{{Text: GlyphDone + " ", Role: RoleOK}, {Text: cardOutcome(c), Role: RoleMuted}}, w, GlyphSaidHere),
		plainEnd(FitLine(Line{{Text: "  " + strings.Join(head, " · "), Role: RoleMuted}}, theirW(w)), w),
	}
}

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

// inboxWhat names what Ctrl+R does to open card c (chat-v3-plan C3).
func (m *Model) inboxWhat(c inboxCard) string {
	if c.askID != "" {
		if q, ok := m.askQuestion(c.askID); ok {
			if a, ok := findAsk(m.snap.asks, q.askID); ok && typedProofQuestion(a, q.qid) {
				return "its ask page"
			}
			if len(q.options) == 0 {
				return "answer"
			}
			return "decide" // its card takes the keyboard (Decision, C4)
		}
	}
	return "its page"
}

// inboxPending is master's thread's pending line (chat v2.1 §3): its open
// cards in one line, the focused one named; nil with none.
func (m *Model) inboxPending(ch *chatView, w int) Line {
	cards := m.inboxOpen()
	focus := inboxFocus(ch, cards)
	said := map[string]bool{}
	what := ""
	for _, c := range cards {
		said[c.key] = inboxMsgKey(ch, c) != ""
		if c.key == focus {
			what = m.inboxWhat(c)
		}
	}
	key := "Ctrl+R"
	if m.ui.beside != nil && m.ui.beside.chat == ch { // the page has the keyboard: no key of the chat acts
		key = ""
	}
	return inboxPendingLine(cards, focus, said, what, key, w, m.chatAgentRole) // Ctrl+R reviews, whichever key sends (chat-v3-plan §1.3)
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

// inboxPendingLine is the open cards as one line in w cells: "◆ 1 pending
// report · master", or with several "◆ 3 pending · master · report (1/3)",
// the focused card's; its subject in grey unless said (a message of the
// thread says it); then the keys: send, the key that reviews (Ctrl+R since
// chat-v3-plan C3), and what it does (inboxWhat: its page is "review"),
// Ctrl+T next with several. Narrow, what stays longest: the count, then
// that key, then Ctrl+T, then the card's words, cut first; under the
// count and that key, the line cut. nil with no open card.
func inboxPendingLine(cards []inboxCard, focus string, said map[string]bool, what, send string, w int, role func(string) Role) Line {
	var open []inboxCard
	for _, c := range cards {
		if c.open {
			open = append(open, c)
		}
	}
	if len(open) == 0 {
		return nil
	}
	i := max(0, slices.IndexFunc(open, func(c inboxCard) bool { return c.key == focus }))
	c := open[i]
	dot := Seg{Text: " · ", Role: RoleMuted}
	l := Line{{Text: GlyphGate + " ", Role: RoleAttention}, {Text: fmt.Sprintf("%d pending", len(open)), Role: RoleAttention, Bold: true}}
	agent := func() {
		if c.agent == "" {
			return
		}
		r := RoleText
		if role != nil {
			r = role(c.agent)
		}
		l = append(l, dot, Seg{Text: Preview(c.agent), Role: r, Bold: true})
	}
	if len(open) == 1 {
		l = append(l, Seg{Text: " " + c.kind, Role: RoleAttention, Bold: true})
		agent()
	} else {
		agent()
		l = append(l, dot, Seg{Text: c.kind, Role: RoleText}, Seg{Text: fmt.Sprintf(" (%d/%d)", i+1, len(open)), Role: RoleMuted})
	}
	if c.subject != "" && !said[c.key] {
		l = append(l, dot, Seg{Text: Preview(nowFirstLine(c.subject)), Role: RoleMuted})
	}
	verb := strings.TrimPrefix(what, "its ")
	if verb == "page" {
		verb = "review"
	}
	keys := Line{{Text: send, Role: RoleAccent, Bold: true}, {Text: " " + verb, Role: RoleMuted}}
	if len(open) > 1 {
		keys = append(keys, dot, Seg{Text: "Ctrl+T", Role: RoleAccent, Bold: true}, Seg{Text: " next", Role: RoleMuted})
	}
	if send == "" {
		return FitLine(l, w)
	}
	count := Line{l[0], l[1]}
	for _, k := range []Line{keys, keys[:2]} { // both keys, then the send key alone
		for _, gap := range []string{"    ", " "} {
			if room := w - Width(gap) - k.Width(); room >= count.Width() {
				if l.Width() > room {
					l = FitLine(l, room)
				}
				return append(append(l, Seg{Text: gap}), k...)
			}
		}
	}
	return FitLine(l, w)
}

// chatBandOn: master's thread has an open card, the pending line is drawn
// (chat v2.1 §3).
func (m *Model) chatBandOn(c *composeState) bool {
	return m.chatInbox(c.chat) && len(m.inboxOpen()) > 0
}

// inboxAct is Ctrl+R in master's thread (chat-v3-plan C3) on the
// focused card (§4.1): an ask's card takes the keyboard (Decision, C4; a
// typed-proof question's Enter opens its ask page or the promotion's dialog); any other
// card runs nowPage on its row, the chat suspended until it is closed.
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
		if q, ok := m.askQuestion(card.askID); ok && panelQuestion(q) { // the panel takes the keyboard; a typed-proof one's Enter opens its page (C4)
			return m.chatOpenDecision(c, q, chatCompose), true
		}
	}
	m.chatSuspend(awayPage) // the card's page over the chat; Esc there brings the same chat back
	return m.nowPage(card.row), true
}

// inboxNext is Ctrl+T (Q4): in master's thread the next open card after the
// focused one, wrapping, focused and scrolled to; elsewhere the agent's next
// question. A question put off with Esc is shown again. false: none is open.
func (m *Model) inboxNext(c *composeState) bool {
	ch := c.chat
	if ch == nil || m.chatAgent(c) != ch.agent {
		return false
	}
	if !m.chatInbox(ch) {
		return m.chatNextQuestion(c)
	}
	cards := m.inboxOpen()
	if len(cards) == 0 {
		return false
	}
	i := slices.IndexFunc(cards, func(x inboxCard) bool { return x.key == inboxFocus(ch, cards) })
	ch.focus, ch.dirty = cards[(i+1)%len(cards)].key, true
	if q, ok := m.chatFocusedQuestion(ch); ok {
		delete(ch.later, q.key())
	}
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
	c.chat.later = nil // asked for: a question put off with Esc is shown again
	c.chat.focus = key // "": T goes back to the oldest card, even on a kept thread (chat-v3-plan §2.1)
	m.chatLayout(c)
	if k := inboxFocus(c.chat, m.inboxOpen()); k != "" {
		m.chatShowWhole(c, inboxCardKey+k)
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
