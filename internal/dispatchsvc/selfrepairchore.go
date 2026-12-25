package dispatchsvc

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"sync"
	"time"

	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/config"
	"github.com/netbja/agent-bus-monitor/dispatch"
	"github.com/netbja/agent-bus-monitor/health"
	"github.com/netbja/agent-bus-monitor/holder"
	"github.com/netbja/agent-bus-monitor/notify"
	"github.com/netbja/agent-bus-monitor/relaunch"
	"github.com/netbja/agent-bus-monitor/rolecfg"
	"github.com/netbja/agent-bus-monitor/selfrepair"
	"github.com/netbja/agent-bus-monitor/termhost"
)

// The self-repair watcher's pass (spec
// docs/superpowers/specs/2026-11-09-self-repair-watcher-design.md, step 6b):
// the dispatch service gathers the facts of the template's agents, decides
// (selfrepair.Decide), and in on mode acts (selfrepairact.go, step 7b): the
// relaunch, its proof, the crash loop, the reports to master. Shadow records
// the would-be act in the ledger only; off never runs the pass.

const (
	// selfRepairGrace: dead this long, by Redis TIME, before R1 acts (4.1).
	selfRepairGrace = 60 * time.Second
	// providerFreshFor: a provider whose quota reader (or a local model whose
	// endpoint check) succeeded within this long can carry a relaunch (4.1.4).
	providerFreshFor = 5 * time.Minute
	// selfRepairStale: the shadow's check reads unknown once its pass has not
	// run for this long (the chore runs every dispatch.SelfRepairEvery).
	selfRepairStale = 2 * time.Minute
)

// selfRepairReads are one pass's reads from the bus and the project's files.
type selfRepairReads struct {
	Now       time.Time // Redis TIME
	Snaps     map[string]bus.AgentSnapshot
	Pause     *bus.PauseRecord                // nil: none
	Marks     map[string]string               // {p}:quota: holds, clears, pops told done
	Budgets   map[string]bus.BudgetSnapshot   // provider readings
	Health    map[string]health.Record        // the stored checks (llm-endpoint)
	Intents   map[string]bus.SwapIntent       // the template roles' held intents
	Tabs      []relaunch.Tab                  // the project's template
	Required  map[string]bool                 // roles.toml's required
	Pops      map[string]bool                 // roles.toml's pop tier
	Past      map[string]bus.SelfRepairRecord // each role's attempts, failed proofs, crash loop (step 7)
	Own       map[string]rolecfg.Profile      // each role's own profile: what a relaunch must prove
	Fallbacks map[string]bus.FallbackRecord   // roles on a quota fallback profile
	Manifest  *rolecfg.Manifest               // the local roles.toml: a resume record's allowed profiles
	Resumes   map[string]bus.ResumeRecord     // {p}:resume
	Parked    map[string]bool                 // agents a park record names, or whose record cannot be read (cleaning-up-agents §4.1)
	// After a reboot (reboot-resume §5): this host's boot and {p}:reboot
	// (nil: none).
	Boot   string
	Reboot *bus.RebootRecord
}

// thisBoot is the reads' reboot record when it is this boot's.
func (r selfRepairReads) thisBoot() (bus.RebootRecord, bool) {
	if r.Reboot == nil || r.Boot == "" || r.Reboot.Boot != r.Boot {
		return bus.RebootRecord{}, false
	}
	return *r.Reboot, true
}

// rebootHold is why this boot's reboot record holds every relaunch ("" when
// it does not: none, another boot's, or restarting).
func rebootHold(r selfRepairReads) string {
	rec, ok := r.thisBoot()
	if !ok {
		return ""
	}
	switch rec.Verdict {
	case bus.RebootRestarting:
		return ""
	case bus.RebootIntentional:
		return "after a clean restart of this machine: the person relaunches (agentbus up --resume)"
	case bus.RebootSuspended:
		return "suspended before this machine restarted: the person resumes (agentbus resume)"
	case bus.RebootUnplanned:
		return "after an unexpected stop of this machine, not restarted (" + rec.Why + "): the person relaunches (agentbus up --resume)"
	case bus.RebootStopped:
		return "stopped after this machine restarted (" + rec.Why + "): the person resumes (agentbus resume)"
	}
	return "after a restart of this machine (" + rec.Verdict + "): the person relaunches"
}

