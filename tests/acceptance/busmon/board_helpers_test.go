package busmon

import (
	"fmt"
	"image/color"
	"sort"
	"strings"
	"testing"
	"time"
)

// The Board's columns. Their order is the dev review's (§A.1, drA), which
// added Merge; before it, round 3 drew In progress, Review, For you, Blocked.
// uxB1 takes For you away: the line over the columns has that name then.
// Columns reads the headers drawn, in whatever order.
func boardColumns(t testing.TB) []string {
	cols := []string{"In progress", "Review", "Merge", "Blocked"}
	if !inForce(t, "uxB1") {
		cols = append(cols, "For you")
	}
	return cols
}

// youCol is the column of a card that waits for the person: For you, and since
// uxB1 its stage's.
func youCol(t testing.TB, stage string) string {
	if inForce(t, "uxB1") {
		return stage
	}
	return "For you"
}

// cardPitch is the rows from one card's title to the next: its two lines,
// and since drA the spacer under them.
func cardPitch(t testing.TB) int {
	if inForce(t, "drA") {
		return 3
	}
	return 2
}

// Column is one Board column as drawn: its header's position and its span.
type Column struct {
	Name     string
	X, Y     int // the header's first cell
	Left     int // first cell of the column's span
	RightEnd int // first cell past the span
}

// Columns finds the column headers on the Board: the row holding at least
// two of the names, each header's span running to the next header, the last
// one's to the Task inspector (columnsEnd), whose title line names the
// selected card and is no column's.
//
// It waits for them: Launch returns at the first drawing, which may come before
// the Board's, so a header missing now is not yet a fault.
func Columns(t testing.TB, s *Screen) map[string]Column {
	t.Helper()
	var cols map[string]Column
	if !s.WaitFor(columnsWait, func(string) bool {
		cols = columnsDrawn(s)
		return cols != nil
	}) {
		t.Fatalf("no Board column headers drawn within %v:\n%s", columnsWait, s.Text())
	}
	return cols
}

// columnsWait is how long Columns waits for the headers: as Launch does for the
// first drawing.
const columnsWait = 15 * time.Second

// columnsDrawn is Columns on the screen as it is now, nil without headers.
func columnsDrawn(s *Screen) map[string]Column {
	names := boardColumns(s.t)
	for y := 0; y < s.rows; y++ {
		l := s.Line(y)
		if strings.Contains(l, "‹ ") && strings.Contains(l, " ›") {
			continue // the frame's own list of the columns, on a narrow screen
		}
		var found []Column
		for _, n := range names {
			if i := strings.Index(l, n); i >= 0 {
				found = append(found, Column{Name: n, X: cellCol(l, i), Y: y})
			}
		}
		if len(found) < 2 {
			continue
		}
		sort.Slice(found, func(i, j int) bool { return found[i].X < found[j].X })
		out := map[string]Column{}
		for i := range found {
			found[i].Left = found[i].X - 2 // the bar and its space sit left of the header
			if found[i].Left < 0 {
				found[i].Left = 0
			}
			if i+1 < len(found) {
				found[i].RightEnd = found[i+1].X - 2
			} else {
				found[i].RightEnd = columnsEnd(s)
				if _, _, ok := s.Find("Task inspector"); ok && found[i].RightEnd < s.cols {
					found[i].RightEnd++ // the last column's own right edge, one gap before the inspector; the chat's frame has none
				}
			}
			out[found[i].Name] = found[i]
		}
		return out
	}
	return nil
}

// Width is the column's span in cells.
func (c Column) Width() int { return c.RightEnd - c.Left }

// Holds reports whether screen column x is in the column's span.
func (c Column) Holds(x int) bool { return x >= c.Left && x < c.RightEnd }

// ColumnOf is the column whose span holds x ("" when none).
func ColumnOf(cols map[string]Column, x int) string {
	for n, c := range cols {
		if c.Holds(x) {
			return n
		}
	}
	return ""
}

// TitlesIn are the task names (of the given set) drawn inside a column's
// span below its header, with the row each is drawn on.
func TitlesIn(s *Screen, c Column, names []string) map[string]int {
	out := map[string]int{}
	for _, n := range names {
		for _, p := range s.FindAll(n) {
			if p[1] > c.Y && c.Holds(p[0]) {
				if _, seen := out[n]; !seen {
					out[n] = p[1]
				}
			}
		}
	}
	return out
}

