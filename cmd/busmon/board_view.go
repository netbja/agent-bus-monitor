package main

import (
	"cmp"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/netbja/agent-bus-monitor/internal/finedraw"
	"github.com/netbja/agent-bus-monitor/internal/textfmt"
)

// The Board on screen (busmon-kanban §4): boardOf's columns side by side,
// one card per task, as many 26-cell columns as the panel holds (the
// person's Q3, "as many as fit"), the strip beside the tabs naming the
// others; the selected card's detail at their right (board-redesign §3.2). The panel's list
// holds the selected column's entries, one per card or group (the Queue
// drawer's rows while it has the focus, board_queue.go):
// the keys and the readers of its selection act on them.

const (
	boardColMin  = 26 // a column's least width (board-v3-plan §3.1; 36 before)
	boardGap     = 1
	boardColHead = 3 // the rows over a column's cards: its header, its rule and the spacer over its first card, none of them scrolled
)

// boardShownCols is how many columns w cells show: 26 each and a gap of
// one, k columns needing 27k-1 cells; at least one, at most total.
func boardShownCols(w, total int) int {
	return clamp((w+boardGap)/(boardColMin+boardGap), 1, max(total, 1))
}

// boardWindow is the first shown column: it keeps sel in view and moves
// only as far as it must.
func boardWindow(sel, first, k, total int) int {
	last := max(0, total-k)
	first = clamp(first, 0, last)
	if sel < first {
		first = sel
	}
	if sel >= first+k {
		first = sel - k + 1
	}
	return clamp(first, 0, last)
}

// boardFit is the columns shown in w cells: the most that fit (at least one)
// in a window holding column sel, and of those windows the nearest to first,
// so a build with nothing changed shows the same ones. narrow holds the empty
// columns' widths, 0 for a full one, which needs boardColMin.
func boardFit(sel, first int, narrow []int, w int) (from, k int) {
	for k = len(narrow); k > 1; k-- {
		near, best := boardWindow(sel, first, k, len(narrow)), -1
		for f := max(0, sel-k+1); f <= min(sel, len(narrow)-k); f++ {
			need := (k - 1) * boardGap
			for _, n := range narrow[f : f+k] {
				need += cmp.Or(n, boardColMin)
			}
			if need <= w && (best < 0 || max(f-near, near-f) < max(best-near, near-best)) {
				best = f
			}
		}
		if best >= 0 {
			return best, k
		}
	}
	return boardWindow(sel, first, 1, len(narrow)), 1
}

// wrapWords is s on at most n lines of w cells, cut on a word with an
// ellipsis when it does not fit; a word wider than a line is cut on a cell.
func wrapWords(s string, w, n int) []string {
	if w <= 0 || n <= 0 {
		return nil
	}
	var lines []string
	cur := ""
	for _, word := range strings.Fields(s) {
		if Width(word) > w {
			word = Truncate(word, w)
		}
		switch {
		case cur == "":
			cur = word
		case Width(cur)+1+Width(word) <= w:
			cur += " " + word
		default:
			lines = append(lines, cur)
			cur = word
		}
	}
	if cur != "" {
		lines = append(lines, cur)
	}
	if len(lines) <= n {
		return lines
	}
	lines = lines[:n]
	last := lines[n-1]
	for Width(last)+1 > w {
		i := strings.LastIndex(last, " ")
		if i <= 0 {
			last = Truncate(last, w-1)
			break
		}
		last = last[:i]
	}
	lines[n-1] = strings.TrimSuffix(last, GlyphEllipsis) + GlyphEllipsis
	return lines
}

// boardEmpty is an empty column's one line (board-plan-chat-r3 §1.1).
const boardEmpty = "empty"

// boardNarrowW is an empty column's width: its header, "Blocked 0", or
// "empty", after the frame's cell and the bar's, and a cell before the gap.
func boardNarrowW(c boardCol, n int) int {
	return 3 + max(Width(c.String())+1+len(strconv.Itoa(n)), Width(boardEmpty))
}

// boardColWidthsFor shares w among columns, a gap of one between them:
// a column whose narrow width is set (an empty one) takes it, the others
// share the rest, the first ones taking the cells left over. With every
// column narrow, each keeps its width.
func boardColWidthsFor(w int, narrow []int) []int {
	out := make([]int, len(narrow))
	room, full := max(0, w-(len(narrow)-1)*boardGap), 0
	for i, n := range narrow {
		if n > 0 {
			out[i] = n
			room -= n
		} else {
			full++
		}
	}
	room, j := max(0, room), 0
	for i, n := range narrow {
		if n > 0 {
			continue
		}
		out[i] = room / full
		if j < room%full {
			out[i]++
		}
		j++
	}
	return out
}

// boardColRole is a column's colour: Blocked red, the others dim (§4.1).
func boardColRole(c boardCol) Role {
	if c == boardBlocked {
		return RoleError
	}
	return RoleDim
}

// boardStrip is §4.2's strip: every column and its count, the shown ones
// between ‹ and ›; nil when every column is shown.
func boardStrip(cols []boardCol, counts map[boardCol]int, first, k int) Line {
	if k >= len(cols) {
		return nil
	}
	var l Line
	sep := func(s string) { l = append(l, Seg{Text: s, Role: RoleDim}) }
	for i, c := range cols {
		switch {
		case i == first && i > 0:
			sep(" " + GlyphNone + " " + GlyphChoiceL + " ")
		case i == first:
			sep(GlyphChoiceL + " ")
		case i == first+k:
			sep(" " + GlyphChoiceR + " ")
		case i > 0:
			sep(" " + GlyphNone + " ")
		}
		l = append(l, Seg{Text: c.String() + " " + strconv.Itoa(counts[c]), Role: boardColRole(c)})
	}
	if first+k == len(cols) {
		sep(" " + GlyphChoiceR)
	}
	return l
}

// boardLine is one drawn line of a column: its entry's key, and whether the
// entry's selection covers it.
type boardLine struct {
	line Line
	key  string
	bar  bool
	// card: a card's line (board-plan-chat-r3 §1.1), 1 its title, 2 its
	// second, cardOneLine a group's one line, cardSpacer the blank row under
	// either; 0 another line (the column's note, "empty"). A card's line is
	// drawn after a ▌ in barRole; the selected card's frame takes the bar's
	// place and its colour, its borders on the spacers.
	card    int
	barRole Role
	mark    markSpan // its ◆ mark's cells in line, on a card's second line
}

// markSpan is where a card's ◆ mark is drawn on its second line: w cells
// from x, w 0 with none.
type markSpan struct{ x, w int }

// cardKey is the card a click on the row selects: "" on a spacer, which two
// cards share.
func (r boardLine) cardKey() string {
	if r.card == cardSpacer {
		return ""
	}
	return r.key
}

// boardColView is one shown column, laid out by the fill for View and the
// click: its place, its header and its rows from its scroll top.
type boardColView struct {
	col  boardCol
	x, w int
	rows []boardLine
	top  int
	// vis: the rows drawn from top; more: the "↓ n more" line under them,
	// nil when the column is not clipped (board-plan-chat-r3 §1.1).
	vis  int
	more Line
}

// boardView is what the fill lays out for the Board: the shown columns and
// the detail pane at their right (board-redesign §3.2), or over them at the
// narrow tier.
type boardView struct {
	cols    []boardColView
	counts  map[boardCol]int
	active  boardCol
	pane    []Line
	queue   []queueLine // the Queue drawer's lines under the columns (board-v3-plan §4), nil none
	queueW  int         // their width, the columns'
	paneX   int         // the pane's first cell inside the panel
	paneW   int         // its width, 0 none
	top     []Line      // the rows over the columns: master's sentence, the diagnosis, the For you line and its blanks (foryou_line.go)
	youY    int         // the For you line's row in top
	you     []youSpan   // its entries' cells
	sel     Line        // the selected card in full, where no inspector is drawn
	selY    int         // its row in the panel, 0 none
	boardH  int         // the rows the columns have, headers included
	focused bool
}

// y0 is the columns' first row inside the panel: under the For you line.
func (v boardView) y0() int { return len(v.top) }

