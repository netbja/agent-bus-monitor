package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/dispatch"
	"github.com/netbja/agent-bus-monitor/holder"
	"github.com/netbja/agent-bus-monitor/holderdrain"
	"github.com/netbja/agent-bus-monitor/internal/agentcaller"
	"github.com/netbja/agent-bus-monitor/relaunch"
	"github.com/netbja/agent-bus-monitor/rolecfg"
	"github.com/netbja/agent-bus-monitor/service"
	"github.com/netbja/agent-bus-monitor/termhost"
)

// What a holder drain makes sure of before it closes anything (dev-review D.3
// and D.8): the person runs it, no other drain of the project does, this
// build's holder answers, and the dispatcher runs this build.

const (
	drainOpsWait     = 5 * time.Minute  // for what the dispatcher is replacing
	drainReadyWait   = 60 * time.Second // for the restarted dispatcher's lease
	drainReadyPoll   = 500 * time.Millisecond
	drainRequestWait = 10 * time.Second // one look at the holders or the bus
)

// drainCaller is why this process may not run a person's drain, "" when it is
// the person's: agentcaller.Refuse, then no holder of this host above it (an
// agent just popped, that the bus does not know yet, runs under one). Defence
// in depth, as agentcaller says of itself.
func drainCaller(getenv func(string) string) func(ctx context.Context, command string) string {
	return func(ctx context.Context, command string) string {
		if why := agentcaller.Refuse(ctx, getenv, agentcaller.Ancestor, "draining the holders", command); why != "" {
			return why
		}
		return underHolder(getenv)(command)
	}
}

// underHolder is why this process may not run a person's command: a holder of
// this host is above it. It asks no broker, so none that the caller chose can
// answer for it.
func underHolder(getenv func(string) string) func(command string) string {
	return func(command string) string {
		var pids []int
		for _, p := range dispatch.Ancestors(os.Getpid()) {
			pids = append(pids, p.PID)
		}
		if len(pids) == 0 {
			return "" // no ancestry on this host, as agentcaller reads it
		}
		switch pid, err := holder.Above(getenv, pids); {
		case err != nil:
			return fmt.Sprintf("it is the person's act, and whether an agent runs this cannot be checked (%v)", err)
		case pid != 0:
			return fmt.Sprintf("it is the person's act, and this runs in an agent's terminal, under the holder (pid %d); run %s from your own shell", pid, command)
		}
		return ""
	}
}

// drainHeldError: another drain of the project runs on this host.
type drainHeldError struct{ pid int }

func (e drainHeldError) Error() string {
	if e.pid == 0 {
		return "a drain is already running"
	}
	return fmt.Sprintf("a drain is already running (pid %d)", e.pid)
}

// lockDrain takes the project's drain lock in its state directory and names
// this process in it; a killed drain gives it back with its file. Not
// update.Lock nor relaunch's: a refused drain names the one that runs.
func lockDrain(dir string) (unlock func(), err error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(filepath.Join(dir, "drain.lock"), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		defer f.Close()
		if !errors.Is(err, syscall.EWOULDBLOCK) {
			return nil, err
		}
		b, _ := io.ReadAll(io.LimitReader(f, 32))
		pid, _ := strconv.Atoi(strings.TrimSpace(string(b)))
		return nil, drainHeldError{max(pid, 0)}
	}
	if err = f.Truncate(0); err == nil {
		_, err = f.WriteAt([]byte(strconv.Itoa(os.Getpid())+"\n"), 0)
	}
	if err != nil {
		f.Close()
		return nil, err
	}
	return func() { _ = f.Truncate(0); f.Close() }, nil
}

// endDrainIntents ends each intent a drain wrote: the lock says that none runs,
// so a killed one left it. Another operation's is left alone.
func endDrainIntents(ctx context.Context, b *bus.Bus) error {
	ins, err := b.SwapIntents(ctx)
	if err != nil {
		return err
	}
	for role, in := range ins {
		if in.By != holderdrain.By {
			continue
		}
		if err := b.EndOwnSwap(ctx, role, in); err != nil && !errors.Is(err, bus.ErrNotOwnIntent) {
			return err
		}
	}
	return nil
}

// drainReadyBus is the part of the bus drainReady reads.
type drainReadyBus interface {
	ServiceStates(ctx context.Context) (*bus.ServicesInstall, map[string]bus.ServiceRecord, error)
	DispatchAlive(ctx context.Context) (bool, error)
	UnfinishedHostOps(ctx context.Context) ([]bus.HostOp, error)
	SwapIntents(ctx context.Context) (map[string]bus.SwapIntent, error)
	Agents(ctx context.Context) (map[string]bus.AgentSnapshot, error)
	ResumeOf(ctx context.Context, agent string) (*bus.ResumeRecord, error)
}

