package main

import (
	"cmp"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	tea "charm.land/bubbletea/v2"

	"github.com/netbja/agent-bus-monitor/bus"
)

// The answers of the window m opens on a merge (ui-merge-y, merge-enter, merge-box §4.3,
// §5). Enter presses the button selected, the arrows select one; y or a click on Merge
// says yes; n, esc, Cancel and a click outside close it; F reads the code; m, which opens
// it, is no answer. A guardrail change has a field in Merge's place: its word, then
// Enter, and a letter goes to it. It is the person's consent, so a yes counts only when:
//   - it is a press: not a paste, marked by the terminal or not (keys within deferDelay
//     of each other, or already waiting: mergeMark), nor a repeat the terminal reports;
//   - the screen drawn now shows all it is about, each warning and button whole;
//   - the live queue, read a short while ago, still has the PR at that head, mergeable;
//   - no warning came or changed in the last mergeWarnHold.
//
// What agentbus merge approved checks is unchanged.

const (
	mergeButton  = "Merge"
	readButton   = "Read the code"
	cancelButton = "Cancel"
	// mergePasteNote is said when a y or an Enter did not count.
	mergePasteNote     = "keys came as a paste: press y or enter alone to merge"
	mergeWordPasteNote = "keys came as a paste: press enter alone to merge"
	mergeWordNote      = "type guardrail to merge (yes is not enough), esc to cancel"
	// mergeChangedNote is said when a warning came or changed while it was open, and
	// mergeWarnHold how long no yes counts then.
	mergeChangedNote = "this changed: read it, then answer"
	mergeWarnHold    = 500 * time.Millisecond
	// mergeAfter is how long after a y or an Enter the keys that end a habit or a held one
	// (y, e, s, Enter) are dropped, each dropped one starting it again: a
	// keyboard repeats a held key after up to 660 ms. Without it they would
	// reach the page, or the next card, behind the box.
	mergeAfter = 700 * time.Millisecond
)

// mergeYTick is an input's mark: sent back deferDelay after it, it ends a y's or an
// Enter's short wait. A key that was already waiting comes before it, however slow the
// machine or a drawing is; the time between two keys does not say that.
type mergeYTick struct{ seq int }

// mergeMark sends the last input's mark, once for each (Update).
func (m *Model) mergeMark() tea.Cmd {
	d := m.ui.merge
	if d == nil || !d.behind {
		return nil
	}
	m.ui.deferSeq++
	seq := m.ui.deferSeq
	d.behind, d.mark = false, seq
	return tea.Tick(deferDelay, func(time.Time) tea.Msg { return mergeYTick{seq} })
}

// gotInput notes an input on the question, and says whether it came with the one before.
func (d *mergeDialog) gotInput() (pasted bool) {
	at := inputClock()
	pasted = at.Sub(d.last) < deferDelay || d.behind || d.mark != 0
	d.last, d.undrawn, d.behind, d.mark = at, true, true, 0
	return pasted
}

// mergeDrawn: the screen drawn now shows the question, every row that stays and every
// button, whole. Read from the cells, so a clipped window, a terminal too small and
// anything drawn over it all count.
func (m *Model) mergeDrawn() bool {
	l := m.mergeLayoutOf()
	if !l.fits || l.box.X < 0 || l.box.Y < 0 || l.box.X+l.box.W > m.width || l.box.Y+l.box.H >= m.height {
		return false
	}
	now, want := m.grid(), newGrid(m.width, m.height)
	m.drawMergeBox(want, l)
	same := func(y, w int) bool {
		for x := l.box.X; x < l.box.X+w; x++ {
			if a, b := now.at(x, y), want.at(x, y); a.text != b.text || a.cont != b.cont {
				return false
			}
		}
		return true
	}
	if !same(l.box.Y, mergePadX+Width(l.question)) {
		return false
	}
	for i, r := range l.rows {
		if r.drop == rowStays && !same(l.box.Y+1+i, l.box.W) {
			return false
		}
	}
	return true
}

// textIn is what the grid draws in the one row r, "" when r leaves it.
func (g *grid) textIn(r Rect) string {
	if r.X < 0 || r.Y < 0 || r.X+r.W > g.w || r.Y >= g.h {
		return ""
	}
	var sb strings.Builder
	for x := r.X; x < r.X+r.W; x++ {
		if c := g.at(x, r.Y); !c.cont {
			sb.WriteString(c.text)
		}
	}
	return sb.String()
}

