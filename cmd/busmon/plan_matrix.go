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

// The Plan matrix drawn (board-plan PR E: board-plan-refinements §6.1,
// §6.3; plan-lifecycle r7 steps 8-9, §B10.1-§B10.3) from the model of
// plan_matrix_model.go: the header (the segmented bar, the diagnosis line,
// the For you line), the stage columns' names, one row per group with its
// mini bar and a cell per stage, the open group's tasks in tree order, and
// the two-line strip. Every count is the model's, so the legend, the column
// names and the rows agree.

// planCol is a matrix column: a workflow stage, or For you's overlay
// (§6.1: listed in its stage's cell too, never counted in the bar).
type planCol struct {
	stage  planStageOf
	forYou bool
}

// planMatrixCols are the columns in the bar's order, For you* after working
// and blocked always drawn (§6.1).
var planMatrixCols = [...]planCol{{stage: stageMerged}, {stage: stageMerge}, {stage: stageReview}, {stage: stageWorking},
	{forYou: true}, {stage: stageBlocked}, {stage: stageReady}, {stage: stageWaits}}

func (c planCol) label() string {
	if c.forYou {
		return "for you*"
	}
	return c.stage.String()
}

func (c planCol) count(pc planStageCounts) int {
	if c.forYou {
		return pc.ForYou
	}
	return pc.N[c.stage]
}

func (c planCol) holds(t planMatrixTask) bool {
	if c.forYou {
		return len(t.Attn) > 0
	}
	return t.Stage == c.stage
}

// planStageGlyph is a stage's cell in the bars (r7 §B10.1): █ merged, ▓
// merge, ▒ review, ░ working, × blocked, · ready, ─ waits; # = + - x . _
// without UTF-8.
func planStageGlyph(s planStageOf) string {
	if s < 0 || s >= planStages {
		return " "
	}
	if drawCaps().Mode == finedraw.ModeASCII {
		return [...]string{"#", "=", "+", "-", "x", ".", "_"}[s]
	}
	return [...]string{GlyphBarFull, GlyphShadeDark, GlyphShadeMid, GlyphBarEmpty, GlyphTimes, GlyphNone, glyphHorizontal}[s]
}

// planStageBar is the stages' bar, width cells (finedraw.Alloc's rule):
// waiting cells dim, the others plain; an empty plan a dim track.
func planStageBar(n [planStages]int, width int) Line {
	var l Line
	used := 0
	for s, c := range finedraw.Alloc(n[:], width) {
		if c == 0 {
			continue
		}
		role := RoleText
		if planStageOf(s) == stageWaits {
			role = RoleDim
		}
		l = append(l, Seg{Text: strings.Repeat(planStageGlyph(planStageOf(s)), c), Role: role})
		used += c
	}
	if used < width {
		l = append(l, Seg{Text: strings.Repeat(planStageGlyph(stageWaits), width-used), Role: RoleDim})
	}
	return l
}

// planMiniW is a group row's mini bar (r7 §B10.2).
const planMiniW = 10

// planTier is the matrix's form by busmon's width (§6.3).
type planTier int

const (
	planTierNarrow   planTier = iota // below 100: group summaries and a compact tree, no mini bars
	planTierCounts                   // 100-119: counts per stage, details on selection
	planTierCompact                  // 120-159: compact step lists, +N for the rest
	planTierDetailed                 // 160-179: the review age, Impact when it fits
	planTierFull                     // 180 and wider: age, dependencies, Impact
)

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

// planLayout is the tier the row width allows and its widths: a tier whose
// stage cells would be too narrow (8 cells for step lists, 3 for counts)
// gives way to the next one down.
type planLayout struct {
	tier        planTier
	title, cell int
}

// planCellGap separates two stage cells; planGroupLead is a group row's
// fold mark and its space.
const (
	planCellGap   = 1
	planGroupLead = 2
)

func planLayoutOf(tier planTier, rowW int) planLayout {
	for t := tier; t > planTierNarrow; t-- {
		title, least := 26, 8
		switch t {
		case planTierFull, planTierDetailed:
			title = 34
		case planTierCounts:
			title, least = 18, 3
		}
		cell := (rowW-planGroupLead-title-1-planMiniW-2)/len(planMatrixCols) - planCellGap
		if t >= planTierDetailed {
			cell = min(cell, 14)
		}
		if cell >= least {
			return planLayout{tier: t, title: title, cell: cell}
		}
	}
	return planLayout{tier: planTierNarrow}
}

