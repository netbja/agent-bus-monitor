package main

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/quota"
)

// The chat's thread drawn as lines (chat-ui-v2-plan §2).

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
	if ch.agent == "master" { // T§3 "Master messages": mint, whatever its provider
		role = RoleOK
	}
	marked := false // a ? drawn: the legend explains it (T§4)
	// head is a message's head, w wide (chat-v3-plan §2.4): the bar, the bold
	// name and its kind ("· You", "· <client>"), extra, then the time at the
	// right edge and after it the ? mark, the identity never shown as verified.
	head := func(bar Role, name string, at time.Time, mark bool, extra ...Seg) Line {
		l := Line{{Text: GlyphChatBar, Role: bar}, {Text: " "}, {Text: name, Role: bar, Bold: true}}
		l = append(l, extra...)
		var right Line
		if t := m.chatTime(at); t != "" {
			right = append(right, Seg{Text: t, Role: RoleMuted})
		}
		if mark {
			marked = true
			right = append(right, Seg{Text: " ?", Role: RoleDim})
		} else if len(right) > 0 {
			right = append(right, Seg{Text: "  "}) // the mark's cells: every time ends in one column
		}
		if len(right) == 0 {
			return FitLine(l, w)
		}
		pad := w - l.Width() - right.Width()
		if pad < 2 { // too narrow: the time and the mark after the name, as before
			return FitLine(append(append(l, Seg{Text: "  "}), right...), w)
		}
		return append(append(l, Seg{Text: strings.Repeat(" ", pad)}), right...)
	}
	agentName := ch.agent
	if st := m.snap.agents[ch.agent]; st != nil {
		if cl := chatClientOf(st); cl != "" {
			agentName += " · " + cl
		}
	}
	agentHead := func(at time.Time, extra ...Seg) Line { return head(role, agentName, at, true, extra...) }
	// barred is l under its message's bar, in place of its first two cells.
	barred := func(bar Role, l Line) Line {
		return append(Line{{Text: GlyphChatBar, Role: bar}, {Text: " "}}, l...)
	}
	person := "You" // the kind alone when no person.name is set
	if n := m.cfg.settings.PersonName; n != "" {
		person = Preview(n) + " · You"
	}
	blocks := m.cfg.settings.ChatBackgrounds
	qs := m.chatAsks(ch.agent)
	var cards []inboxCard // master's thread: the inbox's cards, an ask's question among them (board-redesign §4.1)
	focus := ""
	if chatInbox(ch) {
		qs, cards = nil, m.inboxCards(ch, chatFormAsks(ch))
		focus = inboxFocus(ch, cards)
	}
	card := func(c inboxCard) { // drawn at its time, from its record: not a message; an open one only expanded (chat v2.1 §3)
		if id, ok := strings.CutPrefix(c.key, "report:report:"); ok && c.open && ch.open[id] && inboxMsgKey(ch, c) == "" {
			if ev, ok := m.chatReportEvent(ch, id); ok { // its report unfolded where its card is (chat-v3-plan §2.3)
				cur = inboxCardKey + c.key
				sep(c.at)
				add(m.chatReportCard(ch, ev, "", w)...)
				return
			}
		}
		rows := m.inboxRows(ch, c, focus, w)
		if len(rows) == 0 {
			return
		}
		cur = inboxCardKey + c.key
		sep(c.at)
		add(rows...)
	}
	newest := "" // the question Ctrl+R acts on (chatQuestionAct)
	if len(qs) > 0 {
		newest = qs[len(qs)-1].key()
	}
	question := func(q chatQuestion) { // §8.4: drawn at its time, as the agent's
		cur = "q:" + q.askID + "\x00" + q.qid
		sep(q.at)
		add(FitLine(agentHead(q.at), w))
		l := Line{{Text: GlyphChatBar, Role: role}, {Text: " "}, {Text: GlyphWarn + " pending question: ", Role: RoleAttention, Bold: true}, {Text: "\"" + Preview(q.text) + "\"", Role: RoleText}}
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
				add(FitLine(barred(role, Line{{Text: "  "}, {Text: "Ctrl+R: " + what, Role: RoleMuted}}), w))
			}
			return
		}
		for i, o := range q.options { // as the ask panel numbers them (askPanelLayout)
			add(FitLine(barred(role, Line{{Text: "  "}, {Text: Preview(askOptionLine(i, o)), Role: RoleText}}), w))
			if o.Description != "" {
				add(FitLine(barred(role, Line{{Text: "     "}, {Text: Preview(o.Description), Role: RoleMuted}}), w))
			}
		}
		hint := "type your answer then send · Ctrl+R folds"
		if len(q.options) > 0 {
			hint = fmt.Sprintf("1-%d then send answers · any other text is your answer · Ctrl+R folds", min(len(q.options), 9))
		}
		add(FitLine(barred(role, Line{{Text: "  "}, {Text: hint, Role: RoleMuted}}), w))
	}
	outcomes := m.chatReportOutcomes(ch) // a cleared card of a report drawn here: a word on its head (§2.3)
	forms := map[string][]chatEntry{}    // ask id: the person's answers to it, in id order (T§5)
	for _, e := range ch.entries {
		if e.qid != "" {
			forms[e.ref] = append(forms[e.ref], e)
		}
	}
	for _, e := range ch.entries {
		if e.qid != "" && forms[e.ref] == nil { // its ask's block is drawn, at its first answer
			continue
		}
		for len(qs) > 0 && (e.pending || qs[0].at.Before(e.at)) { // the pending lines go last
			question(qs[0])
			qs = qs[1:]
		}
		for len(cards) > 0 && (e.pending || cards[0].at.Before(e.at)) {
			card(cards[0])
			cards = cards[1:]
		}
		cur = "e:" + e.stream + ":" + e.id
		if e.pending {
			cur = "p:" + strconv.Itoa(e.seq)
		}
		sep(e.at)
		if e.qid != "" {
			cur = chatFormKey + e.ref
			for _, l := range m.chatForm(ch, e.ref, forms[e.ref], sent, w) {
				if blocks {
					l = onBlock(l, w, BlockPerson)
				}
				add(l)
			}
			marked = marked || slices.ContainsFunc(forms[e.ref], func(x chatEntry) bool { return !sent[x.id] })
			forms[e.ref] = nil
			continue
		}
		if e.stream == "report" && e.ev.ID != "" { // a card, folded or unfolded (chat-v3-plan §2.3); its body once
			add(m.chatReportCard(ch, e.ev, outcomes[e.id], w)...)
			continue
		}
		bar, block := role, BlockNone
		var sending []Seg
		if e.pending {
			sending = []Seg{{Text: "  sending" + GlyphEllipsis, Role: RoleDim}}
		}
		var h Line
		switch {
		case e.person && (e.pending || e.stream == "cmd" && sent[e.id]):
			bar, h = RoleAccent, head(RoleAccent, person, e.at, false, sending...)
		case e.person: // a person entry busmon did not send: the name is a claim (§5)
			bar, h = RoleAccent, head(RoleAccent, person, e.at, true, sending...)
		default:
			h = agentHead(e.at, sending...)
		}
		if e.person && blocks { // T§3, Q2 A: the person's block on its background
			block = BlockPerson
		}
		var body []Line
		if e.pending || e.id == "" {
			body = renderMarkdown(e.text, max(1, w-2))
		} else {
			body = m.cache.markdown("chat:"+e.stream+":"+e.id, e.text, max(1, w-2))
		}
		add(onBlock(FitLine(h, w), w, block))
		for _, l := range body {
			add(onBlock(barred(bar, l), w, block))
		}
	}
	for _, q := range qs {
		question(q)
	}
	for _, c := range cards {
		card(c)
	}
	if ch.sel != "" { // History's selected message: its first cell in the accent (chat-v3-plan §2.2)
		if i := slices.Index(keys, ch.sel); i >= 0 && len(out[i]) > 0 {
			l := slices.Clone(out[i])
			l[0].Role, l[0].Bold = RoleAccent, true
			if l[0].Text == GlyphChatBar {
				l[0].Text = GlyphCardFocus
			}
			out[i] = l
		}
	}
	if marked { // T§4: the compact mark keeps its meaning on screen
		legend := FitLine(Line{{Text: "? ", Role: RoleDim, Bold: true}, {Text: "sender not verified: a bus name is not bound to who wrote it", Role: RoleDim}}, w)
		out, keys = append([]Line{legend, {}}, out...), append([]string{keys[0], keys[0]}, keys...)
	}
	return out, keys
}

