package main

import (
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/plan"
)

// Q1: auto is the Kanban from 130 columns of busmon's pane; list and kanban
// keep one at every width.
func TestWorkKanbanOn(t *testing.T) {
	for _, c := range []struct {
		layout string
		width  int
		want   bool
	}{
		{"auto", 129, false}, {"auto", 130, true}, {"", 200, true}, {"list", 200, false}, {"kanban", 80, true},
	} {
		if got := workKanbanOn(c.layout, c.width); got != c.want {
			t.Errorf("%q at %d: %v", c.layout, c.width, got)
		}
	}
}

// At 130 columns the four columns sit side by side, 31 cells each (the
// person: about 32); narrower they stack two per band, then one.
func TestKanbanGrid(t *testing.T) {
	g := kanbanGrid(4, 1, 5, 128, 20) // a 130-column screen's lower frame, inside its borders
	for i, r := range g {
		if r.w != 31 || r.y != 5 || r.h != 20 || r.x != 1+i*32 {
			t.Fatalf("130: column %d %+v", i, r)
		}
	}
	g = kanbanGrid(4, 0, 0, 78, 20)
	if g[0].w != 38 || g[1].x != 39 || g[2].y != 10 || g[3].h != 10 {
		t.Fatalf("2x2: %+v", g)
	}
	g = kanbanGrid(4, 0, 0, 40, 20)
	if g[0].w != 40 || g[3].y != 15 {
		t.Fatalf("one per band: %+v", g)
	}
}

func kanbanShell(t *testing.T, w, h int) Model {
	t.Helper()
	return keys(t, workShell(t, w, h), '3')
}

// The column helpers alone.
func TestKanbanColumnHelpers(t *testing.T) {
	card := func(key string) kanbanCard { return kanbanCard{key: key, lines: []Line{{{Text: key}}}} }
	k := kanbanView{cols: []kanbanCol{{title: "For you  2", cards: []kanbanCard{card("a0"), {}, card("a1")}}, {title: "Next  0"}}}
	if c, r := k.cardPlace("a1"); c != 0 || r != 1 {
		t.Fatalf("place a1: %d %d", c, r)
	}
	if c, r := k.cardPlace("nope"); c != -1 || r != -1 {
		t.Fatalf("place nope: %d %d", c, r)
	}
	if c, _ := k.cardPlace(""); c != -1 {
		t.Fatal("an empty key placed")
	}
	if k.cardOf(0, 1) != "a1" || k.cardOf(0, 2) != "" || k.cardOf(1, 0) != "" || k.cardOf(5, 0) != "" || k.cardCount(0) != 2 {
		t.Fatal("cardOf / cardCount")
	}
	if k.colName(0) != "For you" || k.colName(1) != "Next" {
		t.Fatalf("names %q %q", k.colName(0), k.colName(1))
	}
}

// An empty column: the selector stays on it and says so.
func TestWorkKanbanEmptyColumn(t *testing.T) {
	pinLocal(t)
	m := kanbanShell(t, 130, 40)
	m.lists.work.kanban.cols[1].cards = nil
	m.ui.workLevel, m.ui.workCol = workAtCols, 1
	if !m.workKanbanKey(ActDown) || m.ui.workLevel != workAtCols || !strings.Contains(m.ui.flash, "nothing in In progress") {
		t.Fatalf("level %v flash %q", m.ui.workLevel, m.ui.flash)
	}
}

// The steps alone: a wrap at both edges, empty columns skipped, a lone
// non-empty column keeping its card, an empty Kanban selecting nothing.
func TestKanbanStepWraps(t *testing.T) {
	card := func(key string) kanbanCard { return kanbanCard{key: key, lines: []Line{{{Text: key}}}} }
	k := kanbanView{cols: []kanbanCol{{cards: []kanbanCard{card("a0"), card("a1")}}, {}, {cards: []kanbanCard{card("c0")}}, {}}}
	for _, c := range []struct {
		sel  string
		next bool
		want string
	}{
		{"a1", true, "c0"}, {"c0", true, "a0"}, {"a0", false, "c0"}, {"c0", false, "a0"},
		{"", true, "a0"}, {"", false, "c0"}, {"gone", true, "a0"},
	} {
		if got := k.step(c.sel, c.next); got != c.want {
			t.Errorf("step(%q, next %v) = %q, want %q", c.sel, c.next, got, c.want)
		}
	}
	lone := kanbanView{cols: []kanbanCol{{}, {cards: []kanbanCard{card("b0"), card("b1")}}, {}}}
	if got := lone.step("b1", true); got != "b1" {
		t.Errorf("a lone column: %q, want b1 kept", got)
	}
	if got := (&kanbanView{cols: []kanbanCol{{}, {}}}).step("", true); got != "" {
		t.Errorf("an empty Kanban: %q", got)
	}
}

