// Package holderdrain is `agentbus holder drain` (herdr exit spec 4.4).
package holderdrain

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/netbja/agent-bus-monitor/agentstate"
	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/dispatch"
	"github.com/netbja/agent-bus-monitor/relaunch"
	"github.com/netbja/agent-bus-monitor/termhost"
)

// An older build's holder never ends by itself while its agents live (/clear
// ends no terminal), so the person finishes the drain: each terminal still on
// an old build is moved to the current one, one agent at a time, by the
// reload protocol (agentbus reload) on the holder: the reload intent first,
// so the dispatcher neither wakes nor clears the agent (the drain's own by its
// nonce, renewed before each act and every minute of the proof wait); a wake
// being typed waited out; the same idle process re-checked, its terminal the
// only live one of the role on every holder; the old terminal closed and its
// program gone; then the new terminal started with the agent's resume
// session, so two clients never run one session; the proof; the ledger's
// reloaded entry. An agent working, blocked, with a person active or a
// draft, or with background work (4.3b, unknown counts as running) is
// skipped; the command says so and is run again later. Never automatic.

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
}

// backgroundUnknown: in judged no background state, or judged it unknown
// (a client with no authoritative source).
func backgroundUnknown(in dispatch.Inspection) bool {
	return in.Background == nil || in.Background.State == agentstate.BackgroundUnknown
}

// drainBy is the author of the drain's ledger entries and events.
const drainBy = "holder-drain"

// Exit codes: 0 drained, 1 failed, 3 agents skipped (run it again later).
const Skipped = 3

// errSkip is an agent left for a later run: why in plain words, its kind
// (the report's group) and what the person does next.
type errSkip struct{ kind, why, next string }

func (e errSkip) Error() string { return e.why }

// inventory refuses a drain while a holder socket of the project does not
// answer: its terminals would be unseen, and the drain would call the
// project drained with agents still on it.
func inventory(ctx context.Context, d Deps) error {
	files, err := d.Sockets()
	if err != nil {
		return fmt.Errorf("the holder sockets: %w", err)
	}
	info, err := d.Host.Describe(ctx)
	if err != nil {
		return fmt.Errorf("the holders: %w", err)
	}
	var silent []string
	for _, f := range files {
		if !slices.Contains(info.Sockets, f) {
			silent = append(silent, f)
		}
	}
	if len(silent) > 0 {
		sort.Strings(silent)
		return fmt.Errorf("holder socket(s) that do not answer: %v; their terminals cannot be seen, so nothing is done", silent)
	}
	return nil
}

