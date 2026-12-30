package main

import (
	"cmp"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/internal/finedraw"
	"github.com/netbja/agent-bus-monitor/plan"
)

// The Plan drawn (board-plan PR E; plan-lifecycle r7 steps 8-9; Plan v2,
// board-v3-plan §5, step P1) from the model of plan_matrix_model.go: the
// summary line and its two counters (§2.5), the attention banner and the
// plan issues line, one line per group with its counts in words, the open
// group's tasks in tree order, and the two-line strip. Every count is the
// model's, so the summary and the group lines agree.

// planBarStages is the stages' order in the bars and in the counts after
// them (board-plan-chat-r3 §1.5, D§PR7: done, review, ready, blocked,
// waiting; merge beside review, working beside what is ready to start).
var planBarStages = [planStages]planStageOf{stageMerged, stageMerge, stageReview, stageWorking, stageReady, stageBlocked, stageWaits}

// planStageGlyph is a stage's cell in the bars: in colour █, its role telling
// the directive's four apart, ░ for what waits, and a shade for the two
// stages it does not name (▓ merge, ▒ working). Without colour each stage has
// its own: █ ▓ ▒ ─ × · ░, or # = + - x . _ without UTF-8.
func planStageGlyph(s planStageOf) string {
	if s < 0 || s >= planStages {
		return " "
	}
	switch {
	case drawCaps().Mode == finedraw.ModeASCII:
		return [...]string{"#", "=", "+", "-", "x", ".", "_"}[s]
	case th.Palette() == PaletteNone:
		return [...]string{GlyphBarFull, GlyphShadeDark, GlyphShadeMid, glyphHorizontal, GlyphTimes, GlyphNone, GlyphBarEmpty}[s]
	}
	return [...]string{GlyphBarFull, GlyphShadeDark, GlyphBarFull, GlyphShadeMid, GlyphBarFull, GlyphBarFull, GlyphBarEmpty}[s]
}

// planTier is the matrix's form by busmon's width (§6.3).
type planTier int

const (
	planTierNarrow   planTier = iota // below 100: group summaries and a compact tree
	planTierCounts                   // 100-119: counts per stage, details on selection
	planTierCompact                  // 120-159: compact step lists, +N for the rest
	planTierDetailed                 // 160-179: the review age, Impact when it fits
	planTierFull                     // 180 and wider: age, dependencies, Impact
)

// planTierOf is the tier of busmon's width.
func planTierOf(cols int) planTier {
	switch {
	case cols >= 180:
		return planTierFull
	case cols >= 160:
		return planTierDetailed
	case cols >= 120:
		return planTierCompact
	case cols >= 100:
		return planTierCounts
	}
	return planTierNarrow
}

// planGroupShort is a group's short name: its id clipped to 8 cells
// (r7 §B10.2), "" for Other.
func planGroupShort(id string) string { return clip(Preview(id), 8) }

// planTaskLabel names dep as seen from a task of group from: its step in
// the same group, <group short>:<step> across groups, its id clipped to 12
// when the plan does not hold it.
func planTaskLabel(mx planMatrix, from, dep string) string {
	t, ok := mx.Tasks[dep]
	switch {
	case !ok || t.Step == 0:
		return clip(Preview(dep), 12)
	case t.Group == from || t.Group == "":
		return strconv.Itoa(t.Step)
	}
	return planGroupShort(t.Group) + ":" + strconv.Itoa(t.Step)
}

// planGroupDone: every task of g is merged.
func planGroupDone(g planMatrixGroup) bool {
	return len(g.Tasks) > 0 && g.Counts.N[stageMerged] == len(g.Tasks)
}

// planIssueText is one plan issue in words (§6.2), labels as the strip
// reads them from group: "on a cycle with 2", "waits on gone, not in the
// plan".
func planIssueText(mx planMatrix, from string, is planIssue) string {
	if is.Kind == "cycle" {
		return "on a cycle with " + planTaskLabel(mx, from, is.On)
	}
	return "waits on " + planTaskLabel(mx, from, is.On) + ", not in the plan"
}

