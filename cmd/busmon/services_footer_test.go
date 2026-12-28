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

// busmon-kanban §7.1: the Agents footer is gone; a run's tests are said beside
// Missions, only while the conductor runs (a failed or down conductor says
// that instead).
func TestHeaderMissionsRunWord(t *testing.T) {
	run := &missionRun{change: "ci-loop", passed: 2, total: 5}
	for name, c := range map[string]struct {
		state string
		run   *missionRun
		want  string
	}{
		"running":         {"up", run, "● Missions tests 2/5"},
		"all passed":      {"up", &missionRun{change: "ci-loop", passed: 5, total: 5}, "● Missions tests 5/5"},
		"no run":          {"up", nil, "● Missions"},
		"conductor down":  {"down", run, "! Missions down"},
		"missions failed": {"failed", run, "! Missions failed"},
	} {
		if got := missionsState(c.state, true, c.run).line("", true).text(); got != c.want {
			t.Errorf("%s: %q, want %q", name, got, c.want)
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

// In the shell: no conductor row, the count without it; the footer under
// the table only while a run's missions are in progress.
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
	// busmon-agy-p1 item 9: no run, no footer; the header says armed
	if got := ag.footer.text(); got != "" {
		t.Fatalf("footer %q with no run", got)
	}
	if plain := m.grid().plain(); strings.Contains(plain, "│ conductor") || !strings.Contains(plain, "● Missions") {
		t.Fatalf("screen:\n%s", plain)
	}
	// a run: its progress in the header, never under the table (busmon-kanban §7.1)
	m.snap.missionRun = &missionRun{change: "ci-loop", passed: 1, total: 3}
	m.refresh()
	if got := m.lists.agents.footer.text(); got != "" {
		t.Fatalf("footer %q with a run", got)
	}
	if plain := m.grid().plain(); !strings.Contains(plain, "● Missions tests 1/3") {
		t.Fatalf("a run, header:\n%s", plain)
	}
	// a run reads armed even without the armed flag (the old footer's rule)
	m.snap.conductorArmed = false
	m.refresh()
	if plain := m.grid().plain(); !strings.Contains(plain, "● Missions tests") {
		t.Fatalf("a run without the flag:\n%s", plain)
	}
}

// The person's goldens: a mission running, its tests in the header's
// missions word, no footer under Agents (busmon-kanban §7.1), at 80, 120 and
// 160 columns, dark and NO_COLOR.
func TestServicesFooterGoldens(t *testing.T) {
	pinLocal(t)
	for _, pal := range []struct {
		name    string
		noColor bool
	}{{"dark", false}, {"nocolor", true}} {
		for _, size := range [][2]int{{80, 25}, {120, 35}, {160, 40}} { // agents-footer-dots: 80, 120, 160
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
