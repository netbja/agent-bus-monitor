// Package dispatch is the event-driven dispatcher: it wakes an agent through its
// terminal pane when the bus holds work for it and nothing else will.
package dispatch

import (
	"math"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/netbja/agent-bus-monitor/agentstate"
	"github.com/netbja/agent-bus-monitor/bus"
)

// Inspection is what the host says about an agent's terminal at one instant.
type Inspection struct {
	State   string // idle|working|blocked|done|unknown
	Client  string
	Focused bool
	PIDs    []int
	Starts  map[int]uint64
	// Env is each foreground process's "<project>/<agent>" from its own
	// AGENT_BUS_PROJECT and AGENT_BUS_AGENT ("" or absent: unknown), read
	// to tell an agent restarted in place from another one (codex-identity-recovery).
	Env        map[int]string
	Ready      bool   // the client's ready signature matched on a settled screen
	Busy       bool   // the client's busy signature matched
	ScreenHash string // opaque hash of a stable screen; the text itself is never retained
	// BusRefused: the CLI's bus-refused marker on a settled screen, whatever
	// the client (codex-sandbox-network part 2, agentstate.BusRefusedOn).
	// Settled: a settled screen was read at all; without one, BusRefused says
	// nothing and the last reading stands (foureyes).
	BusRefused bool
	Settled    bool
	Gone       bool
	Err        error

	// The terminal host's facts (herdr exit step 9, HostRuntime); nil when
	// not judged (a failed read, a test's runtime) and then they skip nothing.
	// Blocked is this look for the blocked episode (spec 4.3a); Background
	// the background-work judgement (4.3b), whose Blocks() makes /clear and
	// pop-retire skip the agent.
	Blocked    *agentstate.Observation
	Background *agentstate.Judgement
	// Usage is the terminal tree's measure (agent-resource-limits §5); nil
	// when nothing was measured.
	Usage *Usage
}

// Usage is what an agent's terminal tree uses, the agent's own process
// included: resident bytes summed (Mem) and its largest process's (TopMem,
// its pid TopPID), 0 when the host reads no RSS; CPU, a percentage of one
// core over the window, known only once a sample a window old exists. No
// process name: the observation publishes none (spec §5).
type Usage struct {
	Mem, TopMem int64
	TopPID      int
	CPU         float64
	CPUKnown    bool
}

// BackgroundSkip is why a host's background work skips the agent, or "":
// unknown counts as running (fail closed, spec 4.3b).
func (in Inspection) BackgroundSkip() string {
	j := in.Background
	if j == nil || !j.Blocks() {
		return ""
	}
	if w := j.What(); w != "" {
		return "background work: " + w
	}
	if why := j.UnknownWhy(); why != "" { // what was checked, or "cannot inspect" (holder-drain-ux)
		return "background work: " + why
	}
	return "background work: unknown"
}

// Action is what the dispatcher should do for one agent now.
type Action int

const (
	ActNone Action = iota
	ActPrompt
	ActDefer
	ActEscalate
	// ActStart starts a pop role of the team that is not running (auto-pop).
	ActStart
	// ActRelaunch relaunches a parked agent on its session (cleaning-up-agents §5).
	ActRelaunch
)

func (a Action) String() string {
	switch a {
	case ActNone:
		return "none"
	case ActPrompt:
		return "prompt"
	case ActDefer:
		return "defer"
	case ActEscalate:
		return "escalate"
	case ActStart:
		return "start"
	case ActRelaunch:
		return "relaunch"
	}
	return "action(" + strconv.Itoa(int(a)) + ")"
}

// Decision is the outcome of Decide. Rule is the row of the spec §3.2 table
// that decided. ResetTries asks the caller to clear tries and escalated (there
// was progress or the agent's identity changed). Clear (rule 1 only) asks the
// caller to write a cleared wake record that keeps At — never to delete it, which
// would erase the retry window of rule 5. Cause (rules 7–8) is the pane state
// behind a wait, recorded with an escalation so that it can be re-armed once
// that state ends (v0.15 §14). EscEnded says an escalation the record holds
// (or carries, esc_id) has ended: the agent's own progress, an identity
// change, or its pane cause gone (the re-arm); a reset caused only by a new
// message is no end (stale-queue-drain §2): the caller sends resolved on an
// end, and on rule 1's Clear. Early says the record is inside the retry
// window, which does not hold the person's entry once the agent has drained
// since its last wake: the reservation then asks for no more than the age
// this pass read.
type Decision struct {
	Action     Action
	Rule       int
	Reason     string
	ResetTries bool
	Clear      bool
	Cause      string
	EscEnded   bool
	Early      bool
}

