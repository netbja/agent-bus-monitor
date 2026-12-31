package main

import (
	"cmp"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/quota"
)

// The chat's thread drawn as lines (busmon-chat-simple-design §3): no frame,
// no name and no time on a message's row (chat_kinds.go).

// rowKind is what a row of the thread takes from the mouse and the keyboard.
type rowKind uint8

const (
	rowApart rowKind = iota // a blank line, a day, the legend: part of no message
	rowPart                 // a message's: a click selects it
	rowHot                  // a message's that a click or Enter toggles or opens
)

// A long message shows its first chatFoldShow rows and "▸ n more lines"; up
// to chatFoldOver rows it is drawn whole, so n is never one or two.
const (
	chatFoldOver = 19
	chatFoldShow = 16
)

// chatMark is what the thread draws at its time besides its messages: a
// question with its answers, or a cleared card.
type chatMark struct {
	at   time.Time
	key  string
	kind rowKind
	rows []Line
	ask  bus.Ask // the question it draws, if one
}

// chatEntryKey is entry e's row key: an answer's is its ask's.
func chatEntryKey(e chatEntry) string {
	switch {
	case e.pending:
		return "p:" + strconv.Itoa(e.seq)
	case e.qid != "":
		return chatFormKey + e.ref
	}
	return "e:" + e.stream + ":" + e.id
}

// chatRows draws the thread at width w: each message, a blank line between,
// and the times (chatTimeRows). keys name each row's message or question (a
// time, the one after it): what a scrolled-up view is anchored on
// (chatLayout). kinds say what a click on the row does.
func (m *Model) chatRows(ch *chatView, w int) (out []Line, keys []string, kinds []rowKind) {
	cur := ""
	add := func(k rowKind, ls ...Line) {
		for _, l := range ls {
			out, keys, kinds = append(out, plainEnd(l, w)), append(keys, cur), append(kinds, k)
		}
	}
	var last time.Time
	sep := func(at time.Time) { // what comes between two messages
		if len(out) > 0 {
			add(rowApart, Line{})
		}
		add(rowApart, m.chatTimeRows(last, at, w)...)
		last = at
	}
	marks := m.chatMarks(ch, w)
	hide, hidden, older := m.chatHidden(ch), 0, false // /hide-older: how many messages are not drawn, and whether anything is
	var waits []bus.Ask                               // of it, the open questions, oldest first
	marks = slices.DeleteFunc(marks, func(x chatMark) bool {
		if !hide.holdsAt(x.at) {
			return false
		}
		if x.ask.Open() > 0 {
			waits = append(waits, x.ask)
		}
		older = true
		return true
	})
	mark := func(before func(time.Time) bool) {
		for len(marks) > 0 && before(marks[0].at) {
			cur = marks[0].key
			sep(marks[0].at)
			add(marks[0].kind, marks[0].rows...)
			marks = marks[1:]
		}
	}
	drawn := m.chatAskDrawn(ch) // an answer is drawn under its question, never as a message of its own
	outcomes, updates := m.chatReportOutcomes(ch), m.chatUpdates(ch)
	for i, e := range ch.entries {
		if e.qid != "" && (drawn[e.ref] || slices.ContainsFunc(ch.entries[:i], func(x chatEntry) bool { return x.qid != "" && x.ref == e.ref })) {
			continue
		}
		if hide.holds(e) {
			hidden, older = hidden+1, true
			continue
		}
		mark(func(at time.Time) bool { return e.pending || at.Before(e.at) }) // the pending lines go last
		cur = chatEntryKey(e)
		sep(e.at)
		ours := m.chatOurs(e)
		if e.qid != "" { // its ask is past its record (7 days): the answers alone
			for _, x := range ch.entries {
				if x.qid != "" && x.ref == e.ref {
					add(rowPart, m.chatAnswerRows(m.cfg.self, x.said+" "+GlyphNone+" "+x.qid, m.chatOurs(x), w)...)
				}
			}
			continue
		}
		if act, ok := m.cache_().sentMerge(e.id); ours && ok { // from its record, never from the entry's text
			add(rowPart, didRows(fmt.Sprintf("%s You approved the merge of PR #%d", GlyphDone, act.PR), w)...)
			continue
		}
		kindOf := func(long bool) rowKind {
			if long {
				return rowHot
			}
			return rowPart
		}
		if e.stream == "report" && e.ev.ID != "" {
			rows, long := m.chatReportRows(ch, cur, e.ev, updates[e.id], outcomes[e.id], w)
			add(kindOf(long), rows...)
			continue
		}
		bw, cached := max(1, theirW(w)-2), "chat:"
		if ours {
			bw, cached = max(1, rightWidth(w)-2), "chat-you:"
		}
		var body []Line
		if e.pending || e.id == "" {
			body = renderMarkdown(e.text, bw)
		} else {
			body = m.cache.markdown(cached+e.stream+":"+e.id, e.text, bw)
		}
		body, long := ch.folded(cur, body)
		switch {
		case ours:
			add(kindOf(long), m.yourRows(body, w)...)
			if e.pending {
				add(rowPart, didRows("sending"+GlyphEllipsis, w)...)
			}
		case e.person:
			add(rowPart, claimRows(m.cfg.self, w)...)
			add(kindOf(long), theirRows(body, false, w)...)
		default:
			add(kindOf(long), theirRows(body, false, w)...)
		}
	}
	mark(func(time.Time) bool { return true })
	if older {
		top, question := m.hiddenRows(hidden, waits, theirW(w))
		n, key, kind := len(top), "", rowPart
		if len(waits) > 0 {
			key = m.askRowKey(ch, waits[0].ID)
			if m.chatWide() {
				kind = rowHot
			}
		}
		top = append(top, question...)
		if len(out) > 0 {
			top = append(top, Line{})
		}
		tk, tn := make([]string, len(top)), make([]rowKind, len(top))
		for i := range question {
			tk[n+i], tn[n+i] = key, kind
		}
		out, keys, kinds = append(top, out...), append(tk, keys...), append(tn, kinds...)
	}
	return out, keys, kinds
}