// rebootDeath: role's death is a reboot death, relaunched by this boot's
// restarting verdict: its proof predates the judgement (reboot-resume §3.1;
// R5 never counts it).
func rebootDeath(r selfRepairReads, role string) bool {
	rec, ok := r.thisBoot()
	return ok && rec.Verdict == bus.RebootRestarting && r.Snaps[role].IdentTS < rec.At
}

// selfRepairResume is role's resume after §4.7's two conditions (herdr
// exit): the profile ("" its own) and session to start it on, or why the
// record is not used ("" also when there is none). Self-repair never starts
// an agent fresh: no session is a report.
func selfRepairResume(r selfRepairReads, role string) (profile, session, why string) {
	rec, ok := r.Resumes[role]
	if !ok {
		return "", "", "no resume recorded"
	}
	if r.Manifest == nil {
		return "", "", "no manifest"
	}
	profile, session, why, _ = relaunch.ResumeChoice(r.Manifest, role, &rec)
	return profile, session, why
}

// selfRepairHost is the holder as the pass sees it: it answers, the
// project's terminals are there, and a tab's verdict (create: a required role).
type selfRepairHost struct {
	Up, Open bool
	Judge    func(t relaunch.Tab, create bool) relaunch.Verdict
}

// repairDeath is one role's death being watched: the dead process (its
// episode, "pid:start"), the first read that found it dead, the reads since.
type repairDeath struct {
	episode string
	since   time.Time
	reads   int
}

// selfRepairChore holds the pass's readers (tests replace them) and what it
// keeps between passes: the deaths being counted, the last decisions.
type selfRepairChore struct {
	b         *bus.Bus
	project   string
	mode      selfrepair.Mode
	every     time.Duration // dispatch.self_repair_every
	perDay    int           // dispatch.self_repair_per_day
	master    func() string // the escalation target: relaunched first (Q6)
	procStart func(int) (uint64, error)
	read      func(ctx context.Context) (selfRepairReads, error)
	// The holder is read once a pass, and only when an agent of the template
	// reads dead: a project with nobody dead costs the holder nothing.
	host  func(snaps map[string]bus.AgentSnapshot) selfRepairHost
	clock func() time.Time // the check's staleness (local: never persisted)

	// The acts of on mode (step 7b), each replaced by tests: relaunch runs
	// the service entry of a relaunch with its fence; agents reads the
	// snapshots the proof needs; notify rings the desktop (nil: none).
	relaunch   func(ctx context.Context, role, profile, session string, fence func(string) error) error
	oldHost    termhost.Closer // closes the dead agent's terminal once the new one is proven, if it lists it as the role's (termhost.CloseOwn)
	agents     func(ctx context.Context) (map[string]bus.AgentSnapshot, error)
	notify     func(ctx context.Context, title, body string) error
	proofTries int // reads of the proof, proofEvery apart (60: 60 s)
	// send writes one message to master once per (mark, episode), fenced;
	// nil: FencedCmdOnce. wrote: this call wrote it.
	send  func(ctx context.Context, token, mark, episode, target, text string) (wrote bool, err error)
	sleep func(time.Duration) // nil: time.Sleep

	mu     sync.Mutex
	deaths map[string]repairDeath
	out    health.Outcome
	ran    bool
	ranAt  time.Time
	// wsClosed: when this spell of a closed workspace was first seen (R4:
	// one notice per spell); zero once the holder says it is open.
	wsClosed time.Time
}

