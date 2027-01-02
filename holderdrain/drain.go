// Package holderdrain is `agentbus holder drain` (herdr exit spec 4.4).
package holderdrain

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"slices"
	"sort"
	"time"

	"github.com/netbja/agent-bus-monitor/agentstate"
	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/dispatch"
	"github.com/netbja/agent-bus-monitor/termhost"
)

// An older build's holder never ends by itself while its agents live (/clear
// ends no terminal), so the person finishes the drain: Action moves each agent
// whose terminal is still on an old build to the current one, one at a time
// (move.go), waiting for those at work (loop.go). Never automatic.

// Ledger is the bus part the drain uses; *bus.Bus is one.
type Ledger interface {
	Agents(ctx context.Context) (map[string]bus.AgentSnapshot, error)
	ResumeOf(ctx context.Context, agent string) (*bus.ResumeRecord, error)
	BeginSwap(ctx context.Context, role string, in bus.SwapIntent, ev ...bus.SwapEvent) error
	RenewSwap(ctx context.Context, role string, in bus.SwapIntent) error
	EndOwnSwap(ctx context.Context, role string, in bus.SwapIntent) error
	LogSwap(ctx context.Context, e bus.SwapEvent) error
	FinishReload(ctx context.Context, e bus.SwapEvent) error
	Wake(ctx context.Context, agent string) (bus.WakeRecord, bool, error)
	AppendEvent(ctx context.Context, e bus.TermEvent) (string, error)
}

// Deps is what the drain reads and does; NewDeps wires production's.
type Deps struct {
	Project string
	// Build is the current build, where the drain moves each agent: the
	// report's header (holder-drain-ux).
	Build string
	Host  termhost.Host
	Bus   Ledger
	// Old: the terminal is on a build other than the current one.
	Old func(termhost.Term) bool
	// Sockets is every holder socket of the project on disk: the drain acts
	// only when each one answers (Describe), so no terminal is unseen.
	Sockets func() ([]string, error)
	// Inspect is the dispatcher's look at a terminal (HostRuntime.Inspect):
	// its state, a person active, its background work.
	Inspect func(ctx context.Context, t termhost.Term) dispatch.Inspection
	GC      func() error
	Sleep   func(time.Duration)
	Now     func() time.Time
	// Window is the background judgement's CPU window: the old terminals are
	// looked at once, then again a window later.
	Window                         time.Duration
	WakeWait, ProofWait, ProofPoll time.Duration
	// IgnoreBackground is the person's --ignore-background (spec 4.3b, as
	// for relaunch, swap and suspend): a client with no authoritative
	// source (Codex, Grok, Kimi, agy) is never judged free of background
	// work, so without it the person could never drain those. Working, a
	// person active and a draft still skip.
	IgnoreBackground bool
	// IgnoreUnknownBackground is the second yes of the drain ask
	// (quiet-update-drain §5.2, §6), set only by holder drain --approved: an
	// agent whose background state is unknown moves when otherwise idle; one
	// whose background work is known to run is still skipped. No flag sets it.
	IgnoreUnknownBackground bool
	// UnknownBackground and NewConversation are the person's yes for an agent
	// in one terminal (dev-review D.7): it moves though its background work
	// cannot be read, or though it starts a new conversation. Each is a yes to
	// that alone, and to no other terminal of the agent.
	UnknownBackground, NewConversation map[string]termhost.TermID
	// Resumes: the client in the terminal is one whose conversation a new
	// terminal can resume (rolecfg.ResumeVerified), so one whose SessionStart
	// hook proves a move.
	Resumes func(termhost.Term) bool
	// ProfileOf is the profile an agent with no conversation to resume runs on
	// ("" its role's own); nil: its role's own.
	ProfileOf func(role string, s bus.AgentSnapshot) (string, error)
	// WayOut is how the person ends a holder that gives no answer, "" when err
	// names none; nil: not said.
	WayOut func(err error) string
}

// backgroundUnknown: in judged no background state, or judged it unknown
// (a client with no authoritative source).
func backgroundUnknown(in dispatch.Inspection) bool {
	return in.Background == nil || in.Background.State == agentstate.BackgroundUnknown
}

// By is the author of the drain's intents, ledger entries and events.
const By = "holder-drain"

// Exit codes: 0 drained, 1 failed, 3 agents skipped (run it again later).
const Skipped = 3