// boardColsOf are the Board's columns in drawing order (dev-review §A.1 rule
// 5): Done last, with d.
func boardColsOf(done bool) []boardCol {
	cols := []boardCol{boardInProgress, boardReview, boardMerge, boardBlocked}
	if done {
		cols = append(cols, boardDone)
	}
	return cols
}

// cardMarked: a card's state is one of its marks' words (stale, body
// lost, unclosed, or review with a count after it): the mark says it, the
// state line does not repeat it.
func cardMarked(c boardCard) bool {
	for _, mk := range c.Marks {
		if c.Row.State == mk.Word || strings.HasPrefix(c.Row.State, mk.Word+" ") {
			return true
		}
	}
	return false
}

// cardText is a card's detail lines before they are cut: its state and
// detail (✗ first in Blocked), then each mark, "⚠ note". Agent-written
// words are scrubbed of ids and drawn through Preview.
func cardText(c boardCard) []string {
	var out []string
	if s := cardStage(c); s != "" {
		out = append(out, s)
	}
	if !cardMarked(c) && c.Row.State != "" {
		t := Preview(c.Row.State)
		word, _, _ := strings.Cut(c.Row.State, " ")
		d := nowDetail(c.Row.State, c.Row.Phrase)
		if c.Row.Subject != "" { // a card never draws its subject, the inspector does (dev-review §A.1 rule 3)
			d = strings.TrimPrefix(d, c.Row.Subject+": ")
		}
		switch {
		case d == word || d == c.Row.State: // "working", which the state says (dev-review §A.1 rule 4)
		case strings.HasPrefix(d, word+" "): // "accepted 20m ago" says the state itself
			t = Preview(nowScrub(d))
		case d != "":
			t += " " + GlyphNone + " " + Preview(nowScrub(d))
		}
		if c.Col == boardBlocked {
			t = GlyphCross + " " + t
		}
		out = append(out, t)
	}
	for _, mk := range c.Marks {
		out = append(out, GlyphWarn+" "+Preview(nowScrub(mk.Note)))
	}
	return out
}

// moved: its entry keeps the card out of its stage's column, Blocked or Done.
func (c boardCard) moved() bool {
	return c.waits() && (c.Stage == placeBlocked || c.Stage == placeDone)
}

// stageWord names a workflow stage on a Review card's sub-line.
var stageWord = map[boardPlace]string{placeBlocked: "blocked", placeMerge: "merge", placeReview: "review",
	placeInProgress: "in progress", placeQueued: "queued", placeDone: "done"}

// cardStage is a Review or Merge card's sub-line: the step it is at, and who or
// what it waits on there ("review · reviewer-codex", "merge · ready", "merge ·
// rebase pending"); "blocked" or "done" on a card its entry keeps out of that
// column (board-plan-chat-r3 §7.6); "" in another column (board-redesign §3.1,
// board-plan-refinements §2).
func cardStage(c boardCard) string {
	w := stageWord[c.Stage]
	if !(c.Col == boardReview || c.Col == boardMerge || c.moved()) || w == "" {
		return ""
	}
	if first, _, _ := strings.Cut(c.Row.State, " "); first == w || strings.HasPrefix(c.Row.State, w+" ") {
		return "" // the state line already says it ("merge · …")
	}
	detail := ""
	switch c.Stage {
	case placeReview:
		if r := c.Row.Review; r != nil && len(r.Waits) > 0 {
			detail = strings.Join(r.Waits, ", ")
		}
	case placeMerge:
		for _, rec := range c.Row.Records {
			if rec.Kind != "merge" {
				continue
			}
			if rec.yes == yesWith { // the state line says it, or another record's does not
				if c.Row.State == nowMerging {
					return ""
				}
				return nowMerging + " " + GlyphNone + " " + rec.say
			}
			if rec.yes != yesNone {
				detail = rec.say
				break
			}
			if detail = "ready"; !rec.mergeable {
				detail = cmp.Or(rec.Note, "queued")
				break
			}
		}
	}
	if detail == "" {
		return w
	}
	return w + " " + GlyphNone + " " + Preview(nowScrub(detail))
}

// cardDetailLine colours one detail line (§4.1): the first word of the
// state line in its state's colour, ⚠ amber, ✗ red, ready, green and a ✓
// count green, the rest dim.
func cardDetailLine(s string, state Role) Line {
	var l Line
	for i, w := range strings.Split(s, " ") {
		if i > 0 {
			l = append(l, Seg{Text: " ", Role: RoleDim})
		}
		role := RoleDim
		switch {
		case w == GlyphWarn:
			role = RoleAttention
		case w == GlyphCross:
			role = RoleError
		case w == "ready", w == "green", strings.HasPrefix(w, GlyphDone):
			role = RoleOK
		case i == 0 && state != RoleDim:
			role = state
		}
		l = append(l, Seg{Text: w, Role: role})
	}
	return l
}

// cardUnclosed: the card carries the unclosed review's mark.
func cardUnclosed(c boardCard) bool {
	for _, mk := range c.Marks {
		if mk.Word == nowUnclosed {
			return true
		}
	}
	return false
}

// cardHead is a card's first line in w cells: the title bold on the left,
// its age dim on the right, the title cut first, with an ellipsis.
func cardHead(title, right string, w int) Line {
	rw := Width(right)
	if rw+2 > w/2 { // no room for both: the title alone
		return FitLine(Line{{Text: title, Role: RoleText, Bold: true}}, w)
	}
	tw := w - rw - 1
	t := FitLine(Line{{Text: title, Role: RoleText, Bold: true}}, tw)
	pad := strings.Repeat(" ", max(1, w-t.Width()-rw))
	return append(t, Seg{Text: pad, Role: RoleDim}, Seg{Text: right, Role: RoleDim})
}

// attnWord is an item's kind as one word on its card (board-redesign
// §3.1): ask, prompt, merge, yours (the person's own plan task), answer.
func attnWord(a attnItem) string {
	switch {
	case a.Kind == "ask", a.Kind == "request":
		return "ask"
	case a.Kind == "merge":
		return "merge"
	case a.Kind == "foryou" && a.Need == "wait":
		return "prompt"
	case a.Kind == "plan":
		return "yours"
	}
	return "answer"
}

// cardAttnMark is a card's item mark, "◆ ask", "+N" after it for more
// items; "" with none.
func cardAttnMark(c boardCard) string {
	if len(c.Attn) == 0 {
		return ""
	}
	s := GlyphGate + " " + attnWord(c.Attn[0])
	if n := len(c.Attn) - 1; n > 0 {
		s += " +" + strconv.Itoa(n)
	}
	return s
}

// cardBody is a card's second line in w cells (board-v3-plan §3.2): its
// owner, then its first detail (the state and its detail, ✗ first in
// Blocked; the stage in Review) cut with an ellipsis, its first word in its
// state's role; then ⚠ when it carries a mark (its note is the inspector's)
// and the item's ◆ kind, which are never cut. A card whose state is its
// mark's word says ⚠ and that word. The ◆ mark's cells come with it.
func cardBody(c boardCard, w int) (Line, markSpan) {
	var lead Line
	if c.Owner != "" {
		lead = Line{{Text: Preview(c.Owner) + " " + GlyphNone + " ", Role: RoleDim}}
	}
	main := ""
	if t := cardText(c); len(t) > 0 && !strings.HasPrefix(t[0], GlyphWarn+" ") {
		main = t[0]
	}
	var tail Line
	switch {
	case len(c.Marks) > 0 && main == "":
		main = GlyphWarn + " " + Preview(c.Marks[0].Word)
	case len(c.Marks) > 0:
		tail = append(tail, Seg{Text: " " + GlyphWarn, Role: RoleAttention})
	}
	mark := cardAttnMark(c)
	tailW := tail.Width()
	if mark != "" {
		tailW += 1 + Width(mark)
	}
	room := w - lead.Width() - tailW
	if room < 6 { // a narrow card keeps its state before its owner
		lead, room = nil, w-tailW
	}
	word := strings.TrimPrefix(main, GlyphCross+" ")
	word, _, _ = strings.Cut(word, " ")
	body := FitLine(cardDetailLine(main, boardStateRole(word)), max(0, room))
	return fitMarked(append(append(lead, body...), tail...), mark, nil, w)
}

