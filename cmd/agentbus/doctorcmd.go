package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"github.com/netbja/agent-bus-monitor/review"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"

	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/config"
	"github.com/netbja/agent-bus-monitor/forge"
	"github.com/netbja/agent-bus-monitor/guardrail"
	"github.com/netbja/agent-bus-monitor/onboard"
	"github.com/netbja/agent-bus-monitor/projlist"
	"github.com/netbja/agent-bus-monitor/rolecfg"
)

// agentbus doctor (claude-bp §1.4): are the guardrails of a project in
// place? hooks lists each piece, ok or missing; setup lists what is missing
// and, with --write, creates it in a worktree on setup/guardrails from
// origin/<base>, one commit, never overwriting a file that exists. It never
// pushes: delivery stays master's or docs'. roles doctor is a different
// verb and stays as it is.

const (
	doctorBranch   = "setup/guardrails"
	doctorWorktree = "setup-guardrails" // under <checkout>/.worktrees
	doctorProposal = "setup-proposals.md"
	doctorUsage    = "usage: agentbus doctor [--dir <checkout>] hooks | setup [--write] | permissions [--prune]"
)

// doctorDeps is what doctor reads: the checkout, the base it delivers to,
// its forge, roles.toml's check_gate per role, and the gate records.
type doctorDeps struct {
	Dir    string
	Base   string
	Forge  forge.Kind
	Gates  func() (map[string]bool, error)
	Checks func(context.Context) (map[string]bus.CheckRecord, error)
	// Board lists the accepted requests of gated roles that declare no
	// paths (claude-bp §5); nil is a board that cannot be read.
	Board func(context.Context) (map[string]bus.BoardEntry, error)
	// Project names REVIEW.md; Settings are deliver's settings, for the
	// note that review.depth = paths ignores single_approval's small rule
	// (claude-bp §3.2); nil reads none.
	Project  string
	Settings func() (smallPolicy, error)
}

// doctorFile is a file doctor setup proposes.
type doctorFile struct {
	path string
	body []byte
	mode os.FileMode
}

func runDoctorTop(ctx context.Context, d doctorDeps, args []string, stdout, stderr io.Writer) int {
	write := false
	switch {
	case len(args) == 1 && args[0] == "hooks":
	case len(args) == 1 && args[0] == "setup":
	case len(args) == 2 && args[0] == "setup" && args[1] == "--write":
		write = true
	default:
		fmt.Fprintln(stderr, doctorUsage)
		return 2
	}
	base := "origin/" + d.Base
	if _, err := gateGit(ctx, d.Dir, "rev-parse", "--verify", "--quiet", base+"^{commit}"); err != nil {
		fmt.Fprintf(stderr, "agentbus doctor: %s is not in %s: git fetch origin %s, or pass --dir\n", base, d.Dir, d.Base)
		return 1
	}
	doctorDepthNote(d, stdout)
	if args[0] == "hooks" {
		return doctorHooks(ctx, d, base, stdout, stderr)
	}
	return doctorSetup(ctx, d, base, write, stdout, stderr)
}

// readAt is path's content at rev; ok false when rev has no such file. An
// error is a read that failed: unknown, never "missing".
func readAt(ctx context.Context, dir, rev, path string) ([]byte, bool, error) {
	ls, err := gateGit(ctx, dir, "ls-tree", "--name-only", rev, "--", path)
	if err != nil {
		return nil, false, err
	}
	if strings.TrimSpace(string(ls)) == "" {
		return nil, false, nil
	}
	data, err := gateGit(ctx, dir, "cat-file", "blob", rev+":"+path)
	if err != nil {
		return nil, false, err
	}
	return data, true, nil
}

// doctorBuild is BUILD.md at rev parsed, and why there is no Verify block
// ("" there is one).
func doctorBuild(ctx context.Context, dir, rev string) (onboard.Build, string) {
	data, ok, err := readAt(ctx, dir, rev, "BUILD.md")
	switch {
	case err != nil:
		return onboard.Build{}, "BUILD.md unreadable: " + err.Error()
	case !ok:
		return onboard.Build{}, "no BUILD.md"
	}
	b, err := onboard.ParseBuild(data)
	if err != nil {
		return onboard.Build{}, err.Error()
	}
	if len(b.Verify) == 0 {
		return b, "BUILD.md has no How to verify block"
	}
	return b, ""
}

