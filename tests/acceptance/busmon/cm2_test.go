package busmon

import (
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/redis/go-redis/v9"

	"github.com/netbja/agent-bus-monitor/bus"
)

// cm2 (2027-01-02-chat-marks-design.md §5): the arrow to the end of the chat, and the
// line over what is new.

const keyEnd = "\x1b[F"

// ends are what may stand at the sides of the label: Nerd Font's half circles, or the
// brackets of a terminal with no colour.
const ends = `[\x{e0b6}\x{e0b4}\[\] ]*`

var (
	arrowRe = regexp.MustCompile(`^` + ends + `↓(?: (\d+) new)?` + ends + `$`)
	lineRe  = regexp.MustCompile(`^─+` + ends + `(\d+) new` + ends + `─+$`)
	lastRe  = regexp.MustCompile(`↓(?: (\d+) new)?` + ends + `$`)
)

// mark is an arrow or a line: its row, and its number, -1 without one.
type mark struct{ y, x, end, n int }

func markIn(s *Screen, re *regexp.Regexp) (m mark, ok bool) {
	for _, r := range chatRows(s) {
		if g := re.FindStringSubmatch(r.Text); g != nil && r.Y < threadEnd(s) {
			m = mark{r.Y, r.X, r.X + len([]rune(strings.TrimRight(r.Text, " "))), -1}
			if g[1] != "" {
				m.n, _ = strconv.Atoi(g[1])
			}
			return m, true
		}
	}
	return m, false
}

// arrowSays waits for the arrow with n new messages, -1 for none said.
func arrowSays(t *testing.T, s *Screen, where string, n int) (m mark) {
	t.Helper()
	s.Until(5*time.Second, fmt.Sprintf("%s: the arrow says %d", where, n), func() bool { var ok bool; m, ok = markIn(s, arrowRe); return ok && m.n == n })
	return m
}

func noArrow(t *testing.T, s *Screen, where string) {
	t.Helper()
	s.Until(5*time.Second, where+": no arrow", func() bool { _, ok := markIn(s, arrowRe); return !ok })
}

// lineSays waits until the line with n stands right above the message needle, an
// empty row on each side of it.
func lineSays(t *testing.T, s *Screen, where string, n int, needle string) {
	t.Helper()
	s.Until(5*time.Second, fmt.Sprintf("%s: the line says %d new, above %s", where, n, needle), func() bool {
		m, ok := markIn(s, lineRe)
		r, there := chatRowWith(s, needle)
		return ok && there && m.n == n && r.Y == m.y+2 && !slices.ContainsFunc(chatRows(s), func(r chatRow) bool { return r.Y == m.y-1 || r.Y == m.y+1 })
	})
}

// noLine fails when a line is in the messages, now or a moment later.
func noLine(t *testing.T, s *Screen, where string) {
	t.Helper()
	gone := func() bool { _, ok := markIn(s, lineRe); return !ok }
	s.Until(5*time.Second, where+": no line", gone)
	s.Settle(300*time.Millisecond, 2*time.Second)
	if !gone() {
		t.Fatalf("%s: a line is there\n%s", where, chatAll(s))
	}
}

// noLineAbove fails when a line is anywhere from the end to the first message: one
// over what was there before would be out of view at the end.
func noLineAbove(t *testing.T, s *Screen, where string) {
	t.Helper()
	noLine(t, s, where)
	for i := 0; !threadHas(s, "old-00"); i++ {
		if i == 12 {
			t.Fatalf("%s: the first message is not reached\n%s", where, chatAll(s))
		}
		s.Press(KeyPgUp)
		noLine(t, s, where)
	}
	s.Press(keyEnd)
	awaitChatRow(t, s, "old-59")
}

// wheel turns the wheel n times over the messages.
func wheel(s *Screen, n int, down bool) {
	_, top, _ := messagesAt(s)
	for range n {
		s.Wheel(chatEdge(s)+10, top+4, down)
	}
}

// told is master's chat with the keyboard and 60 messages in it, the last "old-59".
func told(t *testing.T, cols, rows int, set ...func(w *World)) (*World, *Screen) {
	t.Helper()
	w := chatWorld(t, forPR(t, "cm2"))
	for _, f := range set {
		f(w)
	}
	w.many("old", 60)
	s := w.Launch(cols, rows)
	s.Settle(300*time.Millisecond, 5*time.Second)
	chatKeys(t, s)
	awaitChatRow(t, s, "old-59")
	return w, s
}

