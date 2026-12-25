package bus

import (
	"context"

	"github.com/netbja/agent-bus-monitor/broker"
)

// Observed (v0.14.3): what the dispatcher SAW in each agent's pane, kept
// apart from what the agent DECLARED. An agent that works without declaring
// `working` still shows as busy; its declared state is never rewritten.

// ObservedKey is the {p}:observed hash: agent → Observation JSON. The whole
// hash expires ObservedTTL after the last write, so a stopped dispatcher
// leaves no stale "busy" behind. It proves nothing about the project: it is
// not in projectKinds and HasKeysBesidesDispatch ignores it.
func ObservedKey(project string) string { return project + ":observed" }

const observedKey broker.Key = "observed"

// ObservedTTL bounds how long an observation outlives its dispatcher.
const ObservedTTL int64 = 120000 // ms

// Observation is one agent's pane as last inspected.
type Observation struct {
	Busy  bool   `json:"busy"`            // the client is running a turn (the host's status or busy signature)
	State string `json:"state,omitempty"` // the host's agent status: working, idle, blocked, done, unknown
	At    int64  `json:"at"`              // Unix ms, Redis TIME of the inspection
	// Since (v0.15) is the Redis TIME of the first reading of the current
	// state by the same process: it identifies an episode (one bell for one
	// blocked tab). PID is the process inspected.
	Since int64 `json:"since,omitempty"`
	PID   int   `json:"pid,omitempty"`
	// ScreenHash is an opaque digest of a stable inspected screen. Screen text
	// is never written to Redis; repeats support the health runaway warning.
	ScreenHash    string `json:"screen_hash,omitempty"`
	ScreenRepeats int    `json:"screen_repeats,omitempty"`
	// ScreenSince (additive, agent-screen-blocked §3) is the Redis TIME of
	// the first reading of ScreenHash by PID: how long the screen has stood
	// unchanged (a stuck screen); 0 with no hash.
	ScreenSince int64 `json:"screen_since,omitempty"`
	// Update (client reload spec, additive): the client installed now is not
	// the one this process runs. ClientJudged: the dispatcher could tell
	// (a launch fingerprint or the Claude Code layout), whatever the answer.
	Update       *ClientUpdate `json:"update,omitempty"`
	ClientJudged bool          `json:"client_judged,omitempty"`
	// BgProcs and BgOldest (additive, background-work-visible step 2): the
	// process source's active non-helper descendants of the agent, and the
	// oldest one's start (Redis clock, Unix ms; 0 when none). No process
	// name or argument is ever published.
	BgProcs  int   `json:"bg_procs,omitempty"`
	BgOldest int64 `json:"bg_oldest,omitempty"`
	// BgProcsRead (additive, dispatch-bg-tasks): the process source was read
	// for this observation, so bg_procs 0 is a tree with none, not a tree
	// unread: a hooks task that runs as a process is then not shown.
	BgProcsRead bool `json:"bg_procs_read,omitempty"`
	// MemBytes, TopBytes, TopPID and CPUPct (additive,
	// agent-resource-limits §5): the agent's terminal tree's resident
	// memory, its largest process's and that process's pid, and its CPU
	// over the dispatcher's window as a percentage of one core (nil while
	// unknown). 0 bytes: not read (a host without /proc). No process name,
	// as for bg_procs: a reader on the host may look the pid up itself.
	MemBytes int64 `json:"mem_bytes,omitempty"`
	TopBytes int64 `json:"top_bytes,omitempty"`
	TopPID   int   `json:"top_pid,omitempty"`
	CPUPct   *int  `json:"cpu_pct,omitempty"`
	// MemCap (additive, agent-resource-limits §5, step 3e): the memory the
	// agent may use before it is judged near its cap, in bytes: its holder
	// unit's cap divided by the unit's terminals (cap B, one terminal's own
	// cap, replaces it in step 4); 0 when the unit has none or is unread.
	MemCap int64 `json:"mem_cap,omitempty"`
	// BusRefused (additive, codex-sandbox-network part 2 §4): the Redis TIME
	// (Unix ms) of the first reading, by the same process, of the CLI's
	// bus-refused marker on its screen: its bus calls are refused by its
	// sandbox. 0 when the last reading shows none.
	BusRefused int64 `json:"bus_refused,omitempty"`
}

// ClientUpdate is an installed client newer than the running one. Labels are
// for display and may be empty; Hash identifies the installed version (the
// update episode); Since is the Redis TIME of its first observation.
type ClientUpdate struct {
	Client    string `json:"client,omitempty"`
	Running   string `json:"running,omitempty"`
	Installed string `json:"installed,omitempty"`
	Hash      string `json:"hash"`
	Source    string `json:"source"` // fingerprint or layout
	Since     int64  `json:"since,omitempty"`
}

// Fresh reports whether the observation is younger than ObservedTTL at
// nowMs: a reading carried forward past a failed inspection ages out.
func (o Observation) Fresh(nowMs int64) bool { return nowMs-o.At < ObservedTTL }

// FencedPutObserved replaces {p}:observed while token holds the dispatch lease.
func (b *Bus) FencedPutObserved(ctx context.Context, token string, obs map[string]Observation) error {
	w, err := putRows(observedKey, named(obs))
	if err != nil {
		return err
	}
	return b.fencedWrite(ctx, token, whole(observedKey, w, ObservedTTL)...)
}

// Observed reads {p}:observed; a malformed entry is skipped.
func (b *Bus) Observed(ctx context.Context) (map[string]Observation, error) {
	return readRows[Observation](ctx, b, observedKey)
}