// Names is n task names with a prefix: p-01, p-02, …
func Names(prefix string, n int) []string {
	out := make([]string, n)
	for i := range out {
		out[i] = fmt.Sprintf("%s-%02d", prefix, i+1)
	}
	return out
}

// barAt is the x of the ▌ bar left of (x, y) on that row, within 3 cells.
func barAt(s *Screen, x, y int) (int, bool) {
	for bx := x - 1; bx >= 0 && bx >= x-3; bx-- {
		if c := s.Cell(bx, y); c != nil && c.Content == "▌" {
			return bx, true
		}
	}
	return 0, false
}

// Hue names a colour roughly: green, blue, cyan, amber, red, grey, or none.
func Hue(c color.Color) string {
	if c == nil {
		return "none"
	}
	r16, g16, b16, _ := c.RGBA()
	r, g, b := float64(r16>>8), float64(g16>>8), float64(b16>>8)
	max := r
	if g > max {
		max = g
	}
	if b > max {
		max = b
	}
	min := r
	if g < min {
		min = g
	}
	if b < min {
		min = b
	}
	if max-min < 40 {
		return "grey"
	}
	switch {
	case r == max && g > 0.55*r && b < 0.6*r:
		return "amber"
	case r == max:
		return "red"
	case g == max && b > 0.8*g:
		return "cyan"
	case g == max:
		return "green"
	case b == max && g > 0.85*b:
		return "cyan"
	default:
		return "blue"
	}
}

// bgSnapshot is the background of every cell of rows [y0, y1), the part of
// a drawing a fade changes (text such as an age may tick meanwhile).
func (s *Screen) bgSnapshot(y0, y1 int) string {
	var b strings.Builder
	end := columnsEnd(s) // once: it reads the whole screen
	for y := y0; y < y1 && y < s.rows; y++ {
		for x := 0; x < end; x++ {
			fmt.Fprintf(&b, "%v;", s.Bg(x, y))
		}
		b.WriteByte('\n')
	}
	return b.String()
}

// BgChanges samples rows [y0, y1)'s backgrounds every step for d and
// returns how many times they changed and when the last change was.
func (s *Screen) BgChanges(y0, y1 int, d, step time.Duration) (changes int, last time.Duration) {
	start := time.Now()
	prev := s.bgSnapshot(y0, y1)
	for time.Since(start) < d {
		time.Sleep(step)
		cur := s.bgSnapshot(y0, y1)
		if cur != prev {
			changes++
			last = time.Since(start)
			prev = cur
		}
	}
	return changes, last
}

// corners are the rounded frame's glyphs.
const corners = "╭╮╰╯"

// hasCorner reports whether row y holds a frame corner in [x0, x1).
func hasCorner(s *Screen, y, x0, x1 int) bool {
	for x := x0; x < x1; x++ {
		if c := s.Cell(x, y); c != nil && c.Content != "" && strings.Contains(corners, c.Content) {
			return true
		}
	}
	return false
}

// CardPos is where a card's title is drawn: the first occurrence below the
// column headers, inside a column's span (a banner or the header line above
// the columns can name a task too).
func CardPos(s *Screen, cols map[string]Column, name string) (x, y int, col string, ok bool) {
	hy := -1
	for _, c := range cols {
		hy = c.Y
	}
	for _, p := range s.FindAll(name) {
		if p[1] > hy {
			if n := ColumnOf(cols, p[0]); n != "" {
				return p[0], p[1], n, true
			}
		}
	}
	return 0, 0, "", false
}

// WaitAny waits until one of names is drawn, failing after d.
func (s *Screen) WaitAny(d time.Duration, names ...string) {
	s.t.Helper()
	if !s.WaitFor(d, func(text string) bool {
		for _, n := range names {
			if strings.Contains(text, n) {
				return true
			}
		}
		return false
	}) {
		s.t.Fatalf("none of %v drawn within %v", names, d)
	}
}

// framedAt reports whether the card whose title starts at (x, y) is drawn
// selected: its frame's ╭ left of the title, on the title's row, or on the
// spacer above it since drA (a ╭ there is this card's own: the card above
// ends its frame with a ╰).
func framedAt(s *Screen, x, y int) bool {
	for _, fy := range []int{y, y - 1} {
		for fx := x - 3; fx < x; fx++ { // the frame's cell, the bar, a space, the title
			if c := s.Cell(fx, fy); c != nil && c.Content == "╭" {
				return true
			}
		}
	}
	return false
}

