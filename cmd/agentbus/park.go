package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/internal/dispatchsvc"
)

// parkDeps is what agentbus park reads and writes (tests replace them).
type parkDeps struct {
	Getenv func(string) string
	Work   func(ctx context.Context, role string) (dispatchsvc.ParkWork, error)
	Ident  func(ctx context.Context) bus.AgentIdent
	Intent func(ctx context.Context, role, report string, who bus.AgentIdent, by, build string) (bus.Park, error)
	Status func(ctx context.Context, agent, state, msg string, who bus.AgentIdent) error
	Build  string
}

// runPark is `agentbus park <self> --report <id>` (cleaning-up-agents §4.2):
// the agent parks itself, refused on the first check that fails with nothing
// written. Check 3 (no uncommitted change, unpushed held branch or stash
// naming it) is read here, in its own directory; checks 1, 2, 4 and 5 (no
// accepted request, nothing actionable waiting, its own report, its
// resumable session) by ParkIntent's script, with its identity as status
// reads it. Then it declares idle "parked"; the dispatcher closes its
// terminal once it is idle (§4.3).
func runPark(ctx context.Context, d parkDeps, args []string, stdout, stderr io.Writer) int {
	args, report := extractFlag(args, "--report")
	if report == "" {
		args, report = extractFlag(args, "-r")
	}
	if len(args) != 1 || strings.HasPrefix(args[0], "-") {
		fmt.Fprintln(stderr, "usage: agentbus park <self> --report <id>")
		return 2
	}
	role := args[0]
	if self := agentIdentity(d.Getenv); self == "" || self != role {
		fmt.Fprintf(stderr, "park: an agent parks itself: %q is not this process's agent (AGENT_BUS_AGENT=%q)\n", role, self)
		return 2
	}
	if role == bus.ACLMaster {
		fmt.Fprintln(stderr, bus.ErrParkMaster)
		return 1
	}
	if report == "" {
		fmt.Fprintln(stderr, "park: --report <id> names your hand-off report: report it first (agentbus report "+role+" …), then park with its id")
		return 2
	}
	work, err := d.Work(ctx, role)
	if err != nil {
		fmt.Fprintf(stderr, "park: refused, your work could not be checked: %v\n", err)
		return 1
	}
	if !work.Empty() {
		var why []string
		if len(work.Dirty) > 0 {
			why = append(why, "uncommitted changes in "+strings.Join(work.Dirty, ", "))
		}
		if len(work.Unpushed) > 0 {
			why = append(why, "not on the remote: "+strings.Join(work.Unpushed, ", "))
		}
		if len(work.Stashes) > 0 {
			why = append(why, "stashes naming you: "+strings.Join(work.Stashes, "; "))
		}
		fmt.Fprintf(stderr, "park: refused, work you would lose: %s\n", strings.Join(why, "; "))
		return 1
	}
	who := d.Ident(ctx)
	if _, err := d.Intent(ctx, role, report, who, bus.ParkBySelf, d.Build); err != nil {
		hint := ""
		switch {
		case errors.Is(err, bus.ErrParkRefused):
			hint = ": finish or block the accepted request, drain what waits (subscribe --drain), then park again"
		case errors.Is(err, bus.ErrParkNotOwnReport):
			hint = ": --report must be your own hand-off report (agentbus report " + role + " …)"
		case errors.Is(err, bus.ErrParkNotVerified):
			hint = ": run park from your own client's terminal, after an agentbus status from it"
		case errors.Is(err, bus.ErrParkNoResume):
			hint = ": this session cannot be resumed, so it cannot be parked; master can retire it"
		}
		fmt.Fprintf(stderr, "%v%s\n", err, hint)
		return 1
	}
	if err := d.Status(ctx, role, "idle", "parked", who); err != nil {
		fmt.Fprintf(stderr, "park: the intent is recorded, but your idle status failed (%v): run agentbus status %s idle parked\n", err, role)
	}
	fmt.Fprintf(stdout, "park intent recorded (report %s): end your turn now. The dispatcher closes this terminal once you are idle; anything that comes in first drops the intent and wakes you.\n", report)
	return 0
}
