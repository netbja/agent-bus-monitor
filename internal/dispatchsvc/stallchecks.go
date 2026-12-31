package dispatchsvc

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sort"
	"strconv"
	"sync"
	"time"

	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/config"
	"github.com/netbja/agent-bus-monitor/dispatch"
	"github.com/netbja/agent-bus-monitor/health"
	"github.com/netbja/agent-bus-monitor/mission"
	"github.com/netbja/agent-bus-monitor/plan"
)

// The stall guard's readers (spec docs/superpowers/specs/2026-11-01-stall-guard-design.md,
// Data paths): each check reads what it judges from and hands it to the pure
// evaluator in health/stall.go. A read that fails is a fixed phrase, read as
// unknown, never ok and never a stall.

// stallSettings are the three thresholds, read once per pass (0 = off).
type stallSettings struct{ stall, clear, quiet, turnStale, idle time.Duration }

func readStallSettings(getenv func(string) string) stallSettings {
	r := config.Machine(getenv)
	return stallSettings{r.Duration("dispatch.stall_after"), r.Duration("dispatch.clear_stall_after"), r.Duration("dispatch.quiet_after"),
		r.Duration("dispatch.turn_stale_after"), r.Duration("dispatch.idle_after")}
}

// stallReader holds what the checks keep between passes: the verdict ledger,
// read forward (spec: one full read at start, then only new entries).
type stallReader struct {
	b      *bus.Bus
	getenv func(string) string
	clear  dispatch.ClearConfig
	master *string // the dispatcher's escalation target, set once its flags are read
	now    func() time.Time
	// redisNow is the broker's clock (idle-master judges Redis times by it,
	// spec 2026-11-15-master-idle-design.md §5); nil reads bus.ServerTime.
	redisNow func(context.Context) (time.Time, error)

	mu       sync.Mutex
	verdicts []bus.Verdict
	lastID   string
	// firstFail is the stall episode's first since (Redis ms): an unknown
	// blip gives the next fail a new since, and the second-tier clock must
	// not restart with it (foureyes). Memory only: a restart can make the
	// notice later, never earlier.
	firstFail int64
	// lastClear and lastQuiet are the inputs clear-stall and quiet-agent last
	// judged, for the wakes the health loop asks for right after storing them.
	lastClear  *health.ClearStallInput
	lastQuiet  *health.QuietAgentInput
	lastReview *health.ReviewQueueInput
	// lastGate is gate-owed's last judged input (no-silent-wait S2): its acts
	// and the dispatch loop's auto-pop starts (gateStarts) read it.
	lastGate *health.GateOwedInput
	// autoPop is each pop role's auto_pop (the installed manifest); nil or
	// failing: no role reads as auto_pop any, so a gate starts nothing.
	autoPop func(context.Context) (map[string]string, error)
	// lastWaiting is pop-waiting's last judged input; popTeam and popLive are
	// where it reads the team and the holder's list.
	lastWaiting *popWaitingRead
	popTeam     func(context.Context) (popTeam, error)
	popLive     func(context.Context) (map[string]bool, error)
	// lastBuild is service-build's last judged input; oldServices reads it.
	lastBuild   *health.ServiceBuildInput
	oldServices OldServices
	lastIdle    *health.IdleImplementerInput
	lastStale   *health.PlanStaleInput
	lastMaster  *health.IdleMasterInput
	lastAnswer  *health.PersonUnansweredInput
	// liveTerms are the agents with a live terminal on the project's holder
	// (person-unanswered's "no terminal"); nil, or a nil map: not read.
	liveTerms func(context.Context) map[string]bool
	// planGit reads the repository (plan-stale's tags); nil: the service's
	// working directory, read-only.
	planGit func(ctx context.Context, args ...string) (string, error)
	// implementers are the roles with the implement skill (idle-implementer);
	// nil reads them from the role manifest.
	implementers func() ([]string, error)
}

func newStallReader(b *bus.Bus, getenv func(string) string, clear dispatch.ClearConfig, master *string) *stallReader {
	return &stallReader{b: b, getenv: getenv, clear: clear, master: master, now: time.Now}
}

func (s *stallReader) escalateTo() string {
	if s.master == nil || *s.master == "" {
		return "master"
	}
	return *s.master
}

func sortStrings(lists ...[]string) {
	for _, l := range lists {
		sort.Strings(l)
	}
}

// holds are the {p}:quota marks as the stall checks read them: an agent is
// held by its provider's quota hold or by its own login hold (login-updates
// r9 §3.6), both excused alike.
type holds map[string]string

