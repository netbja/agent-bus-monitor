package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"slices"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/netbja/agent-bus-monitor/broker"
	"github.com/netbja/agent-bus-monitor/broker/client"
	"github.com/netbja/agent-bus-monitor/broker/external"
	"github.com/netbja/agent-bus-monitor/broker/wire"
	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/holder"
	"github.com/netbja/agent-bus-monitor/internal/agentcaller"
	"github.com/netbja/agent-bus-monitor/internal/livebroker"
	"github.com/netbja/agent-bus-monitor/rolecfg"
	"github.com/netbja/agent-bus-monitor/service"
)

const externalUsage = "usage: agentbus external add <agent> [--read] [--replace] [--project <p>]... | list [--json] | remove <agent>"

// externalDeps is what agentbus external asks of this machine.
type externalDeps struct {
	Getenv func(string) string
	Roles  func() ([]string, error) // the launcher's roles, whose names are taken
}

func realExternalDeps() externalDeps {
	return externalDeps{Getenv: os.Getenv, Roles: func() ([]string, error) {
		path, err := manifestPath(os.Environ())
		if err != nil {
			return nil, err
		}
		m, err := rolecfg.Load(path)
		if err != nil {
			return nil, err
		}
		return append(m.RoleNames(), m.Observers()...), nil
	}}
}

// runExternal is `agentbus external …` (external-agents §7): the agents that agentbus
// did not start and that the person lets into projects of this machine's broker.
func runExternal(ctx context.Context, project string, args []string, d externalDeps, stdout, stderr io.Writer) int {
	fail := func(err error) int {
		fmt.Fprintf(stderr, "external: %v\n", err)
		return 1
	}
	in := []string{project}
	for more := ""; ; in = append(in, more) {
		if args, more = extractFlag(args, "--project"); more == "" {
			break
		}
	}
	args, read := extractBool(args, "--read")
	args, replace := extractBool(args, "--replace")
	args, asJSON := extractBool(args, "--json")
	verb := ""
	if len(args) > 0 {
		verb = args[0]
	}
	if want := map[string]int{"list": 1, "add": 2, "remove": 2}[verb]; want == 0 || len(args) != want || (read || replace) && verb != "add" || asJSON && verb != "list" {
		fmt.Fprintln(stderr, externalUsage)
		return 2
	}
	if self, err := bus.External(d.Getenv); verb == "list" && err == nil && self != "" {
		return fail(fmt.Errorf("%s is an external agent: the person lists them", self))
	}
	paths, err := service.PathsFrom(d.Getenv)
	if err == nil {
		err = livebroker.Refuse(paths.BrokerDir())
	}
	if err != nil {
		return fail(err)
	}
	a := client.OpenAdmin(wire.Socket(paths.BrokerDir()), holder.BuildID())
	defer a.Close()
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	if verb == "list" {
		x, err := a.Externals(ctx, wire.ExternalsChange{})
		if err != nil {
			return fail(err)
		}
		if asJSON {
			out, _ := json.MarshalIndent(x, "", "  ")
			fmt.Fprintln(stdout, string(out))
			return 0
		}
		printExternals(stdout, x, time.Now())
		return 0
	}
	name := args[1]
	if !bus.ValidName(name) {
		return fail(fmt.Errorf("invalid agent name %q", name))
	}
	// The broker looks at the process that asks; this only says it better.
	if why := agentcaller.Refuse(ctx, d.Getenv, nil, "the list of external agents", "agentbus external "+verb+" "+name); why != "" {
		return fail(errors.New(why))
	}
	pass := external.PassPath(paths.ConfigHome, name)
	if verb == "remove" {
		before, err := a.Externals(ctx, wire.ExternalsChange{})
		if err != nil {
			return fail(err)
		}
		i := slices.IndexFunc(before.Agents, func(x wire.ExternalAgent) bool { return x.Name == name })
		if i >= 0 {
			if _, err := a.Externals(ctx, wire.ExternalsChange{Remove: name}); err != nil {
				return fail(err)
			}
			auditExternal(ctx, d.Getenv, before.Agents[i].Projects, name, "removed", stderr)
		}
		switch err := os.Remove(pass); {
		case err != nil && !errors.Is(err, fs.ErrNotExist):
			return fail(fmt.Errorf("%s is no longer let in, but its pass is still there: %w", name, err))
		case err != nil && i < 0:
			return fail(fmt.Errorf("no external agent %q is let in", name))
		}
		fmt.Fprintf(stdout, "%s is no longer let in.\n", name)
		return 0
	}
	slices.Sort(in)
	in = slices.Compact(in)
	for _, p := range in {
		if !bus.ValidName(p) {
			return fail(fmt.Errorf("which project? --project <p>, repeated for several, or AGENT_BUS_PROJECT; %q is none", p))
		}
	}
	if err := d.taken(name); err != nil {
		return fail(err)
	}
	right := external.TakePart
	if read {
		right = external.Read
	}
	x, err := a.Externals(ctx, wire.ExternalsChange{Allow: &wire.ExternalAgent{Name: name, Projects: in, Right: string(right)}, Replace: replace})
	if errors.Is(err, broker.ErrNoProject) {
		err = fmt.Errorf("an external agent needs the native broker, and it has no such project: %w", err)
	}
	if err != nil {
		return fail(err)
	}
	var p external.Pass
	if err = json.Unmarshal(x.Pass, &p); err == nil {
		err = p.Write(pass)
	}
	if err != nil {
		return fail(fmt.Errorf("%s is let in, but its pass was not written; run this again with --replace: %w", name, err))
	}
	auditExternal(ctx, d.Getenv, in, name, "let in: "+string(right), stderr)
	may := "may take part in"
	if read {
		may = "may read"
	}
	fmt.Fprintf(stdout, "%s %s %s, from this machine.\nPass: %s. Start it with AGENT_BUS_AGENT=%s.\n", name, may, strings.Join(in, ", "), pass, name)
	if x.Trouble != "" {
		fmt.Fprintf(stderr, "external: it cannot connect yet: %s\n", x.Trouble)
	}
	return 0
}

