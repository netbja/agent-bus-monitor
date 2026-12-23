package holderdrain

import (
	"context"
	"slices"
	"time"

	"github.com/netbja/agent-bus-monitor/agentstate"
	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/dispatch"
	"github.com/netbja/agent-bus-monitor/rolecfg"
	"github.com/netbja/agent-bus-monitor/termhost"
)

// Defaults of a production drain.
const (
	DefaultWakeWait  = 10 * time.Second
	DefaultProofWait = 3 * time.Minute
	DefaultProofPoll = time.Second
)

// NewDeps is the drain of project on host (its holders, the build current
// being the current one), with the bus b, sockets (every holder socket file
// of the project) and gc (the service gc of the old builds).
func NewDeps(project string, host termhost.Host, b *bus.Bus, current string, sockets func() ([]string, error), gc func() error) Deps {
	profiles := map[string]string{} // each agent's client, from its terminal (the look judges with it)
	rt := &dispatch.HostRuntime{Host: host, Project: project, Client: func(agent string) string { return profiles[agent] },
		Declared: dispatch.DeclaredFrom(b), // the agent's declared text holds the drain too (background-work-visible §4b)
		Hooks:    dispatch.HooksFrom(b)}    // the agents' hook records, as the dispatcher reads them (holder-drain-auto §3.1 A)
	return Deps{
		Project: project,
		Build:   current,
		Host:    host,
		Bus:     b,
		Old:     func(t termhost.Term) bool { return t.Build != current },
		Sockets: sockets,
		Resumes: resumes,
		Inspect: func(ctx context.Context, t termhost.Term) dispatch.Inspection {
			profiles[t.Name] = t.Profile
			return rt.Inspect(ctx, string(t.ID))
		},
		GC:        gc,
		Sleep:     time.Sleep,
		Now:       time.Now,
		Window:    dispatch.DefaultCPUWindow + time.Second,
		WakeWait:  DefaultWakeWait,
		ProofWait: DefaultProofWait,
		ProofPoll: DefaultProofPoll,
	}
}

// resumes: t's client, as its holder names it, is one whose conversation a
// launch may resume (rolecfg.ResumeVerified).
func resumes(t termhost.Term) bool {
	return t.Profile != "" && slices.ContainsFunc(rolecfg.Clients, func(c rolecfg.ClientInfo) bool {
		return rolecfg.ResumeVerified(c.Client) && agentstate.BusClientProfile(c.Client) == t.Profile
	})
}
