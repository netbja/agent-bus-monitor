package main

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"slices"
	"strings"

	"github.com/netbja/agent-bus-monitor/baseoffer"
	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/forge"
	"github.com/netbja/agent-bus-monitor/rolecfg"
)

// askDeliveryBase is init's question (delivery-base-ui §5): the template
// names no base and development branches are ahead of the one that applies
// in the repository top. On a terminal it asks, and a typed yes, or a typed
// candidate's name, writes the base (SetDeliveryBase, then the audit line);
// without one it prints the way to set it later. in is the run's one reader
// of stdin. Nothing is written otherwise, and a failure never stops init.
func askDeliveryBase(ctx context.Context, b *bus.Bus, d initDeps, top string, in *bufio.Reader, out io.Writer) {
	p := b.Project()
	if _, has, err := rolecfg.DeliveryBase(d.Getenv, p); err != nil || has {
		return
	}
	base, err := d.Base()
	if err != nil {
		return
	}
	ahead, err := baseoffer.AheadIn(ctx, top, base)
	if err != nil || len(ahead) == 0 {
		return
	}
	o := baseoffer.Offer{Project: p, Base: base, Ahead: ahead}
	names := o.Branches()
	later := fmt.Sprintf("agentbus delivery-base %s, or busmon's For you", strings.Join(names, "|"))
	if len(names) > 1 {
		later = "agentbus delivery-base <branch>, or busmon's For you"
	}
	if d.Terminal == nil || !d.Terminal() {
		fmt.Fprintf(out, "%s: %s\n", o.AheadText(), later)
		return
	}
	choice := ""
	if len(names) == 1 {
		fmt.Fprintf(out, "%s: deliver to %s? [yes/no] ", o.AheadText(), names[0])
		if line, _ := in.ReadString('\n'); strings.TrimSpace(line) == "yes" {
			choice = names[0]
		}
	} else {
		fmt.Fprintln(out, o.AheadText())
		for {
			fmt.Fprintf(out, "deliver to which? [%s/no] ", strings.Join(names, "/"))
			line, err := in.ReadString('\n')
			a := strings.TrimSpace(line)
			if slices.Contains(names, a) {
				choice = a
				break
			}
			if a == "no" || a == "" || err != nil {
				break
			}
			fmt.Fprintf(out, "%s is not one of %s\n", a, strings.Join(names, ", "))
		}
	}
	if choice == "" {
		fmt.Fprintf(out, "%s keeps delivering to %s: %s changes it later\n", p, base, later)
		return
	}
	old, err := rolecfg.SetDeliveryBase(d.Getenv, p, choice)
	if err != nil {
		fmt.Fprintf(out, "the delivery base is unchanged: %v\n", err)
		return
	}
	actor, _ := personName(d.Getenv)
	b.AuditAfter(ctx, bus.DeliveryBaseAudit(actor, p, old, choice))
	fmt.Fprintf(out, "%s delivers to %s\n", p, choice)
}

// startBaseLine is agentbus start's one line when it wrote a new template
// and development branches are ahead of the base in folder (§5): it asks
// nothing, it often runs without a person; "" when none is ahead or the
// template names a base.
func startBaseLine(ctx context.Context, getenv func(string) string, project, folder string) string {
	if _, has, err := rolecfg.DeliveryBase(getenv, project); err != nil || has {
		return ""
	}
	base, _, err := forge.ProjectDeliveryBase(getenv, project)
	if err != nil {
		return ""
	}
	ahead, err := baseoffer.AheadIn(ctx, folder, base)
	if err != nil || len(ahead) == 0 {
		return ""
	}
	var refs []string
	for _, a := range ahead {
		refs = append(refs, "origin/"+a.Branch)
	}
	if len(refs) == 1 {
		return fmt.Sprintf("%s is ahead of %s: agentbus delivery-base %s, or busmon's For you", refs[0], base, ahead[0].Branch)
	}
	return fmt.Sprintf("%s are ahead of %s: agentbus delivery-base <branch>, or busmon's For you", strings.Join(refs, ", "), base)
}
