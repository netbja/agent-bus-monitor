package cli

import (
	"context"
	"encoding/json"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/rolecfg"
)

const c2 = "cliC2"

// --- suspend --all (§7.3, the person's Q3)

// suspend --all and the bare form put the same projects to sleep, every one of
// the machine, whatever AGENT_BUS_PROJECT says; the bare one alone writes a line
// on stderr, which names both forms.
func TestC2SuspendAll(t *testing.T) {
	for _, form := range []struct {
		name string
		args []string
		bare bool
	}{{"all", []string{"suspend", "--all"}, false}, {"bare", []string{"suspend"}, true}} {
		for _, inherited := range []bool{false, true} {
			name := form.name
			if inherited {
				name += " with AGENT_BUS_PROJECT"
			}
			t.Run(name, func(t *testing.T) {
				m := NewMachine(t, c2)
				p, o := m.Project, m.Other()
				m.Known(p)
				m.Known(o)
				env := []string{"AGENT_BUS_PROJECT="}
				if inherited {
					env = []string{"AGENT_BUS_PROJECT=" + p}
				}
				stderr := func(r Run) {
					t.Helper()
					switch lines := strings.Split(strings.TrimSpace(r.Err), "\n"); {
					case !form.bare && r.Err != "":
						t.Errorf("%s says on stderr: %s", r.Line, r.Err)
					case form.bare && (len(lines) != 1 || !strings.Contains(r.Err, "--all") || !regexp.MustCompile(`-p\b|--project\b`).MatchString(r.Err)):
						t.Errorf("%s: want one line on stderr that names --all and -p: %q", r.Line, r.Err)
					}
				}
				before := m.Seen(p, o)
				r := m.Must(m.With(env, append(slices.Clone(form.args), "--dry-run")...))
				stderr(r)
				if !strings.Contains(r.Out, p) || !strings.Contains(r.Out, o) {
					t.Errorf("%s does not name both projects: %s", r.Line, r.Out)
				}
				m.Unchanged(r.Line, before, p, o)

				r = m.Must(m.With(env, append(slices.Clone(form.args), "--no-wait", "--yes")...))
				stderr(r)
				if !m.Asleep(p) || !m.Asleep(o) {
					t.Errorf("%s: asleep: %s %v, %s %v; want both", r.Line, p, m.Asleep(p), o, m.Asleep(o))
				}
			})
		}
	}
}

// One project, or all of them: --all with a project is refused, and nobody
// sleeps.
func TestC2SuspendAllTakesNoProject(t *testing.T) {
	m := NewMachine(t, c2)
	p, o := m.Project, m.Other()
	m.Known(p)
	m.Known(o)
	before := m.Seen(p, o)
	for _, args := range [][]string{
		{"-p", p, "suspend", "--all"},
		{"--project=" + p, "suspend", "--all"},
		{"suspend", "--all", "--project", p},
		{"suspend", "--project=" + p, "--all"},
	} {
		for _, more := range [][]string{{"--no-wait", "--yes"}, {"--dry-run"}} {
			if r := m.Do(append(slices.Clone(args), more...)...); r.Code != 2 || r.Out != "" || !strings.Contains(r.Err, "--all") {
				t.Errorf("%s: exit %d, want 2 and a refusal that names --all\nstdout: %s\nstderr: %s", r.Line, r.Code, r.Out, r.Err)
			}
		}
	}
	m.Unchanged("suspend --all with a project", before, p, o)
}

// A project named is one project, with no warning; --status reads alone, and
// has none either.
func TestC2TheOtherSuspendsSayNothingNew(t *testing.T) {
	m := NewMachine(t, c2)
	p, o := m.Project, m.Other()
	m.Known(p)
	m.Known(o)
	if r := m.Do("suspend", "--status"); r.Code != 1 || r.Err != "" || !strings.Contains(r.Out, p+": not suspended") || !strings.Contains(r.Out, o+": not suspended") {
		t.Errorf("%s: exit %d, want 1, both projects and no warning\nstdout: %s\nstderr: %s", r.Line, r.Code, r.Out, r.Err)
	}
	r := m.Must(m.Do("-p", p, "suspend", "--no-wait", "--yes"))
	if r.Err != "" || !m.Asleep(p) || m.Asleep(o) {
		t.Errorf("%s: asleep: %s %v, %s %v; want the first alone and a silent stderr: %s", r.Line, p, m.Asleep(p), o, m.Asleep(o), r.Err)
	}
}