// fitMarked is l, the ◆ mark ("" none) after a space, then rest, fit in w
// cells, and the mark's cells as drawn: fewer when the line is cut in it,
// none when its ◆ is cut away.
func fitMarked(l Line, mark string, rest Line, w int) (Line, markSpan) {
	var at markSpan
	if mark != "" {
		if x := l.Width() + 1; x+1 < w {
			at = markSpan{x: x, w: min(Width(mark), w-x)}
		}
		l = append(l, Seg{Text: " " + mark, Role: RoleAttention, Bold: true})
	}
	return FitLine(append(l, rest...), w), at
}

// cardTitle is a card's id, its first line when no title is known (cardName;
// dev-review §A.1 rule 3): its task's id; with no task, "PR n" for a merge, else the agent it is
// about. Never the row's subject: prose, which the inspector has.
func (m *Model) cardTitle(r nowRow) string {
	for _, task := range []string{"task:", "plan:"} {
		if id, ok := strings.CutPrefix(r.Key, task); ok {
			return id
		}
	}
	switch r.Key { // busmon's own rows, no agent's
	case nowBaseKey:
		return "delivery base"
	case nowCleanupKey:
		return "cleanup"
	case aclNowKey:
		return "broker ACL"
	}
	for _, rec := range r.Records {
		if rec.task != "" { // a task the board does not hold
			return rec.task
		}
		if rec.pr > 0 {
			return "PR " + strconv.Itoa(rec.pr)
		}
	}
	if r.Owner != "" && r.Owner != m.cfg.self {
		return r.Owner
	}
	for _, rec := range r.Records { // a thread to the person is its sender's
		for _, a := range []string{rec.From, rec.To} {
			if a != "" && a != m.cfg.self {
				return a
			}
		}
	}
	return cmp.Or(r.Owner, "no task")
}

// cardRows is a card's two lines in a column w cells wide
// (board-plan-chat-r3 §1.1): head and body after the frame's cell, the ▌ in
// role and a space, before the frame's other cell; then its spacer
// (dev-review §A.1 rule 1).
func cardRows(key string, head, body Line, role Role) []boardLine {
	return []boardLine{
		{line: head, key: key, bar: true, card: 1, barRole: role},
		{line: body, key: key, bar: true, card: 2, barRole: role},
		{key: key, bar: true, card: cardSpacer, barRole: role},
	}
}

const (
	cardOneLine = 3 // boardLine.card of a one-line entry: a group's line
	cardSpacer  = 4 // boardLine.card of the blank row under an entry
)

// cardIn is a card's text width in a column w cells wide: less the frame's
// two cells, the bar and its space.
func cardIn(w int) int { return max(1, w-4) }

// cardBarRole is a card's ▌ colour (board-plan-chat-r3 §1.1, D§PR2): amber
// when it has an entry for the person, else its column's: In progress green,
// Review and Merge blue, Blocked red, Done its own.
func cardBarRole(c boardCard) Role {
	if c.waits() {
		return RoleAttention
	}
	switch c.Col {
	case boardInProgress:
		return RoleOK
	case boardReview, boardMerge:
		return RolePlanReview
	case boardBlocked:
		return RoleError
	}
	return RoleDone
}

// cardAge is a row's age, "" when unknown.
func (m *Model) cardAge(r nowRow) string {
	if r.At.IsZero() {
		return ""
	}
	return humanAge(m.now.Sub(r.At))
}

// boardStaleAfter is how long a card may sit in Blocked before its age
// reads stale (board-plan-chat-r3 §1.1 "Stale").
const boardStaleAfter = 48 * time.Hour

// cardStale: c is in Blocked, its age past boardStaleAfter.
func (m *Model) cardStale(c boardCard) bool {
	return c.Col == boardBlocked && !c.Row.At.IsZero() && m.now.Sub(c.Row.At) > boardStaleAfter
}

// staleGlyph is the stale mark: ⧗, or staleASCII without UTF-8.
func staleGlyph() string {
	return pick(drawCaps().Mode == finedraw.ModeASCII, staleASCII, GlyphStale)
}

// cardOf is one card's rows: title and age, owner and state, its spacer; a
// stale card's age red after ⧗.
func (m *Model) cardOf(c boardCard, w int) []boardLine {
	age := m.cardAge(c.Row)
	stale := age != "" && m.cardStale(c)
	if stale {
		age = staleGlyph() + " " + age
	}
	title := m.cardTitle(c.Row)
	head := cardHead(m.cardName(c.Row), age, cardIn(w))
	if n := len(head) - 1; stale && n > 0 && head[n].Text == age {
		head[n].Role = RoleError
	}
	role := cardBarRole(c)
	if c.Owner == title && m.cardName(c.Row) == title { // an agent's card: its name once
		c.Owner = ""
	}
	body, mark := cardBody(c, cardIn(w))
	if p := c.Row.progress; p != nil && c.Col == boardInProgress && !c.moved() { // its bar (board-plan-chat-r3 D§PR5)
		body, mark = stepsCardLine(c, *p, cardIn(w))
	}
	rows := cardRows(c.Row.Key, head, body, role)
	rows[1].mark = mark
	return rows
}

// groupOf is a group's one line (board-plan-chat-r3 §1.1): "▸ <cause>  n",
// ▼ when unfolded, its members' cards under it then; its spacer. The bar is its first
// member's role.
func (m *Model) groupOf(it boardItem, open bool, w int) []boardLine {
	mark := GlyphCardFocus
	if open {
		mark = GlyphDown
	}
	line := FitLine(Line{{Text: mark + " " + Preview(it.Cause), Bold: true}, {Text: "  " + strconv.Itoa(len(it.Cards)), Role: RoleMuted}}, cardIn(w))
	key := boardGroupKey(it)
	role := cardBarRole(it.Cards[0])
	return []boardLine{{line: line, key: key, bar: true, card: cardOneLine, barRole: role},
		{key: key, bar: true, card: cardSpacer, barRole: role}}
}

// boardGroupKey is a group card's entry key.
func boardGroupKey(it boardItem) string { return nowGroupKey + it.Key }

// boardFilter is the Board's filter (f): Now's syntax, plus ⚠ (or warn)
// for the marked cards only.
type boardFilter struct {
	nowFilter
	marked bool
}

func parseBoardFilter(s string) boardFilter {
	var words []string
	f := boardFilter{}
	for _, w := range strings.Fields(s) {
		if w == GlyphWarn || strings.EqualFold(w, "warn") {
			f.marked = true
			continue
		}
		words = append(words, w)
	}
	f.nowFilter = parseNowFilter(strings.Join(words, " "))
	return f
}

// boardShown is the Board the filter shows: the rows it keeps, placed, and
// with ⚠ only the marked cards.
func (m *Model) boardShown(f boardFilter) boardModel {
	nm := m.nowM
	nm.Rows = nil
	for _, r := range m.nowM.Rows {
		if f.shows(r) {
			nm.Rows = append(nm.Rows, r)
		}
	}
	b := boardOf(nm, nowInput{merge: m.snap.mergeQ}, f.all || f.between || f.notices)
	if !f.marked {
		return b
	}
	return markedOnly(b)
}

// markedOnly is b with its marked cards only: each card judged alone, a
// group's members kept or dropped one by one, then grouped again (a group
// needs boardGroupMin). The Queue goes: a marked queued card is drawn in In progress
// already (§3.2).
func markedOnly(b boardModel) boardModel {
	for c := range b.Cols {
		var kept []boardCard
		for _, it := range b.Cols[c] {
			for _, card := range it.Cards {
				if len(card.Marks) > 0 {
					kept = append(kept, card)
				}
			}
		}
		b.Cols[c] = groupCards(boardCol(c), kept)
	}
	b.Queued, b.Other, b.Lifted = nil, nil, 0
	return b
}

// boardEntries are column c's rows, entry by entry: its cards and groups
// (a group's members under it when unfolded); the queued and other cards
// are the Queue drawer's (board_queue.go).
func (m *Model) boardEntries(b boardModel, c boardCol, w int) []boardLine {
	u := m.ui.now
	var rows []boardLine
	for _, it := range b.Cols[c] {
		if !it.group() {
			rows = append(rows, m.cardOf(it.Cards[0], w)...)
			continue
		}
		open := u.open[boardGroupKey(it)]
		rows = append(rows, m.groupOf(it, open, w)...)
		if open {
			for _, card := range it.Cards {
				rows = append(rows, m.cardOf(card, w)...)
			}
		}
	}
	if len(rows) == 0 { // a narrow column, its header and this word (board-plan-chat-r3 §1.1)
		rows = []boardLine{{line: Line{{Text: boardEmpty, Role: RoleDim}}}}
	}
	return rows
}

