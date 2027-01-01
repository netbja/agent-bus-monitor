package dispatch

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/health"
	"github.com/netbja/agent-bus-monitor/internal/textfmt"
	"github.com/netbja/agent-bus-monitor/termhost"
)

// Auto-pop (spec docs/superpowers/specs/2026-12-08-auto-pop-design.md, step 2): a pop role of
// the team with no live terminal and work addressed to it is started by the
// dispatcher, the same act as `agentbus pop`: the role's own launcher, on the
// profile its record or the manifest names, never one an entry names. One
// fenced begin (bus.BeginAutoPop) reads the person's hold, the role's
// auto_pop, the live limit and the budget; the start and its proof run beside
// the loop, and the wake line follows through Decide once the role
// registered. Nothing in an entry decides it but its id and type.

// AutoPopConfig is the rule's wiring; off unless Team, Live and Start are
// set and LiveMax is positive (dispatch.auto_pop_live_max 0 turns it off).
type AutoPopConfig struct {
	// Team is the pop roles of this project's team, from the installed
	// manifest: a role not in it (a boot role, a role of no manifest) is
	// never started by this rule.
	Team func(ctx context.Context) (map[string]AutoPopRole, error)
	// Live is the holder's terminal list: each role's live terminals, by
	// id. Not {p}:agents, which agents write.
	Live func(ctx context.Context) (map[string][]string, error)
	// Start starts role on the holder (resume session when not ""), calling
	// fence right before the start.
	Start   func(ctx context.Context, role, profile, session string, fence func() error) error
	LiveMax int // dispatch.auto_pop_live_max
	// The proof: ProofTries reads of the snapshots, ProofEvery apart (60 and
	// a second when zero); ProcStart, when set, checks the new pid is alive.
	ProofTries int
	ProofEvery time.Duration
	ProcStart  func(pid int) (uint64, error)
	// Retry spaces a role's next try after a decline or a failure (a minute
	// when zero): the begin is not run, nor the record rewritten, every pass.
	Retry time.Duration
	// GateStarts (no-silent-wait S2, §6 D1) are the dispatcher-retired pops
	// owing an old open gate, from the gate-owed check's last pass (memory,
	// no read); nil: none. The loop re-reads each gate before it acts.
	GateStarts func() map[string]health.GateStart
}

// AutoPopRole is one pop role of the team: its auto_pop and
// auto_pop_on_approve (rolecfg), and what a start uses: the profile (the
// role's recorded one, else the manifest's) and its provider, for the quota
// hold; Session, the verified session a registered role is resumed on.
type AutoPopRole struct {
	AutoPop   string
	OnApprove bool
	Profile   string
	Provider  string
	Session   string
}

func (c AutoPopConfig) on() bool {
	return c.Team != nil && c.Live != nil && c.Start != nil && c.LiveMax > 0
}

func (c AutoPopConfig) retry() time.Duration {
	if c.Retry > 0 {
		return c.Retry
	}
	return time.Minute
}

func (c AutoPopConfig) proofTries() int {
	if c.ProofTries > 0 {
		return c.ProofTries
	}
	return 60
}

func (c AutoPopConfig) proofEvery() time.Duration {
	if c.ProofEvery > 0 {
		return c.ProofEvery
	}
	return time.Second
}

// autoPopTrigger is the oldest owed entry that may start the role (§3):
// after its last end (an older one was the previous episode's), of a type
// that asks something of it. An approve verdict starts only a role with
// auto_pop_on_approve; an entry whose body was trimmed has no type, and
// starts nothing.
func autoPopTrigger(o bus.Obligation, lastEnd string, onApprove bool) (bus.OwedEntry, bool) {
	for _, e := range o.Owed {
		if AutoPopStarts(e, lastEnd, onApprove) {
			return e, true
		}
	}
	return bus.OwedEntry{}, false
}

// AutoPopStarts reports whether owed entry e may start its role (autoPopTrigger).
func AutoPopStarts(e bus.OwedEntry, lastEnd string, onApprove bool) bool {
	if lastEnd != "" && !idAfter(e.ID, lastEnd) {
		return false
	}
	switch e.Type {
	case bus.CmdDirective, bus.CmdChallenge, bus.CmdReply:
		return true
	case bus.CmdVerdict:
		return e.Decision != "approve" || onApprove
	}
	return false
}

