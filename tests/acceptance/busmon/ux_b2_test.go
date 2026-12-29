package busmon

import (
	"strings"
	"testing"
	"time"

	"github.com/netbja/agent-bus-monitor/bus"
)

// uxB2 (the redesign's build plan §4.2): titles on the cards, the selected
// card's line, and a card opened in a window over the columns.

// askWindow is a busmon on a Board with one question on the card q-card,
// selected, and the ask's id.
func askWindow(t *testing.T, def func(*bus.AskDef)) (*World, *Screen, boardArea, string) {
	t.Helper()
	w := NewWorld(t, forPR(t, "uxB2"))
	w.Set("waiting.popup_after", `"0"`)
	w.Card("q-card", "coder", "working", time.Hour)
	w.Card("z-work", "coder2", "working", 2*time.Hour)
	d := askDef("coder", "q-card", "Which way now?")
	d.Task = "q-card"
	d.Questions[0].Options[0].Label, d.Questions[0].Options[1].Label = "option-left", "option-right"
	if def != nil {
		def(&d)
	}
	id := w.Ask(d)
	s := w.Launch(refCols, refRows)
	s.Until(10*time.Second, "the question waits", func() bool { l, _ := readYou(s); return l.N == 1 })
	ClickCard(t, s, "q-card")
	return w, s, areaOf(t, s), id
}

// opensAsk opens the selected card's window with Enter and waits for its
// question and options.
func opensAsk(t *testing.T, s *Screen, area boardArea) {
	t.Helper()
	s.Press(KeyEnter)
	s.Until(5*time.Second, "Enter opens the card's window at its question", func() bool {
		text := area.windowText(s)
		return strings.Contains(text, "Which way now?") && strings.Contains(text, "option-left") && strings.Contains(text, "option-right")
	})
}

// oneAnswer waits for one typed answer to id that chooses label, and wants it
// to stay the only one.
func oneAnswer(t *testing.T, w *World, s *Screen, mark, id, label string) {
	t.Helper()
	s.Until(5*time.Second, "the answer is recorded", func() bool { return len(w.AskAnswers(id)) > 0 })
	time.Sleep(time.Second)
	if a := w.AskAnswers(id); len(a) != 1 {
		t.Fatalf("%d answers, want one: %v", len(a), a)
	}
	for _, v := range w.AskAnswers(id) {
		if !strings.Contains(v, label) {
			t.Errorf("the answer is %s, want %s", v, label)
		}
	}
	typed := 0
	for _, m := range w.SentBy(mark) {
		if m.Values["type"] == "reply" && m.Values["ref"] == id && m.Values["typed"] == "yes" {
			typed++
		}
	}
	if typed != 1 {
		t.Errorf("%d typed replies to the ask on the cmd stream, want one", typed)
	}
}

// TestUxB2EnterOpensAndNeverAnswers: Enter pressed twelve times on a question's
// card opens its window and sends nothing, for no option is chosen; then a
// digit, an arrow or a click chooses, and one Enter sends one typed answer. The
// digits do not change the tab.
func TestUxB2EnterOpensAndNeverAnswers(t *testing.T) {
	for _, c := range []struct {
		how    string
		choose func(s *Screen)
		label  string // "": either of the two
	}{
		{"digit", func(s *Screen) { s.Press("2") }, "option-right"},
		{"arrow", func(s *Screen) { s.Press(KeyDown) }, "option-"},
		{"click", func(s *Screen) { s.ClickText("option-right") }, "option-right"},
	} {
		t.Run(c.how, func(t *testing.T) {
			w, s, area, id := askWindow(t, nil)
			mark := w.LastCmdID()
			opensAsk(t, s, area)
			for range 11 {
				s.Press(KeyEnter)
			}
			nothingSent(t, w, s, mark, "twelve Enter", id)
			if !strings.Contains(area.windowText(s), "option-left") {
				t.Fatalf("Enter with no option chosen closed the window:\n%s", s.Text())
			}
			c.choose(s)
			nothingSent(t, w, s, mark, "choosing an option", id)
			if !strings.Contains(area.windowText(s), "option-right") {
				t.Fatalf("the %s left the window, or the tab:\n%s", c.how, s.Text())
			}
			s.Press(KeyEnter)
			oneAnswer(t, w, s, mark, id, c.label)
		})
	}
}

