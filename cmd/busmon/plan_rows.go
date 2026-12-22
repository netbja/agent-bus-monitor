package main

import (
	"fmt"
	"regexp"
	"slices"
	"strings"

	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/internal/finedraw"
	"github.com/netbja/agent-bus-monitor/plan"
)

// The Plan tab's rows (plan-lifecycle §B2, §B3, r6): step, task, agent,
// state and prio columns; an order that puts a ready task before what waits
// on it; ├─ └─ chains; group headers with a next fact, folded per session;
// three colours and plain text (§B2.1): accent on the selection's mark and
// the active tab only, OK on the word ready only, attention on for you
// only, muted or dim for waiting rows, tracks, hints and the prio column.

// planStepRe is a title that names its step: "<anything> step <n>: <subject>".
var planStepRe = regexp.MustCompile(`(?i)^(.+?)\s+step\s+(\S+?):\s*(.+)$`)

// planStepW is the step column's width; a longer step is clipped with "…".
const planStepW = 4

// planStepTitle is a task's step and the title shown (§B2.2): the step a
// title names ("Merge-ready step 1b: stale …" gives 1b, "stale …"); else
// the group's title and ":" stripped, no step; else the title as it is.
func planStepTitle(title, groupTitle string) (step, shown string) {
	if m := planStepRe.FindStringSubmatch(title); m != nil {
		return m[2], m[3]
	}
	if groupTitle != "" {
		if rest, ok := strings.CutPrefix(title, groupTitle+":"); ok && strings.TrimSpace(rest) != "" {
			return "", strings.TrimSpace(rest)
		}
	}
	return "", title
}

// planStepCell is a step in its column: clipped past planStepW cells.
func planStepCell(step string) string {
	if Width(step) > planStepW {
		return Truncate(step, planStepW)
	}
	return step
}

// planTabRow is one task as the tab draws it.
type planTabRow struct {
	r            plan.Row
	group        string // its group's id ("" Other, or a plan with no groups)
	step, title  string
	word         string // the state column
	role         Role
	bold, muted  bool
	conn         string // the chain's connector, "" none
	agent        string
	fileIdx      int
	kept, person bool
}

// planTabIndex is what every row's words read: each task's row, group,
// group title and step, by id, and its file order.
type planTabIndex struct {
	rows    map[string]plan.Row
	group   map[string]string
	gtitle  map[string]string
	step    map[string]string
	title   map[string]string
	fileIdx map[string]int
}

func planTabIndexOf(p planState) planTabIndex {
	ix := planTabIndex{rows: map[string]plan.Row{}, group: map[string]string{}, gtitle: map[string]string{},
		step: map[string]string{}, title: map[string]string{}, fileIdx: map[string]int{}}
	titles := map[string]string{}
	for _, g := range p.file.Groups {
		titles[g.ID] = g.Title
	}
	for i, r := range p.rows {
		id := r.Task.ID
		ix.rows[id], ix.fileIdx[id] = r, i
		if _, listed := titles[r.Task.Group]; listed {
			ix.group[id], ix.gtitle[id] = r.Task.Group, titles[r.Task.Group]
		}
		ix.step[id], ix.title[id] = planStepTitle(Preview(r.Task.Title), Preview(ix.gtitle[id]))
	}
	return ix
}

// label is a task's short name: its step, else its id.
func (ix planTabIndex) label(id string) string {
	if s := ix.step[id]; s != "" {
		return s
	}
	return Preview(id)
}

// openDeps are r's open dependencies, in file order.
func (ix planTabIndex) openDeps(r plan.Row) []string {
	deps := slices.Clone(r.WaitingOn)
	slices.SortStableFunc(deps, func(a, b string) int { return ix.fileIdx[a] - ix.fileIdx[b] })
	return deps
}

// depName is how a waiting row names a dependency (§B2.2): its step within
// the group; <group id>:<step> across groups, the id clipped to 8; the task
// id, clipped to 12, with no step.
func (ix planTabIndex) depName(from, dep string) string {
	step := ix.step[dep]
	switch {
	case step == "":
		return clip(Preview(dep), 12)
	case ix.group[dep] == ix.group[from] || ix.group[dep] == "":
		return planStepCell(step)
	}
	return clip(Preview(ix.group[dep]), 8) + ":" + planStepCell(step)
}

// planTabWord is a row's state column (§B2.2) and how it is drawn.
func planTabWord(ix planTabIndex, r plan.Row) (word string, role Role, bold, muted bool) {
	switch {
	case r.State == plan.Done:
		return "done", RoleText, false, false
	case r.State == plan.Waiting:
		return "for you", RoleAttention, false, false // §B2.1's one exception (Q7)
	case r.State == plan.Blocked:
		return "blocked", RoleText, true, false
	case r.State == plan.InReview && r.Verdict == plan.Approved:
		return "approved", RoleText, false, false
	case r.State == plan.InReview, r.State == plan.InProgress, r.State == plan.Answered:
		return plan.Label(r.State), RoleText, false, false
	case plan.Ready(r):
		return "ready", RolePlanReady, false, false
	case r.State == plan.Upcoming:
		deps := ix.openDeps(r)
		w := "waits " + ix.depName(r.Task.ID, deps[0])
		if len(deps) > 1 {
			w += fmt.Sprintf(" +%d", len(deps)-1)
		}
		return w, RoleMuted, false, true
	}
	return "unknown", RoleMuted, false, true
}

