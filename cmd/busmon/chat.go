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
// messages to the person, read from the archive (3 days) and the live
// streams on open, then from the tail busmon already reads (no new polling).

// chatDays is how far back the thread is read on open (§8.2).
const chatDays = 3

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
}

// chatView is the thread with one agent and its scroll.
type chatView struct {
	agent   string
	serial  int // its load: an older load's result is dropped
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
	askSig  string // the pending questions the rows were drawn with (chatAsks)
	unfold  string // the pending question whose options are shown (chatQuestion.key); "" none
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
	qs := m.chatAsks(ch.agent)
	i := slices.IndexFunc(qs, func(q chatQuestion) bool { return q.key() == ch.unfold })
	if i < 0 && ch.unfold != "" { // answered or closed since: folded, a text is a message again
		unfold("")
	}
	if body == "" {
		switch {
		case i >= 0:
			unfold("")
			return nil, true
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
				cmd := m.promoteFromAsk(a, q.qid)
				if m.ui.promote != nil { // the dialog opened: the chat's draft is kept for after
					m.saveMessageCompose()
					m.ui.compose = nil
				}
				return cmd, true
			}
			m.saveMessageCompose()
			m.ui.compose = nil
			return m.pushAsk(a.ID), true
		}
		unfold(q.key())
		return nil, true
	}
	if i < 0 {
		return nil, false
	}
	a, ok := findAsk(m.snap.asks, qs[i].askID)
	if !ok || typedProofQuestion(a, qs[i].qid) {
		return nil, false
	}
	a = m.withLocalAnswers(a)
	qi := slices.IndexFunc(a.Questions, func(q bus.AskQuestionState) bool { return q.ID == qs[i].qid })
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

