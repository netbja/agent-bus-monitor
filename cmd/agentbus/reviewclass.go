package main

import (
	"context"
	"fmt"
	"io"
	"os/exec"
	"strings"

	"github.com/netbja/agent-bus-monitor/config"
	"github.com/netbja/agent-bus-monitor/forge"
	"github.com/netbja/agent-bus-monitor/review"
)

// agentbus review class (claude-bp-guardrails-plan §3.6): the current
// branch's review class against its base and the approvals it needs, the
// answer the rule files give to "whom do I challenge?". It reads what deliver
// reads (reviewClass: the merge-base diff, the base's guardrail list) under
// the project's review.depth, and writes nothing. The base is origin/<base>
// as last fetched, else the local branch.

const reviewClassUsage = "usage: agentbus --project <p> review class"

// reviewClassDeps are class's reads: git in the current checkout, the
// project's delivery base and its review.depth.
type reviewClassDeps struct {
	Git   func(args ...string) (string, error)
	Base  func() (string, error)
	Depth func() (string, error)
}

func realReviewClassDeps(project string, getenv func(string) string) reviewClassDeps {
	return reviewClassDeps{
		Git: func(args ...string) (string, error) {
			out, err := exec.Command("git", args...).Output()
			return string(out), err
		},
		Base: func() (string, error) {
			b, _, err := forge.ProjectDeliveryBase(getenv, project)
			return b, err
		},
		Depth: func() (string, error) { return review.ProjectDepth(getenv, project) },
	}
}

func runReviewClass(_ context.Context, d reviewClassDeps, args []string, out, errw io.Writer) int {
	if len(args) != 1 || args[0] != "class" {
		fmt.Fprintln(errw, reviewClassUsage)
		return 2
	}
	fail := func(format string, a ...any) int {
		fmt.Fprintf(errw, "review class: "+format+"\n", a...)
		return 1
	}
	base, err := d.Base()
	if err != nil {
		return fail("the project's base: %v", err)
	}
	if !config.ValidBranchName(base) {
		return fail("base %q is not a valid branch name", base)
	}
	h, err := d.Git("rev-parse", "--verify", "--quiet", "HEAD^{commit}")
	if h = strings.TrimSpace(h); err != nil || h == "" {
		return fail("no current commit here")
	}
	baseRef := ""
	for _, ref := range []string{"refs/remotes/origin/" + base, "refs/heads/" + base} {
		if s, err := d.Git("rev-parse", "--verify", "--quiet", ref+"^{commit}"); err == nil && strings.TrimSpace(s) != "" {
			baseRef = ref
			break
		}
	}
	if baseRef == "" {
		return fail("no branch %s here, neither origin's nor a local one", base)
	}
	depth, derr := d.Depth()
	if derr == nil && depth == review.DepthOff {
		fmt.Fprintf(out, "review.depth = off: %s: challenge two code reviewers\n", review.Need(review.None))
		return 0
	}
	c, why := reviewClass(d.Git, baseRef, h)
	class := review.ClassAt(c, depth, derr)
	if derr != nil {
		why = "the settings could not be read: " + derr.Error()
	}
	whom := "challenge one code reviewer"
	if class == review.Risky {
		whom = "challenge " + review.Foureyes + " and one other code reviewer"
	}
	line := fmt.Sprintf("%s: %s: %s", class, review.Need(class), whom)
	if why != "" {
		line += " (" + why + ")"
	}
	fmt.Fprintln(out, line)
	return 0
}