func doctorHooks(ctx context.Context, d doctorDeps, base string, stdout, stderr io.Writer) int {
	allOK := true
	line := func(ok bool, format string, a ...any) {
		label := "ok     "
		if !ok {
			label, allOK = "missing", false
		}
		fmt.Fprintf(stdout, "%s %s\n", label, fmt.Sprintf(format, a...))
	}
	check, hasCheck, err := readAt(ctx, d.Dir, base, "scripts/check.sh")
	switch {
	case err != nil:
		line(false, "scripts/check.sh on %s: unreadable: %v", base, err)
	case hasCheck:
		line(true, "scripts/check.sh on %s", base)
	default:
		line(false, "scripts/check.sh on %s: run agentbus doctor setup", base)
	}
	build, why := doctorBuild(ctx, d.Dir, base)
	if why == "" {
		line(true, "BUILD.md How to verify block: %d commands", len(build.Verify))
	} else {
		line(false, "%s", why)
	}
	switch {
	case why != "" || !hasCheck:
		line(false, "scripts/check.sh against BUILD.md: nothing to compare")
	case bytes.Equal(onboard.RenderCheck(build), check):
		line(true, "scripts/check.sh is what BUILD.md renders")
	default:
		line(false, "scripts/check.sh differs from what BUILD.md renders: run agentbus doctor setup")
	}
	gates, err := d.Gates()
	if err != nil {
		line(false, "check_gate: roles.toml unreadable: %v", err)
		line(false, "paths: roles.toml unreadable: %v", err)
	} else {
		doctorPaths(ctx, d, gates, line)
		var on []string
		for role, g := range gates {
			if g {
				on = append(on, role)
			}
		}
		sort.Strings(on)
		if len(on) == 0 {
			line(false, "check_gate: no role is gated")
		} else {
			line(true, "check_gate: %s", strings.Join(on, ", "))
		}
	}
	recs, err := d.Checks(ctx)
	if err != nil {
		line(false, "last checks: unreadable: %v", err)
	} else {
		agents := make([]string, 0, len(recs))
		for a := range recs {
			agents = append(agents, a)
		}
		sort.Strings(agents)
		if len(agents) == 0 {
			line(true, "last checks: none recorded yet")
		}
		for _, a := range agents {
			r := recs[a]
			text := fmt.Sprintf("last check of %s: %s at %s", a, r.Result, short(r.Head))
			if r.Step != "" {
				text += " (" + r.Step + ")"
			}
			line(r.Result == bus.CheckPass || r.Result == bus.CheckAbsent, "%s", text)
		}
	}
	if allOK {
		return 0
	}
	return 1
}

// doctorPaths is doctor hooks' line on declared paths (claude-bp §5): the
// accepted requests of gated roles that declare none, which request accept
// cannot keep apart; ok when there are none. A board that cannot be read is
// unknown, never ok.
func doctorPaths(ctx context.Context, d doctorDeps, gates map[string]bool, line func(bool, string, ...any)) {
	if d.Board == nil {
		line(false, "paths: the board unreadable: no reader")
		return
	}
	board, err := d.Board(ctx)
	if err != nil {
		line(false, "paths: the board unreadable: %v", err)
		return
	}
	var bare []string
	for task, e := range board {
		if r := e.Request; r != nil && e.State == "accepted" && gates[r.Target] && len(r.Paths) == 0 {
			bare = append(bare, task+" ("+r.Target+")")
		}
	}
	sort.Strings(bare)
	if len(bare) == 0 {
		line(true, "paths: every accepted request of a gated role declares them")
		return
	}
	line(false, "accepted without --paths: %s", strings.Join(bare, ", "))
}

