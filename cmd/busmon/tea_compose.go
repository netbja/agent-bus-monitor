package main

import (
	"fmt"
	"maps"
	"slices"
	"sort"
	"strings"
	"unicode/utf8"

	tea "charm.land/bubbletea/v2"
	"github.com/rivo/uniseg"

	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/internal/textfmt"
	"github.com/netbja/agent-bus-monitor/rolecfg"
)

// The compose window (busmon Charm spec, "Input"; v0.16's window): a message
// with its recipient, or a free answer to one question. Its text area is our
// own, over Line: bubbles' textarea counts its limit in cells, so a cap of N
// runes stopped at N/2 wide runes typed one by one (the step-b cap test, the person's
// decision 4). The cap is enforced in Update, in runes, never mid-rune.

// textArea is the window's text and cursor, in runes; top is the first
// visual row shown. Its rows are wrapped once per change, in one pass, by
// prepare on the update path; View reads them (rowsAt).
type textArea struct {
	text   []rune
	cur    int
	top    int
	limit  int
	anchor int  // the selection's other end, while marking
	mark   bool // a selection is being made (Shift with a move)

	rev                int   // bumped by every change of text
	cached             []row // the rows of revision cachedRev at width cachedW
	cachedRev, cachedW int
	// lead is the cells taken at the start of the first row (the context
	// chip, status-summary §4.1): that row wraps lead cells earlier, and
	// its columns count from after it. Set through setLead.
	lead int

	// The edit history (compose-undo): the states before each step, newest
	// last, at most undoMax; what undo took back, for redo; run is the kind of
	// the last step while it can still grow (a run of typed characters, or of
	// deletions), "" once anything else happened.
	undo, redo []areaState
	run        string

	// A multi-line paste is shown as a placeholder, "[Pasted #n: first
	// words…, k lines]" (pasteLabel): spans are where the placeholders are in text, in order, each
	// with its paste; value gives the paste back in its place. A span is a
	// position, never a match of the words, so the same words typed are text
	// (reviewer-codex). Every change of text goes through splice, which moves
	// the spans. Numbered per field from 1; set starts again.
	spans  []pasteSpan
	pastes int
}

// pasteSpan is one placeholder's runes [from, to) and the paste it stands for.
type pasteSpan struct {
	from, to int
	text     string
}

// undoMax bounds the edit history: the oldest steps go first.
const undoMax = 100

// areaState is what undo restores: the text, the cursor and the selection.
type areaState struct {
	text        []rune
	spans       []pasteSpan
	cur, anchor int
	mark        bool
}

func (t *textArea) state() areaState {
	return areaState{text: append([]rune(nil), t.text...), spans: slices.Clone(t.spans), cur: t.cur, anchor: t.anchor, mark: t.mark}
}

func (t *textArea) restore(st areaState) {
	t.text, t.spans, t.cur, t.anchor, t.mark = st.text, st.spans, st.cur, st.anchor, st.mark
	t.changed()
}

// splice replaces the runes [from, to) with rs, the one change of text:
// a span after it moves, a span it touches is no paste any more (settle keeps
// an edit from cutting one; a span removed whole goes with its paste).
func (t *textArea) splice(from, to int, rs []rune) {
	t.text = append(append(append([]rune(nil), t.text[:from]...), rs...), t.text[to:]...)
	d := len(rs) - (to - from)
	kept := t.spans[:0:0]
	for _, sp := range t.spans {
		switch {
		case sp.to <= from: // before the change, or ending where it starts
			kept = append(kept, sp)
		case sp.from >= to: // after it, or starting where it ends
			sp.from, sp.to = sp.from+d, sp.to+d
			kept = append(kept, sp)
		}
	}
	t.spans = kept
	t.changed()
}

// edit runs one edit and keeps the state before it as a step when the text
// changed. A step of the same run (kind "type" or "delete") as the last one
// is joined to it; any other kind, "" included, ends the run.
func (t *textArea) edit(kind string, f func()) {
	before, rev := t.state(), t.rev
	f()
	if t.rev == rev {
		return
	}
	if kind == "" || kind != t.run {
		t.undo = append(t.undo, before)
		if len(t.undo) > undoMax {
			t.undo = append(t.undo[:0:0], t.undo[len(t.undo)-undoMax:]...)
		}
	}
	t.redo, t.run = nil, kind
}

// endRun keeps the next edit from joining the last step (a move, a click).
func (t *textArea) endRun() { t.run = "" }

// undoStep and redoStep move one step through the history; at its end they
// do nothing and report false.
func (t *textArea) undoStep() bool {
	if len(t.undo) == 0 {
		return false
	}
	t.redo = append(t.redo, t.state())
	t.restore(t.undo[len(t.undo)-1])
	t.undo, t.run = t.undo[:len(t.undo)-1], ""
	return true
}

func (t *textArea) redoStep() bool {
	if len(t.redo) == 0 {
		return false
	}
	t.undo = append(t.undo, t.state())
	t.restore(t.redo[len(t.redo)-1])
	t.redo, t.run = t.redo[:len(t.redo)-1], ""
	return true
}

// clear empties the text, a paste in its placeholder with it, as one step
// that undo brings back whole (ui-ctrl-l). An empty text is left alone.
func (t *textArea) clear() {
	if len(t.text) == 0 {
		return
	}
	t.edit("", func() {
		t.splice(0, len(t.text), nil)
		t.cur, t.anchor, t.top, t.mark = 0, 0, 0, false
	})
}

// wrapCalls counts the wraps: a key wraps the text once (the cost test).
var wrapCalls int

// value is the text with each paste in its placeholder's place.
func (t *textArea) value() string {
	var b strings.Builder
	at := 0
	for _, sp := range t.spans {
		b.WriteString(string(t.text[at:sp.from]))
		b.WriteString(sp.text)
		at = sp.to
	}
	b.WriteString(string(t.text[at:]))
	return b.String()
}

// size is the text's length in runes, pastes counted whole: what the limit
// bounds.
func (t *textArea) size() int {
	n := len(t.text)
	for _, sp := range t.spans {
		n += utf8.RuneCountInString(sp.text) - (sp.to - sp.from)
	}
	return n
}

// placeholderAt is the length in runes of the placeholder that ends at the
// cursor (before) or starts at it (!before), 0 when none does.
func (t *textArea) placeholderAt(before bool) int {
	for _, sp := range t.spans {
		if before && sp.to == t.cur || !before && sp.from == t.cur {
			return sp.to - sp.from
		}
	}
	return 0
}

// settle puts the cursor and the selection's other end out of any
// placeholder, at its nearer end: an edit then never cuts one, so a paste is
// never lost (reviewer-codex). A move calls it after, an edit before.
func (t *textArea) settle() {
	t.cur, t.anchor = t.outOfPlaceholder(t.cur), t.outOfPlaceholder(t.anchor)
}

// outOfPlaceholder is pos, or the nearer end of the placeholder it is inside.
func (t *textArea) outOfPlaceholder(pos int) int {
	for _, sp := range t.spans {
		if pos > sp.from && pos < sp.to {
			if pos-sp.from <= sp.to-pos {
				return sp.from
			}
			return sp.to
		}
	}
	return pos
}

// pasteBreaks is a paste with every line break as \n: a terminal may send
// CRLF, or a lone CR (tmux paste-buffer -p). What takes a paste calls it
// itself (pasteCompose, notifyPaste), so no caller can forget it: a paste
// comes from the terminal or from Ctrl+V's clipboard.
func pasteBreaks(s string) string {
	return strings.NewReplacer("\r\n", "\n", "\r", "\n").Replace(s)
}

