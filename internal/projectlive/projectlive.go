// Package projectlive tells whether something of a project still runs on this
// machine: what must be stopped before a restore, or before the project moves to
// another broker.
package projectlive

import (
	"context"
	"fmt"
	"time"

	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/holder"
	"github.com/netbja/agent-bus-monitor/relaunch"
	"github.com/netbja/agent-bus-monitor/service"
	"github.com/netbja/agent-bus-monitor/termhost"
)

// Checks are what it looks at beside the project's own records.
type Checks struct {
	Services  service.Manager                               // nil: this machine runs none
	Terms     func(project string) ([]termhost.Term, error) // the project's terminals on its holder
	ProcStart func(pid int) (uint64, error)
}

// Terms asks the project's holder.
func Terms(getenv func(string) string) func(project string) ([]termhost.Term, error) {
	return func(project string) ([]termhost.Term, error) {
		h, err := holder.NewHost(project, holder.BuildID(), getenv)
		if err != nil {
			return nil, err
		}
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		return h.List(ctx, project)
	}
}

// Why says why p is live, "" when it is not, whatever its records (none is no proof
// of a dead project): its dispatch or conductor lease held, a
// service active, a terminal of its holder alive, or a registered agent's verified
// process alive. A read that fails is an error: the caller refuses.
func (c Checks) Why(ctx context.Context, b *bus.Bus, p string) (string, error) {
	if k, err := b.LeaseHeld(ctx); err != nil || k != "" {
		return k + " (a lease) is held", err
	}
	if c.Services != nil {
		for _, kind := range service.Kinds {
			st, err := c.Services.State(p, kind)
			if err != nil {
				return "", fmt.Errorf("its %s service: %w", kind, err)
			}
			if st.Active {
				return "its " + kind + " service is active (agentbus down " + p + ")", nil
			}
		}
	}
	terms, err := c.Terms(p)
	if err != nil {
		return "", fmt.Errorf("its holder's terminals: %w (the check cannot be skipped)", err)
	}
	for _, t := range terms {
		if t.Alive {
			return fmt.Sprintf("its holder runs %s's terminal (agentbus down %s)", t.Name, p), nil
		}
	}
	snaps, err := b.Agents(ctx)
	if err != nil {
		return "", err
	}
	for name, s := range snaps {
		if s.PID == 0 {
			continue
		}
		start, err := c.ProcStart(s.PID)
		switch {
		case err == nil && start == s.PIDStart:
			return fmt.Sprintf("agent %s's verified pid %d is alive", name, s.PID), nil
		case err != nil && !relaunch.PidListedNoMore(err):
			return "", fmt.Errorf("agent %s's pid %d: %w", name, s.PID, err)
		}
	}
	return "", nil
}
