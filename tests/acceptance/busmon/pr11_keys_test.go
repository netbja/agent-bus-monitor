package busmon

import (
	"regexp"
	"strings"
	"testing"
	"time"
)

// Round 3's PR 11, which uxR7 builds (the redesign's build plan §6.7): one key
// per action, the palette, /chat. "No two keys open the same thing at the same
// place" is a test of busmon's own package: it reads the key tables, which
// nothing outside can (pressing every key from outside cannot tell a window from
// a toggle such as d, or a tab switch such as u). The rest is here, outside-in;
// ux_r7_test.go has the keys removed.

// boardWorld is a board with a few cards, master idle, coder and coder2.
func boardWorld(t *testing.T) *World {
	w := NewWorld(t, forPR(t, "uxR7"))
	w.Set("waiting.popup_after", `"0"`)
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

// paletteRows is every row of the command list, read by going down it.
func paletteRows(t *testing.T, s *Screen) (rows []string) {
	t.Helper()
	s.Type("/")
	seen := map[string]bool{}
	for {
		if _, _, _, ok := commandLine(s); !ok {
			t.Fatalf("/ draws no command line:\n%s", s.Text())
		}
		fresh := false
		for y := s.rows - 2; y > 0; y-- {
			m := commandRe.FindStringSubmatch(s.Line(y))
			if m == nil {
				break
			}
			if !seen[m[1]] {
				seen[m[1]], fresh = true, true
				rows = append(rows, s.Line(y))
			}
		}
		if !fresh {
			s.Press(KeyEsc)
			return rows
		}
		s.Press(KeyDown, KeyDown, KeyDown, KeyDown, KeyDown, KeyDown, KeyDown, KeyDown)
	}
}

// TestPR11FooterKeysInPalette: every key the footer of a tab shows has a
// palette row showing that key, and is in the help.
func TestPR11FooterKeysInPalette(t *testing.T) {
	w := boardWorld(t)
	s := w.Launch(refCols, refRows)
	s.WaitAny(10*time.Second, "keys-card")
	palette := paletteRows(t, s)
	s.Press("?")
	s.Settle(300*time.Millisecond, 3*time.Second)
	help, last := s.Text(), ""
	for s.Text() != last {
		last = s.Text()
		s.Press(KeyPgDn)
		help += "\n" + s.Text()
	}
	s.Press(KeyEsc)
	for _, tab := range []string{"1", "2", "3"} {
		s.Press(tab)
		s.Settle(300*time.Millisecond, 3*time.Second)
		keys := footerKeys(s)
		if len(keys) == 0 || len(keys) > 8 {
			t.Errorf("tab %s: the footer shows %d keys, want 8 at most: %q", tab, len(keys), footer(s))
		}
		has := func(lines []string, k string) bool {
			for _, l := range lines {
				if strings.Contains(" "+strings.NewReplacer("│", " ", ",", " ").Replace(l)+" ", " "+k+" ") {
					return true
				}
			}
			return false
		}
		for _, k := range keys {
			if k == "/" || strings.ContainsAny(k, "↑↓←→") || k == "Enter" || k == "enter" {
				continue // the palette itself, moving, and what the selected row does
			}
			if !has(palette, k) {
				t.Errorf("tab %s: the footer's key %q has no palette row showing it", tab, k)
			}
			if !has(strings.Split(help, "\n"), k) {
				t.Errorf("tab %s: the footer's key %q is not in the help", tab, k)
			}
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
	closeChat(t, s)
	for _, l := range paletteRows(t, s) {
		if strings.Contains(l, "/triage") {
			t.Errorf("/triage is listed, want it known but not shown: %s", l)
		}
	}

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
	closeChat(t, s)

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

var chatTitleRe = regexp.MustCompile(`Chat\s+(?:@|with )(\S+)`)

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
