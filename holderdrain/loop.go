package holderdrain

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/relaunch"
	"github.com/netbja/agent-bus-monitor/termhost"
)

// Action is one drain (dev-review D.2 to D.7). It moves each agent on an old
// build once it is free and waits for those at work, until none is left there,
// only agents that waiting cannot free are, a move failed, or the person stops
// it. Once is the single pass: who is not free now is skipped.
type Action struct {
	Deps
	Once bool
	// Out gets a line for each change, as it happens; nil: none.
	Out io.Writer
	// In is where the person answers the last question; nil: nobody to ask.
	In io.Reader
	// Flush drops what was typed before the question, which it cannot answer;
	// nil: In holds none.
	Flush func()
	// Stop is closed when the person stops the drain: a move past its close is
	// finished, nothing else begins. Nil: never.
	Stop   <-chan struct{}
	Record *Record

	results []Result
	said    map[string]string        // each agent's last line, as printed
	noted   map[string]string        // the same, as recorded: some lines are for the record alone
	worked  time.Time                // when NowFile was last written
	seen    map[termhost.TermID]bool // looked at once: a background judgement compares two looks
	unread  map[string]int           // looks in a row that could not read its terminal
	asked   bool
}

// stopEvery is how soon a wait sees that the drain was stopped.
const stopEvery = 100 * time.Millisecond

// unreadLooks is how many looks in a row may fail to read a terminal before
// its agent is one that waiting does not free.
const unreadLooks = 3

// Open starts the drain's record at path and says how to bring back each agent
// that an earlier run left with no terminal. What
// that run wrote is not trusted: a role the project does not know is dropped,
// and the command is made here, only once no holder has the role live.
func (a *Action) Open(ctx context.Context, path string) error {
	var snaps map[string]bus.AgentSnapshot
	var l termhost.Look
	var lerr error
	stopped := stoppedBy(recordLines(path))
	if len(stopped) > 0 {
		var err error
		if snaps, err = a.Bus.Agents(ctx); err != nil {
			return err // the last run's record stays, for the next one
		}
		l, lerr = a.Host.Look(ctx)
	}
	stopped = slices.DeleteFunc(stopped, func(s Line) bool {
		_, known := snaps[s.Role]
		_, live := l.Live(s.Role)
		return !known || live
	})
	kind := KindStoppedBefore
	if lerr != nil || l.Unknown() != nil {
		kind = KindPerhapsStopped
	}
	carried := make([]Line, 0, len(stopped)) // for the next run, if they stay stopped
	for _, s := range stopped {
		carried = append(carried, Line{Role: s.Role, State: StateClosing, Kind: kind, Profile: s.Profile, Session: s.Session})
	}
	r, err := openRecord(path, a.Now, carried)
	if err != nil {
		return err
	}
	a.Record = r
	if kind == KindPerhapsStopped {
		return nil
	}
	for _, s := range stopped {
		a.print(s.Role + ": stopped by an earlier drain: run " + relaunch.RecoveryCommand(a.Project, s.Role, s.Profile, s.Session))
	}
	return nil
}

func (a *Action) print(s string) {
	if a.Out != nil {
		fmt.Fprintln(a.Out, Plain(s))
	}
}

// ages are the times in a line, which alone make no change worth a line.
var ages = regexp.MustCompile(`\b\d+[smhd]\b`)

// say is role's line: printed and recorded when it changed.
func (a *Action) say(role, state, text string) {
	a.tell(Line{Role: role, State: state, Text: text}, "")
}

// sayWaiting is say of the agent of s, waited for. Its background work is one
// reason whatever its programs: they start and end all the time.
func (a *Action) sayWaiting(s sight) {
	l := Line{Role: s.term.Name, State: StateWaiting, Kind: s.skip.kind,
		Text: "waiting: " + strings.NewReplacer("it declares ", "", "its terminal shows it ", "").Replace(s.skip.why)}
	if s.skip.kind == KindBackground {
		a.tellOf(l, "", s.skip.kind)
		return
	}
	a.tell(l, "")
}

// tell is say of l, with what the person runs or does next after it on the
// screen alone: the record holds no command.
func (a *Action) tell(l Line, next string) {
	a.tellOf(l, next, ages.ReplaceAllString(l.Text+next, ""))
}

// tellOf is tell of l, whose reason is said again only once another came.
func (a *Action) tellOf(l Line, next, reason string) {
	if key := l.State + reason; a.said[l.Role] != key {
		a.said[l.Role] = key
		if !a.Once { // its table says it
			a.print(l.Role + ": " + l.Text + next)
		}
	}
	a.note(l, reason)
}

