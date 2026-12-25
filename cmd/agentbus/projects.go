package main

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"sort"
	"time"

	"github.com/BurntSushi/toml"

	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/lifecycle"
	"github.com/netbja/agent-bus-monitor/projlist"
	"github.com/netbja/agent-bus-monitor/relaunch"
	"github.com/netbja/agent-bus-monitor/rolecfg"
	"github.com/netbja/agent-bus-monitor/service"
)

// projectsDeps are the sources of `agentbus projects`, each allowed to fail.
type projectsDeps struct {
	Env func(string) string
	// Keys lists a project's broker keys; nil when the broker cannot be dialled.
	Keys projlist.KeysFunc
	// Broker lists the broker's projects (bus.Projects); nil like Keys.
	Broker func(ctx context.Context) ([]bus.ProjectSummary, error)
	// BrokerErr is why Keys and Broker are nil.
	BrokerErr error
	// Agents reads a project's {p}:agents.
	Agents func(project string) (map[string]bus.AgentSnapshot, error)
	// Parked says which of a project's agents parked themselves, and whose
	// record is unreadable (bus.ParkedOf); nil: none is known to be parked.
	Parked func(project string, snaps map[string]bus.AgentSnapshot) (parked, unread map[string]bool, err error)
	// Pause reads a project's pause (bus.Pause); nil: none is known.
	Pause func(project string) (*bus.PauseRecord, error)
	// Records reads the hosts a project's services run on; nil: none is known.
	Records func(project string) (projectRecords, error)
	// ID reads a project's id, "" for none; nil: none is known.
	ID func(project string) (string, error)
	// Host, Boot and BootAt are this host's name, its boot id and when that
	// boot was; empty when unknown.
	Host, Boot string
	BootAt     time.Time
	ProcStart  func(int) (uint64, error)
	// Services finds the manager; nil means none.
	Services func() (service.Manager, string)
	Now      func() time.Time // nil = time.Now
	Width    int              // the terminal's columns; 0 = not a terminal, nothing is shortened
	Color    bool
}

// projectLine is one project as `agentbus projects --json` prints it.
type projectLine struct {
	Name     string `json:"name"`
	Dir      string `json:"dir,omitempty"`
	Template bool   `json:"template"`
	Broker   string `json:"broker"`   // present, absent, ?
	Services string `json:"services"` // running, stopped, none, ?
	Alive    int    `json:"alive"`
	Dead     int    `json:"dead"`
	Unknown  int    `json:"unknown"`
	Agents   bool   `json:"agents_known"` // false: the broker could not be read
	// ID is the project's id on the broker: "" for none, null when it could not
	// be read.
	ID    *string `json:"project_id"`
	State string  `json:"state"` // one of the project* states
	// Elsewhere is another host that runs a service of the project now.
	Elsewhere string `json:"elsewhere,omitempty"`

	// What the state and the text need beyond those fields.
	total     int      // the template's agents
	unsure    int      // dead agents whose park record could not be read
	strays    []string // live agents the template does not name
	unknowns  int      // the ones nothing is known of, neither
	foreign   int      // agents that may run on another host
	abroad    bool     // one of them surely ran there
	place     projectPlace
	installed int      // services installed here
	svcUp     []string // the services that run here
	down      []string // what should run and does not: services, then agents
	badTpl    bool     // no template was read, but there is or may be one
	suspended bool     // read for the text only
	last      time.Time
}

// The states of a project, in the order the text lists them.
const (
	projectAttention  = "attention"   // partly up
	projectRunning    = "running"     // something runs, nothing is known to be down
	projectUnknown    = "unknown"     // nothing is seen running, and a source could not be read
	projectStopped    = "stopped"     // a template, nothing running
	projectNotStarted = "not_started" // a template the broker has never heard of
	projectLeftover   = "leftover"    // no template, nothing running
)

// up reports whether anything of the project is seen running, here or on
// another host.
func (l projectLine) up() bool { return l.upHere() || len(l.place.running) > 0 }