// insertPaste is a paste: one with a line break goes in as a placeholder
// (pasteLabel: "[Pasted #1: first words…, 10 lines]"), any other as typed
// text. It reports the runes the limit dropped.
func (t *textArea) insertPaste(s string) (dropped int) {
	s = agreeWidths(DetailText(strings.ReplaceAll(s, "\t", "    ")))
	if !strings.Contains(s, "\n") {
		return t.insert(s)
	}
	t.cutSelection()
	rs := []rune(s)
	if room := max(t.limit-t.size(), 0); len(rs) > room {
		dropped, rs = len(rs)-room, rs[:room]
	}
	s = string(rs)
	if !strings.Contains(s, "\n") {
		return dropped + t.insert(s)
	}
	t.pastes++
	ph := pasteLabel(t.pastes, s)
	n := len([]rune(ph))
	t.splice(t.cur, t.cur, []rune(ph))
	i := 0
	for i < len(t.spans) && t.spans[i].from < t.cur {
		i++
	}
	t.spans = slices.Insert(t.spans, i, pasteSpan{t.cur, t.cur + n, s})
	t.cur += n
	return dropped
}

// pasteExcerpt is how many runes of a paste's first words its label shows.
const pasteExcerpt = 24

// pasteLabel is paste n's placeholder (busmon-paste-label): its first line
// that is not blank, cut at a word near pasteExcerpt runes, so pastes can be
// told apart, and its line count (a final line break ends a line, it opens
// none).
func pasteLabel(n int, s string) string {
	lines := strings.Split(strings.TrimSuffix(s, "\n"), "\n")
	count := fmt.Sprintf("%d %s", len(lines), textfmt.Plural(len(lines), "line"))
	for _, l := range lines {
		rs := []rune(strings.TrimSpace(l))
		if len(rs) == 0 {
			continue
		}
		words := string(rs)
		if len(rs) > pasteExcerpt {
			cut := rs[:pasteExcerpt]
			if rs[pasteExcerpt] != ' ' {
				if i := strings.LastIndex(string(cut), " "); i > 0 {
					cut = []rune(string(cut)[:i])
				}
			}
			words = strings.TrimRight(string(cut), " ") + "…"
		}
		return fmt.Sprintf("[Pasted #%d: %s, %s]", n, words, count)
	}
	return fmt.Sprintf("[Pasted #%d: %s]", n, count)
}

func (t *textArea) changed() { t.rev++ }

// selection is the selected runes [from, to); ok is false when none is.
func (t *textArea) selection() (from, to int, ok bool) {
	if !t.mark || t.anchor == t.cur {
		return 0, 0, false
	}
	return min(t.anchor, t.cur), max(t.anchor, t.cur), true
}

// unmark ends the selection, the text kept.
func (t *textArea) unmark() { t.mark = false }

// cutSelection removes the selected runes and puts the cursor where they
// were; it reports whether there was a selection.
func (t *textArea) cutSelection() bool {
	t.settle()
	from, to, ok := t.selection()
	t.mark = false
	if !ok {
		return false
	}
	t.splice(from, to, nil)
	t.cur = from
	return true
}

// insert puts s at the cursor, cut to what the limit leaves; it reports the
// runes dropped; a selection is replaced. s is made displayable first: the
// measure is one method.
func (t *textArea) insert(s string) (dropped int) {
	t.cutSelection()
	s = agreeWidths(DetailText(strings.ReplaceAll(strings.ReplaceAll(s, "\r\n", "\n"), "\t", "    ")))
	rs := []rune(s)
	if room := t.limit - t.size(); len(rs) > room {
		dropped, rs = len(rs)-max(room, 0), rs[:max(room, 0)]
	}
	if len(rs) == 0 {
		return dropped
	}
	t.splice(t.cur, t.cur, rs)
	t.cur += len(rs)
	return dropped
}

// set replaces the text whole and starts a new history: what it replaces
// (the window opened, sent, a completion) is no step to go back to.
func (t *textArea) set(s string) {
	t.text, t.cur, t.top, t.mark = nil, 0, 0, false
	t.undo, t.redo, t.run = nil, nil, ""
	t.spans, t.pastes = nil, 0
	t.changed()
	t.insert(s)
}

// row is one visual row of the text: runes [from, to), wrapped after its
// last space when it has one, else at the width.
type row struct{ from, to int }

// wrap is the text's rows at width, in one grapheme pass.
func wrap(text []rune, width int) []row { return wrapLead(text, width, 0) }

// wrapLead is wrap with lead cells already taken on the first row.
func wrapLead(text []rune, width, lead int) []row {
	wrapCalls++
	width = max(1, width)
	var out []row
	from, pos, w := 0, 0, min(lead, width-1)
	space, afterSpace := -1, 0 // the rune after the row's last space, and the width since
	g := uniseg.NewGraphemes(string(text))
	for g.Next() {
		rs := g.Runes()
		if len(rs) == 1 && rs[0] == '\n' {
			out = append(out, row{from, pos})
			pos++
			from, w, space, afterSpace = pos, 0, -1, 0
			continue
		}
		cw := g.Width()
		if w+cw > width && pos > from {
			if space > from {
				out = append(out, row{from, space})
				from, w = space, afterSpace
			} else {
				out = append(out, row{from, pos})
				from, w = pos, 0
			}
			space, afterSpace = -1, w
			if w+cw > width && pos > from { // what followed the space still leaves no room
				out = append(out, row{from, pos})
				from, w, afterSpace = pos, 0, 0
			}
		}
		w += cw
		afterSpace += cw
		pos += len(rs)
		if len(rs) == 1 && rs[0] == ' ' {
			space, afterSpace = pos, 0
		}
	}
	return append(out, row{from, pos})
}

// prepare wraps the text at width when it changed (the update path).
func (t *textArea) prepare(width int) []row {
	if t.cached == nil || t.cachedRev != t.rev || t.cachedW != width {
		t.cached, t.cachedRev, t.cachedW = wrapLead(t.text, width, t.lead), t.rev, width
	}
	return t.cached
}

// rowsAt is the rows at width without storing them: View's read.
func (t *textArea) rowsAt(width int) []row {
	if t.cached != nil && t.cachedRev == t.rev && t.cachedW == width {
		return t.cached
	}
	return wrapLead(t.text, width, t.lead)
}

// setLead makes the first row start after n cells (0: none); the rows are
// wrapped again.
func (t *textArea) setLead(n int) {
	if t.lead != n {
		t.lead = n
		t.cached = nil
	}
}

// rowOf is the index of the row holding the cursor.
func rowOf(rs []row, cur int) int {
	i := sort.Search(len(rs), func(i int) bool { return rs[i].from > cur }) - 1
	return clamp(i, 0, len(rs)-1)
}

// cursorAt is the cursor's visual row and its cell column, the first
// row's counted after its lead.
func (t *textArea) cursorAt(rs []row) (int, int) {
	i := rowOf(rs, t.cur)
	col := Width(string(t.text[rs[i].from:t.cur]))
	if rs[i].from == 0 {
		col += t.lead
	}
	return i, col
}

// clusterStarts are the rune offsets where the clusters of runes [from, to)
// start, and to.
func (t *textArea) clusterStarts(from, to int) []int {
	out := []int{from}
	n := from
	g := uniseg.NewGraphemes(string(t.text[from:to]))
	for g.Next() {
		n += len(g.Runes())
		out = append(out, n)
	}
	return out
}

// left and right move by cluster, scanning the cursor's row only.
func (t *textArea) left(rs []row) {
	t.settle()
	if t.cur == 0 {
		return
	}
	if n := t.placeholderAt(true); n > 0 { // a paste's placeholder is one step
		t.cur -= n
		return
	}
	r := rs[rowOf(rs, t.cur)]
	if t.cur == r.from { // the end of the row above (its newline or last cluster)
		r = rs[rowOf(rs, t.cur-1)]
		if t.cur-1 >= r.to {
			t.cur--
			return
		}
	}
	cs := t.clusterStarts(r.from, min(t.cur, r.to))
	t.cur = cs[max(0, len(cs)-2)]
}

func (t *textArea) right(rs []row) {
	t.settle()
	if t.cur >= len(t.text) {
		return
	}
	if n := t.placeholderAt(false); n > 0 {
		t.cur += n
		return
	}
	r := rs[rowOf(rs, t.cur)]
	if t.cur >= r.to { // a newline
		t.cur++
		return
	}
	t.cur = t.clusterStarts(t.cur, r.to)[1]
}