// taken refuses a name that means somebody else: what it writes would be read as theirs.
func (d externalDeps) taken(name string) error {
	if who, _ := personName(d.Getenv); name == who || name == "person" || name == "human" {
		return fmt.Errorf("%s is the person's name", name)
	}
	if bus.ReservedSender(name) || slices.Contains([]string{"dispatcher", "conductor", "relay", "system", "busmon"}, name) {
		return fmt.Errorf("%s is a name of agentbus's own", name)
	}
	roles, err := d.Roles()
	if err != nil {
		return fmt.Errorf("cannot check that %s is not a role's name: %w", name, err)
	}
	if slices.Contains(roles, name) {
		return fmt.Errorf("%s is a role that agentbus starts: give the external agent another name", name)
	}
	return nil
}

// auditExternal leaves a line in each project; the change is made, so a failure is said
// and no more.
func auditExternal(ctx context.Context, getenv func(string) string, projects []string, name, what string, stderr io.Writer) {
	actor, _ := personName(getenv)
	if !bus.ValidName(actor) {
		actor = "person"
	}
	c, err := bus.ConnectContext(ctx, "")
	if err != nil {
		fmt.Fprintf(stderr, "external: no line in the audit: %v\n", err)
		return
	}
	defer c.Close()
	for _, p := range projects {
		b, err := bus.Open(c, p)
		if err == nil {
			_, err = b.Audit(ctx, bus.AuditEntry{Action: "external", Outcome: bus.AuditOK, Actor: actor, Target: name, Detail: what})
		}
		if err != nil {
			fmt.Fprintf(stderr, "external: no line in the audit of %s: %v\n", p, err)
		}
	}
}

func printExternals(w io.Writer, x wire.Externals, now time.Time) {
	if x.Trouble != "" {
		fmt.Fprintf(w, "They cannot connect: %s\n", x.Trouble)
	}
	if len(x.Agents) == 0 {
		if x.Trouble == "" {
			fmt.Fprintln(w, "No external agent is let in. agentbus external add <agent>")
		}
		return
	}
	t := tabwriter.NewWriter(w, 0, 0, 3, ' ', 0)
	fmt.Fprintln(t, "NAME\tPROJECTS\tRIGHT\tFROM\tLAST SEEN")
	for _, a := range x.Agents {
		seen := "not since the broker started"
		if a.Open > 0 {
			seen = "connected"
		} else if !a.Seen.IsZero() {
			seen = humanAge(now.Sub(a.Seen))
		}
		fmt.Fprintf(t, "%s\t%s\t%s\tthis machine\t%s\n", a.Name, strings.Join(a.Projects, ","), a.Right, seen)
	}
	t.Flush()
}
