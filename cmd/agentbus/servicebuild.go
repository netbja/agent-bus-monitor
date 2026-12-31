package main

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"slices"
	"strings"
	"time"

	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/health"
	"github.com/netbja/agent-bus-monitor/internal/dispatchsvc"
	"github.com/netbja/agent-bus-monitor/service"
	"github.com/netbja/agent-bus-monitor/setup"
	"github.com/netbja/agent-bus-monitor/update"
)

// service-build's reader (undelivered-role R3): the installed agentbus says its
// build and which services run another (service stale, as setup asks it), and the
// updater's auto.json why. This process may itself be the old build, so it answers
// neither.

// installedAgentbus runs the installed agentbus with args, its stdout.
type installedAgentbus struct {
	path string
	run  func(ctx context.Context, path string, args ...string) (string, error)
}

func realInstalledAgentbus() installedAgentbus {
	return installedAgentbus{path: service.InstalledBin(), run: func(ctx context.Context, path string, args ...string) (string, error) {
		cmd := exec.CommandContext(ctx, path, args...)
		cmd.WaitDelay = time.Second
		out, err := cmd.Output()
		return string(out), err
	}}
}

// installedServices is oldServices on this machine.
func installedServices(getenv func(string) string) dispatchsvc.OldServices {
	a := realInstalledAgentbus()
	return func(ctx context.Context, b *bus.Bus, now time.Time) (health.ServiceBuildInput, error) {
		return oldServices(ctx, b, a, getenv, now)
	}
}

// oldServices is what service-build judges, for b's project.
func oldServices(ctx context.Context, b *bus.Bus, a installedAgentbus, getenv func(string) string, now time.Time) (health.ServiceBuildInput, error) {
	in := health.ServiceBuildInput{Project: b.Project(), Now: now}
	st, err := os.Stat(a.path)
	if err != nil {
		return in, errors.New("the installed agentbus unavailable")
	}
	in.InstalledAt = st.ModTime()
	out, err := a.run(ctx, a.path, "version")
	for _, l := range strings.Split(out, "\n") {
		if id, ok := strings.CutPrefix(l, "agentbus build "); ok {
			in.Installed = strings.TrimSpace(id)
		}
	}
	if err != nil || in.Installed == "" {
		return in, errors.New("the installed agentbus does not say its build")
	}
	out, err = a.run(ctx, a.path, "service", "stale")
	if err != nil {
		return in, errors.New("the installed agentbus cannot list the services")
	}
	auto := update.ReadAuto(update.Dir(setup.StateDir(getenv)))
	stale := map[string]string{}
	for _, l := range strings.Split(out, "\n") {
		if f := strings.Fields(l); len(f) >= 3 && f[0] == in.Project {
			stale[f[1]] = strings.TrimPrefix(strings.Join(f[2:], " "), "-")
		}
	}
	_, records, err := b.ServiceStates(ctx)
	if err != nil {
		return in, errors.New("service state unavailable")
	}
	for _, k := range slices.Sorted(slices.Values(service.Kinds)) {
		build, old := stale[k]
		h, held := auto.Hold(in.Project, k, in.Installed)
		if !old { // one that failed may not run at all, and one restarted by hand since is well
			build = records[k].Build
			old = held && h.State == update.ServiceFailed && build != in.Installed
		}
		if !old {
			continue
		}
		o := health.OldService{Kind: k, Build: build}
		if held {
			o.Reason = h.State + ": " + h.Reason
		}
		in.Old = append(in.Old, o)
	}
	return in, nil
}
