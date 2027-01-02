package busmon

import (
	"fmt"
	"image/color"
	"math"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/netbja/agent-bus-monitor/bus"
)

// cm1 (2027-01-02-chat-marks-design.md §3, §4): the message in question has a
// background, and Ctrl+T goes to the next thing that waits. uxR2 may change the
// colours, so a test reads a hue and a contrast, never a value.

const (
	ctrlR = "\x12"
	ctrlT = "\x14"
)

// tone is the hue of a background, as dull as it may be: "blue", "amber", "" for a
// grey or the terminal's own.
func tone(c color.Color) string {
	if c == nil {
		return ""
	}
	r16, _, b16, _ := c.RGBA()
	r, b := int(r16>>8), int(b16>>8)
	switch {
	case b-r >= 20:
		return "blue"
	case r-b >= 15:
		return "amber"
	}
	return ""
}

// backed are the rows of the chat's messages whose whole width, from the bar to the
// column of the ✕, has one background that is not the chat's own; hue is theirs,
// "mixed" when they differ.
func backed(s *Screen) (rows []int, hue string) {
	left, last := chatEdge(s), signCol(s)
	_, top, _ := messagesAt(s)
	for y := top + 2; y < threadEnd(s); y++ {
		own := hexOf(s.Bg(left+1, y))
		if own == hexOf(s.Bg(left+1, top)) {
			continue
		}
		whole := true
		for x := left + 1; x <= last && whole; x++ {
			whole = hexOf(s.Bg(x, y)) == own
		}
		if !whole {
			continue
		}
		rows = append(rows, y)
		if h := tone(s.Bg(left+1, y)); hue == "" || hue == h {
			hue = h
		} else {
			hue = "mixed"
		}
	}
	return rows, hue
}

// threadEnd is the row after the last one of the messages: the card's first, which
// has a bar of its own, else the input's box.
func threadEnd(s *Screen) int {
	end := chatInputY(s)
	_, later, ok := buttonAt(s, "Later")
	for y := later; ok && y > 0; y-- {
		if c := s.Cell(chatEdge(s)+2, y); c == nil || !strings.ContainsAny(c.Content, "▌▍▎┃") {
			return y + 1
		}
	}
	return end
}

// rowsFrom are the rows from the first with a to the last with b.
func rowsFrom(s *Screen, a, b string) (out []int) {
	from, ok := chatRowWith(s, a)
	to, ok2 := chatRowWith(s, b)
	for y := from.Y; ok && ok2 && y <= to.Y; y++ {
		out = append(out, y)
	}
	return out
}

// inQuestion waits until the message from a to b, and no other row, has the
// background hue, with a bar of that hue on each of its rows.
func inQuestion(t *testing.T, s *Screen, where, a, b, hue string) {
	t.Helper()
	bars := func(rows []int) bool {
		for _, y := range rows {
			if c := s.Cell(chatEdge(s)+1, y); c == nil || !strings.ContainsAny(c.Content, "┃▌▍▎") || tone(c.Style.Fg) != hue {
				return false
			}
		}
		return true
	}
	if !s.WaitFor(4*time.Second, func(string) bool {
		got, h := backed(s)
		want := rowsFrom(s, a, b)
		return len(want) > 0 && slices.Equal(got, want) && h == hue && bars(want)
	}) {
		got, h := backed(s)
		t.Fatalf("%s: rows %v have a %q background, want %v %q with its bar\n%s", where, got, h, rowsFrom(s, a, b), hue, chatAll(s))
	}
}

// noneInQuestion fails when a row has a background, now or a moment later.
func noneInQuestion(t *testing.T, s *Screen, where string) {
	t.Helper()
	s.Until(3*time.Second, where+": no message has a background", func() bool { rows, _ := backed(s); return len(rows) == 0 })
	s.Settle(300*time.Millisecond, 2*time.Second)
	if rows, h := backed(s); len(rows) > 0 {
		t.Fatalf("%s: rows %v have a %s background\n%s", where, rows, h, chatAll(s))
	}
}

