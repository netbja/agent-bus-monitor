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

// The card over the chat's input (busmon-chat-simple-design §4): what waits
// for the person, one thing at a time, oldest first, with its buttons. In
// master's chat the items of the For you line; in another agent's, its own open
// questions. Its keys are in chat_decision.go.

// cardAct is what a button of the card does.
type cardAct int

const (
	cardOption   cardAct = iota // answers with an option
	cardOwnWords                // the answer window
	cardOpen                    // its own page or dialog, which answers it
	cardReply                   // a reply to the report, in the input
	cardRead                    // the report is read
	cardTerminal                // the agent's terminal
	cardMerge                   // the merge's dialog: a guardrail change asks its word there
	cardYes                     // the person's yes to merge
	cardDetails                 // the PR's page in the browser, or the merge's page
	cardCopy                    // copies the link Details showed
	cardLater                   // the next thing; sends nothing
)

const (
	laterButton = "Later"
	// cardArm is how long the same card must have been drawn before a press
	// counts: a second Enter or click on the one before it is no answer to it.
	cardArm = 500 * time.Millisecond
	// cardAfter is how long after a press the rest of a held Enter is dropped: it
	// would send the draft in the input, which has the keyboard then.
	cardAfter = mergeAfter
)

// cardButton is one button of the card.
type cardButton struct {
	label string
	act   cardAct
	opt   int    // an option's place in its question
	desc  string // an option's, under it
	best  bool   // the recommended option
}

// chatCard is what the card shows.
type chatCard struct {
	item     inboxCard
	id       string       // the same card: the item, and its question, or its PR and what its yes takes
	q        chatQuestion // an ask's
	asked    bool         // q is one
	question string
	facts    []string
	pr       bus.MergeItem // a merge's row in the live queue
	word     string        // the PR that asks the word guardrail, "" none (chatView.cardWord)
	// The facts a short card keeps the last of: its short head, which is drawn or the
	// card is not (head is its text), and what makes its yes less sure.
	head    string
	keep    []int
	link    string // the PR's page Details opened, drawn whole or not at all (openurl.go)
	said    string // how that went, "" not known yet
	buttons []cardButton
	n, of   int // its place among what waits
}

// answers: an option of the card is an answer.
func (d chatCard) answers() bool { return len(d.buttons) > 0 && d.buttons[0].act == cardOption }

// first is the button selected as the card gets the keyboard: the recommended
// option, else the first one.
func (d chatCard) first() int {
	return max(0, slices.IndexFunc(d.buttons, func(b cardButton) bool { return b.best }))
}

// chatItems are what waits in ch's chat, oldest first. A question answered from
// here is out at once, before the poll says so; a report that asks nothing, which
// the For you line has too while it is unread, is a message alone (§8).
func (m *Model) chatItems(ch *chatView) []inboxCard {
	if ch == nil {
		return nil
	}
	if !m.chatInbox(ch) {
		var out []inboxCard
		for _, q := range m.chatAsks(ch.agent) {
			out = append(out, inboxCard{key: "ask:" + q.askID, kind: "ask", agent: ch.agent, askID: q.askID, at: q.at, open: true})
		}
		return out
	}
	return slices.DeleteFunc(m.inboxOpen(), func(c inboxCard) bool {
		if id, ok := chatReportOfKey(inboxCardKey + c.key); ok {
			ev, ok := m.chatReportEvent(ch, id)
			return ok && ev.Needs == ""
		}
		if c.askID == "" {
			return false
		}
		_, open := m.askQuestion(c.askID)
		return !open
	})
}

// chatCardOf is the card c's chat has now, folded or not; false: nothing waits.
func (m *Model) chatCardOf(c *composeState) (chatCard, bool) {
	ch := c.chat
	if c.kind != composeMessage || ch == nil || m.chatAgent(c) != ch.agent {
		return chatCard{}, false
	}
	items := m.chatItems(ch)
	if len(items) == 0 {
		return chatCard{}, false
	}
	i := max(0, slices.IndexFunc(items, func(x inboxCard) bool { return x.key == ch.focus }))
	d := m.cardFor(ch, items[i])
	d.n, d.of = i+1, len(items)
	return d, true
}

