package main

import (
	"context"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/dispatch"
	"github.com/netbja/agent-bus-monitor/internal/agentcaller"
)

// requestReopener is the agent that may reopen a request (cleaning-up-agents
// §8.5), proved by its process ancestry; anyone else names the person with
// --as.
const requestReopener = "master"

// requestReopenCmd: request reopen <task> --reason <text> [--as <person>].
// A request closed on merge goes back to the state it was closed from.
func requestReopenCmd(ctx context.Context, b *bus.Bus, self string, args []string, out io.Writer) error {
	args, as := extractFlag(args, "--as")
	args, reason := extractFlag(args, "--reason")
	if len(args) != 1 || strings.TrimSpace(reason) == "" {
		return fmt.Errorf("usage: request reopen <task> --reason <text> [--as <person>]")
	}
	task := args[0]
	by, person, err := stepsActor(ctx, self, as, "reopening a request")
	if err != nil {
		return err
	}
	if !person {
		if err := proveReopener(ctx, b, self); err != nil {
			return err
		}
	}
	state, err := b.ReopenRequest(ctx, task, by, reason, person)
	if err != nil {
		return fmt.Errorf("request reopen: %w", err)
	}
	e := bus.AuditEntry{Action: "reopen", Actor: by, Target: task, Outcome: bus.AuditOK, Detail: "back to " + state + ": " + reason}
	if person {
		e.Human = "yes"
	}
	b.AuditAfter(ctx, e)
	_, err = fmt.Fprintf(out, "%s: reopened, back to %s (its close on merge kept in reopened)\n", task, state)
	return err
}

// reopenHost is this process's ancestor chain, nearest first, and this
// host's boot id: what proves master runs this (tests replace it).
var reopenHost = func() ([]dispatch.ProcID, string, error) {
	chain := dispatch.Ancestors(os.Getpid())
	if len(chain) == 0 {
		return nil, "", agentcaller.ErrNoAncestry
	}
	boot, err := dispatch.BootID()
	return chain, boot, err
}

// proveReopener: the caller is master, by name and by its own process:
// master's verified snapshot in this project (pid, pid_start, and a boot id
// that is this host's) is an ancestor of this process. AGENT_BUS_AGENT is
// the caller's to set, so it proves nothing (reviewer-codex on 4c-1); a pid
// and start time name a process only on one host, so a snapshot of another
// host, or with no boot id, proves nothing either (reviewer-codex, round 2);
// nor does an ancestry or a snapshot that cannot be read.
func proveReopener(ctx context.Context, b *bus.Bus, self string) error {
	refuse := fmt.Errorf("request reopen: only %s (its own process, on this host) or the person (--as <person>) reopens a request", requestReopener)
	if self != requestReopener || requestDeps.Getenv("AGENT_BUS_AGENT") != requestReopener {
		return refuse
	}
	cannot := func(err error) error {
		return fmt.Errorf("request reopen: cannot prove that %s runs this (%v); the person may, with --as <person>", requestReopener, err)
	}
	chain, boot, err := reopenHost()
	if err != nil {
		return cannot(err)
	}
	snaps, err := b.Agents(ctx)
	if err != nil {
		return cannot(err)
	}
	s, ok := snaps[requestReopener]
	if !ok || s.PID <= 0 || s.PIDStart == 0 || s.BootID == "" || s.BootID != boot {
		return refuse
	}
	for _, a := range chain {
		if a.PID == s.PID && a.Start == s.PIDStart {
			return nil
		}
	}
	return refuse
}
