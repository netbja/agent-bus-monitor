package dispatchsvc

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/netbja/agent-bus-monitor/agentstate"
	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/config"
	"github.com/netbja/agent-bus-monitor/dispatch"
	"github.com/netbja/agent-bus-monitor/health"
	"github.com/netbja/agent-bus-monitor/holder"
	"github.com/netbja/agent-bus-monitor/lifecycle"
	"github.com/netbja/agent-bus-monitor/selfrepair"
	"github.com/netbja/agent-bus-monitor/service"
)

// holderProbe reads the holder sockets of a project: which build keys have
// one (and since when: the socket's modification time, its holder's start),
// and whether each answers, with its terminals.
type holderProbe struct {
	sockets func(project string) (map[string]time.Time, error)
	answer  func(project, key string) (terms []holder.TermInfo, ok bool)
	// memory is an answering holder's unit memory (agent-resource-limits
	// §3.1); ok false without a cgroup or an answer. nil: not read.
	memory func(project, key string) (*health.HolderMemory, bool)
}

// realHolderProbe lists the project's holder sockets (holder.ProjectSockets: h-<id>.sock, or an older build's holder-<key>.sock; the
// directory checked, holder.ProjectDir) and asks each over its socket.
func realHolderProbe(getenv func(string) string) holderProbe {
	return holderProbe{
		sockets: func(project string) (map[string]time.Time, error) {
			dir, err := holder.ProjectDir(getenv, project)
			if err != nil {
				return nil, err
			}
			socks, err := holder.ProjectSockets(dir) // both names (P0-2 B)
			if err != nil {
				return nil, err
			}
			out := map[string]time.Time{}
			for key, sock := range socks {
				if info, err := os.Lstat(sock); err == nil {
					out[key] = info.ModTime()
				}
			}
			return out, nil
		},
		answer: func(project, key string) ([]holder.TermInfo, bool) {
			terms, err := holder.TermList(project, key)
			return terms, err == nil
		},
		memory: func(project, key string) (*health.HolderMemory, bool) {
			info, err := holder.DescribeOf(project, key)
			if err != nil || info.Memory == nil {
				return nil, false
			}
			m := info.Memory
			return &health.HolderMemory{Current: m.Current, Max: m.Max, SwapCurrent: m.SwapCurrent, OOMKills: m.OOMKills}, true
		},
	}
}

// serviceMemory is the memory notice's settings (agent-resource-limits §5,
// step 3e): limits.warn_at read at each pass, and each answering holder
// build's unit cap and terminals, asked over its socket.
func serviceMemory(project string, getenv func(string) string) dispatch.MemoryConfig {
	return dispatch.MemoryConfig{
		WarnAt: func() float64 { return config.Machine(getenv).Float("limits.warn_at") },
		Caps: func(context.Context) (map[string]dispatch.HolderCap, error) {
			return holderCaps(getenv, project, holder.DescribeOf)
		},
	}
}

// holderCaps is each answering holder build of project's unit cap (0: none)
// and terminal count, by build key; a build that does not answer is left out.
func holderCaps(getenv func(string) string, project string, describe func(project, key string) (*holder.Info, error)) (map[string]dispatch.HolderCap, error) {
	dir, err := holder.ProjectDir(getenv, project)
	if err != nil {
		return nil, err
	}
	socks, err := holder.ProjectSockets(dir)
	if err != nil {
		return nil, err
	}
	out := map[string]dispatch.HolderCap{}
	for key := range socks {
		info, err := describe(project, key)
		if err != nil {
			continue
		}
		c := dispatch.HolderCap{Terms: info.Terms}
		if info.Memory != nil {
			c.Max = info.Memory.Max
		}
		out[key] = c
	}
	return out, nil
}