// planIssuesLine is the header's plan issues line (§6.2): the count, then
// each issue, its task named by group and step; nil with none.
func planIssuesLine(mx planMatrix, width int) Line {
	if len(mx.Issues) == 0 {
		return nil
	}
	var parts []string
	for _, is := range mx.Issues {
		t := mx.Tasks[is.Task]
		// "\x00" is no group's id: the task reads group:step.
		parts = append(parts, planTaskLabel(mx, "\x00", is.Task)+" "+planIssueText(mx, t.Group, is))
	}
	return FitLine(Line{{Text: fmt.Sprintf("plan issues: %d", len(mx.Issues)), Role: RoleError, Bold: true},
		{Text: " " + GlyphNone + " " + strings.Join(parts, " "+GlyphNone+" "), Role: RoleText}}, width)
}

// planDoneOnBoard is K (board-v3-plan §2.5): the rows whose stage is merged,
// their best card in the Board's Done, that the plan has not derived Done.
// Counted row by row, never as the difference of two totals.
func planDoneOnBoard(mx planMatrix) int {
	k := 0
	for _, id := range mx.Order {
		if t := mx.Tasks[id]; t.Stage == stageMerged && t.Row.State != plan.Done {
			k++
		}
	}
	return k
}

// planStageRole is a stage's colour, in the bars and in their counts
// (D§PR7): done and working green, merge and review the Plan's review blue,
// ready cyan, blocked red, waiting grey.
func planStageRole(s planStageOf) Role {
	switch s {
	case stageMerged, stageWorking:
		return RoleOK
	case stageMerge, stageReview:
		return RolePlanReview
	case stageReady:
		return RolePlanReady
	case stageBlocked:
		return RoleError
	}
	return RoleMuted
}

// planStageWords are n's stages after merged, each "N <stage>" when not 0
// (merge-ready never silently dropped, B§3.4), after sep, in the bar's order.
func planStageWords(n [planStages]int, sep string) Line {
	var l Line
	for _, s := range planBarStages[1:] {
		if n[s] == 0 {
			continue
		}
		l = append(l, Seg{Text: sep, Role: RoleDim}, Seg{Text: fmt.Sprintf("%d %s", n[s], s), Role: planStageRole(s)})
	}
	return l
}

// The bars' widths (20 cells a group, D§PR7; the plan's and the gap before it
// are the mock-up's), and the least one worth drawing.
const (
	planBarW      = 68
	planBarGap    = 5
	planGroupBarW = 20
	planBarMin    = 8
)

// planBarFit is a bar's width: want cells, fewer when only room are left,
// none under planBarMin: the counts are never cut for the bar.
func planBarFit(want, room int) int {
	if room < planBarMin {
		return 0
	}
	return min(want, room)
}

// planStackedBar is n's tasks in w cells (board-plan-chat-r3 §1.5): each
// stage its share, a stage with a task at least one cell (finedraw.Alloc).
func planStackedBar(n [planStages]int, w int) Line {
	counts := make([]int, planStages)
	for i, s := range planBarStages {
		counts[i] = n[s]
	}
	var l Line
	for i, cells := range finedraw.Alloc(counts, w) {
		if cells == 0 {
			continue
		}
		s, role := planBarStages[i], planStageRole(planBarStages[i])
		if s == stageWaits {
			role = RoleDim
		}
		l = append(l, Seg{Text: strings.Repeat(planStageGlyph(s), cells), Role: role})
	}
	return l
}

// planNameW is the plan's name's most cells on the summary line.
const planNameW = 24

// planDoneWord names plan.Count's tasks: "merged" when each of them was, else
// "done" (redesign build plan §5.1).
func planDoneWord(p planState) string {
	for _, r := range p.rows {
		if r.State == plan.Done && !plan.WasMerged(r, p.in) {
			return "done"
		}
	}
	return "merged"
}

