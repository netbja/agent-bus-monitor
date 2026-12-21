package main

import (
	"strings"
	"testing"
)

// §4.2, board-v3-plan §3.1: a column needs 26 cells and a gap of 1, k
// columns 27k-1; never fewer than one, never more than the board has.
func TestBoardShownCols(t *testing.T) {
	for _, c := range []struct{ w, total, want int }{
		{134, 5, 5}, {133, 5, 4}, {300, 5, 5}, {300, 6, 6}, {161, 6, 6}, {160, 6, 5},
		{107, 5, 4}, {106, 5, 3}, {80, 5, 3}, {53, 5, 2}, {52, 5, 1}, {20, 5, 1},
	} {
		if got := boardShownCols(c.w, c.total); got != c.want {
			t.Errorf("boardShownCols(%d, %d) = %d, want %d", c.w, c.total, got, c.want)
		}
	}
}

// The window keeps the selected column in view and moves only as far as it
// must: the selected column and its neighbour at two.
func TestBoardWindow(t *testing.T) {
	for _, c := range []struct{ sel, first, k, total, want int }{
		{0, 0, 2, 5, 0}, {1, 0, 2, 5, 0}, {2, 0, 2, 5, 1}, {4, 1, 2, 5, 3},
		{3, 3, 2, 5, 3}, {2, 3, 2, 5, 2}, {0, 3, 2, 5, 0},
		{4, 0, 5, 5, 0}, {4, 4, 3, 5, 2}, // never past the last column
		{0, 2, 1, 5, 0},
	} {
		if got := boardWindow(c.sel, c.first, c.k, c.total); got != c.want {
			t.Errorf("boardWindow(sel %d, first %d, k %d, total %d) = %d, want %d", c.sel, c.first, c.k, c.total, got, c.want)
		}
	}
}

// The widths share the inner width, gaps of one between them; the first
// columns take the cells left over.
func TestBoardColWidthsFor(t *testing.T) {
	for _, c := range []struct {
		w, k int
		want []int
	}{
		{184, 5, []int{36, 36, 36, 36, 36}},
		{190, 5, []int{38, 37, 37, 37, 37}},
		{78, 2, []int{39, 38}},
		{50, 1, []int{50}},
	} {
		got := boardColWidthsFor(c.w, make([]int, c.k))
		if join(got) != join(c.want) {
			t.Errorf("boardColWidthsFor(%d, %d full) = %v, want %v", c.w, c.k, got, c.want)
		}
		sum := len(got) - 1
		for _, x := range got {
			sum += x
		}
		if sum != c.w {
			t.Errorf("boardColWidthsFor(%d, %d full) fills %d cells", c.w, c.k, sum)
		}
	}
}

func join(xs []int) string {
	var b strings.Builder
	for i, x := range xs {
		if i > 0 {
			b.WriteString(" ")
		}
		b.WriteString(strings.Repeat("x", x))
	}
	return b.String()
}

// Card text is cut on a word, never inside one, with an ellipsis; a word
// longer than the line is cut on a cell.
func TestWrapWords(t *testing.T) {
	for _, c := range []struct {
		s    string
		w, n int
		want []string
	}{
		{"one two three", 20, 2, []string{"one two three"}},
		{"one two three four", 9, 2, []string{"one two", "three…"}},
		{"one two three four five six", 9, 3, []string{"one two", "three", "four…"}},
		{"abcdefghijkl mn", 6, 2, []string{"abcde…", "mn"}},
		{"", 9, 2, nil},
		{"a b", 0, 2, nil},
	} {
		got := wrapWords(c.s, c.w, c.n)
		if strings.Join(got, "|") != strings.Join(c.want, "|") {
			t.Errorf("wrapWords(%q, %d, %d) = %q, want %q", c.s, c.w, c.n, got, c.want)
		}
		for _, l := range got {
			if Width(l) > c.w {
				t.Errorf("wrapWords(%q, %d): %q is wider than %d", c.s, c.w, l, c.w)
			}
		}
	}
}

// A card's state line: the state, then the detail; a detail that starts
// with the state word says it alone; ✗ first in Blocked; a mark's word is
// not repeated as a state.
func TestCardText(t *testing.T) {
	for _, c := range []struct {
		card boardCard
		want []string
	}{
		{boardCard{Row: nowRow{State: "review", Phrase: "in review, waits foureyes 25m"}, Col: boardReview}, []string{"review · waits foureyes 25m"}},
		{boardCard{Row: nowRow{State: "accepted", Phrase: "accepted 20m ago"}, Col: boardInProgress}, []string{"accepted 20m ago"}},
		{boardCard{Row: nowRow{State: "blocked", Phrase: "blocked: waits for CI"}, Col: boardBlocked}, []string{GlyphCross + " blocked · waits for CI"}},
		{boardCard{Row: nowRow{State: "stale", Phrase: "silent 3h"}, Col: boardInProgress, Marks: []boardMark{{Word: "stale", Note: "silent 3h"}}}, []string{GlyphWarn + " silent 3h"}},
		{boardCard{Row: nowRow{State: "review", Phrase: "in review"}, Col: boardReview, Marks: []boardMark{{Word: "review", Note: "held 2d at foureyes"}}}, []string{GlyphWarn + " held 2d at foureyes"}},
		// kanban-4 smoke: a two-word state is its mark's word too
		{boardCard{Row: nowRow{State: "body lost", Phrase: "message body lost"}, Col: boardInProgress, Marks: []boardMark{{Word: "body lost", Note: "body lost (request 6m)"}}}, []string{GlyphWarn + " body lost (request 6m)"}},
	} {
		if got := cardText(c.card); strings.Join(got, "|") != strings.Join(c.want, "|") {
			t.Errorf("cardText(%q, %q) = %q, want %q", c.card.Row.State, c.card.Row.Phrase, got, c.want)
		}
	}
}

