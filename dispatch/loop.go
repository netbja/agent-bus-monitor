package dispatch

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/netbja/agent-bus-monitor/agentstate"
	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/termhost"
)

// ErrAlreadyRunning: another dispatcher holds the project's lease.
var ErrAlreadyRunning = errors.New("dispatch already running")

// ErrLeaseLost: this dispatcher no longer holds the lease (it lapsed, another
// took it, or the project was deleted). It has stopped writing.
var ErrLeaseLost = errors.New("dispatch lease lost")

// dispatchFrom is the sender of every escalation and notify the loop writes.
const dispatchFrom = "dispatch"

// Config holds the loop's tunables; DefaultConfig has the pinned values.
type Config struct {
	Horizon, Retry, EscalateAfter, Tick, Lease, Renew, MinPTTL time.Duration
	MaxTries                                                   int
	EscalateTo                                                 string
	// BackgroundNoticeAfter (dispatch.background_notice_after): how long an
	// action may be skipped for an agent's background work before the
	// escalation target is told, once per episode; 0 = never.
	BackgroundNoticeAfter time.Duration
	// Person is the person's recorded name (identity.as): a human identity
	// whatever the capped cmd stream still holds (human-not-an-agent).
	Person string
	Log    io.Writer // one JSON line per decision
	// OnLease, when set, is told when this dispatcher takes the lease (true)
	// and when Run gives it up (false): agentbus service run reports "ready".
	OnLease func(held bool)
	// Reboot judges the start once the lease is held, before any other loop
	// (reboot-resume §3, holder hardening H1b): nothing is woken, checked or
	// relaunched until it returns, the lease renewed meanwhile. An error
	// ends Run (bus.ErrNotHolder as ErrLeaseLost): the next start judges
	// again.
	Reboot func(ctx context.Context, token string) error
	// Quota, when its Read is set, collects provider readings and holds the
	// agents of a provider near its limit (v0.13).
	Quota QuotaConfig
	// Login tells the person of an expired login (login-updates 2).
	Login LoginConfig
	// Context publishes each verified agent's context fill to {p}:context
	// (context-alert); a nil Read turns it off.
	Context ContextConfig
	// Memory publishes each agent's memory cap with its observation and
	// tells the escalation target of an agent near it (agent-resource-limits
	// §5, step 3e).
	Memory MemoryConfig
	// Clear is the auto-clear after a declared hand-off (lifecycle part B).
	Clear ClearConfig
	// Tokens records proved sessions and counts their transcripts into
	// {p}:tokens (tokens.go); an empty Root turns it off.
	Tokens TokensConfig
	// Observe, when positive, is how often every verified pane is inspected
	// and published to {p}:observed (ObserveEvery in the services; 0 = off).
	Observe time.Duration
	// Prompt rings the desktop once per episode of a pane shown blocked on its
	// client's own prompt (prompt-notify; a zero Grace turns it off).
	Prompt PromptConfig
	// ClientProbe tells whether the client an agent runs has been updated on
	// disk (clientupdate.go; nil = the real probe: metadata only, never the
	// client run). known=false: it cannot tell.
	ClientProbe func(bus.AgentSnapshot) (*bus.ClientUpdate, bool)
	// ReloadPolicy is the project's reload policy (sentinel.reload: on,
	// propose or off), read at each client-update send so a change applies
	// without a restart (auto-reload). nil reads on.
	ReloadPolicy func() string
	// ClientProbeEvery is the probe's throttle per agent (0 = one minute).
	ClientProbeEvery time.Duration
	// Health runs deterministic checks in a separate bounded goroutine. Nil
	// Checks leaves the scheduler disabled for callers that do not configure it.
	Health HealthConfig
	// History archives the streams to day files (history.go); off unless
	// Dir and KeepDays are set.
	History HistoryConfig
	// PopRetire tells the escalation target when a pop's work is done
	// (popretire.go); off unless On.
	PopRetire PopRetireConfig
	// ParkStop stops a parking agent (cleaning-up-agents §4.3), every write
	// fenced by token; nil: no park pass (an intent then only holds its
	// wake line, never forever: the agent's next status of work drops none,
	// but a test runtime has no terminal to close).
	ParkStop func(ctx context.Context, token, role string, p bus.Park) ParkStop
	// ParkWake relaunches a parked agent on its session, proof included, every
	// write fenced by token (cleaning-up-agents §5); it runs beside the loop.
	// nil: what lands for a parked agent is judged as for any gone pane.
	ParkWake func(ctx context.Context, token, role string, p bus.Park, old bus.AgentSnapshot) ParkWake
	// Backup is the daily backup chore (backupchore.go); off without a pass.
	Backup BackupConfig
	// Notify is the notifications chore (notifychore.go); off without a pass.
	Notify NotifyConfig
	// MergeQueue is the merge queue's chore (mergequeuechore.go); off without a pass.
	MergeQueue MergeQueueConfig
	// SelfRepair is the self-repair watcher's chore (selfrepairchore.go); off
	// without a pass.
	SelfRepair SelfRepairConfig
	// HostOps is the relay of host commands run inside an agent's terminal
	// (hostops.go, herdr exit §4.2); off when its Run is nil.
	HostOps HostOpsConfig
	// Relay applies the reviewer roles' outbox entries (relaychore.go,
	// reviewer-acl-user §3); off with no role.
	Relay RelayConfig
	// BgProcStart reads a pid's start for the hook records' pass
	// (bgtaskspass.go); nil: ProcStart.
	BgProcStart func(pid int) (uint64, error)
	// Drain drains a gone agent's queue when nothing ties it, instead of
	// escalating it (stale-queue-drain §3); its nil readers drain nothing.
	Drain DrainConfig
	// AutoPop starts a pop role of the team that is not running when work
	// waits for it (autopop.go); off without its readers.
	AutoPop AutoPopConfig
}

