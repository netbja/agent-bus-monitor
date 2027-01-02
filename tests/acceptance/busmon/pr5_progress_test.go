package busmon

import (
	"context"
	"fmt"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/netbja/agent-bus-monitor/bus"
)

// Round 3, PR 5: progress from facts (plan §3 C13, §3.1; §5 "PR 5"). The
// inspector lists the 8 steps, each with ✓, · (no fact), ? (its source is
// silent) or ✗.

// fakeHead is this checkout's HEAD: a verdict names a real commit.
var fakeHead = func() string {
	out, err := exec.Command("git", "-C", filepath.Join("..", "..", ".."), "rev-parse", "HEAD").Output()
	if err != nil {
		return "0123456789abcdef0123456789abcdef01234567"
	}
	return strings.TrimSpace(string(out))
}()

var steps = []string{"accepted", "branch", "commits", "PR opened", "CI green", "review", "approved", "merged"}

const (
	markYes  = "✓"
	markNo   = "·"
	markWhat = "?"
	markRed  = "✗"
)

// stepMarks reads the inspector's step lines: step → its mark. A step line
// holds the step's name and one mark; the inspector is right of the columns.
func stepMarks(t *testing.T, s *Screen) map[string]string {
	t.Helper()
	// The click's Settle returns after 150 ms with no change: on a loaded
	// host busmon draws the inspector later than that, so wait for it.
	s.WaitFor(10*time.Second, func(text string) bool { return strings.Contains(text, "Task inspector") })
	ix, iy, ok := s.Find("Task inspector")
	if !ok {
		t.Fatalf("no Task inspector within 10s of the click:\n%s", s.Text())
	}
	out := map[string]string{}
	for y := iy + 1; y < s.rows; y++ {
		r := []rune(s.Line(y))
		if ix-2 >= len(r) || ix < 2 {
			continue
		}
		part := string(r[ix-2:])
		for _, st := range steps {
			if _, done := out[st]; done || !containsWord(part, st) {
				continue
			}
			for _, m := range []string{markRed, markYes, markWhat, markNo} {
				if strings.Contains(strings.Replace(part, st, "", 1), m) {
					out[st] = m
					break
				}
			}
		}
	}
	return out
}

// containsWord reports whether s holds w not as part of a longer word.
func containsWord(s, w string) bool {
	for i := 0; ; {
		j := strings.Index(s[i:], w)
		if j < 0 {
			return false
		}
		j += i
		before := j == 0 || !isLetter(s[j-1])
		after := j+len(w) >= len(s) || !isLetter(s[j+len(w)])
		if before && after {
			return true
		}
		i = j + len(w)
	}
}

func isLetter(b byte) bool { return b >= 'a' && b <= 'z' || b >= 'A' && b <= 'Z' }

// stepCase is one fixture and the marks it must give (steps not named: ·).
// Every fixture is an accepted request (a request not accepted waits in the
// Queue, not on the Board) plus the one fact its step reads.
type stepCase struct {
	name  string
	setup func(w *World, task string)
	want  map[string]string
}