// holderEvidence is every build of project's holder, by key: its unit and
// whether the manager runs it, its socket (answering, terminals, age), its
// binary copy. A binary copy that another project's unit records is that
// project's build, never this one's leftover. A manager that cannot say
// makes the whole evidence unknown.
func holderEvidence(m service.Manager, paths service.Paths, project, currentRaw string, probe holderProbe) health.HolderEvidence {
	builds := map[string]*health.HolderBuild{}
	get := func(key string) *health.HolderBuild {
		if b, ok := builds[key]; ok {
			return b
		}
		b := &health.HolderBuild{Key: key, Raw: key}
		builds[key] = b
		return b
	}
	current := service.BuildKey(currentRaw)
	get(current).Raw, get(current).Current = currentRaw, true
	others := map[string]bool{} // keys another project's unit runs
	if hm, ok := m.(service.HolderManager); ok {
		all, err := hm.HolderUnits("")
		if err != nil {
			return health.HolderEvidence{}
		}
		for _, u := range all {
			if u.Project != project {
				others[u.Key] = true
				continue
			}
			on, err := hm.HolderActive(project, u.Key)
			if err != nil {
				return health.HolderEvidence{}
			}
			b := get(u.Key)
			b.Raw, b.Unit, b.Active = u.Raw, true, on
		}
	}
	socks, err := probe.sockets(project)
	if err != nil {
		return health.HolderEvidence{}
	}
	for key, started := range socks {
		if terms, ok := probe.answer(project, key); ok {
			b := get(key)
			b.Answers, b.Since, b.Started = true, time.Since(started), started
			for _, t := range terms { // a holder keeps those that ended: no drain moves them
				if t.Alive {
					b.Terms++
				}
			}
			if probe.memory != nil {
				if m, ok := probe.memory(project, key); ok {
					b.Memory = m
				}
			}
		}
	}
	base := filepath.Join(paths.DataHome, "agentbus", "holder")
	if ents, err := os.ReadDir(base); err == nil {
		for _, d := range ents {
			key := d.Name()
			if !d.IsDir() || !service.ValidBuildKey(key) {
				continue
			}
			if _, mine := builds[key]; !mine && others[key] {
				continue
			}
			b := get(key)
			b.Binary = true
			if raw, err := os.ReadFile(filepath.Join(base, key, "build-raw")); err == nil && !b.Unit && !b.Current {
				b.Raw = strings.TrimSpace(string(raw))
			}
		}
	} else if !os.IsNotExist(err) {
		return health.HolderEvidence{}
	}
	e := health.HolderEvidence{Known: true}
	keys := make([]string, 0, len(builds))
	for k := range builds {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		b := *builds[k]
		if !b.Current && !b.Unit && !b.Answers && !b.Binary {
			continue
		}
		e.Builds = append(e.Builds, b)
	}
	return e
}

// withHolderAgents is health.WithHolderAgents of the agents' snapshots;
// alive says whether a snapshot's proved process may still run here (false:
// proved gone).
// presence is each agent's bus.Presence word (presenceOf), nil: not judged.
func withHolderAgents(e health.HolderEvidence, snaps map[string]bus.AgentSnapshot, redisNow time.Time, alive func(bus.AgentSnapshot) bool, presence map[string]string) health.HolderEvidence {
	proofs := make([]health.HolderProof, 0, len(snaps))
	for n, s := range snaps {
		proofs = append(proofs, health.HolderProof{Name: n, Pane: s.Pane, State: s.State, PID: s.PID, IdentTS: s.IdentTS, Alive: alive(s), Presence: presence[n]})
	}
	return health.WithHolderAgents(e, proofs, redisNow)
}

// provedAlive: the snapshot's proved process may still run on this host;
// false only when it is proved gone: another boot (a reboot since the
// proof), no such process (dispatch.ErrNoProcess), or another start time
// for that pid. A lookup that fails otherwise, or a proof without a start
// time, proves nothing, so the agent is never called lost on it
// (reviewer-codex).
func provedAlive(boot string, start func(int) (uint64, error)) func(bus.AgentSnapshot) bool {
	return func(s bus.AgentSnapshot) bool {
		if s.PID <= 0 || s.BootID != "" && boot != "" && s.BootID != boot {
			return false
		}
		if s.PIDStart == 0 { // no start time recorded: no process is identified, so none is proved gone
			return true
		}
		got, err := start(s.PID)
		switch {
		case errors.Is(err, dispatch.ErrNoProcess):
			return false
		case err != nil:
			return true // unknown: not lost
		}
		return got == s.PIDStart
	}
}