// DefaultConfig returns the spec's pinned values.
func DefaultConfig() Config {
	return Config{
		Horizon:       bus.DefaultHorizon,
		Retry:         60 * time.Second,
		EscalateAfter: 10 * time.Minute,
		Tick:          5 * time.Second,
		Lease:         15 * time.Second,
		Renew:         5 * time.Second,
		MinPTTL:       5 * time.Second,
		MaxTries:      3,
		EscalateTo:    "master",
		Log:           os.Stderr,
	}
}

// filled replaces zero fields with defaults and rejects unusable combinations.
func (c Config) filled() (Config, error) {
	d := DefaultConfig()
	for _, f := range []struct{ v, def *time.Duration }{
		{&c.Horizon, &d.Horizon}, {&c.Retry, &d.Retry}, {&c.EscalateAfter, &d.EscalateAfter},
		{&c.Tick, &d.Tick}, {&c.Lease, &d.Lease}, {&c.Renew, &d.Renew}, {&c.MinPTTL, &d.MinPTTL},
	} {
		if *f.v <= 0 {
			*f.v = *f.def
		}
	}
	if c.MaxTries <= 0 {
		c.MaxTries = d.MaxTries
	}
	if c.EscalateTo == "" {
		c.EscalateTo = d.EscalateTo
	}
	if c.Log == nil {
		c.Log = d.Log
	}
	if c.Quota.Read != nil {
		c.Quota = c.Quota.filled()
	}
	c.Health = c.Health.filled()
	if !bus.ValidName(c.EscalateTo) {
		return c, fmt.Errorf("invalid escalation recipient %q", c.EscalateTo)
	}
	if c.Renew >= c.Lease || c.MinPTTL >= c.Lease {
		return c, fmt.Errorf("renew (%v) and min PTTL (%v) must be shorter than the lease (%v)", c.Renew, c.MinPTTL, c.Lease)
	}
	return c, nil
}

// hooks are crash-injection points for tests; production leaves them nil.
type hooks struct {
	afterReserve         func()                   // the reservation is written, the prompt not sent
	afterPrompt          func()                   // the prompt returned, its outcome not recorded
	afterEscalatePending func()                   // escalated=pending is written, nothing sent
	resumeErr            func(agent string) error // a resume write fails for agent
	beforeDrain          func()                   // the pass judged a gone agent, the drain's script not run
}

// testHooks is read once when Run starts; only tests set it.
var testHooks hooks

func call(f func()) {
	if f != nil {
		f()
	}
}

// Error backoff: 1 s doubling to 30 s (spec global constraints).
var backoffMin, backoffMax = time.Second, 30 * time.Second

func randomHex(nbytes int) string {
	b := make([]byte, nbytes)
	if _, err := rand.Read(b); err != nil {
		panic("crypto/rand: " + err.Error()) // never fails on supported platforms
	}
	return hex.EncodeToString(b)
}

