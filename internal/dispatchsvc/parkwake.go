package dispatchsvc

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/config"
	"github.com/netbja/agent-bus-monitor/dispatch"
	"github.com/netbja/agent-bus-monitor/relaunch"
	"github.com/netbja/agent-bus-monitor/rolecfg"
	"github.com/netbja/agent-bus-monitor/selfrepair"
	"github.com/netbja/agent-bus-monitor/termhost"
)

// parkWaker relaunches a parked agent something waits for, on its saved
// session (docs/superpowers/specs/2026-11-26-cleaning-up-agents-design.md §5,
// the person's Q7 A). It takes self-repair's intent, budget and proof: the
// role's launcher in a new terminal of the current build, on the profile and
// session its resume record names and the local manifest allows. Tests
// replace the readers.
type parkWaker struct {
	b          *bus.Bus
	host       termhost.SoleStarter
	master     func() string
	manifest   func() (*rolecfg.Manifest, error)
	budget     func() (every time.Duration, perDay int)
	procStart  func(int) (uint64, error)
	proofTries int                 // reads of the snapshots, proofEvery apart
	sleep      func(time.Duration) // nil: time.Sleep

	mu    sync.Mutex
	stuck map[string]int64 // role: the park (its at) whose last try waited on no hold
}

// serviceParkWake is the dispatcher's relaunch of a parked agent on the
// project's holder; nil with no holder.
func serviceParkWake(b *bus.Bus, getenv func(string) string, host termhost.Host, master *string) func(context.Context, string, string, bus.Park, bus.AgentSnapshot) dispatch.ParkWake {
	if host == nil {
		return nil
	}
	w := &parkWaker{b: b, host: host, procStart: dispatch.ProcStart, proofTries: 60,
		master: func() string {
			if master != nil && *master != "" {
				return *master
			}
			return "master"
		},
		manifest: func() (*rolecfg.Manifest, error) {
			path, err := rolecfg.ManifestPath(os.Getenv)
			if err != nil {
				return nil, err
			}
			return rolecfg.Load(path)
		},
		budget: func() (time.Duration, int) {
			r := config.Machine(getenv)
			return r.Duration("dispatch.self_repair_every"), r.Int("dispatch.self_repair_per_day")
		}}
	return w.wake
}

// waitKind is why a try started nothing, for who must hear of it: no other rule
// escalates about a parked agent, so a wait nobody ends must reach master.
type waitKind int

const (
	waitOther  waitKind = iota // may pass by itself (a holder, a read): told at the second try in a row
	waitHold                   // §5.1's holds, shown elsewhere and ended there: never told
	waitBudget                 // spent before this try: told at once
)

// wake is one try to relaunch role, and master's message when it is stuck.
func (w *parkWaker) wake(ctx context.Context, token, role string, p bus.Park, old bus.AgentSnapshot) dispatch.ParkWake {
	var kind waitKind
	var profile, session string // the choice, once verified
	r := w.try(ctx, token, role, p, old, &kind, &profile, &session)
	w.mu.Lock()
	again := w.stuck[role] == p.At
	if w.stuck == nil {
		w.stuck = map[string]int64{}
	}
	if r.Wait != "" && kind != waitHold {
		w.stuck[role] = p.At
	} else {
		delete(w.stuck, role)
	}
	w.mu.Unlock()
	if r.Wait != "" && (kind == waitBudget || kind == waitOther && again) {
		if err := w.tell(ctx, token, role, p, r.Wait, true, profile, session); err != nil { // the next try tells
			r.Wait += "; telling " + w.master() + ": " + err.Error()
		}
	}
	return r
}