// boardColEmpty: column c of b draws no card and no note, only "empty".
func (m *Model) boardColEmpty(b boardModel, c boardCol) bool {
	if len(b.Cols[c]) > 0 {
		return false
	}
	rows := m.boardEntries(b, c, boardColMin)
	return len(rows) == 1 && rows[0].key == "" && len(rows[0].line) == 1 && rows[0].line[0].Text == boardEmpty
}

// unobserved are the agents owning a card on the board, Done's left out,
// with no fresh observation of their terminal: the Board cannot say nothing
// waits for the person there. Sorted.
func (m *Model) unobserved(b boardModel) []string {
	seen := map[string]bool{}
	var out []string
	note := func(c boardCard) {
		a := m.snap.agents[c.Owner]
		if a == nil || seen[c.Owner] || attnObs(a).Fresh(m.now) {
			return
		}
		seen[c.Owner] = true
		out = append(out, Preview(c.Owner))
	}
	for col := range b.Cols {
		if boardCol(col) == boardDone {
			continue
		}
		for _, it := range b.Cols[col] {
			for _, c := range it.Cards {
				note(c)
			}
		}
	}
	for _, c := range append(append([]boardCard(nil), b.Queued...), b.Other...) {
		note(c)
	}
	slices.Sort(out)
	return out
}

// boardColOf is the column of b holding key: a card or a group card; false
// when none holds it (a Queue card is in none).
func boardColOf(b boardModel, cols []boardCol, key string) (boardCol, bool) {
	if key == "" {
		return 0, false
	}
	for _, c := range cols {
		for _, it := range b.Cols[c] {
			if it.group() && boardGroupKey(it) == key {
				return c, true
			}
			for _, card := range it.Cards {
				if card.Row.Key == key {
					return c, true
				}
			}
		}
	}
	return 0, false
}

// boardHolds: key is in one of cols on the Board the person's filter f
// widens but never narrows (board-redesign Q6 is a card that left the
// board, never one a filter hides; foureyes r1, r2). Kept, the words that
// add rows: all, notices, and between's Hidden rows (as all: a Between row
// is a Hidden one, now_view.go shows); dropped, those that remove rows: the
// words, @agents, the warn mark, between and done as narrowings. So a card
// that turns Hidden or a Notice under the default view left the board, as
// it does for the person. cols are the columns shown: a card merged into a
// folded Done left it too (§3.2).
func (m *Model) boardHolds(key string, cols []boardCol, f boardFilter) bool {
	held := m.boardShown(boardFilter{nowFilter: nowFilter{all: f.all || f.between, notices: f.notices}})
	if _, ok := boardColOf(held, cols, key); ok {
		return true
	}
	_, ok := queueOf(held, key) // the Queue is the Board's too (board-v3-plan §4)
	return ok
}

// boardColOfKey is the shown Board's column holding key.
func (m *Model) boardColOfKey(key string) (boardCol, bool) {
	return boardColOf(m.boardShown(parseBoardFilter(m.ui.now.filter)), boardColsOf(m.ui.now.done), key)
}

// boardItems are the list's entries of rows: one selectable item per key,
// Expanded when open says its fold is open.
func boardItems(rows []boardLine, open func(key string) bool) []ListItem {
	var items []ListItem
	seen := map[string]bool{}
	for _, r := range rows {
		if r.key == "" || seen[r.key] { // a card's entry is its title line
			continue
		}
		seen[r.key] = true
		items = append(items, ListItem{Key: r.key, Line: r.line, Selectable: true, Expanded: open(r.key)})
	}
	return items
}

// fillBoard lays the Board out (§4): width is the panel's row width (its
// inside less the list's gutter, which the Board does not keep).
func (m *Model) fillBoard(width int) {
	l := &m.lists.now
	u := &m.ui.now
	m.noteTitles()
	inner := width + listGutter
	f := parseBoardFilter(u.filter)
	b := m.boardShown(f)
	cols := boardColsOf(u.done)
	// The Queue's line is always drawn (board-plan-chat-r3 §1.4), but over
	// the narrow tier's detail: there the drawer and its focus go.
	hasQueue := m.layout.Tier != TierNarrow || !u.detail
	if !hasQueue {
		m.queueFocus(false)
		u.queue = queueClosed
	}
	// The selection is a card's key (board-plan-refinements §4.1): a moved
	// selection is the list's; else the card is found again wherever the
	// build put it, its column the active one. The focus in the Queue, the
	// list is the drawer's and the columns' selection waits in u.sel.
	if u.moved && u.qFocus {
		u.qSel = l.Selected()
	} else if u.moved {
		u.selKey, u.gone = l.Selected(), ""
	}
	if u.qFocus {
		// the columns' selection stays as it was
	} else if c, ok := boardColOf(b, cols, u.selKey); ok {
		u.col, l.sel, u.gone = c, u.selKey, ""
	} else if !u.moved && u.selKey != "" && u.selKey == u.lastKey && !m.boardHolds(u.selKey, cols, f) {
		// the card the person selected left the board: its slot stays
		// selected (Q6); a filter that only hides it is not that (the list's
		// first card, below)
		u.gone = u.selKey
	}
	ci := 0
	for i, c := range cols {
		if c == u.col {
			ci = i
		}
	}
	u.col = cols[ci]
	// The detail pane (§3.2): P cells at the right, a gap, the columns the
	// rest; at the narrow tier none, or the detail over the list (enter).
	narrow := m.layout.Tier == TierNarrow
	if !narrow {
		u.detail = false
	}
	paneW, colsW := inspectorWidth(inner), 0
	switch {
	case !narrow && m.chatBeside(): // one pane at the right: the chat (redesign plan §4.3)
		paneW, colsW = 0, inner
	case narrow && u.detail:
		paneW = inner
	case narrow:
		paneW, colsW = 0, inner
	default:
		colsW = max(0, inner-paneW-boardGap)
	}
	// An empty column is narrow (board-plan-chat-r3 §1.1): as many columns
	// as their widths hold, a full one 26 cells at least.
	slim := make([]int, len(cols))
	for i, c := range cols {
		if m.boardColEmpty(b, c) {
			slim[i] = boardNarrowW(c, b.count(c))
		}
	}
	var k int
	u.first, k = boardFit(ci, u.first, slim, colsW)
	widths := boardColWidthsFor(colsW, slim[u.first:u.first+k])

	counts := map[boardCol]int{}
	marks := 0
	for _, c := range cols {
		counts[c] = b.count(c)
		for _, it := range b.Cols[c] {
			for _, card := range it.Cards {
				if len(card.Marks) > 0 {
					marks++
				}
			}
		}
	}
	// The selected column's entries are the list's: up and down move on
	// them; a column left keeps its selection for the return.
	active := m.boardEntries(b, u.col, widths[ci-u.first])
	if u.sel == nil {
		u.sel = map[boardCol]string{}
	}
	if u.qFocus { // the drawer's rows, all of them: j k walk past its window
		var items []ListItem
		if u.queue != queueClosed {
			for _, c := range queueRows(b, u.qFilter) {
				items = append(items, ListItem{Key: c.Row.Key, Selectable: true})
			}
		}
		if len(items) == 0 {
			items = []ListItem{{Key: queueLineKey, Selectable: true}}
		}
		l.SetItems(items)
		if l.Selected() == "" {
			l.First()
		}
		u.qSel = l.Selected()
	} else {
		l.SetItems(boardItems(active, func(key string) bool { return u.open[key] }))
	}
	if u.qFocus {
		// the drawer's selection is the list's
	} else if u.gone != "" { // nothing selected in its place: the list's nearest card is not taken (Q6)
		l.sel = ""
	} else {
		if l.Selected() == "" {
			l.First()
		}
		u.selKey = l.Selected()
		u.sel[u.col] = u.selKey
		if _, ok := m.nowRowByKey(u.selKey); ok {
			u.lastKey, u.lastCol = u.selKey, u.col
		}
	}
	u.moved = false

	h := max(0, l.rect.H-2)
	v := boardView{counts: counts, active: u.col, focused: m.ui.focus == PanelNow}
	m.boardTop(&v, inner, h)
	avail := h - v.y0() // the columns' and the pane's
	if paneW > 0 {
		v.paneW, v.paneX = paneW, inner-paneW
		v.pane = m.boardPane(paneW, avail)
		v.pane = v.pane[:min(len(v.pane), avail)]
	}
	if line := m.selectedLine(inner); line != nil && paneW == 0 && colsW > 0 && avail-1 >= topKeepBlank { // no inspector: the selected card in full, under the columns
		avail--
		v.selY, v.sel = v.y0()+avail, line
	}
	v.boardH = avail
	if colsW == 0 {
		k, v.boardH = 0, 0 // the narrow tier's detail: over the list, no column drawn
	} else if hasQueue { // the Queue under the columns, as wide as they are (§4)
		qH := 0
		v.boardH, qH = queueHeights(u.queue, avail)
		v.queue, u.qTop = queueLines(b, *u, u.qSel, colsW, qH, u.qFocus && v.focused)
		v.queueW = colsW
	}
	if u.top == nil {
		u.top = map[boardCol]int{}
	}
	x := 0
	for i := range k {
		c := cols[u.first+i]
		rows := active
		if c != u.col {
			rows = m.boardEntries(b, c, widths[i])
		}
		cv := boardColView{col: c, x: x, w: widths[i], rows: rows, top: u.top[c]}
		cv.top, cv.vis, cv.more = boardClip(rows, u.sel[c], cv.top, v.boardH-boardColHead)
		u.top[c] = cv.top
		v.cols = append(v.cols, cv)
		x += widths[i] + boardGap
	}
	m.motionBuild(v, cols[u.first:min(len(cols), u.first+k)])
	m.boardV = v

	l.SetHeader(nil)
	l.SetTop(nil)
	l.SetBottom(h) // the list draws its frame only; the Board draws inside it (drawBoard)
	l.noScroll = true
	l.keep = 0
	title := append(Line{{Text: panelLabel(PanelNow), Role: RoleText}}, prefixed(boardStrip(cols, counts, u.first, k))...)
	if u.filter != "" {
		title = append(title, Seg{Text: " " + GlyphNone + " filter: " + Preview(u.filter), Role: RoleAccent})
	}
	cards := 0
	for _, c := range cols {
		cards += counts[c]
	}
	// The long label when it fits beside the whole title, else the short one
	// (foureyes r2, master's option a); either stays whole, the strip's window too.
	text := boardLabel(cards, b.forYouCount(), marks)
	if m.lowerTitle(PanelNow, title).Width()+Width(text)+5 > m.layout.Lower.W-4 {
		text = boardLabelShort(cards, b.forYouCount(), marks)
	}
	label := Line{{Text: text, Role: RoleMuted}}
	l.SetFrame(m.lowerTitleBeside(PanelNow, title, label, stripWindow(title)), label)
}

