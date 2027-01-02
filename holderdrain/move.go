package holderdrain

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/netbja/agent-bus-monitor/agentstate"
	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/relaunch"
	"github.com/netbja/agent-bus-monitor/termhost"
)

// One agent's move (dev-review D.4), the reload protocol on the holder: the
// intent first, so the dispatcher neither wakes nor clears the agent (the
// drain's own by its nonce, renewed right before the close, right before each
// start and every minute of the proof wait); a wake being typed waited out; the
// new holder's check that it can start this very launch; the same idle process
// re-checked, its terminal the role's only live one on every holder; the old
// terminal closed and its program gone; then the new one started, once more
// when the first start failed; its proof; the ledger's reloaded entry. So two
// clients never run for one agent, and one that a failure leaves stopped comes
// with the command that brings it back.

// Each request to a holder has a deadline of the drain's own: past it, it reads
// "no answer". A holder that takes one and hangs would hold the drain for ever.
const (
	checkWait = 10 * time.Second // the holder's own bound is 5 s
	closeWait = 30 * time.Second // it answers once the program ended: its grace, then a kill
	startWait = 30 * time.Second
	// aliveFor is how long a client with no word of its own runs before its
	// move is taken for done.
	aliveFor = 10 * time.Second
)

// renewEvery is how often the proof wait renews the intent, whose life
// (bus.SwapTTL) is no longer than that wait.
const renewEvery = time.Minute

// sight is one look at an agent on an old build: whether it can move now.
type sight struct {
	term    termhost.Term
	snap    bus.AgentSnapshot
	spec    termhost.Spec // how its new terminal starts
	resumes bool          // its client's conversation can be resumed
	skip    errSkip       // what waiting frees, or the person's own act
	// What a yes for its terminal frees (dev-review D.7): why its background
	// work cannot be read ("" when it can), and no conversation to resume.
	unread string
	lost   bool
	work   []agentstate.Work // what runs, when that is what it waits for
}

// needsYes: its unread background work, or its lost conversation, has no yes
// for this terminal.
func (s sight) needsYes(d Deps) (background, conversation bool) {
	return s.unread != "" && !d.IgnoreUnknownBackground && d.UnknownBackground[s.term.Name] != s.term.ID,
		s.lost && d.NewConversation[s.term.Name] != s.term.ID
}

// free: it can move now.
func (s sight) free(d Deps) bool {
	background, conversation := s.needsYes(d)
	return s.skip.why == "" && !background && !conversation
}

// kind is why it is not moved: the skip's, else what a yes must cover.
func (s sight) kind() string {
	switch {
	case s.skip.why != "":
		return s.skip.kind
	case s.unread != "":
		return KindBackgroundUnknown
	}
	return KindConversation
}

// obstacles says, as the question does, what a yes must cover.
func (s sight) obstacles() string { return obstacles(s.unread != "", s.lost) }

// look is the look at t's agent now; the error is a bus that cannot be read.
func (a *Action) look(ctx context.Context, t termhost.Term) (sight, error) {
	ctx, cancel := context.WithTimeout(ctx, lookWait)
	defer cancel()
	s := sight{term: t, spec: termhost.Spec{Project: a.Project, Name: t.Name}}
	snaps, err := a.Bus.Agents(ctx)
	if err != nil {
		return s, fmt.Errorf("the agents: %w", err)
	}
	snap, ok := snaps[t.Name]
	s.snap = snap
	if in, err := inTerm(ctx, a.Host, snap, t); !ok || err != nil || !in {
		s.skip = errSkip{KindNotProved, "the bus does not know its process in this terminal", "agentbus up " + a.Project + " relaunches it"}
		return s, nil
	}
	// What would end a move is seen here, before its intent: a round that cannot
	// move the agent writes nothing.
	if err := a.alone(ctx, t); errors.As(err, &s.skip) {
		return s, nil
	} else if err != nil {
		return s, err
	}
	if s.skip, s.unread, s.work = skipWhy(ctx, a.Deps, t, snap); s.skip.why != "" {
		return s, nil
	}
	if !a.Once { // a single pass waits for it in the move
		w, ok, err := a.Bus.Wake(ctx, t.Name)
		if err != nil {
			return s, fmt.Errorf("its wake record: %w", err)
		}
		if ok && w.State == "prompting" {
			s.skip = wakeTyped
			return s, nil
		}
	}
	s.resumes = a.resumes(t)
	rec, err := resumeOf(ctx, a.Deps, t)
	if err != nil {
		return s, err
	}
	if rec != nil {
		s.spec.Profile, s.spec.ResumeSession = rec.Profile, rec.Session
		return s, nil
	}
	// No record names its profile either: moved, it keeps the one it runs on.
	s.lost = true
	if a.ProfileOf != nil {
		if s.spec.Profile, err = a.ProfileOf(t.Name, snap); err != nil {
			s.skip = errSkip{KindProfile, "the profile it runs on is not known: " + err.Error(),
				"end it, then start it on the profile you want: agentbus pop " + t.Name + " --profile <profile>"}
		}
	}
	return s, nil
}

