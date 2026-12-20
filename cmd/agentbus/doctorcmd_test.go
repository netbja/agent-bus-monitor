package main

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/forge"
	"github.com/netbja/agent-bus-monitor/guardrail"
	"github.com/netbja/agent-bus-monitor/onboard"
)

// doctorSheet is a BUILD.md; verify is its "How to verify" text.
func doctorSheet(verify string) string {
	return "# notes: build sheet (v0)\n\n## Goal\nNotes.\n\n## Users\nThe person.\n\n## Constraints\nNone.\n\n## Stack\nGo.\n\n" +
		"## Definition of done\n- [dod-1] a note survives a restart — check: go test ./store/...\n\n## Out of scope\nSync.\n\n" +
		"## How to run\ngo run .\n\n## How to verify\n" + verify + "\n\n## Risks\nNone.\n\n## Decisions\nNone.\n"
}

const verifyGo = "```sh\ngo build ./...\ngo test ./... -count=1\n```"

// renderedCheck is what doctor setup writes for doctorSheet(verifyGo).
func renderedCheck(t *testing.T) string {
	t.Helper()
	b, err := onboard.ParseBuild([]byte(doctorSheet(verifyGo)))
	if err != nil {
		t.Fatal(err)
	}
	return string(onboard.RenderCheck(b))
}

// doctorRepo is a gate repo whose base (origin/main) holds files.
func doctorRepo(t *testing.T, files map[string]string) *gateRepo {
	t.Helper()
	r := newGateRepo(t, "")
	for name, body := range files {
		r.write(name, body)
	}
	if len(files) > 0 {
		r.tip = r.commit("base files")
		r.git("push", "-q", "origin", "main")
		r.git("fetch", "-q", "origin")
	}
	return r
}

func doctorOf(r *gateRepo, gates map[string]bool, checks map[string]bus.CheckRecord) doctorDeps {
	return doctorDeps{
		Dir: r.work, Base: "main", Forge: forge.GitHub,
		Gates:  func() (map[string]bool, error) { return gates, nil },
		Checks: func(context.Context) (map[string]bus.CheckRecord, error) { return checks, nil },
		Board:  func(context.Context) (map[string]bus.BoardEntry, error) { return nil, nil },
	}
}

// claude-bp §5: doctor hooks lists the accepted requests of check-gated
// roles that declare no paths (the master skill requires them); one with
// paths, one in review, one of a role not gated, are not listed.
func TestDoctorHooksListsAcceptedCoderRequestsWithoutPaths(t *testing.T) {
	gates := map[string]bool{"coder": true, "coder2": true, "docs": false}
	r := doctorRepo(t, map[string]string{"BUILD.md": doctorSheet(verifyGo), "scripts/check.sh": renderedCheck(t)})
	req := func(state, target string, paths ...string) bus.BoardEntry {
		return bus.BoardEntry{State: state, Request: &bus.RequestInfo{Target: target, Paths: paths}}
	}
	d := doctorOf(r, gates, nil)
	d.Board = func(context.Context) (map[string]bus.BoardEntry, error) {
		return map[string]bus.BoardEntry{"y": req("accepted", "coder2"), "x": req("accepted", "coder"), "p": req("accepted", "coder", "bus/**"),
			"w": req("review", "coder"), "z": req("accepted", "docs"), "n": {State: "accepted"}}, nil
	}
	code, out, _ := runDoctorOf(t, d, "hooks")
	if code != 1 || !strings.Contains(out, "missing accepted without --paths: x (coder), y (coder2)\n") {
		t.Fatalf("code %d\n%s", code, out)
	}
	d.Board = func(context.Context) (map[string]bus.BoardEntry, error) {
		return map[string]bus.BoardEntry{"p": req("accepted", "coder", "bus/**"), "z": req("accepted", "docs")}, nil
	}
	if _, out, _ := runDoctorOf(t, d, "hooks"); !strings.Contains(out, "ok      paths: every accepted request of a gated role declares them\n") {
		t.Fatalf("all declared:\n%s", out)
	}
}

func runDoctorOf(t *testing.T, d doctorDeps, args ...string) (int, string, string) {
	t.Helper()
	var out, errb bytes.Buffer
	code := runDoctorTop(context.Background(), d, args, &out, &errb)
	return code, out.String(), errb.String()
}

