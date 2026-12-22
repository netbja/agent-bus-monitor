package busmon

import (
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/x/vt"
)

// TestHarnessDrawsTheBoard holds the harness itself, on any busmon: a card
// seeded on the board is drawn, the Plan key switches pages, and q then the
// quit confirmation stop busmon. It needs no round-3 PR.
func TestHarnessDrawsTheBoard(t *testing.T) {
	w := NewWorld(t, false)
	w.Status("coder", "working", "")
	w.Card("harness-card", "coder", "working", time.Minute)
	s := w.Launch(refCols, refRows)
	s.WaitText(10*time.Second, "harness-card")
	s.Press("2")
	if !s.WaitFor(5*time.Second, func(text string) bool {
		return !strings.Contains(text, "harness-card") || strings.Contains(strings.ToLower(text), "plan")
	}) {
		t.Fatal("2 did not switch away from the Board")
	}
	s.Press("1")
	s.WaitText(5*time.Second, "harness-card")
}

// TestHarnessFramedAt holds framedAt on both drawings of a selected card: the
// frame's top on the title's row (round 3) and on the spacer above it (drA).
// Until drA is built, no busmon draws the second one.
func TestHarnessFramedAt(t *testing.T) {
	for _, c := range []struct {
		name   string
		rows   []string // the title is on the row holding "card"
		framed bool
	}{
		{"round 3, selected", []string{"  above 2h", "╭▌ card 1h╮", "╰▌ working╯"}, true},
		{"round 3, the card above selected", []string{"╭▌ above 2h╮", "╰▌ working╯", " ▌ card 1h", " ▌ working"}, false},
		{"drA, selected", []string{"╭─────────╮", "│  card 1h│", "│  working│", "╰─────────╯"}, true},
		{"drA, the card above selected", []string{"│  working│", "╰─────────╯", " ▌ card 1h", " ▌ working"}, false},
		{"drA, the card below selected", []string{"", " ▌ card 1h", " ▌ working", "╭─────────╮"}, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			s := &Screen{t: t, emu: vt.NewSafeEmulator(40, 10), cols: 40, rows: 10}
			_, _ = s.emu.Write([]byte(strings.Join(c.rows, "\r\n")))
			x, y, ok := s.Find("card")
			if !ok {
				t.Fatalf("no card drawn:\n%s", s.Text())
			}
			if got := framedAt(s, x, y); got != c.framed {
				t.Errorf("framedAt = %v, want %v:\n%s", got, c.framed, s.Text())
			}
		})
	}
}