// planMatrixIndent is where the stage cells start on a group row.
func (lay planLayout) indent() int { return planGroupLead + lay.title + 1 + planMiniW + 2 }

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

// planFitTokens joins tokens with a space in at most width cells, the ones
// that do not fit replaced by "+N" (never a token cut in two: §6.3).
func planFitTokens(tokens []string, width int) string {
	for k := len(tokens); k >= 0; k-- {
		parts := slices.Clone(tokens[:k])
		if k < len(tokens) {
			parts = append(parts, fmt.Sprintf("+%d", len(tokens)-k))
		}
		if s := strings.Join(parts, " "); Width(s) <= width {
			return s
		}
	}
	return ""
}

// planCellTokens are a group's tasks in column c, by step: the waits cell
// groups the tasks that wait on the same first prerequisite, the
// prerequisite after the last of them (`5 6 7←3`), from the compact tier.
func planCellTokens(mx planMatrix, g planMatrixGroup, c planCol, lay planLayout) []string {
	var ts []planMatrixTask
	for _, id := range g.Tasks {
		if t := mx.Tasks[id]; c.holds(t) {
			ts = append(ts, t)
		}
	}
	slices.SortStableFunc(ts, func(a, b planMatrixTask) int { return a.Step - b.Step })
	if c.forYou || c.stage != stageWaits || lay.tier < planTierCompact {
		out := make([]string, len(ts))
		for i, t := range ts {
			out[i] = strconv.Itoa(t.Step)
		}
		return out
	}
	var order []string
	by := map[string][]int{}
	for _, t := range ts {
		dep := ""
		if len(t.Unresolved) > 0 {
			dep = planTaskLabel(mx, g.ID, t.Unresolved[0])
		}
		if _, seen := by[dep]; !seen {
			order = append(order, dep)
		}
		by[dep] = append(by[dep], t.Step)
	}
	var out []string
	for _, dep := range order {
		steps := by[dep]
		for i, s := range steps {
			tok := strconv.Itoa(s)
			if i == len(steps)-1 && dep != "" {
				tok += GlyphArrowL + dep
			}
			out = append(out, tok)
		}
	}
	return out
}

// planGroupDone: every task of g is merged.
func planGroupDone(g planMatrixGroup) bool {
	return len(g.Tasks) > 0 && g.Counts.N[stageMerged] == len(g.Tasks)
}

// planCell is g's cell in column c, lay.cell cells wide: its count at the
// counts tier, else its steps with +N; the review cell's oldest age from the
// detailed tier, bold at 8h; a finished group's merged cell "all merged";
// an empty cell a dim ·.
func planCell(mx planMatrix, g planMatrixGroup, c planCol, lay planLayout, now time.Time) Line {
	w := lay.cell
	n := c.count(g.Counts)
	if n == 0 {
		return Line{{Text: padRight(GlyphNone, w), Role: RoleDim}}
	}
	if lay.tier == planTierCounts {
		return Line{{Text: padRight(strconv.Itoa(n), w), Role: RoleText}}
	}
	if !c.forYou && c.stage == stageMerged && planGroupDone(g) && Width("all merged") <= w {
		return Line{{Text: padRight("all merged", w), Role: RoleText}}
	}
	var age Seg
	if !c.forYou && c.stage == stageReview && lay.tier >= planTierDetailed {
		var oldest time.Time
		for _, id := range g.Tasks {
			if t := mx.Tasks[id]; t.Stage == stageReview && !t.ReviewSince.IsZero() && (oldest.IsZero() || t.ReviewSince.Before(oldest)) {
				oldest = t.ReviewSince
			}
		}
		if !oldest.IsZero() {
			age = Seg{Text: "  " + humanAge(now.Sub(oldest)), Role: RoleText, Bold: now.Sub(oldest) >= 8*time.Hour}
		}
	}
	steps := planFitTokens(planCellTokens(mx, g, c, lay), w-Width(age.Text))
	if steps == "" { // not even +N beside the age: the age goes
		age, steps = Seg{}, planFitTokens(planCellTokens(mx, g, c, lay), w)
	}
	l := Line{{Text: steps, Role: RoleText}}
	if age.Text != "" {
		l = append(l, age)
	}
	return append(l, Seg{Text: strings.Repeat(" ", max(0, w-l.Width())), Role: RoleText})
}

