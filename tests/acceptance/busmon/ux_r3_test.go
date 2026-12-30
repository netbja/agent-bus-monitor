package busmon

import (
	"fmt"
	"io"
	"net"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/netbja/agent-bus-monitor/bus"
)

// uxR3 (the redesign's build plan §6.3): what moves on the screen, and what never does.

// r3World has two agents at work and seen busy, and coder2, which only says it works.
func r3World(t *testing.T, animations bool) *World {
	t.Helper()
	w := NewWorld(t, forPR(t, "uxR3"))
	w.Set("waiting.popup_after", `"0"`)
	w.Set("display.animations", fmt.Sprint(animations))
	w.InReview("r-mover", "coder3")
	w.InReview("r-still", "coder4")
	for _, n := range []string{"coder", "architect", "coder2"} {
		w.agentOn(n, "working", "on "+n, "anthropic")
	}
	w.seenBusy("coder", "architect")
	return w
}

// seenBusy is the dispatcher seeing agents' terminals busy, now.
func (w *World) seenBusy(agents ...string) {
	w.t.Helper()
	now := time.Now().UnixMilli()
	obs := map[string]bus.Observation{}
	for _, n := range agents {
		obs[n] = bus.Observation{Busy: true, State: "working", At: now, Since: now - 5_000, PID: os.Getpid()}
	}
	if err := w.Bus.FencedPutObserved(bgCtx(), leaseToken, obs); err != nil {
		w.t.Fatal(err)
	}
}

// dots is each agent's sign and its colour, from its row in the view "all".
func dots(s *Screen, names ...string) map[string]string {
	a, _ := readAgents(s, names...)
	out := map[string]string{}
	for _, r := range a.Rows {
		l := s.Line(r.Y)
		if i := strings.Index(l, "●"); i >= 0 {
			x := cellCol(l, i)
			out[r.Name] = "● " + hexOf(s.Fg(x, r.Y))
			if !greenish(s.Fg(x, r.Y)) {
				out[r.Name] += " not green"
			}
		}
	}
	return out
}

var r3Agents = []string{"master", "coder", "coder2", "coder3", "coder4", "architect"}

// showAllAgents opens the view "all" and waits until every agent of names has a ●.
func showAllAgents(t *testing.T, s *Screen, names ...string) {
	t.Helper()
	s.WaitAny(10*time.Second, "r-mover")
	s.Until(5*time.Second, "E gives every agent a row", func() bool {
		a, ok := readAgents(s, r3Agents...)
		if ok && a.View == viewAll {
			d := dots(s, names...)
			for _, n := range names {
				if d[n] == "" {
					return false
				}
			}
			return true
		}
		if ok {
			s.Press("E")
		}
		return false
	})
}

// watchDots samples the dots for d: every colour of each agent's, how often it
// changed, and at how many moments one of them did.
func watchDots(s *Screen, d time.Duration, names ...string) (looks map[string]map[string]bool, changes map[string]int, moments int) {
	looks, changes = map[string]map[string]bool{}, map[string]int{}
	prev := dots(s, names...)
	for end := time.Now().Add(d); time.Now().Before(end); time.Sleep(30 * time.Millisecond) {
		cur := dots(s, names...)
		moved := false
		for _, n := range names {
			if looks[n] == nil {
				looks[n] = map[string]bool{}
			}
			looks[n][cur[n]] = true
			if cur[n] != prev[n] {
				changes[n]++
				moved = true
			}
		}
		if moved {
			moments++
		}
		prev = cur
	}
	return looks, changes, moments
}