// cardFor is item it's card (§4.1). What is not known is left out.
func (m *Model) cardFor(ch *chatView, it inboxCard) chatCard {
	d := chatCard{item: it, id: it.key, question: it.say}
	later := cardButton{label: laterButton, act: cardLater}
	if id := cmp.Or(it.askID, it.row.askOf()); id != "" {
		if q, ok := m.askQuestion(id); ok {
			d.q, d.asked, d.id, d.question = q, true, it.key+"\x00"+q.key(), q.text
		}
	}
	only := func(act cardAct, label string) { d.buttons = []cardButton{{label: label, act: act}, later} }
	switch {
	case it.kind == "merge":
		m.cardMergeFor(ch, &d)
		d.buttons = append(d.buttons, later)
	case it.askID != "":
		a, _ := findAsk(m.snap.asks, it.askID)
		if typedProofQuestion(a, d.q.qid) || strings.HasPrefix(d.q.qid, cleanupQuestion) {
			only(cardOpen, "Open")
			break
		}
		if k, n := m.askPlace(d.q); n > 1 {
			d.facts = append(d.facts, fmt.Sprintf("question %d of %d", k, n))
		}
		if a.From != ch.agent {
			d.facts = append(d.facts, "asked by "+a.From)
		}
		if t := strings.TrimSpace(nowScrub(a.Task)); t != "" {
			d.facts = append(d.facts, "about "+t)
		}
		if len(d.q.options) == 0 {
			only(cardOwnWords, "Write my answer")
			break
		}
		for i, o := range d.q.options {
			d.buttons = append(d.buttons, cardButton{label: o.Label, act: cardOption, opt: i, desc: o.Description, best: o.Recommended && !slices.ContainsFunc(d.buttons, func(b cardButton) bool { return b.best })})
		}
		d.buttons = append(d.buttons, cardButton{label: "In my own words" + GlyphEllipsis, act: cardOwnWords}, later)
	case it.kind == "report":
		id, _ := chatReportOfKey(inboxCardKey + it.key)
		ev, ok := m.chatReportEvent(ch, id)
		if ok {
			text := reportFullText(ev)
			d.question = nowFirstLine(cmp.Or(bus.ReportHeadline(text), text))
		}
		if it.agent != "" && it.agent != ch.agent {
			d.facts = append(d.facts, "from "+it.agent)
		}
		if ok && ev.Needs == bus.NeedsRead {
			only(cardRead, "I have read it")
		} else {
			only(cardReply, "Reply")
		}
	case it.kind == "thread" || it.kind == "gate":
		d.question = cmp.Or(it.subject, it.say)
		only(cardOpen, "Open")
	case it.kind == "wait":
		d.question = it.agent + " is stopped in its terminal"
		only(cardTerminal, "Open its terminal")
	default:
		if d.asked { // a draft's, a promotion's: the question is the ask's, these words the broker's record's
			d.facts = append(d.facts, it.say)
		}
		only(cardOpen, "Open")
	}
	return d
}

// cardMergeFor fills d for a merge: the PR, who approved it, its head and what
// makes the yes less sure. The card itself asks (§4.3), but for a guardrail change, whose
// word the dialog takes; one that changed a guardrail does until it is no longer drawn.
func (m *Model) cardMergeFor(ch *chatView, d *chatCard) {
	d.buttons = []cardButton{{label: mergeButton + GlyphEllipsis, act: cardMerge}, {label: "Details", act: cardDetails}}
	pr, ok := m.mergeItemOf(strings.TrimPrefix(d.item.key, "merge:"))
	if !ok {
		return
	}
	d.pr = pr
	name := fmt.Sprintf("%s\x00%d", d.item.key, pr.Number)
	guardrail := pr.GuardrailChange() || ch.cardWord == name
	yes := !guardrail && pr.Mergeable
	d.id = fmt.Sprintf("%s\x00%t", name, yes)
	if guardrail {
		d.word = name
	}
	if yes {
		d.buttons[0] = cardButton{label: mergeButton, act: cardYes}
	}
	if l := m.ui.cardLink; l.card == d.id {
		d.link, d.said = l.url, l.said
		d.buttons[1] = cardButton{label: "Copy the link", act: cardCopy}
	}
	what := pr.Branch
	if pr.Number > 0 {
		what = fmt.Sprintf("PR #%d", pr.Number)
	}
	d.question = "Merge " + what
	if base := m.snap.mergeQ.Base; base != "" {
		d.question += " into " + base
	}
	d.question += "?"
	who := pr.Approvers
	if len(who) == 0 {
		for _, a := range pr.Approvals {
			if !slices.Contains(who, a.Reviewer) {
				who = append(who, a.Reviewer)
			}
		}
	}
	d.head = shortHead(pr.Head)
	line := "at " + d.head
	if len(who) > 0 {
		line = "approved by " + strings.Join(who, ", ") + " " + GlyphNone + " " + line
	}
	if pr.Title != "" {
		d.facts = append(d.facts, pr.Title)
	}
	d.facts = append(d.facts, line)
	d.keep = []int{len(d.facts) - 1, len(d.facts)}
	var but []string
	if guardrail {
		but = append(but, "changes a guardrail")
	}
	but = append(but, pr.Reasons...)
	if pr.SameModel && !slices.ContainsFunc(but, func(s string) bool { return strings.Contains(s, "same-model") }) {
		but = append(but, "same-model review")
	}
	if len(but) > 0 {
		d.facts = append(d.facts, strings.Join(but, " "+GlyphNone+" "))
	}
}

