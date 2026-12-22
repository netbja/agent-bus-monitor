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
// are not checked (bus.ChallengeAuthorOK, the relay's rule too); a failed
// read refuses.
func verdictAuthorCheck(ctx context.Context, b *bus.Bus, reviewer, author, ref string) error {
	if ref == "" {
		return nil
	}
	g, ok, err := b.ChallengeOf(ctx, reviewer, ref)
	if err != nil {
		return fmt.Errorf("verdict: the author of challenge %s cannot be checked (%v); nothing recorded", ref, err)
	}
	if !ok || bus.ChallengeAuthorOK(g.Challenger, author) {
		return nil
	}
	return fmt.Errorf("verdict: challenge %s was opened by %s, not %s; nothing recorded: run the verdict again with %s as the author", ref, g.Challenger, author, g.Challenger)
}

// verdictProviders reads the author's and the reviewer's providers from
// their snapshots; a failed read or an unknown agent gives "" (the ledger
// then records nothing: the fields are additive and never block a verdict).
func verdictProviders(ctx context.Context, b *bus.Bus, author, reviewer string) (string, string) {
	m, err := b.Agents(ctx)
	if err != nil {
		return "", ""
	}
	prov := func(name string) string {
		s := m[name]
		return bus.ProviderFor(s.Client, s.Provider)
	}
	return prov(author), prov(reviewer)
}