// doctor hooks: one line per piece, exit 0 only when every one is ok.
func TestDoctorHooks(t *testing.T) {
	gates := map[string]bool{"coder": true, "coder2": true, "docs": false}
	pass := map[string]bus.CheckRecord{"coder": {Head: strings.Repeat("a", 40), Result: bus.CheckPass, Clean: true}}

	r := doctorRepo(t, map[string]string{"BUILD.md": doctorSheet(verifyGo), "scripts/check.sh": renderedCheck(t)})
	code, out, _ := runDoctorOf(t, doctorOf(r, gates, pass), "hooks")
	if code != 0 || strings.Contains(out, "missing") {
		t.Fatalf("all pieces there: code %d\n%s", code, out)
	}
	for _, want := range []string{"ok      scripts/check.sh on origin/main", "ok      BUILD.md How to verify block: 2 commands",
		"ok      scripts/check.sh is what BUILD.md renders", "ok      check_gate: coder, coder2", "ok      last check of coder: pass at aaaaaaaaaaaa"} {
		if !strings.Contains(out, want) {
			t.Errorf("no %q in\n%s", want, out)
		}
	}

	cases := []struct {
		name   string
		files  map[string]string
		gates  map[string]bool
		checks map[string]bus.CheckRecord
		want   string
	}{
		{"no check.sh, no BUILD.md", nil, gates, pass, "missing scripts/check.sh on origin/main: run agentbus doctor setup"},
		{"no Verify block", map[string]string{"BUILD.md": doctorSheet("scripts/check.sh"), "scripts/check.sh": renderedCheck(t)}, gates, pass, "missing BUILD.md has no How to verify block"},
		{"check.sh edited by hand", map[string]string{"BUILD.md": doctorSheet(verifyGo), "scripts/check.sh": "#!/bin/sh\nexit 0\n"}, gates, pass, "missing scripts/check.sh differs from what BUILD.md renders"},
		{"no gated role", map[string]string{"BUILD.md": doctorSheet(verifyGo), "scripts/check.sh": renderedCheck(t)}, map[string]bool{"coder": false}, pass, "missing check_gate: no role is gated"},
		{"a failing last check", map[string]string{"BUILD.md": doctorSheet(verifyGo), "scripts/check.sh": renderedCheck(t)}, gates,
			map[string]bus.CheckRecord{"coder": {Head: strings.Repeat("b", 40), Result: bus.CheckFail, Step: "go vet ./..."}}, "missing last check of coder: fail at bbbbbbbbbbbb (go vet ./...)"},
		{"an unverified last check", map[string]string{"BUILD.md": doctorSheet(verifyGo), "scripts/check.sh": renderedCheck(t)}, gates,
			map[string]bus.CheckRecord{"coder": {Head: strings.Repeat("b", 40), Result: bus.CheckUnverified}}, "missing last check of coder: unverified"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			r := doctorRepo(t, c.files)
			code, out, _ := runDoctorOf(t, doctorOf(r, c.gates, c.checks), "hooks")
			if code != 1 || !strings.Contains(out, c.want) {
				t.Fatalf("code %d, want 1 and %q in\n%s", code, c.want, out)
			}
		})
	}
}

// A read that fails is unknown, never ok: the gates, the records, the base.
func TestDoctorHooksFailedReads(t *testing.T) {
	r := doctorRepo(t, map[string]string{"BUILD.md": doctorSheet(verifyGo), "scripts/check.sh": renderedCheck(t)})
	d := doctorOf(r, nil, nil)
	d.Gates = func() (map[string]bool, error) { return nil, os.ErrPermission }
	d.Checks = func(context.Context) (map[string]bus.CheckRecord, error) { return nil, os.ErrDeadlineExceeded }
	code, out, _ := runDoctorOf(t, d, "hooks")
	if code != 1 || !strings.Contains(out, "missing check_gate: roles.toml unreadable") || !strings.Contains(out, "missing last checks: unreadable") ||
		!strings.Contains(out, "missing paths: roles.toml unreadable") {
		t.Fatalf("code %d\n%s", code, out)
	}
	d = doctorOf(r, map[string]bool{"coder": true}, nil)
	d.Board = func(context.Context) (map[string]bus.BoardEntry, error) { return nil, os.ErrDeadlineExceeded }
	if code, out, _ := runDoctorOf(t, d, "hooks"); code != 1 || !strings.Contains(out, "missing paths: the board unreadable: ") {
		t.Fatalf("board unreadable: code %d\n%s", code, out)
	}
	d.Board = nil
	if code, out, _ := runDoctorOf(t, d, "hooks"); code != 1 || !strings.Contains(out, "missing paths: the board unreadable: no reader") {
		t.Fatalf("no board reader: code %d\n%s", code, out)
	}
	d = doctorOf(r, nil, nil)
	d.Base = "nosuch"
	if code, _, errs := runDoctorOf(t, d, "hooks"); code != 1 || !strings.Contains(errs, "origin/nosuch") {
		t.Fatalf("an unknown base: code %d %q", code, errs)
	}
}