// facts turns one pass's reads into selfrepair.Facts, counting each death
// over the passes. The template's agent tabs only, in its order.
func (c *selfRepairChore) facts(r selfRepairReads) selfrepair.Facts {
	if c.deaths == nil {
		c.deaths = map[string]repairDeath{}
	}
	f := selfrepair.Facts{Now: r.Now, Mode: c.mode, Grace: selfRepairGrace, Every: c.every, PerDay: c.perDay}
	if r.Pause != nil {
		f.Suspended = r.Pause.Suspended()
		f.Paused = !f.Suspended
	}
	for _, p := range r.Past { // any role's: the project's pause after a relaunch (4.5)
		for _, at := range append(append([]time.Time(nil), p.Attempts...), p.RebootAttempts...) {
			if at.After(f.LastRelaunch) {
				f.LastRelaunch = at
			}
		}
	}
	f.Reboot = rebootHold(r)
	for _, in := range r.Intents {
		if in.Kind == bus.SwapKindSelfRepair {
			f.InFlight = true // R1 never runs next to another self-repair
		}
	}
	master := ""
	if c.master != nil {
		master = c.master()
	}
	seen := map[string]bool{}
	var tabs []relaunch.Tab
	for _, t := range r.Tabs {
		role, ok := relaunch.LaunchRole(t.Command, c.project)
		if !ok || seen[role] {
			continue
		}
		seen[role] = true
		tabs = append(tabs, t)
		snap, has := r.Snaps[role]
		a := selfrepair.Agent{Name: role, Master: role == master, Required: r.Required[role],
			Life: relaunch.SnapLife(snap, has, c.procStart)}
		if a.Life == relaunch.LifeDead {
			ep := strconv.Itoa(snap.PID) + ":" + strconv.FormatUint(snap.PIDStart, 10)
			d := c.deaths[role]
			if d.episode != ep {
				d = repairDeath{episode: ep, since: r.Now}
			}
			d.reads++
			c.deaths[role] = d
			a.DeadSince, a.DeadReads = d.since, d.reads
		} else {
			delete(c.deaths, role)
		}
		if in, held := r.Intents[role]; held {
			a.Intent = bus.SwapKindWord(in.Kind)
		}
		a.Pop = r.Pops[role] || snap.Tier == "pop"
		a.Parked = r.Parked[role]
		a.Retired = a.Pop && (snap.State == "done" || r.Marks[bus.PopDoneMark(role)] != "")
		if v, ok := r.Marks[bus.ClearMark(role)]; ok {
			_, a.HandoffClear = bus.ParseClearMark(v)
		}
		_, a.Session, _ = selfRepairResume(r, role)
		a.Resumable = a.Session != "" // the record's two conditions held (herdr exit §4.7)
		a.ProviderFresh, a.ProviderHeld, a.Provider, a.ProviderSince = providerFacts(r, role)
		a.LoginHeld = bus.HeldReason(r.Marks, role, "") == bus.HeldLogin // login-updates r9 §3.6
		if fb, on := r.Fallbacks[role]; on {
			a.Fallback = fb.Profile
			if a.Fallback == "" {
				a.Fallback = "(unnamed)"
			}
		}
		past := r.Past[role]
		a.Relaunches, a.CrashLoop = past.Attempts, past.CrashLoop
		if d, dead := c.deaths[role]; dead && a.Life == relaunch.LifeDead {
			a.ProofFailed = past.Failed[d.episode]
		}
		f.Agents = append(f.Agents, a)
	}
	for role := range c.deaths { // a role gone from the template
		if !seen[role] {
			delete(c.deaths, role)
		}
	}
	var h selfRepairHost
	read := false
	for i, a := range f.Agents {
		if a.Life != relaunch.LifeDead {
			continue
		}
		if !read && c.host != nil {
			h, read = c.host(r.Snaps), true
			f.HolderUp, f.WorkspaceOpen = h.Up, h.Up && h.Open
		}
		f.Agents[i].Tab = relaunch.VerdictUnknown
		if f.WorkspaceOpen && h.Judge != nil {
			f.Agents[i].Tab = h.Judge(tabs[i], a.Required)
		}
	}
	return f
}

