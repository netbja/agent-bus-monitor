package busmon

import (
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"
)

// Round 3, PR 2: the Board's cards (plan §1.1, §1.3; §5 "PR 2").

// rowsOf is the sorted rows the named titles are drawn on.
func rowsOf(m map[string]int) []int {
	var out []int
	for _, y := range m {
		out = append(out, y)
	}
	sort.Ints(out)
	return out
}

// waitTitles waits until In progress draws at least n of names. WaitAny
// returns at the first card, and on a loaded host the terminal can be read
// while the first frame is still being written: the lower cards come later.
func waitTitles(t *testing.T, s *Screen, names []string, n int) {
	t.Helper()
	s.WaitAny(10*time.Second, names...)
	s.Until(10*time.Second, strconv.Itoa(n)+" cards in In progress", func() bool {
		return len(TitlesIn(s, Columns(t, s)["In progress"], names)) >= n
	})
}

// TestPR2CardIsTwoLinesWithoutBorder: consecutive cards of a column are two
// rows apart (two lines, no border), three since drA's spacer row, and an
// unselected card's two lines hold no frame glyph.
func TestPR2CardIsTwoLinesWithoutBorder(t *testing.T) {
	w := NewWorld(t, forPR(t, "pr2"))
	names := Names("two-line", 4)
	for i, n := range names {
		w.Card(n, ownerN(i), "working", time.Duration(i+1)*time.Hour)
	}
	s := w.Launch(refCols, refRows)
	waitTitles(t, s, names, len(names))
	cols := Columns(t, s)
	in := cols["In progress"]
	got := TitlesIn(s, in, names)
	if len(got) != len(names) {
		t.Fatalf("In progress shows %d of %d cards: %v", len(got), len(names), got)
	}
	rows := rowsOf(got)
	for i := 1; i < len(rows); i++ {
		if want := cardPitch(t); rows[i]-rows[i-1] != want {
			t.Fatalf("cards are not %d rows apart: title rows %v", want, rows)
		}
	}
	ClickCard(t, s, names[0])
	for _, n := range names[1:] {
		y := got[n]
		for _, row := range []int{y, y + 1} {
			if hasCorner(s, row, in.Left, in.RightEnd) {
				t.Errorf("unselected card %s has a frame glyph on row %d: %q", n, row, s.Line(row))
			}
		}
	}
}

// TestPR2OnlySelectedCardFramedSameSize: the selected card alone has a
// rounded frame, and moving the selection moves no card: the frame takes no
// row of its own.
func TestPR2OnlySelectedCardFramedSameSize(t *testing.T) {
	w := NewWorld(t, forPR(t, "pr2"))
	names := Names("framed", 4)
	for i, n := range names {
		w.Card(n, ownerN(i), "working", time.Duration(i+1)*time.Hour)
	}
	s := w.Launch(refCols, refRows)
	waitTitles(t, s, names, len(names))
	in := Columns(t, s)["In progress"]
	framed := func() []string {
		var out []string
		cur := TitlesIn(s, in, names)
		for _, n := range names {
			y := cur[n]
			// The row above holds the frame's top since drA; a ╰ there is the
			// bottom of the card above.
			top := y-1 > in.Y && strings.Contains(colText(s, in, y-1), "╭")
			if hasCorner(s, y, in.Left, in.RightEnd) || hasCorner(s, y+1, in.Left, in.RightEnd) || top {
				out = append(out, n)
			}
		}
		return out
	}
	onlyFramed := func(n string) {
		t.Helper()
		s.Until(3*time.Second, "the only framed card is the selected "+n, func() bool {
			f := framed()
			return len(f) == 1 && f[0] == n
		})
	}
	ClickCard(t, s, names[1])
	onlyFramed(names[1])
	before := TitlesIn(s, in, names)
	ClickCard(t, s, names[2])
	onlyFramed(names[2])
	after := TitlesIn(s, in, names)
	for _, n := range names {
		if before[n] != after[n] {
			t.Errorf("selecting another card moved %s from row %d to %d: the frame must keep the card's size", n, before[n], after[n])
		}
	}
}

