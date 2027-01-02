package busmon

import (
	"strings"
	"testing"
	"time"
)

// mergeEnter (the person's directive 1798724142551-0): on an ordinary PR's merge
// question a plain Enter is enough, and Left and Right move between Merge and
// Cancel. Merge is selected when it opens. mergeY's other rules stay.

// asked opens PR 101's merge question from its card, and leaves the time that
// tells the next key from a paste.
func asked(t *testing.T, s *Screen, where string) {
	t.Helper()
	ClickCard(t, s, "PR 101")
	opensMerge(t, s, where)
	time.Sleep(200 * time.Millisecond)
}

// toCancel selects Cancel from Merge: since mb2, Read the code is between them.
func toCancel(t *testing.T, s *Screen) {
	t.Helper()
	s.Press(KeyRight)
	if inForce(t, "mb2") {
		s.Press(KeyRight)
	}
}

// closes waits until the question is gone.
func closes(s *Screen, where string) {
	s.t.Helper()
	s.Until(5*time.Second, where+" closes the dialog", func() bool { return !mergeQuestion.MatchString(s.Text()) })
}

// TestMergeEnterMerges: Enter alone is one yes, and pressed again it is still
// one, for this PR and none for the next.
func TestMergeEnterMerges(t *testing.T) {
	w, s, it := mergeYScreen(t, "mergeEnter")
	w.MergeQueue(it, mergeItem(102, "Another one", "someone/other", true))
	s.Until(12*time.Second, "the queue is read again", func() bool { return forYouN(s) == 2 })
	asked(t, s, "m")
	s.Press(KeyEnter)
	closes(s, "Enter")
	s.Press(KeyEnter, KeyEnter)
	if e, p := oneThatStays(func() (int, int) { return w.Yeses(101) }); e != 1 || p != 1 {
		t.Errorf("Enter: PR 101 has %d entries to master and %d proofs, want one yes that stays the only one", e, p)
	}
	if e, p := w.Yeses(102); e != 0 || p != 0 {
		t.Errorf("Enter pressed again: PR 102 has %d entries to master and %d proofs, want none", e, p)
	}
}

// TestMergeEnterTheArrowsChoose: Right then Enter is a no, and Left
// brings Merge back.
func TestMergeEnterTheArrowsChoose(t *testing.T) {
	w, s, _ := mergeYScreen(t, "mergeEnter")
	asked(t, s, "m")
	toCancel(t, s)
	s.Press(KeyEnter)
	closes(s, "Right, Enter")
	noYes(t, w, s, "Right, Enter")

	asked(t, s, "m again")
	toCancel(t, s)
	s.Press(KeyLeft)
	if inForce(t, "mb2") { // Read the code is between them
		s.Press(KeyLeft)
	}
	s.Press(KeyEnter)
	oneYes(t, w, s, "Right, Left, Enter")
}

// TestMergeEnterOpensOnMerge: after a Cancel by the arrows, Enter alone merges.
func TestMergeEnterOpensOnMerge(t *testing.T) {
	w, s, _ := mergeYScreen(t, "mergeEnter")
	asked(t, s, "m")
	toCancel(t, s)
	s.Press(KeyEnter)
	closes(s, "Right, Enter")
	asked(t, s, "m again")
	s.Press(KeyEnter)
	oneYes(t, w, s, "Enter on a question opened again")
}

// TestMergeEnterTheSelectedButtonIsSeen: the two buttons look different, and
// their looks change places with the selection.
func TestMergeEnterTheSelectedButtonIsSeen(t *testing.T) {
	_, s, _ := mergeYScreen(t, "mergeEnter")
	asked(t, s, "m")
	look := func(button string) string {
		t.Helper()
		x, y, ok := s.Find(button)
		if !ok {
			t.Fatalf("%s is not drawn\n%s", button, s.Text())
		}
		return s.Cell(x+2, y).Style.String() // its word's first letter
	}
	on, off := look("[ Merge ]"), look("[ Cancel ]")
	if on == off {
		t.Fatalf("nothing shows which button Enter presses: both are drawn %q\n%s", on, s.Text())
	}
	for _, c := range []struct{ key, how, merge, cancel string }{
		{KeyRight, "Right", off, on},
		{KeyLeft, "Left", on, off},
	} {
		s.Press(c.key)
		if inForce(t, "mb2") { // Read the code is between them
			s.Press(c.key)
		}
		if !s.WaitFor(3*time.Second, func(string) bool { return look("[ Merge ]") == c.merge && look("[ Cancel ]") == c.cancel }) {
			t.Errorf("after %s, Merge is drawn %q and Cancel %q, want %q and %q", c.how, look("[ Merge ]"), look("[ Cancel ]"), c.merge, c.cancel)
		}
	}
}

// TestMergeEnterNeverByAccident: Enter with esc in one write, in a paste the
// terminal marks, on a question the terminal does not draw whole, or for a head
// pushed to since, sends nothing.
func TestMergeEnterNeverByAccident(t *testing.T) {
	w, s, it := mergeYScreen(t, "mergeEnter")
	asked(t, s, "m")
	s.Type(KeyEsc + KeyEnter)
	closes(s, "esc and Enter in one write")
	noYes(t, w, s, "esc and Enter in one write")

	asked(t, s, "before a paste")
	s.Type("\x1b[200~" + KeyEnter + "\x1b[201~")
	noYes(t, w, s, "Enter in a paste")
	if mergeQuestion.MatchString(s.Text()) {
		s.Press(KeyEsc)
	}
	closes(s, "esc")

	asked(t, s, "before a small terminal")
	resize(t, s, refCols, 3)
	if text := s.Text(); mergeQuestion.MatchString(text) && strings.Contains(text, "[ Merge ]") {
		t.Fatalf("setup: three rows still draw the whole dialog\n%s", text)
	}
	s.Press(KeyEnter)
	noYes(t, w, s, "Enter on a dialog that is not drawn")
	resize(t, s, refCols, refRows)
	noYes(t, w, s, "the terminal large again")
	if mergeQuestion.MatchString(s.Text()) {
		s.Press(KeyEsc)
	}
	closes(s, "esc")

	asked(t, s, "before a push")
	it.Head = strings.Repeat("d", 40)
	w.MergeQueue(it, mergeItem(102, "Another one", "someone/other", true))
	s.Until(12*time.Second, "the queue is read again", func() bool { return forYouN(s) == 2 })
	time.Sleep(200 * time.Millisecond)
	s.Press(KeyEnter)
	noYes(t, w, s, "Enter after a push")
}