// contrastOf is the WCAG 2 contrast of the text at (x, y) on its background.
func contrastOf(s *Screen, x, y int) float64 {
	lum := func(c color.Color) float64 {
		r, g, b, _ := c.RGBA()
		f := func(v uint32) float64 {
			if x := float64(v>>8) / 255; x <= 0.04045 {
				return x / 12.92
			} else {
				return math.Pow((x+0.055)/1.055, 2.4)
			}
		}
		return 0.2126*f(r) + 0.7152*f(g) + 0.0722*f(b)
	}
	fg, bg := s.Fg(x, y), s.Bg(x, y)
	if fg == nil || bg == nil {
		return 0
	}
	a, b := lum(fg), lum(bg)
	return (max(a, b) + 0.05) / (min(a, b) + 0.05)
}

// tells is a message of master that waits for nothing: an answer. A directive to the
// person waits for theirs, and has a card (cmd/busmon/now_model.go, addThreads).
func (w *World) tells(text string) {
	w.t.Helper()
	w.cmdAt(time.Now(), "master", person, text, map[string]any{"type": "reply"})
	apart()
}

// many sends n such messages, "<name>-00" first, each on a line.
func (w *World) many(name string, n int) {
	w.t.Helper()
	for i := range n {
		w.tells(fmt.Sprintf("%s-%02d", name, i))
	}
}

// inAllLooks are the themes with colour, over the page and beside it.
var inAllLooks = []struct {
	theme string
	cols  int
}{{"dark", refCols}, {"dark", overCols}, {"light", refCols}, {"light", 80}}

// TestCm1TheSelectedMessage: blue, the selected message alone, on all its rows; it
// moves with the selection and goes with it. The empty rows above and below take
// half of it.
func TestCm1TheSelectedMessage(t *testing.T) {
	req := forPR(t, "cm1")
	for _, c := range inAllLooks {
		t.Run(fmt.Sprint(c.theme, " ", c.cols), func(t *testing.T) {
			w := chatWorld(t, req)
			w.Set("display.theme", `"`+c.theme+`"`)
			w.tells("before-words")
			w.tells("k-first line\n\nk-middle with `code` in it\n\nk-last line")
			w.tells("after-words")
			s := w.Launch(c.cols, refRows)
			s.Settle(300*time.Millisecond, 5*time.Second)
			chatKeys(t, s)
			awaitChatRow(t, s, "after-words")
			noneInQuestion(t, s, "the input has the keyboard")
			selects(t, s, "k-first")
			inQuestion(t, s, "selected", "k-first", "k-last", "blue")
			rows := rowsFrom(s, "k-first", "k-last")
			shade := hexOf(s.Bg(chatEdge(s)+1, rows[0]))
			for _, x := range []int{chatEdge(s) + 1, signCol(s)} {
				for _, h := range []struct {
					y    int
					want string
				}{{rows[0] - 1, "▄"}, {rows[len(rows)-1] + 1, "▀"}} {
					if got := cellAt(s, x, h.y); got != h.want || hexOf(s.Fg(x, h.y)) != shade {
						t.Errorf("the empty row %d has %q in %s at %d, want %q in %s", h.y, got, hexOf(s.Fg(x, h.y)), x, h.want, shade)
					}
				}
			}
			s.Press(KeyDown)
			inQuestion(t, s, "the next one", "after-words", "after-words", "blue")
			s.Press(KeyEsc)
			noneInQuestion(t, s, "Esc")
		})
	}
}

// TestCm1EveryTextIsRead: on both backgrounds every text, the muted ones too, is at
// 4.5:1 at least.
func TestCm1EveryTextIsRead(t *testing.T) {
	req := forPR(t, "cm1")
	for _, theme := range []string{"dark", "light"} {
		t.Run(theme, func(t *testing.T) {
			w := chatWorld(t, req)
			w.Set("display.theme", `"`+theme+`"`)
			text := "k-first line\n\n## k-heading\n\n- k-item with `code` and **bold**\n- https://example.com/page\n\n> k-quote\n\n```\nk-block\n```\n\n" + numbered("k-long", 30)
			w.reportNeeds("master", text, bus.NeedsRead)
			s := w.Launch(refCols, refRows)
			s.Settle(300*time.Millisecond, 5*time.Second)
			chatKeys(t, s)
			read := func(where, hue string) {
				t.Helper()
				inQuestion(t, s, where, "k-first", "more lines", hue)
				rows, _ := backed(s)
				for _, y := range rows {
					for x := chatEdge(s) + 2; x <= signCol(s); x++ {
						if cellAt(s, x, y) == "" {
							continue
						}
						if r := contrastOf(s, x, y); r < 4.5 {
							t.Errorf("%s: %q at %d,%d is at %.2f:1\n%s", where, cellAt(s, x, y), x, y, r, s.Line(y))
							break
						}
					}
				}
			}
			selects(t, s, "k-heading")
			read("selected", "blue")
			s.Press(KeyEsc)
			s.Press(ctrlR)
			read("the card", "amber")
		})
	}
}