func (t *textArea) backspace(rs []row) {
	if t.cutSelection() {
		return
	}
	end := t.cur
	t.left(rs)
	if t.cur < end {
		t.splice(t.cur, end, nil)
	}
}

func (t *textArea) del(rs []row) {
	if t.cutSelection() {
		return
	}
	start := t.cur
	t.right(rs)
	if t.cur > start {
		t.splice(start, t.cur, nil)
	}
	t.cur = start
}

// colIn is the rune offset of cell column col in row r (the first row's
// columns start after its lead).
func (t *textArea) colIn(r row, col int) int {
	if r.from == 0 {
		col = max(0, col-t.lead)
	}
	cur, w := r.from, 0
	g := uniseg.NewGraphemes(string(t.text[r.from:r.to]))
	for g.Next() {
		if w+g.Width() > col {
			break
		}
		w += g.Width()
		cur += len(g.Runes())
	}
	return cur
}

// vertical moves the cursor a row up or down, to the nearest column.
func (t *textArea) vertical(rs []row, delta int) {
	i, col := t.cursorAt(rs)
	if j := clamp(i+delta, 0, len(rs)-1); j != i {
		t.cur = t.colIn(rs[j], col)
	}
	t.settle()
}

// home and end are the current visual row's ends.
func (t *textArea) home(rs []row) { t.cur = rs[rowOf(rs, t.cur)].from; t.settle() }

func (t *textArea) end(rs []row) {
	r := rs[rowOf(rs, t.cur)]
	t.cur = r.to
	if r.to > r.from && r.to < len(t.text) && t.text[r.to-1] == ' ' && t.text[r.to] != '\n' {
		t.cur = r.to - 1 // a wrapped row ends before its space
	}
	t.settle()
}

// keepCursor scrolls so the cursor's row is among the height rows shown.
func (t *textArea) keepCursor(width, height int) {
	rs := t.prepare(width)
	i, _ := t.cursorAt(rs)
	switch {
	case i < t.top:
		t.top = i
	case height > 0 && i >= t.top+height:
		t.top = i - height + 1
	}
	t.top = clamp(t.top, 0, max(0, len(rs)-height))
}

// clickAt puts the cursor at the cell (col, row) of the shown rows.
func (t *textArea) clickAt(width, col, rowIdx int) {
	t.mark, t.run = false, "" // a click ends a run, as a move does
	rs := t.prepare(width)
	t.cur = t.colIn(rs[clamp(t.top+rowIdx, 0, len(rs)-1)], col)
	t.settle()
}

// lines are the height rows shown from top, the cursor cell reversed when
// focused.
func (t *textArea) lines(width, height int, focused bool, placeholder string) []Line {
	out := make([]Line, height)
	if len(t.text) == 0 {
		if height > 0 {
			l := Line{}
			if focused {
				l = append(l, Seg{Text: " ", Role: RoleText, Reverse: true})
			}
			out[0] = append(l, Seg{Text: placeholder, Role: RoleMuted})
		}
		return out
	}
	rs := t.rowsAt(width)
	ci, _ := t.cursorAt(rs)
	if from, to, ok := t.selection(); ok && focused { // the selection reversed, the cursor its edge
		for i := 0; i < height && t.top+i < len(rs); i++ {
			r := rs[t.top+i]
			a, b := clamp(from, r.from, r.to), clamp(to, r.from, r.to)
			out[i] = Line{{Text: string(t.text[r.from:a]), Role: RoleText}, {Text: string(t.text[a:b]), Role: RoleText, Reverse: true},
				{Text: string(t.text[b:r.to]), Role: RoleText}}
		}
		return out
	}
	for i := 0; i < height && t.top+i < len(rs); i++ {
		r := rs[t.top+i]
		if !focused || t.top+i != ci {
			out[i] = Line{{Text: string(t.text[r.from:r.to]), Role: RoleText}}
			continue
		}
		// The cursor's cluster reversed (a space past the row's end).
		before, rest := string(t.text[r.from:t.cur]), string(t.text[t.cur:r.to])
		at, size := " ", 0
		if rest != "" {
			at, size = firstCluster(rest)
		}
		out[i] = Line{{Text: before, Role: RoleText}, {Text: at, Role: RoleText, Reverse: true}, {Text: rest[size:], Role: RoleText}}
	}
	return out
}

// firstCluster is s's first grapheme cluster and its size in bytes.
func firstCluster(s string) (string, int) {
	c, _, _, _ := uniseg.FirstGraphemeClusterInString(s, -1)
	return c, len(c)
}

// composeState is the open window.
type composeState struct {
	kind               composeKind
	to                 textArea // the recipient: "@agent", "@all", or empty for a broadcast; set by the agent selector (chat_pick.go), never typed in
	area               textArea
	pick               int    // the highlighted recipient completion
	agent              string // composeAnswer: whose question
	askID, qid, header string
	orphan             bool // composeAnswer: its question changed or closed; the next send makes it a message
	// at is the @ popup over the text, when open (compose_at_popup.go);
	// atLists the listings this window read, dropped with it (§2.1).
	at      *atPopup
	atLists map[string]*atList
	// mode is the message's (status-summary §4.2): "" a directive, or
	// question or note; it resets when the window closes. chip is the
	// attached row (§4.1), nil none.
	mode string
	chip *contextChip
	// chat is the thread with the recipient (chat.go), nil while there is
	// no agent to talk to; a message only.
	chat *chatView
	// focus is the chat's state (chat-v3-plan §2.2): who has the keyboard,
	// the composer (Compose, the zero value), a selected message (History)
	// or a question (Decision). The composer stays drawn in each.
	focus chatFocus
	// agentQ is the agent selector's filter while it is open (chat_pick.go,
	// C5), agentRow its selected row, agentTop its first drawn row.
	agentQ             string
	agentRow, agentTop int
	// direct: the window was opened for a purpose of its own (a merge
	// problem, an answer whose question closed): its send is a directive,
	// never a reply on the thread's newest line (busmon-future §8.3 is for
	// what the person writes in the chat).
	direct bool
	// pend is the Enter or Tab not acted on yet, run says keys are arriving
	// as a paste (compose_enter.go, input.enter_sends).
	pend *pendingKey
	run  bool
	// slot is the draft slot the window was opened on (draftSlot): a draft
	// whose recipient changed leaves it when saved.
	slot string
	// copyTo: the send also gives this agent a copy, as a note that wakes
	// nobody (busmon's p, merge-ready §6: master's copy of a problem sent
	// to the PR's author); "" none. It lives as long as the window.
	copyTo string
}

// composeDraft is the message window's draft, kept while it is closed or
// shows an answer, its chip with it.
type composeDraft struct {
	to, body string
	chip     *contextChip
	tail     int // the cursor, as runes before the text's end (0: at the end)
}

// empty: the draft holds no text and no chip (reviewer-codex: a chip alone
// is a draft too).
func (d composeDraft) empty() bool { return strings.TrimSpace(d.body) == "" && d.chip == nil }

// setChip attaches ch (nil detaches): the text's first row starts after
// it, unless it is a card's, drawn on its own row above the input (§7).
func (c *composeState) setChip(ch *contextChip) {
	c.chip = ch
	if ch == nil || ch.card != "" {
		c.area.setLead(0)
		return
	}
	c.area.setLead(Width(ch.label) + 1)
}

func newField(s string, limit int) textArea {
	t := textArea{limit: limit}
	t.set(s)
	return t
}

// switchedField ends both fields' edit runs: typing after the keyboard went
// to the other field and back is a new step (reviewer-codex).
func (c *composeState) switchedField() {
	c.area.endRun()
	c.to.endRun()
}

// leaveField ends what belongs to the field being left: its selection and
// its undo run.
func (c *composeState) leaveField() {
	c.area.unmark()
	c.to.unmark()
	c.switchedField()
}

// recipient is the field read: "" (a broadcast), "all", or a name.
func (c *composeState) recipient() string {
	return strings.TrimPrefix(strings.TrimSpace(c.to.value()), "@")
}

