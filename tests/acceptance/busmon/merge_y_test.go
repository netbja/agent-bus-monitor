package busmon

import (
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/creack/pty"

	"github.com/netbja/agent-bus-monitor/bus"
)

// mergeY (the person's answer to ask 1798374075081-0, question mergey: "Yes, y
// or click"): an ordinary PR's merge is confirmed with y or a click on
// [ Merge ]. The key that opened the dialog, a paste, and what the screen does
// not draw never answer it, nor does Enter until mergeEnter (merge_enter_test.go).
// A guardrail PR keeps its typed word.

// mergeYScreen is a busmon on the Board with PR 101 ready and its card
// selected.
func mergeYScreen(t *testing.T, pr string, guardrail ...string) (*approvedWorld, *Screen, bus.MergeItem) {
	t.Helper()
	w := newApprovedWorld(t, forPR(t, pr))
	it := mergeItem(101, "A first one", "someone/first", true)
	it.Guardrail = guardrail
	w.MergeQueue(it)
	s := w.Launch(refCols, refRows)
	waitCard(t, s, "before", "PR 101", "For you", "", 1)
	ClickCard(t, s, "PR 101")
	return w, s, it
}

// noYes gives a yes the time to reach the broker, then wants none there, for
// the PR asked about or for the other one a test adds.
func noYes(t *testing.T, w *approvedWorld, s *Screen, where string) {
	t.Helper()
	time.Sleep(time.Second)
	for _, pr := range []int{101, 102} {
		if e, p := w.Yeses(pr); e != 0 || p != 0 {
			t.Fatalf("%s: PR %d has %d entries to master and %d proofs, want none\n%s", where, pr, e, p, s.Text())
		}
	}
}

// oneYes waits for the card to move, then for one yes on the broker, and wants
// it to stay the only one. busmon moves the card before its write lands (12 to
// 22 ms measured), so none yet is not a fault; a second yes, later, is.
func oneYes(t *testing.T, w *approvedWorld, s *Screen, where string) {
	t.Helper()
	waitCard(t, s, where, "PR 101", "Merge", "merging · yes ", 0)
	e, p := oneThatStays(func() (int, int) { return w.Yeses(101) })
	if e != 1 || p != 1 {
		t.Errorf("%s: %d entries to master and %d proofs, want one yes that stays the only one", where, e, p)
	}
}

// oneThatStays reads until there is an entry and a proof, at most 5 s, then for
// one second more, and returns what it read last. That last read comes at the
// end of the second or after it: a second yes just before is seen.
func oneThatStays(read func() (entries, proofs int)) (e, p int) {
	e, p = read()
	for end := time.Now().Add(5 * time.Second); (e == 0 || p == 0) && time.Now().Before(end); {
		time.Sleep(25 * time.Millisecond)
		e, p = read()
	}
	for end := time.Now().Add(time.Second); e == 1 && p == 1 && time.Now().Before(end); {
		time.Sleep(50 * time.Millisecond)
		e, p = read()
	}
	return e, p
}

// TestHarnessOneThatStays, on a clock of its own: a yes that lands late counts,
// and so does a second one, up to the end of the second.
func TestHarnessOneThatStays(t *testing.T) {
	const never = time.Hour
	for _, c := range []struct {
		name          string
		first, second time.Duration // when each lands, from the first read
		want          int
	}{
		{"there at once", 0, never, 1},
		{"22 ms late", 22 * time.Millisecond, never, 1},
		{"at the last moment", 5 * time.Second, never, 1},
		{"never", never, never, 0},
		{"two at once", 0, 0, 2},
		{"a second one early", 0, 30 * time.Millisecond, 2},
		{"a second one in the last interval", 0, 980 * time.Millisecond, 2},
		{"a second one at the end", 0, time.Second, 2},
	} {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				start := time.Now()
				e, p := oneThatStays(func() (int, int) {
					// A read takes time: the readings do not fall on the end by themselves.
					time.Sleep(7 * time.Millisecond)
					n := 0
					for _, at := range []time.Duration{c.first, c.second} {
						if time.Since(start) >= at {
							n++
						}
					}
					return n, n
				})
				if e != c.want || p != c.want {
					t.Errorf("read %d and %d, want %d", e, p, c.want)
				}
			})
		})
	}
}

// resize gives the terminal another size, as its window would.
func resize(t *testing.T, s *Screen, cols, rows int) {
	t.Helper()
	s.emu.Resize(cols, rows)
	s.cols, s.rows = cols, rows
	if err := pty.Setsize(s.pty, &pty.Winsize{Cols: uint16(cols), Rows: uint16(rows)}); err != nil {
		t.Fatal(err)
	}
	s.Settle(300*time.Millisecond, 3*time.Second)
}