func workPersonTask(i int) plan.Row {
	id := "p" + strconv.Itoa(i)
	return plan.Row{Task: plan.Task{ID: id, Title: "Decide: question " + strconv.Itoa(i), Owner: plan.Person}, State: plan.Waiting}
}

// A column shows its heading and each card's lines (two, three with a
// gate); when they do not all fit, one line is kept for "+N more" (it never
// spills into the band below).
func TestKanbanFits(t *testing.T) {
	two, three := kanbanCard{lines: make([]Line, 2)}, kanbanCard{lines: make([]Line, 3)}
	rep := func(c kanbanCard, n int) []kanbanCard {
		out := make([]kanbanCard, n)
		for i := range out {
			out[i] = c
		}
		return out
	}
	for _, c := range []struct {
		h     int
		cards []kanbanCard
		want  int
	}{
		{11, rep(two, 5), 5}, {11, rep(two, 6), 4}, {10, rep(two, 4), 4}, {10, rep(two, 9), 4}, {2, rep(two, 3), 0},
		{8, []kanbanCard{three, two, two}, 3}, {8, []kanbanCard{three, two, two, two}, 2}, {3, []kanbanCard{three}, 0},
	} {
		if got := kanbanFits(c.h, c.cards); got != c.want {
			t.Errorf("h %d, %d cards: %d, want %d", c.h, len(c.cards), got, c.want)
		}
	}
}

// reviewer-codex: every card reads the same way, its facts on line 1 (the
// priority mark first, then its mark) and its title alone on line 2; a long
// high-priority title keeps its ↑ in a 31-cell column. For you's cards are
// the exception views-redesign §6 makes: the mark and the title on line 1,
// the facts on line 2.
func TestWorkKanbanCardLines(t *testing.T) {
	st := workShared()
	long := "requests-plan redesign with a title far longer than any column"
	st.plan.rows[3].Task.Title = long
	st.requests[1].Priority = bus.PriorityHigh // requests-plan, the board task t8 names
	m := keys(t, workShellOf(t, st, 130, 40), '3')
	k := m.lists.work.kanban
	// work-view-polish §1: every card's title is its first line, bold, after
	// the priority slot and the mark; an agent's card has its badge and #tag
	// on a dim second line; an idea is one line, its title alone.
	youMark, _ := workGlyph(m.work.You[0])
	marks := []string{youMark, GlyphWorking, GlyphIdle, GlyphIdea}
	titles := []string{m.work.You[0].Text, "compose-at-file", long, "Three ideas from DeepSeek's Super-Agent prototype"}
	for c, col := range k.cols {
		card := col.cards[0]
		l1 := card.lines[0]
		if got := l1.text()[len(l1[0].Text):]; got != marks[c]+" "+Preview(titles[c]) {
			t.Errorf("column %d line 1 %q, want its mark and the title %q", c, got, titles[c])
		}
		if c < 3 && !l1[len(l1)-1].Bold {
			t.Errorf("column %d: the title is not bold", c)
		}
	}
	if n := len(k.cols[3].cards[0].lines); n != 1 || strings.Contains(k.cols[3].cards[0].lines[0].text(), "idea "+GlyphNone) {
		t.Errorf("an idea's card: %d lines, %q", n, k.cols[3].cards[0].lines[0].text())
	}
	agent := k.cols[1].cards[0].lines[1]
	if !strings.HasPrefix(agent.text(), "  coder") || agent[1].Role != badgeRole("coder") {
		t.Errorf("the agent's badge line %q (%v)", agent.text(), agent)
	}
	card := k.cols[2].cards[0]
	if card.key != "plan:t8" || !strings.HasPrefix(FitLine(card.lines[0], 30).text(), GlyphUp) {
		t.Fatalf("high priority lost in 30 cells: %q", FitLine(card.lines[0], 30).text())
	}
	if !strings.HasSuffix(strings.TrimRight(FitLine(card.lines[0], 30).text(), " "), GlyphEllipsis) {
		t.Fatalf("the long title is not cut: %q", FitLine(card.lines[0], 30).text())
	}
}

