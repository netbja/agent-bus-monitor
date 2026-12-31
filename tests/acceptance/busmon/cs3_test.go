package busmon

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/netbja/agent-bus-monitor/bus"
)

// cs3 (2026-12-31-busmon-chat-simple-design.md §4): the card of what waits for the
// person, over the chat's input: its question, its buttons, its keys.

// armed is the time a card must have been on screen before a press counts.
const armed = 700 * time.Millisecond

// foldedRe is the folded card.
var foldedRe = regexp.MustCompile(`(\d+) things? waits? for you`)

// chatInput is the text of the chat's input, "" when it is empty.
func chatInput(s *Screen) string {
	y := chatInputY(s)
	if y == 0 {
		return ""
	}
	l := s.textIn(Rect{chatEdge(s), y, s.cols - 1, y})
	text := strings.Trim(l[strings.Index(l, "❯")+len("❯"):], " │┃")
	if strings.HasPrefix(text, "Send a ") { // what an empty input says of itself
		return ""
	}
	return text
}

// typesIn fails unless the chat's input has the keyboard: a digit typed is in it. A
// letter would prove nothing: from a card it goes to the input itself (§4.2).
func typesIn(t *testing.T, s *Screen, where string) {
	t.Helper()
	before := chatInput(s)
	s.Type("1")
	if !s.WaitFor(3*time.Second, func(string) bool { return chatInput(s) == before+"1" }) {
		t.Fatalf("%s: a digit typed is not in the input, which reads %q\n%s", where, chatInput(s), chatAll(s))
	}
	s.Press("\x7f")
	s.Until(3*time.Second, "the digit is gone", func() bool { return chatInput(s) == before })
}

// toCard goes from the empty input to the card with ↓, once it has been drawn long
// enough for a press to count.
func toCard(t *testing.T, s *Screen, question string) {
	t.Helper()
	awaitChatRow(t, s, question)
	time.Sleep(armed)
	s.Press(KeyDown)
	awaitChatRow(t, s, question)
}

// buttonAt is where the card's button with label is drawn: the last in the pane.
func buttonAt(s *Screen, label string) (x, y int, ok bool) {
	for _, r := range chatRows(s) {
		if i := strings.LastIndex(r.Text, label); i >= 0 {
			x, y, ok = r.X+cellCol(r.Text, i), r.Y, true
		}
	}
	return x, y, ok
}

func clickButton(t *testing.T, s *Screen, label string) {
	t.Helper()
	x, y, ok := buttonAt(s, label)
	if !ok {
		t.Fatalf("no button %q\n%s", label, chatAll(s))
	}
	s.Click(x, y)
}

// looks is how the card's button with label is drawn.
func looks(s *Screen, label string) string {
	x, y, ok := buttonAt(s, label)
	if !ok {
		return ""
	}
	return s.Cell(x, y).Style.String()
}

// askOf is an ask with one question, its options ones, the first recommended.
func askOf(from, name, question string, options ...string) bus.AskDef {
	q := bus.AskQuestion{ID: "q1", Header: name, Question: question}
	for i, o := range options {
		q.Options = append(q.Options, bus.AskOption{Label: o, Recommended: i == 0})
	}
	return bus.AskDef{From: from, Title: name, Questions: []bus.AskQuestion{q}}
}

// answered waits until the ask id has one answer, and is its value.
func answered(t *testing.T, w *World, s *Screen, id, where string) string {
	t.Helper()
	s.Until(5*time.Second, where+": the question is answered", func() bool { return len(w.AskAnswers(id)) == 1 })
	for _, v := range w.AskAnswers(id) {
		return v
	}
	return ""
}