// Policy holds the tunables of the decision.
type Policy struct {
	Retry         time.Duration // one prompt per agent per window (rule 5)
	EscalateAfter time.Duration // T: oldest obligation age before escalating
	MaxTries      int           // prompts per obligation without progress (rule 4)
	Supported     map[string]bool
}

// Input is everything Decide looks at for one agent. Wake == nil means no
// record yet. SinceWake (server now − Wake.At) is meaningful only when
// Wake != nil && Wake.At != 0.
type Input struct {
	Obligation bus.Obligation
	Armed      bool // a receiver lease is present
	Snap       *bus.AgentSnapshot
	In         Inspection
	Wake       *bus.WakeRecord
	OldestAge  time.Duration // age of the oldest obligation entry, from its id
	SinceWake  time.Duration
	Who        string // "<project>/<agent>": whom a restarted process must name itself
	// Retired: the role's last ledger entry is a retire that unregistered it
	// (forgot); with no snapshot, its kept group waits for a respawn and what
	// lands in it is no stall (retire-forget-roster).
	Retired bool
	// AutoPop: the agent is a pop role of the team the dispatcher may start
	// (auto-pop §2; the holds, the budget and its auto_pop are judged at the
	// begin). Trigger: the owed entry that may start it (§3), "" for none.
	// With both, a role with no live terminal (retired, or its pane gone)
	// is started, not waited on.
	AutoPop bool
	Trigger string
	// GateTrigger: Trigger is the challenge of a gate still open on a role
	// the dispatcher retired as done (no-silent-wait S2, §6 D1, named by the
	// gate-owed check): it starts the role though nothing is owed.
	GateTrigger bool
	// Parked: a finished park record names this registration, or a
	// relaunch from it left this one without its proof, and the
	// dispatcher can relaunch it (cleaning-up-agents §5).
	Parked bool
}

// workingFactor: an agent the host reports as working never escalates before
// workingFactor×T — a long turn is not a stall.
const workingFactor = 4

