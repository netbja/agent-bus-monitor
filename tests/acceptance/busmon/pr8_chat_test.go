package busmon

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/netbja/agent-bus-monitor/bus"
)

// Round 3, PR 8: the chat (plan §1.6; §5 "PR 8"). §6 Q2 was answered A
// (busmon's own markdown renderer), Q3 A (a question panel above the input).

// openChat launches busmon and opens the chat on master with c.
func openChat(t *testing.T, w *World) *Screen {
	t.Helper()
	return openChatAt(t, w, refCols)
}

// overCols is a screen where the chat opens over the page, before uxB3 and
// after: from 151 columns it is beside it, and a question is answered in the
// card's window, not in the chat (build plan §4.3).
const overCols = 140

func openChatAt(t *testing.T, w *World, cols int) *Screen {
	t.Helper()
	s := w.Launch(cols, refRows)
	s.Settle(300*time.Millisecond, 5*time.Second)
	s.Press("c")
	s.Settle(300*time.Millisecond, 3*time.Second)
	return s
}

// besideCols is the width from which the chat is beside the page (build plan §4.3).
const besideCols = 151

// chatFrameless: beside the page the chat has no frame since uxR2, its
// background tells it apart; over the page it is a window and keeps one.
func chatFrameless(s *Screen) bool { return s.cols >= besideCols && inForce(s.t, "uxR2") }

// chatLeft is the chat window's left frame column: the last │ left of its
// "Chat" title (the Board stays drawn behind, left of it). Without a frame it
// is the first cell of the title's own background.
func chatLeft(s *Screen) int {
	x, y, ok := s.Find("Chat")
	if !ok {
		return 0
	}
	if chatFrameless(s) {
		return areaLeft(s, x, y)
	}
	for i := x - 1; i >= 0; i-- {
		if c := s.Cell(i, y); c != nil && c.Content == "│" {
			return i
		}
	}
	return 0
}

// areaLeft is the first cell of the run of (x, y)'s background on its row.
func areaLeft(s *Screen, x, y int) int {
	bg := hexOf(s.Bg(x, y))
	for x > 0 && hexOf(s.Bg(x-1, y)) == bg {
		x--
	}
	return x
}

// barsLeftOf counts │ cells between the chat window's frame and (x, y).
func barsLeftOf(s *Screen, x, y int) int {
	n := 0
	for i := chatLeft(s); i < x; i++ {
		if c := s.Cell(i, y); c != nil && c.Content == "│" {
			n++
		}
	}
	return n
}

// TestPR8NoBarBandOrBox: a master report and the person's message are drawn
// with no │ bar, no band and no box: only the window's own frame.
func TestPR8NoBarBandOrBox(t *testing.T) {
	w := NewWorld(t, forPR(t, "pr8"))
	s := openChat(t, w)
	w.ReportToPerson("master", "report-headline-x: the release is ready\n\n## Done\n- tagged")
	if _, err := w.Bus.TypedCmd(bgCtx(), person, "master", "person-line-y please go ahead"); err != nil {
		t.Fatal(err)
	}
	s.WaitText(10*time.Second, "person-line-y")
	s.WaitText(10*time.Second, "report-headline-x")
	frame := -1
	for _, needle := range []string{"person-line-y", "report-headline-x"} {
		x, y, _ := s.Find(needle)
		n := barsLeftOf(s, x, y)
		if frame < 0 {
			frame = n
		}
		most := 1 // the window's own frame
		if chatFrameless(s) {
			most = 0
		}
		if n > most {
			t.Errorf("%s has %d │ left of it: a bar is drawn besides the window's frame: %q", needle, n, s.Line(y))
		}
		for _, row := range []int{y - 1, y + 1} {
			if hasCorner(s, row, 0, s.cols) {
				// a corner on the window frame's own top/bottom row is allowed only at the window's edge
				l := strings.TrimSpace(s.Line(row))
				if !strings.HasPrefix(l, "╭") && !strings.HasPrefix(l, "╰") {
					t.Errorf("a box corner next to %s: %q", needle, s.Line(row))
				}
			}
		}
	}
	px, py, _ := s.Find("person-line-y")
	end := px + len([]rune("person-line-y please go ahead")) + 2
	_, ey, _ := s.Find("report-headline-x")
	if s.Bg(end, py) != s.Bg(end, ey) {
		t.Errorf("the person's line has a band (background %v past its text, %v on a report line)", s.Bg(end, py), s.Bg(end, ey))
	}
}

