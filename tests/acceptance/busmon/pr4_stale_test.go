package busmon

import (
	"strings"
	"testing"
	"time"

	"github.com/netbja/agent-bus-monitor/bus"
)

// Round 3, PR 4: stale blockers and the inspector's two blocks (plan §1.1
// "Stale", §1.2, §3 C11, C12; §5 "PR 4"). §6 Q4 was answered A: y/n/x on a
// retro card, each opening its answer page, sent only once typed.

// TestPR4StaleMarkAt48Hours: a card blocked 49 h shows ⧗ with its age in
// red; one blocked 47 h does not.
func TestPR4StaleMarkAt48Hours(t *testing.T) {
	w := NewWorld(t, forPR(t, "pr4"))
	w.Card("stale-49h", "coder", "blocked", 49*time.Hour)
	w.Card("fresh-47h", "coder2", "blocked", 47*time.Hour)
	s := w.Launch(refCols, refRows)
	s.WaitAny(10*time.Second, "stale-49h")
	cols := Columns(t, s)
	x, y, _, ok := CardPos(s, cols, "stale-49h")
	if !ok {
		t.Fatal("no stale-49h card")
	}
	col := cols[ColumnOf(cols, x)]
	line := string([]rune(s.Line(y))[col.Left:min(col.RightEnd, len([]rune(s.Line(y))))])
	i := strings.Index(line, "⧗")
	if i < 0 {
		t.Fatalf("a card blocked 49 h has no ⧗: %q", line)
	}
	if h := Hue(s.Fg(col.Left+cellCol(line, i), y)); h != "red" {
		t.Errorf("⧗ is %s, want red", h)
	}
	_, y2, _, ok := CardPos(s, cols, "fresh-47h")
	if !ok {
		t.Fatal("no fresh-47h card")
	}
	if strings.Contains(s.Line(y2), "⧗") || strings.Contains(s.Line(y2+1), "⧗") {
		t.Errorf("a card blocked 47 h shows ⧗")
	}
}

// inspectorBlock is the lines under a heading of the Task inspector (the
// part of each row right of the heading's column), up to a blank line.
func inspectorBlock(s *Screen, heading string) (lines []string, x int, ok bool) {
	x, y, ok := s.Find(heading)
	if !ok {
		return nil, 0, false
	}
	for yy := y + 1; yy < s.rows; yy++ {
		r := []rune(s.Line(yy))
		if x >= len(r) {
			break
		}
		part := strings.TrimRight(strings.TrimSpace(strings.Trim(string(r[x:]), "│ ")), "│")
		if strings.TrimSpace(part) == "" {
			break
		}
		lines = append(lines, strings.TrimSpace(part))
	}
	return lines, x, true
}

// keysOf are the keys of "k label · k label" items (or one item a line).
func keysOf(lines []string) []string {
	var out []string
	for _, l := range lines {
		for _, item := range strings.Split(l, "·") {
			if f := strings.Fields(item); len(f) > 0 {
				out = append(out, f[0])
			}
		}
	}
	return out
}

// footer is the screen's last non-empty row.
func footer(s *Screen) string {
	for y := s.rows - 1; y >= 0; y-- {
		if l := strings.TrimSpace(s.Line(y)); l != "" {
			return l
		}
	}
	return ""
}

// TestPR4WhatToDoEqualsFooterOffers: the inspector's "What to do" lists the
// keys the footer offers for the same card; "What blocks" says why.
func TestPR4WhatToDoEqualsFooterOffers(t *testing.T) {
	w := NewWorld(t, forPR(t, "pr4"))
	w.BlockedReq("explain-me", "coder", "waits on the base")
	w.Backdate("explain-me", 60*time.Hour)
	s := w.Launch(refCols, refRows)
	s.WaitAny(10*time.Second, "explain-me")
	ClickCard(t, s, "explain-me")
	blocks, _, ok := inspectorBlock(s, "What blocks")
	if !ok || len(blocks) == 0 {
		t.Fatalf("no \"What blocks\" block:\n%s", s.Text())
	}
	if !strings.Contains(strings.Join(blocks, " "), "blocked") {
		t.Errorf("\"What blocks\" does not name the state: %q", blocks)
	}
	todo, _, ok := inspectorBlock(s, "What to do")
	if !ok || len(todo) == 0 {
		t.Fatalf("no \"What to do\" block:\n%s", s.Text())
	}
	foot := " " + footer(s) + " "
	for _, k := range keysOf(todo) {
		if !strings.Contains(foot, " "+k+" ") {
			t.Errorf("\"What to do\" offers %q, the footer does not: %q", k, foot)
		}
	}
}