// Decide applies the spec §3.2 rules top to bottom. It is pure: no Redis, no
// herdr, no clock.
func Decide(p Policy, x Input) Decision {
	o := x.Obligation
	// no-silent-wait S2: an old open gate on a retired pop starts it, the
	// one case that acts with nothing owed (its challenge was read before
	// the retire). auto_pop, the caps and the person's hold are the begin's.
	if x.GateTrigger && x.AutoPop && x.Trigger != "" && x.Snap == nil && x.Retired {
		return Decision{Action: ActStart, Rule: 6, Reason: "pop not running, a gate open on it: start it"}
	}
	if !o.Wakes() {
		reason := "no obligation"
		if o.Stale > 0 {
			reason = "only stale entries"
		}
		return Decision{Action: ActNone, Rule: 1, Reason: reason, Clear: true}
	}
	if x.Armed {
		return Decision{Action: ActNone, Rule: 2, Reason: "receiver lease present"}
	}
	// cleaning-up-agents §5: a parked agent is relaunched on its session, not
	// escalated about its gone pane, nor started by auto-pop, which would
	// leave its park record. An older escalation does not hold it.
	if x.Parked {
		return Decision{Action: ActRelaunch, Rule: 6, Reason: "parked: relaunch it on its session"}
	}
	// auto-pop §2: before rule 6's "retired and unregistered" and rule 7's
	// "pane gone", and before rule 3: an escalation about the gone pane does
	// not hold the start.
	if x.AutoPop && x.Trigger != "" && (x.Snap == nil && x.Retired || x.Snap != nil && x.In.Gone) {
		return Decision{Action: ActStart, Rule: 6, Reason: "pop not running: start it"}
	}

	var w bus.WakeRecord
	if x.Wake != nil {
		w = *x.Wake
	}
	progressed := Progressed(x.Wake, o)
	changed := IdentityChanged(x.Wake, x.Snap)
	// A new message after an escalation is a new obligation (chain-reliability):
	// the escalation was for the high id it recorded, once; past it the wake
	// re-opens with fresh tries.
	reopened := w.Escalated == "true" && w.HighID != "" && idAfter(o.HighID, w.HighID)
	reset := progressed || changed || reopened
	early := x.Wake != nil && w.At != 0 && x.SinceWake < p.Retry && (progressed || w.Drained) && personOwed(o)
	ended := progressed || changed // the agent acted, or is another process: the escalation is over
	suffix := ""
	if reset {
		// A new stall: evaluate rules 3–5 as if nothing had been tried.
		w.Tries, w.Escalated, w.At = 0, "", 0
		switch {
		case progressed:
			suffix = "; tries reset (progress)"
		case changed:
			suffix = "; tries reset (identity change)"
		default:
			suffix = "; tries reset (new message since the escalation)"
		}
	}
	d := func(a Action, rule int, reason string) Decision {
		return Decision{Action: a, Rule: rule, Reason: reason + suffix, ResetTries: reset, EscEnded: ended, Early: early}
	}

	// Rule 3, plus the crash case: an escalation was committed (pending) but
	// may not have been sent — resend it (at-least-once).
	switch w.Escalated {
	case "pending":
		return d(ActEscalate, 3, "escalation pending, resending")
	case "true":
		// An escalation caused by the pane's state is re-armed once that state
		// has ended (the loop inspects such a record first): tries clear, At is
		// kept so rule 5 still spaces the prompts. Anything else waits for
		// progress, as before.
		cause := EscCause(w)
		if cause == "" || !paneReady(p, x) {
			return d(ActNone, 3, "already escalated")
		}
		w.Tries, w.Escalated = 0, ""
		reset, ended = true, true
		suffix += "; escalation re-armed (" + cause + " ended)"
	}
	if w.Tries >= p.MaxTries {
		return d(ActEscalate, 4, "tries exhausted without progress")
	}
	if w.At != 0 && x.SinceWake < p.Retry && !early {
		return d(ActNone, 5, "within retry window")
	}

	// From here the outcome is defer, escalating once the oldest entry is
	// older than the threshold (escalated is "" here: rule 3 caught the rest).
	wait := func(rule int, reason string, after time.Duration) Decision {
		var r Decision
		if x.OldestAge > after {
			r = d(ActEscalate, rule, reason+", escalating")
		} else {
			r = d(ActDefer, rule, reason)
		}
		if rule >= 7 {
			r.Cause = reason
		}
		return r
	}
	T := p.EscalateAfter

	// Rule 6 (no usable snapshot) before rule 7, but an identity mismatch is
	// only judged against a successful inspection: a gone pane is rule 7.
	if x.Snap == nil {
		if x.Retired {
			return d(ActNone, 6, "retired and unregistered: its kept group waits for a respawn")
		}
		return wait(6, "no snapshot", T)
	}
	if x.Snap.PID == 0 {
		return wait(6, "unverified snapshot", T)
	}
	in := x.In
	switch {
	case in.Err != nil:
		return wait(7, "inspection error", T)
	case in.Gone:
		return wait(7, "pane gone", T)
	case !p.Supported[in.Client]:
		return wait(7, "client unsupported", T)
	}
	restarted := false
	if !identityOK(x.Snap, in) {
		if !restartedInPlace(x.Who, in) {
			return wait(6, "identity mismatch", T)
		}
		restarted = true
	}

	switch {
	case in.State == "working":
		return wait(8, "agent working", workingFactor*T)
	case in.State != "idle" && in.State != "done":
		return wait(8, "agent "+stateWord(in.State), T)
	case in.Busy:
		return wait(8, "client busy", T)
	case !in.Ready:
		return wait(8, "input not ready", T)
	case in.Focused:
		return wait(8, "pane focused", T)
	}
	if restarted {
		return d(ActPrompt, 9, "ready; restarted in place")
	}
	return d(ActPrompt, 9, "ready")
}

// restartedInPlace: the registered process is gone from the pane, but one of
// its foreground processes names itself as this very agent of this project
// (its own AGENT_BUS_PROJECT and AGENT_BUS_AGENT): herdr restored the agent
// after a reboot, a new process not proved yet (codex-identity-recovery).
// The dispatcher may wake it with the fixed line, and its next turn proves
// the new pid (status, the turn hooks); nothing else trusts it before then
// (/clear, the observation, a pop's end keep the strict identity). Another
// agent's process, or one whose environment cannot be read, is still a
// mismatch.
func restartedInPlace(who string, in Inspection) bool {
	if who == "" {
		return false
	}
	for _, pid := range in.PIDs {
		if in.Env[pid] == who {
			return true
		}
	}
	return false
}

// paneCauses are the reasons of rules 7–8, the pane states an escalation can
// be re-armed from. A record written before v0.15 has no esc_cause, only its
// reason: EscCause reads the cause from there.
var paneCauses = []string{"inspection error", "pane gone", "client unsupported",
	"agent ", "client busy", "input not ready", "pane focused"}

