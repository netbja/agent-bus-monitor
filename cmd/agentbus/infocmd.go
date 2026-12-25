package main

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/internal/life"
	"github.com/netbja/agent-bus-monitor/projlist"
)

const infoUsage = "usage: agentbus -p <p> info [--json]"

type infoDeps struct {
	projectsDeps
	// Life reads the life that the broker has under the name.
	Life func(ctx context.Context, project string) (bus.Life, error)
}

func realInfoDeps(host string) infoDeps {
	return infoDeps{realProjectsDeps(host), func(ctx context.Context, project string) (bus.Life, error) {
		b, done, err := bus.OpenEnv(ctx, os.Getenv, host, project)
		if err != nil {
			return bus.Life{}, err
		}
		defer done()
		return b.Life(ctx)
	}}
}

// projectInfo is info --json: the project's line in projects --json, and more.
type projectInfo struct {
	projectLine
	Hosts      []projectHost `json:"hosts"`
	HostsKnown bool          `json:"hosts_known"` // false: the broker's records of them could not be read
	Sizes      projectSizes  `json:"sizes"`
	Past       []pastLife    `json:"past"`
	// PastKnown is false when the broker could not say which life is the
	// current one: past may then hold it too.
	PastKnown bool `json:"past_known"`
}

// projectHost is a host that the broker's records name, and the project's
// services that run on it now.
type projectHost struct {
	Name     string   `json:"name"`
	Services []string `json:"services"`
}

type projectSizes struct {
	Keys  *int  `json:"broker_keys"` // null: not read
	Files int64 `json:"files_bytes"` // the project's state folder here, its past lives included
}

type pastLife struct {
	ID     string     `json:"project_id"` // the folder's name for files of no known life
	Name   string     `json:"name"`       // what past close calls it
	Kind   string     `json:"kind"`
	Closed *time.Time `json:"closed,omitempty"`
	Size   int64      `json:"bytes"`
	Dir    string     `json:"dir"`
	Note   string     `json:"note,omitempty"`
}

// hosts are the hosts of l, this one first.
func (l projectLine) hosts(here string) []projectHost {
	out := []projectHost{}
	if l.place.here || len(l.svcUp) > 0 {
		out = append(out, projectHost{plainHost(here), append([]string{}, l.svcUp...)})
	}
	for _, h := range l.place.others {
		runs := []string{}
		for _, k := range l.place.kinds() {
			if l.place.running[k] == h {
				runs = append(runs, k)
			}
		}
		out = append(out, projectHost{plainHost(h), runs})
	}
	return out
}

// runInfo tells one project: what projects says of it, its id, the hosts that
// ran it, its sizes and its past lives here. It writes nothing. What a broker
// that is down leaves unknown is said, and is no failure, as in projects.
func runInfo(ctx context.Context, project string, args []string, d infoDeps, out, errw io.Writer) int {
	args, asJSON := extractBool(args, "--json")
	switch {
	case len(args) > 0:
		fmt.Fprintln(errw, infoUsage)
		return 2
	case !bus.ValidName(project):
		fmt.Fprintln(errw, "agentbus info: project required: pass -p <p> or set AGENT_BUS_PROJECT\n"+infoUsage)
		return 2
	}
	fail := func(err error) int { fmt.Fprintf(errw, "agentbus info: %v\n", err); return 1 }
	d.Broker = nil // the other projects are not asked for
	lines, unread := gatherNamed(d.projectsDeps, project)
	i := projectInfo{projectLine: lines[0], Past: []pastLife{}}
	i.Hosts = i.hosts(d.Host)
	present, absent := i.Broker == projlist.Present.String(), i.Broker == projlist.Absent.String()
	i.HostsKnown = absent || present && d.Records != nil && !i.place.unread
	if absent {
		i.Sizes.Keys = new(int)
	} else if present {
		keys, err := d.Keys(ctx, project)
		note(&unread.broker, err)
		if n := len(keys); err == nil {
			i.Sizes.Keys = &n
		}
	}

	h, err := life.On(project, d.Env)
	if err != nil {
		return fail(err)
	}
	var now bus.Life
	if !absent {
		now, err = d.Life(ctx, project)
		note(&unread.broker, err)
	}
	i.PastKnown = err == nil
	past, err := h.Pasts(now)
	if err != nil {
		return fail(fmt.Errorf("the past lives of %s: %w", project, err))
	}
	for _, p := range past {
		l := pastLife{ID: p.ID, Name: p.Name(), Kind: p.Kind, Size: p.Size, Dir: p.Dir, Note: p.Note}
		if !p.Closed.IsZero() {
			l.Closed = &p.Closed
		}
		i.Past = append(i.Past, l)
	}
	if i.Sizes.Files, err = h.Size(); err != nil {
		return fail(fmt.Errorf("the files of %s: %w", project, err))
	}
	if !asJSON {
		i.readSuspended(d.projectsDeps, &unread)
	}
	if unread.templates != nil {
		fmt.Fprintf(errw, "agentbus info: %v\n", unread.templates)
	}
	for _, l := range unreadNotices(unread, 0) {
		fmt.Fprintln(errw, l)
	}
	if asJSON {
		b, _ := json.MarshalIndent(i, "", "  ")
		fmt.Fprintln(out, string(b))
		return 0
	}
	for _, l := range i.text() {
		fmt.Fprintln(out, l)
	}
	return 0
}

func (i projectInfo) text() []string {
	state := strings.ReplaceAll(i.State, "_", " ")
	if i.suspended {
		state += ", suspended"
	}
	var out []string
	say := func(name, value string) { out = append(out, fmt.Sprintf("  %-11s%s", name, value)) }
	id := "not read"
	if i.ID != nil {
		id = cmp.Or(*i.ID, "none")
	}
	say("id", id)
	say("folder", cmp.Or(plainLine(i.Dir), "none known: no template here"))
	say("services", i.Services)
	agents := "not read"
	if i.Agents {
		agents = fmt.Sprintf("%d alive, %d dead, %d unknown", i.Alive, i.Dead, i.Unknown)
	}
	say("agents", agents)
	if len(i.down) > 0 {
		say("down", strings.Join(i.down, ", "))
	}
	var hosts []string
	for _, h := range i.Hosts {
		if len(h.Services) > 0 {
			h.Name += " (runs " + strings.Join(h.Services, ", ") + ")"
		}
		hosts = append(hosts, h.Name)
	}
	if !i.HostsKnown {
		hosts = append(hosts, "others not read")
	}
	say("hosts", cmp.Or(strings.Join(hosts, "; "), "none recorded"))
	keys := "not read"
	if i.Sizes.Keys != nil {
		keys = fmt.Sprint(*i.Sizes.Keys)
	}
	say("size", fmt.Sprintf("%s keys on the broker, %s of files here", keys, sizeText(i.Sizes.Files)))
	switch {
	case len(i.Past) == 0: // nor the current one, when it is not known
		say("past lives", "none here")
	case i.PastKnown:
		say("past lives", fmt.Sprint(len(i.Past)))
	default:
		say("past lives", fmt.Sprintf("%d, the current one may be among them", len(i.Past)))
	}
	for _, p := range i.Past {
		out = append(out, strings.TrimRight(fmt.Sprintf("    %s  %s  %s  %s", p.Name, p.Kind, sizeText(p.Size), p.Note), " "))
	}
	return append([]string{i.Name + ": " + state}, out...)
}
