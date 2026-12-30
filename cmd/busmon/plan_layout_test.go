package main

import (
	"fmt"
	"strings"
	"testing"

	"github.com/netbja/agent-bus-monitor/internal/finedraw"
	"github.com/netbja/agent-bus-monitor/plan"
)

// detailAt is the text of the frame's three rows above its bottom border.
func detailAt(screen string, r Rect) []string {
	lines := strings.Split(screen, "\n")
	row := func(y int) string { return strings.TrimSpace(string([]rune(lines[y])[r.X+1 : r.X+r.W-1])) }
	// The strip is 3 lines at every width: its rule and two lines (r7
	// §B10.3; busmon-agy-p2-8: its keys are in the footer).
	top := r.Y + r.H - 1 - planDetailRows
	for y := r.Y + r.H - 2; y >= r.Y+r.H-1-planDetailRows && y > r.Y; y-- {
		if t := row(y); t != "" && strings.Trim(t, glyphHorizontal) == "" {
			top = y
			break
		}
	}
	return []string{row(top), row(top + 1), row(r.Y + r.H - 2)}
}

// §4.2, the tab under 120 columns: the strip at the frame's bottom, following j, at 80
// columns too; the list takes the frame's width.
func TestPlanTabDetailBelowTheList(t *testing.T) {
	for _, w := range []int{110, 80} {
		m := keys(t, planShellOf(t, chantierPlan(), w, 44), '2')
		r := m.layout.rect(PanelPlan)
		d := detailAt(m.grid().plain(), r)
		if !strings.HasSuffix(d[1], "title h1") || !strings.HasPrefix(d[2], "coder "+GlyphNone+" in progress") || strings.Contains(strings.Join(d, "\n"), "enter page") {
			t.Fatalf("%d: strip %q\n%s", w, d, m.grid().plain())
		}
		m = keys(t, m, 'j')
		next := strings.TrimPrefix(m.lists.plan.Selected(), planTabTask)
		if d := detailAt(m.grid().plain(), r); next == "h1" || !strings.HasSuffix(d[1], "title "+next) {
			t.Fatalf("%d: after j (%s) %q", w, next, d)
		}
	}
}

// The tab's selected task stays in view above the detail: the list's rows
// end where the detail begins.
func TestPlanTabSelectionAboveTheDetail(t *testing.T) {
	var rows []plan.Row
	for i := 0; i < 30; i++ {
		rows = append(rows, boardRow(fmt.Sprintf("t%02d", i), plan.Upcoming, "coder"))
	}
	m := keys(t, planShellOf(t, boardPlan(rows...), 110, 34), '2')
	m = keys(t, m, 'G')
	r := m.layout.rect(PanelPlan)
	lines := strings.Split(m.grid().plain(), "\n")
	sel := -1
	for y := r.Y; y < r.Y+r.H; y++ {
		if strings.Contains(lines[y], GlyphSelect) {
			sel = y
		}
	}
	if b := m.lists.plan.BottomRect(); sel < 0 || sel >= b.Y {
		t.Fatalf("selection on row %d, detail from %d:\n%s", sel, b.Y, m.grid().plain())
	}
	if d := detailAt(m.grid().plain(), r); !strings.Contains(d[1], "title t29") { // the strip's first line: its step and title (r7 §B10.3)
		t.Fatalf("detail %q", d)
	}
}

// The tab's lines that are not tasks (a group's header, a finished group,
// DONE) end inside the frame: their padding is not cut into a "…" (it was
// hidden under the side panel before §4.1).
func TestPlanTabLinesEndInsideTheFrame(t *testing.T) {
	m := keys(t, planShellOf(t, chantierPlan(), 160, 44), '2')
	r := m.layout.rect(PanelPlan)
	lines := strings.Split(m.grid().plain(), "\n")
	for y := r.Y + 1; y < r.Y+r.H-1; y++ {
		row := []rune(lines[y])
		if row[r.X+r.W-2] == []rune(GlyphEllipsis)[0] {
			t.Errorf("row %d cut: %q", y, string(row[r.X:r.X+r.W]))
		}
	}
}

// The kept rows and the items share the frame's inside: in a frame shorter
// than its header and the kept rows, the kept rows still end above the
// bottom border, right under the items (foureyes' nit).
func TestListBottomRectInsideAShortFrame(t *testing.T) {
	for h := 2; h <= 8; h++ {
		l := listState{rect: Rect{0, 0, 40, h}, header: Line{{Text: "head"}}}
		l.SetBottom(planDetailRows)
		_, iy, _, ih := l.inner()
		br := l.BottomRect()
		if br.H > 0 && (br.Y != iy+ih || br.Y+br.H > h-1) {
			t.Errorf("height %d: items %d+%d, kept %+v", h, iy, ih, br)
		}
	}
}

