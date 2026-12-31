package main

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/netbja/agent-bus-monitor/history"
)

// busmon-chat-ease §2: the chat says which of its two panes, the messages or
// the input, has the keyboard, with a mark, capitals and a bar's shape: read
// here from the screen's characters, so with no colour.

// paneMarks is what the screen drawn now says of the two panes: their titles,
// whether each has the heavy bar on all its rows, and the cursors in the input.
type paneMarks struct {
	thread, input       string
	threadBar, inputBar bool
	cursors             int
}

func marksOf(t *testing.T, m Model) paneMarks {
	t.Helper()
	c := m.chatState()
	if c == nil {
		t.Fatalf("no chat:\n%s", screen(m))
	}
	f, tr, ruleY, in := m.chatZones(c)
	g := m.grid()
	title := func(y int) string {
		row := g.textIn(Rect{f.X + 2, y, f.W - 4, 1})
		s := strings.Trim(row, " ─╭╮")
		if _, rest, ok := strings.Cut(row, s+" "); s != "" && (!ok || strings.Trim(rest, "─╮") != "") {
			t.Errorf("the rule does not go on after the title: %q", row)
		}
		return s
	}
	bar := func(x, y0, y1 int) bool {
		n := 0
		for y := y0; y < y1; y++ {
			if g.at(x, y).text == "┃" {
				n++
			}
		}
		if n != 0 && n != y1-y0 {
			t.Errorf("the bar at column %d is on %d of %d rows:\n%s", x, n, y1-y0, screen(m))
		}
		return n > 0
	}
	p := paneMarks{thread: title(f.Y + 2), inputBar: bar(f.X+2, in.Y, in.Y+in.H)}
	if ruleY >= 0 {
		p.input = title(in.Y - 1)
		p.threadBar = bar(f.X+1, tr.Y, tr.Y+tr.H)
	}
	for y := in.Y; y < in.Y+in.H; y++ {
		for x := in.X; x < in.X+in.W; x++ {
			if g.at(x, y).st.Reverse {
				p.cursors++
			}
		}
	}
	return p
}

var (
	marksInput = paneMarks{thread: "Messages", input: "▸ WRITE", inputBar: true, cursors: 1}
	marksPage  = paneMarks{thread: "Messages", input: "Write"}
)

func marksThread(word string) paneMarks {
	return paneMarks{thread: "▸ " + word, input: "Write", threadBar: true}
}

func wantMarks(t *testing.T, m Model, when string, want paneMarks) {
	t.Helper()
	if got := marksOf(t, m); got != want {
		t.Errorf("%s: %+v, want %+v\n%s", when, got, want, screen(m))
	}
}

// focusChatShell is coder's chat of three messages at w columns, its input
// with the keyboard and a draft in it.
func focusChatShell(t *testing.T, w int) Model {
	t.Helper()
	now, dir := time.Now(), t.TempDir()
	var es []history.Entry
	for i := range 3 {
		es = append(es, history.Entry{Stream: "cmd", ID: histID(now.Add(time.Duration(i-5) * time.Minute)),
			F: map[string]string{"from": "coder", "target": "charlie", "type": "reply", "command": fmt.Sprintf("message %d", i)}})
	}
	writeArchive(t, dir, es...)
	return typeText(t, openChat(t, chatShell(t, w, 45, &fakeWriter{}, dir), "coder"), "my draft")
}

// textCell is the first cell of text in the chat's thread.
func textCell(t *testing.T, m Model, text string) (x, y int) {
	t.Helper()
	_, tr, _, _ := m.chatZones(m.chatState())
	g := m.grid()
	for y := tr.Y; y < tr.Y+tr.H; y++ {
		l := g.textIn(Rect{tr.X, y, tr.W, 1})
		if i := strings.Index(l, text); i >= 0 {
			return tr.X + Width(l[:i]), y
		}
	}
	t.Fatalf("no %q in the thread:\n%s", text, screen(m))
	return 0, 0
}

