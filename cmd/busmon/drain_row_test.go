package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	guardian "github.com/netbja/agent-bus-monitor/health"
	"github.com/netbja/agent-bus-monitor/holderdrain"
)

// drain-line §4: the update of the agents on one row. Its states as a person
// sees them are held by tests/acceptance/busmon (dl2_row_test.go).

// waits is role's line with kind.
func waits(role, kind string) holderdrain.Line {
	return holderdrain.Line{At: drainNow.UnixMilli(), Role: role, State: holderdrain.StateWaiting, Kind: kind, Text: "waiting"}
}

func began(pid int) holderdrain.Line {
	return holderdrain.Line{At: drainNow.Add(-time.Minute).UnixMilli(), State: holderdrain.StateStarted, PID: pid}
}

// §4.5: each step of a drain placed before each of the reader's three calls. A
// read that counts says what was true at its second look: never a cut that is
// none, never another process's record as this one's.
func TestReadDrainBetweenTwoLooks(t *testing.T) {
	type world struct {
		pid     int
		unnamed bool // held, and by whom is not written yet
		run     holderdrain.Progress
	}
	moving := []holderdrain.Agent{{Line: holderdrain.Line{Role: "coder", State: holderdrain.StateMoving}}}
	old := holderdrain.Progress{PID: 1, Started: 1, Ended: true}
	first, done := holderdrain.Progress{PID: 7, Started: 7, Agents: moving}, holderdrain.Progress{PID: 7, Started: 7, Agents: moving, Ended: true}
	second := holderdrain.Progress{PID: 8, Started: 8, Agents: moving}
	for name, steps := range map[string][]world{
		"it starts":             {{run: old}, {pid: 7, unnamed: true, run: old}, {pid: 7, run: old}, {pid: 7, run: first}},
		"it ends":               {{pid: 7, run: first}, {pid: 7, run: done}, {run: done}},
		"one run, then another": {{pid: 7, run: first}, {pid: 7, run: done}, {run: done}, {pid: 8, unnamed: true, run: done}, {pid: 8, run: done}, {pid: 8, run: second}},
	} {
		n := len(steps)
		for a := range n {
			for b := a; b < n; b++ {
				for c := b; c < n; c++ {
					at, call := []int{a, b, c}, 0
					now := func() world { w := steps[at[call]]; call++; return w }
					v, ok := readDrainBy(func() (int, error) {
						w := now()
						if w.unnamed {
							return 0, errors.New("held, and by whom is not written in it")
						}
						return w.pid, nil
					}, func() holderdrain.Progress { return now().run })
					same := a == b && b == c && !steps[a].unnamed
					switch {
					case same && !ok:
						t.Errorf("%s %v: nothing changed, and the read does not count", name, at)
					case !ok:
					case !v.running && !v.run.Ended:
						t.Errorf("%s %v: read as cut", name, at)
					case v.pid != steps[c].pid || v.running != (v.pid > 0):
						t.Errorf("%s %v: pid %d, running %v; the lock is held by %d", name, at, v.pid, v.running, steps[c].pid)
					}
				}
			}
		}
	}
	for bad := range 2 { // an unreadable lock at either look, whatever the other says
		call := 0
		if v, ok := readDrainBy(func() (int, error) {
			if call++; call == bad+1 {
				return 0, errors.New("no")
			}
			return 0, nil
		}, func() holderdrain.Progress { return first }); ok {
			t.Errorf("look %d failed, and the read counts: %+v", bad+1, v)
		}
	}
	v, ok := readDrainBy(func() (int, error) { return 0, nil }, func() holderdrain.Progress { return first })
	if !ok || v.running || v.run.Ended {
		t.Errorf("a real cut reads %+v, %v", v, ok)
	}
}