// note is tellOf for the record alone. A change of kind is one of reason.
func (a *Action) note(l Line, reason string) {
	key := l.State + l.Kind + reason
	if a.noted[l.Role] == key {
		return
	}
	a.noted[l.Role] = key
	l.Text = Plain(l.Text)
	a.Record.add(l)
}

// noteAll records who takes part before anyone is looked at: each of names with
// no line in this run waits, and one with a line that is there no more, and that
// this run did not move, is gone.
func (a *Action) noteAll(names []string) {
	for _, role := range slices.Sorted(maps.Keys(a.noted)) {
		if !slices.Contains(names, role) && !slices.ContainsFunc(a.results, func(r Result) bool { return r.Agent == role && r.Outcome == "moved" }) {
			a.Record.add(Line{Role: role, State: StateGone})
			delete(a.noted, role)
		}
	}
	for _, role := range names {
		if _, ok := a.noted[role]; !ok {
			a.note(Line{Role: role, State: StateWaiting, Kind: KindNotLooked, Text: "waiting: " + KindNotLooked}, "")
		}
	}
}

// forTheEnd is the line of s, which only a yes moves, while the drain goes on.
func (s sight) forTheEnd() Line {
	return Line{Role: s.term.Name, State: StateWaiting, Kind: s.kind(), Text: "left for the end: " + s.obstacles()}
}

func (a *Action) stopping() bool {
	select {
	case <-a.Stop:
		return true
	default:
		return false
	}
}

// wait sleeps for d, or until the drain is stopped.
func (a *Action) wait(d time.Duration) {
	if a.Stop == nil {
		a.Sleep(d)
		return
	}
	for end := a.Now().Add(d); !a.stopping() && a.Now().Before(end); {
		a.Sleep(min(stopEvery, end.Sub(a.Now())))
	}
}

// Run runs the drain and reports it. A cancelled ctx would cut a move in two:
// what ends a drain is Stop.
func (a *Action) Run(ctx context.Context) Report {
	a.said, a.noted, a.seen, a.unread = map[string]string{}, map[string]string{}, map[termhost.TermID]bool{}, map[string]int{}
	rep := a.run(ctx)
	rep.Project, rep.Build, rep.Results = a.Project, a.Build, append([]Result{}, a.results...)
	a.Record.End(rep)
	return rep
}

