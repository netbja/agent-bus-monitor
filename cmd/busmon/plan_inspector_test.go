package main

import (
	"slices"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/netbja/agent-bus-monitor/bus"
)

// board-v3-plan step P2 (§5.2): the Plan's inspector (at the right from
// 120 columns, under the tree below), L hiding it, group rows
// selectable, the Unplanned fold line, review in RolePlanReview.

// rectRows is the screen's text inside r, one string per row.
func rectRows(screen string, r Rect) []string {
	lines := strings.Split(screen, "\n")
	var out []string
	for y := r.Y; y < r.Y+r.H && y < len(lines); y++ {
		row := []rune(lines[y])
		out = append(out, strings.TrimRight(string(row[min(r.X, len(row)):min(r.X+r.W, len(row))]), " "))
	}
	return out
}

// texts are ls' texts.
func texts(ls []Line) []string {
	var out []string
	for _, l := range ls {
		out = append(out, l.text())
	}
	return out
}

// hasLine: one of ls reads exactly s.
func hasLine(ls []Line, s string) bool { return slices.Contains(texts(ls), s) }

// The Board's inspector width, a gap, the tree the rest, while the columns keep
// their 110 cells beside it (redesign build plan §5.1); else none.
func TestPlanInspectorWidths(t *testing.T) {
	for _, c := range []struct {
		w, insp, tree int
		right         bool
	}{{116, 0, 116, false}, {144, 0, 144, false}, {145, 36, 108, true}, {160, 40, 119, true}, {220, 55, 164, true}, {240, 56, 183, true}, {115, 0, 115, false}, {76, 0, 76, false}} {
		insp, tree, right := planInspectorWidth(c.w)
		if insp != c.insp || tree != c.tree || right != c.right {
			t.Errorf("w=%d: %d %d %v, want %d %d %v", c.w, insp, tree, right, c.insp, c.tree, c.right)
		}
	}
}

// Where the columns keep their cells beside it the inspector is at the right of
// the tree and no strip is under it; at 119, and at 140, the strip is under it.
func TestPlanInspectorAtTheRight(t *testing.T) {
	pinLocal(t)
	m := planSelectByKeys(t, matrixShell(t, 164, 45), "k5")
	r := m.lists.plan.RightRect()
	if r.W != 40+1 || m.lists.plan.BottomRect().H != 0 {
		t.Fatalf("164: right %+v, bottom %+v", r, m.lists.plan.BottomRect())
	}
	right := strings.Join(rectRows(m.grid().plain(), r), "\n")
	if !strings.Contains(right, "Kanban step 5") || !strings.Contains(right, "waits") {
		t.Fatalf("the inspector does not show k5:\n%s", right)
	}
	for _, it := range m.lists.plan.items {
		if w := it.Line.Width(); !it.Wide && w > 119 || it.Wide && w > 119+listGutter {
			t.Errorf("a tree row wider than the tree (%d): %q", w, it.Line.text())
		}
	}
	for _, w := range []int{119, 140} {
		n := planSelectByKeys(t, matrixShell(t, w, 45), "k5")
		if n.lists.plan.RightRect().W != 0 || n.lists.plan.BottomRect().H != planDetailRows {
			t.Fatalf("%d: right %+v, bottom %+v", w, n.lists.plan.RightRect(), n.lists.plan.BottomRect())
		}
	}
}

// One model, two layouts: the same selection at 119 columns and at 164 gives the
// same lines; the strip shows the first two, the inspector all, each cut to
// its width.
func TestPlanInspectorSameLinesInBothLayouts(t *testing.T) {
	pinLocal(t)
	for _, id := range []string{"k1", "k5", "m1", "f1", "k4"} {
		a := planSelectByKeys(t, matrixShell(t, 119, 45), id)
		b := planSelectByKeys(t, matrixShell(t, 164, 45), id)
		ma, mb := a.planInspectorModel(), b.planInspectorModel()
		if !slices.Equal(texts(ma), texts(mb)) || len(ma) < 3 {
			t.Fatalf("%s: 119 %q\n164 %q", id, texts(ma), texts(mb))
		}
		sw := a.lists.plan.BottomRect().W - 2
		strip := a.planTabDetail(sw)
		for i := range 2 {
			if got, want := strip[1+i].text(), FitLine(ma[i], sw).text(); got != want {
				t.Errorf("%s strip %d: %q, want %q", id, i, got, want)
			}
		}
		right := b.planInspectorLines(40)
		for i := range mb {
			if got, want := right[i].text(), FitLine(mb[i], 40).text(); got != want {
				t.Errorf("%s inspector %d: %q, want %q", id, i, got, want)
			}
		}
		drawn := rectRows(b.grid().plain(), b.lists.plan.RightRect())
		if !slices.ContainsFunc(drawn, func(s string) bool { return strings.Contains(s, strings.TrimRight(FitLine(mb[0], 40).text(), " ")) }) {
			t.Errorf("%s: the inspector's first line is not drawn:\n%s", id, strings.Join(drawn, "\n"))
		}
	}
}

