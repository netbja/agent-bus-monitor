package dispatch

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"github.com/netbja/agent-bus-monitor/config"
	"os"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/netbja/agent-bus-monitor/agentstate"
	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/termhost"
)

// HostRuntime is the dispatcher's Runtime on a terminal host (herdr exit
// step 9, spec docs/superpowers/specs/2026-11-10-herdr-exit-design.md 4.2,
// 4.3, 4.3b): termhost.Host gives the facts, agentstate judges them. A pane
// is a termhost.TermID. Nothing in the running system uses it yet: the
// services' dispatcher runs on it since the cutover (step 10).
//
// What changes from herdr's: the client comes from the agent's launch
// profile (Client), never from the screen; a screen is settled when the
// program has written nothing for Settle (not two equal reads); Focused is
// "a person is active" (see below); the
// identity is the host's own child and its tree; and each look also carries
// the blocked observation (4.3a) and the background judgement (4.3b).
//
// A person active is a draft, a key within PersonQuiet, or a non-observer
// viewer attached and not proven unfocused (Activity.FocusedViewers, 4.5):
// the wake then waits under the focus rule, never attempted.
type HostRuntime struct {
	Host    termhost.Host
	Project string
	// Client is an agent's client by its launch profile (roles.toml), "" when
	// unknown; a client without an agentstate profile is unsupported.
	Client func(agent string) string
	// Hooks is what an agent's hooks last said of its background work, for
	// its process (pid and start: a report of another process is not its); false (or nil
	// Hooks): not read, which no client whose hooks are authoritative ever
	// judges as "none".
	Hooks func(agent string, p bus.ProcID) (agentstate.HookFacts, bool)
	// Declared is the agent's own declared record (agentbus background), when
	// one is set and unexpired: the judgement's declared source
	// (background-work-visible §4b). nil: not read.
	Declared func(agent string) (string, bool)
	// ExtraHelpers: the MCP servers the launcher configured for an agent.
	ExtraHelpers func(agent string) []string
	// Ignore: process names never counted as background work: the clients'
	// own helpers, busy or not, and a shell that only wraps them. nil reads
	// dispatch.background_ignore at each look (BackgroundIgnore, the
	// process's environment), so every runtime has it and a change applies
	// at once; an empty list ignores none.
	Ignore []string

	PersonQuiet time.Duration // dispatch.person_quiet; 0: DefaultPersonQuiet
	Settle      time.Duration // output quiet for a settled screen; 0: DefaultSettle
	Window      time.Duration // the CPU window of the helpers' activity; 0: DefaultCPUWindow
	Now         func() time.Time

	mu        sync.Mutex
	samples   map[termhost.TermID][]cpuSample
	firstSeen map[termhost.TermID]map[procKey]time.Time // when each process was first seen (its age; background-work-visible step 2)
}

// The host path's defaults (spec 4.3 input 4, 4.3b, 4.5).
const (
	DefaultSettle      = 800 * time.Millisecond
	DefaultPersonQuiet = 3 * time.Second // dispatch.person_quiet's default
	DefaultCPUWindow   = 10 * time.Second
)

var _ Runtime = (*HostRuntime)(nil)

// procKey is one process, its pid reused never confused with another.
type procKey struct {
	pid   int
	start uint64
}

// cpuSample is a terminal's processes' CPU time at one look.
type cpuSample struct {
	at  time.Time
	cpu map[procKey]time.Duration
}

func (r *HostRuntime) now() time.Time {
	if r.Now != nil {
		return r.Now()
	}
	return time.Now()
}

func orDefault(d, def time.Duration) time.Duration {
	if d > 0 {
		return d
	}
	return def
}

// find is the terminal named by pane among the project's.
func (r *HostRuntime) find(ctx context.Context, pane string) (termhost.Term, error) {
	terms, err := r.Host.List(ctx, r.Project)
	if err != nil {
		return termhost.Term{}, err
	}
	for _, t := range terms {
		if string(t.ID) == pane {
			return t, nil
		}
	}
	return termhost.Term{}, termhost.ErrUnknownTerm
}