func (a *Action) run(ctx context.Context) (rep Report) {
	agents := map[string]bool{}
	end := func(code int, summary string) Report {
		return Report{Agents: len(agents), Exit: code, Summary: summary}
	}
	stopped := func(summary string) Report {
		r := end(Skipped, "stopped: "+summary)
		r.stopped = true
		return r
	}
	broken := func(err error) Report {
		r := end(1, "holder drain: "+err.Error())
		if a.WayOut != nil {
			r.Help = a.WayOut(err)
		}
		return r
	}
	passed := false // Once's one pass is over: what is left is a look
	for {
		builds, err := inventory(ctx, a.Deps)
		if err == nil && a.Build != "" && !slices.Contains(builds, a.Build) {
			err = fmt.Errorf("the holder of the current build %s does not answer; nothing is done", a.Build)
		}
		var olds []termhost.Term
		if err == nil {
			if olds, err = oldTerms(ctx, a.Deps); err != nil {
				err = fmt.Errorf("the holders: %w", err)
			}
		}
		names, terms := []string(nil), map[string][]termhost.Term(nil)
		if err == nil {
			names, terms = byAgent(ctx, a.Deps, olds)
			// one that left the old build by another way is skipped no more
			a.results = slices.DeleteFunc(a.results, func(r Result) bool { return r.Outcome == "skipped" && !slices.Contains(names, r.Agent) })
			a.noteAll(names)
		}
		switch {
		case a.stopping() && err != nil:
			return stopped(fmt.Sprintf("%d moved, how many keep their old terminal is unknown: %v", a.moves(), err))
		case a.stopping() && len(names) > 0:
			return stopped(fmt.Sprintf("%d moved, %d keep their old terminal", a.moves(), len(names)))
		case err != nil:
			return broken(err)
		case len(names) == 0:
			if err := a.GC(); err != nil {
				return end(1, "holder drain: drained, but the gc failed: "+err.Error())
			}
			if n := a.moves(); n > 0 {
				_, _ = a.Bus.AppendEvent(ctx, bus.TermEvent{Kind: bus.EventHolderDrained, By: By, Detail: fmt.Sprintf("%d agent(s) moved", n)})
			}
			return end(0, fmt.Sprintf("holder drain: %d moved, nothing left on an older build", a.moves()))
		case passed: // it appeared since: another run's
			return end(1, fmt.Sprintf("holder drain: %d terminal(s) still on an old build; run it again", len(olds)))
		}
		for _, n := range names {
			agents[n] = true
		}
		if slices.ContainsFunc(olds, func(t termhost.Term) bool { return !a.seen[t.ID] }) {
			for _, t := range olds { // the first look: the CPU samples the next one compares
				lctx, cancel := context.WithTimeout(ctx, lookWait)
				a.Inspect(lctx, t)
				cancel()
				a.seen[t.ID] = true
			}
			a.wait(a.Window)
		}

		var waiting, left []sight
		for _, n := range names {
			if a.stopping() {
				break
			}
			t := terms[n][0]
			r := Result{Agent: n, From: t.Build, Extra: len(terms[n]) - 1}
			s, err := a.look(ctx, t)
			var m done
			if err == nil && s.free(a.Deps) {
				m, err = a.move(ctx, s)
			}
			var skip errSkip
			switch {
			case errors.As(err, &skip):
				s.skip = skip
			case err != nil:
				f := failure{err: err}
				_ = errors.As(err, &f)
				r.Outcome, r.Kind, r.Reason, r.Next, r.Command = "failed", KindFailed, err.Error(), "holder drain stopped here: read the reason", f.command
				a.put(r)
				a.tell(Line{Role: n, State: StateFailed, Text: "failed: " + f.err.Error()}, f.next())
				rep := broken(err)
				rep.Summary = "holder drain stopped at " + n
				return rep
			case s.free(a.Deps):
				r.Outcome, r.Kind, r.Reason, r.Retried = "moved", KindMoved, m.reason(a.Project, n), m.retried
				a.put(a.withExtra(r))
				continue
			}
			if a.stopping() {
				break
			}
			a.put(a.withExtra(a.skipped(r, s)))
			if a.waits(s) && !a.Once {
				a.sayWaiting(s)
				waiting = append(waiting, s)
				continue
			}
			left = append(left, s)
			if s.skip.why != "" {
				a.tell(Line{Role: n, State: StateLeft, Kind: s.skip.kind, Text: "left: " + s.skip.why}, "; "+s.skip.next)
			}
		}
		if !a.stopping() {
			a.sayWork(waiting)
		}
		// Those that only the person's yes moves.
		ask := slices.DeleteFunc(slices.Clone(left), func(s sight) bool { return s.skip.why != "" })
		leave := func(then string) Report {
			for _, s := range ask {
				a.tell(Line{Role: s.term.Name, State: StateLeft, Kind: s.kind(), Text: "left: " + s.obstacles(), Term: string(s.term.ID),
					UnknownBackground: s.unread != "", NewConversation: s.lost}, "")
			}
			rep := end(Skipped, a.leftSummary(names, terms, len(waiting)+len(left), then))
			if len(ask) > 0 {
				rep.Command = a.command(ask...)
				if !a.Once { // its table says it
					a.print("to move those that need your yes: " + rep.Command)
				}
			}
			return rep
		}
		switch {
		case a.stopping():
		case a.Once && len(waiting)+len(left) == 0:
			// Drained only if every holder still answers and none holds an old
			// terminal now: the next look tells, and moves nobody.
			passed = true
		case a.Once:
			return leave("; run it again later")
		case len(waiting) > 0:
			for _, s := range ask {
				a.tell(s.forTheEnd(), "")
			}
			a.wait(a.Window)
		case len(left) > 0:
			if a.agreed(ask) || a.stopping() {
				continue
			}
			return leave("")
		}
	}
}

// moves is how many agents moved.
func (a *Action) moves() (n int) {
	for _, r := range a.results {
		if r.Outcome == "moved" {
			n++
		}
	}
	return n
}

// put records r in place of its agent's earlier result.
func (a *Action) put(r Result) {
	if i := slices.IndexFunc(a.results, func(x Result) bool { return x.Agent == r.Agent }); i >= 0 {
		a.results[i] = r
		return
	}
	a.results = append(a.results, r)
}

// reason is the move in the report's words.
func (m done) reason(project, role string) string {
	return m.text() + m.next(project, role) + ", to the current build; its old terminal is closed"
}