// planSummaryLine is the Plan's first line (redesign build plan §5.1): its
// name, "N of M merged" (plan.Count, the header item's number), the stacked bar
// of every task's stage, "K done on the Board, not in the plan" when K is not 0
// (the bar has them done, as the Board does), each other stage not at 0 where
// no column has its total (words), then the read marks. The bar gives its
// cells before a word is cut.
func planSummaryLine(p planState, mx planMatrix, words bool, width int) Line {
	done, total := plan.Count(p.rows)
	count := strconv.Itoa(done)
	if p.partial {
		count += "?"
	}
	l := Line{{Text: clip(Preview(p.file.Plan), planNameW) + "   ", Role: RoleText, Bold: true},
		{Text: fmt.Sprintf("%s of %d %s", count, total, planDoneWord(p)), Role: RoleText, Bold: true}}
	var after Line
	sep := " " + GlyphNone + " "
	if k := planDoneOnBoard(mx); k > 0 {
		after = append(after, Seg{Text: sep, Role: RoleDim}, Seg{Text: fmt.Sprintf("%d done on the Board, not in the plan", k), Role: RoleMuted})
	}
	if words {
		after = append(after, planStageWords(mx.Counts.N, sep)...)
	}
	var marks []string
	if p.stale {
		marks = append(marks, "stale: master asks the drafter")
	}
	if p.partial {
		marks = append(marks, "a read failed: values kept")
	}
	if len(marks) > 0 {
		after = append(after, Seg{Text: "   " + strings.Join(marks, sep), Role: RoleMuted})
	}
	if bar := planStackedBar(mx.Counts.N, planBarFit(planBarW, width-l.Width()-after.Width()-planBarGap)); len(bar) > 0 {
		l = append(append(l, Seg{Text: strings.Repeat(" ", planBarGap), Role: RoleText}), bar...)
		if len(after) > 0 && after[0].Text == sep { // the bar parts the count from the words
			after[0] = Seg{Text: strings.Repeat(" ", Width(sep)), Role: RoleText}
		}
	}
	return FitLine(append(l, after...), width)
}

// planNumberWord is n in words, up to twelve.
func planNumberWord(n int) string {
	if n < 0 || n > 12 {
		return strconv.Itoa(n)
	}
	return [...]string{"no", "one", "two", "three", "four", "five", "six", "seven", "eight", "nine", "ten", "eleven", "twelve"}[n]
}

// planYouLine is what the plan's tasks want of the person, in words: "You: one
// merge, two answers and one task of yours", each amber number counted once; a
// kind with none is not said, nil with none at all. unread are the sources not
// read: the count leaves them out, and says so.
func planYouLine(mx planMatrix, unread []string, width int) Line {
	merges, answers, own := 0, 0, 0
	for _, t := range mx.Tasks {
		switch {
		case !t.waitsForYou():
		case t.column() == columnMerge:
			merges++
		case slices.ContainsFunc(t.Attn, func(a attnItem) bool { return a.entry() && a.Kind != "plan" }):
			answers++
		default:
			own++
		}
	}
	var parts []string
	say := func(n int, one, many string) {
		switch {
		case n == 1:
			parts = append(parts, "one "+one)
		case n > 1:
			parts = append(parts, planNumberWord(n)+" "+many)
		}
	}
	say(merges, "merge", "merges")
	say(answers, "answer", "answers")
	say(own, "task of yours", "tasks of yours")
	if len(parts) == 0 {
		return nil
	}
	text := parts[len(parts)-1]
	if n := len(parts) - 1; n > 0 {
		text = strings.Join(parts[:n], ", ") + " and " + text
	}
	l := Line{{Text: "You:", Role: RoleAttention, Bold: true}, {Text: " " + text, Role: RoleText}}
	if len(unread) > 0 {
		l = append(l, Seg{Text: "  ? " + strings.Join(unread, ", "), Role: RoleMuted})
	}
	return FitLine(l, width)
}

// The columns' line and the groups' cells (redesign build plan §5.1).
const (
	planTableMin = 110 // the cells the eight columns want: under them the inspector gives way, then the numbers
	planColW     = 9   // a column's cells when there is room
	planColTitle = 24  // the title's, before the numbers take theirs
	planColTail  = 3   // after the last column: what is at its right is not a number
)

// planTable places the columns, the same for every group: the title's width,
// each column's first cell and width, and whether a cell has the tasks'
// numbers or their count.
type planTable struct {
	title   int
	x, w    [planColumns]int
	numbers bool
}

// planTotals are the tasks under each column.
func planTotals(mx planMatrix) (n [planColumns]int) {
	for _, g := range mx.Groups {
		for c, ids := range g.Cells {
			n[c] += len(ids)
		}
	}
	return n
}

// planMergedCell is a group's "8/12".
func planMergedCell(g planMatrixGroup) string {
	return fmt.Sprintf("%d/%d", len(g.Cells[columnMerged]), len(g.Tasks))
}

// planCellCut is how many of ids a cell of w cells numbers, and the width of
// it: all, or the first ones, then "+3"; one at least.
func planCellCut(mx planMatrix, ids []string, w int) (n, width int) {
	used := 0
	n, width = 0, 0
	for i, id := range ids {
		if i > 0 {
			used++
		}
		used += len(strconv.Itoa(mx.Tasks[id].Step))
		cut := used
		if rest := len(ids) - i - 1; rest > 0 {
			cut += len(fmt.Sprintf(" +%d", rest))
		}
		if n == 0 || cut <= w {
			n, width = i+1, cut
		}
	}
	return n, width
}

