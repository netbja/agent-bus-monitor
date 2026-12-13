package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/netbja/agent-bus-monitor/termhost/fake"
)

// board-plan-refinements §3.3, A6: a waiting card's terminal excerpt holding
// a clear-screen, an OSC 52 copy, a bidi control and a token draws no
// control and no token; the chat chip and Activity built while that card is
// selected hold none of it; nothing under the cache directory does after a
// poll.
func TestForYouExcerptA6(t *testing.T) {
	pinLocal(t)
	cache := t.TempDir()
	t.Setenv("XDG_CACHE_HOME", cache)
	t.Setenv("HOME", cache)
	token := "ghp_" + strings.Repeat("A1b2", 9) // 36 characters after the prefix
	h := fake.New()
	tm := startTerm(t, h, "agent-bus-monitor", "coder")
	// The excerpt is the last three non-blank lines: each hostile line is one of them.
	h.SetScreen(tm.ID, "older output", "\x1b[2J\x1b]52;c;c2VjcmV0\x07copied", "left\u202eright", "GH_TOKEN="+token)
	m, col := waitCard(t, waitShared(), h)
	if !strings.Contains(col, "copied") || !strings.Contains(col, "right") || !strings.Contains(col, "[redacted]") {
		t.Fatalf("the excerpt's three lines are not drawn, the token's redacted:\n%s", col)
	}
	// The drawn text holds no control (a dropped sequence's printable rest
	// is text) and no token; the frame, coloured with busmon's own SGR
	// sequences, holds none of the screen's sequences.
	text := []string{"\x1b", "\x07", "\u202e", "ghp_"}
	sent := []string{"\x1b[2J", "\x1b]52", "\x07", "\u202e", "ghp_"}
	checkIn := func(bad []string, where, s string) {
		t.Helper()
		for _, b := range bad {
			if strings.Contains(s, b) {
				t.Errorf("%s holds %q", where, b)
			}
		}
	}
	check := func(where, s string) { t.Helper(); checkIn(text, where, s) }
	check("the grid", m.grid().plain())
	checkIn(sent, "the frame sent to the terminal", m.frame())
	// The chat chip, opened on the selected wait card.
	c := keys(t, m, 'c')
	check("the chat window", c.grid().plain())
	checkIn(sent, "the chat frame", c.frame())
	// Activity, with that card selected on the Board.
	a := keys(t, m, '3')
	check("Activity", a.grid().plain())
	err := filepath.WalkDir(cache, func(p string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		b, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		check("cache file "+p, string(b))
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}