// No agent puts a machine to sleep, inside a terminal (where the dispatcher
// takes the command for its own project alone) or outside of one.
func TestC2SuspendAllIsThePersons(t *testing.T) {
	m := NewMachine(t, c2)
	p, o := m.Project, m.Other()
	m.Known(p)
	m.Known(o)
	before := m.Seen(p, o)
	for _, env := range [][]string{
		{"AGENT_BUS_AGENT=zoe", "AGENT_BUS_HUMAN="},
		{"AGENT_BUS_AGENT=zoe", "AGENT_BUS_HUMAN=", "AGENT_BUS_PROJECT=" + p, "AGENTBUS_TERM_ID=" + p + "/t1"},
	} {
		if r := m.With(env, "suspend", "--all", "--no-wait", "--yes"); r.Code == 0 {
			t.Errorf("%s with %v: not refused\n%s%s", r.Line, env, r.Out, r.Err)
		}
	}
	m.Unchanged("suspend --all by an agent", before, p, o)
}

// --- create

var startTable = regexp.MustCompile(`(?m)^\n?\[start\]\nauto = (true|false)\n`)

// create writes the template that start --save writes, claims the id, and starts
// nothing. Without a path the project's folder is the current one.
func TestC2Create(t *testing.T) {
	m := NewMachine(t, c2)
	p := m.Project
	repo := m.Repo("shop")
	m.Must(m.Do("start", p, "--folder", repo, "--auto", "on", "--save"))
	saved := startTable.ReplaceAllString(m.Template(p), "")
	if !strings.Contains(saved, repo) || m.ID(p) != "" {
		t.Fatalf("setup: start --save wrote %q, and the id is %q", saved, m.ID(p))
	}
	for _, c := range []struct {
		name string
		run  func() Run
	}{
		{"with the path", func() Run { return m.Do("-p", p, "create", repo) }},
		{"in the folder", func() Run { return m.In(repo, nil, "-p", p, "create") }},
	} {
		if err := os.Remove(m.template(p)); err != nil {
			t.Fatal(err)
		}
		m.R.Del(context.Background(), m.keys(p)...)
		_ = os.RemoveAll(m.path("home/.local/state/agentbus", p)) // this machine served no life of the name
		m.Must(c.run())
		if got := startTable.ReplaceAllString(m.Template(p), ""); got != saved {
			t.Errorf("%s: the template is\n%s\nwant start --save's\n%s", c.name, got, saved)
		}
		if id := m.ID(p); id == "" {
			t.Errorf("%s: no id was claimed", c.name)
		}
		if ps := m.Procs(); len(ps) != 0 {
			t.Errorf("%s: it started %d processes", c.name, len(ps))
		}
		if _, err := os.Stat(m.path("home/.config/agentbus/services", p+".env")); !os.IsNotExist(err) {
			t.Errorf("%s: it wrote the services' settings (%v)", c.name, err)
		}
		if b, err := os.ReadFile(m.path("docker-calls")); err == nil {
			t.Errorf("%s: it ran docker: %s", c.name, b)
		}
	}
	// Run again, refused or not, it makes no second project, and what the person
	// wrote in the template by hand stays.
	id, written := m.ID(p), m.Template(p)
	for _, template := range []string{written, written + "\n# the person's own line\n"} {
		m.Write("home/.config/agentbus/projects/"+p+".toml", template, 0o600)
		r := m.Do("-p", p, "create", repo)
		if m.ID(p) != id || m.Template(p) != template {
			t.Errorf("%s again (exit %d): the id %q became %q, or the template changed:\n%s\nwant\n%s", r.Line, r.Code, id, m.ID(p), m.Template(p), template)
		}
	}
}

