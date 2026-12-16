package main

import (
	"cmp"
	"context"
	"fmt"
	"strings"
	"unicode/utf8"

	tea "charm.land/bubbletea/v2"

	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/internal/agentcaller"
	"github.com/netbja/agent-bus-monitor/mergequeue"
)

// busmon's m and p on a merge row (merge-ready §6, step 3), in the popup and
// on the merge page. m on a mergeable row opens a confirm the person types
// yes into: busmon then writes the person's typed yes to master
// (bus.TypedMergeApproval, busmon's alone), which master checks and consumes
// with agentbus merge approved before merging. p picks a problem's kind, then
// opens the compose window to whom it concerns.

// mergeDialog is m's confirm or p's picker, over the screen.
type mergeDialog struct {
	it      bus.MergeItem
	problem bool   // p's picker; else m's confirm
	sel     int    // the picker's kind (mergeProblemKinds)
	typed   string // the confirm's field
	note    string // the confirm's last word: "type yes", a refusal
	busy    bool   // the yes is being written
}

// mergeProblemKinds are p's kinds (Q2), in the picker's order.
var mergeProblemKinds = []string{"conflict", "CI red", "request changes", "other"}

// mergeTypedMax bounds the confirm's field.
const mergeTypedMax = 8

// mergeApprovalWriter writes the person's merge yes: *bus.Bus.
type mergeApprovalWriter interface {
	TypedMergeApproval(ctx context.Context, person string, n int, head string) (ref, id string, err error)
}

// mergeYesMsg is the write's outcome.
type mergeYesMsg struct {
	n       int
	ref, id string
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
		if why := m.mergeRefusal(); why != "" {
			m.ui.flash, m.ui.flashErr = why, true
			return nil
		}
		m.ui.reminder = nil
		m.ui.merge = &mergeDialog{it: it}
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
// window; the confirm takes the typed word, Enter sends yes; Esc closes both.
func (m *Model) mergeDialogKey(k Key) tea.Cmd {
	d := m.ui.merge
	if k.Code == keyEscape {
		if !d.busy {
			m.ui.merge = nil
		}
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
	if d.busy {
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
		return m.mergeYes()
	}
	return nil
}

// mergeYes writes the person's yes, after the refusal is checked again: the
// dialog may have been open a while. Anything but "yes" sends nothing.
func (m *Model) mergeYes() tea.Cmd {
	d := m.ui.merge
	if strings.TrimSpace(d.typed) != "yes" {
		d.note = "type yes to merge, esc to cancel"
		return nil
	}
	if why := m.mergeRefusal(); why != "" {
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
	d.busy = true
	ctx, person, n, head := cmp.Or(m.cfg.ctx, context.Background()), m.cfg.self, d.it.Number, d.it.Head
	return func() tea.Msg {
		c, cancel := context.WithTimeout(ctx, pollBudget)
		defer cancel()
		ref, id, err := w.TypedMergeApproval(c, person, n, head)
		return mergeYesMsg{n: n, ref: ref, id: id, err: err}
	}
}

func (m *Model) gotMergeYes(msg mergeYesMsg) {
	m.ui.merge = nil
	if msg.err != nil {
		m.ui.flash, m.ui.flashErr = "merge yes not sent: "+Preview(msg.err.Error()), true
		return
	}
	m.ui.flash, m.ui.flashErr = fmt.Sprintf("your yes to merge PR %d went to master, who checks it then merges", msg.n), false
}

// mergeProblemCompose opens the compose window for a problem of kind on it:
// request changes and CI red to the PR's author (its branch's request owner)
// with master's copy, conflict and other to master. An unsent draft is never
// overwritten.
func (m *Model) mergeProblemCompose(it bus.MergeItem, kind string) {
	if !m.ui.msgCompose.empty() {
		m.openMessageCompose("", "")
		m.ui.flash, m.ui.flashErr = "your unsent draft is open: the problem's text was not put in", false
		return
	}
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
	m.openMessageCompose("", to)
	c := m.ui.compose
	if c == nil {
		return
	}
	c.area.set(fmt.Sprintf("[problem: %s] PR %d (%s): ", kind, it.Number, it.Head))
	c.onTo, c.copyTo, c.direct = false, copyTo, true
	m.layoutCompose()
}

// mergeDialogRect is the dialog's place: centred.
func (m *Model) mergeDialogRect() Rect {
	w, h := min(72, m.width-2), 7
	if m.ui.merge != nil && m.ui.merge.problem {
		h = len(mergeProblemKinds) + 4
	}
	h = min(h, m.height)
	return Rect{(m.width - w) / 2, max(0, (m.height-h)/2), w, h}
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
	title, hint := fmt.Sprintf("Merge PR %d", d.it.Number), "type yes "+GlyphNone+" enter send "+GlyphNone+" esc cancel"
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
		if it := d.it; !it.Ready && len(it.Reasons) == 1 && strings.HasPrefix(it.Reasons[0], "CI not read") { // Q1: the reason first
			why := strings.TrimSpace(strings.TrimPrefix(it.Reasons[0], "CI not read"))
			why = strings.TrimSpace(strings.TrimPrefix(why, ":"))
			lines = append(lines, Line{S(RoleAttention, "CI not read: "+cmp.Or(why, cmp.Or(it.CIWhy, "unknown"))+".")})
		}
		lines = append(lines, Line{S(RoleText, fmt.Sprintf("Merge PR %d (%s)? Type yes", d.it.Number, shortHead(d.it.Head)))})
		lines = append(lines, Line{S(RoleMuted, "> "), S(RoleText, d.typed), S(RoleAccent, "▏")})
		switch {
		case d.busy:
			lines = append(lines, Line{S(RoleMuted, "sending…")})
		case d.note != "":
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

// shortHead is a head's first 12 characters.
func shortHead(h string) string {
	if len(h) > 12 {
		return h[:12]
	}
	return h
}
