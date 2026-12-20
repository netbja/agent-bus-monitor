package main

import (
	"context"
	"fmt"
	"math"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	tea "charm.land/bubbletea/v2"

	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/history"
)

// The chat (board-plan-k K1; board-plan-refinements §7, busmon-kanban §9,
// busmon-future §8.1-§8.3): the compose window's message kind is a pane on
// the right, over the tab, which keeps drawing behind it. Above the input,
// the thread with the recipient: the person's messages to it and its
// messages to the person, read from the archive (chat.history_days) and the live
// streams on open, then from the tail busmon already reads (no new polling).

// chatDays is how far back a thread is read on open: chat.history_days
// (chat-ui-v2-plan §10), its default 3 where the settings were never loaded.
func (m *Model) chatDays() int {
	if d := m.cfg.settings.ChatHistoryDays; d >= 1 && d <= 7 {
		return d
	}
	return 3
}

// chatSentKeep caps the ids busmon keeps as its own sends (the local file).
const chatSentKeep = 500

// chatEntry is one message of the thread.
type chatEntry struct {
	id       string
	stream   string // cmd or report: an id names an entry only with its stream
	at       time.Time
	person   bool   // a line that says it is the person's (you only for an id busmon sent)
	text     string // as written: drawn through renderMarkdown only
	pending  bool   // sent, its bus id not back yet
	seq      int    // a pending line's number
	toPerson bool   // the agent's message to the person: a reply goes on it (§8.3)
	notice   string // a report notice's report id: dropped once the report is in the thread
	// The person's answer to an ask's question (bus/asks.go askAnswer): ref
	// is the ask's id, qid the question, said the person's words. Answers
	// to one ask are drawn as one block (chat-ui-v2-plan §4, T§5).
	ref, qid, said string
	ev             bus.Event // a report's event: its card's actions and details (chat-v3-plan §2.3)
}

// chatView is the thread with one agent and its scroll.
type chatView struct {
	agent   string
	serial  int // its load: an older load's result is dropped
	days    int // how far back it was read (chat.history_days at its open)
	loaded  bool
	err     string
	entries []chatEntry
	rows    []Line   // the thread drawn at rowsW, built on the update path
	keys    []string // each row's message or question (chatRows)
	rowsW   int
	dirty   bool
	back    int // rows scrolled up from the bottom; 0 sticks to the bottom
	fresh   int // messages arrived while scrolled up
	seq     int
	askSig  string          // the pending questions the rows were drawn with (chatAsks), and their answers' asks (chatFormSig)
	unfold  string          // the pending question whose options are shown (chatQuestion.key); "" none
	forms   map[string]bool // ask id: its answers' block open (true) or folded, as the person set it (chatFormOpen)
	focus   string          // master's thread: the inbox card the person focused with Ctrl+T (inboxFocus)
	// coder2's fields (chat-ui-v2-plan §2), empty until their slices:
	anchor string // S2: the scroll anchor kept across a resize (chat_scroll.go): the message of the last row shown
	// the anchor's row in its message as the person left it, kept while
	// only relayouts move back (a narrower message clips it for a while);
	// laidBack is back as the last relayout left it.
	anchorOff, laidBack int
	// The chat's states (chat-v3-plan §2.2, step C3): the reports unfolded,
	// their technical details and sources open, by report id; the message
	// History selects (a row key); the report under Review, the state it
	// came from and the scroll it left.
	open, details, sources map[string]bool
	sel, review            string
	from                   chatFocus
	reviewBack             int
}

// chatAnswerSent is an answer sent from the chat's input: its text left the
// input at once, and comes back if the answer is refused.
type chatAnswerSent struct{ agent, body string }

// chatQuestion is a pending question in the thread (busmon-future §8.4):
// the first unanswered question of an open ask from the chat's agent.
type chatQuestion struct {
	at         time.Time
	askID, qid string
	text       string // agent-written: drawn through Preview
	options    []bus.AskOption
}

