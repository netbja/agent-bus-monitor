package busmon

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/redis/go-redis/v9"
)

// The chat, simpler to read (2026-12-31-busmon-chat-simple-design.md): what its
// tests read of the pane.

// chatWorld is a world with no popup over the chat, where what a test sends first
// is out of the millisecond of the world's own entries (apart).
func chatWorld(t *testing.T, isRequired bool) *World {
	t.Helper()
	w := NewWorld(t, isRequired)
	w.Set("waiting.popup_after", `"0"`)
	apart()
	return w
}

// chatRow is one row of the chat's messages, without the pane's frame, the bar beside
// what is selected and the sign at its end (sign).
type chatRow struct {
	Y, X int    // where Text starts on the screen
	End  int    // the cell after its last
	Text string // trimmed
}

// messagesAt is the end of the chat's header, its ✕ at the pane's right: the
// messages are under it. What else the header says changes with what is selected.
func messagesAt(s *Screen) (x, y int, ok bool) {
	for y := range s.rows {
		l := s.Line(y)
		if at := strings.LastIndex(l, "✕"); at >= 0 && s.cols-cellCol(l, at) <= 8 {
			return cellCol(l, at), y, true
		}
	}
	return 0, 0, false
}

// chatEdge is the chat's left column, 0 when none is open.
func chatEdge(s *Screen) int {
	x, y, ok := messagesAt(s)
	if !ok {
		return 0
	}
	if chatFrameless(s) {
		return areaLeft(s, x, y)
	}
	for x--; x > 0; x-- {
		if c := s.Cell(x, y-1); c != nil && c.Content == "╭" { // the header has bars of its own
			return x
		}
	}
	return 0
}

// chatInputY is the row of the chat's input, 0 when none is drawn.
func chatInputY(s *Screen) int {
	left := chatEdge(s)
	for y := s.rows - 1; y > 0 && left > 0; y-- {
		if r := []rune(s.Line(y)); len(r) > left && strings.Contains(string(r[left:]), "❯") {
			return y
		}
	}
	return 0
}

// chatAll is the open chat's text, its header with it.
func chatAll(s *Screen) string {
	left := chatEdge(s)
	if left == 0 {
		return ""
	}
	return s.textIn(Rect{left, 0, s.cols - 1, s.rows - 1})
}

// chatRows are the pane's rows between its header and its input, without the blank
// ones, the rules and the half rows of a background.
func chatRows(s *Screen) []chatRow {
	left, in := chatEdge(s), chatInputY(s)
	_, top, ok := messagesAt(s)
	if left <= 0 || !ok {
		return nil
	}
	var out []chatRow
	for y := top + 1; y < in; y++ {
		r := []rune(s.Line(y))
		a, b := min(left, len(r)), len(r)
		edge := func(c rune) bool { return strings.ContainsRune(" │┃‹▌▍▎█▐▲▼▄▀", c) }
		for a < b && edge(r[a]) {
			a++
		}
		for b > a && edge(r[b-1]) {
			b--
		}
		if strings.Trim(string(r[a:b]), "─") != "" {
			out = append(out, chatRow{Y: y, X: a, End: b, Text: string(r[a:b])})
		}
	}
	return out
}

// chatRowWith is the first row with needle, ok false when the chat has none.
func chatRowWith(s *Screen, needle string) (chatRow, bool) {
	for _, r := range chatRows(s) {
		if strings.Contains(r.Text, needle) {
			return r, true
		}
	}
	return chatRow{}, false
}

// awaitChatRow waits for the row with needle.
func awaitChatRow(t *testing.T, s *Screen, needle string) chatRow {
	t.Helper()
	var r chatRow
	s.Until(10*time.Second, fmt.Sprintf("the chat shows %q", needle), func() bool { var ok bool; r, ok = chatRowWith(s, needle); return ok })
	return r
}

// signCol is the last cell of a message's row: the column of the ✕ in the header. It
// comes from the pane, never from a row's text: a sign drawn elsewhere is no sign.
func signCol(s *Screen) int {
	x, _, _ := messagesAt(s)
	return x
}

// cellAt is the character at (x, y), "" for a blank.
func cellAt(s *Screen, x, y int) string {
	if c := s.Cell(x, y); c != nil {
		return strings.TrimSpace(c.Content)
	}
	return ""
}