// TestCm1WithoutColour: with 16 colours and with none, no background and no half
// row: the bar alone, on every row.
func TestCm1WithoutColour(t *testing.T) {
	req := forPR(t, "cm1")
	for name, env := range map[string][]string{"16 colours": {"TERM=xterm-16color", "COLORTERM="}, "no colour": {"NO_COLOR=1"}} {
		t.Run(name, func(t *testing.T) {
			w := chatWorld(t, req)
			w.Extra = append(w.Extra, env...)
			w.tells("before-words")
			w.reportNeeds("master", "k-first line\n\nk-last line", bus.NeedsRead)
			apart()
			w.tells("after-words") // an empty row over it and under it
			s := w.Launch(overCols, refRows)
			s.Settle(300*time.Millisecond, 5*time.Second)
			chatKeys(t, s)
			awaitChatRow(t, s, "k-last")
			bar := func(where string) {
				t.Helper()
				s.Until(3*time.Second, where+": the bar is on every row", func() bool {
					rows := rowsFrom(s, "k-first", "k-last")
					return len(rows) == 3 && !slices.ContainsFunc(rows, func(y int) bool {
						return !strings.ContainsAny(cellAt(s, chatEdge(s)+1, y)+" ", "┃▌▍▎")
					})
				})
				if rows, _ := backed(s); len(rows) > 0 || strings.ContainsAny(chatAll(s), "▄▀") {
					t.Errorf("%s: a background with no colour to draw it, rows %v\n%s", where, rows, chatAll(s))
				}
			}
			selects(t, s, "k-last")
			bar("selected")
			s.Press(KeyEsc)
			s.Press(ctrlR)
			bar("the card")
		})
	}
}

// TestCm1TheCardsMessage: with the keyboard on the card, the message it is about is
// amber and in view: a report's, another agent's too, a message's they have not
// answered, and a question's that has an answer already. A question with no answer has no row: nothing has a background,
// and the messages stay where they are.
func TestCm1TheCardsMessage(t *testing.T) {
	req := forPR(t, "cm1")
	two := func() bus.AskDef {
		d := askOf("master", "k-ask", "k-one is it?", "opt-a", "opt-b")
		d.Questions = append(d.Questions, bus.AskQuestion{ID: "q2", Header: "k-ask", Question: "k-two is it?", Options: []bus.AskOption{{Label: "opt-c"}, {Label: "opt-d"}}})
		return d
	}
	for _, c := range []struct {
		name, a, b string
		set        func(w *World)
	}{
		{"report", "k-first", "k-last", func(w *World) { w.reportNeeds("master", "k-first line\n\nk-last line", bus.NeedsRead) }},
		{"report of another", "k-first", "k-last", func(w *World) {
			w.agentOn("coder", "idle", "", "anthropic")
			apart()
			w.reportNeeds("coder", "k-first line\n\nk-last line", bus.NeedsAnswer)
		}},
		{"message not answered", "k-first", "k-last", func(w *World) { w.toPerson("master", "k-first line\n\nk-last line") }},
		{"question half answered", "1/2 answered", "2. k-two", func(w *World) {
			id := w.Ask(two())
			if _, _, err := w.Bus.Answer(bgCtx(), id, "q1", person, "opt-a", ""); err != nil {
				w.t.Fatal(err)
			}
		}},
		{"question", "", "", func(w *World) { w.Ask(two()) }},
	} {
		for _, cols := range []int{refCols, overCols} {
			t.Run(fmt.Sprintf("%s, %d", c.name, cols), func(t *testing.T) {
				w := chatWorld(t, req)
				c.set(w)
				s := w.Launch(cols, refRows)
				s.Settle(300*time.Millisecond, 5*time.Second)
				w.many("later", 40) // it is out of view; sent now, for busmon reads back a few entries only as it starts
				chatKeys(t, s)
				awaitChatRow(t, s, "later-39")
				noneInQuestion(t, s, "the input has the keyboard")
				time.Sleep(armed)
				s.Press(ctrlR)
				if c.a == "" {
					noneInQuestion(t, s, "a question with no answer")
					awaitChatRow(t, s, "later-39")
					return
				}
				inQuestion(t, s, "the card", c.a, c.b, "amber")
				s.Press(KeyEsc)
				noneInQuestion(t, s, "Esc")
			})
		}
	}
}