// The successors are planUnblocks'; depends on names the prerequisites; a
// task with neither draws neither line.
func TestPlanInspectorSuccessorsAndDepends(t *testing.T) {
	pinLocal(t)
	m := planSelectByKeys(t, matrixShell(t, 164, 45), "k3")
	p := m.snap.planState
	want := planUnblocks(planTabIndexOf(p), p.rows, "k3")
	if want == "" || !hasLine(m.planInspectorModel(), "unblocks "+want) {
		t.Fatalf("k3: want unblocks %q in %q", want, texts(m.planInspectorModel()))
	}
	m = planSelectByKeys(t, m, "k5")
	mx := planMatrixOf(m.snap.planState, boardCardsOf(m.board))
	if dep := "depends on " + planTaskLabel(mx, "kanban", "k3"); !hasLine(m.planInspectorModel(), dep) {
		t.Fatalf("k5: want %q in %q", dep, texts(m.planInspectorModel()))
	}
	m = planSelectByKeys(t, m, "k1")
	for _, l := range texts(m.planInspectorModel()) {
		if strings.HasPrefix(l, "depends on") || strings.HasPrefix(l, "unblocks") {
			t.Errorf("k1 has no prerequisite and no successor: %q", l)
		}
	}
}

// "Board: <column>" from the task's best card; no card, no line.
func TestPlanInspectorBoardColumn(t *testing.T) {
	pinLocal(t)
	m := planSelectByKeys(t, matrixShell(t, 164, 45), "k1")
	if !hasLine(m.planInspectorModel(), "Board: Review") {
		t.Fatalf("k1: %q", texts(m.planInspectorModel()))
	}
	m = planSelectByKeys(t, m, "f1")
	if !hasLine(m.planInspectorModel(), "Board: In progress") {
		t.Fatalf("f1: %q", texts(m.planInspectorModel()))
	}
	m = planSelectByKeys(t, m, "k4")
	for _, l := range texts(m.planInspectorModel()) {
		if strings.HasPrefix(l, "Board:") {
			t.Errorf("k4 has no card: %q", l)
		}
	}
}

// L hides the inspector (the tree takes the whole width, and below 120 the
// strip goes too) and shows it again; on the Board it does nothing; in the
// filter's line it is typed.
func TestPlanInspectorL(t *testing.T) {
	pinLocal(t)
	m := keys(t, matrixShell(t, 164, 45), 'L')
	if m.lists.plan.RightRect().W != 0 || m.lists.plan.BottomRect().H != 0 {
		t.Fatalf("L: right %+v bottom %+v", m.lists.plan.RightRect(), m.lists.plan.BottomRect())
	}
	if w := slices.MaxFunc(m.lists.plan.items, func(a, b ListItem) int { return a.Line.Width() - b.Line.Width() }).Line.Width(); w <= 119+listGutter {
		t.Errorf("hidden: the tree is still %d wide", w)
	}
	if m = keys(t, m, 'L'); m.lists.plan.RightRect().W != 41 {
		t.Fatalf("L again: right %+v", m.lists.plan.RightRect())
	}
	n := keys(t, matrixShell(t, 119, 45), 'L')
	if n.lists.plan.BottomRect().H != 0 {
		t.Fatalf("119, L: the strip stays %+v", n.lists.plan.BottomRect())
	}
	b := keys(t, matrixShell(t, 164, 45), '1', 'L', '2')
	if b.ui.plan.noInspector || b.lists.plan.RightRect().W != 41 {
		t.Fatalf("L on the Board hid the Plan's inspector")
	}
	f := keys(t, matrixShell(t, 164, 45), 'f', 'L')
	if f.ui.edit != "L" || f.ui.plan.noInspector {
		t.Fatalf("L in the filter's line: %q, hidden %v", f.ui.edit, f.ui.plan.noInspector)
	}
}