func (w *World) keys(p string) []string {
	w.t.Helper()
	keys, err := w.R.Keys(context.Background(), p+":*").Result()
	if err != nil {
		w.t.Fatal(err)
	}
	return append(keys, p+":none")
}

// --json is JSON alone and names the project and its id; --dry-run writes
// nothing, on the broker or the disk.
func TestC2CreatesOutput(t *testing.T) {
	m := NewMachine(t, c2)
	p := m.Project
	repo := m.Repo("shop")
	before := m.Seen(p)
	for _, args := range [][]string{{"--dry-run"}, {"--dry-run", "--json"}} {
		r := m.Must(m.Do(append([]string{"-p", p, "create", repo}, args...)...))
		if len(args) == 2 && !json.Valid([]byte(r.Out)) {
			t.Errorf("%s: not JSON: %s", r.Line, r.Out)
		}
		m.Unchanged(r.Line, before, p)
	}
	r := m.Must(m.Do("-p", p, "create", repo, "--json"))
	var got struct {
		Project string `json:"project"`
		ID      string `json:"project_id"`
	}
	if err := json.Unmarshal([]byte(r.Out), &got); err != nil || got.Project != p || got.ID == "" || got.ID != m.ID(p) {
		t.Errorf("%s: %v, %+v, want %s and %s:\n%s", r.Line, err, got, p, m.ID(p), r.Out)
	}
}

// What create refuses, it refuses before it writes anything.
func TestC2CreateRefuses(t *testing.T) {
	m := NewMachine(t, c2)
	p, o := m.Project, m.Other()
	repo, others := m.Repo("shop"), m.Repo("other")
	m.Write("home/.config/agentbus/projects/"+o+".toml", "working_dir = \""+others+"\"\n", 0o600)
	before := m.Seen(p, o, "logs")
	down := []string{"REDIS_URL=" + m.Trap.URL()}
	for _, c := range []struct {
		what string
		env  []string
		args []string
		code int // 0: any but success
	}{
		{"no project", nil, []string{"create", repo}, 2},
		{"the environment's project", []string{"AGENT_BUS_PROJECT=" + p}, []string{"create", repo}, 2},
		{"two projects", nil, []string{"-p", p, "create", repo, "--project", o}, 2},
		{"a name of agent-bus's own folders", nil, []string{"-p", "logs", "create", repo}, 0},
		{"a name of another folder's project", nil, []string{"-p", o, "create", repo}, 0},
		{"no such folder", nil, []string{"-p", p, "create", m.path("nowhere")}, 0},
		{"a broker that is down", down, []string{"-p", p, "create", repo}, 0},
	} {
		if r := m.With(c.env, c.args...); r.Code == 0 || c.code != 0 && r.Code != c.code || r.Err == "" || strings.Contains(r.Err, "unknown command") {
			t.Errorf("%s: %s: exit %d, want a refusal (%d)\nstdout: %s\nstderr: %s", c.what, r.Line, r.Code, c.code, r.Out, r.Err)
		}
		m.Unchanged(c.what, before, p, o, "logs")
	}
	if b, err := os.ReadFile(m.path("docker-calls")); err == nil {
		t.Errorf("a refused create ran docker: %s", b)
	}
}