// key names the question in the view's unfold.
func (q chatQuestion) key() string { return q.askID + "\x00" + q.qid }

// chatAsks are the agent's pending questions, oldest first, from the
// snapshot's asks (no read of their own).
func (m *Model) chatAsks(agent string) []chatQuestion {
	var out []chatQuestion
	for _, a := range m.snap.asks {
		if a.From != agent || a.Open() == 0 {
			continue
		}
		for _, q := range m.withLocalAnswers(a).Questions { // an answer sent from here: its next question
			if q.Answer == nil {
				out = append(out, chatQuestion{at: time.UnixMilli(a.CreatedAt), askID: a.ID, qid: q.ID, text: q.Question, options: q.Options})
				break
			}
		}
	}
	slices.SortStableFunc(out, func(x, y chatQuestion) int { return x.at.Compare(y.at) })
	return out
}

// typedProofQuestion: an answer to q needs busmon's proof, written only by
// the ask page (answerCmd's Typed*Approval) or the promotion's dialog; the
// chat never answers it (busmon-future §8.4).
func typedProofQuestion(a bus.Ask, qid string) bool {
	return a.From == bus.UpdaterSender || a.From == bus.RetroSender || bus.InstallQuestion(qid) || bus.PromoteQuestion(qid)
}

// chatAnswer is the input's send on the chat agent's pending question
// (busmon-future §8.4); handled false leaves it to the message path. With
// the input empty it unfolds the newest question's options, or folds those
// shown; a typed-proof question opens its ask page, the promotion its
// dialog. With options shown, a digit answers with that option and any
// other text is the free answer, through answerCmd as the ask panel does.
func (m *Model) chatAnswer(c *composeState, body string) (tea.Cmd, bool) {
	ch := c.chat
	if ch == nil || m.chatAgent(c) != ch.agent {
		return nil, false
	}
	unfold := func(key string) { // the rows drawn at once: Enter's tick runs no layout of its own
		ch.unfold, ch.dirty = key, true
		m.chatLayout(c)
	}
	qs := m.chatQuestions(ch)
	i := slices.IndexFunc(qs, func(q chatQuestion) bool { return q.key() == ch.unfold })
	if i < 0 && ch.unfold != "" { // answered or closed since: folded, a text is a message again
		unfold("")
	}
	if body == "" { // the send key on an empty input acts on nothing: Ctrl+R reviews (chat-v3-plan §1.3, C3)
		if len(qs) == 0 && (!chatInbox(ch) || len(m.inboxOpen()) == 0) {
			return nil, false // nothing pending: the message path's "nothing to send"
		}
		m.ui.flash, m.ui.flashErr = "nothing to send · Ctrl+R reviews the pending item", false
		return nil, true
	}
	if i < 0 {
		return nil, false
	}
	return m.chatAnswerWith(c, qs[i], body)
}

// chatQuestionAct is Ctrl+R on the chat's questions (chat-v3-plan §4, C3;
// C4 brings the Decision card): the options shown fold; in master's thread
// the focused card's action (inboxAct); else the newest question's options
// unfold, a typed-proof question opening its ask page or the promotion's
// dialog. handled false: nothing waits.
func (m *Model) chatQuestionAct(c *composeState) (tea.Cmd, bool) {
	ch := c.chat
	unfold := func(key string) {
		ch.unfold, ch.dirty = key, true
		m.chatLayout(c)
	}
	qs := m.chatQuestions(ch)
	i := slices.IndexFunc(qs, func(q chatQuestion) bool { return q.key() == ch.unfold })
	{
		switch {
		case i >= 0:
			unfold("")
			return nil, true
		case chatInbox(ch): // master's thread: the focused card's action (board-redesign §4.1)
			return m.inboxAct(c)
		case len(qs) == 0:
			return nil, false
		}
		q := qs[len(qs)-1]
		a, ok := findAsk(m.snap.asks, q.askID)
		if !ok {
			return nil, false
		}
		if typedProofQuestion(a, q.qid) {
			if bus.PromoteQuestion(q.qid) {
				m.chatSuspend(awayPromote) // the dialog opens over the chat: the same chat comes back after (chat-v3-plan §2.1)
				return m.promoteFromAsk(a, q.qid), true
			}
			m.chatSuspend(awayAsk)
			return m.pushAsk(a.ID), true
		}
		unfold(q.key())
		return nil, true
	}
}