// Run holds the project's dispatch lease and reconciles every agent until ctx
// ends (nil), the lease is lost (ErrLeaseLost) or another dispatcher already
// runs (ErrAlreadyRunning). It keeps no durable local state: every decision is
// recomputed from Redis and the runtime, so a restart resumes where the last
// run stopped (spec §3).
func Run(ctx context.Context, b *bus.Bus, rt Runtime, cfg Config) error {
	if b == nil || rt == nil {
		return errors.New("dispatch: nil bus or runtime")
	}
	cfg, err := cfg.filled()
	if err != nil {
		return err
	}
	token := randomHex(8)
	ok, err := b.AcquireDispatch(ctx, token, cfg.Lease)
	if err != nil {
		return err
	}
	if !ok {
		return ErrAlreadyRunning
	}
	l := &loop{b: b, rt: rt, cfg: cfg, token: token, h: testHooks, last: map[string]string{},
		policy: Policy{Retry: cfg.Retry, EscalateAfter: cfg.EscalateAfter, MaxTries: cfg.MaxTries, Supported: Supported()}}

	inner, cancel := context.WithCancel(ctx)
	var lost atomic.Bool
	var wg sync.WaitGroup
	if cfg.OnLease != nil {
		cfg.OnLease(true)
	}
	defer func() {
		cancel()
		wg.Wait()
		l.bg.Wait() // an auto-pop's start and proof (autopop.go)
		rctx, rcancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer rcancel()
		_ = b.ReleaseDispatch(rctx, token) // CAS: a no-op when the lease is gone
		if cfg.OnLease != nil {
			cfg.OnLease(false)
		}
	}()

	wg.Add(1)
	go func() { // lease renewal; losing it stops the loop
		defer wg.Done()
		t := time.NewTicker(cfg.Renew)
		defer t.Stop()
		for {
			select {
			case <-inner.Done():
				return
			case <-t.C:
			}
			held, err := b.RenewDispatch(inner, token, cfg.Lease)
			if inner.Err() != nil {
				return
			}
			if err != nil {
				l.logError("", "renew lease", err)
				continue // a lease that truly lapses fails the next renew
			}
			if !held {
				lost.Store(true)
				cancel()
				return
			}
		}
	}()
	if cfg.Reboot != nil {
		if err := cfg.Reboot(inner, token); err != nil {
			if lost.Load() || errors.Is(err, bus.ErrNotHolder) {
				return ErrLeaseLost
			}
			if ctx.Err() != nil {
				return nil
			}
			return fmt.Errorf("dispatch: the reboot judgement: %w", err)
		}
	}

	if len(cfg.Health.Checks) > 0 || cfg.Health.DailyWake || cfg.Health.MiningSettings != nil {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if err := l.healthLoop(inner); errors.Is(err, ErrLeaseLost) {
				lost.Store(true)
				cancel()
			}
		}()
	}

	if cfg.History.on() {
		wg.Add(1)
		go func() {
			defer wg.Done()
			l.historyLoop(inner)
		}()
	}

	if cfg.Backup.on() {
		wg.Add(1)
		go func() {
			defer wg.Done()
			l.backupLoop(inner)
		}()
	}

	if cfg.Notify.on() {
		wg.Add(1)
		go func() {
			defer wg.Done()
			l.notifyLoop(inner)
		}()
	}

	if cfg.MergeQueue.on() {
		wg.Add(1)
		go func() {
			defer wg.Done()
			l.mergeQueueLoop(inner)
		}()
	}

	if cfg.SelfRepair.on() {
		wg.Add(1)
		go func() {
			defer wg.Done()
			l.selfRepairLoop(inner)
		}()
	}

	if cfg.HostOps.on() {
		wg.Add(1)
		go func() {
			defer wg.Done()
			l.hostOpsLoop(inner)
		}()
	}

	if cfg.Relay.on() {
		wg.Add(1)
		go func() {
			defer wg.Done()
			l.relayLoop(inner)
		}()
	}

	signal := make(chan struct{}, 1)
	wg.Add(1)
	go func() { // XREAD BLOCK on {p}:cmd from "$": a latency signal only
		defer wg.Done()
		for inner.Err() == nil {
			err := b.TailFrom(inner, map[string]string{bus.StreamKey(b.Project(), "cmd"): "$"}, []string{"cmd"},
				func(bus.Event) {
					select {
					case signal <- struct{}{}:
					default:
					}
				})
			if inner.Err() != nil {
				return
			}
			l.logError("", "tail cmd", err)
			select {
			case <-inner.Done():
				return
			case <-time.After(backoffMin):
			}
		}
	}()

	var backoff time.Duration
	for {
		l.pausedPass = false
		err := l.reconcile(inner)
		l.passed.Store(!l.pausedPass)
		switch {
		case lost.Load(), errors.Is(err, bus.ErrNotHolder), errors.Is(err, ErrLeaseLost):
			return ErrLeaseLost
		case ctx.Err() != nil:
			return nil
		}
		wait := cfg.Tick
		if err != nil {
			l.logError("", "reconcile", err)
			backoff = min(max(2*backoff, backoffMin), backoffMax)
			wait = backoff
		} else {
			backoff = 0
		}
		timer := time.NewTimer(wait)
		sig := signal
		if err != nil {
			sig = nil // an error backs off; new entries do not cut it short
		}
		select {
		case <-inner.Done():
		case <-sig:
		case <-timer.C:
		}
		timer.Stop()
		if lost.Load() {
			return ErrLeaseLost
		}
		if ctx.Err() != nil {
			return nil
		}
	}
}

type loop struct {
	b       *bus.Bus
	rt      Runtime
	cfg     Config
	token   string
	policy  Policy
	history historyState // the archive chore's writer (history.go)
	h       hooks

	logMu sync.Mutex
	last  map[string]string // agent → last logged decision, so a steady state logs once

	quota     quotaState
	contextAt time.Time                  // the last context publication (contextPass)
	ctxFills  map[string]bus.ContextFill // that publication
	ctxFresh  bool                       // not yet judged by contextAlerts
	tokens    tokensState                // the tokens pass's scan and throttles (tokens.go)

	observedAt time.Time                    // last observePass (local clock: a throttle, never persisted)
	snaps      map[string]bus.AgentSnapshot // this pass's snapshots
	obs        map[string]Observation       // the last observation written
	obsFresh   bool                         // not yet judged by promptNotices
	probes     map[string]probeResult       // the last client probe per agent (a once-a-minute throttle)
	cleared    map[string]bool              // agents /clear was typed into this pass (clear.go)
	compactWhy map[string]string            // each agent's last auto-compact reason, logged on change (compact.go)

	episodes  map[string]agentstate.Episode    // each agent's blocked episode, on a host (hostevents.go)
	bgSkips   map[string]string                // the last background skip per agent and action
	bgPass    map[string]map[string]bgSkipFact // this pass's background skips, by action then agent (bgskip.go)
	loginAt   time.Time                        // the last login-expiry read (local clock: a throttle)
	loginDirs map[string]loginDir              // each Claude config directory's last credentials read (loginexpiry.go)
	loginRes  loginResults                     // the last credentials pass, read by the login-expiry check
	loginHeld map[string]bool                  // agents with a login hold (hold-login:<agent>), as of the last login pass
	mem       memState                         // the memory episodes' clocks (memory.go)
	bgTasksAt time.Time                        // the last hook records' pass (local clock: a throttle, bgtaskspass.go)

	// passed: a pass that no pause stopped has ended, well or not, since the start or
	// the last pause: each role that it starts has its record.
	passed     atomic.Bool
	pausedPass bool // the pass in hand was stopped by a pause; the loop's own

	ap   autoPopState   // the auto-pop's team, starts in flight and next tries (autopop.go)
	apMu sync.Mutex     // guards ap.running and ap.next: a start runs beside the loop
	pw   parkWakeState  // the parked agents being relaunched, and their next tries (park.go)
	bg   sync.WaitGroup // the starts running beside the loop, waited for when Run ends
}