// §4.2's strip: every column with its count, the shown ones between ‹ and
// ›, Blocked's in red.
func TestBoardStrip(t *testing.T) {
	cols := []boardCol{boardInProgress, boardReview, boardBlocked, boardDone}
	counts := map[boardCol]int{boardInProgress: 4, boardReview: 3, boardBlocked: 2, boardDone: 5}
	for _, c := range []struct {
		first, k int
		want     string
	}{
		{0, 2, "‹ In progress 4 · Review 3 › Blocked 2 · Done 5"},
		{1, 2, "In progress 4 · ‹ Review 3 · Blocked 2 › Done 5"},
		{2, 2, "In progress 4 · Review 3 · ‹ Blocked 2 · Done 5 ›"},
		{0, 4, ""},
	} {
		l := boardStrip(cols, counts, c.first, c.k)
		if got := l.text(); got != c.want {
			t.Errorf("strip(first %d, k %d) = %q, want %q", c.first, c.k, got, c.want)
		}
		for _, s := range l {
			switch {
			case strings.HasPrefix(s.Text, "Blocked") && s.Role != RoleError:
				t.Errorf("Blocked's count is not red: %+v", s)
			}
		}
	}
}

// drawerLines are the open drawer's lines: the inspector box's inside
// under the task's line (board-v3-plan §3.3).
func drawerLines(m Model) []Line {
	in := inspectorInside(m.boardV.pane)
	if len(in) == 0 {
		return nil
	}
	return in[1:]
}

// allCards are every card the Board holds, its folds' included.
func allCards(m Model) []boardCard {
	var out []boardCard
	for _, items := range m.board.Cols {
		for _, it := range items {
			out = append(out, it.Cards...)
		}
	}
	return append(append(out, m.board.Queued...), m.board.Other...)
}

// cardShown is the card keyed key as a column w cells wide draws it, its
// lines joined by newlines; "" when the Board has no such card.
func cardShown(m Model, key string, w int) string {
	c, ok := m.boardCardOf(key)
	if !ok {
		return ""
	}
	var lines []string
	for _, r := range m.cardOf(c, w) {
		lines = append(lines, r.line.text())
	}
	return strings.Join(lines, "\n")
}

// unfoldAgents is the shell with its Agents panel unfolded, as enter or a
// click on its line does under a Board below five columns (§4.2): for the
// tests that read or drive the Agents panel on tab 1.
func unfoldAgents(m Model) Model {
	m.ui.agentsOpen = true
	m.refresh()
	return m
}

// boardEntryItems are every column's entries as list items: each card,
// and group card the Board draws, in drawing order.
func boardEntryItems(m Model) []ListItem {
	b := m.boardShown(parseBoardFilter(m.ui.now.filter))
	var out []ListItem
	for _, c := range boardColsOf(m.ui.now.done) {
		out = append(out, boardItems(m.boardEntries(b, c, 40), func(string) bool { return false })...)
	}
	return out
}

// reviewer-codex r1: the ⚠ filter judges each card, never a group by its
// first: a group's marked members are kept, grouped again only when three
// or more remain (board-plan-chat-r3 §1.1), whichever stands first.
func TestMarkedOnlyFiltersMembers(t *testing.T) {
	card := func(key string, marked bool) boardCard {
		c := boardCard{Row: nowRow{Key: key, Records: []nowRecord{{Kind: "board", Word: "blocked"}}}, Owner: "coder", Col: boardBlocked}
		if marked {
			c.Marks = []boardMark{{Word: "stale", Note: "owner lost"}}
		}
		return c
	}
	four := func(marked ...bool) []boardCard {
		var out []boardCard
		for i, k := range []string{"task:a", "task:b", "task:c", "task:d"} {
			out = append(out, card(k, marked[i]))
		}
		return out
	}
	for _, c := range []struct {
		name  string
		cards []boardCard
		want  []string // the kept items' keys, a group as its members joined by +
	}{
		{"marked first", four(true, false, false, false), []string{"task:a"}},
		{"unmarked first", four(false, true, false, false), []string{"task:b"}},
		{"two marked: two cards", four(true, false, true, false), []string{"task:a", "task:c"}},
		{"three marked stay a group", four(false, true, true, true), []string{"task:b+task:c+task:d"}},
		{"none marked", four(false, false, false, false), nil},
	} {
		var b boardModel
		b.Cols[boardBlocked] = groupCards(boardBlocked, c.cards)
		if len(b.Cols[boardBlocked]) != 1 || !b.Cols[boardBlocked][0].group() {
			t.Fatalf("%s: the fixture is no group: %+v", c.name, b.Cols[boardBlocked])
		}
		var got []string
		for _, it := range markedOnly(b).Cols[boardBlocked] {
			var ks []string
			for _, cd := range it.Cards {
				ks = append(ks, cd.Row.Key)
			}
			got = append(got, strings.Join(ks, "+"))
		}
		if strings.Join(got, ",") != strings.Join(c.want, ",") {
			t.Errorf("%s: kept %q, want %q", c.name, got, c.want)
		}
	}
}
