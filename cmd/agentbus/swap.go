package main

import (
	"context"

	"fmt"
	"io"
	"os"
	"os/exec"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/config"
	"github.com/netbja/agent-bus-monitor/dispatch"
	"github.com/netbja/agent-bus-monitor/holder"
	"github.com/netbja/agent-bus-monitor/internal/dispatchsvc"
	"github.com/netbja/agent-bus-monitor/mission"
	"github.com/netbja/agent-bus-monitor/relaunch"
	"github.com/netbja/agent-bus-monitor/rolecfg"
	"github.com/netbja/agent-bus-monitor/termhost"
)

// `agentbus swap <role> --profile <profile> [--now] [--force]` (spec
// 2026-10-16-quota-resume-and-fallback-design.md §6): replace an agent by the
// same role on another profile, checking everything that can be checked
// before anything is closed, and proving the replacement before it reports
// success. Run by master after a person's yes (relayed to the dispatcher
// from master's terminal), or by the person.

// swapDeps are the outside world of a swap; tests replace every one.
type swapDeps struct {
	Env       func(string) string
	Manifest  func() (*rolecfg.Manifest, error)
	LookPath  func(string) (string, error)
	ProcStart func(pid int) (uint64, error)
	ClosePane func(ctx context.Context, pane string) error
	// Terms lists the project's holder terminals and Ancestor walks the
	// process table: closeBoundPane's proof that a pane is the agent's own.
	Terms    func(ctx context.Context, project string) ([]termhost.Term, error)
	Ancestor func(candidates []int, self int) (int, bool)
	Spawn    func(ctx context.Context, role, project, profile string) error
	Now      func() time.Time
	Sleep    func(time.Duration)
	PIDGone  time.Duration // wait for the old process (15 s)
	Proof    time.Duration // wait for the new identity (60 s)
	Recent   time.Duration // a working declaration this recent is a running turn (2 min)
	// Runtime inspects a pane live and PopRetireAfter is condition 9's
	// delay, for retire --forget's re-judgements (pop-auto-retire §4).
	Runtime        dispatch.Runtime
	PopRetireAfter time.Duration
}

func realSwapDeps(env []string, project string) swapDeps {
	d := swapDeps{
		Env: os.Getenv,
		Manifest: func() (*rolecfg.Manifest, error) {
			path, err := manifestPath(env)
			if err != nil {
				return nil, err
			}
			return rolecfg.Load(path)
		},
		LookPath:       exec.LookPath,
		ProcStart:      dispatch.ProcStart,
		PopRetireAfter: config.Machine(os.Getenv).Duration("dispatch.pop_retire_after"),
		// The project's holder (herdr exit §4.2): the old terminal closed,
		// the role started anew on the profile chosen (its own or one of its
		// fallback_profiles: the holder starts no other).
		ClosePane: func(ctx context.Context, pane string) error {
			h, err := holder.NewHost(project, holder.BuildID(), os.Getenv)
			if err != nil {
				return err
			}
			return h.Close(ctx, termhost.TermID(pane))
		},
		Terms: func(ctx context.Context, project string) ([]termhost.Term, error) {
			h, err := holder.NewHost(project, holder.BuildID(), os.Getenv)
			if err != nil {
				return nil, err
			}
			return h.List(ctx, project)
		},
		Ancestor: dispatch.AncestorAmong,
		Spawn: func(ctx context.Context, role, project, profile string) error {
			h, err := holder.NewHost(project, holder.BuildID(), os.Getenv)
			if err != nil {
				return err
			}
			_, err = h.Start(ctx, termhost.Spec{Project: project, Name: role, Profile: profile})
			return err
		},
		Now: time.Now, Sleep: time.Sleep,
		PIDGone: 15 * time.Second, Proof: 60 * time.Second, Recent: 2 * time.Minute,
	}
	if rt, err := dispatchsvc.Runtime(project, os.Getenv); err == nil {
		d.Runtime = rt
	}
	return d
}

const swapUsage = "usage: agentbus swap <role> (--profile <profile> | --back) [--reason <text>] [--now] [--force]"