// TestMergeYNeitherEnterNorMAnswers: m pressed twelve times from the card leaves
// the dialog open and sends nothing, and so does Enter until mergeEnter; y then
// sends one yes.
func TestMergeYNeitherEnterNorMAnswers(t *testing.T) {
	w, s, _ := mergeYScreen(t, "mergeY")
	opensMerge(t, s, "the first m")
	for i := 0; i < 11; i++ {
		s.Press("m")
	}
	if !inForce(t, "mergeEnter") {
		s.Press(KeyEnter, KeyTab, KeyEnter)
	}
	noYes(t, w, s, "m twelve times, then Enter while it is no answer")
	if !mergeQuestion.MatchString(s.Text()) {
		t.Fatalf("Enter or m closed the dialog\n%s", s.Text())
	}
	saysYes(t, s, "")
	oneYes(t, w, s, "y")
}

// TestMergeYAClickSends: a click on the button is the same one yes.
func TestMergeYAClickSends(t *testing.T) {
	w, s, _ := mergeYScreen(t, "mergeY")
	opensMerge(t, s, "m")
	s.ClickText("Merge ]")
	oneYes(t, w, s, "a click on [ Merge ]")
}

// TestMergeYNoSendsNothing: each way to say no closes the dialog.
func TestMergeYNoSendsNothing(t *testing.T) {
	w, s, _ := mergeYScreen(t, "mergeY")
	for _, c := range []struct {
		how string
		act func()
	}{
		{"n", func() { s.Press("n") }},
		{"esc", func() { s.Press(KeyEsc) }},
		{"a click on [ Cancel ]", func() { s.ClickText("Cancel ]") }},
		{"a click outside", func() { s.Click(0, refRows/2) }},
	} {
		ClickCard(t, s, "PR 101")
		opensMerge(t, s, c.how)
		c.act()
		s.Until(5*time.Second, c.how+" closes the dialog", func() bool { return !mergeQuestion.MatchString(s.Text()) })
		noYes(t, w, s, c.how)
	}
}

// TestMergeYAPasteNeverAnswers: a paste the terminal marks as one. (A paste it
// does not mark is told from keys by their timing, best effort: busmon's own
// tests hold that, with a clock they move by hand.)
func TestMergeYAPasteNeverAnswers(t *testing.T) {
	w, s, _ := mergeYScreen(t, "mergeY")
	for _, text := range []string{"y", "yes" + KeyEnter} {
		opensMerge(t, s, "m")
		s.Type("\x1b[200~" + text + "\x1b[201~")
		noYes(t, w, s, "a paste")
		if mergeQuestion.MatchString(s.Text()) {
			s.Press(KeyEsc)
		}
		s.Until(3*time.Second, "the dialog closes", func() bool { return !mergeQuestion.MatchString(s.Text()) })
	}
}

// TestMergeYOnlyWhatIsDrawn: on a terminal made too small to draw the question,
// y answers nothing.
func TestMergeYOnlyWhatIsDrawn(t *testing.T) {
	w, s, _ := mergeYScreen(t, "mergeY")
	opensMerge(t, s, "m")
	resize(t, s, refCols, 3)
	if text := s.Text(); mergeQuestion.MatchString(text) && strings.Contains(text, "[ Merge ]") {
		t.Fatalf("setup: three rows still draw the whole dialog\n%s", text)
	}
	time.Sleep(200 * time.Millisecond)
	s.Press("y")
	noYes(t, w, s, "y on a dialog that is not drawn")
	resize(t, s, refCols, refRows)
	noYes(t, w, s, "the terminal large again")
}

// TestMergeYTheHeadMoved: the yes is for the head the dialog names. Pushed to
// since, y sends nothing, for either head.
func TestMergeYTheHeadMoved(t *testing.T) {
	w, s, it := mergeYScreen(t, "mergeY")
	opensMerge(t, s, "m")
	it.Head = strings.Repeat("d", 40)
	w.MergeQueue(it, mergeItem(102, "Another one", "someone/other", true))
	s.Until(12*time.Second, "the queue is read again", func() bool { return forYouN(s) == 2 })
	time.Sleep(200 * time.Millisecond)
	s.Press("y")
	noYes(t, w, s, "y after a push")
}

// TestMergeYAGuardrailKeepsItsWord, before mergeY and after: neither y nor yes
// is enough on a guardrail PR.
func TestMergeYAGuardrailKeepsItsWord(t *testing.T) {
	w, s, _ := mergeYScreen(t, "drF2", "tests/acceptance/x_test.go")
	for _, word := range []string{"y", "yes"} {
		s.Press("m")
		s.WaitText(5*time.Second, "Type guardrail")
		if strings.Contains(s.Text(), "[ Merge ]") {
			t.Errorf("a guardrail PR has a button to merge\n%s", s.Text())
		}
		time.Sleep(200 * time.Millisecond)
		s.Type(word)
		s.Type(KeyEnter)
		noYes(t, w, s, word+" on a guardrail PR")
		s.Press(KeyEsc)
		s.Until(3*time.Second, "esc closes the dialog", func() bool { return !mergeQuestion.MatchString(s.Text()) })
	}
}