// frameFault is what the frame of the card whose title is on row y of c lacks,
// "" for a whole one (§A.1 rule 2): an unbroken border on the spacer above it
// and on the one below, and both sides, under its corners, on its two lines.
func frameFault(s *Screen, c Column, y int) string {
	cell := func(x, y int) string {
		if c := s.Cell(x, y); c != nil && c.Content != "" {
			return c.Content
		}
		return " "
	}
	row := func(y int) string {
		var b strings.Builder
		for x := c.Left; x < c.RightEnd; x++ {
			b.WriteString(cell(x, y))
		}
		return strings.TrimSpace(b.String())
	}
	left := c.Left
	for left < c.RightEnd && cell(left, y-1) == " " {
		left++
	}
	top, bottom := row(y-1), row(y+2)
	right := left + len([]rune(top)) - 1
	border := strings.Repeat("─", max(1, right-left-1))
	switch {
	case top != "╭"+border+"╮":
		return fmt.Sprintf("the row over it is %q, want one unbroken border", top)
	case bottom != "╰"+border+"╯" || cell(left, y+2) != "╰":
		return fmt.Sprintf("the row under it is %q, want one unbroken border under the top one", bottom)
	}
	for _, ly := range []int{y, y + 1} {
		if cell(left, ly) != "│" || cell(right, ly) != "│" {
			return fmt.Sprintf("its line %d has %q and %q as its sides, want │ and │: %q", ly-y+1, cell(left, ly), cell(right, ly), row(ly))
		}
	}
	return ""
}

// ClickCard clicks a card's title (not a banner naming it) and waits until
// the card is drawn selected: a read right after the click may see the frame
// before it (a loaded host). A card already selected is not clicked: since uxB2
// that click opens it.
func ClickCard(t testing.TB, s *Screen, name string) {
	t.Helper()
	x, y, _, ok := CardPos(s, Columns(t, s), name)
	if !ok {
		t.Fatalf("click: no card %q drawn", name)
	}
	if !inForce(t, "uxB2") || !framedAt(s, x, y) {
		s.Click(x, y)
	}
	s.Until(3*time.Second, "the click selects "+name, func() bool {
		x, y, _, ok := CardPos(s, Columns(t, s), name)
		if !ok {
			return false
		}
		return framedAt(s, x, y)
	})
	s.Settle(150*time.Millisecond, 3*time.Second) // the inspector, drawn with it
}

// ShowDone presses d and waits until busmon has acted on it: the Done column's
// header is drawn, and the selection, which d moves there, frames no card of
// another column. Without the wait a loaded host shows ClickCard the frame of
// before d: it skips its click, and d then takes the selection away. The header
// alone is not enough: it is painted above the frame it leaves.
func ShowDone(t testing.TB, s *Screen) {
	t.Helper()
	s.Press("d")
	s.Until(10*time.Second, "d shows Done and selects it", func() bool {
		cols := columnsDrawn(s)
		first, last := cols["In progress"], cols["Blocked"]
		if first.Name == "" || last.Name == "" {
			return false
		}
		row := []rune(s.Line(last.Y))
		if last.X >= len(row) {
			return false
		}
		i := strings.Index(string(row[last.X:]), "Done")
		if i < 0 {
			return false
		}
		done := last.X + cellCol(string(row[last.X:]), i)
		for y := last.Y + 1; y < s.rows; y++ {
			if hasCorner(s, y, first.Left, done-2) {
				return false
			}
		}
		return true
	})
}

// ownerN is a distinct agent name per card, so no two fixture cards share
// an owner: grouping (by owner today, by cause from PR 3) never folds them.
func ownerN(i int) string { return fmt.Sprintf("agent%03d", i) }

// columnsEnd is the first cell of the Task inspector (whose relative times
// tick every second), or of the chat beside the page (uxB3), or the screen's
// width when none is drawn.
func columnsEnd(s *Screen) int {
	if x, _, ok := s.Find("Task inspector"); ok && x > 2 {
		return x - 2
	}
	if left := chatLeft(s); left > 0 && inForce(s.t, "uxB3") {
		return left
	}
	return s.cols
}