// Resized across 160, the selection, its open group and the hidden flag
// stay; only the layout changes.
func TestPlanInspectorKeptAcrossResize(t *testing.T) {
	pinLocal(t)
	m := planSelectByKeys(t, matrixShell(t, 200, 45), "m3")
	visible := func(m Model, when string) {
		t.Helper()
		if m.lists.plan.Selected() != planTabTask+"m3" {
			t.Fatalf("%s: selected %q", when, m.lists.plan.Selected())
		}
		screen := m.grid().plain()
		if !strings.Contains(screen, "m and p, merge approved") || !strings.Contains(screen, "stale and rewritten approvals") {
			t.Fatalf("%s: m3 or its open group not drawn:\n%s", when, screen)
		}
	}
	for _, w := range []int{140, 200} {
		m = step(t, m, tea.WindowSizeMsg{Width: w, Height: 45})
		visible(m, "resize")
	}
	if m.lists.plan.RightRect().W == 0 {
		t.Fatal("200: no inspector")
	}
	m = keys(t, m, 'L')
	for _, w := range []int{140, 200} {
		m = step(t, m, tea.WindowSizeMsg{Width: w, Height: 45})
		visible(m, "hidden, resize")
		if !m.ui.plan.noInspector || m.lists.plan.RightRect().W != 0 || m.lists.plan.BottomRect().H != 0 {
			t.Fatalf("%d: the hidden flag was lost", w)
		}
	}
}

// groupLast is the last task of group g in the drawn order.
func groupTasks(t *testing.T, m Model, g string) []string {
	t.Helper()
	mx := planMatrixOf(m.snap.planState, boardCardsOf(m.board))
	var out []string
	for _, id := range m.ui.plan.order {
		if mx.Tasks[id].Group == g {
			out = append(out, id)
		}
	}
	if len(out) == 0 {
		t.Fatalf("no task of %s in %v", g, m.ui.plan.order)
	}
	return out
}

// Group rows are stops (master, 1797754603363-0): j from a group's last
// task stops on the next group's row, its own group still open; j again its
// first task; k from a first task its group's row, and k again the
// previous group's last task.
func TestPlanGroupRowByJAndK(t *testing.T) {
	pinLocal(t)
	m := matrixShell(t, 164, 45)
	kan, mer := groupTasks(t, m, "kanban"), groupTasks(t, m, "merge")
	m = planSelectByKeys(t, m, kan[len(kan)-1])
	if m = keys(t, m, 'j'); m.lists.plan.Selected() != planTabGroup+"merge" {
		t.Fatalf("j from kanban's last: %q", m.lists.plan.Selected())
	}
	if !slices.ContainsFunc(m.lists.plan.items, func(it ListItem) bool { return it.Key == planTabTask+kan[0] }) {
		t.Fatalf("kanban folded on merge's row")
	}
	if m = keys(t, m, 'j'); m.lists.plan.Selected() != planTabTask+mer[0] {
		t.Fatalf("j from merge's row: %q, want %s", m.lists.plan.Selected(), mer[0])
	}
	if m = keys(t, m, 'k'); m.lists.plan.Selected() != planTabGroup+"merge" {
		t.Fatalf("k from merge's first: %q", m.lists.plan.Selected())
	}
	if m = keys(t, m, 'k'); m.lists.plan.Selected() != planTabTask+kan[len(kan)-1] {
		t.Fatalf("k from merge's row: %q, want %s", m.lists.plan.Selected(), kan[len(kan)-1])
	}
	if m = keys(t, m, 'k'); m.lists.plan.Selected() == planTabGroup+"kanban" {
		t.Fatalf("k from kanban's last task jumped to its row")
	}
}

// The first group's row: k from the first task; and a click on a group's
// row opens it, selected; enter on it folds it.
func TestPlanGroupRowByClickAndEnter(t *testing.T) {
	pinLocal(t)
	m := matrixShell(t, 164, 45)
	kan := groupTasks(t, m, "kanban")
	m = planSelectByKeys(t, m, kan[0])
	if m = keys(t, m, 'k'); m.lists.plan.Selected() != planTabGroup+"kanban" {
		t.Fatalf("k from the first task: %q", m.lists.plan.Selected())
	}
	m = planSelectByKeys(t, m, kan[0])
	m.grid()
	l := m.lists.plan
	i := slices.IndexFunc(l.items, func(it ListItem) bool { return it.Key == planTabGroup+"follow" })
	if i < 0 {
		t.Fatal("no follow group row")
	}
	x, y, _, _ := l.inner()
	m = clickAt(t, m, x+4, y+i-l.top)
	if m.lists.plan.Selected() != planTabGroup+"follow" {
		t.Fatalf("click on follow's row: %q", m.lists.plan.Selected())
	}
	was := slices.Contains(openGroups(m), "follow")
	if m = keys(t, m, kEnter); m.lists.plan.Selected() != planTabGroup+"follow" || slices.Contains(openGroups(m), "follow") == was {
		t.Fatalf("enter on follow's row: %q, open %v, were follow's %v", m.lists.plan.Selected(), openGroups(m), was)
	}
}