// hostFailed records a failed look: an unknown terminal is gone.
func hostFailed(in Inspection, err error) Inspection {
	if errors.Is(err, termhost.ErrUnknownTerm) {
		in.Gone = true
	} else {
		in.Err = err
	}
	in.Ready = false
	return in
}

// Inspect reports the terminal's facts and agentstate's judgement of them.
func (r *HostRuntime) Inspect(ctx context.Context, pane string) Inspection {
	in := Inspection{State: "unknown"}
	t, err := r.find(ctx, pane)
	if err == nil && !t.Alive {
		err = termhost.ErrUnknownTerm // its program ended: nothing to wake there
	}
	if err != nil {
		if errors.Is(err, termhost.ErrUnknownTerm) {
			r.forget(termhost.TermID(pane))
		}
		return hostFailed(in, err)
	}
	id := t.ID
	if r.Client != nil {
		in.Client = r.Client(t.Name)
	}
	procs, err := r.Host.Processes(ctx, id)
	if err != nil {
		return hostFailed(in, err)
	}
	now := r.now()
	r.identity(&in, t, procs)

	before, err := r.Host.Activity(ctx, id)
	if err != nil {
		return hostFailed(in, err)
	}
	in.Focused = before.PersonActive(now, orDefault(r.PersonQuiet, DefaultPersonQuiet))
	prof, supported := agentstate.Profiles()[in.Client]
	var base *cpuSample
	in.Background, base = r.background(t, in.Client, prof.Background, procs, now)
	in.Usage = usageOf(procs, base, now)
	sc, err := r.Host.Screen(ctx, id, 40)
	if err != nil {
		return hostFailed(in, err)
	}
	after, err := r.Host.Activity(ctx, id)
	if err != nil {
		return hostFailed(in, err)
	}
	// Settled: nothing written for Settle, and nothing while the screen was read.
	settled := after.OutputAt.Equal(before.OutputAt) &&
		(after.OutputAt.IsZero() || now.Sub(after.OutputAt) >= orDefault(r.Settle, DefaultSettle))
	in.Blocked = &agentstate.Observation{PID: t.PID, At: now, Settled: settled}
	in.Settled = settled
	in.BusRefused = settled && agentstate.BusRefusedOn(strings.Join(sc.Lines, "\n"))
	if !supported {
		return in // unsupported: never ready
	}
	sig := prof.Signature
	lines := sc.Lines
	if sig.ANSI {
		lines = sc.Styled
	}
	text := strings.Join(lines, "\n")
	ready, busy := sig.Match(text)
	in.Busy = busy
	in.Ready = settled && ready
	if settled {
		in.Blocked.Screen, in.Blocked.What = sig.BlockedOn(text)
		sum := sha256.Sum256([]byte(text))
		in.ScreenHash = hex.EncodeToString(sum[:12])
	}
	switch {
	case in.Blocked.Screen, !ready && sig.InDialog(text):
		in.State, in.Ready = "blocked", false
	case busy:
		in.State = "working"
	case ready:
		in.State = "idle"
	}
	return in
}

// forget drops a gone terminal's CPU samples (foureyes: a long-lived
// dispatcher outlives many terminals).
func (r *HostRuntime) forget(id termhost.TermID) {
	r.mu.Lock()
	defer r.mu.Unlock()
	delete(r.samples, id)
}

// identity: the host's child and every process of its tree, with their start
// times (the verified pid+start rule) and their agent environment.
func (r *HostRuntime) identity(in *Inspection, t termhost.Term, procs []termhost.Proc) {
	in.Starts, in.Env = map[int]uint64{}, map[int]string{}
	add := func(pid int, start uint64) {
		if _, seen := in.Starts[pid]; seen || pid <= 0 {
			return
		}
		in.PIDs = append(in.PIDs, pid)
		in.Starts[pid] = start
		if who := procAgent(pid); who != "" {
			in.Env[pid] = who
		}
	}
	add(t.PID, t.PIDStart)
	for _, p := range procs {
		add(p.PID, p.Start)
	}
}

