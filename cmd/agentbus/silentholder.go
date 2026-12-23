package main

import (
	"errors"
	"fmt"
	"maps"
	"os"
	"regexp"
	"runtime"
	"slices"
	"strings"

	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/dispatch"
	"github.com/netbja/agent-bus-monitor/holder"
	"github.com/netbja/agent-bus-monitor/holderdrain"
	"github.com/netbja/agent-bus-monitor/service"
	"github.com/netbja/agent-bus-monitor/termhost"
)

// wayOutDeps are what silentHolderHelp reads: nothing it calls changes
// anything (fakes in tests).
type wayOutDeps struct {
	Services   func() (service.Manager, string)
	Agents     func(project string) (map[string]bus.AgentSnapshot, error)
	ProcStart  func(pid int) (uint64, error) // nil: processes are not checked
	SocketIsOf func(path, key string) bool
}

func realWayOutDeps() wayOutDeps {
	return wayOutDeps{
		Services: func() (service.Manager, string) {
			return service.Detect(runtime.GOOS, service.CommandRunner(service.ManagerBin(runtime.GOOS, os.Getenv)), os.Getenv)
		},
		Agents: readAgents, ProcStart: procStartFn(), SocketIsOf: holder.SocketIsOf,
	}
}

// wayOutOf is silentHolderHelp for project on this machine.
func wayOutOf(project string) func(error) string {
	return func(err error) string { return silentHolderHelp(project, realWayOutDeps(), err) }
}

// silentHolderHelp says how a person ends each holder that gave no answer, ""
// when err names none (dev-review D.6): such a holder blocks every start of
// the project, the recovery pop too. It names the socket, the unit and the
// process its service manager gives, the agents last seen there, and the
// command, which ends them all: the person runs it, agentbus never does.
func silentHolderHelp(project string, d wayOutDeps, err error) string {
	var un *termhost.HoldersUnknownError
	if !errors.As(err, &un) {
		return ""
	}
	var b strings.Builder
	for _, s := range un.Look.Silent {
		fmt.Fprintf(&b, "a holder of %s gives no answer: %s\n  why: %s\n", project, holderdrain.Plain(s.Socket), holderdrain.Plain(s.Why))
		key, p, perr := silentUnit(project, d, s)
		byHand := "  its process: lsof " + socketWord(s.Socket) + " shows it\n"
		switch {
		case p.Unit == "":
			b.WriteString("  no unit of this machine's service manager is its\n" + byHand)
		case perr != nil:
			fmt.Fprintf(&b, "  unit: %s (its process is not known: %v)\n", p.Unit, perr)
		case p.PID == 0:
			fmt.Fprintf(&b, "  unit: %s, which runs no process now\n%s", p.Unit, byHand)
			p.Stop = ""
		default:
			fmt.Fprintf(&b, "  unit: %s, pid %d\n", p.Unit, p.PID)
		}
		fmt.Fprintf(&b, "  agents last seen in it: %s\n", lastSeen(project, d, un.Look, key))
		b.WriteString("  ending it ends every agent still in it; agentbus never runs it, you decide")
		if p.Stop != "" {
			b.WriteString(":\n    " + p.Stop)
		}
		b.WriteString("\n")
	}
	return b.String()
}

// plainPath is a path that a shell reads as it is.
var plainPath = regexp.MustCompile(`^[A-Za-z0-9/._+-]+$`)

// socketWord is a socket's path as one word of a command the person pastes:
// any agent can choose the name of a file in the run directory.
func socketWord(path string) string {
	if plainPath.MatchString(path) {
		return path
	}
	return shellQuote(holderdrain.Plain(path))
}

// silentUnit is the build key, "" when nothing gives it, and the unit of the
// silent holder s: by its key, else by the installed unit whose socket s is.
func silentUnit(project string, d wayOutDeps, s termhost.SilentHolder) (string, service.HolderProc, error) {
	m, _ := d.Services()
	hm, ok := m.(interface {
		HolderUnits(project string) ([]service.HolderUnit, error)
		service.HolderDescriber
	})
	if !ok {
		return s.Key, service.HolderProc{}, nil
	}
	units, _ := hm.HolderUnits(project)
	for _, u := range units {
		if u.Key == s.Key || s.Key == "" && d.SocketIsOf(s.Socket, u.Key) {
			p, err := hm.HolderProc(project, u.Key)
			return u.Key, p, err
		}
	}
	return s.Key, service.HolderProc{}, nil
}

// lastSeen is the agents recorded in the silent holder of build key. A proved
// record names its holder ("<key>/t1"); one that does not, or a holder no key
// names, leaves "in no holder that answers". An agent whose process is
// proved gone is left out.
func lastSeen(project string, d wayOutDeps, l termhost.Look, key string) string {
	agents, err := d.Agents(project)
	if err != nil {
		return fmt.Sprintf("unknown (%v)", err)
	}
	var out []string
	for _, role := range slices.Sorted(maps.Keys(agents)) {
		a := agents[role]
		if a.Pane == "" || !bus.ValidName(role) {
			continue
		}
		if in, _, ok := strings.Cut(a.Pane, "/"); ok && key != "" {
			if in != key {
				continue
			}
		} else if _, live := l.Live(role); live {
			continue
		}
		if a.PID > 0 && d.ProcStart != nil {
			if st, err := d.ProcStart(a.PID); errors.Is(err, dispatch.ErrNoProcess) || err == nil && st != a.PIDStart {
				continue
			}
		}
		out = append(out, role)
	}
	if len(out) == 0 {
		return "none recorded"
	}
	return strings.Join(out, ", ")
}
