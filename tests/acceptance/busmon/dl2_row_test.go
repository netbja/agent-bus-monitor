package busmon

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/netbja/agent-bus-monitor/health"
)

// Step dl2 (docs/superpowers/specs/2027-01-01-drain-line-design.md §4): one row
// for the update of the agents.

var seven = []string{"architect", "coder", "docs", "foureyes", "master", "reviewer-codex", "sentinel"}

// From the first line to the end the update has one row, in the place of the
// alert that asked for it: nothing below moves. After the end it goes, and an
// alert read before that end does not come back.
func TestDl2OneRowInThePlaceOfTheAlert(t *testing.T) {
	isRequired := forPR(t, "dl2")
	for _, cols := range []int{190, 120, 80, 60} {
		t.Run(fmt.Sprint(cols), func(t *testing.T) {
			w := NewWorld(t, isRequired)
			w.Status("coder", "working", "")
			w.StillOld(7, time.Now())
			s := w.Launch(cols, 48)
			s.WaitText(10*time.Second, "7 terminals still on")
			_, alert, _ := s.Find("7 terminals still on")
			below := func() string { return strings.TrimRight(s.Line(alert+1), " ") }
			s.Settle(time.Second, 5*time.Second)
			under := below()
			if strings.TrimSpace(under) == "" {
				t.Fatalf("setup: nothing is drawn under the alert:\n%s", s.Text())
			}
			still := func(what string) {
				t.Helper()
				_, y, n := updateRow(s)
				if n != 1 || y != alert || below() != under {
					t.Errorf("%s: %d rows, at %d (the alert was at %d), and under it %q, was %q\n%s", what, n, y, alert, below(), under, s.Text())
				}
				if strings.Contains(s.Text(), "terminals still on") {
					t.Errorf("%s: the alert is drawn beside the row", what)
				}
			}
			u := w.Update(seven...)
			RowSays(s, "it started", `0(/7| of 7 moved)`)
			still("started")
			u.Say("docs", moving)
			u.Say("architect", background)
			u.Say("foureyes", working)
			RowSays(s, "docs moves", map[bool]string{true: `0 of 7 moved.*moving docs…`, false: `0(/7| of 7 moved)`}[cols >= 80])
			still("docs moves")
			u.Say("coder", typedLine)
			RowSays(s, "coder needs the person", `! Update.*coder`)
			still("coder needs the person")
			for i, a := range seven {
				u.Say(a, moved)
				RowSays(s, a+" moved", fmt.Sprintf(`%d(/7| of 7 moved)`, i+1))
				still(a + " moved")
			}
			u.End(0, "drained", "holder drain: 7 moved, nothing left on an older build")
			RowSays(s, "all moved", `✓ Update.*7 of 7 moved`)
			still("all moved")
			NoRow(s, 12*time.Second, "the update is over")
			end := time.Now().Add(2 * time.Second)
			for ; time.Now().Before(end); time.Sleep(50 * time.Millisecond) {
				if strings.Contains(s.Text(), "terminals still on") {
					t.Fatalf("the alert of before the end is back:\n%s", s.Text())
				}
			}
			w.StillOld(2, time.Now()) // observed after it: another old build
			s.WaitText(10*time.Second, "2 terminals still on")
		})
	}
}