// autoPopTeam is this pass's team, read once (nil when off or unreadable:
// nothing is started then).
func (l *loop) autoPopTeam(ctx context.Context) map[string]AutoPopRole {
	if !l.cfg.AutoPop.on() {
		return nil
	}
	if !l.ap.teamRead {
		l.ap.teamRead = true
		team, err := l.cfg.AutoPop.Team(ctx)
		if err != nil {
			l.logOnce("auto-pop-team", map[string]any{"op": "auto-pop team", "error": err.Error()})
			team = nil
		}
		l.ap.team = team
	}
	return l.ap.team
}

// autoPopInput fills the step's auto-pop facts: Retired widened to a role
// whose last ledger entry is a failed auto-pop (still not running: rule 6
// stays quiet), and, for a role the begin could start, the rule and its
// trigger. A role whose auto_pop is not "any", or whose last try was refused
// or failed and waits its retry, is judged by rules 3-7 as before: its gone
// pane still escalates (foureyes r1 F1).
func (l *loop) autoPopInput(ctx context.Context, s *step) error {
	r, ok := l.autoPopTeam(ctx)[s.agent]
	if !ok || r.AutoPop != "any" {
		return nil
	}
	if s.snap == nil && !s.x.Retired {
		evs, err := l.b.SwapLog(ctx, s.agent, 0)
		if err != nil {
			return err
		}
		for _, e := range evs {
			if e.Record() {
				continue
			}
			s.x.Retired = e.Kind == bus.SwapKindAutoPop && e.Event == bus.SwapFailed
			break
		}
	}
	l.apMu.Lock()
	waits := time.Now().Before(l.ap.next[s.agent])
	l.apMu.Unlock()
	if waits {
		return nil
	}
	st, err := l.b.AutoPop(ctx, s.agent)
	if err != nil { // a corrupt record: the begin would refuse it too; master resets it
		l.logOnce("auto-pop:"+s.agent, map[string]any{"agent": s.agent, "op": "auto-pop record", "error": err.Error()})
		return nil
	}
	s.x.AutoPop = true
	if e, ok := autoPopTrigger(s.o, st.LastEnd, r.OnApprove); ok {
		s.x.Trigger, s.trigger = e.ID, e
		return nil
	}
	if g, ok := l.ap.gates[s.agent]; ok && s.snap == nil && s.x.Retired {
		// the check's pass may be a minute old: the gate must still be open
		gates, err := l.b.OpenChallenges(ctx, s.agent)
		if err != nil {
			return err
		}
		if _, open := gates[g.Ref]; open {
			s.x.Trigger, s.x.GateTrigger = g.ChallengeID, true
			s.trigger = bus.OwedEntry{ID: g.ChallengeID, Type: bus.CmdChallenge, From: g.Author}
		}
	}
	return nil
}

// autoPopState is the loop's own: the pass's team, the starts in flight and
// each role's next try (local clock: a throttle, never persisted).
type autoPopState struct {
	team     map[string]AutoPopRole
	teamRead bool
	gates    map[string]health.GateStart // this pass's GateStarts
	running  map[string]bool
	next     map[string]time.Time
}

func (l *loop) apLater(role string) {
	l.apMu.Lock()
	defer l.apMu.Unlock()
	if l.ap.next == nil {
		l.ap.next = map[string]time.Time{}
	}
	l.ap.next[role] = time.Now().Add(l.cfg.AutoPop.retry())
}