// reconcile visits every agent the bus knows of: registered (snapshot), with a
// consumer group, or addressed by a retained cmd entry. A lease error ends the
// pass at once; any other error is logged and the pass goes on to the next
// agent, returning the first error so Run backs off.
func (l *loop) reconcile(ctx context.Context) error {
	snaps, err := l.b.Agents(ctx)
	if err != nil {
		return err
	}
	l.snaps = snaps
	l.ap.team, l.ap.teamRead = nil, false // read again, once, when a pass needs it
	l.ap.gates = nil
	if l.cfg.AutoPop.on() && l.cfg.AutoPop.GateStarts != nil {
		l.ap.gates = l.cfg.AutoPop.GateStarts()
	}
	// Quota first: it may set or end a quota pause, and its holds must apply
	// even when the pause cannot be read (paused() fails open).
	if err := l.quotaPass(ctx, snaps); err != nil {
		if errors.Is(err, bus.ErrNotHolder) {
			return err
		}
		l.logError("", "quota", err)
	}
	if err := l.contextPass(ctx, snaps); err != nil {
		if errors.Is(err, bus.ErrNotHolder) {
			return err
		}
		l.logError("", "context", err)
	}
	if err := l.tokensPass(ctx, snaps); err != nil {
		if errors.Is(err, bus.ErrNotHolder) {
			return err
		}
		l.logError("", "tokens", err)
	}
	if err := l.handoffPass(ctx, snaps); err != nil {
		if errors.Is(err, bus.ErrNotHolder) {
			return err
		}
		l.logError("", "handoff", err)
	}
	// Before the pause too: an ended process's hook record is no work, and
	// its deletion wakes nobody.
	if err := l.bgTasksPass(ctx); err != nil {
		if errors.Is(err, bus.ErrNotHolder) {
			return err
		}
		l.logError("", "bgtasks", err)
	}
	// Before the pause: the person learns of an expired login either way.
	if err := l.loginPass(ctx); err != nil {
		if errors.Is(err, bus.ErrNotHolder) {
			return err
		}
		l.logError("", "login", err)
	}
	if paused, err := l.paused(ctx); err != nil || paused {
		l.pausedPass = paused
		if err == nil { // paused: neither pass skips anything, so no episode goes on
			err = l.bgEndEpisodes(ctx, "auto-clear", "pop-retire")
		}
		return err
	}
	// The clear runs after the pause check (a paused project is not cleared)
	// and before the void-record sweep's next pass judges a cleared record.
	if err := l.clearPass(ctx, snaps); err != nil {
		if errors.Is(err, bus.ErrNotHolder) {
			return err
		}
		l.logError("", "clear", err)
	}
	// A paused project ends no pop (condition 11).
	if err := l.popRetirePass(ctx, snaps); err != nil {
		if errors.Is(err, bus.ErrNotHolder) {
			return err
		}
		l.logError("", "pop retire", err)
	}
	// A pop role seen running resets its auto-pop stop (auto-pop §3.3).
	if err := l.autoPopRegisteredPass(ctx, snaps); err != nil {
		if errors.Is(err, bus.ErrNotHolder) {
			return err
		}
		l.logError("", "auto-pop", err)
	}
	// Nor stops a parking agent (cleaning-up-agents §4.3).
	if err := l.parkPass(ctx, snaps); err != nil {
		if errors.Is(err, bus.ErrNotHolder) {
			return err
		}
		l.logError("", "park", err)
	}
	// A paused project alerts nobody: the fills wait, still published.
	if err := l.contextAlerts(ctx); err != nil {
		if errors.Is(err, bus.ErrNotHolder) {
			return err
		}
		l.logError("", "context alert", err)
	}
	// Observation only reads panes; a paused project skips it (and its cost).
	if err := l.observePass(ctx, snaps); err != nil {
		if errors.Is(err, bus.ErrNotHolder) {
			return err
		}
		l.logError("", "observe", err)
	}
	if err := l.promptNotices(ctx, snaps); err != nil {
		if errors.Is(err, bus.ErrNotHolder) {
			return err
		}
		l.logError("", "prompt notify", err)
	}
	groups, err := l.b.GroupNames(ctx)
	if err != nil {
		return err
	}
	targets, humanSenders, err := l.b.CmdTargetsAndHumanSenders(ctx)
	if err != nil {
		return err
	}
	hasGroup, isTarget := map[string]bool{}, map[string]bool{}
	humanIdentity := make(map[string]bool, len(humanSenders))
	for _, name := range humanSenders {
		humanIdentity[name] = true
	}
	if bus.ValidName(l.cfg.Person) { // known without the stream, which is capped (reviewer-codex)
		humanIdentity[l.cfg.Person] = true
	}
	names := map[string]bool{}
	for a := range snaps {
		names[a] = true
	}
	for _, g := range groups {
		hasGroup[g], names[g] = true, true
	}
	for _, t := range targets {
		isTarget[t], names[t] = true, true
	}
	for role := range l.ap.gates { // a retired pop owing a gate, its challenge trimmed from the targets
		names[role] = true
	}
	sorted := make([]string, 0, len(names))
	for a := range names {
		// A system target (people, agentbus, retro) is never an agent, even
		// with a group an older dispatcher made for it (escalate-agentbus-noise).
		if bus.ValidName(a) && !bus.SystemTarget(a) {
			sorted = append(sorted, a)
		}
	}
	sort.Strings(sorted)

	var first error
	for _, a := range sorted {
		// A registered agent stays an agent, unless its entry borrows another
		// agent's terminal (the person's name written from master's pane), or
		// is under the person's recorded name at all: written from the
		// person's own shell (no terminal, foureyes), or a pre-#590 record from
		// an old holder's terminal that no agent shares now (person-never-agent).
		if _, agent := snaps[a]; humanIdentity[a] && (!agent || bus.BorrowedTerminal(a, snaps) || a == l.cfg.Person) {
			l.logOnce(a, map[string]any{"agent": a, "action": "none", "reason": "target is a human identity"})
			continue
		}
		var snap *bus.AgentSnapshot
		if s, ok := snaps[a]; ok {
			snap = &s
		}
		if why := l.heldReason(a, snap); why != "" { // its provider at its limit, or its login expired: no prompt, no escalation
			reason := "quota held: " + snap.Provider
			if why == bus.HeldLogin {
				reason = "login held"
			}
			l.logOnce(a, map[string]any{"agent": a, "action": "none", "reason": reason})
			continue
		}
		if l.cleared[a] { // /clear was typed this pass: nothing else into that pane until the next
			continue
		}
		err := l.agent(ctx, a, snap, hasGroup[a], isTarget[a])
		if err == nil {
			continue
		}
		if errors.Is(err, bus.ErrNotHolder) || errors.Is(err, ErrLeaseLost) || ctx.Err() != nil {
			return err
		}
		l.logError(a, "reconcile agent", err)
		if first == nil {
			first = err
		}
	}
	return first
}

