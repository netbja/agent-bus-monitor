package main

import (
	"cmp"
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	tea "charm.land/bubbletea/v2"

	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/internal/agentcaller"
	"github.com/netbja/agent-bus-monitor/mergequeue"
)

// busmon's m and p on a merge row (merge-ready §6, step 3), in the popup and
// on the merge page. m on a mergeable row opens a confirm the person answers
// with y, Enter or a click (merge_y.go): busmon then writes the person's yes to
// master (bus.TypedMergeApproval, busmon's alone), which master checks and
// consumes with agentbus merge approved before merging. p picks a problem's
// kind, then opens the compose window to whom it concerns.
//
// A guardrail row (claude-bp §2.3, Q4 = A: it changes a guardrail path, or its
// paths were not classified) lists the paths and asks the person to type the
// word guardrail instead: busmon then writes the guardrail proof beside
// the merge yes (bus.TypedGuardrailMergeApproval), without which master's
// agentbus merge approved refuses the merge.

// mergeDialog is m's confirm or p's picker, over the screen.
type mergeDialog struct {
	it      bus.MergeItem
	problem bool      // p's picker; else m's confirm
	sel     int       // the picker's kind (mergeProblemKinds)
	typed   string    // a guardrail confirm's field
	note    string    // the confirm's last word: how to answer, a refusal
	last    time.Time // the last input, by inputClock, m's own press first; once it is drawn, when that ended (mergeDrew)
	undrawn bool      // the last input is not drawn yet
	cancel  bool      // an ordinary PR's confirm: Cancel is selected, not Merge
	wait    int       // a y or an Enter in its short wait (its tick), 0 none
	waitNo  bool      // the one waiting is Enter on Cancel
}

// mergeProblemKinds are p's kinds (Q2), in the picker's order.
var mergeProblemKinds = []string{"conflict", "CI red", "request changes", "other"}

// mergeTypedMax bounds the confirm's field: room for the word guardrail.
const mergeTypedMax = 12

// guardrailWord is what the person types on a guardrail row (Q4 = A).
const guardrailWord = "guardrail"

// mergeApprovalWriter writes the person's merge yes, and on a guardrail row
// the guardrail proof with it: *bus.Bus.
type mergeApprovalWriter interface {
	TypedMergeApproval(ctx context.Context, person string, n int, head string) (ref, id string, err error)
	TypedGuardrailMergeApproval(ctx context.Context, person string, n int, head string) (ref, id string, err error)
}

// mergeWord is what the confirm of it asks for: the typed word guardrail, or
// a yes, given by y, Enter or a click.
func mergeWord(it bus.MergeItem) string {
	if it.GuardrailChange() {
		return guardrailWord
	}
	return "yes"
}

// mergeYesMsg is the write's outcome.
type mergeYesMsg struct {
	n       int
	head    string
	ref, id string
	marked  bool // its record is on the broker (yesMarked)
	err     error
}

// mergeItemOf is the merge queue's row at head, in its items or blocked rows.
func (m *Model) mergeItemOf(head string) (bus.MergeItem, bool) {
	for _, it := range append(append([]bus.MergeItem{}, m.snap.mergeQ.Items...), m.snap.mergeQ.Blocked...) {
		if head != "" && it.Head == head {
			return it, true
		}
	}
	return bus.MergeItem{}, false
}

// mergeRefusal is why this busmon may not approve a merge: an agent runs it
// (AGENT_BUS_AGENT, or a registered agent among its ancestors, or an
// ancestry that cannot be read), or the project is read-only; "" when it may.
func (m *Model) mergeRefusal() string {
	if m.readOnly() {
		return readOnlyLine
	}
	return agentcaller.Refuse(context.Background(), m.env, m.cfg.ancestor, "approving a merge", "busmon")
}

