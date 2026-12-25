package main

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/x/ansi"
	"github.com/creack/pty"

	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/service"
)

// projectsNow is the goldens' clock.
var projectsNow = time.Date(2026, 12, 22, 16, 6, 0, 0, time.UTC)

// teamRoles are a fixture template's agents, in its tabs' order.
var teamRoles = []string{"master", "coder", "docs", "sentinel"}

// projectFixture is one project of a fixture host.
type projectFixture struct {
	name string
	dir  string // the template's working_dir ("~" is the fixture's home); "" = no template
	// One letter per template role: a alive, d dead, p parked, x dead with an
	// unreadable park record, u no record, h dead since this host's boot, e of
	// another boot and proved before this host's, f of another and proved since.
	agents   string
	services string // dispatch then missions: + runs, - stopped, . not installed
	last     time.Time
	absent   bool // the broker holds nothing of it
	strays   int  // live agents no template names
	suspend  bool
	recHost  string // the host its broker records name: "" = no record
	recs     string // what they say of dispatch then missions: + refreshed, ~ up but not refreshed, - stopped, . nothing
}

// projectsHost is a host with fixtures: its templates, services and broker.
func projectsHost(t *testing.T, fixtures ...projectFixture) (projectsDeps, *fakeManager, string) {
	t.Helper()
	home := t.TempDir()
	dir := filepath.Join(home, "templates")
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	m, byName := newFakeManager(), map[string]projectFixture{}
	for _, f := range fixtures {
		byName[f.name] = f
		for i, c := range f.services {
			if c != '.' {
				k := service.Kinds[i]
				m.Specs[f.name+"/"+k] = service.Spec{Project: f.name, Kind: k}
				m.Active[f.name+"/"+k] = c == '+'
			}
		}
		if f.dir == "" {
			continue
		}
		work, _ := json.Marshal(strings.Replace(f.dir, "~", home, 1)) // TOML reads JSON's escapes
		tpl := fmt.Sprintf("name = %q\nworking_dir = %s\n[[tabs]]\nname = \"busmon\"\ncommand = \"busmon --project %s\"\n",
			f.name, work, f.name)
		for _, r := range teamRoles[:len(f.agents)] {
			tpl += fmt.Sprintf("[[tabs]]\nname = %q\ncommand = \"agent-launch %s %s\"\n", r, r, f.name)
		}
		if err := os.WriteFile(filepath.Join(dir, f.name+".toml"), []byte(tpl), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	env := map[string]string{"AGENTBUS_PROJECTS_DIR": dir, "HOME": home}
	const alive, dead = 1, 2
	bootAt := projectsNow.Add(-5 * 24 * time.Hour)
	return projectsDeps{
		Host: "here", Boot: "boot-here", BootAt: bootAt,
		Records: func(p string) (projectRecords, error) {
			f, r := byName[p], projectRecords{now: projectsNow, services: map[string]bus.ServiceRecord{}}
			if f.recHost != "" {
				r.install = &bus.ServicesInstall{Host: f.recHost}
			}
			for i, c := range f.recs {
				rec := bus.ServiceRecord{Host: f.recHost, State: "ready", At: projectsNow.Add(-4 * time.Second).UnixMilli()}
				switch c {
				case '.':
					continue
				case '-':
					rec.State = "stopped"
				case '~':
					rec.At = projectsNow.Add(-time.Hour).UnixMilli()
				}
				r.services[service.Kinds[i]] = rec
			}
			return r, nil
		},
		Env: func(k string) string { return env[k] },
		Now: func() time.Time { return projectsNow },
		Keys: func(_ context.Context, p string) ([]string, error) {
			if f, ok := byName[p]; ok && !f.absent {
				return []string{p + ":status"}, nil
			}
			return nil, nil
		},
		Broker: func(context.Context) ([]bus.ProjectSummary, error) {
			var out []bus.ProjectSummary
			for _, f := range fixtures {
				if !f.absent {
					s := bus.ProjectSummary{Project: f.name}
					if !f.last.IsZero() {
						s.LastTS = f.last.UnixMilli()
					}
					out = append(out, s)
				}
			}
			return out, nil
		},
		Agents: func(p string) (map[string]bus.AgentSnapshot, error) {
			snaps := map[string]bus.AgentSnapshot{}
			for i, c := range byName[p].agents {
				switch c {
				case 'a':
					snaps[teamRoles[i]] = bus.AgentSnapshot{PID: alive, PIDStart: 5}
				case 'd', 'p', 'x':
					snaps[teamRoles[i]] = bus.AgentSnapshot{PID: dead, PIDStart: 5}
				case 'h':
					snaps[teamRoles[i]] = bus.AgentSnapshot{PID: dead, PIDStart: 5, BootID: "boot-here", IdentTS: projectsNow.UnixMilli()}
				case 'e':
					snaps[teamRoles[i]] = bus.AgentSnapshot{PID: dead, PIDStart: 5, BootID: "boot-2", IdentTS: bootAt.Add(-time.Hour).UnixMilli()}
				case 'f':
					snaps[teamRoles[i]] = bus.AgentSnapshot{PID: dead, PIDStart: 5, BootID: "boot-2", IdentTS: bootAt.Add(time.Hour).UnixMilli()}
				}
			}
			for i := range byName[p].strays {
				snaps[fmt.Sprintf("stray%d", i)] = bus.AgentSnapshot{PID: alive, PIDStart: 5}
			}
			return snaps, nil
		},
		Parked: func(p string, _ map[string]bus.AgentSnapshot) (parked, unread map[string]bool, err error) {
			parked, unread = map[string]bool{}, map[string]bool{}
			for i, c := range byName[p].agents {
				parked[teamRoles[i]], unread[teamRoles[i]] = c == 'p', c == 'x'
			}
			return parked, unread, nil
		},
		Pause: func(p string) (*bus.PauseRecord, error) {
			if byName[p].suspend {
				return &bus.PauseRecord{Kind: bus.PauseKindSuspend}, nil
			}
			return nil, nil
		},
		ProcStart: func(pid int) (uint64, error) {
			if pid == alive {
				return 5, nil
			}
			return 0, os.ErrNotExist
		},
		Services: func() (service.Manager, string) { return m, "" },
	}, m, home
}

// brokerDown makes every broker read of d fail with err.
func brokerDown(d *projectsDeps, err error) {
	d.Keys = func(context.Context, string) ([]string, error) { return nil, err }
	d.Broker = func(context.Context) ([]bus.ProjectSummary, error) { return nil, err }
	d.Agents = func(string) (map[string]bus.AgentSnapshot, error) { return nil, err }
	d.Pause = func(string) (*bus.PauseRecord, error) { return nil, err }
}

func projectsText(t *testing.T, d projectsDeps) string {
	t.Helper()
	var out, errw bytes.Buffer
	if code := runProjects(nil, d, &out, &errw); code != 0 || errw.Len() > 0 {
		t.Fatalf("code %d, stderr %q", code, errw.String())
	}
	return out.String()
}

// projectStates is the state --json gives each project.
func projectStates(t *testing.T, d projectsDeps) map[string]string {
	t.Helper()
	var out, errw bytes.Buffer
	if code := runProjects([]string{"--json"}, d, &out, &errw); code != 0 {
		t.Fatalf("code %d, stderr %q", code, errw.String())
	}
	var lines []struct{ Name, State string }
	if err := json.Unmarshal(out.Bytes(), &lines); err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	for _, l := range lines {
		got[l.Name] = l.State
	}
	return got
}

func day(month time.Month, d, h, m int) time.Time {
	return time.Date(2026, month, d, h, m, 0, 0, time.UTC)
}

// everyGroup has at least one project in each of the five groups; its stopped
// ones are the layout sample of the person's directive.
func everyGroup() []projectFixture {
	return []projectFixture{
		{name: "acme-shop", dir: "/srv/acme-shop", agents: "aaap", services: "++", last: day(12, 22, 16, 3)},
		{name: "agent-bus-monitor", dir: "~/projects_ghb/agent-bus-monitor", agents: "duuu", services: "--", last: day(12, 22, 15, 54)},
		{name: "demo", dir: "~/work/demo", agents: "addu", services: "+-", last: day(12, 22, 13, 0)},
		{name: "demo-dba", dir: "~/projects_ghb/demo-dba", agents: "dddd", services: "--", last: day(12, 21, 18, 40)},
		{name: "jenkins-owasp", dir: "~/repos_local/jenkins", agents: "dddd", services: "..", last: day(10, 2, 9, 0)},
		{name: "ledger", dir: "~/work/ledger", agents: "aa", services: "--", last: projectsNow},
		{name: "morning-check", dir: "~/projects_ghb/morning-check", agents: "dddd", services: "--", last: day(12, 9, 8, 0)},
		{name: "new-site", dir: "~/work/new-site", agents: "uuuu", services: "..", absent: true},
		{name: "old-probe", last: day(12, 1, 10, 0)},
		{name: "orphan", services: "-.", absent: true},
	}
}

func TestProjectsGoldenEachGroup(t *testing.T) {
	d, _, _ := projectsHost(t, everyGroup()...)
	checkGolden(t, "projects-groups.golden", projectsText(t, d))
}

// The person's layout sample, column for column.
func TestProjectsStoppedRowsAreTheSample(t *testing.T) {
	d, _, _ := projectsHost(t, everyGroup()...)
	got := projectsText(t, d)
	want := strings.Join([]string{
		"STOPPED (4)                 LAST ACTIVE         AGENTS   DIRECTORY",
		"○ agent-bus-monitor         12 min ago          0/4  3?  ~/projects_ghb/agent-bus-monitor",
		"○ demo-dba                  yesterday 18:40     0/4      ~/projects_ghb/demo-dba",
		"○ morning-check             9 Dec (13 d)        0/4      ~/projects_ghb/morning-check",
		"○ jenkins-owasp             2 Oct (81 d)        0/4      ~/repos_local/jenkins",
	}, "\n") + "\n"
	if !strings.Contains(got, want) {
		t.Fatalf("got\n%s\nwant in it\n%s", got, want)
	}
}

func TestProjectsGoldenBrokerDown(t *testing.T) {
	d, _, _ := projectsHost(t, everyGroup()...)
	brokerDown(&d, errors.New("dial tcp 127.0.0.1:6380: connect: connection refused"))
	checkGolden(t, "projects-broker-down.golden", projectsText(t, d))
}

func TestProjectsGoldenServiceManagerDown(t *testing.T) {
	d, _, _ := projectsHost(t, everyGroup()...)
	d.Services = func() (service.Manager, string) {
		return nil, "systemd --user is not available (Failed to connect to bus)"
	}
	checkGolden(t, "projects-services-down.golden", projectsText(t, d))
}

func TestProjectsGoldenNarrowTerminal(t *testing.T) {
	d, _, _ := projectsHost(t, everyGroup()...)
	d.Width = 60
	checkGolden(t, "projects-narrow.golden", projectsText(t, d))
}

func TestProjectsGoldenNoProject(t *testing.T) {
	d, _, _ := projectsHost(t)
	checkGolden(t, "projects-none.golden", projectsText(t, d))
	// With a source down, "none" is only what could be read.
	brokerDown(&d, errors.New("connection refused"))
	got := projectsText(t, d)
	if !strings.HasPrefix(got, "! Broker not readable: connection refused.") || !strings.Contains(got, "agentbus up <project> <path>") {
		t.Fatalf("got\n%s", got)
	}
}

// Whatever the width: no line of the table wraps, and no command is cut.
func TestProjectsFitsEveryWidth(t *testing.T) {
	d, _, _ := projectsHost(t, everyGroup()...)
	for w := 24; w <= 120; w++ {
		d.Width = w
		got := projectsText(t, d)
		for _, l := range strings.Split(got, "\n") {
			if ansi.StringWidth(l) > w && !strings.Contains(l, "agentbus up ") {
				t.Errorf("width %d: %d columns: %q", w, ansi.StringWidth(l), l)
			}
		}
		for _, cmd := range []string{"agentbus up demo\n", "agentbus up ledger\n", "agentbus up <project>\n"} {
			if !strings.Contains(got, cmd) {
				t.Errorf("width %d: %q is cut:\n%s", w, cmd, got)
			}
		}
		if !strings.Contains(got, "1/4  1?") || !strings.Contains(got, "0/4  3?") {
			t.Errorf("width %d: an agent count is cut:\n%s", w, got)
		}
	}
}

// The state of each combination of sources (the groups of the directive).
func TestProjectsStates(t *testing.T) {
	const dir = "~/work/x"
	for name, c := range map[string]struct {
		f    projectFixture
		want string
	}{
		"services and agents up":                     {projectFixture{dir: dir, agents: "aa", services: "++"}, "running"},
		"agents up, no service installed":            {projectFixture{dir: dir, agents: "aa", services: ".."}, "running"},
		"an unknown agent is not a dead one":         {projectFixture{dir: dir, agents: "au", services: "++"}, "running"},
		"only unknown agents beside the services":    {projectFixture{dir: dir, agents: "uu", services: "++"}, "running"},
		"a parked agent is not a dead one":           {projectFixture{dir: dir, agents: "ap", services: "++"}, "running"},
		"an unreadable park record is unknown":       {projectFixture{dir: dir, agents: "ax", services: "++"}, "running"},
		"some agents alive, others dead":             {projectFixture{dir: dir, agents: "ad", services: "++"}, "attention"},
		"some agents dead, no service installed":     {projectFixture{dir: dir, agents: "ad", services: ".."}, "attention"},
		"services up, agents dead":                   {projectFixture{dir: dir, agents: "dd", services: "++"}, "attention"},
		"services down, agents alive":                {projectFixture{dir: dir, agents: "aa", services: "--"}, "attention"},
		"one service down":                           {projectFixture{dir: dir, agents: "aa", services: "+-"}, "attention"},
		"all down":                                   {projectFixture{dir: dir, agents: "dd", services: "--"}, "stopped"},
		"services down, agents unknown":              {projectFixture{dir: dir, agents: "uu", services: "--"}, "stopped"},
		"all parked, services down":                  {projectFixture{dir: dir, agents: "pp", services: "--"}, "stopped"},
		"template, broker absent":                    {projectFixture{dir: dir, agents: "uu", services: "..", absent: true}, "not_started"},
		"template, broker absent, services stopped":  {projectFixture{dir: dir, agents: "uu", services: "--", absent: true}, "not_started"},
		"template, broker absent, a service running": {projectFixture{dir: dir, agents: "uu", services: "+.", absent: true}, "running"},
		"an agent no template names, the rest down":  {projectFixture{dir: dir, agents: "dd", services: "--", strays: 1}, "attention"},
		"no template, nothing running":               {projectFixture{}, "leftover"},
		"no template, a stopped unit":                {projectFixture{services: "--", absent: true}, "leftover"},
		"no template, a unit running":                {projectFixture{services: "+."}, "running"},
		"no template, an agent alive":                {projectFixture{strays: 1}, "running"},
		"no template, a unit up and one down":        {projectFixture{services: "+-"}, "attention"},
		"no template, an agent alive, a unit down":   {projectFixture{services: "-.", strays: 1}, "attention"},
	} {
		c.f.name = "demo"
		d, _, _ := projectsHost(t, c.f)
		if got := projectStates(t, d)["demo"]; got != c.want {
			t.Errorf("%s: %q, want %q", name, got, c.want)
		}
	}
}

// A source that cannot be read never makes a project stopped, nor a leftover;
// what the other source shows running still counts.
func TestProjectsUnreadableSourcesAreNotStopped(t *testing.T) {
	const dir = "~/work/x"
	boom := errors.New("connection refused")
	why := map[string]string{"no service manager": "Service manager not readable: no bus.", "the services' states cannot be read": "Service manager not readable: "}
	fixtures := []projectFixture{
		{name: "dead", dir: dir, agents: "dd", services: "--"},
		{name: "live", dir: dir, agents: "aa", services: "++"},
		{name: "part", dir: dir, agents: "ad", services: "+-"},
		{name: "fresh", dir: dir, agents: "uu", services: "..", absent: true},
		{name: "probe", services: "-."},
	}
	for name, c := range map[string]struct {
		fail func(*projectsDeps, *fakeManager)
		want map[string]string
	}{
		"broker down": {func(d *projectsDeps, _ *fakeManager) { brokerDown(d, boom) },
			map[string]string{"dead": "unknown", "live": "running", "part": "attention", "fresh": "unknown", "probe": "unknown"}},
		"never connected": {func(d *projectsDeps, _ *fakeManager) { d.Keys, d.Broker, d.BrokerErr = nil, nil, boom },
			map[string]string{"dead": "unknown", "live": "running", "part": "attention", "fresh": "unknown", "probe": "unknown"}},
		"the agents alone cannot be read": {func(d *projectsDeps, _ *fakeManager) {
			d.Agents = func(string) (map[string]bus.AgentSnapshot, error) { return nil, boom }
		}, map[string]string{"dead": "unknown", "live": "running", "part": "attention", "fresh": "not_started", "probe": "unknown"}},
		"no service manager": {func(d *projectsDeps, _ *fakeManager) {
			d.Services = func() (service.Manager, string) { return nil, "no bus" }
		}, map[string]string{"dead": "unknown", "live": "running", "part": "attention", "fresh": "not_started", "probe": "unknown"}},
		"the services' states cannot be read": {func(_ *projectsDeps, m *fakeManager) { m.FailState = true },
			map[string]string{"dead": "unknown", "live": "running", "part": "attention", "fresh": "not_started", "probe": "unknown"}},
	} {
		d, m, _ := projectsHost(t, fixtures...)
		c.fail(&d, m)
		if got := projectStates(t, d); fmt.Sprint(got) != fmt.Sprint(c.want) {
			t.Errorf("%s: %v, want %v", name, got, c.want)
		}
		if text := projectsText(t, d); strings.Count(text, "not readable") != 1 || strings.Index(text, "not readable") > strings.Index(text, "(1)") {
			t.Errorf("%s: not said once, at the top:\n%s", name, text)
		} else if w := cmp.Or(why[name], "Broker not readable: connection refused."); !strings.Contains(text, w) {
			t.Errorf("%s: lacks %q:\n%s", name, w, text)
		}
	}
}

// Park records that cannot be read make a dead agent unknown, not down, and
// are said like any other read of the broker.
func TestProjectsUnreadableParkRecords(t *testing.T) {
	d, _, _ := projectsHost(t, projectFixture{name: "demo", dir: "~/demo", agents: "ad", services: "++"})
	d.Parked = func(string, map[string]bus.AgentSnapshot) (map[string]bool, map[string]bool, error) {
		return nil, nil, errors.New("i/o timeout")
	}
	got := projectsText(t, d)
	if !strings.Contains(got, "RUNNING (1)") || !strings.Contains(got, "1/2  1?") || !strings.Contains(got, "! Broker not readable: i/o timeout.") {
		t.Fatalf("got\n%s", got)
	}
}

// One project's failed read leaves the others classified, and is still said.
func TestProjectsOneUnreadableProject(t *testing.T) {
	d, _, _ := projectsHost(t, projectFixture{name: "one", dir: "~/one", agents: "dd", services: "--"},
		projectFixture{name: "two", dir: "~/two", agents: "dd", services: "--"})
	keys := d.Keys
	d.Keys = func(ctx context.Context, p string) ([]string, error) {
		if p == "one" {
			return nil, errors.New("i/o timeout")
		}
		return keys(ctx, p)
	}
	if got := projectStates(t, d); got["one"] != "unknown" || got["two"] != "stopped" {
		t.Fatalf("states %v", got)
	}
	if got := projectsText(t, d); !strings.Contains(got, "! Broker not readable: i/o timeout.") {
		t.Fatalf("got\n%s", got)
	}
}

// A template that is there but cannot be read is no proof of a leftover.
func TestProjectsUnreadableTemplateIsNoLeftover(t *testing.T) {
	d, _, _ := projectsHost(t, projectFixture{name: "demo", services: "--"})
	path := filepath.Join(d.Env("AGENTBUS_PROJECTS_DIR"), "demo.toml")
	if err := os.WriteFile(path, []byte("working_dir = [[["), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := projectStates(t, d)["demo"]; got != "unknown" {
		t.Errorf("a template that does not parse: %q", got)
	}
	if got := projectsText(t, d); !strings.Contains(got, "(template not readable)") {
		t.Errorf("got\n%s", got)
	}

	d, _, home := projectsHost(t, projectFixture{name: "demo", services: "--"})
	file := filepath.Join(home, "file")
	if err := os.WriteFile(file, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	d.Env = func(k string) string { return map[string]string{"AGENTBUS_PROJECTS_DIR": file, "HOME": home}[k] }
	if got := projectStates(t, d)["demo"]; got != "unknown" {
		t.Errorf("a template directory that cannot be read: %q", got)
	}
}

// What is down is named, with the command that brings back that project, and
// commands stand nowhere else: one start hint ends the list, never "all".
func TestProjectsCommands(t *testing.T) {
	text := func(f ...projectFixture) string { d, _, _ := projectsHost(t, f...); return projectsText(t, d) }
	part := projectFixture{name: "demo", dir: "~/demo", agents: "adup", services: "+-"}
	got := text(part)
	if !strings.Contains(got, "down: missions service, coder\n") || !strings.Contains(got, "run:  agentbus up demo\n") {
		t.Errorf("partly up:\n%s", got)
	}
	if strings.Contains(got, "<project>") {
		t.Errorf("a start hint with nothing to start:\n%s", got)
	}
	part.suspend = true
	if got = text(part); !strings.Contains(got, "run:  agentbus -p demo resume\n") || strings.Contains(got, "agentbus up") {
		t.Errorf("a suspended project comes back with resume:\n%s", got)
	}
	part.suspend = false
	d, _, _ := projectsHost(t, part)
	d.Pause = func(string) (*bus.PauseRecord, error) { return &bus.PauseRecord{By: "ann"}, nil }
	if got = projectsText(t, d); !strings.Contains(got, "run:  agentbus up demo\n") {
		t.Errorf("a pause that is no suspend changes nothing:\n%s", got)
	}
	if got = text(projectFixture{name: "demo", services: "+-"}); !strings.Contains(got, "run:  agentbus -p demo service start\n") || strings.Contains(got, "agentbus up") {
		t.Errorf("without a template up starts nothing:\n%s", got)
	}

	// 0/2 in the row, yet not stopped: what runs is said.
	if got = text(projectFixture{name: "demo", dir: "~/demo", agents: "dd", services: "--", strays: 1}); !strings.Contains(got, "missions service, master, coder; still up: stray0\n") {
		t.Errorf("only an agent outside the template runs:\n%s", got)
	}

	stopped := []projectFixture{
		{name: "one", dir: "~/one", agents: "dd", services: "--"},
		{name: "two", dir: "~/two", agents: "dd", services: "--"},
	}
	got = text(stopped...)
	if strings.Count(got, "agentbus ") != 1 || !strings.HasSuffix(got, "\nStart one with: agentbus up <project>\n") {
		t.Errorf("one hint, at the end:\n%s", got)
	}
	stopped[1].suspend = true
	if got = text(stopped...); !strings.HasSuffix(got, "\nStart one with: agentbus up <project>\nSuspended (two): agentbus -p <project> resume\n") {
		t.Errorf("a suspended project is named with its command:\n%s", got)
	}
	if got = text(stopped[1]); !strings.HasSuffix(got, "\nSuspended (two): agentbus -p <project> resume\n") || strings.Contains(got, "agentbus up") {
		t.Errorf("only a suspended project:\n%s", got)
	}
	if got = text(projectFixture{name: "old"}); strings.Contains(got, "agentbus ") {
		t.Errorf("a leftover has no command:\n%s", got)
	}
	for _, all := range []string{"--all", "resume --all"} {
		if strings.Contains(text(everyGroup()...), all) {
			t.Errorf("it suggests every project at once: %q", all)
		}
	}
}

// Colour adds nothing to the words, and is there for each group's mark.
func TestProjectsColourSaysNothingMore(t *testing.T) {
	d, _, _ := projectsHost(t, everyGroup()...)
	plain := projectsText(t, d)
	if strings.Contains(plain, "\x1b") {
		t.Fatalf("escape codes without colour:\n%q", plain)
	}
	d.Color = true
	coloured := projectsText(t, d)
	if ansi.Strip(coloured) != plain {
		t.Errorf("stripped:\n%s\nplain:\n%s", ansi.Strip(coloured), plain)
	}
	for _, mark := range []string{"◐", "●", "○"} {
		if !strings.Contains(coloured, "m"+mark+"\x1b[0m") {
			t.Errorf("%s has no colour:\n%q", mark, coloured)
		}
	}
}

// The real screen: colour and a width on a terminal only, NO_COLOR honoured.
func TestProjectsScreenIsTheTerminals(t *testing.T) {
	ptmx, tty, err := pty.Open()
	if err != nil {
		t.Skipf("no pty here: %v", err)
	}
	defer ptmx.Close()
	defer tty.Close()
	if err := pty.Setsize(tty, &pty.Winsize{Rows: 24, Cols: 61}); err != nil {
		t.Fatal(err)
	}
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	defer w.Close()
	env := func(v string) func(string) string {
		return func(k string) string { return map[string]string{"NO_COLOR": v}[k] }
	}
	for _, c := range []struct {
		name    string
		f       *os.File
		noColor string
		width   int
		color   bool
	}{{"terminal", tty, "", 61, true}, {"NO_COLOR", tty, "1", 61, false}, {"pipe", w, "", 0, false}} {
		if width, color := projectsScreen(c.f, env(c.noColor)); width != c.width || color != c.color {
			t.Errorf("%s: width %d colour %v, want %d %v", c.name, width, color, c.width, c.color)
		}
	}
}

// --json: the fields and values it had, in their order, then the id (null: not
// read here) and the state.
func TestProjectsJSONAddsOnlyIDAndState(t *testing.T) {
	d, _, home := projectsHost(t, projectFixture{name: "demo", dir: "~/demo", agents: "adup", services: "+-", last: projectsNow},
		projectFixture{name: "stray", services: "..", strays: 2})
	d.Color, d.Width = true, 30
	var out, errw bytes.Buffer
	if code := runProjects([]string{"--json"}, d, &out, &errw); code != 0 {
		t.Fatalf("code %d", code)
	}
	want := `[
  {
    "name": "demo",
    "dir": "` + home + `/demo",
    "template": true,
    "broker": "present",
    "services": "stopped",
    "alive": 1,
    "dead": 2,
    "unknown": 1,
    "agents_known": true,
    "project_id": null,
    "state": "attention"
  },
  {
    "name": "stray",
    "template": false,
    "broker": "present",
    "services": "none",
    "alive": 0,
    "dead": 0,
    "unknown": 0,
    "agents_known": true,
    "project_id": null,
    "state": "running"
  }
]
`
	if out.String() != want {
		t.Fatalf("got\n%s\nwant\n%s", out.String(), want)
	}
}

func TestLastActive(t *testing.T) {
	at := func(y int, m time.Month, d, h, min int) time.Time { return time.Date(y, m, d, h, min, 0, 0, time.UTC) }
	for _, c := range []struct {
		now, last time.Time
		want      string
	}{
		{projectsNow, time.Time{}, ""},
		{projectsNow, projectsNow.Add(time.Minute), "just now"}, // a broker clock ahead of ours
		{projectsNow, projectsNow.Add(-59 * time.Second), "just now"},
		{projectsNow, projectsNow.Add(-time.Minute), "1 min ago"},
		{projectsNow, projectsNow.Add(-59 * time.Minute), "59 min ago"},
		{projectsNow, projectsNow.Add(-time.Hour), "1 h ago"},
		{projectsNow, at(2026, 12, 22, 0, 1), "16 h ago"},
		{at(2026, 12, 22, 0, 10), at(2026, 12, 21, 23, 50), "20 min ago"}, // across midnight
		{projectsNow, at(2026, 12, 21, 23, 59), "yesterday 23:59"},
		{projectsNow, at(2026, 12, 20, 23, 59), "20 Dec (2 d)"},
		{projectsNow, at(2026, 1, 1, 0, 0), "1 Jan (355 d)"},
		{projectsNow, at(2025, 12, 22, 16, 6), "22 Dec 2025 (365 d)"},
	} {
		if got := lastActive(c.last, c.now); got != c.want {
			t.Errorf("%v: %q, want %q", c.last, got, c.want)
		}
	}
	paris, err := time.LoadLocation("Europe/Paris")
	if err != nil {
		t.Skipf("no zone data: %v", err)
	}
	// The day is the reader's, and a clock change makes no day short.
	if got := lastActive(at(2026, 12, 20, 23, 30), at(2026, 12, 22, 12, 0).In(paris)); got != "yesterday 00:30" {
		t.Errorf("Paris: %q", got)
	}
	if got := lastActive(time.Date(2026, 3, 28, 12, 0, 0, 0, paris), time.Date(2026, 3, 30, 0, 30, 0, 0, paris)); got != "28 Mar (2 d)" {
		t.Errorf("over the clock change: %q", got)
	}
}

func TestHomeTilde(t *testing.T) {
	for _, c := range [][3]string{
		{"/home/ann/x", "/home/ann", "~/x"}, {"/home/ann", "/home/ann", "~"}, {"/home/ann/x", "/home/ann/", "~/x"},
		{"/home/annex/x", "/home/ann", "/home/annex/x"}, {"/srv/x", "/home/ann", "/srv/x"},
		{"/srv/x", "", "/srv/x"}, {"./x", "", "./x"}, {"/srv/x", "/", "/srv/x"}, {"~/x", "/home/ann", "~/x"}, {"", "/home/ann", ""},
	} {
		if got := homeTilde(c[0], c[1]); got != c[2] {
			t.Errorf("homeTilde(%q, %q) = %q, want %q", c[0], c[1], got, c[2])
		}
	}
}

// Text from outside (a template, an error) never acts on the terminal, and an
// error with a credential in it is not repeated.
func TestProjectsTextIsPlain(t *testing.T) {
	d, _, _ := projectsHost(t, projectFixture{name: "demo", dir: "/srv/\x1b[31mred\x07", agents: "d", services: "--"})
	if got := projectsText(t, d); strings.ContainsAny(got, "\x1b\x07") || !strings.Contains(got, "/srv/red") {
		t.Errorf("got %q", got)
	}
	brokerDown(&d, errors.New("parse \"redis://:s3cretpw@host:x\":\ninvalid port"))
	if got := projectsText(t, d); strings.Contains(got, "s3cretpw") || !strings.Contains(got, "! Broker not readable: ") {
		t.Errorf("got %q", got)
	}
}

// Newest first within a group, then by name; --json stays by name.
func TestProjectsOrderWithinAGroup(t *testing.T) {
	f := func(name string, last time.Time) projectFixture {
		return projectFixture{name: name, dir: "~/" + name, agents: "d", services: "--", last: last}
	}
	d, _, _ := projectsHost(t, f("cc", time.Time{}), f("aa", day(12, 1, 0, 0)), f("dd", day(12, 9, 0, 0)), f("bb", time.Time{}))
	var got []string
	for _, l := range strings.Split(projectsText(t, d), "\n") {
		if name, ok := strings.CutPrefix(l, "○ "); ok {
			got = append(got, strings.Fields(name)[0])
		}
	}
	if !slices.Equal(got, []string{"dd", "aa", "bb", "cc"}) {
		t.Errorf("order %v", got)
	}
}
