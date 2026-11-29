package main

import (
	"context"
	"fmt"
	"io"
	"strings"

	"github.com/netbja/agent-bus-monitor/bus"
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
		if err := proveReopener(ctx, b.Project(), self); err != nil {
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

// proveReopener: the caller is master, by name and by its process ancestry:
// master's verified pid in this project is an ancestor of this process.
// AGENT_BUS_AGENT is the caller's to set, so it proves nothing
// (reviewer-codex on 4c-1); an ancestry that cannot be read proves nothing
// either.
func proveReopener(ctx context.Context, project, self string) error {
	refuse := fmt.Errorf("request reopen: only %s (its own process) or the person (--as <person>) reopens a request", requestReopener)
	if self != requestReopener || requestDeps.Getenv("AGENT_BUS_AGENT") != requestReopener || requestDeps.AgentCaller == nil {
		return refuse
	}
	caller, err := requestDeps.AgentCaller(ctx)
	switch {
	case err != nil:
		return fmt.Errorf("request reopen: cannot prove that %s runs this (%v); the person may, with --as <person>", requestReopener, err)
	case caller != project+"/"+requestReopener:
		return refuse
	}
	return nil
}