// openMessageCompose opens the message window on to's draft (chat-v3-plan
// §2.1: one per recipient); with to "", on the draft kept last; with the
// line's text (Ctrl+O), on that text, to its recipient.
func (m *Model) openMessageCompose(lineText, to string) {
	m.chatDropAway() // another window: a suspended chat's draft is saved first
	if c := m.ui.beside; c != nil && lineText == "" && (to == "" || c.recipient() == to) && m.focusChat() {
		return // the chat beside the page is that window
	}
	m.dropBeside()
	key := to
	if _, kept := m.ui.drafts[m.ui.lastDraft]; to == "" && lineText == "" && kept {
		key = m.ui.lastDraft
	}
	var d composeDraft
	if lineText != "" {
		d.to, d.body = splitRecipient(lineText)
		key = draftSlot(d.to)
		old := m.draftOf(key)
		d.chip = old.chip
		if strings.TrimSpace(old.body) != "" && old.body != d.body { // a draft is never written over: it opens after this one
			m.ui.heldDrafts = append(m.ui.heldDrafts, old)
			delete(m.ui.drafts, key)
		}
	} else {
		d = m.draftFor(key)
	}
	m.ui.compose = m.newMessage(d)
	if d.to == "" && d.body == "" && to == "" && lineText == "" { // no one to talk to yet: the agent selector (C5)
		m.ui.compose.focus = chatPick
	}
	m.ui.askDraft, m.ui.broadcastDraft = "", ""
	if m.ui.line != lineNone {
		m.leaveLine(true)
	}
	m.layoutCompose()
}

// draftFor is the draft kept for key, or an empty one to it.
func (m *Model) draftFor(key string) composeDraft {
	d := m.draftOf(key)
	if d.empty() && d.to == "" && key != "" {
		d.to = "@" + key
	}
	return d
}

// newMessage is a message window on d, its cursor and chip as they were.
func (m *Model) newMessage(d composeDraft) *composeState {
	c := &composeState{kind: composeMessage, to: newField(d.to, 64), area: newField(d.body, bus.CmdMaxRunes), slot: draftSlot(d.to)}
	c.area.cur = max(0, len(c.area.text)-d.tail)
	c.setChip(d.chip)
	return c
}

// openAnswerCompose opens the window for a free answer to q, on its draft
// (or text when given).
func (m *Model) openAnswerCompose(a bus.Ask, q bus.AskQuestionState, text string) {
	if bus.PromoteQuestion(q.ID) { // never a text answer: the typed dialog, or refused (busmon-future §6.3)
		m.refusePromoteAnswer(a, q.ID, text)
		return
	}
	if c := m.ui.compose; c != nil && c.kind == composeMessage {
		m.saveMessageCompose()
	}
	if a := m.ui.chatAway; a == nil || a.modal != awayAsk { // started by the chat (its ask): it stays suspended, else another window
		m.chatDropAway()
	}
	if text == "" {
		text = m.answerDraft(a.ID, q.ID)
	}
	m.ui.compose = &composeState{kind: composeAnswer, area: newField(cutRunes(text, answerMaxRunes), answerMaxRunes),
		agent: a.From, askID: a.ID, qid: q.ID, header: q.Header}
	m.ui.askDraft, m.ui.broadcastDraft = "", ""
	m.layoutCompose()
}

// answerDraft is the draft of question qid of ask id, or of the same question
// in an ask it replaced, unchanged (a draft left before an ask --replace); the
// draft found moves to id.
func (m *Model) answerDraft(id, qid string) string {
	if d, ok := m.ui.askDrafts[id+"|"+qid]; ok {
		return d
	}
	for _, a := range m.snap.asks {
		if a.State != "replaced" || a.ReplacedBy == "" {
			continue
		}
		d, ok := m.ui.askDrafts[a.ID+"|"+qid]
		if !ok {
			continue
		}
		if to, _, open := followAsk(m.snap.asks, a.ID, qid); open && to.ID == id {
			delete(m.ui.askDrafts, a.ID+"|"+qid)
			m.ui.askDrafts[id+"|"+qid] = d
			return d
		}
	}
	return ""
}

// saveMessageCompose keeps the open message window's draft in its
// recipient's slot (saveDraftOf).
func (m *Model) saveMessageCompose() { m.saveDraftOf(m.ui.compose) }

// keepMessageDraft keeps d in its recipient's slot, or, while that slot
// holds another draft, after it: a draft is never overwritten. The slot of a
// chat on this screen is written, or freed, as that chat closes: d waits.
func (m *Model) keepMessageDraft(d composeDraft) {
	key := draftSlot(d.to)
	m.ui.lastDraft = key // an opener with no recipient opens that recipient's slot
	c := m.chatState()
	if open := c != nil && c.recipient() == key; !open && m.draftOf(key).empty() {
		m.putDraft(d)
		return
	}
	m.ui.heldDrafts = append(m.ui.heldDrafts, d)
	if c == m.ui.beside {
		m.besideNext()
	}
}

// nextHeldDraft moves the next draft held for key into its slot, once the
// slot's draft is spent or emptied.
func (m *Model) nextHeldDraft(key string) {
	for i, d := range m.ui.heldDrafts {
		if draftSlot(d.to) == key {
			m.ui.heldDrafts = append(m.ui.heldDrafts[:i:i], m.ui.heldDrafts[i+1:]...)
			m.putDraft(d)
			return
		}
	}
}

// closeCompose keeps the draft: a message's for the window, an answer's for
// its question.
func (m *Model) closeCompose() {
	c := m.ui.compose
	if c == nil {
		return
	}
	if c.kind == composeMessage && m.chatWide() { // beside the page: the keyboard goes back to it, the chat stays
		m.chatBlur()
		return
	}
	if c.kind == composeIdea {
		m.ui.ideaDraft = c.area.value()
	} else if c.kind == composeMemory {
		m.ui.memoryDraft = c.area.value()
	} else if c.kind == composeMessage {
		m.chatLeft(c)
	} else if t := c.area.value(); c.orphan && strings.TrimSpace(t) != "" {
		// Its question is gone, so no ask opens its draft again: it is kept
		// as a message to the asking agent.
		delete(m.ui.askDrafts, c.askID+"|"+c.qid)
		m.keepMessageDraft(composeDraft{to: "@" + c.agent, body: t})
		m.ui.flash, m.ui.flashErr = "your text is kept as a message draft to "+c.agent, false
	} else if strings.TrimSpace(t) != "" {
		m.ui.askDrafts[c.askID+"|"+c.qid] = t
	} else {
		delete(m.ui.askDrafts, c.askID+"|"+c.qid)
	}
	m.ui.compose = nil
	m.ui.askDraft, m.ui.broadcastDraft = "", ""
}

// sentCompose closes the window after its send, its draft spent.
func (m *Model) sentCompose() {
	if c := m.ui.compose; c != nil {
		if c.kind == composeAnswer {
			delete(m.ui.askDrafts, c.askID+"|"+c.qid)
		} else if c.kind == composeMessage && c.slot != heldSlot {
			m.spendDraft(c.slot) // its own slot only: another draft to the recipient it was moved to stays
		}
	}
	m.ui.compose = nil
}

// composeHasDraft: a message draft is kept: in the open window, in a slot,
// held, or in a suspended chat.
func (m *Model) composeHasDraft() bool {
	if c := m.ui.compose; c != nil && c.kind == composeMessage && (strings.TrimSpace(c.area.value()) != "" || c.chip != nil) {
		return true
	}
	return m.anyDraft()
}

// composeRects are the window's frame and its text area on this screen.
func (m *Model) composeRects() (frame, text Rect) {
	if c := m.ui.compose; c != nil && c.kind == composeMessage { // the chat's pane (chat.go)
		f, _, _, in := m.chatZones(c)
		return f, in
	}
	f := composeRect(m.width, m.height, m.layout.Header.H)
	return f, Rect{f.X + 2, f.Y + 2, max(1, f.W-4), max(1, f.H-4)}
}