// wakeTyped is an agent whose wake is being typed.
var wakeTyped = errSkip{KindBusy, "a wake is being typed into its terminal", nextAgain}

// alone is nil when t is its agent's only live terminal on every holder of the
// project (dev-review D.6): with another, its new one would be a second client,
// so an errSkip leaves it. A holder that gives no answer is an error.
func (a *Action) alone(ctx context.Context, t termhost.Term) error {
	l, err := a.Host.Look(ctx)
	if err == nil {
		err = l.Unknown()
	}
	if err != nil {
		return err
	}
	for _, o := range l.Terms {
		if o.Alive && o.Name == t.Name && o.ID != t.ID {
			return errSkip{KindOther, fmt.Sprintf("another live terminal of it (%s): its new one would be a second client", o.ID),
				"close that terminal by hand, then run holder drain again"}
		}
	}
	return nil
}

// done is a move that ended well.
type done struct{ retried, fresh, unconfirmed bool }

// text is its line.
func (m done) text() string {
	s := "moved"
	if m.retried {
		s += " on the second try"
	}
	if m.fresh {
		s += ": a new conversation"
	}
	if m.unconfirmed {
		s += ", not confirmed by its client"
	}
	return s
}

// next is what shows the person whether it runs well, after its line.
func (m done) next(project, role string) string {
	if !m.unconfirmed {
		return ""
	}
	return ": " + attach(project, role)
}

// failure is a move that stopped the drain: why, and the command the person
// runs for the agent ("" when it is where it was).
type failure struct {
	err     error
	command string
}

func (f failure) Error() string { return f.err.Error() + f.next() }

// next ends its line, so that it can be pasted.
func (f failure) next() string {
	if f.command == "" {
		return ""
	}
	return ": run " + f.command
}
func (f failure) Unwrap() error { return f.err }