// askPlace is q's place in its ask: k (1-based) of n questions.
func (m *Model) askPlace(q chatQuestion) (k, n int) {
	a, ok := findAsk(m.snap.asks, q.askID)
	if !ok {
		return 1, 1
	}
	return slices.IndexFunc(a.Questions, func(x bus.AskQuestionState) bool { return x.ID == q.qid }) + 1, len(a.Questions)
}

// cardSpot is a button's cells on a row of the card, and its place in buttons.
type cardSpot struct{ x, w, button int }

// cardRow is a row of the card: what it draws and the buttons in it.
type cardRow struct {
	line  Line
	spots []cardSpot
	link  bool // a row of the PR's link
	must  bool // its question's, and a merge's short head: on the screen or no press counts (§4.3)
}

// cardRowsOf draws d in w cells and at most room rows; sel is the button
// selected, -1 for none. nil: no room for its question, a fact and a button
// (§4.6). Options that do not all fit scroll around the selected one; Later keeps
// the last row.
func cardRowsOf(d chatCard, w, room, sel int) []cardRow {
	const edge = 2 // the card's bar and a space
	iw := w - edge
	if iw < 8 {
		return nil
	}
	bar := Seg{Text: GlyphCardBar, Role: RoleAttention}
	row := func(l Line, spots ...cardSpot) cardRow {
		for i := range spots {
			spots[i].x += edge
		}
		return cardRow{line: FitLine(append(Line{bar, {Text: " "}}, l...), w), spots: spots}
	}
	pos := ""
	if d.of > 1 {
		pos = fmt.Sprintf("%d of %d", d.n, d.of)
	}
	var head, facts, mid []cardRow
	for i, l := range wrapPlain(Preview(d.question), max(1, iw-Width(pos)-min(2, Width(pos))), RoleText, true) {
		if i == 0 && pos != "" {
			l = rowRight(l, Line{{Text: pos, Role: RoleMuted}}, iw)
		}
		head = append(head, row(l))
		head[i].must = true
	}
	var rank []int // of facts: the lowest goes first where there is no room
	shown := d.head == ""
	for i, f := range d.facts {
		ls := wrapPlain(Preview(f), iw, RoleMuted, false)
		at := -1
		if len(d.keep) > 0 && i == d.keep[0] { // its last words: a reviewer may be named as a head is
			at = len(ls) - 1
			shown = at >= 0 && strings.HasSuffix(ls[at].text(), d.head)
		}
		for j, l := range ls {
			facts, rank = append(facts, row(l)), append(rank, 0)
			k := len(facts) - 1
			if facts[k].must = j == at; j == at {
				rank[k] = 2
			} else if slices.Contains(d.keep, i) {
				rank[k] = 1
			}
		}
	}
	if !shown {
		return nil
	}
	button := func(i int, text string, role Role) Line {
		if i != sel {
			return Line{{Text: "  "}, {Text: text, Role: role}}
		}
		return Line{{Text: GlyphPrompt + " ", Role: RoleAccent, Bold: true}, {Text: text, Role: RoleAccent, Pill: true}}
	}
	from, to := 0, 0 // the selected button's rows in mid
	var last []cardRow
	if d.answers() {
		for i, b := range d.buttons {
			if b.act == cardLater {
				last = []cardRow{row(button(i, buttonText(b.label), RoleText), cardSpot{2, Width(buttonText(b.label)), i})}
				continue
			}
			if i == sel {
				from = len(mid)
			}
			if b.act != cardOption {
				mid = append(mid, row(button(i, buttonText(b.label), RoleText), cardSpot{2, Width(buttonText(b.label)), i}))
			} else {
				num := fmt.Sprintf("%d. ", i+1)
				label := Truncate(Preview(b.label), max(1, iw-2-Width(num)))
				l := button(i, label, RoleText)
				l = append(Line{l[0], {Text: num, Role: RoleMuted}}, append(l[1:], Seg{Text: " "})...)
				if b.best {
					l = append(l, Seg{Text: " recommended", Role: RoleMuted})
				}
				mid = append(mid, row(l, cardSpot{0, iw, i}))
				if b.desc != "" {
					for _, x := range wrapIndented(Preview(b.desc), iw, "     ") {
						mid = append(mid, row(x, cardSpot{0, iw, i}))
					}
				}
			}
			if i == sel {
				to = len(mid) - 1
			}
		}
	} else { // on one row, the next one when they do not fit
		var l Line
		var spots []cardSpot
		for i, b := range d.buttons {
			text := Truncate(buttonText(b.label), iw-3)
			if len(l) > 0 && l.Width()+2+Width(text)+1 > iw {
				mid, l, spots = append(mid, row(l, spots...)), nil, nil
			}
			spots = append(spots, cardSpot{l.Width() + 2, Width(text), i})
			l = append(append(l, button(i, text, RoleText)...), Seg{Text: " "})
			if i == sel {
				from, to = len(mid), len(mid)
			}
		}
		mid = append(mid, row(l, spots...))
	}
	fact := min(1, len(facts))
	if room < len(head)+fact+1+len(last) {
		return nil
	}
	h := min(len(mid), room-len(head)-fact-len(last)) // the buttons before the facts after the first
	n := room - len(head) - h - len(last)
	var link []cardRow // whole, and never in place of what makes the yes less sure
	if ls := cardLinkRows(d, iw); len(ls)+len(facts)-countOf(rank, 0) <= n {
		for _, l := range ls {
			link = append(link, row(l))
			link[len(link)-1].link = true
		}
		n -= len(link)
	}
	for len(facts) > n {
		out := len(facts) - 1 // the last one of those that may go first
		for i := out; i >= 0; i-- {
			if rank[i] < rank[out] {
				out = i
			}
		}
		facts, rank = slices.Delete(facts, out, out+1), slices.Delete(rank, out, out+1)
	}
	top := 0
	if to >= h {
		top = min(from, to-h+1)
	}
	if below := len(mid) - top - h; (top > 0 || below > 0) && len(last) > 0 { // how much is out of sight
		more := Line{}
		if top > 0 {
			more = append(more, Seg{Text: fmt.Sprintf("%s %d ", GlyphUp, top), Role: RoleMuted})
		}
		if below > 0 {
			more = append(more, Seg{Text: fmt.Sprintf("%s %d ", GlyphDownArrow, below), Role: RoleMuted})
		}
		last[0].line = rowRight(last[0].line, more, w)
	}
	return slices.Concat(head, facts, link, mid[top:top+h], last)
}