// Each key and click that moves the keyboard moves the mark, at the widths of
// both layouts: one pane at most is marked.
func TestChatMarksThePaneWithTheKeyboard(t *testing.T) {
	for _, w := range []int{236, 151, 150, 80} {
		t.Run(fmt.Sprint(w), func(t *testing.T) {
			m := focusChatShell(t, w)
			wantMarks(t, m, "opened", marksInput)
			m = keys(t, m, kTab)
			wantMarks(t, m, "Tab", marksThread("MESSAGES"))
			if !strings.Contains(screen(m), "my draft") {
				t.Errorf("the draft is not readable from the messages:\n%s", screen(m))
			}
			m = keys(t, m, kUp)
			wantMarks(t, m, "Up", marksThread("MESSAGES"))
			m = keys(t, m, kBacktab)
			wantMarks(t, m, "Shift+Tab back", marksInput)
			m = keys(t, m, kBacktab)
			wantMarks(t, m, "Shift+Tab", marksThread("MESSAGES"))
			m = keys(t, m, kEsc)
			wantMarks(t, m, "Esc in the messages", marksInput)
			m = keys(t, m, kTab, 'x')
			wantMarks(t, m, "a letter in the messages", marksInput)
			x, y := textCell(t, m, "message 1")
			m = clickAt(t, m, x, y)
			wantMarks(t, m, "a click on a message", marksThread("MESSAGES"))
			_, _, _, in := m.chatZones(m.ui.compose)
			m = clickAt(t, m, in.X+2, in.Y)
			wantMarks(t, m, "a click in the input moves the cursor, not the keyboard (as before)", marksThread("MESSAGES"))
			m = keys(t, m, kEsc, kCtrlA)
			wantMarks(t, m, "Ctrl+A", marksThread("AGENTS"))
			m = keys(t, m, kEsc)
			wantMarks(t, m, "Esc in the agents", marksInput)
		})
	}
}

// Beside the page and without the keyboard, neither pane is marked and no
// cursor is drawn: after c opened it, after Esc, after a click on the page.
func TestChatMarksNoPaneWithTheKeyboardOnThePage(t *testing.T) {
	for _, w := range []int{236, 151} {
		m := focusChatShell(t, w)
		m = keys(t, m, kEsc)
		wantMarks(t, m, fmt.Sprint(w, ": Esc"), marksPage)
		m = keys(t, m, 'i')
		wantMarks(t, m, fmt.Sprint(w, ": i"), marksInput)
		m = clickAt(t, m, 5, m.height-3)
		wantMarks(t, m, fmt.Sprint(w, ": a click on the page"), marksPage)
		m = keys(t, m, 'c', 'c')
		wantMarks(t, m, fmt.Sprint(w, ": closed and opened by c"), marksPage)
		m = keys(t, resized(t, keys(t, m, 'i'), 150, 45), 'c')
		wantMarks(t, m, fmt.Sprint(w, ": then over the page"), marksInput)
	}
}

// An unfolded report and a held question say so; the question's bar is on its
// panel, which is what the keys move.
func TestChatMarksReportAndQuestion(t *testing.T) {
	m, _ := reviewShell(t)
	m = keys(t, m, kCtrlR)
	if m.ui.compose.focus != chatReview {
		t.Fatalf("fixture: state %v", m.ui.compose.focus)
	}
	wantMarks(t, m, "a report", marksThread("REPORT"))
	m = keys(t, m, kEsc)
	if got := marksOf(t, m); got.thread == "▸ REPORT" {
		t.Errorf("the report is left, its mark is not: %+v", got)
	}

	m = decisionChat(t, &fakeWriter{}, "my draft")
	x, y := textCell(t, m, "review lot 1")
	m = clickAt(t, m, x, y)
	if _, ok := m.chatPanelRect(m.ui.compose); !ok || m.ui.compose.focus != chatHistory {
		t.Fatal("fixture: no panel under the messages")
	}
	wantMarks(t, m, "the messages, a question's panel under them", marksThread("MESSAGES"))

	m = keys(t, decisionChat(t, &fakeWriter{}, "my draft"), kCtrlR)
	if m.ui.compose.focus != chatDecision {
		t.Fatalf("fixture: state %v", m.ui.compose.focus)
	}
	got := marksOf(t, m)
	if want := (paneMarks{thread: "▸ QUESTION", input: "Write"}); got != want {
		t.Errorf("a question: %+v, want %+v\n%s", got, want, screen(m))
	}
	r, ok := m.chatPanelRect(m.ui.compose)
	if !ok {
		t.Fatal("fixture: no panel")
	}
	for y := r.Y; y < r.Y+r.H; y++ {
		if c := m.grid().at(r.X-1, y); c.text != "┃" {
			t.Errorf("panel row %d: %q at its left, want the heavy bar\n%s", y, c.text, screen(m))
		}
	}
	m = keys(t, m, kEsc)
	wantMarks(t, m, "the question put off", marksInput)
}