// retroAsk is an open retro ask (from the retro sender, typed-proof).
func retroAsk(task string) bus.AskDef {
	return bus.AskDef{From: bus.RetroSender, Title: task, Task: task, Questions: []bus.AskQuestion{{
		ID: "r1", Header: task, Question: "Add this rule to the skill?",
		Options: []bus.AskOption{{Label: "yes", Description: "apply it", Recommended: true}, {Label: "no", Description: "drop it"}, {Label: "later", Description: "keep it queued"}},
	}}}
}

// TestPR4RetroCardOffersYNXTypedOnly: a retro ask's card offers y/n/x; y
// opens its answer page with yes selected and sends nothing until typed.
func TestPR4RetroCardOffersYNXTypedOnly(t *testing.T) {
	w := NewWorld(t, forPR(t, "pr4"))
	w.Card("retro-demo", "coder", "working", time.Hour)
	id := w.Ask(retroAsk("retro-demo"))
	s := w.Launch(refCols, refRows)
	s.WaitAny(10*time.Second, "retro-demo")
	time.Sleep(1500 * time.Millisecond)
	ClickCard(t, s, "retro-demo")
	todo, _, ok := inspectorBlock(s, "What to do")
	if !ok {
		t.Fatalf("no \"What to do\" on the retro card:\n%s", s.Text())
	}
	keys := " " + strings.Join(keysOf(todo), " ") + " "
	for _, k := range []string{"y", "n", "x"} {
		if !strings.Contains(keys, " "+k+" ") && !strings.Contains(strings.Join(todo, " "), "y/n/x") {
			t.Errorf("the retro card's \"What to do\" lacks %s: %q", k, todo)
		}
	}
	// The card shows the question already: only the answer page has the options.
	if strings.Contains(s.Text(), "drop it") {
		t.Fatalf("the card shows the options before y:\n%s", s.Text())
	}
	mark := w.LastCmdID()
	s.Press("y")
	s.WaitText(3*time.Second, "drop it")
	if !strings.Contains(s.Text(), "Add this rule to the skill?") {
		t.Errorf("the answer page does not show the question:\n%s", s.Text())
	}
	yx, yy, okY := s.Find("yes")
	nx, ny, okN := s.Find("drop it")
	if !okY || !okN {
		t.Fatalf("the answer page does not show its options:\n%s", s.Text())
	}
	if s.Bg(yx, yy) == s.Bg(nx, ny) && s.Fg(yx, yy) == s.Fg(nx, ny) {
		t.Errorf("yes is not drawn selected on the answer page (same style as another option)")
	}
	if y, n := s.Line(yy), s.Line(ny); !strings.Contains(y, "▶") || strings.Contains(n, "▶") {
		t.Errorf("the mark ▶ is not on yes alone:\n%s\n%s", y, n)
	}
	time.Sleep(1200 * time.Millisecond)
	if a := w.AskAnswers(id); len(a) != 0 {
		t.Errorf("y answered the retro before anything was typed: %v", a)
	}
	if sent := w.SentBy(mark); len(sent) != 0 {
		t.Errorf("y sent %d entries before anything was typed", len(sent))
	}
}