// EscCause is the pane state behind a record's escalation, or "".
func EscCause(w bus.WakeRecord) string {
	if w.EscCause != "" {
		return w.EscCause
	}
	for _, c := range paneCauses {
		if strings.HasPrefix(w.Reason, c) {
			reason, _, _ := strings.Cut(w.Reason, ",")
			return reason
		}
	}
	return ""
}

// paneReady: the inspection shows a verified pane that would take a prompt now
// (the conditions of rule 9).
func paneReady(p Policy, x Input) bool {
	in := x.In
	if x.Snap == nil || x.Snap.PID == 0 || in.Err != nil || in.Gone || !p.Supported[in.Client] {
		return false
	}
	if !identityOK(x.Snap, in) {
		return false
	}
	return (in.State == "idle" || in.State == "done") && !in.Busy && in.Ready && !in.Focused
}

func stateWord(s string) string {

	if s == "" {
		return "unknown"
	}
	return strings.ToLower(s)
}

// IdentityOK reports whether the inspected pane runs the agent's verified
// process (its pid, with the recorded start): the check the dispatcher makes
// before it trusts a pane's reading, shared with the suspend's quiet rule.
func IdentityOK(s *bus.AgentSnapshot, in Inspection) bool { return identityOK(s, in) }

// identityOK: the registered pid is among the pane's foreground processes and
// its start time matches, so a recycled pane or a restarted agent never passes.
func identityOK(s *bus.AgentSnapshot, in Inspection) bool {
	found := false
	for _, pid := range in.PIDs {
		if pid == s.PID {
			found = true
			break
		}
	}
	if !found {
		return false
	}
	start, ok := in.Starts[s.PID]
	return ok && start == s.PIDStart
}

// Progressed reports whether the agent made progress since the record's last
// reservation: its group's last-delivered id advanced, or its pending count
// decreased (a growing PEL is not progress). A record without marks has no
// baseline and never shows progress.
func Progressed(w *bus.WakeRecord, o bus.Obligation) bool {
	if w == nil {
		return false
	}
	if w.LastDelivered != "" && idAfter(o.LastDelivered, w.LastDelivered) {
		return true
	}
	return o.PendingTotal < w.PendingTotal
}

// personOwed reports whether an entry the agent owes is marked as the person's
// (human=yes). The mark proves nothing: a forged one gains one earlier wake per
// drain.
func personOwed(o bus.Obligation) bool {
	return slices.ContainsFunc(o.Owed, func(e bus.OwedEntry) bool { return e.Human })
}

// IdentityChanged reports whether the agent behind the snapshot is a different
// process (pid or pid start time) from the one the record last woke. With no
// recorded pid, or no snapshot, there is nothing to compare.
func IdentityChanged(w *bus.WakeRecord, snap *bus.AgentSnapshot) bool {
	if w == nil || w.PID == 0 || snap == nil {
		return false
	}
	return snap.PID != w.PID || snap.PIDStart != w.PIDStart
}

// idAfter reports whether stream id a is strictly after b (ms, then seq).
// Unparseable ids are never after anything.
func idAfter(a, b string) bool {
	am, as, ok1 := parseID(a)
	bm, bs, ok2 := parseID(b)
	if !ok1 || !ok2 {
		return false
	}
	if am != bm {
		return am > bm
	}
	return as > bs
}

// idMillis is a stream id's time in milliseconds, as a time takes it: an id
// whose time passes math.MaxInt64 is refused, never wrapped negative
// (CodeQL go/incorrect-integer-conversion).
func idMillis(id string) (int64, bool) {
	ms, _, ok := parseID(id)
	if !ok || ms > math.MaxInt64 {
		return 0, false
	}
	return int64(ms), true
}

// ageSince is the time from ms (Unix milliseconds) to now, saturated by
// time.Time.Sub instead of wrapping (reviewer-codex): a moment after now is
// no age at all, never a large positive one.
func ageSince(now time.Time, ms int64) time.Duration {
	return max(now.Sub(time.UnixMilli(ms)), 0)
}

func parseID(id string) (ms, seq uint64, ok bool) {
	head, tail, found := strings.Cut(id, "-")
	ms, err := strconv.ParseUint(head, 10, 64)
	if err != nil {
		return 0, 0, false
	}
	if !found {
		return ms, 0, true
	}
	seq, err = strconv.ParseUint(tail, 10, 64)
	if err != nil {
		return 0, 0, false
	}
	return ms, seq, true
}