func TestPR5EachStepFromItsOwnFact(t *testing.T) {
	req := forPR(t, "pr5")
	if inForce(t, "cc1") {
		t.Skip("since cc1 the steps are others, in another order: TestCc1TheWorkFillsTheSteps, TestCc1TheBusFillsTheSteps, TestCc1Merged")
	}
	cases := []stepCase{
		{"accepted", func(w *World, task string) { w.Accepted(task, "coder") },
			map[string]string{"accepted": markYes, "CI green": markWhat}},
		{"branch", func(w *World, task string) {
			w.Accepted(task, "coder")
			w.PatchRequest(task, map[string]any{"branch": "coder/" + task})
		}, map[string]string{"accepted": markYes, "branch": markYes, "CI green": markWhat}},
		{"commits", func(w *World, task string) {
			w.Accepted(task, "coder")
			w.PatchRequest(task, map[string]any{"commit": fakeHead})
		}, map[string]string{"accepted": markYes, "commits": markYes, "CI green": markWhat}},
		{"pr-opened", func(w *World, task string) {
			// The merge item opens the start-up reminder (Waiting for you)
			// over the board, which would take the click (pr3_routing_test.go).
			w.Set("waiting.popup_after", `"0"`)
			w.Accepted(task, "coder")
			w.PatchRequest(task, map[string]any{"branch": "coder/" + task})
			w.MergeQueue(bus.MergeItem{Number: 12, Branch: "coder/" + task, Head: fakeHead, Subjects: []string{task}})
		}, map[string]string{"accepted": markYes, "branch": markYes, "PR opened": markYes, "CI green": markWhat}},
		{"pr-git-fallback", func(w *World, task string) {
			// The merge item opens the start-up reminder (Waiting for you)
			// over the board, which would take the click (pr3_routing_test.go).
			w.Set("waiting.popup_after", `"0"`)
			w.Accepted(task, "coder")
			w.PatchRequest(task, map[string]any{"branch": "coder/" + task})
			w.MergeQueue(bus.MergeItem{Number: 0, Branch: "coder/" + task, Head: fakeHead, Subjects: []string{task}})
		}, map[string]string{"accepted": markYes, "branch": markYes, "PR opened": markWhat, "CI green": markWhat}},
		{"ci-green-from-history", func(w *World, task string) {
			w.Accepted(task, "coder")
			w.PatchRequest(task, map[string]any{"commit": fakeHead})
			w.CIHist(bus.CIHistEntry{Head: fakeHead, PR: 12, Author: "coder", Red: false})
		}, map[string]string{"accepted": markYes, "commits": markYes, "CI green": markYes}},
		{"review", func(w *World, task string) {
			w.Accepted(task, "coder")
			// busmon reads gates only for agents in {p}:agents, as in
			// production, where a reviewer publishes its status on boot.
			w.Status("foureyes", "idle", "online")
			w.Agentbus("coder", "challenge", "foureyes", "--subject", task, "review "+task+" at "+fakeHead)
		}, map[string]string{"accepted": markYes, "review": markYes, "CI green": markWhat}},
		{"approved", func(w *World, task string) {
			w.Accepted(task, "coder")
			w.PatchRequest(task, map[string]any{"commit": fakeHead})
			for _, r := range []string{"foureyes", "reviewer-codex"} {
				w.Agentbus(r, "verdict", "--subject", task, "--head", fakeHead, "coder", "approve", "read at the head")
			}
		}, map[string]string{"accepted": markYes, "commits": markYes, "review": markYes, "approved": markYes, "CI green": markWhat}},
		{"merged", func(w *World, task string) {
			w.Accepted(task, "coder")
			w.PatchRequest(task, map[string]any{"closed_on_merge": map[string]any{"head": fakeHead, "base": "dev"}})
		}, map[string]string{"accepted": markYes, "merged": markYes, "CI green": markWhat}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			w := NewWorld(t, req)
			task := "step-" + c.name
			c.setup(w, task)
			s := w.Launch(refCols, refRows)
			s.WaitAny(10*time.Second, task)
			time.Sleep(1500 * time.Millisecond)
			ClickCard(t, s, task)
			got := stepMarks(t, s)
			for _, st := range steps {
				want := c.want[st]
				if want == "" {
					want = markNo
				}
				if got[st] != want {
					t.Errorf("step %q: mark %q, want %q (all: %v)", st, got[st], want, got)
				}
			}
		})
	}
}

// TestPR5CIAndMergedFromTheirSources: CI's mark comes from {p}:cihist first,
// then the merge item; merged from the merge record alone.
func TestPR5CIAndMergedFromTheirSources(t *testing.T) {
	req := forPR(t, "pr5")
	if inForce(t, "cc1") {
		t.Skip("since cc1 the steps are others, in another order: TestCc1TheWorkFillsTheSteps, TestCc1TheBusFillsTheSteps, TestCc1Merged")
	}
	t.Run("ci-unknown-without-sources", func(t *testing.T) {
		w := NewWorld(t, req)
		w.Accepted("ci-none", "coder")
		w.PatchRequest("ci-none", map[string]any{"commit": fakeHead})
		s := w.Launch(refCols, refRows)
		s.WaitAny(10*time.Second, "ci-none")
		ClickCard(t, s, "ci-none")
		if m := stepMarks(t, s)["CI green"]; m != markWhat {
			t.Errorf("CI with no cihist entry and no merge item: %q, want ?", m)
		}
	})
	t.Run("merged-done-no-sources", func(t *testing.T) {
		w := NewWorld(t, req)
		w.Accepted("merged-quiet", "coder")
		w.PatchRequest("merged-quiet", map[string]any{"closed_on_merge": map[string]any{"head": fakeHead, "base": "dev"}, "commit": fakeHead})
		s := w.Launch(refCols, refRows, "--limit", "25")
		ShowDone(t, s)
		s.WaitAny(10*time.Second, "merged-quiet")
		ClickCard(t, s, "merged-quiet")
		got := stepMarks(t, s)
		if got["merged"] != markYes || got["CI green"] != markWhat {
			t.Errorf("merged task, no merge item, no cihist: merged %q CI %q, want ✓ and ?", got["merged"], got["CI green"])
		}
	})
	t.Run("merged-red-history", func(t *testing.T) {
		w := NewWorld(t, req)
		w.Accepted("merged-red", "coder")
		w.PatchRequest("merged-red", map[string]any{"closed_on_merge": map[string]any{"head": fakeHead, "base": "dev"}, "commit": fakeHead})
		w.CIHist(bus.CIHistEntry{Head: fakeHead, PR: 12, Author: "coder", Red: true, Failing: []string{"test"}})
		s := w.Launch(refCols, refRows)
		ShowDone(t, s)
		s.WaitAny(10*time.Second, "merged-red")
		ClickCard(t, s, "merged-red")
		if m := stepMarks(t, s)["CI green"]; m != markRed {
			t.Errorf("a red cihist entry for the head: CI %q, want ✗ (the history alone decides)", m)
		}
	})
	t.Run("done-without-merge-record", func(t *testing.T) {
		w := NewWorld(t, req)
		w.Accepted("done-unmerged", "coder")
		if _, err := w.Bus.CompleteRequest(bgCtx(), "done-unmerged", "coder", "finished"); err != nil {
			t.Fatal(err)
		}
		s := w.Launch(refCols, refRows)
		ShowDone(t, s)
		s.WaitAny(10*time.Second, "done-unmerged")
		ClickCard(t, s, "done-unmerged")
		if m := stepMarks(t, s)["merged"]; m != markWhat {
			t.Errorf("a task closed done with no merge record: merged %q, want ?", m)
		}
	})
}