// A group selected: the inspector shows its counts and its blocked tasks.
func TestPlanInspectorOnAGroup(t *testing.T) {
	pinLocal(t)
	blocked := func(st *shared) {
		matrixSet(st)
		for i := range st.requests {
			if st.requests[i].Task == "f1" {
				st.requests[i].State = "blocked"
			}
		}
	}
	m := keys(t, planShellWith(t, matrixPlan(), 164, 45, blocked), '2')
	m = planSelectByKeys(t, m, groupTasks(t, m, "follow")[0])
	m = keys(t, m, 'k')
	if m.lists.plan.Selected() != planTabGroup+"follow" {
		t.Fatalf("not on follow's row: %q", m.lists.plan.Selected())
	}
	mx := planMatrixOf(m.snap.planState, boardCardsOf(m.board))
	g := mx.Groups[slices.IndexFunc(mx.Groups, func(g planMatrixGroup) bool { return g.ID == "follow" })]
	lines := m.planInspectorModel()
	if !strings.Contains(lines[0].text(), "Model follow") {
		t.Fatalf("the group's title: %q", texts(lines))
	}
	if want := strings.TrimPrefix(planStageWords(g.Counts.N, " · ").text(), " · "); !slices.ContainsFunc(texts(lines), func(s string) bool { return strings.Contains(s, want) }) {
		t.Errorf("no counts %q in %q", want, texts(lines))
	}
	if want := "blocked " + planTaskLabel(mx, "follow", "f1"); !hasLine(lines, want) {
		t.Errorf("no %q in %q", want, texts(lines))
	}
	n := keys(t, matrixShell(t, 164, 45), 'k')
	n = planSelectByKeys(t, n, groupTasks(t, n, "follow")[0])
	n = keys(t, n, 'k')
	for _, l := range texts(n.planInspectorModel()) {
		if strings.HasPrefix(l, "blocked") {
			t.Errorf("no task blocked, yet %q", l)
		}
	}
}

// The tree's review word and the inspector's state are in RolePlanReview.
func TestPlanReviewInPlanReview(t *testing.T) {
	pinLocal(t)
	m := planSelectByKeys(t, matrixShell(t, 164, 45), "k1")
	var row Line
	for _, it := range m.lists.plan.items {
		if it.Key == planTabTask+"k1" {
			row = it.Line
		}
	}
	if !segIn(row, "review", RolePlanReview) {
		t.Errorf("tree row: %#v", row)
	}
	if !segIn(m.planInspectorModel()[1], "review", RolePlanReview) {
		t.Errorf("inspector: %#v", m.planInspectorModel()[1])
	}
	for _, rev := range [][]string{nil, {"foureyes"}} { // no gate open yet, and a reviewer named
		word, role, _, _ := planStageWord(planMatrix{}, planMatrixTask{planStaged: planStaged{Stage: stageReview, Reviewers: rev}})
		if !strings.HasPrefix(word, "review") || role != RolePlanReview {
			t.Errorf("reviewers %v: %q in %v", rev, word, role)
		}
	}
}

// Never colour alone: each stage's word is in the drawing without colour.
func TestPlanStateWordsWithoutColour(t *testing.T) {
	pinLocal(t)
	screen := planTabText(everyGroup(t, matrixShell(t, 200, 60, 'd')))
	for _, w := range []string{"review", "merge queue", "in progress", "ready", "waits", "done"} {
		if !strings.Contains(screen, w) {
			t.Errorf("no %q in the Plan drawn:\n%s", w, screen)
		}
	}
}