// boardLabel is the frame's label: cards and actions apart, "7 cards · 9
// actions" (board-plan-refinements §2), the entries of the For you line; then
// the marks.
func boardLabel(cards, actions, marks int) string {
	label := textfmt.Count(cards, "card")
	if actions > 0 {
		label += " " + GlyphNone + " " + textfmt.Count(actions, "action")
	}
	if marks > 0 {
		label += fmt.Sprintf(" %s %d %s", GlyphNone, marks, GlyphWarn)
	}
	return label
}

// stripWindow is how many cells of the title after its first segment run
// through the strip's closing mark: the columns in view, which stay when the
// title is cut. No closing mark: all of it.
func stripWindow(title Line) int {
	n := 0
	for _, s := range title[min(1, len(title)):] {
		if i := strings.Index(s.Text, GlyphChoiceR); i >= 0 {
			return n + Width(s.Text[:i+len(GlyphChoiceR)])
		}
		n += Width(s.Text)
	}
	return n
}

// prefixed is l after a separating space, nil when l is.
func prefixed(l Line) Line {
	if len(l) == 0 {
		return nil
	}
	return append(Line{{Text: "  "}}, l...)
}

// boardClip lays a column's rows into its h rows (board-plan-chat-r3 §1.1):
// all of them when they fit; else whole entries from the top that keep the
// selection in view (an entry is a card's two lines or a group's one line,
// with the spacer under it, never cut: foureyes r1 of r3-pr3), and under
// them "↓ n more", n the entries not drawn below, or "↑ n more" for those
// above once nothing is below. A column with no room for that line under one
// whole entry draws the entry, its frame whole, and no line; a shorter one
// the entry's head.
func boardClip(rows []boardLine, sel string, top, h int) (int, int, Line) {
	if h <= 0 {
		return 0, 0, nil
	}
	if len(rows) <= h {
		return 0, len(rows), nil
	}
	starts := boardEntryStarts(rows) // each entry's first row, then len(rows)
	n := len(starts) - 1
	first := 0 // the first entry drawn: the one top falls in
	for e := range n {
		if starts[e] <= top {
			first = e
		}
	}
	s := boardEntryOf(rows, starts, sel)
	one := first // the entry that must be whole
	if s >= 0 {
		one = s
	}
	room := h - 1
	if starts[one+1]-starts[one] > room {
		return starts[one], min(starts[one+1]-starts[one], h), nil
	}
	if s >= 0 {
		if s < first {
			first = s
		}
		for first < s && starts[s+1]-starts[first] > room { // the selected entry whole, moving as little as it must
			first++
		}
	}
	for first > 0 && starts[n]-starts[first-1] <= room { // no room left empty under the last entry
		first--
	}
	last := first // the entries drawn: [first, last)
	for last < n && starts[last+1]-starts[first] <= room {
		last++
	}
	if last == first { // an entry taller than the column: its head
		last = first + 1
	}
	top, vis := starts[first], min(starts[last]-starts[first], room)
	count := func(from, to int) int {
		c := 0
		for e := from; e < to; e++ {
			if rows[starts[e]].key != "" {
				c++
			}
		}
		return c
	}
	switch above, below := count(0, first), count(last, n); {
	case below > 0:
		return top, vis, Line{{Text: fmt.Sprintf("%s %d more", GlyphDownArrow, below), Role: RoleDim}}
	case above > 0:
		return top, vis, Line{{Text: fmt.Sprintf("%s %d more", GlyphUp, above), Role: RoleDim}}
	}
	return top, vis, nil
}

// boardEntryStarts are the first rows of rows' entries (a run of one key; a
// keyless row is an entry of its own), and len(rows) after the last.
func boardEntryStarts(rows []boardLine) []int {
	var out []int
	for i, r := range rows {
		if i == 0 || r.key == "" || r.key != rows[i-1].key {
			out = append(out, i)
		}
	}
	return append(out, len(rows))
}

// boardEntryOf is the entry whose key is sel, -1 none.
func boardEntryOf(rows []boardLine, starts []int, sel string) int {
	if sel == "" {
		return -1
	}
	for e := range len(starts) - 1 {
		if rows[starts[e]].key == sel {
			return e
		}
	}
	return -1
}

// boardPage is PgDn (next) or PgUp on the Board's columns
// (board-plan-chat-r3 §1.1): the selection moves by the entries the active
// column draws, and the column scrolls to show it first, a page at a time;
// false when the columns do not have the keys (the Queue's focus, another
// panel).
func (m *Model) boardPage(next bool) bool {
	u := &m.ui.now
	if m.ui.focus != PanelNow || m.ui.tab != PanelNow || u.qFocus {
		return false
	}
	for _, cv := range m.boardV.cols {
		if cv.col != u.col {
			continue
		}
		seen := map[string]bool{}
		for _, r := range cv.rows[cv.top:min(len(cv.rows), cv.top+cv.vis)] {
			if r.key != "" {
				seen[r.key] = true
			}
		}
		step := max(1, len(seen))
		if !next {
			step = -step
		}
		m.lists.now.Move(step)
		for i, r := range cv.rows {
			if r.key != "" && r.key == m.lists.now.Selected() {
				if u.top == nil {
					u.top = map[boardCol]int{}
				}
				u.top[u.col] = i // the build clamps it (boardClip)
				break
			}
		}
		return true
	}
	return false
}

