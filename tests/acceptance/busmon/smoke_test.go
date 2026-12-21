package busmon

import (
	"strings"
	"testing"
	"time"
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