// chatAnswerWith sends body as the answer to q, its options shown: a digit
// picks that option, any other text is the free answer.
func (m *Model) chatAnswerWith(c *composeState, cq chatQuestion, body string) (tea.Cmd, bool) {
	ch := c.chat
	a, ok := findAsk(m.snap.asks, cq.askID)
	if !ok || typedProofQuestion(a, cq.qid) {
		return nil, false
	}
	a = m.withLocalAnswers(a)
	qi := slices.IndexFunc(a.Questions, func(q bus.AskQuestionState) bool { return q.ID == cq.qid })
	if qi < 0 || a.Questions[qi].Answer != nil {
		return nil, false
	}
	q := a.Questions[qi]
	choice, text := "", body
	if len(body) == 1 && body[0] >= '1' && body[0] <= '9' {
		n := int(body[0] - '0')
		if n > len(q.Options) {
			m.ui.flash, m.ui.flashErr = fmt.Sprintf("no option %d: %d-%d, or type your answer", n, min(1, len(q.Options)), len(q.Options)), true
			return nil, true
		}
		choice, text = q.Options[n-1].Label, ""
	} else if utf8.RuneCountInString(body) > answerMaxRunes {
		m.ui.flash, m.ui.flashErr = fmt.Sprintf("an answer holds at most %d characters: %d here", answerMaxRunes, utf8.RuneCountInString(body)), true
		return nil, true
	}
	key := a.ID + "|" + q.ID
	if m.rd.sending[key] || m.cfg.w == nil {
		return nil, true
	}
	if m.pauseGate("answer|"+key+"|"+choice+text, pauseRetry{kind: retryCompose}) {
		return nil, true
	}
	m.rd.sending[key] = true
	if m.ui.chatAnswers == nil {
		m.ui.chatAnswers = map[string]chatAnswerSent{}
	}
	m.ui.chatAnswers[key] = chatAnswerSent{agent: ch.agent, body: body}
	c.area.set("") // what is typed from now on is the next text: the result never touches it (foureyes r1)
	m.layoutCompose()
	return m.answerCmd(a, q, choice, text), true
}

// chatAnswered is the result of an answer sent from the chat's input. In,
// the options fold. Refused, its text comes back: in the input while it is
// empty, else (text typed since, or the chat closed) as a kept message
// draft to the agent, as a refused message's is (chatSendDone).
func (m *Model) chatAnswered(msg answerMsg) {
	s, ok := m.ui.chatAnswers[msg.key]
	if !ok {
		return
	}
	delete(m.ui.chatAnswers, msg.key)
	c := m.ui.compose
	open := c != nil && c.kind == composeMessage && c.chat != nil && c.chat.agent == s.agent
	switch {
	case msg.err == nil && open:
		c.chat.unfold, c.chat.dirty = "", true
	case msg.err == nil:
		return
	case open && strings.TrimSpace(c.area.value()) == "":
		c.area.set(s.body)
	default:
		m.keepMessageDraft(composeDraft{to: "@" + s.agent, body: s.body})
		return
	}
	m.layoutCompose()
}

// askSigOf names qs: the rows are drawn again when it changes.
func askSigOf(qs []chatQuestion) string {
	var b strings.Builder
	for _, q := range qs {
		b.WriteString(q.askID + "\x00" + q.qid + "\x00")
	}
	return b.String()
}

// chatLoadMsg is a thread's read: the archive and the live streams.
type chatLoadMsg struct {
	serial int
	agent  string
	events []bus.Event
	err    string
}