// of is why agent, on provider, is held: bus.HeldQuota, bus.HeldLogin or "".
func (h holds) of(agent, provider string) string { return bus.HeldReason(h, agent, provider) }

// heldProviders are the holds the dispatcher wrote ({p}:quota hold:<p> and
// hold-login:<agent>).
func (s *stallReader) heldProviders(ctx context.Context) (holds, error) {
	marks, err := s.b.QuotaMarks(ctx)
	if err != nil {
		return nil, err
	}
	return holds(marks), nil
}

func dormantAt(snap bus.AgentSnapshot, now time.Time) bool {
	return now.Sub(time.UnixMilli(snap.TS)) > bus.DormantAfter
}

// clearStall reads the valid hand-offs and the clear pass's last decisions.
func (s *stallReader) clearStall(ctx context.Context) (health.Outcome, error) {
	in := health.ClearStallInput{Now: s.now(), After: readStallSettings(s.getenv).clear, AutoClear: s.clear.On}
	defer s.keep(func() { s.lastClear = &in }) // every return, an off or failed read included: never a stale wake
	if in.After <= 0 {
		return health.EvaluateClearStall(in), nil
	}
	recs, err := s.b.Handoffs(ctx)
	if err != nil {
		in.ReadErr = "hand-offs unavailable"
		return health.EvaluateClearStall(in), nil
	}
	snaps, err := s.b.Agents(ctx)
	if err != nil {
		in.ReadErr = "agents unavailable"
		return health.EvaluateClearStall(in), nil
	}
	// no-silent-wait S1: a record under a clear reservation for its session
	// is the clear pass's (proveClear's ladder), the test handoffPass makes.
	marks, err := s.b.QuotaMarks(ctx)
	if err != nil {
		in.ReadErr = "clear reservations unavailable"
		return health.EvaluateClearStall(in), nil
	}
	for a, rec := range recs {
		if c, ok := bus.ParseClearMark(marks[bus.ClearMark(a)]); ok && c.Session == rec.Session {
			continue
		}
		snap, ok := snaps[a]
		void, _ := rec.VoidFor(snap, ok)
		in.Handoffs = append(in.Handoffs, health.ClearHandoff{Agent: a, At: time.UnixMilli(rec.At), Void: void,
			Decision: s.clear.Decisions.Last(a), Report: rec.Report})
	}
	return health.EvaluateClearStall(in), nil
}

// quietAgent reads the retained cmd history, each agent's cursor and its
// writes on status, report and cmd.
func (s *stallReader) quietAgent(ctx context.Context) (health.Outcome, error) {
	now := s.now()
	in := health.QuietAgentInput{Now: now, After: readStallSettings(s.getenv).quiet, Master: s.escalateTo()}
	defer s.keep(func() { s.lastQuiet = &in })
	if in.After <= 0 {
		return health.EvaluateQuietAgent(in), nil
	}
	fail := func(phrase string) (health.Outcome, error) {
		in.ReadErr = phrase
		return health.EvaluateQuietAgent(in), nil
	}
	snaps, err := s.b.Agents(ctx)
	if err != nil {
		return fail("agents unavailable")
	}
	held, err := s.heldProviders(ctx)
	if err != nil {
		return fail("quota holds unavailable")
	}
	obs, err := s.b.Observed(ctx)
	if err != nil {
		return fail("observations unavailable")
	}
	cmds, _, err := s.b.Recent(ctx, []string{"cmd"}, 2000)
	if err != nil {
		return fail("cmd history unavailable")
	}
	reports, _, err := s.b.Recent(ctx, []string{"report"}, 2000)
	if err != nil {
		return fail("report history unavailable")
	}
	if len(cmds) > 0 {
		in.OldestRetained = cmds[0].ID
	}
	lastWrite := map[string]string{}
	wrote := func(agent, id string) {
		if cur, ok := lastWrite[agent]; !ok || health.StreamIDLess(cur, id) {
			lastWrite[agent] = id
		}
	}
	for _, e := range cmds {
		wrote(e.From, e.ID)
		in.Cmds = append(in.Cmds, health.QuietCmd{ID: e.ID, From: e.From, Target: e.Target, Type: e.Type,
			NoWake: e.NoWake, Human: e.Human, Expired: e.ExpiresAt > 0 && e.ExpiresAt <= now.UnixMilli()})
	}
	for _, e := range reports {
		wrote(e.Agent, e.ID)
	}
	for name, snap := range snaps {
		wrote(name, fmt.Sprintf("%d-0", snap.DeclaredTS())) // the status entry's millisecond; a turn flip is no write
		o, err := s.b.Obligation(ctx, name, bus.DefaultHorizon)
		if err != nil { // a cursor not read is never "not read yet" (foureyes)
			return fail("delivery cursors unavailable")
		}
		a := health.QuietAgent{Name: name, State: snap.State, Held: held.of(name, snap.Provider) != "", Dormant: dormantAt(snap, now),
			LastDelivered: o.LastDelivered, Pending: o.PendingIDs, LastWrite: lastWrite[name]}
		if ob, ok := obs[name]; ok && ob.Fresh(now.UnixMilli()) && ob.Busy {
			a.Pane = health.PaneBusy
		}
		in.Agents = append(in.Agents, a)
	}
	return health.EvaluateQuietAgent(in), nil
}