// heights are the rows of the messages old-NN and new-NN on the screen.
func heights(s *Screen) map[string]int {
	out := map[string]int{}
	for _, r := range chatRows(s) {
		if regexp.MustCompile(`^(old|new)-\d\d$`).MatchString(r.Text) {
			out[r.Text] = r.Y
		}
	}
	return out
}

// stay fails when a row read before is elsewhere or gone.
func stay(t *testing.T, s *Screen, where string, was map[string]int) {
	t.Helper()
	s.Settle(300*time.Millisecond, 2*time.Second)
	now := heights(s)
	for k, y := range was {
		if got, ok := now[k]; !ok || got != y {
			t.Fatalf("%s: %s was on row %d and is on %d (%v)\n%s", where, k, y, got, ok, chatAll(s))
		}
	}
	if len(was) == 0 {
		t.Fatalf("%s: no message was read, this proves nothing", where)
	}
}

// TestCm2TheArrow: it is there when the end is not on the screen, and only then; in
// the middle of an empty row under the messages, which is there without it too: it
// moves nothing. It counts master's messages, not the person's. End and a click on it
// go to the end.
func TestCm2TheArrow(t *testing.T) {
	for _, cols := range []int{refCols, overCols, 80} {
		t.Run(fmt.Sprint(cols), func(t *testing.T) {
			w, s := told(t, cols, refRows)
			noArrow(t, s, "at the end")
			end := awaitChatRow(t, s, "old-59")
			status := awaitChatRow(t, s, "idle")
			if status.Y != end.Y+2 {
				t.Errorf("the agent's status is %d rows under the last message, want an empty row between\n%s", status.Y-end.Y, chatAll(s))
			}
			wheel(s, 1, false)
			m := arrowSays(t, s, "one turn up", -1)
			if off := (m.x + m.end) - (chatEdge(s) + s.cols); m.y != status.Y-1 || off < -6 || off > 6 {
				t.Errorf("the arrow is at %d-%d on row %d, want the middle of %d-%d on row %d\n%s", m.x, m.end, m.y, chatEdge(s), s.cols, status.Y-1, chatAll(s))
			}
			if h := tone(s.Bg(m.x+1, m.y)); h == "blue" {
				t.Errorf("the arrow is blue with nothing new")
			}
			was := heights(s)
			w.many("new", 2)
			w.cmdAt(time.Now(), person, "master", "mine from elsewhere", nil)
			w.tells("new-02")
			m = arrowSays(t, s, "three came, and one of the person's", 3)
			stay(t, s, "what came", was)
			m = arrowSays(t, s, "once all is in", 3) // it passes by 3 on its way to a wrong 4
			if h := tone(s.Bg(m.x+2, m.y)); h != "blue" {
				t.Errorf("the arrow with news is %q, want blue", h)
			}
			if n := len(regexp.MustCompile(`\d new\b`).FindAllString(chatAll(s), -1)); n != 1 {
				t.Errorf("%d places say that something is new, want the arrow alone\n%s", n, chatAll(s))
			}
			s.Click((m.x+m.end)/2, m.y)
			noArrow(t, s, "a click on it")
			awaitChatRow(t, s, "new-02")
			typesIn(t, s, "after the click")
			wheel(s, 2, false)
			arrowSays(t, s, "up again", -1)
			s.Press(keyEnd)
			noArrow(t, s, "End")
			awaitChatRow(t, s, "new-02")
		})
	}
}