// chatCardRows is c's card as drawn in w cells and at most room rows; nil when
// nothing waits, it is folded, or it has no room.
func (m *Model) chatCardRows(c *composeState, w, room int) []cardRow {
	if c.chat == nil || c.chat.cardShut {
		return nil
	}
	d, ok := m.chatCardOf(c)
	if !ok {
		return nil
	}
	return cardRowsOf(d, w, room, m.cardSel(c))
}

// cardSel is the card's selected button, -1 while the keyboard is elsewhere.
func (m *Model) cardSel(c *composeState) int {
	if c.focus != chatDecision || m.ui.compose != c {
		return -1
	}
	return c.chat.pick
}

// chatCardRect is where the card is drawn, right above the input's box; false
// when it is not.
func (m *Model) chatCardRect(c *composeState) (Rect, bool) {
	f, _, ruleY, _ := m.chatZones(c)
	h := m.chatCardH(c)
	if ruleY < 0 || h == 0 {
		return Rect{}, false
	}
	return Rect{f.X + 2, ruleY - h + 1, max(1, f.W-4), h}, true
}

// chatFoldedLine is the card folded, or with no room: how many things wait, and
// while the chat has the keyboard the key that shows them.
func (m *Model) chatFoldedLine(c *composeState, w int) Line {
	n := len(m.chatItems(c.chat))
	words := fmt.Sprintf("%d things wait for you", n)
	if n == 1 {
		words = "1 thing waits for you"
	}
	l := Line{{Text: words, Role: RoleAttention, Bold: true}}
	if m.ui.compose == c {
		word := "show"
		if !c.chat.cardShut {
			word = "open"
		}
		l = append(l, Seg{Text: "   " + GlyphDownArrow, Role: RoleAccent, Bold: true}, Seg{Text: " " + word, Role: RoleMuted})
	}
	return FitLine(l, w)
}

