package main

import (
	"context"
	"fmt"

	"github.com/netbja/agent-bus-monitor/bus"
)

// verdictAuthorCheck refuses a verdict whose --ref names a challenge open on
// the reviewer that another agent opened: the challenger is the author the
// ledger, the retro and the notice must name (retro-signals-fix: verdicts on
// coder2's acl-sync-1 were recorded as coder's and sent to coder). No ref, a
// ref not open on the reviewer, or the conductor's gate (its author is the
// change's owner) and master's (master challenges on another agent's behalf)
// are not checked; a failed read refuses.
// onBehalfChallenger is the agent whose challenge may name another author: the
// ledger holds 50+ verdicts on master's challenges for coder's, architect's or
// docs' work.
const onBehalfChallenger = "master"

func verdictAuthorCheck(ctx context.Context, b *bus.Bus, reviewer, author, ref string) error {
	if ref == "" {
		return nil
	}
	g, ok, err := b.ChallengeOf(ctx, reviewer, ref)
	if err != nil {
		return fmt.Errorf("verdict: the author of challenge %s cannot be checked (%v); nothing recorded", ref, err)
	}
	if !ok || g.Challenger == bus.ConductorAgent || g.Challenger == onBehalfChallenger || g.Challenger == author {
		return nil
	}
	return fmt.Errorf("verdict: challenge %s was opened by %s, not %s; nothing recorded: run the verdict again with %s as the author", ref, g.Challenger, author, g.Challenger)
}