// sign is what the last two cells of row y say of whose words it holds (§3.3): "┃"
// busmon's, "‹" the person's, "mine" a background that is not the pane's, ""
// both blank on the pane's own. Anything else is given as it is.
func sign(s *Screen, y int) string {
	last := signCol(s)
	a, b := cellAt(s, last-1, y), cellAt(s, last, y)
	pane := hexOf(s.Bg(chatEdge(s)+1, y)) // the pane's margin: no row's text or background is there
	bgA, bgB := hexOf(s.Bg(last-1, y)), hexOf(s.Bg(last, y))
	switch {
	case a == "" && bgA == pane && bgB == pane:
		return b
	case b == "" && bgA == bgB && bgA != pane: // a word of theirs may reach the last but one
		return "mine"
	}
	return fmt.Sprintf("%q on %s, %q on %s", a, bgA, b, bgB)
}

// atRight is whether r is on the person's side: it starts past a fifth of the pane (a
// block has 78 % of it at most) and its last cells are signed.
func atRight(s *Screen, r chatRow) bool {
	return r.X-chatEdge(s) >= (s.cols-chatEdge(s))/5 && sign(s, r.Y) != ""
}

// atLeft is whether r starts at the pane's left edge.
func atLeft(s *Screen, r chatRow) bool { return r.X-chatEdge(s) <= 5 }

// cmdAt writes a cmd entry as it was sent at a time past, in the order of the
// calls: raw, as any agent can.
func (w *World) cmdAt(at time.Time, from, to, msg string, more map[string]any) string {
	w.t.Helper()
	v := map[string]any{"from": from, "to": to, "target": to, "type": "directive", "command": msg}
	for k, x := range more {
		v[k] = x
	}
	id, err := w.R.XAdd(bgCtx(), &redis.XAddArgs{Stream: w.Project + ":cmd", ID: fmt.Sprintf("%d-*", at.UnixMilli()), Values: v}).Result()
	if err != nil {
		w.t.Fatal(err)
	}
	return id
}

// says types text in the chat, which has the keyboard, and sends it once its end is in
// the input, and no longer as a paste. busmon reads a long text key by key, for seconds
// on a busy machine: its last words must be found nowhere else in it.
func (s *Screen) says(w *World, text string) {
	s.t.Helper()
	mark := w.LastCmdID()
	end := []rune(noSpaces(text))
	end = end[max(0, len(end)-12):]
	s.Type(text)
	s.Until(30*time.Second, "the end of the text is in the input", func() bool {
		all := chatAll(s)
		return strings.Contains(noSpaces(strings.NewReplacer("│", "", "┃", "").Replace(all)), string(end)) && !strings.Contains(all, "pasted as keys")
	})
	s.Settle(500*time.Millisecond, 5*time.Second) // a key that comes with the text is a paste's
	s.Press("\x13")
	s.Until(5*time.Second, "the message is sent", func() bool { return len(w.SentBy(mark)) == 1 })
}

// chatKeys opens master's chat and gives it the keyboard.
func chatKeys(t *testing.T, s *Screen) {
	t.Helper()
	opensChat(t, s)
	if s.cols >= besideCols {
		s.Press("i")
	}
}

// selects gives the messages the keyboard and selects the row with needle, going
// up from the newest.
func selects(t *testing.T, s *Screen, needle string) {
	t.Helper()
	time.Sleep(200 * time.Millisecond) // a Tab that comes with a text is a paste's
	s.Press(KeyTab)
	time.Sleep(300 * time.Millisecond)
	for range 12 {
		if r, ok := chatRowWith(s, needle); ok && s.selected(r) {
			return
		}
		s.Press(KeyUp)
	}
	t.Fatalf("the message %q cannot be selected:\n%s", needle, chatAll(s))
}

// selected is whether r has the bar beside the selected message.
func (s *Screen) selected(r chatRow) bool {
	for x := chatEdge(s) + 1; x < r.X; x++ {
		if c := s.Cell(x, r.Y); c != nil && strings.ContainsAny(c.Content, "┃▌▍▎") {
			return true
		}
	}
	return false
}
