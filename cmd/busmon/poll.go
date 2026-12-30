package main

import (
	"context"
	"errors"
	"github.com/netbja/agent-bus-monitor/attention"
	"time"

	"github.com/netbja/agent-bus-monitor/bus"
	guardian "github.com/netbja/agent-bus-monitor/health"
	"github.com/netbja/agent-bus-monitor/plan"
)

type guardianReader interface {
	Health(context.Context) (map[string]guardian.Record, error)
	HealthNotes(context.Context) (map[string]guardian.Note, error)
	ServerTime(context.Context) (time.Time, error)
}

// busReader is everything the 1 s tick reads. *bus.Bus satisfies it; tests use
// a counting fake to pin the read inventory (spec §9).
type busReader interface {
	PilotDriver(ctx context.Context) (string, error)
	ArmedAgents(ctx context.Context) (map[string]string, error)
	CmdLag(ctx context.Context) (map[string]int64, error)
	Agents(ctx context.Context) (map[string]bus.AgentSnapshot, error)
	Usage(ctx context.Context) (map[string]bus.UsageSnapshot, error)
	Budgets(ctx context.Context) (map[string]bus.BudgetSnapshot, error)
	Board(ctx context.Context) (map[string]bus.BoardEntry, error)
	Recent(ctx context.Context, kinds []string, n int) ([]bus.Event, map[string]string, error)
	DispatchAlive(ctx context.Context) (bool, error)
	ServiceStates(ctx context.Context) (*bus.ServicesInstall, map[string]bus.ServiceRecord, error)
	ConductorAlive(ctx context.Context) (bool, error)
	ChangeNames(ctx context.Context) ([]string, error)
	Obligation(ctx context.Context, agent string, horizon time.Duration) (bus.Obligation, error)
	Wake(ctx context.Context, agent string) (bus.WakeRecord, bool, error)
	OpenChallenges(ctx context.Context, agent string) (map[string]string, error)
	Pause(ctx context.Context) (*bus.PauseRecord, error)
	QuotaMarks(ctx context.Context) (map[string]string, error)
	Observed(ctx context.Context) (map[string]bus.Observation, error)
	Context(ctx context.Context) (map[string]bus.ContextFill, error)
	SwapIntents(ctx context.Context) (map[string]bus.SwapIntent, error)
	Handoffs(ctx context.Context) (map[string]bus.Handoff, error)
	Fallbacks(ctx context.Context) (map[string]bus.FallbackRecord, error)
	ModelVerdicts(ctx context.Context) (map[string]bus.ModelVerdict, error)
	Asks(ctx context.Context) ([]bus.Ask, error)
}

// helpersReader reads each agent's code-intel relay, {p}:helpers (code-intel
// §8; optional: *bus.Bus has it, a reader without it shows no code-intel).
type helpersReader interface {
	Helpers(ctx context.Context) (map[string]bus.HelperRecord, error)
}

// runReader reads the run record, {p}:run (optional: *bus.Bus has it; a
// reader without it shows no quota drain).
type runReader interface {
	Run(ctx context.Context) (*bus.RunRecord, error)
}

// swapLedgerReader reads the swap ledger forward from a cursor (optional:
// *bus.Bus has it; a reader without it shows no reload or swap notice).
type swapLedgerReader interface {
	SwapEventsAfter(ctx context.Context, after string, page int) ([]bus.SwapEvent, int64, string, error)
}

// setHealth records the monitor's OWN link to the broker. A transition stamps
// `since`, so the header can say how long it has been down — and an
// unreachable broker never gets rendered as agents falling silent.
func (st *shared) setHealth(err error) {
	st.mu.Lock()
	defer st.mu.Unlock()
	if err != nil {
		if st.health.ok {
			st.health.since = time.Now()
		}
		st.health.ok, st.health.err = false, err.Error()
		return
	}
	if !st.health.ok {
		st.health.since = time.Now()
	}
	st.health.ok, st.health.err = true, ""
}

