package main

import (
	"strings"
	"testing"
)

// §4.2: a column needs 36 cells and a gap of 1, k columns 37k-1; never
// fewer than one, never more than the board has.
func TestBoardShownCols(t *testing.T) {
	for _, c := range []struct{ w, total, want int }{
		{184, 5, 5}, {183, 5, 4}, {300, 5, 5}, {300, 6, 6}, {221, 6, 6}, {220, 6, 5},
		{147, 5, 4}, {146, 5, 3}, {110, 5, 3}, {73, 5, 2}, {72, 5, 1}, {20, 5, 1},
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
func TestBoardColWidths(t *testing.T) {
	for _, c := range []struct {
		w, k int
		want []int
	}{
		{184, 5, []int{36, 36, 36, 36, 36}},
		{190, 5, []int{38, 37, 37, 37, 37}},
		{78, 2, []int{39, 38}},
		{50, 1, []int{50}},
	} {
		got := boardColWidths(c.w, c.k)
		if join(got) != join(c.want) {
			t.Errorf("boardColWidths(%d, %d) = %v, want %v", c.w, c.k, got, c.want)
		}
		sum := len(got) - 1
		for _, x := range got {
			sum += x
		}
		if sum != c.w {
			t.Errorf("boardColWidths(%d, %d) fills %d cells", c.w, c.k, sum)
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
// ›, For you's in orange, Blocked's in red.
func TestBoardStrip(t *testing.T) {
	cols := []boardCol{boardForYou, boardInProgress, boardReview, boardMerge, boardBlocked}
	counts := map[boardCol]int{boardForYou: 3, boardInProgress: 4, boardReview: 3, boardMerge: 2, boardBlocked: 2}
	for _, c := range []struct {
		first, k int
		want     string
	}{
		{0, 2, "‹ For you 3 · In progress 4 › Review 3 · Merge 2 · Blocked 2"},
		{1, 2, "For you 3 · ‹ In progress 4 · Review 3 › Merge 2 · Blocked 2"},
		{3, 2, "For you 3 · In progress 4 · Review 3 · ‹ Merge 2 · Blocked 2 ›"},
		{0, 5, ""},
	} {
		l := boardStrip(cols, counts, c.first, c.k)
		if got := l.text(); got != c.want {
			t.Errorf("strip(first %d, k %d) = %q, want %q", c.first, c.k, got, c.want)
		}
		for _, s := range l {
			switch {
			case strings.HasPrefix(s.Text, "For you") && s.Role != RoleAttention:
				t.Errorf("For you's count is not orange: %+v", s)
			case strings.HasPrefix(s.Text, "Blocked") && s.Role != RoleError:
				t.Errorf("Blocked's count is not red: %+v", s)
			}
		}
	}
}

// drawerLines are the open drawer's lines under the Board, its rule left
// out.
func drawerLines(m Model) []Line {
	if len(m.boardV.drawer) == 0 {
		return nil
	}
	return m.boardV.drawer[1:]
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
// group card and fold line the Board draws, in drawing order.
func boardEntryItems(m Model) []ListItem {
	b := m.boardShown(parseBoardFilter(m.ui.now.filter))
	var out []ListItem
	for _, c := range boardColsOf(m.ui.now.done) {
		out = append(out, boardItems(m.boardEntries(b, c, 40), func(string) bool { return false })...)
	}
	return out
}

// reviewer-codex r1: the ⚠ filter judges each card, never a group by its
// first: a group of a marked and an unmarked card keeps the marked one
// alone, whichever stands first; two marked cards stay a group.
func TestMarkedOnlyFiltersMembers(t *testing.T) {
	card := func(key string, marked bool) boardCard {
		c := boardCard{Row: nowRow{Key: key, Phrase: "blocked: x"}, Owner: "coder", Col: boardBlocked}
		if marked {
			c.Marks = []boardMark{{Word: "stale", Note: "owner lost"}}
		}
		return c
	}
	for _, c := range []struct {
		name  string
		cards []boardCard
		want  []string // the kept items' keys, a group as its members joined by +
	}{
		{"marked first", []boardCard{card("task:a", true), card("task:b", false)}, []string{"task:a"}},
		{"unmarked first", []boardCard{card("task:a", false), card("task:b", true)}, []string{"task:b"}},
		{"both marked", []boardCard{card("task:a", true), card("task:b", true)}, []string{"task:a+task:b"}},
		{"none marked", []boardCard{card("task:a", false), card("task:b", false)}, nil},
	} {
		var b boardModel
		b.Cols[boardBlocked] = groupCards(c.cards)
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