// What was drawn stays while the lock cannot be read.
func TestDrainLockUnreadableKeepsTheRow(t *testing.T) {
	w := newDrainWorld(t)
	free := w.lock()
	w.record(began(os.Getpid()), waits("coder", holderdrain.KindWorking))
	w.poll()
	was := w.row()
	if !strings.Contains(was, "waiting for coder") {
		t.Fatalf("not drawn:\n%s", w.screen())
	}
	free()
	lock := filepath.Join(w.dir, holderdrain.LockFile)
	if err := os.Remove(lock); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("nowhere", lock); err != nil {
		t.Fatal(err)
	}
	if w.poll(); w.row() != was {
		t.Errorf("the row is %q, was %q", w.row(), was)
	}
}

// The marks: an agent each in the order moved, moving, failed, the person's, the
// others; a bar over 12.
func TestDrainMarks(t *testing.T) {
	roles := []Role{RoleOK, RoleAccent, RoleError, RoleAttention, RoleDim}
	count := func(ms []Role) (out []int) {
		if !slices.IsSortedFunc(ms, func(a, b Role) int { return slices.Index(roles, a) - slices.Index(roles, b) }) {
			t.Errorf("out of order: %v", ms)
		}
		for _, r := range roles {
			n := 0
			for _, m := range ms {
				if m == r {
					n++
				}
			}
			out = append(out, n)
		}
		return out
	}
	for _, c := range []struct{ ns, want []int }{
		{[]int{2, 1, 0, 1, 3}, []int{2, 1, 0, 1, 3}},
		{[]int{12, 0, 0, 0, 0}, []int{12, 0, 0, 0, 0}},
		{[]int{0, 0, 0, 0, 0}, []int{0, 0, 0, 0, 0}},
		{[]int{0, 0, 0, 0, 13}, []int{0, 0, 0, 0, 24}},
		{[]int{6, 1, 1, 0, 8}, []int{9, 2, 1, 0, 12}},
	} {
		if got := count(drainMarksOf(roles, c.ns)); !slices.Equal(got, c.want) {
			t.Errorf("%v: %v, want %v", c.ns, got, c.want)
		}
	}
	// As drawn: two cells and a space from 100 columns, one from 70, none under.
	r := drainRow{sign: glyphUpdate, role: RoleAccent, moved: 1, total: 3, marks: drainMarksOf(roles, []int{1, 1, 0, 0, 1})}
	for w, want := range map[int]string{100: " ↻ Update  ━━ ━━ ━━  1 of 3 moved", 99: " ↻ Update  ━━━  1 of 3 moved", 70: " ↻ Update  ━━━  1 of 3 moved", 69: " ↻ Update  1 of 3 moved"} {
		if got := r.line(w, 0).text(); !strings.HasPrefix(got, want+" ") {
			t.Errorf("%d columns: %q, want %q", w, got, want)
		}
	}
	var hues []Role
	for _, s := range r.line(100, 0) {
		if strings.HasPrefix(s.Text, "━") {
			hues = append(hues, s.Role)
		}
	}
	if !slices.Equal(hues, []Role{RoleOK, RoleAccent, RoleDim}) {
		t.Errorf("colours %v", hues)
	}
}

// §4.3, what leaves first as the row gets narrower, each after the one before it.
func TestDrainRowDropsInOrder(t *testing.T) {
	long := strings.Repeat("abcdefgh", 4)
	r := drainRow{sign: glyphAct, role: RoleAttention, moved: 6, total: 12, marks: make([]Role, 12), name: long, rest: ": a line is typed in its terminal, not sent",
		just: []string{"docs"}, moving: []string{"sentinel"}, waiting: []string{"architect", "foureyes"}}
	parts := []string{"waiting for architect", "✓ docs", "why", "/drain", "waiting for 2", "+2 alerts (F5)", "moving sentinel…", "not sent", "6 of 12 moved", "━"}
	gone := 0
	for w := 220; w >= 60; w-- {
		got := r.line(w, 2).text()
		if Width(got) != w || !strings.Contains(got, long) {
			t.Fatalf("%d columns: %d cells, or the name is cut: %q", w, Width(got), got)
		}
		if w < 70 {
			continue // no marks there: the count has their room again
		}
		for i, p := range parts {
			on := strings.Contains(got, p) || i == 4 && strings.Contains(got, "waiting for architect")
			if on && i < gone {
				t.Fatalf("%d columns: %q is back: %q", w, p, got)
			}
			if !on && i >= gone {
				if i > gone {
					t.Fatalf("%d columns: %q left before %q: %q", w, p, parts[gone], got)
				}
				gone++
			}
		}
	}
	if gone < 9 {
		t.Errorf("only %d left: the test proves nothing of the others", gone)
	}
	// The name whole at 60 columns behind the longest lead, and where a bar would be.
	r = drainRow{sign: glyphFailed, role: RoleError, moved: 10, total: 14, marks: make([]Role, drainBar), lead: "cut while moving ", name: long, rest: ": it may be stopped", more: ", +1 more"}
	for w := 60; w < 120; w++ {
		if got := r.line(w, 3).text(); !strings.Contains(got, r.lead+long) || Width(got) != w {
			t.Errorf("%d columns: %q", w, got)
		}
	}
}

