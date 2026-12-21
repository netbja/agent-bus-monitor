package busmon

import (
	"regexp"
	"strings"
	"testing"
	"time"
)

// Round 3, PR 11: one key per action, the palette, /chat (plan §1.7; §5
// "PR 11"). "No two keys open the same overlay" is the test plan §1.7 puts
// in busmon's own package: it reads the key tables, which nothing outside
// can (pressing every key from outside cannot tell a window from a toggle
// such as d, or a tab switch such as u). The rest is here, outside-in.

// boardWorld is a board with a few cards, master idle, coder and coder2.
func boardWorld(t *testing.T) *World {
	w := NewWorld(t, forPR(t, "pr11"))
	w.Status("coder", "working", "")
	w.Status("coder2", "idle", "")
	w.Card("keys-card", "coder", "working", time.Hour)
	return w
}

// footerKeys are the first token of each footer item (items are separated
// by two or more spaces or " · ").
func footerKeys(s *Screen) []string {
	var out []string
	f := strings.ReplaceAll(footer(s), " · ", "   ")
	for _, item := range strings.Split(f, "  ") {
		if fs := strings.Fields(item); len(fs) > 0 {
			out = append(out, fs[0])
		}
	}
	return out
}

// TestPR11FooterKeysInPalette: every key the Board's footer shows has a
// palette row showing that key.
func TestPR11FooterKeysInPalette(t *testing.T) {
	w := boardWorld(t)
	s := w.Launch(refCols, refRows)
	s.WaitAny(10*time.Second, "keys-card")
	keys := footerKeys(s)
	if len(keys) == 0 || len(keys) > 8 {
		t.Errorf("the Board footer shows %d keys, want 6-8: %q", len(keys), footer(s))
	}
	s.Type("/")
	s.Settle(200*time.Millisecond, 2*time.Second)
	palette := s.Text()
	for _, k := range keys {
		if k == "/" || k == "↑↓←→" || strings.HasPrefix(k, "↑") {
			continue // the palette itself, and moving
		}
		found := false
		for _, l := range strings.Split(palette, "\n") {
			if strings.Contains(l, "/") && strings.Contains(" "+l+" ", " "+k+" ") {
				found = true
			}
		}
		if !found {
			t.Errorf("footer key %q has no palette row showing it", k)
		}
	}
}

// TestPR11QQuitsAndCapitalQIsQueue: q quits (after its confirmation), Q is
// the Queue.
func TestPR11QQuitsAndCapitalQIsQueue(t *testing.T) {
	w := boardWorld(t)
	w.Request("queue-key", "coder2", "later")
	s := w.Launch(refCols, refRows)
	s.WaitAny(10*time.Second, "keys-card")
	time.Sleep(1200 * time.Millisecond)
	s.Press("Q")
	if _, y, ok := s.Find("▸ Queue"); !ok || !queuedShown(s, []string{"queue-key"}, y) {
		t.Errorf("Q did not open the Queue")
	}
	s.Press("Q")
	s.Press("q")
	if !s.Exited(500 * time.Millisecond) {
		s.Press("q") // display.confirm_quit: the second q confirms
	}
	if !s.Exited(3 * time.Second) {
		t.Errorf("q did not quit busmon")
	}
}