// boardSnapshot is the board's cells (content and colours) from row y0 to
// above the footer, for "nothing moves" checks.
func boardSnapshot(s *Screen, y0 int) string {
	var b strings.Builder
	end := columnsEnd(s) // once: it reads the whole screen
	for y := y0; y < s.rows-2; y++ {
		for x := 0; x < end; x++ {
			if c := s.Cell(x, y); c != nil {
				fmt.Fprintf(&b, "%s%v%v;", c.Content, c.Style.Fg, c.Style.Bg)
			}
		}
		b.WriteByte('\n')
	}
	return b.String()
}

// changesOver counts board snapshots that differ from the previous one,
// sampling every 40 ms for d.
func changesOver(s *Screen, y0 int, d time.Duration) int {
	n, prev := 0, boardSnapshot(s, y0)
	for end := time.Now().Add(d); time.Now().Before(end); {
		time.Sleep(40 * time.Millisecond)
		if cur := boardSnapshot(s, y0); cur != prev {
			n, prev = n+1, cur
		}
	}
	return n
}

// TestPR5ShimmerOnlyOnWorkingCardsWithAnimations: a working card's bar
// shimmers (160 ms) with animations on, until drA, which makes it stand still
// (TestDrAProgressBarStandsStill); nothing ticks when no working card is on
// screen, nor with animations off.
func TestPR5ShimmerOnlyOnWorkingCardsWithAnimations(t *testing.T) {
	req := forPR(t, "pr5")
	run := func(t *testing.T, animations bool, working bool) int {
		w := NewWorld(t, req)
		w.Set("display.animations", fmt.Sprint(animations))
		if working {
			w.Accepted("shimmer-task", "coder")
			w.PatchRequest("shimmer-task", map[string]any{"branch": "coder/shimmer-task", "commit": fakeHead})
			w.Backdate("shimmer-task", 3*time.Hour)
		} else {
			w.Card("shimmer-task", "coder", "blocked", 3*time.Hour)
		}
		s := w.Launch(refCols, refRows)
		s.WaitAny(10*time.Second, "shimmer-task")
		cols := Columns(t, s)
		s.Settle(time.Second, 4*time.Second)
		return changesOver(s, cols["In progress"].Y+1, 2*time.Second)
	}
	t.Run("working-animated", func(t *testing.T) {
		n := run(t, true, true)
		if inForce(t, "drA") {
			if n != 0 {
				t.Errorf("a working card's board changed %d times in 2 s: its bar stands still since drA", n)
			}
		} else if n < 5 {
			t.Errorf("a working card with animations on changed %d times in 2 s: the 160 ms shimmer is missing", n)
		}
	})
	t.Run("no-working-card", func(t *testing.T) {
		if n := run(t, true, false); n != 0 {
			t.Errorf("no working card on screen, yet the board changed %d times in 2 s", n)
		}
	})
	t.Run("animations-off", func(t *testing.T) {
		if n := run(t, false, true); n != 0 {
			t.Errorf("animations off, yet the board changed %d times in 2 s", n)
		}
	})
}

func bgCtx() context.Context { return context.Background() }