// TestCm2ItsLook: square ends; round ones with the nerd icons; brackets with no colour.
// The line's label is the arrow's; its rule fades with true colour alone.
func TestCm2ItsLook(t *testing.T) {
	for _, c := range []struct {
		name, arrow, line string
		fades             bool
		set               func(w *World)
	}{
		{"square", "↓ 2 new", "─ 2 new ─", true, func(w *World) {}},
		{"nerd", "\ue0b6 ↓ 2 new \ue0b4", "─\ue0b6 2 new \ue0b4─", true, func(w *World) { w.Set("display.icons", `"nerd"`) }},
		{"16 colours", "↓ 2 new", "─ 2 new ─", false, func(w *World) { w.Extra = append(w.Extra, "TERM=xterm-16color", "COLORTERM=") }},
		{"no colour", "[ ↓ 2 new ]", "─[ 2 new ]─", false, func(w *World) { w.Extra = append(w.Extra, "NO_COLOR=1") }},
	} {
		t.Run(c.name, func(t *testing.T) {
			w, s := told(t, refCols, refRows, c.set)
			wheel(s, 1, false)
			w.many("new", 2)
			m := arrowSays(t, s, "two came", 2)
			if got := strings.TrimSpace(s.textIn(Rect{m.x, m.y, m.end - 1, m.y})); got != c.arrow {
				t.Errorf("the arrow is %q, want %q", got, c.arrow)
			}
			s.Press(keyEnd)
			lineSays(t, s, "at the end", 2, "new-00")
			l, _ := markIn(s, lineRe)
			if got := s.Line(l.y); !strings.Contains(got, c.line) {
				t.Errorf("the line is %q, want %q in it", got, c.line)
			}
			if off := (l.x + l.end) - (chatEdge(s) + s.cols); off < -6 || off > 6 || l.end-l.x < (s.cols-chatEdge(s))*3/4 {
				t.Errorf("the line is from %d to %d in %d to %d", l.x, l.end, chatEdge(s), s.cols)
			}
			mid := (l.x + l.end) / 2
			far, near := hexOf(s.Fg(l.x, l.y)), hexOf(s.Fg(mid-8, l.y))
			far2, near2 := hexOf(s.Fg(l.end-1, l.y)), hexOf(s.Fg(mid+8, l.y))
			if (far != near) != c.fades || (far2 != near2) != c.fades {
				t.Errorf("the line goes from %s by its label to %s, and from %s to %s: fades is %v", near, far, near2, far2, c.fades)
			}
		})
	}
}

// TestCm2AShortChat: where the messages have no 5 rows left, the empty row is theirs
// and the arrow is at the right of the agent's status. At the last height where it
// is, and at the first where it is not: one row apart.
func TestCm2AShortChat(t *testing.T) {
	under := map[bool]int{}
	for rows := 16; rows <= 26; rows++ {
		_, s := told(t, overCols, rows)
		wheel(s, 1, false)
		status := awaitChatRow(t, s, "idle")
		s.Until(5*time.Second, "an arrow", func() bool { return arrowOn(s, status.Y) || arrowOn(s, status.Y-1) })
		_, top, _ := messagesAt(s)
		first := top + 2 // under the header's rule
		onStatus := arrowOn(s, status.Y)
		messages := status.Y - first
		if !onStatus {
			messages--
		}
		if onStatus && messages > 5 || !onStatus && messages < 5 {
			t.Errorf("%d rows: %d rows of messages, the arrow on the status: %v\n%s", rows, messages, onStatus, chatAll(s))
		}
		if onStatus && !strings.Contains(s.textIn(Rect{signCol(s) - 4, status.Y, signCol(s), status.Y}), "↓") {
			t.Errorf("%d rows: the arrow is not at the right of the status\n%s", rows, s.Line(status.Y))
		}
		under[onStatus]++
		if onStatus {
			s.Click(signCol(s)-1, status.Y)
		} else {
			s.Press(keyEnd)
		}
		s.Until(5*time.Second, "no arrow at the end", func() bool { return !arrowOn(s, status.Y) && !arrowOn(s, status.Y-1) })
	}
	if under[true] == 0 || under[false] == 0 {
		t.Fatalf("both cases must be met: %v", under)
	}
}

// arrowOn is whether row y ends with the arrow.
func arrowOn(s *Screen, y int) bool {
	for _, r := range chatRows(s) {
		if r.Y == y {
			return lastRe.MatchString(r.Text)
		}
	}
	return false
}

