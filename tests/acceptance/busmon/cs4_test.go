package busmon

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/netbja/agent-bus-monitor/bus"
)

// cs4 (2026-12-31-busmon-chat-simple-design.md §4.3): the card is the confirmation
// of an ordinary merge: ↓, then one Enter.

const merge101 = "Merge PR #101 into dev?"

// chatMerge is master's chat with the keyboard and PR 101's card on it.
func chatMerge(t *testing.T, cols int, more ...bus.MergeItem) (*approvedWorld, *Screen, bus.MergeItem) {
	t.Helper()
	w := newApprovedWorld(t, forPR(t, "cs4"))
	it := mergeItem(101, "A first one", "someone/first", true)
	w.MergeQueue(append([]bus.MergeItem{it}, more...)...)
	s := w.Launch(cols, refRows)
	s.Settle(300*time.Millisecond, 5*time.Second)
	chatKeys(t, s)
	awaitChatRow(t, s, merge101)
	return w, s, it
}

// yesHead is the head the yes to master names, "" when there is none.
func yesHead(w *approvedWorld) string {
	for _, m := range w.SentBy("0") {
		if ref, _ := m.Values["ref"].(string); strings.HasPrefix(ref, "merge:") {
			q, _ := m.Values["qid"].(string)
			return q
		}
	}
	return ""
}

// oneYesTo is one yes to PR 101 at it's head, that stays the only one.
func oneYesTo(t *testing.T, w *approvedWorld, s *Screen, it bus.MergeItem, where string) {
	t.Helper()
	s.Until(5*time.Second, where+" sends a yes", func() bool { e, _ := w.Yeses(101); return e > 0 })
	if e, p := oneThatStays(func() (int, int) { return w.Yeses(101) }); e != 1 || p != 1 {
		t.Errorf("%s: %d entries to master and %d proofs, want one yes that stays the only one", where, e, p)
	}
	if got := yesHead(w); got != it.Head {
		t.Errorf("%s: the yes names %q, want the head drawn %q", where, got, it.Head)
	}
}

// TestCs4OneEnterMerges: the card has the PR, its title, who approved, its short
// head, and Merge, Details, Later; ↓ then Enter is one yes at the head drawn, with
// no other question. ↓ alone, twelve times, is none.
func TestCs4OneEnterMerges(t *testing.T) {
	for _, cols := range []int{refCols, besideCols, besideCols - 1, 80} {
		t.Run(fmt.Sprint(cols), func(t *testing.T) {
			w, s, it := chatMerge(t, cols)
			text := chatAll(s)
			for _, want := range []string{"A first one", "foureyes", "reviewer-codex", it.Head[:7], "Merge ", "Details", "Later"} {
				if !strings.Contains(text, want) {
					t.Errorf("the card has no %q\n%s", want, text)
				}
			}
			time.Sleep(armed)
			for range 12 {
				s.Press(KeyDown)
			}
			noYes(t, w, s, "↓ twelve times")
			s.Press(KeyEnter)
			oneYesTo(t, w, s, it, "↓, Enter")
			if mergeQuestion.MatchString(s.Text()) {
				t.Errorf("the merge is asked a second time\n%s", s.Text())
			}
		})
	}
}

// TestCs4OneClickMerges: a click on Merge is one yes at the head drawn; within
// 500 ms of a new head it is none.
func TestCs4OneClickMerges(t *testing.T) {
	for _, cols := range []int{refCols, overCols} {
		t.Run(fmt.Sprint(cols), func(t *testing.T) {
			w, s, it := chatMerge(t, cols)
			time.Sleep(armed)
			it.Head = strings.Repeat("7", 40)
			w.MergeQueue(it)
			s.Until(12*time.Second, "the card has the new head", func() bool { _, ok := chatRowWith(s, it.Head[:7]); return ok })
			clickButton(t, s, "Merge")
			noYes(t, w, s, "a click within 500 ms of a new head")
			awaitChatRow(t, s, merge101)
			clickButton(t, s, "Merge")
			oneYesTo(t, w, s, it, "a click")
		})
	}
}