var moreLinesRe = regexp.MustCompile(`▸ (\d+) more lines`)

// longReport is a 40-line master report addressed to the person.
func longReport() string {
	var b strings.Builder
	b.WriteString("long-report-head: forty lines follow\n")
	for i := 2; i <= 40; i++ {
		fmt.Fprintf(&b, "long-line-%02d\n", i)
	}
	return b.String()
}

// shownLongLines counts long-line-NN drawn.
func shownLongLines(s *Screen) int {
	n := 0
	for i := 2; i <= 40; i++ {
		if strings.Contains(s.Text(), fmt.Sprintf("long-line-%02d", i)) {
			n++
		}
	}
	return n
}

// unreadCount is the header's envelope count, 0 when none is drawn.
func unreadCount(s *Screen) int {
	m := regexp.MustCompile(`✉ ?(\d+)`).FindStringSubmatch(s.Line(0) + " " + s.Line(1))
	if m == nil {
		return 0
	}
	n, _ := strconv.Atoi(m[1])
	return n
}

// TestPR8LongMessageFoldsAndToggles: a 40-line message shows its first
// lines and "▸ n more lines"; a click toggles it. Unfolding a report marks it
// read since drC (the person's answer of 2026-12-22); before, it did not.
func TestPR8LongMessageFoldsAndToggles(t *testing.T) {
	w := NewWorld(t, forPR(t, "pr8"))
	s := openChat(t, w)
	w.ReportToPerson("master", longReport())
	s.WaitText(10*time.Second, "long-report-head")
	m := moreLinesRe.FindStringSubmatch(s.Text())
	if m == nil {
		t.Fatalf("a 40-line message has no \"▸ n more lines\":\n%s", s.Text())
	}
	n, _ := strconv.Atoi(m[1])
	shown := shownLongLines(s)
	if shown == 0 || shown+n != 39 {
		t.Errorf("preview shows %d of the 39 lines after the head and says %d more: want them to add up", shown, n)
	}
	if strings.Contains(s.Text(), "long-line-40") {
		t.Errorf("the folded message shows its last line")
	}
	unread := unreadCount(s)
	clickHead := func() { // the chat's: master's line on the Board says it too
		t.Helper()
		left := chatLeft(s)
		for _, at := range s.FindAll("long-report-head") {
			if at[0] >= left {
				s.Click(at[0]+1, at[1])
				return
			}
		}
		t.Fatalf("the chat does not show the report's first line:\n%s", s.Text())
	}
	clickHead()
	if !s.WaitFor(3*time.Second, func(text string) bool { return strings.Contains(text, "long-line-40") || shownLongLines(s) > shown }) {
		t.Fatalf("a click did not unfold the message:\n%s", s.Text())
	}
	clickHead()
	if !s.WaitFor(3*time.Second, func(string) bool { return shownLongLines(s) == shown }) {
		t.Errorf("a second click did not fold it again")
	}
	want := unread
	if inForce(t, "drC") {
		want--
	}
	if !s.WaitFor(3*time.Second, func(string) bool { return unreadCount(s) == want }) {
		t.Errorf("after unfolding the report the unread count is %d, it was %d: want %d", unreadCount(s), unread, want)
	}
}