// pollOnce is one tick of the poller: it reads the broker and folds the
// answers into st. Every snapshot survives its own failed read — an unanswered
// question must not be rendered as an answer.
func pollOnce(ctx context.Context, b busReader, st *shared, tick int) {
	// PilotDriver is the canary for the monitor's own link: a plain GET, run
	// every tick, whose failure means busmon is blind — not that the agents
	// have gone quiet. The whole tick shares one deadline (pollBudget): the
	// deadline only governs I/O on an open connection because bus.Connect sets
	// ContextTimeoutEnabled on the client.
	pollCtx, cancel := context.WithTimeout(ctx, pollBudget)
	defer cancel()
	driver, perr := b.PilotDriver(pollCtx)
	st.setHealth(perr)
	if perr != nil {
		// Keep every previous snapshot: the remaining reads would each sit on
		// their own timeout and blank the screen. Queue values are marked as
		// unconfirmed (N?), not erased.
		st.mu.Lock()
		for _, a := range st.agents {
			a.queueFailed = true
		}
		st.mu.Unlock()
		return
	}
	armed, armedErr := b.ArmedAgents(pollCtx)
	lag, lagErr := b.CmdLag(pollCtx)
	snaps, snapsErr := b.Agents(pollCtx)
	if snapsErr == nil && st.person != "" {
		// An entry under the person's name is no agent, whatever terminal it
		// names: written from an agent's terminal (agentbus ask <person> in
		// master's, human-not-an-agent), from an old holder's terminal before
		// that guard, or from the person's own shell (person-never-agent).
		delete(snaps, st.person)
	}
	usageSnaps, usageErr := b.Usage(pollCtx)
	budgetSnaps, budgetErr := b.Budgets(pollCtx)
	boardStart := time.Now() // a write before it is in this read (request-priority overrides)
	boardSnap, boardErr := b.Board(pollCtx)

	// The board is already in hand, so the requests view costs nothing extra;
	// only the cmd-stream scan behind the untracked threads is throttled.
	var reqs []request
	var haveReqs bool
	var threads []openThread
	var haveThreads bool
	var cmdHistory []bus.Event
	var haveCmdHistory bool
	if boardErr == nil {
		reqs, haveReqs = boardRequests(boardSnap), true
	}
	if tick%requestPoll == 1 {
		if cmds, _, err := b.Recent(pollCtx, []string{"cmd"}, openThreadScan); err == nil {
			cmdHistory, haveCmdHistory = cmds, true
			st.mu.Lock()
			known := st.requests
			st.mu.Unlock()
			if haveReqs {
				known = reqs
			}
			threads, haveThreads = recentThreads(openThreads(cmds, known), time.Now().Add(-bus.DefaultHorizon)), true
		}
	}

	st.mu.Lock()
	names := make([]string, 0, len(st.agents))
	for n := range st.agents {
		names = append(names, n)
	}
	_, personIsAgent := st.agents[st.person]
	person := st.person
	st.mu.Unlock()
	type wakeInfo struct {
		ob     bus.Obligation
		obOK   bool
		rec    bus.WakeRecord
		hasRec bool
		recOK  bool
	}
	// The dispatcher facts cost a few reads per agent and change at the
	// dispatcher's own 5 s tick, so they are read every wakePoll ticks.
	wakes := make(map[string]wakeInfo, len(names))
	dispAlive, dispErr := false, errNotPolled
	missionsState, missionsErr := "", errNotPolled
	var svcInst *bus.ServicesInstall
	var svcRecs map[string]bus.ServiceRecord
	svcErr := errNotPolled
	var marks map[string]string
	marksErr := errNotPolled
	var observed map[string]bus.Observation
	observedErr := errNotPolled
	var fills map[string]bus.ContextFill
	fillsErr := errNotPolled
	var bgs map[string]bus.Background
	bgsErr := errNotPolled
	var bgTasks map[string]bus.BgTasks
	bgTasksErr := errNotPolled
	var swaps map[string]bus.SwapIntent
	swapsErr := errNotPolled
	var handoffs map[string]bus.Handoff
	handoffsErr := errNotPolled
	var fallbacks map[string]bus.FallbackRecord
	fallbacksErr := errNotPolled
	var verdicts map[string]bus.ModelVerdict
	verdictsErr := errNotPolled
	var helpers map[string]bus.HelperRecord
	helpersErr := errNotPolled
	var lsp lspFacts            // code-intel off: no badge, whatever was read
	var ciRoles map[string]bool // code_intel.roles as this poll read them
	var runRec *bus.RunRecord
	runErr := errNotPolled
	if wakePollDue(tick) {
		marks, marksErr = b.QuotaMarks(pollCtx)
		if rr, ok := b.(runReader); ok {
			runRec, runErr = rr.Run(pollCtx)
		}
		observed, observedErr = b.Observed(pollCtx)
		fills, fillsErr = b.Context(pollCtx)
		if br, ok := b.(backgroundReader); ok {
			bgs, bgsErr = br.Backgrounds(pollCtx, names)
		}
		if tr, ok := b.(bgTasksReader); ok {
			bgTasks, bgTasksErr = tr.BgTasksOf(pollCtx, bgProcs(names, snaps))
		}
		swaps, swapsErr = b.SwapIntents(pollCtx)
		handoffs, handoffsErr = b.Handoffs(pollCtx)
		fallbacks, fallbacksErr = b.Fallbacks(pollCtx)
		verdicts, verdictsErr = b.ModelVerdicts(pollCtx)
		if hr, ok := b.(helpersReader); ok {
			helpers, helpersErr = hr.Helpers(pollCtx)
		}
		if st.codeIntelRolesOf != nil {
			ciRoles = st.codeIntelRolesOf() // none while code_intel.enabled is off
			if helpersErr == nil {          // only the roles code-intel runs for (code-intel-4b)
				kept := map[string]bus.HelperRecord{} // a new map: the reader's stays its own
				for a, h := range helpers {
					if ciRoles[a] {
						kept[a] = h
					}
				}
				helpers = kept
			}
			if len(ciRoles) > 0 {
				if st.lspServersOf != nil {
					lsp = st.lspServersOf()
				}
				lsp.on = true
			}
		}
		dispAlive, dispErr = b.DispatchAlive(pollCtx)
		missionsState, missionsErr = missionsFact(pollCtx, b)
		// The Services footer's running change: set only from this read; a
		// conductor down, nothing running, or any read that failed (the
		// missions fact's included, reviewer-codex) claims nothing running.
		var run *missionRun
		if missionsErr == nil && missionsState == "up" {
			if r, has, err := readMissionRun(pollCtx, b); err == nil && has {
				run = &r
			}
		}
		st.mu.Lock()
		st.missionRun = run
		st.mu.Unlock()
		svcInst, svcRecs, svcErr = b.ServiceStates(pollCtx)
		if lr, ok := b.(swapLedgerReader); ok {
			st.mu.Lock()
			after := st.swapCur.after()
			st.mu.Unlock()
			if ev, added, last, err := lr.SwapEventsAfter(pollCtx, after, swapLedgerPage); err == nil { // a failed read moves nothing
				st.mu.Lock()
				fresh, lost := st.swapCur.advance(ev, added, last)
				st.swapNews, st.swapLost = append(st.swapNews, fresh...), st.swapLost || lost
				st.mu.Unlock()
			}
		}
		for _, n := range names {
			var wi wakeInfo
			if ob, err := b.Obligation(pollCtx, n, bus.DefaultHorizon); err == nil {
				wi.ob, wi.obOK = ob, true
			}
			if rec, ok, err := b.Wake(pollCtx, n); err == nil {
				wi.rec, wi.hasRec, wi.recOK = rec, ok, true
			}
			wakes[n] = wi
		}
	}
	gates := make(map[string]map[string]string, len(names))
	for _, n := range names {
		if m, err := b.OpenChallenges(pollCtx, n); err == nil {
			gates[n] = m
		}
	}
	// A gate can hold the person too (foryou-gates); an agent's own row
	// carries it when the person is also an agent name.
	var personGates map[string]string
	personGatesOK := false
	if person != "" && person != defaultHuman && !personIsAgent {
		personGates, personGatesOK = func() (map[string]string, bool) {
			m, err := b.OpenChallenges(pollCtx, person)
			return m, err == nil
		}()
	}

	pause, pauseErr := b.Pause(pollCtx)
	asks, asksErr := b.Asks(pollCtx)
	promote, promoteOK := readPromote(pollCtx, b)
	// The plan's own keys, ledger and missions follow the requests' cadence;
	// its rows are derived every tick from the board and asks just read.
	// Until the verdict ledger is caught up, every review reads '?': the
	// catch-up goes on at each tick, not at the requests' cadence
	// (busmon-states-unknown: 4,553 verdicts took 10 s at startup).
	var planR planReads
	st.mu.Lock()
	cursor, pf, known := st.plan.cursor, st.plan.file, st.plan.loaded
	catchingUp := !st.plan.in.VerdictsOK // with or without a plan: the Board's progress reads the ledger (board-plan-chat-r3 §3.1)
	st.mu.Unlock()
	if tick%requestPoll == 1 || catchingUp {
		planR = readPlan(pollCtx, b, cursor, pf, known)
	}
	if tick%requestPoll == 1 {
		readMergeQueue(pollCtx, b, st)
		readCIHist(pollCtx, b, st)
		readBaseOffer(pollCtx, b, st)            // after the queue: its record (delivery-base-ui §4)
		readDelivery(pollCtx, b, st, time.Now()) // after the queue: its heads
		readIdeas(st)
		readRunStop(st) // team-start-proposal: a stop the person made
		readReleasesDue(pollCtx, st, time.Now())
	}
	var tokR tokState
	st.mu.Lock()
	prev, open, wasOpen, last := st.tok, st.tokOpen, st.tokWasOpen, st.tokAttempt
	readTok := open && (!wasOpen || tick-last >= requestPoll)
	st.tokWasOpen = open
	if readTok {
		st.tokAttempt = tick
	}
	st.mu.Unlock()
	// The U page's facts: only while it is open (one keyspace SCAN and an
	// HGETALL per project): once on each opening, then every requestPoll ticks
	// after the last attempt, whether it succeeded or not.
	if readTok {
		tokR = readTokens(pollCtx, b, projectOf(b), time.Now(), prev)
	}
	var guardRecords map[string]guardian.Record
	var guardNotes map[string]guardian.Note
	var guardNow time.Time
	guardRecordsOK, guardNotesOK, guardNowOK := false, false, false
	var guardNowAt time.Time
	if gr, ok := b.(guardianReader); ok {
		if rows, err := gr.Health(pollCtx); err == nil {
			guardRecords, guardRecordsOK = rows, true
		}
		if rows, err := gr.HealthNotes(pollCtx); err == nil {
			guardNotes, guardNotesOK = rows, true
		}
		if now, err := gr.ServerTime(pollCtx); err == nil {
			guardNow, guardNowOK, guardNowAt = now, true, time.Now()
		}
	}

	// The trust line's reads (file I/O) happen here, outside the lock, and
	// only for an agent showing a prompt (first-run-trust).
	var trustFolders map[string]string
	if observedErr == nil && snapsErr == nil && st.trustOf != nil {
		trustFolders = map[string]string{}
		for n, o := range observed {
			if s, ok := snaps[n]; ok && o.State == "blocked" && o.PID != 0 && o.PID == s.PID {
				trustFolders[n] = st.trustOf(s.Client, s.BootID, s.PID, s.PIDStart)
			}
		}
	}
	st.mu.Lock()
	defer st.mu.Unlock()
	st.pilot = driver
	if guardRecordsOK {
		st.guardianHealth = guardRecords
	}
	if guardNotesOK {
		st.guardianNotes = guardNotes
	}
	if guardNowOK {
		st.guardianNow, st.guardianNowAt = guardNow, guardNowAt
	}
	st.pauseFailed = pauseErr != nil
	if pauseErr == nil {
		st.pause = pause
	}
	if personGatesOK {
		st.personGates = personGates
	}
	if promoteOK {
		st.promote = promote
	}
	st.asksFailed = asksErr != nil
	if asksErr == nil {
		st.asks = asks
	}
	if marksErr == nil {
		st.holds = quotaHolds(marks)
	}
	if runErr == nil { // a failed read keeps what was known: never "not draining"
		st.quotaDrain = quotaDrainOf(runRec)
	}
	if budgetErr == nil {
		st.pace.observe(budgetSnaps, time.Now())
	}
	if svcErr == nil {
		st.svcInst, st.svcRecs = svcInst, svcRecs
	}
	now := time.Now()
	if missionsErr == nil {
		r, has := st.svcRecs["missions"]
		st.missions = serviceFact(r, has, missionsState, now)
	}
	if dispErr == nil {
		legacy := "down"
		if dispAlive {
			legacy = "up"
		}
		r, has := st.svcRecs["dispatch"]
		st.dispatch = serviceFact(r, has, legacy, now)
	}
	if wakePollDue(tick) { // with the agents' records, applied below under this lock
		lsp.known = map[string]bool{}
		for r := range ciRoles { // a failed read keeps what was known of the roles that stay
			lsp.known[r] = helpersErr == nil || st.lsp.known[r]
		}
		st.lsp = lsp
	}
	if budgetErr == nil {
		st.budgets = budgetSnaps
	}
	if boardErr == nil {
		st.board = boardSnap
	}
	if st.mergeQ.ItemsAt > 0 { // the plan reads the merge queue (merge-queue §8, decision 6)
		st.plan.in.Merge = plan.MergeBySubject(st.mergeQ.Items)
	}
	st.plan.fold(planR, boardSnap, boardErr, asks, asksErr)
	if readTok {
		st.tok = tokR
	}
	if haveReqs {
		st.requests, st.requestsReadAt = reqs, boardStart
	}
	if haveThreads {
		st.threads = threads
	}
	// The agents hash is the authoritative roster: it holds every agent that
	// has ever published a status, whatever the --limit window held.
	for n, s := range agentsOrNil(snaps, snapsErr) {
		a := st.agents[n]
		if a == nil {
			a = &agentState{}
			st.agents[n] = a
		}
		// TS 0: launched and bound, no status declared yet (not 1970).
		a.registered = true // in {p}:agents: an agent, not a service that only reports
		if ts := time.UnixMilli(s.TS); s.TS != 0 && snapshotNews(a, s, ts) {
			declare(a, s.State, s.Message, st.person)
			a.auto = s.Auto != ""
			a.stateAt = ts
			if ts.After(a.lastSeen) {
				a.lastSeen = ts
			}
		}
	}
	// Agents known only via a live armed lease get a row with no state: a
	// lease says a subscriber listens, not what the agent does. Lag-only
	// groups are NOT synthesized — consumer groups outlive their agents.
	for n := range armed {
		if st.agents[n] == nil {
			st.agents[n] = &agentState{}
		}
	}
	// An agent that was registered and has left the hash (retire --forget,
	// agents forget, busmon's d) leaves the roster, unless a subscriber still
	// listens for it: busmon's copy never outlives the bus's row
	// (retire-forget-roster, the person's bug). Only on good reads of both.
	if snapsErr == nil && armedErr == nil {
		for n, a := range st.agents {
			_, still := snaps[n]
			if _, listens := armed[n]; a.registered && !still && !listens {
				delete(st.agents, n)
			}
		}
	}
	// Each agent's open ask, counted once the roster above holds every agent:
	// counted before, an agent new to this poll would read its ask at the next
	// one only, and a waiting agent's ask as a wait meanwhile.
	if asksErr == nil {
		open := map[string]bus.Ask{}
		for _, a := range openAsks(asks) {
			open[a.From] = a
		}
		for n, a := range st.agents {
			ask, ok := open[n]
			a.openAsk, a.askID = 0, ""
			if ok {
				a.openAsk, a.askID = ask.Open(), ask.ID
			}
		}
	}
	// The agents' pids are this machine's only when a service record says
	// the project runs here; a checkout proves nothing of the pids
	// (agent-resource-limits §5, foureyes on 3d).
	me, _ := hostname()
	pidsHere, _ := memoryHere(st.svcRecs, me, false)
	if armedErr == nil {
		_, st.conductorArmed = armed[bus.ConductorAgent]
	}
	for n, a := range st.agents {
		if armedErr == nil {
			_, a.armed = armed[n]
		}
		if lagErr == nil {
			a.lag = lag[n]
		}
		if snapsErr == nil {
			a.pane = snaps[n].Pane
			a.pid, a.pidStart = snaps[n].PID, snaps[n].PIDStart
			a.provider, a.client, a.identSession = snaps[n].Provider, snaps[n].Client, snaps[n].IdentSession
		}
		if st.holds != nil {
			a.heldUntil, a.held = held(st.holds, a.provider, time.Now())
		}
		if marksErr == nil {
			a.loginHeld = loginHoldOf(marks, n)
		}
		if pauseErr == nil {
			a.paused = pause != nil
		}
		if usageErr == nil {
			a.ctxRaw = usageSnaps[n].Ctx
		}
		if m, ok := gates[n]; ok {
			a.gated, a.gates = len(m), m
		}
		if swapsErr == nil {
			in, ok := swaps[n]
			a.swapping = ok && bus.SwapKindWord(in.Kind) == "swap"
			a.reloading, a.retiring = ok && in.Kind == bus.SwapKindReload, ok && in.Kind == bus.SwapKindRetire
			a.repairing = ok && in.Kind == bus.SwapKindSelfRepair
		}
		if marksErr == nil && snapsErr == nil {
			a.popDoneAt = popDoneAt(marks, n, snaps[n])
		}
		if handoffsErr == nil && snapsErr == nil {
			h, has := handoffs[n]
			s, ok := snaps[n]
			a.handoff = has
			if has {
				void, _ := h.VoidFor(s, ok)
				a.handoff = !void
			}
		}
		if helpersErr == nil { // a failed read keeps the last record: its age says when it was written
			a.helper = nil
			if h, ok := helpers[n]; ok {
				a.helper = &h
			}
		} else if wakePollDue(tick) && st.codeIntelRolesOf != nil && !ciRoles[n] {
			a.helper = nil // the settings are read though the broker is not: a role taken out shows no relay
		}
		if fallbacksErr == nil {
			a.fallback = nil
			if f, ok := fallbacks[n]; ok {
				a.fallback = &f
			}
		}
		if verdictsErr == nil {
			a.model = nil
			if v, ok := verdicts[n]; ok {
				a.model = &v
			}
		}
		if bgsErr != errNotPolled { // a failed read shows none, and says so (spec §4.3); an expired one is gone
			a.bg, a.bgFailed = nil, bgsErr != nil
			if v, ok := bgs[n]; ok && bgsErr == nil {
				a.bg = &v
			}
		}
		if bgTasksErr != errNotPolled { // the same: a failed read shows none, and says so
			a.bgTasks = nil
			if v, ok := bgTasks[n]; ok && bgTasksErr == nil {
				a.bgTasks = &v
			}
			if bgsErr == errNotPolled {
				a.bgFailed = false
			}
			a.bgFailed = a.bgFailed || bgTasksErr != nil
		}
		if fillsErr == nil { // a failed read keeps the last fill
			a.ctxFill = nil
			if f, ok := fills[n]; ok {
				a.ctxFill = &f
			}
		}
		if observedErr == nil {
			o, ok := observed[n]
			// Only the agent's current process: a reading carried for an older
			// one (a replaced agent) is not its prompt (attention.Observe).
			ob := attention.Observe(o, ok, a.pid)
			a.obsBusy, a.obsState, a.obsAt, a.obsSince = ok && o.Busy, ob.State, ob.At, ob.Since
			a.obsPrompt, a.obsOwnPID = ob.Prompt, ob.OwnPID
			a.obsBgProcs, a.obsBgOldest, a.obsBgRead = 0, time.Time{}, false
			a.obsMem, a.obsTopMem, a.obsTopPID, a.obsCPU, a.obsCap = 0, 0, 0, nil, 0
			a.obsLocal = pidsHere
			if ok {
				a.obsMem, a.obsTopMem, a.obsTopPID, a.obsCPU, a.obsCap = o.MemBytes, o.TopBytes, o.TopPID, o.CPUPct, o.MemCap
				a.obsBgProcs, a.obsBgRead = o.BgProcs, o.BgProcsRead
				if o.BgOldest > 0 {
					a.obsBgOldest = time.UnixMilli(o.BgOldest)
				}
			}
			a.obsScreenSince = ob.ScreenSince
			a.trustFolder = ""
			if a.obsPrompt && snapsErr == nil {
				a.trustFolder = trustFolders[n]
			}
			a.clientUpdate = nil // client reload spec: only for the agent's current process
			if ok && o.Update != nil && o.PID != 0 && o.PID == a.pid {
				a.clientUpdate = o.Update
			}
		}
		if wi, ok := wakes[n]; ok {
			if wi.obOK {
				a.waiting, a.stale, a.gap = wi.ob.Size(), wi.ob.Stale, wi.ob.GapPossible
				a.delivered, a.deliveryOK = wi.ob.LastDelivered, wi.ob.GroupExists
				a.pendingIDs = make(map[string]bool, len(wi.ob.PendingIDs))
				for _, id := range wi.ob.PendingIDs {
					a.pendingIDs[id] = true
				}
				a.queueKnown, a.queueFailed, a.queueAt = true, false, time.Now()
			} else {
				a.queueFailed = true
			}
			if wi.recOK {
				a.wake = nil
				if wi.hasRec {
					rec := wi.rec
					a.wake = &rec
				}
			}
		}
	}
	if haveCmdHistory {
		st.cmdHistory, st.cmdOldest, st.cmdHistoryOK = cmdHistory, attentionHistoryFloor(cmdHistory), true
		for name, a := range st.agents {
			a.answeredAt = agentAnsweredAt(name, a, st.asks, st.cmdHistory)
		}
	}
	st.lastPollAt = time.Now()
}

