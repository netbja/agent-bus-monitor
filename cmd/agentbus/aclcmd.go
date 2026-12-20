package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"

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

const aclUsage = "usage: agentbus acl check [--json] [--repo <dir>] | acl want [--json] [--repo <dir>] | acl sync (--adds | --all --expect <digest> [--by <person>]) [--json] [--repo <dir>]"

// exitDriftChanged is acl sync --all's exit when the fresh drift's digest is
// not the confirmed one: nothing applied, the fresh drift printed to be
// confirmed again (busmon shows it anew).
const exitDriftChanged = 3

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
			return agentcaller.Refuse(ctx, getenv, agentcaller.Ancestor, "reading or changing the broker's ACL as admin", "agentbus acl check or acl sync")
		}}
}

// aclCall is acl's parsed arguments.
type aclCall struct {
	verb       string // check or sync
	asJSON     bool
	repo       string
	adds, all  bool
	expect, by string
	haveExpect bool
}

// parseACL is acl's arguments, ok false on any other call.
func parseACL(args []string) (aclCall, bool) {
	if len(args) == 0 || args[0] != "check" && args[0] != "sync" && args[0] != "want" {
		return aclCall{}, false
	}
	c := aclCall{verb: args[0]}
	rest := args[1:]
	for len(rest) > 0 {
		switch {
		case rest[0] == "--json":
			c.asJSON, rest = true, rest[1:]
		case rest[0] == "--repo" && len(rest) >= 2:
			c.repo, rest = rest[1], rest[2:]
		case c.verb == "sync" && rest[0] == "--adds":
			c.adds, rest = true, rest[1:]
		case c.verb == "sync" && rest[0] == "--all":
			c.all, rest = true, rest[1:]
		case c.verb == "sync" && rest[0] == "--expect" && len(rest) >= 2:
			c.expect, c.haveExpect, rest = rest[1], true, rest[2:]
		case c.verb == "sync" && rest[0] == "--by" && len(rest) >= 2:
			c.by, rest = rest[1], rest[2:]
		default:
			return aclCall{}, false
		}
	}
	if c.verb == "sync" && (c.adds == c.all || c.adds && (c.haveExpect || c.by != "") || c.all && !c.haveExpect) {
		return aclCall{}, false
	}
	return c, true
}