// The inactive input is dim, its prompt too: with the bright one it read as
// active (what the person saw).
func TestChatInactiveInputIsDim(t *testing.T) {
	m := focusChatShell(t, 150)
	cell := func(m Model, text string) gridCell {
		_, _, _, in := m.chatZones(m.ui.compose)
		g := m.grid()
		for x := in.X - 3; x < in.X+in.W; x++ {
			if g.at(x, in.Y).text == text {
				return g.at(x, in.Y)
			}
		}
		t.Fatalf("no %q in the input:\n%s", text, screen(m))
		return gridCell{}
	}
	if d, p := cell(m, "d"), cell(m, GlyphChatPrompt); d.st.Role != RoleText || p.st.Role != RoleOK || !p.st.Bold {
		t.Errorf("active: the draft %+v, the prompt %+v", d.st, p.st)
	}
	m = keys(t, m, kTab)
	if d, p := cell(m, "d"), cell(m, GlyphChatPrompt); d.st.Role != RoleDim || p.st.Role != RoleDim || p.st.Bold {
		t.Errorf("inactive: the draft %+v, the prompt %+v, want dim", d.st, p.st)
	}
}

// A chat too short for its thread and its box keeps the messages' title, and
// the input's bar: the mark is still there.
func TestChatMarksOnAShortScreen(t *testing.T) {
	m := resized(t, focusChatShell(t, 120), 120, 11)
	if _, _, ruleY, _ := m.chatZones(m.ui.compose); ruleY >= 0 {
		t.Fatal("fixture: the box is drawn")
	}
	wantMarks(t, m, "short, the input", paneMarks{thread: "Messages", inputBar: true, cursors: 1})
	m = keys(t, m, kTab)
	wantMarks(t, m, "short, the messages", paneMarks{thread: "▸ MESSAGES"})
}

// The titles take lines already drawn: the thread, the input and the footer
// are where they were, whichever pane has the keyboard.
func TestChatTitlesTakeNoRow(t *testing.T) {
	m := focusChatShell(t, 236)
	for _, k := range []any{kTab, kBacktab} {
		f, tr, ruleY, in := m.chatZones(m.ui.compose)
		if tr.Y != f.Y+3 || in.Y != ruleY+2 || tr.X != f.X+2 || tr.W != f.W-4 {
			t.Errorf("the zones moved: frame %+v thread %+v rule %d input %+v", f, tr, ruleY, in)
		}
		m = keys(t, m, k)
	}
}

// A broadcast has no thread, so no title for one; the input is still marked.
func TestChatMarksABroadcast(t *testing.T) {
	m := chatShell(t, 150, 45, &fakeWriter{}, t.TempDir())
	m.openMessageCompose("", "")
	m.ui.compose.focus = chatCompose // the selector it opens on, closed
	wantMarks(t, m, "a broadcast", paneMarks{input: "▸ WRITE", inputBar: true, cursors: 1})
	m = keys(t, m, kCtrlA)
	wantMarks(t, m, "its agent selector", marksThread("AGENTS"))
	m = keys(t, m, kEsc)
	wantMarks(t, m, "Esc", paneMarks{input: "▸ WRITE", inputBar: true, cursors: 1})
}