// checkBar asserts a ▌ bar of the given hue left of both lines of name's card.
func checkBar(t *testing.T, s *Screen, cols map[string]Column, name, hue string) {
	t.Helper()
	x, y, _, ok := CardPos(s, cols, name)
	if !ok {
		t.Errorf("%s: no card drawn", name)
		return
	}
	for _, row := range []int{y, y + 1} {
		bx, ok := barAt(s, x, row)
		if !ok {
			t.Errorf("%s: no ▌ bar left of row %d: %q", name, row, s.Line(row))
			continue
		}
		if got := Hue(s.Fg(bx, row)); got != hue {
			t.Errorf("%s: bar on row %d is %s (%v), want %s", name, row, got, s.Fg(bx, row), hue)
		}
	}
}

// TestPR2BarRoleAndStateWord: each card has a ▌ bar on both lines in its
// state's role (green in progress, blue review, red blocked over 48 h); with
// no colour, line 2 names the state. The For you card's amber bar needs the
// For you column, which PR 3 brings (plan §4): TestPR3ForYouBarIsAmber.
func TestPR2BarRoleAndStateWord(t *testing.T) {
	req := forPR(t, "pr2")
	w := NewWorld(t, req)
	w.Card("bar-working", "coder", "working", time.Hour)
	w.InReview("bar-review", "coder2")
	w.Card("bar-blocked", "coder3", "blocked", 50*time.Hour)
	w.Card("bar-anchor", "coder4", "working", 2*time.Hour)
	s := w.Launch(refCols, refRows)
	s.WaitAny(10*time.Second, "bar-blocked")
	ClickCard(t, s, "bar-anchor") // since drA the selected card's frame replaces its bar
	cols := Columns(t, s)
	want := map[string]string{"bar-working": "green", "bar-review": "blue", "bar-blocked": "red"}
	for name, hue := range want {
		checkBar(t, s, cols, name, hue)
	}

	// No colour: the bar's meaning is in words on line 2.
	w2 := NewWorld(t, req)
	w2.Extra = append(w2.Extra, "NO_COLOR=1")
	w2.Card("word-working", "coder", "working", time.Hour)
	w2.InReview("word-review", "coder2")
	w2.Card("word-blocked", "coder3", "blocked", 50*time.Hour)
	s2 := w2.Launch(refCols, refRows)
	s2.WaitAny(10*time.Second, "word-blocked")
	cols2 := Columns(t, s2)
	for name, word := range map[string]string{"word-working": "working", "word-review": "review", "word-blocked": "blocked"} {
		_, y, _, ok := CardPos(s2, cols2, name)
		if !ok {
			t.Errorf("%s: no card drawn without colour", name)
			continue
		}
		if !strings.Contains(s2.Line(y+1), word) {
			t.Errorf("without colour, %s's line 2 does not say %q: %q", name, word, s2.Line(y+1))
		}
	}
}

// TestPR2TwelveOfFourteenVisible: at the reference geometry (1900×1000 px,
// 236×60 cells) a column of 14 cards shows at least 12.
func TestPR2TwelveOfFourteenVisible(t *testing.T) {
	w := NewWorld(t, forPR(t, "pr2"))
	names := Names("dense", 14)
	for i, n := range names {
		w.Card(n, ownerN(i), "working", time.Duration(i+1)*time.Minute*7)
	}
	s := w.Launch(refCols, refRows)
	waitTitles(t, s, names, 12)
	in := Columns(t, s)["In progress"]
	if got := TitlesIn(s, in, names); len(got) < 12 {
		t.Fatalf("In progress shows %d of 14 cards at 236×60, want at least 12", len(got))
	}
}

// TestPR2EmptyColumnIsNarrow: an empty column is narrower than a full one
// and says "empty".
func TestPR2EmptyColumnIsNarrow(t *testing.T) {
	w := NewWorld(t, forPR(t, "pr2"))
	for i, n := range Names("full", 3) {
		w.Card(n, ownerN(i), "working", time.Duration(i+1)*time.Hour)
	}
	s := w.Launch(refCols, refRows)
	s.WaitAny(10*time.Second, "full-01", "full-02", "full-03")
	cols := Columns(t, s)
	in, rev := cols["In progress"], cols["Review"]
	if rev.Width() >= in.Width() {
		t.Errorf("empty Review is %d cells wide, full In progress %d: an empty column is narrower", rev.Width(), in.Width())
	}
	found := false
	for _, p := range s.FindAll("empty") {
		if p[1] > rev.Y && rev.Holds(p[0]) {
			found = true
		}
	}
	if !found {
		t.Errorf("empty Review does not say \"empty\"")
	}
}

