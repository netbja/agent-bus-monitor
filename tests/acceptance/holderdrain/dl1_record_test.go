package holderdrain

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

// Step dl1 (docs/superpowers/specs/2027-01-01-drain-line-design.md §3): what the
// drain writes for busmon's one row: who takes part, why each waits, how it
// ended, and what runs under those it waits for.

// recLine is one line of drain.ndjson, as the spec's §3.1 names its fields.
type recLine struct {
	At    int64  `json:"at"`
	Role  string `json:"role"`
	State string `json:"state"`
	Kind  string `json:"kind"`
	Text  string `json:"text"`
	PID   int    `json:"pid"`
}

func (w *World) record() []recLine {
	w.t.Helper()
	b, err := os.ReadFile(w.ndjson())
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		w.t.Fatal(err)
	}
	var out []recLine
	for sc := bufio.NewScanner(bytes.NewReader(b)); sc.Scan(); {
		var l recLine
		if err := json.Unmarshal(sc.Bytes(), &l); err != nil {
			continue // its last line, half written
		}
		out = append(out, l)
	}
	return out
}

// of is role's lines, in order.
func of(ls []recLine, role string) []recLine {
	return slices.DeleteFunc(slices.Clone(ls), func(l recLine) bool { return l.Role != role })
}

// Recorded waits for a line of role (none: of the run) in state, of kind.
func (w *World) Recorded(role, state, kind string) {
	w.t.Helper()
	end := time.Now().Add(drainTime)
	for !slices.ContainsFunc(of(w.record(), role), func(l recLine) bool { return l.State == state && l.Kind == kind }) {
		if time.Now().After(end) {
			b, _ := os.ReadFile(w.ndjson())
			w.t.Fatalf("no line of %q in state %q with the kind %q:\n%s", role, state, kind, b)
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// endKind is the kind of the record's last line, which is its end.
func (w *World) endKind() string {
	w.t.Helper()
	ls := w.record()
	if len(ls) == 0 || ls[len(ls)-1].State != "ended" {
		w.t.Fatalf("the record does not end with its end: %+v", ls)
	}
	return ls[len(ls)-1].Kind
}

// drainWork is drain.now, as §3.2 gives it.
type drainWork struct {
	PID  int   `json:"pid"`
	At   int64 `json:"at"`
	Work map[string][]struct {
		What string `json:"what"`
		Name string `json:"name"`
		N    int    `json:"n"`
	} `json:"work"`
}

func (w *World) nowFile() string { return w.path("state/agentbus/" + w.Project + "/drain.now") }

func (w *World) now() (drainWork, bool) {
	b, err := os.ReadFile(w.nowFile())
	var v drainWork
	return v, err == nil && json.Unmarshal(b, &v) == nil
}

// has: role's work holds n of what, named name; n 0: at least one.
func (v drainWork) has(role, what, name string, n int) bool {
	for _, g := range v.Work[role] {
		if g.What == what && g.Name == name && (n == 0 && g.N > 0 || g.N == n && n > 0) {
			return true
		}
	}
	return false
}

// Everyone is in the record before anyone moves, so a count is right from its
// first line. It begins with the pid that holds the lock. Each wait has its
// kind, and a drain that moved all says so. What is for busmon alone is not
// printed.
func TestDl1TheRecordNamesEveryoneFirst(t *testing.T) {
	w := NewWorld(t, "dl1")
	w.Team()
	w.Declare("coder", "working")
	w.Busy("docs")
	d := w.Drain()
	w.Recorded("coder", "waiting", "working")
	w.Recorded("docs", "waiting", "background work")
	b, err := os.ReadFile(w.path("state/agentbus/" + w.Project + "/drain.lock"))
	if err != nil {
		t.Fatal(err)
	}
	pid, _ := strconv.Atoi(strings.TrimSpace(string(b)))
	ls := w.record()
	if ls[0].State != "started" || ls[0].PID == 0 || ls[0].PID != pid {
		t.Errorf("the record begins with %+v, and the lock holds %d", ls[0], pid)
	}
	w.Recorded("master", "moved", "")
	ls = w.record()
	first := slices.IndexFunc(ls, func(l recLine) bool { return l.State == "moving" })
	for _, role := range team {
		if first < 0 || !slices.ContainsFunc(ls[:max(first, 0)], func(l recLine) bool {
			return l.Role == role && l.State == "waiting" && l.Kind == "not looked at yet"
		}) {
			t.Errorf("%s is not said to be waited for before the first move: %+v", role, ls)
		}
	}
	w.Declare("coder", "idle")
	w.Free("docs")
	r := d.Ends(0)
	w.hasNot(r, `not looked at yet`)
	if k := w.endKind(); k != "drained" {
		t.Errorf("all moved, and the record ends with the kind %q", k)
	}
	if _, err := os.Stat(w.nowFile()); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("drain.now is still there after the end: %v", err)
	}
}

// An agent that only the person's yes moves: its kind while the question is on
// screen, then once it is left.
func TestDl1TheKindsOfAYes(t *testing.T) {
	w := NewWorld(t, "dl1")
	w.Updated(team, noDispatch)
	w.Free("master", "coder") // docs reports nothing
	w.LoseSession("coder")
	d := w.DrainTTY()
	d.Says(`y/N`)
	w.Recorded("", "asking", "")
	ls := w.record()
	for role, kind := range map[string]string{"docs": "background unknown", "coder": "conversation not resumable"} {
		mine := of(ls, role)
		if l := mine[len(mine)-1]; l.State != "waiting" || l.Kind != kind {
			t.Errorf("the question is open, and %s stands at %+v, want the kind %q", role, l, kind)
		}
	}
	d.Type("n\r")
	d.Ends(3)
	w.Recorded("docs", "left", "background unknown")
	w.Recorded("coder", "left", "conversation not resumable")
	if k := w.endKind(); k != "left" {
		t.Errorf("two are left, and the record ends with the kind %q", k)
	}
}

// How it ended, when it did not move everyone: the person stopped it, or a move
// failed.
func TestDl1TheKindsOfAnEnd(t *testing.T) {
	t.Run("stopped", func(t *testing.T) {
		w := NewWorld(t, "dl1")
		w.Team()
		for _, r := range team {
			w.Declare(r, "working")
		}
		d := w.Drain()
		w.Recorded("coder", "waiting", "working")
		d.Signal(syscall.SIGINT)
		d.Ends(3)
		if k := w.endKind(); k != "stopped" {
			t.Errorf("the person stopped it, and the record ends with the kind %q", k)
		}
	})
	t.Run("failed", func(t *testing.T) {
		w := NewWorld(t, "dl1")
		w.Team()
		w.Fails("coder", 2)
		w.Drain().Ends(1)
		if k := w.endKind(); k != "failed" {
			t.Errorf("a move failed, and the record ends with the kind %q", k)
		}
		if live := w.Live("coder"); len(live) > 0 {
			t.Fatalf("setup: coder runs: %v", live)
		}
		// A holder that answers nothing may hold coder: it is
		// not said to be stopped.
		tp := w.Tap(newBuild, func(f Frame) []byte { return f.Pass() })
		tp.Silence()
		w.Drain().Ends(1)
		if mine := of(w.record(), "coder"); len(mine) != 1 || mine[0].State != "closing" || mine[0].Kind != "perhaps stopped before" {
			t.Errorf("the look at coder failed, and the record says %+v", mine)
		}
		tp.silent.Store(false)
		w.Drain().Ends(0) // coder is not its own to move, and is said to be stopped
		if mine := of(w.record(), "coder"); len(mine) != 1 || mine[0].State != "closing" || mine[0].Kind != "stopped before" {
			t.Errorf("coder was stopped by the run before, and the record says %+v", mine)
		}
	})
}

// An agent that ended while the drain restarted the dispatcher, before any move,
// is brought back by the next drain's own words, as one cut in its move is.
func TestDl1AnAgentLostBeforeAnyMoveKeepsItsWayBack(t *testing.T) {
	w := NewWorld(t, "dl1")
	w.OldTeam(true)
	sessions, old := w.Sessions(team...), w.Dispatcher().PID
	docs := w.OnlyClient("docs")
	d := w.Drain()
	w.Until(drainTime, "the old dispatcher ends", func() bool { return argvOf(old) == "" })
	if err := syscall.Kill(docs, syscall.SIGKILL); err != nil {
		t.Fatal(err)
	}
	d.Ends(1)
	w.Recorded("docs", "failed", "terminal ended")
	for range 2 { // the first drain after it, and the one after that
		r := w.Drain().Ends(0)
		w.has(r, `docs: stopped by an earlier drain: run agentbus .*pop docs`)
		if mine := of(w.record(), "docs"); len(mine) != 1 || mine[0].State != "closing" || mine[0].Kind != "stopped before" {
			t.Errorf("docs was stopped by an earlier run, and the record says %+v", mine)
		}
	}
	cmd, ran := w.Printed(w.Drain().Ends(0), `pop docs`)
	if ran.Code != 0 {
		t.Errorf("`%s`, as printed: %s", cmd, ran)
	}
	w.Moved(sessions)
	w.hasNot(w.Drain().Ends(0), `pop docs`)
}

// An agent whose move failed before its close kept its terminal. If that ends
// later, no drain stopped it, and none says so.
func TestDl1AFailureBeforeTheCloseStoppedNobody(t *testing.T) {
	w := NewWorld(t, "dl1")
	w.Team()
	// As Action.Run writes a failed move (holderdrain/loop.go:249), with the
	// reason of a check before the close (holderdrain/move.go:259).
	w.write("state/agentbus/"+w.Project+"/drain.ndjson",
		`{"at":1798761264000,"role":"docs","state":"failed","text":"failed: the role's intent is not this operation's own; nothing was closed"}`+"\n", 0o600)
	if err := syscall.Kill(w.OnlyClient("docs"), syscall.SIGKILL); err != nil {
		t.Fatal(err)
	}
	w.Until(20*time.Second, "docs' terminal has ended", func() bool { return len(w.Live("docs")) == 0 })
	w.hasNot(w.Drain().Ends(0), `docs: stopped by`)
	if mine := of(w.record(), "docs"); len(mine) > 0 && mine[0].State == "closing" {
		t.Errorf("no drain stopped docs, and the record says %+v", mine)
	}
}

// An agent that leaves the old build by another way is waited for no more.
func TestDl1AnAgentThatLeftByItselfIsGone(t *testing.T) {
	w := NewWorld(t, "dl1")
	w.Team()
	w.Declare("coder", "working")
	w.Declare("docs", "working")
	d := w.Drain()
	w.Recorded("docs", "waiting", "working")
	if err := syscall.Kill(w.OnlyClient("docs"), syscall.SIGKILL); err != nil {
		t.Fatal(err)
	}
	w.Recorded("docs", "gone", "")
	if mine := of(w.record(), "coder"); mine[len(mine)-1].State != "waiting" {
		t.Errorf("coder is still at work: %+v", mine)
	}
	w.Declare("coder", "idle")
	d.Ends(0)
}

// Programs start and end under an agent it waits for: the record gets no line
// of it, and drain.now says what runs.
func TestDl1WhatRunsNow(t *testing.T) {
	w := NewWorld(t, "dl1")
	// Two programs of docs' own, under a shell of its client as a tool's command
	// is: sleep, then, once "two" is there, tail.
	const runs = "  [ ! -x $W/inside/$role ] || $W/inside/$role\n"
	if !strings.Contains(shim, runs) {
		t.Fatal("setup: the client's script has changed")
	}
	w.write("bin/claude", strings.ReplaceAll(strings.Replace(shim, runs,
		"  if [ -e $W/inside/$role ]; then sh $W/inside/$role </dev/null >/dev/null 2>&1 & fi\n", 1), "@W@", w.Root), 0o700)
	w.write("inside/docs", fmt.Sprintf(`until [ -e %[1]s/two ]; do sleep 0.3; done
tail -f /dev/null
:
`, w.Root), 0o600)
	w.Team()
	w.Busy("docs")
	d := w.Drain()
	w.Recorded("docs", "waiting", "background work")
	w.Until(60*time.Second, "drain.now says what docs runs", func() bool {
		v, ok := w.now()
		return ok && v.has("docs", "subagent", "", 1) && v.has("docs", "program", "sleep", 0) && !v.has("docs", "program", "tail", 0)
	})
	v, _ := w.now()
	if ls := w.record(); v.PID == 0 || v.PID != ls[0].PID {
		t.Errorf("drain.now is of the process %d, the record of %d", v.PID, ls[0].PID)
	}
	lines := len(of(w.record(), "docs"))
	w.write("two", "", 0o600)
	w.Until(60*time.Second, "drain.now follows the programs", func() bool {
		v, ok := w.now()
		return ok && v.has("docs", "program", "tail", 0)
	})
	if mine := of(w.record(), "docs"); len(mine) != lines {
		t.Errorf("other programs, the same reason, and docs got a line: %+v", mine)
	}
	d.Signal(syscall.SIGINT) // the fake client reaps no child: docs would not be free again
	d.Ends(3)
	if _, err := os.Stat(w.nowFile()); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("drain.now is still there after a stop: %v", err)
	}
}