// create is the person's: an agent is refused before anything is read, in each
// spelling, and each role's launch denies them (§6.5; the launch makes rtk's
// forms from these, rolecfg/rtkdeny.go). A message that says create is no create.
func TestC2CreateIsThePersons(t *testing.T) {
	m := NewMachine(t, c2)
	p := m.Project
	repo := m.Repo("shop")
	before, calls := m.Seen(p), m.Trap.Calls()
	for _, args := range [][]string{
		{"-p", p, "create", repo}, {"--project", p, "create", repo}, {"--project=" + p, "create", repo},
		{"create", repo, "--project", p}, {"-p", p, "create", repo, "--dry-run"}, {"-p", p, "create", repo, "--json"},
	} {
		r := m.With([]string{"REDIS_URL=" + m.Trap.URL(), "AGENT_BUS_AGENT=zoe", "AGENT_BUS_HUMAN="}, args...)
		if r.Code == 0 || !strings.Contains(r.Err, "person") {
			t.Errorf("%s by an agent: exit %d, want a refusal that names the person\nstdout: %s\nstderr: %s", r.Line, r.Code, r.Out, r.Err)
		}
	}
	if n := m.Trap.Calls() - calls; n != 0 {
		t.Errorf("a refused create called the broker %d times", n)
	}
	m.Unchanged("create by an agent", before, p)

	man, err := rolecfg.Load(filepath.Join(repoRoot(t), "roles.toml"))
	if err != nil {
		t.Fatal(err)
	}
	for role := range man.Roles {
		rules, err := man.ProjectLaunchRules(role, "demo")
		if err != nil {
			t.Fatal(err)
		}
		denied := func(line string) bool {
			return slices.ContainsFunc(rules.Deny, func(rule string) bool {
				glob, ok := strings.CutPrefix(strings.TrimSuffix(rule, ")"), "Bash(")
				hit, _ := path.Match(strings.ReplaceAll(glob, "/", "|"), strings.ReplaceAll(line, "/", "|"))
				return ok && hit
			})
		}
		for _, line := range []string{
			"agentbus create /src/demo --project demo",
			"agentbus -p demo create /src/demo", "agentbus --project demo create /src/demo", "agentbus --project=demo create /src/demo",
			"agentbus -p demo create", "agentbus -p demo -H h create /src/demo",
			"agentbus suspend --all",
		} {
			if !denied(line) {
				t.Errorf("%s: no deny matches %s", role, line)
			}
		}
		for _, line := range []string{"agentbus -p demo report zoe we create the table", "agentbus --project demo request done t to create it"} {
			if denied(line) {
				t.Errorf("%s: a deny matches %s", role, line)
			}
		}
	}
}

// --- projects and info

// projects --json tells each project's id, and keeps what it told.
func TestC2ProjectsTellTheID(t *testing.T) {
	m := NewMachine(t, c2)
	p, o := m.Project, m.Other()
	m.Known(p)
	m.Known(o)
	id := m.claim(p)
	r := m.Must(m.Do("projects", "--json"))
	var rows []map[string]any
	if err := json.Unmarshal([]byte(r.Out), &rows); err != nil {
		t.Fatalf("%s: %v\n%s", r.Line, err, r.Out)
	}
	seen := 0
	for _, row := range rows {
		got, _ := row["project_id"].(string)
		switch row["name"] {
		case p:
			seen++
			if got != id {
				t.Errorf("%s has the project_id %q, want %q", p, got, id)
			}
			for _, k := range []string{"dir", "template", "broker", "services", "alive", "dead", "unknown", "agents_known", "state"} {
				if _, ok := row[k]; !ok {
					t.Errorf("%s's line has no %q any more: %v", p, k, row)
				}
			}
		case o:
			seen++
			if got != "" {
				t.Errorf("%s, which has no id, has the project_id %q", o, got)
			}
		}
	}
	if seen != 2 {
		t.Errorf("%d of the two projects are listed: %s", seen, r.Out)
	}
}

// claim gives p an id, as its dispatcher does.
func (m *Machine) claim(p string) string {
	m.t.Helper()
	id := bus.NewProjectID()
	if err := m.R.Set(context.Background(), bus.ProjectIDKey(p), id, 0).Err(); err != nil {
		m.t.Fatal(err)
	}
	if got := m.ID(p); got != id {
		m.t.Fatalf("setup: the id is %q, want %q", got, id)
	}
	return id
}