// providerFacts: whether the provider of role's own profile (what a
// relaunch runs, never the snapshot's, which may be a fallback's) can carry
// a relaunch (a quota reading within providerFreshFor; a local model: its
// endpoint check ok within that long) and whether the coordinator holds it.
// An own profile not resolved is never fresh.
// The provider's name and its last good reading come back too (step 8, R3:
// a network hold tells master since when; zero: no good reading).
func providerFacts(r selfRepairReads, role string) (fresh, held bool, provider string, since time.Time) {
	own, ok := r.Own[role]
	if !ok {
		return false, false, "", time.Time{}
	}
	if own.Client == "local-llm" {
		rec, ok := r.Health["llm-endpoint"]
		if ok && rec.Status == health.OK {
			since = time.UnixMilli(rec.ObservedAt)
		}
		return ok && rec.Status == health.OK && r.Now.Sub(time.UnixMilli(rec.ObservedAt)) <= providerFreshFor, false, "the local model", since
	}
	provider = bus.ProviderFor(own.Client, own.Provider)
	if provider == "" {
		return false, false, "", time.Time{}
	}
	row, ok := r.Budgets[provider]
	at := row.ObservedAt
	if at == 0 {
		at = row.CollectedAt
	}
	if ok && !row.Unknown && at > 0 {
		since = time.UnixMilli(at)
	}
	fresh = ok && !row.Unknown && at > 0 && r.Now.Sub(time.UnixMilli(at)) <= providerFreshFor
	return fresh, r.Marks["hold:"+provider] != "", provider, since
}

// pass is one shadow pass: read, decide, record the would-be act once per
// death, keep the outcome for the check. token is the dispatch lease's.
func (c *selfRepairChore) pass(ctx context.Context, token string) error {
	r, err := c.read(ctx)
	if err != nil {
		return err
	}
	c.mu.Lock()
	f := c.facts(r)
	// A spell of a closed workspace (R4) ends when the holder is read and says it
	// is open, or when nobody is dead: no hold stands then, and the holder is
	// read only for a death (foureyes: after up --resume everyone is alive).
	// A later closing is a new spell, told again.
	dead := false
	for _, a := range f.Agents {
		dead = dead || a.Life == relaunch.LifeDead
	}
	clearSpell := false
	if f.HolderUp && f.WorkspaceOpen || !dead {
		c.wsClosed = time.Time{}
		clearSpell = r.Marks[workspaceMark] != ""
	}
	deaths := make(map[string]repairDeath, len(c.deaths))
	for k, v := range c.deaths {
		deaths[k] = v
	}
	c.mu.Unlock()
	if clearSpell && c.mode == selfrepair.ModeOn { // the durable mark too, fenced
		if err := c.b.FencedQuotaDel(ctx, token, workspaceMark); err != nil {
			return err
		}
	}
	ds := selfrepair.Decide(f)
	var first error
	if c.mode == selfrepair.ModeOn {
		first = c.act(ctx, token, ds, r, deaths, f.Now)
		if err := c.endReboot(ctx, token, r, f); err != nil && first == nil {
			first = err
		}
	}
	if c.mode == selfrepair.ModeShadow {
		for _, d := range ds {
			if !d.Act {
				continue
			}
			ep := deaths[d.Agent].episode
			logged, err := c.b.WouldRelaunchLogged(ctx, d.Agent, ep)
			if err == nil && !logged {
				snap := r.Snaps[d.Agent]
				err = c.b.LogWouldRelaunch(ctx, token, bus.SwapEvent{Role: d.Agent, By: "dispatch", Reason: string(d.Kind) + ": " + d.Reason,
					OldPID: snap.PID, OldPane: snap.Pane, Episode: ep})
			}
			if err != nil && first == nil {
				first = fmt.Errorf("would-relaunch %s: %w", d.Agent, err)
			}
		}
	}
	out := selfrepair.Health(c.mode, ds)
	c.mu.Lock()
	c.out, c.ran, c.ranAt = out, true, c.now()
	c.mu.Unlock()
	return first
}

func (c *selfRepairChore) now() time.Time {
	if c.clock != nil {
		return c.clock()
	}
	return time.Now()
}

