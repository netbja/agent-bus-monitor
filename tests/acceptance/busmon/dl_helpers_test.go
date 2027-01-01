package busmon

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"regexp"
	"strings"
	"time"

	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/health"
	"github.com/netbja/agent-bus-monitor/internal/pidlock"
)

// What the tests of the update's row and window (dl2, dl3) share: a drain this
// test plays, by its record, its lock and its drain.now
// (docs/superpowers/specs/2027-01-01-drain-line-design.md §3). The real drain's
// files are held by tests/acceptance/holderdrain (dl1).

// drainLine is one line of drain.ndjson.
type drainLine struct {
	At    int64  `json:"at"`
	Role  string `json:"role,omitempty"`
	State string `json:"state"`
	Kind  string `json:"kind,omitempty"`
	PID   int    `json:"pid,omitempty"`
	Text  string `json:"text,omitempty"`
}

// The texts are the drain's own: skipWhy and obstacles (holderdrain/drain.go,
// record.go), after sayWaiting's "waiting: " (loop.go).
var (
	working    = drainLine{State: "waiting", Kind: "working", Text: "waiting: working"}
	background = drainLine{State: "waiting", Kind: "background work", Text: "waiting: background work: background task ×1, process 'bash'"}
	inTerminal = drainLine{State: "waiting", Kind: "a person active", Text: "waiting: a person is active in its terminal"}
	typedLine  = drainLine{State: "waiting", Kind: "a typed line", Text: "waiting: a line is typed in its input, not sent"}
	forTheEnd  = drainLine{State: "waiting", Kind: "background unknown", Text: "left for the end: its background work cannot be read"}
	newTalk    = drainLine{State: "waiting", Kind: "conversation not resumable", Text: "left for the end: its conversation cannot be resumed: it starts a new one"}
	unreadable = drainLine{State: "left", Kind: "terminal unreadable", Text: "left: its terminal could not be read"}
	moving     = drainLine{State: "moving", Text: "moving"}
	before     = drainLine{State: "closing", Kind: "stopped before"}         // Action.Open carries it over
	maybe      = drainLine{State: "closing", Kind: "perhaps stopped before"} // its look failed
	closing    = drainLine{State: "closing"}
	moved      = drainLine{State: "moved", Text: "moved"}
	lost       = drainLine{State: "failed", Kind: "terminal ended", Text: "failed: its terminal ended while the dispatcher restarted"} // Record.Failed
	failedLine = drainLine{State: "failed", Text: "failed: its new terminal did not start"}
)

// update is a drain played by the test.
type update struct {
	w    *World
	lock *os.File
	pid  int
}

func (w *World) drainFile(name string) string {
	return w.path("state/agentbus/" + w.Project + "/" + name)
}

// Update starts one with agents, each not looked at yet: this process holds its
// lock.
func (w *World) Update(agents ...string) *update {
	w.t.Helper()
	u := &update{w: w, pid: os.Getpid()}
	u.hold()
	u.Record(u.pid, agents...)
	return u
}

// hold takes the lock, and writes no record.
func (u *update) hold() {
	u.w.t.Helper()
	if err := os.MkdirAll(u.w.drainFile(""), 0o700); err != nil {
		u.w.t.Fatal(err)
	}
	var err error
	if u.lock, err = pidlock.Take(u.w.drainFile("drain.lock")); err != nil {
		u.w.t.Fatal(err)
	}
	u.w.t.Cleanup(u.Release)
}

// Release frees the lock, as the end of the drain's process does.
func (u *update) Release() { _ = u.lock.Close() }

// Record begins the record of the run of pid (0: an older agentbus's, which
// names none), in the place of the last one.
func (u *update) Record(pid int, agents ...string) {
	u.w.t.Helper()
	var ls []drainLine
	if pid != 0 {
		ls = append(ls, drainLine{State: "started", PID: pid})
	}
	for _, a := range agents {
		ls = append(ls, drainLine{Role: a, State: "waiting", Kind: "not looked at yet", Text: "waiting: not looked at yet"})
	}
	next := u.w.drainFile("drain.ndjson.new")
	if err := os.WriteFile(next, u.lines(0, ls...), 0o600); err != nil {
		u.w.t.Fatal(err)
	}
	if err := os.Rename(next, u.w.drainFile("drain.ndjson")); err != nil {
		u.w.t.Fatal(err)
	}
}

func (u *update) lines(ago time.Duration, ls ...drainLine) []byte {
	var out []byte
	for _, l := range ls {
		l.At = time.Now().Add(-ago).UnixMilli()
		b, err := json.Marshal(l)
		if err != nil {
			u.w.t.Fatal(err)
		}
		out = append(append(out, b...), '\n')
	}
	return out
}

// Ago adds role's line l, written that long ago.
func (u *update) Ago(ago time.Duration, role string, l drainLine) {
	u.w.t.Helper()
	l.Role = role
	f, err := os.OpenFile(u.w.drainFile("drain.ndjson"), os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		u.w.t.Fatal(err)
	}
	defer f.Close()
	if _, err := f.Write(u.lines(ago, l)); err != nil {
		u.w.t.Fatal(err)
	}
}

// Say adds role's line l, now.
func (u *update) Say(role string, l drainLine) { u.w.t.Helper(); u.Ago(0, role, l) }