// files of a commit, as git lists them.
func commitFiles(r *gateRepo, rev string) []string {
	return strings.Fields(r.git("show", "--name-only", "--format=", rev))
}

func worktreeOf(r *gateRepo) string { return filepath.Join(r.work, ".worktrees", "setup-guardrails") }

// §1.6 item 16: setup --write creates what is missing, in one commit on
// setup/guardrails from origin/<base>, never overwrites, and a second run
// commits nothing.
func TestDoctorSetupWrite(t *testing.T) {
	r := doctorRepo(t, map[string]string{"BUILD.md": doctorSheet(verifyGo)})
	r.write("local.txt", "not pushed\n") // the checkout is ahead of origin/main: the branch starts at origin/main
	local := r.commit("local work")
	code, out, errs := runDoctorOf(t, doctorOf(r, nil, nil), "setup", "--write")
	if code != 0 {
		t.Fatalf("code %d\n%s%s", code, out, errs)
	}
	head := r.git("rev-parse", "setup/guardrails")
	if got := commitFiles(r, head); strings.Join(got, " ") != ".agentbus/guardrails .github/workflows/check.yml REVIEW.md scripts/check.sh" {
		t.Fatalf("the commit holds %v", got)
	}
	if parent := r.git("rev-parse", head+"^"); parent != r.tip {
		t.Fatalf("not on origin/main: parent %s, tip %s", parent, r.tip)
	}
	if body := r.git("show", head+":scripts/check.sh"); body+"\n" != renderedCheck(t) {
		t.Fatalf("check.sh is not the rendered one:\n%s", body)
	}
	if mode := r.git("ls-tree", head, "scripts/check.sh"); !strings.HasPrefix(mode, "100755") {
		t.Fatalf("check.sh is not executable: %s", mode)
	}
	// claude-bp §2.1: the default list, plus the manifests of the Verify
	// block's tool (go: go.mod, go.sum)
	if list := r.git("show", head+":.agentbus/guardrails") + "\n"; list != string(guardrail.DefaultFile([]string{"go.mod", "go.sum"})) {
		t.Fatalf("the guardrail list:\n%s", list)
	}
	// claude-bp §3.1: REVIEW.md, its risky paths the proposed list (the
	// base has none), its recent changes the base's subjects (a draft)
	review := r.git("show", head+":REVIEW.md")
	for _, want := range []string{"## Risky paths", "- `.agentbus/**`", "- `go.sum`", "## Recent changes (draft", "Every finding cites `file:line`"} {
		if !strings.Contains(review, want) {
			t.Fatalf("REVIEW.md lacks %q:\n%s", want, review)
		}
	}
	if !strings.Contains(out, "REVIEW.md drafts to read before it merges: Recent changes") {
		t.Fatalf("the drafts are not named:\n%s", out)
	}
	wf := r.git("show", head+":.github/workflows/check.yml")
	if !strings.Contains(wf, `git show "origin/$GITHUB_BASE_REF:scripts/check.sh"`) {
		t.Fatalf("the workflow does not run the base's check.sh:\n%s", wf)
	}
	if !strings.Contains(out, "setup/guardrails") || !strings.Contains(out, head[:12]) || !strings.Contains(out, "agentbus deliver") {
		t.Fatalf("no branch, head or delivery line:\n%s", out)
	}
	if got := r.git("ls-remote", "origin", "setup/guardrails"); got != "" {
		t.Fatalf("doctor pushed: %s", got)
	}
	if r.git("rev-parse", "HEAD") != local {
		t.Fatalf("the checkout itself moved")
	}

	code, out, _ = runDoctorOf(t, doctorOf(r, nil, nil), "setup", "--write")
	if code != 0 || r.git("rev-parse", "setup/guardrails") != head || !strings.Contains(out, "nothing to write") {
		t.Fatalf("a second run: code %d, head %s (was %s)\n%s", code, r.git("rev-parse", "setup/guardrails"), head, out)
	}
}

