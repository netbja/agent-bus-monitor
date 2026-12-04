package dispatch

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/netbja/agent-bus-monitor/termhost"
)

// security r1 on reviewer-acl-relay 2b: a relayed status's process is the
// owner's only when the holder shows it in the owner's own live terminal of
// the project: that terminal's program, or below it, both start times
// matching (cmd/agentbus termHosts' proof). Existing is not owning.
func TestProcHostOwnerTerm(t *testing.T) {
	ctx := context.Background()
	terms := []termhost.Term{
		{ID: "t-rev", Project: "demo", Name: "reviewer-codex", PID: 100, PIDStart: 10, Alive: true},
		{ID: "t-master", Project: "demo", Name: "master", PID: 200, PIDStart: 20, Alive: true},
		{ID: "t-gone", Project: "demo", Name: "security", PID: 300, PIDStart: 30, Alive: false},
		{ID: "t-other", Project: "other", Name: "foureyes", PID: 400, PIDStart: 40, Alive: true},
	}
	// The process table: pid → (start, parent).
	table := map[int][2]uint64{1: {1, 0}, 100: {10, 1}, 101: {11, 100}, 102: {12, 101}, 200: {20, 1}, 201: {21, 200}, 300: {30, 1}, 301: {31, 300}, 400: {40, 1}, 401: {41, 400}}
	start := func(pid int) (uint64, error) {
		if p, ok := table[pid]; ok {
			return p[0], nil
		}
		return 0, errors.New("no such process")
	}
	anc := func(pid int) []ProcID {
		var out []ProcID
		for p := int(table[pid][1]); p > 0; p = int(table[p][1]) {
			out = append(out, ProcID{PID: p, Start: table[p][0]})
		}
		return out
	}
	h := procHost{project: "demo", terms: func(context.Context) ([]termhost.Term, error) { return terms, nil }, ancestors: anc, procStart: start}
	for _, c := range []struct {
		owner string
		pid   int
		start uint64
		pane  string
	}{
		{"reviewer-codex", 100, 10, "t-rev"}, // the terminal's program
		{"reviewer-codex", 102, 12, "t-rev"}, // below it
		{"reviewer-codex", 102, 99, ""},      // a wrong start
		{"reviewer-codex", 1, 1, ""},         // an ancestor of everything
		{"reviewer-codex", 201, 21, ""},      // master's
		{"master", 201, 21, "t-master"},
		{"security", 301, 31, ""},      // its terminal ended
		{"foureyes", 401, 41, ""},      // another project's
		{"reviewer-codex", 999, 9, ""}, // no process
	} {
		pane, why := h.OwnerTerm(ctx, c.owner, c.pid, c.start)
		if pane != c.pane || (pane == "" && why == "") {
			t.Errorf("%s pid %d start %d: %q %q, want %q", c.owner, c.pid, c.start, pane, why, c.pane)
		}
	}
	// The terminal's own start moved (a pid reused): not it.
	terms[0].PIDStart = 11
	if pane, _ := h.OwnerTerm(ctx, "reviewer-codex", 102, 12); pane != "" {
		t.Errorf("a reused terminal pid proved %q", pane)
	}
	terms[0].PIDStart = 10
	// No holder, or its terminals unreadable: never proved.
	for _, bad := range []procHost{
		{project: "demo", ancestors: anc, procStart: start},
		{project: "demo", terms: func(context.Context) ([]termhost.Term, error) { return nil, errors.New("down") }, ancestors: anc, procStart: start},
	} {
		if pane, why := bad.OwnerTerm(ctx, "reviewer-codex", 100, 10); pane != "" || !strings.Contains(why, "holder") {
			t.Errorf("no holder: %q %q", pane, why)
		}
	}
}