func (l projectLine) upHere() bool { return len(l.svcUp) > 0 || l.Alive > 0 || len(l.strays) > 0 }

// endedHere: the template's agents all ran here and are dead. One nothing is
// known of may live on another host the records name.
func (l projectLine) endedHere() bool { return l.Dead > 0 && l.Unknown == 0 }

// state is the project's state from what could be read. An unknown agent is
// never a dead one, a parked one left on purpose, and neither a source that
// could not be read nor another host makes a project stopped or left over.
func (l projectLine) state() string {
	absent := l.Broker == projlist.Absent.String()
	switch {
	case l.up() && len(l.down) > 0:
		return projectAttention
	case l.up():
		return projectRunning
	case l.Template && absent:
		return projectNotStarted
	case l.Services == "?" || !l.Agents && !absent || l.badTpl || l.place.unread:
		return projectUnknown
	case l.foreign > 0 || len(l.place.others) > 0 && !l.endedHere():
		return projectUnknown
	case l.Template:
		return projectStopped
	}
	return projectLeftover
}

// readServices sets Services: running when every installed service runs,
// stopped when one does not, none when nothing is installed, ? when the
// manager cannot tell. What it could read still counts as up or down.
func (l *projectLine) readServices(m service.Manager) error {
	installed, stopped := 0, 0
	var failed error
	for _, k := range service.Kinds {
		st, err := m.State(l.Name, k)
		switch {
		case err != nil:
			failed = err
		case !st.Installed:
		case st.Active:
			installed++
			l.svcUp = append(l.svcUp, k)
		default:
			installed++
			stopped++
			l.down = append(l.down, k+serviceWord)
		}
	}
	l.installed = installed
	switch {
	case failed != nil:
		l.Services = "?"
	case installed == 0:
		l.Services = "none"
	case stopped > 0:
		l.Services = "stopped"
	default:
		l.Services = "running"
	}
	return failed
}

// readAgents counts the template's roles by the snapshot rule, and names the
// dead ones that did not park themselves.
func (l *projectLine) readAgents(roles []string, d projectsDeps) error {
	snaps, err := d.Agents(l.Name)
	if err != nil {
		return err
	}
	l.Agents = true
	var dead []string
	for _, role := range roles {
		s, has := snaps[role]
		switch l.judge(s, has, d) {
		case relaunch.LifeAlive:
			l.Alive++
		case relaunch.LifeDead:
			l.Dead++
			dead = append(dead, role)
		default:
			l.Unknown++
		}
	}
	for n, s := range snaps {
		if slices.Contains(roles, n) || !bus.ValidName(n) { // any client may write a name
			continue
		}
		switch l.judge(s, true, d) {
		case relaunch.LifeAlive:
			l.strays = append(l.strays, n)
		case relaunch.LifeUnknown:
			l.unknowns++
		}
	}
	sort.Strings(l.strays)
	if len(dead) == 0 || d.Parked == nil {
		l.down = append(l.down, dead...)
		return nil
	}
	parked, unread, err := d.Parked(l.Name, snaps)
	for _, role := range dead {
		switch {
		case parked[role]:
		case err != nil || unread[role]:
			l.unsure++
		default:
			l.down = append(l.down, role)
		}
	}
	return err
}

// projectUnread is why a source could not be read: its first failure, nil
// when it was.
type projectUnread struct{ templates, broker, services error }

// note keeps a source's first failure.
func note(to *error, err error) {
	if *to == nil {
		*to = err
	}
}

// gatherProjects lists every known project, by name, with what each source
// says of it, and what could not be read.
func gatherProjects(d projectsDeps) ([]projectLine, projectUnread) { return gatherNamed(d, "") }