func runSwap(ctx context.Context, b *bus.Bus, d swapDeps, self string, args []string, out, errw io.Writer) int {
	args, now := extractBool(args, "--now")
	args, force := extractBool(args, "--force")
	args, back := extractBool(args, "--back")
	var role, profile, reason string
	for i := 0; i < len(args); i++ {
		switch {
		case args[i] == "--profile" && i+1 < len(args):
			profile = args[i+1]
			i++
		case args[i] == "--reason" && i+1 < len(args):
			reason = args[i+1]
			i++
		case role == "" && !strings.HasPrefix(args[i], "-"):
			role = args[i]
		default:
			fmt.Fprintln(errw, swapUsage)
			return 2
		}
	}
	if back == (profile != "") || role == "" || !bus.ValidName(role) || (profile != "" && !bus.ValidName(profile)) {
		fmt.Fprintln(errw, swapUsage) // exactly one of --profile and --back
		return 2
	}
	fail := func(format string, a ...any) int {
		fmt.Fprintf(errw, "swap %s: "+format+"\n", append([]any{role}, a...)...)
		return 1
	}

	// 6.1 Preflight: nothing changes before every check has passed.
	m, err := d.Manifest()
	if err != nil {
		return fail("role manifest: %v", err)
	}
	if _, ok := m.Roles[role]; !ok {
		return fail("unknown role in ROLES_TOML")
	}
	// Its own profile is the project's (its template tab's --profile, else
	// roles.toml's: relaunch.OwnProfile); the targets are roles.toml's own profile and
	// its fallback_profiles, so a role whose client the project chose can go
	// back to roles.toml's without --force (spec, the reader table).
	own, err := relaunch.OwnProfile(m, d.Env, b.Project(), role)
	if err != nil {
		return fail("%v", err)
	}
	manifestOwn, err := m.Resolve(role)
	if err != nil {
		return fail("%v", err)
	}
	if back {
		profile = own.Profile
	}
	allowed := profile == own.Profile || profile == manifestOwn.Profile
	for _, f := range m.Fallbacks(role) {
		allowed = allowed || f == profile
	}
	if !allowed && !force {
		return fail("profile %s is neither the role's profile (%s) nor one of its fallback_profiles (agentbus roles fallbacks %s); --force accepts any defined profile",
			profile, own.Profile, role)
	}
	target, err := m.ResolveWith(role, profile)
	if err != nil {
		return fail("profile %s: %v", profile, err)
	}
	// checkFallbacks holds fallbacks to another provider than roles.toml's
	// profile; against the project's own one a target may share its provider,
	// and would be held with it.
	if profile != own.Profile && target.Provider == own.Provider && !force {
		return fail("profile %s draws on %s, as its own profile %s: it would be held with it; --force accepts it", profile, own.Provider, own.Profile)
	}
	if !allowed {
		fmt.Fprintf(errw, "notice: --force: %s is not a fallback of %s\n", profile, role)
	}
	if exe := rolecfg.ClientExecutable(target); exe == "" {
		return fail("profile %s has no client executable", profile)
	} else if _, err := d.LookPath(exe); err != nil {
		return fail("client executable %s not found on PATH", exe)
	}

	snaps, err := b.Agents(ctx)
	if err != nil {
		return fail("%v", err)
	}
	snap, ok := snaps[role]
	if !ok || snap.Pane == "" || snap.PID == 0 {
		return fail("no verified pane recorded for %s (agentbus agents): nothing to replace", role)
	}
	if start, err := d.ProcStart(snap.PID); err != nil || start != snap.PIDStart {
		return fail("its recorded process (pid %d) is not running any more: start it with agentbus --project %s pop %s --profile %s",
			snap.PID, b.Project(), role, profile)
	}
	if term := d.Env("AGENTBUS_TERM_ID"); term != "" && (term == snap.Pane || strings.HasSuffix(snap.Pane, "/"+term)) {
		return fail("an agent cannot swap itself: run it from master's terminal or your own")
	}

	// Back to its own profile (§11.3): only when something differs — it runs
	// on a fallback, another client or provider, or a model other than the
	// one roles.toml now configures (an unknown launched model counts).
	fallbacks, err := b.Fallbacks(ctx)
	if err != nil {
		return fail("%v", err)
	}
	fbRec, onFallback := fallbacks[role]
	ownModel := ownModelNow(m, role, own, rolecfg.StoreRecords(ctx, b))
	if profile == own.Profile && !onFallback && snap.Client == own.Client && snap.Provider == own.Provider && ownModel != "" && snap.Model == ownModel {
		return fail("already on its own profile (%s) and model (%s): nothing to swap back", own.Profile, ownModel)
	}
	fromProfile := own.Profile
	if onFallback {
		fromProfile = fbRec.Profile
	}

	if code := openWork(ctx, b, role, fail); code != 0 {
		return code
	}
	if !now {
		obs, err := b.Observed(ctx)
		if err != nil {
			return fail("%v", err)
		}
		if o, ok := obs[role]; ok && o.Busy && o.Fresh(d.Now().UnixMilli()) {
			return fail("its pane runs a turn right now; wait, or pass --now (the turn is lost)")
		}
		if snap.State == "working" && d.Now().Sub(time.UnixMilli(snap.TS)) < d.Recent {
			return fail("it declared working %s ago; wait, or pass --now (the turn is lost)", d.Now().Sub(time.UnixMilli(snap.TS)).Round(time.Second))
		}
	}

	// 6.2 Handoff. A begin left without an end by a dead caller is closed in
	// the ledger first (§11.2); the new begin goes with the intent.
	closeInterrupted(ctx, b, role, self)
	marks0, err := b.QuotaMarks(ctx)
	if err != nil {
		return fail("%v", err)
	}
	intent := bus.SwapIntent{ToProfile: profile, By: self, OldPID: snap.PID, OldStart: snap.PIDStart, Nonce: bus.NewIntentNonce()}
	if err := b.BeginSwap(ctx, role, intent,
		bus.SwapEvent{FromProfile: fromProfile, ToProfile: profile, FromProvider: snap.Provider, ToProvider: target.Provider,
			ToModel: target.Model, By: self, Reason: reason, OldPID: snap.PID, OldPane: snap.Pane,
			Episode: marks0["hold:"+snap.Provider]}); err != nil {
		return fail("%v", err)
	}
	failed := func(step, format string, a ...any) int {
		msg := fmt.Sprintf(format, a...)
		_ = b.LogSwap(context.Background(), bus.SwapEvent{Role: role, Event: bus.SwapFailed, ToProfile: profile, By: self, Error: step + ": " + msg})
		return fail("%s", msg)
	}
	warn := func(format string, a ...any) int {
		msg := fmt.Sprintf(format, a...)
		_ = b.LogSwap(context.Background(), bus.SwapEvent{Role: role, Event: bus.SwapWarning, ToProfile: profile, By: self, Error: msg})
		return fail("%s", msg)
	}
	ended := false
	end := func() {
		if !ended {
			ended = true
			_ = b.EndOwnSwap(context.Background(), role, intent)
		}
	}
	defer end()
	recovery := fmt.Sprintf("recover with: agentbus --project %s pop %s (its own profile, %s)", b.Project(), role, own.Profile)
	if own.Profile != manifestOwn.Profile { // the project's own profile, not roles.toml's
		recovery = fmt.Sprintf("recover with: agentbus --project %s pop %s --profile %s (its own profile)", b.Project(), role, own.Profile)
	}
	// With the intent written, no request or challenge opens on it any more
	// (refuseWhileSwapping): look again for what opened since the first scan.
	if code := openWork(ctx, b, role, func(f string, a ...any) int { return failed("open work", f, a...) }); code != 0 {
		return code
	}
	// A wake the dispatcher reserved before the intent may still be typing:
	// let it land in the old pane rather than in a closing one.
	for deadline := d.Now().Add(10 * time.Second); ; d.Sleep(200 * time.Millisecond) {
		w, ok, err := b.Wake(ctx, role)
		if err != nil { // unknown is not "not typing": nothing is closed
			return failed("wake record", "cannot read its wake record (%v); nothing was replaced", err)
		}
		if !ok || w.State != "prompting" {
			break
		}
		if d.Now().After(deadline) {
			return failed("wake in progress", "a wake is still being typed into its pane; retry in a minute")
		}
	}
	if err := closeBoundPane(ctx, d, b.Project(), role, snap); err != nil {
		return failed("close", "%v; nothing was replaced", err)
	}
	for deadline := d.Now().Add(d.PIDGone); ; d.Sleep(200 * time.Millisecond) {
		if start, err := d.ProcStart(snap.PID); err != nil || start != snap.PIDStart {
			break
		}
		if d.Now().After(deadline) {
			return failed("old process", "pane %s closed but pid %d is still running after %s; %s", snap.Pane, snap.PID, d.PIDGone, recovery)
		}
	}

	// 6.3 Launch and proof.
	if err := d.Spawn(ctx, role, b.Project(), profile); err != nil {
		return failed("launch", "the old pane is closed and the launch failed: %v\n%s", err, recovery)
	}
	var proved bus.AgentSnapshot
	for deadline := d.Now().Add(d.Proof); ; d.Sleep(500 * time.Millisecond) {
		cur, err := b.Agents(ctx)
		if err == nil {
			if s, ok := cur[role]; ok && relaunch.Replaced(s, snap, target, d.ProcStart) {
				proved = s
				break
			}
		}
		if d.Now().After(deadline) {
			return failed("proof", "no proof of replacement after %s (a new pid, alive, in a new pane, on %s/%s)\n%s",
				d.Proof, target.Client, target.Provider, recovery)
		}
	}
	// The commit point (§11.2): done (or back) and the fallback state together.
	var fb *bus.FallbackRecord
	if profile != own.Profile {
		// The episode current at this swap's begin (§11.3), even when the role
		// was already on another fallback.
		held := marks0["hold:"+own.Provider]
		fb = &bus.FallbackRecord{OwnProfile: own.Profile, OwnProvider: own.Provider, Profile: profile, Provider: target.Provider,
			By: self, Reason: reason, HeldEpisode: held}
	}
	if err := b.FinishSwap(ctx, bus.SwapEvent{Role: role, FromProfile: fromProfile, ToProfile: profile, ToProvider: target.Provider,
		ToModel: target.Model, By: self, Reason: reason, NewPID: proved.PID, NewPane: proved.Pane}, fb); err != nil {
		// The agent is replaced but not recorded: keep the intent (it expires in
		// 3 min), so the begin reads as interrupted and the next swap records it.
		ended = true
		return fail("replaced (pane %s, pid %d), but the ledger and fallback state were not written: %v; check agentbus swaps", proved.Pane, proved.PID, err)
	}
	fmt.Fprintf(out, "swapped %s: %s -> %s (%s, %s), pane %s, pid %d\n",
		role, fromProfile, profile, target.Provider, target.Model, proved.Pane, proved.PID)

	// The work it had in flight, sent only now, so the old process never
	// read it; through the hold's resume mark when its old provider is held.
	// The swap is done either way; a resume that cannot be sent is a failure
	// the caller must see, with the command that sends it.
	retry := fmt.Sprintf("send it with: agentbus --project %s cmd %s \"Resume the work your previous process left (agentbus board, your thread).\"", b.Project(), role)
	text, ok, err := swapResumeText(ctx, b, role, snap, profile)
	if err != nil {
		return warn("swapped, but its in-flight work could not be read (%v); %s", err, retry)
	}
	// The intent stays until this resume is written (end() runs on return):
	// the dispatcher keeps the hold and sends no resume of its own meanwhile,
	// and after it, finds the shared mark set.
	if !ok {
		return 0
	}
	marks, err := b.QuotaMarks(ctx)
	if err != nil {
		return warn("swapped, but the resume was not sent (%v); %s", err, retry)
	}
	// A release that published its resume before the intent (the hold may be
	// gone since): if it is still unread or unacknowledged, the new process
	// gets it from the queue (keyed by the name), and nothing more is sent.
	if snap.Provider != "" {
		queued, err := releaseResumeQueued(ctx, b, role, snap.Provider)
		if err != nil {
			return warn("swapped, but the resume was not sent (%v); %s", err, retry)
		}
		if queued {
			fmt.Fprintf(out, "the release's resume is already queued for %s\n", role)
			return 0
		}
	}
	sent := false
	if episode := marks["hold:"+snap.Provider]; episode != "" && snap.Provider != "" {
		// Marked, so the release, still to come, sends no second one. A mark
		// already set with nothing queued: the old process read it, the new
		// one still needs it (below).
		sent, err = b.CmdOnce(ctx, "resumed:"+snap.Provider+":"+role, episode, self, role, text)
	}
	if err == nil && !sent {
		_, err = b.Cmd(bus.Composed(ctx), self, role, bus.CmdDirective, "", text) // composed: the resume (§7.1)
	}
	if err != nil {
		return warn("swapped, but the resume was not sent (%v); %s", err, retry)
	}
	fmt.Fprintf(out, "resume sent to %s\n", role)
	return 0
}