// work-view-polish §1: each column's accent is its heading's and its cards'
// left border; an empty column is dim; a badge's colour is stable.
func TestWorkKanbanAccents(t *testing.T) {
	m := kanbanShell(t, 130, 40)
	k := m.lists.work.kanban
	for c, want := range []Role{RoleAttention, RoleOK, RoleDone, RoleIdea} {
		if got := k.accent(c); got != want {
			t.Errorf("column %d accent %v, want %v", c, got, want)
		}
		if h := k.heading(c); h[0].Role != want {
			t.Errorf("column %d heading %v", c, h[0].Role)
		}
	}
	k.cols[2].count = 0
	if k.accent(2) != RoleDim || k.heading(2)[0].Role != RoleDim {
		t.Error("an empty column is not dim")
	}
	if z := kanbanShell(t, 130, 40); len(z.work.Ideas) == 0 && z.lists.work.kanban.accent(3) != RoleDim {
		t.Error("Ideas with no idea, only its folds, is not dim")
	}
	g := newGrid(130, 40)
	k.draw(g, 0, 0, 130, 20, "", 0, cellStyle{})
	if c := g.at(0, 1); c.text != kanbanBorder || c.st.Role != RoleAttention {
		t.Errorf("For you's first card line has no border in its accent: %+v", c)
	}
	if badgeRole("someone-new") != badgeRole("someone-new") || badgeRole("coder") != RoleOK {
		t.Error("badges are not stable")
	}
	seen := map[Role]bool{}
	for _, n := range []string{"someone-new", "ada", "charlie", "pop-7", "x"} { // an unknown name: one of the badge hues
		r := badgeRole(n)
		if !slices.Contains(badgeHues, r) {
			t.Errorf("%s's badge %v is no badge hue", n, r)
		}
		seen[r] = true
	}
	if len(seen) < 2 {
		t.Error("every unknown name has the same badge")
	}
}

// reviewer-codex: an agent with a task and gates shows what it reviews,
// for whom, since when and how many more, visible at 31 cells: with a task
// on a line under its stages (the task stays the title; work-view-polish
// step 2), without one on its two lines.
func TestWorkKanbanTaskAndGates(t *testing.T) {
	w := workModel{Team: []teamRow{{Agent: "coder", Word: "working", Plan: "t7",
		Task: &request{Task: "compose-at-file", Tracked: true, State: "accepted"},
		Reviewing: []teamGate{{Who: "master", Subject: "lot-1", Since: shellNow.Add(-5 * time.Minute)},
			{Who: "master", Subject: "lot-2", Since: shellNow.Add(-time.Minute)}}}}}
	fit := func(l Line) string { return FitLine(l, 30).text() } // a 31-cell column's text, in from its border (work-view-polish)
	card := workKanban(w, workDraw{now: shellNow}).cols[1].cards[0]
	if len(card.lines) != 4 || !strings.Contains(fit(card.lines[0]), "compose-at-file") || !strings.Contains(fit(card.lines[1]), "#t7") ||
		!strings.Contains(fit(card.lines[2]), "build "+GlyphStage) ||
		!strings.Contains(fit(card.lines[3]), "for master 5m (+1)") || !strings.Contains(fit(card.lines[3]), "lot-1") {
		t.Fatalf("task and gates at 31 cells: %q", []string{fit(card.lines[0]), fit(card.lines[1]), fit(card.lines[2]), fit(card.lines[3])})
	}
	w.Team[0].Task = nil
	card = workKanban(w, workDraw{now: shellNow}).cols[1].cards[0]
	if len(card.lines) != 2 || !strings.Contains(fit(card.lines[0]), "reviewing lot-1") || !strings.Contains(fit(card.lines[1]), "for master 5m (+1)") {
		t.Fatalf("gates only at 31 cells: %q", []string{fit(card.lines[0]), fit(card.lines[1])})
	}
}

// A card of more than two lines takes all its rows (a task's stages and a
// gate: four): a click on its last line selects it, and the card under it
// starts that much lower.
func TestWorkKanbanThreeLineCardClicks(t *testing.T) {
	gate := []teamGate{{Who: "master", Subject: "lot-1", Since: shellNow.Add(-5 * time.Minute)}}
	w := workModel{Team: []teamRow{
		{Agent: "coder", Word: "working", Task: &request{Task: "a", Tracked: true, State: "accepted"}, Reviewing: gate},
		{Agent: "docs", Word: "working", Message: "b"}}}
	k := workKanban(w, workDraw{now: shellNow})
	r := kanbanGrid(4, 0, 0, 128, 20)[1]
	for row, want := range map[int]string{r.y + 3: "agent:coder", r.y + 4: "agent:coder", r.y + 5: "agent:docs", r.y + 6: "agent:docs"} {
		if got := k.cardAt(r.x+1, row, 0, 0, 128, 20, ""); got != want {
			t.Errorf("row %d: %q, want %q", row-r.y, got, want)
		}
	}
}