// chatOf is the open chat's thread, nil when the window is not the chat.
func (m *Model) chatOf() *chatView {
	if c := m.ui.compose; c != nil && c.kind == composeMessage {
		return c.chat
	}
	return nil
}

// chatThread is the open chat's thread, else the suspended one's: what it
// opened is over the screen, and its thread still takes in what arrives
// (chat-v3-c1: else the same window comes back without it).
func (m *Model) chatThread() *chatView {
	if ch := m.chatOf(); ch != nil {
		return ch
	}
	if a := m.ui.chatAway; a != nil {
		return a.state.chat
	}
	return nil
}

// chatAgent is the agent the chat talks to: a registered name in the
// recipient field once it is left, or master's even unregistered (its thread
// holds the person's cards, board-redesign §4.1); "" none (a broadcast, @all,
// a name being typed).
func (m *Model) chatAgent(c *composeState) string {
	if c.onTo {
		return ""
	}
	r := c.recipient()
	if r == "" || r == "all" || !bus.ValidName(r) || (m.snap.agents[r] == nil && r != m.masterName()) {
		return ""
	}
	return r
}

// chatSync follows the recipient: a new one gets its thread, seeded from
// the feed at once and read from the archive and the streams.
func (m *Model) chatSync() tea.Cmd {
	c := m.ui.compose
	if c == nil || c.kind != composeMessage {
		return nil
	}
	agent := m.chatAgent(c)
	if c.chat != nil && c.chat.agent == agent {
		return nil
	}
	m.keepChatView(c.chat) // the thread left, as the person left it (chat-v3-plan §2.1)
	if agent == "" {
		c.chat = nil
		return nil
	}
	if ch := m.chatViewOf(agent); ch != nil && ch.loaded && ch.err == "" { // kept: its scroll, unfold, forms and focus
		c.chat, ch.dirty = ch, true
		for _, l := range m.feed.feed { // at once, what the feed still holds
			if !l.sep && !bus.IDTime(l.ev.ID).Before(m.chatFloor(ch.days)) {
				m.chatAdd(ch, l.ev)
			}
		}
		m.layoutCompose()
		// And the archive and the streams again, merged (chatAdd skips what it
		// has): a feed line folds events (an @all's copies, a notice joined to
		// its report) and keeps only feedCap lines (chat-v3-c1, foureyes F2, F3).
		return tea.Batch(m.chatSeenAdvance(), m.chatLoadCmd(ch.serial, agent, ch.days))
	}
	m.ui.chatSerial++
	ch := &chatView{agent: agent, serial: m.ui.chatSerial, days: m.chatDays(), dirty: true}
	c.chat = ch
	m.keepChatView(ch)
	floor := m.chatFloor(ch.days)
	for _, l := range m.feed.feed {
		if !l.sep && !bus.IDTime(l.ev.ID).Before(floor) {
			m.chatAdd(ch, l.ev)
		}
	}
	m.layoutCompose()
	return tea.Batch(m.chatLoadCmd(ch.serial, agent, ch.days), m.chatSeenAdvance()) // the chat on master reads what it shows
}

// chatUnseen is the header's "master N new" (board-plan-refinements §7,
// §3.2): master's messages to the person, as the chat shows them
// (chatEntryOf), newer than chat_seen; a report and its notice once (the
// feed folds a notice into its report's line, personNotices). None
// before chat_seen is set (chatSeenAdvance: at busmon's start, on the first
// tail or chat); the open chat on master moves chat_seen as it shows them.
func (m Model) chatUnseen() int {
	seen := m.cache_().ChatSeen
	master := m.masterName()
	if seen == "" || m.feed == nil {
		return 0
	}
	n := 0
	for _, fl := range m.feed.feed {
		if ce, ok := chatEntryOf(fl.ev, master, m.cfg.self); !fl.sep && ok && ce.toPerson && bus.IDLess(seen, ce.id) {
			n++
		}
	}
	return n
}

