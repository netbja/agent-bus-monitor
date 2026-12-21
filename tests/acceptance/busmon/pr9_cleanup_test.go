package busmon

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/netbja/agent-bus-monitor/bus"
)

// Round 3, PR 9: /cleanup (plan §4, "PR 9's transport, no new record"; §5
// "PR 9"). Master's cleanup is one ask whose questions carry the cleanup
// id prefix, one per row, options apply and keep; busmon draws it as the
// table overlay: y apply, n keep, e edit, A all rows seen after a confirm.
//
// The plan writes the prefix "cleanup:"; a question id must match
// ^[a-z][a-z0-9_-]{0,31}$ (bus/asks.go:167) and an ask holds at most
// AskMaxQuestions = 6 questions (bus/asks.go:139, :160). These tests use
// "cleanup-" and at most 6 rows; the plan is amended to match.
//
// How the overlay opens is not fixed by the plan; these tests open it with
// /cleanup while master's cleanup ask is open, the palette command the
// person uses.

// cleanupAsk is master's cleanup ask with n rows (cl-01 …).
func cleanupAsk(n int) bus.AskDef {
	d := bus.AskDef{From: "master", Title: "cleanup"}
	for i := 1; i <= n; i++ {
		row := fmt.Sprintf("cl-%02d", i)
		d.Questions = append(d.Questions, bus.AskQuestion{
			ID: "cleanup-" + row, Header: row,
			Question: fmt.Sprintf("%s · Blocked since 3 d · no gate open · close it", row),
			Options:  []bus.AskOption{{Label: "apply", Recommended: true}, {Label: "keep"}},
		})
	}
	return d
}

// openCleanup launches busmon and opens the cleanup overlay.
func openCleanup(t *testing.T, w *World, cols, rows int) *Screen {
	t.Helper()
	s := w.Launch(cols, rows)
	s.Settle(300*time.Millisecond, 5*time.Second)
	time.Sleep(1200 * time.Millisecond)
	if !strings.Contains(s.Text(), "cl-01") {
		s.Type("/")
		s.Type("cleanup")
		s.Press(KeyEnter)
	}
	s.WaitText(5*time.Second, "cl-01")
	return s
}

// TestPR9NothingBeforeARowAnswer: the overlay answers nothing until a row's
// key; y answers that row alone, with apply.
func TestPR9NothingBeforeARowAnswer(t *testing.T) {
	w := NewWorld(t, forPR(t, "pr9"))
	id := w.Ask(cleanupAsk(3))
	s := openCleanup(t, w, refCols, refRows)
	time.Sleep(time.Second)
	if a := w.AskAnswers(id); len(a) != 0 {
		t.Fatalf("opening the overlay answered rows: %v", a)
	}
	s.Press(KeyDown, KeyUp) // moving answers nothing either
	if a := w.AskAnswers(id); len(a) != 0 {
		t.Fatalf("moving in the overlay answered rows: %v", a)
	}
	s.Press("y")
	if !s.WaitFor(3*time.Second, func(string) bool { return len(w.AskAnswers(id)) == 1 }) {
		t.Fatalf("y did not answer one row: %v", w.AskAnswers(id))
	}
	for k, v := range w.AskAnswers(id) {
		if !strings.Contains(v, "apply") {
			t.Errorf("y answered %s with %s, want apply", k, v)
		}
	}
}

// TestPR9AllAsksConfirmAndAnswersRowsSeen: A asks for a confirmation first,
// then answers only the rows drawn on screen.
func TestPR9AllAsksConfirmAndAnswersRowsSeen(t *testing.T) {
	w := NewWorld(t, forPR(t, "pr9"))
	id := w.Ask(cleanupAsk(6))
	s := openCleanup(t, w, 80, 16)
	seen := map[string]bool{}
	for i := 1; i <= 6; i++ {
		row := fmt.Sprintf("cl-%02d", i)
		if strings.Contains(s.Text(), row) {
			seen["cleanup-"+row] = true
		}
	}
	if len(seen) == 0 {
		t.Fatalf("no cleanup row drawn")
	}
	if len(seen) == 6 {
		t.Logf("all 6 rows fit at 80×16: A must answer all of them")
	}
	before := s.Text()
	s.Press("A")
	time.Sleep(800 * time.Millisecond)
	if a := w.AskAnswers(id); len(a) != 0 {
		t.Fatalf("A answered before its confirmation: %d rows", len(a))
	}
	if s.Text() == before {
		t.Errorf("A drew no confirmation")
	}
	s.Press(KeyEnter)
	if !s.WaitFor(5*time.Second, func(string) bool { return len(w.AskAnswers(id)) > 0 }) {
		t.Fatalf("confirming A answered nothing")
	}
	time.Sleep(time.Second)
	for k := range w.AskAnswers(id) {
		qid := k[strings.LastIndex(k, "|")+1:]
		if !seen[qid] {
			t.Errorf("A answered %s, a row never drawn", qid)
		}
	}
	if got := len(w.AskAnswers(id)); got != len(seen) {
		t.Errorf("A answered %d rows, %d were seen", got, len(seen))
	}
}