// foureyes (P3): a click on a column's heading selects nothing; the free
// agents' card is no selectable item; "+N more" never spills out of a band
// one row high.
func TestWorkKanbanHeadingsAndBands(t *testing.T) {
	pinLocal(t)
	m := kanbanShell(t, 130, 40)
	m.lists.work.ClearSelection()
	ix, iy, iw, ih := m.lists.work.inner()
	r := kanbanGrid(4, ix, iy, iw, ih)[2]
	if key := m.lists.work.kanban.cardAt(r.x+2, r.y, ix, iy, iw, ih, ""); key != "" {
		t.Fatalf("a heading click hits %q", key)
	}
	for _, it := range m.lists.work.items {
		if it.Key == "" && it.Selectable {
			t.Fatalf("a keyless card is selectable: %q", it.Line.text())
		}
	}
	cards := []kanbanCard{{key: "x"}, {key: "y"}}
	k := kanbanView{cols: []kanbanCol{{title: "a", cards: cards}, {title: "b"}, {title: "c"}, {title: "d", cards: cards}}} // the last band's would land on the frame
	g := newGrid(22, 6)
	k.draw(g, 1, 1, 20, 4, "", 0, cellStyle{}) // four bands of one row each
	if out := g.plain(); strings.Contains(out, "more") {
		t.Fatalf("+N more drawn in a one-row band:\n%s", out)
	}
}

// foureyes: the priority mark leads line 1 in For you and In progress too.
func TestWorkKanbanPriorityEveryColumn(t *testing.T) {
	high := &request{Task: "x", Tracked: true, State: "accepted", Priority: bus.PriorityHigh}
	w := workModel{
		You:  []workItem{{Verb: verbAnswer, Key: "req:x", Who: "master", Text: "x", Req: high}},
		Team: []teamRow{{Agent: "coder", Word: "working", Task: high}},
		Next: []workItem{{Key: "req:y", Who: "coder", Text: "y", Req: high}},
	}
	k := workKanban(w, workDraw{now: shellNow})
	for c := 0; c < 3; c++ {
		if got := k.cols[c].cards[0].lines[0].text(); !strings.HasPrefix(got, GlyphUp) {
			t.Errorf("column %d: %q has no leading ↑", c, got)
		}
	}
}

// master: on the rendered screen, at 31 and 32 cells a column, the card of an
// agent with a task and gates keeps for whom, the age and (+N) whole; only a
// long subject is cut.
func TestWorkKanbanGateRenderedAt31And32(t *testing.T) {
	w := workModel{Team: []teamRow{{Agent: "coder", Word: "working", Plan: "t7",
		Task: &request{Task: "compose-at-file", Tracked: true, State: "accepted"},
		Reviewing: []teamGate{{Who: "master", Subject: "a review subject far too long for one column", Since: shellNow.Add(-5 * time.Minute)},
			{Who: "master", Subject: "lot-2", Since: shellNow.Add(-time.Minute)}}}}}
	k := workKanban(w, workDraw{now: shellNow})
	for _, inner := range []int{128, 131} { // 31 and 32 cells a column
		g := newGrid(inner+2, 12)
		k.draw(g, 1, 1, inner, 10, "", 0, cellStyle{})
		r := kanbanGrid(4, 1, 1, inner, 10)[1]
		var rows []string
		for _, l := range strings.Split(g.plain(), "\n") {
			if rs := []rune(l); len(rs) >= r.x+r.w {
				rows = append(rows, string(rs[r.x:r.x+r.w]))
			}
		}
		col := strings.Join(rows, "\n")
		if want := map[int]int{128: 31, 131: 32}[inner]; r.w != want {
			t.Fatalf("column width %d, want %d", r.w, want)
		}
		for _, want := range []string{"#t7", "compose-at-file", GlyphGate + " for master 5m (+1) " + GlyphNone + " a r"} { // the text one cell in from the border
			if !strings.Contains(col, want) {
				t.Errorf("%d cells: %q not on screen:\n%s", r.w, want, col)
			}
		}
		if !strings.Contains(col, GlyphEllipsis) {
			t.Errorf("%d cells: the long subject is not cut:\n%s", r.w, col)
		}
	}
}