// chatReply is master's message to the person the chat has not shown, and
// the context its exchange names (a chip's <kind>:<id>): the card it puts a
// c item on (board-plan-refinements §7, §3.2 row 2).
type chatReply struct {
	ID, Context, Text string
	At                time.Time
}

// chatReplyHops bounds the walk up an exchange's refs.
const chatReplyHops = 8

// chatReplies are master's replies and directives to the person newer than
// chat_seen whose exchange names a context: master's own message's, else
// the first one met going up its refs, on the person's or master's messages
// (a chip goes on the person's message, K2a). A report, and its notice, is
// For you's own item (§3.2 row 1), never one of these. Placement only: a
// message's from is not bound (§3.2), so this places an item, never grants
// anything. An exchange whose message left the feed names nothing.
func (m Model) chatReplies() []chatReply {
	seen := m.cache_().ChatSeen
	master, self := m.masterName(), m.cfg.self
	if seen == "" || m.feed == nil {
		return nil
	}
	cmds := map[string]bus.Event{}
	for _, fl := range m.feed.feed {
		if !fl.sep && fl.ev.Kind == "cmd" {
			cmds[fl.ev.ID] = fl.ev
		}
	}
	var out []chatReply
	for _, fl := range m.feed.feed {
		e := fl.ev
		if fl.sep || e.Kind != "cmd" || !bus.IDLess(seen, e.ID) {
			continue
		}
		if ce, ok := chatEntryOf(e, master, self); !ok || !ce.toPerson || ce.notice != "" {
			continue
		}
		ctx := e.Context
		for ref, hops := e.Ref, 0; ctx == "" && ref != "" && hops < chatReplyHops; hops++ {
			r, ok := cmds[ref]
			if !ok || r.From != self && r.From != master {
				break
			}
			ctx, ref = r.Context, r.Ref
		}
		if ctx != "" {
			out = append(out, chatReply{ID: e.ID, Context: ctx, Text: e.Message, At: bus.IDTime(e.ID)})
		}
	}
	return out
}

// chatSeenAdvance moves chat_seen to the newest of master's messages to the
// person the open chat on master shows, and saves it. With none yet (a
// first run, a new file) it starts at busmon's start (chatSeenStart): what
// was sent before it is history, never news, whatever order or chunks the
// replay brings it in (board-plan K3a r2); anything sent from the start on
// counts.
func (m *Model) chatSeenAdvance() tea.Cmd {
	if m.chatReadShown() {
		m.refresh() // Activity's marks, the header's count and For you go down at once
	}
	c := m.cache_()
	seen := c.ChatSeen
	if seen == "" {
		if m.cfg.liveFrom.IsZero() {
			return nil // no start known: nothing is counted
		}
		seen = chatSeenStart(m.cfg.liveFrom)
	}
	if ch := m.chatOf(); ch != nil && ch.agent == m.masterName() {
		for _, e := range ch.entries {
			if e.toPerson && !e.pending && (seen == "" || bus.IDLess(seen, e.id)) {
				seen = e.id
			}
		}
	}
	if seen == c.ChatSeen {
		return nil
	}
	c.ChatSeen = seen
	m.refresh() // the Board's c items read chat_seen (K3b): they go at once
	return m.saveCache("chat_seen not saved")
}

// chatReadShown reads, in Activity too, master's plain messages to the
// person that the open chat on master shows: one counter, not two
// (unread-envelope; the person's decision on chat-unread-access §4,
// 2026-12-20). A report, and a report's notice, stay unread: only m reads
// them (chat-v3 Q1). True when it read one.
func (m *Model) chatReadShown() bool {
	ch := m.chatOf()
	if ch == nil || ch.agent != m.masterName() {
		return false
	}
	read := false
	for _, e := range ch.entries {
		if !e.toPerson || e.pending || e.stream != "cmd" || e.notice != "" {
			continue
		}
		if _, _, notice := reportSubject(e.text); notice {
			continue // a notice whose report is not at hand (unread.go's marks read it as one)
		}
		if m.feed.unread.forPerson[e.id] && !m.feed.unread.read[e.id] {
			m.markRead(e.id)
			read = true
		}
	}
	return read
}