// holderRelaunchPace is self-repair's pace for holder_restarted's queue
// (H3): selfrepair.ProjectPause while self-repair relaunches (on), else 0,
// so the warn claims no queue that nothing works through.
func holderRelaunchPace(getenv func(string) string) time.Duration {
	if config.SelfRepairMode(config.Machine(getenv)) != string(selfrepair.ModeOn) {
		return 0
	}
	return selfrepair.ProjectPause
}

// holderCheck is health holder's run: the evidence, the agents proved in a
// holder terminal for holder_restarted and a gone build (cleaning-up-agents
// §6.1), each with its presence as agents-lost judges it (unread: the base
// judgement alone; with the holder's terminals unread, none: an agent proved
// gone is never read as running for want of the read, foureyes on step 3),
// and self-repair's pace for its queue.
func holderCheck(b *bus.Bus, evidence func() (health.HolderEvidence, error), getenv func(string) string, liveTerms func(context.Context) map[string]bool) func(context.Context) (health.Outcome, error) {
	return func(ctx context.Context) (health.Outcome, error) {
		e, err := evidence()
		if err == nil {
			if snaps, aerr := b.Agents(ctx); aerr == nil {
				if now, terr := b.ServerTime(ctx); terr == nil {
					presence := map[string]string{}
					var live map[string]bool
					if liveTerms != nil {
						live = liveTerms(ctx)
					}
					if live != nil { // read: each agent judged; unread: presence unknown, which warns
						for _, a := range presenceOf(ctx, b, getenv, func(context.Context) map[string]bool { return live }, snaps) {
							presence[a.Name] = a.Presence
						}
					}
					e = withHolderAgents(e, snaps, now, provedAlive(lifecycle.HostBootID(), dispatch.ProcStart), presence)
					e.RelaunchPace = holderRelaunchPace(getenv)
				}
			}
		}
		return health.EvaluateHolder(e), err
	}
}

// holderMemoryCheck is holder-memory's pass (agent-resource-limits §3.1):
// the evidence of now, limits.warn_at (a percentage) read at each pass, and
// the OOM kill counts of the last pass it could read, kept here, so a rise
// warns once.
//
// most, when set, is each build's agent using the most memory (step 3e),
// named in a warn at the cap; nil or a failed read names none.
func holderMemoryCheck(now func() (health.HolderEvidence, error), warnPct func() float64, most func(context.Context) map[string]health.HolderTop) func(context.Context) (health.Outcome, error) {
	var mu sync.Mutex
	var prev map[string]uint64
	return func(ctx context.Context) (health.Outcome, error) {
		e, err := now()
		if most != nil && e.Known {
			tops := most(ctx)
			for i := range e.Builds {
				if t, ok := tops[e.Builds[i].Key]; ok {
					e.Builds[i].Most = &t
				}
			}
		}
		mu.Lock()
		defer mu.Unlock()
		out := health.EvaluateHolderMemory(e, warnPct()/100, prev)
		if e.Known {
			prev = health.HolderOOMCounts(e, prev)
		}
		return out, err
	}
}

// mostByBuild is, per holder build key, the agent whose terminal tree uses
// the most memory: from its last observation, fresh at nowMs and of the
// agent's current process; a done agent and a pane of no holder are left
// out, a tie goes to the first name.
func mostByBuild(snaps map[string]bus.AgentSnapshot, obs map[string]bus.Observation, nowMs int64) map[string]health.HolderTop {
	names := make([]string, 0, len(snaps))
	for n := range snaps {
		names = append(names, n)
	}
	slices.Sort(names)
	out := map[string]health.HolderTop{}
	for _, name := range names {
		s := snaps[name]
		key, _, ok := health.HolderPane(s.Pane)
		o, seen := obs[name]
		if !ok || s.State == "done" || !seen || !o.Fresh(nowMs) || o.PID != s.PID || o.MemBytes <= 0 {
			continue
		}
		if t, has := out[key]; !has || uint64(o.MemBytes) > t.Bytes {
			out[key] = health.HolderTop{Agent: name, Bytes: uint64(o.MemBytes)}
		}
	}
	return out
}