// step is one agent's state for this pass.
type step struct {
	agent  string
	snap   *bus.AgentSnapshot
	o      bus.Obligation
	w      bus.WakeRecord // stored record (zero when none)
	exists bool
	x      Input
	// trigger is the owed entry that may start a pop of the team (auto-pop §3).
	trigger bus.OwedEntry
	park    *bus.Park // the record of a parked agent the dispatcher can relaunch
}

// ages sets the step's times from now: since its wake, and the oldest owed
// entry's age, each saturated, never wrapped (CodeQL, reviewer-codex).
func (s *step) ages(now time.Time) {
	if s.exists && s.w.At != 0 {
		s.x.SinceWake = ageSince(now, s.w.At)
	}
	if ms, ok := idMillis(s.o.OldestID); ok && s.o.OldestID != "" {
		s.x.OldestAge = ageSince(now, ms)
	}
}

func (l *loop) agent(ctx context.Context, agent string, snap *bus.AgentSnapshot, hasGroup, isTarget bool) error {
	if !hasGroup && isTarget {
		if err := l.b.FencedEnsureGroup(ctx, l.token, agent, l.cfg.Horizon); err != nil {
			return err
		}
	}
	o, err := l.b.Obligation(ctx, agent, l.cfg.Horizon)
	if err != nil {
		return err
	}
	w, exists, err := l.b.Wake(ctx, agent)
	if err != nil {
		return err
	}
	_, gate := l.ap.gates[agent]
	if !o.Wakes() && !exists && !o.GapPossible && !gate {
		return nil // nothing owed, nothing recorded, no gate start: no writes, no log
	}
	// v0.15 §6.2: a pane being replaced by `agentbus swap` is never prompted
	// nor escalated about; the new process gets its turn once the intent goes.
	if swapping, err := l.b.Swapping(ctx, agent); err != nil {
		return err
	} else if swapping {
		l.logOnce(agent, map[string]any{"agent": agent, "action": "none", "reason": "swap in progress"})
		return nil
	}
	// cleaning-up-agents §4.3: an agent leaving on a park intent is never
	// prompted nor escalated about; the stop judges what came in, and drops
	// the intent if it must be handled. A corrupt record wakes as
	// usual; one the broker did not give is read again at the next pass, since
	// it may say that nothing is typed here (§5.4).
	var park *bus.Park
	if snap != nil {
		if p, err := l.b.ParkOf(ctx, agent); err != nil && !errors.Is(err, bus.ErrParkCorrupt) {
			return err
		} else if err != nil {
			l.logError(agent, "park record", err)
		} else if p != nil && p.Leaving(*snap) {
			l.logOnce(agent, map[string]any{"agent": agent, "action": "none", "reason": "park intent: the stop judges it"})
			return nil
		} else if p != nil && p.Parked && l.cfg.ParkWake != nil {
			unproved, err := l.b.ParkUnproved(ctx, agent, *p, *snap)
			if err != nil {
				return err
			}
			if unproved || p.Names(*snap) { // the parked process, or a relaunch's left without its proof: never typed to
				park = p
			}
		}
	}
	armed, err := l.b.Armed(ctx, agent)
	if err != nil {
		return err
	}
	now, err := l.b.ServerTime(ctx)
	if err != nil {
		return err
	}
	s := &step{agent: agent, snap: snap, o: o, w: w, exists: exists, park: park}
	s.x = Input{Obligation: o, Armed: armed, Snap: snap, Who: l.b.Project() + "/" + agent, Parked: park != nil}
	if snap == nil { // retired on purpose, its group kept (retire-forget-roster)
		if s.x.Retired, err = l.b.RetiredForgotten(ctx, agent); err != nil {
			return err
		}
	}
	if exists {
		s.x.Wake = &s.w
	}
	s.ages(now)
	if park == nil { // a parked pop is relaunched as parked, never by auto-pop
		if err := l.autoPopInput(ctx, s); err != nil {
			return err
		}
	}

	// Rules 1–6 never look at the pane; inspect only when Decide gets past them,
	// or first when an escalation caused by the pane's state may have ended
	// (rule 3 needs the inspection to re-arm it; a pending one is replayed
	// without).
	inspected := false
	if exists && w.Escalated == "true" && EscCause(w) != "" || s.x.AutoPop && s.x.Trigger != "" && snap != nil {
		s.x.In, inspected = l.inspect(ctx, snap), true // auto-pop: a gone pane starts the role before rule 3
	}
	d := Decide(l.policy, s.x)
	if d.Rule >= 7 && !inspected {
		s.x.In = l.inspect(ctx, snap)
		d = Decide(l.policy, s.x)
	}
	if err := l.act(ctx, s, d); err != nil {
		return err
	}
	return l.gap(ctx, s)
}