// chatSeenStart is the stream id just below start: every id of an earlier
// millisecond is at or below it, every id from start's millisecond on is
// above it (the tail's own live rule, !IDTime(id).Before(liveFrom)).
func chatSeenStart(start time.Time) string {
	return strconv.FormatInt(start.UnixMilli()-1, 10) + "-" + strconv.FormatInt(math.MaxInt64, 10)
}

// chatFloor is the thread's start: days before the model's clock.
func (m *Model) chatFloor(days int) time.Time {
	now := m.now
	if now.IsZero() {
		now = time.Now()
	}
	return now.AddDate(0, 0, -days)
}

// chatLoadCmd reads the last days of the archive and the live cmd and
// report streams, as History does (history_page.go).
func (m *Model) chatLoadCmd(serial int, agent string, days int) tea.Cmd {
	dir, ctx, project, readCap := m.cfg.histDir, m.cfg.ctx, m.cfg.project, m.historyCap()
	live, _ := innerWriter(m.cfg.w).(liveStreamReader)
	if ctx == nil {
		ctx = context.Background()
	}
	return func() tea.Msg {
		now := time.Now()
		out := chatLoadMsg{serial: serial, agent: agent}
		if _, err := os.Stat(dir); dir != "" && err == nil {
			es, _, _, err := history.ReadBack(dir, now.AddDate(0, 0, -days),
				history.Cursor{Day: now.UTC().Format("2006-01-02"), Offset: -1}, readCap)
			if err != nil {
				out.err = err.Error()
			}
			for _, e := range es {
				if e.Stream == "cmd" || e.Stream == "report" {
					out.events = append(out.events, bus.ParseEntry(bus.StreamKey(project, e.Stream), e.ID, e.F))
				}
			}
		}
		if live != nil {
			c, cancel := context.WithTimeout(ctx, 5*time.Second)
			defer cancel()
			for _, s := range []string{"cmd", "report"} {
				raw, err := live.StreamAfter(c, s, "", 20000)
				if err != nil {
					out.err = err.Error()
					break
				}
				for _, r := range raw {
					out.events = append(out.events, bus.ParseEntry(bus.StreamKey(project, s), r.ID, r.Fields))
				}
			}
		}
		return out
	}
}

// gotChatLoad merges a read into the thread it was made for.
func (m *Model) gotChatLoad(msg chatLoadMsg) {
	ch := m.chatThread()
	if ch == nil || ch.serial != msg.serial || ch.agent != msg.agent {
		return
	}
	ch.loaded, ch.err = true, msg.err
	floor := m.chatFloor(ch.days)
	for _, e := range msg.events {
		if !bus.IDTime(e.ID).Before(floor) {
			m.chatAdd(ch, e)
		}
	}
	m.layoutCompose()
}

// chatTail takes the tail's events into the open thread.
func (m *Model) chatTail(evs []bus.Event) {
	ch := m.chatThread()
	if ch == nil {
		return
	}
	n := len(ch.entries)
	for _, e := range evs {
		m.chatAdd(ch, e)
	}
	if added := len(ch.entries) - n; added > 0 && (ch.back > 0 || ch.anchor != "") { // scrolled up, or clipped to the bottom with the row kept
		ch.fresh += added
	}
	m.layoutCompose()
}

