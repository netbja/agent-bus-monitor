package busmon

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/netbja/agent-bus-monitor/bus"
)

// cc1 (2027-01-02-code-of-card-design.md §3, §4): a card in progress shows the work.

const (
	hhmm  = `\d\d:\d\d`
	under = "●○!?–" // the mark of the step under way, whatever its agent does
)

// accept is the real command, with its branch when it is given.
func (w *codeWorld) accept(task, owner, branch string) {
	w.t.Helper()
	w.Request(task, owner, task)
	args := []string{"request", "accept", task}
	if branch != "" {
		args = append(args, "--branch", branch)
	}
	w.Agentbus(owner, args...)
}

// TestCc1TheWorkFillsTheSteps: each thing the agent does fills its step, in the
// card's bar and in the inspector, with no act on the bus after the accept (§4.1).
func TestCc1TheWorkFillsTheSteps(t *testing.T) {
	w := newCodeWorld(t, "cc1")
	w.accept("cc-work", "coder", "")
	s := w.Launch(refCols, refRows)
	s.WaitAny(10*time.Second, "cc-work")
	ClickCard(t, s, "cc-work")
	awaitBar(t, s, "accepted with no branch", "cc-work", 1, "")
	stepIs(t, s, "accepted", "accepted", "✓", hhmm)
	stepIs(t, s, "no branch", "branch", under, "")
	stepIs(t, s, "no branch", "code", "·", "")
	says(t, s, "no branch", "1 of 8 steps done")

	w.Agentbus("coder", "request", "branch", "cc-work", "coder/cc-work")
	g := w.worktree("anywhere", "coder/cc-work")
	awaitBar(t, s, "a branch", "cc-work", 2, "")
	stepIs(t, s, "a branch", "branch", "✓", "coder/cc-work")
	stepIs(t, s, "nothing written", "code", under, "")
	stepIs(t, s, "nothing written", "commits", "·", "")

	g.put("a.go", "package a\n\nfunc One() int { return 11 }\n\nfunc Two() int { return 2 }\n") // +3 -1
	g.put("new/b.go", "package b\n")                                                            // git does not follow it yet
	g.put("new/c.go", "package b\n")
	g.put("x/testdata/big.golden", strings.Repeat("g\n", 90)) // not counted
	awaitBar(t, s, "files written", "cc-work", 2, "▎")
	stepIs(t, s, "files written", "code", under, `3 files \+3 −1 `+hhmm)
	stepIs(t, s, "files written", "commits", "·", "")
	says(t, s, "files written", "2 of 8 steps done, code about a quarter (estimate)")

	g.commit("one")
	awaitBar(t, s, "a commit", "cc-work", 3, "▌")
	stepIs(t, s, "a commit", "code", under, `3 files \+5 −1 `+hhmm) // the new files' lines are known now
	stepIs(t, s, "a commit", "commits", "✓", "1 "+hhmm)
	says(t, s, "a commit", "3 of 8 steps done, code about half (estimate)")

	g.put("new/c.go", "package b\n\nvar C = 3\n")
	g.commit("two")
	awaitBar(t, s, "two commits", "cc-work", 3, "▊")
	stepIs(t, s, "two commits", "commits", "✓", "2 "+hhmm)
	stepIs(t, s, "two commits", "code", under, `3 files \+7 −1 `+hhmm)
	says(t, s, "two commits", "3 of 8 steps done, code about three quarters (estimate)")
	if got := g.git("diff", "--shortstat", w.first, "HEAD", "--", ".", ":(exclude,glob)**/testdata/**"); got != "3 files changed, 7 insertions(+), 1 deletion(-)" {
		t.Fatalf("setup: git says %q", got)
	}
	_, order := readSteps(s)
	if !slices.Equal(order, ccSteps) {
		t.Errorf("the steps are %v, want %v", order, ccSteps)
	}
}