// Unplanned is one folded line, the to-sort count in the Attention role
// (never hidden by the fold); enter unfolds it to today's items.
func TestPlanUnplannedFoldLine(t *testing.T) {
	pinLocal(t)
	m := foldedUnplanned(t, unplannedFixture())
	var fold ListItem
	for _, it := range m.lists.plan.items {
		if it.Key == planTabUnplanned+planUnplannedFoldKey {
			fold = it
		}
	}
	if got := fold.Line.text(); !strings.HasPrefix(got, GlyphSelect+" Unplanned "+GlyphNone+" 3 merged outside plan "+GlyphNone+" 2 to sort") {
		t.Fatalf("fold line %q", got)
	}
	if !segIn(fold.Line, "2 to sort", RoleAttention) {
		t.Errorf("to sort not in Attention: %#v", fold.Line)
	}
	if slices.ContainsFunc(planListText(m), func(s string) bool { return strings.Contains(s, "pr #835") || strings.Contains(s, "#835") }) {
		t.Fatalf("folded, yet an item is listed: %q", planListText(m))
	}
	m.lists.plan.Select(fold.Key)
	m = keys(t, m, kEnter)
	if !slices.ContainsFunc(planListText(m), func(s string) bool { return strings.Contains(s, "835") }) {
		t.Fatalf("enter did not unfold: %q", planListText(m))
	}
	if !strings.HasPrefix(planItemLine(t, m, fold.Key), GlyphDown+" Unplanned") {
		t.Errorf("unfolded line %q", planItemLine(t, m, fold.Key))
	}
	all := allSorted(unplannedFixture())
	n := foldedUnplanned(t, all)
	for _, it := range n.lists.plan.items {
		if it.Key == planTabUnplanned+planUnplannedFoldKey && (strings.Contains(it.Line.text(), "to sort") || slices.ContainsFunc(it.Line, func(s Seg) bool { return s.Role == RoleAttention })) {
			t.Errorf("nothing to sort, yet %q", it.Line.text())
		}
	}
}

// foldedUnplanned is v6Plan with u at 120 x 60, the Plan tab focused, as
// it opens: the Unplanned section collapsed (unplannedShell opens it).
func foldedUnplanned(t *testing.T, u bus.Unplanned) Model {
	t.Helper()
	p := v6Plan()
	p.unplanned = u
	return keys(t, planShellWith(t, p, 120, 60, releasesFixture), '2')
}

// allSorted is u with every item sorted by master.
func allSorted(u bus.Unplanned) bus.Unplanned {
	at := shellNow.Add(-time.Hour).UnixMilli()
	for i := range u.Items {
		u.Items[i].Sort = &bus.UnplannedSort{Action: bus.SortNext, By: "master", At: at}
	}
	return u
}

// A click in the inspector selects no tree row: its columns are not the
// rows beside them.
func TestPlanInspectorClickIsNoRow(t *testing.T) {
	pinLocal(t)
	m := planSelectByKeys(t, matrixShell(t, 164, 45), "k1")
	m.grid()
	l := m.lists.plan
	r := l.RightRect()
	for i, it := range l.items[l.top:] {
		if !it.Selectable || it.Key == planTabTask+"k1" || i >= r.H {
			continue
		}
		_, y, _, _ := l.inner()
		if m = clickAt(t, m, r.X+r.W/2, y+i); m.lists.plan.Selected() != planTabTask+"k1" {
			t.Fatalf("a click in the inspector selected %q", m.lists.plan.Selected())
		}
		x, _, _, _ := l.inner()
		if m = clickAt(t, m, x+4, y+i); m.lists.plan.Selected() != it.Key {
			t.Fatalf("a click on the row itself: %q, want %q", m.lists.plan.Selected(), it.Key)
		}
		return
	}
	t.Fatal("no other selectable row beside the inspector")
}

// "paths <glob>, ..." lists the files a task declares (claude-bp §5, the
// request's --paths); a task without paths draws no line. Through the
// poller's snapshot and the drawn inspector, not the model alone.
func TestPlanInspectorPaths(t *testing.T) {
	pinLocal(t)
	p := matrixPlan()
	paths := []string{"cmd/busmon/plan_tab.go", "plan/**"}
	for i := range p.rows {
		if p.rows[i].Task.ID == "k1" {
			p.rows[i].Task.Paths = paths
		}
	}
	for i := range p.file.Tasks {
		if p.file.Tasks[i].ID == "k1" {
			p.file.Tasks[i].Paths = paths
		}
	}
	m := planSelectByKeys(t, keys(t, planShellWith(t, p, 164, 45, matrixSet), '2'), "k1")
	want := "paths cmd/busmon/plan_tab.go, plan/**"
	if !hasLine(m.planInspectorModel(), want) {
		t.Fatalf("k1: want %q in %q", want, texts(m.planInspectorModel()))
	}
	drawn := rectRows(m.grid().plain(), m.lists.plan.RightRect())
	if !slices.ContainsFunc(drawn, func(s string) bool { return strings.Contains(s, want) }) {
		t.Errorf("the paths line is not drawn:\n%s", strings.Join(drawn, "\n"))
	}
	m = planSelectByKeys(t, m, "k4")
	for _, l := range texts(m.planInspectorModel()) {
		if strings.HasPrefix(l, "paths") {
			t.Errorf("k4 declares no paths: %q", l)
		}
	}
}