var moreRe = regexp.MustCompile(`↓ (\d+) more`)

// moreIn is the n of a column's "↓ n more" line, ok false when none.
func moreIn(s *Screen, c Column) (int, bool) {
	for y := c.Y + 1; y < s.rows; y++ {
		l := []rune(s.Line(y))
		if c.Left >= len(l) {
			continue
		}
		end := c.RightEnd
		if end > len(l) {
			end = len(l)
		}
		if m := moreRe.FindStringSubmatch(string(l[c.Left:end])); m != nil {
			n, _ := strconv.Atoi(m[1])
			return n, true
		}
	}
	return 0, false
}

// TestPR2MoreLineEqualsHidden: a clipped column ends with "↓ n more", n the
// cards not drawn.
func TestPR2MoreLineEqualsHidden(t *testing.T) {
	w := NewWorld(t, forPR(t, "pr2"))
	names := Names("clip", 40)
	for i, n := range names {
		w.Card(n, ownerN(i), "working", time.Duration(i+1)*time.Minute*3)
	}
	s := w.Launch(refCols, refRows)
	s.WaitAny(10*time.Second, names...)
	// The line is under the cards: once it is drawn, so are they.
	s.WaitFor(10*time.Second, func(string) bool {
		_, ok := moreIn(s, Columns(t, s)["In progress"])
		return ok
	})
	in := Columns(t, s)["In progress"]
	shown := len(TitlesIn(s, in, names))
	n, ok := moreIn(s, in)
	if !ok {
		t.Fatalf("40 cards, %d shown, and no \"↓ n more\" line", shown)
	}
	if n != len(names)-shown {
		t.Errorf("\"↓ %d more\" with %d of %d shown: want %d", n, shown, len(names), len(names)-shown)
	}
}

// TestPR2PgDnMovesFocusedColumnOnly: PgDn pages the focused column; the
// others keep what they show.
func TestPR2PgDnMovesFocusedColumnOnly(t *testing.T) {
	w := NewWorld(t, forPR(t, "pr2"))
	work, block := Names("page-work", 40), Names("page-block", 40)
	for i := range work {
		w.Card(work[i], ownerN(i), "working", time.Duration(i+1)*time.Minute*3)
		w.Card(block[i], ownerN(100+i), "blocked", time.Duration(i+1)*time.Minute*3)
	}
	s := w.Launch(refCols, refRows)
	s.WaitAny(10*time.Second, work...)
	cols := Columns(t, s)
	first := ""
	for _, n := range work { // the first In progress card that is drawn
		if _, ok := TitlesIn(s, cols["In progress"], work)[n]; ok {
			first = n
			break
		}
	}
	if first == "" {
		t.Fatalf("no In progress card drawn")
	}
	ClickCard(t, s, first) // focus In progress
	cols = Columns(t, s)
	beforeW, beforeB := TitlesIn(s, cols["In progress"], work), TitlesIn(s, cols["Blocked"], block)
	s.Press(KeyPgDn)
	s.Until(3*time.Second, "PgDn pages In progress, the focused column", func() bool {
		after := TitlesIn(s, cols["In progress"], work)
		return len(after) > 0 && !sameKeys(beforeW, after)
	})
	if afterB := TitlesIn(s, cols["Blocked"], block); !sameKeys(beforeB, afterB) {
		t.Errorf("PgDn in In progress changed what Blocked shows")
	}
}

func sameKeys(a, b map[string]int) bool {
	if len(a) != len(b) {
		return false
	}
	for k := range a {
		if _, ok := b[k]; !ok {
			return false
		}
	}
	return true
}