// TestCc1TheBusFillsTheSteps: review, approvals, PR, CI and the yes, each in its
// group, whatever the order they came in (§4.1).
func TestCc1TheBusFillsTheSteps(t *testing.T) {
	type c struct {
		task, col string
		do        func(w *codeWorld, task string)
		sentence  string
		want      map[string][2]string // step: marks, words
	}
	approve := func(w *codeWorld, task string, by ...string) {
		for _, r := range by {
			w.Agentbus(r, "verdict", "--subject", task, "--head", fakeHead, "coder", "approve", "read at the head")
		}
	}
	ask := func(w *codeWorld, task, who string) {
		w.Agentbus("coder", "challenge", who, "--subject", task, "review "+task+" at "+fakeHead)
	}
	item := func(n int, task, ci string, ready bool) bus.MergeItem {
		it := mergeItem(n, "title of "+task, "coder/"+task, ready, task)
		it.Head, it.CI = fakeHead, ci
		if ci == "red" {
			it.CIRed = []string{"test"}
		}
		return it
	}
	inReview := func(w *codeWorld, task string) {
		w.accept(task, "coder", "coder/"+task)
		if err := w.Bus.ReviewRequest(bgCtx(), task, "coder", "coder/"+task, fakeHead[:9]); err != nil {
			w.t.Fatal(err)
		}
		w.PatchRequest(task, map[string]any{"commit": fakeHead})
	}
	var items []bus.MergeItem
	cases := []c{
		{"b-asked", "Review", func(w *codeWorld, task string) { inReview(w, task); ask(w, task, "reviewer-codex") }, // which is idle
			"5 of 8 steps done", map[string][2]string{"code": {"✓", ".*"}, "review": {"✓", "reviewer-codex " + hhmm}, "approved": {under, ""}}},
		{"b-read", "Review", func(w *codeWorld, task string) { inReview(w, task); ask(w, task, "foureyes") }, // which is at work
			"5 of 8 steps done, approved about a quarter (estimate)", map[string][2]string{"review": {"✓", "foureyes " + hhmm}}},
		{"b-half", "Review", func(w *codeWorld, task string) {
			inReview(w, task)
			ask(w, task, "foureyes")
			approve(w, task, "reviewer-codex")
		},
			"5 of 8 steps done, approved about half (estimate)", map[string][2]string{"review": {"✓", ".*"}, "approved": {under, ".*"}}},
		{"b-open", "Merge", func(w *codeWorld, task string) {
			inReview(w, task)
			approve(w, task, "reviewer-codex", "foureyes")
			items = append(items, item(41, task, "pending", false))
		}, "7 of 8 steps done, merged about a quarter (estimate)", map[string][2]string{"approved": {"✓", "by (foureyes, reviewer-codex|reviewer-codex, foureyes) " + hhmm}, "PR": {"✓", "#41"}}},
		{"b-green", "Merge", func(w *codeWorld, task string) {
			inReview(w, task)
			approve(w, task, "reviewer-codex", "foureyes")
			items = append(items, item(42, task, "green", false))
		}, "7 of 8 steps done, merged about half (estimate)", map[string][2]string{"PR": {"✓", "#42, CI green"}}},
		{"b-red", "Merge", func(w *codeWorld, task string) {
			inReview(w, task)
			approve(w, task, "reviewer-codex", "foureyes")
			items = append(items, item(43, task, "red", false))
		}, "7 of 8 steps done, merged about a quarter (estimate)", map[string][2]string{"PR": {"✓", "#43, CI red"}}},
		{"b-early", "", func(w *codeWorld, task string) { // the PR before any review
			w.accept(task, "coder", "coder/"+task)
			items = append(items, item(44, task, "pending", false))
		}, "3 of 8 steps done", map[string][2]string{"code": {under, ".*"}, "review": {"·", ""}, "approved": {"·", ""}, "PR": {"✓", "#44"}}},
	}
	w := newCodeWorld(t, "cc1")
	w.Status("reviewer-codex", "idle", "online")
	w.agentOn("foureyes", "working", "reads", "anthropic")
	w.observe("foureyes", true, time.Minute)
	for _, c := range cases {
		c.do(w, c.task)
	}
	w.MergeQueue(items...)
	s := w.Launch(refCols, refRows)
	for _, c := range cases {
		if _, _, ok := s.Find(c.task); !ok && strings.Contains(s.Text(), "▸ unclosed") {
			unfold(s)
		}
		s.WaitAny(15*time.Second, c.task)
		ClickCard(t, s, c.task)
		says(t, s, c.task, c.sentence)
		if !strings.Contains(c.sentence, "estimate") && saysNow(s, "(estimate)") {
			t.Errorf("%s: a step with nothing of it done has an estimate:\n%s", c.task, strings.Join(inspector(s), "\n"))
		}
		for step, m := range c.want {
			stepIs(t, s, c.task, step, m[0], m[1])
		}
		steps, _ := readSteps(s)
		for step, g := range map[string]string{"accepted": "In progress", "commits": "In progress", "review": "Review", "approved": "Review", "PR": "Merge", "merged": "Merge"} {
			if steps[step].Group != g {
				t.Errorf("%s: %q is under %q, want %q", c.task, step, steps[step].Group, g)
			}
		}
	}
	ClickCard(t, s, "b-red")
	s.Until(5*time.Second, "b-red's CI", func() bool { return saysNow(s, "CI red") })
	for _, p := range s.FindAll("CI red") {
		if p[0] >= columnsEnd(s) && strings.Contains(s.Line(p[1]), "#43, CI red") && Hue(s.Fg(p[0], p[1])) != "red" {
			t.Errorf("CI red is drawn in %v, want red", s.Fg(p[0], p[1]))
		}
	}
}

