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

// The bars' widths (D§PR7: 20 cells a group; the plan's is the mock-up's),
// and the least one worth drawing.
const (
	planBarW      = 40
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

// planSummaryLine is the Plan's summary (board-plan-chat-r3 §1.5;
// board-v3-plan §2.5): the stacked bar of every task's stage, then the
// counts: "N/M done" (plan.Count, the header item's number: Done is not
// always a merge), "K done on the Board, not in the plan" when K is not 0
// (the bar has them done, as the Board does), each other stage not at 0, then
// the read marks.
func planSummaryLine(p planState, mx planMatrix, width int) Line {
	done, total := plan.Count(p.rows)
	count := fmt.Sprintf("%d/%d", done, total)
	if p.partial {
		count += "?"
	}
	l := Line{{Text: count + " done", Role: planStageRole(stageMerged), Bold: true}}
	if k := planDoneOnBoard(mx); k > 0 {
		l = append(l, Seg{Text: " " + GlyphNone + " ", Role: RoleDim}, Seg{Text: fmt.Sprintf("%d done on the Board, not in the plan", k), Role: RoleMuted})
	}
	l = append(l, planStageWords(mx.Counts.N, " "+GlyphNone+" ")...)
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
	if bar := planStackedBar(mx.Counts.N, planBarFit(planBarW, width-l.Width()-2)); len(bar) > 0 {
		l = append(append(bar, Seg{Text: "  ", Role: RoleText}), l...)
	}
	return FitLine(l, width)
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

// planGroupRow is g's line (board-plan-chat-r3 §1.5): ▼ open or ▶ folded, its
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
