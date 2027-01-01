package main

import (
	"cmp"
	"fmt"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/netbja/agent-bus-monitor/bus"
)

// The answers of m's box on an ordinary PR (ui-merge-y, merge-enter): y or a
// click on Merge says yes; n, esc, a click on Cancel or outside closes it; Enter
// presses the button selected, Merge as it opens, Left and Right selecting one;
// m, which opens the box, is no answer. A guardrail row keeps its typed word
// (merge_keys.go). It is the person's consent, so a yes counts only when:
//   - it is a press: not a paste, marked by the terminal or not (keys within
//     deferDelay of each other), nor a repeat the terminal reports;
//   - the screen drawn now shows the whole question and both buttons;
//   - the live queue still has the PR at that head, mergeable.
//
// What agentbus merge approved checks is unchanged.

const (
	mergeButton  = "Merge"
	cancelButton = "Cancel"
	// mergePasteNote is said when a y or an Enter did not count.
	mergePasteNote = "keys came as a paste: press y or enter alone to merge"
	// mergeAfter is how long after a y or an Enter the keys that end a habit or a held one
	// (y, e, s, Enter) are dropped, each dropped one starting it again: a
	// keyboard repeats a held key after up to 660 ms. Without it they would
	// reach the page, or the next card, behind the box.
	mergeAfter = 700 * time.Millisecond
)

// mergeYTick is the end of a y's or an Enter's short wait.
type mergeYTick struct{ seq int }

// mergeAsksY: the confirm takes y and its buttons, not a typed word.
func (d *mergeDialog) asksY() bool { return !d.problem && mergeWord(d.it) == "yes" }

// mergeQuestion is the confirm's question, in both its forms.
func mergeQuestion(it bus.MergeItem) string {
	return fmt.Sprintf("Merge PR %d (%s)?", it.Number, shortHead(it.Head))
}

// mergeButtons are the places of the question and the two buttons in the box
// at r, lines above them.
func (d *mergeDialog) mergeButtons(r Rect, above int) (question, yes, no Rect) {
	y := r.Y + 1 + above
	yw, nw := Width(buttonText(mergeButton)), Width(buttonText(cancelButton))
	return Rect{r.X + 2, y, Width(mergeQuestion(d.it)), 1}, Rect{r.X + 2, y + 2, yw, 1}, Rect{r.X + 2 + yw + 2, y + 2, nw, 1}
}

// mergeDrawn is where the buttons are when the screen drawn now shows the
// question and both of them whole: read from the cells, so a clipped box, a
// terminal too small and anything drawn over it all count.
func (m *Model) mergeDrawn() (yes, no Rect, ok bool) {
	d := m.ui.merge
	question, yes, no := d.mergeButtons(m.mergeDialogRect(), len(mergeAbove(d.it)))
	g := m.grid()
	for _, p := range []struct {
		at   Rect
		text string
	}{{question, mergeQuestion(d.it)}, {yes, buttonText(mergeButton)}, {no, buttonText(cancelButton)}} {
		if g.textIn(p.at) != p.text {
			return Rect{}, Rect{}, false
		}
	}
	return yes, no, true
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

// mergeYKey is a key on the box of an ordinary PR.
func (m *Model) mergeYKey(k Key, repeat bool) tea.Cmd {
	d, at := m.ui.merge, inputClock()
	pasted := at.Sub(d.last) < deferDelay
	d.last, d.undrawn = at, true
	if d.wait != 0 { // something came while a y or an Enter waited: both are a paste's
		d.wait, pasted, d.note = 0, true, mergePasteNote
	}
	switch {
	case k.Code == keyEscape, k.Code == keyRune && (k.Rune == 'n' || k.Rune == 'N') && !pasted:
		m.ui.merge = nil
	case k.Code == keyLeft, k.Code == keyRight:
		d.cancel = k.Code == keyRight
		if !pasted { // no paste holds an arrow: this one starts none
			d.note, d.last, d.undrawn = "", time.Time{}, false
		}
	case k.Code != keyEnter && (k.Code != keyRune || k.Rune != 'y' && k.Rune != 'Y'):
	case repeat:
	case pasted:
		d.note = mergePasteNote
	default:
		if _, _, drawn := m.mergeDrawn(); !drawn { // judged at the press, and again when it acts
			return nil
		}
		m.ui.deferSeq++
		seq := m.ui.deferSeq
		d.wait, d.waitNo, d.note = seq, k.Code == keyEnter && d.cancel, ""
		return tea.Tick(deferDelay, func(time.Time) tea.Msg { return mergeYTick{seq} })
	}
	return nil
}

// mergeDrew is the end of a drawing (View): a key already waiting behind the last
// one is read right after it, so the time between the two counts from here. A
// drawing that takes longer than deferDelay made them two presses.
func (m Model) mergeDrew() {
	if d := m.ui.merge; d != nil && d.undrawn {
		d.last, d.undrawn = inputClock(), false
	}
}

// mergePaste is a paste, or its start, while the box is open: a y or an Enter
// that waits was its first key.
func (m *Model) mergePaste() {
	if d := m.ui.merge; d != nil {
		d.wait, d.last, d.undrawn = 0, inputClock(), true
	}
}

// gotMergeYTick: nothing came after the y or the Enter, so it was a press.
func (m *Model) gotMergeYTick(seq int) tea.Cmd {
	d := m.ui.merge
	if d == nil || d.wait != seq {
		return nil
	}
	d.wait = 0
	var cmd tea.Cmd
	if d.waitNo { // Enter on Cancel
		m.ui.merge = nil
	} else {
		cmd = m.mergeConfirm()
	}
	if m.ui.merge == nil {
		m.ui.mergeDone = inputClock()
	}
	return cmd
}

// mergeConfirm is the person's yes, by y, by Enter or by a click: only what the screen
// draws now is answered.
func (m *Model) mergeConfirm() tea.Cmd {
	d := m.ui.merge
	if _, _, drawn := m.mergeDrawn(); !drawn || !d.asksY() {
		return nil
	}
	return m.sendMergeYes(d.it)
}

// mergeClick is a left click while the box is open: its buttons, else outside
// is no. The typed word's box and p's picker take no click.
func (m *Model) mergeClick(x, y int) tea.Cmd {
	d := m.ui.merge
	if !d.asksY() {
		return nil
	}
	d.wait = 0
	yes, no, drawn := m.mergeDrawn()
	switch {
	case drawn && yes.contains(x, y):
		return m.mergeConfirm()
	case drawn && no.contains(x, y), !m.mergeDialogRect().contains(x, y):
		m.ui.merge = nil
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

// syncMergeBox: a row that became a guardrail change while its box is open
// asks the word from now on; never the other way.
func (m *Model) syncMergeBox() {
	d := m.ui.merge
	if d == nil || !d.asksY() {
		return
	}
	if live, ok := m.mergeLive(d.it); ok && live.GuardrailChange() {
		d.it, d.typed, d.wait = live, "", 0
		d.note = "this PR changes a guardrail path now"
	}
}