// gatherNamed is gatherProjects for the one project only, whatever is known of
// it; "" is every project.
func gatherNamed(d projectsDeps, only string) ([]projectLine, projectUnread) {
	var unread projectUnread
	dir := rolecfg.ProjectsDir(d.Env)
	rows, err := projlist.Templates(dir)
	unread.templates = err
	byName := map[string]bool{}
	for _, r := range rows {
		byName[r.Name] = true
	}
	add := func(name string) {
		if !byName[name] && bus.ValidName(name) {
			byName[name] = true
			rows = append(rows, projlist.Row{Name: name})
		}
	}
	var m service.Manager
	why := "none is configured"
	if d.Services != nil {
		m, why = d.Services()
	}
	if m == nil {
		unread.services = errors.New(why)
	} else { // a project with units but no template still shows
		units, err := m.List()
		note(&unread.services, err)
		for _, u := range units {
			add(u.Project)
		}
	}
	last := map[string]time.Time{}
	if d.Broker != nil { // a project only the broker knows (made on another machine) still shows
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		sums, err := d.Broker(ctx)
		cancel()
		note(&unread.broker, err)
		for _, s := range sums {
			add(s.Project)
			if s.LastTS > 0 {
				last[s.Project] = time.UnixMilli(s.LastTS)
			}
		}
	}
	if only != "" {
		add(only)
		rows = slices.DeleteFunc(rows, func(r projlist.Row) bool { return r.Name != only })
	}
	sort.Slice(rows, func(i, j int) bool { return rows[i].Name < rows[j].Name })
	if d.Keys == nil {
		note(&unread.broker, cmp.Or(d.BrokerErr, errors.New("not connected")))
	} else {
		rows = projlist.Annotate(context.Background(), rows, d.Keys, 2*time.Second)
	}
	lines := []projectLine{}
	for _, r := range rows {
		note(&unread.broker, r.Err)
		l := projectLine{Name: r.Name, Dir: r.WorkingDir, Template: r.Path != "", Broker: r.Broker.String(), Services: "?", last: last[r.Name]}
		if !l.Template { // a file Templates skipped is a template all the same
			_, err := os.Stat(filepath.Join(dir, r.Name+".toml"))
			l.badTpl = unread.templates != nil || err == nil
		}
		if m != nil {
			note(&unread.services, l.readServices(m))
		}
		roles := templateRoles(r.Path, r.Name)
		l.total = len(roles)
		if r.Broker == projlist.Present && d.Records != nil { // before the agents: it says whose pids are ours
			rec, err := d.Records(r.Name)
			note(&unread.broker, err)
			if l.place.unread = err != nil; err == nil { // a failed read may still hold records, and no clock to judge them by
				l.place = rec.place(d.Host, l.svcUp)
			}
		}
		switch {
		case r.Broker == projlist.Absent:
			l.ID = new(string)
		case r.Broker == projlist.Present && d.ID != nil:
			id, err := d.ID(r.Name)
			note(&unread.broker, err)
			if err == nil {
				l.ID = &id
			}
		}
		if r.Broker == projlist.Present && d.Agents != nil {
			note(&unread.broker, l.readAgents(roles, d))
		}
		l.settleElsewhere()
		l.State = l.state()
		lines = append(lines, l)
	}
	return lines, unread
}

// runProjects lists every known project: its template, the broker's answer,
// its services and its agents. It needs no project and works with Redis
// down (it says so, and calls no project stopped). Exit 0 even then.
func runProjects(args []string, d projectsDeps, stdout, stderr io.Writer) int {
	asJSON := false
	for _, a := range args {
		switch a {
		case "--json":
			asJSON = true
		default:
			fmt.Fprintln(stderr, "usage: agentbus projects [--json]")
			return 2
		}
	}
	lines, unread := gatherProjects(d)
	if unread.templates != nil {
		fmt.Fprintf(stderr, "agentbus projects: %v\n", unread.templates)
	}
	if asJSON {
		out, _ := json.MarshalIndent(lines, "", "  ")
		fmt.Fprintln(stdout, string(out))
		return 0
	}
	for i := range lines { // a suspended project comes back with resume, not up
		lines[i].readSuspended(d, &unread)
	}
	now := time.Now()
	if d.Now != nil {
		now = d.Now()
	}
	for _, s := range projectsLines(lines, unread, projectsView{now: now, env: d.Env, width: d.Width, color: d.Color}) {
		fmt.Fprintln(stdout, s)
	}
	return 0
}