// An existing equal file is untouched; an existing different one is
// untouched too, its diff in setup-proposals.md (untracked).
func TestDoctorSetupNeverOverwrites(t *testing.T) {
	own := "#!/bin/sh\nmake check\n"
	r := doctorRepo(t, map[string]string{"BUILD.md": doctorSheet(verifyGo), "scripts/check.sh": own, ".github/workflows/check.yml": doctorWorkflow(forge.GitHub),
		".agentbus/guardrails": string(guardrail.DefaultFile([]string{"go.mod", "go.sum"})), "REVIEW.md": "# our own rules\n"})
	code, out, errs := runDoctorOf(t, doctorOf(r, nil, nil), "setup", "--write")
	if code != 0 {
		t.Fatalf("code %d\n%s%s", code, out, errs)
	}
	if got := r.git("rev-parse", "setup/guardrails"); got != r.tip {
		t.Fatalf("a commit with nothing missing: %s, tip %s", got, r.tip)
	}
	wt := worktreeOf(r)
	data, err := os.ReadFile(filepath.Join(wt, "scripts/check.sh"))
	if err != nil || string(data) != own {
		t.Fatalf("check.sh overwritten: %q %v", data, err)
	}
	prop, err := os.ReadFile(filepath.Join(wt, "setup-proposals.md"))
	if err != nil || !strings.Contains(string(prop), "## REVIEW.md") || !strings.Contains(string(prop), "-# our own rules") || !strings.Contains(string(prop), "-make check") || !strings.Contains(string(prop), "+    step 'go build ./...'") || strings.Contains(string(prop), "check.yml") {
		t.Fatalf("setup-proposals.md: %v\n%s", err, prop)
	}
	if !strings.Contains(out, filepath.Join(wt, "setup-proposals.md")) || !strings.Contains(out, "differs scripts/check.sh") || !strings.Contains(out, "ok      .github/workflows/check.yml") {
		t.Fatalf("output:\n%s", out)
	}
	cmd := gitStatusIn(t, wt)
	if !strings.Contains(cmd, "?? setup-proposals.md") {
		t.Fatalf("setup-proposals.md is not untracked: %q", cmd)
	}
}

func gitStatusIn(t *testing.T, dir string) string {
	t.Helper()
	out, err := gateGit(context.Background(), dir, "status", "--porcelain")
	if err != nil {
		t.Fatal(err)
	}
	return string(out)
}

// Without --write nothing is created; without a Verify block there is no
// check.sh to propose, and the line says so.
func TestDoctorSetupDryRunAndNoVerify(t *testing.T) {
	r := doctorRepo(t, map[string]string{"BUILD.md": doctorSheet("scripts/check.sh")})
	code, out, _ := runDoctorOf(t, doctorOf(r, nil, nil), "setup")
	if code != 0 || !strings.Contains(out, "BUILD.md has no How to verify block") || !strings.Contains(out, "missing .github/workflows/check.yml") ||
		!strings.Contains(out, "missing .agentbus/guardrails") || !strings.Contains(out, "--write") {
		t.Fatalf("code %d\n%s", code, out)
	}
	if strings.Contains(out, "missing scripts/check.sh") {
		t.Fatalf("a check.sh proposed with no Verify block:\n%s", out)
	}
	if got := r.git("branch", "--list", "setup/guardrails"); got != "" {
		t.Fatalf("a dry run made a branch")
	}
	if _, err := os.Stat(worktreeOf(r)); err == nil {
		t.Fatalf("a dry run made a worktree")
	}
}