// TestCm1BroughtInViewOnce: scrolled away from, the message stays away, whatever
// comes.
func TestCm1BroughtInViewOnce(t *testing.T) {
	w := chatWorld(t, forPR(t, "cm1"))
	w.reportNeeds("master", "k-first line", bus.NeedsRead)
	s := w.Launch(refCols, refRows)
	s.Settle(300*time.Millisecond, 5*time.Second)
	w.many("later", 60)
	chatKeys(t, s)
	awaitChatRow(t, s, "later-59")
	time.Sleep(armed)
	s.Press(ctrlR)
	inQuestion(t, s, "the card", "k-first", "k-first", "amber")
	_, top, _ := messagesAt(s)
	for range 30 {
		s.Wheel(chatEdge(s)+10, top+5, true)
		if _, ok := chatRowWith(s, "k-first line"); !ok || threadHas(s, "later-59") {
			break
		}
	}
	away := func() bool { return !threadHas(s, "k-first line") }
	s.Until(3*time.Second, "the message is out of view", away)
	w.tells("one-more")
	w.Status("master", "working", "k-doing")
	s.Until(10*time.Second, "what came is known", func() bool { return strings.Contains(chatAll(s), "k-doing") })
	time.Sleep(time.Second)
	if !away() {
		t.Fatalf("the message came back in view by itself\n%s", chatAll(s))
	}
	s.Press(KeyEnter) // the card has the keyboard still
	s.Until(5*time.Second, "its button acts", func() bool { _, _, ok := buttonAt(s, "I have read it"); return !ok })
}

// threadHas is whether a row of the messages, the card's left out, has needle.
func threadHas(s *Screen, needle string) bool {
	end := threadEnd(s)
	return slices.ContainsFunc(chatRows(s), func(r chatRow) bool { return r.Y < end && strings.Contains(r.Text, needle) })
}