// openMergeYes is m on the row at head: not mergeable, the footer says why
// and nothing opens; refused, the flash says why; else the confirm.
func (m *Model) openMergeYes(head string) tea.Cmd {
	it, ok := m.mergeItemOf(head)
	switch {
	case !ok:
		m.ui.flash, m.ui.flashErr = "m: this PR is no longer in the merge queue", true
	case !it.Mergeable:
		m.ui.flash, m.ui.flashErr = "m: not ready "+GlyphDash+" "+cmp.Or(firstReason(it), "not mergeable"), true
	default:
		if why := cmp.Or(m.yesRefusal(it), m.mergeRefusal()); why != "" {
			m.ui.flash, m.ui.flashErr = why, true
			return nil
		}
		m.ui.reminder = nil
		m.ui.merge = &mergeDialog{it: it, last: inputClock(), undrawn: true}
	}
	return nil
}

func firstReason(it bus.MergeItem) string {
	if len(it.Reasons) > 0 {
		return it.Reasons[0]
	}
	return ""
}

// openMergeProblem is p on the row at head: the picker.
func (m *Model) openMergeProblem(head string) tea.Cmd {
	it, ok := m.mergeItemOf(head)
	if !ok {
		m.ui.flash, m.ui.flashErr = "p: this PR is no longer in the merge queue", true
		return nil
	}
	if m.refuseReadOnly() {
		return nil
	}
	m.ui.reminder = nil
	m.ui.merge = &mergeDialog{it: it, problem: true}
	return nil
}

// mergeDialogKey: the picker's arrows choose and Enter opens the compose
// window; an ordinary PR's confirm takes y and Enter (merge_y.go), a guardrail one the
// typed word and Enter; Esc closes them all. A key with Alt is an Esc too: a
// terminal that delivers Esc and the next key together is read as Alt and that
// key, and Esc is the no. repeat: the terminal says the key is held.
func (m *Model) mergeDialogKey(k Key, repeat bool) tea.Cmd {
	d := m.ui.merge
	if k.Alt {
		m.ui.merge = nil
		return nil
	}
	if d.asksY() {
		return m.mergeYKey(k, repeat)
	}
	if k.Code == keyEscape {
		m.ui.merge = nil
		return nil
	}
	if d.problem {
		switch {
		case k.Code == keyUp || k.Code == keyLeft || k.Code == keyBacktab || k.Code == keyRune && k.Rune == 'k':
			d.sel = (d.sel + len(mergeProblemKinds) - 1) % len(mergeProblemKinds)
		case k.Code == keyDown || k.Code == keyRight || k.Code == keyTab || k.Code == keyRune && k.Rune == 'j':
			d.sel = (d.sel + 1) % len(mergeProblemKinds)
		case k.Code == keyEnter:
			m.ui.merge = nil
			m.mergeProblemCompose(d.it, mergeProblemKinds[d.sel])
		}
		return nil
	}
	switch {
	case k.Code == keyBackspace:
		if d.typed != "" {
			_, n := utf8.DecodeLastRuneInString(d.typed)
			d.typed = d.typed[:len(d.typed)-n]
		}
		d.note = ""
	case k.Code == keyRune && utf8.RuneCountInString(d.typed) < mergeTypedMax:
		d.typed += string(k.Rune)
		d.note = ""
	case k.Code == keyEnter:
		return m.mergeWordSent()
	}
	return nil
}

// mergeWordSent is Enter on a guardrail row's confirm: anything but the word
// sends nothing.
func (m *Model) mergeWordSent() tea.Cmd {
	d := m.ui.merge
	if strings.TrimSpace(d.typed) != guardrailWord {
		d.note = "type guardrail to merge (yes is not enough), esc to cancel"
		return nil
	}
	return m.sendMergeYes()
}

// sendMergeYes writes the person's yes, after what refuses it is checked
// again: the dialog may have been open a while, the PR may have moved, and
// another busmon may have sent one. The dialog closes and the card moves as it
// sends.
func (m *Model) sendMergeYes() tea.Cmd {
	d := m.ui.merge
	if why := cmp.Or(m.yesRefusal(d.it), m.mergeRefusal(), m.mergeStale(d.it)); why != "" {
		m.ui.merge = nil
		m.ui.flash, m.ui.flashErr = why, true
		return nil
	}
	w, ok := innerWriter(m.cfg.w).(mergeApprovalWriter)
	if !ok {
		m.ui.merge = nil
		m.ui.flash, m.ui.flashErr = "merge: no bus to write to", true
		return nil
	}
	m.ui.merge = nil
	m.rememberYes(d.it)
	ctx, person, n, head := cmp.Or(m.cfg.ctx, context.Background()), m.cfg.self, d.it.Number, d.it.Head
	write := w.TypedMergeApproval
	if mergeWord(d.it) == guardrailWord {
		write = w.TypedGuardrailMergeApproval
	}
	return func() tea.Msg {
		c, cancel := context.WithTimeout(ctx, pollBudget)
		defer cancel()
		ref, id, err := write(c, person, n, head)
		return mergeYesMsg{n: n, head: head, ref: ref, id: id, err: err, marked: err == nil && yesMarked(c, w, person, n, head, id)}
	}
}

