package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/mission"
	"github.com/netbja/agent-bus-monitor/service"
)

// serviceRunDeps is what `agentbus service run` needs beyond the bus,
// injected for tests.
type serviceRunDeps struct {
	Paths       service.Paths
	Host        string
	Heartbeat   time.Duration               // how often the state is published
	Standby     time.Duration               // how often a standby service checks whether the lease is free (default 15s)
	HostPing    func(context.Context) error // the project's holder
	RunDispatch func(ctx context.Context, b *bus.Bus, escalateTo string, onLease func(bool), log io.Writer) int
	RunMissions func(ctx context.Context, b *bus.Bus, cfg mission.RunConfig) error
	Now         func() time.Time
	Settings    func() []string // the settings files' warnings, logged once at start (nil = none)
	Build       string          // the build this process runs, recorded with its state (P2-13)
	// EnsureHolder installs and starts the holder of this build when none
	// answers (the person's yes to agent-screen-blocked Q1). The dispatch
	// service calls it once, after it first holds the lease; nil: never.
	EnsureHolder func(ctx context.Context, log io.Writer) error
	// Life looks at whose files this machine keeps, before the service serves
	// (project-admin §2.3): stop, when not "", says why it must not. Nil in a
	// test that is not about it.
	Life        func(ctx context.Context, logf func(string, ...any)) (w serviceLife, stop string, err error)
	EnsureRetry time.Duration // a failed EnsureHolder is tried again after this, while the lease is held (default 5 min)
}

// serviceLife is what a running service asks at each pass: whether the broker
// still names the life that it serves.
type serviceLife interface {
	Pass(ctx context.Context) bool
}

// lastError keeps the last line that reports an error, so a failed service
// can say why in busmon.
type lastError struct {
	w    io.Writer
	mu   sync.Mutex
	line string
	part []byte
}

func (l *lastError) Write(p []byte) (int, error) {
	l.mu.Lock()
	l.part = append(l.part, p...)
	for {
		i := bytes.IndexByte(l.part, '\n')
		if i < 0 {
			break
		}
		line := strings.TrimSpace(string(l.part[:i]))
		l.part = l.part[i+1:]
		low := strings.ToLower(line)
		if strings.HasPrefix(low, "error") || strings.Contains(low, `"error"`) || strings.Contains(low, "failed") {
			l.line = line
		}
	}
	l.mu.Unlock()
	return l.w.Write(p)
}

func (l *lastError) last() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.line
}

// incidentWindow: the conductor's latest incident stays in its state this long.
const incidentWindow = 10 * time.Minute

// lastIncident is the conductor's latest logged incident and when it came.
type lastIncident struct {
	mu   sync.Mutex
	text string
	at   time.Time
}

func (l *lastIncident) set(s string) {
	l.mu.Lock()
	l.text, l.at = s, time.Now()
	l.mu.Unlock()
}

func (l *lastIncident) recent(window time.Duration) string {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.text == "" || time.Since(l.at) > window {
		return ""
	}
	return l.text + " (" + time.Since(l.at).Truncate(time.Second).String() + " ago)"
}

// serviceState is what the heartbeat publishes; the loop updates it.
type serviceState struct {
	mu                   sync.Mutex
	state, detail, error string
	// The dispatch lease, under the same lock: a probe started with the lease
	// applies its answer only if that lease generation still holds.
	leased bool
	gen    int
}

// lease records a lease change; losing it leaves "ready" at once.
func (s *serviceState) lease(held bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.gen++
	s.leased = held
	if !held {
		s.state, s.detail, s.error = "starting", "re-acquiring the dispatch lease", ""
	}
}

// leaseGen returns whether the lease is held and its generation.
func (s *serviceState) leaseGen() (bool, int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.leased, s.gen
}

// setIfLeased sets the state only while lease generation gen still holds.
func (s *serviceState) setIfLeased(gen int, state, detail, err string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.leased && s.gen == gen {
		s.state, s.detail, s.error = state, detail, err
	}
}

func (s *serviceState) set(state, detail, err string) {
	s.mu.Lock()
	s.state, s.detail, s.error = state, detail, err
	s.mu.Unlock()
}

func (s *serviceState) get() (string, string, string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.state, s.detail, s.error
}

