package main

import (
	"context"
	"fmt"
	"io"
	"strings"

	"github.com/netbja/agent-bus-monitor/bus"
)

// requestReopener is the agent that may reopen a request (cleaning-up-agents
// §8.5), from its own launch; anyone else names the person with --as.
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
	if !person && (self != requestReopener || requestDeps.Getenv("AGENT_BUS_AGENT") != requestReopener) {
		return fmt.Errorf("request reopen: only %s (from its own launch) or the person (--as <person>) reopens a request", requestReopener)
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