// TestCc1WithNoCodeHere: on a machine without the repository the steps say what
// the bus knows, and never a zero (§3.1, §4.1).
func TestCc1WithNoCodeHere(t *testing.T) {
	w := newCodeWorld(t, "cc1")
	if err := os.Remove(w.path("config/agentbus/projects/" + w.Project + ".toml")); err != nil {
		t.Fatal(err)
	}
	w.accept("n-branch", "coder", "coder/n-branch")
	w.accept("n-commit", "coder2", "coder2/n-commit")
	w.PatchRequest("n-commit", map[string]any{"commit": fakeHead})
	s := w.Launch(refCols, refRows)
	s.WaitAny(10*time.Second, "n-branch")
	time.Sleep(12 * time.Second) // past a pass of the reader
	awaitBar(t, s, "no repository here", "n-branch", 2, "")
	awaitBar(t, s, "no repository here, a commit on the bus", "n-commit", 3, "▌")
	ClickCard(t, s, "n-branch")
	stepIs(t, s, "n-branch", "code", under, "")
	stepIs(t, s, "n-branch", "commits", "?", "")
	ClickCard(t, s, "n-commit")
	stepIs(t, s, "n-commit", "commits", "✓", "")
	if txt := strings.Join(inspector(s), "\n"); regexp.MustCompile(`\b0 files?\b|\+0|−0`).MatchString(txt) {
		t.Errorf("a zero is shown for what is not known:\n%s", txt)
	}
}

// TestCc1TheBarDoesNotGoBack: what was reached in a round stays, and a step's
// merge, which sends the request back to its agent, begins another (§4.1).
func TestCc1TheBarDoesNotGoBack(t *testing.T) {
	w := newCodeWorld(t, "cc1")
	w.accept("cc-back", "coder", "coder/cc-back")
	g := w.worktree("cc-back", "coder/cc-back")
	g.put("a.go", "package a\n")
	g.commit("one")
	s := w.Launch(refCols, refRows)
	s.WaitAny(10*time.Second, "cc-back")
	ClickCard(t, s, "cc-back")
	awaitBar(t, s, "a commit", "cc-back", 3, "▌")
	g.git("reset", "-q", "--hard", w.first)
	says(t, s, "the work undone", "no change now")
	awaitBar(t, s, "the work undone", "cc-back", 3, "▌")
	w.PatchRequest("cc-back", map[string]any{"merged_steps": []string{fakeHead}})
	awaitBar(t, s, "another round", "cc-back", 2, "")
}

// TestCc1AReopenStartsAgain (§4.1): a request the merge closed shows each step
// done, and reopened, only what is true of it now.
func TestCc1AReopenStartsAgain(t *testing.T) {
	w := newCodeWorld(t, "cc1")
	w.accept("cc-again", "coder", "coder/cc-again")
	g := w.worktree("cc-again", "coder/cc-again")
	g.put("a.go", "package a\n")
	g.commit("one")
	s := w.Launch(refCols, refRows)
	s.WaitAny(10*time.Second, "cc-again")
	awaitBar(t, s, "a commit", "cc-again", 3, "▌")
	w.PatchRequest("cc-again", map[string]any{"$state": "done", "commit": fakeHead, "responded_at": time.Now().UnixMilli(),
		"closed_on_merge": map[string]any{"head": fakeHead, "base": "dev", "from": "accepted"}})
	ShowDone(t, s)
	ClickCard(t, s, "cc-again")
	stepIs(t, s, "cc-again", "merged", "✓", "into dev "+hhmm) // busmon has seen it merged
	// What agentbus request reopen calls: the command itself wants master's own process.
	if _, err := w.Bus.ReopenRequest(bgCtx(), "cc-again", "master", "it broke", false); err != nil {
		t.Fatal(err)
	}
	s.WaitFor(codeWait, func(string) bool { _, _, ok := bar(second(s, "cc-again")); return ok })
	awaitBar(t, s, "reopened", "cc-again", 3, "▌")
}

// TestCc1TheSameNameAgain (§4.1): another request under a name already used has
// its own bar.
func TestCc1TheSameNameAgain(t *testing.T) {
	w := newCodeWorld(t, "cc1")
	w.accept("cc-name", "coder", "coder/cc-name")
	g := w.worktree("cc-name", "coder/cc-name")
	g.put("a.go", "package a\n")
	g.commit("one")
	s := w.Launch(refCols, refRows)
	s.WaitAny(10*time.Second, "cc-name")
	awaitBar(t, s, "a commit", "cc-name", 3, "▌")
	if _, err := w.Bus.CompleteRequest(bgCtx(), "cc-name", "coder", "finished"); err != nil {
		t.Fatal(err)
	}
	if err := w.Bus.BoardDrop(bgCtx(), "cc-name"); err != nil { // the name is free once its card is off the Board
		t.Fatal(err)
	}
	g.git("reset", "-q", "--hard", w.first)
	w.accept("cc-name", "coder", "coder/cc-name")
	awaitBar(t, s, "the second request", "cc-name", 2, "")
}