// serviceRun is one run of a project's service under its manager. The exit
// code is the restart rule both managers follow: 0 is final (stopped, project
// gone, another instance, invalid configuration, budget spent), 1 is a failure
// worth a restart, counted against the budget.
func serviceRun(ctx context.Context, b *bus.Bus, kind string, args []string, d serviceRunDeps, logw io.Writer) (exit int) {
	p := b.Project()
	logf := func(format string, a ...any) {
		fmt.Fprintf(logw, time.Now().Format("2006-01-02 15:04:05 ")+"service: "+format+"\n", a...)
	}
	if d.Settings != nil { // a bad value falls back, never stops a service: it is logged once
		for _, w := range d.Settings() {
			logf("settings: %s", w)
		}
	}
	budget := service.Budget{Path: d.Paths.BudgetFile(p, kind)}
	rec := func(state, detail, errText string) bus.ServiceRecord {
		return bus.ServiceRecord{State: state, Detail: detail, Error: errText, PID: os.Getpid(), Host: d.Host, Log: d.Paths.LogFile(p, kind), Build: d.Build}
	}
	// publish writes the state; false means the project is gone.
	publish := func(state, detail, errText string) bool {
		pctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
		defer cancel()
		ok, err := b.PutServiceState(pctx, kind, rec(state, detail, errText))
		if err != nil {
			logf("publish state: %v", err)
			return true // the broker is down, the project is not known to be gone
		}
		return ok
	}

	giveUpDetail := fmt.Sprintf("%d failed starts in %v; run agentbus up %s to try again", service.BudgetStarts, service.BudgetWindow, p)
	// fail ends a failed run. Its start is already counted (budget.Begin), so
	// only the decision is taken here: the failure that spends the budget gives
	// up in this process, since systemd's start limit refuses the next start.
	fail := func(why string) int {
		if budget.Spent(d.Now()) {
			logf("failed: %s; gave up: %s", why, giveUpDetail)
			publish("gave-up", giveUpDetail, why)
			return 0
		}
		logf("failed: %s; the manager restarts it", why)
		publish("failed", "restarting", why)
		return 1
	}
	if budget.Spent(d.Now()) {
		logf("gave up: %s", giveUpDetail)
		publish("gave-up", giveUpDetail, "") // a deleted project's marker is gone: nothing written
		return 0
	}
	// Every start counts as a failure until it ends cleanly: a panic or a kill
	// never reaches a return 0, so a crash loop spends the budget too. exit
	// starts at 1, so a panic unwinding through this defer leaves the entry.
	exit = 1
	start := budget.Begin(d.Now())
	defer func() {
		if exit == 0 {
			_ = budget.End(start)
		}
	}()
	if installed, err := b.ServicesInstalled(ctx); err != nil {
		logf("cannot read %s: %v", bus.ServicesKey(p), err)
		return fail(err.Error())
	} else if !installed {
		logf("project gone: %s has no services marker (deleted, or never set up with agentbus up); exiting", p)
		return 0
	}

	// Nothing is published before the machine is known to serve this life: the
	// record would replace the live one of another machine.
	still := func(context.Context) bool { return true }
	if d.Life != nil {
		watch, stop, err := d.Life(ctx, logf)
		switch {
		case ctx.Err() != nil:
			return 0
		case err != nil && budget.Spent(d.Now()):
			logf("failed: %v; gave up: %s", err, giveUpDetail)
			return 0
		case err != nil:
			logf("failed: %v; the manager restarts it", err)
			return 1
		case stop != "":
			logf("%s", stop)
			return 0
		}
		still = func(ctx context.Context) bool {
			if watch.Pass(ctx) {
				return true
			}
			logf("the broker names another life of %s, or none: stopping; agentbus up %s says what to do", p, p)
			return false
		}
	}

	var repo string
	escalate := ""
	for i := 0; i < len(args); i++ {
		switch {
		case args[i] == "--repo" && i+1 < len(args):
			repo = args[i+1]
			i++
		case args[i] == "--escalate-to" && i+1 < len(args) && bus.ValidName(args[i+1]):
			escalate = args[i+1]
			i++
		default:
			msg := fmt.Sprintf("invalid configuration: unexpected argument %q", args[i])
			logf("%s", msg)
			publish("failed", "", msg)
			return 0
		}
	}
	if v := os.Getenv(service.EscalateEnv); escalate == "" && v != "" {
		if !bus.ValidName(v) {
			msg := fmt.Sprintf("invalid configuration: %s=%q is not a valid agent name", service.EscalateEnv, v)
			logf("%s", msg)
			publish("failed", "", msg)
			return 0
		}
		escalate = v
	}
	if kind == service.Missions {
		if repo == "" {
			msg := "invalid configuration: missions needs --repo"
			logf("%s", msg)
			publish("failed", "", msg)
			return 0
		}
		// A project directory that is not a Git repository yet is not a broken
		// configuration: wait for git init, publishing the state, and start then.
		if !isGitRepo(repo) {
			detail := fmt.Sprintf("no Git repository in %s: run git init there", repo)
			logf("waiting: %s", detail)
			// Waiting is not a start: withdraw this run's budget entry now, so
			// neither the wait nor a kill during it counts; the conductor's run
			// takes a new one below.
			_ = budget.End(start)
			start = time.Time{}
			t := time.NewTicker(d.Heartbeat)
			for !isGitRepo(repo) {
				if !still(ctx) {
					t.Stop()
					return 0
				}
				if !publish(service.GitWaitState, detail, "") {
					t.Stop()
					logf("project deleted: the services marker is gone; stopping")
					return 0
				}
				select {
				case <-ctx.Done():
					t.Stop()
					publish("stopped", "stopped by the service manager (agentbus down, service stop, or logout)", "")
					return 0
				case <-t.C:
				}
			}
			t.Stop()
			logf("%s is a Git repository now; starting", repo)
			start = budget.Begin(d.Now())
		}
	}

	errs := &lastError{w: logw}
	incident := &lastIncident{}
	st := &serviceState{}
	st.set("starting", "", "")
	publish("starting", "", "")
	logf("starting %s for %s (pid %d)", kind, p, os.Getpid())

	// ensure runs EnsureHolder the first time this dispatcher holds the
	// lease (a standby on another host installs nothing), beside the
	// heartbeat: a holder's start waits for its socket. A success is final for
	// the process; a failure (a transient manager error) is tried again after
	// EnsureRetry, at a heartbeat with the lease held.
	var ensureMu sync.Mutex
	ensureBusy, ensureDone := false, false
	var ensureNext time.Time
	retry := d.EnsureRetry
	if retry <= 0 {
		retry = 5 * time.Minute
	}
	ensure := func() {
		if d.EnsureHolder == nil {
			return
		}
		ensureMu.Lock()
		defer ensureMu.Unlock()
		if ensureBusy || ensureDone || time.Now().Before(ensureNext) {
			return
		}
		ensureBusy = true
		go func() {
			err := d.EnsureHolder(ctx, logw)
			if err != nil && ctx.Err() == nil {
				logf("holder of this build: %v (tried again in %v)", err, retry)
			}
			ensureMu.Lock()
			defer ensureMu.Unlock()
			ensureBusy = false
			if err == nil {
				ensureDone = true
			} else {
				ensureNext = time.Now().Add(retry)
			}
		}()
	}

	// attempt runs the loop once, with the heartbeat beside it.
	attempt := func() (code int, runErr error, gone bool) {
		runCtx, cancel := context.WithCancel(ctx)
		defer cancel()
		var goneFlag atomic.Bool
		var wg sync.WaitGroup
		wg.Add(1)
		go func() { // heartbeat: state every d.Heartbeat; a vanished marker ends the run
			defer wg.Done()
			t := time.NewTicker(d.Heartbeat)
			defer t.Stop()
			for {
				if held, gen := st.leaseGen(); kind == service.Dispatch && held {
					ensure()
					var behind *holderBehindError
					if err := d.HostPing(runCtx); err != nil && runCtx.Err() == nil && errors.As(err, &behind) {
						st.setIfLeased(gen, "holder-behind", behind.detail(p), err.Error())
					} else if err != nil && runCtx.Err() == nil {
						st.setIfLeased(gen, "waiting-holder", "the holder does not answer; no agent is woken until it does", err.Error())
					} else {
						st.setIfLeased(gen, "ready", "holds the dispatch lease", "")
					}
				}
				if kind == service.Missions {
					if state, detail := missionsActivity(runCtx, b); state != "" {
						st.set(state, detail, incident.recent(incidentWindow))
					}
				}
				state, detail, e := st.get()
				if runCtx.Err() != nil {
					return
				}
				if !still(runCtx) {
					goneFlag.Store(true)
					cancel()
					return
				}
				if !publish(state, detail, e) {
					logf("project deleted: the services marker is gone; stopping")
					goneFlag.Store(true)
					cancel()
					return
				}
				select {
				case <-runCtx.Done():
					return
				case <-t.C:
				}
			}
		}()

		switch kind {
		case service.Dispatch:
			code = d.RunDispatch(runCtx, b, escalate, st.lease, errs)
		case service.Missions:
			cfg := mission.DefaultRunConfig()
			cfg.StateHome = d.Paths.StateHome + "/agentbus"
			cfg.Repo = repo
			if escalate != "" {
				cfg.EscalateTo = escalate
			}
			cfg.Log = func(format string, a ...any) {
				line := fmt.Sprintf(format, a...)
				fmt.Fprintf(errs, "%s%s\n", time.Now().Format("15:04:05 "), line)
				incident.set(line) // the conductor logs only incidents
			}
			runErr = d.RunMissions(runCtx, b, cfg)
		}
		cancel()
		wg.Wait()
		return code, runErr, goneFlag.Load()
	}

	standbyEvery := d.Standby
	if standbyEvery <= 0 {
		standbyEvery = 15 * time.Second
	}
	var code int
	var runErr error
	for {
		var gone bool
		code, runErr, gone = attempt()
		if gone {
			return 0
		}
		if ctx.Err() != nil {
			logf("stopped")
			publish("stopped", "stopped by the service manager (agentbus down, service stop, or logout)", "")
			return 0
		}
		if !(kind == service.Missions && errors.Is(runErr, mission.ErrAlreadyRunning) ||
			kind == service.Dispatch && code == 0 && anotherDispatcher(ctx, b)) {
			break
		}
		// Another instance (a foreground run, another machine) holds the lease:
		// wait, then take over when it is free. Not a restart loop: this
		// process stays and only polls the lease.
		logf("another instance holds the lease; waiting in standby")
		st.set("starting", "", "")
		for {
			if !still(ctx) {
				return 0
			}
			if !publish("standby", "another instance holds the lease (a foreground run, or another machine); taking over when it is free", "") {
				logf("project deleted while in standby; exiting")
				return 0
			}
			select {
			case <-ctx.Done():
				logf("stopped")
				publish("stopped", "stopped by the service manager (agentbus down, service stop, or logout)", "")
				return 0
			case <-time.After(standbyEvery):
			}
			if !leaseHeld(ctx, b, kind) {
				break
			}
		}
		logf("the lease is free; taking over")
	}

	switch {
	case kind == service.Dispatch && code == 0, kind == service.Missions && runErr == nil:
		if ok, _ := b.ServicesInstalled(ctx); !ok {
			logf("project gone; exiting")
			return 0
		}
		logf("exited")
		publish("stopped", "exited", "")
		return 0
	}
	// A failure: the project may have gone meanwhile (the conductor's lease
	// lapses with it), which is final, not a restart.
	if ok, err := b.ServicesInstalled(ctx); err == nil && !ok {
		logf("project gone; exiting")
		return 0
	}
	why := errs.last()
	if runErr != nil {
		why = runErr.Error()
	}
	if why == "" {
		why = fmt.Sprintf("exit %d", code)
	}
	return fail(why)
}