// background judges the terminal's background work (4.3b): its descendants
// beside the host's child, their CPU growth over the window from an earlier
// look (none that old yet: the process facts are not read), the hooks'
// facts, and the profile's running-tasks screen.
func (r *HostRuntime) background(t termhost.Term, client string, bg agentstate.Background, procs []termhost.Proc, now time.Time) (*agentstate.Judgement, *cpuSample) {
	window := orDefault(r.Window, DefaultCPUWindow)
	cur := cpuSample{at: now, cpu: map[procKey]time.Duration{}}
	for _, p := range procs {
		cur.cpu[procKey{p.PID, p.Start}] = p.CPU
	}
	r.mu.Lock()
	if r.samples == nil {
		r.samples = map[termhost.TermID][]cpuSample{}
	}
	hist := r.samples[t.ID]
	var base *cpuSample
	for i := range hist { // the newest look at least a window old
		if now.Sub(hist[i].at) >= window {
			base = &hist[i]
		}
	}
	var kept []cpuSample
	for _, s := range hist {
		if now.Sub(s.at) < 3*window && (base == nil || !s.at.Before(base.at)) {
			kept = append(kept, s)
		}
	}
	r.samples[t.ID] = append(kept, cur)
	// A process's age counts from the dispatcher's first sight of it
	// (background-work-visible step 2): its start ticks are the platform's.
	if r.firstSeen == nil {
		r.firstSeen = map[termhost.TermID]map[procKey]time.Time{}
	}
	seen := map[procKey]time.Time{}
	for _, p := range procs {
		k := procKey{p.PID, p.Start}
		seen[k] = now
		if at, ok := r.firstSeen[t.ID][k]; ok {
			seen[k] = at
		}
	}
	r.firstSeen[t.ID] = seen // the gone ones dropped
	r.mu.Unlock()

	ignore := r.Ignore
	if ignore == nil {
		ignore = BackgroundIgnore(os.Getenv)
	}
	var f agentstate.Facts
	if base != nil {
		pf := &agentstate.ProcessFacts{Window: now.Sub(base.at)}
		branch, helperOf := branches(t.PID, procs)
		wrap := wrappers(procs, ignore)
		for _, p := range procs {
			if p.PID == t.PID || wrap[p.PID] {
				continue // the agent itself, never its own background; a shell wrapping ignored helpers
			}
			k := procKey{p.PID, p.Start}
			grown := p.CPU - base.cpu[k] // a process new since the base: all its CPU
			pf.Procs = append(pf.Procs, agentstate.Proc{Name: p.Command, Listen: p.Listen, Seen: seen[k], CPUGrowth: grown, Branch: branch[p.PID],
				BranchArgsHelper: client != "" && slices.Contains(helperOf[p.PID], client)})
		}
		f.Process = pf
	}
	if r.Hooks != nil {
		if h, ok := r.Hooks(t.Name, bus.ProcID{PID: t.PID, Start: t.PIDStart}); ok {
			f.Hooks = &h
		}
	}
	if r.Declared != nil {
		if text, ok := r.Declared(t.Name); ok {
			f.Declared = &text
		}
	}
	if r.ExtraHelpers != nil {
		f.ExtraHelpers = r.ExtraHelpers(t.Name)
	}
	f.Ignore = ignore
	j := bg.Judge(f, now)
	return &j, base
}

// usageOf measures the tree (agent-resource-limits §5): each process once
// (by pid and start), its RSS summed and the largest kept with its pid; the
// CPU grown
// since base (a process new since it: all its CPU) over the window, when
// there is a base. Nil when neither is known.
func usageOf(procs []termhost.Proc, base *cpuSample, now time.Time) *Usage {
	var u Usage
	var grown time.Duration
	seen := map[procKey]bool{}
	for _, p := range procs {
		k := procKey{p.PID, p.Start}
		if seen[k] {
			continue
		}
		seen[k] = true
		u.Mem += p.RSS
		if p.RSS > u.TopMem {
			u.TopMem, u.TopPID = p.RSS, p.PID
		}
		if base != nil {
			grown += max(0, p.CPU-base.cpu[k])
		}
	}
	if base != nil {
		if w := now.Sub(base.at); w > 0 {
			u.CPU, u.CPUKnown = 100*float64(grown)/float64(w), true
		}
	}
	if u.Mem == 0 && !u.CPUKnown {
		return nil
	}
	return &u
}