// cardDrawn: the screen drawn now shows the card's question, a merge's short head
// and its button i, whole: read from the cells, so a clipped card, a small terminal and anything
// over it all count.
func (m *Model) cardDrawn(c *composeState, i int) bool {
	r, ok := m.chatCardRect(c)
	if !ok || m.layout.Tier == TierTooSmall {
		return false
	}
	g, rows := m.grid(), m.chatCardRows(c, r.W, r.H)
	same := func(y int) bool {
		var sb strings.Builder
		for _, s := range rows[y].line {
			sb.WriteString(s.Text)
		}
		return strings.TrimRight(g.textIn(Rect{r.X, r.Y + y, r.W, 1}), " ") == strings.TrimRight(sb.String(), " ")
	}
	there := false
	for y, row := range rows {
		button := slices.ContainsFunc(row.spots, func(s cardSpot) bool { return s.button == i })
		if (button || row.must) && !same(y) {
			return false
		}
		there = there || button
	}
	return there
}

// chatCardSync follows the card: since when the same one has been on screen
// with nothing over it, and the keyboard, which goes back to the input when the card it
// was on leaves or becomes another one (§4.3).
func (m *Model) chatCardSync(c *composeState) {
	ch := c.chat
	if ch == nil {
		return
	}
	d, ok := m.chatCardOf(c)
	_, drawn := m.chatCardRect(c)
	if ch.cardWord = ""; ok && drawn {
		ch.cardWord = d.word
	}
	if !ok || !drawn || m.overChat() || m.inWindow() {
		ch.cardID = ""
	} else if d.id != ch.cardID {
		ch.cardID, ch.cardAt = d.id, inputClock()
	}
	if c.focus != chatDecision || ok && d.id == ch.held {
		return
	}
	held := ch.held
	m.chatCardLeave(c)
	word := "what you were on no longer waits"
	head, merge := strings.CutPrefix(ch.was, "merge:")
	switch {
	case ok && d.item.key == ch.was && d.word != "" && strings.HasPrefix(held, d.word+"\x00"):
		word = "this PR changes a guardrail path now"
	case ok && d.item.key == ch.was:
		word = "what you were on changed"
	case merge:
		word = m.cardMergeGone(head)
	}
	m.ui.flash, m.ui.flashErr = word+": nothing was sent", false
}

// cardMergeGone is why the merge at head no longer waits.
func (m *Model) cardMergeGone(head string) string {
	it, ok := m.mergeItemOf(head)
	if !ok {
		return "this PR changed: it left the queue, or its head moved"
	}
	return "this PR changed: " + cmp.Or(m.yesRefusal(it), Preview(firstReason(it)), "it no longer waits for you")
}

// mergeQueueOld is why the merge queue read last is not current, "" when it is: the
// same test agentbus merge approved does (§4.3, 5).
func (m *Model) mergeQueueOld() string {
	q := m.snap.mergeQ
	if m.snap.mergeQErr == "" && q.Fresh(m.now) {
		return ""
	}
	why := cmp.Or(m.snap.mergeQErr, q.Reason)
	if why != "" {
		why = " (" + Preview(why) + ")"
	}
	return "the merge queue was last read " + humanAge(max(0, m.now.Sub(time.UnixMilli(q.ItemsAt)))) + " ago" + why + ": nothing was sent"
}

// chatCardLeave gives the input the keyboard back; the card stays as it is.
func (m *Model) chatCardLeave(c *composeState) {
	ch := c.chat
	c.focus, ch.sel, ch.held, ch.pick, ch.wait, ch.dirty = chatCompose, "", "", 0, 0, true
}