// info tells one project, named or the environment's: its state, as projects
// tells it, its id and its past lives. It changes nothing.
func TestC2Info(t *testing.T) {
	m := NewMachine(t, c2)
	p, o := m.Project, m.Other()
	m.Known(p)
	m.Known(o)
	id, other, old := m.claim(p), m.claim(o), bus.NewProjectID()
	m.Write("home/.local/state/agentbus/"+p+"/history/"+old+"/2026-12-01.jsonl", "{}\n", 0o600)
	if r := m.Must(m.Do("-p", p, "past")); !strings.Contains(r.Out, old[:8]) {
		t.Fatalf("setup: past does not list %s: %s", old, r.Out)
	}
	var state string
	var rows []map[string]any
	if err := json.Unmarshal([]byte(m.Must(m.Do("projects", "--json")).Out), &rows); err != nil {
		t.Fatal(err)
	}
	for _, row := range rows {
		if row["name"] == p {
			state, _ = row["state"].(string)
		}
	}
	before := m.Seen(p, o)
	want := m.Must(m.Do("-p", p, "info", "--json")).Out
	var got struct {
		ID    string `json:"project_id"`
		State string `json:"state"`
	}
	if err := json.Unmarshal([]byte(want), &got); err != nil || got.ID != id || got.State != state || state == "" {
		t.Errorf("info --json: %v, %+v, want the id %s and the state %q:\n%s", err, got, id, state, want)
	}
	if !strings.Contains(want, old[:8]) || strings.Contains(want, other) {
		t.Errorf("info --json: want the past life %s, and nothing of %s:\n%s", old[:8], o, want)
	}
	text := m.Must(m.Do("-p", p, "info")).Out
	for _, s := range []string{p, id[:8], old[:8]} {
		if !strings.Contains(text, s) {
			t.Errorf("info does not say %s:\n%s", s, text)
		}
	}
	if r := m.With([]string{"AGENT_BUS_PROJECT=" + p}, "info", "--json"); r.Code != 0 || !strings.Contains(r.Out, id) {
		t.Errorf("info with AGENT_BUS_PROJECT: exit %d\n%s%s", r.Code, r.Out, r.Err)
	}
	if r := m.With([]string{"AGENT_BUS_PROJECT=" + p}, "-p", o, "info", "--json"); r.Code != 0 || !strings.Contains(r.Out, other) || strings.Contains(r.Out, id) {
		t.Errorf("-p over AGENT_BUS_PROJECT: exit %d\n%s%s", r.Code, r.Out, r.Err)
	}
	if r := m.With([]string{"AGENT_BUS_PROJECT="}, "info"); r.Code != 2 || r.Out != "" {
		t.Errorf("info with no project: exit %d, want 2\n%s%s", r.Code, r.Out, r.Err)
	}
	m.Unchanged("info", before, p, o)
	nobody := p + "-none"
	_ = m.Do("-p", nobody, "info")
	m.Unchanged("info of a name that nobody has", before, p, o, nobody)
}

// --- up, down, restart: -p names their project