// layoutCompose keeps the cursor in view after a change or a resize.
func (m *Model) layoutCompose() {
	if c := m.ui.beside; c != nil {
		c.area.prepare(chatTextW(m.chatPane()))
		_, _, _, tr := m.chatZones(c)
		c.area.keepCursor(tr.W, tr.H)
		m.chatLayout(c)
	}
	if c := m.ui.compose; c != nil {
		if c.kind == composeMessage { // the input's height reads its rows: wrapped once, here
			c.area.prepare(chatTextW(m.chatPane()))
		}
		_, tr := m.composeRects()
		c.area.keepCursor(tr.W, tr.H)
		m.chatLayout(c)
	}
}

// chatTeam is the agent selector's order (C5; Tab's walk before it): master first, then
// roles.toml's roles in their order, then the panel's other agents by name.
// Only the agents the panel lists (names) are in it; a roles.toml that is
// missing or cannot be read leaves master then the names.
func (m *Model) chatTeam() []string {
	listed := m.names(m.ui.showAll)
	var team []string
	add := func(n string) {
		if slices.Contains(listed, n) && !slices.Contains(team, n) {
			team = append(team, n)
		}
	}
	add(m.masterName())
	if path, err := rolecfg.ManifestPath(m.env); err == nil && path != "" {
		if man, err := rolecfg.Load(path); err == nil {
			for _, r := range man.RoleNames() {
				add(r)
			}
		}
	}
	for _, n := range listed {
		add(n)
	}
	return team
}

// nextInTeam is the agent after cur in team, wrapping; the first when cur
// is not in it (a broadcast, all, an agent the walk does not hold); ""
// for an empty team.
func nextInTeam(team []string, cur string) string {
	if len(team) == 0 {
		return ""
	}
	return team[(slices.Index(team, cur)+1)%len(team)]
}

// composeKey is a key in the window (ModeCompose).
func (m *Model) composeKey(act Action, k Key) tea.Cmd {
	c := m.ui.compose
	_, tr := m.composeRects()
	field := &c.area
	width := tr.W
	if m.defers(c) { // input.enter_sends: Enter and Tab wait 50 ms (compose_enter.go)
		switch {
		case k.Code == keyEnter && !k.Alt:
			return m.deferKey(c, keyEnter)
		case act == ActChatNext && k.Code == keyTab:
			return m.deferKey(c, keyTab)
		}
	}
	switch act {
	case ActChat: // a click on Esc Esc's hint
		m.closeChat()
		return nil
	case ActSend:
		return m.composeSend()
	case ActChatReview:
		cmd, ok := m.chatCardGo(c)
		if !ok {
			m.ui.flash, m.ui.flashErr = "nothing waits for you here", false
		}
		return cmd
	case ActPasteImage:
		m.ui.flash, m.ui.flashErr = "reading the clipboard"+GlyphEllipsis, false
		return pasteImageCmd(m.cfg.clip, m.cfg.attachDir, maps.Clone(m.ui.pastedImages))
	case ActUndo, ActRedo:
		moved := field.undoStep
		if act == ActRedo {
			moved = field.redoStep
		}
		if !moved() {
			m.ui.flash, m.ui.flashErr = "nothing to "+map[Action]string{ActUndo: "undo", ActRedo: "redo"}[act], false
		}
		c.pick = 0
		m.layoutCompose()
		return nil
	case ActClearText: // the text alone: the thread, the recipient, the mode and the chip stay (ui-ctrl-l)
		field.clear()
		c.pick = 0
		m.layoutCompose()
		return nil
	case ActChatNext, ActChatPrev: // Tab's cycle through the chat's states (C5)
		m.chatTab(c, map[Action]int{ActChatNext: 1, ActChatPrev: -1}[act])
		return nil
	case ActChatPick:
		m.chatPickFromText(c)
		return nil
	case ActComposeAsk:
		tgt, body := c.recipient(), normalizeCompose(c.area.value())
		if c.kind == composeMessage && m.ui.askDraft != "" && m.ui.askDraft == draftKey(tgt, body) {
			m.chatSuspend(awayAsk) // the ask panel over the chat, its text kept in it; the same chat comes back after (chat-v3-plan §2.1)
			cmd := m.answerInPanel(tgt, body, tgt != "")
			if m.ui.askChoose == nil { // answered: the text was the answer, the chat comes back empty
				m.dropOwnSlot(c)
				c.area.set("")
			}
			return cmd
		}
		cmd, _ := m.chatCardGo(c)
		return cmd
	case ActComposeMode: // §4.2: a message's mode; an answer, an idea or a memory has none
		if c.kind == composeMessage {
			c.mode = nextMode(c.mode)
		}
		return nil
	case ActComposeContext: // §4.1: the row selected under the window, as a chip
		if c.kind != composeMessage {
			return nil
		}
		ch, ok := contextChip{}, false
		if p := m.rd.top(); p != nil { // a page open under the window: its own item
			ch, ok = chipOfKey(p.key) // a page's key: its prefix alone names it
		}
		if !ok {
			ch, ok = chipOf(m.ui.focus, m.selectedItem(m.ui.focus).Key)
		}
		if !ok {
			m.ui.flash, m.ui.flashErr = "no row to attach: select a PR, a task, an ask, a thread or an agent under the window", true
			return nil
		}
		c.setChip(&ch)
		m.layoutCompose()
		return nil
	case ActClose:
		_, _, inText := c.area.selection()
		_, _, inTo := c.to.selection()
		if inText || inTo { // Esc first clears a selection, in either field (the person, reviewer-codex)
			c.area.unmark()
			c.to.unmark()
			return nil
		}
		if _, ok := m.chatCardRect(c); ok { // then folds the card, and closes the window after
			c.chat.cardShut = true
			m.layoutCompose()
			return nil
		}
		m.closeCompose()
		return nil
	}
	if c.chat != nil && (k.Code == keyPgUp || k.Code == keyPgDn) { // the chat's PgUp and PgDn scroll its thread (busmon-future §8.1)
		dir := 1
		if k.Code == keyPgUp {
			dir = -1
		}
		m.chatScroll(c, dir)
		return nil
	}
	// End: the thread to its newest message too (T§10); the cursor moves below
	m.chatLatest(c, k)
	if k == (Key{Code: keyDown}) && c.area.value() == "" {
		if cmd, ok := m.chatCardGo(c); ok {
			return cmd
		}
	}
	if m.chatRecall(c, field, k) {
		m.layoutCompose()
		return nil
	}
	rs := field.prepare(width) // the rows the cursor moves on: wrapped once per change
	switch k.Code {            // a move with Shift extends the selection from where it began; without, it ends it
	case keyLeft, keyRight, keyUp, keyDown, keyHome, keyEnd, keyPgUp, keyPgDn:
		if k.Shift && !field.mark {
			field.anchor, field.mark = field.cur, true
		} else if !k.Shift {
			field.unmark()
		}
		field.endRun() // a move ends a run of typing or deleting
	}
	switch {
	case k.Code == keyEnter, k.Code == keyCtrlJ, k.Code == keyRune: // a rune marked Alt too: a dead key's or AltGr's character (compose-dead-keys); Alt+Enter and Ctrl+J a new line (K4)
		s, kind := "\n", "" // a line break is a step of its own
		if k.Code == keyRune {
			s, kind = string(k.Rune), "type"
		}
		if _, _, sel := field.selection(); sel {
			kind = "" // typing over a selection is a step of its own
		}
		dropped := 0
		field.edit(kind, func() { dropped = field.insert(s) })
		if dropped > 0 {
			m.ui.flash, m.ui.flashErr = fmt.Sprintf("limit %d characters", field.limit), true
		}
		c.pick = 0
	case k.Code == keyBackspace && field == &c.area && c.chip != nil && c.chip.card != "" && field.value() == "": // §7: a card's chip goes on an empty input
		c.setChip(nil)
	case k.Code == keyBackspace && field == &c.area && c.chip != nil && c.chip.card == "" && field.cur == 0 && !field.mark: // §4.1: the chip goes
		c.setChip(nil)
	case k.Code == keyBackspace:
		field.edit(deleteKind(field), func() { field.backspace(rs) })
		c.pick = 0
	case k.Code == keyDelete:
		field.edit(deleteKind(field), func() { field.del(rs) })
	case k.Code == keyLeft:
		field.left(rs)
	case k.Code == keyRight:
		field.right(rs)
	case k.Code == keyUp:
		field.vertical(rs, -1)
	case k.Code == keyDown:
		field.vertical(rs, 1)
	case k.Code == keyHome:
		field.home(rs)
	case k.Code == keyEnd:
		field.end(rs)
	case k.Code == keyPgUp: // a page of the window's rows
		_, tr := m.composeRects()
		field.vertical(rs, -max(1, tr.H))
	case k.Code == keyPgDn:
		_, tr := m.composeRects()
		field.vertical(rs, max(1, tr.H))
	}
	m.layoutCompose()
	return nil
}