// oldTerms is the project's live terminals on an old build, by agent.
func oldTerms(ctx context.Context, d Deps) ([]termhost.Term, error) {
	terms, err := d.Host.List(ctx, d.Project)
	if err != nil {
		return nil, err
	}
	var out []termhost.Term
	for _, t := range terms {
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
	KindBusy              = "busy for a moment"
	KindOther             = "another terminal"
	KindMoved             = "moved"
)

var kindOrder = []string{KindFailed, KindWorking, KindPerson, KindDraft, KindBackground, KindBackgroundUnknown,
	KindUnreadable, KindNotProved, KindOther, KindBusy, KindMoved}

// Next actions, as the person runs them.
const (
	nextIdle        = "run holder drain again once it is idle"
	nextAgain       = "run holder drain again"
	nextIgnore      = "stop that work, or run holder drain --ignore-background"
	nextIgnoreCheck = "look at its terminal, then run holder drain --ignore-background"
)

// skipWhy is why the agent's terminal is not moved now, zero when it moves.
func skipWhy(ctx context.Context, d Deps, t termhost.Term, s bus.AgentSnapshot) errSkip {
	if s.State == "working" {
		return errSkip{KindWorking, "it declares working", nextIdle}
	}
	in := d.Inspect(ctx, t)
	switch {
	case in.Err != nil || in.Gone:
		return errSkip{KindUnreadable, "its terminal could not be read", nextAgain}
	case in.State == "working" || in.State == "blocked":
		return errSkip{KindWorking, "its terminal shows it " + in.State, nextIdle}
	case in.Focused:
		return errSkip{KindPerson, "a person is active in its terminal", "leave its terminal, then run holder drain again"}
	case d.IgnoreBackground:
	case backgroundUnknown(in):
		switch {
		case d.IgnoreUnknownBackground:
		case in.Background == nil:
			return errSkip{KindBackgroundUnknown, "background work: cannot inspect: its terminal's look judged none", nextIgnoreCheck}
		default:
			return errSkip{KindBackgroundUnknown, in.BackgroundSkip(), nextIgnoreCheck}
		}
	case in.BackgroundSkip() != "":
		return errSkip{KindBackground, in.BackgroundSkip(), nextIgnore}
	}
	a, err := d.Host.Activity(ctx, t.ID)
	if err != nil {
		return errSkip{KindUnreadable, "its terminal could not be read", nextAgain}
	}
	if a.Draft {
		return errSkip{KindDraft, "a line is typed in its input, not sent", "send or clear that line, then run holder drain again"}
	}
	return errSkip{}
}

// move runs the reload protocol for old's agent; an errSkip leaves it.
func move(ctx context.Context, d Deps, old termhost.Term) error {
	agent := old.Name
	snaps, err := d.Bus.Agents(ctx)
	if err != nil {
		return fmt.Errorf("the agents: %w", err)
	}
	snap, ok := snaps[agent]
	if in, err := inTerm(ctx, d.Host, snap, old); !ok || err != nil || !in {
		return errSkip{KindNotProved, "the bus does not know its process in this terminal", "agentbus up " + d.Project + " relaunches it"}
	}
	if skip := skipWhy(ctx, d, old, snap); skip.why != "" {
		return skip
	}
	rec, err := d.Bus.ResumeOf(ctx, agent)
	if err != nil {
		return fmt.Errorf("its resume record: %w", err)
	}
	spec := termhost.Spec{Project: d.Project, Name: agent}
	if rec != nil {
		spec.Profile, spec.ResumeSession = rec.Profile, rec.Session
	}
	ev := bus.SwapEvent{Kind: bus.SwapKindReload, FromProfile: spec.Profile, ToProfile: spec.Profile, By: drainBy,
		Reason: "holder drain", OldPID: snap.PID, OldPane: snap.Pane}
	in := bus.SwapIntent{Kind: bus.SwapKindReload, ToProfile: spec.Profile, By: drainBy, OldPID: snap.PID, OldStart: snap.PIDStart,
		Nonce: bus.NewIntentNonce()}
	err = d.Bus.BeginSwap(ctx, agent, in, ev)
	if errors.Is(err, bus.ErrSwapInProgress) {
		return errSkip{KindBusy, "a swap or reload of it is in progress", nextAgain}
	}
	if err != nil {
		return fmt.Errorf("its reload intent: %w", err)
	}
	defer func() { _ = d.Bus.EndOwnSwap(context.Background(), agent, in) }()
	failed := func(step string, err error) error {
		if errors.Is(err, bus.ErrNotOwnIntent) {
			return err // the role's ledger is another operation's now: an end after its begin would read as its own
		}
		_ = d.Bus.LogSwap(context.Background(), bus.SwapEvent{Role: agent, Event: bus.SwapFailed, Kind: bus.SwapKindReload,
			ToProfile: spec.Profile, By: drainBy, Error: step + ": " + err.Error()})
		return err
	}
	// A wake reserved before the intent may still be typing: let it land in
	// the old terminal rather than in a closing one.
	for deadline := d.Now().Add(d.WakeWait); ; d.Sleep(200 * time.Millisecond) {
		w, ok, err := d.Bus.Wake(ctx, agent)
		if err != nil {
			return failed("wake record", fmt.Errorf("cannot read its wake record (%v); nothing was closed", err))
		}
		if !ok || w.State != "prompting" {
			break
		}
		if !d.Now().Before(deadline) {
			_ = failed("wake in progress", errors.New("a wake is still being typed"))
			return errSkip{KindBusy, "a wake is being typed into its terminal", nextAgain}
		}
	}
	// The same idle process as checked, or nothing is closed.
	if now, err := d.Bus.Agents(ctx); err != nil {
		return failed("stop", fmt.Errorf("%v; nothing was closed", err))
	} else if s := now[agent]; s.PID != snap.PID || s.PIDStart != snap.PIDStart {
		_ = failed("stop", errors.New("its process changed since the check"))
		return errSkip{KindBusy, "its process changed since the check", nextAgain}
	} else if skip := skipWhy(ctx, d, old, s); skip.why != "" {
		_ = failed("stop", errors.New(skip.why))
		return skip
	}
	// Its only live terminal, on every holder of the project, or nothing is
	// closed: its new one would be a second client (dev-review D.6).
	look, err := d.Host.Look(ctx)
	if err == nil {
		err = look.Unknown()
	}
	if err != nil {
		return failed("look", fmt.Errorf("%w; nothing was closed", err))
	}
	for _, t := range look.Terms {
		if t.Alive && t.Name == agent && t.ID != old.ID {
			why := fmt.Sprintf("another live terminal of it (%s): its new one would be a second client", t.ID)
			_ = failed("look", errors.New(why))
			return errSkip{KindOther, why, "close that terminal by hand, then run holder drain again"}
		}
	}
	// The intent is still the drain's own right before each act (D.5): it may
	// have expired, and another operation may hold the role.
	if err := d.Bus.RenewSwap(ctx, agent, in); err != nil {
		return failed("intent", fmt.Errorf("%w; nothing was closed", err))
	}
	if err := d.Host.Close(ctx, old.ID); err != nil {
		return failed("close", fmt.Errorf("its old terminal %s did not close (%v); nothing was started", old.ID, err))
	}
	if err := d.Bus.RenewSwap(ctx, agent, in); err != nil {
		back, _ := wayBack(d, spec)
		return failed("intent", fmt.Errorf("its old terminal is closed and nothing was started: %w; %s", err, back))
	}
	spec.Sole = true
	nt, err := d.Host.Start(ctx, spec)
	if err != nil {
		back, _ := wayBack(d, spec)
		return failed("start", fmt.Errorf("its old terminal is closed and the start on the current build failed: %v; %s", err, back))
	}
	renewed := d.Now()
	for deadline := renewed.Add(d.ProofWait); ; d.Sleep(d.ProofPoll) {
		if now, err := d.Bus.Agents(ctx); err == nil {
			if s, ok := now[agent]; ok {
				if in, err := inTerm(ctx, d.Host, s, nt); err == nil && in {
					if err := d.Bus.FinishReload(ctx, bus.SwapEvent{Role: agent, FromProfile: spec.Profile, ToProfile: spec.Profile,
						By: drainBy, Reason: "holder drain", NewPID: s.PID, NewPane: string(nt.ID)}); err != nil {
						return fmt.Errorf("moved to %s (pid %d), but the ledger was not written: %w", nt.ID, s.PID, err)
					}
					_, _ = d.Bus.AppendEvent(ctx, bus.TermEvent{Kind: bus.EventRelaunch, Agent: agent, By: drainBy,
						Detail: fmt.Sprintf("holder drain: from build %s to %s", old.Build, nt.Build)})
					return nil
				}
			}
		}
		if !d.Now().Before(deadline) || ctx.Err() != nil {
			back, live := wayBack(d, spec)
			left := "that terminal is left running"
			if !live {
				left = "its program is not known to run"
			}
			return failed("proof", fmt.Errorf("no proof from its new terminal %s after %s; %s; %s", nt.ID, d.ProofWait, left, back))
		}
		if d.Now().Sub(renewed) >= renewEvery {
			if err := d.Bus.RenewSwap(ctx, agent, in); err != nil { // its program may be alive: never a second start
				back, _ := wayBack(d, spec)
				return failed("intent", fmt.Errorf("started in %s, not proved yet: %w; %s", nt.ID, err, back))
			}
			renewed = d.Now()
		}
	}
}

// renewEvery is how often the proof wait renews the intent, whose life
// (bus.SwapTTL) is no longer than that wait.
const renewEvery = time.Minute

// wayBack is what a person runs after a move that stopped past its close:
// the pop that brings the agent back only when no holder has it live (what
// pop asks too), else attach, which shows it; and whether it is known live.
func wayBack(d Deps, spec termhost.Spec) (string, bool) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second) // the drain's own may be cancelled
	defer cancel()
	attach := fmt.Sprintf("agentbus --project %s attach %s", spec.Project, spec.Name)
	l, err := d.Host.Look(ctx)
	if err == nil {
		if _, live := l.Live(spec.Name); live {
			return "it runs: " + attach + " shows it", true
		}
		err = l.Unknown()
	}
	if err != nil {
		return fmt.Sprintf("whether it runs is unknown (%v): %s shows it if it does", err, attach), false
	}
	return "recover with " + relaunch.RecoveryCommand(spec.Project, spec.Name, spec.Profile, spec.ResumeSession), false
}

