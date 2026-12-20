package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strconv"
	"strings"

	"github.com/netbja/agent-bus-monitor/bus"
)

// promoter is the bus's side of the typed promotion (busmon-future §6.2).
type promoter interface {
	ProposePromotion(ctx context.Context, sha string, count int, check []string) (string, error)
	PromotionApproved(ctx context.Context, actor, sha, ref string) (bus.PromoteRecord, error)
}

// promoteCount is the commits origin/main..sha in the checkout here, refused
// unless origin/main is an ancestor of sha (a promotion is a fast-forward).
// sha is a full lowercase sha (bus.ValidHead), never an option.
func promoteCount(ctx context.Context, sha string) (int, error) {
	err := exec.CommandContext(ctx, "git", "merge-base", "--is-ancestor", "origin/main", sha).Run()
	var exit *exec.ExitError
	if errors.As(err, &exit) && exit.ExitCode() == 1 {
		return 0, fmt.Errorf("origin/main is not an ancestor of %s: not a fast-forward", sha[:8])
	}
	if err != nil {
		return 0, fmt.Errorf("git cannot tell whether origin/main is an ancestor of %s (fetch first, in the project's checkout): %w", sha[:8], err)
	}
	out, err := exec.CommandContext(ctx, "git", "rev-list", "--count", "origin/main.."+sha).Output()
	if err != nil {
		return 0, fmt.Errorf("git cannot count origin/main..%s: %w", sha[:8], err)
	}
	return strconv.Atoi(strings.TrimSpace(string(out)))
}

// promoteCheckLines are a check file's lines: CR and trailing spaces cut,
// blank lines dropped; the bus bounds what is left.
func promoteCheckLines(raw string) []string {
	var out []string
	for _, l := range strings.Split(raw, "\n") {
		if l = strings.TrimRight(l, "\r \t"); strings.TrimSpace(l) != "" {
			out = append(out, l)
		}
	}
	return out
}

// runPromote: agentbus promote propose <sha> --check <file>, and agentbus
// promote approved <sha> <ref> (busmon-future §6.2), master's: exit 0 done
// (approved: push sha to main now), 1 refused (nothing written, nothing to
// push), 2 a usage error. Any other agent's environment, and a shell with
// none, is refused.
func runPromote(ctx context.Context, b promoter, getenv func(string) string, count func(context.Context, string) (int, error), args []string, out, errw io.Writer) int {
	usage := func() int {
		fmt.Fprintln(errw, "usage: promote propose <sha> --check <file> | promote approved <sha> <ref>")
		return 2
	}
	switch {
	case len(args) == 4 && args[0] == "propose" && args[2] == "--check" && bus.ValidHead(args[1]) && args[3] != "":
	case len(args) == 3 && args[0] == "approved" && bus.ValidHead(args[1]) && args[2] != "":
	default:
		return usage()
	}
	verb, sha := args[0], args[1]
	if a := getenv("AGENT_BUS_AGENT"); a != "master" {
		who := "a shell with no agent (AGENT_BUS_AGENT unset)"
		if a != "" {
			who = a + "'s agent environment (AGENT_BUS_AGENT)"
		}
		fmt.Fprintf(errw, "promote %s: master's, refused to %s\n", verb, who)
		return 1
	}
	if verb == "approved" {
		rec, err := b.PromotionApproved(ctx, "master", sha, args[2])
		if err != nil {
			fmt.Fprintf(errw, "promote approved: refused, push nothing and tell the person: %v\n", err)
			return 1
		}
		fmt.Fprintf(out, "promote approved: the person's typed yes %s holds for %s (%d commits; used now): push %s to main and nothing newer, then report it\n", rec.Ask, sha, rec.Count, sha)
		return 0
	}
	raw, err := os.ReadFile(args[3])
	if err != nil {
		fmt.Fprintf(errw, "promote propose: the check file: %v\n", err)
		return 1
	}
	n, err := count(ctx, sha)
	if err != nil {
		fmt.Fprintf(errw, "promote propose: refused: %v\n", err)
		return 1
	}
	id, err := b.ProposePromotion(ctx, sha, n, promoteCheckLines(string(raw)))
	if err != nil {
		fmt.Fprintf(errw, "promote propose: refused: %v\n", err)
		return 1
	}
	fmt.Fprintf(out, "promote propose: asked the person (ask %s): Promote dev %s to main ? (%d commits); they type yes in busmon's dialog; on their reply run: agentbus promote approved %s %s\n", id, sha[:8], n, sha, id)
	return 0
}
