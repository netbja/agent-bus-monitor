package main

import (
	"context"
	"errors"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/service"
)

// A project over a shared broker may live on another host: its units and pids
// are not here to be seen. It is never listed as stopped or left over for
// that, and nothing here is said to be down in its place.
func TestProjectsOnAnotherHost(t *testing.T) {
	const dir = "~/work/x"
	for name, c := range map[string]struct {
		f     projectFixture
		state string
		where string // the line under the row, "" for none
	}{
		"services up there, no template here":    {projectFixture{agents: "ff", recHost: "vdr", recs: "++"}, "running", "on vdr: dispatch service, missions service"},
		"services up there, a template here":     {projectFixture{dir: dir, agents: "ee", recHost: "vdr", recs: "++"}, "running", "on vdr: dispatch service, missions service"},
		"up there, its units stopped here":       {projectFixture{dir: dir, agents: "hh", services: "--", recHost: "vdr", recs: "+."}, "running", "on vdr: dispatch service"},
		"agents here, their dispatch there":      {projectFixture{dir: dir, agents: "aa", services: "-.", recHost: "vdr", recs: "+."}, "running", "on vdr: dispatch service"},
		"the same, an agent of this host dead":   {projectFixture{dir: dir, agents: "ah", services: "-.", recHost: "vdr", recs: "+."}, "attention", "on vdr: dispatch service"},
		"the same, a service of this host down":  {projectFixture{dir: dir, agents: "aa", services: "--", recHost: "vdr", recs: "+-"}, "attention", "on vdr: dispatch service"},
		"stopped there, no template here":        {projectFixture{recHost: "vdr", recs: "--"}, "unknown", "last seen on vdr"},
		"killed there, no template here":         {projectFixture{recHost: "vdr", recs: "~~"}, "unknown", "last seen on vdr"},
		"installed there, never started":         {projectFixture{recHost: "vdr"}, "unknown", "last seen on vdr"},
		"stopped there, its agents may live":     {projectFixture{dir: dir, agents: "ee", recHost: "vdr", recs: "--"}, "unknown", "last seen on vdr"},
		"stopped there, agents of no known boot": {projectFixture{dir: dir, agents: "dd", recHost: "vdr", recs: "--"}, "unknown", "last seen on vdr"},
		"stopped there, no agent ever verified":  {projectFixture{dir: dir, agents: "uu", recHost: "vdr", recs: "--"}, "unknown", "last seen on vdr"},
		"installed there, no agent verified":     {projectFixture{dir: dir, agents: "uu", recHost: "vdr"}, "unknown", "last seen on vdr"},
		"stopped there, one dead here, one not":  {projectFixture{dir: dir, agents: "hu", recHost: "vdr", recs: "--"}, "unknown", "last seen on vdr"},
		"stopped there, a template of no agent":  {projectFixture{dir: dir, recHost: "vdr", recs: "--"}, "unknown", "last seen on vdr"},
		"never verified, no other host named":    {projectFixture{dir: dir, agents: "uu", services: "--", recHost: "here", recs: "--"}, "stopped", ""},
		"stopped there, its agents dead here":    {projectFixture{dir: dir, agents: "hh", recHost: "vdr", recs: "--"}, "stopped", ""},
		"agents proved elsewhere since our boot": {projectFixture{dir: dir, agents: "ff", services: "--", recHost: "here", recs: "--"}, "unknown", "last seen on another host"},
		"the same beside a live agent of ours":   {projectFixture{dir: dir, agents: "af", services: "++", recHost: "here", recs: "++"}, "running", ""},
		"only agents, no record of any host":     {projectFixture{agents: "ee"}, "unknown", "last seen on another host, or before this one last started"},
		// An earlier boot of this host is not another host.
		"our earlier boot, a template":         {projectFixture{dir: dir, agents: "ee", services: "..", recHost: "here", recs: "~~"}, "stopped", ""},
		"our earlier boot, a template alone":   {projectFixture{dir: dir, agents: "ee"}, "stopped", ""},
		"our earlier boot, no template":        {projectFixture{agents: "ee", recHost: "here", recs: "--"}, "leftover", ""},
		"our earlier boot, only its units":     {projectFixture{agents: "ee", services: "--"}, "leftover", ""},
		"our records, refreshed a moment ago":  {projectFixture{dir: dir, agents: "hh", services: "--", recHost: "here", recs: "++"}, "stopped", ""},
		"no known boot, no record of a host":   {projectFixture{agents: "dd"}, "leftover", ""},
		"a unit up here, recorded by old name": {projectFixture{dir: dir, agents: "aa", services: "++", recHost: "old-name", recs: "++"}, "running", ""},
	} {
		c.f.name = "demo"
		d, _, _ := projectsHost(t, c.f)
		if got := projectStates(t, d)["demo"]; got != c.state {
			t.Errorf("%s: %q, want %q", name, got, c.state)
		}
		text := projectsText(t, d)
		if c.where != "" && !strings.Contains(text, "\n    "+c.where+"\n") {
			t.Errorf("%s: lacks the line %q:\n%s", name, c.where, text)
		}
		if c.where == "" && (strings.Contains(text, "\n    on ") || strings.Contains(text, "last seen")) {
			t.Errorf("%s: names another host:\n%s", name, text)
		}
		if c.state == projectRunning || c.state == projectUnknown {
			if strings.Contains(text, "down:") || strings.Contains(text, "agentbus ") {
				t.Errorf("%s: invites an act here:\n%s", name, text)
			}
		}
	}
}

