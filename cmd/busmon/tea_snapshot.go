package main

import (
	"maps"
	"time"

	"github.com/netbja/agent-bus-monitor/baseoffer"
	"github.com/netbja/agent-bus-monitor/bus"
	guardian "github.com/netbja/agent-bus-monitor/health"
	"github.com/netbja/agent-bus-monitor/memory"
	"github.com/netbja/agent-bus-monitor/plan"
)

// snapshot is the shell's copy of shared, taken under shared.mu by the poll
// command (busmon Charm spec, step b): View reads only this copy and never
// takes the lock. The poller replaces shared's maps and pointers whole rather
// than mutating them, so a shallow copy of each agent's state is enough.
type snapshot struct {
	person, pilot, update, configNote string
	codexUpdate                       string
	dispatch, missions                string
	conductorArmed                    bool        // the conductor's receiver lease is live (the Services footer)
	missionRun                        *missionRun // a change whose missions run, nil none or unread
	health                            health
	guardian                          guardianSummary
	agents                            map[string]*agentState
	budgets                           map[string]bus.BudgetSnapshot
	holds                             map[string]int64
	quotaDrain                        string // the provider whose quota drains the run, "" none
	pace                              map[string]string
	pause                             *bus.PauseRecord
	pauseFailed                       bool // the last pause read failed: pause is the kept value
	polled                            bool // a poll has landed (lastPollAt): the asks and their answers are read, not the tail's statuses only
	asks                              []bus.Ask
	asksFailed                        bool              // the last read of the asks failed: asks are the kept ones
	personGates                       map[string]string // gates holding the person
	board                             map[string]bus.BoardEntry
	requests                          []request
	mergeQ                            bus.MergeQueueRecord
	mergeQRead                        bool
	mergeQErr                         string
	mergeYes                          mergeYeses
	ciHist                            map[string]bus.CIHistEntry // replaced whole on each read, never changed in place
	requestsReadAt                    time.Time                  // when the board read behind requests began
	threads                           []openThread
	cmdHistory                        []bus.Event // the retained cmd stream (the Requests view)
	plan                              *planSummary
	planState                         planState // the plan itself, for its reader page
	tok                               tokState  // the U page's facts
	guardianHealth                    map[string]guardian.Record
	acl                               aclView // the broker ACL drift (aclsync.go)
	guardianNotes                     map[string]guardian.Note
	guardianNow                       time.Time
	svcInst                           *bus.ServicesInstall
	svcRecs                           map[string]bus.ServiceRecord
	ideas                             []bus.Idea
	ideasErr                          bool
	notes                             []memory.Question
	notesErr                          bool
	releases                          releaseData        // the checkout's release tags and plan files (releases.go)
	baseOffer                         *baseoffer.Offer   // the delivery base offer, nil when none (deliverybase.go)
	runStop                           string             // run.json's stop by the person, "" none (team_start.go)
	drain                             drainView          // the holder drain that runs here, or the last one (drain.go)
	promote                           *bus.PromoteRecord // master's open promotion, nil none (promote_keys.go)

	lsp lspFacts // the lsp badge's settings and servers (lsp_badge.go)

	delivery deliveryFacts // single-approval step 3b: the provider warning, the traces
}

// takeSnapshot copies st at now.
func takeSnapshot(st *shared, now time.Time) snapshot {
	st.mu.Lock()
	defer st.mu.Unlock()
	guardNow := st.guardianNow
	if guardNow.IsZero() {
		guardNow = now
	} else if !st.guardianNowAt.IsZero() && now.After(st.guardianNowAt) {
		// The server's clock as of now: a failed time read never freezes the
		// age reference, so a cached record still goes stale.
		guardNow = guardNow.Add(now.Sub(st.guardianNowAt))
	}
	s := snapshot{
		person: st.person, pilot: st.pilot, update: st.update, configNote: st.configNote, codexUpdate: st.codexUpdate,
		dispatch: st.dispatch, missions: st.missions, conductorArmed: st.conductorArmed, missionRun: st.missionRun, health: st.health,
		guardian: summarizeGuardian(st.guardianHealth, guardNow),
		agents:   make(map[string]*agentState, len(st.agents)),
		budgets:  st.budgets, holds: st.holds, quotaDrain: st.quotaDrain, pace: maps.Clone(st.pace.last), pause: st.pause, pauseFailed: st.pauseFailed, polled: !st.lastPollAt.IsZero(),
		asks: st.asks, asksFailed: st.asksFailed, personGates: st.personGates, board: st.board, requests: st.requests, mergeQ: st.mergeQ, mergeQRead: st.mergeQRead, mergeQErr: st.mergeQErr, mergeYes: st.mergeYes, ciHist: st.ciHist, delivery: st.delivery, requestsReadAt: st.requestsReadAt, threads: st.threads, cmdHistory: st.cmdHistory, tok: st.tok,
		guardianHealth: st.guardianHealth, guardianNotes: st.guardianNotes, guardianNow: guardNow, acl: st.acl,
		svcInst: st.svcInst, svcRecs: st.svcRecs, ideas: st.ideas, ideasErr: st.ideasErr, notes: st.notes, notesErr: st.notesErr, releases: st.releases, baseOffer: st.baseOffer, runStop: st.runStop, drain: st.drain, promote: st.promote, lsp: st.lsp,
	}
	for n, a := range st.agents {
		c := *a
		c.judgedAt, c.idleHintAfter, c.stuckAfter, c.bgWarnAfter = now, st.idleHint, st.stuckAfter, st.bgWarn
		s.agents[n] = &c
	}
	p := st.plan
	p.stale = p.loaded && guardian.PlanStale(st.guardianHealth, guardNow.UnixMilli())
	if sum, ok := p.summary(now); ok {
		s.plan = &sum
	}
	// What the plan's pages read (planBoard, planTaskDetail). The poller
	// appends to its ledger in place and may replace the rest: the maps are
	// copied (a ledger slice is only appended to, so its first len entries
	// never change); rows is a new slice per Derive.
	s.planState = planState{loaded: p.loaded, rec: p.rec, file: p.file, rows: p.rows, partial: p.partial, stale: p.stale, catching: p.catching,
		in: plan.Inputs{Board: maps.Clone(p.in.Board), Facts: maps.Clone(p.in.Facts),
			Asks: p.in.Asks, Merge: maps.Clone(p.in.Merge), // the asks a new slice per read; the timeline's (6b)
			VerdictsOK: p.in.VerdictsOK}, // the ledger caught up: the review counter and the progress read it (board-plan-chat-r3 §3.1)
		ledger: maps.Clone(p.ledger), draft: p.draft, forge: st.forge, failed: maps.Clone(p.failed), // kept() reads failed: a row from a kept value shows its ? (board-plan F)
		unplanned: p.unplanned, unplannedKept: p.failed["unplanned"]} // the items a new slice per read
	if a := p.draft.ask; a != nil { // the poller replaces it, never edits it: a copy of the value
		cp := *a
		s.planState.draft.ask = &cp
	}
	return s
}