// TestUxR3Dots: the dot of an agent that says it works and is seen busy goes
// through three shades in 2 s, every such dot at the same moment, at most twice a
// second; one that only says so stands still. The sign is always a green ●.
func TestUxR3Dots(t *testing.T) {
	w := r3World(t, true)
	s := w.Launch(refCols, refRows)
	names := []string{"coder", "architect", "coder2"}
	showAllAgents(t, s, names...)
	w.seenBusy("coder", "architect")
	time.Sleep(time.Second)
	looks, changes, moments := watchDots(s, 6*time.Second, names...)
	for _, n := range []string{"coder", "architect"} {
		if len(looks[n]) != 3 || looks[n][""] {
			t.Errorf("%s's dot has the looks %v in 6 s, want ● in three shades", n, looks[n])
		}
		for look := range looks[n] {
			if strings.Contains(look, "not green") {
				t.Errorf("%s's dot is %s", n, look)
			}
		}
		if changes[n] < 9 { // 12 at two a second, some lost to a slow machine
			t.Errorf("%s's dot changed %d times in 6 s, want two a second: down and up in 2 s", n, changes[n])
		}
	}
	if moments > 13 { // a sample may cut one redraw in two
		t.Errorf("the dots changed at %d moments in 6 s, want at most two a second, all on the same tick", moments)
	}
	if changes["coder2"] != 0 || looks["coder2"][""] {
		t.Errorf("coder2 only says it works: its dot changed %d times: %v", changes["coder2"], looks["coder2"])
	}
	for look := range looks["coder2"] {
		if strings.Contains(look, "not green") {
			t.Errorf("coder2's still dot is %s", look)
		}
	}
	if t.Failed() {
		t.Log(s.Text())
	}
}

// TestUxR3NothingMoves: with display.animations off, or with no colour, neither
// a dot nor a background of the page changes, a card that changes column included.
func TestUxR3NothingMoves(t *testing.T) {
	for name, animations := range map[string]bool{"animations off": false, "no colour": true} {
		t.Run(name, func(t *testing.T) {
			w := r3World(t, animations)
			if animations {
				w.Extra = append(w.Extra, "NO_COLOR=1")
			}
			s := w.Launch(refCols, refRows)
			names := []string{"coder", "architect", "coder2"}
			showAllAgents(t, s, names...)
			w.seenBusy("coder", "architect")
			y0 := Columns(t, s)["Review"].Y + 1
			s.Settle(time.Second, 5*time.Second)
			before := s.bgSnapshot(y0, s.rows) // not the text: a card's age counts the seconds
			_, changes, moments := watchDots(s, 5*time.Second, names...)
			if moments != 0 {
				t.Errorf("the dots changed %v times in 5 s", changes)
			}
			if s.bgSnapshot(y0, s.rows) != before {
				t.Errorf("a background of the page changed in 5 s with nothing new")
			}
			if err := w.Bus.BlockRequest(bgCtx(), "r-mover", "coder3", "base red"); err != nil {
				t.Fatal(err)
			}
			s.Until(6*time.Second, "r-mover is in Blocked", func() bool {
				_, _, col, _ := CardPos(s, Columns(t, s), "r-mover")
				return col == "Blocked"
			})
			if n, _ := s.BgChanges(y0, s.rows, 2500*time.Millisecond, 40*time.Millisecond); n != 0 {
				t.Errorf("a card that changes column fades: %d backgrounds changed", n)
			}
		})
	}
}

// TestUxR3DispatcherStopped: its observation still fresh, a stopped dispatcher
// can no longer say who works: from the next poll no dot changes, and each is
// still ●.
func TestUxR3DispatcherStopped(t *testing.T) {
	w := r3World(t, true)
	s := w.Launch(refCols, refRows)
	names := []string{"coder", "architect"}
	showAllAgents(t, s, names...)
	w.seenBusy(names...)
	if _, _, moments := watchDots(s, 4*time.Second, names...); moments == 0 {
		t.Fatalf("no dot moves while the dispatcher runs:\n%s", s.Text())
	}
	w.seenBusy(names...)
	if err := w.Bus.ReleaseDispatch(bgCtx(), leaseToken); err != nil {
		t.Fatal(err)
	}
	time.Sleep(7 * time.Second) // a poll each 5 s
	looks, _, moments := watchDots(s, 5*time.Second, names...)
	if moments != 0 || looks["coder"][""] || looks["architect"][""] {
		t.Errorf("the dispatcher stopped, and the dots changed at %d moments in 5 s: %v", moments, looks)
	}
}