// planBoldCol is the column the diagnosis names (r7 §B10.2: bold in the
// column names), -1 none.
func planBoldCol(d diagnosis) int {
	want := planCol{stage: -1}
	switch d.Cause {
	case "Reviewing":
		want = planCol{stage: stageReview}
	case "Next to land":
		want = planCol{stage: stageMerge}
	case "Moving":
		want = planCol{stage: stageWorking}
	case "Blocked":
		want = planCol{stage: stageBlocked}
	case "Waits on you":
		want = planCol{forYou: true}
	}
	for i, c := range planMatrixCols {
		if c == want {
			return i
		}
	}
	return -1
}

// planColumnsLine is the stage columns' names and the plan's counts over the
// group rows: names dim, ready in RoleOK, the column the diagnosis names
// bold; a name clipped before its count when the cell is narrow.
func planColumnsLine(c planStageCounts, lay planLayout, bold int, width int) Line {
	l := Line{{Text: strings.Repeat(" ", lay.indent()), Role: RoleDim}}
	for i, col := range planMatrixCols {
		num := strconv.Itoa(col.count(c))
		name := col.label()
		if room := lay.cell - 1 - Width(num); Width(name) > room {
			name = Truncate(name, max(1, room))
			if col.forYou && room > 1 { // the * the help explains survives the clip
				name = Truncate(strings.TrimSuffix(col.label(), "*"), room-1) + "*"
			}
		}
		role := RoleDim
		if !col.forYou && col.stage == stageReady {
			role = RoleOK
		}
		l = append(l, Seg{Text: name, Role: role, Bold: i == bold}, Seg{Text: " " + num, Role: RoleText, Bold: i == bold})
		if pad := lay.cell + planCellGap - Width(name) - 1 - Width(num); pad > 0 {
			l = append(l, Seg{Text: strings.Repeat(" ", pad), Role: RoleDim})
		}
	}
	return FitLine(l, width)
}

// planGroupRow is g's matrix row: ▼ open or ▶ folded, its title bold and
// clipped, its mini bar, a cell per column; below the counts tier, its
// summary: merged/total and its other non-empty stages in words.
func planGroupRow(mx planMatrix, g planMatrixGroup, lay planLayout, open bool, now time.Time, width int) Line {
	mark := GlyphSelect
	if open {
		mark = GlyphDown
	}
	title := Preview(g.Title)
	if lay.tier == planTierNarrow {
		l := Line{{Text: mark + " ", Role: RoleText}, {Text: Truncate(title, max(8, width/3)), Role: RoleText, Bold: true},
			{Text: fmt.Sprintf("  %d/%d", g.Counts.N[stageMerged], len(g.Tasks)), Role: RoleText}}
		for _, c := range planMatrixCols[1:] {
			if n := c.count(g.Counts); n > 0 {
				l = append(l, Seg{Text: " " + GlyphNone + " ", Role: RoleMuted}, Seg{Text: fmt.Sprintf("%d %s", n, c.label()), Role: RoleText})
			}
		}
		return FitLine(l, width)
	}
	l := Line{{Text: mark + " ", Role: RoleText}, {Text: padRight(Truncate(title, lay.title), lay.title), Role: RoleText, Bold: true}, {Text: " ", Role: RoleText}}
	l = append(l, planStageBar(g.Counts.N, planMiniW)...)
	l = append(l, Seg{Text: "  ", Role: RoleText})
	for _, c := range planMatrixCols {
		l = append(l, planCell(mx, g, c, lay, now)...)
		l = append(l, Seg{Text: strings.Repeat(" ", planCellGap), Role: RoleText})
	}
	return FitLine(l, width)
}