// chatCardHold gives the card the keyboard, its first button selected, the card
// unfolded; false when nothing waits or it has no room.
func (m *Model) chatCardHold(c *composeState) bool {
	ch := c.chat
	d, ok := m.chatCardOf(c)
	if !ok {
		return false
	}
	was := c.focus
	c.leaveField()
	ch.cardShut, ch.sel, ch.dirty = false, "", true
	c.focus, ch.held, ch.was, ch.pick, ch.wait = chatDecision, d.id, d.item.key, d.first(), 0
	if _, drawn := m.chatCardRect(c); !drawn {
		m.chatCardLeave(c)
		c.focus = was
		return false
	}
	m.chatLayout(c)
	m.cardScroll(c, d)
	return true
}

// cardScroll brings a report's own message in view: the card has its first line
// alone.
func (m *Model) cardScroll(c *composeState, d chatCard) {
	if id, ok := chatReportOfKey(inboxCardKey + d.item.key); ok {
		m.chatShowWhole(c, reportRowKey(c.chat, id))
	}
}

// chatCardGo is ↓ on the empty input, Ctrl+R and Ctrl+T: the card gets the
// keyboard; with no room for it, its page opens. false: nothing waits.
func (m *Model) chatCardGo(c *composeState) (tea.Cmd, bool) {
	d, ok := m.chatCardOf(c)
	switch {
	case !ok:
		return nil, false
	case m.inWindow():
		m.ui.flash, m.ui.flashErr = "a window is open over the page: answer there, or close it first", false
		return nil, true
	case m.chatCardHold(c):
		return nil, true
	}
	return m.cardPage(d), true
}

// cardPage opens d's own page or dialog, which answers it, over the chat.
func (m *Model) cardPage(d chatCard) tea.Cmd {
	if d.item.askID != "" && (d.item.row.Key == "" || !strings.HasPrefix(d.q.qid, cleanupQuestion)) {
		return m.chatDecisionTyped(d.q)
	}
	m.chatSuspend(awayPage)
	return m.nowPage(d.item.row)
}

// cardReady says why a press of the card's button i does not count now, "" when
// it does: nothing over the card, the same card for cardArm, and both its
// question and the button on the screen drawn now.
func (m *Model) cardReady(c *composeState, i int) string {
	ch := c.chat
	d, ok := m.chatCardOf(c)
	switch {
	case !ok || m.overChat() || !m.cardDrawn(c, i):
		return "the card is not on the screen: nothing was done"
	case m.inWindow():
		return "a window is open over the page: answer there, or close it first"
	case ch.cardID != d.id || inputClock().Sub(ch.cardAt) < cardArm:
		return "this card just came: press again"
	}
	return ""
}

// cardPress does what button i of the card says, once cardReady. The chat gets the
// keyboard only then: with it its keys take more rows, and the card moves.
func (m *Model) cardPress(c *composeState, i int) tea.Cmd {
	d, ok := m.chatCardOf(c)
	if why := m.cardReady(c, i); why != "" || !ok || i < 0 || i >= len(d.buttons) {
		m.ui.flash, m.ui.flashErr = why, false
		return nil
	}
	m.focusChat()
	ch := c.chat
	switch d.buttons[i].act {
	case cardDetails:
		return m.cardOpenLink(c, d, i)
	case cardCopy:
		m.cardStay(c, i)
		return m.copy(CopyText(d.link), "the link")
	}
	m.ui.cardDone = inputClock()
	switch b := d.buttons[i]; b.act {
	case cardOption:
		return m.cardAnswer(c, d, b.opt)
	case cardOwnWords:
		return m.chatDecisionOther(c, d.q)
	case cardOpen:
		m.chatCardLeave(c)
		return m.cardPage(d)
	case cardReply:
		m.chatCardLeave(c)
		m.cardReplyTo(c, d)
	case cardRead:
		m.chatCardLeave(c)
		if id, ok := chatReportOfKey(inboxCardKey + d.item.key); ok {
			m.markLineRead(id)
			m.refresh()
		}
	case cardTerminal:
		m.chatCardLeave(c)
		return m.attachCmd(d.item.agent)
	case cardYes:
		m.chatCardLeave(c)
		m.ui.mergeDone = m.ui.cardDone
		var cmd tea.Cmd
		if why := m.mergeQueueOld(); why != "" {
			m.ui.flash, m.ui.flashErr = why, true
		} else {
			cmd = m.sendMergeYes(d.pr)
		}
		m.layoutCompose()
		return cmd
	case cardMerge:
		m.chatCardLeave(c)
		return m.openMergeYes(strings.TrimPrefix(d.item.key, "merge:"))
	case cardLater:
		m.chatCardLeave(c)
		items := m.chatItems(ch)
		if len(items) < 2 {
			ch.cardShut = true
			break
		}
		ch.focus = items[d.n%len(items)].key
		m.chatLayout(c)
		if next, ok := m.chatCardOf(c); ok {
			m.cardScroll(c, next)
		}
	}
	m.layoutCompose()
	return nil
}