// leaseHeld: someone holds the lease of this service kind. An unreadable
// lease counts as held, so a broker hiccup never starts a second instance.
func leaseHeld(ctx context.Context, b *bus.Bus, kind string) bool {
	alive, err := b.DispatchAlive(ctx)
	if kind == service.Missions {
		alive, err = b.ConductorAlive(ctx)
	}
	return err != nil || alive
}

func anotherDispatcher(ctx context.Context, b *bus.Bus) bool {
	alive, err := b.DispatchAlive(ctx)
	return err == nil && alive
}

// missionsActivity says whether the conductor has work: busy while a change
// is active and its revision not complete, idle otherwise.
func missionsActivity(ctx context.Context, b *bus.Bus) (state, detail string) {
	s := mission.Store{B: b}
	names, err := s.Changes(ctx)
	if err != nil {
		return "", ""
	}
	var busy []string
	for _, c := range names {
		r, ok, err := s.Change(ctx, c)
		if err == nil && ok && r.State == "active" && r.CompletedRev != r.Rev {
			busy = append(busy, fmt.Sprintf("%s rev %d", c, r.Rev))
		}
	}
	if len(busy) == 0 {
		return "idle", "waiting for missions (no active change)"
	}
	return "busy", "running " + strings.Join(busy, ", ")
}

func isGitRepo(dir string) bool {
	return exec.Command("git", "-C", dir, "rev-parse", "--git-dir").Run() == nil
}