// askRowKey is ask id's row key in ch.
func (m *Model) askRowKey(ch *chatView, id string) string {
	for _, a := range m.chatAskMarks(ch) {
		if a.ask.ID == id {
			return a.key
		}
	}
	return ""
}

// indented is a message's line under its head.
func indented(l Line) Line { return append(Line{{Text: "  "}}, l...) }

// rowRight is l with right at the row's end, l cut when both do not fit.
func rowRight(l, right Line, w int) Line {
	if right.Width() == 0 {
		return FitLine(l, w)
	}
	room := w - right.Width() - 1
	if room < 1 {
		return FitLine(append(slices.Clone(l), right...), w)
	}
	l = FitLine(slices.Clone(l), room)
	return append(append(l, Seg{Text: strings.Repeat(" ", w-l.Width()-right.Width())}), right...)
}

// selectedLine is l, w cells wide, on the selection.
func selectedLine(l Line, w int) Line {
	out := slices.Clone(l)
	if pad := w - l.Width(); pad > 0 {
		out = append(out, Seg{Text: strings.Repeat(" ", pad)})
	}
	for i := range out {
		out[i].Sel = true
	}
	return out
}

// folded is a message's body as ch shows it: whole when short or unfolded,
// else its first rows and "▸ n more lines". long: a click or Enter toggles it.
func (ch *chatView) folded(key string, body []Line) (shown []Line, long bool) {
	if len(body) <= chatFoldOver {
		return body, false
	}
	if ch.whole[key] {
		return body, true
	}
	more := Line{{Text: fmt.Sprintf("%s %d more lines", GlyphCardFocus, len(body)-chatFoldShow), Role: RoleMuted}}
	return append(slices.Clone(body[:chatFoldShow]), more), true
}

// chatFormKey prefixes the thread row keys of an ask the person answered,
// where no card or open question keys it.
const chatFormKey = "f:"

// chatAskMark is an ask the thread draws: its record and its rows' key.
type chatAskMark struct {
	ask bus.Ask
	key string
	at  time.Time
}

