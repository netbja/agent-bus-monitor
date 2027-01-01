package busmon

import (
	"fmt"
	"strings"
	"testing"
	"time"
)

// mb3 (§6): the chat's card says of a merge what its window does, and a question's
// card has the start of its context.

// mbChat is master's chat with the keyboard and PR 101's card in it.
func mbChat(t *testing.T, cols, rows int, prs ...fact) (*approvedWorld, *Screen) {
	t.Helper()
	w := newApprovedWorld(t, forPR(t, "mb3"))
	w.Facts("dev", 0, prs...)
	s := w.Launch(cols, rows)
	s.Settle(300*time.Millisecond, 5*time.Second)
	chatKeys(t, s)
	awaitChatRow(t, s, merge101)
	return w, s
}

// chatWords is the chat as one line of words, its card's bar left out.
func chatWords(s *Screen) string {
	return strings.Join(strings.Fields(strings.NewReplacer("▌", " ", "▎", " ", "│", " ").Replace(chatAll(s))), " ")
}

// The same facts in the same words, each warning whole.
func TestMb3TheSameFacts(t *testing.T) {
	p := pr(101)
	p.size = map[string]int{"files": 60, "added": 378, "deleted": 260, "test_data": 456}
	p.SameModel, p.Ready, p.CI, p.Reasons = true, false, "unread", []string{"CI not read: checks pending"}
	w, s := mbChat(t, refCols, refRows, p)
	_ = w
	text := chatWords(s)
	for _, want := range []string{"A first one", "approved by foureyes and reviewer-codex, 1h ago · commit 111111111111", "60 files +378 −260 and 456 test data files",
		"! CI not read: checks pending", "! same-model review"} {
		if strings.Count(text, want) != 1 {
			t.Errorf("the card has %q %d times\n%s", want, strings.Count(text, want), chatAll(s))
		}
	}
	if strings.Contains(text, "at 1111111") {
		t.Errorf("the card still says the head as it did\n%s", chatAll(s))
	}
}

// Nothing to say yes to: Later is selected first, and Enter sends nothing.
func TestMb3AddsNothing(t *testing.T) {
	p := pr(101)
	p.adds = true
	w, s := mbChat(t, refCols, refRows, p)
	awaitChatRow(t, s, "It adds nothing: dev has all of it already.")
	toCard(t, s, merge101)
	s.Press(KeyEnter)
	noYes(t, w, s, "↓, Enter on a merge that adds nothing")
}

// A card with no room for a warning takes no yes: its first button opens the
// window, which has them all.
func TestMb3EveryWarningOrTheWindow(t *testing.T) {
	p := pr(101)
	p.SameModel, p.Ready, p.CI, p.Reasons = true, false, "unread", []string{"CI not read: checks pending"}
	p.size = map[string]int{"files": 2, "added": 3, "deleted": 4}
	w, s := mbChat(t, overCols, refRows, p)
	var whole, short int
	for rows := 30; rows >= 12; rows-- {
		resize(t, s, overCols, rows)
		if _, ok := chatRowWith(s, merge101); !ok {
			continue // no card: nothing to press
		}
		text := chatWords(s)
		all := strings.Contains(text, "CI not read: checks pending") && strings.Contains(text, "same-model review")
		_, _, opens := buttonAt(s, "Merge…")
		_, _, merges := buttonAt(s, "Merge ]")
		if all == opens || all != merges {
			t.Errorf("%d rows: every warning is drawn: %v, its button merges: %v, opens the window: %v\n%s", rows, all, merges, opens, chatAll(s))
		}
		if all {
			whole++
			continue
		}
		if short++; short > 1 {
			continue
		}
		time.Sleep(armed)
		clickButton(t, s, "Merge…")
		s.Until(5*time.Second, fmt.Sprintf("%d rows: the window opens", rows), func() bool { return strings.Contains(s.Text(), "╭─ Merge PR #101") })
		noYes(t, w, s, "a card with no room for a warning")
		s.Press(KeyEsc)
		boxGone(t, s, "esc")
		s.Settle(300*time.Millisecond, 3*time.Second)
	}
	if whole == 0 || short == 0 {
		t.Errorf("setup: %d heights drew every warning, %d did not", whole, short)
	}
}

