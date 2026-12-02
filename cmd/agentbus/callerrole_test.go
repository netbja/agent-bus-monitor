package main

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/netbja/agent-bus-monitor/dispatch"
	"github.com/netbja/agent-bus-monitor/termhost"
)

// reviewer-codex on retro-yes-parser r1: AGENT_BUS_AGENT=master is the
// caller's to set; a master act is proven by the holder. callerIsRole holds
// only when a live terminal of the project, named role, runs the caller or
// an ancestor of it, both start times as recorded; anything else, or a read
// that fails, refuses.
func TestCallerIsRole(t *testing.T) {
	const self = 7070
	master := termhost.Term{ID: "k/t-m", Project: "demo", Name: "master", PID: 700, PIDStart: 7, Alive: true}
	coder := termhost.Term{ID: "k/t-c", Project: "demo", Name: "coder", PID: 700, PIDStart: 7, Alive: true}
	procs := map[int]uint64{self: 77, 700: 7}
	start := func(pid int) (uint64, error) {
		if s, ok := procs[pid]; ok {
			return s, nil
		}
		return 0, dispatch.ErrNoProcess
	}
	under := func(c []int, pid int) (int, bool) {
		if pid == self && len(c) == 1 && c[0] == 700 {
			return 700, true
		}
		return 0, false
	}
	with := func(t termhost.Term, f func(*termhost.Term)) termhost.Term { f(&t); return t }
	cases := map[string]struct {
		terms    []termhost.Term
		termsErr error
		noTerms  bool
		ancestor func([]int, int) (int, bool)
		start    func(int) (uint64, error)
		ok       bool
	}{
		"under master's terminal":   {terms: []termhost.Term{coder, master}, ok: true},
		"under coder's terminal":    {terms: []termhost.Term{coder}},
		"master's of another":       {terms: []termhost.Term{with(master, func(t *termhost.Term) { t.Project = "other" })}},
		"master's ended":            {terms: []termhost.Term{with(master, func(t *termhost.Term) { t.Alive = false })}},
		"master's, not an ancestor": {terms: []termhost.Term{master}, ancestor: func([]int, int) (int, bool) { return 0, false }},
		"master's pid reused":       {terms: []termhost.Term{with(master, func(t *termhost.Term) { t.PIDStart = 8 })}},
		"no holder":                 {noTerms: true},
		"holder unread":             {termsErr: errors.New("socket gone")},
		"own start unread":          {terms: []termhost.Term{master}, start: func(int) (uint64, error) { return 0, errors.New("no /proc") }},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			d := swapDeps{Ancestor: under, ProcStart: start}
			if c.ancestor != nil {
				d.Ancestor = c.ancestor
			}
			if c.start != nil {
				d.ProcStart = c.start
			}
			if !c.noTerms {
				d.Terms = func(_ context.Context, p string) ([]termhost.Term, error) {
					if p != "demo" {
						t.Fatalf("terms of %s", p)
					}
					return c.terms, c.termsErr
				}
			}
			err := callerIsRole(context.Background(), d, "demo", "master", self)
			if c.ok != (err == nil) {
				t.Fatalf("ok %v, err %v", c.ok, err)
			}
			if err != nil && !strings.Contains(err.Error(), "not proven master") {
				t.Fatalf("err %v", err)
			}
		})
	}
}