// chatEntryOf is e as a line of the thread with agent, for the person self
// (§8.2): the person's directive or reply to the agent, the agent's
// directive or reply to the person, its report addressed to the person.
func chatEntryOf(e bus.Event, agent, self string) (chatEntry, bool) {
	ce := chatEntry{id: e.ID, stream: e.Kind, at: bus.IDTime(e.ID)}
	switch {
	case e.Kind == "cmd" && (e.Type == bus.CmdDirective || e.Type == bus.CmdReply) && e.From == self && e.Target == agent:
		ce.person, ce.text = true, e.Message
		if e.Type == bus.CmdReply && e.Ref != "" && e.QID != "" { // an ask's answer: its fields, never its text (T§5)
			ce.ref, ce.qid, ce.said = e.Ref, e.QID, e.Said
		}
	case e.Kind == "cmd" && (e.Type == bus.CmdDirective || e.Type == bus.CmdReply) && e.From == agent && e.Target == self:
		ce.text, ce.toPerson = e.Message, true
		if id, ok := noticeOf(e); ok {
			ce.notice = id
		}
	case e.Kind == "report" && e.Agent == agent && reportToPerson(e, self):
		ce.text, ce.toPerson, ce.ev = e.Message, true, e
		if e.Full != "" {
			ce.text = e.Full
		}
	default:
		return ce, false
	}
	return ce, true
}

// chatAdd puts e in the thread once, in id order; a report replaces its
// notice, and a notice whose report is there is not added.
func (m *Model) chatAdd(ch *chatView, e bus.Event) {
	ce, ok := chatEntryOf(e, ch.agent, m.cfg.self)
	if !ok {
		return
	}
	for _, x := range ch.entries {
		if x.stream == ce.stream && x.id == ce.id || ce.notice != "" && x.stream == "report" && x.id == ce.notice {
			return
		}
	}
	if e.Kind == "report" {
		ch.entries = slices.DeleteFunc(ch.entries, func(x chatEntry) bool { return x.stream == "cmd" && x.notice == e.ID })
	}
	chatInsert(ch, ce)
	ch.dirty = true
}

// chatInsert puts ce in id order, before the pending lines (they go last).
func chatInsert(ch *chatView, ce chatEntry) {
	i := len(ch.entries)
	for i > 0 && (ch.entries[i-1].pending || bus.IDLess(ce.id, ch.entries[i-1].id)) {
		i--
	}
	ch.entries = slices.Insert(ch.entries, i, ce)
}

// chatReplyRef is the id a send answers (§8.3): the newest line, when it is
// the agent's message to the person; "" for a directive.
func chatReplyRef(ch *chatView) string {
	for i := len(ch.entries) - 1; i >= 0; i-- {
		if e := ch.entries[i]; !e.pending {
			if e.toPerson {
				return e.id
			}
			return ""
		}
	}
	return ""
}

// chatPending shows body as sent at once, sending until its id is back,
// and clears the input; the thread goes back to its bottom.
func (m *Model) chatPending(c *composeState, body string) {
	ch := c.chat
	at := m.now
	if at.IsZero() {
		at = time.Now()
	}
	ch.seq++
	ch.entries = append(ch.entries, chatEntry{person: true, text: body, pending: true, seq: ch.seq, at: at})
	ch.dirty = true
	ch.bottom()
	m.ui.chatSend = ch.seq
	c.area.set("")
	m.layoutCompose()
}

// chatSendDone reads the outcome of the chat's send seq: sent, its line
// gets its id and is busmon's own; failed, the line goes and the text comes
// back to the input (or, the input written since, a kept draft).
func (m *Model) chatSendDone(seq int, msg sendResultMsg, failed bool) {
	if failed {
		m.chatSent(seq, "", false)
		if c := m.ui.compose; c != nil && c.kind == composeMessage && strings.TrimSpace(c.area.value()) == "" {
			c.area.set(msg.plan.body)
			m.layoutCompose()
		} else {
			m.keepMessageDraft(composeDraft{to: "@" + msg.plan.tgt, body: msg.plan.body})
		}
		return
	}
	id := ""
	if len(msg.ids) > 0 && len(msg.errs) > 0 && msg.errs[0] == nil {
		id = msg.ids[0]
	}
	m.keepSent(id)
	m.chatSent(seq, id, true)
	// The window's draft is spent, as sentCompose spends it, while the chat
	// is open: its input holds what is written since. Closed, the saved draft
	// is what was written after the send, and stays (keepMessageDraft's rule).
	if c := m.ui.compose; c != nil && c.kind == composeMessage {
		m.dropOwnSlot(c) // the slot the window owns
	}
}

