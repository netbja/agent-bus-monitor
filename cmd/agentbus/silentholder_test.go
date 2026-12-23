package main

import (
	"errors"
	"fmt"

	"strings"
	"testing"

	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/dispatch"
	"github.com/netbja/agent-bus-monitor/service"
	"github.com/netbja/agent-bus-monitor/termhost"
)

// describingManager is the fake manager with holder units it can name.
type describingManager struct {
	*fakeManager
	units []service.HolderUnit
	procs map[string]service.HolderProc
	err   error
}

func (m describingManager) HolderUnits(string) ([]service.HolderUnit, error) { return m.units, nil }

func (m describingManager) HolderProc(_, key string) (service.HolderProc, error) {
	return m.procs[key], m.err
}

// dev-review D.6: a silent holder blocks every start, the recovery pop too, so
// the person gets its socket, its unit, its process, the agents last seen
// there and the command that ends it with them. agentbus runs none of it.
func TestSilentHolderWayOut(t *testing.T) {
	const key, other = "v1.2.3.0123456789", "v1.2.4.0123456789"
	const sock = "/run/agentbus/demo/h-0123456789abcdef.sock"
	agents := map[string]bus.AgentSnapshot{
		"coder":    {Pane: key + "/t1", PID: 10, PIDStart: 1},
		"master":   {Pane: other + "/t2", PID: 11, PIDStart: 1}, // another holder's
		"docs":     {Pane: key + "/t3", PID: 12, PIDStart: 1},   // its process is gone
		"foureyes": {Pane: "t4"},                                // never proved: may be there
		"sentinel": {Pane: "t5"},                                // on the holder that answers
		"Bad":      {Pane: key + "/t9"},
		"person":   {},
	}
	look := termhost.Look{Answered: 1, Terms: []termhost.Term{{ID: other + "/t2", Name: "master", Alive: true}, {ID: other + "/t5", Name: "sentinel", Alive: true}}}
	proc := service.HolderProc{Unit: "agentbus-holder.demo." + key + ".service", PID: 4242, Stop: "systemctl --user stop agentbus-holder.demo." + key + ".service"}
	named := describingManager{units: []service.HolderUnit{{Project: "demo", Key: key}}, procs: map[string]service.HolderProc{key: proc}}
	d := func(m service.Manager) wayOutDeps {
		return wayOutDeps{Services: func() (service.Manager, string) { return m, "none" },
			Agents: func(string) (map[string]bus.AgentSnapshot, error) { return agents, nil },
			ProcStart: func(pid int) (uint64, error) {
				if pid == 12 {
					return 0, dispatch.ErrNoProcess
				}
				return 1, nil
			},
			SocketIsOf: func(path, k string) bool { return path == sock && k == key }}
	}
	for _, c := range []struct {
		name        string
		key         string
		m           service.Manager
		wants, nots []string
	}{
		{"its key names its unit", key, named, []string{sock, "no answer within 3s", proc.Unit, "pid 4242", "agents last seen in it: coder, foureyes\n",
			"ends every agent still in it", "  " + proc.Stop + "\n", "agentbus never runs it"}, []string{"docs", "master", "sentinel", "Bad", "person"}},
		{"its key file is gone: the unit is found by its socket", "", named, []string{proc.Unit, "pid 4242", proc.Stop, "coder, foureyes\n"}, []string{"master"}},
		{"the manager gives no process", key, describingManager{units: named.units, procs: map[string]service.HolderProc{key: {Unit: proc.Unit, Stop: proc.Stop}}},
			[]string{proc.Unit, "no process", "lsof " + sock}, []string{proc.Stop, "pid 0"}},
		{"the manager gives no answer", key, describingManager{units: named.units, procs: map[string]service.HolderProc{key: {Unit: proc.Unit, Stop: proc.Stop}}, err: errors.New("no bus")},
			[]string{proc.Unit, "no bus", proc.Stop}, nil},
		{"no unit is its", "", describingManager{}, []string{"no unit", "lsof " + sock, "coder, foureyes\n"}, []string{"systemctl"}},
		{"no service manager", key, nil, []string{"no unit", "lsof " + sock}, []string{"systemctl"}},
	} {
		l := look
		l.Silent = []termhost.SilentHolder{{Socket: sock, Key: c.key, Why: "no answer within 3s"}}
		got := silentHolderHelp("demo", d(c.m), fmt.Errorf("wrapped: %w", l.Unknown()))
		for _, w := range c.wants {
			if !strings.Contains(got, w) {
				t.Errorf("%s: lacks %q:\n%s", c.name, w, got)
			}
		}
		for _, w := range c.nots {
			if strings.Contains(got, w) {
				t.Errorf("%s: says %q:\n%s", c.name, w, got)
			}
		}
	}
	// Agents nobody can read, and an error that names no holder.
	x := d(named)
	x.Agents = func(string) (map[string]bus.AgentSnapshot, error) { return nil, errors.New("connection refused") }
	l := look
	l.Silent = []termhost.SilentHolder{{Socket: sock, Key: key, Why: "x"}}
	if got := silentHolderHelp("demo", x, l.Unknown()); !strings.Contains(got, "agents last seen in it: unknown (connection refused)") {
		t.Errorf("agents unread:\n%s", got)
	}
	for _, err := range []error{nil, errors.New("no holder"), &termhost.RoleLiveError{Role: "docs", ID: "k/t1"}} {
		if got := silentHolderHelp("demo", d(named), err); got != "" {
			t.Errorf("%v: %q", err, got)
		}
	}
}

// A socket's name is any agent's to choose: what the person pastes is one
// quoted word, and nothing in it moves the cursor.
func TestSilentHolderHelpQuotesASocketName(t *testing.T) {
	for socket, want := range map[string]string{
		"/run/h/holder-abc.sock":             "lsof /run/h/holder-abc.sock shows it",
		"/run/h/holder-x;touch y'$(id).sock": `lsof '/run/h/holder-x;touch y'\''$(id).sock' shows it`,
		"/run/h/holder-\x1b[2Jx\nrm y.sock":  "lsof '/run/h/holder-[2Jx rm y.sock' shows it",
	} {
		l := termhost.Look{Silent: []termhost.SilentHolder{{Socket: socket, Why: "no\x1b[2J answer"}}}
		got := silentHolderHelp("demo", wayOutDeps{Services: func() (service.Manager, string) { return nil, "" },
			Agents: func(string) (map[string]bus.AgentSnapshot, error) { return nil, nil }}, l.Unknown())
		if !strings.Contains(got, want) || strings.Contains(got, "\x1b") {
			t.Errorf("%q: %q", socket, got)
		}
	}
}