// chatAgent is the agent the chat talks to: a registered name in the
// recipient field once it is left; "" none (a broadcast, @all, a name being
// typed).
func (m *Model) chatAgent(c *composeState) string {
	if c.onTo {
		return ""
	}
	r := c.recipient()
	if r == "" || r == "all" || !bus.ValidName(r) || m.snap.agents[r] == nil {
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
	if agent == "" {
		c.chat = nil
		return nil
	}
	m.ui.chatSerial++
	ch := &chatView{agent: agent, serial: m.ui.chatSerial, dirty: true}
	c.chat = ch
	floor := m.chatFloor()
	for _, l := range m.feed.feed {
		if !l.sep && !bus.IDTime(l.ev.ID).Before(floor) {
			m.chatAdd(ch, l.ev)
		}
	}
	m.layoutCompose()
	return tea.Batch(m.chatLoadCmd(ch.serial, agent), m.chatSeenAdvance()) // the chat on master reads what it shows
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

// chatSeenStart is the stream id just below start: every id of an earlier
// millisecond is at or below it, every id from start's millisecond on is
// above it (the tail's own live rule, !IDTime(id).Before(liveFrom)).
func chatSeenStart(start time.Time) string {
	return strconv.FormatInt(start.UnixMilli()-1, 10) + "-" + strconv.FormatInt(math.MaxInt64, 10)
}

// chatFloor is the thread's start: chatDays before the model's clock.
func (m *Model) chatFloor() time.Time {
	now := m.now
	if now.IsZero() {
		now = time.Now()
	}
	return now.AddDate(0, 0, -chatDays)
}

// chatLoadCmd reads the last chatDays of the archive and the live cmd and
// report streams, as History does (history_page.go).
func (m *Model) chatLoadCmd(serial int, agent string) tea.Cmd {
	dir, ctx, project, readCap := m.cfg.histDir, m.cfg.ctx, m.cfg.project, m.historyCap()
	live, _ := innerWriter(m.cfg.w).(liveStreamReader)
	if ctx == nil {
		ctx = context.Background()
	}
	return func() tea.Msg {
		now := time.Now()
		out := chatLoadMsg{serial: serial, agent: agent}
		if _, err := os.Stat(dir); dir != "" && err == nil {
			es, _, _, err := history.ReadBack(dir, now.AddDate(0, 0, -chatDays),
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
	ch := m.chatOf()
	if ch == nil || ch.serial != msg.serial || ch.agent != msg.agent {
		return
	}
	ch.loaded, ch.err = true, msg.err
	floor := m.chatFloor()
	for _, e := range msg.events {
		if !bus.IDTime(e.ID).Before(floor) {
			m.chatAdd(ch, e)
		}
	}
	m.layoutCompose()
}

// chatTail takes the tail's events into the open thread.
func (m *Model) chatTail(evs []bus.Event) {
	ch := m.chatOf()
	if ch == nil {
		return
	}
	n := len(ch.entries)
	for _, e := range evs {
		m.chatAdd(ch, e)
	}
	if added := len(ch.entries) - n; added > 0 && ch.back > 0 {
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
	case e.Kind == "cmd" && (e.Type == bus.CmdDirective || e.Type == bus.CmdReply) && e.From == agent && e.Target == self:
		ce.text, ce.toPerson = e.Message, true
		if id, ok := noticeOf(e); ok {
			ce.notice = id
		}
	case e.Kind == "report" && e.Agent == agent && reportToPerson(e, self):
		ce.text, ce.toPerson = e.Message, true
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
	ch.dirty, ch.back, ch.fresh = true, 0, 0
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
		m.ui.msgCompose = composeDraft{}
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

// chatRect is the pane: the right three fifths, from under the header to
// the bottom (§7); a narrow screen's whole width.
func chatRect(w, h, headerH int) Rect {
	if w < mediumMinWidth {
		return composeRect(w, h, headerH)
	}
	bw := w * 3 / 5
	return Rect{w - bw, headerH, bw, h - headerH}
}

// chatZones are the pane's parts: the thread's rows, the rule under it, the
// input (3 lines, growing to 6). Between the recipient row and the hints,
// a pane too short for a thread row and its rule has the input alone (ruleY
// -1, no thread). A card's chip takes the row above the input (§7), when
// the input keeps a row.
func (m *Model) chatZones(c *composeState) (f, thread Rect, ruleY int, input Rect) {
	f = chatRect(m.width, m.height, m.layout.Header.H)
	iw := max(1, f.W-4)
	avail := max(1, f.H-4) // from under the recipient row to above the hints
	inH := min(max(len(c.area.rowsAt(iw)), 3), 6)
	chip := 0
	if cardChipOn(c) && avail >= 2 {
		chip = 1
	}
	if avail < inH+2+chip {
		inH = min(inH, avail-chip)
		return f, Rect{f.X + 2, f.Y + 2, iw, 0}, -1, Rect{f.X + 2, f.Y + 2 + chip, iw, inH}
	}
	input = Rect{f.X + 2, f.Y + f.H - 2 - inH, iw, inH}
	ruleY = input.Y - 1 - chip
	thread = Rect{f.X + 2, f.Y + 2, iw, max(0, ruleY-(f.Y+2))}
	return f, thread, ruleY, input
}

// cardChipOn: the message carries a card's chip (§7).
func cardChipOn(c *composeState) bool { return c.chip != nil && c.chip.card != "" }

// chatChipRow is the card chip's row, above the input; ok false when there
// is none or no room for it (chatZones).
func (m *Model) chatChipRow(c *composeState) (Rect, bool) {
	f, _, _, in := m.chatZones(c)
	if !cardChipOn(c) || in.Y-1 < f.Y+2 {
		return Rect{}, false
	}
	return Rect{in.X, in.Y - 1, in.W, 1}, true
}

// chipLine is the card chip drawn in w cells, "⌗ <words>" filling the row
// and ✕ at its end: the words cut so the ✕ always shows; x is the ✕'s first
// cell.
func chipLine(ch *contextChip, w int) (l Line, x int) {
	lead := GlyphChipCard + " "
	tail := " " + GlyphRemove
	words := Fit(ch.card, max(1, w-Width(lead)-Width(tail)))
	l = Line{{Text: lead + words, Role: RoleAccent, Bold: true}, {Text: tail, Role: RoleMuted}}
	return l, Width(lead+words) + 1
}

// chipRemoveAt: (x, y) is the card chip's ✕.
func (m *Model) chipRemoveAt(c *composeState, x, y int) bool {
	r, ok := m.chatChipRow(c)
	if !ok || y != r.Y {
		return false
	}
	_, cx := chipLine(c.chip, r.W)
	return x >= r.X+cx && x < r.X+cx+Width(GlyphRemove)
}

// chatLayout builds the thread's rows when they changed or the width did,
// and keeps the scroll inside them. The update path only: View draws rows.
func (m *Model) chatLayout(c *composeState) {
	ch := c.chat
	if ch == nil {
		return
	}
	_, tr, _, _ := m.chatZones(c)
	if sig := askSigOf(m.chatAsks(ch.agent)); sig != ch.askSig { // a question asked or answered since the rows were drawn
		ch.askSig, ch.dirty = sig, true
	}
	if ch.dirty || ch.rowsW != tr.W {
		before, anchor, off := len(ch.rows), "", 0
		if ch.back > 0 && ch.back < len(ch.keys) { // scrolled up: the last row shown, as its message and its row in it
			i := len(ch.keys) - 1 - ch.back
			anchor = ch.keys[i]
			off = i - slices.Index(ch.keys, anchor)
		}
		ch.rows, ch.keys = m.chatRows(ch, tr.W)
		ch.rowsW, ch.dirty = tr.W, false
		if ch.back > 0 { // scrolled up: what is shown stays put, whatever came or went above or below it
			if first := slices.Index(ch.keys, anchor); anchor != "" && first >= 0 {
				n := 1
				for first+n < len(ch.keys) && ch.keys[first+n] == anchor {
					n++
				}
				ch.back = len(ch.keys) - 1 - (first + min(off, n-1))
			} else {
				ch.back += max(0, len(ch.rows)-before) // its message gone: as many rows up as were added
			}
		}
	}
	ch.back = min(ch.back, max(0, len(ch.rows)-tr.H))
	if ch.back == 0 {
		ch.fresh = 0
	}
}

// chatRows draws the thread at width w: day separators, then each message
// as its sender and time over its text, indented, a blank line between.
// keys name each row's message or question (a separator, the one after it):
// what a scrolled-up view is anchored on (chatLayout).
func (m *Model) chatRows(ch *chatView, w int) (out []Line, keys []string) {
	sent := map[string]bool{}
	for _, id := range m.cache_().Sent {
		sent[id] = true
	}
	role := RoleText
	if st := m.snap.agents[ch.agent]; st != nil {
		role = providerRole(st.provider, RoleText)
	}
	cur := ""
	add := func(ls ...Line) {
		for _, l := range ls {
			out, keys = append(out, l), append(keys, cur)
		}
	}
	day := ""
	sep := func(at time.Time) { // the day's separator, or the blank line between two messages
		if d := at.Local().Format("Mon 01-02"); d != day {
			day = d
			if len(out) > 0 {
				add(Line{})
			}
			label := " " + d + " "
			pad := max(0, w-Width(label))
			add(Line{{Text: strings.Repeat("─", pad/2) + label + strings.Repeat("─", pad-pad/2), Role: RoleDim}})
		} else if len(out) > 0 {
			add(Line{})
		}
	}
	agentHead := func(at time.Time) Line {
		return Line{{Text: at.Local().Format("15:04") + " ", Role: RoleMuted}, {Text: ch.agent, Role: role, Bold: true}, {Text: " (unverified)", Role: RoleDim}}
	}
	qs := m.chatAsks(ch.agent)
	newest := "" // the question Enter on an empty input acts on (chatAnswer)
	if len(qs) > 0 {
		newest = qs[len(qs)-1].key()
	}
	question := func(q chatQuestion) { // §8.4: drawn at its time, as the agent's
		cur = "q:" + q.askID + "\x00" + q.qid
		sep(q.at)
		add(FitLine(agentHead(q.at), w))
		l := Line{{Text: "  "}, {Text: GlyphWarn + " pending question: ", Role: RoleAttention, Bold: true}, {Text: "\"" + Preview(q.text) + "\"", Role: RoleText}}
		add(FitLine(l, w))
		if q.key() != ch.unfold {
			if q.key() == newest {
				what := "its options"
				if a, ok := findAsk(m.snap.asks, q.askID); ok && typedProofQuestion(a, q.qid) {
					what = "its ask page"
					if bus.PromoteQuestion(q.qid) {
						what = "the promotion's dialog"
					}
				}
				add(FitLine(Line{{Text: "    "}, {Text: "Enter on an empty input: " + what, Role: RoleMuted}}, w))
			}
			return
		}
		for i, o := range q.options { // as the ask panel numbers them (askPanelLayout)
			add(FitLine(Line{{Text: "    "}, {Text: Preview(askOptionLine(i, o)), Role: RoleText}}, w))
			if o.Description != "" {
				add(FitLine(Line{{Text: "       "}, {Text: Preview(o.Description), Role: RoleMuted}}, w))
			}
		}
		hint := "type its number then Enter · any other text is your answer · Enter on an empty input folds"
		if len(q.options) > 0 {
			hint = fmt.Sprintf("1-%d then Enter answers · any other text is your answer · Enter on an empty input folds", min(len(q.options), 9))
		}
		add(FitLine(Line{{Text: "    "}, {Text: hint, Role: RoleMuted}}, w))
	}
	for _, e := range ch.entries {
		for len(qs) > 0 && (e.pending || qs[0].at.Before(e.at)) { // the pending lines go last
			question(qs[0])
			qs = qs[1:]
		}
		cur = "e:" + e.stream + ":" + e.id
		if e.pending {
			cur = "p:" + strconv.Itoa(e.seq)
		}
		sep(e.at)
		head := Line{{Text: e.at.Local().Format("15:04") + " ", Role: RoleMuted}}
		switch {
		case e.person && (e.pending || e.stream == "cmd" && sent[e.id]):
			head = append(head, Seg{Text: "you", Role: RoleAccent, Bold: true})
		case e.person:
			head = append(head, Seg{Text: "you? (unverified)", Role: RoleAttention})
		default:
			head = agentHead(e.at)
		}
		if e.pending {
			head = append(head, Seg{Text: "  sending" + GlyphEllipsis, Role: RoleDim})
		}
		add(FitLine(head, w))
		var body []Line
		if e.pending || e.id == "" {
			body = renderMarkdown(e.text, max(1, w-2))
		} else {
			body = m.cache.markdown("chat:"+e.stream+":"+e.id, e.text, max(1, w-2))
		}
		for _, l := range body {
			add(append(Line{{Text: "  "}}, l...))
		}
	}
	for _, q := range qs {
		question(q)
	}
	return out, keys
}

// chatScroll moves the thread a page up (dir -1) or down.
func (m *Model) chatScroll(c *composeState, dir int) {
	ch := c.chat
	if ch == nil {
		return
	}
	_, tr, _, _ := m.chatZones(c)
	page := max(1, tr.H-1)
	ch.back = max(0, min(ch.back-dir*page, max(0, len(ch.rows)-tr.H)))
	if ch.back == 0 {
		ch.fresh = 0
	}
}

// drawChat draws the pane: the title, the recipient row, the thread, the
// rule (new messages below, the agent at work), the input and its hints.
func (m Model) drawChat(g *grid) {
	c := m.ui.compose
	f, tr, ruleY, in := m.chatZones(c)
	if f.W < 12 || f.H < 5 {
		return
	}
	for y := f.Y; y < f.Y+f.H; y++ {
		drawLine(g, f.X, y, f.W, nil, false)
	}
	title := Line{{Text: "Chat", Role: RoleText}}
	if r := c.recipient(); r != "" && !c.onTo {
		title = append(title, Seg{Text: " " + GlyphNone + " ", Role: RoleMuted}, Seg{Text: "@" + Preview(r), Role: RoleAccent})
	}
	hue := panelHue[PanelActivity]
	label := Line{{Text: modeWord(c.mode) + " " + GlyphDown, Role: RoleMuted}}
	if c.mode != "" {
		hue = RoleAttention
		label = Line{{Text: modeWord(c.mode) + " " + GlyphDown, Role: RoleAttention, Bold: true}}
	}
	drawFrame(g, f.X, f.Y, f.W, f.H, Frame{Title: title, Label: label, Focused: true, Hue: hue})
	style := borderCell(hue, true)
	if ch := c.chat; ch != nil && tr.H > 0 { // the thread's and the input's scrollbars on the right border
		drawScrollbar(g, f.X+f.W-1, tr.Y-1, tr.H+2, ScrollState{Total: len(ch.rows), Top: max(0, len(ch.rows)-ch.back-tr.H), Visible: tr.H}, style)
	}
	drawScrollbar(g, f.X+f.W-1, in.Y-1, in.H+2, ScrollState{Total: len(c.area.rowsAt(in.W)), Top: c.area.top, Visible: in.H}, style)
	if ch := c.chat; ch != nil && tr.H > 0 {
		rows := ch.rows
		end := max(0, len(rows)-ch.back)
		start := max(0, end-tr.H)
		for i, l := range rows[start:end] {
			drawLine(g, tr.X, tr.Y+i, tr.W, l, false)
		}
		if len(rows) == 0 {
			note := "no message with " + ch.agent + " in the last 3 days"
			if !ch.loaded {
				note = "reading the thread" + GlyphEllipsis
			}
			drawLine(g, tr.X, tr.Y, tr.W, Line{{Text: note, Role: RoleDim}}, false)
		}
	}
	rule := Line{}
	if ch := c.chat; ch != nil {
		if ch.fresh > 0 {
			rule = append(rule, Seg{Text: " " + GlyphDownArrow + " " + strconv.Itoa(ch.fresh) + " new ", Role: RoleAccent, Bold: true})
		}
		if st := m.snap.agents[ch.agent]; st != nil && st.state == "working" {
			rule = append(rule, Seg{Text: " " + ch.agent + " is working" + GlyphEllipsis + " ", Role: RoleMuted})
		}
		if ch.err != "" {
			rule = append(rule, Seg{Text: " thread: " + Preview(ch.err) + " ", Role: RoleError})
		}
	}
	m.drawComposeTo(g, c, f) // its completions over the thread's first row
	if ruleY >= 0 {
		line := Line{{Text: strings.Repeat("─", max(0, f.W-4-rule.Width())), Role: RoleLine}}
		drawLine(g, f.X+2, ruleY, f.W-4, append(rule, line...), false)
	}
	if r, ok := m.chatChipRow(c); ok {
		l, _ := chipLine(c.chip, r.W)
		drawLine(g, r.X, r.Y, r.W, l, false)
	}
	m.drawComposeInput(g, c, in)
	m.drawComposeFootRow(g, c, f)
}