// planTableOf places the columns in width cells. A column is as wide as its
// name and total, and as its narrowest cells; then the title, the numbers that
// do not fit, the title's rest and even columns share what is left, in that
// order.
func planTableOf(mx planMatrix, numbers bool, width int) planTable {
	t := planTable{numbers: numbers}
	var full [planColumns]int
	totals, title := planTotals(mx), 0
	for c := range planColumns {
		t.w[c] = len(fmt.Sprintf("%s %d", c, totals[c]))
	}
	for _, g := range mx.Groups {
		title = max(title, Width(Preview(g.Title)))
		t.w[columnMerged] = max(t.w[columnMerged], len(planMergedCell(g)))
		for c := columnMerge; numbers && c < planColumns; c++ {
			_, least := planCellCut(mx, g.Cells[c], 0)
			_, all := planCellCut(mx, g.Cells[c], width)
			t.w[c], full[c] = max(t.w[c], least), max(full[c], all)
		}
	}
	gap, room := 2, 0
	for ; ; gap-- {
		room = width - 2 - planColTail - gap*int(planColumns)
		for _, w := range t.w {
			room -= w
		}
		if gap == 1 || room >= min(title, planColTitle/2) {
			break
		}
	}
	room = max(room, 0)
	t.title = min(title, planColTitle, room)
	room -= t.title
	grow := func(want func(c planColumn) int) {
		more := make([]int, planColumns)
		for c := range planColumns {
			more[c] = max(0, want(c)-t.w[c])
		}
		for c, n := range shareCells(more, room) {
			t.w[c] += n
			room -= n
		}
	}
	grow(func(c planColumn) int { return full[c] })
	more := min(title-t.title, room)
	t.title, room = t.title+more, room-more
	grow(func(planColumn) int { return planColW })
	x := 2 + t.title + gap
	for c := range planColumns {
		t.x[c] = x
		x += t.w[c] + gap
	}
	return t
}

// planColumnRole is a column's colour: its stage's, amber for the person.
func planColumnRole(c planColumn) Role {
	if c == columnForYou {
		return RoleAttention
	}
	return planStageRole([planColumns]planStageOf{columnMerged: stageMerged, columnMerge: stageMerge, columnReview: stageReview,
		columnWorking: stageWorking, columnBlocked: stageBlocked, columnReady: stageReady, columnWaits: stageWaits}[c])
}

// planTableHead names the columns, each with its total: amber when a task in it
// waits for the person.
func planTableHead(mx planMatrix, t planTable, width int) Line {
	var l Line
	for c, n := range planTotals(mx) {
		role := RoleMuted
		if slices.ContainsFunc(mx.Groups, func(g planMatrixGroup) bool { return planCellWaits(mx, g.Cells[c]) }) {
			role = RoleAttention
		}
		l = planAt(l, t.x[c])
		l = append(l, Seg{Text: fmt.Sprintf("%s %d", planColumn(c), n), Role: role})
	}
	return FitLine(l, width)
}

// planCellWaits: one of ids waits for the person.
func planCellWaits(mx planMatrix, ids []string) bool {
	return slices.ContainsFunc(ids, func(id string) bool { return mx.Tasks[id].waitsForYou() })
}

// planAt is l padded to the cell x.
func planAt(l Line, x int) Line {
	if n := x - l.Width(); n > 0 {
		l = append(l, Seg{Text: strings.Repeat(" ", n), Role: RoleText})
	}
	return l
}

// planNumber is a task's number as drawn on its group's row: a click's target.
type planNumber struct {
	x, w int
	task string
}