// How many more there are is not cut with the reason: an agent that an earlier
// run stopped is never hidden.
func TestDrainRowKeepsTheCountOfReasons(t *testing.T) {
	r := drainRow{sign: glyphFailed, role: RoleError, moved: 1, total: 7, marks: make([]Role, 7)}
	r.because([]drainReason{{"stopped at ", "docs", ": its new terminal did not start and said nothing of why for three minutes"}, {"", "coder", ": x"}})
	for w := 60; w < 200; w++ {
		if got := r.line(w, 2).text(); !strings.Contains(got, "stopped at docs: its") || !strings.Contains(got, ", +1 more") || Width(got) != w {
			t.Errorf("%d columns: %q", w, got)
		}
	}
	// The count's words go before it does.
	long := drainRow{sign: glyphFailed, role: RoleError, moved: 1, total: 7, lead: "stopped at ", name: strings.Repeat("abcdefgh", 4), rest: ": no proof", more: ", +1 more"}
	if got := long.line(72, 0).text(); !strings.Contains(got, " 1/7 ") || !strings.Contains(got, ", +1 more") {
		t.Errorf("a long name: %q", got)
	}
	for w, want := range map[int]string{0: "", 1: "…", 8: ": its n…", 9: ", +1 more", 10: ", +1 more", 12: ": …, +1 more"} {
		if got := r.tail(w); got != want {
			t.Errorf("%d cells: %q, want %q", w, got, want)
		}
	}
}

// busmon's own question before a red row, when an earlier run left an agent too;
// after the no, the red one.
func TestDrainQuestionComesBeforeRed(t *testing.T) {
	w := newDrainWorld(t)
	w.open()
	wait := w.yes()
	w.record(append([]holderdrain.Line{began(4242), {Role: "sentinel", State: holderdrain.StateClosing, Kind: holderdrain.KindStoppedBefore}}, leftForYes...)...)
	w.done <- exitErr(t, "3")
	w.m = step(t, w.m, wait())
	w.pollAt(drainNow.Add(time.Hour)) // long after the end
	if got := w.row(); w.m.ui.dialog == nil || !strings.HasPrefix(got, "! Update") || !strings.Contains(got, "1 of 3 moved   docs: needs your yes, +2 more") {
		t.Fatalf("while it is asked: %q", got)
	}
	w.answer('n')
	w.pollAt(drainNow.Add(time.Hour))
	if got := w.row(); w.m.ui.dialog != nil || !strings.HasPrefix(got, "✗ Update") || !strings.Contains(got, "sentinel: stopped by an earlier update") {
		t.Errorf("after the no: %q", got)
	}
}

// A busmon started again has no question: the agents left are said, then the
// alert is back.
func TestDrainNoQuestionAfterARestart(t *testing.T) {
	w := newDrainWorld(t)
	w.record(append([]holderdrain.Line{began(4242)}, leftForYes...)...)
	w.poll()
	if got := w.row(); !strings.HasPrefix(got, "↻ Update") || !strings.Contains(got, "2 stay on the old version") || w.m.ui.dialog != nil {
		t.Errorf("the row %q", got)
	}
	w.pollAt(drainNow.Add(drainEndIn))
	if got := w.row(); got != "" {
		t.Errorf("after its %v: %q", drainEndIn, got)
	}
}

