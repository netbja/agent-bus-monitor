package main

import (
	"fmt"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/charmbracelet/x/ansi"

	"github.com/netbja/agent-bus-monitor/attention"
	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/internal/textfmt"
	"github.com/netbja/agent-bus-monitor/relaunch"
	"github.com/netbja/agent-bus-monitor/service"
)

// Several hosts may share a broker (a tunnel, a remote one). A project of
// another host has neither its units nor its processes here, which must not
// read as a project that is down: `agentbus projects` would invite the reader
// to start a second copy of it, or to clean it up.

// projectRecords is what the broker holds of the hosts a project's services
// run on ({p}:services), and its clock.
type projectRecords struct {
	install  *bus.ServicesInstall
	services map[string]bus.ServiceRecord
	now      time.Time
}

// serviceWord ends a service's name in a list of what is down or runs.
const serviceWord = " service"

// projectPlace is where a project was seen, by those records.
type projectPlace struct {
	running map[string]string // the services another host refreshes now, with that host
	others  []string          // the other hosts named, refreshed or not
	here    bool              // this host is named
	unread  bool              // the records could not be read
}

// place reads r for a reader on host here, where the services up run: what
// one of them last wrote is its own, under this host's former name too.
func (r projectRecords) place(here string, up []string) projectPlace {
	p := projectPlace{running: map[string]string{}}
	see := func(host string) {
		switch {
		case host == "":
		case host == here:
			p.here = true
		case !slices.Contains(p.others, host):
			p.others = append(p.others, host)
		}
	}
	if r.install != nil {
		see(r.install.Host)
	}
	for _, k := range service.Kinds {
		rec, has := r.services[k]
		if !has || slices.Contains(up, k) {
			continue
		}
		see(rec.Host)
		if rec.Host != "" && rec.Host != here {
			switch attention.ServiceFact(rec, true, "", r.now) {
			case "down", "failed", "gave-up", "stopped":
			default:
				p.running[k] = rec.Host
			}
		}
	}
	return p
}

// judge is one agent's life as this host can tell it. A pid that is not here
// proves an agent dead only when it ran here: one that may run on another
// host is unknown, and counted in foreign.
func (l *projectLine) judge(s bus.AgentSnapshot, has bool, d projectsDeps) relaunch.Life {
	life := relaunch.SnapLife(s, has, d.ProcStart)
	if life != relaunch.LifeDead || s.BootID != "" && s.BootID == d.Boot {
		return life
	}
	otherBoot := s.BootID != "" && d.Boot != ""
	switch {
	case otherBoot && !d.BootAt.IsZero() && s.IdentTS > d.BootAt.UnixMilli():
		l.abroad = true // proved by another kernel while this one ran
	case len(l.place.others) > 0 || l.place.unread:
	case otherBoot && !l.place.here && !l.Template && l.installed == 0:
		// Nothing says it ever ran here.
	default:
		return life
	}
	l.foreign++
	return relaunch.LifeUnknown
}

// settleElsewhere drops from what is down here what another host runs: a
// service it refreshes, and everything when nothing of the project runs here,
// where `agentbus up` would start a second copy.
func (l *projectLine) settleElsewhere() {
	if len(l.place.running) == 0 {
		return
	}
	l.Elsewhere = plainHost(l.place.running[l.place.kinds()[0]])
	if !l.upHere() {
		l.down = nil
		return
	}
	l.down = slices.DeleteFunc(l.down, func(what string) bool {
		kind, ok := strings.CutSuffix(what, serviceWord)
		return ok && l.place.running[kind] != ""
	})
}

// kinds are the services that run elsewhere, in the usual order.
func (p projectPlace) kinds() []string {
	var out []string
	for _, k := range service.Kinds {
		if p.running[k] != "" {
			out = append(out, k)
		}
	}
	return out
}

// whereLines say, under a project's row, which other host runs it, or may.
func whereLines(l projectLine, width int) []string {
	var out []string
	say := func(s string) { out = append(out, wrapWords("    "+s, width, 6)...) }
	byHost := map[string][]string{}
	var hosts []string
	for _, k := range l.place.kinds() {
		h := l.place.running[k]
		if byHost[h] == nil {
			hosts = append(hosts, h)
		}
		byHost[h] = append(byHost[h], k+serviceWord)
	}
	for _, h := range hosts {
		say("on " + plainHost(h) + ": " + strings.Join(byHost[h], ", "))
	}
	if l.State != projectUnknown {
		return out
	}
	switch {
	case len(l.place.others) > 0:
		var names []string
		for _, h := range l.place.others {
			names = append(names, plainHost(h))
		}
		say("last seen on " + strings.Join(names, ", "))
	case l.abroad:
		say("last seen on another host")
	case l.foreign > 0:
		say("last seen on another host, or before this one last started")
	}
	return out
}

// plainHost is a host name off the broker, where any client may write one,
// fit for one line of a terminal.
func plainHost(h string) string {
	return ansi.Truncate(plainLine(textfmt.OneLine(h)), 64, "…")
}

// hostBootTime is when this host started; zero when it cannot be read.
func hostBootTime() time.Time {
	if raw, err := os.ReadFile("/proc/stat"); err == nil {
		return parseBootTime(string(raw))
	}
	return parseBootTime(hostBoot()) // macOS: kern.boottime
}

// parseBootTime reads /proc/stat's btime, or kern.boottime's sec.
func parseBootTime(s string) time.Time {
	for _, line := range strings.Split(s, "\n") {
		for _, form := range []string{"btime %d", "{ sec = %d"} {
			var sec int64
			if n, _ := fmt.Sscanf(line, form, &sec); n == 1 {
				return time.Unix(sec, 0)
			}
		}
	}
	return time.Time{}
}