// TestCm2TheLineStays: above the first message that came while the person was higher
// up; it stays when they come down, its number grows with what comes, and a letter
// typed does not remove it. What they send does, and what comes then makes none.
func TestCm2TheLineStays(t *testing.T) {
	for _, cols := range []int{refCols, 80} {
		t.Run(fmt.Sprint(cols), func(t *testing.T) {
			w, s := told(t, cols, refRows)
			w.tells("seen at the end")
			awaitChatRow(t, s, "seen at the end")
			noLine(t, s, "what comes at the end")
			wheel(s, 1, false)
			w.many("new", 2)
			arrowSays(t, s, "two came", 2)
			s.Press(keyEnd)
			lineSays(t, s, "down again", 2, "new-00")
			w.tells("new-02")
			lineSays(t, s, "one more at the end", 3, "new-00")
			s.Type("z")
			lineSays(t, s, "a letter typed", 3, "new-00")
			s.Press("\x7f")
			w.cmdAt(time.Now(), person, "master", "sent elsewhere", nil)
			awaitChatRow(t, s, "sent elsewhere")
			lineSays(t, s, "a message in their name, not from here", 3, "new-00")
			s.says(w, "my answer")
			noLine(t, s, "a message sent")
			w.tells("after it")
			awaitChatRow(t, s, "after it")
			noLine(t, s, "what comes after the message sent")
		})
	}
}

// TestCm2TheLineGoesWithADecision: an answer on the card, in their own words too, a
// report read on it, a yes to a merge, by the card or by a typed word. Not Later, and
// not Ctrl+T.
func TestCm2TheLineGoesWithADecision(t *testing.T) {
	plain := func(t *testing.T) *World { return chatWorld(t, forPR(t, "cm2")) }
	ask := func(t *testing.T) *World {
		w := plain(t)
		w.Ask(askOf("master", "k-one", "Which one?", "opt-a", "opt-b"))
		return w
	}
	read := func(t *testing.T) *World {
		w := plain(t)
		w.reportNeeds("master", "k-report: the state", bus.NeedsRead)
		return w
	}
	merge := func(guardrail ...string) func(t *testing.T) *World {
		return func(t *testing.T) *World {
			w := newApprovedWorld(t, forPR(t, "cm2"))
			it := mergeItem(101, "A first one", "someone/first", true)
			it.Guardrail = guardrail
			w.MergeQueue(it)
			return w.World
		}
	}
	for _, c := range []struct {
		name, button string
		set          func(t *testing.T) *World
		keys         []string // from the card's first button to the one pressed
		then         func(t *testing.T, s *Screen)
		stays        bool
	}{
		{"an option", "opt-a", ask, nil, nil, false},
		{"own words", "opt-a", ask, []string{KeyDown, KeyDown}, func(t *testing.T, s *Screen) {
			s.Until(5*time.Second, "the answer's window", func() bool { return strings.Contains(s.Text(), "Answer") })
			s.Settle(300*time.Millisecond, 3*time.Second)
			s.Type("own-words-x")
			s.Settle(500*time.Millisecond, 3*time.Second)
			s.Press("\x13")
		}, false},
		{"read", "I have read it", read, nil, nil, false},
		{"a merge", "Merge", merge(), nil, nil, false},
		{"a guardrail's merge", "Merge…", merge("roles.toml"), nil, func(t *testing.T, s *Screen) {
			s.WaitText(5*time.Second, asksWord(t))
			s.Type("guardrail")
			time.Sleep(200 * time.Millisecond)
			s.Press(KeyEnter)
		}, false},
		{"Later", "I have read it", read, []string{KeyRight}, nil, true},
	} {
		t.Run(c.name, func(t *testing.T) {
			w := c.set(t)
			s := w.Launch(refCols, refRows)
			s.Settle(300*time.Millisecond, 5*time.Second)
			chatKeys(t, s)
			s.Until(10*time.Second, "the card is there", func() bool { _, _, ok := buttonAt(s, c.button); return ok })
			w.many("old", 40) // more than the chat's rows
			s.Until(30*time.Second, "all are in", func() bool { _, ok := chatRowWith(s, "old-39"); return ok })
			wheel(s, 1, false)
			w.many("new", 2)
			arrowSays(t, s, "two came", 2)
			s.Press(keyEnd)
			lineSays(t, s, "down again", 2, "new-00")
			time.Sleep(armed)
			s.Press(ctrlR)
			s.Until(3*time.Second, "the card has the keyboard", func() bool { return pressed(s, c.button) })
			s.Press(ctrlT)
			s.Press(c.keys...)
			time.Sleep(armed)
			s.Press(KeyEnter)
			if c.then != nil {
				c.then(t, s)
			}
			s.Until(8*time.Second, "the card is done with", func() bool { _, _, ok := buttonAt(s, "Later"); return !ok && chatEdge(s) > 0 })
			s.Press(keyEnd)
			if c.stays {
				lineSays(t, s, c.name, 2, "new-00")
				return
			}
			awaitChatRow(t, s, "new-01")
			noLine(t, s, c.name)
		})
	}
}