// readVerdicts brings the ledger copy up to date, reading only new entries.
func (s *stallReader) readVerdicts(ctx context.Context) (map[string][]bus.Verdict, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for {
		vs, err := s.b.VerdictsAfter(ctx, s.lastID, 500)
		if err != nil {
			return nil, err
		}
		s.verdicts = append(s.verdicts, vs...)
		if len(vs) > 0 {
			s.lastID = vs[len(vs)-1].ID
		}
		if len(vs) < 500 {
			return plan.BySubject(s.verdicts, nil), nil
		}
	}
}

// teamStall reads everything team-stall judges from.
func (s *stallReader) teamStall(ctx context.Context) (health.Outcome, error) {
	now := s.now()
	set := readStallSettings(s.getenv)
	in := health.TeamStallInput{Now: now, After: set.stall, QuietOff: set.quiet <= 0}
	if in.After <= 0 {
		return health.EvaluateTeamStall(in), nil
	}
	fail := func(phrase string) (health.Outcome, error) {
		in.ReadErr = phrase
		return health.EvaluateTeamStall(in), nil
	}
	tr, phrase := s.readTeam(ctx, now, set)
	if phrase != "" {
		return fail(phrase)
	}
	snaps, held, team := tr.snaps, tr.held, tr.team
	in.Agents, in.NoIdentities = tr.agents, tr.noIdentities
	if phrase, err := s.readOpenWork(ctx, team, &in.Open); err != nil {
		return fail(phrase)
	}
	if phrase := s.answerWaitsLive(ctx, &tr, ""); phrase != "" { // stale-waiting
		return fail(phrase)
	}
	in.Agents = tr.agents
	recs, err := s.b.Health(ctx)
	if err != nil {
		return fail("health records unavailable")
	}
	if rec, ok := recs["quiet-agent"]; ok {
		in.Quiet, in.QuietDetail = health.EffectiveStatus(rec, now.UnixMilli(), time.Minute), rec.Detail
	} else {
		in.Quiet = health.Unknown
	}
	act, ok, err := plan.Load(ctx, s.b)
	if err != nil {
		return fail("plan unavailable")
	}
	if ok {
		verdicts, err := s.readVerdicts(ctx)
		if err != nil {
			return fail("verdicts unavailable")
		}
		pin, errs := plan.ReadWithVerdicts(ctx, s.b, act.File, verdicts, true)
		if len(errs) > 0 {
			return fail("plan inputs unavailable")
		}
		in.PlanLoaded = true
		for _, r := range plan.Derive(act.File, pin) {
			switch {
			case r.State == plan.Waiting:
				in.PersonReady = append(in.PersonReady, r.Task.Title)
			case r.State == plan.Answered: // the person answered: master records it
				in.AgentReady = append(in.AgentReady, health.ReadyTask{ID: r.Task.ID, Title: r.Task.Title, Owner: "master"})
			case r.State == plan.Upcoming && r.Task.Owner != plan.Person && len(r.WaitingOn) == 0:
				t := health.ReadyTask{ID: r.Task.ID, Title: r.Task.Title, Owner: r.Task.Owner}
				if snap, ok := snaps[r.Task.Owner]; ok {
					switch held.of(r.Task.Owner, snap.Provider) {
					case bus.HeldQuota:
						t.OwnerHeld, t.Hold = true, snap.Provider+" held"
					case bus.HeldLogin:
						t.OwnerHeld, t.Hold = true, "login held"
					}
				}
				in.AgentReady = append(in.AgentReady, t)
			}
		}
	}
	run, err := s.b.Run(ctx) // run-budget §3: no stall while the run drains
	if err != nil {
		return fail("run unavailable")
	}
	in.RunDraining = run != nil && run.State == bus.RunDraining
	return health.EvaluateTeamStall(in), nil
}