// TestCs4TheHeadDrawn: a push between ↓ and Enter is no yes, to neither head; the
// new head's card needs its own ↓.
func TestCs4TheHeadDrawn(t *testing.T) {
	w, s, it := chatMerge(t, refCols)
	toCard(t, s, merge101)
	it.Head = strings.Repeat("7", 40)
	w.MergeQueue(it)
	s.Until(12*time.Second, "the card has the new head", func() bool { _, ok := chatRowWith(s, it.Head[:7]); return ok })
	time.Sleep(armed)
	s.Press(KeyEnter)
	noYes(t, w, s, "Enter after a push")
	typesIn(t, s, "a push")
	toCard(t, s, merge101)
	s.Press(KeyEnter)
	oneYesTo(t, w, s, it, "↓, Enter on the new head")
}

// TestCs4AGuardrailKeepsItsWord: a guardrail change's card says so and opens the
// dialog that asks the word; Enter alone is no yes. A PR that becomes one at the
// same head while its card has the keyboard sends nothing, then asks the word.
func TestCs4AGuardrailKeepsItsWord(t *testing.T) {
	w, s, it := chatMerge(t, refCols)
	toCard(t, s, merge101)
	it.Guardrail = []string{"roles.toml"}
	w.MergeQueue(it)
	if inForce(t, "mb3") {
		awaitChatRow(t, s, "It changes one of the project's own checks")
	} else {
		awaitChatRow(t, s, "changes a guardrail")
	}
	time.Sleep(armed)
	s.Press(KeyEnter)
	noYes(t, w, s, "Enter after it became a guardrail change")
	typesIn(t, s, "the PR became a guardrail change")
	toCard(t, s, merge101)
	if _, _, ok := buttonAt(s, "Merge…"); !ok {
		t.Errorf("a guardrail change has no button Merge…\n%s", chatAll(s))
	}
	s.Press(KeyEnter)
	s.WaitText(5*time.Second, asksWord(t))
	s.Press(KeyEnter)
	noYes(t, w, s, "the dialog without its word")
	s.Type("guardrail")
	time.Sleep(200 * time.Millisecond)
	s.Press(KeyEnter)
	oneYesTo(t, w, s, it, "the word guardrail")
}

// TestCs4TheNextPR gets no yes: not from Later then Enter, nor from an Enter held
// down on the first.
func TestCs4TheNextPR(t *testing.T) {
	second := mergeItem(102, "Another one", "someone/other", true)
	second.ApprovedAt = time.Now().Add(-time.Minute).UnixMilli() // the oldest is first
	t.Run("Later, Enter", func(t *testing.T) {
		w, s, _ := chatMerge(t, refCols, second)
		toCard(t, s, merge101)
		s.Press(KeyRight, KeyRight, KeyEnter)
		awaitChatRow(t, s, "Merge PR #102 into dev?")
		s.Press(KeyEnter)
		time.Sleep(armed)
		s.Press(KeyEnter)
		noYes(t, w, s, "Later, Enter, Enter")
	})
	t.Run("a held Enter", func(t *testing.T) {
		w, s, it := chatMerge(t, refCols, second)
		toCard(t, s, merge101)
		for i := range 75 { // the press, a keyboard's delay, its repeats
			if _, err := s.pty.Write([]byte(KeyEnter)); err != nil {
				t.Fatal(err)
			}
			if i == 0 {
				time.Sleep(450 * time.Millisecond)
			}
			time.Sleep(33 * time.Millisecond)
		}
		oneYesTo(t, w, s, it, "a held Enter")
		if e, p := w.Yeses(102); e != 0 || p != 0 {
			t.Errorf("a held Enter reached PR 102: %d entries, %d proofs", e, p)
		}
	})
	t.Run("a question, Later, then the merge", func(t *testing.T) {
		w := newApprovedWorld(t, forPR(t, "cs4"))
		id := w.Ask(askOf("master", "k-one", "Which one is first?", "opt-a", "opt-b"))
		w.MergeQueue(mergeItem(101, "A first one", "someone/first", true))
		s := w.Launch(refCols, refRows)
		s.Settle(300*time.Millisecond, 5*time.Second)
		chatKeys(t, s)
		awaitChatRow(t, s, "1 of 2")
		for range 2 { // whichever is first
			if _, _, ok := buttonAt(s, "opt-a"); ok {
				break
			}
			time.Sleep(armed)
			clickButton(t, s, "Later")
			s.Settle(300*time.Millisecond, 3*time.Second)
		}
		toCard(t, s, "Which one is first?")
		s.Press(KeyDown, KeyDown, KeyDown, KeyEnter)
		awaitChatRow(t, s, merge101)
		time.Sleep(armed) // and nothing pressed before Enter, which would move the keyboard
		s.Press(KeyEnter)
		noYes(t, w, s, "Later on a question, Enter on the merge that came")
		typesIn(t, s, "after Later")
		if a := w.AskAnswers(id); len(a) != 0 {
			t.Errorf("Later answered the question: %v", a)
		}
	})
}