// TestUxR3MergedStaysTwoSeconds: a merged task's card says "merged" for 2 s,
// then leaves the Board; the other card does not move column.
func TestUxR3MergedStaysTwoSeconds(t *testing.T) {
	w := r3World(t, true)
	s := w.Launch(refCols, refRows)
	s.WaitAny(10*time.Second, "r-mover")
	s.Settle(500*time.Millisecond, 3*time.Second)
	shown := func() (says bool, there bool) {
		_, y, _, ok := CardPos(s, Columns(t, s), "r-mover")
		return ok && strings.Contains(s.Line(y)+s.Line(y+1), "merged"), ok
	}
	w.PatchRequest("r-mover", map[string]any{"$state": "done", "closed_on_merge": map[string]any{"head": fakeHead, "base": "dev"}, "commit": fakeHead})
	s.Until(7*time.Second, "r-mover's card says merged", func() bool { says, _ := shown(); return says })
	from := time.Now()
	s.Until(4*time.Second, "then it leaves the Board", func() bool { _, there := shown(); return !there })
	if d := time.Since(from); d < 1500*time.Millisecond || d > 2500*time.Millisecond {
		t.Errorf("the merged card stayed %v, want 2 s", d.Round(100*time.Millisecond))
	}
	if _, _, col, _ := CardPos(s, Columns(t, s), "r-still"); col != "Review" {
		t.Errorf("r-still is in %q, want Review", col)
	}
}

// TestUxR3Tints: a task that changes state tints its row of the Plan, and a new
// message its line of Activity, for 2 s; the start and a change of tab tint
// nothing.
func TestUxR3Tints(t *testing.T) {
	w := r3World(t, true)
	w.Plan(`{"plan":"acc","goal":"g","groups":[{"id":"g01","title":"g01"}],"tasks":[{"id":"r-mover","title":"task r-mover","owner":"coder3","group":"g01"},{"id":"r-still","title":"task r-still","owner":"coder4","group":"g01"}]}`, "r-mover", "r-still")
	s := w.Launch(refCols, refRows)
	s.WaitAny(10*time.Second, "r-mover")
	s.Press("3") // at once: what was there at the start is not new
	if n, _ := s.BgChanges(6, s.rows-2, 2*time.Second, 40*time.Millisecond); n != 0 {
		t.Errorf("Activity at the start: %d backgrounds changed", n)
	}
	tint := func(what, tab string, from int, act func()) {
		t.Helper()
		s.Press(tab)
		s.Settle(300*time.Millisecond, 3*time.Second)
		if n, _ := s.BgChanges(from, s.rows-2, 1500*time.Millisecond, 40*time.Millisecond); n != 0 {
			t.Errorf("%s: %d backgrounds changed on a change of tab", what, n)
		}
		plain := s.bgSnapshot(from, s.rows-2)
		act()
		s.Until(7*time.Second, what+" is tinted", func() bool { return s.bgSnapshot(from, s.rows-2) != plain })
		began := time.Now()
		n, last := s.BgChanges(from, s.rows-2, 3500*time.Millisecond, 40*time.Millisecond)
		if n < 2 || last > 2250*time.Millisecond {
			t.Errorf("%s: %d changes, the last after %v: want a fade over in 2 s", what, n, last)
		}
		if d := time.Since(began); d > 10*time.Second {
			t.Logf("slow machine: %v", d)
		}
	}
	y0 := 6
	tint("the task's row in the Plan", "2", y0, func() {
		if err := w.Bus.BlockRequest(bgCtx(), "r-mover", "coder3", "base red"); err != nil {
			t.Fatal(err)
		}
	})
	tint("a new line in Activity", "3", y0, func() { w.ReportToPerson("coder4", "a line that just came") })
}

