package main

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/netbja/agent-bus-monitor/holderdrain"
	"github.com/netbja/agent-bus-monitor/internal/textfmt"
)

// The update of the agents on one row (drain-line §4), in the place of the
// alert that asked for it: how many have moved, who moves now and whom it waits
// for. It is drawn from the drain's record, which any agent of the project can
// write: its texts go through Preview and decide nothing but what is drawn.

const (
	glyphUpdate  = "↻"
	glyphAct     = "!"
	glyphFailed  = "✗"
	drainMovedIn = 5 * time.Second // a name stays this long after its move
	drainEndIn   = 8 * time.Second // and the row after the end
	drainBar     = 24              // the cells of the bar over drainMarks agents
	drainMarks   = 12
)

// drainRow is what the row says, before it is laid out.
type drainRow struct {
	sign         string
	role         Role
	starting     bool
	marks        []Role // one for each agent of this run
	moved, total int
	// The reason: lead, the agent it is about, the rest, and how many more there
	// are. The rest is the first of it to be cut, the name the last.
	lead, name, rest, more string
	restRole               Role
	just, moving           []string // moved a moment ago; moving now
	waiting                []string
	left                   int
}

// drainReason is one thing the person can act on, or that went wrong, and its
// agent ("" none).
type drainReason struct{ lead, name, why string }

// because puts the first of rs on r, with how many more there are.
func (r *drainRow) because(rs []drainReason) {
	r.lead, r.name, r.rest = rs[0].lead, rs[0].name, rs[0].why
	if n := len(rs) - 1; n > 0 {
		r.more = fmt.Sprintf(", +%d more", n)
	}
}

// tail is the reason after the agent's name in w cells.
func (r drainRow) tail(w int) string {
	n := Width(r.more)
	switch {
	case n == 0 || w < n:
		return Fit(r.rest+r.more, w)
	case w < n+2: // no word of it would be left
		return r.more
	}
	return Fit(r.rest, w-n) + r.more
}

// drainCarried: an earlier run left it with no terminal, or may have. This run
// does not move it.
func drainCarried(a holderdrain.Agent) bool {
	return a.State == holderdrain.StateClosing && (a.Kind == holderdrain.KindStoppedBefore || a.Kind == holderdrain.KindPerhapsStopped)
}

// drainKindYes: only the person's yes moves an agent that waits with this kind.
func drainKindYes(kind string) bool {
	return kind == holderdrain.KindBackgroundUnknown || kind == holderdrain.KindConversation
}