// try relaunches role, parked by p, whose registration is still old. The
// holds come first (§5.1), then the budget and the holder's look, so a wake
// that cannot start writes nothing.
func (w *parkWaker) try(ctx context.Context, token, role string, p bus.Park, old bus.AgentSnapshot, kind *waitKind, okProfile, okSession *string) dispatch.ParkWake {
	wait := func(format string, a ...any) dispatch.ParkWake {
		return dispatch.ParkWake{Wait: fmt.Sprintf(format, a...)}
	}
	past, err := w.b.SelfRepairPast(ctx)
	if err != nil {
		return wait("%v", err)
	}
	m, err := w.manifest()
	if err != nil {
		return wait("the roles manifest: %v", err)
	}
	profile, session, own, why, err := w.choice(ctx, m, role, p)
	if err != nil {
		return wait("%v", err)
	}
	*okProfile, *okSession = profile, session
	if why == "" && !p.Names(old) && w.proves(old, bus.AgentSnapshot{PID: p.PID, PIDStart: p.PIDStart}, own, session) {
		// What an earlier relaunch left without its proof has it now.
		if _, err := w.b.FencedParkStop(ctx, token, role, p); err != nil {
			return wait("proved late, its park record not dropped yet: %v", err)
		}
		return dispatch.ParkWake{Woken: true, Detail: fmt.Sprintf("pid %d in %s, proved late", old.PID, old.Pane)}
	}
	if err := w.tellFailed(ctx, token, role, p, past[role], profile, session); err != nil { // one not written before: master being swapped, a broker away
		return wait("telling %s: %v", w.master(), err)
	}
	if why != "" { // no relaunch can work: nothing is tried
		if err := w.tell(ctx, token, role, p, why, false, "", ""); err != nil {
			return wait("telling %s: %v", w.master(), err)
		}
		return wait("not relaunched: %s", why)
	}
	if held, err := w.held(ctx, role, bus.ProviderFor(own.Client, own.Provider)); err != nil || held != "" {
		if err != nil {
			return wait("%v", err)
		}
		*kind = waitHold
		return wait("%s", held)
	}
	now, err := w.b.ServerTime(ctx)
	if err != nil {
		return wait("%v", err)
	}
	every, perDay := w.budget()
	*kind = waitBudget
	switch spent, next := selfrepair.Budget(now, past[role].Attempts, every, perDay); {
	case past[role].CrashLoop:
		return wait("budget: a crash loop, until agentbus self-repair reset %s", role)
	case spent > 0:
		return wait("budget: %d relaunches in 24 h", spent)
	case !next.IsZero():
		return wait("budget: next relaunch after %s", next.UTC().Format("15:04"))
	}
	*kind = waitOther
	look, err := w.host.Look(ctx)
	if err == nil {
		err = look.Free(role)
	}
	if err != nil {
		return wait("%v", err)
	}

	nonce, ep := newNonce(), bus.ParkWakeEpisode(p.At, now)
	ev := bus.SwapEvent{Role: role, By: "dispatch", OldPID: old.PID, OldPane: old.Pane, Episode: ep}
	begin := ev
	begin.Reason = "parked, with work waiting"
	if err := w.b.BeginParkWake(ctx, token, role, nonce, begin); err != nil {
		return wait("%v", err)
	}
	finish := func(ev bus.SwapEvent) error { // written even as the dispatcher stops
		fctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Second)
		defer cancel()
		return w.b.FinishSelfRepair(fctx, token, nonce, ev)
	}
	begun, tried := bus.ParkTryAt(now, nonce), "" // this relaunch's mark on the park record, for the next passes (bus.ParkUnproved)
	mark := func(next string) error {             // written even as the dispatcher stops
		fctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Second)
		defer cancel()
		err := w.b.FencedParkTry(fctx, token, role, p, tried, next)
		if err == nil {
			tried = next
		}
		return err
	}
	nothing := func(why string) dispatch.ParkWake { // no failure: the next try judges again
		ev.Event, ev.Error = bus.SwapWarning, why
		if err := finish(ev); err != nil {
			return wait("%s; its end not written: %v", why, err)
		}
		return wait("%s", why)
	}
	stopped := false // by the fence, before the holder was asked
	host := &startedTerm{SoleStarter: w.host}
	err = relaunchOn(ctx, host, w.b.Project(), role, profile, session, func(string) error {
		err := w.fence(ctx, token, role, nonce, bus.ProviderFor(own.Client, own.Provider))
		if err == nil {
			err = mark(begun)
		}
		stopped = err != nil
		return err
	})
	if stopped || termhost.NotStarted(err) {
		why := "nothing started: " + err.Error()
		if tried != "" {
			if err := mark(""); err != nil {
				why += "; its mark not taken back: " + err.Error()
			}
		}
		return nothing(why)
	}
	markErr := ""
	if ev.NewPane = string(host.id); ev.NewPane != "" { // else the mark stays "begun, terminal unknown"
		if err := mark(ev.NewPane); err != nil {
			markErr = "; its terminal not recorded: " + err.Error()
		}
	}
	proved, ok := w.prove(ctx, role, old, own, session)
	switch {
	case ok:
		// The record first: its fenced script drops it only now that another
		// process is registered. One left is dropped by the park pass.
		if _, err := w.b.FencedParkStop(ctx, token, role, p); err != nil {
			ev.Reason = "its park record not dropped yet: " + err.Error() + "; "
			_ = mark("") // proved: the park pass drops the record; else the next try proves it late
		}
		ev.Event, ev.NewPID, ev.NewPane = bus.SwapRelaunched, proved.PID, proved.Pane
		ev.Reason += "woken from its park, resumed " + session[:min(8, len(session))]
		detail := fmt.Sprintf("pid %d in %s, %s", proved.PID, proved.Pane, ev.Reason)
		if err := finish(ev); err != nil {
			detail += "; its end not written: " + err.Error()
		}
		return dispatch.ParkWake{Woken: true, Detail: detail}
	case ctx.Err() != nil:
		return nothing("the dispatcher stopped before the proof")
	}
	ev.Event = bus.SwapFailed
	ev.Error = fmt.Sprintf("no new process of it registered on session %s after %d reads", session, w.proofTries)
	if err != nil {
		ev.Error = "its start failed: " + err.Error() + "; no proof"
	}
	ev.Error += markErr
	if err := finish(ev); err != nil {
		return dispatch.ParkWake{Failed: ev.Error + "; its end not written: " + err.Error()}
	}
	if err := w.tell(ctx, token, role, p, ev.Error, true, profile, session); err != nil {
		return dispatch.ParkWake{Failed: ev.Error + "; telling " + w.master() + ": " + err.Error()} // the next try tells
	}
	return dispatch.ParkWake{Failed: ev.Error}
}