// autoPop is ActStart: the holds the begin cannot read (the quota and the
// holder), the fenced begin, then the start and its proof beside the loop.
func (l *loop) autoPop(ctx context.Context, s *step, d Decision) error {
	role, c := s.agent, l.cfg.AutoPop
	l.apMu.Lock()
	busy := l.ap.running[role] || time.Now().Before(l.ap.next[role])
	l.apMu.Unlock()
	if busy {
		return nil
	}
	l.logDecision(s, d)
	r := l.autoPopTeam(ctx)[role]
	trig, waiting := s.trigger, int(s.o.Size())
	decline := func(reason string) error {
		l.apLater(role)
		l.logOnce("auto-pop:"+role, map[string]any{"agent": role, "action": "auto-pop-declined", "reason": reason})
		return l.b.AutoPopDecline(ctx, l.token, role, reason, trig.ID, waiting)
	}
	if !bus.ValidName(r.Profile) {
		return decline("no profile to start it on: master starts it")
	}
	if r.Provider != "" {
		marks, err := l.b.QuotaMarks(ctx)
		if err != nil {
			return err
		}
		if l.quota.held[r.Provider] || marks["hold:"+r.Provider] != "" {
			return decline("quota hold: " + r.Provider)
		}
	}
	live, err := c.Live(ctx)
	if err != nil {
		return decline("the holder does not answer")
	}
	if len(live[role]) > 0 {
		return decline("a terminal of it still runs")
	}
	// The pop roles the holder lists live; the begin adds the starts still
	// pending in {p}:autopop, any dispatcher's, whose terminal is not listed
	// yet (reviewer-codex r3, r4).
	team, running := l.autoPopTeam(ctx), []string{}
	for name, terms := range live {
		if _, pop := team[name]; pop && len(terms) > 0 {
			running = append(running, name)
		}
	}
	sort.Strings(running)
	session := ""
	if s.snap != nil { // registered, its pane gone: resumed (§2); a retired role starts fresh
		session = r.Session
	}
	nonce := randomHex(8)
	err = l.b.BeginAutoPop(ctx, l.token, nonce, bus.AutoPopBegin{Role: role, Profile: r.Profile, AutoPop: r.AutoPop, Live: running,
		LiveMax: c.LiveMax, TriggerID: trig.ID, TriggerType: trig.Type, Sender: trig.From, Waiting: waiting})
	if errors.Is(err, bus.ErrAutoPopDeclined) {
		l.apLater(role)
		l.logOnce("auto-pop:"+role, map[string]any{"agent": role, "action": "auto-pop-declined", "reason": err.Error()})
		return nil
	}
	if err != nil {
		if errors.Is(err, bus.ErrNotHolder) || ctx.Err() != nil {
			return err
		}
		// Refused, not declined (undelivered-role R1): recorded and tried again
		// after the usual minute, so the pass goes on to the other agents.
		if rerr := decline("the start was refused: " + textfmt.OneLine(err.Error())); rerr != nil {
			return fmt.Errorf("the start of %s was refused: %w; its record was refused too: %w", role, err, rerr)
		}
		return nil
	}
	l.apMu.Lock()
	if l.ap.running == nil {
		l.ap.running = map[string]bool{}
	}
	l.ap.running[role] = true
	l.apMu.Unlock()
	l.log(map[string]any{"agent": role, "action": "auto-pop", "profile": r.Profile, "trigger": trig.ID, "type": trig.Type})
	var old *bus.AgentSnapshot
	if s.snap != nil {
		o := *s.snap
		old = &o
	}
	l.bg.Add(1)
	go l.autoPopRun(ctx, role, r.Profile, session, nonce, trig, old)
	return nil
}

// autoPopRun starts the role, proves it, ends the auto-pop and tells master
// without a wake which entry it was for (§7.5).
func (l *loop) autoPopRun(ctx context.Context, role, profile, session, nonce string, trig bus.OwedEntry, old *bus.AgentSnapshot) {
	defer l.bg.Done()
	defer func() {
		l.apMu.Lock()
		delete(l.ap.running, role)
		l.apMu.Unlock()
	}()
	c := l.cfg.AutoPop
	fence := func() error {
		held, err := l.b.HoldsDispatch(ctx, l.token)
		if err != nil {
			return err
		}
		if !held {
			return ErrLeaseLost
		}
		return nil
	}
	err := c.Start(ctx, role, profile, session, fence)
	if termhost.NotStarted(err) { // it runs already, or a holder gives no answer: no failure, no proof to wait for
		l.apLater(role)
		ectx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		if err := l.b.RefuseAutoPop(ectx, l.token, role, nonce, err.Error()); err != nil {
			l.logError(role, "auto-pop end", err)
		}
		l.log(map[string]any{"agent": role, "action": "auto-pop-declined", "trigger": trig.ID, "reason": err.Error()})
		return
	}
	proved := l.autoPopProve(ctx, role, old)
	reason := ""
	if !proved {
		reason = fmt.Sprintf("no new process of it registered after %d reads", c.proofTries())
		if err != nil {
			reason = "its start failed: " + err.Error() + "; no proof"
		}
		l.apLater(role)
	}
	ectx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if err := l.b.EndAutoPop(ectx, l.token, role, nonce, proved, reason); err != nil {
		l.logError(role, "auto-pop end", err)
	}
	sender := trig.From
	if !bus.ValidName(sender) {
		sender = "unknown"
	}
	about := fmt.Sprintf("for %s (%s, from %s, unverified)", trig.ID, trig.Type, sender)
	text := "auto-pop: " + role + " started " + about + "."
	action := "auto-pop-started"
	if !proved {
		text = "auto-pop: " + role + " did not start " + about + ": " + textfmt.OneLine(reason) + "."
		action = "auto-pop-failed"
	}
	if _, err := l.b.FencedCmdOnce(ectx, l.token, "autopop:"+role, nonce, dispatchFrom, l.cfg.EscalateTo, bus.CmdDirective, text, true); err != nil {
		l.logError(role, "auto-pop notice", err)
	}
	l.log(map[string]any{"agent": role, "action": action, "trigger": trig.ID, "reason": reason})
}

