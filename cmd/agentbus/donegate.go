package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"

	"github.com/netbja/agent-bus-monitor/bus"
)

// The done gate (claude-bp §1.1): a gated role's request done, or its
// report --done, names the commit its last check passed at (--commit), or
// says why there is no code (--no-code). It reads the agent's own record in
// {p}:checks, which the agent can write itself: a guard against a done
// claimed on a red or unchecked tree, not a barrier (§1.2). The barrier is
// the merge, where the base's check runs again on the head.

// doneGated: agent's role has check_gate. A seam for the tests; an
// unreadable manifest gates (gatedRole).
var doneGated = func(agent string) bool { return gatedRole(os.Environ(), agent) }

// errDoneRemedy ends every refusal: what the agent does next.
const errDoneRemedy = "run agentbus check at the commit, then done --commit <sha>; or --no-code \"<why>\" when the task changed no code"

// checkDone judges agent's done. It returns the reply's suffix (the
// --no-code reason, "" else) or the refusal. A non-gated agent is never
// refused, as before the gate. A record that cannot be read refuses: it is
// unknown, never a pass.
func checkDone(ctx context.Context, b *bus.Bus, agent, commit, noCode string) (string, error) {
	suffix := ""
	if noCode != "" {
		suffix = " (no code: " + noCode + ")"
	}
	if !doneGated(agent) {
		return suffix, nil
	}
	if commit != "" && noCode != "" {
		return "", errors.New("--commit names the checked code, --no-code says there is none: not both")
	}
	if commit == "" {
		if strings.TrimSpace(noCode) == "" {
			return "", fmt.Errorf("%s's role is check-gated: done needs --commit <sha> (a check passed there) or --no-code \"<why>\"", agent)
		}
		return suffix, nil
	}
	rec, ok, err := b.Check(ctx, agent)
	if err != nil {
		return "", fmt.Errorf("the check record of %s: %w: %s", agent, err, errDoneRemedy)
	}
	if !ok {
		return "", fmt.Errorf("no check recorded for %s: %s", agent, errDoneRemedy)
	}
	if !strings.HasPrefix(rec.Head, commit) {
		return "", fmt.Errorf("the last check of %s ran at %s, not at %s: %s", agent, short(rec.Head), short(commit), errDoneRemedy)
	}
	switch rec.Result {
	case bus.CheckAbsent: // no check.sh on the base: the gate is off for the project
		return suffix, nil
	case bus.CheckPass:
		if !rec.Clean {
			return "", fmt.Errorf("the check of %s passed at %s with uncommitted changes: commit them, then %s", agent, short(commit), errDoneRemedy)
		}
		return suffix, nil
	default:
		return "", fmt.Errorf("the last check of %s at %s is %s, not a pass: %s", agent, short(commit), rec.Result, errDoneRemedy)
	}
}

// short is a sha cut to 12 characters for a message.
func short(sha string) string {
	if len(sha) > 12 {
		return sha[:12]
	}
	return sha
}