// drainRow is the update's row, and whether there is one.
func (m Model) drainRow() (drainRow, bool) {
	v, ask := m.snap.drain, m.ui.drain.ask
	r := drainRow{sign: glyphUpdate, role: RoleAccent, restRole: RoleText}
	if !v.running && m.ui.drain.own && v.run.ID() == m.ui.drain.before || v.othersRecord() || v.running && len(v.run.Agents) == 0 {
		r.starting = true
		return r, true
	}

	var acts, failed, cut, carried []drainReason // the person's; then a red row's, by where they come from
	var moved, moving, bad, amber, other int     // for the marks
	for _, a := range v.run.Agents {
		if drainCarried(a) {
			why := ": stopped by an earlier update"
			if a.Kind == holderdrain.KindPerhapsStopped {
				why = ": may be stopped by an earlier update"
			}
			carried = append(carried, drainReason{"", a.Role, why})
			continue
		}
		r.total++
		act := ""
		switch a.State {
		case holderdrain.StateMoved:
			moved++
			if age := m.now.Sub(time.UnixMilli(a.MovedAt)); v.running && age < drainMovedIn && age > -drainMovedIn {
				r.just = append(r.just, a.Role)
			}
			continue
		case holderdrain.StateFailed:
			bad++
			failed = append(failed, drainReason{"stopped at ", a.Role, drainWhy(strings.TrimPrefix(a.Text, "failed: "))})
			continue
		case holderdrain.StateMoving, holderdrain.StateClosing:
			moving++
			r.moving = append(r.moving, a.Role)
			why := ": before its terminal was closed"
			if a.MayBeStopped {
				why = ": it may be stopped"
			}
			cut = append(cut, drainReason{"cut while moving ", a.Role, why})
			continue
		case holderdrain.StateLeft:
			r.left++
		case holderdrain.StateWaiting:
			r.waiting = append(r.waiting, a.Role)
			switch {
			case a.Kind == holderdrain.KindPerson:
				act = ": you are in its terminal"
			case a.Kind == holderdrain.KindDraft:
				act = ": a line is typed in its terminal, not sent"
			case drainKindYes(a.Kind) && v.run.Asking:
				act = ": needs your yes, in the shell where the update runs"
			}
		}
		switch {
		case v.running && act != "":
			acts = append(acts, drainReason{"", a.Role, act})
			amber++
		case slices.ContainsFunc(ask, func(l holderdrain.Line) bool { return l.Role == a.Role }):
			amber++
		default:
			other++
		}
	}
	for _, l := range ask { // busmon's own question, until its answer
		acts = append(acts, drainReason{"", l.Role, ": needs your yes"})
	}
	r.moved = moved
	r.marks = drainMarksOf([]Role{RoleOK, RoleAccent, RoleError, RoleAttention, RoleDim}, []int{moved, moving, bad, amber, other})

	if v.running {
		if acts = append(acts, carried...); len(acts) > 0 {
			r.sign, r.role = glyphAct, RoleAttention
			r.because(acts)
			// named already, with why
			r.waiting = slices.DeleteFunc(r.waiting, func(n string) bool { return n == r.name })
		}
		return r, true
	}
	r.moving, r.waiting, r.left = nil, nil, 0 // it runs no more
	if len(ask) > 0 {
		r.sign, r.role = glyphAct, RoleAttention
		r.because(append(acts, carried...))
		return r, true
	}

	if v.run.Ended {
		cut = nil // it said how it ended
		if v.run.EndKind == holderdrain.EndFailed && len(failed) == 0 {
			failed = []drainReason{{"stopped", "", drainWhy(strings.TrimPrefix(v.run.Summary, "holder drain: "))}}
		}
	}
	if red := slices.Concat(failed, cut, carried); len(red) > 0 {
		r.sign, r.role = glyphFailed, RoleError
		r.because(red)
		return r, !m.drainCleared(v.run.ID())
	}

	since := m.now.Sub(time.UnixMilli(v.run.At))
	if !v.run.Ended || since >= drainEndIn || since <= -drainEndIn {
		return r, false
	}
	switch stay := r.total - r.moved; {
	case stay > 0:
		r.role, r.restRole = RoleMuted, RoleMuted
		verb := "stay"
		if stay == 1 {
			verb = "stays"
		}
		r.rest = fmt.Sprintf("%d %s on the old version", stay, verb)
	case r.total > 0 || v.run.EndKind == holderdrain.EndDrained:
		r.sign, r.role = GlyphDone, RoleOK
		r.rest = "nothing is left on the old version"
	default: // an older agentbus's, which does not say how it ended
		return r, false
	}
	return r, true
}

// drainCleared: the person cleared the failure of run id, on this screen or before
// a restart (drain-line §4.4).
func (m Model) drainCleared(id holderdrain.RunID) bool {
	c := m.sig.cache
	return c != nil && id != (holderdrain.RunID{}) && c.DrainCleared == id
}

// drainWhy is a reason of the record after its agent, "" for none.
func drainWhy(s string) string {
	if s = strings.TrimSpace(Preview(s)); s == "" {
		return ""
	}
	return ": " + s
}

// othersRecord: a drain runs, and the record is another run's: it has not begun
// its own. One with no pid is an older agentbus's, which runs unless it ended.
func (v drainView) othersRecord() bool {
	return v.running && v.run.PID != v.pid && (v.run.PID != 0 || v.run.Ended)
}

// drainMarksOf is a mark for each agent, of the roles in their order: ns[i] of
// roles[i]. Over drainMarks agents it is a bar of drainBar cells.
func drainMarksOf(roles []Role, ns []int) []Role {
	total := 0
	for _, n := range ns {
		total += n
	}
	cells := total
	if total > drainMarks {
		cells = drainBar
	}
	var out []Role
	sum := 0
	for i, n := range ns {
		sum += n
		for total > 0 && len(out) < (sum*cells+total/2)/total {
			out = append(out, roles[i])
		}
	}
	return out
}

// drainStaleAlert: the dispatcher's word on the old builds, seen at ms, is from
// before the end of a drain that left nothing on one.
func (m Model) drainStaleAlert(ms int64) bool {
	r := m.snap.drain.run
	return r.Ended && r.EndKind == holderdrain.EndDrained && ms <= r.At
}

// drainCut is how much of the row is left out, from nothing to all but its sign
// and the agent it is about: each step leaves out what those before it do.
type drainCut int