// TestPR2ColumnChangeTicksAtMostTwoSeconds: with animations on, a card that
// changes column gets a fading background for at most 2 s, then nothing. The
// limit is on what the terminal shows, so a late frame or a late sample on a
// loaded host can pass it: up to three moves into Blocked, one within the
// limits is enough. Only that move is judged; the move back resets the card.
func TestPR2ColumnChangeTicksAtMostTwoSeconds(t *testing.T) {
	w := NewWorld(t, forPR(t, "pr2"))
	w.Set("display.animations", "true")
	w.Card("mover", "coder", "working", time.Hour)
	w.Card("still", "coder2", "working", 2*time.Hour)
	s := w.Launch(refCols, refRows)
	s.WaitAny(10*time.Second, "mover")
	y0 := Columns(t, s)["In progress"].Y + 1
	var failed []string
	for i := range 3 {
		if i > 0 {
			moveMover(t, w, s, "working", "In progress")
			waitFadeOver(t, s, y0)
		}
		why := fadeIntoBlocked(t, w, s, y0)
		if why == "" {
			return
		}
		t.Logf("move %d: %s", i+1, why)
		failed = append(failed, why)
	}
	t.Errorf("no move of %d into Blocked faded for at most 2 s:\n%s", len(failed), strings.Join(failed, "\n"))
}

// moveMover moves the card mover to column, once the text is still, and
// waits until it is drawn there.
func moveMover(t *testing.T, w *World, s *Screen, state, column string) {
	t.Helper()
	s.Settle(time.Second, 5*time.Second)
	w.Card("mover", "coder", state, time.Minute)
	s.Until(5*time.Second, "mover reaches "+column, func() bool {
		// Re-read the headers: an empty column is narrow (§1.1), and widens
		// as mover enters it, moving its header.
		_, _, col, ok := CardPos(s, Columns(t, s), "mover")
		return ok && col == column
	})
}

// waitFadeOver waits until the backgrounds have been still for 1 s, and at
// least a fade's length: what is left of the reset's fade would otherwise
// pass for the next move's.
func waitFadeOver(t *testing.T, s *Screen, y0 int) {
	t.Helper()
	time.Sleep(2*time.Second + 250*time.Millisecond)
	for range 5 {
		if c, _ := s.BgChanges(y0, s.rows, time.Second, 40*time.Millisecond); c == 0 {
			return
		}
	}
	t.Fatal("the backgrounds still change 7 s after the card moved back: the fade must stop")
}

// fadeIntoBlocked moves mover to Blocked and says what is wrong with its
// fade, "" when nothing is.
func fadeIntoBlocked(t *testing.T, w *World, s *Screen, y0 int) string {
	t.Helper()
	moveMover(t, w, s, "blocked", "Blocked")
	moved := time.Now()
	changes, last := s.BgChanges(y0, s.rows, 3*time.Second, 40*time.Millisecond)
	if changes == 0 {
		return "no background change after a column change: the 2 s fade is missing"
	}
	if last > 2*time.Second+250*time.Millisecond {
		return fmt.Sprintf("the fade still changed %v after the card moved: at most 2 s", last)
	}
	if c, _ := s.BgChanges(y0, s.rows, time.Second, 40*time.Millisecond); c != 0 {
		return fmt.Sprintf("%d background changes %v after the move: the fade must stop", c, time.Since(moved))
	}
	return ""
}

// chevrons are the removed strip's and shuttle's glyph runs (plan §1.3).
var chevronRe = regexp.MustCompile(`›─|─»|»»`)

// TestPR2NoStripRow: no drawing holds the strip's chevron row, animations on.
func TestPR2NoStripRow(t *testing.T) {
	w := NewWorld(t, forPR(t, "pr2"))
	w.Set("display.animations", "true")
	w.Accepted("strip-accepted", "coder")
	w.Card("strip-working", "coder2", "working", time.Minute)
	s := w.Launch(refCols, refRows)
	s.WaitAny(10*time.Second, "strip-working")
	w.Card("strip-working", "coder2", "blocked", time.Minute) // a change, so any motion runs
	end := time.Now().Add(3 * time.Second)
	for time.Now().Before(end) {
		if m := chevronRe.FindString(s.Text()); m != "" {
			t.Fatalf("a strip row is drawn (%q):\n%s", m, s.Text())
		}
		time.Sleep(50 * time.Millisecond)
	}
}