// deleteKind is a Backspace or Del's step: one of a run of deletions, or
// its own when it removes a selection.
func deleteKind(t *textArea) string {
	if _, _, sel := t.selection(); sel {
		return ""
	}
	return "delete"
}

// pasteCompose cuts a paste to what the limit leaves and gives it to the
// text, which takes the keyboard, or to the agent selector's filter while it is
// open (its first line only). A paste is one step of the history, whatever its length
// (compose-undo).
func (m *Model) pasteCompose(s string) {
	s = pasteBreaks(s)
	c := m.ui.compose
	c.at = nil // a paste never opens the popup, nor types into its query
	if c.focus == chatPick {
		m.chatPickPaste(c, s)
		return
	}
	m.chatToInput(c)
	n := 0
	c.area.edit("", func() { n = c.area.insertPaste(s) })
	if n > 0 {
		m.ui.flash, m.ui.flashErr = fmt.Sprintf("limit %d characters: %d dropped from the paste", c.area.limit, n), true
	}
	m.layoutCompose()
}

// chatPickFromText is Ctrl+A (and the @ popup's Tab on an agent's prefix):
// the agent selector, a text that is only "@prefix" taken out as its
// filter; any other text stays the draft.
func (m *Model) chatPickFromText(c *composeState) {
	seed := ""
	if t := c.area.value(); len(recipientCompletions(t, m.names(m.ui.showAll))) > 0 {
		seed = t
		c.area.set("")
	}
	m.chatPickOpen(c, seed)
}

// composeSend sends the window's text through the one send path, or answers
// its question.
func (m *Model) composeSend() tea.Cmd {
	c := m.ui.compose
	body := normalizeCompose(c.area.value())
	if c.kind == composeIdea {
		return m.sendIdeaCompose(c)
	}
	if c.kind == composeMemory {
		return m.sendMemoryCompose(c)
	}
	if c.kind == composeAnswer {
		if body == "" {
			m.ui.flash, m.ui.flashErr = "nothing to send", true
			return nil
		}
		if c.orphan {
			m.answerToMessage(c)
			return nil
		}
		// The question may have moved to a replacing ask (ask --replace):
		// follow it as the bus does, while it is unchanged.
		a, _, ok := followAsk(m.snap.asks, c.askID, c.qid)
		if ok {
			a = m.withLocalAnswers(a)
		}
		for _, q := range a.Questions {
			if ok && q.ID == c.qid && q.Answer == nil {
				if a.ID != c.askID { // the text now answers the new ask: its draft follows
					delete(m.ui.askDrafts, c.askID+"|"+c.qid)
					c.askID = a.ID
				}
				if m.pauseGate("answer|"+c.askID+"|"+c.qid+"|"+body, pauseRetry{kind: retryCompose}) {
					return nil
				}
				key := a.ID + "|" + q.ID
				if m.rd.sending[key] {
					return nil
				}
				m.rd.sending[key] = true
				return m.answerCmd(a, q, "", body)
			}
		}
		c.orphan = true
		m.ui.flash, m.ui.flashErr = "this question changed or closed: your text is kept; send again to make it a message to "+c.agent, true
		return nil
	}
	if cmd, ok := m.chatAnswer(c, body); ok { // §8.4: the chat agent's pending question
		return cmd
	}
	if body == "/"+hideOlderCmd { // the command, typed in the chat: never a message
		c.area.set("")
		m.hideOlder()
		return nil
	}
	tgt := c.recipient()
	if tgt == "" && c.mode != "" { // §4.2: a question or a note goes to master unless named
		tgt = "master"
	}
	if tgt != "" && body != "" && m.pauseGate(draftKey(tgt, body), pauseRetry{kind: retryCompose}) {
		return nil
	}
	ctx := ""
	if c.chip != nil {
		ctx = c.chip.ctx
	}
	ch := c.chat
	if ch == nil || ch.agent != tgt || c.direct {
		return m.sendCopy(tgt, body, tgt != "", true, c.mode, ctx, c.copyTo)
	}
	cmd := m.sendRef(tgt, body, true, true, c.mode, ctx, c.copyTo, chatReplyRef(ch))
	if cmd != nil && m.ui.sending { // the chat stays open: the line shows at once, sending (busmon-kanban §9)
		m.chatPending(c, body)
	}
	return cmd
}

// answerToMessage turns an answer whose question changed or closed into a
// message to the agent who asked, the text kept whole, for the person to read
// and send: a typed answer is never lost.
func (m *Model) answerToMessage(c *composeState) {
	delete(m.ui.askDrafts, c.askID+"|"+c.qid)
	m.dropBeside() // one chat on the screen: this message takes its place, its draft in its slot
	earlier := !m.draftOf(c.agent).empty()
	if earlier { // the window now owns the agent's slot: its earlier draft opens next (another agent's stays in its own)
		m.ui.heldDrafts = append([]composeDraft{m.draftOf(c.agent)}, m.ui.heldDrafts...)
		delete(m.ui.drafts, c.agent)
	}
	m.ui.compose = &composeState{kind: composeMessage, to: newField("@"+c.agent, 64), area: newField(c.area.value(), bus.CmdMaxRunes), direct: true, slot: c.agent}
	m.ui.askDraft, m.ui.broadcastDraft = "", ""
	m.layoutCompose()
	m.ui.flash, m.ui.flashErr = "now a message to "+c.agent+": send it when ready", false
	if earlier {
		m.ui.flash += "; your earlier draft is kept and opens next"
	}
}

// composeBox is where a click is one in the text: in the chat its whole box as
// drawn, the prompt and the borders too (drawComposerBox; none above or under in a
// pane too short for them).
func (m *Model) composeBox(c *composeState) Rect {
	_, tr := m.composeRects()
	if c.kind != composeMessage {
		return tr
	}
	f, _, ruleY, in := m.chatZones(c)
	box := Rect{f.X + 2, in.Y, max(1, f.W-4), in.H}
	if ruleY >= 0 {
		box.Y, box.H = box.Y-1, box.H+2
	}
	return box
}