// planOrderClass is a row's rank in §B2.3: in hand, for you, blocked (1);
// ready (2); waiting, then unknown (3).
func planOrderClass(r plan.Row) int {
	switch r.State {
	case plan.InProgress, plan.InReview, plan.Answered:
		return 0
	case plan.Waiting:
		return 1
	case plan.Blocked:
		return 2
	case plan.Upcoming:
		if plan.Ready(r) {
			return 3
		}
		return 4
	}
	return 5 // unknown
}

// planTabRows are one list's rows, ordered and worded, with their chain's
// connectors: a waiting row whose first open dependency is in the same
// list and drawn above it gets ├─ inside a run of such rows, └─ on the
// run's last (|- and `- without UTF-8). One level, no nested indent.
func planTabRows(p planState, ix planTabIndex, rows []plan.Row) []planTabRow {
	var out []planTabRow
	at := map[string]int{}
	for _, r := range rows {
		tr := planTabRow{r: r, group: ix.group[r.Task.ID], step: ix.step[r.Task.ID], title: ix.title[r.Task.ID],
			fileIdx: ix.fileIdx[r.Task.ID], kept: p.kept(r), person: r.Task.Owner == plan.Person}
		tr.word, tr.role, tr.bold, tr.muted = planTabWord(ix, r)
		tr.agent = Preview(r.Task.Owner)
		if tr.person {
			tr.agent = "you"
		}
		at[r.Task.ID] = len(out)
		out = append(out, tr)
	}
	chained := make([]bool, len(out))
	for i, tr := range out {
		if deps := ix.openDeps(tr.r); tr.r.State == plan.Upcoming && len(deps) > 0 {
			j, ok := at[deps[0]]
			chained[i] = ok && j < i
		}
	}
	mid, last := GlyphTreeMid+glyphHorizontal+" ", GlyphTreeLast+glyphHorizontal+" "
	if drawCaps().Mode == finedraw.ModeASCII {
		mid, last = "|- ", "`- "
	}
	for i := range out {
		switch {
		case !chained[i]:
		case i+1 < len(out) && chained[i+1]:
			out[i].conn = mid
		default:
			out[i].conn = last
		}
	}
	return out
}

// planTabCols are the columns' widths for one tier.
type planTabCols struct {
	agent, state, agentClip int
	mark                    int // the draft's marks (onboarding §12.2), the widest
}

// planTabColsOf: the widest agent (clipped to 7 cells below 120 columns
// of busmon, §B7; 14 otherwise) and state word, its priority arrow
// included (planPrioArrow).
func planTabColsOf(p planState, ix planTabIndex, full bool) planTabCols {
	c := planTabCols{agent: Width("agent"), state: Width("state"), agentClip: 14}
	if !full {
		c.agentClip = 7
	}
	for _, r := range p.rows {
		c.agent = max(c.agent, Width(clip(planAgent(r), c.agentClip)))
		w, _, _, _ := planTabWord(ix, r)
		if p.kept(r) {
			w += " ?"
		}
		c.state = max(c.state, Width(w+planPrioArrow(r.Task.Priority)))
		if mark, ok := draftMark(p, r.Task.ID); ok {
			c.mark = max(c.mark, Width(mark.Text))
		}
	}
	return c
}

// planAgent is the agent column's text: the owner, "you" for the person.
func planAgent(r plan.Row) string {
	if r.Task.Owner == plan.Person {
		return "you"
	}
	return Preview(r.Task.Owner)
}

// planTabLine is one row, width cells (the list's gutter not counted): the
// step, the connector and the subject (clipped last), the agent, the state
// word and its priority arrow. A waiting or unknown row is muted throughout.
func planTabLine(p planState, tr planTabRow, c planTabCols, width int) Line {
	text := RoleText
	if tr.muted {
		text = RoleMuted
	}
	word := tr.word
	if tr.kept {
		word += " ?" // derived from a value kept after a failed read
	}
	head := Line{{Text: "  " + padRight(planStepCell(tr.step), planStepW) + " ", Role: text}}
	if tr.conn != "" {
		head = append(head, Seg{Text: tr.conn, Role: text})
	}
	arrow := planPrioArrow(tr.r.Task.Priority)
	tail := Line{{Text: "  " + padRight(clip(tr.agent, c.agentClip), c.agent) + "  ", Role: text},
		{Text: word, Role: tr.role, Bold: tr.bold}, {Text: padRight(arrow, c.state-Width(word)), Role: RoleDim}}
	if c.mark > 0 { // the draft over the plan stops or carries it (onboarding §12.2), in its own column
		mark, ok := draftMark(p, tr.r.Task.ID)
		if !ok {
			mark = Seg{Role: RoleMuted}
		}
		mark.Text = "  " + padRight(mark.Text, c.mark)
		tail = append(tail, mark)
	}
	titleW := max(8, width-head.Width()-tail.Width())
	title := Seg{Text: padRight(Truncate(tr.title, titleW), titleW), Role: text}
	return FitLine(append(append(head, title), tail...), width)
}

// planPrioArrow is a task's priority after its state word: " ↑" high,
// " ↓" low, "" normal (Now's narrow prio, nowPrio; busmon-agy-p2-8).
func planPrioArrow(p string) string {
	switch p {
	case bus.PriorityHigh:
		return " " + GlyphUp
	case bus.PriorityLow:
		return " " + GlyphDownArrow
	}
	return ""
}

// planTabColumnsLine is the columns' names over the rows, dim (from 120
// columns).
func planTabColumnsLine(c planTabCols, width int) Line {
	tail := "  " + padRight("agent", c.agent) + "  " + padRight("state", c.state)
	head := "  " + padRight("#", planStepW) + " "
	titleW := max(8, width-Width(head)-Width(tail))
	return FitLine(Line{{Text: head + padRight("task", titleW) + tail, Role: RoleDim}}, width)
}