// chatSent marks the pending line seq as sent under id, or drops it.
func (m *Model) chatSent(seq int, id string, ok bool) {
	ch := m.chatOf()
	if ch == nil {
		return
	}
	for i := range ch.entries {
		if ch.entries[i].seq != seq || !ch.entries[i].pending {
			continue
		}
		dup := slices.ContainsFunc(ch.entries, func(x chatEntry) bool { return ok && id != "" && x.stream == "cmd" && x.id == id })
		e := ch.entries[i]
		ch.entries = slices.Delete(ch.entries, i, i+1)
		if ok && !dup { // sent: in id order, as a newer line from the tail may be there already
			e.pending, e.id, e.stream, e.at = false, id, "cmd", bus.IDTime(id)
			chatInsert(ch, e)
		} // failed, or its entry came first from the tail: that line stays
		ch.dirty = true
		break
	}
	m.layoutCompose()
}

// keepSent records id as busmon's own send in the local file: its line is
// you (busmon-future §8.2). The newest chatSentKeep only.
func (m *Model) keepSent(id string) {
	if id == "" {
		return
	}
	c := m.cache_()
	if !slices.Contains(c.Sent, id) {
		c.Sent = append(c.Sent, id)
	}
	if n := len(c.Sent); n > chatSentKeep {
		c.Sent = c.Sent[n-chatSentKeep:]
	}
	m.sig.readDirty = true
	if ch := m.chatOf(); ch != nil {
		ch.dirty = true
	}
}

// chatRecall: Up on the chat's empty text field brings back the person's
// newest message in the thread, to edit and send again as a new message
// (chat-recall-previous); the sent one stays in the thread. One undo step.
// It reports whether it took the key: anywhere else, with text typed, or
// with no message of the person's, Up keeps its move.
func (m *Model) chatRecall(c *composeState, field *textArea, k Key) bool {
	if c.chat == nil || field != &c.area || k.Code != keyUp || k.Shift || k.Alt || field.value() != "" {
		return false
	}
	for i := len(c.chat.entries) - 1; i >= 0; i-- {
		if e := c.chat.entries[i]; e.person && e.text != "" {
			dropped := 0
			field.edit("", func() { dropped = field.insert(e.text) })
			if dropped > 0 {
				m.ui.flash, m.ui.flashErr = fmt.Sprintf("limit %d characters", field.limit), true
			}
			c.pick = 0
			return true
		}
	}
	return false
}

// chatFormOpen says whether the block of ask's answers is open: as the
// person left it, else open while the ask still waits for an answer and
// folded once it is answered, closed or past its record.
func (m *Model) chatFormOpen(ch *chatView, ask string) bool {
	if open, ok := ch.forms[ask]; ok {
		return open
	}
	a, ok := findAsk(m.snap.asks, ask)
	return ok && m.withLocalAnswers(a).Open() > 0
}

// chatFormSig names the asks the thread's answers' blocks are drawn from:
// each one's record, its state and how many questions it has answered.
func (m *Model) chatFormSig(ch *chatView) string {
	var b strings.Builder
	seen := map[string]bool{}
	for _, e := range ch.entries {
		if e.qid == "" || seen[e.ref] {
			continue
		}
		seen[e.ref] = true
		b.WriteString("\x01" + e.ref)
		if a, ok := findAsk(m.snap.asks, e.ref); ok {
			a = m.withLocalAnswers(a)
			n := 0
			for _, q := range a.Questions {
				if q.Answer != nil {
					n++
				}
			}
			fmt.Fprintf(&b, "\x00%s\x00%d/%d", a.State, n, len(a.Questions))
		}
	}
	return b.String()
}