const (
	cutNothing drainCut = iota
	cutWaitingNames
	cutJustMoved
	cutWhy
	cutCommand
	cutWaiting
	cutAlerts
	cutMoving
	cutReason
	cutCountWords
	cutMarks
	cutCount // and only then the agent's name
)

// line is the row in w cells, with the alerts under it counted: the first of
// the cuts that fits.
func (r drainRow) line(w, alerts int) Line {
	for c := cutNothing; ; c++ {
		left, right, room := r.parts(w, alerts, c)
		if room < 0 && c < cutCount {
			continue
		}
		gap := max(0, w-left.Width()-right.Width())
		return FitLine(append(append(left, Seg{Text: strings.Repeat(" ", gap)}), right...), w)
	}
}

// parts is the row at c: its left, its right, and the cells to spare, under 0
// when it does not fit.
func (r drainRow) parts(w, alerts int, c drainCut) (left, right Line, room int) {
	left = Line{{Text: " " + r.sign, Role: r.role, Bold: true}, {Text: " Update", Role: RoleText, Bold: true}}
	add := func(gap string, segs ...Seg) {
		left = append(append(left, Seg{Text: gap}), segs...)
	}
	gap := "  " // the first is nearer
	if n := len(r.marks); n > 0 && w >= 70 && c < cutMarks {
		mark, sep := GlyphFocusBar, ""
		if w >= 100 && r.total <= drainMarks {
			mark, sep = GlyphFocusBar+GlyphFocusBar, " "
		}
		left = append(left, Seg{Text: gap})
		for i, role := range r.marks {
			if i > 0 && sep != "" {
				left = append(left, Seg{Text: sep})
			}
			left = append(left, Seg{Text: mark, Role: role})
		}
	}
	switch {
	case r.starting:
		add(gap, Seg{Text: "starting" + GlyphEllipsis, Role: RoleMuted})
		gap = "   "
	case r.total == 0 || c >= cutCount: // those an earlier run left are none of this one's
	case c >= cutCountWords:
		add(gap, Seg{Text: fmt.Sprintf("%d/%d", r.moved, r.total), Role: RoleText})
		gap = "   "
	default:
		add(gap, Seg{Text: fmt.Sprintf("%d of %d moved", r.moved, r.total), Role: RoleText})
		gap = "   "
	}

	if c < cutCommand {
		right = Line{{Text: "/drain", Role: RoleAccent}}
		if c < cutWhy {
			right = append(right, Seg{Text: " why", Role: RoleDim})
		}
	}
	if alerts > 0 && c < cutAlerts {
		n := Seg{Text: "+" + textfmt.Count(alerts, "alert") + " (F5)", Role: RoleDim}
		if len(right) > 0 {
			right = append(Line{n, {Text: "   "}}, right...)
		} else {
			right = Line{n}
		}
	}

	rest, cut := r.rest+r.more, false
	if head := r.lead + r.name; head+rest != "" {
		if c >= cutReason {
			avail := w - left.Width() - Width(gap) - Width(head)
			least := 1 // a sign that it says more
			if c < cutMarks {
				least = max(least, Width(r.more))
			}
			if c < cutCount && avail < min(least, Width(rest)) {
				return left, right, -1
			}
			rest, cut = r.tail(max(0, avail)), true
		}
		add(gap, Seg{Text: r.lead, Role: RoleText}, Seg{Text: r.name, Role: RoleText, Bold: true}, Seg{Text: rest, Role: r.restRole})
		gap = "   "
	}
	if len(r.just) > 0 && c < cutJustMoved {
		add(gap, Seg{Text: GlyphDone + " " + strings.Join(r.just, ", "), Role: RoleOK})
		gap = "   "
	}
	if len(r.moving) > 0 && c < cutMoving {
		add(gap, Seg{Text: "moving " + strings.Join(r.moving, ", ") + GlyphEllipsis, Role: RoleAccent})
		gap = "   "
	}
	if len(r.waiting) > 0 && c < cutWaiting {
		who := strings.Join(r.waiting, ", ")
		if c >= cutWaitingNames {
			who = fmt.Sprint(len(r.waiting))
		}
		add(gap, Seg{Text: "waiting for " + who, Role: RoleMuted})
		gap = "   "
	}
	if r.left > 0 && c < cutWaiting {
		add(gap, Seg{Text: fmt.Sprintf("%d left", r.left), Role: RoleMuted})
	}
	if cut {
		return left, right, 0
	}
	room = w - left.Width() - right.Width()
	if len(right) > 0 {
		room -= 3
	}
	return left, right, room
}