// choice is the profile ("" the role's own) and the session role resumes,
// and that profile as the manifest has it, which the proof checks; or why it
// cannot be. The park record is written by an agent: it is only compared with
// the resume record, whose own two conditions hold (relaunch.ResumeChoice).
func (w *parkWaker) choice(ctx context.Context, m *rolecfg.Manifest, role string, p bus.Park) (profile, session string, run rolecfg.Profile, why string, err error) {
	recs, err := w.b.ResumeRecords(ctx)
	if err != nil {
		return "", "", run, "", err
	}
	rec, ok := recs[role]
	if !ok || rec.Session != p.Session {
		return "", "", run, "its resume record is not of the session it parked", nil
	}
	profile, session, why, _ = relaunch.ResumeChoice(m, role, &rec)
	if why != "" {
		return "", "", run, why, nil
	}
	if profile == "" {
		run, err = m.Resolve(role)
	} else {
		run, err = m.ResolveWith(role, profile)
	}
	if err != nil { // resolved just above
		return "", "", run, err.Error(), nil
	}
	return profile, session, run, "", nil
}

// held is why nothing is relaunched now (§5.1): the project paused or
// suspended, or the provider or the login of role held; "" for none.
func (w *parkWaker) held(ctx context.Context, role, provider string) (string, error) {
	pause, err := w.b.Pause(ctx)
	switch {
	case err != nil:
		return "", err
	case pause != nil && pause.Suspended():
		return "the project is suspended", nil
	case pause != nil:
		return "the project is paused", nil
	}
	marks, err := w.b.QuotaMarks(ctx)
	if err != nil {
		return "", err
	}
	switch bus.HeldReason(marks, role, provider) {
	case bus.HeldQuota:
		return "quota held: " + provider, nil
	case bus.HeldLogin:
		return "login held", nil
	}
	return "", nil
}