// End writes the end, of kind, that long ago, then frees the lock.
func (u *update) End(ago time.Duration, kind, text string) {
	u.w.t.Helper()
	u.Ago(ago, "", drainLine{State: "ended", Kind: kind, Text: text})
	u.Release()
}

// StillOld is the dispatcher's own check, observed at at: n terminals on old
// builds (health.EvaluateHolderDraining, health/holder.go).
func (w *World) StillOld(n int, at time.Time) {
	w.t.Helper()
	w.Health(health.Record{ID: "holder-draining", Status: health.Warn, Detail: fmt.Sprintf("%d terminals still on 3 old builds", n),
		ObservedAt: at.UnixMilli(), Since: at.Add(-time.Hour).UnixMilli()})
}

func (w *World) Health(r health.Record) {
	w.t.Helper()
	b, err := json.Marshal(r)
	if err != nil {
		w.t.Fatal(err)
	}
	if err := w.R.HSet(context.Background(), bus.HealthKey(w.Project), r.ID, string(b)).Err(); err != nil {
		w.t.Fatal(err)
	}
}

var updateSign = regexp.MustCompile(`^ ?[↻!✓✗] Update\b`)

// updateRow is the update's row as drawn, where it is, and how many there are.
func updateRow(s *Screen) (row string, y, n int) {
	y = -1
	for i := range s.rows {
		if l := s.Line(i); updateSign.MatchString(l) {
			if n++; n == 1 {
				row, y = l, i
			}
		}
	}
	return row, y, n
}

// RowSays waits until the one row matches re.
func RowSays(s *Screen, what, re string) string {
	s.t.Helper()
	m := regexp.MustCompile(re)
	s.Until(5*time.Second, what+": "+re, func() bool { r, _, n := updateRow(s); return n == 1 && m.MatchString(r) })
	r, _, _ := updateRow(s)
	return r
}

// NoRow waits until there is none.
func NoRow(s *Screen, d time.Duration, what string) {
	s.t.Helper()
	s.Until(d, "no row: "+what, func() bool { _, _, n := updateRow(s); return n == 0 })
}

// rowHasNot fails the test when re is on the row.
func rowHasNot(s *Screen, row, what, re string) {
	s.t.Helper()
	if regexp.MustCompile(re).MatchString(row) {
		s.t.Errorf("%s, and the row says %q", what, strings.TrimSpace(row))
	}
}

// work is what runs under one agent, a group of drain.now.
type work struct {
	What string `json:"what"`
	Name string `json:"name,omitempty"`
	N    int    `json:"n"`
}

// Now writes drain.now: of is the pid that says it, that long ago.
func (u *update) Now(of int, ago time.Duration, m map[string][]work) {
	u.w.t.Helper()
	b, err := json.Marshal(map[string]any{"pid": of, "at": time.Now().Add(-ago).UnixMilli(), "work": m})
	if err != nil {
		u.w.t.Fatal(err)
	}
	next := u.w.drainFile("drain.now.new")
	if err := os.WriteFile(next, b, 0o600); err != nil {
		u.w.t.Fatal(err)
	}
	if err := os.Rename(next, u.w.drainFile("drain.now")); err != nil {
		u.w.t.Fatal(err)
	}
}

// drainCommand types /drain, as the person does.
func drainCommand(s *Screen) {
	s.t.Helper()
	s.Type("/")
	s.Type("drain")
	s.Type("\r")
}

// windowTitle is on the window's frame alone.
const windowTitle = "Update of the agents"

func windowOpen(s *Screen) bool { return strings.Contains(s.Text(), windowTitle) }

// inWindow is the window's line that holds what, "" when none does.
func inWindow(s *Screen, what string) string {
	x0, y0, ok := s.Find("╭─ " + windowTitle)
	if !ok {
		return ""
	}
	for y := y0 + 1; y < s.rows; y++ {
		l := []rune(s.Line(y))
		if x0 >= len(l) || l[x0] != '│' {
			return ""
		}
		if in := string(l[x0:]); strings.Contains(in, what) {
			return in
		}
	}
	return ""
}

// windowText is the window's text as one line, its frame and its wraps undone.
func windowText(s *Screen) string {
	x0, y0, ok := s.Find("╭─ " + windowTitle)
	if !ok {
		return ""
	}
	var out []string
	for y := y0 + 1; y < s.rows; y++ {
		l := []rune(s.Line(y))
		if x0 >= len(l) || l[x0] != '│' {
			break
		}
		in, _, _ := strings.Cut(string(l[x0+1:]), "│")
		out = append(out, strings.Fields(in)...)
	}
	return strings.Join(out, " ")
}

// WindowHas waits until the window's whole text holds want.
func WindowHas(s *Screen, want string) {
	s.t.Helper()
	s.Until(5*time.Second, "the window holds: "+want, func() bool { return strings.Contains(windowText(s), want) })
}

// WindowSays waits until the window's line of who matches re.
func WindowSays(s *Screen, who, re string) {
	s.t.Helper()
	m := regexp.MustCompile(re)
	s.Until(5*time.Second, "the window says of "+who+": "+re, func() bool { return m.MatchString(inWindow(s, who)) })
}