// doctorProtection is the forge protection the person applies on base
// (claude-bp §2.5): a direct push or a merge by hand bypasses agentbus merge
// approved, so the forge is the real barrier on the guardrail paths. Printed,
// never applied: agentbus calls no forge API with write rights. "" for a
// project with no forge.
func doctorProtection(kind forge.Kind, base string) string {
	paths := strings.Join(guardrail.Default, " ")
	var steps []string
	switch kind {
	case forge.GitHub:
		steps = []string{
			"Settings > Branches > Add branch protection rule for " + base + ":",
			"  Require a pull request before merging; Require approvals (1); Require review from Code Owners",
			"  Do not allow bypassing the above settings; no force pushes, no deletions",
			"a .github/CODEOWNERS that names you on: " + paths,
		}
	case forge.GitLab:
		steps = []string{
			"Settings > Repository > Protected branches: " + base + ": Allowed to merge: Maintainers; Allowed to push and merge: No one",
			"Settings > Merge requests > Approvals: Code owner approval on " + base,
			"a CODEOWNERS file that names you on: " + paths,
		}
	case forge.Bitbucket:
		steps = []string{
			"Repository settings > Branch restrictions on " + base + ": Write access: nobody; Merge via pull request: everyone",
			"Merge checks on " + base + ": minimum 1 approval; minimum 1 approval from default reviewers (you)",
			"default reviewers: you, on: " + paths,
		}
	case forge.Local:
		steps = []string{
			"on the host that serves the repository, refuse a direct push to " + base + " (a pre-receive hook or the server's branch rules)",
			"and merge into " + base + " only through agentbus merge approved; guarded paths: " + paths,
		}
	default:
		return ""
	}
	return "forge protection for " + base + " (apply it yourself: agentbus never changes forge settings):\n  " + strings.Join(steps, "\n  ") + "\n"
}

// doctorWorkflowPath is the CI file of kind's forge, "" none.
func doctorWorkflowPath(kind forge.Kind) string {
	switch kind {
	case forge.GitHub:
		return ".github/workflows/check.yml"
	case forge.GitLab:
		return ".gitlab-ci.yml"
	case forge.Bitbucket:
		return "bitbucket-pipelines.yml"
	}
	return ""
}

// doctorWorkflow is the CI job that runs the base's scripts/check.sh on a
// request's head (§1.5): the copy at the base, never the head's own.
func doctorWorkflow(kind forge.Kind) string {
	const head = "# Written by agentbus doctor setup (claude-bp §1.5): runs the base's scripts/check.sh\n# on the request's head. Add the steps that install the project's toolchain.\n"
	switch kind {
	case forge.GitHub:
		return head + `name: check
on: pull_request
jobs:
  check:
    runs-on: ubuntu-latest
    steps:
      - uses: actions/checkout@v4
        with:
          fetch-depth: 0
      - name: the base's scripts/check.sh
        run: |
          git fetch origin "$GITHUB_BASE_REF"
          git show "origin/$GITHUB_BASE_REF:scripts/check.sh" > "$RUNNER_TEMP/check.sh"
          bash "$RUNNER_TEMP/check.sh"
`
	case forge.GitLab:
		return head + `check:
  rules:
    - if: $CI_PIPELINE_SOURCE == "merge_request_event"
  script:
    - git fetch origin "$CI_MERGE_REQUEST_TARGET_BRANCH_NAME"
    - git show "origin/$CI_MERGE_REQUEST_TARGET_BRANCH_NAME:scripts/check.sh" > /tmp/check.sh
    - bash /tmp/check.sh
`
	case forge.Bitbucket:
		return head + `pipelines:
  pull-requests:
    '**':
      - step:
          name: check
          script:
            - git fetch origin "$BITBUCKET_PR_DESTINATION_BRANCH"
            - git show "origin/$BITBUCKET_PR_DESTINATION_BRANCH:scripts/check.sh" > /tmp/check.sh
            - bash /tmp/check.sh
`
	}
	return ""
}