// TestUxB1RetroWithNoTaskIsReachedFromTheLine: a retro ask whose task has no
// record on the Board has no card. T, or a click on its entry of the For you
// line, reaches the question; Enter sends nothing, and a digit is no answer: only
// typed words would be.
func TestUxB1RetroWithNoTaskIsReachedFromTheLine(t *testing.T) {
	req := forPR(t, "uxB1")
	for _, how := range []string{"T", "click"} {
		t.Run(how, func(t *testing.T) {
			w := NewWorld(t, req)
			w.Set("waiting.popup_after", `"0"`)
			w.Card("other-card", "coder", "working", time.Hour)
			id := w.Ask(retroAsk("retro-demo"))
			s := w.Launch(refCols, refRows)
			s.Until(10*time.Second, "the retro is on the For you line", func() bool {
				l, _ := readYou(s)
				_, ok := l.entry("retro-demo")
				return ok && l.N == 1
			})
			if _, _, col, ok := CardPos(s, Columns(t, s), "retro-demo"); ok {
				t.Errorf("an ask whose task has no record has a card, in %s", col)
			}
			if strings.Contains(s.Text(), "Add this rule to the skill?") {
				t.Fatalf("setup: the question is on screen before it is opened:\n%s", s.Text())
			}
			mark := w.LastCmdID()
			if how == "T" {
				s.Press("T")
			} else {
				clickEntry(t, s, "retro-demo")
			}
			s.WaitText(5*time.Second, "Add this rule to the skill?")
			s.Press(KeyEnter, KeyEnter)
			nothingSent(t, w, s, mark, "Enter on a retro question", id)
			// Over the page the chat has the keyboard: a digit there is words to
			// master, as before, and never the retro's answer.
			s.Press("1", KeyEnter, KeyEnter)
			time.Sleep(time.Second)
			if a := w.AskAnswers(id); len(a) != 0 {
				t.Errorf("a digit and Enter answered the retro: %v", a)
			}
			for _, m := range w.SentBy(mark) {
				if m.Values["type"] == "reply" || m.Values["ref"] == id {
					t.Errorf("a digit and Enter sent a reply to the retro: %v", m.Values)
				}
			}
		})
	}
}

// TestPR4TerminalRetroPromptSendsNothing: a retro prompt seen only in a
// terminal reads "y/n/x in the terminal · t go there", and y sends nothing.
func TestPR4TerminalRetroPromptSendsNothing(t *testing.T) {
	w := NewWorld(t, forPR(t, "pr4"))
	w.Accepted("retro-term", "coder")
	w.PromptSeen("coder", "waiting", "retro prompt: y/n/x")
	s := w.Launch(refCols, refRows)
	s.WaitAny(10*time.Second, "retro-term")
	time.Sleep(1500 * time.Millisecond)
	ClickCard(t, s, "retro-term")
	if !strings.Contains(s.Text(), "y/n/x in the terminal · t go there") {
		t.Errorf("the terminal retro prompt does not read \"y/n/x in the terminal · t go there\":\n%s", s.Text())
	}
	mark := w.LastCmdID()
	s.Press("y")
	time.Sleep(1200 * time.Millisecond)
	if sent := w.SentBy(mark); len(sent) != 0 {
		t.Errorf("y on a terminal retro prompt sent %d entries", len(sent))
	}
}

// TestPR4YStillCopiesElsewhere: on any other card y copies (OSC 52).
func TestPR4YStillCopiesElsewhere(t *testing.T) {
	w := NewWorld(t, forPR(t, "pr4"))
	w.Card("plain-card", "coder", "working", time.Hour)
	s := w.Launch(refCols, refRows)
	s.WaitAny(10*time.Second, "plain-card")
	ClickCard(t, s, "plain-card")
	m := s.Mark()
	cmd := w.LastCmdID()
	s.Press("y")
	if !s.WaitFor(2*time.Second, func(string) bool { return strings.Contains(s.RawSince(m), "\x1b]52;") }) {
		t.Errorf("y on a plain card did not copy (no OSC 52 written)")
	}
	if sent := w.SentBy(cmd); len(sent) != 0 {
		t.Errorf("y on a plain card sent %d entries", len(sent))
	}
}