// markWorld has a card for each thing an agent can be doing. Ages in hours tick
// no text; the files were written just now, so no card is quiet.
func markWorld(t *testing.T) *codeWorld {
	w := newCodeWorld(t, "cc1")
	w.Set("display.animations", "true")
	card := func(task, owner string, age time.Duration) {
		w.accept(task, owner, owner+"/"+task)
		w.worktree(task, owner+"/"+task).put("a.go", "package a\n")
		w.Backdate(task, age)
	}
	for _, a := range []string{"coder", "coder2", "coder3", "architect"} {
		st := "working"
		if a == "coder3" {
			st = "idle"
		}
		w.agentOn(a, st, "on it", "anthropic")
	}
	card("m-old", "coder", 65*time.Minute)
	card("m-new", "coder", 61*time.Minute) // the one the bus changed last
	card("m-says", "coder2", 61*time.Minute)
	card("m-free", "coder3", 61*time.Minute)
	card("m-held", "coder4", 61*time.Minute)
	card("m-back", "architect", 61*time.Minute)
	w.agentOn("coder4", "blocked", "no key", "anthropic")
	w.agentOn("architect", "idle", "waiting for its tests", "anthropic")
	if err := w.Bus.SetBackground(bgCtx(), "architect", "the suite runs", "architect", time.Hour); err != nil {
		t.Fatal(err)
	}
	w.observe("coder", true, time.Minute)
	w.observe("coder3", false, time.Minute)
	w.observe("architect", false, time.Minute)
	return w
}

// movedCells are the cells of the columns whose text or colour changed in d.
func movedCells(s *Screen, d time.Duration) map[[2]int]int {
	out := map[[2]int]int{}
	y0, x1 := columnsDrawn(s)["In progress"].Y+1, columnsEnd(s)
	look := func() map[[2]int]string {
		m := map[[2]int]string{}
		for y := y0; y < s.rows-3; y++ {
			for x := 0; x < x1; x++ {
				if c := s.Cell(x, y); c != nil {
					m[[2]int{x, y}] = fmt.Sprint(c.Content, c.Style.Fg, c.Style.Bg)
				}
			}
		}
		return m
	}
	prev := look()
	for end := time.Now().Add(d); time.Now().Before(end); time.Sleep(50 * time.Millisecond) {
		cur := look()
		for k, v := range cur {
			if v != prev[k] {
				out[k]++
			}
		}
		prev = cur
	}
	return out
}

// TestCc1TheMark: one mark moves, on the card the agent works on, and no other
// cell of the Board does; every other card's mark is its agent's (§4.2).
func TestCc1TheMark(t *testing.T) {
	w := markWorld(t)
	s := w.Launch(refCols, refRows)
	s.WaitAny(10*time.Second, "m-new")
	for _, c := range []struct{ task, mark, says string }{
		{"m-new", "●", "coder is at work on it"},
		{"m-old", "○", "coder works on m-new"},
		{"m-says", "●", "coder2 says it is working"},
		{"m-free", "○", "coder3 is free"},
		{"m-held", "!", "no key"},
		{"m-back", "●", "architect works in the background"},
	} {
		if !s.WaitFor(codeWait, func(string) bool { return strings.HasPrefix(afterBar(second(s, c.task)), c.mark) }) {
			t.Errorf("%s's card says %q, want the mark %s after its bar", c.task, second(s, c.task), c.mark)
		}
		ClickCard(t, s, c.task)
		says(t, s, c.task, c.says)
		stepIs(t, s, c.task, "code", c.mark, ".*")
	}
	if got := afterBar(second(s, "m-new")); !strings.HasPrefix(got, "● coding") {
		t.Errorf("a card at work says %q after its bar, want ● coding", got)
	}
	ClickCard(t, s, "m-free") // the moving card is not the selected one
	s.Settle(time.Second, 5*time.Second)
	_, y, _, ok := CardPos(s, Columns(t, s), "m-new")
	if !ok {
		t.Fatal("m-new is not drawn")
	}
	// Four changes, over 6 s or up to 24: a loaded machine draws fewer frames, and
	// a mark that stands still has none however long it is watched.
	n := 0
	for range 4 {
		for at, times := range movedCells(s, 6*time.Second) {
			if at[1] != y+1 || s.Cell(at[0], at[1]).Content != "●" {
				t.Errorf("the cell %v (%q) changed %d times: only the mark of the card at work moves", at, s.Cell(at[0], at[1]).Content, times)
				continue
			}
			n += times
		}
		if n >= 4 {
			break
		}
	}
	if n < 4 {
		t.Errorf("the mark of the card at work changed %d times in 24 s, want it to move as the Agents list's does", n)
	}
}

