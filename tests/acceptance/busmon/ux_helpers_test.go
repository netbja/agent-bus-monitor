package busmon

import (
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"
)

// busmon's redesign (docs/superpowers/specs/2026-12-28-busmon-redesign-build-plan.md):
// what its tests read on the screen.

// youEntry is one entry of the For you line: "◆ merge <title>".
type youEntry struct {
	Word, Title string // Title without its "…"
	Cut         bool   // the title ended with "…"
	X           int    // the first cell of its ◆
}

// is reports whether e is the entry whose title starts with want: a cut title
// keeps its start, three characters at least, which may be shorter than want.
func (e youEntry) is(want string) bool {
	return strings.HasPrefix(e.Title, want) || e.Cut && len([]rune(e.Title)) >= 3 && strings.HasPrefix(want, e.Title)
}

// youLine is the For you line as drawn: "For you 3  T  ◆ merge …  +2 more".
type youLine struct {
	Y, N, More int
	Entries    []youEntry
}

var (
	youRe     = regexp.MustCompile(`^For you (\d+)\b`)
	youMoreRe = regexp.MustCompile(`\s*\+(\d+) more$`)
)

// youNotKnown is what the For you line says is not known, "" when it says
// nothing of the kind: "For you ? not known: questions, merges, coder".
func youNotKnown(s *Screen) string {
	for y := 2; y < s.rows; y++ {
		text := strings.TrimLeft(s.Line(y), "│ ")
		if rest, ok := strings.CutPrefix(text, "For you ? not known: "); ok {
			return strings.TrimRight(rest, "│ ")
		}
	}
	return ""
}

// nothingWaits is the line when no entry waits, every source read.
const nothingWaits = "Nothing waits for you"

// readYou reads the For you line; ok false when it is not drawn, or says that
// nothing waits or what is not known. The Board's title on a narrow screen
// names its columns, never For you since uxB1.
func readYou(s *Screen) (l youLine, ok bool) {
	left := chatLeft(s)
	for y := 2; y < s.rows; y++ {
		r := []rune(s.Line(y))
		if left > 0 && len(r) > left {
			r = r[:left]
		}
		start := 0
		for start < len(r) && strings.ContainsRune("│ ", r[start]) {
			start++
		}
		text := strings.TrimRight(string(r[start:]), "│ ")
		m := youRe.FindStringSubmatch(text)
		if m == nil {
			continue
		}
		l.Y = y
		l.N, _ = strconv.Atoi(m[1])
		if more := youMoreRe.FindStringSubmatch(text); more != nil {
			l.More, _ = strconv.Atoi(more[1])
			text = strings.TrimSuffix(text, more[0])
		}
		parts := strings.Split(text, "◆ ")
		x := start + len([]rune(parts[0]))
		for _, p := range parts[1:] {
			word, title, _ := strings.Cut(strings.TrimSpace(p), " ")
			title = strings.TrimSpace(title)
			e := youEntry{Word: word, Title: strings.TrimSuffix(title, "…"), Cut: strings.HasSuffix(title, "…"), X: x}
			l.Entries = append(l.Entries, e)
			x += len([]rune("◆ " + p))
		}
		return l, true
	}
	return l, false
}

// entry is the line's entry titled want.
func (l youLine) entry(want string) (youEntry, bool) {
	for _, e := range l.Entries {
		if e.is(want) {
			return e, true
		}
	}
	return youEntry{}, false
}

// projectsCount opens the projects page and is what it counts for the world's
// project under FOR YOU.
func projectsCount(t *testing.T, w *World, s *Screen) (n string) {
	t.Helper()
	s.Press("M")
	s.Until(10*time.Second, "the projects page counts what waits", func() bool {
		x, y, ok := s.Find("FOR YOU")
		for r := y + 1; ok && r < s.rows; r++ {
			if l := []rune(s.Line(r)); strings.Contains(string(l), w.Project) && len(l) > x {
				n = strings.TrimSpace(string(l[x:min(len(l), x+7)]))
				return n != "" && n != "?"
			}
		}
		return false
	})
	return n
}

// clickEntry clicks the entry of the For you line titled want.
func clickEntry(t *testing.T, s *Screen, want string) {
	t.Helper()
	var l youLine
	var e youEntry
	s.Until(10*time.Second, "an entry of the For you line titled "+want, func() bool {
		var ok bool
		if l, ok = readYou(s); !ok {
			return false
		}
		e, ok = l.entry(want)
		return ok
	})
	s.Click(e.X+2, l.Y)
}

// barIs is the hue of the bar of the card whose title is at (x, y), "" when it
// has none: the selected card's frame replaces it.
func barIs(s *Screen, x, y int) string {
	bx, ok := barAt(s, x, y)
	if !ok {
		return ""
	}
	return Hue(s.Fg(bx, y))
}

// waitsForYou reports whether the card name, drawn in col, waits for the
// person: it is in For you; since uxB1 it is in its stage's column with an
// amber bar (a selected card has a frame instead) and an entry on the line.
func waitsForYou(t testing.TB, s *Screen, name, col, stage string) bool {
	if !inForce(t, "uxB1") {
		return col == "For you"
	}
	bar, entry := youMarks(t, s, name)
	return col == stage && entry && (bar == "amber" || bar == "")
}

// youMarks are what uxB1 marks a card that waits with: its bar's hue, and its
// entry on the For you line.
func youMarks(t testing.TB, s *Screen, name string) (bar string, entry bool) {
	if x, y, _, ok := CardPos(s, Columns(t, s), name); ok {
		bar = barIs(s, x, y)
	}
	l, _ := readYou(s)
	_, entry = l.entry(name)
	return bar, entry
}