// planTableRow is g's row under the columns: ▼ open or ▶ folded, its title
// bold, "8/12", then under each state its tasks' numbers, or their count, or ·;
// and where the numbers are.
func planTableRow(mx planMatrix, g planMatrixGroup, open bool, t planTable, width int) (Line, []planNumber) {
	mark := GlyphSelect
	if open {
		mark = GlyphDown
	}
	l := Line{{Text: mark + " ", Role: RoleText}, {Text: Truncate(Preview(g.Title), t.title), Role: RoleText, Bold: true}}
	merged := RoleMuted
	if planGroupDone(g) {
		merged = RoleOK
	}
	l = append(planAt(l, t.x[columnMerged]), Seg{Text: planMergedCell(g), Role: merged})
	var at []planNumber
	roleOf := func(c planColumn, ids ...string) Role {
		if planCellWaits(mx, ids) {
			return RoleAttention
		}
		return planColumnRole(c)
	}
	for c := columnMerge; c < planColumns; c++ {
		ids := g.Cells[c]
		l = planAt(l, t.x[c])
		if len(ids) == 0 {
			l = append(l, Seg{Text: GlyphNone, Role: RoleDim})
			continue
		}
		if !t.numbers {
			l = append(l, Seg{Text: strconv.Itoa(len(ids)), Role: roleOf(c, ids...)})
			continue
		}
		n, _ := planCellCut(mx, ids, t.w[c])
		for i, id := range ids[:n] {
			if i > 0 {
				l = append(l, Seg{Text: " ", Role: RoleText})
			}
			s := strconv.Itoa(mx.Tasks[id].Step)
			at = append(at, planNumber{x: l.Width(), w: len(s), task: id})
			l = append(l, Seg{Text: s, Role: roleOf(c, id)})
		}
		if rest := ids[n:]; len(rest) > 0 {
			l = append(l, Seg{Text: fmt.Sprintf(" +%d", len(rest)), Role: roleOf(c, rest...)})
		}
	}
	return FitLine(l, width), at
}

// planGroupCounts are g's counts in words: merged/total, then its other
// stages not at 0; a finished group "✓ all merged".
func planGroupCounts(g planMatrixGroup) Line {
	if planGroupDone(g) {
		return Line{{Text: GlyphDone + " all merged", Role: RoleOK}}
	}
	l := Line{{Text: fmt.Sprintf("%d/%d merged", g.Counts.N[stageMerged], len(g.Tasks)), Role: planStageRole(stageMerged)}}
	return append(l, planStageWords(g.Counts.N, " "+GlyphNone+" ")...)
}

// planGroupCols are the group rows' columns, the same for every group: the
// title's width, padded or only clipped to it, and the bar's.
type planGroupCols struct {
	title, bar int
	pad        bool
}

// planGroupColsOf sizes them in width cells: the longest title, clipped to a
// third and padded only when the longest counts still fit beside it, and the
// bar in what they leave.
func planGroupColsOf(mx planMatrix, width int) planGroupCols {
	var c planGroupCols
	counts := 0
	for _, g := range mx.Groups {
		c.title = max(c.title, Width(Preview(g.Title)))
		counts = max(counts, planGroupCounts(g).Width())
	}
	c.title = min(c.title, max(8, width/3))
	room := width - 2 - c.title - 2 - counts
	c.pad, c.bar = room >= 0, planBarFit(planGroupBarW, room-2)
	return c
}

// planGroupRow is g's line under 100 columns, where the columns do not fit
// (board-plan-chat-r3 §1.5): ▼ open or ▶ folded, its
// title bold, its stacked bar when it has room, then its counts in words.
func planGroupRow(mx planMatrix, g planMatrixGroup, open bool, c planGroupCols, width int) Line {
	mark := GlyphSelect
	if open {
		mark = GlyphDown
	}
	title := Truncate(Preview(g.Title), c.title)
	if c.pad {
		title = padRight(title, c.title)
	}
	l := Line{{Text: mark + " ", Role: RoleText}, {Text: title, Role: RoleText, Bold: true}, {Text: "  ", Role: RoleText}}
	if bar := planStackedBar(g.Counts.N, c.bar); len(bar) > 0 {
		l = append(append(l, bar...), Seg{Text: "  ", Role: RoleText})
	}
	return FitLine(append(l, planGroupCounts(g)...), width)
}

// planAttentionLine is the Plan's attention banner (board-v3-plan §5.2,
// B§3.5): one amber line for a stalled task, the diagnosis's own words;
// nil otherwise, never a line saying nothing waits. The person's own
// actions are the header's chip.
func planAttentionLine(d diagnosis, width int) Line {
	if d.Cause != "Stalled" {
		return nil
	}
	l := diagLine(d, width)
	for i := range l {
		l[i].Role = RoleAttention
	}
	return FitLine(append(Line{{Text: GlyphWarn + " ", Role: RoleAttention}}, l...), width)
}