// TestCs3TheKinds: each thing that waits has its question and its buttons, in
// their order, the last one Later; over the page and beside it.
func TestCs3TheKinds(t *testing.T) {
	req := forPR(t, "cs3")
	for _, c := range []struct {
		name, question string
		facts, buttons []string
		set            func(w *World)
	}{
		{"options", "Which way now?", nil, []string{"the left one", "the right one", "In my own words", "Later"},
			func(w *World) { w.Ask(askOf("master", "k-ask", "Which way now?", "the left one", "the right one")) }},
		{"several questions", "Which way now?", []string{"question 1 of 2"}, []string{"the left one", "In my own words", "Later"},
			func(w *World) {
				d := askOf("master", "k-ask", "Which way now?", "the left one", "the right one")
				d.Questions = append(d.Questions, bus.AskQuestion{ID: "q2", Header: "k-ask", Question: "And then?", Options: []bus.AskOption{{Label: "stop"}, {Label: "go on"}}})
				w.Ask(d)
			}},
		{"report to answer", "k-report: which one", nil, []string{"Reply", "Later"},
			func(w *World) { w.reportNeeds("master", "k-report: which one\n\nmore of it", bus.NeedsAnswer) }},
		{"report to read", "k-report: the state", nil, []string{"I have read it", "Later"},
			func(w *World) { w.reportNeeds("master", "k-report: the state\n\nmore of it", bus.NeedsRead) }},
		{"stopped agent", "coder is stopped in its terminal", nil, []string{"Open its terminal", "Later"}, func(w *World) { w.PromptSeen("coder", "waiting", "a question of its client") }},
		{"typed proof", "Keep this retro rule?", nil, []string{"Open", "Later"}, func(w *World) { w.Ask(retroRule()) }},
		{"promotion", "Promote dev", nil, []string{"Open", "Later"}, func(w *World) {
			w.Ask(bus.AskDef{From: "master", Title: "Promote dev", Questions: []bus.AskQuestion{{ID: bus.PromoteQID(strings.Repeat("a", 40)),
				Header: "Promotion", Question: "Promote dev aaaaaaaa to main ?", Options: []bus.AskOption{{Label: bus.PromoteYes, Recommended: true}}}}})
		}},
		{"cleanup", "cl-01", nil, []string{"Open", "Later"}, func(w *World) { w.Ask(cleanupAsk(3)) }},
		{"request", "k-request", nil, []string{"Open", "Later"}, func(w *World) { w.Request("k-request", person, "k-request: look at it") }},
	} {
		for _, cols := range []int{overCols, refCols} {
			t.Run(fmt.Sprintf("%s, %d", c.name, cols), func(t *testing.T) {
				w := chatWorld(t, req)
				c.set(w)
				s := w.Launch(cols, refRows)
				s.Settle(300*time.Millisecond, 5*time.Second)
				opensChat(t, s)
				s.Until(10*time.Second, "the card has Later", func() bool { _, _, ok := buttonAt(s, "Later"); return ok })
				s.Settle(300*time.Millisecond, 3*time.Second)
				_, end, _ := buttonAt(s, "Later")
				from := 0 // the card's question: the last row with it
				for _, r := range chatRows(s) {
					if strings.Contains(r.Text, c.question) && r.Y < end {
						from = r.Y
					}
				}
				if from == 0 {
					t.Fatalf("the card does not say %q\n%s", c.question, chatAll(s))
				}
				card := s.textIn(Rect{chatEdge(s), from, s.cols - 1, end})
				at := 0
				for _, want := range append(append([]string{c.question}, c.facts...), c.buttons...) {
					i := strings.Index(card[at:], want)
					if i < 0 {
						t.Fatalf("the card has no %q after what comes before it\n%s", want, chatAll(s))
					}
					at += i + len(want)
				}
				if strings.Contains(card, "more of it") {
					t.Errorf("the card has more of the report than its first line\n%s", card)
				}
				if text := chatAll(s); strings.Contains(text, "needs your decision") || strings.Contains(text, "pending") || strings.Contains(text, "← open") {
					t.Errorf("the chat says twice that something waits:\n%s", text)
				}
			})
		}
	}
}

// retroRule is a question whose yes is typed, on its own page.
func retroRule() bus.AskDef {
	return bus.AskDef{From: bus.RetroSender, Title: "retro-chat", Questions: []bus.AskQuestion{{
		ID: "r1", Header: "retro-chat", Question: "Keep this retro rule?", Context: "only-on-its-page",
		Options: []bus.AskOption{{Label: "yes", Recommended: true}, {Label: "no"}},
	}}}
}

// TestCs3ItsOwnPageAnswers: a question with a page or a dialog of its own is not
// answered on the card. Later keeps it, Open goes there, and neither sends.
func TestCs3ItsOwnPageAnswers(t *testing.T) {
	req := forPR(t, "cs3")
	for name, c := range map[string]struct {
		ask            bus.AskDef
		question, page string // page: what only its own page says
	}{
		"typed proof": {retroRule(), "Keep this retro rule?", "only-on-its-page"},
		"cleanup":     {cleanupAsk(3), "cl-01", "cl-03"},
	} {
		t.Run(name, func(t *testing.T) {
			w := chatWorld(t, req)
			id := w.Ask(c.ask)
			s := w.Launch(overCols, refRows)
			s.Settle(300*time.Millisecond, 5*time.Second)
			chatKeys(t, s)
			mark := w.LastCmdID()
			toCard(t, s, c.question)
			s.Press(KeyRight, KeyEnter) // Later: alone, it folds
			s.Until(3*time.Second, "Later folds it", func() bool { return foldedRe.MatchString(chatAll(s)) })
			nothingSent(t, w, s, mark, "Later", id)
			if strings.Contains(chatAll(s), c.page) {
				t.Fatalf("%q is in the chat before Open: it proves nothing\n%s", c.page, s.Text())
			}
			s.Press(KeyDown)
			awaitChatRow(t, s, c.question)
			time.Sleep(armed)
			s.Press(KeyEnter)
			s.Until(5*time.Second, "Open shows its own page", func() bool { return chatEdge(s) == 0 && strings.Contains(s.Text(), c.page) })
			nothingSent(t, w, s, mark, "Open", id)
		})
	}
}

// TestCs3AReportThatAsksNothing has no card: needs alone makes one (§8).
func TestCs3AReportThatAsksNothing(t *testing.T) {
	w := chatWorld(t, forPR(t, "cs3"))
	w.ReportToPerson("master", "k-report: the state")
	s := w.Launch(refCols, refRows)
	s.Settle(300*time.Millisecond, 5*time.Second)
	chatKeys(t, s)
	awaitChatRow(t, s, "k-report: the state")
	w.toPerson("master", "k-later message") // what came after it is drawn: so would its card be
	awaitChatRow(t, s, "k-later message")
	s.Settle(300*time.Millisecond, 3*time.Second)
	if _, _, ok := buttonAt(s, "Later"); ok || foldedRe.MatchString(chatAll(s)) {
		t.Errorf("a report that asks nothing waits for the person\n%s", chatAll(s))
	}
}

