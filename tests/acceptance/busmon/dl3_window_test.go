package busmon

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"
)

// Step dl3 (docs/superpowers/specs/2027-01-01-drain-line-design.md §5): the
// window of the update. What its t and s do with real agents is held by
// tests/acceptance/holderdrain.

// A click on the row and /drain open the one window; Esc closes it. /drain
// typed twelve times sends nothing and asks nothing.
func TestDl3WhatOpensIt(t *testing.T) {
	isRequired := forPR(t, "dl3")
	for _, cols := range []int{190, 80, 60} {
		t.Run(fmt.Sprint(cols), func(t *testing.T) {
			w := NewWorld(t, isRequired)
			s := w.Launch(cols, 40)
			u := w.Update("coder", "docs")
			u.Say("docs", moved)
			u.Say("coder", working)
			RowSays(s, "it runs", `1(/2| of 2 moved)`)
			_, y, _ := updateRow(s)
			s.Click(cols/2, y)
			s.WaitText(5*time.Second, windowTitle)
			WindowSays(s, "coder", `coder +working +since \d\d:\d\d`)
			WindowSays(s, "Not moved yet", `Not moved yet 1\b`)
			WindowSays(s, "docs", `docs \d\d:\d\d`)
			if inWindow(s, "Esc close") == "" {
				t.Errorf("the way out is not drawn:\n%s", s.Text())
			}
			s.Press(KeyEsc)
			s.Until(5*time.Second, "Esc closes it", func() bool { return !windowOpen(s) })
			before, err := w.R.Keys(t.Context(), w.Project+":*").Result()
			if err != nil {
				t.Fatal(err)
			}
			for range 12 {
				drainCommand(s)
			}
			s.WaitText(5*time.Second, windowTitle)
			if n := strings.Count(s.Text(), windowTitle); n != 1 || strings.Contains(s.Text(), "y / n ") {
				t.Errorf("%d windows, or a question:\n%s", n, s.Text())
			}
			if after, err := w.R.Keys(t.Context(), w.Project+":*").Result(); err != nil || len(after) != len(before) {
				t.Errorf("the broker has %d keys, had %d (%v)", len(after), len(before), err)
			}
			s.Press(KeyEsc)
			s.Until(5*time.Second, "one Esc closes it", func() bool { return !windowOpen(s) })
		})
	}
}

// What runs under the agent chosen is counted by kind, from drain.now: this
// run's, and fresh.
func TestDl3CountsWhatRuns(t *testing.T) {
	w := NewWorld(t, forPR(t, "dl3"))
	s := w.Launch(190, 44)
	u := w.Update("architect", "coder", "docs")
	u.Say("docs", moved)
	u.Say("architect", background)
	u.Say("coder", background)
	runs := map[string][]work{
		"architect": {{"program", "bash", 5}, {"task", "", 1}, {"subagent", "", 2}, {"program", "holderdrain.tes", 2}, {"program", "busmon.test", 1}, {"broker", "redis-server", 3}, {"others", "", 7}},
		"coder":     {{"program", "sleep", 1}, {"program", "latest", 1}},
	}
	u.Now(u.pid, 0, runs)
	RowSays(s, "it runs", `1 of 3 moved`)
	_, y, _ := updateRow(s)
	s.Click(40, y)
	const all = `1 background task, 2 helper agents, 3 test runs, 3 test brokers, 12 programs`
	WindowSays(s, "▌", `architect +1 background task, 2 helper agents`)
	WindowHas(s, "architect: "+all) // cut on its line, so whole under the list
	WindowSays(s, "architect runs", `bash ×5`)
	if inWindow(s, "coder runs") != "" {
		t.Error("the programs of an agent that is not chosen are listed")
	}
	s.Press(KeyDown)
	WindowSays(s, "coder runs", `sleep`)
	WindowSays(s, "▌", `coder +2 programs`)

	// The chosen agent moved: the next one is chosen, or the last.
	u.Say("coder", moved)
	WindowSays(s, "▌", `architect`)
	for what, now := range map[string]struct {
		pid int
		ago time.Duration
	}{"another run's": {u.pid + 1, 0}, "an old one": {u.pid, 40 * time.Second}} {
		u.Now(now.pid, now.ago, runs)
		WindowSays(s, "▌", `architect +background work +since`)
		if inWindow(s, "architect runs") != "" {
			t.Errorf("%s is listed", what)
		}
		u.Now(u.pid, 0, runs)
		WindowHas(s, "architect: "+all)
	}
}