// chatFormKey prefixes an answers' block's rows in chatView.keys.
const chatFormKey = "f:"

// chatForm is the block of the person's answers to ask (chat-ui-v2-plan §4,
// T§5), under the person's bar: open, its title and "n/m answered", then a
// row per question, ✓ with the person's words or · unanswered; folded, one
// line "▶ title · n/m answered · time". The ask's record gives the title,
// the questions and m; past it (7 days), the answers alone: "n answered".
// The entries stay as read: only their drawing is grouped.
func (m *Model) chatForm(ch *chatView, ask string, answers []chatEntry, sent map[string]bool, w int) []Line {
	type row struct {
		header, said string
		done, closed bool
	}
	said := map[string]string{}
	var rows []row
	for _, e := range answers {
		if _, ok := said[e.qid]; !ok {
			rows = append(rows, row{header: e.qid, said: e.said, done: true})
		}
		said[e.qid] = e.said
	}
	title, n, count := "answers", len(rows), ""
	if a, ok := findAsk(m.snap.asks, ask); ok {
		a = m.withLocalAnswers(a)
		title, rows, n = a.Title, nil, 0
		for _, q := range a.Questions {
			r := row{header: q.Header}
			r.said, r.done = said[q.ID]
			if !r.done && q.Answer != nil {
				r.said, r.done, r.closed = q.Answer.Value(), !q.Answer.Withdrawn, q.Answer.Withdrawn
			}
			if r.done {
				n++
			}
			rows = append(rows, r)
		}
		count = fmt.Sprintf("%d/%d answered", n, len(a.Questions))
	} else {
		count = fmt.Sprintf("%d answered", n)
	}
	var mark Line
	if slices.ContainsFunc(answers, func(e chatEntry) bool { return !sent[e.id] }) { // an answer busmon did not send: the name is a claim (§5)
		mark = Line{{Text: " ?", Role: RoleDim}}
	}
	lead := Line{{Text: GlyphChatBar, Role: RoleAccent}, {Text: " "}}
	if !m.chatFormOpen(ch, ask) {
		tail := Line{{Text: " · " + count, Role: RoleMuted}}
		if t := m.chatTime(answers[0].at); t != "" {
			tail = append(tail, Seg{Text: " · " + t, Role: RoleMuted})
		}
		tail = append(tail, mark...)
		room := w - lead.Width() - Width("▶ ") - tail.Width()
		l := append(lead, Seg{Text: "▶ " + Truncate(Preview(title), room), Role: RoleAccent, Bold: true})
		return []Line{FitLine(append(l, tail...), w)}
	}
	tail := append(Line{{Text: count, Role: RoleMuted}}, mark...)
	room := w - lead.Width() - Width("▼ ") - 2 - tail.Width()
	head := append(slices.Clone(lead), Seg{Text: "▼ " + Truncate(Preview(title), room), Role: RoleAccent, Bold: true})
	head = append(head, Seg{Text: strings.Repeat(" ", max(2, w-head.Width()-tail.Width()))})
	out := []Line{FitLine(append(head, tail...), w)}
	hw := 0
	for _, r := range rows {
		hw = max(hw, Width(Preview(r.header)))
	}
	for _, r := range rows {
		l := slices.Clone(lead)
		switch {
		case r.done:
			l = append(l, Seg{Text: "  ✓ ", Role: RoleOK}, Seg{Text: Fit(Preview(r.header), hw), Role: RoleMuted}, Seg{Text: "  "}, Seg{Text: Preview(r.said), Role: RoleText})
		case r.closed:
			l = append(l, Seg{Text: "  · ", Role: RoleDim}, Seg{Text: Fit(Preview(r.header), hw), Role: RoleMuted}, Seg{Text: "  closed", Role: RoleDim})
		default:
			l = append(l, Seg{Text: "  · ", Role: RoleDim}, Seg{Text: Preview(r.header), Role: RoleMuted})
		}
		out = append(out, FitLine(l, w))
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
		s.Block = block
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