// autoPopProve reads the snapshots until role runs a verified process that
// is not old's (another pid, start or terminal), alive when ProcStart can
// tell.
func (l *loop) autoPopProve(ctx context.Context, role string, old *bus.AgentSnapshot) bool {
	c := l.cfg.AutoPop
	for i := 0; i < c.proofTries(); i++ {
		if i > 0 {
			select {
			case <-ctx.Done():
				return false
			case <-time.After(c.proofEvery()):
			}
		}
		snaps, err := l.b.Agents(ctx)
		if err != nil {
			continue
		}
		s, ok := snaps[role]
		if !ok || s.PID == 0 || s.Pane == "" {
			continue
		}
		if old != nil && s.PID == old.PID && s.PIDStart == old.PIDStart && s.Pane == old.Pane {
			continue
		}
		if c.ProcStart != nil {
			if start, err := c.ProcStart(s.PID); err != nil || start != s.PIDStart {
				continue
			}
		}
		return true
	}
	return false
}

// autoPopRegisteredPass resets the failure stop of a pop role seen
// registered, verified, in a terminal the holder lists live for it (§3.3: a
// start by hand that worked). The registration's own terminal: a start hung
// at a login runs live under the role's name while the old snapshot names
// the gone pane, and resets nothing (foureyes r1 F2).
func (l *loop) autoPopRegisteredPass(ctx context.Context, snaps map[string]bus.AgentSnapshot) error {
	team := l.autoPopTeam(ctx)
	var live map[string][]string
	for role, s := range snaps {
		if _, pop := team[role]; !pop || s.PID == 0 {
			continue
		}
		st, err := l.b.AutoPop(ctx, role)
		if err != nil || st.Fails == 0 {
			continue
		}
		if live == nil {
			if live, err = l.cfg.AutoPop.Live(ctx); err != nil {
				return nil // unknown: the stop stands
			}
		}
		if slices.ContainsFunc(live[role], func(id string) bool { return sameTerm(id, s.Pane) }) {
			if err := l.b.AutoPopRegistered(ctx, l.token, role); err != nil {
				return err
			}
			l.log(map[string]any{"agent": role, "action": "auto-pop-reset", "reason": "registered in its live terminal " + s.Pane})
		}
	}
	return nil
}

// autoPopEnded records how far a pop the dispatcher just ended had read
// (§3 loop 1): an entry up to there was its episode's.
func (l *loop) autoPopEnded(ctx context.Context, role string) error {
	o, err := l.b.Obligation(ctx, role, l.cfg.Horizon)
	if err != nil {
		return err
	}
	if o.LastDelivered == "" || o.LastDelivered == "0-0" {
		return nil
	}
	return l.b.AutoPopEnded(ctx, l.token, role, o.LastDelivered)
}

// sameTerm: the holder's terminal id ("<build key>/<terminal>") names the
// terminal a snapshot registered from (its bare AGENTBUS_TERM_ID), as
// retire matches them; the role name already narrows a bare id repeated
// under two builds (foureyes r2).
func sameTerm(id, pane string) bool {
	return pane != "" && (id == pane || strings.HasSuffix(id, "/"+pane))
}