// drainReady is the holder and the dispatcher a drain needs (fakes in tests).
type drainReady struct {
	Project, Build, Host string
	// Remedy: start the holder and restart the dispatcher when they are not
	// this build's; else that is an error (--approved).
	Remedy      bool
	Bus         drainReadyBus
	Manager     service.Manager // nil: it cannot be reached, Why
	Why         string
	Answers     func() bool // this build's holder
	StartHolder func(m service.Manager) error
	Restart     func() int // agentbus service restart dispatch
	IsUnit      func(pid, unit int) bool
	Look        func(ctx context.Context) (termhost.Look, error)
	Resumes     func(termhost.Term) bool
	ProfileOf   func(role string, s bus.AgentSnapshot) (string, error)
	Say         func(string)
	Stopping    func() bool // the person stopped the drain: nothing was begun, the caller ends it
	Sleep       func(time.Duration)
	Now         func() time.Time
}

// drainNotReady is why nothing may be closed, made by notReadyDo alone; Lost are
// the agents that ended while the dispatcher restarted.
type drainNotReady struct {
	why  string
	what string // why with no command: for the run's record
	err  error
	Lost []holderdrain.Result
}

func (e drainNotReady) Error() string { return e.why }
func (e drainNotReady) Unwrap() error { return e.err }

func notReady(format string, a ...any) error { return notReadyDo("", format, a...) }

// notReadyDo is notReady with what the person runs, do.
func notReadyDo(do, format string, a ...any) drainNotReady {
	const nothing = "; nothing was closed"
	err := fmt.Errorf(format, a...)
	e := drainNotReady{why: err.Error() + nothing, what: err.Error() + nothing, err: errors.Unwrap(err)}
	if do != "" {
		e.why = err.Error() + ": " + do + nothing
	}
	return e
}

// run makes sure of the holder first: the dispatcher restarted next must find
// it answering.
func (r drainReady) run(ctx context.Context) error {
	if err := r.holder(); err != nil {
		return err
	}
	return r.dispatcher(ctx)
}

func (r drainReady) holder() error {
	if r.Answers() {
		return nil
	}
	up := "agentbus up " + r.Project
	if !r.Remedy {
		return notReadyDo(up+" starts it", "the holder of this build (%s) does not answer", r.Build)
	}
	if r.Manager == nil {
		return notReady("the holder of this build (%s) does not answer, and nothing can start it (%s)", r.Build, r.Why)
	}
	r.Say("the holder of this build (" + r.Build + ") does not answer: starting it")
	err := r.StartHolder(r.Manager)
	switch {
	case !r.Answers() && err != nil:
		return notReadyDo("once that is repaired, "+up+" starts it", "the holder of this build (%s) did not start (%w)", r.Build, err)
	case !r.Answers():
		return notReadyDo("agentbus --project "+r.Project+" health holder says why", "the holder of this build (%s) was started and does not answer", r.Build)
	case err != nil:
		r.Say("holder: " + err.Error()) // it answers: an older build could not be removed
	}
	return nil
}

// record is the dispatcher's own record, and the build that the unit in state
// st runs, "" when unknown: a unit that starts has no process yet, and a record
// is then another one's.
func (r drainReady) record(ctx context.Context, st service.State) (rec bus.ServiceRecord, build string, err error) {
	ctx, cancel := context.WithTimeout(ctx, drainRequestWait)
	defer cancel()
	_, recs, err := r.Bus.ServiceStates(ctx)
	rec, ok := recs[service.Dispatch]
	return rec, unitBuild(st, rec, ok && st.PID > 0, r.IsUnit), err
}