func doctorSetup(ctx context.Context, d doctorDeps, base string, write bool, stdout, stderr io.Writer) int {
	build, why := doctorBuild(ctx, d.Dir, base)
	var files []doctorFile
	if why == "" {
		files = append(files, doctorFile{"scripts/check.sh", onboard.RenderCheck(build), 0o755})
	} else {
		fmt.Fprintf(stdout, "%s: no scripts/check.sh to propose\n", why)
	}
	if p := doctorWorkflowPath(d.Forge); p != "" {
		files = append(files, doctorFile{p, []byte(doctorWorkflow(d.Forge)), 0o644})
	}
	// claude-bp §2.1: the guardrail list, the defaults and the manifests of
	// the Verify block's tools.
	files = append(files, doctorFile{guardrail.Path, guardrail.DefaultFile(onboard.Manifests(build.Verify)), 0o644})
	// claude-bp §3.1: REVIEW.md, from BUILD.md, the risky paths (the base's
	// list, else the one proposed above), and for an existing project the
	// drafts: the README's headings and the base's last merged changes.
	in, err := doctorReviewInput(ctx, d, base, build, files[len(files)-1].body)
	if err != nil {
		fmt.Fprintf(stderr, "agentbus doctor: REVIEW.md on %s: %v\n", base, err)
		return 1
	}
	files = append(files, doctorFile{"REVIEW.md", onboard.RenderReview(in), 0o644})
	if drafts := in.Drafts(); len(drafts) > 0 {
		fmt.Fprintf(stdout, "REVIEW.md drafts to read before it merges: %s\n", strings.Join(drafts, "; "))
	}
	if p := doctorProtection(d.Forge, base); p != "" {
		fmt.Fprint(stdout, p)
	}
	if !write {
		todo := false
		for _, f := range files {
			cur, ok, err := readAt(ctx, d.Dir, base, f.path)
			switch {
			case err != nil:
				fmt.Fprintf(stderr, "agentbus doctor: %s on %s: %v\n", f.path, base, err)
				return 1
			case !ok:
				fmt.Fprintf(stdout, "missing %s\n", f.path)
				todo = true
			case bytes.Equal(cur, f.body):
				fmt.Fprintf(stdout, "ok      %s\n", f.path)
			default:
				fmt.Fprintf(stdout, "differs %s (never overwritten: --write puts the diff in %s)\n", f.path, doctorProposal)
				todo = true
			}
		}
		if todo {
			fmt.Fprintf(stdout, "agentbus doctor setup --write creates the missing files on %s from %s\n", doctorBranch, base)
		}
		return 0
	}
	wt, err := doctorWorktreeAt(ctx, d.Dir, base)
	if err != nil {
		fmt.Fprintln(stderr, "agentbus doctor setup:", err)
		return 1
	}
	var added []string
	var proposals bytes.Buffer
	for _, f := range files {
		p := filepath.Join(wt, f.path)
		cur, err := os.ReadFile(p)
		switch {
		case errors.Is(err, os.ErrNotExist):
			if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
				fmt.Fprintln(stderr, "agentbus doctor setup:", err)
				return 1
			}
			if err := os.WriteFile(p, f.body, f.mode); err != nil {
				fmt.Fprintln(stderr, "agentbus doctor setup:", err)
				return 1
			}
			added = append(added, f.path)
			fmt.Fprintf(stdout, "created %s\n", f.path)
		case err != nil:
			fmt.Fprintln(stderr, "agentbus doctor setup:", err)
			return 1
		case bytes.Equal(cur, f.body):
			fmt.Fprintf(stdout, "ok      %s\n", f.path)
		default:
			diff, err := doctorDiff(ctx, wt, f)
			if err != nil {
				fmt.Fprintln(stderr, "agentbus doctor setup:", err)
				return 1
			}
			fmt.Fprintf(&proposals, "## %s\n\nThe file exists and differs; doctor never overwrites it. What it proposes:\n\n```diff\n%s```\n\n", f.path, diff)
			fmt.Fprintf(stdout, "differs %s: left as it is\n", f.path)
		}
	}
	propPath := filepath.Join(wt, doctorProposal)
	if proposals.Len() > 0 {
		if err := os.WriteFile(propPath, append([]byte("# agentbus doctor setup: proposals\n\n"), proposals.Bytes()...), 0o644); err != nil {
			fmt.Fprintln(stderr, "agentbus doctor setup:", err)
			return 1
		}
		fmt.Fprintf(stdout, "proposals: %s (untracked)\n", propPath)
	} else if err := os.Remove(propPath); err != nil && !errors.Is(err, os.ErrNotExist) {
		fmt.Fprintln(stderr, "agentbus doctor setup:", err)
		return 1
	}
	if len(added) == 0 {
		fmt.Fprintf(stdout, "nothing to write: %s in %s\n", doctorBranch, wt)
		return 0
	}
	if _, err := gateGit(ctx, wt, append([]string{"add", "--"}, added...)...); err != nil {
		fmt.Fprintln(stderr, "agentbus doctor setup:", err)
		return 1
	}
	if _, err := gateGit(ctx, wt, "commit", "-q", "-m", "agentbus doctor setup: guardrails ("+strings.Join(added, ", ")+")"); err != nil {
		fmt.Fprintln(stderr, "agentbus doctor setup:", err)
		return 1
	}
	head, err := gateGit(ctx, wt, "rev-parse", "HEAD")
	if err != nil {
		fmt.Fprintln(stderr, "agentbus doctor setup:", err)
		return 1
	}
	fmt.Fprintf(stdout, "%s at %s in %s: not pushed; delivery is agentbus deliver's (master or docs)\n", doctorBranch, short(strings.TrimSpace(string(head))), wt)
	return 0
}