// mergeQuestionKey is a key on the question of a merge.
func (m *Model) mergeQuestionKey(k Key, repeat bool) tea.Cmd {
	d := m.ui.merge
	pasted := d.gotInput()
	if !pasted { // the rest of a paste leaves what was said of it
		d.note = ""
	}
	if d.wait != 0 { // something came while a yes or an Enter waited: both are a paste's
		d.wait, pasted = 0, true
		d.note = d.pasteNote()
	}
	field := d.word && d.sel == btnMerge
	switch {
	case k.Code == keyLeft, k.Code == keyRight:
		bs := d.buttons()
		by := 1
		if k.Code == keyLeft {
			by = -1
		}
		d.sel = bs[clamp(slices.Index(bs, d.sel)+by, 0, len(bs)-1)]
		if !pasted { // no paste holds an arrow: this one starts none
			d.last, d.undrawn, d.behind = time.Time{}, false, false
		}
	case k.Code == keyEnter:
		return m.mergePress(d.sel, repeat, pasted)
	case k.Code == keyBackspace && field:
		if _, n := utf8.DecodeLastRuneInString(d.typed); n > 0 {
			d.typed = d.typed[:len(d.typed)-n]
		}
	case k.Code != keyRune:
	case field, d.word && unicode.IsLower(k.Rune):
		d.sel = btnMerge
		if t := d.typed + string(k.Rune); Width(t) <= mergeTypedMax {
			d.typed = t
		}
	case k.Rune == 'F' && !d.onPage && !pasted:
		return m.mergeRead()
	case d.word:
	case k.Rune == 'y', k.Rune == 'Y':
		return m.mergePress(btnMerge, repeat, pasted)
	case (k.Rune == 'n' || k.Rune == 'N') && !pasted:
		m.ui.merge = nil
	}
	return nil
}

// pasteNote is said when a y or an Enter did not count.
func (d *mergeDialog) pasteNote() string {
	if d.word {
		return mergeWordPasteNote
	}
	return mergePasteNote
}

// mergePress is y, or Enter on the button b: it acts after a short wait, when nothing
// came behind it. Judged at the press, and again when it acts.
func (m *Model) mergePress(b mergeBtn, repeat, pasted bool) tea.Cmd {
	d := m.ui.merge
	switch {
	case repeat:
		return nil
	case b == btnMerge && d.word && !d.wordWhole():
		d.note = mergeWordNote
		return nil
	case pasted:
		d.note = d.pasteNote()
		return nil
	case !m.mergeDrawn(), b == btnMerge && m.mergeHolds():
		return nil
	}
	mark := m.mergeMark()
	d.wait, d.waitBtn, d.note = d.mark, b, ""
	return mark
}

// mergeHolds: a warning came or changed too short a while ago for a yes to be about it,
// and the last row says so. One that can no longer be given is not held: it says why.
func (m *Model) mergeHolds() bool {
	d := m.ui.merge
	if d.warnedAt.IsZero() || inputClock().Sub(d.warnedAt) >= mergeWarnHold || m.mergeNo(d.it) != "" {
		return false
	}
	d.note = mergeChangedNote
	return true
}

// mergeNo is why no yes to it can be given now, "" when one can.
func (m *Model) mergeNo(it bus.MergeItem) string {
	return cmp.Or(m.yesRefusal(it), m.mergeRefusal(), m.mergeStale(it), m.mergeQueueOld())
}

// mergeDrew is the end of a drawing (View): a key already waiting behind the last
// one is read right after it, so the time between the two counts from here. A
// drawing that takes longer than deferDelay made them two presses.
func (m Model) mergeDrew() {
	if d := m.ui.merge; d != nil && d.undrawn {
		d.last, d.undrawn = inputClock(), false
	}
	if d := m.ui.merge; d != nil && d.warnUndrn {
		d.warnedAt, d.warnUndrn = inputClock(), false
	}
}

// mergePaste is a paste, or its start, while the box is open: a y or an Enter
// that waits was its first key.
func (m *Model) mergePaste() {
	if d := m.ui.merge; d != nil {
		d.gotInput()
		d.wait = 0
	}
}

// gotMergeYTick: nothing came after the input; a y or an Enter was a press.
func (m *Model) gotMergeYTick(seq int) tea.Cmd {
	d := m.ui.merge
	if d == nil || d.mark != seq {
		return nil
	}
	d.mark = 0
	if d.wait != seq {
		return nil
	}
	d.wait = 0
	return m.mergeAct(d.waitBtn)
}

// mergeAct does what the button b says. The keys of a habit are dropped once the window
// has closed.
func (m *Model) mergeAct(b mergeBtn) tea.Cmd {
	var cmd tea.Cmd
	switch b {
	case btnMerge:
		cmd = m.mergeConfirm()
	case btnRead:
		cmd = m.mergeRead()
	case btnCancel:
		m.ui.merge = nil
	}
	if m.ui.merge == nil {
		m.ui.mergeDone = inputClock()
	}
	return cmd
}