// errSkip is an agent left for a later run: why in plain words, its kind
// (the report's group) and what the person does next.
type errSkip struct{ kind, why, next string }

func (e errSkip) Error() string { return e.why }

// lookWait bounds each look at the holders, an old build's included: one that
// takes the question and hangs would hold the drain for ever.
const lookWait = 10 * time.Second

// inventory refuses a drain while a holder socket of the project does not
// answer: its terminals would be unseen, and the drain would call the
// project drained with agents still on it. It returns the builds that answer.
func inventory(ctx context.Context, d Deps) ([]string, error) {
	files, err := d.Sockets()
	if err != nil {
		return nil, fmt.Errorf("the holder sockets: %w", err)
	}
	ictx, cancel := context.WithTimeout(ctx, lookWait)
	defer cancel()
	info, err := d.Host.Describe(ictx)
	if err != nil {
		if l, lerr := d.Host.Look(ctx); lerr == nil && l.Unknown() != nil {
			err = l.Unknown() // which one, and why
		}
		return nil, fmt.Errorf("the holders: %w; nothing is done", err)
	}
	var silent []string
	for _, f := range files {
		if !slices.Contains(info.Sockets, f) {
			silent = append(silent, f)
		}
	}
	if len(silent) > 0 {
		sort.Strings(silent)
		return nil, fmt.Errorf("holder socket(s) that do not answer: %v; their terminals cannot be seen, so nothing is done", silent)
	}
	return info.Builds, nil
}