// line is the way from busmon to the broker, which a test can cut.
type line struct {
	mu    sync.Mutex
	cut   bool
	conns []net.Conn
}

// viaLine sends busmon to the broker through a line.
func (w *World) viaLine() *line {
	w.t.Helper()
	o := w.R.Options()
	in, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		w.t.Fatal(err)
	}
	l := &line{}
	w.t.Cleanup(func() { _ = in.Close(); l.set(true) })
	w.Extra = append(w.Extra, fmt.Sprintf("REDIS_URL=redis://%s/%d", in.Addr(), o.DB))
	go func() {
		for {
			c, err := in.Accept()
			if err != nil {
				return
			}
			to, err := net.Dial(o.Network, o.Addr)
			if err != nil {
				_ = c.Close()
				continue
			}
			l.mu.Lock()
			l.conns = append(l.conns, c, to)
			if l.cut {
				_, _ = c.Close(), to.Close()
			}
			l.mu.Unlock()
			go func() { _, _ = io.Copy(to, c); _ = to.Close() }()
			go func() { _, _ = io.Copy(c, to); _ = c.Close() }()
		}
	}()
	return l
}

// set cuts the line, or gives it back.
func (l *line) set(cut bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.cut = cut
	if cut {
		for _, c := range l.conns {
			_ = c.Close()
		}
		l.conns = nil
	}
}

// TestUxR3ReconnectionTintsNothing: what happened while the broker did not answer
// is on the screen once it does, on each tab, and nothing of it is tinted.
func TestUxR3ReconnectionTintsNothing(t *testing.T) {
	w := r3World(t, true)
	w.Plan(`{"plan":"acc","goal":"g","groups":[{"id":"g01","title":"g01"}],"tasks":[{"id":"r-mover","title":"task r-mover","owner":"coder3","group":"g01"},{"id":"r-still","title":"task r-still","owner":"coder4","group":"g01"}]}`, "r-mover", "r-still")
	l := w.viaLine()
	s := w.Launch(refCols, refRows)
	s.WaitAny(10*time.Second, "r-mover")
	block := func(task, owner string) func() {
		return func() {
			if err := w.Bus.BlockRequest(bgCtx(), task, owner, "base red"); err != nil {
				t.Fatal(err)
			}
		}
	}
	plan := "" // the Plan as it was, its state line and ages left out
	for _, c := range []struct {
		what, tab string
		act       func()
		there     func() bool
	}{
		{"a card of the Board", "1", block("r-mover", "coder3"), func() bool {
			_, _, col, _ := CardPos(s, Columns(t, s), "r-mover")
			return col == "Blocked"
		}},
		{"a row of the Plan", "2", block("r-still", "coder4"), func() bool { return planStates(s) != plan }},
		{"a line of Activity", "3", func() { w.ReportToPerson("coder4", "said-while-away") }, func() bool { return strings.Contains(s.Text(), "said-while-away") }},
	} {
		s.Press(c.tab)
		s.Settle(500*time.Millisecond, 5*time.Second)
		plan = planStates(s)
		l.set(true)
		time.Sleep(7 * time.Second) // a poll each 5 s: busmon knows it
		c.act()
		l.set(false)
		s.Until(20*time.Second, c.what+" is there after the reconnection", c.there)
		if n, _ := s.BgChanges(6, s.rows-2, 2500*time.Millisecond, 40*time.Millisecond); n != 0 {
			t.Errorf("%s is tinted after a reconnection: %d backgrounds changed", c.what, n)
		}
	}
}

// planStates are the lines of the Plan that count or name a blocked task.
func planStates(s *Screen) string {
	var out []string
	for y := 6; y < s.rows-2; y++ {
		if l := s.Line(y); strings.Contains(strings.ToLower(l), "blocked") {
			out = append(out, l)
		}
	}
	return strings.Join(out, "\n")
}