// boardPane is the detail pane's lines (§3.2), the Task inspector
// (board-v3-plan §3.3): its title, then a rounded box the pane's height
// holding the selected card's words, or, the card gone, that it left and
// the last stage it had.
func (m *Model) boardPane(w, rows int) []Line {
	in := max(1, w-4) // two sides, a cell of padding each
	var body []Line
	if u := m.ui.now; u.qFocus {
		r, ok := m.nowRowByKey(u.qSel) // the inspector follows the focused row (§4)
		if !ok {
			return inspectorBox([]Line{{{Text: "the Queue", Role: RoleText, Bold: true}},
				{{Text: "requested, waiting and other open tasks; j k select one", Role: RoleDim}}}, w, rows)
		}
		body = m.inspectorBody(r, in, max(0, rows-3))
	} else if u.gone != "" {
		body = []Line{{{Text: "this card left the board", Role: RoleText, Bold: true}},
			{{Text: "last stage: " + u.lastCol.String(), Role: RoleDim}}, {{Text: "j k h l or a click select a card", Role: RoleDim}}}
	} else if r, ok := m.nowRowByKey(u.selKey); ok {
		body = m.inspectorBody(r, in, max(0, rows-3))
	} else {
		return nil
	}
	return inspectorBox(body, w, rows)
}

// inspectorLabel is the labels' width: "Requested by:" and a space.
const inspectorLabel = 14

// inspectorBody is the inspector's lines for r in w cells, about most of
// them (board-v3-plan §3.3): the task, its labelled fields, each drawn only
// when its source has it (the owner; who asked and when, from its request
// record; its age), then what the card's two lines leave out
// (its words whole: stage, state, reason and each mark's note, cardText's
// lines; for a card waiting in its terminal, its last screen lines), then
// Now's drawer lines (what it needs, its exchange and last message, its
// PRs, its plan, its progress or review, its keys).
func (m *Model) inspectorBody(r nowRow, w, most int) []Line {
	out := []Line{FitLine(Line{{Text: Preview(nowScrub(r.Subject)), Role: RoleText, Bold: true}}, w)}
	c, isCard := m.boardCardOf(r.Key)
	waits := isCard && c.waits()                                                                           // its room is what the person has to do
	inProgress := isCard && !waits && c.Col == boardInProgress && (c.Queued || c.Stage == placeInProgress) // the Queue's cards have no column
	if isCard {                                                                                            // on top, by column (dev-review §A.1 rule 4)
		head := func(s string) { out = append(out, Line{{Text: s, Role: RoleMuted, Bold: true}}) }
		blocked := c.Col == boardBlocked
		if blocked {
			head("What blocks")
			out = append(append(out, m.whatBlocks(c, w)...), nil)
		}
		if inProgress && c.Row.progress != nil {
			out = append(append(out, progressLines(*c.Row.progress, w)...), nil)
		}
		if todo := m.todoLines(w); blocked || len(todo) > 0 {
			head("What to do")
			if len(todo) == 0 {
				todo = []Line{{{Text: "nothing to do here", Role: RoleDim}}}
			}
			out = append(append(out, todo...), nil)
		}
	}
	field := func(label, value string) {
		if value == "" {
			return
		}
		l := Line{{Text: Fit(label+":", inspectorLabel), Role: RoleMuted}, {Text: Preview(value), Role: RoleText}}
		out = append(out, FitLine(l, w))
	}
	field("Owner", r.Owner)
	for _, rec := range r.Records { // the row's request record (plan_matrix_model.go reads it the same way)
		if rec.Kind == "request" {
			field("Requested by", rec.From)
			if !rec.At.IsZero() {
				field("Started", startClock(rec.At, m.now)) // its At, the request's creation (§3.3)
			}
			break
		}
	}
	if since := cmp.Or(r.since, r.At); !since.IsZero() {
		field("Age", humanAge(m.now.Sub(since)))
	}
	if ids := m.board.PlanOf[r.Key]; len(ids) > 0 { // the plan tasks that claim the card (§3.3, §6.1)
		p := m.snap.planState
		task := ids[0]
		for _, row := range p.rows {
			if row.Task.ID == ids[0] {
				task = "#" + row.Task.ID + " " + row.Task.Title
				break
			}
		}
		field("Plan task", task)
		if len(ids) > 1 { // its own line: a cut title never hides them
			field("Other tasks", "#"+strings.Join(ids[1:], ", #"))
		}
		field("Group", m.cardGroup(r.Key))
		field("Release", p.file.Plan)
	}
	if isCard && c.Row.progress != nil && !inProgress && !waits { // any other card's steps under the fields (board-plan-chat-r3 D§PR5, §3 C13)
		out = append(append(out, nil), progressLines(*c.Row.progress, w)...)
	}
	if isCard && c.Col != boardBlocked { // its words whole, which What blocks says of a blocked one
		out = append(out, cardWords(c, w)...)
	}
	out = append(out, nil)
	if agent := cardWaitAgent(c); isCard && agent != "" { // its last screen lines; t is in What to do
		for _, l := range m.waitScreenText(agent) {
			out = append(out, Line{{Text: Truncate(l, w), Role: RoleDim}})
		}
	}
	const indent = "    " // nowDrawer's, which the box's padding replaces
	for _, l := range m.nowDrawer(r, w+listGutter+Width(indent), most-len(out)) {
		if len(l) > 0 && l[0].Text == indent {
			l = l[1:]
		}
		out = append(out, l)
	}
	for len(out) > 0 && len(out[len(out)-1]) == 0 { // the drawer's blank last line: the box closes it
		out = out[:len(out)-1]
	}
	var keys []Line // the keys line, wrapped at its separators: every key shown in the box
	replying := m.ui.line == lineNowReply && m.ui.now.selKey == r.Key
	switch {
	case len(out) > 0 && isCard && !replying: // a card's keys are What to do's (§1.2): the drawer's line goes
		out = out[:len(out)-1]
	case len(out) > 0:
		keys, out = wrapKeys(out[len(out)-1], w), out[:len(out)-1]
	}
	if most >= len(keys)+2 && len(out)+len(keys) > most { // nowDrawer keeps drawerMax lines at least: a non-card row's keys, or the reply box, stay last, the cut said
		cut := len(out) + len(keys) - most + 1
		out = append(out[:most-len(keys)-1], Line{{Text: fmt.Sprintf("%s %d more lines: v reads them", GlyphEllipsis, cut), Role: RoleDim}})
	}
	return append(out, keys...)
}

// wrapKeys is a keys line in lines of w cells, broken before a key after
// its " · " separator; a key wider than w alone is cut.
func wrapKeys(l Line, w int) []Line {
	sep := " " + GlyphNone + " "
	var out []Line
	var cur, item Line
	flush := func() {
		switch {
		case len(cur) == 0:
			cur = item
		case cur.Width()+Width(sep)+item.Width() <= w:
			cur = append(append(cur, Seg{Text: sep, Role: RoleDim}), item...)
		default:
			out, cur = append(out, FitLine(cur, w)), item
		}
		item = nil
	}
	for _, s := range l {
		if s.Text == sep {
			flush()
			continue
		}
		item = append(item, s)
	}
	flush()
	return append(out, FitLine(cur, w))
}

// inspectorBox is the inspector's title and its rounded box w cells wide
// and the pane's rows high, body inside it, cut to the rows it has.
func inspectorBox(body []Line, w, rows int) []Line {
	title := Line{{Text: "Task inspector", Role: RoleText, Bold: true}}
	if rows < 4 || w < 5 { // no room for a box: the words alone
		return append([]Line{title}, body[:min(len(body), max(0, rows-1))]...)
	}
	rule := strings.Repeat(glyphHorizontal, w-2)
	in := w - 4
	out := []Line{title, {{Text: glyphTopLeft + rule + glyphTopRight, Role: RoleLine}}}
	for i := range rows - 3 {
		var l Line
		if i < len(body) {
			l = FitLine(body[i], in)
		}
		l = append(Line{{Text: glyphVertical + " ", Role: RoleLine}}, l...)
		l = append(l, Seg{Text: strings.Repeat(" ", max(0, in-l.Width()+2))}, Seg{Text: " " + glyphVertical, Role: RoleLine})
		out = append(out, l)
	}
	return append(out, Line{{Text: glyphBottomLeft + rule + glyphBottomRight, Role: RoleLine}})
}