// oldTerms is the project's live terminals on an old build, by agent; a holder
// that gives no answer may hold more, so it is an error.
func oldTerms(ctx context.Context, d Deps) ([]termhost.Term, error) {
	ctx, cancel := context.WithTimeout(ctx, lookWait)
	defer cancel()
	l, err := d.Host.Look(ctx)
	if err == nil {
		err = l.Unknown()
	}
	if err != nil {
		return nil, err
	}
	var out []termhost.Term
	for _, t := range l.Terms {
		if t.Alive && t.Project == d.Project && d.Old(t) {
			out = append(out, t)
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}

// inTerm: snapshot s's verified process is t's program or in its tree.
func inTerm(ctx context.Context, h termhost.Host, s bus.AgentSnapshot, t termhost.Term) (bool, error) {
	if s.PID <= 0 || s.PIDStart == 0 {
		return false, nil
	}
	if s.PID == t.PID && s.PIDStart == t.PIDStart {
		return true, nil
	}
	procs, err := h.Processes(ctx, t.ID)
	if err != nil {
		return false, err
	}
	for _, p := range procs {
		if p.PID == s.PID && p.Start == s.PIDStart {
			return true, nil
		}
	}
	return false, nil
}

// LostConversation is the reason of an agent that a move would give a new
// conversation; it follows the other one in the reason of an agent with both.
const LostConversation = "its conversation cannot be resumed: it starts a new one"

// The kinds of a result: the report's groups, in the order it shows them.
const (
	KindFailed            = "failed"
	KindWorking           = "working"
	KindPerson            = "a person active"
	KindDraft             = "a typed line"
	KindBackground        = "background work"
	KindBackgroundUnknown = "background unknown"
	KindUnreadable        = "terminal unreadable"
	KindNotProved         = "not its terminal"
	KindConversation      = "conversation not resumable"
	KindProfile           = "profile unknown"
	KindBusy              = "busy for a moment"
	KindOther             = "another terminal"
	KindMoved             = "moved"
)

// The kinds of a Line that are no result's (drain-line §3.1).
const (
	KindNotLooked      = "not looked at yet"
	KindTerminalEnded  = "terminal ended"         // it ended before any move: it is stopped, as after a closing
	KindStoppedBefore  = "stopped before"         // by an earlier run
	KindPerhapsStopped = "perhaps stopped before" // the same, and a look that failed does not prove it
)

// The kinds of a run's end.
const (
	EndDrained = "drained"
	EndLeft    = "left"
	EndStopped = "stopped" // by the person
	EndFailed  = "failed"
)

var kindOrder = []string{KindFailed, KindWorking, KindPerson, KindDraft, KindBackground, KindBackgroundUnknown, KindConversation, KindProfile,
	KindUnreadable, KindNotProved, KindOther, KindBusy, KindMoved}

// Next actions, as the person runs them.
const (
	nextIdle   = "run holder drain again once it is idle"
	nextAgain  = "run holder drain again"
	nextIgnore = "stop that work, or run holder drain --ignore-background"
)

// skipWhy is why the agent's terminal is not moved now, zero when it moves,
// and unread, why its background work cannot be read ("" when it can, or with
// --ignore-background): what waiting does not free, and a yes does. work
// is what runs, when that is why.
func skipWhy(ctx context.Context, d Deps, t termhost.Term, s bus.AgentSnapshot) (skip errSkip, unread string, work []agentstate.Work) {
	if s.State == "working" {
		return errSkip{KindWorking, "it declares working", nextIdle}, "", nil
	}
	in := d.Inspect(ctx, t)
	switch {
	case in.Err != nil || in.Gone:
		return errSkip{KindUnreadable, "its terminal could not be read", nextAgain}, "", nil
	case in.State == "working" || in.State == "blocked":
		return errSkip{KindWorking, "its terminal shows it " + in.State, nextIdle}, "", nil
	case in.Focused:
		return errSkip{KindPerson, "a person is active in its terminal", "leave its terminal, then run holder drain again"}, "", nil
	case d.IgnoreBackground:
	case backgroundUnknown(in):
		unread = cmp.Or(in.BackgroundSkip(), "background work: cannot inspect: its terminal's look judged none")
	case in.BackgroundSkip() != "":
		return errSkip{KindBackground, in.BackgroundSkip(), nextIgnore}, "", in.Background.Work()
	}
	a, err := d.Host.Activity(ctx, t.ID)
	if err != nil {
		return errSkip{KindUnreadable, "its terminal could not be read", nextAgain}, "", nil
	}
	if a.Draft {
		return errSkip{KindDraft, "a line is typed in its input, not sent", "send or clear that line, then run holder drain again"}, "", nil
	}
	return errSkip{}, unread, nil
}

// resumeOf is the record of the conversation that t's agent resumes in a new
// terminal, nil when it has none: no session recorded, or its client's resume
// is not verified, whatever the record says.
func resumeOf(ctx context.Context, d Deps, t termhost.Term) (*bus.ResumeRecord, error) {
	if !d.resumes(t) {
		return nil, nil
	}
	rec, err := d.Bus.ResumeOf(ctx, t.Name)
	if err != nil {
		return nil, fmt.Errorf("the resume record of %s: %w", t.Name, err)
	}
	if rec == nil || rec.Session == "" {
		return nil, nil
	}
	return rec, nil
}

func (d Deps) resumes(t termhost.Term) bool { return d.Resumes == nil || d.Resumes(t) }

// Survey is each agent on an old build, its build, whether its background
// state is unknown and whether it has no conversation to resume, by name (the
// drain ask's list, quiet-update-drain §4). It only looks: a silent holder socket or an
// unreadable holder is an error.
func Survey(ctx context.Context, d Deps) ([]bus.DrainAgent, error) {
	if _, err := inventory(ctx, d); err != nil {
		return nil, err
	}
	olds, err := oldTerms(ctx, d)
	if err != nil {
		return nil, fmt.Errorf("the holders: %w", err)
	}
	out := make([]bus.DrainAgent, 0, len(olds))
	for _, t := range olds {
		rec, err := resumeOf(ctx, d, t)
		if err != nil {
			return nil, err
		}
		out = append(out, bus.DrainAgent{Name: t.Name, Build: t.Build, Unknown: backgroundUnknown(d.Inspect(ctx, t)), NoResume: rec == nil})
	}
	return out, nil
}

// Report is one drain's outcome (holder-drain-ux): the target build, the
// agents on an older one, a result per agent, the exit and its last line.
// holder drain prints it as a table, or as JSON with --json (busmon, the
// updater).
type Report struct {
	Project string   `json:"project"`
	Build   string   `json:"build"`  // the current build, where agents move
	Agents  int      `json:"agents"` // agents with a terminal on an older build
	Results []Result `json:"results"`
	Exit    int      `json:"exit"`    // 0 drained, 1 failed, 3 skipped
	Summary string   `json:"summary"` // the last line
	// Command moves every agent left that only the person's yes moves, "" when
	// none is.
	Command string `json:"command,omitempty"`
	// Help is how the person ends a holder that gave no answer, some lines of
	// text ("" when all did).
	Help string `json:"-"`

	stopped bool // the person ended it
}

// Result is one agent's row.
type Result struct {
	Agent   string `json:"agent"`
	From    string `json:"from_build"`
	Outcome string `json:"outcome"` // moved, skipped, failed
	Kind    string `json:"kind"`    // the group: KindWorking...
	Reason  string `json:"reason"`
	Next    string `json:"next,omitempty"`
	// Retried: its first start failed, and it was started once more.
	Retried bool `json:"retried,omitempty"`
	// Command is what the person runs for it, as it is: what brings it back or
	// shows it after a failure, what moves it when a yes is needed.
	Command string `json:"command,omitempty"`
	// Profile and Session are how Command starts it again, for the record,
	// which holds no command.
	Profile string `json:"-"`
	Session string `json:"-"`
	// Extra: other old terminals under its name, holding no agent (a
	// leftover pop's): one row says them, they are never moved.
	Extra int `json:"extra_terminals,omitempty"`
}

// byAgent is the old terminals by name, in their order; each name's first
// terminal is the one its proved process is in, when one is.
func byAgent(ctx context.Context, d Deps, olds []termhost.Term) (names []string, terms map[string][]termhost.Term) {
	ctx, cancel := context.WithTimeout(ctx, lookWait)
	defer cancel()
	terms = map[string][]termhost.Term{}
	for _, t := range olds {
		if _, ok := terms[t.Name]; !ok {
			names = append(names, t.Name)
		}
		terms[t.Name] = append(terms[t.Name], t)
	}
	snaps, err := d.Bus.Agents(ctx)
	if err != nil {
		return names, terms
	}
	for _, n := range names {
		ts := terms[n]
		for i, t := range ts {
			if in, err := inTerm(ctx, d.Host, snaps[n], t); err == nil && in && i > 0 {
				ts[0], ts[i] = ts[i], ts[0]
				break
			}
		}
	}
	return names, terms
}

// WriteTable prints rep: the header (the build once, how many agents), then
// a row per agent (agent, result, why, next) under a line per reason, the
// groups in kindOrder, then the last line.
func WriteTable(out io.Writer, rep Report) {
	if rep.Agents > 0 || rep.Build != "" {
		fmt.Fprintf(out, "holder drain %s: to build %s, %d agent(s) on an older build\n", rep.Project, cmp.Or(rep.Build, "(unknown)"), rep.Agents)
	}
	if len(rep.Results) > 0 {
		wa, wr, ww := len("AGENT"), len("RESULT"), len("WHY")
		for _, r := range rep.Results {
			wa, wr, ww = max(wa, len(r.Agent)), max(wr, len(r.Outcome)), max(ww, len(r.Reason))
		}
		ww = min(ww, 60)
		row := func(a, r, why, next string) {
			if len(why) <= ww {
				fmt.Fprintf(out, "  %-*s  %-*s  %-*s  %s\n", wa, a, wr, r, ww, why, next)
				return
			}
			// a long why takes its line; next goes under the NEXT column
			fmt.Fprintf(out, "  %-*s  %-*s  %s\n  %*s  %s\n", wa, a, wr, r, why, wa+wr+ww+4, "", next)
		}
		row("AGENT", "RESULT", "WHY", "NEXT")
		for _, k := range kindOrder {
			var rows []Result
			for _, r := range rep.Results {
				if r.Kind == k {
					rows = append(rows, r)
				}
			}
			if len(rows) == 0 {
				continue
			}
			head := k
			if k != KindMoved && k != KindFailed {
				head = "skipped: " + k
			}
			fmt.Fprintf(out, "%s (%d)\n", head, len(rows))
			for _, r := range rows {
				row(r.Agent, r.Outcome, Plain(r.Reason), Plain(cmp.Or(r.Next, "-")))
			}
		}
	}
	WriteEnd(out, rep)
}

// WriteEnd prints rep's last line, then its help.
func WriteEnd(out io.Writer, rep Report) {
	fmt.Fprintln(out, Plain(rep.Summary))
	fmt.Fprint(out, rep.Help)
}

// WriteJSON prints rep as one JSON object (holder drain --json).
func WriteJSON(out io.Writer, rep Report) {
	b, err := json.Marshal(rep)
	if err != nil {
		b = fmt.Appendf(nil, "{\"exit\":1,\"summary\":%q}", "holder drain: "+err.Error())
	}
	fmt.Fprintln(out, string(b))
}