func (w *World) reportNeeds(from, text, needs string) string {
	w.t.Helper()
	id, err := w.Bus.ReportNeeds(bgCtx(), from, "report", text, []string{person}, needs)
	if err != nil {
		w.t.Fatal(err)
	}
	return id
}

// TestCs3TheKeysOfOptions: ↓ from the empty input goes to the card, its
// recommended option selected; ↑ and ↓ stop at the ends; a digit selects; none of
// them sends. Enter answers the one selected, and the input has the keyboard.
func TestCs3TheKeysOfOptions(t *testing.T) {
	req := forPR(t, "cs3")
	for _, c := range []struct {
		name, want string
		keys       []string
	}{
		{"recommended", "opt-one", nil},
		{"down", "opt-two", []string{KeyDown}},
		{"up stops", "opt-one", []string{KeyUp, KeyUp}},
		{"up stops, then down", "opt-two", []string{KeyUp, KeyUp, KeyDown}},
		{"a digit", "opt-three", []string{"3"}},
	} {
		for _, cols := range []int{overCols, refCols} {
			t.Run(fmt.Sprintf("%s, %d", c.name, cols), func(t *testing.T) {
				w := chatWorld(t, req)
				id := w.Ask(askOf("master", "k-ask", "Which way now?", "opt-one", "opt-two", "opt-three"))
				s := w.Launch(cols, refRows)
				s.Settle(300*time.Millisecond, 5*time.Second)
				chatKeys(t, s)
				mark := w.LastCmdID()
				toCard(t, s, "Which way now?")
				s.Press(c.keys...)
				nothingSent(t, w, s, mark, "the keys that choose", id)
				s.Press(KeyEnter)
				if got := answered(t, w, s, id, "Enter"); !strings.Contains(got, `"`+c.want+`"`) {
					t.Errorf("the answer is %s, want %s", got, c.want)
				}
				typesIn(t, s, "after the answer")
			})
		}
	}
}

// TestCs3TheSelectedButtonIsSeen: one button looks selected, and the look moves
// with the arrows.
func TestCs3TheSelectedButtonIsSeen(t *testing.T) {
	w := chatWorld(t, forPR(t, "cs3"))
	w.reportNeeds("master", "k-report: the state", bus.NeedsRead)
	s := w.Launch(refCols, refRows)
	s.Settle(300*time.Millisecond, 5*time.Second)
	chatKeys(t, s)
	toCard(t, s, "k-report")
	on, off := looks(s, "I have read it"), looks(s, "Later")
	if on == off {
		t.Fatalf("nothing shows which button Enter presses\n%s", chatAll(s))
	}
	for _, c := range []struct{ key, read, later string }{{KeyRight, off, on}, {KeyRight, off, on}, {KeyLeft, on, off}, {KeyLeft, on, off}} {
		s.Press(c.key)
		if !s.WaitFor(3*time.Second, func(string) bool { return looks(s, "I have read it") == c.read && looks(s, "Later") == c.later }) {
			t.Fatalf("the arrows do not move the selection, or not only one is selected\n%s", chatAll(s))
		}
	}
	if title := regexp.MustCompile(`▸ [A-Z]{4,}`).FindString(chatAll(s)); title != "" { // §2: the button is the one mark
		t.Errorf("a title says %q beside the button\n%s", title, chatAll(s))
	}
}

// TestCs3DownNeverSends: ↓ twelve times from the input sends nothing, on a
// question, on a report; and Enter then presses what is selected, the last: Later.
func TestCs3DownNeverSends(t *testing.T) {
	req := forPR(t, "cs3")
	for _, cols := range []int{overCols, refCols} {
		t.Run(fmt.Sprint(cols), func(t *testing.T) {
			w := chatWorld(t, req)
			id := w.Ask(askOf("master", "k-ask", "Which way now?", "opt-one", "opt-two", "opt-three"))
			s := w.Launch(cols, refRows)
			s.Settle(300*time.Millisecond, 5*time.Second)
			chatKeys(t, s)
			mark := w.LastCmdID()
			awaitChatRow(t, s, "Which way now?")
			for range 12 {
				s.Press(KeyDown)
			}
			nothingSent(t, w, s, mark, "↓ twelve times", id)
			time.Sleep(armed)
			s.Press(KeyEnter)
			nothingSent(t, w, s, mark, "↓ stops at Later", id)
		})
	}
}

// TestCs3OneEnterOneAnswer: Enter twice answers one question, not the next one,
// which needs its own ↓.
func TestCs3OneEnterOneAnswer(t *testing.T) {
	req := forPR(t, "cs3")
	for _, cols := range []int{overCols, refCols} {
		t.Run(fmt.Sprint(cols), func(t *testing.T) {
			w := chatWorld(t, req)
			first := w.Ask(askOf("master", "k-one", "Which one is first?", "opt-a", "opt-b"))
			w.agentOn("coder", "idle", "", "anthropic")
			second := w.Ask(askOf("coder", "k-two", "Which one is second?", "opt-c", "opt-d")) // an agent has one open ask
			s := w.Launch(cols, refRows)
			s.Settle(300*time.Millisecond, 5*time.Second)
			chatKeys(t, s)
			awaitChatRow(t, s, "1 of 2")
			mark := w.LastCmdID()
			toCard(t, s, "Which one is first?")
			s.Press(KeyEnter)
			s.Press(KeyEnter)
			answered(t, w, s, first, "Enter twice")
			awaitChatRow(t, s, "Which one is second?")
			time.Sleep(armed)
			s.Press(KeyEnter)
			time.Sleep(time.Second)
			if a := w.AskAnswers(second); len(a) != 0 || len(w.SentBy(mark)) != 1 {
				t.Fatalf("Enter went on to the next question: %v, %d entries sent", a, len(w.SentBy(mark)))
			}
			toCard(t, s, "Which one is second?")
			s.Press(KeyEnter)
			answered(t, w, s, second, "its own ↓, then Enter")
		})
	}
}