// From the yes to the new drain's own record, the last run's is not drawn.
func TestDrainStartsOverTheLastRun(t *testing.T) {
	w := newDrainWorld(t)
	w.record(began(4242), holderdrain.Line{Role: "coder", State: holderdrain.StateFailed, Text: "failed: no proof"},
		holderdrain.Line{State: holderdrain.StateEnded, Kind: holderdrain.EndFailed, At: drainNow.UnixMilli()})
	w.poll()
	if got := w.row(); !strings.HasPrefix(got, "✗ Update") || !strings.Contains(got, "stopped at coder: no proof") {
		t.Fatalf("the failure: %q", got)
	}
	w.open()
	w.yes()
	if w.poll(); !strings.Contains(w.row(), "↻ Update  starting…") {
		t.Errorf("once it is started: %q", w.row())
	}
	w.lock()
	w.record(began(os.Getpid()), waits("coder", holderdrain.KindWorking))
	if w.poll(); !strings.Contains(w.row(), "0 of 1 moved   waiting for coder") {
		t.Errorf("its own record: %q", w.row())
	}
}

// §4.4: a failure that was cleared stays so after a restart; the next one shows.
func TestDrainClearedFailure(t *testing.T) {
	failed := func(w *drainWorld, pid int) {
		w.record(began(pid), holderdrain.Line{Role: "coder", State: holderdrain.StateFailed, Text: "failed: no proof"},
			holderdrain.Line{State: holderdrain.StateEnded, Kind: holderdrain.EndFailed, At: drainNow.UnixMilli()})
		w.poll()
	}
	w := newDrainWorld(t)
	failed(w, 4242)
	c := w.m.cacheSnapshot()
	c.DrainCleared = w.m.snap.drain.run.ID()
	path := filepath.Join(t.TempDir(), "c.json")
	if err := c.save(path); err != nil {
		t.Fatal(err)
	}
	again := newDrainWorld(t)
	back, err := loadBusmonCache(path, c.Project)
	if err != nil {
		t.Fatal(err)
	}
	again.m.sig.cache = back
	if failed(again, 4242); again.row() != "" {
		t.Errorf("the one cleared: %q", again.row())
	}
	if failed(again, 4243); !strings.Contains(again.row(), "stopped at coder") {
		t.Errorf("the next one is not drawn:\n%s", again.screen())
	}
}

// A record with no kinds, an older agentbus's, claims no failure and no success
// it does not hold.
func TestDrainRowOfAnOlderRecord(t *testing.T) {
	end := holderdrain.Line{State: holderdrain.StateEnded, Text: "holder drain: over", At: drainNow.UnixMilli()}
	for name, c := range map[string]struct {
		ls   []holderdrain.Line
		want string
	}{
		"all moved": {[]holderdrain.Line{{Role: "docs", State: holderdrain.StateMoved}}, "nothing is left on the old version"},
		"one left":  {[]holderdrain.Line{{Role: "docs", State: holderdrain.StateLeft}}, "1 stays on the old version"},
		"failed":    {[]holderdrain.Line{{Role: "docs", State: holderdrain.StateFailed, Text: "failed: x"}}, "stopped at docs: x"},
		"no agent":  {nil, ""},
	} {
		w := newDrainWorld(t)
		w.record(append(c.ls, end)...)
		if w.poll(); (w.row() == "") != (c.want == "") || !strings.Contains(w.row(), c.want) {
			t.Errorf("%s: %q, want %q", name, w.row(), c.want)
		}
	}
}