// doctorWorktreeAt is the setup worktree: <dir>/.worktrees/setup-guardrails
// on setup/guardrails, created from base when the branch is new, reused as
// it is when it exists (a second run adds nothing it already holds).
func doctorWorktreeAt(ctx context.Context, dir, base string) (string, error) {
	top, err := gateGit(ctx, dir, "rev-parse", "--show-toplevel")
	if err != nil {
		return "", err
	}
	wt := filepath.Join(strings.TrimSpace(string(top)), ".worktrees", doctorWorktree)
	if _, err := os.Stat(filepath.Join(wt, ".git")); err == nil {
		b, err := gateGit(ctx, wt, "rev-parse", "--abbrev-ref", "HEAD")
		if err != nil {
			return "", err
		}
		if got := strings.TrimSpace(string(b)); got != doctorBranch {
			return "", fmt.Errorf("%s is on %s, not %s", wt, got, doctorBranch)
		}
		return wt, nil
	}
	if _, err := gateGit(ctx, dir, "rev-parse", "--verify", "--quiet", "refs/heads/"+doctorBranch); err == nil {
		_, err = gateGit(ctx, dir, "worktree", "add", "-q", wt, doctorBranch)
		return wt, err
	}
	_, err = gateGit(ctx, dir, "worktree", "add", "-q", "--no-track", "-b", doctorBranch, wt, base)
	return wt, err
}