// readSuspended is for the text, of a project that is not up.
func (l *projectLine) readSuspended(d projectsDeps, unread *projectUnread) {
	if d.Pause == nil || l.Broker != projlist.Present.String() || l.State != projectAttention && l.State != projectStopped {
		return
	}
	rec, err := d.Pause(l.Name)
	note(&unread.broker, err)
	l.suspended = err == nil && rec != nil && rec.Suspended()
}

// templateRoles are the roles the template's tabs launch for project.
func templateRoles(path, project string) []string {
	if path == "" {
		return nil
	}
	var tpl upTemplate
	if _, err := toml.DecodeFile(path, &tpl); err != nil {
		return nil
	}
	var roles []string
	for _, t := range tpl.Tabs {
		if r, ok := relaunch.LaunchRole(t.Command, project); ok {
			roles = append(roles, r)
		}
	}
	return roles
}

func realProjectsDeps(broker string) projectsDeps {
	d := projectsDeps{
		Env:       os.Getenv,
		ProcStart: procStartFn(),
		Boot:      lifecycle.HostBootID(),
		BootAt:    hostBootTime(),
		Services: func() (service.Manager, string) {
			return service.Detect(runtime.GOOS, service.CommandRunner(service.ManagerBin(runtime.GOOS, os.Getenv)), os.Getenv)
		},
	}
	d.Host, _ = os.Hostname()
	d.Width, d.Color = projectsScreen(os.Stdout, os.Getenv)
	// The client lives as long as the command; a broker that is down answers
	// each probe with an error, which reads as ?.
	c, err := bus.Connect(broker)
	d.BrokerErr = err
	d.Agents = func(string) (map[string]bus.AgentSnapshot, error) { return nil, err }
	if err == nil {
		within := func(p string, read func(context.Context, *bus.Bus) error) error {
			b, err := bus.Open(c, p)
			if err != nil {
				return err
			}
			ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
			defer cancel()
			return read(ctx, b)
		}
		d.Agents = func(p string) (snaps map[string]bus.AgentSnapshot, err error) {
			err = within(p, func(ctx context.Context, b *bus.Bus) (err error) { snaps, err = b.Agents(ctx); return err })
			return snaps, err
		}
		d.Parked = func(p string, snaps map[string]bus.AgentSnapshot) (parked, unread map[string]bool, err error) {
			err = within(p, func(ctx context.Context, b *bus.Bus) (err error) {
				parked, unread, err = b.ParkedOf(ctx, snaps)
				return err
			})
			return parked, unread, err
		}
		d.ID = func(p string) (id string, err error) {
			err = within(p, func(ctx context.Context, b *bus.Bus) (err error) { id, err = b.ProjectID(ctx); return err })
			return id, err
		}
		d.Pause = func(p string) (rec *bus.PauseRecord, err error) {
			err = within(p, func(ctx context.Context, b *bus.Bus) (err error) {
				rec, err = b.Pause(ctx)
				return err
			})
			return rec, err
		}
		d.Records = func(p string) (rec projectRecords, err error) {
			err = within(p, func(ctx context.Context, b *bus.Bus) (err error) {
				if rec.install, rec.services, err = b.ServiceStates(ctx); err == nil {
					rec.now, err = b.ServerTime(ctx)
				}
				return err
			})
			return rec, err
		}
		d.Keys = func(ctx context.Context, p string) ([]string, error) { return bus.ProjectKeys(ctx, c, p) }
		d.Broker = func(ctx context.Context) ([]bus.ProjectSummary, error) { return bus.Projects(ctx, c) }
	}
	return d
}