// Survey is each agent on an old build, its build, and whether its
// background state is unknown, by name (the drain ask's list,
// quiet-update-drain §4). It only looks: a silent holder socket or an
// unreadable holder is an error.
func Survey(ctx context.Context, d Deps) ([]bus.DrainAgent, error) {
	if err := inventory(ctx, d); err != nil {
		return nil, err
	}
	olds, err := oldTerms(ctx, d)
	if err != nil {
		return nil, fmt.Errorf("the holders: %w", err)
	}
	out := make([]bus.DrainAgent, 0, len(olds))
	for _, t := range olds {
		out = append(out, bus.DrainAgent{Name: t.Name, Build: t.Build, Unknown: backgroundUnknown(d.Inspect(ctx, t))})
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
}

// Result is one agent's row.
type Result struct {
	Agent   string `json:"agent"`
	From    string `json:"from_build"`
	Outcome string `json:"outcome"` // moved, skipped, failed
	Kind    string `json:"kind"`    // the group: KindWorking...
	Reason  string `json:"reason"`
	Next    string `json:"next,omitempty"`
	// Extra: other old terminals under its name, holding no agent (a
	// leftover pop's): one row says them, they are never moved.
	Extra int `json:"extra_terminals,omitempty"`
}

// byAgent is the old terminals by name, in their order; each name's first
// terminal is the one its proved process is in, when one is.
func byAgent(ctx context.Context, d Deps, olds []termhost.Term) (names []string, terms map[string][]termhost.Term) {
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

// Drain runs the drain and reports it.
func Drain(ctx context.Context, d Deps) Report {
	rep := Report{Project: d.Project, Build: d.Build, Results: []Result{}}
	end := func(code int, summary string) Report {
		rep.Exit, rep.Summary = code, summary
		return rep
	}
	if err := inventory(ctx, d); err != nil {
		return end(1, "holder drain: "+err.Error())
	}
	olds, err := oldTerms(ctx, d)
	if err != nil {
		return end(1, "holder drain: the holders: "+err.Error())
	}
	names, terms := byAgent(ctx, d, olds)
	rep.Agents = len(names)
	if len(olds) > 0 {
		for _, t := range olds { // the first look: the CPU samples the second one compares
			d.Inspect(ctx, t)
		}
		d.Sleep(d.Window)
	}
	skipped, extras := 0, 0
	for _, n := range names {
		t := terms[n][0]
		r := Result{Agent: n, From: t.Build, Extra: len(terms[n]) - 1}
		err := move(ctx, d, t)
		var skip errSkip
		switch {
		case errors.As(err, &skip):
			r.Outcome, r.Kind, r.Reason, r.Next = "skipped", skip.kind, skip.why, skip.next
			skipped++
		case err != nil:
			r.Outcome, r.Kind, r.Reason, r.Next = "failed", KindFailed, err.Error(), "holder drain stopped here: read the reason"
			rep.Results = append(rep.Results, r)
			return end(1, "holder drain stopped at "+n)
		default:
			r.Outcome, r.Kind, r.Reason = "moved", KindMoved, "moved to the current build, its old terminal closed"
		}
		if r.Extra > 0 {
			extras += r.Extra
			r.Reason += fmt.Sprintf("; %d more old terminal under its name holds no agent", r.Extra)
			if r.Kind != KindOther { // its own next step says so
				r.Next = strings.TrimPrefix(r.Next+"; close that terminal by hand: it is never moved", "; ")
			}
		}
		rep.Results = append(rep.Results, r)
	}
	moved := len(names) - skipped
	if skipped > 0 || extras > 0 {
		summary := fmt.Sprintf("holder drain: %d moved, %d left on an older build; run it again later", moved, skipped)
		for _, n := range names { // the strays, named: closed by hand, never by the drain
			if e := len(terms[n]) - 1; e > 0 {
				summary += fmt.Sprintf("; %d old terminal under %s's name holds no agent: close it by hand", e, n)
			}
		}
		return end(Skipped, summary)
	}
	// Drained only if every holder still answers and none holds an old
	// terminal now: a holder that went silent meanwhile may hold one.
	if err := inventory(ctx, d); err != nil {
		return end(1, "holder drain: "+err.Error())
	}
	if left, err := oldTerms(ctx, d); err != nil || len(left) > 0 {
		return end(1, fmt.Sprintf("holder drain: %d terminal(s) still on an old build (%v); run it again", len(left), err))
	}
	if err := d.GC(); err != nil {
		return end(1, "holder drain: drained, but the gc failed: "+err.Error())
	}
	if len(olds) > 0 {
		_, _ = d.Bus.AppendEvent(ctx, bus.TermEvent{Kind: bus.EventHolderDrained, By: drainBy, Detail: fmt.Sprintf("%d agent(s) moved", len(olds))})
	}
	return end(0, fmt.Sprintf("holder drain: %d moved, nothing left on an older build", moved))
}

// Run runs the drain, prints its table and returns its exit code.
func Run(ctx context.Context, d Deps, out io.Writer) int {
	rep := Drain(ctx, d)
	WriteTable(out, rep)
	return rep.Exit
}

// RunJSON is Run with the report as one JSON object (holder drain --json).
func RunJSON(ctx context.Context, d Deps, out io.Writer) int {
	rep := Drain(ctx, d)
	b, err := json.Marshal(rep)
	if err != nil {
		fmt.Fprintf(out, "{\"exit\":1,\"summary\":%q}\n", "holder drain: "+err.Error())
		return 1
	}
	fmt.Fprintln(out, string(b))
	return rep.Exit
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
				row(r.Agent, r.Outcome, r.Reason, cmp.Or(r.Next, "-"))
			}
		}
	}
	fmt.Fprintln(out, rep.Summary)
}