// fence is read right before the holder is asked: the lease and the intent
// are still this relaunch's, and no hold came since.
func (w *parkWaker) fence(ctx context.Context, token, role, nonce, provider string) error {
	mine, err := w.b.SelfRepairHeld(ctx, token, role, nonce)
	if err != nil {
		return err
	}
	if !mine {
		return errors.New("the relaunch is no longer its own (the dispatch lease or the role's intent changed)")
	}
	held, err := w.held(ctx, role, provider)
	if err != nil {
		return err
	}
	if held != "" {
		return errors.New(held)
	}
	return nil
}

// prove reads the snapshots until role runs a new process, alive, in a new
// terminal, on the profile's client and provider (self-repair's proof), and
// its client named the session it resumes.
func (w *parkWaker) prove(ctx context.Context, role string, old bus.AgentSnapshot, run rolecfg.Profile, session string) (bus.AgentSnapshot, bool) {
	sleep := w.sleep
	if sleep == nil {
		sleep = time.Sleep
	}
	for i := 0; i < w.proofTries && ctx.Err() == nil; i++ {
		if i > 0 {
			sleep(proofEvery)
		}
		snaps, err := w.b.Agents(ctx)
		if err != nil {
			continue
		}
		if s, ok := snaps[role]; ok && w.proves(s, old, run, session) {
			return s, true
		}
	}
	return bus.AgentSnapshot{}, false
}

// proves reports whether s is the proof that role replaced old.
func (w *parkWaker) proves(s, old bus.AgentSnapshot, run rolecfg.Profile, session string) bool {
	return s.IdentSession == session && relaunch.Replaced(s, old, run, w.procStart)
}

// startedTerm keeps the id of the terminal a start gave.
type startedTerm struct {
	termhost.SoleStarter
	id termhost.TermID
}

func (h *startedTerm) Start(ctx context.Context, s termhost.Spec) (termhost.Term, error) {
	t, err := h.SoleStarter.Start(ctx, s)
	h.id = t.ID
	return t, err
}

// tellFailed tells master of a failed relaunch of this park whose message was
// not written then; its reason is the ledger's.
func (w *parkWaker) tellFailed(ctx context.Context, token, role string, p bus.Park, past bus.SelfRepairRecord, profile, session string) error {
	prefix, failed := bus.ParkWakePrefix(p.At), false
	for ep := range past.Failed {
		failed = failed || strings.HasPrefix(ep, prefix)
	}
	if !failed {
		return nil
	}
	evs, err := w.b.SwapLog(ctx, role, 0)
	if err != nil {
		return err
	}
	why := "its relaunch failed its proof"
	for _, e := range evs { // newest first
		if e.Event == bus.SwapFailed && strings.HasPrefix(e.Episode, prefix) {
			why = e.Error
			break
		}
	}
	return w.tell(ctx, token, role, p, why, true, profile, session)
}

// tell writes master's one message for this park (§5.4), with how to bring the
// agent back: the line for the session choice verified, never one only the
// park record names ("": none was).
func (w *parkWaker) tell(ctx context.Context, token, role string, p bus.Park, why string, retry bool, profile, session string) error {
	byHand := "find the session it should resume, then start it on that one (agentbus help pop)."
	if session != "" {
		byHand = relaunch.RecoveryCommand(w.b.Project(), role, profile, session)
		snaps, err := w.b.Agents(ctx)
		if err != nil {
			return err
		}
		unproved := false
		now, err := w.b.ParkOf(ctx, role) // with this try's mark, which p has not
		if err == nil && now != nil {
			unproved, err = w.b.ParkUnproved(ctx, role, *now, snaps[role])
		}
		if err != nil {
			return err
		}
		if unproved { // pop refuses a role with a live terminal, and so does the next try
			byHand = fmt.Sprintf("a process of it registered without the proof and is not woken; close it with agentbus --project %s retire %s, then %s", w.b.Project(), role, byHand)
		}
	}
	_, err := w.b.FencedCmdOnce(ctx, token, dispatch.ParkWakeMark(role), fmt.Sprint(p.At), "dispatch", w.master(), bus.CmdDirective,
		dispatch.ParkWakeText(role, why, retry, byHand), false)
	return err
}