// planForYouLine is the header's third line (r7 §B10.1, §6.1): the items
// in this plan, the first task asking (enter opens its page); else nothing
// open, and who the diagnosis waits on; then the items outside the plan.
func planForYouLine(mx planMatrix, d diagnosis, outside int, width int) Line {
	var l Line
	if n := mx.Counts.Items; n > 0 {
		first := ""
		for _, id := range mx.Order {
			if len(mx.Tasks[id].Attn) > 0 {
				first = id
				break
			}
		}
		t := mx.Tasks[first]
		who := strconv.Itoa(t.Step)
		if s := planGroupShort(t.Group); s != "" {
			who = s + " " + who
		}
		q := "questions"
		if n == 1 {
			q = "question"
		}
		l = Line{{Text: fmt.Sprintf("For you · %d %s: %s asks %s · enter opens it", n, q, who, Preview(t.Row.Task.Title)), Role: RoleAttention}}
	} else {
		rest := " · nothing · no open question in this plan"
		if who := planForYouWho(mx, d); who != "" {
			rest += "; it waits on " + who + ", not you"
		}
		l = Line{{Text: "For you", Role: RoleText, Bold: true}, {Text: rest, Role: RoleDim}}
	}
	if outside > 0 {
		l = append(l, Seg{Text: fmt.Sprintf(" · %d outside this plan", outside), Role: RoleMuted})
	}
	return FitLine(l, width)
}

// planForYouWho is who the stuck line names (r7 §B10.1 line 3): in review
// the reviewers holding the plan's open gates, next to land the merge
// queue, a cause with an agent that agent; "" when the plan is moving
// (the clause alone) or the cause waits on the person.
func planForYouWho(mx planMatrix, d diagnosis) string {
	switch d.Cause {
	case "Reviewing":
		var who []string
		for _, t := range mx.Tasks {
			if t.Stage == stageReview {
				for _, r := range t.Reviewers {
					if !slices.Contains(who, r) {
						who = append(who, r)
					}
				}
			}
		}
		if len(who) == 0 {
			return "the reviewers"
		}
		slices.Sort(who)
		return Preview(strings.Join(who, ", "))
	case "Next to land":
		return "the merge queue"
	case "Waits on you":
		return ""
	}
	return Preview(d.Agent)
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

// planHeaderBar is the header's first line (r7 §B10.1, §6.1): the
// release's bar (a quarter of the width, 10 to 40 cells), the For you items
// right after it in attention, merged/total bold, the read marks, then the
// legend with each count when it fits whole.
func planHeaderBar(p planState, mx planMatrix, width int) Line {
	barW := min(40, max(10, width/4))
	l := planStageBar(mx.Counts.N, barW)
	if n := mx.Counts.Items; n > 0 {
		l = append(l, Seg{Text: fmt.Sprintf(" ?%d", n), Role: RoleAttention})
	}
	count := fmt.Sprintf("%d/%d", mx.Counts.N[stageMerged], len(mx.Tasks))
	if p.partial {
		count += "?"
	}
	l = append(l, Seg{Text: "  " + count + " merged", Role: RoleText, Bold: true})
	var marks []string
	if p.stale {
		marks = append(marks, "stale: master asks the drafter")
	}
	if p.partial {
		marks = append(marks, "a read failed: values kept")
	}
	if len(marks) > 0 {
		l = append(l, Seg{Text: "   " + strings.Join(marks, " "+GlyphNone+" "), Role: RoleMuted})
	}
	var legend []string
	for s := range planStages {
		legend = append(legend, fmt.Sprintf("%s %d %s", planStageGlyph(s), mx.Counts.N[s], s))
	}
	if lg := "   " + strings.Join(legend, "  "); l.Width()+Width(lg) <= width {
		l = append(l, Seg{Text: lg, Role: RoleMuted})
	}
	return FitLine(l, width)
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
// blocked (bold), ready (RoleOK), waits <step> +N (muted).
func planStageWord(mx planMatrix, t planMatrixTask) (word string, role Role, bold, muted bool) {
	switch t.Stage {
	case stageMerged:
		return "done", RoleMuted, false, true
	case stageMerge:
		return "merge queue", RoleText, false, false
	case stageReview:
		if len(t.Reviewers) > 0 {
			return "review " + GlyphNone + " " + strings.Join(t.Reviewers, ", "), RoleText, false, false
		}
		return "review", RoleText, false, false
	case stageWorking:
		return "in progress", RoleText, false, false
	case stageBlocked:
		return "blocked", RoleText, true, false
	case stageReady:
		return "ready", RoleOK, false, false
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
func (m *Model) planStripLines(mx planMatrix, ix planTabIndex, id string, width int) []Line {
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
	return []Line{FitLine(first, width), FitLine(second, width)}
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