func (m *Model) gotMergeYes(msg mergeYesMsg) {
	if msg.err != nil {
		m.forgetYes(msg.n, msg.head)
		m.ui.flash, m.ui.flashErr = "merge yes not sent: "+Preview(msg.err.Error()), true
		return
	}
	if msg.id != "" {
		m.keepAct(sentAct{ID: msg.id, PR: msg.n, Head: msg.head})
	}
	if !msg.marked {
		m.ui.flash, m.ui.flashErr = fmt.Sprintf("your yes to merge PR %d went to master; its card is not marked for another busmon or a restart", msg.n), true
		return
	}
	m.ui.flash, m.ui.flashErr = fmt.Sprintf("your yes to merge PR %d went to master, who checks it then merges", msg.n), false
}

// mergeProblemCompose opens the compose window for a problem of kind on it:
// request changes and CI red to the PR's author (its branch's request owner)
// with master's copy, conflict and other to master. An unsent draft to that
// recipient is never overwritten; another recipient's stays in its own slot
// (chat-v3-plan §2.1).
func (m *Model) mergeProblemCompose(it bus.MergeItem, kind string) {
	to, copyTo := "master", ""
	if kind == "request changes" || kind == "CI red" {
		known := map[string]bool{}
		for name := range m.snap.agents {
			known[name] = true
		}
		if a := mergequeue.ConflictOwner(m.snap.board, known, it.Branch, "master"); a != "master" {
			to, copyTo = a, "master"
		}
	}
	m.closeReader()
	if !m.draftOf(to).empty() {
		m.openMessageCompose("", to)
		m.ui.flash, m.ui.flashErr = "your unsent draft is open: the problem's text was not put in", false
		return
	}
	m.openMessageCompose("", to)
	c := m.ui.compose
	if c == nil {
		return
	}
	c.area.set(fmt.Sprintf("[problem: %s] PR %d (%s): ", kind, it.Number, it.Head))
	c.copyTo, c.direct = copyTo, true
	m.layoutCompose()
}

// mergeDialogRect is the dialog's place: centred.
func (m *Model) mergeDialogRect() Rect {
	w, h := min(72, m.width-2), 7
	if m.ui.merge != nil && m.ui.merge.problem {
		h = len(mergeProblemKinds) + 4
	} else if m.ui.merge != nil {
		h += len(guardrailLines(m.ui.merge.it))
	}
	h = min(h, m.height)
	return Rect{(m.width - w) / 2, max(0, (m.height-h)/2), w, h}
}

// mergeAbove are the confirm's lines above its question: why the CI was not
// read (Q1), what a guardrail row changes.
func mergeAbove(it bus.MergeItem) []Line {
	var lines []Line
	if !it.Ready && len(it.Reasons) == 1 && strings.HasPrefix(it.Reasons[0], "CI not read") {
		why := strings.TrimSpace(strings.TrimPrefix(it.Reasons[0], "CI not read"))
		why = strings.TrimSpace(strings.TrimPrefix(why, ":"))
		lines = append(lines, Line{S(RoleAttention, "CI not read: "+cmp.Or(why, cmp.Or(it.CIWhy, "unknown"))+".")})
	}
	return append(lines, guardrailLines(it)...)
}