// composeClick: on the recipient row it focuses the field, in the text's box it
// focuses the text and moves the cursor there; a click outside the window closes
// it (the draft kept).
func (m *Model) composeClick(x, y int) tea.Cmd {
	c := m.ui.compose
	if c.kind == composeMessage && m.chatCloseHit(x, y) {
		m.closeChat()
		return nil
	}
	if c.focus != chatPick { // the agent selector covers the thread and takes its own clicks
		if cmd, ok := m.chatCardClick(c, x, y); ok {
			return cmd
		}
	}
	f, tr := m.composeRects()
	row := c.kind == composeMessage && f.contains(x, y) && !tr.contains(x, y) && m.chatRowAt(c, y) >= 0
	switch {
	case !f.contains(x, y):
		m.closeCompose()
	case m.chatNewHit(x, y): // "↓ N new": the newest message, follow on (chat-v3-plan §5)
		c.chat.bottom()
		m.layoutCompose()
	case c.kind == composeMessage && y >= f.Y+f.H-1-m.chatFootN() && y < f.Y+f.H-1: // the chat's footer rows: a hint is a button
		_, hits := m.chatFootRows(f.W - 4)
		row := y - (f.Y + f.H - 1 - m.chatFootN())
		for _, h := range hits {
			if h.row == row && x >= f.X+2+h.x && x < f.X+2+h.x+h.w {
				if c.at != nil {
					return m.composeFileKey(h.act, Key{})
				}
				if c.focus != chatCompose { // History's or Decision's own keys (chat-v3-plan §2.2)
					return m.chatStateKey(h.act, Key{})
				}
				return m.composeKey(h.act, Key{})
			}
		}
	case y == f.Y+f.H-2: // the hint row: a hint is a button
		counter := fmt.Sprintf("%d / %d", utf8.RuneCountInString(c.area.value()), c.area.limit)
		if c.at != nil {
			counter, _ = c.at.atFootRight()
			counter = atFit(counter, (f.W-4)/2)
		}
		_, hits := m.composeFoot(max(0, f.W-4-Width(counter)-1))
		for _, h := range hits {
			if x >= f.X+2+h.x && x < f.X+2+h.x+h.w {
				if c.at != nil { // the popup's hints are its keys
					return m.composeFileKey(h.act, Key{})
				}
				return m.composeKey(h.act, Key{})
			}
		}
	case m.chipRemoveAt(c, x, y): // §7: the card chip's ✕
		c.setChip(nil)
		m.layoutCompose()
	case row: // a message: History, a long one unfolded (chat-v3-plan §2.2)
		cmd, _ := m.chatClickRow(c, y)
		return cmd
	case y == f.Y+1 && c.kind == composeMessage: // the header: the agent selector (Q3)
		m.chatPickOpen(c, "")
	case m.composeBox(c).contains(x, y): // the keyboard is the text's again, whatever had it: what is typed next, Enter too, is the message's
		// The cursor first: on the rows drawn, before the layout changes.
		c.area.clickAt(tr.W, clamp(x-tr.X, 0, tr.W-1), clamp(y-tr.Y, 0, tr.H-1))
		switch c.focus {
		case chatPick: // the agent unchanged
			m.chatPickClose(c)
		case chatHistory, chatDecision: // nothing sent
			m.chatLeaveStates(c)
			m.chatLayout(c)
		}
	}
	return nil
}

// kindWord is the message's kind after its recipient: a question or a
// note with no recipient goes to master (composeSend).
func (m *Model) kindWord(c *composeState) (string, Role) {
	switch r := c.recipient(); {
	case r == "" && c.mode != "":
		return modeWord(c.mode) + " to master", RoleAttention
	case r == "":
		return "broadcast", RoleAttention
	case r == "all" || m.snap.agents[r] != nil:
		if c.mode != "" { // §4.2: the row says what is sent
			return modeWord(c.mode), RoleAttention
		}
		return "directive", RoleMuted
	default:
		return "unknown recipient", RoleAttention
	}
}

// drawCompose draws the window over the screen: its frame, the question (an
// answer) or the kind's note, the text, and the flash or the hints with the
// counter. A message is the chat's pane (chat.go).
func (m Model) drawCompose(g *grid) {
	c := m.ui.compose
	if c.kind == composeMessage {
		m.drawChat(g, c)
		return
	}
	f, tr := m.composeRects()
	if f.W < 12 || f.H < 5 {
		return
	}
	for y := f.Y; y < f.Y+f.H; y++ { // the window covers what is under it
		drawLine(g, f.X, y, f.W, nil, false)
	}
	title := "Compose"
	switch c.kind {
	case composeAnswer:
		title = "Answer " + GlyphNone + " " + Preview(c.agent)
	case composeIdea:
		title = "New idea " + GlyphNone + " to discuss"
	case composeMemory:
		title = "Remember " + GlyphNone + " your own words"
	}
	rows := c.area.rowsAt(tr.W)
	drawFrame(g, f.X, f.Y, f.W, f.H, Frame{Title: Line{{Text: title, Role: RoleText}}, Focused: true, Hue: panelHue[PanelActivity],
		Scroll: ScrollState{Total: len(rows), Top: c.area.top, Visible: tr.H}})
	iw := f.W - 4
	switch c.kind {
	case composeIdea:
		drawLine(g, f.X+2, f.Y+1, iw, Line{{Text: "the first line is its title, the rest what it is", Role: RoleMuted}}, false)
	case composeMemory:
		drawLine(g, f.X+2, f.Y+1, iw, Line{{Text: "first line: topic type importance (keep-both or supersedes=<id> for a second decision); then your words", Role: RoleMuted}}, false)
	default:
		drawLine(g, f.X+2, f.Y+1, iw, Line{{Text: "Answer to ", Role: RoleMuted}, {Text: Preview(c.header), Role: RoleAccent}}, false)
	}
	m.drawComposeInput(g, c, tr)
	m.drawAtPopupOf(g, c)
	m.drawComposeFootRow(g, c, f)
}

// drawComposeTo draws a message's recipient row under the frame's top: the
// field, then what the send is (directive, question, note, broadcast).
func (m Model) drawComposeTo(g *grid, c *composeState, f Rect) {
	iw := f.W - 6 // the chat's ✕ has the row's end (chat_close.go)
	word, role := m.kindWord(c)
	tail := Line{{Text: " " + GlyphNone + " ", Role: RoleMuted}, {Text: word, Role: role}}
	fw := max(10, iw-tail.Width()-4)
	to := Line{{Text: "to: ", Role: RoleMuted}}
	switch {
	case c.to.value() == "":
		to = append(to, Seg{Text: "a broadcast: Ctrl+A or a click here picks an agent", Role: RoleMuted})
	default:
		to = append(to, Seg{Text: Preview(c.to.value()), Role: RoleText})
	}
	drawLine(g, f.X+2, f.Y+1, fw+4, to, false)
	drawLine(g, f.X+2+fw+4, f.Y+1, iw-fw-4, tail, false)
}

// drawComposeInput draws the text field in tr: its chip first, the
// placeholder when empty, the @ popup over it.
func (m Model) drawComposeInput(g *grid, c *composeState, tr Rect) {
	var placeholder string // each kind's own; the chat's footer says its keys (chat-ui-v2-plan C4)
	switch c.kind {
	case composeMessage: // chat-ui-v2-plan C4 (T§8): the mode and the agent; the footer says the keys
		placeholder = "Send a " + modeWord(c.mode)
		if r := c.recipient(); r != "" {
			placeholder += " to @" + Preview(r)
		}
		placeholder += GlyphEllipsis
	case composeAnswer:
		placeholder = "your answer " + GlyphNone + " Ctrl+S: send"
	case composeIdea:
		placeholder = "its title, then what it is " + GlyphNone + " Ctrl+S: add"
	case composeMemory:
		placeholder = "topic type importance, then your words " + GlyphNone + " Ctrl+S: remember"
	}
	on := m.chatInputOn(c) // the cursor is where the keys go (busmon-chat-ease §2); every other window has them
	for i, l := range c.area.lines(tr.W, tr.H, on, placeholder) {
		if !on { // the draft stays readable, dim
			for j := range l {
				l[j].Role = RoleDim
			}
		}
		if i == 0 && c.chip != nil && c.chip.card == "" && c.area.top == 0 { // §4.1: the chip leads the text's first line
			l = append(Line{{Text: Preview(c.chip.label), Role: RoleAccent, Bold: true}, {Text: " ", Role: RoleText}}, l...)
		}
		drawLine(g, tr.X, tr.Y+i, tr.W, l, false)
	}
}

// drawAtPopupOf draws c's @ completion popup, if open: after the input and
// anything drawn over it (the chat composer's background), so nothing of
// theirs lands on it.
func (m Model) drawAtPopupOf(g *grid, c *composeState) {
	if c.at != nil {
		m.drawAtPopup(g)
	}
}

