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

// The chat's thread drawn as lines (board-plan-chat-r3 §1.6, D§PR8): no
// frame, no bar and no band; a message's sign and colour say whose it is.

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
	chatFoldOver = 8
	chatFoldShow = 5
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

// chatRows draws the thread at width w: day separators, then each message, a
// blank line between. keys name each row's message or question (a separator,
// the one after it): what a scrolled-up view is anchored on (chatLayout).
// kinds say what a click on the row does.
func (m *Model) chatRows(ch *chatView, w int) (out []Line, keys []string, kinds []rowKind) {
	sent := map[string]bool{}
	for _, id := range m.cache_().Sent {
		sent[id] = true
	}
	cur := ""
	add := func(k rowKind, ls ...Line) {
		for _, l := range ls {
			out, keys, kinds = append(out, l), append(keys, cur), append(kinds, k)
		}
	}
	day := ""
	sep := func(at time.Time) { // the day's separator, or the blank line between two messages
		if d := at.Local().Format("Mon 01-02"); d != day {
			day = d
			if len(out) > 0 {
				add(rowApart, Line{})
			}
			label := " " + d + " "
			pad := max(0, w-Width(label))
			add(rowApart, Line{{Text: strings.Repeat("─", pad/2) + label + strings.Repeat("─", pad-pad/2), Role: RoleDim}})
		} else if len(out) > 0 {
			add(rowApart, Line{})
		}
	}
	role := m.chatAgentRole(ch.agent)
	marked := false // a ? drawn: the legend explains it (T§4)
	marks := m.chatMarks(ch, sent, w)
	hide, hidden, older := m.chatHidden(ch), 0, false // /hide-older: how many messages are not drawn, and whether anything is
	var waits []bus.Ask                                 // of it, the open questions, oldest first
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
	beside := Width("sending" + GlyphEllipsis) // the widest time beside the person's words: they all wrap at one width, which the Markdown cache is keyed by
	for _, e := range ch.entries {
		if e.person && !e.pending {
			beside = max(beside, m.chatRight("", e.at, true).Width())
		}
	}
	drawn := m.chatAskDrawn(ch) // an answer is drawn under its question, never as a message of its own
	outcomes := m.chatReportOutcomes(ch)
	for i, e := range ch.entries {
		if e.qid != "" && (drawn[e.ref] || slices.ContainsFunc(ch.entries[:i], func(x chatEntry) bool { return x.qid != "" && x.ref == e.ref })) {
			continue
		}
		if hide.holds(e) {
			hidden, older = hidden+1, true
			continue
		}
		mark(func(at time.Time) bool { return e.pending || at.Before(e.at) }) // the pending lines go last
		cur = "e:" + e.stream + ":" + e.id
		switch {
		case e.pending:
			cur = "p:" + strconv.Itoa(e.seq)
		case e.qid != "":
			cur = chatFormKey + e.ref
		}
		sep(e.at)
		if e.qid != "" { // its ask is past its record (7 days): the answers alone
			for _, x := range ch.entries {
				if x.qid != "" && x.ref == e.ref {
					add(rowPart, m.chatAnswerRows("you", x.at, x.said+" "+GlyphNone+" "+x.qid, !sent[x.id], w)...)
				}
			}
			continue
		}
		if e.stream == "report" && e.ev.ID != "" {
			add(rowHot, m.chatReportRows(ch, e.ev, outcomes[e.id], w)...)
			continue
		}
		claim := !e.person || !e.pending && !(e.stream == "cmd" && sent[e.id]) // the name is a claim: an agent's, or a person's entry busmon did not send (§5)
		marked = marked || claim
		right := m.chatRight("", e.at, claim)
		if e.pending {
			right = Line{{Text: "sending" + GlyphEllipsis, Role: RoleDim}}
		}
		bw, cached := max(1, w-2), "chat:"
		if e.person { // its first line shares its row with the time
			bw, cached = max(1, w-3-beside), "chat-you:"
		}
		var body []Line
		if e.pending || e.id == "" {
			body = renderMarkdown(e.text, bw)
		} else {
			body = m.cache.markdown(cached+e.stream+":"+e.id, e.text, bw)
		}
		body, long := ch.folded(cur, body)
		kind, block := rowPart, BlockNone
		if long {
			kind = rowHot
		}
		if e.person && m.cfg.settings.ChatBackgrounds {
			block = BlockPerson
		}
		if e.person {
			first := Line{{Text: GlyphPrompt + " ", Role: RoleAccent, Bold: true}}
			if len(body) > 0 {
				first, body = append(first, body[0]...), body[1:]
			}
			add(kind, onBlock(rowRight(first, right, w), w, block))
		} else {
			add(kind, rowRight(Line{{Text: GlyphWorking + " ", Role: role}, {Text: ch.agent, Role: role, Bold: true}}, right, w))
		}
		for _, l := range body {
			add(kind, onBlock(indented(l), w, block))
		}
	}
	mark(func(time.Time) bool { return true })
	marked = marked || slices.ContainsFunc(out, func(l Line) bool { return len(l) > 0 && l[len(l)-1].Text == claimMark })
	if ch.sel != "" { // History's selected message: its first row on the selection (chat-v3-plan §2.2)
		for i, k := range keys {
			if k == ch.sel && kinds[i] != rowApart {
				out[i] = selectedLine(out[i], w)
				break
			}
		}
	}
	if marked { // T§4: the compact mark keeps its meaning on screen
		legend := FitLine(Line{{Text: "? ", Role: RoleDim, Bold: true}, {Text: "sender not verified: a bus name is not bound to who wrote it", Role: RoleDim}}, w)
		out, keys, kinds = append([]Line{legend, {}}, out...), append([]string{keys[0], keys[0]}, keys...), append([]rowKind{rowApart, rowApart}, kinds...)
	}
	if older {
		top, question := m.hiddenRows(hidden, waits, w)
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

// claimMark follows a time whose sender's name is a claim (chatRows' legend).
const claimMark = " ?"

// indented is a message's line under its head.
func indented(l Line) Line { return append(Line{{Text: "  "}}, l...) }

// chatRight is a message's right edge: its outcome ("resolved 23:04"), its
// time and, for a name that is a claim, the ? mark. Every time ends in one
// column, marked or not.
func (m *Model) chatRight(outcome string, at time.Time, claim bool) Line {
	var l Line
	if outcome != "" {
		l = Line{{Text: outcome, Role: RoleMuted}, {Text: "  "}}
	}
	t := m.chatTime(at)
	if t != "" {
		l = append(l, Seg{Text: t, Role: RoleMuted})
	}
	switch {
	case claim:
		l = append(l, Seg{Text: claimMark, Role: RoleDim})
	case len(l) > 0:
		l = append(l, Seg{Text: "  "})
	}
	return l
}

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

// chatMarks are the thread's questions and cleared cards, oldest first.
func (m *Model) chatMarks(ch *chatView, sent map[string]bool, w int) []chatMark {
	var out []chatMark
	claims := map[string]bool{} // an answer whose entry busmon did not send: its name is a claim (§5)
	for _, e := range ch.entries {
		if e.qid != "" && !sent[e.id] {
			claims[e.ref+"\x00"+e.qid] = true
		}
	}
	for _, a := range m.chatAskMarks(ch) {
		kind := rowPart
		if a.ask.Open() > 0 {
			kind = rowHot
		}
		var rows []Line
		if a.ask.Open() > 0 && m.chatWide() { // answered in its window alone
			rows = m.chatQuestionLine(questionAbout(a.ask), a.at, w)
		} else {
			rows = m.chatAskRows(ch, a.ask, claims, w)
		}
		out = append(out, chatMark{at: a.at, key: a.key, kind: kind, rows: rows, ask: a.ask})
	}
	if m.chatInbox(ch) {
		for _, c := range m.inboxCards(ch, chatFormAsks(ch)) {
			if m.askCard(c) {
				continue
			}
			if id, ok := strings.CutPrefix(c.key, "report:report:"); ok && ch.open[id] && inboxMsgKey(ch, c) == "" {
				if ev, ok := m.chatReportEvent(ch, id); ok { // its report unfolded where its card is (chat-v3-plan §2.3), which reads it: its card cleared, it stays
					out = append(out, chatMark{at: c.at, key: inboxCardKey + c.key, kind: rowHot, rows: m.chatReportRows(ch, ev, "", w)})
					continue
				}
			}
			if rows := m.inboxRows(ch, c, w); len(rows) > 0 {
				out = append(out, chatMark{at: c.at, key: inboxCardKey + c.key, kind: rowPart, rows: rows})
			}
		}
	}
	slices.SortStableFunc(out, func(x, y chatMark) int { return cmp.Or(x.at.Compare(y.at), strings.Compare(x.key, y.key)) })
	return out
}

// chatAskRows is ask a in the thread (§3 C2): "◆ <question>" with its state
// and time at the right, and under it, once, the person's answer. Several
// questions: the ask's title and how many are answered, then each of them.
// Another agent's ask names it. The options are the panel's (chat_panel.go).
func (m *Model) chatAskRows(ch *chatView, a bus.Ask, claims map[string]bool, w int) []Line {
	a = m.withLocalAnswers(a)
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
	right := m.chatRight(state, time.UnixMilli(a.CreatedAt), true)
	var out []Line
	head := func(text string) { // wrapped beside the state, never cut
		for i, l := range wrapPlain(Preview(text), max(1, w-lead.Width()-right.Width()-1), RoleText, bold) {
			if i == 0 {
				out = append(out, rowRight(append(slices.Clone(lead), l...), right, w))
			} else {
				out = append(out, FitLine(indented(l), w))
			}
		}
		if len(out) == 0 {
			out = []Line{rowRight(lead, right, w)}
		}
	}
	answer := func(q bus.AskQuestionState) {
		if q.Answer == nil {
			return
		}
		if q.Answer.Withdrawn {
			if total > 1 {
				out = append(out, FitLine(Line{{Text: "    closed", Role: RoleDim}}, w))
			}
			return
		}
		by := q.Answer.By
		if by == "" || by == m.cfg.self {
			by = "you"
		}
		out = append(out, m.chatAnswerRows(by, time.UnixMilli(q.Answer.At), q.Answer.Value(), claims[a.ID+"\x00"+q.ID], w)...)
	}
	if total == 1 {
		head(a.Questions[0].Question)
		answer(a.Questions[0])
		return out
	}
	head(a.Title)
	for i, q := range a.Questions {
		for _, l := range wrapSpans([]mdSpan{{text: Preview(q.Question), role: RoleMuted}}, w, fmt.Sprintf("  %d. ", i+1), "     ") {
			out = append(out, FitLine(l, w))
		}
		answer(q)
	}
	return out
}

// chatAnswerRows is an answer under its question, "↳ you 23:03: <words>",
// wrapped, never cut.
func (m *Model) chatAnswerRows(by string, at time.Time, words string, claim bool, w int) []Line {
	lead := "  " + GlyphSources + " " + Preview(by)
	if t := m.chatTime(at); t != "" && at.UnixMilli() > 0 { // a record with no time says none
		lead += " " + t
	}
	out := wrapSpans([]mdSpan{{text: DetailText(words), role: RoleText}}, max(1, w-Width(claimMark)), lead+": ", "    ")
	if len(out) == 0 {
		out = []Line{{{Text: lead + ":"}}}
	}
	out[0][0].Role = RoleAccent
	if claim {
		out[0] = append(out[0], Seg{Text: claimMark, Role: RoleDim})
	}
	for i := range out {
		out[i] = FitLine(out[i], w)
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