// On a low screen the list gives way, never the way out nor the agent chosen.
func TestDl3OnALowScreen(t *testing.T) {
	w := NewWorld(t, forPR(t, "dl3"))
	s := w.Launch(80, 24)
	var agents []string
	for i := range 20 {
		agents = append(agents, fmt.Sprintf("agent%02d", i))
	}
	u := w.Update(agents...)
	for _, a := range agents {
		u.Say(a, working)
	}
	RowSays(s, "it runs", `0(/20| of 20 moved)`)
	_, y, _ := updateRow(s)
	s.Click(40, y)
	WindowSays(s, "▌", `agent00`)
	for i := 1; i < 20; i++ {
		s.Press(KeyDown)
		WindowSays(s, "▌", agents[i])
		if inWindow(s, "Esc close") == "" {
			t.Fatalf("the way out is not drawn:\n%s", s.Text())
		}
	}
	// One before it moved: the same agent stays chosen, one place higher.
	s.Press(KeyUp)
	WindowSays(s, "▌", `agent18`)
	u.Say("agent00", moved)
	WindowSays(s, "Moved", `Moved 1\b`)
	WindowSays(s, "▌", `agent18`)
}

// x clears a failure, and it stays cleared; it does nothing while a drain runs.
func TestDl3ClearsAFailure(t *testing.T) {
	w := NewWorld(t, forPR(t, "dl3"))
	u := w.Update("coder", "docs")
	u.Say("docs", moved)
	s := w.Launch(190, 40)
	RowSays(s, "it runs", `1 of 2 moved`)
	drainCommand(s)
	s.WaitText(5*time.Second, windowTitle)
	if inWindow(s, "clear the row") != "" || inWindow(s, "start again") != "" {
		t.Errorf("a failure's keys are offered while it runs:\n%s", s.Text())
	}
	s.Press("x", "s")
	time.Sleep(time.Second)
	if _, _, n := updateRow(s); n != 1 || !windowOpen(s) {
		t.Errorf("x or s acted while it runs:\n%s", s.Text())
	}
	u.Say("coder", closing)
	u.Say("coder", failedLine)
	u.End(0, "failed", "holder drain stopped at coder")
	WindowHas(s, "start again")
	WindowHas(s, "clear the row")
	WindowSays(s, "coder", `its new terminal did not start`)
	WindowHas(s, "coder may have no terminal. Read what to do in drain.log, or in the shell where the update ran. "+fallback(w, "once every holder answers"))
	s.Press("x")
	NoRow(s, 5*time.Second, "cleared")
	if windowOpen(s) {
		t.Error("the window of a cleared failure stays open")
	}
	time.Sleep(time.Second)
	s.close()
	s = w.Launch(190, 40)
	s.Settle(time.Second, 5*time.Second)
	if _, _, n := updateRow(s); n != 0 {
		t.Errorf("a restart brings the cleared failure back:\n%s", s.Text())
	}
	u.hold() // the next one fails too: another failure, not the cleared one
	u.Record(u.pid, "coder")
	u.Say("coder", failedLine)
	u.End(0, "failed", "holder drain stopped at coder")
	RowSays(s, "a new failure", `✗ Update.*stopped at coder`)
}

// fallback is how the window says to start an agent that has no terminal.
func fallback(w *World, when string) string {
	return "If it has none, " + when + ", agentbus holder drain " + w.Project + " in a shell prints the command that starts it again. It also moves the agents that are free."
}

