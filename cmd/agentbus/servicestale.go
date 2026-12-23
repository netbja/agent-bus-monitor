package main

import (
	"context"
	"fmt"
	"io"
	"os"
	"sort"
	"time"

	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/dispatch"
	"github.com/netbja/agent-bus-monitor/service"
)

// staleService is a project service running another build than this
// agentbus (P2-13): Build is the one it recorded, "" when unknown (started
// before builds were recorded, or its record is another process's).
type staleService struct{ Project, Kind, Build string }

// staleServices are units, running on this host, whose process recorded a
// build other than build. A stopped unit starts on the binary installed now;
// a record from another host says nothing about this one. Holders are not
// units (m.List): an upgrade never restarts one (herdr exit spec 4.4a).
func staleServices(units []service.Unit, state func(project, kind string) service.State,
	records func(project string) (map[string]bus.ServiceRecord, error), host, build string, isUnit func(pid, unit int) bool) []staleService {
	var out []staleService
	read := map[string]map[string]bus.ServiceRecord{}
	for _, u := range units {
		st := state(u.Project, u.Kind)
		if !st.Active {
			continue
		}
		recs, ok := read[u.Project]
		if !ok {
			recs, _ = records(u.Project) // unreadable: no record, so unknown, so listed
			read[u.Project] = recs
		}
		r, ok := recs[u.Kind]
		if ok && r.Host != "" && r.Host != host {
			continue
		}
		if b := unitBuild(st, r, ok, isUnit); b != build {
			out = append(out, staleService{u.Project, u.Kind, b})
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Project != out[j].Project {
			return out[i].Project < out[j].Project
		}
		return out[i].Kind < out[j].Kind
	})
	return out
}

// unitBuild is the build that the process of a unit in state st runs, by its
// record r (ok: there is one); "" when unknown: a record of another PID was
// written by a process that is gone, so its build says nothing about this one.
func unitBuild(st service.State, r bus.ServiceRecord, ok bool, isUnit func(pid, unit int) bool) string {
	if !ok || (st.PID > 0 && !isUnit(r.PID, st.PID)) {
		return ""
	}
	return r.Build
}

// unitProcess is the rule that tells whether pid, a service record's, is the
// process of the unit whose manager gives unit (dev-review D.3 step 4): under
// systemd or launchd that PID itself (the units exec the binary directly);
// under agentbus's own supervisor (service.Detached), whose PID it is, the
// child it runs the service as. Without that case every service of such a
// host would read as an unknown build, and be offered for restart at each
// install.
func unitProcess(m service.Manager, parent func(pid int) int) func(pid, unit int) bool {
	if _, ok := m.(service.Detached); ok {
		return func(pid, unit int) bool { return pid > 0 && parent(pid) == unit }
	}
	return func(pid, unit int) bool { return pid == unit }
}

// parentPID is pid's parent, 0 when it cannot be read.
func parentPID(pid int) int {
	if up := dispatch.Ancestors(pid); len(up) > 0 {
		return up[0].PID
	}
	return 0
}

// printStale is one "<project> <kind> <build>" line each, "-" for an
// unknown build: what setup reads.
func printStale(w io.Writer, list []staleService) {
	for _, s := range list {
		b := s.Build
		if b == "" {
			b = "-"
		}
		fmt.Fprintf(w, "%s %s %s\n", s.Project, s.Kind, b)
	}
}

// serviceStale is `agentbus service stale`: this host's project services
// still running another build than this agentbus, for setup's question.
func serviceStale(d serviceCmdDeps, stdout, stderr io.Writer) int {
	units, err := d.Manager.List()
	if err != nil {
		fmt.Fprintln(stderr, "error: "+err.Error())
		return 1
	}
	host, _ := os.Hostname()
	build := ""
	if d.HolderBuild != nil {
		build = d.HolderBuild()
	}
	state := func(p, k string) service.State { st, _ := d.Manager.State(p, k); return st }
	records := func(p string) (map[string]bus.ServiceRecord, error) {
		if d.Bus == nil {
			return nil, nil
		}
		b, err := d.Bus(p)
		if err != nil {
			return nil, err
		}
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		_, recs, err := b.ServiceStates(ctx)
		return recs, err
	}
	printStale(stdout, staleServices(units, state, records, host, build, unitProcess(d.Manager, parentPID)))
	return 0
}