func (l *loop) inspect(ctx context.Context, snap *bus.AgentSnapshot) Inspection {
	if snap == nil || snap.Pane == "" {
		return Inspection{Err: errors.New("no terminal registered")}
	}
	return l.rt.Inspect(ctx, snap.Pane)
}

// put writes rec as the agent's record and remembers it for the rest of the pass.
func (l *loop) put(ctx context.Context, s *step, rec bus.WakeRecord) error {
	if err := l.b.PutWake(ctx, s.agent, l.token, rec); err != nil {
		return err
	}
	s.w, s.exists = rec, true
	return nil
}

// base is the stored record with a reset applied (controller ruling 2): on
// progress or identity change, tries and escalated clear and the progress
// marks and identity are taken from now, so the write that follows becomes
// the new baseline.
func (s *step) base(d Decision) bus.WakeRecord {
	r := s.w
	r.Drained = s.drained()
	if d.ResetTries {
		r.Tries, r.Escalated, r.EscCause = 0, "", ""
		if d.EscEnded { // act sent its resolved; a new message alone carries it (stale-queue-drain §2)
			r.EscID = ""
		}
		r.LastDelivered, r.PendingTotal = s.o.LastDelivered, s.o.PendingTotal
		r.PID, r.PIDStart = 0, 0
		if s.snap != nil {
			r.PID, r.PIDStart = s.snap.PID, s.snap.PIDStart
		}
	}
	return r
}

// drained: the agent made progress since its last wake, on an earlier pass
// (recorded, since the marks have moved) or as this one reads it.
func (s *step) drained() bool { return s.w.Drained || Progressed(&s.w, s.o) }

func (l *loop) act(ctx context.Context, s *step, d Decision) error {
	if d.Action == ActEscalate && d.Rule >= 6 && l.pw.settling(s.agent) { // just relaunched from its park: its client is starting
		d.Action, d.Cause = ActDefer, ""
	}
	if err := l.identityNotice(ctx, s, d); err != nil {
		return err
	}
	if err := l.focusNotice(ctx, s, d); err != nil {
		return err
	}
	if d.EscEnded { // before any write drops esc_id: a failed send keeps it for the next pass
		if err := l.resolve(ctx, s.agent, s.w.EscID, d.Reason); err != nil {
			return err
		}
	}
	switch d.Action {
	case ActNone:
		l.logDecision(s, d)
		if d.Clear && s.exists {
			return l.clear(ctx, s)
		}
		return nil
	case ActDefer:
		l.logDecision(s, d)
		return l.deferTo(ctx, s, d)
	case ActEscalate:
		return l.escalate(ctx, s, d)
	case ActPrompt:
		return l.prompt(ctx, s, d)
	case ActStart:
		return l.autoPop(ctx, s, d)
	case ActRelaunch:
		l.parkWake(ctx, s, d)
		return nil
	}
	return fmt.Errorf("unknown action %v", d.Action)
}

// clear is rule 1 (controller ruling 1): never delete the record — that would
// erase the retry window — but reset it, keeping At, the identity and the gap
// flag. Written only when it is not already in that state.
func (l *loop) clear(ctx context.Context, s *step) error {
	if err := l.resolve(ctx, s.agent, s.w.EscID, "no obligation left"); err != nil {
		return err
	}
	r := s.w
	r.State, r.Tries, r.Escalated, r.EscCause, r.Reason, r.HighID, r.EscID = "clear", 0, "", "", "", "", ""
	r.Drained = s.drained()
	r.LastDelivered, r.PendingTotal = s.o.LastDelivered, s.o.PendingTotal
	if r == s.w {
		return nil
	}
	return l.put(ctx, s, r)
}

// deferTo keeps At, tries, the progress marks and escalated (ruling 3) and
// records why; an unchanged record is not rewritten.
func (l *loop) deferTo(ctx context.Context, s *step, d Decision) error {
	r := s.base(d)
	r.State, r.Reason = "deferred", d.Reason
	if s.exists && r == s.w {
		return nil
	}
	return l.put(ctx, s, r)
}