// TestCs3Later: Later sends nothing, shows the next thing and gives the keyboard to
// the input, so Enter again, even much later, presses nothing; after the last it
// comes back to the first. With one thing it folds the card.
func TestCs3Later(t *testing.T) {
	req := forPR(t, "cs3")
	for _, cols := range []int{overCols, refCols} {
		t.Run(fmt.Sprint(cols), func(t *testing.T) {
			w := chatWorld(t, req)
			id := w.Ask(askOf("master", "k-one", "Which one is first?", "opt-a", "opt-b"))
			apart()
			w.reportNeeds("master", "k-report: the state", bus.NeedsRead)
			s := w.Launch(cols, refRows)
			s.Settle(300*time.Millisecond, 5*time.Second)
			chatKeys(t, s)
			mark := w.LastCmdID()
			toCard(t, s, "Which one is first?")
			for range 4 {
				s.Press(KeyDown) // opt-b, own words, Later
			}
			s.Press(KeyEnter)
			s.Until(5*time.Second, "Later shows the next thing", func() bool {
				_, _, next := buttonAt(s, "I have read it")
				_, _, old := buttonAt(s, "opt-a")
				return next && !old
			})
			awaitChatRow(t, s, "2 of 2")
			time.Sleep(armed) // and nothing pressed before Enter, which would move the keyboard
			s.Press(KeyEnter)
			time.Sleep(armed)
			if _, _, still := buttonAt(s, "I have read it"); !still {
				t.Fatalf("Enter after Later pressed the next card's button\n%s", chatAll(s))
			}
			nothingSent(t, w, s, mark, "Later, then Enter", id)
			typesIn(t, s, "after Later")
			s.Press(KeyDown)
			s.Press(KeyRight)
			s.Press(KeyEnter)
			awaitChatRow(t, s, "opt-a") // the first again
			nothingSent(t, w, s, mark, "Later", id)
			if _, _, err := w.Bus.Answer(bgCtx(), id, "q1", person, "opt-a", ""); err != nil { // elsewhere
				t.Fatal(err)
			}
			s.Until(10*time.Second, "one thing is left", func() bool {
				_, _, ok := buttonAt(s, "I have read it")
				_, more := chatRowWith(s, " of 2")
				return ok && !more
			})
			time.Sleep(armed)
			s.Press(KeyDown)
			s.Press(KeyRight)
			s.Press(KeyEnter)
			s.Until(3*time.Second, "with one thing Later folds the card", func() bool {
				_, _, open := buttonAt(s, "I have read it")
				return !open && foldedRe.MatchString(chatAll(s))
			})
			typesIn(t, s, "the card folded")
		})
	}
}

// TestCs3EscAndTheFold: Esc on the card gives the input the keyboard and keeps the
// card; Esc in the input folds it, in amber; a folded card stays folded when
// another thing comes, its count grown; Esc then leaves the chat as it does with no
// card; ↓ unfolds it, and so does opening the chat again. Nothing is sent.
func TestCs3EscAndTheFold(t *testing.T) {
	req := forPR(t, "cs3")
	for _, cols := range []int{overCols, refCols} {
		t.Run(fmt.Sprint(cols), func(t *testing.T) {
			w := chatWorld(t, req)
			id := w.Ask(askOf("master", "k-one", "Which one is first?", "opt-a", "opt-b"))
			s := w.Launch(cols, refRows)
			s.Settle(300*time.Millisecond, 5*time.Second)
			chatKeys(t, s)
			mark := w.LastCmdID()
			esc := func() { time.Sleep(armed); s.Press(KeyEsc) } // never the second of a pair
			toCard(t, s, "Which one is first?")
			esc()
			typesIn(t, s, "Esc on the card")
			awaitChatRow(t, s, "opt-a")
			folded := func(n string) bool {
				m := foldedRe.FindStringSubmatch(chatAll(s))
				_, open := chatRowWith(s, "opt-a")
				return !open && m != nil && m[1] == n
			}
			esc()
			s.Until(3*time.Second, "Esc in the input folds the card", func() bool { return folded("1") })
			w.reportNeeds("master", "k-report: the state", bus.NeedsRead)
			s.Until(10*time.Second, "another thing makes the count grow, still folded", func() bool { return folded("2") })
			r := awaitChatRow(t, s, "2 things")
			if h := Hue(s.Fg(r.X, r.Y)); h != "amber" {
				t.Errorf("what waits is drawn %s, want amber", h)
			}
			typesIn(t, s, "the card folded")
			s.Press(KeyDown)
			awaitChatRow(t, s, "opt-a")
			esc() // to the input
			esc() // folds
			s.Until(3*time.Second, "folded again", func() bool { return folded("2") })
			esc()
			if cols < besideCols {
				s.Until(3*time.Second, "Esc closes the chat over the page", func() bool { return chatEdge(s) == 0 })
				opensChat(t, s)
			} else {
				s.Type("z")
				time.Sleep(500 * time.Millisecond)
				if chatEdge(s) == 0 || chatInput(s) != "" {
					t.Errorf("Esc beside the page did not give it the keyboard:\n%s", chatAll(s))
				}
				s.Press("c")
				s.Until(3*time.Second, "c closes the chat", func() bool { return chatEdge(s) == 0 })
				opensChat(t, s)
			}
			awaitChatRow(t, s, "opt-a") // unfolded
			nothingSent(t, w, s, mark, "Esc", id)
		})
	}
}