// TestCm2TheLineMoves: when the person goes up again and more comes, it goes above
// the first of those, unless it is on the screen: it stays there then, and counts
// them too.
func TestCm2TheLineMoves(t *testing.T) {
	up := func(t *testing.T, n int) (*World, *Screen) {
		w, s := told(t, refCols, refRows)
		wheel(s, 1, false)
		w.many("new", n)
		arrowSays(t, s, "some came", n)
		s.Press(keyEnd)
		lineSays(t, s, "down again", n, "new-00")
		return w, s
	}
	t.Run("out of view", func(t *testing.T) {
		w, s := up(t, 2)
		for range 3 {
			s.Press(KeyPgUp)
		}
		s.Until(3*time.Second, "the line is out of view", func() bool { _, ok := markIn(s, lineRe); return !ok })
		was := heights(s)
		w.many("more", 3)
		arrowSays(t, s, "three more", 3)
		stay(t, s, "the line moves", was)
		s.Press(keyEnd)
		lineSays(t, s, "down again", 3, "more-00")
	})
	t.Run("on the screen", func(t *testing.T) {
		w, s := up(t, 6)
		wheel(s, 1, false)
		arrowSays(t, s, "up again", -1)
		lineSays(t, s, "one turn up", 6, "new-00")
		was := heights(s)
		w.many("more", 3)
		arrowSays(t, s, "three more", 3)
		stay(t, s, "the line stays", was)
		lineSays(t, s, "three more", 9, "new-00")
	})
}

// TestCm2LateHistory: a message that arrives late, older than what the person was
// shown, makes no line and is not counted, higher up and at the end; a newer one then
// starts the line and is the only one counted.
func TestCm2LateHistory(t *testing.T) {
	w, s := told(t, refCols, refRows)
	// A report has a stream of its own: its id may be older than the last messages'.
	// Its fields are bus.ReportTask's (bus/stream.go, ParseEntry).
	late := func(name, before string) {
		t.Helper()
		for _, m := range w.Cmds("0") {
			if m.Values["command"] != before {
				continue
			}
			ms, _, _ := strings.Cut(m.ID, "-")
			n, _ := strconv.ParseInt(ms, 10, 64)
			if err := w.R.XAdd(bgCtx(), &redis.XAddArgs{Stream: w.Project + ":report", ID: fmt.Sprintf("%d-0", n-1),
				Values: map[string]any{"agent": "master", "kind": "report", "message": name, "to": person}}).Err(); err != nil {
				t.Fatal(err)
			}
			s.Until(10*time.Second, name+" is in its place, over "+before, func() bool {
				a, ok := chatRowWith(s, name)
				b, ok2 := chatRowWith(s, before)
				return ok && ok2 && a.Y < b.Y
			})
			return
		}
		t.Fatalf("no message %q", before)
	}
	late("late-one", "old-50")
	noLine(t, s, "an older one at the end")
	wheel(s, 1, false)
	arrowSays(t, s, "one turn up", -1)
	late("late-two", "old-55")
	noLine(t, s, "an older one higher up")
	arrowSays(t, s, "an older one higher up", -1)
	w.tells("new-00")
	arrowSays(t, s, "a newer one", 1)
	s.Press(keyEnd)
	lineSays(t, s, "down again", 1, "new-00")
}

// TestCm2WhatCameWhileClosed: the chat opens with a line above the first message that
// came while it was closed, by itself or with busmon; none when nothing came, and
// none the first time. Opening and closing the chat does not remove it.
func TestCm2WhatCameWhileClosed(t *testing.T) {
	for _, cols := range []int{refCols, overCols} {
		t.Run(fmt.Sprint(cols), func(t *testing.T) {
			w, s := told(t, cols, refRows)
			noLineAbove(t, s, "the first time")
			closeIt := func() { t.Helper(); time.Sleep(armed); closeChat(t, s) }
			closeIt()
			chatKeys(t, s)
			noLine(t, s, "nothing came")
			closeIt()
			w.many("new", 2)
			s.Until(10*time.Second, "busmon knows them", func() bool { return strings.Contains(s.Text(), "2 new") })
			chatKeys(t, s)
			lineSays(t, s, "opened again", 2, "new-00")
			closeIt()
			chatKeys(t, s)
			lineSays(t, s, "closed and opened", 2, "new-00")
			closeIt()
			s.close()
			w.many("more", 2)
			s = w.Launch(cols, refRows)
			s.Settle(300*time.Millisecond, 5*time.Second)
			chatKeys(t, s)
			lineSays(t, s, "another busmon", 2, "more-00")
		})
	}
}