// prompt is spec §3.3: re-check, reserve (fenced, server-windowed), confirm
// the lease, prompt, record the outcome.
func (l *loop) prompt(ctx context.Context, s *step, d Decision) error {
	// Step 0: readiness and focus can change between the inspection and now,
	// and a swap may have begun.
	if swapping, err := l.b.Swapping(ctx, s.agent); err != nil || swapping {
		if err == nil {
			l.logOnce(s.agent, map[string]any{"agent": s.agent, "action": "none", "reason": "swap in progress"})
		}
		return err
	}
	s.x.In = l.inspect(ctx, s.snap)
	if d2 := Decide(l.policy, s.x); d2.Action != ActPrompt {
		return l.act(ctx, s, d2)
	}

	next := s.base(d)
	next.State, next.Reason, next.HighID = "prompting", d.Reason, s.o.HighID
	next.Tries = s.w.Tries + 1
	if d.ResetTries {
		next.Tries = 1
	}
	next.LastDelivered, next.PendingTotal = s.o.LastDelivered, s.o.PendingTotal
	next.PID, next.PIDStart = s.snap.PID, s.snap.PIDStart
	next.Drained = false
	window := l.cfg.Retry
	if d.Early { // the wake this pass read is that old at least; a newer one still refuses
		window = s.x.SinceWake
	}
	stored, reserved, err := l.b.ReserveWake(ctx, s.agent, l.token, next, window, l.cfg.MinPTTL)
	if errors.Is(err, bus.ErrPaused) {
		// A pause (a suspend included) written since this pass read the
		// project: nothing reserved, nothing typed; the next pass stops at it.
		l.logOnce(s.agent, map[string]any{"agent": s.agent, "action": "none", "reason": "paused"})
		return nil
	}
	if err != nil {
		return err
	}
	if !reserved {
		// Ruling 4: the server refused (window still open, or too little lease
		// left): no prompt; defer on the stored record.
		s.w, s.exists = stored, stored != (bus.WakeRecord{})
		dd := Decision{Action: ActDefer, Rule: 5, Reason: "retry window", ResetTries: d.ResetTries}
		l.logDecision(s, dd)
		return l.deferTo(ctx, s, dd)
	}
	s.w, s.exists = stored, true
	call(l.h.afterReserve)

	held, err := l.b.HoldsDispatch(ctx, l.token)
	if err != nil {
		return err
	}
	if !held {
		return ErrLeaseLost
	}
	// The last look at the swap intent, after the reservation: a swap that
	// begins from here on sees this record "prompting" and waits for it.
	if swapping, err := l.b.Swapping(ctx, s.agent); err != nil || swapping {
		if err == nil {
			l.logOnce(s.agent, map[string]any{"agent": s.agent, "action": "none", "reason": "swap in progress"})
			r := stored
			r.State, r.Reason = "deferred", "swap in progress"
			return l.put(ctx, s, r)
		}
		return err
	}
	nonce := randomHex(3)
	observed, perr := false, error(nil)
	if line, err := termhost.WakeLine(l.b.Project(), s.agent, s.o.Size(), nonce); err != nil {
		perr = err // never typed: the agent's name or the count fails the line's rules
	} else {
		observed, perr = l.rt.Prompt(ctx, s.snap.Pane, line)
	}
	call(l.h.afterPrompt)
	if ctx.Err() != nil {
		return ctx.Err() // stopping: the reservation already bounds a retry
	}
	l.logDecision(s, d)
	r := stored
	r.State = "prompted"
	if !observed || perr != nil {
		r.State = "unobserved"
	}
	if perr != nil {
		r.Reason = "prompt error: " + perr.Error()
		l.logError(s.agent, "prompt", perr)
	}
	if err := l.put(ctx, s, r); err != nil {
		return err
	}
	// After the record (foureyes): a failed notice never leaves it "prompting".
	return l.promptOutcome(ctx, s.agent, observed, perr)
}

// escalate is spec §3.4: escalated=pending (fenced) → escalation cmd to the
// recipient role (skipped when the stuck agent is the recipient) + notify →
// escalated=true. A crash in between resends once on restart (Decide rule 3).
func (l *loop) escalate(ctx context.Context, s *step, d Decision) error {
	if drained, err := l.drainGone(ctx, s, d); err != nil || drained {
		return err // a gone agent's untied queue: drained, nothing to escalate (stale-queue-drain §3)
	}
	l.logDecision(s, d)
	r := s.base(d)
	if r.LastDelivered == "" && r.PendingTotal == 0 {
		// No reservation ever set a baseline: take one now, so progress after
		// the escalation can be told apart from none (rule 3).
		r.LastDelivered, r.PendingTotal = s.o.LastDelivered, s.o.PendingTotal
	}
	if r.State == "" {
		r.State = "deferred"
	}
	r.Escalated, r.Reason = "pending", d.Reason
	if d.Rule != 3 { // a replay keeps the cause and the high id recorded with the first attempt
		r.EscCause = d.Cause
		r.HighID = s.o.HighID // the obligation escalated, once: a newer message re-opens the wake
	}

	if !s.exists || r != s.w {
		if err := l.put(ctx, s, r); err != nil {
			return err
		}
	}
	call(l.h.afterEscalatePending)
	if ctx.Err() != nil {
		return ctx.Err()
	}

	body := fmt.Sprintf("%s: %s; %d waiting, oldest %s", s.agent, d.Reason, s.o.Size(), s.o.OldestID)
	note := body
	notify := l.b.FencedNotify
	if why := l.recipientCannotAct(s.agent); why != "" {
		// This escalation replaces a carried one too, though it writes no
		// cmd: resolve the carried id and keep none (reviewer-codex r1).
		if err := l.resolve(ctx, s.agent, r.EscID, "replaced by a new escalation, notified only"); err != nil {
			return err
		}
		r.EscID = ""
		notify = l.b.FencedNotifyForPerson // only the person can act: busmon marks it unread
		// Nobody on the bus can act: the notify is for the person (busmon).
		note = "⚠ " + body + " (" + why + ")"
		if strings.HasPrefix(d.Reason, "agent blocked") && s.snap != nil && s.snap.Pane != "" {
			note += ": its client is asking something in its tab (pane " + s.snap.Pane + "), answer it there"
		}
	} else {
		// A carried escalation (a new message re-opened the wake) is replaced
		// by this one: resolve it first (stale-queue-drain §2).
		if err := l.resolve(ctx, s.agent, r.EscID, "replaced by a new escalation"); err != nil {
			return err
		}
		id, err := l.b.FencedEscalation(ctx, l.token, dispatchFrom, l.cfg.EscalateTo, s.agent, body)
		if err != nil {
			return err
		}
		r.EscID = id
	}
	if _, err := notify(ctx, l.token, dispatchFrom, note); err != nil {
		return err
	}
	r.Escalated = "true"
	return l.put(ctx, s, r)
}