// TestCs3EscEscCloses: two Esc in a row, from the card and from the input with a
// card, close the chat and send nothing; the thing still waits.
func TestCs3EscEscCloses(t *testing.T) {
	req := forPR(t, "cs3")
	for _, cols := range []int{overCols, refCols} {
		for _, card := range []bool{true, false} {
			t.Run(fmt.Sprintf("%d, from the card %v", cols, card), func(t *testing.T) {
				w := chatWorld(t, req)
				id := w.Ask(askOf("master", "k-one", "Which one is first?", "opt-a", "opt-b"))
				s := w.Launch(cols, refRows)
				s.Settle(300*time.Millisecond, 5*time.Second)
				chatKeys(t, s)
				mark := w.LastCmdID()
				awaitChatRow(t, s, "opt-a")
				if card {
					toCard(t, s, "Which one is first?")
				}
				for range 2 {
					if _, err := s.pty.Write([]byte(KeyEsc)); err != nil {
						t.Fatal(err)
					}
					time.Sleep(150 * time.Millisecond)
				}
				s.Until(3*time.Second, "Esc Esc closes the chat", func() bool { return chatEdge(s) == 0 })
				nothingSent(t, w, s, mark, "Esc Esc", id)
				opensChat(t, s)
				awaitChatRow(t, s, "opt-a")
			})
		}
	}
}

// TestCs3NeverByAccident: Enter joined to an Esc, in a paste the terminal marks, on
// a card just come, or on one the terminal does not draw whole, answers nothing. A
// paste that is not marked is told by the 50 ms between two keys, which a loaded
// host stretches: the code's own tests hold it, with a clock of theirs.
func TestCs3NeverByAccident(t *testing.T) {
	req := forPR(t, "cs3")
	setup := func(t *testing.T, cols int) (*World, *Screen, string, string) {
		w := chatWorld(t, req)
		id := w.Ask(askOf("master", "k-one", "Which one is first?", "opt-a", "opt-b"))
		s := w.Launch(cols, refRows)
		s.Settle(300*time.Millisecond, 5*time.Second)
		chatKeys(t, s)
		mark := w.LastCmdID()
		toCard(t, s, "Which one is first?")
		return w, s, id, mark
	}
	for name, typed := range map[string]string{
		"esc and Enter in one write": KeyEsc + KeyEnter,
		"a marked paste":             "\x1b[200~" + KeyEnter + "\x1b[201~",
	} {
		t.Run(name, func(t *testing.T) {
			w, s, id, mark := setup(t, overCols)
			s.Type(typed)
			nothingSent(t, w, s, mark, name, id)
		})
	}
	t.Run("a small terminal", func(t *testing.T) {
		w, s, id, mark := setup(t, overCols)
		resize(t, s, overCols, 3)
		s.Press(KeyEnter)
		nothingSent(t, w, s, mark, "Enter on 3 rows", id)
		resize(t, s, overCols, refRows)
		nothingSent(t, w, s, mark, "the terminal large again", id)
	})
	t.Run("a card just come", func(t *testing.T) {
		w, s, first, mark := setup(t, overCols)
		d := askOf("master", "k-two", "Which one is second?", "opt-c", "opt-d")
		d.Questions[0].ID = "q2"
		second, _, err := w.Bus.Ask(bgCtx(), d, first)
		if err != nil {
			t.Fatal(err)
		}
		s.Until(10*time.Second, "the second replaces the first", func() bool { _, ok := chatRowWith(s, "opt-c"); return ok })
		if _, err := s.pty.Write([]byte(KeyDown)); err != nil {
			t.Fatal(err)
		}
		time.Sleep(100 * time.Millisecond)
		if _, err := s.pty.Write([]byte(KeyEnter)); err != nil {
			t.Fatal(err)
		}
		nothingSent(t, w, s, mark, "↓ and Enter within 500 ms of the card", first, second)
	})
	t.Run("a click on a card just come", func(t *testing.T) {
		w, s, first, mark := setup(t, overCols)
		d := askOf("master", "k-two", "Which one is second?", "opt-c", "opt-d")
		d.Questions[0].ID = "q2"
		second, _, err := w.Bus.Ask(bgCtx(), d, first)
		if err != nil {
			t.Fatal(err)
		}
		s.Until(10*time.Second, "the second replaces the first", func() bool { _, _, ok := buttonAt(s, "opt-c"); return ok })
		clickButton(t, s, "opt-c")
		nothingSent(t, w, s, mark, "a click within 500 ms of the card", first, second)
		clickButton(t, s, "opt-c") // now it has been there long enough
		answered(t, w, s, second, "a click later")
	})
}