// TestCm1AMergesMessage: master's last message that names this PR and no other; with
// none, no background, and the messages stay where they are.
func TestCm1AMergesMessage(t *testing.T) {
	req := forPR(t, "cm1")
	const url = "https://forge.example/own/repo/pull/101"
	for _, c := range []struct {
		name, text string
		named      bool
	}{
		{"PR n", "k-says PR 101 is ready", true},
		{"PR #n", "k-says PR #101.", true},
		{"lower case, no space", "k-says pr#101 is ready", true},
		{"pull request n", "k-says pull request 101 is ready", true},
		{"its address", "k-says see " + url, true},
		{"its address, its files", "k-says see " + url + "/files", true},
		{"twice itself", "k-says PR 101 is at " + url, true},
		{"and a step", "k-says PR 101 ends step #2", true},
		{"a longer number", "k-says PR 1014 is ready", false},
		{"a longer address", "k-says see " + url + "4", false},
		{"another's address", "k-says see https://forge.example/own/other/pull/101", false},
		{"two PRs", "k-says PR 101 and PR 102 are ready", false},
		{"a list", "k-says PRs 101, 102 are ready", false},
		{"a list with and", "k-says PR #101 and #102 are ready", false},
		{"a list with &", "k-says PR 101 & 102 are ready", false},
		{"a list with /", "k-says PRs 101/102 are ready", false},
		{"a range", "k-says PRs 101-103 are ready", false},
		{"its address and another's", "k-says PR 102 comes after " + url, false},
		{"a number alone", "k-says #101 is ready", false},
		{"its branch", "k-says someone/first is ready", false},
		{"its head", "k-says 1111111 is ready", false},
		{"a word that ends so", "k-says EPR 101 is ready", false},
	} {
		t.Run(c.name, func(t *testing.T) {
			w := newApprovedWorld(t, req)
			it := mergeItem(101, "A first one", "someone/first", true)
			it.URL = url
			w.MergeQueue(it)
			w.tells("k-old: PR 101 is in review")
			w.many("between", 3)
			if c.named {
				w.tells(c.text)
			} else { // and no older one names it
				w.tells("k-old: PR 101 and PR 102")
			}
			apart()
			if !c.named {
				w.tells(c.text)
			}
			w.many("later", 2)
			s := w.Launch(refCols, refRows)
			s.Settle(300*time.Millisecond, 5*time.Second)
			chatKeys(t, s)
			awaitChatRow(t, s, merge101)
			awaitChatRow(t, s, "later-01")
			time.Sleep(armed)
			s.Press(ctrlR)
			if c.named {
				inQuestion(t, s, c.name, "k-says", "k-says", "amber")
			} else {
				inQuestion(t, s, c.name, "k-old: PR 101 is in review", "k-old: PR 101 is in review", "amber")
			}
		})
	}
	t.Run("none names it", func(t *testing.T) {
		w := newApprovedWorld(t, req)
		w.MergeQueue(mergeItem(101, "A first one", "someone/first", true))
		w.tells("k-says #101 is ready")
		w.many("later", 40)
		s := w.Launch(refCols, refRows)
		s.Settle(300*time.Millisecond, 5*time.Second)
		chatKeys(t, s)
		awaitChatRow(t, s, merge101)
		awaitChatRow(t, s, "later-39")
		time.Sleep(armed)
		s.Press(ctrlR)
		noneInQuestion(t, s, "no message names it")
		if !threadHas(s, "later-39") {
			t.Errorf("the chat scrolled for a message that is not there\n%s", chatAll(s))
		}
	})
	t.Run("the person's own words", func(t *testing.T) {
		w := newApprovedWorld(t, req)
		w.MergeQueue(mergeItem(101, "A first one", "someone/first", true))
		s := w.Launch(refCols, refRows)
		s.Settle(300*time.Millisecond, 5*time.Second)
		chatKeys(t, s)
		awaitChatRow(t, s, merge101)
		s.says(w.World, "mine: PR 101")
		time.Sleep(armed)
		s.Press(ctrlR)
		noneInQuestion(t, s, "only the person named it")
	})
}

// threeWait is master's chat with the keyboard and a question, a report and a
// question of another agent waiting, in that order.
func threeWait(t *testing.T, cols int) (w *World, s *Screen, asks []string) {
	t.Helper()
	w = chatWorld(t, forPR(t, "cm1"))
	w.agentOn("coder", "idle", "", "anthropic")
	apart()
	asks = append(asks, w.Ask(askOf("master", "k-one", "Which one is first?", "opt-a", "opt-b")))
	apart()
	w.reportNeeds("master", "k-report: the state", bus.NeedsRead)
	apart()
	asks = append(asks, w.Ask(askOf("coder", "k-three", "Which one is third?", "opt-c", "opt-d")))
	s = w.Launch(cols, refRows)
	s.Settle(300*time.Millisecond, 5*time.Second)
	chatKeys(t, s)
	awaitChatRow(t, s, "1 of 3")
	return w, s, asks
}

