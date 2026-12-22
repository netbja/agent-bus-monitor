package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"time"

	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/termhost"
)

// popIntents is the part of the bus a pop holds its role with.
type popIntents interface {
	BeginSwap(ctx context.Context, role string, in bus.SwapIntent, ev ...bus.SwapEvent) error
	SwapIntentOf(ctx context.Context, role string) (bus.SwapIntent, bool, error)
	LogSwap(ctx context.Context, e bus.SwapEvent) error
	EndOwnSwap(ctx context.Context, role string, in bus.SwapIntent) error
}

// popDeps are what a pop runs on (fakes in tests).
type popDeps struct {
	Bus           popIntents
	Host          termhost.SoleStarter
	Project, Self string
	WayOut        func(error) string // how to end a silent holder (silentHolderHelp); nil: not said
}

// agentbus pop <role> [--profile <p>] [--resume <session>] (herdr exit
// §4.2): the master's pop, agent-spawn's successor. It starts the role as a
// new terminal of the project's holder, which builds the command from the
// role's launch template (its own profile or one of its fallback_profiles;
// a session only for a client whose resume is verified).
//
// It never gives a role a second client (dev-review D.6): it holds the
// role's swap intent from before the strict look until the holder answered,
// and starts nothing while another operation holds it, while the role is
// live on any holder of the project, or while either is unknown. No flag
// overrides that. Exit 0, 1 when it or the holder refuses, 2 on a usage
// error.
func runPop(ctx context.Context, d popDeps, args []string, out, errw io.Writer) int {
	const usage = "usage: agentbus pop <role> [--profile <profile>] [--resume <session-id>]"
	args, profile := extractFlag(args, "--profile")
	args, session := extractFlag(args, "--resume")
	switch {
	case len(args) != 1 || !bus.ValidName(args[0]):
		fmt.Fprintln(errw, usage)
		return 2
	case profile != "" && !bus.ValidName(profile):
		fmt.Fprintf(errw, "pop: invalid profile %q\n", profile)
		return 2
	case session != "" && !bus.ValidSessionID(session):
		fmt.Fprintf(errw, "pop: invalid session id %q\n", session)
		return 2
	}
	role := args[0]
	fail := func(format string, a ...any) int {
		fmt.Fprintf(errw, "pop %s: %s\n", role, fmt.Sprintf(format, a...))
		return 1
	}
	in := bus.SwapIntent{Kind: bus.SwapKindPop, By: d.Self, ToProfile: profile, Nonce: bus.NewIntentNonce()}
	ev := bus.SwapEvent{Role: role, Kind: bus.SwapKindPop, By: d.Self, ToProfile: profile}
	switch err := d.Bus.BeginSwap(ctx, role, in, ev); {
	case errors.Is(err, bus.ErrSwapInProgress):
		return fail("%s; nothing started", heldBy(ctx, d.Bus, role))
	case err != nil:
		return fail("cannot tell whether another operation starts it (its intent: %v); nothing started", err)
	}
	t, err := termhost.StartSole(ctx, d.Host, termhost.Spec{Project: d.Project, Name: role, Profile: profile, ResumeSession: session})
	ev.Event, ev.NewPane = bus.SwapRelaunched, string(t.ID)
	if err != nil {
		ev.Event, ev.Error = bus.SwapFailed, err.Error()
	}
	// Whatever the holder answered, and even if the caller gave up meanwhile.
	c, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	if err := d.Bus.LogSwap(c, ev); err != nil {
		fmt.Fprintf(errw, "pop %s: its end is not in the ledger (agentbus swaps): %v\n", role, err)
	}
	if err := d.Bus.EndOwnSwap(c, role, in); err != nil {
		fmt.Fprintf(errw, "pop %s: its intent is not ended (%v); one of its own ends by itself within %v\n", role, err, bus.SwapTTL)
	}
	switch {
	case errors.Is(err, termhost.ErrRoleLive):
		return fail("%v; nothing started: agentbus --project %s attach %s shows it", err, d.Project, role)
	case errors.Is(err, termhost.ErrHoldersUnknown):
		code := fail("%v; nothing started", err)
		if d.WayOut != nil {
			fmt.Fprint(errw, d.WayOut(err))
		}
		return code
	case err != nil:
		return fail("%v", err)
	}
	fmt.Fprintln(out, popStarted(role, t.ID))
	return 0
}

// heldBy says which operation holds role's intent.
func heldBy(ctx context.Context, b popIntents, role string) string {
	in, held, err := b.SwapIntentOf(ctx, role)
	if err != nil || !held { // it ended, or cannot be read, since it refused this one
		return "another operation on " + role + " was in progress"
	}
	s := fmt.Sprintf("a %s of %s is in progress", bus.SwapKindWord(in.Kind), role)
	if bus.ValidName(in.By) { // any client may write it: nothing else reaches the terminal
		s += " (by " + in.By + ")"
	}
	return s
}

// popStarted is the line pop prints for a role it started (agentbus init
// prints it too, §4.1 step 6).
func popStarted(role string, id termhost.TermID) string {
	return fmt.Sprintf("%s: started (%s); agentbus attach %s shows it", role, id, role)
}