// errNotPolled marks a dispatcher read skipped on this tick: like a failed
// read, it leaves the last value on screen.
var errNotPolled = errors.New("not polled this tick")

// wakePollDue reports whether tick (1-based) reads the dispatcher facts: the
// first tick, then every wakePoll ticks.
func wakePollDue(tick int) bool { return tick%wakePoll == 1 }

// agentsOrNil drops a snapshot that came from a failed read, so a broker that
// could not answer never looks like a broker that answered "nobody".
func agentsOrNil(snaps map[string]bus.AgentSnapshot, err error) map[string]bus.AgentSnapshot {
	if err != nil {
		return nil
	}
	return snaps
}

// missionsFact is the header's missions state: "up" while a conductor holds
// its lease, "down" when none runs but a change is loaded (work is stalled),
// "" when the project uses no missions at all (nothing to show).
func missionsFact(ctx context.Context, b busReader) (string, error) {
	alive, err := b.ConductorAlive(ctx)
	if err != nil {
		return "", err
	}
	if alive {
		return "up", nil
	}
	names, err := b.ChangeNames(ctx)
	if err != nil {
		return "", err
	}
	if len(names) > 0 {
		return "down", nil
	}
	return "", nil
}

// snapshotNews says whether the poll applies an agent's snapshot: a newer one;
// a declaration replacing the flip shown, whatever its ts (mergeSnapshot lets
// any declaration win over a flip); or one of the same ms that says something
// else (a flip keeps the ts it replaces when the clock is behind it).
func snapshotNews(a *agentState, s bus.AgentSnapshot, ts time.Time) bool {
	switch {
	case ts.After(a.stateAt):
		return true
	case a.auto && s.Auto == "":
		return true
	case ts.Equal(a.stateAt):
		return s.State != a.state || s.Message != a.message || (s.Auto != "") != a.auto
	}
	return false
}