// The whole way with -p, on services that run: create, up, info, restart, down.
// The life is create's, a restart leaves the holder and its terminals alone, and
// the forms of before still work (CLI-T12).
func TestC2TheServicesOfAProject(t *testing.T) {
	m := NewMachine(t, c2)
	p := m.Project
	repo := m.Repo("shop")
	m.Must(m.Do("-p", p, "create", repo))
	m.Write("home/.config/agentbus/projects/"+p+".toml", "working_dir = \""+repo+"\"\n", 0o600) // no agent to start
	id := m.ID(p)
	runs := func(what string) int {
		t.Helper()
		m.Until(what+": the dispatcher runs", func() bool { return m.Dispatcher(p) != 0 })
		return m.Dispatcher(p)
	}
	stopped := func(r Run) {
		t.Helper()
		m.Must(r)
		m.Until(r.Line+": the dispatcher ends", func() bool { return len(m.Procs("service", "run", "dispatch")) == 0 })
	}
	r := m.Must(m.Do("-p", p, "up", repo, "--yes", "--no-missions"))
	first := runs(r.Line)
	if id == "" || m.ID(p) != id {
		t.Errorf("up after create: the id is %q, want create's %q", m.ID(p), id)
	}
	host, err := os.Hostname()
	if err != nil {
		t.Fatal(err)
	}
	if out := m.Must(m.Do("-p", p, "info", "--json")).Out; !strings.Contains(out, host) {
		t.Errorf("info --json does not name the host %s that runs the services:\n%s", host, out)
	}

	holders := m.Procs("holder")
	if len(holders) == 0 {
		t.Fatal("setup: no holder runs")
	}
	inherited := []string{"AGENT_BUS_PROJECT=" + p}
	for _, args := range [][]string{{"restart"}, {"down"}} { // never the environment's project
		if r := m.With(inherited, args...); r.Code != 2 {
			t.Errorf("%s with AGENT_BUS_PROJECT alone: exit %d, want 2\n%s%s", r.Line, r.Code, r.Out, r.Err)
		}
	}
	if r := m.With(inherited, "up", "--yes", "--no-missions"); r.Code == 0 {
		t.Errorf("%s with AGENT_BUS_PROJECT alone: not refused\n%s%s", r.Line, r.Out, r.Err)
	}
	for _, args := range [][]string{{"-p", m.Other(), "down", p}, {"-p", p, "down", m.Other()}} { // two projects
		if r := m.Do(args...); r.Code != 2 {
			t.Errorf("%s: exit %d, want 2\n%s%s", r.Line, r.Code, r.Out, r.Err)
		}
	}
	if now := m.Dispatcher(p); now != first {
		t.Fatalf("a refused command touched the dispatcher: %d, was %d", now, first)
	}

	last := first
	for _, args := range [][]string{{"-p", p, "restart"}, {"--project", p, "service", "restart"}} {
		r := m.Must(m.Do(args...))
		m.Until(r.Line+": another dispatcher runs", func() bool { now := m.Dispatcher(p); return now != 0 && now != last })
		last = m.Dispatcher(p)
		if now := m.Procs("holder"); !slices.Equal(now, holders) {
			t.Errorf("%s: the holder's processes are %v, were %v", r.Line, now, holders)
		}
	}

	stopped(m.Do("-p", p, "down"))
	runs(m.Must(m.Do("up", p, repo, "--yes", "--no-missions")).Line)
	stopped(m.Do("down", p))
	if m.ID(p) != id {
		t.Errorf("the id is %q at the end, was %q", m.ID(p), id)
	}
}

// up never takes the word after it for another project than -p's.
func TestC2UpOfTwoProjects(t *testing.T) {
	m := NewMachine(t, c2)
	p, o := m.Project, m.Other()
	m.Known(p)
	m.Known(o)
	before := m.Seen(p, o)
	r := m.Do("-p", p, "up", o, "--yes", "--no-missions") // o is no folder here
	if r.Code == 0 {
		t.Errorf("%s: not refused\n%s%s", r.Line, r.Out, r.Err)
	}
	if ps := m.Procs(); len(ps) != 0 {
		t.Errorf("%s: it started %d processes", r.Line, len(ps))
	}
	now := m.Seen(o)
	for k, v := range before {
		if strings.HasPrefix(k, o+":") && now[k] != v {
			t.Errorf("%s: it changed %s", r.Line, k)
		}
	}
	for k := range now {
		if _, ok := before[k]; !ok && strings.HasPrefix(k, o+":") {
			t.Errorf("%s: it made %s", r.Line, k)
		}
	}
}

// CLI-T06: the help knows the new commands and suspend's --all.
func TestC2TheHelp(t *testing.T) {
	w := NewWorld(t, c2)
	index := w.OK(w.Agentbus(nil, "-h")).Out
	for _, c := range []string{"create", "restart", "info"} {
		if !regexp.MustCompile(`(?m)^\s+` + c + `\b`).MatchString(index) {
			t.Errorf("the index has no %s:\n%s", c, index)
		}
		if r := w.OK(w.Agentbus(nil, "help", c)); !strings.Contains(r.Out, "agentbus") {
			t.Errorf("%s: %s", r.Line, r.Out)
		}
	}
	if r := w.OK(w.Agentbus(nil, "help", "suspend")); !strings.Contains(r.Out, "suspend --all") {
		t.Errorf("suspend's help has no --all:\n%s", r.Out)
	}
}