// The CI proposal follows the forge: one file each, none for a forge with
// no CI.
func TestDoctorWorkflowPerForge(t *testing.T) {
	for kind, want := range map[forge.Kind]string{forge.GitHub: ".github/workflows/check.yml", forge.GitLab: ".gitlab-ci.yml", forge.Bitbucket: "bitbucket-pipelines.yml", forge.Local: "", forge.None: ""} {
		if got := doctorWorkflowPath(kind); got != want {
			t.Errorf("%s: %q, want %q", kind, got, want)
		}
		if want != "" && !strings.Contains(doctorWorkflow(kind), ":scripts/check.sh") {
			t.Errorf("%s: the workflow does not read the base's check.sh", kind)
		}
	}
}

func TestDoctorUsage(t *testing.T) {
	r := doctorRepo(t, nil)
	for _, args := range [][]string{nil, {"nope"}, {"hooks", "--write"}, {"setup", "--force"}} {
		if code, _, errs := runDoctorOf(t, doctorOf(r, nil, nil), args...); code != 2 || !strings.Contains(errs, "usage: agentbus doctor") {
			t.Errorf("%v: code %d %q", args, code, errs)
		}
	}
}

// claude-bp §2.5: setup prints the forge protection the person applies on
// the base (agentbus never calls a forge API with write rights), per forge,
// naming the base and the guardrail paths; none for a project with no forge.
func TestDoctorSetupPrintsForgeProtection(t *testing.T) {
	r := doctorRepo(t, map[string]string{"BUILD.md": doctorSheet(verifyGo)})
	for kind, want := range map[forge.Kind]string{
		forge.GitHub:    "Require a pull request before merging",
		forge.GitLab:    "Protected branches",
		forge.Bitbucket: "Branch restrictions",
		forge.Local:     "on the host that serves the repository",
	} {
		d := doctorOf(r, nil, nil)
		d.Forge = kind
		code, out, _ := runDoctorOf(t, d, "setup")
		if code != 0 || !strings.Contains(out, want) || !strings.Contains(out, "main") || !strings.Contains(out, "scripts/check.sh") ||
			!strings.Contains(out, "apply it yourself") {
			t.Errorf("%s: code %d\n%s", kind, code, out)
		}
	}
	d := doctorOf(r, nil, nil)
	d.Forge = forge.None
	if _, out, _ := runDoctorOf(t, d, "setup"); strings.Contains(out, "apply it yourself") {
		t.Errorf("no forge: protection printed\n%s", out)
	}
}

// claude-bp §3.1: REVIEW.md's input at the base: the base's own guardrail
// list over the proposed one, the README's "## " headings, the base's
// subjects; §3.2: the single-approval note under review.depth = paths.
func TestDoctorReviewInputAndDepthNote(t *testing.T) {
	r := doctorRepo(t, map[string]string{"BUILD.md": doctorSheet(verifyGo), ".agentbus/guardrails": "db/**\n",
		"README.md": "# acme\n\n## Install\n\ntext\n\n## Checkout\n"})
	in, err := doctorReviewInput(context.Background(), doctorDeps{Dir: r.work, Project: "acme-shop"}, "origin/main", onboard.Build{}, []byte("proposed/**\n"))
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(in.Risky, "db/**") || slices.Contains(in.Risky, "proposed/**") || !slices.Contains(in.Risky, "REVIEW.md") {
		t.Fatalf("risky %q: want the base's list over the floor", in.Risky)
	}
	if !slices.Equal(in.Areas, []string{"Install", "Checkout"}) || len(in.Recent) == 0 || in.Project != "acme-shop" {
		t.Fatalf("input %+v", in)
	}
	for _, c := range []struct {
		p    smallPolicy
		note bool
	}{{smallPolicy{Mode: "small", Depth: "paths"}, true}, {smallPolicy{Mode: "off", Depth: "paths"}, false}, {smallPolicy{Mode: "small", Depth: "off"}, false}} {
		var out strings.Builder
		doctorDepthNote(doctorDeps{Settings: func() (smallPolicy, error) { return c.p, nil }}, &out)
		if got := strings.Contains(out.String(), "single_approval = small is ignored while review.depth = paths"); got != c.note {
			t.Errorf("%+v: note %v, want %v (%q)", c.p, got, c.note, out.String())
		}
	}
}
