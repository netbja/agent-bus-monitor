package main

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"os"

	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/config"
	"github.com/netbja/agent-bus-monitor/forge"
	"github.com/netbja/agent-bus-monitor/internal/agentcaller"
	"github.com/netbja/agent-bus-monitor/rolecfg"
)

// agentbus delivery-base [<branch> | --unset] (delivery-base-ui §3, the
// person's Q2 = A): the project's base and its source, anyone's; a change is
// the person's alone, at a terminal, on a typed yes to the template's diff.

type deliveryBaseDeps struct {
	Getenv   func(string) string
	Ancestor func(context.Context) (string, error)
	IsTTY    func() bool
	In       io.Reader
	Audit    func(bus.AuditEntry) // best effort: a broker down never undoes the write
}

func realDeliveryBaseDeps(b *bus.Bus) deliveryBaseDeps {
	return deliveryBaseDeps{Getenv: os.Getenv, Ancestor: agentcaller.Ancestor, IsTTY: stdinIsTerminal, In: os.Stdin,
		Audit: func(e bus.AuditEntry) { b.AuditAfter(context.Background(), e) }}
}

const deliveryBaseUsage = "usage: agentbus delivery-base [<branch> | --unset]"

func runDeliveryBase(ctx context.Context, d deliveryBaseDeps, project string, args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		base, source, err := forge.ProjectDeliveryBase(d.Getenv, project)
		if err != nil {
			fmt.Fprintln(stderr, "delivery-base: "+err.Error())
			return 1
		}
		fmt.Fprintf(stdout, "%s delivers to %s (%s)\n", project, base, source)
		return 0
	}
	if len(args) != 1 || args[0] != "--unset" && (len(args[0]) > 0 && args[0][0] == '-' || !config.ValidBranchName(args[0])) {
		fmt.Fprintln(stderr, deliveryBaseUsage)
		return 2
	}
	base := args[0]
	if base == "--unset" {
		base = ""
	}
	if why := agentcaller.Refuse(ctx, d.Getenv, d.Ancestor, "changing a project's delivery base", "agentbus delivery-base"); why != "" {
		fmt.Fprintln(stderr, "delivery-base: "+why)
		return 1
	}
	if d.IsTTY == nil || !d.IsTTY() {
		fmt.Fprintln(stderr, "delivery-base: a change asks for a typed yes: run it in your terminal")
		return 1
	}
	plan, err := rolecfg.PlanDeliveryBase(d.Getenv, project, base)
	if err != nil {
		fmt.Fprintln(stderr, "delivery-base: "+err.Error())
		return 1
	}
	if !plan.Changes() {
		fmt.Fprintf(stdout, "%s already delivers to %s: nothing to write\n", project, baseOrNone(plan.Old))
		return 0
	}
	fmt.Fprint(stdout, plan.Diff())
	fmt.Fprintf(stdout, "Type yes to set %s's delivery base %s → %s: ", project, baseOrNone(plan.Old), baseOrNone(base))
	answer, _ := bufio.NewReader(d.In).ReadString('\n')
	if answer != "yes\n" && answer != "yes" {
		fmt.Fprintln(stdout, "\nnothing changed")
		return 1
	}
	if err := rolecfg.ApplyDeliveryBase(plan); err != nil {
		fmt.Fprintln(stderr, "delivery-base: "+err.Error())
		return 1
	}
	if d.Audit != nil {
		actor, _ := personName(d.Getenv)
		d.Audit(bus.DeliveryBaseAudit(actor, project, plan.Old, base))
	}
	fmt.Fprintf(stdout, "%s delivers to %s from the next run of each reader; the old template is in %s.prev\n", project, baseOrNone(base), plan.Path)
	return 0
}

func baseOrNone(s string) string {
	if s == "" {
		return "none"
	}
	return s
}