// What runs elsewhere is not down here: only this host's own is named.
func TestProjectsNamesOnlyItsOwnDown(t *testing.T) {
	d, _, _ := projectsHost(t, projectFixture{name: "demo", dir: "~/demo", agents: "ahfe", services: "--", recHost: "vdr", recs: "+-"})
	got := projectsText(t, d)
	if !strings.Contains(got, "down: missions service, coder\n") || !strings.Contains(got, "1/4  2?") {
		t.Fatalf("got\n%s", got)
	}
}

// Records that cannot be read leave the place in doubt, and are said.
func TestProjectsUnreadableHostRecords(t *testing.T) {
	d, _, _ := projectsHost(t, projectFixture{name: "gone"}, projectFixture{name: "idle", dir: "~/idle", agents: "dd", services: "--"},
		projectFixture{name: "live", dir: "~/live", agents: "aa", services: "++"},
		projectFixture{name: "part", dir: "~/part", agents: "ad", services: "++"}) // its dead one may run elsewhere
	d.Records = func(string) (projectRecords, error) { // what a failed clock leaves: records with no time to judge them by
		return projectRecords{services: map[string]bus.ServiceRecord{service.Dispatch: {State: "ready", Host: "vdr", At: 1}}}, errors.New("i/o timeout")
	}
	if got := projectStates(t, d); got["gone"] != "unknown" || got["idle"] != "unknown" || got["live"] != "running" || got["part"] != "running" {
		t.Errorf("states %v", got)
	}
	if got := projectsText(t, d); !strings.Contains(got, "! Broker not readable: i/o timeout.") || strings.Contains(got, "vdr") {
		t.Errorf("got\n%s", got)
	}
}

// This host's name or boot unknown: nothing is judged to be of this host by
// default.
func TestProjectsHostItselfUnknown(t *testing.T) {
	d, _, _ := projectsHost(t, projectFixture{name: "demo", agents: "ee", recHost: "here", recs: "--"})
	d.Host = ""
	if got := projectStates(t, d)["demo"]; got != "unknown" {
		t.Errorf("no host name: %q", got)
	}
	d, _, _ = projectsHost(t, projectFixture{name: "demo", dir: "~/demo", agents: "ff", recHost: "here", recs: "--"})
	d.Boot, d.BootAt = "", time.Time{}
	if got := projectStates(t, d)["demo"]; got != "stopped" {
		t.Errorf("no boot id, this host's records: %q", got)
	}
	// Neither boot known, no record: its pid is gone and nothing names another host.
	d, _, _ = projectsHost(t, projectFixture{name: "demo", agents: "dd"})
	d.Boot, d.BootAt = "", time.Time{}
	if got := projectStates(t, d)["demo"]; got != "leftover" {
		t.Errorf("no boot id on either side: %q", got)
	}
	// The boot's time alone unreadable: another boot is not proved another host.
	d, _, _ = projectsHost(t, projectFixture{name: "demo", dir: "~/demo", agents: "ff", recHost: "here", recs: "--"})
	d.BootAt = time.Time{}
	if got := projectStates(t, d)["demo"]; got != "stopped" {
		t.Errorf("no boot time: %q", got)
	}
}