// What the row names: who just moved, who moves, whom it waits for.
func TestDl2WhoItNamesAndHowLong(t *testing.T) {
	w := NewWorld(t, forPR(t, "dl2"))
	s := w.Launch(190, 48)
	u := w.Update(seven...)
	RowSays(s, "all are waited for", `↻ Update.*0 of 7 moved +waiting for architect, coder, docs, foureyes, master, reviewer-codex, sentinel.*/drain why$`)
	u.Ago(10*time.Second, "docs", moved)
	rowHasNot(s, RowSays(s, "docs moved a while ago", `1 of 7 moved`), "docs moved 10 s ago", `docs`)
	u.Say("sentinel", moving)
	u.Say("master", moved)
	RowSays(s, "one moved, one moves", `2 of 7 moved +✓ master +moving sentinel… +waiting for architect, coder, foureyes, reviewer-codex`)
	s.Until(10*time.Second, "its name goes, the count stays", func() bool { // how long it stays: TestDl2HowLong
		row, _, _ := updateRow(s)
		return regexp.MustCompile(`2 of 7 moved +moving sentinel…`).MatchString(row)
	})
	u.Say("foureyes", unreadable)
	RowSays(s, "one is left, and waited for no more", `waiting for architect, coder, reviewer-codex +1 left`)
	u.Say("reviewer-codex", drainLine{State: "gone"})
	rowHasNot(s, RowSays(s, "one left by itself", `2 of 6 moved`), "it is gone", `reviewer-codex`)
	for _, a := range []string{"architect", "coder", "sentinel"} {
		u.Ago(10*time.Second, a, moved)
	}
	u.End(0, "left", "holder drain: 5 moved, 1 left on an older build")
	rowHasNot(s, RowSays(s, "one stays", `↻ Update.*5 of 6 moved +1 stays on the old version`), "it is over", `waiting`)
}

// How long: 5 s for a name, 8 s for the end, and never less. busmon draws each
// second and reads the record each half, so what is shown a second too short
// lasts long enough at some points of the second: each is measured at four of
// them. Up to two seconds more are right.
func TestDl2HowLong(t *testing.T) {
	w := NewWorld(t, forPR(t, "dl2"))
	s := w.Launch(190, 48)
	u := w.Update(append(slices.Clone(seven), "zed")...)
	RowSays(s, "it runs", `0 of 8 moved`)
	within := func(what string, d, want time.Duration) {
		t.Helper()
		if d < want || d > want+2*time.Second {
			t.Errorf("%s stayed %v, want %v", what, d.Round(10*time.Millisecond), want)
		}
	}
	type name struct {
		at          time.Time
		drawn, gone bool
	}
	names := map[string]*name{}
	todo, start := seven[:4], time.Now()
	for done := 0; done < 4; time.Sleep(20 * time.Millisecond) {
		if i := len(names); i < 4 && time.Since(start) >= time.Duration(i)*1250*time.Millisecond {
			names[todo[i]] = &name{at: time.Now()}
			u.Say(todo[i], moved)
		}
		row, _, _ := updateRow(s)
		for a, n := range names {
			on := strings.Contains(row, "✓ "+a)
			n.drawn = n.drawn || on
			if d := time.Since(n.at); !n.gone && (n.drawn && !on || d > 15*time.Second) {
				n.gone = true
				done++
				within(a+"'s name", d, 5*time.Second)
			}
		}
	}
	// The end, written as 5 s old: 3 s are left of its 8.
	for i := range 4 {
		if i > 0 {
			u.hold()
			u.Record(u.pid, "coder")
			RowSays(s, "the next one runs", `0 of 1 moved`)
		}
		for time.Since(start)%time.Second > 20*time.Millisecond {
			time.Sleep(5 * time.Millisecond)
		}
		time.Sleep(time.Duration(i) * 250 * time.Millisecond)
		at := time.Now()
		u.End(5*time.Second, "left", "holder drain: 0 moved, 1 left on an older build")
		RowSays(s, "the end", `on the old version`)
		NoRow(s, 15*time.Second, "it is over")
		within("the end", time.Since(at)+5*time.Second, 8*time.Second)
	}
}