// TestCc1TheMarkStandsStill: the same Board, and nothing of it moves.
func TestCc1TheMarkStandsStill(t *testing.T) {
	for name, act := range map[string]func(w *codeWorld){
		"animations off": func(w *codeWorld) { w.Set("display.animations", "false") },
		"no colour":      func(w *codeWorld) { w.Extra = append(w.Extra, "NO_COLOR=1") },
		"no dispatcher": func(w *codeWorld) {
			if err := w.Bus.ReleaseDispatch(bgCtx(), leaseToken); err != nil {
				w.t.Fatal(err)
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			w := markWorld(t)
			stops := name == "no dispatcher"
			if !stops {
				act(w)
			}
			s := w.Launch(refCols, refRows)
			s.WaitAny(10*time.Second, "m-new")
			s.WaitFor(codeWait, func(string) bool { return strings.HasPrefix(afterBar(second(s, "m-new")), "●") })
			if got := afterBar(second(s, "m-new")); !strings.HasPrefix(got, "●") {
				t.Fatalf("m-new's card says %q, want a ● after its bar", got)
			}
			if stops { // just after it saw the agents, so that what it saw is fresh to the end
				if err := w.putObs(); err != nil {
					t.Fatal(err)
				}
				act(w)
			}
			time.Sleep(6 * time.Second) // a poll, and the other cards' facts
			if stops {                  // what it saw of the agents is still there, and still fresh
				obs, err := w.Bus.Observed(bgCtx())
				if o := obs["coder"]; err != nil || !o.Busy || time.Since(time.UnixMilli(o.At)) > 45*time.Second {
					t.Fatalf("setup: coder's observation is %+v, %v", o, err)
				}
			}
			if moved := movedCells(s, 5*time.Second); len(moved) != 0 {
				t.Errorf("%d cells of the Board changed in 5 s: %v", len(moved), moved)
			}
		})
	}
}

// TestCc1Quiet: a card is quiet when nothing at all moved for 20 minutes: no file,
// no commit, no accept, no turn of its agent, and all of them are known (§4.2).
func TestCc1Quiet(t *testing.T) {
	w := newCodeWorld(t, "cc1")
	type q struct {
		task, owner                string
		accept, commit, file, turn time.Duration // how long ago; turn 0: its terminal is not seen
		quiet                      string        // "" for not quiet
	}
	const m = time.Minute
	cards := []q{
		{"q-all", "agent001", 110 * m, 50 * m, 33 * m, 40 * m, "quiet 33m"},
		{"q-commit", "agent002", 110 * m, 24 * m, 33 * m, 40 * m, "quiet 24m"},
		{"q-turn", "agent003", 110 * m, 50 * m, 33 * m, 22 * m, "quiet 22m"},
		{"q-accept", "agent004", 26 * m, 50 * m, 33 * m, 40 * m, "quiet 26m"},
		{"q-just", "agent005", 110 * m, 50 * m, 21 * m, 40 * m, "quiet 21m"},
		{"n-file", "agent006", 110 * m, 50 * m, 17 * m, 40 * m, ""},
		{"n-commit", "agent007", 110 * m, 17 * m, 33 * m, 40 * m, ""},
		{"n-turn", "agent008", 110 * m, 50 * m, 33 * m, 17 * m, ""},
		{"n-accept", "agent009", 17 * m, 50 * m, 33 * m, 40 * m, ""},
		{"n-unseen", "agent010", 110 * m, 50 * m, 33 * m, 0, ""},
	}
	for _, c := range cards {
		w.agentOn(c.owner, "idle", "", "anthropic")
		w.accept(c.task, c.owner, c.owner+"/"+c.task)
		g := w.worktree(c.task, c.owner+"/"+c.task)
		g.put("b.go", "package a\n")
		commitAgo(g, "b", c.commit)
		g.put("a.go", "package a\n")
		written(t, g, "b.go", c.file+time.Minute)
		written(t, g, "a.go", c.file)
		w.Backdate(c.task, c.accept)
		if c.turn > 0 {
			w.observe(c.owner, false, c.turn)
		}
	}
	w.agentOn("agent011", "working", "", "anthropic")
	for _, n := range []string{"n-second", "busy-one"} { // a busy agent's second card, with nothing new for long
		w.accept(n, "agent011", "agent011/"+n)
		g := w.worktree(n, "agent011/"+n)
		g.put("a.go", "package a\n")
		written(t, g, "a.go", 50*m)
		w.Backdate(n, map[string]time.Duration{"n-second": 70 * m, "busy-one": 60 * m}[n])
	}
	w.observe("agent011", true, m)
	s := w.Launch(refCols, refRows)
	s.WaitAny(10*time.Second, "q-all")
	for _, c := range cards {
		if c.quiet == "" {
			continue
		}
		if !s.WaitFor(codeWait, func(string) bool { return near(second(s, c.task), c.quiet) }) {
			t.Errorf("%s's card says %q, want %q", c.task, second(s, c.task), c.quiet)
		}
	}
	time.Sleep(2 * time.Second)
	for _, n := range []string{"n-file", "n-commit", "n-turn", "n-accept", "n-unseen", "n-second", "busy-one"} {
		l := second(s, n)
		if _, _, ok := bar(l); !ok || strings.Contains(l, "quiet") || strings.Contains(l, "!") {
			t.Errorf("%s's card says %q, want its bar and not quiet", n, l)
		}
	}
	l := second(s, "q-all")
	if i := strings.Index(l, "!"); i < 0 {
		t.Errorf("a quiet card says %q, want its mark !", l)
	} else if _, y, _, ok := CardPos(s, Columns(t, s), "q-all"); ok {
		for _, p := range s.FindAll("!") {
			if p[1] != y+1 {
				continue
			}
			if bold := s.Cell(p[0], p[1]).Style.Attrs&1 != 0; Hue(s.Fg(p[0], p[1])) != "amber" || !bold {
				t.Errorf("its ! is %v, bold %v, want amber and bold", s.Fg(p[0], p[1]), bold)
			}
		}
	}
	ClickCard(t, s, "q-all")
	s.WaitFor(5*time.Second, func(string) bool { return saysNow(s, "w asks agent001.") })
	if !saysNow(s, "Nothing has moved for 33m. w asks agent001.") && !saysNow(s, "Nothing has moved for 34m. w asks agent001.") {
		t.Errorf("the inspector of a quiet card:\n%s", strings.Join(inspector(s), "\n"))
	}
	stepIs(t, s, "q-all", "code", "!", ".*")
}