// resolve sends the resolved cmd for agent's escalation escID, once
// (stale-queue-drain §2): wake=no, to the escalation target, ref = escID.
// Nothing when escID is "" (no escalation was sent, or it was resolved).
func (l *loop) resolve(ctx context.Context, agent, escID, why string) error {
	if escID == "" {
		return nil
	}
	text := fmt.Sprintf("%s: escalation %s is over (%s)", agent, escID, why)
	sent, err := l.b.FencedResolvedOnce(ctx, l.token, dispatchFrom, l.cfg.EscalateTo, agent, escID, text)
	if err != nil {
		return err
	}
	if sent {
		l.log(map[string]any{"agent": agent, "action": "resolved", "ref": escID, "to": l.cfg.EscalateTo, "reason": why})
	}
	return nil
}

// recipientCannotAct says why the escalation target cannot act on agent's
// escalation (v0.15 §14), or "": the agent is the target itself, or the
// target's provider is held, or its own tab was last seen blocked.
func (l *loop) recipientCannotAct(agent string) string {
	t := l.cfg.EscalateTo
	if agent == t {
		return "the escalation recipient itself is stuck"
	}
	var snap *bus.AgentSnapshot
	if s, ok := l.snaps[t]; ok {
		snap = &s
	}
	o, seen := l.obs[t]
	return CannotAct(t, l.heldReason(t, snap), seen && o.State == "blocked")
}

// CannotAct is the escalation target's reason it cannot act, or "": its
// provider is held, or its own tab was last seen blocked. Pure, so the
// health loop's stall guard applies the same rule without sharing the
// reconciliation's state.
func CannotAct(target, held string, blocked bool) string {
	switch {
	case held == bus.HeldLogin:
		return target + " is held: its Claude login expired"
	case held != "":
		return target + " is held by its provider's limit"
	case blocked:
		return target + "'s own tab is blocked"
	}
	return ""
}

// gap sends the one notify of a possible trim-before-read (spec §6) and
// persists the flag in the wake record.
func (l *loop) gap(ctx context.Context, s *step) error {
	if !s.o.GapPossible || s.w.GapNotified {
		return nil
	}
	msg := fmt.Sprintf("%s: entries may have been trimmed from the cmd stream before %s read them (group cursor %s)",
		s.agent, s.agent, s.o.LastDelivered)
	if _, err := l.b.FencedNotify(ctx, l.token, dispatchFrom, msg); err != nil {
		return err
	}
	r := s.w
	if !s.exists {
		r.State, r.LastDelivered, r.PendingTotal = "clear", s.o.LastDelivered, s.o.PendingTotal
	}
	r.GapNotified = true
	l.log(map[string]any{"agent": s.agent, "action": "notify", "reason": "gap possible", "high_id": s.o.HighID})
	return l.put(ctx, s, r)
}

// logDecision writes one JSON line per decision; a decision identical to the
// agent's previous one is not repeated (prompts and escalations always are).
func (l *loop) logDecision(s *step, d Decision) {
	key := fmt.Sprintf("%v|%d|%s", d.Action, d.Rule, d.Reason)
	l.logMu.Lock()
	same := l.last[s.agent] == key
	l.last[s.agent] = key
	l.logMu.Unlock()
	if same && d.Action != ActPrompt && d.Action != ActEscalate {
		return
	}
	var latency int64
	if s.o.OldestID != "" {
		latency = s.x.OldestAge.Milliseconds()
	}
	l.log(map[string]any{"agent": s.agent, "action": d.Action.String(), "rule": d.Rule,
		"reason": d.Reason, "high_id": s.o.HighID, "latency_ms": latency})
}

func (l *loop) logError(agent, op string, err error) {
	l.log(map[string]any{"agent": agent, "op": op, "error": err.Error()})
}

// log writes one JSON line; "ts" is its local time in RFC 3339 with the zone,
// the clock of the service's own text lines (services-restart-buttons §4, Q3).
func (l *loop) log(v map[string]any) {
	v["ts"] = time.Now().Format(time.RFC3339)
	line, err := json.Marshal(v)
	if err != nil {
		return
	}
	l.logMu.Lock()
	defer l.logMu.Unlock()
	_, _ = l.cfg.Log.Write(append(line, '\n'))
}

// paused handles a project pause: while it runs nobody is woken or escalated
// (the pass stops here); once due, one fenced script ends it and sends the
// resume directive, and the pass goes on, so that directive wakes its target.
func (l *loop) paused(ctx context.Context) (bool, error) {
	p, err := l.b.Pause(ctx)
	if err != nil || p == nil {
		if err != nil {
			l.logError("", "read pause", err)
		}
		return false, nil
	}
	id, err := l.b.FencedResume(ctx, l.token, dispatchFrom)
	switch {
	case errors.Is(err, bus.ErrNotHolder):
		return true, err
	case err != nil:
		l.logError("", "resume", err)
		return true, nil
	case id != "":
		l.log(map[string]any{"action": "resume", "notify": p.Notify, "id": id})
		l.logMu.Lock()
		delete(l.last, "")
		l.logMu.Unlock()
		return false, nil
	}
	key := fmt.Sprintf("paused|%d", p.Until)
	l.logMu.Lock()
	same := l.last[""] == key
	l.last[""] = key
	l.logMu.Unlock()
	if !same {
		l.log(map[string]any{"action": "paused", "until": p.UntilTime().Format(time.RFC3339), "reason": p.Reason})
	}
	return true, nil
}