func (r drainReady) dispatcher(ctx context.Context) error {
	svc := "agentbus --project " + r.Project + " service "
	if r.Manager == nil { // not reached: never "no unit here"
		return notReady("whether the dispatcher runs cannot be read (%s)", r.Why)
	}
	st, err := r.Manager.State(r.Project, service.Dispatch)
	if err != nil {
		return notReady("the dispatcher's unit cannot be read (%w)", err)
	}
	rec, build, err := r.record(ctx, st)
	if err != nil {
		return notReady("the dispatcher's record cannot be read (%w)", err)
	}
	if elsewhere := rec.Host != "" && rec.Host != r.Host; !st.Active || elsewhere {
		alive, err := r.Bus.DispatchAlive(ctx)
		switch {
		case err != nil:
			return notReady("whether a dispatcher runs cannot be read (%w)", err)
		case alive:
			seen := ""
			if rec.PID > 0 {
				seen = fmt.Sprintf(" (last seen on %q, pid %d)", rec.Host, rec.PID)
			}
			return notReady("a dispatcher runs outside this host's services%s: stop it, then run the drain again", seen)
		case !st.Active:
			return nil // none runs: it starts on this build later
		}
	}
	if build == r.Build {
		return nil
	}
	if build == "" {
		build = "unknown"
	}
	if !r.Remedy {
		return notReadyDo(svc+"restart dispatch", "the dispatcher runs another build (%s)", build)
	}

	// Never in the middle of a replacement: what the dispatcher runs in its own
	// process ends with it.
	var before map[string]holderdrain.Result
	said := ""
	for deadline := r.Now().Add(drainOpsWait); ; r.Sleep(drainReadyPoll) {
		if r.Stopping() {
			return nil
		}
		who, err := r.replacing(ctx)
		if err != nil {
			return notReady("what the dispatcher is replacing cannot be read (%w)", err)
		}
		if len(who) == 0 {
			if before, err = r.live(ctx); err != nil {
				return notReady("%w", err)
			}
			// Looked at again right before the stop: who runs took a moment.
			if who, err = r.replacing(ctx); err != nil {
				return notReady("what the dispatcher is replacing cannot be read (%w)", err)
			}
			if len(who) == 0 {
				break
			}
		}
		if s := "waiting: the dispatcher is replacing " + strings.Join(who, ", "); s != said {
			said = s
			r.Say(s)
		}
		if !r.Now().Before(deadline) {
			return notReady("the dispatcher is still replacing %s after %v: run the drain again once it is done", strings.Join(who, ", "), drainOpsWait)
		}
	}

	// From here to its end nothing stops it halfway, the person neither.
	r.Say("the dispatcher runs another build (" + build + "): restarting it on this one; no agent is touched, wakes pause meanwhile")
	code := r.Restart()
	for deadline := r.Now().Add(drainReadyWait); ; r.Sleep(drainReadyPoll) {
		st, serr := r.Manager.State(r.Project, service.Dispatch)
		if serr == nil && !st.Active {
			return notReadyDo(svc+"start dispatch", "the dispatcher is down, and was not started again")
		}
		if code != 0 {
			return notReadyDo(svc+"status dispatch", "the dispatcher was not restarted")
		}
		rec, build, err := r.record(ctx, st)
		ready := serr == nil && err == nil && build != "" && rec.State == "ready"
		if ready && build == r.Build {
			break
		}
		if !r.Now().Before(deadline) {
			if ready { // its unit starts another binary than this one
				return notReadyDo("agentbus up "+r.Project+" installs this one", "the dispatcher was restarted and still runs another build (%s)", build)
			}
			return notReadyDo(svc+"logs dispatch", "the dispatcher was restarted and is not ready after %v", drainReadyWait)
		}
	}
	return r.lost(ctx, before)
}

// replacing are the roles an operation of the project replaces now: relayed to
// the dispatcher, or holding an intent.
func (r drainReady) replacing(ctx context.Context) ([]string, error) {
	ctx, cancel := context.WithTimeout(ctx, drainRequestWait)
	defer cancel()
	ops, err := r.Bus.UnfinishedHostOps(ctx)
	if err != nil {
		return nil, err
	}
	ins, err := r.Bus.SwapIntents(ctx)
	if err != nil {
		return nil, err
	}
	who := slices.Collect(maps.Keys(ins))
	for _, o := range ops {
		who = append(who, o.Agent)
	}
	for i, w := range who {
		if !bus.ValidName(w) { // an operation on no single agent
			who[i] = "agents"
		}
	}
	slices.Sort(who)
	return slices.Compact(who), nil
}