// TestCc1QuietAtTwentyMinutes (§4.2): a card is not quiet before its newest
// fact is 20 minutes old, and is from then on. Nothing sets busmon's clock, so
// the last file was written 19 min 30 s ago and the test watches it get there.
func TestCc1QuietAtTwentyMinutes(t *testing.T) {
	w := newCodeWorld(t, "cc1")
	w.agentOn("agent001", "idle", "", "anthropic")
	w.accept("q-edge", "agent001", "agent001/q-edge")
	g := w.worktree("q-edge", "agent001/q-edge")
	g.put("b.go", "package a\n")
	commitAgo(g, "b", 50*time.Minute)
	g.put("a.go", "package a\n")
	written(t, g, "b.go", 55*time.Minute)
	w.Backdate("q-edge", 110*time.Minute)
	w.observe("agent001", false, 40*time.Minute)
	last := time.Now().Add(-19*time.Minute - 30*time.Second)
	if err := os.Chtimes(filepath.Join(g.dir, "a.go"), last, last); err != nil {
		t.Fatal(err)
	}
	s := w.Launch(refCols, refRows)
	s.WaitAny(10*time.Second, "q-edge")
	// Not before 20:00, to the instant. After it, 5 s: busmon looks at its clock
	// once a second, and a loaded machine draws late.
	const from, to = 20 * time.Minute, 20*time.Minute + 5*time.Second
	seen := false // its bar with its code read, so that "not quiet" is said of a known card
	for {
		l, age := second(s, "q-edge"), time.Since(last)
		if strings.Contains(l, "quiet") {
			if age < from || age > to || !near(l, "quiet 20m") {
				t.Errorf("the card says %q when its last file is %s old, want quiet 20m from %s, by %s", l, age.Round(time.Millisecond), from, to)
			}
			break
		}
		if d, _, ok := bar(l); ok && d == 3 {
			seen = true
		}
		if age > to {
			t.Fatalf("the card says %q when its last file is %s old, want quiet 20m", l, age.Round(time.Millisecond))
		}
		time.Sleep(20 * time.Millisecond)
	}
	if !seen {
		t.Errorf("setup: the card was never seen with its code read before it was quiet:\n%s", s.Text())
	}
}

// near is whether line has "quiet Nm", or one minute more: the test itself takes time.
func near(line, quiet string) bool {
	var n int
	_, _ = fmt.Sscanf(quiet, "quiet %dm", &n)
	return strings.Contains(line, quiet) || strings.Contains(line, fmt.Sprintf("quiet %dm", n+1))
}