// TestUxB2OnlyWhatIsDrawnIsAnswered: with an option chosen, Enter sends nothing
// on a terminal too small to draw the question and its options, and none is sent
// once it is large again. Esc and Enter in one write, which the terminal joins
// into Alt+Enter, send nothing either.
func TestUxB2OnlyWhatIsDrawnIsAnswered(t *testing.T) {
	w, s, area, id := askWindow(t, nil)
	mark := w.LastCmdID()
	opensAsk(t, s, area)
	s.Press("2")
	s.Type("\x1b" + KeyEnter)
	nothingSent(t, w, s, mark, "Esc and Enter in one write", id)
	area.closeWindow(t, s)
	clipped := 0
	for _, rows := range []int{3, 10, 14, 18, 22} {
		opensAsk(t, s, area)
		s.Press("2")
		resize(t, s, refCols, rows)
		text := s.Text()
		if !strings.Contains(text, "Which way now?") || !strings.Contains(text, "option-left") || !strings.Contains(text, "option-right") {
			clipped++
			s.Press(KeyEnter)
			nothingSent(t, w, s, mark, "Enter on a clipped window", id)
		}
		resize(t, s, refCols, refRows)
		nothingSent(t, w, s, mark, "the terminal large again", id)
		area.closeWindow(t, s)
	}
	if clipped == 0 {
		t.Fatal("setup: no size clipped the window")
	}
}

// TestUxB2EscKeepsTheDraft: Esc, or a click outside, closes the window with an
// answer half typed; the card opened again still has it, and nothing was sent.
func TestUxB2EscKeepsTheDraft(t *testing.T) {
	for _, how := range []string{"esc", "a click outside"} {
		t.Run(how, func(t *testing.T) {
			w, s, area, id := askWindow(t, nil)
			mark := w.LastCmdID()
			const draft = "neither-of-them"
			words := func() { // to the free text: the choice after the options, as on today's page
				s.Press("3")
				if !strings.Contains(area.windowText(s), draft) {
					s.Press(KeyEnter)
				}
			}
			opensAsk(t, s, area)
			words()
			s.Type(draft)
			s.Until(3*time.Second, "the words are in the window", func() bool { return strings.Contains(area.windowText(s), draft) })
			if how == "esc" {
				area.closeWindow(t, s)
			} else {
				s.Click(area.end-2, 0)
				s.Until(3*time.Second, "a click outside closes the window", func() bool { return area.windowText(s) == "" })
			}
			nothingSent(t, w, s, mark, how, id)
			opensAsk(t, s, area)
			if !strings.Contains(area.windowText(s), draft) {
				words()
			}
			s.Until(3*time.Second, "the draft is still there", func() bool { return strings.Contains(area.windowText(s), draft) })
			nothingSent(t, w, s, mark, "opened again", id)
		})
	}
}

// TestUxB2ATypedProofStaysTyped: a retro question opened from its card is not
// answered by a digit and Enter: it keeps its typed answer.
func TestUxB2ATypedProofStaysTyped(t *testing.T) {
	w, s, area, id := askWindow(t, func(d *bus.AskDef) { d.From = bus.RetroSender })
	mark := w.LastCmdID()
	opensAsk(t, s, area)
	s.Press(KeyEnter, "1", KeyEnter, KeyEnter, KeyEnter)
	nothingSent(t, w, s, mark, "a digit and Enter on a typed-proof question", id)
}

// TestUxB2AMergeWindowAsksWithM: Enter twelve times on a merge's card opens its
// window, which says what it merges, and sends no yes; m there opens the merge
// dialog, whose y is the one yes.
func TestUxB2AMergeWindowAsksWithM(t *testing.T) {
	w, s, _ := mergeYScreen(t, "uxB2")
	area := areaOf(t, s)
	s.Press(KeyEnter)
	s.Until(5*time.Second, "Enter opens the merge's window", func() bool {
		text := area.windowText(s)
		return strings.Contains(text, "101") && strings.Contains(text, "A first one")
	})
	for range 11 {
		s.Press(KeyEnter)
	}
	noYes(t, w, s, "twelve Enter")
	if mergeQuestion.MatchString(s.Text()) {
		t.Fatalf("Enter opened the merge dialog:\n%s", s.Text())
	}
	if area.windowText(s) == "" {
		s.Press(KeyEnter)
	}
	opensMerge(t, s, "m in the window")
	saysYes(t, s, "")
	s.Until(5*time.Second, "one yes goes", func() bool { e, _ := w.Yeses(101); return e > 0 })
	if e, p := oneThatStays(func() (int, int) { return w.Yeses(101) }); e != 1 || p != 1 {
		t.Errorf("%d entries to master and %d proofs, want one yes", e, p)
	}
}