// The window promises a command only for an agent the next drain prints one
// for: its closing began, or it ended before any move.
func TestDl3PromisesTheWayBackOnlyWhenThereIsOne(t *testing.T) {
	isRequired := forPR(t, "dl3")
	for _, c := range []struct {
		name  string
		lines []drainLine
		says  string
		way   bool
	}{
		{"closed, then failed", []drainLine{moving, closing, failedLine}, "coder may have no terminal. Read what to do in drain.log, or in the shell where the update ran. ", true},
		{"ended before any move", []drainLine{lost}, "coder may have no terminal. Read what to do in drain.log, or in the shell where the update ran. ", true},
		{"failed before its close", []drainLine{moving, {State: "failed", Text: "failed: the role's intent is not this operation's own; nothing was closed"}},
			"coder failed before the update closed its terminal. Read why in drain.log, or in the shell where the update ran.", false},
	} {
		t.Run(c.name, func(t *testing.T) {
			w := NewWorld(t, isRequired)
			u := w.Update("coder", "docs")
			u.Say("docs", moved)
			for _, l := range c.lines {
				u.Say("coder", l)
			}
			u.End(0, "failed", "holder drain stopped at coder")
			s := w.Launch(190, 40)
			RowSays(s, "red", `✗ Update.*stopped at coder`)
			drainCommand(s)
			s.WaitText(5*time.Second, windowTitle)
			says := c.says
			if c.way {
				says += fallback(w, "once every holder answers")
			}
			WindowHas(s, says)
			if !c.way && (strings.Contains(windowText(s), "may have no terminal") || strings.Contains(windowText(s), "prints the command")) {
				t.Errorf("a command is promised that no drain prints:\n%s", s.Text())
			}
		})
	}
}

// A cut run, and an agent stopped by an earlier one, are failures too: /drain
// opens the window, which names the command that says how to start the agent
// again, and x clears the row. While a drain runs it offers neither x nor s.
func TestDl3TheWayBackOfAStoppedAgent(t *testing.T) {
	isRequired := forPR(t, "dl3")
	back := func(w *World, when string) string { return "coder may have no terminal. " + fallback(w, when) }
	for _, c := range []struct {
		name  string
		lines []drainLine // coder's
		ended bool
		says  string
	}{
		{"cut in a move", []drainLine{moving, closing}, false, `cut in its move`},
		{"cut before the close", []drainLine{moving}, false, `cut in its move`},
		{"stopped before", []drainLine{before}, true, `stopped by an earlier update`},
		{"perhaps stopped before", []drainLine{maybe}, true, `may be stopped by an earlier update`},
	} {
		t.Run(c.name, func(t *testing.T) {
			w := NewWorld(t, isRequired)
			s := w.Launch(190, 40)
			u := w.Update("docs")
			u.Say("docs", moved)
			for _, l := range c.lines {
				u.Say("coder", l)
			}
			RowSays(s, "it runs", `1 of [12] moved`)
			drainCommand(s)
			s.WaitText(5*time.Second, windowTitle)
			WindowSays(s, "▌", `coder`)
			if c.ended {
				WindowHas(s, back(w, "once this update has ended and every holder answers"))
			}
			if inWindow(s, "clear the row") != "" || inWindow(s, "start again") != "" {
				t.Errorf("a failure's keys are offered while it runs:\n%s", s.Text())
			}
			s.Press(KeyEsc)
			s.Until(5*time.Second, "Esc closes it", func() bool { return !windowOpen(s) })
			if c.ended {
				u.End(time.Minute, "drained", "holder drain: 1 moved, nothing left on an older build")
			} else {
				u.Release()
			}
			RowSays(s, "red", `✗ Update.*coder`)
			drainCommand(s)
			s.WaitText(5*time.Second, windowTitle)
			WindowSays(s, "▌", `coder +`+c.says)
			if slices.Equal(c.lines, []drainLine{moving}) { // the next drain prints nothing of it
				WindowHas(s, "coder was cut before the update closed its terminal.")
				if in := windowText(s); strings.Contains(in, "may have no terminal") || strings.Contains(in, "prints the command") {
					t.Errorf("a command is promised that no drain prints:\n%s", s.Text())
				}
			} else {
				WindowHas(s, back(w, "once every holder answers"))
			}
			WindowHas(s, "start again")
			WindowHas(s, "clear the row")
			s.Press("x")
			NoRow(s, 5*time.Second, "cleared")
		})
	}
}