// chatAskMarks are the asks the thread draws, each once: in master's, every
// ask of the inbox's cards; elsewhere, the agent's open ones; and in both,
// those the person answered here.
func (m *Model) chatAskMarks(ch *chatView) []chatAskMark {
	var out []chatAskMark
	seen := map[string]bool{}
	add := func(id, key string) {
		if a, ok := findAsk(m.snap.asks, id); ok && !seen[id] {
			seen[id] = true
			out = append(out, chatAskMark{ask: a, key: key, at: time.UnixMilli(a.CreatedAt)})
		}
	}
	if m.chatInbox(ch) {
		for _, c := range m.inboxCards(ch, chatFormAsks(ch)) {
			if m.askCard(c) {
				add(c.askID, inboxCardKey+c.key)
			}
		}
	} else {
		for _, q := range m.chatAsks(ch.agent) {
			add(q.askID, "q:"+q.key())
		}
	}
	for _, e := range ch.entries {
		if e.qid != "" {
			add(e.ref, chatFormKey+e.ref)
		}
	}
	return out
}

// askCard: card c is a plain ask with its record, drawn as its question and
// its answers; a draft's and a promotion's keep their own cleared line.
func (m *Model) askCard(c inboxCard) bool {
	if c.kind != "ask" || c.askID == "" {
		return false
	}
	a, ok := findAsk(m.snap.asks, c.askID)
	return ok && a.ReplacedBy == ""
}

// chatAskDrawn are the asks whose answers the thread draws from their record.
func (m *Model) chatAskDrawn(ch *chatView) map[string]bool {
	out := map[string]bool{}
	for _, a := range m.chatAskMarks(ch) {
		out[a.ask.ID] = true
	}
	return out
}

// chatMarks are the thread's questions, the reports to the person from other
// agents that a card stands for, and the cleared cards, oldest first.
func (m *Model) chatMarks(ch *chatView, w int) []chatMark {
	var out []chatMark
	for _, a := range m.chatAskMarks(ch) {
		kind := rowPart
		if a.ask.Open() > 0 {
			kind = rowHot
		}
		var rows []Line
		if a.ask.Open() > 0 && m.chatWide() { // answered in its window alone
			rows = m.chatQuestionLine(questionAbout(a.ask), a.at, theirW(w))
		} else {
			rows = m.chatAskRows(ch, a.ask, w)
		}
		out = append(out, chatMark{at: a.at, key: a.key, kind: kind, rows: rows, ask: a.ask})
	}
	if m.chatInbox(ch) {
		for _, c := range m.inboxCards(ch, chatFormAsks(ch)) {
			if m.askCard(c) {
				continue
			}
			if id, ok := strings.CutPrefix(c.key, "report:report:"); ok && inboxMsgKey(ch, c) == "" {
				if ev, ok := m.chatReportEvent(ch, id); ok {
					key, kind := inboxCardKey+c.key, rowPart
					rows, long := m.chatReportRows(ch, key, ev, false, reportOutcome(c), w)
					if long {
						kind = rowHot
					}
					out = append(out, chatMark{at: bus.IDTime(id), key: key, kind: kind, rows: rows})
					continue
				}
			}
			if rows := m.inboxRows(ch, c, theirW(w)); len(rows) > 0 {
				out = append(out, chatMark{at: c.at, key: inboxCardKey + c.key, kind: rowPart, rows: rows})
			}
		}
	}
	slices.SortStableFunc(out, func(x, y chatMark) int { return cmp.Or(x.at.Compare(y.at), strings.Compare(x.key, y.key)) })
	return out
}