// doctorDiff is git diff --no-index from the file in wt to the proposal.
func doctorDiff(ctx context.Context, wt string, f doctorFile) (string, error) {
	tmp, err := os.CreateTemp("", "doctor-proposal-*")
	if err != nil {
		return "", err
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.Write(f.body); err != nil {
		tmp.Close()
		return "", err
	}
	tmp.Close()
	cmd := exec.CommandContext(ctx, "git", "diff", "--no-index", "--", f.path, tmp.Name())
	cmd.Dir = wt
	out, err := cmd.Output()
	var ee *exec.ExitError
	if errors.As(err, &ee) && ee.ExitCode() == 1 { // 1: the files differ
		return string(out), nil
	}
	if err != nil {
		return "", fmt.Errorf("git diff --no-index %s: %w", f.path, err)
	}
	return string(out), nil
}

// cmdDoctor is agentbus doctor on the project's broker: --dir, else the
// template's working_dir, is the checkout.
func cmdDoctor(ctx context.Context, b *bus.Bus, project string, args []string, stdout, stderr io.Writer) int {
	args, dir := extractFlag(args, "--dir")
	if dir == "" {
		rows, err := projlist.Templates(rolecfg.ProjectsDir(os.Getenv))
		if err != nil {
			fmt.Fprintln(stderr, "agentbus doctor:", err)
			return 1
		}
		for _, r := range rows {
			if r.Name == project {
				dir = r.WorkingDir
			}
		}
		if dir == "" {
			fmt.Fprintf(stderr, "agentbus doctor: %s has no working_dir in its template: pass --dir <checkout>\n", project)
			return 1
		}
	}
	base, _, err := forge.ProjectDeliveryBase(os.Getenv, project)
	if err != nil {
		fmt.Fprintln(stderr, "agentbus doctor:", err)
		return 1
	}
	if len(args) > 0 && args[0] == "permissions" { // claude-bp §7: its own reads, no gate record needed
		return runDoctorPermissions(ctx, realPermDeps(dir, base), args[1:], stdout, stderr)
	}
	origin, err := gateGit(ctx, dir, "remote", "get-url", "origin")
	f := forge.Resolve(config.Machine(os.Getenv).String("delivery.forge"), strings.TrimSpace(string(origin)), err == nil)
	d := doctorDeps{Dir: dir, Base: base, Forge: f.Kind, Checks: b.Checks, Board: b.Board, Project: project,
		Settings: func() (smallPolicy, error) { return projectSmallPolicy(os.Getenv, project) },
		Gates: func() (map[string]bool, error) {
			path, err := manifestPath(os.Environ())
			if err != nil {
				return nil, err
			}
			m, err := rolecfg.Load(path)
			if err != nil {
				return nil, err
			}
			gates := map[string]bool{}
			for _, r := range m.RoleNames() {
				gates[r] = m.CheckGate(r)
			}
			return gates, nil
		}}
	return runDoctorTop(ctx, d, args, stdout, stderr)
}

// doctorReviewInput is REVIEW.md's input at base: the risky paths of the
// base's guardrail list (proposed, the list doctor proposes, when the base
// has none), the vendored paths BUILD.md names, the README's "## " headings
// and the base's last 20 first-parent subjects (squash merges carry the PR's
// title). A read that fails is an error, never an empty section.
func doctorReviewInput(ctx context.Context, d doctorDeps, base string, build onboard.Build, proposed []byte) (onboard.ReviewInput, error) {
	in := onboard.ReviewInput{Project: d.Project, Vendored: onboard.Vendored(build)}
	if in.Project == "" {
		in.Project = filepath.Base(d.Dir)
	}
	list, ok, err := readAt(ctx, d.Dir, base, guardrail.Path)
	if err != nil {
		return in, err
	}
	if !ok {
		list = proposed
	}
	in.Risky = guardrail.List(list)
	readme, ok, err := readAt(ctx, d.Dir, base, "README.md")
	if err != nil {
		return in, err
	}
	if ok {
		for _, l := range strings.Split(string(readme), "\n") {
			if h, found := strings.CutPrefix(l, "## "); found && strings.TrimSpace(h) != "" {
				in.Areas = append(in.Areas, strings.TrimSpace(h))
			}
		}
	}
	log, err := gateGit(ctx, d.Dir, "log", "--first-parent", "-20", "--format=%s", base)
	if err != nil {
		return in, err
	}
	for _, l := range strings.Split(strings.TrimSpace(string(log)), "\n") {
		if l = strings.TrimSpace(l); l != "" {
			in.Recent = append(in.Recent, l)
		}
	}
	return in, nil
}

// doctorDepthNote says that delivery.single_approval's small rule is
// ignored while review.depth = paths (claude-bp §3.2): the class decides.
func doctorDepthNote(d doctorDeps, stdout io.Writer) {
	if d.Settings == nil {
		return
	}
	if p, err := d.Settings(); err == nil && p.Depth == review.DepthPaths && p.Mode == "small" {
		fmt.Fprintln(stdout, "note: delivery.single_approval = small is ignored while review.depth = paths: the change's class decides how many approve (agentbus review class)")
	}
}