// move moves the agent of s, which is free: an errSkip leaves it for a later
// look, any other error stops the drain.
func (a *Action) move(ctx context.Context, s sight) (done, error) {
	agent, old, spec := s.term.Name, s.term, s.spec
	in := bus.SwapIntent{Kind: bus.SwapKindReload, ToProfile: spec.Profile, By: By, OldPID: s.snap.PID, OldStart: s.snap.PIDStart,
		Nonce: bus.NewIntentNonce()}
	err := a.Bus.BeginSwap(ctx, agent, in, bus.SwapEvent{Kind: bus.SwapKindReload, FromProfile: spec.Profile, ToProfile: spec.Profile, By: By,
		Reason: "holder drain", OldPID: s.snap.PID, OldPane: s.snap.Pane})
	if errors.Is(err, bus.ErrSwapInProgress) {
		return done{}, errSkip{KindBusy, "a swap or reload of it is in progress", nextAgain}
	}
	if err != nil {
		return done{}, fmt.Errorf("its reload intent: %w", err)
	}
	// Ended before the caller prints a command: pop takes the intent.
	defer func() { _ = a.Bus.EndOwnSwap(ctx, agent, in) }()
	failed := func(step string, err error) error {
		if errors.Is(err, bus.ErrNotOwnIntent) {
			return err // the role's ledger is another operation's now: an end after its begin would read as its own
		}
		_ = a.Bus.LogSwap(ctx, bus.SwapEvent{Role: agent, Event: bus.SwapFailed, Kind: bus.SwapKindReload,
			ToProfile: spec.Profile, By: By, Error: step + ": " + err.Error()})
		return err
	}
	leave := func(step string, skip errSkip) error {
		_ = failed(step, errors.New(skip.why))
		return skip
	}

	// A wake reserved before the intent may still be typing: let it land in
	// the old terminal rather than in a closing one.
	for deadline := a.Now().Add(a.WakeWait); ; a.Sleep(200 * time.Millisecond) {
		w, ok, err := a.Bus.Wake(ctx, agent)
		if err != nil {
			return done{}, failed("wake record", fmt.Errorf("cannot read its wake record (%v); nothing was closed", err))
		}
		if !ok || w.State != "prompting" {
			break
		}
		if !a.Now().Before(deadline) {
			return done{}, leave("wake in progress", wakeTyped)
		}
	}
	if err := a.same(ctx, s); err != nil {
		return done{}, asLeft("stop", err, failed, leave)
	}
	a.say(agent, StateMoving, "moving")
	cctx, cancel := context.WithTimeout(ctx, checkWait)
	err = a.Host.Check(cctx, spec)
	cancel()
	if err != nil {
		return done{}, failed("check", fmt.Errorf("the holder of the current build cannot start it (%w); nothing was closed", err))
	}
	// The check took a moment: one that began to work meanwhile keeps its
	// terminal.
	if err := a.same(ctx, s); err != nil {
		return done{}, asLeft("stop", err, failed, leave)
	}
	// Asked again last: one may have started since.
	if err := a.alone(ctx, old); err != nil {
		return done{}, asLeft("look", err, failed, leave)
	}
	if a.stopping() {
		return done{}, leave("stop", errSkip{KindBusy, "the drain was stopped before its move", nextAgain})
	}
	// The intent is still the drain's own right before each act (D.5): it may
	// have expired, and another operation may hold the role.
	if err := a.Bus.RenewSwap(ctx, agent, in); err != nil {
		return done{}, failed("intent", fmt.Errorf("%w; nothing was closed", err))
	}
	a.Record.add(Line{Role: agent, State: StateClosing, Profile: spec.Profile, Session: spec.ResumeSession})
	cctx, cancel = context.WithTimeout(ctx, closeWait)
	err = a.Host.Close(cctx, old.ID)
	cancel()
	if err != nil {
		return done{}, failed("close", a.wayBack(ctx, spec, fmt.Errorf("its old terminal %s is not known to have closed (%v); nothing was started", old.ID, err)))
	}

	// Past the close the move is finished, whatever asks the drain to stop.
	m := done{fresh: s.lost, unconfirmed: !s.resumes}
	spec.Sole = true
	for {
		nt, err := a.start(ctx, in, spec, m.retried)
		if err == nil {
			var snap bus.AgentSnapshot
			if snap, err = a.prove(ctx, in, nt, s.resumes); err == nil {
				return m, a.moved(ctx, spec, old, nt, snap, m)
			}
		}
		var again errAgain
		switch {
		case !errors.As(err, &again):
			return done{}, failed("start", a.wayBack(ctx, spec, err))
		case m.retried:
			return done{}, failed("start", a.wayBack(ctx, spec, fmt.Errorf("its old terminal is closed, and its second start failed too: %w", again.error)))
		}
		m.retried = true
	}
}

// asLeft is an error of same or alone as move returns it: an errSkip left, the ledger
// told, any other a failure.
func asLeft(step string, err error, failed func(string, error) error, leave func(string, errSkip) error) error {
	var skip errSkip
	if errors.As(err, &skip) {
		return leave(step, skip)
	}
	return failed(step, fmt.Errorf("%w; nothing was closed", err))
}

// same is nil while the agent is still as s saw it: the same idle process, that
// would start the same way.
func (a *Action) same(ctx context.Context, s sight) error {
	now, err := a.look(ctx, s.term)
	switch {
	case err != nil:
		return err
	case now.skip.why != "":
		return now.skip
	case now.snap.PID != s.snap.PID || now.snap.PIDStart != s.snap.PIDStart || now.spec != s.spec || now.resumes != s.resumes || now.lost != s.lost:
		return errSkip{KindBusy, "it changed since the check", nextAgain}
	case !now.free(a.Deps):
		return errSkip{KindBusy, "it changed since the check: " + now.obstacles(), nextAgain}
	}
	return nil
}

// errAgain is a start that is known to run nothing: it may be tried again.
type errAgain struct{ error }

// start starts spec in the current build's holder. An answer that is an error,
// or none, starts nothing more by itself: the strict look tells whether the
// program runs (then it is taken for started), runs nowhere (errAgain), or
// cannot be known.
func (a *Action) start(ctx context.Context, in bus.SwapIntent, spec termhost.Spec, retry bool) (termhost.Term, error) {
	if err := a.Bus.RenewSwap(ctx, spec.Name, in); err != nil {
		what := "nothing was started"
		if retry {
			what = "its first start failed, and nothing more was started"
		}
		return termhost.Term{}, fmt.Errorf("its old terminal is closed and %s: %w", what, err)
	}
	sctx, cancel := context.WithTimeout(ctx, startWait)
	defer cancel()
	t, err := a.Host.Start(sctx, spec)
	if err == nil {
		return t, nil
	}
	l, lerr := a.Host.Look(ctx)
	if lerr == nil {
		if t, live := l.Live(spec.Name); live {
			return t, nil
		}
		lerr = l.Unknown()
	}
	if lerr != nil {
		return termhost.Term{}, fmt.Errorf("its old terminal is closed and its start gave no good answer (%v); nothing more was started: %w", err, lerr)
	}
	return termhost.Term{}, errAgain{err}
}