// skipped is r for an agent not moved, as s saw it.
func (a *Action) skipped(r Result, s sight) Result {
	r.Outcome, r.Kind, r.Reason, r.Next = "skipped", s.skip.kind, s.skip.why, s.skip.next
	if s.skip.why != "" {
		return r
	}
	r.Kind, r.Reason, r.Command = s.kind(), LostConversation, a.command(s)
	r.Next = "run " + r.Command
	if s.unread != "" {
		r.Next = "look at its terminal, then " + r.Next
		if r.Reason = s.unread; s.lost {
			r.Reason += "; " + LostConversation
		}
	}
	return r
}

// withExtra is r with the other old terminals under its agent's name, which
// hold no agent.
func (a *Action) withExtra(r Result) Result {
	if r.Extra > 0 {
		r.Reason += fmt.Sprintf("; %d more old terminal under its name holds no agent", r.Extra)
		if r.Kind != KindOther { // its own next step says so
			r.Next = strings.TrimPrefix(r.Next+"; close that terminal by hand: it is never moved", "; ")
		}
	}
	return r
}

func (a *Action) leftSummary(names []string, terms map[string][]termhost.Term, left int, then string) string {
	s := fmt.Sprintf("holder drain: %d moved, %d left on an older build%s", a.moves(), left, then)
	for _, n := range names { // the strays, named: closed by hand, never by the drain
		if e := len(terms[n]) - 1; e > 0 {
			s += fmt.Sprintf("; %d old terminal under %s's name holds no agent: close it by hand", e, n)
		}
	}
	return s
}

// waits: waiting may free s's agent.
func (a *Action) waits(s sight) bool {
	if s.skip.kind != KindUnreadable {
		delete(a.unread, s.term.Name)
		return slices.Contains([]string{KindWorking, KindPerson, KindDraft, KindBackground, KindBusy}, s.skip.kind)
	}
	a.unread[s.term.Name]++
	return a.unread[s.term.Name] < unreadLooks
}

// command is what moves the agents of ss, each in the terminal it was seen in:
// one flag for each thing a yes covers, an agent with both in both.
func (a *Action) command(ss ...sight) string {
	ls := make([]Line, 0, len(ss))
	for _, s := range ss {
		ls = append(ls, Line{Role: s.term.Name, Term: string(s.term.ID), UnknownBackground: s.unread != "", NewConversation: s.lost})
	}
	cmd := "agentbus holder drain " + a.Project
	if a.IgnoreBackground {
		cmd += " --ignore-background"
	}
	if yes := YesArgs(ls); len(yes) > 0 {
		cmd += " " + strings.Join(yes, " ")
	}
	return cmd
}

// agreed asks the last question, once per drain and only with somebody to
// answer: the agents that only a yes frees, each with what is true of it. A yes
// covers exactly that, for the terminals listed. Enter, the end of input and a
// stop are no.
func (a *Action) agreed(ask []sight) bool {
	if len(ask) == 0 || a.In == nil || a.Out == nil || a.asked {
		return false
	}
	a.asked = true
	for _, s := range ask {
		a.print(s.term.Name + ": " + s.obstacles())
		l := s.forTheEnd()
		a.note(l, ages.ReplaceAllString(l.Text, ""))
	}
	if a.Flush != nil {
		a.Flush()
	}
	fmt.Fprint(a.Out, "Move them too? y/N ")
	a.Record.add(Line{State: StateAsking})
	defer a.Record.add(Line{State: StateAnswered})
	type line struct {
		s   string
		err error
	}
	answer := make(chan line, 1)
	go func() { s, err := bufio.NewReader(a.In).ReadString('\n'); answer <- line{s, err} }()
	select {
	case <-a.Stop:
		a.print("")
		return false
	case l := <-answer:
		if l.err != nil { // no Enter: the end of input leaves the cursor on the question
			a.print("")
			return false
		}
		if s := strings.ToLower(strings.TrimSpace(l.s)); s != "y" && s != "yes" {
			return false
		}
	}
	background, conversation := map[string]termhost.TermID{}, map[string]termhost.TermID{}
	for role, id := range a.UnknownBackground {
		background[role] = id
	}
	for role, id := range a.NewConversation {
		conversation[role] = id
	}
	for _, s := range ask {
		if s.unread != "" {
			background[s.term.Name] = s.term.ID
		}
		if s.lost {
			conversation[s.term.Name] = s.term.ID
		}
	}
	a.UnknownBackground, a.NewConversation = background, conversation
	return true
}