func (m Model) drawMergeDialog(g *grid) {
	d, r := m.ui.merge, m.mergeDialogRect()
	if r.W < 20 || r.H < 3 {
		return
	}
	for y := r.Y; y < r.Y+r.H; y++ {
		drawLine(g, r.X, y, r.W, nil, false)
	}
	var lines []Line
	title, hint := fmt.Sprintf("Merge PR %d", d.it.Number), "type "+mergeWord(d.it)+" "+GlyphNone+" enter send "+GlyphNone+" esc cancel"
	if d.problem {
		title, hint = fmt.Sprintf("A problem with PR %d", d.it.Number), "enter write "+GlyphNone+" esc cancel"
		lines = append(lines, nil)
		for i, k := range mergeProblemKinds {
			marker := S(RoleText, "  ")
			if i == d.sel {
				marker = S(RoleAccent, GlyphSelect+" ")
			}
			lines = append(lines, Line{marker, S(RoleText, k)})
		}
	} else {
		lines = mergeAbove(d.it)
		if d.asksY() {
			hint = "y merge " + GlyphNone + " n esc cancel"
			if keys := "← → enter " + GlyphNone + " " + hint; Width(title)+Width(keys)+9 <= r.W { // drawFrame: the corners, a cell around each and one between
				hint = keys
			}
			buttons := Line{dialogButton(mergeButton, !d.cancel), S(RoleText, "  "), dialogButton(cancelButton, d.cancel)}
			if buttons.Width() < r.W-4 { // FitLine fills a row as its last cell: a selected button would run to the edge
				buttons = append(buttons, S(RoleText, " "))
			}
			lines = append(lines, Line{{Text: mergeQuestion(d.it), Role: RoleText}}, nil, buttons)
		} else {
			lines = append(lines, Line{S(RoleText, mergeQuestion(d.it)+" Type "+guardrailWord)},
				Line{S(RoleMuted, "> "), S(RoleText, d.typed), S(RoleAccent, "▏")})
		}
		if d.note != "" {
			lines = append(lines, Line{S(RoleError, d.note)})
		}
	}
	drawFrame(g, r.X, r.Y, r.W, r.H, Frame{Title: Line{{Text: title, Role: RoleText}},
		Label: Line{{Text: hint, Role: RoleMuted}}, Focused: true, Hue: RoleAttention})
	for i, l := range lines {
		if y := r.Y + 1 + i; y < r.Y+r.H-1 {
			drawLine(g, r.X+2, y, r.W-4, FitLine(l, r.W-4), false)
		}
	}
}

// guardrailLabel is a merge row's label (claude-bp §2.3): guardrail change,
// or why a row whose paths were not classified is treated as one; "" on an
// ordinary row.
func guardrailLabel(it bus.MergeItem) string {
	switch {
	case !it.Classified:
		return "paths not classified: treated as guardrail"
	case len(it.Guardrail) > 0:
		return "guardrail change"
	}
	return ""
}

// guardrailMax bounds the paths the confirm lists; the row keeps up to
// guardrail.ShownMax and a "+N".
const guardrailMax = 6

// guardrailLines are the confirm's lines on a guardrail row: the label, then
// the paths (at most guardrailMax, then how many more), or why the row is
// treated as one; none on an ordinary row.
func guardrailLines(it bus.MergeItem) []Line {
	if !it.GuardrailChange() {
		return nil
	}
	out := []Line{{S(RoleAttention, "guardrail change: it can weaken the project's own checks")}}
	if !it.Classified {
		return append(out, Line{S(RoleMuted, "  "), S(RoleText, guardrailLabel(it))})
	}
	paths, more := it.Guardrail, 0
	if n := len(paths); n > 0 && strings.HasPrefix(paths[n-1], "+") { // the row's own cut: "+N"
		if k, err := strconv.Atoi(paths[n-1][1:]); err == nil {
			paths, more = paths[:n-1], k
		}
	}
	shown := paths
	if len(shown) > guardrailMax {
		shown, more = shown[:guardrailMax-1], more+len(shown)-guardrailMax+1
	}
	if more > 0 {
		shown = append(append([]string{}, shown...), fmt.Sprintf("… %d more", more))
	}
	for _, p := range shown {
		out = append(out, Line{S(RoleMuted, "  "), S(RoleText, p)})
	}
	return out
}

// shortHead is a head's first 12 characters.
func shortHead(h string) string {
	if len(h) > 12 {
		return h[:12]
	}
	return h
}
