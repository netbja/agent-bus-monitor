package main

import (
	"cmp"
	"context"
	"fmt"
	"time"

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
// paths were not classified) asks the person to type the word guardrail instead:
// busmon then writes the guardrail proof beside the merge yes
// (bus.TypedGuardrailMergeApproval), without which master's agentbus merge approved
// refuses the merge. What the window says is merge_box.go's.

// mergeDialog is m's confirm or p's picker, over the screen.
type mergeDialog struct {
	it      bus.MergeItem // the confirm's is the live row (syncMergeBox)
	problem bool          // p's picker; else m's confirm
	kind    int           // the picker's kind (mergeProblemKinds)

	sel    mergeBtn // the confirm's button that Enter presses
	word   bool     // it asks for the typed word, from its opening or since the row became a guardrail change
	typed  string   // the word's field
	card   string   // the Board's card it was opened on, "" from elsewhere
	onPage bool     // it is over the merge page it is about: no Read the code

	note    string    // how to answer, a refusal: in the last row until the next key
	last    time.Time // the last input, by inputClock, m's own press first; once it is drawn, when that ended (mergeDrew)
	undrawn bool      // the last input is not drawn yet
	behind  bool      // the last input's mark is still to be sent (mergeMark)
	mark    int       // that mark's tick, 0 once it came back: nothing waited behind the input
	wait    int       // a yes or an Enter in its short wait (its tick), 0 none
	waitBtn mergeBtn  // the button it pressed

	warns     []string  // the warnings laid out last
	warnedAt  time.Time // when one came or changed while it was open, zero never; once drawn, when that ended
	warnUndrn bool      // that one is not drawn yet
}

// mergeAgain is what a merge page opened by Read the code comes back to: the question
// of PR n at the page's head, on the Board's card it was opened on.
type mergeAgain struct {
	n    int
	card string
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
	m.openMergeQuestion(it, ok, "")
	return nil
}

// openMergeQuestion asks about it, on the Board's card keyed card. Merge is selected, or
// the word's field; Cancel when there is nothing to merge.
func (m *Model) openMergeQuestion(it bus.MergeItem, ok bool, card string) {
	switch {
	case !ok:
		m.ui.flash, m.ui.flashErr = "m: this PR is no longer in the merge queue", true
	case !it.Mergeable:
		m.ui.flash, m.ui.flashErr = "m: not ready "+GlyphDash+" "+cmp.Or(firstReason(it), "not mergeable"), true
	default:
		if why := cmp.Or(m.yesRefusal(it), m.mergeRefusal()); why != "" {
			m.ui.flash, m.ui.flashErr = why, true
			return
		}
		m.ui.reminder = nil
		p := m.rd.top()
		d := &mergeDialog{it: it, word: it.GuardrailChange(), card: card, onPage: p != nil && p.kind == ovMerge && p.key == it.Head,
			last: inputClock(), undrawn: true, behind: true, warns: m.mergeWarnings(it)}
		if it.AddsNothing {
			d.sel = btnCancel
		}
		m.ui.merge = d
	}
}

// mergeRead is Read the code: the merge page, whose esc comes back to the question.
func (m *Model) mergeRead() tea.Cmd {
	d := m.ui.merge
	m.ui.merge = nil
	m.chatSuspend(awayPage)
	return m.push(page{kind: ovMerge, key: d.it.Head, again: &mergeAgain{d.it.Number, d.card}})
}

// mergeAskAgain is esc on that page: the question, opened anew.
func (m *Model) mergeAskAgain(p *page) {
	a, head := p.again, p.key
	m.pop()
	it, ok := m.mergeLive(bus.MergeItem{Number: a.n, Head: head})
	m.openMergeQuestion(it, ok, a.card)
}

// syncMergeAgain: another view over the merge page makes its esc its own again; so does
// another page (push), and a yes (sendMergeYes).
func (m *Model) syncMergeAgain() {
	if p := m.rd.top(); p != nil && p.again != nil && m.ui.merge == nil && (m.overScreen() || m.ui.line != lineNone) {
		p.again = nil
	}
}

// forgetMergeAgain: no page comes back to a question.
func (m *Model) forgetMergeAgain() {
	for i := range m.rd.pages {
		m.rd.pages[i].again = nil
	}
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

// mergeDialogKey: the picker's arrows choose and Enter opens the compose window; the
// confirm's keys are merge_y.go's; Esc closes them both. A key with Alt is an Esc too: a
// terminal that delivers Esc and the next key together is read as Alt and that
// key, and Esc is the no. repeat: the terminal says the key is held.
func (m *Model) mergeDialogKey(k Key, repeat bool) tea.Cmd {
	d := m.ui.merge
	if k.Alt || k.Code == keyEscape {
		m.ui.merge = nil
		return nil
	}
	if !d.problem {
		return m.mergeQuestionKey(k, repeat)
	}
	switch {
	case k.Code == keyUp || k.Code == keyLeft || k.Code == keyBacktab || k.Code == keyRune && k.Rune == 'k':
		d.kind = (d.kind + len(mergeProblemKinds) - 1) % len(mergeProblemKinds)
	case k.Code == keyDown || k.Code == keyRight || k.Code == keyTab || k.Code == keyRune && k.Rune == 'j':
		d.kind = (d.kind + 1) % len(mergeProblemKinds)
	case k.Code == keyEnter:
		m.ui.merge = nil
		m.mergeProblemCompose(d.it, mergeProblemKinds[d.kind])
	}
	return nil
}

// sendMergeYes writes the person's yes to it, from the dialog or the chat's card, after
// what refuses it is checked again: the question may have been open a while, the PR may
// have moved, and another busmon may have sent one. The dialog closes and the card moves
// as it sends. nil: nothing was sent.
func (m *Model) sendMergeYes(it bus.MergeItem) tea.Cmd {
	return m.sendMergeWord(it, mergeWord(it) == guardrailWord)
}

// sendMergeWord is sendMergeYes; word: the person typed the word, so the guardrail proof
// goes with it, whatever the row says now.
func (m *Model) sendMergeWord(it bus.MergeItem, word bool) tea.Cmd {
	if why := cmp.Or(m.yesRefusal(it), m.mergeRefusal(), m.mergeStale(it)); why != "" {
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
	m.forgetMergeAgain()
	m.rememberYes(it)
	ctx, person, n, head := cmp.Or(m.cfg.ctx, context.Background()), m.cfg.self, it.Number, it.Head
	write := w.TypedMergeApproval
	if word {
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
	if n := m.mergeWaiting(); n > 0 {
		more := "more wait"
		if n == 1 {
			more = "more waits"
		}
		m.ui.flash = fmt.Sprintf("your yes for PR #%d is with master: %d %s", msg.n, n, more)
		if m.ui.focus == PanelNow && !m.rd.open() && !m.overScreen() && m.mergeCardWaits(m.lists.now.Selected()) {
			m.ui.flash += ", m opens the next"
		}
	}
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

// drawMergeDialog draws the question (merge_box.go), or p's picker in the middle.
func (m Model) drawMergeDialog(g *grid) {
	d := m.ui.merge
	if !d.problem {
		m.drawMergeQuestion(g)
		return
	}
	w, h := min(72, m.width-2), min(len(mergeProblemKinds)+4, m.height)
	r := Rect{(m.width - w) / 2, max(0, (m.height-h)/2), w, h}
	if r.W < 20 || r.H < 3 {
		return
	}
	for y := r.Y; y < r.Y+r.H; y++ {
		drawLine(g, r.X, y, r.W, nil, false)
	}
	drawFrame(g, r.X, r.Y, r.W, r.H, Frame{Title: Line{{Text: fmt.Sprintf("A problem with PR %d", d.it.Number), Role: RoleText}},
		Label: Line{{Text: "enter write " + GlyphNone + " esc cancel", Role: RoleMuted}}, Focused: true, Hue: RoleAttention})
	for i, k := range mergeProblemKinds {
		marker := S(RoleText, "  ")
		if i == d.kind {
			marker = S(RoleAccent, GlyphSelect+" ")
		}
		if y := r.Y + 2 + i; y < r.Y+r.H-1 {
			drawLine(g, r.X+2, y, r.W-4, FitLine(Line{marker, S(RoleText, k)}, r.W-4), false)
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

// shortHead is a head's first 12 characters.
func shortHead(h string) string {
	if len(h) > 12 {
		return h[:12]
	}
	return h
}