// TestCs3ACardThatChanges: a question answered elsewhere while its card has the
// keyboard gives it back to the input; Enter then answers nothing, though another
// question has taken its place.
func TestCs3ACardThatChanges(t *testing.T) {
	req := forPR(t, "cs3")
	for _, cols := range []int{overCols, refCols} {
		t.Run(fmt.Sprint(cols), func(t *testing.T) {
			w := chatWorld(t, req)
			first := w.Ask(askOf("master", "k-one", "Which one is first?", "opt-a", "opt-b"))
			w.agentOn("coder", "idle", "", "anthropic")
			second := w.Ask(askOf("coder", "k-two", "Which one is second?", "opt-c", "opt-d")) // an agent has one open ask
			s := w.Launch(cols, refRows)
			s.Settle(300*time.Millisecond, 5*time.Second)
			chatKeys(t, s)
			toCard(t, s, "Which one is first?")
			if _, _, err := w.Bus.Answer(bgCtx(), first, "q1", person, "opt-b", ""); err != nil {
				t.Fatal(err)
			}
			mark := w.LastCmdID()
			s.Until(10*time.Second, "the second takes its place", func() bool { _, ok := chatRowWith(s, "opt-c"); return ok })
			time.Sleep(armed)
			s.Press(KeyEnter)
			nothingSent(t, w, s, mark, "Enter after the card changed", second)
			typesIn(t, s, "the card changed")
		})
	}
}

// TestCs3TheChatOfAnotherAgent shows that agent's own open question only: no
// merge, no report, no question of another agent, and no count of them.
func TestCs3TheChatOfAnotherAgent(t *testing.T) {
	w := chatWorld(t, forPR(t, "cs3"))
	w.agentOn("coder", "idle", "", "anthropic")
	apart()
	w.Ask(askOf("master", "k-master", "Which one for master?", "opt-m", "opt-n"))
	w.MergeQueue(mergeItem(101, "A first one", "someone/first", true))
	w.reportNeeds("coder", "k-report: of coder", bus.NeedsAnswer)
	w.Ask(askOf("coder", "k-one", "Which one is first?", "opt-a", "opt-b"))
	s := w.Launch(overCols, refRows)
	s.Settle(300*time.Millisecond, 5*time.Second)
	chatKeys(t, s)
	awaitChatRow(t, s, "1 of 4")
	s.Press("\x01") // Ctrl+A: the agent selector
	s.Type("coder")
	time.Sleep(200 * time.Millisecond)
	s.Press(KeyEnter)
	s.Until(5*time.Second, "the chat is with coder", func() bool { return strings.Contains(chatAll(s), "@coder") })
	awaitChatRow(t, s, "Which one is first?")
	s.Settle(300*time.Millisecond, 3*time.Second)
	if text := chatAll(s); strings.Contains(text, "Which one for master?") || strings.Contains(text, "PR #101") || strings.Contains(text, "Reply") || regexp.MustCompile(`\d of \d`).MatchString(text) {
		t.Errorf("coder's chat asks, or counts, what is not coder's question\n%s", text)
	}
}

// TestCs3ADraftIsKept: with a text in the input ↓ is the text's; Shift+Tab goes
// to the card, and the text is there after.
func TestCs3ADraftIsKept(t *testing.T) {
	w := chatWorld(t, forPR(t, "cs3"))
	id := w.Ask(askOf("master", "k-one", "Which one is first?", "opt-a", "opt-b"))
	s := w.Launch(overCols, refRows)
	s.Settle(300*time.Millisecond, 5*time.Second)
	chatKeys(t, s)
	awaitChatRow(t, s, "opt-a")
	mark := w.LastCmdID()
	s.Type("my draft")
	time.Sleep(armed)
	s.Press(KeyDown)
	s.Press("2")
	s.Until(3*time.Second, "↓ with a text leaves the keyboard in the input", func() bool { return chatInput(s) == "my draft2" })
	s.Press("\x7f")
	s.Press(KeyShiftTab)
	time.Sleep(300 * time.Millisecond)
	s.Press("2")
	time.Sleep(300 * time.Millisecond)
	if got := chatInput(s); got != "my draft" {
		t.Fatalf("Shift+Tab, 2: the input reads %q, want the draft alone", got)
	}
	nothingSent(t, w, s, mark, "Shift+Tab and a digit", id)
	s.Press(KeyEnter)
	if got := answered(t, w, s, id, "Enter on the card"); !strings.Contains(got, `"opt-b"`) {
		t.Errorf("the answer is %s, want opt-b", got)
	}
	if got := chatInput(s); got != "my draft" {
		t.Errorf("after the answer the input reads %q, want the draft", got)
	}
}