// planConnectors are the tree's connectors of ids, drawn in that order
// (r7 §B10.2): ├─ └─ │ at every level, ASCII without UTF-8; a task whose
// parent is not drawn is a root.
func planConnectors(mx planMatrix, ids []string) map[string]string {
	shown := map[string]bool{}
	for _, id := range ids {
		shown[id] = true
	}
	parent := func(id string) string {
		if p := mx.Tasks[id].Parent; shown[p] {
			return p
		}
		return ""
	}
	last := map[string]string{} // a parent's last drawn child
	for _, id := range ids {
		if p := parent(id); p != "" {
			last[p] = id
		}
	}
	mid, end, bar, gap := GlyphTreeMid+glyphHorizontal+" ", GlyphTreeLast+glyphHorizontal+" ", glyphVertical+"  ", "   "
	if drawCaps().Mode == finedraw.ModeASCII {
		mid, end, bar = "|- ", "`- ", "|  "
	}
	out := map[string]string{}
	for _, id := range ids {
		p := parent(id)
		if p == "" {
			continue
		}
		conn := mid
		if last[p] == id {
			conn = end
		}
		seen := map[string]bool{id: true}
		for a := p; parent(a) != "" && !seen[a]; a = parent(a) { // each ancestor still with a child to come draws its bar
			seen[a] = true
			if last[parent(a)] == a {
				conn = gap + conn
			} else {
				conn = bar + conn
			}
		}
		out[id] = conn
	}
	return out
}

// planStageWord is a task's state word from its workflow stage (r7 §3's
// vocabulary): done, merge queue, review · <reviewers>, in progress,
// blocked (bold), ready (RolePlanReady), waits <step> +N (muted).
func planStageWord(mx planMatrix, t planMatrixTask) (word string, role Role, bold, muted bool) {
	switch t.Stage {
	case stageMerged:
		return "done", RoleMuted, false, true
	case stageMerge:
		return "merge queue", RoleText, false, false
	case stageReview:
		if len(t.Reviewers) > 0 {
			return "review " + GlyphNone + " " + strings.Join(t.Reviewers, ", "), RolePlanReview, false, false
		}
		return "review", RolePlanReview, false, false // review inside Plan (board-v3-plan §2.3, P2)
	case stageWorking:
		return "in progress", RoleText, false, false
	case stageBlocked:
		return "blocked", RoleText, true, false
	case stageReady:
		return "ready", RolePlanReady, false, false
	}
	w := "waits"
	if len(t.Unresolved) > 0 {
		w += " " + planTaskLabel(mx, t.Group, t.Unresolved[0])
		if len(t.Unresolved) > 1 {
			w += fmt.Sprintf(" +%d", len(t.Unresolved)-1)
		}
	}
	return w, RoleMuted, false, true
}

// planRowCols are an open group's row columns: the agent and state
// widths, the agent's clip, the draft's marks, and Impact when shown.
type planRowCols struct {
	agent, state, agentClip, mark int
	impact                        bool
}

// planRowColsOf sizes the task rows' columns over every task of the plan
// (the open group changes, the columns do not).
func planRowColsOf(p planState, mx planMatrix, full, impact bool) planRowCols {
	c := planRowCols{agent: Width("agent"), state: Width("state"), agentClip: 14, impact: impact}
	if !full {
		c.agentClip = 7
	}
	for _, t := range mx.Tasks {
		c.agent = max(c.agent, Width(clip(planAgent(t.Row), c.agentClip)))
		w, _, _, _ := planStageWord(mx, t)
		if len(t.Attn) > 0 {
			w += " ?"
		}
		if p.kept(t.Row) {
			w += " ?"
		}
		c.state = max(c.state, Width(w+planPrioArrow(t.Row.Task.Priority)))
		if mark, ok := draftMark(p, t.Row.Task.ID); ok {
			c.mark = max(c.mark, Width(mark.Text))
		}
	}
	return c
}

// planImpactW is the Impact column's width.
const planImpactW = 6