// chatAskRows is ask a in the thread (§3 C2): "◆ <question>" with its state
// at the right, and under it, once, the person's answer. Several
// questions: the ask's title and how many are answered, then each of them.
// Another agent's ask names it. The options are the panel's (chat_panel.go).
func (m *Model) chatAskRows(ch *chatView, a bus.Ask, w int) []Line {
	a, tw := m.withLocalAnswers(a), theirW(w) // the title is an agent's text
	n, last := 0, int64(0)
	for _, q := range a.Questions {
		if q.Answer != nil && !q.Answer.Withdrawn {
			n++
			last = max(last, q.Answer.At)
		}
	}
	open, total := a.Open(), len(a.Questions)
	state := "waiting"
	switch {
	case open > 0 && total > 1:
		state = fmt.Sprintf("%d/%d answered", n, total)
	case open > 0:
	case n == 0:
		state = "closed"
	default:
		state = "answered"
		if n < total {
			state = fmt.Sprintf("%d/%d answered", n, total)
		}
		if t := m.chatTime(time.UnixMilli(last)); last > 0 && t != "" {
			state += " " + t
		}
	}
	role, bold := RoleMuted, false
	if open > 0 {
		role, bold = RoleAttention, true
	}
	lead := Line{{Text: GlyphGate + " ", Role: role, Bold: bold}}
	if a.From != ch.agent {
		lead = append(lead, Seg{Text: Preview(a.From), Role: m.chatAgentRole(a.From), Bold: true}, Seg{Text: " " + GlyphNone + " ", Role: RoleMuted})
	}
	right := Line{{Text: state, Role: RoleMuted}}
	var out []Line
	head := func(text string) { // wrapped beside the state, never cut
		for i, l := range wrapPlain(Preview(text), max(1, tw-lead.Width()-right.Width()-1), RoleText, bold) {
			if i == 0 {
				out = append(out, rowRight(append(slices.Clone(lead), l...), right, tw))
			} else {
				out = append(out, FitLine(indented(l), tw))
			}
		}
		if len(out) == 0 {
			out = []Line{rowRight(lead, right, tw)}
		}
	}
	answer := func(q bus.AskQuestionState) {
		if q.Answer == nil {
			return
		}
		if q.Answer.Withdrawn {
			if total > 1 {
				out = append(out, FitLine(Line{{Text: "    closed", Role: RoleDim}}, tw))
			}
			return
		}
		value := q.Answer.Value()
		out = append(out, m.chatAnswerRows(cmp.Or(q.Answer.By, m.cfg.self), value, m.cache_().sentAnswer(a.ID, q.ID, value), w)...)
	}
	if total == 1 {
		head(a.Questions[0].Question)
		answer(a.Questions[0])
		return out
	}
	head(a.Title)
	for i, q := range a.Questions {
		for _, l := range wrapSpans([]mdSpan{{text: Preview(q.Question), role: RoleMuted}}, tw, fmt.Sprintf("  %d. ", i+1), "     ") {
			out = append(out, FitLine(l, tw))
		}
		answer(q)
	}
	return out
}

// chatAnswerRows is an answer under its question, whole: this busmon's own at
// the right, "✓ You answered: <words>"; any other's at the left, under words
// that say it was not sent from here.
func (m *Model) chatAnswerRows(by, words string, ours bool, w int) []Line {
	if ours {
		return didRows(GlyphDone+" You answered: "+DetailText(words), w)
	}
	out := wrapSpans([]mdSpan{{text: DetailText(Preview(by) + "? " + notFromHere + ": " + words), role: RoleText}}, theirW(w), "  "+GlyphSources+" ", "    ")
	for i := range out {
		out[i] = FitLine(out[i], theirW(w))
	}
	return out
}

// onBlock is l padded to w with every run on block's background; l as it
// is for BlockNone. A cached Markdown line is copied, never written to.
func onBlock(l Line, w int, block Block) Line {
	if block == BlockNone {
		return l
	}
	out := make(Line, 0, len(l)+1)
	for _, s := range l {
		if s.Block == BlockNone { // a code block keeps its own
			s.Block = block
		}
		out = append(out, s)
	}
	if pad := w - out.Width(); pad > 0 {
		out = append(out, Seg{Text: strings.Repeat(" ", pad), Block: block})
	}
	return out
}

// chatTime is a message's time as chat.timestamps writes it: clock (15:04,
// the default), relative (display.date_format's words), off ("").
func (m *Model) chatTime(at time.Time) string {
	switch m.cfg.settings.ChatTimestamps {
	case "off":
		return ""
	case "relative": // the model's clock, as every age busmon draws (chat-heads-flake); before the first tick, the wall's
		now := m.now
		if now.IsZero() {
			now = time.Now()
		}
		return quota.ResetLabel(at, now, dateFormat)
	}
	return at.Local().Format("15:04")
}