// TestCs3TabAndLetters: Tab goes from the input to the messages, the card and the
// input again; a letter typed on the card is in the input.
func TestCs3TabAndLetters(t *testing.T) {
	w := chatWorld(t, forPR(t, "cs3"))
	id := w.Ask(askOf("master", "k-one", "Which one is first?", "opt-a", "opt-b"))
	w.toPerson("master", "a-message")
	s := w.Launch(overCols, refRows)
	s.Settle(300*time.Millisecond, 5*time.Second)
	chatKeys(t, s)
	awaitChatRow(t, s, "opt-a")
	mark := w.LastCmdID()
	restA, restB := looks(s, "opt-a"), looks(s, "opt-b")
	marks := func(a, b bool) bool { return (looks(s, "opt-a") != restA) == a && (looks(s, "opt-b") != restB) == b }
	s.Press(KeyTab)
	s.Until(3*time.Second, "Tab goes to the messages", func() bool { r, ok := chatRowWith(s, "a-message"); return ok && s.selected(r) })
	if !marks(false, false) {
		t.Errorf("the messages have the keyboard, and a button changed\n%s", chatAll(s))
	}
	time.Sleep(200 * time.Millisecond)
	s.Press(KeyTab)
	s.Until(3*time.Second, "Tab goes to the card", func() bool { r, _ := chatRowWith(s, "a-message"); return !s.selected(r) })
	s.Until(3*time.Second, "opt-a is marked, which it was not with the keyboard elsewhere", func() bool { return marks(true, false) })
	s.Press("2")
	s.Until(3*time.Second, "the card has the digits: opt-b alone is marked", func() bool { return marks(false, true) && chatInput(s) == "" })
	time.Sleep(200 * time.Millisecond)
	s.Press(KeyTab)
	time.Sleep(200 * time.Millisecond)
	typesIn(t, s, "Tab from the card")
	if !marks(false, false) {
		t.Errorf("the input has the keyboard, and a button is marked too\n%s", chatAll(s))
	}
	for _, letter := range []string{"y", "o"} {
		s.Press(KeyDown)
		time.Sleep(200 * time.Millisecond)
		s.Press(letter)
		s.Until(3*time.Second, "the letter "+letter+" is in the input", func() bool { return chatInput(s) == letter })
		s.Press("\x7f")
	}
	nothingSent(t, w, s, mark, "Tab and letters", id)
}

// TestCs3TheButtonsAct: each button of a card without options does what it says,
// by a click; "I have read it" is the only one that ends its card.
func TestCs3TheButtonsAct(t *testing.T) {
	req := forPR(t, "cs3")
	t.Run("I have read it", func(t *testing.T) {
		w := chatWorld(t, req)
		w.reportNeeds("master", "k-report: the state", bus.NeedsRead)
		s := w.Launch(refCols, refRows)
		s.Settle(300*time.Millisecond, 5*time.Second)
		wantEnvelope(t, s, "a report", "✉ 1")
		opensChat(t, s)
		awaitChatRow(t, s, "I have read it")
		time.Sleep(armed)
		clickButton(t, s, "I have read it")
		wantEnvelope(t, s, "read", "")
		s.Until(5*time.Second, "its card is gone", func() bool { _, _, ok := buttonAt(s, "Later"); return !ok })
		said := func(s *Screen, where string) {
			t.Helper()
			r := awaitChatRow(t, s, "✓ You read master's report") // what the person did, and that alone, leaves a line (§4.8)
			if r.Text != "✓ You read master's report" || !atRight(s, r) || sign(s, r.Y) != "┃" || strings.Contains(chatAll(s), "resolved") {
				t.Errorf("%s: want the line at the right, signed ┃, and no outcome on the report: %+v\n%s", where, r, chatAll(s))
			}
		}
		said(s, "read")
		time.Sleep(time.Second) // the local file is written
		s.close()
		s = w.Launch(refCols, refRows)
		s.Settle(300*time.Millisecond, 5*time.Second)
		if chatEdge(s) == 0 {
			opensChat(t, s)
		}
		said(s, "after a restart")
	})
	t.Run("read, then unread again in Activity", func(t *testing.T) {
		w := chatWorld(t, req)
		w.reportNeeds("master", "k-report: the state", bus.NeedsRead)
		s := w.Launch(refCols, refRows)
		s.Settle(300*time.Millisecond, 5*time.Second)
		s.Press("3")
		opensChat(t, s)
		awaitChatRow(t, s, "I have read it")
		time.Sleep(armed)
		clickButton(t, s, "I have read it")
		awaitChatRow(t, s, "✓ You read master's report")
		wantEnvelope(t, s, "read", "")
		at := slices.IndexFunc(s.FindAll("k-report"), func(p [2]int) bool { return p[0] < chatEdge(s) })
		if at < 0 {
			t.Fatalf("Activity has no line for the report\n%s", s.Text())
		}
		p := s.FindAll("k-report")[at]
		s.Click(p[0], p[1])
		s.Settle(300*time.Millisecond, 3*time.Second)
		s.Press("m")
		wantEnvelope(t, s, "unread again", "✉ 1")
		s.Until(5*time.Second, "the line went, the card is back", func() bool {
			_, _, card := buttonAt(s, "I have read it")
			_, line := chatRowWith(s, "You read")
			return card && !line
		})
	})
	t.Run("Reply", func(t *testing.T) {
		w := chatWorld(t, req)
		w.reportNeeds("master", "k-report: which one", bus.NeedsAnswer)
		s := w.Launch(overCols, refRows)
		s.Settle(300*time.Millisecond, 5*time.Second)
		chatKeys(t, s)
		mark := w.LastCmdID()
		toCard(t, s, "k-report")
		s.Press(KeyEnter)
		time.Sleep(300 * time.Millisecond)
		s.Type("zz")
		s.Until(3*time.Second, "Reply gives the input the keyboard", func() bool {
			return strings.Contains(s.textIn(Rect{chatEdge(s), chatInputY(s), s.cols - 1, s.rows - 1}), "zz")
		})
		nothingSent(t, w, s, mark, "Reply")
	})
	t.Run("In my own words", func(t *testing.T) {
		w := chatWorld(t, req)
		id := w.Ask(askOf("master", "k-one", "What is its name?", "opt-a", "opt-b"))
		s := w.Launch(overCols, refRows)
		s.Settle(300*time.Millisecond, 5*time.Second)
		chatKeys(t, s)
		awaitChatRow(t, s, "In my own words")
		time.Sleep(armed)
		clickButton(t, s, "In my own words")
		s.Settle(300*time.Millisecond, 3*time.Second)
		s.Type("own-words-x")
		s.Settle(500*time.Millisecond, 3*time.Second)
		s.Press("\x13")
		if got := answered(t, w, s, id, "own words"); !strings.Contains(got, "own-words-x") {
			t.Errorf("the answer is %s, want the words typed", got)
		}
	})
	t.Run("an option", func(t *testing.T) {
		w := chatWorld(t, req)
		id := w.Ask(askOf("master", "k-one", "Which one is first?", "opt-a", "opt-b"))
		s := w.Launch(refCols, refRows)
		s.Settle(300*time.Millisecond, 5*time.Second)
		opensChat(t, s)
		awaitChatRow(t, s, "opt-b")
		time.Sleep(armed)
		clickButton(t, s, "opt-b")
		if got := answered(t, w, s, id, "a click"); !strings.Contains(got, `"opt-b"`) {
			t.Errorf("the answer is %s, want opt-b", got)
		}
	})
}