// live are the roles with a live terminal, each as the result it is should it
// be lost: with the command that brings it back as it runs now.
func (r drainReady) live(ctx context.Context) (map[string]holderdrain.Result, error) {
	ctx, cancel := context.WithTimeout(ctx, drainRequestWait)
	defer cancel()
	l, err := r.look(ctx)
	if err != nil {
		return nil, err
	}
	snaps, err := r.Bus.Agents(ctx)
	if err != nil {
		return nil, fmt.Errorf("the agents cannot be read (%w)", err)
	}
	out := map[string]holderdrain.Result{}
	for _, t := range l.Terms {
		if !t.Alive {
			continue
		}
		res := holderdrain.Result{Agent: t.Name, From: t.Build, Outcome: "failed", Kind: holderdrain.KindFailed,
			Reason: "its terminal ended while the dispatcher restarted"}
		var rec bus.ResumeRecord
		if r.Resumes(t) {
			switch p, err := r.Bus.ResumeOf(ctx, t.Name); {
			case err != nil:
				return nil, fmt.Errorf("the resume record of %s cannot be read (%w)", t.Name, err)
			case p != nil:
				rec = *p
			}
		}
		if rec.Session == "" {
			if rec.Profile, err = r.ProfileOf(t.Name, snaps[t.Name]); err != nil {
				res.Reason += "; the profile it ran on is not known (" + err.Error() + "), so this starts its role's own"
			}
		}
		res.Profile, res.Session = rec.Profile, rec.Session
		res.Command = relaunch.RecoveryCommand(r.Project, t.Name, rec.Profile, rec.Session)
		out[t.Name] = res
	}
	return out, nil
}

func (r drainReady) look(ctx context.Context) (termhost.Look, error) {
	l, err := r.Look(ctx)
	if err == nil {
		err = l.Unknown()
	}
	return l, err
}

// lost is nil while each role of before still has a live terminal.
func (r drainReady) lost(ctx context.Context, before map[string]holderdrain.Result) error {
	ctx, cancel := context.WithTimeout(ctx, drainRequestWait)
	defer cancel()
	l, err := r.look(ctx)
	if err != nil {
		return notReady("%w", err)
	}
	var names []string
	var lost []holderdrain.Result
	for _, role := range slices.Sorted(maps.Keys(before)) {
		if _, live := l.Live(role); !live {
			names, lost = append(names, role), append(lost, before[role])
			r.Say(role + ": " + before[role].Reason + ": run " + before[role].Command)
		}
	}
	if len(lost) == 0 {
		return nil
	}
	e := notReadyDo("bring them back, then run the drain again", "%d agent(s) ended while the dispatcher restarted (%s)", len(lost), strings.Join(names, ", "))
	e.Lost = lost
	return e
}

// drainProfiles is the profile of project's roles.toml that an agent with no
// resume record runs on, "" its role's own: the record names it for the others.
func drainProfiles(project string, getenv func(string) string, environ []string, envFile string) func(role string, s bus.AgentSnapshot) (string, error) {
	return func(role string, s bus.AgentSnapshot) (string, error) {
		cwd, err := os.Getwd()
		if err != nil {
			return "", err
		}
		l := holderLaunch{project: project, envFile: envFile, cwd: cwd, base: map[string]string{}}
		for _, kv := range environ {
			if k, v, ok := strings.Cut(kv, "="); ok {
				l.base[k] = v
			}
		}
		_, launch, err := l.context() // the manifest the holder starts it from
		if err != nil {
			return "", err
		}
		m, err := rolecfg.Load(launch.Manifest)
		if err != nil {
			return "", err
		}
		var tab string
		if p, err := relaunch.OwnProfile(m, getenv, project, role); err == nil {
			tab = p.Profile
		}
		return runningProfile(m, role, tab, s)
	}
}

// runningProfile tells which profile role runs on, by the client, the provider
// and the model that s, its proved identity, names; "" is its role's own in
// roles.toml, tab the one its template's tab names. The model decides, except
// for a profile whose model moves (a tier, a followed generation), or edited
// since. With two that fit it is unknown: a move never changes a model unsaid.
func runningProfile(m *rolecfg.Manifest, role, tab string, s bus.AgentSnapshot) (string, error) {
	own, err := m.Resolve(role)
	if err != nil {
		return "", err
	}
	names := append([]string{own.Profile, tab}, append(m.Fallbacks(role), m.Alternates(role)...)...)
	var fit, moving []string
	for i, name := range names {
		if name == "" || slices.Index(names, name) != i {
			continue
		}
		p := own
		if name != own.Profile {
			if p, err = m.ResolveWith(role, name); err != nil {
				return "", err
			}
		}
		if p.Client != s.Client || bus.ProviderFor(p.Client, p.Provider) != s.Provider {
			continue
		}
		if name == own.Profile {
			name = ""
		}
		if p.Model != "" && p.Model == s.Model {
			return name, nil
		}
		fit = append(fit, name)
		if p.Tier != "" || p.Follow != "" {
			moving = append(moving, name)
		}
	}
	switch {
	case len(fit) == 1:
		return fit[0], nil
	case len(moving) == 1:
		return moving[0], nil
	}
	return "", fmt.Errorf("%d profiles of %s fit the model %q it runs on %q", len(fit), role, s.Model, s.Client)
}
