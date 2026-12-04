package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"

	"github.com/netbja/agent-bus-monitor/config"
	"github.com/netbja/agent-bus-monitor/holder"
	"github.com/netbja/agent-bus-monitor/internal/agentcaller"
	"github.com/netbja/agent-bus-monitor/setup"
)

// agentbus acl check [--json] [--repo <dir>] (acl-sync §4, §5; PR 1): the
// broker's ACL drift, read only, as admin, from the person's shell only
// (refused under an agent before any password file is read). busmon's and
// init's verb, documented, not advertised. The roles manifest is the
// owner checkout's: --repo, else the one whose compose runs the broker.

const aclUsage = "usage: agentbus acl check [--json] [--repo <dir>]"

// aclDeps are what acl check reads from the host (fakes in tests).
type aclDeps struct {
	Getenv func(string) string
	Runner setup.Runner
	Refuse func(ctx context.Context) string
	Users  setup.UsersDialer
	// Projects is the projects on the local broker (the guard's reading).
	Projects func(ctx context.Context, user, pw string) ([]string, error)
	Build    string
}

func liveACLDeps(getenv func(string) string) aclDeps {
	return aclDeps{Getenv: getenv, Runner: execRunner{}, Users: dialLocalUser, Projects: localBrokerProjects, Build: holder.BuildID(),
		Refuse: func(ctx context.Context) string {
			return agentcaller.Refuse(ctx, getenv, agentcaller.Ancestor, "reading the broker's ACL as admin", "agentbus acl check")
		}}
}

func runACLCmd(ctx context.Context, args []string, d aclDeps, out, errw io.Writer) int {
	if len(args) == 0 || args[0] != "check" {
		fmt.Fprintln(errw, aclUsage)
		return 2
	}
	rest, asJSON := extractBool(args[1:], "--json")
	repo := ""
	if len(rest) >= 2 && rest[0] == "--repo" {
		repo, rest = rest[1], rest[2:]
	}
	if len(rest) != 0 {
		fmt.Fprintln(errw, aclUsage)
		return 2
	}
	if why := d.Refuse(ctx); why != "" {
		fmt.Fprintln(errw, "acl check: "+why)
		return 1
	}
	o := setup.NewOutput(io.Discard, io.Discard, false)
	in := &setup.Installer{R: d.Runner, O: o, Repo: repo, Getenv: d.Getenv, BrokerProjects: d.Projects, BuildID: d.Build}
	if repo == "" && config.Machine(d.Getenv).String("broker.acl") == "on" {
		ow, err := in.BrokerOwner(ctx)
		if err != nil {
			fmt.Fprintf(errw, "acl check: who owns the broker cannot be read (%v)\n", err)
			return 1
		}
		in.Repo = ow.Dir // "" (no label) answers elsewhere
	}
	r, err := in.ACLCheck(ctx, d.Users)
	if err != nil {
		fmt.Fprintf(errw, "acl check: %v\n", err)
		return 1
	}
	if asJSON {
		if r.Lines == nil {
			r.Lines = []setup.DriftLine{}
		}
		b, err := json.MarshalIndent(r, "", "  ")
		if err != nil {
			fmt.Fprintf(errw, "acl check: %v\n", err)
			return 1
		}
		fmt.Fprintln(out, string(b))
		return 0
	}
	fmt.Fprintln(out, r.Summary)
	for _, l := range r.Text() {
		fmt.Fprintln(out, "  "+l)
	}
	if r.Digest != "" && r.State == setup.CheckDrift {
		fmt.Fprintln(out, "digest "+r.Digest)
	}
	return 0
}

// initACL is agentbus init's end (acl-sync §2): the reviewer users of a new
// project added, the drift said; under an agent, only that it was not
// checked (init's guard has already refused one; this is its own).
func initACL(ctx context.Context, d aclDeps) []string {
	if why := d.Refuse(ctx); why != "" {
		return []string{"broker ACL: not checked (" + why + ")"}
	}
	if config.Machine(d.Getenv).String("broker.acl") != "on" {
		return nil // nothing to sync
	}
	o := setup.NewOutput(io.Discard, io.Discard, false)
	in := &setup.Installer{R: d.Runner, O: o, Getenv: d.Getenv, BrokerProjects: d.Projects, BuildID: d.Build}
	ow, err := in.BrokerOwner(ctx)
	if err != nil {
		return []string{"broker ACL: who owns the broker cannot be read (" + err.Error() + ")"}
	}
	in.Repo = ow.Dir
	return in.SyncAddsLines(ctx, d.Users)
}
