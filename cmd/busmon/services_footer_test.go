package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/internal/finedraw"
)

// agents-footer-dots (the person): each service is a coloured dot and its
// label, no gear. dispatch: green ok, amber paused (the project paused, or
// a quota held), red down; missions: the accent dot armed, a gray hollow
// dot disarmed, the "N running" count bold, amber when N > 0. Labels in the
// text colour, the separators dim; the palette's own roles only, and the
// words say it all without colour (NO_COLOR).
func TestServicesLine(t *testing.T) {
	D, O, S := GlyphDotFull, GlyphDotEmpty, " "+GlyphNone+" "
	for name, c := range map[string]struct {
		f     serviceFacts
		want  string
		dots  []Role // each dot's role, in order
		count Role   // the count's role, RoleLine for none
	}{
		"armed, idle":       {serviceFacts{dispatch: "up", missions: "up", armed: true}, D + " dispatch ok" + S + D + " missions armed" + S + "0 running", []Role{RoleOK, RoleAccent}, RoleText},
		"running":           {serviceFacts{dispatch: "idle", missions: "up", armed: true, run: &missionRun{change: "ci-loop", passed: 2, total: 5}}, D + " dispatch ok" + S + D + " missions armed" + S + "3 running" + S + "ci-loop" + S + "tests 2/5", []Role{RoleOK, RoleAccent}, RoleAttention},
		"disarmed":          {serviceFacts{dispatch: "busy", missions: "up"}, D + " dispatch ok" + S + O + " missions disarmed", []Role{RoleOK, RoleMuted}, RoleLine},
		"no missions":       {serviceFacts{dispatch: "ready"}, D + " dispatch ok", []Role{RoleOK}, RoleLine},
		"paused":            {serviceFacts{dispatch: "up", paused: true}, D + " dispatch paused", []Role{RoleAttention}, RoleLine},
		"quota held":        {serviceFacts{dispatch: "up", held: []string{"anthropic", "xai"}}, D + " dispatch held (anthropic, xai quota)", []Role{RoleAttention}, RoleLine},
		"waiting":           {serviceFacts{dispatch: "waiting-holder"}, D + " dispatch waiting for the holder", []Role{RoleAttention}, RoleLine},
		"dispatch down":     {serviceFacts{dispatch: "down", missions: "up", armed: true}, D + " dispatch down" + S + D + " missions armed" + S + "0 running", []Role{RoleError, RoleAccent}, RoleText},
		"down, paused":      {serviceFacts{dispatch: "down", paused: true}, D + " dispatch down", []Role{RoleError}, RoleLine}, // down says more than paused
		"missions failed":   {serviceFacts{dispatch: "up", missions: "failed"}, D + " dispatch ok" + S + D + " missions failed", []Role{RoleOK, RoleError}, RoleLine},
		"dispatch gave up":  {serviceFacts{dispatch: "gave-up"}, D + " dispatch gave up", []Role{RoleError}, RoleLine},
		"nothing known yet": {serviceFacts{}, "", nil, RoleLine},
	} {
		l := servicesLine(c.f)
		if got := l.text(); got != c.want {
			t.Errorf("%s: %q, want %q", name, got, c.want)
			continue
		}
		var dots []Role
		count := RoleLine
		for _, sg := range l {
			switch {
			case sg.Text == D || sg.Text == O:
				dots = append(dots, sg.Role)
			case strings.HasSuffix(sg.Text, " running"):
				if !sg.Bold {
					t.Errorf("%s: the count %q is not bold", name, sg.Text)
				}
				count = sg.Role
			case strings.HasPrefix(sg.Text, " dispatch") || strings.HasPrefix(sg.Text, " missions"):
				if sg.Role != RoleText {
					t.Errorf("%s: the label %q in %v, want the text colour", name, sg.Text, sg.Role)
				}
			}
		}
		if fmt.Sprint(dots) != fmt.Sprint(c.dots) || count != c.count {
			t.Errorf("%s: dots %v count %v, want %v %v", name, dots, count, c.dots, c.count)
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
	if got := ag.footer.text(); !strings.Contains(got, "missions armed "+GlyphNone+" 0 running") {
		t.Fatalf("footer %q", got)
	}
	if strings.Contains(m.grid().plain(), "│ conductor") || !strings.Contains(m.grid().plain(), "dispatch paused") { // the fixture's project is paused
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

// The providers held now, sorted; a hold already over is none.
func TestHeldProviders(t *testing.T) {
	now := shellNow
	holds := map[string]int64{"xai": now.Add(time.Hour).Unix(), "anthropic": now.Add(time.Minute).Unix(), "google": now.Add(-time.Minute).Unix()}
	if got := heldProviders(holds, now); strings.Join(got, ",") != "anthropic,xai" {
		t.Fatalf("held %v", got)
	}
	if got := heldProviders(nil, now); len(got) != 0 {
		t.Fatalf("none: %v", got)
	}
}