// TestCc1WhatLeavesFirst: at every width the word goes first, then the owner,
// then the bar; a quiet card keeps "quiet 33m". Nothing is half written (§4.3).
func TestCc1WhatLeavesFirst(t *testing.T) {
	w := newCodeWorld(t, "cc1")
	for task, owner := range map[string]string{"w-work": "a-long-name-12", "w-calm": "gemini"} {
		w.agentOn(owner, map[string]string{"a-long-name-12": "working", "gemini": "idle"}[owner], "", "anthropic")
		w.accept(task, owner, owner+"/"+task)
		g := w.worktree(task, owner+"/"+task)
		g.put("a.go", "package a\n")
		written(t, g, "a.go", 33*time.Minute)
		w.Backdate(task, 65*time.Minute)
	}
	w.observe("a-long-name-12", true, time.Minute)
	w.observe("gemini", false, 40*time.Minute)
	work := regexp.MustCompile(`^(a-long-name-12 · )?▰▰▎▱▱▱▱▱ ●( coding)?$`)
	calm := regexp.MustCompile(`^(gemini · )?(▰▰▎▱▱▱▱▱ )?! quiet 3[34]m$`)
	lost := map[string]bool{}
	for _, cols := range []int{236, 190, 160, 140, 120, 110, 100, 90, 80} {
		s := w.Launch(cols, 40)
		s.WaitAny(10*time.Second, "w-work")
		ok := s.WaitFor(codeWait, func(string) bool {
			return work.MatchString(second(s, "w-work")) && calm.MatchString(second(s, "w-calm"))
		})
		a, b := second(s, "w-work"), second(s, "w-calm")
		if !ok {
			t.Errorf("%d columns: the cards say %q and %q", cols, a, b)
			continue
		}
		width := Columns(t, s)["In progress"].Width()
		word, owner := strings.Contains(a, "coding"), strings.Contains(a, "a-long")
		if word && !owner {
			t.Errorf("%d columns: %q keeps its word and not its owner", cols, a)
		}
		_, _, hasBar := bar(b)
		if strings.Contains(b, "gemini") && !hasBar {
			t.Errorf("%d columns: %q keeps its owner and not its bar", cols, b)
		}
		// what is missing did not fit: the column less its frame, edge and gaps, 7 at
		// most, and since cc2 the sign of its one file with its gap
		room := 7
		if inForce(t, "cc2") {
			room += len([]rune(" ±1"))
		}
		for _, m := range []struct {
			name string
			has  bool
			need int
		}{{"word", word, len([]rune("a-long-name-12 · ▰▰▎▱▱▱▱▱ ● coding"))}, {"owner", owner, len([]rune("a-long-name-12 · ▰▰▎▱▱▱▱▱ ●"))},
			{"quiet bar", hasBar, len([]rune("▰▰▎▱▱▱▱▱ ! quiet 33m"))}} {
			lost[m.name] = lost[m.name] || !m.has
			if !m.has && width-room > m.need {
				t.Errorf("%d columns: the %s is left out of a card of a %d cells column: %q, %q", cols, m.name, width, a, b)
			}
		}
		s.close()
	}
	for _, n := range []string{"word", "owner"} {
		if !lost[n] {
			t.Errorf("setup: no width leaves out the %s", n)
		}
	}
}

// TestCc1EachFactOnce: the inspector gives the age once and who asked once, and no
// time is measured against another any more, there or on the Plan tab (§4.4, §4.5).
func TestCc1EachFactOnce(t *testing.T) {
	w := newCodeWorld(t, "cc1")
	for i := range 6 { // a usual length, so that today's line has all it says
		n := fmt.Sprintf("old-%d", i)
		w.Accepted(n, "coder")
		if _, err := w.Bus.CompleteRequest(bgCtx(), n, "coder", "finished"); err != nil {
			t.Fatal(err)
		}
		w.PatchRequest(n, map[string]any{"accepted_at": time.Now().Add(-90 * time.Minute).UnixMilli()})
	}
	w.Plan(`{"plan":"acc","goal":"g","groups":[{"id":"g01","title":"g01"}],"tasks":[{"id":"cc-once","title":"task cc-once","owner":"coder","group":"g01"}]}`, "cc-once")
	w.accept("cc-once", "coder", "coder/cc-once")
	w.Backdate("cc-once", 37*time.Minute)
	none := regexp.MustCompile(`ends ~|estimate ~|no estimate yet|longer than usual|\d%|started \d|accepted \d+m ago|Owner:|Requested by:|Started:|Age:`)
	s := w.Launch(refCols, refRows)
	s.WaitAny(10*time.Second, "cc-once")
	ClickCard(t, s, "cc-once")
	says(t, s, "who asked", "master asked coder at "+time.Now().Add(-37 * time.Minute).Format("15:04")[:2])
	in := strings.Join(inspector(s), "\n")
	if got := len(regexp.MustCompile(`\b3[78]m\b`).FindAllString(in, -1)); got != 1 {
		t.Errorf("the age is given %d times, want once:\n%s", got, in)
	}
	if m := none.FindAllString(in, -1); m != nil {
		t.Errorf("the inspector still says %q:\n%s", m, in)
	}
	s.Press("2")
	s.WaitFor(10*time.Second, func(text string) bool {
		return strings.Contains(text, "task cc-once") && !strings.Contains(text, "Task inspector")
	})
	s.Settle(500*time.Millisecond, 3*time.Second)
	plan := regexp.MustCompile(`ends ~|estimate ~|no estimate yet|longer than usual|~\d+%|started \d`)
	if m := plan.FindAllString(s.Text(), -1); m != nil {
		t.Errorf("the Plan tab still says %q:\n%s", m, s.Text())
	}
}