// observedMost is mostByBuild of the bus's agents and observations now;
// nil when one cannot be read.
func observedMost(b *bus.Bus) func(context.Context) map[string]health.HolderTop {
	return func(ctx context.Context) map[string]health.HolderTop {
		snaps, err := b.Agents(ctx)
		if err != nil {
			return nil
		}
		obs, err := b.Observed(ctx)
		if err != nil {
			return nil
		}
		now, err := b.ServerTime(ctx)
		if err != nil {
			return nil
		}
		return mostByBuild(snaps, obs, now.UnixMilli())
	}
}

// heldByBuild is the agents each holder build holds, by build key, from
// their snapshots' panes ("<key>/<terminal>"), sorted; a done agent and a
// pane of no holder are left out (agent-resource-limits §3.2).
func heldByBuild(snaps map[string]bus.AgentSnapshot) map[string][]string {
	out := map[string][]string{}
	for name, s := range snaps {
		key, _, ok := health.HolderPane(s.Pane)
		if !ok || s.State == "done" {
			continue
		}
		out[key] = append(out[key], name)
	}
	for _, names := range out {
		slices.Sort(names)
	}
	return out
}

// holderDrainingCheck is holder-draining's pass: the evidence, the agents
// each build holds (nil when the snapshots cannot be read: the fail then
// says "agents unknown") and limits.holder_drain_stale_after, read each pass.
// approval is the drain the person approved for this build, by the updater's
// ask's id (quiet-update-drain §5.3): one found keeps the check amber past
// the limit, each agent left named with look's reason; none, or a failed
// read, fails as before. nil approval or look: none.
func holderDrainingCheck(project string, agents func(context.Context) (map[string]bus.AgentSnapshot, error), evidence func() (health.HolderEvidence, error), staleAfter func() time.Duration,
	approval func(context.Context) (string, error), look func(context.Context, bus.AgentSnapshot) string) func(context.Context) (health.Outcome, error) {
	return func(ctx context.Context) (health.Outcome, error) {
		e, err := evidence()
		var held map[string][]string
		snaps, aerr := agents(ctx)
		if aerr == nil {
			held = heldByBuild(snaps)
		}
		var approved *health.DrainApproved
		if approval != nil {
			if ask, perr := approval(ctx); perr == nil && ask != "" {
				approved = &health.DrainApproved{Ask: ask}
				if look != nil && aerr == nil {
					approved.Why = func(agent string) string {
						if s, ok := snaps[agent]; ok {
							return look(ctx, s)
						}
						return ""
					}
				}
			}
		}
		return health.EvaluateHolderDrainingApproved(e, staleAfter(), held, project, approved), err
	}
}

// drainWhy is why an agent is still on an older holder while an approved
// drain retries (quiet-update-drain §5.3, §6), from the dispatcher's look at
// its terminal, the one the drain uses: an unknown background state is said
// so, never busy.
func drainWhy(inspect func(context.Context, string) dispatch.Inspection) func(context.Context, bus.AgentSnapshot) string {
	return func(ctx context.Context, s bus.AgentSnapshot) string {
		if s.State == "working" {
			return "working"
		}
		in := inspect(ctx, s.Pane)
		switch {
		case in.Err != nil || in.Gone:
			return "its terminal could not be read"
		case in.State == "working" || in.State == "blocked":
			return in.State
		case in.Focused:
			return "a person active"
		case in.Background == nil || in.Background.State == agentstate.BackgroundUnknown:
			return "background state unknown"
		case in.BackgroundSkip() != "":
			return "background running"
		}
		return "idle: moved at the next try"
	}
}