// teamRead is the team as team-stall and review-queue read it.
type teamRead struct {
	snaps        map[string]bus.AgentSnapshot
	held         holds
	agents       []health.StallAgent
	team         map[string]bus.AgentSnapshot // the non-dormant agents
	noIdentities bool
}

// readTeam reads the agents, their panes and the quota holds; on a failed
// read it returns the phrase to report.
func (s *stallReader) readTeam(ctx context.Context, now time.Time, set stallSettings) (teamRead, string) {
	snaps, err := s.b.Agents(ctx)
	if err != nil {
		return teamRead{}, "agents unavailable"
	}
	obs, err := s.b.Observed(ctx)
	if err != nil {
		return teamRead{}, "observations unavailable"
	}
	held, err := s.heldProviders(ctx)
	if err != nil {
		return teamRead{}, "quota holds unavailable"
	}
	tr := teamRead{snaps: snaps, held: held, team: map[string]bus.AgentSnapshot{}, noIdentities: true}
	for name, snap := range snaps {
		if snap.PID > 0 {
			tr.noIdentities = false
		}
		var seen *bus.Observation
		if ob, ok := obs[name]; ok {
			seen = &ob
		}
		// A turn's working left stuck (no Stop) reads idle once the pane is
		// seen ready for turn_stale_after (bus.EffectiveState, auto-state).
		state, since := bus.EffectiveState(snap, seen, now.UnixMilli(), set.turnStale.Milliseconds())
		a := health.StallAgent{Name: name, State: state, DeclaredAt: time.UnixMilli(since), Dormant: dormantAt(snap, now)}
		if ob, ok := obs[name]; ok && ob.Fresh(now.UnixMilli()) {
			a.Pane = health.PaneIdle
			if ob.Busy {
				a.Pane = health.PaneBusy
			}
		}
		tr.agents = append(tr.agents, a)
		if !a.Dormant {
			tr.team[name] = snap
		}
	}
	return tr, ""
}

// readOpenWork fills open with what keeps the team out of a stall; on a
// failed read it returns the phrase to report.
func (s *stallReader) readOpenWork(ctx context.Context, team map[string]bus.AgentSnapshot, open *health.TeamOpenWork) (string, error) {
	board, err := s.b.Board(ctx)
	if err != nil {
		return "board unavailable", err
	}
	for _, e := range board {
		switch e.State {
		case "requested":
			open.Requests++
		case "accepted", "working":
			open.Accepted++ // an accepted task with a sleeping owner is open work (the person's answer)
		}
	}
	asks, err := s.b.Asks(ctx)
	if err != nil {
		return "asks unavailable", err
	}
	for _, a := range asks {
		if a.Open() > 0 {
			open.Asks++
		}
	}
	pause, err := s.b.Pause(ctx)
	if err != nil {
		return "pause unavailable", err
	}
	open.Paused = pause != nil
	swaps, err := s.b.SwapIntents(ctx)
	if err != nil {
		return "swap intents unavailable", err
	}
	for role := range swaps {
		open.Swapping = append(open.Swapping, role)
	}
	recs, err := s.b.Handoffs(ctx)
	if err != nil {
		return "hand-offs unavailable", err
	}
	for name, snap := range team {
		gates, err := s.b.OpenChallenges(ctx, name)
		if err != nil {
			return "gates unavailable", err
		}
		open.Gates += len(gates)
		o, err := s.b.Obligation(ctx, name, bus.DefaultHorizon)
		if err != nil {
			return "delivery cursors unavailable", err
		}
		if o.Wakes() {
			open.Obligations = append(open.Obligations, name)
		}
		if rec, ok := recs[name]; ok {
			if void, _ := rec.VoidFor(snap, true); !void {
				open.Handoffs = append(open.Handoffs, name)
			}
		}
		ms, err := mission.HeldBy(ctx, s.b, name)
		if err != nil {
			return "missions unavailable", err
		}
		if len(ms) > 0 {
			open.Missions = append(open.Missions, name)
		}
	}
	sortStrings(open.Swapping, open.Obligations, open.Handoffs, open.Missions)
	return "", nil
}