// drawBoard paints the fill's Board inside r, the panel's inside.
func (m Model) drawBoard(g cellSink, r Rect) {
	v := m.boardV
	sel := m.lists.now.Selected()
	for i, l := range v.top[:min(len(v.top), r.H)] {
		drawLine(g, r.X, r.Y+i, r.W, l, false)
	}
	if v.selY > 0 && v.selY < r.H {
		drawLine(g, r.X, r.Y+v.selY, r.W, v.sel, false)
	}
	r.Y += v.y0()
	r.H -= v.y0()
	boardH := min(v.boardH, r.H) // the fill's rows, clipped to the frame it is drawn in
	if boardH < 2 {
		drawBoardPane(g, r, v) // the narrow tier's detail, or no room for the headers and their rule
		return
	}
	for _, cv := range v.cols {
		x := r.X + cv.x
		active := cv.col == v.active
		role := boardColRole(cv.col)
		name := Seg{Text: cv.col.String(), Role: role, Bold: true}
		count := strconv.Itoa(v.counts[cv.col])
		pad := max(1, cv.w-3-Width(name.Text)-Width(count))
		drawLine(g, x+2, r.Y, max(0, cv.w-3), Line{name, {Text: strings.Repeat(" ", pad)}, {Text: count, Role: role}}, false) // over the cards' text, past the bar
		rule := RoleDim
		if active && v.focused {
			rule = RoleAccent
		}
		drawLine(g, x, r.Y+1, cv.w, Line{{Text: strings.Repeat(glyphHorizontal, cv.w), Role: rule}}, false)
		y0, h := r.Y+boardColHead, boardH-boardColHead
		for i := 0; i < min(cv.vis, h); i++ {
			j := cv.top + i
			if j >= len(cv.rows) {
				break
			}
			row := cv.rows[j]
			on := active && row.bar && row.key == sel
			if on && (i == 0 || cv.rows[j-1].key != row.key) { // the top border, on the spacer above: the head's for the first card drawn
				drawCardBorder(g, x, y0+i-1, cv.w, glyphTopLeft, glyphTopRight, row.barRole)
			}
			switch {
			case row.card == cardSpacer && on:
				drawCardBorder(g, x, y0+i, cv.w, glyphBottomLeft, glyphBottomRight, row.barRole)
			case row.card == cardSpacer:
			case row.card > 0:
				m.drawCardRow(g, x, y0+i, cv.w, row, on)
			default:
				drawLine(g, x+2, y0+i, max(0, cv.w-2), row.line, false)
			}
		}
		if y := y0 + cv.vis; len(cv.more) > 0 && cv.vis < h {
			drawLine(g, x+2, y, max(0, cv.w-2), cv.more, false)
		}
	}
	m.drawQueue(g, r, v, boardH, sel)
	drawBoardPane(g, r, v)
}

// queueLineAt: (x, y) is on the Queue's line, where drawBoard and
// drawQueue put it (the list's bottom rect, under the columns' rows).
func (m *Model) queueLineAt(x, y int) bool {
	v := m.boardV
	if len(v.queue) == 0 {
		return false
	}
	r := m.lists.now.BottomRect()
	top := r.Y + v.y0()
	return y == top+min(v.boardH, r.H-v.y0()) && x >= r.X && x < r.X+v.queueW
}

// drawQueue draws the Queue drawer's lines under the columns' boardH rows
// (board-v3-plan §4): the selected row, the focus in the drawer, in the
// selection's colour behind the card bar.
func (m Model) drawQueue(g cellSink, r Rect, v boardView, boardH int, sel string) {
	for i, ql := range v.queue {
		y := r.Y + boardH + i
		if y >= r.Y+r.H {
			return
		}
		on := m.ui.now.qFocus && v.focused && ql.key != "" && ql.key != queueLineKey && ql.key == sel // the line says its focus by its colour, its ▸ ▾ kept
		drawLine(g, r.X, y, v.queueW, ql.line, on)
		if on {
			drawLine(g, r.X, y, 1, Line{{Text: GlyphCardBar, Role: RoleAccent}}, true)
		}
	}
}

// drawCardRow draws a card's line w cells wide at (x, y)
// (board-plan-chat-r3 §1.1): the frame's cell, the ▌ in its state's role, a
// space, the line, the frame's other cell. The selected card's (on) has the
// frame's two sides instead of the ▌ and in its role (dev-review §A.1 rule 2),
// in cells every card keeps, so the selection moves nothing.
// The line is on its card's fading background while the card's column
// change fades (§1.3); the selection fills it, never the frame.
func (m Model) drawCardRow(g cellSink, x, y, w int, row boardLine, on bool) {
	if on {
		side := Line{{Text: glyphVertical, Role: row.barRole}}
		drawLine(g, x, y, 1, side, false)
		drawLine(g, x+w-1, y, 1, side, false)
	} else {
		drawLine(g, x+1, y, 1, Line{{Text: GlyphCardBar, Role: row.barRole}}, false)
	}
	line, _ := m.cardFade(row.key, FitLine(append(Line{{Text: " "}}, row.line...), max(0, w-3)))
	drawLine(g, x+2, y, max(0, w-3), line, on)
}

// drawCardBorder draws the selected card's top or bottom border, w cells wide,
// on the spacer row y, in its bar's role.
func drawCardBorder(g cellSink, x, y, w int, left, right string, role Role) {
	drawLine(g, x, y, w, Line{{Text: left + strings.Repeat(glyphHorizontal, max(0, w-2)) + right, Role: role}}, false)
}

// drawBoardPane draws the detail pane inside r (the columns' rows).
func drawBoardPane(g cellSink, r Rect, v boardView) {
	if v.paneW == 0 {
		return
	}
	for i, dl := range v.pane[:min(len(v.pane), r.H)] {
		drawLine(g, r.X+v.paneX, r.Y+i, min(v.paneW, r.W-v.paneX), dl, false)
	}
}

// cardLineX is where a card's line starts in its column: after the frame's
// cell, the bar and its space (drawCardRow).
const cardLineX = 3

// boardAt is the column and entry under (x, y), inside the panel r; mark: on
// the cells of the entry's ◆ mark.
func (m *Model) boardAt(r Rect, x, y int) (c boardCol, key string, mark, ok bool) {
	v := m.boardV
	if y < r.Y+v.y0() {
		return 0, "", false, false // the rows over the columns
	}
	r.Y += v.y0()
	for _, cv := range v.cols {
		cx := r.X + cv.x
		if x < cx || x >= cx+cv.w {
			continue
		}
		i := y - r.Y - boardColHead
		if i < 0 || i >= cv.vis {
			return cv.col, "", false, y < r.Y+v.boardH
		}
		if j := cv.top + i; j < len(cv.rows) {
			row := cv.rows[j]
			at := x - cx - cardLineX
			return cv.col, row.cardKey(), at >= row.mark.x && at < row.mark.x+row.mark.w, true
		}
		return cv.col, "", false, true
	}
	return 0, "", false, false
}

// boardClick is a click inside the Board's frame r: a card is selected, its
// column too; already selected, its window opens (redesign plan §4.2). On its ◆
// mark, the mark's act at once (boardMark); on a group's line, selected and
// folded or unfolded at once.
func (m *Model) boardClick(r Rect, x, y int) tea.Cmd {
	if m.queueLineAt(x, y) { // the Queue's line: the click toggles it, as Q (board-plan-chat-r3 §1.4)
		m.queueToggle()
		return nil
	}
	in := Rect{r.X + 1, r.Y + 1, r.W - 2, r.H - 2}
	if y == in.Y+m.boardV.youY { // the For you line: an entry's click goes to it
		if i := slices.IndexFunc(m.boardV.you, func(s youSpan) bool { return x >= in.X+s.x && x < in.X+s.x+s.w }); i >= 0 {
			return m.youGo(m.boardV.you[i].key)
		}
		return nil
	}
	c, key, mark, ok := m.boardAt(in, x, y)
	if !ok {
		return nil
	}
	was := c == m.ui.now.col && key != "" && m.lists.now.Selected() == key && m.ui.now.gone == ""
	m.ui.now.moved = true // a click moves the selection: the pane follows (§4.1)
	m.boardSelect(c, key)
	if strings.HasPrefix(key, nowGroupKey) { // a group's line has one act: the click folds or unfolds it (board-plan-chat-r3 §1.1)
		m.boardToggle(key)
		return nil
	}
	if mark {
		return m.boardMark(key)
	}
	if was { // the card already selected: its window (redesign plan §4.2)
		return m.openCard(key)
	}
	return nil
}

