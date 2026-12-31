package busmon

import (
	"fmt"
	"os"
	"strings"
	"testing"
	"time"
)

// uxB3 (the redesign's build plan §4.3): from 151 columns the chat is beside
// the page, under it over the page, as before.

// besideWorld is a Board with a card in each column and a card selected.
func besideWorld(t *testing.T) *World {
	t.Helper()
	w := NewWorld(t, forPR(t, "uxB3"))
	w.Set("waiting.popup_after", `"0"`)
	w.Card("s-work", "coder", "working", time.Hour)
	w.Card("s-blocked", "coder2", "blocked", time.Hour)
	w.InReview("s-review", "coder3")
	w.InReview("s-merge", "coder4")
	w.MergeQueue(mergeItem(101, "s-merge", "coder4/s-merge", false, "s-merge"))
	return w
}

// opensChat presses c and waits for the chat.
func opensChat(t *testing.T, s *Screen) {
	t.Helper()
	s.Press("c")
	s.Until(5*time.Second, "c opens the chat", func() bool { return chatLeft(s) > 0 })
	s.Settle(300*time.Millisecond, 3*time.Second)
}

// TestUxB3BesideFrom151: with the chat open beside it the page keeps its four
// columns, on 151 cells and on more, and the chat has its width: chat.width
// percent (40 by default), 40 cells at least, 111 left to the page. The pane is
// one: no inspector is drawn with the chat. On 150 it opens over the page.
func TestUxB3BesideFrom151(t *testing.T) {
	for _, c := range []struct{ cols, set, want int }{
		{151, 0, 40}, {190, 0, 76}, {refCols, 0, 94}, {refCols, 80, refCols - 111}, {160, 80, 160 - 111},
	} {
		t.Run(fmt.Sprintf("%d columns, chat.width %d", c.cols, c.set), func(t *testing.T) {
			w := besideWorld(t)
			if c.set > 0 {
				w.Set("chat.width", fmt.Sprint(c.set))
			}
			s := w.Launch(c.cols, 45)
			s.WaitAny(10*time.Second, "s-work")
			opensChat(t, s)
			if got := s.cols - chatLeft(s); got != c.want {
				t.Errorf("the chat is %d cells wide, want %d", got, c.want)
			}
			cols := Columns(t, s)
			for name, card := range map[string]string{"In progress": "s-work", "Review": "s-review", "Merge": "s-merge", "Blocked": "s-blocked"} {
				in, ok := cols[name]
				if !ok || in.RightEnd > chatLeft(s) || in.Width() < 25 {
					t.Errorf("%s is drawn %v at %+v, want it whole, left of the chat (%d)", name, ok, in, chatLeft(s))
					continue
				}
				if _, _, col, _ := CardPos(s, cols, card); col != name {
					t.Errorf("%s is in %q, want %s", card, col, name)
				}
			}
			if strings.Contains(s.Text(), "Task inspector") {
				t.Errorf("the inspector is drawn beside the chat: one pane at the right")
			}
			for _, tab := range []string{"2", "3"} {
				s.Press(tab)
				if chatLeft(s) == 0 {
					t.Errorf("the chat is not beside the page on tab %s", tab)
				}
			}
			if t.Failed() {
				t.Log(s.Text())
			}
		})
	}
	t.Run("150 columns: over", func(t *testing.T) {
		w := besideWorld(t)
		s := w.Launch(150, 45)
		s.WaitAny(10*time.Second, "s-work")
		opensChat(t, s)
		s.Type("typed-at-once") // over the page it takes the keyboard, as before
		if !strings.Contains(chatText(s), "typed-at-once") {
			t.Errorf("on 150 columns the chat takes no keyboard: it must open over the page:\n%s", s.Text())
		}
	})
}