// closeInterrupted closes in the ledger a begin left without an end by a
// dead caller (§11.2), as what it was: a swap, a retire or a reload (its
// kind kept, lifecycle part C).
func closeInterrupted(ctx context.Context, b *bus.Bus, role, self string) {
	bad, ev, err := b.Interrupted(ctx, role)
	if err != nil || !bad {
		return
	}
	what := bus.SwapKindWord(ev.Kind)
	_ = b.LogSwap(ctx, bus.SwapEvent{Role: role, Event: bus.SwapFailed, ToProfile: ev.ToProfile, By: self, Kind: ev.Kind,
		Error: "interrupted: the " + what + " begun at " + ev.ID + " never finished"})
}

// openWork refuses (exit 1) while agent takes part in open work keyed by its
// name: a 4-eyes challenge on either side, a mission attempt in progress.
func openWork(ctx context.Context, b *bus.Bus, agent string, fail func(string, ...any) int) int {
	reviews, err := b.ReviewsOf(ctx, agent)
	if err != nil {
		return fail("%v", err)
	}
	missions, err := mission.HeldBy(ctx, b, agent)
	if err != nil {
		return fail("%v", err)
	}
	open := append(reviews, missions...)
	if len(open) == 0 {
		return 0
	}
	sort.Strings(open)
	return fail("it takes part in open work that is keyed by its name; close it first (verdict, mission reassign):\n  %s",
		strings.Join(open, "\n  "))
}