// prove waits for the new client's own word: its SessionStart hook named its
// session on the very process that runs in nt (the launcher records that
// process itself, before it becomes the client). A client with no such hook has
// no word: its process is in nt, and runs there aliveFor later. errAgain: the
// program ended first. One that is alive and proves nothing is left as it is.
// The bus and the terminal's own numbers outlive the program: only a terminal
// that this very look saw alive proves anything.
func (a *Action) prove(ctx context.Context, in bus.SwapIntent, nt termhost.Term, resumes bool) (bus.AgentSnapshot, error) {
	begun := a.Now()
	renewed, seen := begun, time.Time{}
	for ; ; a.Sleep(a.ProofPoll) {
		up, ended := false, false
		if l, err := a.Host.Look(ctx); err == nil {
			up = alive(l, nt.ID)
			ended = !up && (has(l, nt.ID) || l.Unknown() == nil)
		}
		if ended {
			return bus.AgentSnapshot{}, errAgain{fmt.Errorf("its new program in %s ended before its proof", nt.ID)}
		}
		if snaps, err := a.Bus.Agents(ctx); err == nil {
			s := snaps[nt.Name]
			pctx, cancel := context.WithTimeout(ctx, lookWait)
			ok, err := inTerm(pctx, a.Host, s, nt)
			cancel()
			if err == nil && ok {
				if seen.IsZero() {
					seen = a.Now()
				}
				if up && (resumes && s.IdentSession != "" || !resumes && a.Now().Sub(seen) >= aliveFor) {
					return s, nil
				}
			}
		}
		if a.Now().Sub(begun) >= a.ProofWait {
			return bus.AgentSnapshot{}, fmt.Errorf("no proof from its new terminal %s after %s: it may wait at a login or a question", nt.ID, a.ProofWait)
		}
		if a.Now().Sub(renewed) >= renewEvery {
			if err := a.Bus.RenewSwap(ctx, nt.Name, in); err != nil { // its program may be alive: never a second start
				return bus.AgentSnapshot{}, fmt.Errorf("started in %s, not proved yet: %w", nt.ID, err)
			}
			renewed = a.Now()
		}
	}
}

func has(l termhost.Look, id termhost.TermID) bool {
	for _, t := range l.Terms {
		if t.ID == id {
			return true
		}
	}
	return false
}

func alive(l termhost.Look, id termhost.TermID) bool {
	for _, t := range l.Terms {
		if t.ID == id && t.Alive {
			return true
		}
	}
	return false
}

// moved records a move that ended well: the ledger, the events.
func (a *Action) moved(ctx context.Context, spec termhost.Spec, old, nt termhost.Term, s bus.AgentSnapshot, m done) error {
	a.tell(Line{Role: spec.Name, State: StateMoved, Text: m.text()}, m.next(a.Project, spec.Name))
	if err := a.Bus.FinishReload(ctx, bus.SwapEvent{Role: spec.Name, FromProfile: spec.Profile, ToProfile: spec.Profile,
		By: By, Reason: "holder drain", NewPID: s.PID, NewPane: string(nt.ID)}); err != nil {
		return fmt.Errorf("moved to %s (pid %d), but the ledger was not written: %w", nt.ID, s.PID, err)
	}
	_, _ = a.Bus.AppendEvent(ctx, bus.TermEvent{Kind: bus.EventRelaunch, Agent: spec.Name, By: By,
		Detail: fmt.Sprintf("holder drain: from build %s to %s", old.Build, nt.Build)})
	return nil
}

func attach(project, role string) string {
	return fmt.Sprintf("agentbus --project %s attach %s", project, role)
}

// wayBack is err with what the person runs for an agent whose move stopped at
// or past its close: the pop that brings it back only when no holder has it
// live (what pop asks too), else attach, which shows it.
func (a *Action) wayBack(ctx context.Context, spec termhost.Spec, err error) error {
	l, lerr := a.Host.Look(ctx)
	if lerr == nil {
		if _, live := l.Live(spec.Name); live {
			return failure{fmt.Errorf("%w; it runs, and is left running", err), attach(spec.Project, spec.Name)}
		}
		lerr = l.Unknown()
	}
	if lerr != nil {
		return failure{fmt.Errorf("%w; whether it runs is unknown (%w)", err, lerr), attach(spec.Project, spec.Name)}
	}
	return failure{err, relaunch.RecoveryCommand(spec.Project, spec.Name, spec.Profile, spec.ResumeSession)}
}
