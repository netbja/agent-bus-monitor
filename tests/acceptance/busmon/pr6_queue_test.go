package busmon

import (
	"strings"
	"testing"
	"time"
)

// Round 3, PR 6: the Queue as one line (plan §1.4; §5 "PR 6").

// queueWorld has a board card and three queued requests (sent, not
// accepted), so the Queue holds them.
func queueWorld(t *testing.T) (*World, []string) {
	w := NewWorld(t, forPR(t, "pr6"))
	w.Card("queue-anchor", "coder", "working", time.Hour)
	queued := []string{"queued-one", "queued-two", "queued-three"}
	for i, n := range queued {
		w.Request(n, ownerN(i), "do "+n)
	}
	return w, queued
}

// queueLine is the row of the collapsed or open Queue's own line.
func queueLine(s *Screen) (x, y int, ok bool) { return s.Find("▸ Queue") }

// queuedShown reports whether any queued task is drawn below row y.
func queuedShown(s *Screen, names []string, below int) bool {
	for _, n := range names {
		for _, p := range s.FindAll(n) {
			if p[1] > below {
				return true
			}
		}
	}
	return false
}

// TestPR6CollapsedLineAlwaysDrawn: collapsed, the Queue is one line naming
// its counts and how to open it; its tasks are not listed.
func TestPR6CollapsedLineAlwaysDrawn(t *testing.T) {
	w, queued := queueWorld(t)
	s := w.Launch(refCols, refRows)
	s.WaitAny(10*time.Second, "queue-anchor")
	time.Sleep(1200 * time.Millisecond)
	_, y, ok := queueLine(s)
	if !ok {
		t.Fatalf("no \"▸ Queue\" line when collapsed:\n%s", s.Text())
	}
	if !strings.Contains(s.Line(y), "Q") || !strings.Contains(s.Line(y), "3") {
		t.Errorf("the Queue line does not give its count and Q: %q", s.Line(y))
	}
	if queuedShown(s, queued, y) {
		t.Errorf("collapsed, the Queue lists its tasks")
	}
}

// TestPR6QAndClickToggle: Q opens and closes the Queue (two states, no
// third); a click on its line does the same.
func TestPR6QAndClickToggle(t *testing.T) {
	w, queued := queueWorld(t)
	s := w.Launch(refCols, refRows)
	s.WaitAny(10*time.Second, "queue-anchor")
	time.Sleep(1200 * time.Millisecond)
	open := func() bool {
		_, y, ok := queueLine(s)
		return ok && queuedShown(s, queued, y)
	}
	if open() {
		t.Fatal("the Queue starts open")
	}
	_, closedY, ok := queueLine(s)
	if !ok {
		t.Fatal("no Queue line")
	}
	// Closed again is its line back on its row with nothing under it, not
	// merely a frame where the open Queue is not drawn yet.
	closed := func() bool {
		_, y, ok := queueLine(s)
		return ok && y == closedY && !queuedShown(s, queued, y)
	}
	s.Press("Q")
	s.Until(3*time.Second, "Q opens the Queue", open)
	s.Press("Q")
	s.Until(3*time.Second, "a second Q closes the Queue (no third mode)", closed)
	x, y, _ := queueLine(s)
	s.Click(x, y)
	s.Until(3*time.Second, "a click on the Queue line opens it", open)
	x, y, _ = queueLine(s)
	s.Click(x, y)
	s.Until(3*time.Second, "a second click closes it", closed)
}

// TestPR6BoardShrinksByQueueHeight: open, the Queue sits under the Board,
// which keeps its header and ends above the Queue.
func TestPR6BoardShrinksByQueueHeight(t *testing.T) {
	w, queued := queueWorld(t)
	s := w.Launch(refCols, refRows)
	s.WaitAny(10*time.Second, "queue-anchor")
	time.Sleep(1200 * time.Millisecond)
	head := Columns(t, s)["In progress"].Y
	_, closedY, ok := queueLine(s)
	if !ok {
		t.Fatal("no Queue line")
	}
	s.Press("Q")
	s.Until(3*time.Second, "Q opens the Queue above its collapsed row", func() bool {
		_, y, ok := queueLine(s)
		return ok && y < closedY && queuedShown(s, queued[:1], y)
	})
	if got := Columns(t, s)["In progress"].Y; got != head {
		t.Errorf("opening the Queue moved the Board's header from row %d to %d", head, got)
	}
	_, openY, ok := queueLine(s)
	if !ok {
		t.Fatal("no Queue line once open")
	}
	for _, n := range queued {
		// Below the line only: the open Queue has the focus, so the inspector,
		// higher on the screen, names its selected row too.
		if !queuedShown(s, []string{n}, openY) {
			t.Errorf("%s is not listed under the Queue's line (row %d)", n, openY)
		}
	}
	if x, y, _, ok := CardPos(s, Columns(t, s), "queue-anchor"); ok && y >= openY {
		t.Errorf("a Board card (%d,%d) is drawn at or below the open Queue (row %d)", x, y, openY)
	}
}
