package main

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"

	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/dispatch"
	"github.com/netbja/agent-bus-monitor/termhost"
)

// security's F1 (pane-close-binds-pid): a snapshot's pane is closed only once
// the holder proves it is that agent's own terminal: alive, in the project,
// named for the role, and its spawned program the snapshot's process or an
// ancestor of it, both with the start times recorded. Anything else, or a
// read that fails, closes nothing.
func TestCloseBoundPane(t *testing.T) {
	snap := bus.AgentSnapshot{Pane: "k/t-sec", PID: 6161, PIDStart: 61}
	own := termhost.Term{ID: "k/t-sec", Project: "demo", Name: "security", PID: 6161, PIDStart: 61, Alive: true}
	launcher := termhost.Term{ID: "k/t-sec", Project: "demo", Name: "security", PID: 600, PIDStart: 6, Alive: true}
	master := termhost.Term{ID: "k/t-sec", Project: "demo", Name: "master", PID: 6161, PIDStart: 61, Alive: true}
	procs := map[int]uint64{6161: 61, 600: 6}
	start := func(pid int) (uint64, error) {
		if s, ok := procs[pid]; ok {
			return s, nil
		}
		return 0, dispatch.ErrNoProcess
	}
	parentIs := func(parent int) func([]int, int) (int, bool) {
		return func(c []int, self int) (int, bool) {
			if self == 6161 && len(c) == 1 && c[0] == parent {
				return parent, true
			}
			return 0, false
		}
	}
	with := func(t termhost.Term, f func(*termhost.Term)) termhost.Term { f(&t); return t }
	cases := map[string]struct {
		terms    []termhost.Term
		termsErr error
		noTerms  bool
		ancestor func([]int, int) (int, bool)
		start    func(int) (uint64, error)
		snap     *bus.AgentSnapshot
		closes   bool
		why      string
	}{
		"its own terminal":        {terms: []termhost.Term{own}, closes: true},
		"its launcher's terminal": {terms: []termhost.Term{launcher}, ancestor: parentIs(600), closes: true},
		"another role's terminal": {terms: []termhost.Term{master}, why: "named master"},
		"not on the holder":       {terms: []termhost.Term{with(own, func(t *termhost.Term) { t.ID = "k/t-other" })}, why: "not on the project's holder"},
		"no terminal at all":      {why: "not on the project's holder"},
		"the holder unreadable":   {termsErr: errors.New("connection refused"), why: "could not be read"},
		"no holder reader":        {noTerms: true, why: "no holder"},
		"an ended terminal":       {terms: []termhost.Term{with(own, func(t *termhost.Term) { t.Alive = false })}, why: "ended"},
		"another project's":       {terms: []termhost.Term{with(own, func(t *termhost.Term) { t.Project = "other" })}, why: "project other"},
		"a pid the holder never spawned": {terms: []termhost.Term{with(own, func(t *termhost.Term) { t.PID = 7000; t.PIDStart = 70 })},
			ancestor: parentIs(600), why: "not an ancestor"},
		"the same pid, another start": {terms: []termhost.Term{with(own, func(t *termhost.Term) { t.PIDStart = 62 })}, why: "start"},
		"no ancestry reader":          {terms: []termhost.Term{launcher}, why: "not an ancestor"},
		"the launcher's pid reused": {terms: []termhost.Term{with(launcher, func(t *termhost.Term) { t.PIDStart = 5 })},
			ancestor: parentIs(600), why: "start"},
		"the snapshot's pid reused": {terms: []termhost.Term{launcher}, ancestor: parentIs(600),
			snap: &bus.AgentSnapshot{Pane: "k/t-sec", PID: 6161, PIDStart: 60}, why: "start"},
		"an unreadable start": {terms: []termhost.Term{launcher}, ancestor: parentIs(600),
			start: func(int) (uint64, error) { return 0, errors.New("permission denied") }, why: "permission denied"},
		"an unverified snapshot": {terms: []termhost.Term{own}, snap: &bus.AgentSnapshot{Pane: "k/t-sec"}, why: "no verified process"},
		"no pane":                {terms: []termhost.Term{own}, snap: &bus.AgentSnapshot{PID: 6161, PIDStart: 61}, why: "no terminal"},
	}
	for name, c := range cases {
		var closed []string
		d := swapDeps{ProcStart: start, Ancestor: c.ancestor,
			Terms: func(_ context.Context, project string) ([]termhost.Term, error) {
				if project != "demo" {
					return nil, nil
				}
				return c.terms, c.termsErr
			},
			ClosePane: func(_ context.Context, pane string) error { closed = append(closed, pane); return nil }}
		if c.noTerms {
			d.Terms = nil
		}
		if c.start != nil {
			d.ProcStart = c.start
		}
		s := snap
		if c.snap != nil {
			s = *c.snap
		}
		err := closeBoundPane(context.Background(), d, "demo", "security", s)
		if c.closes {
			if err != nil || len(closed) != 1 || closed[0] != "k/t-sec" {
				t.Errorf("%s: err %v closed %v", name, err, closed)
			}
			continue
		}
		if err == nil || len(closed) != 0 {
			t.Errorf("%s: err %v closed %v, want a refusal that closes nothing", name, err, closed)
			continue
		}
		if !strings.Contains(err.Error(), c.why) || !strings.Contains(err.Error(), "nothing closed") {
			t.Errorf("%s: %v, want %q and \"nothing closed\"", name, err, c.why)
		}
	}
}

// A close that fails after the proof is that close's own error.
func TestCloseBoundPaneKeepsTheCloseError(t *testing.T) {
	d := swapDeps{ProcStart: func(int) (uint64, error) { return 61, nil },
		Terms: func(context.Context, string) ([]termhost.Term, error) {
			return []termhost.Term{{ID: "k/t", Project: "demo", Name: "security", PID: 6161, PIDStart: 61, Alive: true}}, nil
		},
		ClosePane: func(context.Context, string) error { return context.DeadlineExceeded }}
	err := closeBoundPane(context.Background(), d, "demo", "security", bus.AgentSnapshot{Pane: "k/t", PID: 6161, PIDStart: 61})
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("err %v", err)
	}
}

// The CLI's close (retire, swap) reads the holder's terminals and the process
// table: without them every close would be refused.
func TestRealSwapDepsCanProveATerminal(t *testing.T) {
	d := realSwapDeps(nil, "demo")
	if d.Terms == nil || d.Ancestor == nil || d.ProcStart == nil {
		t.Fatalf("terms %v ancestor %v start %v", d.Terms != nil, d.Ancestor != nil, d.ProcStart != nil)
	}
}

// A terminal whose program the holder did not record (pid 0) never matches:
// the snapshot's pid is verified (> 0), and no ancestry reaches pid 0.
func TestCloseBoundPaneNoRecordedProgram(t *testing.T) {
	var closed int
	d := swapDeps{ProcStart: func(int) (uint64, error) { return 0, nil }, Ancestor: dispatch.AncestorAmong,
		Terms: func(context.Context, string) ([]termhost.Term, error) {
			return []termhost.Term{{ID: "k/t", Project: "demo", Name: "security", Alive: true}}, nil
		},
		ClosePane: func(context.Context, string) error { closed++; return nil }}
	if err := closeBoundPane(context.Background(), d, "demo", "security", bus.AgentSnapshot{Pane: "k/t", PID: os.Getpid(), PIDStart: 1}); err == nil || closed != 0 {
		t.Fatalf("err %v closed %d", err, closed)
	}
}