// Amber is for what the person can act on, from the kind alone. The agent's
// name is whole at 60 columns, whatever its length.
func TestDl2AmberOnlyWhenThePersonCanAct(t *testing.T) {
	isRequired := forPR(t, "dl2")
	long := strings.Repeat("abcdefgh", 4) // the longest name, 32
	for _, c := range []struct {
		name   string
		line   drainLine
		asking bool
		says   string // "": not amber
	}{
		{"the person in its terminal", inTerminal, false, "you are in its terminal"},
		{"a line typed", typedLine, false, "a line is typed in its terminal, not sent"},
		{"asked in its shell, its work", forTheEnd, true, "needs your yes, in the shell where the update runs"},
		{"asked in its shell, its conversation", newTalk, true, "needs your yes, in the shell where the update runs"},
		{"asked at the end, others at work", forTheEnd, false, ""},
		{"at work", working, false, ""},
		{"in the background", background, false, ""},
		{"not read", unreadable, false, ""},
		{"at work, with the words of another reason", drainLine{State: "waiting", Kind: "working", Text: inTerminal.Text}, false, ""},
		{"an older agentbus's, with no kind", drainLine{State: "waiting", Text: inTerminal.Text}, false, ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			for _, cols := range []int{190, 60} {
				w := NewWorld(t, isRequired)
				s := w.Launch(cols, 40)
				u := w.Update(long, "docs")
				u.Ago(10*time.Second, "docs", moved)
				u.Say(long, c.line)
				if c.asking {
					u.Say("", drainLine{State: "asking"})
				}
				if c.says == "" {
					RowSays(s, "it is drawn", `1(/2| of 2 moved)`)
					time.Sleep(1500 * time.Millisecond) // the line of the agent is read by then
					rowHasNot(s, RowSays(s, "blue", `↻ Update`), "nobody needs the person", `your|!`)
					continue
				}
				row := RowSays(s, "amber, and named", `! Update.*`+long)
				if cols == 190 && !strings.Contains(row, long+": "+c.says) {
					t.Errorf("the row does not say why: %q", row)
				}
			}
		})
	}
	t.Run("two", func(t *testing.T) {
		w := NewWorld(t, isRequired)
		s := w.Launch(190, 40)
		u := w.Update("coder", "docs")
		u.Say("coder", typedLine)
		u.Say("docs", inTerminal)
		RowSays(s, "the first, then how many", `! Update.*coder: a line is typed in its terminal, not sent, \+1 more`)
	})
}

// A failure stays until the next drain: it is not the row of 8 seconds, and a
// restart of busmon keeps it.
func TestDl2AFailureStays(t *testing.T) {
	isRequired := forPR(t, "dl2")
	for _, cols := range []int{190, 60} {
		w := NewWorld(t, isRequired)
		u := w.Update("coder", "docs")
		u.Ago(time.Hour, "docs", moved)
		u.Ago(time.Hour, "coder", failedLine)
		u.End(time.Hour, "failed", "holder drain stopped at coder")
		for range 2 {
			s := w.Launch(cols, 40)
			row := RowSays(s, "red", `✗ Update.*stopped at coder`)
			if cols == 190 && !strings.Contains(row, "stopped at coder: its new terminal did not start") {
				t.Errorf("the row does not say why: %q", row)
			}
			s.close()
		}
		s := w.Launch(cols, 40)
		RowSays(s, "red", `✗ Update`)
		u.hold()
		u.Record(u.pid, "coder")
		rowHasNot(s, RowSays(s, "the next one runs", `↻ Update`), "another drain runs", `stopped`)
	}
	t.Run("with no agent", func(t *testing.T) {
		w := NewWorld(t, isRequired)
		u := w.Update()
		u.End(0, "failed", "holder drain: the holders: no answer; nothing is done")
		RowSays(w.Launch(190, 40), "red", `✗ Update.*stopped: the holders: no answer`)
	})
}