// --json says where it runs, and only then.
func TestProjectsJSONElsewhere(t *testing.T) {
	d, _, _ := projectsHost(t, projectFixture{name: "away", recHost: "vdr", recs: "+."}, projectFixture{name: "home", recHost: "here", recs: "-."})
	var out, errw strings.Builder
	if code := runProjects([]string{"--json"}, d, &out, &errw); code != 0 {
		t.Fatalf("code %d", code)
	}
	if strings.Count(out.String(), `"elsewhere"`) != 1 || !strings.Contains(out.String(), "\"state\": \"running\",\n    \"elsewhere\": \"vdr\"\n") {
		t.Fatalf("got\n%s", out.String())
	}
}

// A host name and an agent's name come from the broker, where any client may
// write: neither acts on the terminal, and no line grows without end.
func TestProjectsBrokerNamesArePlain(t *testing.T) {
	bad := "vdr\x1b[31m\nrm -rf\x07"
	d, _, _ := projectsHost(t, projectFixture{name: "up", recHost: bad, recs: "+."}, projectFixture{name: "seen", recHost: bad, recs: "-."})
	if got := projectsText(t, d); strings.ContainsAny(got, "\x1b\x07") || strings.Contains(got, "\nrm") || !strings.Contains(got, "vdr") {
		t.Errorf("host: %q", got)
	}
	d, _, _ = projectsHost(t, projectFixture{name: "up", recHost: strings.Repeat("v", 5000), recs: "+."})
	if got := projectsText(t, d); len(got) > 1000 {
		t.Errorf("a host name of 5000 letters makes %d bytes", len(got))
	}

	d, _, _ = projectsHost(t, projectFixture{name: "demo", dir: "~/demo", agents: "dd", services: "--", strays: 1})
	agents := d.Agents
	d.Agents = func(p string) (map[string]bus.AgentSnapshot, error) {
		snaps, err := agents(p)
		snaps["x\x1b[2J\ny"] = snaps["stray0"]
		return snaps, err
	}
	if got := projectsText(t, d); !strings.Contains(got, "; still up: stray0\n") || strings.Contains(got, "\x1b") {
		t.Errorf("agent: %q", got)
	}
}

// Without a template the agents nothing is known of are counted all the same.
func TestProjectsLeftoverCountsUnknownAgents(t *testing.T) {
	d, _, _ := projectsHost(t, projectFixture{name: "ks"}, projectFixture{name: "part", strays: 1})
	d.Agents = func(p string) (map[string]bus.AgentSnapshot, error) {
		snaps := map[string]bus.AgentSnapshot{"a1": {}, "a2": {PID: 2}, "bad name": {}}
		if p == "part" {
			snaps["a3"] = bus.AgentSnapshot{PID: 1, PIDStart: 5}
		}
		return snaps, nil
	}
	got := projectsText(t, d)
	for _, w := range []string{"LEFTOVERS (1)", "2?", "1/?  2?"} {
		if !strings.Contains(got, w) {
			t.Errorf("lacks %q:\n%s", w, got)
		}
	}
}

// The unit list failing alone is said; what the states show still counts.
func TestProjectsUnitListAloneUnreadable(t *testing.T) {
	d, m, _ := projectsHost(t, projectFixture{name: "demo", dir: "~/demo", agents: "aa", services: "++"})
	m.FailList, m.Removed = true, 1
	got := projectsText(t, d)
	if !strings.Contains(got, "! Service manager not readable: cannot list units.") || !strings.Contains(got, "RUNNING (1)") {
		t.Fatalf("got\n%s", got)
	}
}

// missionsUnread is a manager that cannot tell one service's state.
type missionsUnread struct{ service.Manager }

func (m missionsUnread) State(p, kind string) (service.State, error) {
	if kind == service.Missions {
		return service.State{}, errors.New("no answer")
	}
	return m.Manager.State(p, kind)
}

// One service unreadable beside one that runs: up, nothing said to be down.
func TestProjectsOneServiceUnreadable(t *testing.T) {
	d, m, _ := projectsHost(t, projectFixture{name: "demo", dir: "~/demo", agents: "aa", services: "+-"})
	d.Services = func() (service.Manager, string) { return missionsUnread{m}, "" }
	got := projectsText(t, d)
	if !strings.Contains(got, "RUNNING (1)") || strings.Contains(got, "down:") || !strings.Contains(got, "! Service manager not readable: no answer.") {
		t.Fatalf("got\n%s", got)
	}
}