// TestPR11ChatCommand: /chat alone opens the window /triage opens; /chat
// <message> sends that message to master and opens no window.
func TestPR11ChatCommand(t *testing.T) {
	w := boardWorld(t)
	s := w.Launch(refCols, refRows)
	s.WaitAny(10*time.Second, "keys-card")
	board := s.Settle(300*time.Millisecond, 2*time.Second)

	s.Type("/")
	s.Type("triage")
	s.Press(KeyEnter)
	triage := s.Settle(300*time.Millisecond, 3*time.Second)
	if triage == board {
		t.Fatal("/triage opened nothing")
	}
	s.Press(KeyEsc)
	s.Settle(300*time.Millisecond, 2*time.Second)

	s.Type("/")
	s.Type("chat")
	s.Press(KeyEnter)
	chat := s.Settle(300*time.Millisecond, 3*time.Second)
	if chat == board {
		t.Fatal("/chat opened nothing")
	}
	if !sameWindow(triage, chat) {
		t.Errorf("/chat and /triage open different windows")
	}
	s.Press(KeyEsc)
	s.Settle(300*time.Millisecond, 2*time.Second)

	mark := w.LastCmdID()
	s.Type("/")
	s.Type("chat ship the fix today")
	s.Press(KeyEnter)
	if !s.WaitFor(5*time.Second, func(string) bool { return len(w.SentBy(mark)) > 0 }) {
		t.Fatalf("/chat <message> sent nothing")
	}
	sent := w.SentBy(mark)
	if len(sent) != 1 || sent[0].Values["target"] != "master" || !strings.Contains(sent[0].Values["command"].(string), "ship the fix today") {
		t.Errorf("/chat <message> sent %v, want one message to master with that text", sent)
	}
	after := s.Settle(300*time.Millisecond, 2*time.Second)
	if sameWindow(after, chat) {
		t.Errorf("/chat <message> opened the chat window")
	}
}

var chatTitleRe = regexp.MustCompile(`Chat\s+@(\S+)`)

// chatOn is the agent the chat window is open on ("" when none is open).
func chatOn(text string) string {
	if m := chatTitleRe.FindStringSubmatch(text); m != nil {
		return m[1]
	}
	return ""
}

// sameWindow reports whether both drawings show the chat open on the same
// agent.
func sameWindow(a, b string) bool { return chatOn(a) != "" && chatOn(a) == chatOn(b) }

// TestPR11WOpensNothingNudgeDoes: w opens nothing on a card; /nudge on a
// card with a warning opens its owner's draft with the nudge line.
func TestPR11WOpensNothingNudgeDoes(t *testing.T) {
	w := boardWorld(t)
	w.BlockedReq("nudge-card", "coder2", "waits on a review")
	s := w.Launch(refCols, refRows)
	s.WaitAny(10*time.Second, "nudge-card")
	ClickCard(t, s, "nudge-card")
	before := s.Settle(300*time.Millisecond, 2*time.Second)
	s.Press("w")
	if after := s.Settle(300*time.Millisecond, 2*time.Second); after != before {
		t.Errorf("w changed the screen: it must open nothing")
	}
	s.Type("/")
	s.Type("nudge")
	s.Press(KeyEnter)
	s.Settle(300*time.Millisecond, 3*time.Second)
	if !strings.Contains(s.Text(), "nudge:") || !strings.Contains(s.Text(), "coder2") {
		t.Errorf("/nudge did not open coder2's draft with the nudge line:\n%s", s.Text())
	}
}

// TestPR11ChatTabSwitchesAgent: in the chat, Tab goes to the next agent in
// the selector's order and Shift+Tab back; ↑ on Compose's first line
// selects History.
func TestPR11ChatTabSwitchesAgent(t *testing.T) {
	w := boardWorld(t)
	s := w.Launch(refCols, refRows)
	s.WaitAny(10*time.Second, "keys-card")
	s.Press("c")
	s.Settle(300*time.Millisecond, 3*time.Second)
	title := func() string { return chatOn(s.Text()) }
	first := title()
	if first == "" {
		t.Fatalf("c opened no chat window")
	}
	s.Press(KeyTab)
	second := title()
	if second == "" || second == first {
		t.Errorf("Tab did not switch to the next agent (still %q)", second)
	}
	s.Press(KeyShiftTab)
	if got := title(); got != first {
		t.Errorf("Shift+Tab went to %q, want back to %q", got, first)
	}
	before := s.Text()
	s.Press(KeyUp)
	if s.Text() == before {
		t.Errorf("↑ on Compose's first line did not select History")
	}
}