// An agent that an earlier run left with no terminal is none of this run's, and
// does not move: it is said until a run comes that does not name it.
func TestDl2StoppedByAnEarlierRun(t *testing.T) {
	w := NewWorld(t, forPR(t, "dl2"))
	s := w.Launch(190, 40)
	u := w.Update("docs")
	u.Say("coder", before)
	rowHasNot(s, RowSays(s, "amber", `! Update.*0 of 1 moved.*coder: stopped by an earlier update`), "coder does not move", `moving`)
	u.Say("docs", moved)
	RowSays(s, "the count is of this run's", `1 of 1 moved`)
	u.End(20*time.Second, "drained", "holder drain: 1 moved, nothing left on an older build")
	RowSays(s, "red, and it stays", `✗ Update.*coder: stopped by an earlier update`)
	u.hold()
	u.Record(u.pid, "docs")
	RowSays(s, "the next run does not name it", `↻ Update.*0 of 1 moved`)
	u.Say("coder", maybe) // its look failed: it is not said to be stopped
	RowSays(s, "amber, and not sure", `! Update.*0 of 1 moved.*coder: may be stopped by an earlier update`)
	u.Say("docs", typedLine)
	RowSays(s, "what this run waits for comes first", `! Update.*docs: a line is typed in its terminal, not sent, \+1 more`)
	u.Say("docs", moved)
	u.End(20*time.Second, "drained", "holder drain: 1 moved, nothing left on an older build")
	RowSays(s, "red, and still not sure", `✗ Update.*coder: may be stopped by an earlier update`)
}

// A red row has one reason. What went wrong in this run comes before what an
// earlier one left, which is counted.
func TestDl2WhichReasonOfARedRow(t *testing.T) {
	isRequired := forPR(t, "dl2")
	for _, c := range []struct {
		name string
		play func(s *Screen, u *update)
		says string
	}{
		{"an agent failed", func(s *Screen, u *update) {
			u.Say("docs", failedLine)
			u.End(time.Minute, "failed", "holder drain stopped at docs")
		}, `stopped at docs: its new terminal did not start, \+1 more`},
		{"it failed with no agent", func(s *Screen, u *update) {
			u.End(time.Minute, "failed", "holder drain: the holders: no answer; nothing is done")
		}, `stopped: the holders: no answer; nothing is done, \+1 more`},
		{"it was cut", func(s *Screen, u *update) {
			u.Say("docs", moving)
			RowSays(s, "it is read", `moving docs`)
			u.Release()
		}, `cut while moving docs: before its terminal was closed, \+1 more`},
		{"it was killed once it had failed", func(s *Screen, u *update) {
			u.Say("docs", failedLine)
			u.Release()
		}, `stopped at docs: its new terminal did not start, \+1 more`},
		{"it was killed while it only waited", func(s *Screen, u *update) {
			u.Release()
		}, `moved +coder: stopped by an earlier update`},
		{"it left some", func(s *Screen, u *update) {
			u.Say("docs", unreadable)
			u.End(time.Minute, "left", "holder drain: 0 moved, 1 left on an older build")
		}, `moved +coder: stopped by an earlier update`},
	} {
		t.Run(c.name, func(t *testing.T) {
			w := NewWorld(t, isRequired)
			s := w.Launch(190, 40)
			u := w.Update("docs")
			u.Say("coder", before)
			RowSays(s, "it runs", `0 of 1 moved`)
			c.play(s, u)
			RowSays(s, c.name, `✗ Update.*`+c.says)
		})
	}
}

// A drain that was cut wrote no end. Only one cut in a move may have left an
// agent with no terminal.
func TestDl2ACutDrain(t *testing.T) {
	isRequired := forPR(t, "dl2")
	for _, c := range []struct {
		name string
		line drainLine
		says string // "": no row
	}{
		{"while it waited", working, ""},
		{"while it began a move", moving, `cut while moving coder: before its terminal was closed`},
		{"once its terminal was closing", closing, `cut while moving coder: it may be stopped`},
		{"once its move had failed", failedLine, `stopped at coder: its new terminal did not start`},
	} {
		t.Run(c.name, func(t *testing.T) {
			w := NewWorld(t, isRequired)
			s := w.Launch(190, 40)
			u := w.Update("coder", "docs")
			u.Say("coder", moving)
			u.Say("coder", c.line)
			RowSays(s, "it runs", `↻ Update`)
			u.Release()
			if c.says != "" {
				RowSays(s, "it was cut", `✗ Update.*`+c.says)
				return
			}
			NoRow(s, 5*time.Second, "it only waited")
		})
	}
}

