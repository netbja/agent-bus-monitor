package agentcaller

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"

	"github.com/netbja/agent-bus-monitor/broker"
	"github.com/netbja/agent-bus-monitor/broker/server"
	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/cgroot"
	"github.com/netbja/agent-bus-monitor/dispatch"
	"github.com/netbja/agent-bus-monitor/holder"
	"github.com/netbja/agent-bus-monitor/rolecfg"
	"github.com/netbja/agent-bus-monitor/service"
)

// process is what a running process says of itself.
type process struct {
	exe    string
	args   []string
	env    []string
	cgroup string // "" where there is none
	// hidden: the system gives neither exe nor env, though the process is this
	// account's. desktop: because this account's desktop session started it, which the
	// kernel vouches for (fromDesktop).
	hidden, desktop bool
}

// errNotOurs: the process is another account's, for sure.
var errNotOurs = errors.New("the process is another account's")

// Person is the native broker's rule for the records that the person alone writes
// (bus.PersonOnly). The writer is the process that the kernel names, and neither
// its environment nor its words make it the person's: what it runs under does. nil
// on a system that does not tell it.
//
// Refused: a process under a holder, or under a registered agent of any native
// project; one under an agent's client, whoever started it (claude, codex…); one with an agent's variables, or under one that has them; one that a
// service runs, such as a mission's tests, except the updater, which keeps the
// person's yes; one left alone by the agent that started it, by its cgroup; and a
// program that is not ours, which may speak for anybody, as sshd does for a tunnel.
//
// What is not known refuses: an ancestry with a hole, a process that asks and hides what
// it is (ours do not: internal/openproc), or one above it that does. Above it, one that
// the person's desktop session started, or that serves ssh, is judged on its command
// line: what it hides, its variables, the one that asks has inherited and shows.
//
// A program of the same account that sets out to deceive is not stopped: it could
// write the file itself.
func Person(getenv func(string) string) *server.Person {
	if runtime.GOOS != "linux" && runtime.GOOS != "darwin" {
		return nil
	}
	return &server.Person{Only: bus.PersonOnly, Check: func(ctx context.Context, pid int, start uint64, each func(func(string, broker.Broker) error) error) error {
		c := check{chain: dispatch.Chain, look: look, above: func(pids []int) (int, error) { return holder.Above(getenv, pids) }}
		return c.person(ctx, dispatch.ProcID{PID: pid, Start: start}, each)
	}}
}

type check struct {
	chain func(pid int) ([]dispatch.ProcID, error)
	look  func(pid int) (process, error)
	above func(pids []int) (int, error)
}

// person is nil when who is the person's own process.
func (c check) person(ctx context.Context, who dispatch.ProcID, each func(func(string, broker.Broker) error) error) error {
	var chain []dispatch.ProcID
	for try := 1; ; try++ {
		var err error
		if chain, err = c.own(who); err == nil {
			break
		}
		if try == 5 || !errors.Is(err, dispatch.ErrNoProcess) || ctx.Err() != nil {
			return err
		}
		time.Sleep(time.Millisecond) // one above it just ended: another is its parent now
	}
	var pids []int
	for _, p := range chain {
		pids = append(pids, p.PID)
	}
	switch pid, err := c.above(pids); {
	case err != nil:
		return fmt.Errorf("whether an agent asks cannot be checked: %w", err)
	case pid != 0:
		return fmt.Errorf("the process that asks (pid %d) runs in an agent's terminal, under the holder (pid %d)", who.PID, pid)
	}
	err := each(func(project string, b broker.Broker) error {
		agents, err := bus.AgentsOf(ctx, b)
		if err != nil {
			return err
		}
		for name, a := range agents {
			if a.PID != 0 && slices.Contains(chain, dispatch.ProcID{PID: a.PID, Start: a.PIDStart}) {
				return anAgent(project + "/" + name)
			}
		}
		return nil
	})
	var agent anAgent
	switch {
	case errors.As(err, &agent):
		return fmt.Errorf("the process that asks (pid %d) runs under the agent %s", who.PID, string(agent))
	case err != nil:
		return fmt.Errorf("whether an agent asks cannot be checked: %w", err)
	}
	return nil
}