// swapResumeText is the directive of the agent's in-flight work, if any.
func swapResumeText(ctx context.Context, b *bus.Bus, role string, old bus.AgentSnapshot, profile string) (string, bool, error) {
	board, err := b.Board(ctx)
	if err != nil {
		return "", false, err
	}
	var tasks []string
	for task, e := range board {
		if e.Owner == role && e.State == "accepted" {
			tasks = append(tasks, task)
		}
	}
	sort.Strings(tasks)
	if len(tasks) == 0 && old.State != "working" {
		return "", false, nil
	}
	what := "the turn you were running"
	if len(tasks) > 0 {
		if len(tasks) > 5 {
			tasks = append(tasks[:5], strconv.Itoa(len(tasks)-5)+" more")
		}
		what = strings.Join(tasks, ", ")
	}
	return fmt.Sprintf("You replace %s on the profile %s: the previous process stopped mid-work. "+
		"Resume where it stopped (%s): read the board and your thread, then report as usual.", role, profile, what), true, nil
}

// releaseResumeQueued: the dispatcher's resume to agent for provider's current episode
// is still unread by agent's group (after its last-delivered id), so the new
// process will drain it.
func releaseResumeQueued(ctx context.Context, b *bus.Bus, agent, provider string) (bool, error) {
	// Only the current episode's resume counts: the entry written under the
	// mark's present value (an older episode's, still unread, is not it).
	mark := "resumed:" + provider + ":" + agent
	marks, err := b.QuotaMarks(ctx)
	if err != nil {
		return false, err
	}
	if marks[mark] == "" {
		return false, nil
	}
	latest, err := b.EpisodeEntry(ctx, agent, mark, marks[mark])
	if err != nil || latest == "" {
		return false, err
	}
	o, err := b.Obligation(ctx, agent, bus.DefaultHorizon)
	if err != nil {
		return false, err
	}
	if streamIDAfter(latest, o.LastDelivered) {
		return true, nil // unread
	}
	return b.PendingFor(ctx, agent, latest) // delivered, not acknowledged: reclaimed by the next read
}

// streamIDAfter: stream id a is strictly after b ("" is before everything).
func streamIDAfter(a, b string) bool {
	parse := func(id string) (uint64, uint64, bool) {
		ms, seq, _ := strings.Cut(id, "-")
		m, err1 := strconv.ParseUint(ms, 10, 64)
		s, err2 := strconv.ParseUint(seq, 10, 64)
		return m, s, err1 == nil && err2 == nil
	}
	am, as, ok := parse(a)
	if !ok {
		return false
	}
	bm, bs, ok := parse(b)
	if !ok {
		return true
	}
	return am > bm || am == bm && as > bs
}

// ownModelNow is the model a role's own profile runs now, "" unknown: what
// its launch would run (rolecfg.ConfiguredModel, the table and the records
// doctor reads too).
func ownModelNow(m *rolecfg.Manifest, role string, own rolecfg.Profile, recs func(string) rolecfg.FollowRecords) string {
	tbl, err := rolecfg.ModelTable()
	if err != nil {
		tbl = nil
	}
	run, _ := m.ConfiguredModel(role, own, tbl, time.Now(), recs)
	return run.Model
}
