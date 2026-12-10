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

// busmon-agy-p1 item 9 (the person): the footer said again what the header
// says (dispatch, missions), so it keeps only what the header lacks: while
// missions run, "N running · <change> · tests n/m", the count bold, amber
// above 0. Nothing else, and nothing when no mission runs (armed or
// disarmed is the header's missions item now).
func TestServicesLine(t *testing.T) {
	S := " " + GlyphNone + " "
	for name, c := range map[string]struct {
		f     serviceFacts
		want  string
		count Role // the count's role, RoleLine for none
	}{
		"running":           {serviceFacts{missions: "up", run: &missionRun{change: "ci-loop", passed: 2, total: 5}}, "3 running" + S + "ci-loop" + S + "tests 2/5", RoleAttention},
		"all passed":        {serviceFacts{missions: "up", run: &missionRun{change: "ci-loop", passed: 5, total: 5}}, "0 running" + S + "ci-loop" + S + "tests 5/5", RoleText},
		"no run":            {serviceFacts{missions: "up"}, "", RoleLine},
		"no run again":      {serviceFacts{missions: "up"}, "", RoleLine},
		"nothing":           {serviceFacts{}, "", RoleLine},
		"conductor down":    {serviceFacts{missions: "down", run: &missionRun{change: "x", total: 2}}, "", RoleLine},
		"state unknown":     {serviceFacts{missions: "", run: &missionRun{change: "x", total: 1}}, "", RoleLine},
		"missions failed":   {serviceFacts{missions: "failed", run: &missionRun{change: "x", total: 1}}, "", RoleLine}, // the header says failed
		"nothing known yet": {serviceFacts{}, "", RoleLine},
	} {
		l := servicesLine(c.f)
		if got := l.text(); got != c.want {
			t.Errorf("%s: %q, want %q", name, got, c.want)
			continue
		}
		count := RoleLine
		for _, sg := range l {
			if strings.HasSuffix(sg.Text, " running") {
				if !sg.Bold {
					t.Errorf("%s: the count %q is not bold", name, sg.Text)
				}
				count = sg.Role
			}
		}
		if count != c.count {
			t.Errorf("%s: count %v, want %v", name, count, c.count)
		}
	}
}

// busmon-agy-p1 item 9: the header's services carry their own glyphs, a
// square, never an agent's state dot (● ○); the missions item says armed or
// disarmed while the conductor runs (the footer said it before).
func TestHeaderServiceGlyphs(t *testing.T) {
	for _, c := range []struct {
		l    Line
		want string
		role Role
	}{
		{dispatchSeg("ready", false), GlyphServiceUp + " dispatch ready", RoleOK},
		{dispatchSeg("down", false), GlyphServiceOff + " dispatch down", RoleMuted},
		{dispatchSeg("failed", false), GlyphBlocked + " dispatch failed", RoleError},
		{missionsSeg("idle", true, false), GlyphServiceUp + " missions armed", RoleOK},
		{missionsSeg("up", false, false), GlyphServiceOff + " missions disarmed", RoleMuted},
		{missionsSeg("failed", true, false), GlyphBlocked + " missions failed", RoleError},
		{missionsSeg("", false, false), GlyphServiceOff + " missions down", RoleMuted},
		{missionsSeg("up", true, true), GlyphServiceUp + " miss", RoleOK},
	} {
		if got := c.l.text(); got != c.want || c.l[0].Role != c.role {
			t.Errorf("%q in %v, want %q in %v", got, c.l[0].Role, c.want, c.role)
		}
		if strings.Contains(c.l.text(), GlyphWorking) || strings.Contains(c.l.text(), GlyphIdle) {
			t.Errorf("%q: an agent's state dot", c.l.text())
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
	if plain := m.grid().plain(); strings.Contains(plain, "│ conductor") || !strings.Contains(plain, GlyphServiceUp+" missions armed") {
		t.Fatalf("screen:\n%s", plain)
	}
	// a run: its progress under the table
	m.snap.missionRun = &missionRun{change: "ci-loop", passed: 1, total: 3}
	m.refresh()
	if got := m.lists.agents.footer.text(); got != "2 running "+GlyphNone+" ci-loop "+GlyphNone+" tests 1/3" {
		t.Fatalf("footer %q with a run", got)
	}	// a run reads armed even without the armed flag (the old footer's rule)
	m.snap.conductorArmed = false
	m.refresh()
	if plain := m.grid().plain(); !strings.Contains(plain, GlyphServiceUp+" missions armed") {
		t.Fatalf("a run without the flag:\n%s", plain)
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