// planTaskRow is one task of an open group, width cells: its stable step,
// its connector and title (prefix stripped, clipped last), the agent, the
// state word with ? when it has an item (attention) and the priority arrow,
// the draft's mark, and Impact when shown. A waiting task is muted.
func planTaskRow(p planState, mx planMatrix, ix planTabIndex, t planMatrixTask, conn string, c planRowCols, width int) Line {
	word, role, bold, muted := planStageWord(mx, t)
	text := RoleText
	if muted {
		text = RoleMuted
	}
	head := Line{{Text: "  " + padRight(strconv.Itoa(t.Step), planStepW) + " ", Role: text}}
	if conn != "" {
		head = append(head, Seg{Text: conn, Role: text})
	}
	tail := Line{{Text: "  " + padRight(clip(planAgent(t.Row), c.agentClip), c.agent) + "  ", Role: text}, {Text: word, Role: role, Bold: bold}}
	used := Width(word)
	if len(t.Attn) > 0 {
		tail = append(tail, Seg{Text: " ?", Role: RoleAttention})
		used += 2
	}
	if p.kept(t.Row) {
		tail = append(tail, Seg{Text: " ?", Role: RoleMuted}) // derived from a value kept after a failed read
		used += 2
	}
	tail = append(tail, Seg{Text: padRight(planPrioArrow(t.Row.Task.Priority), c.state-used), Role: RoleDim})
	if c.mark > 0 {
		mark, ok := draftMark(p, t.Row.Task.ID)
		if !ok {
			mark = Seg{Role: RoleMuted}
		}
		mark.Text = "  " + padRight(mark.Text, c.mark)
		tail = append(tail, mark)
	}
	if c.impact {
		imp := GlyphNone
		if t.Impact > 0 {
			imp = strconv.Itoa(t.Impact)
		}
		tail = append(tail, Seg{Text: "  " + padLeft(imp, planImpactW), Role: text})
	}
	titleW := max(8, width-head.Width()-tail.Width())
	title := Seg{Text: padRight(Truncate(ix.title[t.Row.Task.ID], titleW), titleW), Role: text}
	return FitLine(append(append(head, title), tail...), width)
}

// planRowColumnsLine names an open group's columns, dim.
func planRowColumnsLine(c planRowCols, width int) Line {
	tail := "  " + padRight("agent", c.agent) + "  " + padRight("state", c.state)
	if c.mark > 0 {
		tail += "  " + strings.Repeat(" ", c.mark)
	}
	if c.impact {
		tail += "  " + padLeft("Impact", planImpactW)
	}
	head := "  " + padRight("#", planStepW) + " "
	titleW := max(8, width-Width(head)-Width(tail))
	return FitLine(Line{{Text: head + padRight("task", titleW) + tail, Role: RoleDim}}, width)
}

// planSourceSeries is the part of a task's title the row no longer shows:
// "Kanban step 4" of "Kanban step 4: five columns" (r7 §B10.3, §B10.4).
func planSourceSeries(title, shown string) string {
	if shown == "" || shown == title {
		return ""
	}
	return strings.TrimRight(strings.TrimSpace(strings.TrimSuffix(title, shown)), ": ")
}

// planWaitChain is a waiting task's chain to the first task that does not
// wait (r7 §B10.3): "which waits 7 → 3 is review · reviewer-codex 11h";
// a missing prerequisite ends it.
func planWaitChain(mx planMatrix, t planMatrixTask, now time.Time) string {
	var path []string
	seen := map[string]bool{t.Row.Task.ID: true}
	cur := t
	for len(cur.Unresolved) > 0 {
		dep := cur.Unresolved[0]
		path = append(path, planTaskLabel(mx, t.Group, dep))
		next, ok := mx.Tasks[dep]
		if !ok {
			return "which waits " + strings.Join(path, " "+GlyphArrowR+" ") + ", not in the plan"
		}
		if next.Stage != stageWaits || seen[dep] {
			word, _, _, _ := planStageWord(mx, next)
			s := "which waits " + strings.Join(path, " "+GlyphArrowR+" ") + " is " + word
			if next.Stage == stageReview && !next.ReviewSince.IsZero() {
				s += " " + humanAge(now.Sub(next.ReviewSince))
			}
			return s
		}
		seen[dep] = true
		cur = next
	}
	return ""
}

// planIdle is the agents among names whose own state is idle, sorted.
func planIdle(agents map[string]*agentState, names []string) []string {
	var out []string
	for _, n := range names {
		if a := agents[n]; a != nil && a.state == "idle" && !slices.Contains(out, n) {
			out = append(out, n)
		}
	}
	slices.Sort(out)
	return out
}