// TestCc1OnlyReads: a repository whose own settings name programs runs none of
// them, and nothing in it is written (§3).
func TestCc1OnlyReads(t *testing.T) {
	w := newCodeWorld(t, "cc1")
	w.accept("cc-safe", "coder", "coder/cc-safe")
	g := w.worktree("cc-safe", "coder/cc-safe")
	g.put("a.go", "package a\n")
	// Not a .gitattributes: a.go is then the only change, the one F opens on.
	w.write("repo/.git/info/attributes", "*.go filter=evil diff=evil\n")
	w.write("evil", "#!/bin/sh\necho \"$0 $*\" >> "+w.path("ran")+"\ncat\n")
	if err := os.Chmod(w.path("evil"), 0o755); err != nil {
		t.Fatal(err)
	}
	for _, k := range []string{"core.fsmonitor", "filter.evil.clean", "filter.evil.smudge", "diff.external", "diff.evil.command", "diff.evil.textconv"} {
		w.g.git("config", k, w.path("evil"))
	}
	index := strings.TrimSpace(g.git("rev-parse", "--path-format=absolute", "--git-path", "index"))
	past := time.Now().Add(-time.Hour) // a file only touched: git status would note it in the index
	if err := os.Chtimes(filepath.Join(g.dir, "doc.md"), past, past); err != nil {
		t.Fatal(err)
	}
	before, err := os.Stat(index)
	if err != nil {
		t.Fatal(err)
	}
	_ = os.Remove(w.path("ran")) // git config and rev-parse above may run nothing, but be sure
	s := w.Launch(refCols, refRows)
	s.WaitAny(10*time.Second, "cc-safe")
	awaitBar(t, s, "a file written", "cc-safe", 2, "▎")
	time.Sleep(12 * time.Second) // another pass
	if b, err := os.ReadFile(w.path("ran")); err == nil {
		t.Errorf("the repository's programs were run:\n%s", b)
	}
	same := func(when string) {
		t.Helper()
		after, err := os.Stat(index)
		if err != nil {
			t.Fatal(err)
		}
		if !after.ModTime().Equal(before.ModTime()) || after.Size() != before.Size() {
			t.Errorf("%s: the worktree's index was written", when)
		}
	}
	same("on the Board")
	ClickCard(t, s, "cc-safe")
	s.Press("F")                                                                        // the view of its code, whose git is not the Board's
	shown := func(text string) bool { return strings.Contains(text, "func One() int") } // the line a.go lost
	if !s.WaitFor(3*time.Second, shown) {
		s.Press(KeyEnter) // a view that lists the files first
		if !s.WaitFor(codeWait, shown) {
			t.Fatalf("setup: F does not show the change of a.go:\n%s", s.Text())
		}
	}
	s.Settle(300*time.Millisecond, 3*time.Second)
	same("F open")
	if b, err := os.ReadFile(w.path("ran")); err == nil {
		t.Errorf("F open: the repository's programs were run:\n%s", b)
	}
}

// TestCc1Merged: merged is the merge's record; a request closed with none is not
// known (§4.1).
func TestCc1Merged(t *testing.T) {
	w := newCodeWorld(t, "cc1")
	w.accept("d-merged", "coder", "coder/d-merged")
	w.PatchRequest("d-merged", map[string]any{"$state": "done", "commit": fakeHead, "closed_on_merge": map[string]any{"head": fakeHead, "base": "dev"}, "responded_at": time.Now().UnixMilli()})
	w.accept("d-closed", "coder2", "coder2/d-closed")
	if _, err := w.Bus.CompleteRequest(bgCtx(), "d-closed", "coder2", "finished"); err != nil {
		t.Fatal(err)
	}
	s := w.Launch(refCols, refRows)
	ShowDone(t, s)
	s.WaitAny(10*time.Second, "d-merged")
	ClickCard(t, s, "d-merged")
	stepIs(t, s, "d-merged", "merged", "✓", "into dev "+hhmm)
	ClickCard(t, s, "d-closed")
	stepIs(t, s, "d-closed", "merged", `?`, "")
}
