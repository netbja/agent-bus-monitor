package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/internal/finedraw"
)

// agents-services-footer (the person): the conductor leaves the Agents table
// for a one-line Services footer, dim, no columns: '⚙ dispatch ok · ⚙
// missions armed (0 running)'; while a mission runs 'missions running ·
// <change> · tests n/m'; a service in trouble says its state in bold, never
// a colour (the three-colour rule, plan-lifecycle §B2.1).
func TestServicesLine(t *testing.T) {
	for name, c := range map[string]struct {
		dispatch, missions string
		armed              bool
		run                *missionRun
		want               string
		bold               string
	}{
		"armed, idle":       {"up", "up", true, nil, GlyphGear + " dispatch ok " + GlyphNone + " " + GlyphGear + " missions armed (0 running)", ""},
		"running":           {"idle", "up", true, &missionRun{change: "ci-loop", passed: 2, total: 5}, GlyphGear + " dispatch ok " + GlyphNone + " " + GlyphGear + " missions running " + GlyphNone + " ci-loop " + GlyphNone + " tests 2/5", ""},
		"not armed":         {"busy", "up", false, nil, GlyphGear + " dispatch ok " + GlyphNone + " " + GlyphGear + " missions ok", ""},
		"no missions":       {"ready", "", false, nil, GlyphGear + " dispatch ok", ""},
		"dispatch down":     {"down", "up", true, nil, GlyphGear + " dispatch down " + GlyphNone + " " + GlyphGear + " missions armed (0 running)", "down"},
		"missions failed":   {"up", "failed", false, nil, GlyphGear + " dispatch ok " + GlyphNone + " " + GlyphGear + " missions failed", "failed"},
		"dispatch gave up":  {"gave-up", "", false, nil, GlyphGear + " dispatch gave up", "gave up"},
		"nothing known yet": {"", "", false, nil, "", ""},
	} {
		l := servicesLine(c.dispatch, c.missions, c.armed, c.run)
		if got := l.text(); got != c.want {
			t.Errorf("%s: %q, want %q", name, got, c.want)
			continue
		}
		for _, s := range l {
			switch {
			case s.Bold:
				if s.Role != RoleText || s.Text != c.bold {
					t.Errorf("%s: bold %q in %v, want only %q plain", name, s.Text, s.Role, c.bold)
				}
			case s.Role != RoleDim:
				t.Errorf("%s: %q in %v, want dim", name, s.Text, s.Role)
			}
		}
	}
}

// The mission read: the first change (by name) with a mission neither
// integrated nor aborted; tests n/m are its missions whose tests passed
// (tested_ok, or integrated) of its missions not aborted. A failed read is
// an error, nothing shown as running.
func TestReadMissionRun(t *testing.T) {
	rec := func(state string, ok bool) string {
		b, _ := json.Marshal(map[string]any{"state": state, "tested_ok": ok})
		return string(b)
	}
	f := &fakeReader{calls: map[string]int{}, changes: []string{"zeta", "alpha", "done"}, missionHashes: map[string]map[string]string{
		"alpha": {"m1": rec("integrated", false), "m2": rec("in_review", true), "m3": rec("requested", false), "m4": rec("aborted", true)},
		"done":  {"m1": rec("integrated", true)},
		"zeta":  {"m1": rec("checking", false)},
	}}
	run, ok, err := readMissionRun(context.Background(), f)
	if err != nil || !ok || run.change != "alpha" || run.passed != 2 || run.total != 3 {
		t.Fatalf("run %+v %v %v", run, ok, err)
	}
	f.missionHashes = map[string]map[string]string{"done": {"m1": rec("integrated", true)}}
	f.changes = []string{"done"}
	if _, ok, err := readMissionRun(context.Background(), f); ok || err != nil {
		t.Fatalf("nothing running: %v %v", ok, err)
	}
	f.missionErr = errors.New("timeout")
	if _, ok, err := readMissionRun(context.Background(), f); ok || err == nil {
		t.Fatalf("a failed read: %v %v", ok, err)
	}
}