// branches names, for each of root's descendants, the direct child of root
// whose subtree holds it (agentstate.Proc.Branch), and the clients whose
// helper the host found that child to be (its HelperOf); a process whose
// parents do not lead to root within the list is left out ("" when read).
func branches(root int, procs []termhost.Proc) (map[int]string, map[int][]string) {
	byPID := make(map[int]termhost.Proc, len(procs))
	for _, p := range procs {
		byPID[p.PID] = p
	}
	out, helperOf := map[int]string{}, map[int][]string{}
	for _, p := range procs {
		cur := p
		for range len(procs) { // bounded: a pid cycle cannot loop
			if cur.PPID == root {
				out[p.PID], helperOf[p.PID] = cur.Command, cur.HelperOf
				break
			}
			next, ok := byPID[cur.PPID]
			if !ok {
				break
			}
			cur = next
		}
	}
	return out, helperOf
}

// Prompt submits a wake line; observed means the host saw it land and sent
// CR. A refusal (a person active, not ready, a line left behind) types
// nothing; ErrNotLanded left the line unsent in the input.
func (r *HostRuntime) Prompt(ctx context.Context, pane string, line termhost.Line) (bool, error) {
	if line.Kind() != termhost.KindWake {
		return false, errors.New("prompt: not a wake line")
	}
	if err := r.Host.Submit(ctx, termhost.TermID(pane), line); err != nil {
		return false, err
	}
	return true, nil
}

// Clear submits /clear (termhost.ClearLine), the one other line.
func (r *HostRuntime) Clear(ctx context.Context, pane string) error {
	return r.Host.Submit(ctx, termhost.TermID(pane), termhost.ClearLine())
}

// Compact submits /compact (termhost.CompactLine).
func (r *HostRuntime) Compact(ctx context.Context, pane string) error {
	return r.Host.Submit(ctx, termhost.TermID(pane), termhost.CompactLine())
}

// Ping reports whether the host answers.
func (r *HostRuntime) Ping(ctx context.Context) error { return r.Host.Ping(ctx) }

// wrappers are the shells in procs that only wrap ignored processes: at
// least one child, every child ignored by name or itself such a wrapper (a
// helper launched through "bash -c"). A shell with no child, or with any
// other child, is a command and still counts.
func wrappers(procs []termhost.Proc, ignore []string) map[int]bool {
	if len(ignore) == 0 {
		return nil
	}
	kids := map[int][]termhost.Proc{}
	for _, p := range procs {
		kids[p.PPID] = append(kids[p.PPID], p)
	}
	memo := map[int]bool{}
	var wrapper func(p termhost.Proc, depth int) bool
	wrapper = func(p termhost.Proc, depth int) bool {
		if v, ok := memo[p.PID]; ok {
			return v
		}
		memo[p.PID] = false // a cycle in a bad list is no wrapper
		ok := depth < 16 && agentstate.IsShell(p.Command) && len(kids[p.PID]) > 0
		for _, c := range kids[p.PID] {
			if !ok {
				break
			}
			ok = slices.Contains(ignore, c.Command) || wrapper(c, depth+1)
		}
		memo[p.PID] = ok
		return ok
	}
	out := map[int]bool{}
	for _, p := range procs {
		if wrapper(p, 0) {
			out[p.PID] = true
		}
	}
	return out
}

// BackgroundIgnore is dispatch.background_ignore: the process names the
// background judgement never counts.
func BackgroundIgnore(getenv func(string) string) []string {
	return config.SplitList(config.Machine(getenv).String("dispatch.background_ignore"))
}