// mergeConfirm is the person's yes, by y, by Enter or by a click: only what the screen
// draws now is answered. On the Board the selection then goes to the next PR that waits
// for one; it opens with its own m.
func (m *Model) mergeConfirm() tea.Cmd {
	d := m.ui.merge
	if d.word && !d.wordWhole() || !m.mergeDrawn() || m.mergeHolds() {
		return nil
	}
	if why := m.mergeNo(d.it); why != "" {
		m.ui.merge = nil
		m.ui.flash, m.ui.flashErr = why, true
		return nil
	}
	next := m.cardsAfter(d.card)
	cmd := m.sendMergeWord(d.it, d.word)
	if i := slices.IndexFunc(next, m.mergeCardWaits); cmd != nil && i >= 0 {
		m.ui.now.moved = true // the pane follows it
		m.selectCardKey(next[i])
	}
	return cmd
}

// cardsAfter are the Board's cards as it shows them, from the one after key round to key
// itself; none when key is not there.
func (m *Model) cardsAfter(key string) []string {
	var keys []string
	b := m.boardShown(parseBoardFilter(m.ui.now.filter))
	for _, c := range boardColsOf(m.ui.now.done) {
		for _, it := range b.Cols[c] {
			for _, card := range it.Cards {
				keys = append(keys, card.Row.Key)
			}
		}
	}
	i := slices.Index(keys, key)
	if i < 0 {
		return nil
	}
	return slices.Concat(keys[i+1:], keys[:i+1])
}

// mergeCardWaits: m on the card keyed key asks for a yes.
func (m *Model) mergeCardWaits(key string) bool {
	r, ok := m.nowRowByKey(key)
	return ok && slices.ContainsFunc(r.Records, func(rec nowRecord) bool { return rec.Kind == "merge" && rec.mergeable && rec.yes != yesWith })
}

// mergeClick is a left click while the window is open: a button, or the word's field,
// else outside is no. p's picker takes no click.
func (m *Model) mergeClick(x, y int) tea.Cmd {
	d := m.ui.merge
	if d.problem {
		return nil
	}
	d.wait = 0
	l := m.mergeLayoutOf()
	if !l.box.contains(x, y) {
		m.ui.merge = nil
		return nil
	}
	b, ok := l.at(x, y)
	switch {
	case !ok || !m.mergeDrawn():
	case b == btnMerge && d.word:
		d.sel, d.note = b, ""
	default:
		return m.mergeAct(b)
	}
	return nil
}

// afterMergeY says whether k is dropped: the rest of a held y or Enter, or of a
// yes and Enter typed by habit. Any other key acts, and ends it.
func (m *Model) afterMergeY(k Key) bool {
	if m.ui.mergeDone.IsZero() {
		return false
	}
	at := inputClock()
	tail := k.Code == keyEnter || k.Code == keyRune && strings.ContainsRune("yYeEsS", k.Rune)
	if !tail || at.Sub(m.ui.mergeDone) > mergeAfter {
		m.ui.mergeDone = time.Time{}
		return false
	}
	m.ui.mergeDone = at
	return true
}

// mergeLive is the live queue's row of the PR the box names, at its head: two
// PRs may have one head.
func (m *Model) mergeLive(it bus.MergeItem) (bus.MergeItem, bool) {
	for _, rows := range [][]bus.MergeItem{m.snap.mergeQ.Items, m.snap.mergeQ.Blocked} {
		for _, live := range rows {
			if live.Number == it.Number && live.Head == it.Head {
				return live, true
			}
		}
	}
	return bus.MergeItem{}, false
}

// mergeStale is why the open box can no longer be answered, "" when it can:
// the live queue must have its PR at its head, mergeable.
func (m *Model) mergeStale(it bus.MergeItem) string {
	live, ok := m.mergeLive(it)
	if ok && live.Mergeable {
		return ""
	}
	why := "it left the queue, or its head moved"
	if ok {
		why = cmp.Or(firstReason(live), "not mergeable")
	}
	return fmt.Sprintf("PR %d changed while its question was open: nothing sent (%s)", it.Number, why)
}

// syncMergeBox: the question follows its row, at its number and head. One that becomes a
// guardrail change asks the word from now on, never the other way; a warning that comes
// or changes holds the yes, one on its way included.
func (m *Model) syncMergeBox() {
	d := m.ui.merge
	if d == nil || d.problem {
		return
	}
	if live, ok := m.mergeLive(d.it); ok {
		d.it = live
		if live.GuardrailChange() && !d.word {
			d.word, d.typed = true, ""
		}
	}
	warns := m.mergeWarnings(d.it)
	if slices.ContainsFunc(warns, func(w string) bool { return !slices.Contains(d.warns, w) }) {
		d.warnedAt, d.warnUndrn, d.note = inputClock(), true, mergeChangedNote
		if d.waitBtn == btnMerge {
			d.wait = 0
		}
	}
	d.warns = warns
}