// foureyes (step 3): a selected card taller than its band. The scroll stops
// at the card: it never runs past it, and the draw neither panics nor
// spills out of the band.
func TestKanbanScrollStopsAtATallCard(t *testing.T) {
	two := func(k string) kanbanCard { return kanbanCard{key: k, lines: []Line{{{Text: k}}, {{Text: k}}}} }
	tall := kanbanCard{key: "gate", lines: []Line{{{Text: "gate"}}, {{Text: "title"}}, {{Text: "◆ for master"}}}}
	k := kanbanView{cols: []kanbanCol{{title: "In progress", cards: []kanbanCard{two("a"), two("b"), tall}}}}
	rects := []kanbanRect{{x: 1, y: 1, w: 30, h: 3}} // heading, one row, "+N more": no room for three lines
	col, rank, first := k.place("gate", rects)
	if col != 0 || rank != 2 || first[0] != rank {
		t.Fatalf("place: col %d rank %d first %v, want the scroll to stop at the selected card (2)", col, rank, first)
	}
	g := newGrid(32, 5)
	k.draw(g, 1, 1, 30, 3, "gate", 0, cellStyle{})
	if out := g.plain(); strings.Contains(strings.Split(out, "\n")[4], "gate") {
		t.Fatalf("drawn past the band:\n%s", out)
	}
}

// An unfocused column's heading is a pill in its column's accent dimmed as
// the tab is when its panel has not the focus (the person, work-title-dark;
// the accent work-view-polish §1): readable without the focus; the focused
// one stays the bright pill.
func TestKanbanHeadingUnfocusedIsDimPill(t *testing.T) {
	k := &kanbanView{cols: []kanbanCol{{title: "For you  9", accent: RoleAttention, count: 9}, {title: "Next  5", accent: RoleDone, count: 5}}, level: workAtCards, col: 1}
	dim := k.heading(0)
	if len(dim) == 0 || !dim[0].Pill || !dim[0].Soft || dim[0].Fade != frameFade || dim[0].Role != RoleAttention || dim[0].Text != " For you  9 " {
		t.Fatalf("unfocused heading %+v, want the Work pill faded by frameFade", dim)
	}
	if on := k.heading(1); !on[0].Pill || on[0].Fade != 0 {
		t.Fatalf("focused heading %+v, want the bright pill", on)
	}
	k.level = workAtTabs // no column has the focus: every heading dim
	for c := range k.cols {
		if h := k.heading(c); !h[0].Pill || h[0].Fade != frameFade {
			t.Fatalf("at the tab, heading %d %+v", c, h)
		}
	}
}

// views-redesign §6: a For you card no longer repeats "decide · you". Its
// first line is its glyph and its title; its second is the age and the place
// (who asks, the plan task). A merge card keeps "merge PR N" as its title.
func TestWorkKanbanForYouCards(t *testing.T) {
	w := workModel{You: []workItem{
		{Verb: verbDecide, Key: "plan:t8", Who: plan.Person, Text: "Decide: notifications order", At: shellNow.Add(-2 * time.Hour), Plan: "t8"},
		{Verb: verbAnswer, Key: "ask:a1", Who: "master", Text: "review lot 1? (2 questions)", At: shellNow.Add(-4 * time.Minute)},
		{Verb: verbMerge, Key: "merge:abc", Who: "you", Text: "merge PR 392: compose-at-file step 1"},
	}}
	cards := workKanban(w, workDraw{now: shellNow}).cols[0].cards
	text := func(l Line) string { return strings.TrimSpace(tabText(l)) } // the priority mark's cell first
	want := [][2]string{
		{GlyphHuman + " Decide: notifications order", "2h " + GlyphNone + " #t8"},
		{"? review lot 1? (2 questions)", "4m " + GlyphNone + " master"},
		{GlyphGate + " merge PR 392: compose-at-file step 1", ""},
	}
	if len(cards) != len(want) {
		t.Fatalf("%d cards", len(cards))
	}
	for i, c := range cards {
		got := [2]string{text(c.lines[0]), ""}
		if len(c.lines) > 1 {
			got[1] = text(c.lines[1])
		}
		if got != want[i] {
			t.Errorf("card %d: %q, want %q", i, got, want[i])
		}
		for _, l := range c.lines {
			if strings.Contains(tabText(l), " you") || strings.Contains(tabText(l), "decide "+GlyphNone) {
				t.Errorf("card %d repeats the column: %q", i, tabText(l))
			}
		}
	}
}