// In the shell: no conductor row, the count without it, the footer under
// the table.
func TestAgentsPanelLeavesTheConductorToTheFooter(t *testing.T) {
	m := fixtureShell(t, 140, 40)
	m.snap.agents[bus.ConductorAgent] = &agentState{armed: true}
	m.snap.conductorArmed = true
	m.snap.dispatch, m.snap.missions = "up", "up"
	m.refresh()
	ag := &m.lists.agents
	for _, it := range ag.items {
		if it.Key == bus.ConductorAgent {
			t.Fatal("the conductor is still a row")
		}
	}
	names, _ := visibleAgents(m.snap.agents, m.snap.pilot, true, m.now)
	for _, n := range names {
		if n == bus.ConductorAgent {
			t.Fatal("the conductor is counted as an agent")
		}
	}
	if got := ag.footer.text(); !strings.Contains(got, "missions armed (0 running)") {
		t.Fatalf("footer %q", got)
	}
	if strings.Contains(m.grid().plain(), "│ conductor") || !strings.Contains(m.grid().plain(), "dispatch ok") {
		t.Fatalf("screen:\n%s", m.grid().plain())
	}
}

// The person's goldens: the Agents panel with its Services footer, a mission
// running, at 80 and 120 columns, dark and NO_COLOR.
func TestServicesFooterGoldens(t *testing.T) {
	pinLocal(t)
	for _, pal := range []struct {
		name    string
		noColor bool
	}{{"dark", false}, {"nocolor", true}} {
		for _, size := range [][2]int{{80, 25}, {120, 35}} {
			name := fmt.Sprintf("services-footer-%s-%dx%d.ansi", pal.name, size[0], size[1])
			t.Run(name, func(t *testing.T) {
				withRendering(t, finedraw.ModeFine)
				withPalette(t, "dark", pal.noColor, 1<<24)
				m := fixtureShell(t, size[0], size[1])
				m.snap.agents[bus.ConductorAgent] = &agentState{armed: true}
				m.snap.conductorArmed = true
				m.snap.dispatch, m.snap.missions = "up", "up"
				m.snap.missionRun = &missionRun{change: "ci-loop", passed: 2, total: 5}
				m.refresh()
				m.paint = newPainter(th)
				checkGolden(t, name, m.View().Content+"\n")
			})
		}
	}
}

// The poll records the conductor's live lease and, while a conductor runs,
// the change whose missions run; with none running, nothing.
func TestPollReadsTheServices(t *testing.T) {
	ok := func(state string) string {
		b, _ := json.Marshal(map[string]any{"state": state, "tested_ok": state == "integrated"})
		return string(b)
	}
	f := &fakeReader{calls: map[string]int{}, snaps: map[string]bus.AgentSnapshot{},
		armed: map[string]string{bus.ConductorAgent: "1"}, conductor: true,
		changes: []string{"ci-loop"}, missionHashes: map[string]map[string]string{"ci-loop": {"m1": ok("integrated"), "m2": ok("checking")}}}
	st := &shared{agents: map[string]*agentState{}, budgets: map[string]bus.BudgetSnapshot{}, board: map[string]bus.BoardEntry{}, health: health{ok: true}}
	pollOnce(context.Background(), f, st, 1) // a wake-poll tick: the services are read
	if !st.conductorArmed || st.missionRun == nil || st.missionRun.change != "ci-loop" || st.missionRun.passed != 1 || st.missionRun.total != 2 {
		t.Fatalf("armed %v run %+v", st.conductorArmed, st.missionRun)
	}
	// reviewer-codex: a missions read that fails after a running one claims
	// nothing running; a tick that reads nothing keeps what it had.
	pollOnce(context.Background(), f, st, 2) // not a wake-poll tick
	if st.missionRun == nil {
		t.Fatal("a tick that read nothing dropped the run")
	}
	f.conductorErr = errors.New("timeout")
	pollOnce(context.Background(), f, st, 1)
	if st.missionRun != nil {
		t.Fatalf("a failed read kept the run: %+v", st.missionRun)
	}
	f.conductorErr = nil
	pollOnce(context.Background(), f, st, 1)
	if st.missionRun == nil {
		t.Fatal("read again: no run")
	}
	f.armed, f.conductor = map[string]string{}, false
	pollOnce(context.Background(), f, st, 1) // a wake-poll tick: the services are read
	if st.conductorArmed || st.missionRun != nil {
		t.Fatalf("conductor gone: armed %v run %+v", st.conductorArmed, st.missionRun)
	}
}