// boardMark is a click on the ◆ mark of the card keyed key, by the mark's word
// (dev-review §B, redesign plan §4.2): a prompt opens its item's agent's
// terminal, however the wait is known; a question or a merge the card's
// window, which sends nothing; an answer, or a request with no question, the
// chat at it.
func (m *Model) boardMark(key string) tea.Cmd {
	c, ok := m.boardCardOf(key)
	if !ok || len(c.Attn) == 0 {
		return nil
	}
	switch it := c.Attn[0]; attnWord(it) {
	case "prompt":
		return m.attachCmd(it.Agent)
	case "ask", "merge": // its window, at the question or what it merges
		if _, known := findAsk(m.snap.asks, cardQuestion(c)); !known && attnWord(it) == "ask" { // a request to the person, no question: answered in the chat
			return m.openItemChat(key, it)
		}
		return m.openCard(key)
	case "answer", "yours":
		return m.openItemChat(key, it)
	}
	return nil
}

// boardSelect makes c the selected column and key its selection.
func (m *Model) boardSelect(c boardCol, key string) {
	m.queueFocus(false) // a column's card: the focus leaves the Queue
	u := &m.ui.now
	if u.sel == nil {
		u.sel = map[boardCol]string{}
	}
	u.sel[u.col] = m.lists.now.Selected()
	if key != "" {
		u.sel[c] = key
	}
	u.col = c
	m.lists.now.sel = u.sel[c]
	u.selKey = key // "": the column's own selection, found by the build (fillBoard)
	m.refresh()
	if m.lists.now.Selected() == "" {
		m.lists.now.First()
	}
}

// selectCardKey selects the card or group card keyed key in its column,
// its group unfolded, or in the Queue drawer; false when the Board has none.
func (m *Model) selectCardKey(key string) bool {
	b := m.boardShown(parseBoardFilter(m.ui.now.filter))
	open := func(k string) {
		if m.ui.now.open == nil {
			m.ui.now.open = map[string]bool{}
		}
		m.ui.now.open[k] = true
	}
	for _, c := range boardColsOf(m.ui.now.done) {
		for _, it := range b.Cols[c] {
			if it.group() && boardGroupKey(it) == key {
				m.boardSelect(c, key)
				return true
			}
			for _, card := range it.Cards {
				if card.Row.Key != key {
					continue
				}
				if it.group() {
					open(boardGroupKey(it))
				}
				m.boardSelect(c, key)
				return true
			}
		}
	}
	if f, ok := queueOf(b, key); ok { // a Queue card: the drawer open, its focus, a filter that shows it (§4)
		u := &m.ui.now
		if u.qFilter != queueAll && u.qFilter != f {
			u.qFilter = queueAll
		}
		if u.queue == queueClosed {
			u.queue = queueOpen
		}
		m.queueFocus(true)
		m.lists.now.sel, u.qSel = key, key
		m.refresh()
		return true
	}
	return false
}

// boardStep moves the selection to the previous or next column that holds a
// card, as the filter shows them; with none that way, nothing (§5).
func (m *Model) boardStep(next bool) {
	b := m.boardShown(parseBoardFilter(m.ui.now.filter))
	cols, by := boardColsOf(m.ui.now.done), -1
	if next {
		by = 1
	}
	for i := slices.Index(cols, m.ui.now.col) + by; i >= 0 && i < len(cols); i += by {
		if len(b.Cols[cols[i]]) > 0 {
			m.ui.now.moved = true // h l move the selection: the pane follows (§4.1); nowhere to go is no movement (Q6)
			m.boardSelect(cols[i], "")
			return
		}
	}
}

// boardCardOf is the card keyed key, a fold's included.
func (m *Model) boardCardOf(key string) (boardCard, bool) {
	b := m.board
	for _, items := range b.Cols {
		for _, it := range items {
			for _, c := range it.Cards {
				if c.Row.Key == key {
					return c, true
				}
			}
		}
	}
	for _, c := range append(append([]boardCard(nil), b.Queued...), b.Other...) {
		if c.Row.Key == key {
			return c, true
		}
	}
	return boardCard{}, false
}

// boardGroupOf is the group card keyed key.
func (m *Model) boardGroupOf(key string) (boardItem, bool) {
	g, ok := strings.CutPrefix(key, nowGroupKey)
	if !ok {
		return boardItem{}, false
	}
	for _, items := range m.board.Cols {
		for _, it := range items {
			if it.group() && it.Key == g {
				return it, true
			}
		}
	}
	return boardItem{}, false
}

// boardToggle folds or unfolds a group card (enter, space).
func (m *Model) boardToggle(key string) bool {
	if !strings.HasPrefix(key, nowGroupKey) {
		return false
	}
	if m.ui.now.open == nil {
		m.ui.now.open = map[string]bool{}
	}
	m.ui.now.open[key] = !m.ui.now.open[key]
	m.refresh()
	return true
}

// agentsFoldLine is the folded Agents panel's line: its name, its frame's
// counts, and how it unfolds, as a frame's top border.
func (m Model) agentsFoldLine(w int) Line {
	role := RoleDim
	if m.ui.focus == PanelAgents {
		role = RoleAccent
	}
	words := " " + glyphHorizontal + " " + m.lists.agents.label.text() + " "
	if hint := GlyphNone + " enter or a click unfolds "; Width(panelLabel(PanelAgents)+words+hint)+4 <= w { // the counts first
		words += hint
	}
	l := Line{{Text: glyphHorizontal + " ", Role: RoleDim}, {Text: panelLabel(PanelAgents), Role: panelHue[PanelAgents], Bold: m.ui.focus == PanelAgents},
		{Text: words, Role: role}}
	return FitLine(append(l, Seg{Text: strings.Repeat(glyphHorizontal, max(0, w-l.Width())), Role: RoleDim}), w)
}

// cardLine is agent text as a draft's one line (busmon-kanban §8): through
// DetailText, every newline and control a space.
func cardLine(s string) string {
	return strings.Join(strings.Fields(DetailText(s)), " ")
}

// boardLabelShort is boardLabel when room is short: "7 · 3 act · 1 ⚠"
// (foureyes r2, master's option a); with nothing to act on, the long words.
func boardLabelShort(cards, actions, marks int) string {
	if actions == 0 && marks == 0 {
		return textfmt.Count(cards, "card")
	}
	label := strconv.Itoa(cards)
	if actions > 0 {
		label += fmt.Sprintf(" %s %d act", GlyphNone, actions)
	}
	if marks > 0 {
		label += fmt.Sprintf(" %s %d %s", GlyphNone, marks, GlyphWarn)
	}
	return label
}

// motionBuild hands the Board to its motion model after each fill (§8): every
// card of the whole board (its column and step line), drawn when a row of it
// lies in its shown column's scroll window (a card below or above the window
// is not drawn, so it never animates); the view is what a change of settles.
func (m *Model) motionBuild(v boardView, cols []boardCol) {
	u := &m.ui.now
	drawn := map[string]bool{}
	if m.ui.tab == PanelNow {
		for _, cv := range v.cols {
			for i := cv.top; i < min(len(cv.rows), cv.top+cv.vis); i++ {
				if k := cv.rows[i].key; k != "" {
					drawn[k] = true
				}
			}
		}
	}
	var cards []motionCard
	for c := range m.board.Cols {
		for _, it := range m.board.Cols[c] {
			for _, card := range it.Cards {
				cards = append(cards, motionCard{Key: card.Row.Key, Col: card.Col, Visible: drawn[card.Row.Key]})
			}
		}
	}
	view := fmt.Sprintf("%d|%s|%v|%v", m.ui.tab, u.filter, u.done, cols)
	m.motion.build(view, cards, m.motion.Now(), m.cfg.settings.Animations && th.Animated())
}