// drawComposeFootRow draws the hints (or the flash) and the counter on the
// frame's last inner row.
func (m Model) drawComposeFootRow(g *grid, c *composeState, f Rect) {
	iw := f.W - 4
	if c.kind == composeMessage { // the chat's footer, one row or two (chat-ui-v2-plan C4)
		rows, _ := m.chatFootRows(iw)
		m.escHint(rows)
		for i, l := range rows {
			drawLine(g, f.X+2, f.Y+f.H-1-len(rows)+i, iw, l, false)
		}
		return
	}
	counter, warn := composeCounter(c.area.value(), c.area.limit) // §4.4: lines; the runes only from 90 % of the limit
	crole := RoleMuted
	if warn {
		crole = RoleAttention
	}
	if c.at != nil { // the popup's footer: its state or its count (§4.3)
		counter, crole = c.at.atFootRight()
		counter = atFit(counter, iw/2)
	}
	foot, _ := m.composeFoot(max(0, iw-Width(counter)-1))
	foot = append(foot, Seg{Text: strings.Repeat(" ", max(1, iw-foot.Width()-Width(counter)))}, Seg{Text: counter, Role: crole})
	drawLine(g, f.X+2, f.Y+f.H-2, iw, foot, false)
}

// footHit is a hint's cells on the compose window's last row: a click there
// does its key (the person: Ctrl+S send is a button).
type footHit struct {
	x, w int // from the row's first cell
	act  Action
	row  int // the chat footer's row, from its first (chatFootRows)
}

// composeFoot is the window's hint row in w cells (or the flash), and where
// each hint that fits sits.
func (m Model) composeFoot(w int) (Line, []footHit) {
	c := m.ui.compose
	if m.ui.flash != "" {
		role := RoleOK
		if m.ui.flashErr {
			role = RoleError
		}
		return FitLine(Line{{Text: m.ui.flash, Role: role}}, w), nil
	}
	if h := c.footHint(); h != "" { // keys arriving as a paste (compose_enter.go)
		return FitLine(Line{{Text: h, Role: RoleDim}}, w), nil
	}
	var foot Line
	var hits []footHit
	for _, h := range m.composeHints() {
		if len(foot) > 0 {
			foot = append(foot, Seg{Text: "   "})
		}
		x := foot.Width()
		foot = append(foot, Seg{Text: h.keys, Role: RoleAccent, Bold: true}, Seg{Text: " " + h.word, Role: RoleMuted})
		if foot.Width() <= w && h.act != ActNone {
			hits = append(hits, footHit{x: x, w: foot.Width() - x, act: h.act})
		}
	}
	return FitLine(foot, w), hits
}

// composeHint is one hint of the window's footer: its keys, its word, what
// a click on it does (ActNone: nothing, the text area's own key).
type composeHint struct {
	keys, word string
	act        Action
}

// composeHints are the footer's hints, from the binding table: the @
// popup's while it is open, the recipient's keys only in a message.
func (m Model) composeHints() []composeHint {
	c := m.ui.compose
	mode := chatMode(c) // the chat's state names only its own keys (chat-v3-plan §2.2)
	if c.at != nil {
		mode = ModeComposeFile
	}
	var hs []composeHint
	for _, b := range bindings(mode) {
		if b.Hint == "" || b.Act == ActChat && !m.closeHintOn(c) || ((b.Act == ActChatNext || b.Act == ActChatPrev || b.Act == ActChatPick) && c.kind != composeMessage) {
			continue
		}
		if b.Act == ActChatReview && (c.kind != composeMessage || c.chat == nil || len(m.chatItems(c.chat)) == 0) {
			continue
		}
		word := b.Hint
		if b.Act == ActClose && mode == ModeCompose && c.kind == composeMessage {
			word = m.chatEscWord()
		}
		if w := m.atHint(b.Act); w != "" {
			word = w
		}
		hs = append(hs, composeHint{keys: b.Keys, word: word, act: b.Act})
	}
	return hs
}

// keyCap is a key as the chat's footer writes it: its first letter upper
// case (enter Enter, tab Tab, esc Esc; Ctrl+S as it is). A one-letter key
// is the letter pressed: Decision's o is not O.
func keyCap(keys string) string {
	if len(keys) < 2 || keys[0] < 'a' || keys[0] > 'z' {
		return keys
	}
	return strings.ToUpper(keys[:1]) + keys[1:]
}

// Esc's hint in Compose: what it does to the chat (chatEscWord), or escFold while
// the card is drawn, which Esc folds first. The word is written in the other's
// cells, so the footer's rows, which the card's room is measured from, do not depend
// on it.
const escClose, escFold = "close", "fold"

// escHint writes Esc's hint in the drawn footer's rows. It is not
// composeHints' to say: the card is laid out from the footer's height.
func (m Model) escHint(rows []Line) {
	c := m.chatState()
	if chatMode(c) != ModeCompose || c.at != nil {
		return
	}
	if _, ok := m.chatCardRect(c); !ok {
		return
	}
	word := m.chatEscWord()
	for _, l := range rows {
		for i := 1; i < len(l); i++ {
			if rest, ok := strings.CutPrefix(l[i].Text, " "+word); ok && l[i-1].Text == "Esc" { // rest: the gap after it, FitLine's
				l[i].Text = " " + Fit(escFold, Width(word)) + rest
			}
		}
	}
}

// chatFootRows is the chat's footer in w cells (chat-ui-v2-plan C4, T§9):
// its hints, keys in bold accent and words muted, on one row or, when they
// do not fit, on as many as they need rather than cut (a narrow terminal
// takes three); the counter at the last row's end. A
// flash or a paste's hint takes one row. The rows stop at the pane's room,
// under its top border, the header's row and its rule and one text row
// (foureyes, C4 r2; the rule since C1): what is left is folded into "…" on the last row; no room, no footer.
func (m Model) chatFootRows(w int) ([]Line, []footHit) {
	c := m.chatState()
	if c == nil { // another kind of window: its own hints
		c = m.ui.compose
	}
	hints, typing := m.composeHints, m.ui.compose == c
	if !typing {
		hints = besideHints
	}
	room := m.chatPane().H - 5 // the top and bottom borders, the header's row and its rule, one text row
	if room < 1 {
		return nil, nil
	}
	counter, warn := composeCounter(c.area.value(), c.area.limit) // §4.4: lines; the runes only from 90 % of the limit
	crole := RoleMuted
	if warn {
		crole = RoleAttention
	}
	if c.at != nil { // the popup's footer: its state or its count (§4.3)
		counter, crole = c.at.atFootRight()
		counter = atFit(counter, w/2)
	}
	end := func(l Line) Line {
		l = FitLine(l, max(0, w-Width(counter)-1))
		return append(l, Seg{Text: strings.Repeat(" ", max(1, w-l.Width()-Width(counter)))}, Seg{Text: counter, Role: crole})
	}
	if typing && (m.ui.flash != "" || c.footHint() != "") {
		l, _ := m.composeFoot(max(0, w-Width(counter)-1))
		return []Line{end(l)}, nil
	}
	rows := []Line{{}}
	var hits []footHit
	for _, h := range hints() {
		hint := Line{{Text: keyCap(h.keys), Role: RoleAccent, Bold: true}, {Text: " " + h.word, Role: RoleMuted}}
		cur := rows[len(rows)-1]
		if len(cur) > 0 && cur.Width()+3+hint.Width() > w { // a new row: every hint stays whole (T§9)
			rows, cur = append(rows, Line{}), Line{}
		}
		if len(cur) > 0 {
			cur = append(cur, Seg{Text: "   "})
		}
		x := cur.Width()
		cur = append(cur, hint...)
		if cur.Width() <= w && h.act != ActNone {
			hits = append(hits, footHit{x: x, w: hint.Width(), act: h.act, row: len(rows) - 1})
		}
		rows[len(rows)-1] = cur
	}
	if last := rows[len(rows)-1]; last.Width()+1+Width(counter) > w {
		rows = append(rows, Line{})
	}
	if len(rows) > room { // no room for them all: the last row kept says more are hidden
		rows = rows[:room]
		rows[room-1] = append(rows[room-1], Seg{Text: " " + GlyphEllipsis, Role: RoleMuted})
	}
	for i := range rows[:len(rows)-1] {
		rows[i] = FitLine(rows[i], w)
	}
	rows[len(rows)-1] = end(rows[len(rows)-1])
	kept := hits[:0] // a hint is clicked only where it is drawn whole
	for _, h := range hits {
		if h.row < len(rows)-1 || h.row == len(rows)-1 && h.x+h.w <= w-Width(counter)-1 {
			kept = append(kept, h)
		}
	}
	return rows, kept
}