// check is the health check self-repair: off says so; on and shadow report
// their last pass, unknown when none ran lately.
func (c *selfRepairChore) check(context.Context) (health.Outcome, error) {
	switch c.mode {
	case selfrepair.ModeOff:
		return health.Outcome{Status: health.OK, Detail: "self-repair off"}, nil
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	switch {
	case !c.ran:
		return health.Outcome{Status: health.Unknown, Detail: "no self-repair pass yet"}, nil
	case c.now().Sub(c.ranAt) > selfRepairStale:
		return health.Outcome{Status: health.Unknown, Detail: "no self-repair pass since " + c.ranAt.UTC().Format("15:04")}, nil
	}
	return c.out, nil
}

// serviceSelfRepair is the dispatch service's watcher, its mode read once at
// the service's start (dispatch.self_repair, a refusal read as off). Only
// shadow runs a pass in step 6; the check is there in every mode. boot is
// this host's boot id, read by the caller.
func serviceSelfRepair(b *bus.Bus, getenv func(string) string, master *string, boot string) (*selfRepairChore, dispatch.SelfRepairConfig) {
	r := config.Machine(getenv)
	c := &selfRepairChore{b: b, project: b.Project(), mode: selfrepair.Mode(config.SelfRepairMode(r)),
		every: r.Duration("dispatch.self_repair_every"), perDay: r.Int("dispatch.self_repair_per_day"),
		master: func() string {
			if master != nil && *master != "" {
				return *master
			}
			return "master"
		},
		procStart: dispatch.ProcStart}
	if c.mode == selfrepair.ModeOff {
		return c, dispatch.SelfRepairConfig{}
	}
	if c.mode == selfrepair.ModeOn {
		c.agents = b.Agents
		c.notify = desktopNotify(exec.LookPath, notify.RunQuiet)
		c.relaunch = func(ctx context.Context, role, profile, session string, fence func(string) error) error {
			return serviceRelaunch(ctx, b, getenv, role, profile, session, fence)
		}
		if h, err := holder.NewHost(b.Project(), holder.BuildID(), getenv); err == nil {
			c.oldHost = h
		}
	}
	c.read = func(ctx context.Context) (selfRepairReads, error) { return readSelfRepair(ctx, b, getenv, boot) }
	c.host = func(snaps map[string]bus.AgentSnapshot) selfRepairHost {
		return serviceRepairHost(getenv, b.Project())
	}
	return c, dispatch.SelfRepairConfig{Every: dispatch.SelfRepairEvery, Pass: c.pass}
}

// parkedRoles are the agents of snaps their park record names
// (cleaning-up-agents §4.1), those a relaunch from their park left without its
// proof (§5.4), and those whose record cannot be read: self-repair
// never relaunches one on a record nobody could read.
func parkedRoles(ctx context.Context, b *bus.Bus, snaps map[string]bus.AgentSnapshot) (map[string]bool, error) {
	parked, unread, err := b.ParkedOf(ctx, snaps)
	if err != nil {
		return nil, err
	}
	for role := range unread {
		parked[role] = true
	}
	parks, err := b.Parks(ctx)
	if err != nil {
		return nil, err
	}
	for role, p := range parks {
		if snap, ok := snaps[role]; ok && !parked[role] {
			if parked[role], err = b.ParkUnproved(ctx, role, p, snap); err != nil {
				return nil, err
			}
		}
	}
	return parked, nil
}

// readSelfRepair reads a pass's facts. A failed read fails the pass (logged
// by the chore), never read as empty: no facts, no decision.
func readSelfRepair(ctx context.Context, b *bus.Bus, getenv func(string) string, boot string) (selfRepairReads, error) {
	var r selfRepairReads
	var err error
	if r.Now, err = b.ServerTime(ctx); err != nil {
		return r, err
	}
	if r.Snaps, err = b.Agents(ctx); err != nil {
		return r, err
	}
	if r.Parked, err = parkedRoles(ctx, b, r.Snaps); err != nil {
		return r, err
	}
	if r.Pause, err = b.Pause(ctx); err != nil {
		return r, err
	}
	if r.Marks, err = b.QuotaMarks(ctx); err != nil {
		return r, err
	}
	if r.Budgets, err = b.Budgets(ctx); err != nil {
		return r, err
	}
	if r.Health, err = b.Health(ctx); err != nil {
		return r, err
	}
	tpl, err := relaunch.ReadTemplate(getenv, b.Project())
	if err != nil {
		return r, err
	}
	r.Tabs = tpl.Tabs
	path, err := rolecfg.ManifestPath(os.Getenv)
	if err != nil {
		return r, err
	}
	m, err := rolecfg.Load(path)
	if err != nil {
		return r, err
	}
	r.Manifest = m
	if r.Resumes, err = b.ResumeRecords(ctx); err != nil {
		return r, err
	}
	if r.Past, err = b.SelfRepairPast(ctx); err != nil {
		return r, err
	}
	r.Boot = boot
	if rec, ok, err := b.Reboot(ctx); err != nil {
		return r, err
	} else if ok {
		r.Reboot = &rec
	}
	if r.Fallbacks, err = b.Fallbacks(ctx); err != nil {
		return r, err
	}
	r.Required, r.Pops, r.Intents, r.Own = map[string]bool{}, map[string]bool{}, map[string]bus.SwapIntent{}, map[string]rolecfg.Profile{}
	for _, t := range r.Tabs {
		role, ok := relaunch.LaunchRole(t.Command, b.Project())
		if !ok {
			continue
		}
		r.Required[role], r.Pops[role] = m.RoleRequired(role), m.RoleTier(role) == "pop"
		if own, err := m.Resolve(role); err == nil {
			r.Own[role] = own
		}
		in, held, err := b.SwapIntentOf(ctx, role)
		if err != nil {
			return r, err
		}
		if held {
			r.Intents[role] = in
		}
	}
	return r, nil
}

// serviceRepairHost reads the project's holder (herdr exit 10b): it answers
// (up, and the project open: agentbus down stops it), and a dead agent's
// role is relaunched unless a live terminal of it still runs, which is
// waited on, never forced. Any failure, and any holder of the project that
// gives no answer, reads as the holder down: a hold, never an act.
func serviceRepairHost(getenv func(string) string, project string) selfRepairHost {
	h, err := holder.NewHost(project, holder.BuildID(), getenv)
	if err != nil {
		return selfRepairHost{}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	return lookFacts(ctx, h, project)
}

// lookFacts is serviceRepairHost's reading, on the strict look (dev-review
// D.6): a holder that gives no answer may hold the dead role's live terminal.
func lookFacts(ctx context.Context, h termhost.SoleStarter, project string) selfRepairHost {
	l, err := h.Look(ctx)
	if err != nil || l.Unknown() != nil {
		return selfRepairHost{}
	}
	return repairHostFacts(l.Terms, project)
}

// repairHostFacts judges each dead role by the holder's terminals.
func repairHostFacts(terms []termhost.Term, project string) selfRepairHost {
	live := map[string]bool{}
	for _, t := range terms {
		if t.Alive {
			live[t.Name] = true
		}
	}
	return selfRepairHost{Up: true, Open: true, Judge: func(t relaunch.Tab, create bool) relaunch.Verdict {
		role, ok := relaunch.LaunchRole(t.Command, project)
		switch {
		case !ok:
			return relaunch.VerdictUnknown
		case live[role]:
			return relaunch.VerdictRunning
		}
		return relaunch.VerdictRelaunch
	}}
}

// selfRepairCheck is the health check self-repair, in every mode.
func selfRepairCheck(c *selfRepairChore) dispatch.HealthCheck {
	return healthOutcomeTask("self-repair", c.check)
}

// endReboot deletes {p}:reboot, fenced (reboot-resume §3): another boot's
// at once, this boot's once every required agent of the template is alive,
// whoever relaunched them.
func (c *selfRepairChore) endReboot(ctx context.Context, token string, r selfRepairReads, f selfrepair.Facts) error {
	if r.Reboot == nil || r.Boot == "" {
		return nil
	}
	if r.Reboot.Boot == r.Boot {
		for _, a := range f.Agents {
			if a.Required && !a.Parked && a.Life != relaunch.LifeAlive {
				return nil
			}
		}
	}
	return c.b.FencedDelReboot(ctx, token, r.Reboot.Boot)
}