// TestCs4NeverByAccident: Enter joined to an Esc, in a marked paste, on a card the
// terminal does not draw whole, or on one just come, is no yes; nor are y and n,
// letters there.
func TestCs4NeverByAccident(t *testing.T) {
	w, s, it := chatMerge(t, overCols)
	for name, typed := range map[string]string{
		"esc and Enter in one write": KeyEsc + KeyEnter,
		"a marked paste":             "\x1b[200~" + KeyEnter + "\x1b[201~",
		"y":                          "y",
	} {
		time.Sleep(armed)
		if chatEdge(s) == 0 {
			opensChat(t, s)
		}
		s.Press("\x0c") // Ctrl+L: an empty input
		toCard(t, s, merge101)
		s.Type(typed)
		noYes(t, w, s, name)
	}
	s.Press("\x0c")
	if chatEdge(s) == 0 {
		opensChat(t, s)
	}
	toCard(t, s, merge101)
	resize(t, s, overCols, 3)
	s.Press(KeyEnter)
	noYes(t, w, s, "Enter on 3 rows")
	resize(t, s, overCols, refRows)
	noYes(t, w, s, "the terminal large again")

	it.Head = strings.Repeat("7", 40)
	w.MergeQueue(it)
	s.Until(12*time.Second, "the card has the new head", func() bool { _, ok := chatRowWith(s, it.Head[:7]); return ok })
	for _, k := range []string{KeyDown, KeyEnter} {
		if _, err := s.pty.Write([]byte(k)); err != nil {
			t.Fatal(err)
		}
		time.Sleep(100 * time.Millisecond)
	}
	noYes(t, w, s, "↓ and Enter within 500 ms of a new head")
}

// TestCs4APRThatLeft: a PR that leaves the queue, or that can no longer be merged,
// while its card has the keyboard gets no yes.
func TestCs4APRThatLeft(t *testing.T) {
	for _, how := range []string{"left", "not mergeable"} {
		t.Run(how, func(t *testing.T) {
			w, s, it := chatMerge(t, refCols)
			toCard(t, s, merge101)
			if how == "left" {
				w.MergeQueue()
			} else {
				it.Ready, it.Mergeable, it.CI, it.Reasons = false, false, "red", []string{"CI red"}
				w.MergeQueue(it)
			}
			s.Until(12*time.Second, "its card is gone", func() bool { _, ok := chatRowWith(s, merge101); return !ok })
			s.Press(KeyEnter)
			noYes(t, w, s, how)
		})
	}
}