// cardReplyTo puts the reply to report d in the input, as R on its message does:
// the one of another agent in that agent's chat, where it is read. A draft is kept.
func (m *Model) cardReplyTo(c *composeState, d chatCard) {
	id, _ := chatReportOfKey(inboxCardKey + d.item.key)
	ev, ok := m.chatReportEvent(c.chat, id)
	if ok && d.item.agent != c.chat.agent && m.chatWith(d.item.agent) {
		m.saveMessageCompose()
		m.openMessageCompose("", d.item.agent)
		if c = m.ui.compose; c == nil {
			return
		}
	}
	switch {
	case strings.TrimSpace(c.area.value()) != "":
		m.ui.flash, m.ui.flashErr = "your draft is kept: the reply was not put in", false
	case ok:
		c.area.set(replyPrefill(m.replySource(ev)))
	}
}

// cardAnswer answers d's question with its option opt through answerCmd, the one
// funnel, as the ask page does. The composer's text is never read.
func (m *Model) cardAnswer(c *composeState, d chatCard, opt int) tea.Cmd {
	a, q, ok := m.decisionAskQuestion(d.q)
	if !ok || opt < 0 || opt >= len(q.Options) {
		return nil
	}
	choice := q.Options[opt].Label
	key := a.ID + "|" + q.ID
	if m.rd.sending[key] || m.cfg.w == nil {
		return nil
	}
	if m.pauseGate("answer|"+key+"|"+choice, pauseRetry{kind: retryDecision, ask: d.id, opt: opt}) {
		return nil
	}
	m.rd.sending[key] = true
	m.chatCardLeave(c)
	m.layoutCompose()
	return m.answerCmd(a, q, choice, "")
}

// cardRetry is cardAnswer once more, past the pause the person was asked about: only
// for the card it was pressed on.
func (m *Model) cardRetry(id string, opt int) tea.Cmd {
	c := m.chatState()
	if c == nil {
		return nil
	}
	if d, ok := m.chatCardOf(c); ok && d.id == id && d.answers() {
		return m.cardAnswer(c, d, opt)
	}
	m.ui.flash, m.ui.flashErr = "what you were on changed: nothing was sent", false
	return nil
}

// cardButtonAt is the card's button at (x, y); on: the card is there, at a button
// or not (-1).
func (m *Model) cardButtonAt(c *composeState, x, y int) (i int, on bool) {
	r, ok := m.chatCardRect(c)
	if !ok || !r.contains(x, y) {
		return -1, false
	}
	for _, s := range m.chatCardRows(c, r.W, r.H)[y-r.Y].spots {
		if x >= r.X+s.x && x < r.X+s.x+s.w {
			return s.button, true
		}
	}
	return -1, true
}

// chatCardClick is a click at (x, y); false: not on the card. A button's is its
// press; anywhere else on the card, or on its folded line, it gets the keyboard.
func (m *Model) chatCardClick(c *composeState, x, y int) (tea.Cmd, bool) {
	if c.chat == nil {
		return nil, false
	}
	if r, ok := m.chatBandRow(c); ok && r.contains(x, y) {
		return m.chatCardGo(c)
	}
	i, on := m.cardButtonAt(c, x, y)
	switch {
	case !on:
		return nil, false
	case i < 0:
		return m.chatCardGo(c)
	}
	c.chat.wait = 0
	return m.cardPress(c, i), true
}