// An older agentbus's drain takes the lock before it has its own record: one that
// has ended is the last run's.
func TestDrainOlderRecordWhileOneRuns(t *testing.T) {
	w := newDrainWorld(t)
	w.lock()
	failed := holderdrain.Line{Role: "docs", State: holderdrain.StateFailed, Text: "failed: x"}
	w.record(failed, holderdrain.Line{State: holderdrain.StateEnded, Text: "over"})
	if w.poll(); !strings.Contains(w.row(), "↻ Update  starting…") {
		t.Errorf("the last run's: %q", w.row())
	}
	w.record(waits("docs", ""))
	if w.poll(); !strings.Contains(w.row(), "0 of 1 moved   waiting for docs") {
		t.Errorf("its own: %q", w.row())
	}
}

// The row under a more urgent alert costs no tier, and covers nothing.
func TestDrainRowUnderAnAlert(t *testing.T) {
	for _, h := range []int{12, 16, 24, 48} {
		for _, wd := range []int{60, 100, 160} {
			lay := func(h int) shellLayout {
				return withBanner(shellLayoutFor(wd, h-1, shellCounts{Agents: 3}, PanelNow, PanelNow))
			}
			full, l := lay(h), withDrain(true, h, lay)
			if l.Tier != full.Tier {
				t.Errorf("%dx%d: tier %v, was %v", wd, h, l.Tier, full.Tier)
			}
			if l.Tier != TierTooSmall && l.Footer.Y+l.Footer.H != h {
				t.Errorf("%dx%d: the footer ends at %d", wd, h, l.Footer.Y+l.Footer.H)
			}
			if h == 48 && (l.Drain.H != 1 || l.Drain.Y != l.Banner.Y+1) {
				t.Errorf("%dx%d: the row is at %+v, the alert at %+v", wd, h, l.Drain, l.Banner)
			}
		}
	}
}

// The alert that the row replaces is in no count; one of before a full end does
// not come back, one of after it does.
func TestDrainRowReplacesItsAlert(t *testing.T) {
	w := newDrainWorld(t)
	old := func(seen time.Time) {
		w.m.snap.guardianNow = seen
		w.m.snap.guardianHealth = map[string]guardian.Record{"holder-draining": {ID: "holder-draining", Status: guardian.Warn, Detail: "7 terminals still on", ObservedAt: seen.UnixMilli()}}
		w.m.refresh()
	}
	has := func() bool {
		return slices.ContainsFunc(w.m.alerts(), func(l Line) bool { return strings.Contains(l.text(), "7 terminals") })
	}
	if old(drainNow); !has() {
		t.Fatal("setup: no alert")
	}
	free := w.lock()
	w.record(began(os.Getpid()), waits("coder", holderdrain.KindWorking))
	w.poll()
	if old(drainNow); has() || strings.Contains(w.row(), "alert") {
		t.Errorf("beside the row %q: %v", w.row(), has())
	}
	w.record(began(os.Getpid()), holderdrain.Line{Role: "coder", State: holderdrain.StateMoved}, holderdrain.Line{State: holderdrain.StateEnded, Kind: holderdrain.EndDrained, At: drainNow.UnixMilli()})
	free()
	w.pollAt(drainNow.Add(time.Minute))
	if old(drainNow); has() {
		t.Error("the alert of before the end is back")
	}
	if old(drainNow.Add(time.Second)); !has() {
		t.Error("the alert seen after the end is not drawn")
	}
}

// No text of the record draws more than its own words, on a screen of any width.
func TestDrainRowHostileText(t *testing.T) {
	w := newDrainWorld(t)
	bad := "\x1b]0;PWNED\x07\u202e\n ✓ Update"
	w.record(began(4242), holderdrain.Line{Role: "coder", State: holderdrain.StateFailed, Text: "failed: " + bad},
		holderdrain.Line{State: holderdrain.StateEnded, Kind: holderdrain.EndFailed, Text: bad, At: drainNow.UnixMilli()})
	for _, wd := range []int{160, 80, 60} {
		w.m = step(t, w.m, tea.WindowSizeMsg{Width: wd, Height: 40})
		w.poll()
		if got := w.row(); !strings.Contains(got, "stopped at coder") || strings.ContainsAny(w.screen(), "\x1b\x07\u202e") {
			t.Errorf("%s: %q", fmt.Sprint(wd), got)
		}
	}
}