// stallNotify is the health loop's hook after each stored team-stall record
// (HealthConfig.StallNotify): while the fail lasts, the person is told once
// per episode, at once when master cannot act (dispatch.CannotAct, the
// escalation rule), else once the fail has lasted twice stall_after. The
// mark "stall" holds the episode (the record's since, Redis time), so
// {p}:quota keeps one field; it is deleted once the fail ends.
func (s *stallReader) stallNotify(ctx context.Context, token string, _ health.Record) error {
	recs, err := s.b.Health(ctx)
	if err != nil {
		return err
	}
	marks, err := s.b.QuotaMarks(ctx)
	if err != nil {
		return err
	}
	rec := recs["team-stall"]
	_, told := marks[stallMark]
	switch {
	case rec.Status == health.OK || rec.Status == health.Warn:
		s.setFirstFail(0)
		if told { // the stall is over: the next one is a new episode
			return s.b.FencedQuotaDel(ctx, token, stallMark)
		}
		return nil
	case rec.Status != health.Fail || rec.Since == 0:
		return nil // unknown (a failed read) keeps the episode and its mark (reviewer-codex)
	case told:
		return nil // told this episode: a fail after an unknown has a new since, not a new stall
	}
	first := s.setFirstFail(rec.Since)
	episode := strconv.FormatInt(rec.Since, 10)
	target := s.escalateTo()
	snaps, err := s.b.Agents(ctx)
	if err != nil {
		return err
	}
	obs, err := s.b.Observed(ctx)
	if err != nil {
		return err
	}
	why := target + " is not registered"
	if snap, ok := snaps[target]; ok {
		o, seen := obs[target]
		why = dispatch.CannotAct(target, holds(marks).of(target, snap.Provider), seen && o.State == "blocked")
	}
	var msg string
	switch since := s.now().Sub(time.UnixMilli(first)); {
	case why != "":
		msg = stallNoticePrefix + fmt.Sprintf("the team is idle with work ready (%s), and %s cannot act (%s). Dispatch from busmon, or wait.", rec.Detail, target, why)
	case since >= 2*readStallSettings(s.getenv).stall:
		msg = stallNoticePrefix + fmt.Sprintf("the team is still idle with work ready (%s); %s was told and nothing moved. Look at %s's pane, or dispatch from busmon.", rec.Detail, target, target)
	default:
		return nil
	}
	_, err = s.b.FencedNotifyOnceForPerson(ctx, token, stallMark, episode, "dispatch", msg)
	return err
}

// setFirstFail keeps the episode's first since: 0 ends the episode; a
// since is kept only when none is held yet. It returns the one held.
func (s *stallReader) setFirstFail(since int64) int64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	if since == 0 || s.firstFail == 0 {
		s.firstFail = since
	}
	return s.firstFail
}

// keep runs set under the reader's lock.
func (s *stallReader) keep(set func()) {
	s.mu.Lock()
	defer s.mu.Unlock()
	set()
}

// stallWake is the health loop's hook after a stored clear-stall,
// quiet-agent, review-queue, gate-owed, idle-implementer, plan-stale, service-build or idle-master record (HealthConfig.StallWake): each wake the judged input
// owes is one waking directive from the dispatcher, once per episode under
// its {p}:quota mark (chain-reliability: a warning alone woke nobody). A
// target being swapped is skipped; the next pass sends it.
func (s *stallReader) stallWake(ctx context.Context, token, check string) error {
	if check == "idle-master" {
		return s.idleMasterAct(ctx, token)
	}
	if check == "person-unanswered" {
		return s.answerWake(ctx, token)
	}
	if check == "idle-implementer" {
		return s.idleImplementerAct(ctx, token)
	}
	if check == "gate-owed" {
		return s.gateOwedAct(ctx, token)
	}
	if check == "pop-waiting" {
		return s.popWaitingAct(ctx, token)
	}
	var wakes []health.StallWake
	s.mu.Lock()
	switch {
	case check == "clear-stall" && s.lastClear != nil:
		wakes = health.ClearStallWakes(*s.lastClear, s.escalateTo())
	case check == "quiet-agent" && s.lastQuiet != nil:
		wakes = health.QuietAgentWakes(*s.lastQuiet)
	case check == "review-queue" && s.lastReview != nil:
		wakes = health.ReviewQueueWakes(*s.lastReview, s.escalateTo())
	case check == "plan-stale" && s.lastStale != nil:
		wakes = health.PlanStaleWakes(*s.lastStale, s.escalateTo())
	case check == "service-build" && s.lastBuild != nil:
		wakes = health.ServiceBuildWakes(*s.lastBuild, s.escalateTo())
	}
	s.mu.Unlock()
	for _, w := range wakes {
		_, err := s.b.FencedCmdOnce(ctx, token, w.Mark, w.Episode, "dispatch", w.Target, bus.CmdDirective, w.Text, false)
		if err != nil && !errors.Is(err, bus.ErrSwapInProgress) {
			return err
		}
	}
	return nil
}