// TestCm2AnotherAgentsChat: what was there when it opened is not new; what comes while
// the person is higher up is.
func TestCm2AnotherAgentsChat(t *testing.T) {
	w := chatWorld(t, forPR(t, "cm2"))
	w.agentOn("coder", "idle", "", "anthropic")
	apart()
	coder := func(name string, n int) {
		for i := range n {
			w.cmdAt(time.Now(), "coder", person, fmt.Sprintf("%s-%02d", name, i), map[string]any{"type": "reply"})
			apart()
		}
	}
	coder("old", 60)
	s := w.Launch(refCols, refRows)
	s.Settle(300*time.Millisecond, 5*time.Second)
	chatKeys(t, s)
	s.Press("\x01") // Ctrl+A: the agent selector
	s.Type("coder")
	time.Sleep(200 * time.Millisecond)
	s.Press(KeyEnter)
	s.Until(10*time.Second, "the chat of coder", func() bool { return strings.Contains(chatAll(s), "@coder") && threadHas(s, "old-59") })
	noLineAbove(t, s, "the first time")
	wheel(s, 1, false)
	coder("new", 2)
	arrowSays(t, s, "two came", 2)
	s.Press(keyEnd)
	lineSays(t, s, "down again", 2, "new-00")
}

// TestCm2TheLineIsNoMessage: the arrows go from the message under it to the one over
// it, and a click on it selects nothing.
func TestCm2TheLineIsNoMessage(t *testing.T) {
	w, s := told(t, refCols, refRows)
	wheel(s, 1, false)
	w.many("new", 1)
	arrowSays(t, s, "one came", 1)
	s.Press(keyEnd)
	lineSays(t, s, "down again", 1, "new-00")
	l, _ := markIn(s, lineRe)
	s.Click((l.x+l.end)/2, l.y)
	noneInQuestion(t, s, "a click on the line")
	typesIn(t, s, "a click on the line")
	selects(t, s, "new-00")
	s.Press(KeyUp)
	inQuestion(t, s, "up", "old-59", "old-59", "blue")
	s.Press(KeyDown)
	inQuestion(t, s, "down", "new-00", "new-00", "blue")
	lineSays(t, s, "a message selected", 1, "new-00")
}

// TestCm2ASelectedMessageStays: at the end, a message selected or in question does not
// move when more comes: the arrow shows then. With the keyboard in the input the chat
// goes on with what comes.
func TestCm2ASelectedMessageStays(t *testing.T) {
	for _, c := range []struct {
		name string
		set  func(w *World)
		keys func(t *testing.T, s *Screen)
	}{
		{"selected", func(*World) {}, func(t *testing.T, s *Screen) { selects(t, s, "old-58") }},
		{"the card's", func(w *World) { w.reportNeeds("master", "k-report: the state", bus.NeedsRead) }, func(t *testing.T, s *Screen) {
			time.Sleep(armed)
			s.Press(ctrlR)
			inQuestion(t, s, "the card", "k-report", "k-report", "amber")
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			w, s := told(t, refCols, refRows)
			c.set(w)
			if c.name != "selected" {
				awaitChatRow(t, s, "I have read it")
				s.Press(keyEnd)
			}
			was := heights(s)
			w.tells("new-00")
			s.Until(5*time.Second, "the chat goes on", func() bool { return threadHas(s, "new-00") && heights(s)["old-59"] < was["old-59"] })
			c.keys(t, s)
			noArrow(t, s, "nothing came yet")
			was = heights(s)
			w.many("later", 3)
			arrowSays(t, s, "three came", 3)
			stay(t, s, "what came", was)
			s.Press(KeyEsc)
			s.Press(keyEnd)
			lineSays(t, s, "at the end", 3, "later-00")
			w.tells("last one")
			awaitChatRow(t, s, "last one")
			noArrow(t, s, "the chat goes on again")
		})
	}
}