// chatCardBeside is a click at (x, y) on the card beside the page while the page
// has the keyboard, which it keeps, but for a reply, written in the input; false: not on the card. Its folded
// line unfolds it.
func (m *Model) chatCardBeside(c *composeState, x, y int) (tea.Cmd, bool) {
	if r, ok := m.chatBandRow(c); ok && r.contains(x, y) {
		d, _ := m.chatCardOf(c)
		c.chat.cardShut = false
		m.layoutCompose()
		if _, drawn := m.chatCardRect(c); !drawn {
			return m.cardPage(d), true
		}
		return nil, true
	}
	i, on := m.cardButtonAt(c, x, y)
	if !on || i < 0 {
		return nil, on
	}
	d, _ := m.chatCardOf(c)
	cmd := m.cardPress(c, i)
	if m.ui.compose == c && d.buttons[i].act != cardReply {
		m.chatBlur()
	}
	return cmd, true
}

// cardTick is an input's mark on the card: sent back deferDelay after it, it ends an
// Enter's short wait. A key that was already waiting comes before it, however slow the
// machine or a drawing is; the time between two keys does not say that.
type cardTick struct{ seq int }

// cardMark sends the last input's mark, once for each, when the card has the keyboard.
func (m *Model) cardMark() tea.Cmd {
	c := m.ui.compose
	if c == nil || c.chat == nil || c.focus != chatDecision || !c.chat.behind {
		return nil
	}
	m.ui.deferSeq++
	seq := m.ui.deferSeq
	c.chat.behind, c.chat.mark = false, seq
	return tea.Tick(deferDelay, func(time.Time) tea.Msg { return cardTick{seq} })
}

// cardInput is an input (a key, a paste) while the chat is open, before it acts: an Enter that
// waited on the card was not alone, so it is no press. pasted: this one came
// within deferDelay of the one before, or was already waiting behind it on the card.
func (m *Model) cardInput() (pasted bool) {
	c := m.ui.compose
	if c == nil || c.chat == nil {
		return false
	}
	ch, at := c.chat, inputClock()
	pasted = at.Sub(ch.keyAt) < deferDelay || c.focus == chatDecision && (ch.behind || ch.mark != 0)
	if ch.wait != 0 {
		ch.wait, pasted = 0, true
	}
	ch.keyAt, ch.undrawn, ch.behind, ch.mark = at, true, true, 0
	return pasted
}

// cardDrew is the end of a drawing (View), as mergeDrew: a key that waited behind
// the last one is read right after it, so the time between the two counts from here.
func (m Model) cardDrew() {
	if c := m.ui.compose; c != nil && c.chat != nil && c.chat.undrawn {
		c.chat.keyAt, c.chat.undrawn = inputClock(), false
	}
}

// cardEnter is Enter on the card: it counts when it is one press, not a paste nor
// the repeat of a held key. It acts deferDelay later, if nothing came after it.
func (m *Model) cardEnter(c *composeState) tea.Cmd {
	ch := c.chat
	switch {
	case m.ui.keyRepeat:
		return nil
	case m.ui.keyPasted:
		m.ui.flash, m.ui.flashErr = "keys came as a paste: press enter alone", false
		return nil
	}
	if why := m.cardReady(c, ch.pick); why != "" {
		m.ui.flash, m.ui.flashErr = why, false
		return nil
	}
	ch.behind = true // a click on the footer's hint is no key: it has no mark yet
	mark := m.cardMark()
	ch.wait = ch.mark
	return mark
}

// gotCardTick: nothing came after the input; an Enter was a press, and what it needs is
// checked again.
func (m *Model) gotCardTick(seq int) tea.Cmd {
	c := m.ui.compose
	if c == nil || c.chat == nil || c.chat.mark != seq {
		return nil
	}
	c.chat.mark = 0
	if c.chat.wait != seq || c.focus != chatDecision {
		return nil
	}
	c.chat.wait = 0
	if d, ok := m.chatCardOf(c); !ok || d.id != c.chat.held {
		return nil
	}
	return m.cardPress(c, c.chat.pick)
}

// afterCard says whether k is dropped: the rest of a held Enter, or a second one
// by habit, after a press on the card. Any other key acts, and ends it.
func (m *Model) afterCard(k Key) bool {
	if m.ui.cardDone.IsZero() {
		return false
	}
	at := inputClock()
	if k.Code != keyEnter || at.Sub(m.ui.cardDone) > cardAfter {
		m.ui.cardDone = time.Time{}
		return false
	}
	m.ui.cardDone = at
	return true
}