// shortPlan is a plan that fits in a few rows: one group in progress, one
// finished.
func shortPlan() planState {
	p := boardPlan(inGroup(boardRow("a", plan.InProgress, "coder"), "g"), inGroup(boardRow("b", plan.Done, "coder"), "h"))
	p.file.Groups = []plan.Group{{ID: "g", Title: "Open"}, {ID: "h", Title: "Finished"}}
	return p
}

// longPlan is a plan longer than any frame here.
func longPlan() planState {
	var rows []plan.Row
	for i := 0; i < 60; i++ {
		rows = append(rows, boardRow(fmt.Sprintf("t%02d", i), plan.Upcoming, "coder"))
	}
	return boardPlan(rows...)
}

// The tab drops the board's mark cells, not its first segment: an upcoming
// row (a blank glyph, merged with the mark by FitLine) keeps its title.
func TestPlanTabUpcomingRowKeepsItsTitle(t *testing.T) {
	m := everyGroup(t, keys(t, planShellOf(t, chantierPlan(), 140, 44), '2'))
	if s := planTabText(m); !strings.Contains(s, "title s1") || !strings.Contains(s, "title o1") {
		t.Fatalf("upcoming titles lost:\n%s", s)
	}
}

// reviewer-codex on §4.2: the header keeps its bar at every width, the
// narrow tier included, and never loses the stale or partial marker to a
// short width: the markers shorten first, then what is left goes.
func TestPlanHeaderAtEveryWidth(t *testing.T) {
	p := boardPlan(boardRow("a", plan.Done, "coder"), boardRow("u", plan.Upcoming, "coder"))
	p.file.Plan = "v0.31"
	for _, c := range []struct {
		w    int
		tier Tier
	}{{140, TierWide}, {80, TierMedium}, {60, TierNarrow}, {40, TierNarrow}} {
		h := planHeader(p, shellNow, c.w, c.tier).text()
		if !strings.Contains(h, finedraw.Line) || !strings.Contains(h, "1/2") || Width(h) > c.w {
			t.Errorf("%d: %q", c.w, h)
		}
	}
	p.partial = true
	p.stale = true // plan-stale warns (health.PlanStale)
	for _, c := range []struct {
		w    int
		tier Tier
	}{{140, TierWide}, {80, TierMedium}, {60, TierNarrow}, {45, TierNarrow}} {
		h := planHeader(p, shellNow, c.w, c.tier).text()
		if !strings.Contains(h, "stale") || !strings.Contains(h, "read failed") || !strings.Contains(h, "1/2?") || !strings.Contains(h, finedraw.Line) || Width(h) > c.w || strings.Contains(h, GlyphEllipsis) {
			t.Errorf("stale and partial at %d: %q", c.w, h)
		}
	}
	if h := planHeader(p, shellNow, 140, TierWide).text(); !strings.Contains(h, "stale: master asks the drafter") || !strings.Contains(h, "1 left") {
		t.Errorf("wide keeps the long words: %q", h)
	}
	// Below the room for every short form, the count and the first marker
	// still come first.
	if h := planHeader(p, shellNow, 38, TierNarrow).text(); !strings.Contains(h, "1/2?") || !strings.Contains(h, "stale") || Width(h) > 38 {
		t.Errorf("38: %q", h)
	}
	// The markers shorten before what is left goes: at 80 both fit.
	if h := planHeader(p, shellNow, 80, TierMedium).text(); !strings.Contains(h, "1 left") || !strings.Contains(h, "stale "+GlyphNone+" read failed") {
		t.Errorf("80: what is left dropped before the markers shortened: %q", h)
	}
}

// reviewer-codex: a long plan name gives way first: at a narrow width the
// bar, the count and both markers stay whole; only the name is clipped.
func TestPlanHeaderLongName(t *testing.T) {
	p := boardPlan(boardRow("a", plan.Done, "coder"), boardRow("u", plan.Upcoming, "coder"))
	p.file.Plan = strings.Repeat("n", 30)
	p.partial = true
	p.stale = true // plan-stale warns (health.PlanStale)
	for _, w := range []int{40, 45, 60} {
		h := strings.TrimRight(planHeader(p, shellNow, w, TierNarrow).text(), " ")
		if !strings.HasSuffix(h, "1/2?   stale "+GlyphNone+" read failed") || !strings.Contains(h, finedraw.Line) || Width(h) > w {
			t.Errorf("%d: %q", w, h)
		}
	}
}