// A warning that comes makes it another card, which waits its own 500 ms.
func TestMb3AWarningThatComes(t *testing.T) {
	p := pr(101)
	w, s := mbChat(t, refCols, refRows, p)
	toCard(t, s, merge101)
	p.SameModel = true
	w.Facts("dev", 0, p)
	awaitChatRow(t, s, "same-model review")
	if _, err := s.pty.Write([]byte(KeyEnter)); err != nil {
		t.Fatal(err)
	}
	noYes(t, w, s, "Enter as a warning comes")
	typesIn(t, s, "a warning came")
	toCard(t, s, merge101)
	s.Press(KeyEnter)
	oneYesTo(t, w, s, p.MergeItem, "↓, Enter with the warning there")
}

// A question's card has the first two lines of its context and a button Details,
// which opens its page, where the context is whole; with no context, neither.
func TestMb3TheContextOfAQuestion(t *testing.T) {
	isRequired := forPR(t, "mb3")
	long := "It starts here. " + strings.Repeat("some more words of it ", 30) + "ENDSHERE"
	for _, c := range []struct {
		name, context string
		cols          int
		options       []string
	}{
		{"long, beside", long, refCols, []string{"opt-a", "opt-b"}},
		{"long, over the page", long, overCols, []string{"opt-a", "opt-b"}},
		{"short", "It starts here. ENDSHERE", refCols, []string{"opt-a", "opt-b"}},
		{"none", "", refCols, []string{"opt-a", "opt-b"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			w := chatWorld(t, isRequired)
			def := askOf("master", "k-one", "Which one is first?", c.options...)
			def.Questions[0].Context = c.context
			id := w.Ask(def)
			s := w.Launch(c.cols, refRows)
			s.Settle(300*time.Millisecond, 5*time.Second)
			chatKeys(t, s)
			q := awaitChatRow(t, s, "Which one is first?")
			_, _, details := buttonAt(s, "Details")
			if details != (c.context != "") {
				t.Fatalf("its card has Details: %v\n%s", details, chatAll(s))
			}
			if c.context == "" {
				return
			}
			first, ok := chatRowWith(s, "It starts here.")
			if !ok || first.Y != q.Y+1 {
				t.Errorf("its context does not start right under the question\n%s", chatAll(s))
			}
			if n := strings.Count(chatWords(s), "ENDSHERE"); (n == 1) != (c.name == "short") {
				t.Errorf("the end of its context is on the card %d times\n%s", n, chatAll(s))
			}
			if c.name != "short" {
				third := ""
				for _, r := range chatRows(s) {
					if r.Y == first.Y+1 && !strings.HasSuffix(strings.TrimRight(r.Text, " │"), "…") {
						t.Errorf("its second line is not cut with …: %q", r.Text)
					}
					if r.Y == first.Y+2 {
						third = r.Text
					}
				}
				if strings.Contains(third, "some more words") {
					t.Errorf("its card has a third line of context: %q", third)
				}
			}
			_, dy, _ := buttonAt(s, "Details")
			if _, ly, ok := buttonAt(s, "Later"); !ok || ly != dy {
				t.Errorf("Details is on row %d, Later on row %d", dy, ly)
			}
			time.Sleep(armed)
			clickButton(t, s, "Details")
			s.Until(5*time.Second, "its page has the whole context", func() bool { return strings.Contains(strings.Join(strings.Fields(s.Text()), " "), "ENDSHERE") })
			if a := w.AskAnswers(id); len(a) != 0 {
				t.Errorf("Details answered the question: %v", a)
			}
		})
	}
}

// A digit still chooses the option it names.
func TestMb3ADigitStillChooses(t *testing.T) {
	w := chatWorld(t, forPR(t, "mb3"))
	def := askOf("master", "k-one", "Which one is first?", "opt-a", "opt-b")
	def.Questions[0].Context = "Some context."
	id := w.Ask(def)
	s := w.Launch(refCols, refRows)
	s.Settle(300*time.Millisecond, 5*time.Second)
	chatKeys(t, s)
	toCard(t, s, "Which one is first?")
	s.Press("2", KeyEnter)
	if a := answered(t, w, s, id, "2, Enter"); !strings.Contains(a, `"choice":"opt-b"`) {
		t.Errorf("2, Enter answered %q", a)
	}
}