// planStripLines are the strip's two lines for task id (r7 §B10.3): where
// it is and its whole title with its source series; its agent and state,
// why, by state, and Impact with unlocks now.
func (m *Model) planStripLines(mx planMatrix, ix planTabIndex, id string) []Line {
	t, ok := mx.Tasks[id]
	if !ok {
		return nil
	}
	sep := Seg{Text: " " + GlyphNone + " ", Role: RoleMuted}
	where := strconv.Itoa(t.Step)
	if s := planGroupShort(t.Group); s != "" {
		where = s + " " + GlyphNone + " " + where
	}
	first := Line{{Text: where, Role: RoleText, Bold: true}, {Text: "  " + Preview(t.Row.Task.Title), Role: RoleText}}
	if src := planSourceSeries(Preview(t.Row.Task.Title), ix.title[id]); src != "" {
		first = append(first, Seg{Text: "  (" + src + ")", Role: RoleMuted})
	}
	word, role, bold, _ := planStageWord(mx, t)
	second := Line{{Text: planAgent(t.Row), Role: RoleText}, sep, {Text: word, Role: role, Bold: bold}}
	var why string
	switch {
	case len(t.Attn) > 0:
		if cmd := plan.PersonCommand(t.Row, m.snap.planState.forge); len(cmd) > 0 {
			why = "run: " + Preview(cmd[0])
		}
	case t.Stage == stageReview:
		why = "waits for " + cmp.Or(strings.Join(t.Reviewers, ", "), "no gate open")
		if !t.ReviewSince.IsZero() {
			why += " " + humanAge(m.now.Sub(t.ReviewSince))
		}
		var set []string
		if len(t.Reviewers) > 0 {
			queue := 0
			for _, o := range mx.Tasks {
				if o.Stage == stageReview && slices.ContainsFunc(o.Reviewers, func(r string) bool { return slices.Contains(t.Reviewers, r) }) {
					queue++
				}
				set = append(set, o.Reviewers...)
			}
			if queue > 1 {
				why += fmt.Sprintf(", %d PRs in its queue", queue)
			}
		}
		if idle := planIdle(m.snap.agents, set); len(idle) > 0 {
			why += " " + GlyphNone + " " + strings.Join(idle, ", ") + " idle"
		}
	case t.Stage == stageWaits:
		why = planWaitChain(mx, t, m.now)
		if len(t.Unresolved) > 1 { // §6.2: every unresolved prerequisite, the chain for the first
			var also []string
			for _, dep := range t.Unresolved[1:] {
				also = append(also, planTaskLabel(mx, t.Group, dep))
			}
			why += " " + GlyphNone + " also waits " + strings.Join(also, ", ")
		}
	case t.Stage == stageReady:
		n := 0
		for _, o := range mx.Tasks {
			if o.Row.Task.Owner == t.Row.Task.Owner && (o.Stage == stageWorking || o.Stage == stageReview) {
				n++
			}
		}
		why = fmt.Sprintf("nobody on it %s %s has %d in hand", GlyphNone, planAgent(t.Row), n)
	case t.Stage == stageMerge:
		why = planMergeReason(m.snap.mergeQ, t.Row.Task)
	}
	if why != "" {
		second = append(second, sep, Seg{Text: why, Role: RoleText})
	}
	for _, is := range mx.Issues { // §6.2: the task's plan issues, listed in the strip
		if is.Task == id {
			second = append(second, sep, Seg{Text: "plan issue: " + planIssueText(mx, t.Group, is), Role: RoleError})
		}
	}
	if t.Impact > 0 {
		imp := fmt.Sprintf("Impact %d", t.Impact)
		if len(t.UnlocksNow) > 0 {
			var names []string
			for _, u := range t.UnlocksNow {
				names = append(names, planTaskLabel(mx, t.Group, u))
			}
			imp += " " + GlyphNone + " unlocks now " + strings.Join(names, ", ")
		}
		second = append(second, sep, Seg{Text: imp, Role: RoleText})
	}
	return []Line{first, second} // whole: the inspector cuts them to its width (board-v3-plan §5.2)
}

// planMergeReason is the merge queue's reason for the PR carrying task
// (r7 §B10.3): an item's or a blocked item's reasons, "" none.
func planMergeReason(q bus.MergeQueueRecord, task plan.Task) string {
	for _, it := range append(slices.Clone(q.Items), q.Blocked...) {
		if slices.Contains(it.Subjects, task.ID) || task.Board != "" && slices.Contains(it.Subjects, task.Board) {
			return strings.Join(it.Reasons, ", ")
		}
	}
	return ""
}