// TestCm1NextDecidesNothing: Ctrl+T goes from one thing to the next and from the last
// to the first, the keyboard on the card, its first button selected; twelve times,
// it has sent nothing. Enter within 500 ms of a card is no press; later it is one.
func TestCm1NextDecidesNothing(t *testing.T) {
	for _, cols := range []int{refCols, overCols, 80} {
		t.Run(fmt.Sprint(cols), func(t *testing.T) {
			w, s, asks := threeWait(t, cols)
			mark := w.LastCmdID()
			time.Sleep(armed)
			s.Press(ctrlT) // from the input: the card shown
			at := func(n int) {
				t.Helper()
				first := []string{"opt-a", "I have read it", "opt-c"}[n-1]
				s.Until(5*time.Second, fmt.Sprintf("the card is %d of 3, %q selected", n, first), func() bool {
					_, ok := chatRowWith(s, fmt.Sprintf("%d of 3", n))
					return ok && pressed(s, first)
				})
			}
			at(1)
			s.Press(ctrlR) // the card has it: nothing
			at(1)
			time.Sleep(armed) // a press of its button would count now
			s.Press(KeyDown)  // the second option: the next card's first is selected all the same
			for i := 1; i <= 12; i++ {
				s.Press(ctrlT)
				at(i%3 + 1)
			}
			s.Type(ctrlT + KeyEnter)
			at(2)
			s.Press(KeyEnter)
			time.Sleep(armed)
			at(2)
			nothingSent(t, w, s, mark, "Ctrl+T", asks...)
			s.Press(ctrlT)
			at(3)
			time.Sleep(armed)
			s.Press(KeyEnter)
			if got := answered(t, w, s, asks[1], "Enter on the third"); !strings.Contains(got, `"opt-c"`) {
				t.Errorf("the answer is %s, want opt-c", got)
			}
			if a := w.AskAnswers(asks[0]); len(a) != 0 {
				t.Errorf("the first question is answered too: %v", a)
			}
		})
	}
}

// TestCm1NextWithAMerge: the card whose first button cannot be taken back. Twelve
// turns send no yes, nor does Enter as soon as Ctrl+T brought the merge; after 500 ms
// it is one, at the head drawn.
func TestCm1NextWithAMerge(t *testing.T) {
	req := forPR(t, "cm1")
	for _, cols := range []int{refCols, overCols} {
		t.Run(fmt.Sprint(cols), func(t *testing.T) {
			w := newApprovedWorld(t, req)
			it := mergeItem(101, "A first one", "someone/first", true)
			w.MergeQueue(it)
			w.reportNeeds("master", "k-report: the state", bus.NeedsRead)
			s := w.Launch(cols, refRows)
			s.Settle(300*time.Millisecond, 5*time.Second)
			chatKeys(t, s)
			awaitChatRow(t, s, merge101)
			awaitChatRow(t, s, " of 2")
			time.Sleep(armed)
			s.Press(ctrlR)
			on := func(label string) {
				t.Helper()
				s.Until(5*time.Second, label+" has the keyboard", func() bool { return pressed(s, label) })
			}
			if s.WaitFor(3*time.Second, func(string) bool { return pressed(s, "I have read it") }) {
				s.Press(ctrlT)
			}
			on("Merge")
			for range 6 {
				s.Press(ctrlT)
				on("I have read it")
				s.Press(ctrlT)
				on("Merge")
			}
			noYes(t, w, s, "Ctrl+T twelve times")
			early := false
			for try := 0; try < 5 && !early; try++ { // Enter is a key of its own, over 50 ms after, and under 500 ms
				s.Press(ctrlT)
				on("I have read it")
				at := time.Now()
				if _, err := s.pty.Write([]byte(ctrlT)); err != nil {
					t.Fatal(err)
				}
				time.Sleep(200 * time.Millisecond)
				if early = time.Since(at) < 350*time.Millisecond; early { // else this machine is too slow now: nothing is judged
					s.Press(KeyEnter)
				}
				on("Merge")
			}
			if !early {
				t.Fatal("no Enter could be sent in time: nothing was tested")
			}
			noYes(t, w, s, "Enter as Ctrl+T brought the merge")
			on("Merge")
			s.Press(KeyEnter)
			oneYesTo(t, w, s, it, "Enter after 500 ms")
		})
	}
}

// pressed is whether label's button is the one Enter presses: › before it.
func pressed(s *Screen, label string) bool {
	x, y, ok := buttonAt(s, label)
	if !ok {
		return false
	}
	for i := x - 1; i >= max(0, x-6); i-- {
		if c := cellAt(s, i, y); c == "›" || c == "❯" {
			return true
		}
	}
	return false
}