func runACLCmd(ctx context.Context, args []string, d aclDeps, out, errw io.Writer) int {
	c, ok := parseACL(args)
	if !ok {
		fmt.Fprintln(errw, aclUsage)
		return 2
	}
	pre := "acl " + c.verb + ": "
	if c.verb == "want" { // no broker, no password: not refused (acl-sync §7)
		return runACLWant(ctx, c, d, out, errw)
	}
	if why := d.Refuse(ctx); why != "" {
		fmt.Fprintln(errw, pre+why)
		return 1
	}
	o := setup.NewOutput(io.Discard, io.Discard, false)
	in := &setup.Installer{R: d.Runner, O: o, Repo: c.repo, Getenv: d.Getenv, BrokerProjects: d.Projects, BuildID: d.Build}
	if c.repo == "" && config.Machine(d.Getenv).String("broker.acl") == "on" {
		ow, err := in.BrokerOwner(ctx)
		if err != nil {
			fmt.Fprintf(errw, "%swho owns the broker cannot be read (%v)\n", pre, err)
			return 1
		}
		in.Repo = ow.Dir // "" (no label) answers elsewhere
	}
	if c.verb == "sync" {
		return runACLSync(ctx, in, c, d, out, errw)
	}
	asJSON := c.asJSON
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

// aclWantOut is acl want --json's answer: the users the broker should
// hold, sorted by name, each with its rules as ACL SETUSER takes them.
type aclWantOut struct {
	Users []aclWantUser `json:"users"`
}

type aclWantUser struct {
	Name  string   `json:"name"`
	Rules []string `json:"rules"`
	Fixed bool     `json:"fixed,omitempty"` // one of bus.ACLRoles
}

// runACLWant is acl want (acl-sync §7): what this build wants the broker to
// hold, raw, from its own rules and the person's config, templates and the
// owner checkout's roles manifest. No broker is dialled and no password file
// read, so it is not refused under an agent: the unattended updater, which
// never holds admin, compares two builds' answers. Exit 0, or 1 when the
// want cannot be told (nothing printed).
func runACLWant(ctx context.Context, c aclCall, d aclDeps, out, errw io.Writer) int {
	w, err := aclWant(ctx, d, c.repo)
	if err != nil {
		fmt.Fprintf(errw, "acl want: %v\n", err)
		return 1
	}
	if c.asJSON {
		b, err := json.MarshalIndent(w, "", "  ")
		if err != nil {
			fmt.Fprintf(errw, "acl want: %v\n", err)
			return 1
		}
		fmt.Fprintln(out, string(b))
		return 0
	}
	for _, u := range w.Users {
		fmt.Fprintln(out, setup.ShownUser(u.Name)+" "+strings.Join(u.Rules, " "))
	}
	return 0
}

// aclWant is acl want's answer; repo "" is the broker owner's checkout.
func aclWant(ctx context.Context, d aclDeps, repo string) (aclWantOut, error) {
	in := &setup.Installer{R: d.Runner, O: setup.NewOutput(io.Discard, io.Discard, false), Repo: repo, Getenv: d.Getenv}
	if repo == "" {
		ow, err := in.BrokerOwner(ctx)
		if err != nil {
			return aclWantOut{}, fmt.Errorf("who owns the broker cannot be read (%v)", err)
		}
		in.Repo = ow.Dir // "" (no broker, no label): an error below when reviewers are named
	}
	w, err := in.ACLWant()
	if err != nil {
		return aclWantOut{}, err
	}
	o := aclWantOut{Users: []aclWantUser{}}
	for _, u := range w.Users {
		o.Users = append(o.Users, aclWantUser{Name: u.Name, Rules: u.Rules, Fixed: u.Fixed})
	}
	return o, nil
}

// aclWantJSON is acl want --json's bytes, for agentbus update's own build.
func aclWantJSON(ctx context.Context, d aclDeps, repo string) ([]byte, error) {
	w, err := aclWant(ctx, d, repo)
	if err != nil {
		return nil, err
	}
	return json.MarshalIndent(w, "", "  ")
}

// syncOut is acl sync --json's answer: the result, and the error when it
// failed or refused (busmon reads both).
type syncOut struct {
	setup.SyncResult
	Error string `json:"error,omitempty"`
}

// runACLSync is acl sync (acl-sync §6): --adds the automatic reviewer
// additions, --all the confirmed drift. Exit 0 applied (or nothing to
// apply), 1 failed or refused, exitDriftChanged when the confirmed digest is
// no longer the fresh one.
func runACLSync(ctx context.Context, in *setup.Installer, c aclCall, d aclDeps, out, errw io.Writer) int {
	var res setup.SyncResult
	var err error
	if c.adds {
		var applied []string
		res.CheckResult, applied, err = in.SyncAdds(ctx, d.Users)
		for _, u := range applied {
			res.Applied = append(res.Applied, setup.DriftLine{Kind: setup.DriftAdd, User: u, Auto: true})
		}
	} else {
		res, err = in.SyncAll(ctx, d.Users, c.expect, c.by)
	}
	code := 0
	switch {
	case errors.Is(err, setup.ErrDriftChanged):
		code = exitDriftChanged
	case err != nil:
		code = 1
	}
	if c.asJSON {
		if res.Lines == nil {
			res.Lines = []setup.DriftLine{}
		}
		if res.Applied == nil {
			res.Applied = []setup.DriftLine{}
		}
		o := syncOut{SyncResult: res}
		if err != nil {
			o.Error = err.Error()
		}
		b, jerr := json.MarshalIndent(o, "", "  ")
		if jerr != nil {
			fmt.Fprintf(errw, "acl sync: %v\n", jerr)
			return 1
		}
		fmt.Fprintln(out, string(b))
		return code
	}
	for _, l := range (setup.Drift{Lines: res.Applied}).Text() {
		fmt.Fprintln(out, "applied: "+l)
	}
	for _, w := range res.Warnings {
		fmt.Fprintln(out, "warning: "+w)
	}
	switch {
	case code == exitDriftChanged:
		fmt.Fprintf(errw, "acl sync: %v\n", err)
		fmt.Fprintln(out, res.Summary)
		for _, l := range res.Text() {
			fmt.Fprintln(out, "  "+l)
		}
		fmt.Fprintln(out, "digest "+res.Digest)
	case err != nil:
		fmt.Fprintf(errw, "acl sync: %v\n", err)
	case res.State == setup.CheckOff || res.State == setup.CheckElsewhere || res.State == setup.CheckRemote:
		fmt.Fprintln(out, res.Summary)
	case len(res.Applied) == 0 && c.adds:
		fmt.Fprintln(out, "nothing to add: "+res.Summary)
	case len(res.Applied) == 0:
		fmt.Fprintln(out, "nothing to apply: "+res.Summary)
	default:
		fmt.Fprintln(out, "users.acl saved")
	}
	return code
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