// TestUxB2TheWindowNamesTheCard: a card with no question opens too: its title,
// id, owner and state, and the acts the footer offers for it, each with its key.
func TestUxB2TheWindowNamesTheCard(t *testing.T) {
	w := NewWorld(t, forPR(t, "uxB2"))
	w.Set("waiting.popup_after", `"0"`)
	const title = "Sandbox network for the reviewers"
	w.Request("held-task", "coder", title)
	if err := w.Bus.BlockRequest(bgCtx(), "held-task", "coder", "waits on the base"); err != nil {
		t.Fatal(err)
	}
	w.Card("z-work", "coder2", "working", time.Hour)
	s := w.Launch(refCols, refRows)
	s.WaitAny(10*time.Second, "z-work")
	s.Until(10*time.Second, "the card has its title", func() bool { _, _, col, _ := CardPos(s, Columns(t, s), "Sandbox"); return col == "Blocked" })
	ClickCard(t, s, "Sandbox")
	area, foot := areaOf(t, s), " "+footer(s)+" "
	todo, _, ok := inspectorBlock(s, "What to do")
	if !ok || len(keysOf(todo)) == 0 {
		t.Fatalf("setup: the inspector offers nothing for the card:\n%s", s.Text())
	}
	mark := w.LastCmdID()
	s.Press(KeyEnter)
	s.Until(5*time.Second, "Enter opens the window", func() bool { return strings.Contains(area.windowText(s), title) })
	text := area.windowText(s)
	for _, want := range []string{"held-task", "coder", "blocked", "waits on the base"} {
		if !strings.Contains(text, want) {
			t.Errorf("the window lacks %q:\n%s", want, text)
		}
	}
	for _, k := range keysOf(todo) {
		if !strings.Contains(foot, " "+k+" ") {
			continue // PR 4's test holds the two lists together
		}
		if !strings.Contains(" "+strings.Map(func(r rune) rune {
			if strings.ContainsRune("[]│\n", r) {
				return ' '
			}
			return r
		}, text)+" ", " "+k+" ") {
			t.Errorf("the window offers no %q, the footer does: %q\n%s", k, foot, text)
		}
	}
	nothingSent(t, w, s, mark, "opening the window")
}

// TestUxB2TInTheWindowGoesOn: T in a question's window goes to the next thing
// that waits, and answers nothing.
func TestUxB2TInTheWindowGoesOn(t *testing.T) {
	w, s, area, id := askWindow(t, nil)
	d := askDef("coder3", "n-card", "And this one?")
	d.Task = "n-card"
	w.Card("n-card", "coder3", "working", time.Hour)
	next := w.Ask(d)
	s.Until(10*time.Second, "two things wait", func() bool { l, _ := readYou(s); return l.N == 2 })
	ClickCard(t, s, "q-card")
	mark := w.LastCmdID()
	opensAsk(t, s, area)
	s.Press("T")
	s.Until(5*time.Second, "T goes to n-card", func() bool {
		text := area.windowText(s)
		x, y, _, ok := CardPos(s, area.cols, "n-card")
		return !strings.Contains(text, "Which way now?") && (strings.Contains(text, "And this one?") || ok && framedAt(s, x, y))
	})
	nothingSent(t, w, s, mark, "T in the window", id, next)
}

// TestUxB2TheSelectedCardInFull: where no inspector is drawn, the selected
// card's whole title, its owner and its id are on one line under the columns.
// With the inspector, which has all of it, that line is not drawn.
func TestUxB2TheSelectedCardInFull(t *testing.T) {
	w := NewWorld(t, forPR(t, "uxB2"))
	w.Set("waiting.popup_after", `"0"`)
	const title = "A title too long for the width of a card"
	w.Request("t-long", "coder", title)
	if err := w.Bus.AcceptRequest(bgCtx(), "t-long", "coder"); err != nil {
		t.Fatal(err)
	}
	s := w.Launch(78, 34) // under 80 columns there is no inspector
	full := func() string {
		for y := 0; y < s.rows; y++ {
			if l := s.Line(y); strings.Contains(l, "▶ "+title) {
				return l
			}
		}
		return ""
	}
	s.Until(10*time.Second, "the selected card's title in full, under the columns", func() bool { return full() != "" })
	if l := full(); !strings.Contains(l, "coder") || !strings.Contains(l, "t-long") {
		t.Errorf("the selected card's line lacks its owner or its id: %q", l)
	}
	resize(t, s, refCols, refRows)
	s.Until(5*time.Second, "the inspector is drawn, with the id", func() bool { return strings.Contains(strings.Join(inspectorText(s), "\n"), "t-long") })
	if l := full(); l != "" {
		t.Errorf("the inspector is drawn and the line too: %q", l)
	}
}