// OldServices reads what service-build judges at now (undelivered-role R3): it runs
// the installed agentbus, a command of the CLI's.
type OldServices func(ctx context.Context, b *bus.Bus, now time.Time) (health.ServiceBuildInput, error)

func (s *stallReader) serviceBuild(ctx context.Context) (health.Outcome, error) {
	in := health.ServiceBuildInput{ReadErr: "the installed agentbus unavailable"}
	if s.oldServices != nil {
		var err error
		if in, err = s.oldServices(ctx, s.b, s.now()); err != nil {
			in = health.ServiceBuildInput{ReadErr: err.Error()}
		}
		if pause, err := s.b.Pause(ctx); err != nil {
			in = health.ServiceBuildInput{ReadErr: "pause unavailable"}
		} else {
			in.Paused = pause != nil
		}
	}
	s.keep(func() { s.lastBuild = &in }) // every return: never a stale wake
	return health.EvaluateServiceBuild(in), nil
}

// stallMark is the {p}:quota field of the stall guard's notice for the person.
const stallMark = "stall"

// stallChecks are the stall guard's health checks (review-queue too).
func stallChecks(s *stallReader) []dispatch.HealthCheck {
	return []dispatch.HealthCheck{
		healthOutcomeTask("quiet-agent", s.quietAgent), // before team-stall, which reads its record
		healthOutcomeTask("clear-stall", s.clearStall),
		healthOutcomeTask("team-stall", s.teamStall),
		healthOutcomeTask("review-queue", s.reviewQueue),
		healthOutcomeTask("gate-owed", s.gateOwed),
		healthOutcomeTask("pop-waiting", s.popWaiting),
		healthOutcomeTask("service-build", s.serviceBuild),
		healthOutcomeTask("idle-implementer", s.idleImplementer),
		healthOutcomeTask("idle-master", s.idleMaster),
		healthOutcomeTask("plan-stale", s.planStale),
		healthOutcomeTask("person-unanswered", s.personUnanswered),
		healthOutcomeTask("agents-lost", s.agentsLost),
	}
}

// stallCmdScan is how much of the cmd stream the stall guards and the
// notifications read for answers (quiet-agent's figure).
const stallCmdScan = 2000

// answerWaits rewrites, in tr.agents, each non-dormant agent, and judged even
// when dormant ("" none: idle-master's, whom it judges either way), whose waiting the
// person answered (bus.WaitAnswered) as idle since the answer (stale-waiting
// §4), and counts the open asks of each that waits (OpenAsks). It reads the asks and the cmd stream only when such an agent waits, so
// a failed read turns a pass unknown only then; it returns that phrase.
func answerWaits(tr *teamRead, judged string, readAsks func() ([]bus.Ask, error), readCmds func() ([]bus.Event, error)) string {
	waits := func(a health.StallAgent) bool { return a.State == "waiting" && (!a.Dormant || a.Name == judged) }
	if !slices.ContainsFunc(tr.agents, waits) {
		return ""
	}
	asks, err := readAsks()
	if err != nil {
		return "asks unavailable"
	}
	cmds, err := readCmds()
	if err != nil {
		return "cmd stream unavailable"
	}
	for i, a := range tr.agents {
		if !waits(a) {
			continue
		}
		tr.agents[i].OpenAsks = bus.OpenQuestionsOf(a.Name, asks)
		at := bus.WaitAnswered(a.Name, tr.snaps[a.Name].DeclaredTS(), tr.agents[i].OpenAsks, asks, cmds)
		if at > 0 {
			tr.agents[i].State, tr.agents[i].DeclaredAt, tr.agents[i].AnsweredWait = "idle", time.UnixMilli(at), true
		}
	}
	return ""
}

// answerWaitsLive is answerWaits over the project's bus.
func (s *stallReader) answerWaitsLive(ctx context.Context, tr *teamRead, judged string) string {
	return answerWaits(tr, judged, func() ([]bus.Ask, error) { return s.b.Asks(ctx) }, func() ([]bus.Event, error) {
		evs, _, err := s.b.Recent(ctx, []string{"cmd"}, stallCmdScan)
		return evs, err
	})
}
