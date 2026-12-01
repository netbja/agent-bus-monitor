package main

import (
	"context"
	"fmt"
	"io"
	"strconv"
	"time"

	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/config"
)

// mergeApprover is the bus's check of the person's merge yes.
type mergeApprover interface {
	MergeApproved(ctx context.Context, actor string, n int, head, ref string, max time.Duration) (string, error)
}

// runMerge: agentbus merge approved <n> <head> <ref> (merge-ready §6), master's
// check before merging PR n at head on the person's typed yes ref, which it
// consumes: exit 0 merge now, 1 refused (nothing merged: tell the person
// why), 2 a usage error. Master's only: any other agent's environment, and a
// shell with none, is refused (the person has no use for it).
func runMerge(ctx context.Context, b mergeApprover, getenv func(string) string, args []string, out, errw io.Writer) int {
	usage := func() int {
		fmt.Fprintln(errw, "usage: merge approved <pr> <head> <ref>")
		return 2
	}
	if len(args) != 4 || args[0] != "approved" {
		return usage()
	}
	n, err := strconv.Atoi(args[1])
	if err != nil || n < 1 || !bus.ValidHead(args[2]) {
		return usage()
	}
	if a := getenv("AGENT_BUS_AGENT"); a != "master" {
		who := "a shell with no agent (AGENT_BUS_AGENT unset)"
		if a != "" {
			who = a + "'s agent environment (AGENT_BUS_AGENT)"
		}
		fmt.Fprintf(errw, "merge approved: master's check, refused to %s\n", who)
		return 1
	}
	max := config.Machine(getenv).Duration("merge.approval_max")
	id, err := b.MergeApproved(ctx, "master", n, args[2], args[3], max)
	if err != nil {
		fmt.Fprintf(errw, "merge approved: refused, push nothing and tell the person: %v\n", err)
		return 1
	}
	fmt.Fprintf(out, "merge approved: PR %d at %s on the person's yes %s (used now): merge it, then report the merge\n", n, args[2], id)
	return 0
}