func TestParseBootTime(t *testing.T) {
	for in, want := range map[string]int64{
		"cpu 1 2\nintr 5\nbtime 1700000000\nprocesses 3\n":          1700000000,
		"{ sec = 1700000001, usec = 123 } Tue Nov 14 22:13:21 2023": 1700000001,
		"": 0, "btime x\n": 0, "2f0f5a5e-0c4b-4c7a-9d8e-8a4b0f6f3a10": 0,
	} {
		if got := parseBootTime(in); want == 0 && !got.IsZero() || want != 0 && got.Unix() != want {
			t.Errorf("%q: %v, want %d", in, got, want)
		}
	}
	if at := hostBootTime(); at.IsZero() || at.After(time.Now()) {
		t.Errorf("this host's boot: %v", at)
	}
}

// Over a real broker, with the command's own deps: the records another host
// writes make a project no template names read as running there.
func TestProjectsReadsTheBrokersRecords(t *testing.T) {
	b, r := dialMain(t)
	ctx := context.Background()
	if err := b.MarkServicesInstalled(ctx, bus.ServicesInstall{Kinds: []string{"dispatch"}, Manager: "systemd", Host: "vdr.example"}); err != nil {
		t.Fatal(err)
	}
	if ok, err := b.PutServiceState(ctx, service.Dispatch, bus.ServiceRecord{State: "ready", Host: "vdr.example"}); err != nil || !ok {
		t.Fatalf("record: %v %v", ok, err)
	}
	// Refreshed long ago by the broker's clock: that one runs no more.
	if err := r.HSet(ctx, bus.ServicesKey(b.Project()), service.Missions, `{"state":"ready","host":"vdr.example","at":1}`).Err(); err != nil {
		t.Fatal(err)
	}
	t.Setenv("REDIS_URL", os.Getenv("AGENTBUS_TEST_REDIS_URL"))
	t.Setenv("AGENTBUS_PROJECTS_DIR", t.TempDir())
	d := realProjectsDeps("")
	if host, _ := os.Hostname(); d.Host != host || d.Boot == "" || d.BootAt.IsZero() {
		t.Errorf("this host: %q %q %v", d.Host, d.Boot, d.BootAt)
	}
	d.Services = nil // this machine's own units are no part of the test
	if got := projectStates(t, d)[b.Project()]; got != "running" {
		t.Errorf("state %q", got)
	}
	if got := projectsText(t, d); !strings.Contains(got, "\n    on vdr.example: dispatch service\n") {
		t.Errorf("got\n%s", got)
	}
}

// A broker that refuses the services' records, or its clock, which every read asks for:
// what runs and since when is unknown, so an old record never reads as a service that runs.
func TestProjectsWithoutTheBrokersRecords(t *testing.T) {
	b, r := dialMain(t)
	ctx, p := context.Background(), b.Project()
	if err := r.HSet(ctx, bus.ServicesKey(p), service.Dispatch, `{"state":"ready","host":"vdr.example","at":1}`).Err(); err != nil {
		t.Fatal(err)
	}
	u, err := url.Parse(os.Getenv("AGENTBUS_TEST_REDIS_URL"))
	if err != nil {
		t.Fatal(err)
	}
	const user = "projects-no-records"
	u.User = url.UserPassword(user, "pw")
	t.Setenv("REDIS_URL", u.String())
	t.Setenv("AGENTBUS_PROJECTS_DIR", t.TempDir())
	t.Cleanup(func() { r.Do(context.Background(), "ACL", "DELUSER", user) })
	for _, c := range []struct {
		rights      []any
		state, says string
	}{
		{[]any{"~*:[^s]*", "~*:s[^e]*", "+@all"}, "unknown", "access a key"}, // every project but its services
		{[]any{"~*", "+@all", "-time"}, "", "'time'"},                        // no project can be listed
	} {
		if err := r.Do(ctx, append([]any{"ACL", "SETUSER", user, "reset", "on", ">pw", "&*"}, c.rights...)...).Err(); err != nil {
			t.Fatal(err)
		}
		d := realProjectsDeps("")
		d.Services = nil
		if got := projectStates(t, d)[p]; got != c.state {
			t.Errorf("%v: state %q, want %q", c.rights, got, c.state)
		}
		if got := projectsText(t, d); !strings.Contains(got, "! Broker not readable: ") || !strings.Contains(got, c.says) || strings.Contains(got, "on vdr.example") {
			t.Errorf("%v: got\n%s", c.rights, got)
		}
	}
}
