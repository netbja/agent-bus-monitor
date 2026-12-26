package agentcaller

import (
	"context"
	"fmt"
	"os"

	"github.com/netbja/agent-bus-monitor/dispatch"
	"github.com/netbja/agent-bus-monitor/holder"
)

// RefuseDrain is why this process may not run a person's holder drain, as
// command, "" when it is the person's (dev-review D.8): no agent's variables,
// Refuse, then no holder of this host above it (an agent just popped, that the
// bus does not know yet, runs under one). agentbus and busmon both ask it.
func RefuseDrain(ctx context.Context, getenv func(string) string, ancestor func(context.Context) (string, error), command string) string {
	if why := Refuse(ctx, getenv, ancestor, "draining the holders", command); why != "" {
		return why
	}
	if term := getenv("AGENTBUS_TERM_ID"); term != "" {
		return fmt.Sprintf("draining the holders is the person's act, and this runs in an agent's terminal (AGENTBUS_TERM_ID=%q); run %s from your own shell", term, command)
	}
	return UnderHolder(getenv, command)
}

// UnderHolder is why this process may not run a person's command: a holder of
// this host is above it. It asks no broker, so none that the caller chose can
// answer for it.
func UnderHolder(getenv func(string) string, command string) string {
	var pids []int
	for _, p := range dispatch.Ancestors(os.Getpid()) {
		pids = append(pids, p.PID)
	}
	if len(pids) == 0 {
		return "" // no ancestry on this host, as Refuse reads it
	}
	switch pid, err := holder.Above(getenv, pids); {
	case err != nil:
		return fmt.Sprintf("it is the person's act, and whether an agent runs this cannot be checked (%v)", err)
	case pid != 0:
		return fmt.Sprintf("it is the person's act, and this runs in an agent's terminal, under the holder (pid %d); run %s from your own shell", pid, command)
	}
	return ""
}