// TestPR8AnswerDrawnOnce: the person's answer is drawn once, under its
// question, as "↳ you hh:mm: <words>".
func TestPR8AnswerDrawnOnce(t *testing.T) {
	w := NewWorld(t, forPR(t, "pr8"))
	id := w.Ask(askDef("master", "ship-it", "Ship the release now?"))
	if _, _, err := w.Bus.Answer(bgCtx(), id, "q1", person, "yes", ""); err != nil {
		t.Fatal(err)
	}
	s := openChat(t, w)
	s.WaitText(10*time.Second, "Ship the release now?")
	if inForce(t, "cs1") { // answered on the bus, not in this busmon: said so, once, under its question
		q, a := awaitChatRow(t, s, "Ship the release now?"), awaitChatRow(t, s, notFromHere)
		if n := strings.Count(chatAll(s), notFromHere); n != 1 || a.Y <= q.Y {
			t.Errorf("%d answers are drawn, on row %d, the question on row %d: want one under it\n%s", n, a.Y, q.Y, chatAll(s))
		}
		said := 0
		for _, r := range chatRows(s) {
			if r.Y > q.Y && regexp.MustCompile(`\byes\b`).MatchString(r.Text) {
				said++
			}
		}
		if said != 1 {
			t.Errorf("the answer \"yes\" is drawn %d times under its question, want once\n%s", said, chatAll(s))
		}
		return
	}
	re := regexp.MustCompile(`↳ you \d\d:\d\d: yes`)
	if got := re.FindAllString(s.Text(), -1); len(got) != 1 {
		t.Errorf("the answer is drawn %d times as \"↳ you hh:mm: yes\", want once:\n%s", len(got), s.Text())
	}
	if strings.Contains(s.Text(), "answered") && regexp.MustCompile(`answers · \d+ answered`).MatchString(s.Text()) {
		t.Errorf("the old \"answers · n answered\" block is still drawn")
	}
	_, qy, _ := s.Find("Ship the release now?")
	_, ay, _ := s.Find("↳ you")
	if ay <= qy {
		t.Errorf("the answer (row %d) is not under its question (row %d)", ay, qy)
	}
}

// TestPR8QuestionPanelAnswersTyped: the panel above the input answers
// through the ask's answer (typed); moving its selection sends nothing.
func TestPR8QuestionPanelAnswersTyped(t *testing.T) {
	w := NewWorld(t, forPR(t, "pr8"))
	id := w.Ask(askDef("master", "pick-way", "Which way?"))
	s := openChatAt(t, w, overCols)
	s.WaitText(10*time.Second, "Which way?")
	_, py, panel := s.Find("1. yes") // the feed draws the question too, only the panel its options
	_, iy, input := s.Find("❯")
	if !panel || !input || py > iy {
		t.Errorf("the question's panel (row %d, drawn %t) is not above the input (row %d, drawn %t):\n%s", py, panel, iy, input, s.Text())
	}
	mark := w.LastCmdID()
	if inForce(t, "cs3") { // the first ↓ goes from the input to the card
		time.Sleep(armed)
		s.Press(KeyDown)
	}
	s.Press(KeyDown)
	time.Sleep(800 * time.Millisecond)
	if a := w.AskAnswers(id); len(a) != 0 {
		t.Fatalf("moving the selection answered: %v", a)
	}
	if sent := w.SentBy(mark); len(sent) != 0 {
		t.Fatalf("moving the selection sent %d entries", len(sent))
	}
	s.Press(KeyEnter)
	if !s.WaitFor(5*time.Second, func(string) bool { return len(w.AskAnswers(id)) == 1 }) {
		t.Fatalf("Enter did not answer the question")
	}
	for _, v := range w.AskAnswers(id) {
		if !strings.Contains(v, `"no"`) {
			t.Errorf("the answer is %s, want the selected option \"no\"", v)
		}
	}
	typed := false
	for _, m := range w.SentBy(mark) {
		if m.Values["type"] == "reply" && m.Values["ref"] == id && m.Values["typed"] == "yes" {
			typed = true
		}
	}
	if !typed {
		t.Errorf("no typed reply to the ask on the cmd stream")
	}
}

// TestPR8TypedProofQuestionHasNoAnswerKey: a retro question (typed proof) is
// never answered from the chat.
func TestPR8TypedProofQuestionHasNoAnswerKey(t *testing.T) {
	w := NewWorld(t, forPR(t, "pr8"))
	id := w.Ask(bus.AskDef{From: bus.RetroSender, Title: "retro-chat", Questions: []bus.AskQuestion{{
		ID: "r1", Header: "retro-chat", Question: "Keep this retro rule?",
		Options: []bus.AskOption{{Label: "yes", Recommended: true}, {Label: "no"}},
	}}})
	s := openChatAt(t, w, overCols)
	s.WaitText(10*time.Second, "Keep this retro rule?")
	mark := w.LastCmdID()
	for _, k := range []string{KeyEnter, "1", "y"} {
		s.Press(k)
	}
	time.Sleep(time.Second)
	if a := w.AskAnswers(id); len(a) != 0 {
		t.Errorf("a typed-proof question was answered from the chat: %v", a)
	}
	for _, m := range w.SentBy(mark) {
		if m.Values["ref"] == id {
			t.Errorf("a reply to the typed-proof ask was sent from the chat: %v", m.Values)
		}
	}
}