// TestUxB3COpensMasterAndGivesNoKeyboard: whatever card is selected c opens
// master's chat, and beside the page c again closes it; w writes to the card's
// owner. Nothing is sent.
func TestUxB3COpensMasterAndGivesNoKeyboard(t *testing.T) {
	w := besideWorld(t)
	s := w.Launch(refCols, refRows)
	s.WaitAny(10*time.Second, "s-work")
	mark := w.LastCmdID()
	for _, card := range []string{"s-work", "s-blocked", "s-review"} {
		ClickCard(t, s, card)
		opensChat(t, s)
		if on := chatOn(s.Text()); on != "master" {
			t.Errorf("c on %s opens %q's chat, want master's", card, on)
		}
		s.Press("c")
		s.Until(3*time.Second, "c again closes the chat", func() bool { return chatLeft(s) == 0 })
	}
	ClickCard(t, s, "s-blocked")
	s.Press("w")
	s.Until(5*time.Second, "w opens the chat of the card's owner", func() bool { return chatOn(s.Text()) == "coder2" })
	s.Type("words-to-coder2")
	s.Until(3*time.Second, "and gives it the keyboard", func() bool { return strings.Contains(chatText(s), "words-to-coder2") })
	nothingSent(t, w, s, mark, "c and w")
}

// TestUxB3OpenOrClosedIsRemembered: the chat is as it was left when busmon
// starts again, and open where nothing was remembered.
func TestUxB3OpenOrClosedIsRemembered(t *testing.T) {
	w := besideWorld(t)
	start := func(where string, open bool) *Screen {
		t.Helper()
		s := w.Launch(refCols, refRows)
		s.WaitAny(10*time.Second, "s-work")
		s.Until(5*time.Second, fmt.Sprintf("%s: the chat is open=%v", where, open), func() bool { return (chatLeft(s) > 0) == open })
		s.Settle(500*time.Millisecond, 3*time.Second)
		if (chatLeft(s) > 0) != open {
			t.Fatalf("%s: the chat did not stay open=%v:\n%s", where, open, s.Text())
		}
		return s
	}
	stop := func(s *Screen) {
		time.Sleep(time.Second) // the local file is written
		s.close()
	}
	s := start("the test world's file says closed", false)
	opensChat(t, s)
	stop(s)
	s = start("left open", true)
	s.Press("c")
	s.Until(3*time.Second, "c closes it", func() bool { return chatLeft(s) == 0 })
	stop(s)
	stop(start("left closed", false))
	if err := os.Remove(w.path("cache/agentbus/busmon/" + w.Project + ".json")); err != nil {
		t.Fatal(err)
	}
	start("nothing remembered", true)
}

// TestUxB3TheDraftSurvives: what is typed in the chat is there again after Esc
// and c, and after a resize under 151 columns, which closes the chat; nothing is
// sent.
func TestUxB3TheDraftSurvives(t *testing.T) {
	w := besideWorld(t)
	s := w.Launch(refCols, refRows)
	s.WaitAny(10*time.Second, "s-work")
	mark := w.LastCmdID()
	const draft = "half-a-sentence"
	has := func() bool { return strings.Contains(chatText(s), draft) }
	opensChat(t, s)
	s.Press("i")
	s.Type(draft)
	s.Until(3*time.Second, "i gives the chat the keyboard", has)
	s.Press(KeyEsc)
	s.Until(3*time.Second, "esc keeps the draft on screen, the chat open", has)
	s.Press("c")
	s.Until(3*time.Second, "esc gave the keyboard back: c closes the chat", func() bool { return chatLeft(s) == 0 })
	opensChat(t, s)
	s.Until(3*time.Second, "the draft is there after c", has)
	resize(t, s, 140, refRows)
	s.Until(3*time.Second, "under 151 columns the chat closes", func() bool { return chatLeft(s) == 0 })
	opensChat(t, s)
	s.Until(3*time.Second, "the draft is there over the page", has)
	nothingSent(t, w, s, mark, "a draft")
}