// TestCm1NextFromWhere: from a selected message both keys give the card shown the
// keyboard; a draft is kept; with one thing Ctrl+T moves nothing.
func TestCm1NextFromWhere(t *testing.T) {
	for name, key := range map[string]string{"Ctrl+R": ctrlR, "Ctrl+T": ctrlT} {
		t.Run(name, func(t *testing.T) {
			w, s, asks := threeWait(t, refCols)
			mark := w.LastCmdID()
			s.Type("my draft")
			s.Until(5*time.Second, "the draft is in the input", func() bool { return chatInput(s) == "my draft" })
			s.Settle(500*time.Millisecond, 5*time.Second) // a Tab right after it is a paste's
			selects(t, s, "k-report")
			s.Press(key)
			s.Until(5*time.Second, "the card has the keyboard", func() bool { return pressed(s, "opt-a") })
			s.Press(ctrlT)
			s.Until(5*time.Second, "the next one has it", func() bool { return pressed(s, "I have read it") })
			if got := chatInput(s); got != "my draft" {
				t.Errorf("the draft is %q", got)
			}
			nothingSent(t, w, s, mark, name, asks...)
		})
	}
	t.Run("one thing", func(t *testing.T) {
		w := chatWorld(t, forPR(t, "cm1"))
		id := w.Ask(askOf("master", "k-one", "Which one is first?", "opt-a", "opt-b"))
		s := w.Launch(refCols, refRows)
		s.Settle(300*time.Millisecond, 5*time.Second)
		chatKeys(t, s)
		toCard(t, s, "Which one is first?")
		s.Press(KeyDown)
		s.Until(3*time.Second, "opt-b is selected", func() bool { return pressed(s, "opt-b") })
		s.Press(ctrlT)
		time.Sleep(300 * time.Millisecond)
		if !pressed(s, "opt-b") {
			t.Fatalf("Ctrl+T moved something with one thing waiting\n%s", chatAll(s))
		}
		s.Press(KeyEnter)
		if got := answered(t, w, s, id, "Enter"); !strings.Contains(got, `"opt-b"`) {
			t.Errorf("the answer is %s, want opt-b", got)
		}
	})
}

// TestCm1TheKeyIsSaid: the keys' line says "Ctrl+T next" while the card has the
// keyboard and more than one thing waits; it takes no row of its own.
func TestCm1TheKeyIsSaid(t *testing.T) {
	said := func(s *Screen) bool { return strings.Contains(chatAll(s), "Ctrl+T next") }
	_, s, _ := threeWait(t, 400) // room for it on any line of keys
	if said(s) {
		t.Errorf("it is said while the input has the keyboard\n%s", chatAll(s))
	}
	s.Press(ctrlR)
	s.Until(3*time.Second, "Ctrl+T is said", func() bool { return said(s) })

	w := chatWorld(t, forPR(t, "cm1"))
	w.Ask(askOf("master", "k-one", "Which one is first?", "opt-a", "opt-b"))
	one := w.Launch(refCols, refRows)
	one.Settle(300*time.Millisecond, 5*time.Second)
	chatKeys(t, one)
	toCard(t, one, "Which one is first?")
	one.Until(3*time.Second, "the card has the keyboard", func() bool { return pressed(one, "opt-a") })
	if said(one) {
		t.Errorf("it is said with one thing waiting\n%s", chatAll(one))
	}
	// Narrow: the input stays on its row when a second thing comes.
	for _, cols := range []int{80, 160, 170, 180} {
		w := chatWorld(t, forPR(t, "cm1"))
		w.Ask(askOf("master", "k-one", "Which one is first?", "opt-a", "opt-b"))
		s := w.Launch(cols, refRows)
		s.Settle(300*time.Millisecond, 5*time.Second)
		chatKeys(t, s)
		toCard(t, s, "Which one is first?")
		s.Until(3*time.Second, "the card has the keyboard", func() bool { return pressed(s, "opt-a") })
		before := chatInputY(s)
		w.reportNeeds("master", "k-report: the state", bus.NeedsRead)
		awaitChatRow(t, s, "1 of 2")
		s.Settle(300*time.Millisecond, 2*time.Second)
		if y := chatInputY(s); y != before || !pressed(s, "opt-a") {
			t.Errorf("%d columns: the keys take a row more with two things: the input is on %d, %d with one\n%s", cols, y, before, chatAll(s))
		}
	}
}