// TestCs3AnotherAgentsReport: a report of another agent that waits is whole in
// master's messages, and starts with that agent's name.
func TestCs3AnotherAgentsReport(t *testing.T) {
	w := chatWorld(t, forPR(t, "cs3"))
	w.agentOn("coder", "idle", "", "anthropic")
	apart()
	w.reportNeeds("coder", "k-report: which one\nsecond-line", bus.NeedsAnswer)
	s := w.Launch(refCols, refRows)
	s.Settle(300*time.Millisecond, 5*time.Second)
	opensChat(t, s)
	awaitChatRow(t, s, "second-line")
	r := awaitChatRow(t, s, "k-report: which one") // the messages are over the card
	if !strings.HasPrefix(r.Text, "coder ") || strings.Contains(chatAll(s), "REPORT") {
		t.Errorf("the report of coder reads %q\n%s", r.Text, chatAll(s))
	}
}

// TestCs3AWindowOverThePage: while a question's window is open over the page, the
// chat's card takes no key and no click.
func TestCs3AWindowOverThePage(t *testing.T) {
	w := besideWorld(t)
	forPR(t, "cs3")
	w.Card("q-card", "coder5", "working", time.Hour)
	d := askOf("coder5", "q-card", "Which way now?", "opt-a", "opt-b")
	d.Task = "q-card"
	id := w.Ask(d)
	s := w.Launch(refCols, refRows)
	s.Until(10*time.Second, "the question waits", func() bool { l, _ := readYou(s); return l.N == 1 })
	mark := w.LastCmdID()
	opensChat(t, s)
	area := areaOf(t, s)
	awaitChatRow(t, s, "opt-b")
	l, _ := readYou(s)
	s.Click(l.Entries[0].X+3, l.Y) // its card
	s.Press(KeyEnter)
	s.Until(5*time.Second, "its window is open", func() bool { return strings.Contains(area.windowText(s), "opt-a") })
	time.Sleep(armed)
	clickButton(t, s, "opt-b")
	nothingSent(t, w, s, mark, "a click on the chat's card under a window", id)
}

// TestCs3Room: a card higher than its place leaves the messages 4 rows, and its
// options scroll with the selection; without room for it, it is folded.
func TestCs3Room(t *testing.T) {
	w := chatWorld(t, forPR(t, "cs3"))
	d := askOf("master", "k-one", "Which one is first?", "opt-01", "opt-02", "opt-03", "opt-04", "opt-05", "opt-06")
	for i := range d.Questions[0].Options {
		d.Questions[0].Options[i].Description = "a line about it"
	}
	id := w.Ask(d)
	for i := range 6 {
		w.toPerson("master", fmt.Sprintf("message-%d", i))
	}
	s := w.Launch(overCols, 26)
	s.Settle(300*time.Millisecond, 5*time.Second)
	chatKeys(t, s)
	q := awaitChatRow(t, s, "Which one is first?")
	_, top, _ := messagesAt(s)
	if strings.Contains(s.Line(top+1), "────") {
		top++ // the rule under the header
	}
	if q.Y-top-1 < 4 {
		t.Errorf("the messages have %d rows over the card, want 4 at least\n%s", q.Y-top-1, chatAll(s))
	}
	mark := w.LastCmdID()
	time.Sleep(armed)
	s.Press(KeyDown)
	for _, o := range []string{"opt-02", "opt-03", "opt-04", "opt-05", "opt-06", "In my own words", "Later"} {
		s.Press(KeyDown)
		s.Until(3*time.Second, "the selected one is on screen: "+o, func() bool { _, _, ok := buttonAt(s, o); return ok })
	}
	s.Press(KeyEsc)
	folded, rows := false, 26
	for rows > 16 && !folded {
		rows-- // at the height where its question, a fact and a button no longer fit
		resize(t, s, overCols, rows)
		folded = foldedRe.MatchString(chatAll(s))
	}
	if !folded {
		t.Fatalf("a card without room is not folded\n%s", s.Text())
	}
	resize(t, s, overCols, rows-2) // nor with the keyboard, when the hints take fewer rows
	time.Sleep(armed)
	s.Press(KeyDown)
	s.Until(5*time.Second, "↓ then opens the question's page", func() bool { return chatEdge(s) == 0 && strings.Contains(s.Text(), "Which one is first?") })
	nothingSent(t, w, s, mark, "a card without room", id)
}