// TestUxB3AQuestionIsAnsweredInOnePlace: beside the page the thread names the
// question on one line, with none of its options; "open" there opens the card's
// window, where c changes nothing. No answer goes.
func TestUxB3AQuestionIsAnsweredInOnePlace(t *testing.T) {
	w := besideWorld(t)
	w.Card("q-card", "coder5", "working", time.Hour)
	d := askDef("coder5", "q-card", "Which way now?")
	d.Task = "q-card"
	d.Questions[0].Options[0].Label = "option-left"
	id := w.Ask(d)
	s := w.Launch(refCols, refRows)
	s.Until(10*time.Second, "the question waits", func() bool { l, _ := readYou(s); return l.N == 1 })
	mark := w.LastCmdID()
	opensChat(t, s)
	area := areaOf(t, s)
	if inForce(t, "cs3") { // the chat's card answers it, beside the page too: its window is the board's
		s.Until(5*time.Second, "the chat's card has the question's options", func() bool { return strings.Contains(chatText(s), "option-left") })
		if n := strings.Count(chatText(s), "Which way now?"); n != 1 || strings.Contains(chatText(s), "← open") {
			t.Errorf("the chat asks it %d times, want once, on its card alone:\n%s", n, chatText(s))
		}
		l, _ := readYou(s)
		s.Click(l.Entries[0].X+3, l.Y)
		s.Press(KeyEnter)
	} else {
		const line = "A question waits for you about q-card"
		s.Until(5*time.Second, "the thread names the question", func() bool { return strings.Contains(chatText(s), line) })
		if strings.Contains(chatText(s), "option-left") {
			t.Errorf("the chat beside the page draws the question's options:\n%s", chatText(s))
		}
		_, y, _ := s.Find(line)
		i := strings.Index(s.Line(y), "← open")
		if i < 0 {
			t.Fatalf("the question's line has no \"← open\": %q", s.Line(y))
		}
		s.Click(cellCol(s.Line(y), i)+2, y)
	}
	s.Until(5*time.Second, "the card's window opens", func() bool { return strings.Contains(area.windowText(s), "option-left") })
	left, window := chatLeft(s), still(area.windowText(s))
	s.Press("c")
	s.Settle(300*time.Millisecond, 3*time.Second)
	if chatLeft(s) != left || still(area.windowText(s)) != window {
		t.Errorf("c with a question's window open changed the screen:\n%s", s.Text())
	}
	area.closeWindow(t, s)
	s.Press("c")
	s.Until(3*time.Second, "the window closed, c closes the chat", func() bool { return chatLeft(s) == 0 })
	nothingSent(t, w, s, mark, "the question opened from the chat", id)
}

// TestUxB3HideOlderIsUndone: /hide-older takes the thread's older messages off
// this screen, says how many, and that a question still waits; again, the thread
// is drawn as before. The bus keeps every message.
func TestUxB3HideOlderIsUndone(t *testing.T) {
	w := besideWorld(t)
	w.Card("q-card", "coder5", "working", time.Hour)
	d := askDef("coder5", "q-card", "Which way now?")
	d.Task = "q-card"
	id := w.Ask(d)
	for i := range 4 {
		apart()
		w.toPerson("master", fmt.Sprintf("older-line-%d", i))
	}
	s := w.Launch(refCols, refRows)
	s.WaitAny(10*time.Second, "s-work")
	mark := w.LastCmdID()
	opensChat(t, s)
	s.Until(5*time.Second, "the thread is drawn", func() bool { return strings.Contains(chatText(s), "older-line-3") })
	s.Settle(500*time.Millisecond, 3*time.Second)
	thread := func() string { return still(chatText(s)) }
	before := thread()
	hide := func() {
		s.Type("/")
		s.Type("hide-older")
		s.Press(KeyEnter)
	}
	hide()
	s.Until(5*time.Second, "the older messages are off the screen", func() bool { return !strings.Contains(chatText(s), "older-line-") })
	waits := "question"
	if inForce(t, "cs3") {
		waits = "Which way now?" // its card says it
	}
	if text := chatText(s); !strings.Contains(text, "hidden") || !strings.Contains(text, waits) {
		t.Errorf("the chat does not say how many are hidden and that a question waits:\n%s", text)
	}
	hide()
	s.Until(5*time.Second, "/hide-older again draws the same thread", func() bool { return thread() == before })
	nothingSent(t, w, s, mark, "/hide-older", id)
	if n := len(w.Cmds("0")); n < 5 {
		t.Errorf("%d entries on the cmd stream: hiding deleted some", n)
	}
}