// entriesLead checks that the cards with an entry are amber and over the cards
// with none in each column, which are not amber.
func entriesLead(t *testing.T, s *Screen, cols map[string]Column, with, without []string) {
	t.Helper()
	last := map[string]int{} // column → the row of its lowest card with an entry
	for _, n := range with {
		x, y, col, ok := CardPos(s, cols, n)
		if !ok {
			t.Errorf("%s waits for the person and has no card", n)
			continue
		}
		last[col] = max(last[col], y)
		if bar := barIs(s, x, y); bar != "amber" && !(bar == "" && framedAt(s, x, y)) {
			t.Errorf("%s waits for the person: its bar is %q, want amber", n, bar)
		}
	}
	for _, n := range without {
		x, y, col, ok := CardPos(s, cols, n)
		if !ok {
			continue
		}
		if y < last[col] {
			t.Errorf("%s asks nothing and is over a card that waits for the person in %s", n, col)
		}
		if barIs(s, x, y) == "amber" {
			t.Errorf("%s asks nothing and its bar is amber", n)
		}
	}
}

// Rect is a part of the screen, its last row and column included.
type Rect struct{ X0, Y0, X1, Y1 int }

// boardArea is where the columns are: their headers' row and spans, read before a
// window covers them.
type boardArea struct {
	cols map[string]Column
	y    int // the headers' row
	end  int // the first cell past the last column
}

func areaOf(t testing.TB, s *Screen) boardArea {
	t.Helper()
	a := boardArea{cols: Columns(t, s)}
	for _, c := range a.cols {
		a.y, a.end = c.Y, max(a.end, c.RightEnd)
	}
	return a
}

// window is the window open over the columns (uxB2): a frame under their
// headers' row, or over it, that no one column holds, which a card's frame and
// the inspector's never are.
func (a boardArea) window(s *Screen) (Rect, bool) {
	cell := func(x, y int) string {
		if c := s.Cell(x, y); c != nil {
			return c.Content
		}
		return ""
	}
	for y := a.y - 3; y < s.rows; y++ {
		for x := 0; x < a.end-1; x++ {
			if y < 0 || cell(x, y) != "╭" {
				continue
			}
			x1 := x + 1
			for x1 < s.cols && cell(x1, y) != "╮" && cell(x1, y) != "╭" {
				x1++
			}
			if x1 >= s.cols || cell(x1, y) != "╮" || ColumnOf(a.cols, x) != "" && ColumnOf(a.cols, x) == ColumnOf(a.cols, x1) {
				continue
			}
			for y1 := y + 1; y1 < s.rows; y1++ {
				if cell(x, y1) == "╰" && cell(x1, y1) == "╯" {
					if x > 0 || x1 < s.cols-1 { // the Board's own frame, its top over the headers
						return Rect{x, y, x1, y1}, true
					}
				}
			}
		}
	}
	return Rect{}, false
}

// textIn is the text of r, one line a row.
func (s *Screen) textIn(r Rect) string {
	var out []string
	for y := r.Y0; y <= r.Y1 && y < s.rows; y++ {
		l := []rune(s.Line(y))
		if r.X0 < len(l) {
			out = append(out, string(l[r.X0:min(r.X1+1, len(l))]))
		} else {
			out = append(out, "")
		}
	}
	return strings.Join(out, "\n")
}

// windowText is the text of the window open over the columns, "" when none is.
func (a boardArea) windowText(s *Screen) string {
	r, ok := a.window(s)
	if !ok {
		return ""
	}
	return s.textIn(r)
}

// closeWindow presses Esc until no window is over the columns: a free text
// being typed may take one of its own.
func (a boardArea) closeWindow(t *testing.T, s *Screen) {
	t.Helper()
	for range 3 {
		if a.windowText(s) == "" {
			return
		}
		s.Press(KeyEsc)
		s.Settle(300*time.Millisecond, 3*time.Second)
	}
	if text := a.windowText(s); text != "" {
		t.Fatalf("Esc three times leaves the window open:\n%s", text)
	}
}

// chatText is the text of the chat open, "" when none is.
func chatText(s *Screen) string {
	left := chatLeft(s)
	if left <= 0 {
		return ""
	}
	return s.textIn(Rect{left, 0, s.cols - 1, s.rows - 1})
}

// closeChat presses Esc, then c for a chat beside the page, until none is open.
func closeChat(t *testing.T, s *Screen) {
	t.Helper()
	for i := range 4 {
		if chatLeft(s) == 0 {
			return
		}
		if i == 2 && inForce(t, "uxB3") {
			s.Press("c")
		} else {
			s.Press(KeyEsc)
		}
		s.Settle(300*time.Millisecond, 3*time.Second)
	}
	t.Fatalf("the chat does not close:\n%s", s.Text())
}

// nothingSent fails when the person's busmon wrote anything on the cmd stream
// since mark, or answered one of asks.
func nothingSent(t *testing.T, w *World, s *Screen, mark, where string, asks ...string) {
	t.Helper()
	time.Sleep(time.Second) // the time a write takes to land
	if sent := w.SentBy(mark); len(sent) != 0 {
		t.Fatalf("%s: %d entries sent, want none: %v\n%s", where, len(sent), sent[0].Values, s.Text())
	}
	for _, id := range asks {
		if a := w.AskAnswers(id); len(a) != 0 {
			t.Fatalf("%s: answered %v, want nothing\n%s", where, a, s.Text())
		}
	}
}
