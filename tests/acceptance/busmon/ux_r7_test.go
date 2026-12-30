package busmon

import (
	"strings"
	"testing"
	"time"
)

// uxR7 (the redesign's build plan §6.7): the keys agree. The footer, the palette
// and /chat are in pr11_keys_test.go.

// TestUxR7RemovedKeys: P, !, F4, I and @ did what p, Enter and i do: they do
// nothing now, on every tab. i still writes to master.
func TestUxR7RemovedKeys(t *testing.T) {
	w := boardWorld(t)
	w.Ask(askDef("coder2", "r7-ask", "Which way now?")) // what ! and F4 opened
	s := w.Launch(refCols, refRows)
	s.WaitAny(10*time.Second, "keys-card")
	mark := w.LastCmdID()
	for _, tab := range []string{"1", "2", "3"} {
		s.Press(tab)
		before := s.Settle(700*time.Millisecond, 6*time.Second)
		for _, k := range []struct{ name, key string }{{"P", "P"}, {"!", "!"}, {"F4", "\x1bOS"}, {"I", "I"}, {"@", "@"}} {
			s.Press(k.key)
			s.Settle(400*time.Millisecond, 3*time.Second)
			if steady(s.Text()) != steady(before) {
				t.Errorf("tab %s: %s changes the screen:\n%s\nwas:\n%s", tab, k.name, s.Text(), before)
				s.Press(KeyEsc)
				s.Settle(300*time.Millisecond, 3*time.Second)
			}
		}
	}
	s.Press("1")
	s.Press("c")
	s.Press("i")
	s.Type("a word for master")
	s.Until(4*time.Second, "i writes to master", func() bool {
		return chatOn(s.Text()) == "master" && strings.Contains(chatText(s), "a word for master")
	})
	nothingSent(t, w, s, mark, "keys removed")
}

// TestUxR7ChatPicksItsAgent: in the chat Ctrl+A picks the agent; Tab does not
// change it.
func TestUxR7ChatPicksItsAgent(t *testing.T) {
	w := boardWorld(t)
	s := openChat(t, w)
	s.Press("i")
	if on := chatOn(s.Text()); on != "master" {
		t.Fatalf("the chat is on %q, want master:\n%s", on, s.Text())
	}
	s.Press(KeyTab)
	s.Press(KeyTab)
	if on := chatOn(s.Text()); on != "master" {
		t.Errorf("Tab changed the chat's agent to %q", on)
	}
	s.Press(KeyEsc)
	s.Press("i")
	s.Type("\x01") // Ctrl+A
	s.Type("coder2")
	s.Press(KeyEnter)
	s.Until(4*time.Second, "Ctrl+A picked coder2", func() bool { return chatOn(s.Text()) == "coder2" })
}