// own is who and its ancestors, when nothing that they say of themselves is an
// agent's.
func (c check) own(who dispatch.ProcID) ([]dispatch.ProcID, error) {
	chain, err := c.chain(who.PID)
	if err != nil {
		return nil, fmt.Errorf("what runs the process that asks (pid %d) cannot be told: %w", who.PID, err)
	}
	if chain[0] != who {
		return nil, fmt.Errorf("the process that asks (pid %d) is gone", who.PID)
	}
	for i, p := range chain {
		is, err := c.look(p.PID)
		if i > 0 && errors.Is(err, errNotOurs) { // such as init: no agent
			continue
		}
		if err != nil {
			return nil, fmt.Errorf("the process that asks (pid %d) cannot be trusted: looking at pid %d: %w", who.PID, p.PID, err)
		}
		if why := is.notPerson(i == 0); why != "" {
			return nil, fmt.Errorf("the process that asks (pid %d) %s", who.PID, why)
		}
	}
	return chain, nil
}

type anAgent string

func (a anAgent) Error() string { return string(a) }

// notPerson is why a process is not the person's, nor what it runs, "" when nothing
// says so. asks: it is the one that asks, not one above it.
func (p process) notPerson(asks bool) string {
	for _, kv := range p.env {
		if k, v, _ := strings.Cut(kv, "="); v != "" && (k == "AGENT_BUS_AGENT" || k == "AGENTBUS_TERM_ID" || k == "CLAUDECODE") {
			if !asks {
				return fmt.Sprintf("runs under an agent's process (%s=%q)", k, v)
			}
			return fmt.Sprintf("is an agent's (%s=%q)", k, v)
		}
	}
	if name := p.client(); name != "" {
		return "runs under " + name + ", an agent's client"
	}
	if kind := p.service(); kind != "" && kind != service.Updater {
		return "runs under the service " + kind
	}
	if !asks {
		if p.hidden && !p.hides() && (!p.desktop || p.started() == "") {
			return fmt.Sprintf("runs under %q, which hides what it is", p.started())
		}
		return ""
	}
	if p.hidden {
		return fmt.Sprintf("is %q, which hides what it is: if it is busmon, close it and open it again", p.started())
	}
	if !Ours(p.exe) {
		return fmt.Sprintf("is %s, neither busmon nor agentbus", p.exe)
	}
	for el := range strings.SplitSeq(strings.Trim(p.cgroup, "/"), "/") {
		unit := strings.HasPrefix(el, "agentbus-") && (strings.HasSuffix(el, ".scope") || strings.HasSuffix(el, ".service"))
		if el == cgroot.ScopeSlice || unit && el != service.UpdaterUnitName {
			return "was started by an agent or a service (" + el + ")"
		}
	}
	return ""
}

// Ours is whether exe, a program's path, is one of agentbus's: busmon, agentbus, or
// the script that moves a project.
func Ours(exe string) bool {
	name := strings.TrimSuffix(filepath.Base(exe), " (deleted)")
	return slices.ContainsFunc([]string{"busmon", "agentbus", "redis-to-sqlite"}, func(ours string) bool { return strings.HasPrefix(name, ours) })
}

// started is what the process was started as, "" when it does not say.
func (p process) started() string {
	if len(p.args) == 0 {
		return ""
	}
	return p.args[0]
}

// hides is whether the process is one that the system hides by itself, with no
// capability to show for it, since it changed its account or its group: what serves an
// ssh session ("sshd-session: charlie@pts/0"), or screen.
func (p process) hides() bool {
	name, _, _ := strings.Cut(p.started(), ":")
	return slices.Contains([]string{"sshd", "sshd-session", "screen", "SCREEN"}, filepath.Base(name))
}

// client is the agent's client that the process is, "" for none: by its executable,
// or the name or the script it was started as. An agent that agentbus did not start
// has no other mark.
func (p process) client() string {
	names := []string{p.exe, p.started()}
	if len(p.args) > 1 && strings.Contains(p.args[1], "/") { // what node runs
		names = append(names, p.args[1])
	}
	for _, n := range names {
		n = strings.TrimSuffix(filepath.Base(n), " (deleted)")
		if slices.Contains(rolecfg.ClientPrograms(), strings.TrimSuffix(n, ".js")) {
			return strings.TrimSuffix(n, ".js")
		}
	}
	return ""
}

// service is the kind of the service that the process is, "" for none:
// "agentbus [--project <p>] service run|supervise <kind>".
func (p process) service() string {
	if len(p.args) == 0 || !strings.HasPrefix(filepath.Base(p.args[0]), "agentbus") {
		return ""
	}
	i := slices.Index(p.args, "service")
	if i < 1 || i+2 >= len(p.args) || p.args[i+1] != "run" && p.args[i+1] != "supervise" {
		return ""
	}
	return p.args[i+2]
}