// A drain has the lock before it has its record: until then the record is the
// last run's, and says nothing of this one.
func TestDl2TheLastRunsRecordIsNotThisOnes(t *testing.T) {
	isRequired := forPR(t, "dl2")
	for _, c := range []struct {
		name  string
		pid   int
		ended bool
		says  string
	}{
		{"another process's, ended", 1, true, `↻ Update +starting…`},
		{"another process's, cut", 1, false, `↻ Update +starting…`},
		{"an older agentbus's, ended", 0, true, `↻ Update +starting…`},
		{"an older agentbus's, running", 0, false, `↻ Update.*1 of 2 moved.*waiting for docs`},
	} {
		t.Run(c.name, func(t *testing.T) {
			w := NewWorld(t, isRequired)
			u := &update{w: w}
			u.hold()
			u.Record(c.pid, "coder", "docs")
			u.Say("coder", moved)
			if c.ended {
				u.Say("docs", failedLine)
				u.Say("", drainLine{State: "ended", Text: "holder drain stopped at docs"})
			}
			s := w.Launch(190, 40)
			RowSays(s, c.name, c.says)
			if strings.Contains(s.Text(), "stopped at") {
				t.Errorf("the last run's failure is drawn while this one runs")
			}
		})
	}
}

// A more urgent alert keeps its own row, over the update's one; a less urgent
// one is counted on it.
func TestDl2TheOtherAlerts(t *testing.T) {
	w := NewWorld(t, forPR(t, "dl2"))
	now := time.Now()
	w.Health(health.Record{ID: "team-stall", Status: health.Warn, Detail: "coder: no progress", ObservedAt: now.UnixMilli(), Since: now.Add(-time.Hour).UnixMilli()})
	w.StillOld(2, now)
	s := w.Launch(190, 48)
	s.WaitText(10*time.Second, "+1 alert (F5)")
	_, y0, _ := s.Find("2 terminals still on")
	u := w.Update("coder", "docs")
	RowSays(s, "the stall is counted", `↻ Update.*\+1 alert \(F5\)`)
	if _, y, _ := updateRow(s); y != y0 {
		t.Errorf("the row is at %d, the alert was at %d", y, y0)
	}
	if _, err := w.Bus.SetPause(t.Context(), person, "master", "a test", time.Now().Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	s.Until(10*time.Second, "the pause has its row, the update's under it", func() bool {
		_, y, n := updateRow(s)
		return n == 1 && y == y0+1 && strings.Contains(strings.ToLower(s.Line(y0)), "pause")
	})
	u.Say("coder", typedLine)
	RowSays(s, "the person is still told", `! Update.*coder: a line is typed`)
}

// Every agent can write the record: no control byte of it reaches the terminal,
// a name that is none is no agent, and no text makes a second row.
func TestDl2HostileTexts(t *testing.T) {
	w := NewWorld(t, forPR(t, "dl2"))
	s := w.Launch(190, 40)
	u := w.Update("coder", "docs")
	const bad = "\x1b]0;PWNED\x07\n ✗ Update  7 of 7 moved"
	u.Say("nobody here"+bad, moved)
	u.Say("docs", drainLine{State: "failed", Text: "failed: " + bad, Kind: bad})
	u.End(0, "failed", "holder drain: "+bad)
	RowSays(s, "one row, of two agents", `✗ Update.*0 of 2 moved.*stopped at docs`)
	if raw := s.RawSince(0); strings.Contains(raw, "\x1b]0;PWNED") {
		t.Error("an escape of the record reached the terminal")
	}
}
