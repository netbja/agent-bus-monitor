package main

import (
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/internal/bustest"
	"github.com/netbja/agent-bus-monitor/termhost"
	"github.com/netbja/agent-bus-monitor/termhost/fake"
)

// agentbus init, --existing, --resume, --replace and wrap-up (onboarding
// §4.1, §4.4, step d2, spec
// docs/superpowers/specs/2026-11-27-project-onboarding-design.md): the
// person's commands. Each refuses an agent caller, checks the project is set
// up, starts the architect when it is not running and sends it one
// human=yes (never typed=yes) directive.

// gitAt runs git in dir with a fixed identity and no user config.
func gitAt(t *testing.T, dir string, args ...string) string {
	t.Helper()
	c := exec.Command("git", args...)
	c.Dir = dir
	c.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_SYSTEM=/dev/null",
		"GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@t", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@t")
	out, err := c.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v %s", args, err, out)
	}
	return string(out)
}

func writeAt(t *testing.T, dir, path, body string) {
	t.Helper()
	p := filepath.Join(dir, path)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

// initRun is one run of agentbus init with its fakes.
type initRun struct {
	b        *bus.Bus
	dir      string
	env      map[string]string
	ancestor func(context.Context) (string, error)
	host     *recHost
	roles    []string
	base     string
	terminal bool
	in       string
}

func newInitRun(t *testing.T, b *bus.Bus, dir string) *initRun {
	return &initRun{b: b, dir: dir, env: map[string]string{"HOME": t.TempDir()}, host: &recHost{Host: fake.New()},
		roles: []string{"master", "coder", "architect"}, base: "main"}
}

func (r *initRun) run(args ...string) (int, string, string) {
	var out, errw bytes.Buffer
	d := initDeps{Repo: r.dir, Getenv: func(k string) string { return r.env[k] }, Ancestor: r.ancestor,
		Host: func() (initHost, error) {
			if r.host == nil {
				return nil, errors.New("no holder")
			}
			return r.host, nil
		},
		Roles:    func() ([]string, error) { return r.roles, nil },
		Base:     func() (string, error) { return r.base, nil },
		Terminal: func() bool { return r.terminal },
		In:       strings.NewReader(r.in)}
	code := runInit(context.Background(), r.b, d, args, &out, &errw)
	return code, out.String(), errw.String()
}

// architectDirectives is every directive to the architect, oldest first.
func architectDirectives(t *testing.T, b *bus.Bus) []bus.Event {
	t.Helper()
	evs, _, err := b.Recent(context.Background(), []string{"cmd"}, 100)
	if err != nil {
		t.Fatal(err)
	}
	var out []bus.Event
	for _, e := range evs {
		if e.Type == bus.CmdDirective && e.Target == "architect" {
			out = append(out, e)
		}
	}
	return out
}

// knownProject puts a key of b's project on the broker (step 2's test).
func knownProject(t *testing.T, b *bus.Bus) {
	t.Helper()
	if _, err := b.Status(context.Background(), "coder", "idle", "x", bus.AgentIdent{}); err != nil {
		t.Fatal(err)
	}
}

// An agent caller is refused, by its environment and by its process tree,
// for every verb of the person's (§4.1 "The guard per verb"); nothing is
// sent, nothing started.
func TestInitRefusesAnAgent(t *testing.T) {
	b, _ := bustest.Open(t)
	knownProject(t, b)
	dir := initRepo(t, b.Project(), "", "")
	for _, verb := range [][]string{{}, {"--existing"}, {"--resume"}, {"--replace"}, {"wrap-up"}} {
		r := newInitRun(t, b, dir)
		r.env["AGENT_BUS_AGENT"] = "coder"
		if code, _, errw := r.run(verb...); code != 2 || !strings.Contains(errw, "the person's act") {
			t.Errorf("%q from an agent's env: %d %q", verb, code, errw)
		}
		r = newInitRun(t, b, dir)
		r.ancestor = func(context.Context) (string, error) { return b.Project() + "/coder", nil }
		if code, _, errw := r.run(verb...); code != 2 || !strings.Contains(errw, "runs under the agent") {
			t.Errorf("%q under an agent: %d %q", verb, code, errw)
		}
		if len(r.host.specs) != 0 {
			t.Errorf("%q started %v", verb, r.host.specs)
		}
	}
	if ds := architectDirectives(t, b); len(ds) != 0 {
		t.Fatalf("sent %+v", ds)
	}
}

// Step 2: a project with no key on the broker, or a roles manifest without
// master or architect, is not set up: said, exit 1, nothing sent.
func TestInitNeedsASetUpProject(t *testing.T) {
	b, _ := bustest.Open(t)
	dir := initRepo(t, b.Project(), "", "")
	r := newInitRun(t, b, dir)
	if code, _, errw := r.run(); code != 1 || !strings.Contains(errw, "agentbus setup") || !strings.Contains(errw, "agentbus start "+b.Project()) {
		t.Fatalf("no project keys: %d %q", code, errw)
	}
	knownProject(t, b)
	for _, roles := range [][]string{{"master", "coder"}, {"architect", "coder"}} {
		r.roles = roles
		if code, _, errw := r.run(); code != 1 || !strings.Contains(errw, "roles manifest") {
			t.Fatalf("roles %v: %d %q", roles, code, errw)
		}
	}
	if ds := architectDirectives(t, b); len(ds) != 0 || len(r.host.specs) != 0 {
		t.Fatalf("sent %+v, started %v", ds, r.host.specs)
	}
}

// A fresh init with a plan loaded proceeds (Q3, option 2): it prints the
// plan and its counts, starts the architect (absent), and sends the fixed
// directive naming the plan, human=yes and not typed, from the person
// (personActor: "person" with no identity.as recorded).
func TestInitStartsWithAPlanLoaded(t *testing.T) {
	b, rdb := bustest.Open(t)
	ctx := context.Background()
	p := b.Project()
	knownProject(t, b)
	if err := b.LoadPlan(ctx, "docs/plans/v1.json", "3f9c2ab0", []byte(`{"plan":"v1","tasks":[{"id":"a","title":"A","owner":"coder"},{"id":"b","title":"B","owner":"coder"}]}`), []string{"a", "b"}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { rdb.Del(ctx, bus.PlanKey(p)) })
	dir := initRepo(t, p, "", "")
	r := newInitRun(t, b, dir)
	code, out, errw := r.run()
	if code != 0 {
		t.Fatalf("exit %d: %s", code, errw)
	}
	for _, w := range []string{"active plan v1@3f9c2ab: 0 done, 0 in hand, 2 remaining", "mode greenfield", "architect: started",
		"the architect will ask you up to 3 rounds of questions in busmon (For you)"} {
		if !strings.Contains(out, w) {
			t.Fatalf("lacks %q:\n%s", w, out)
		}
	}
	if len(r.host.specs) != 1 || r.host.specs[0].Name != "architect" || r.host.specs[0].Project != p {
		t.Fatalf("started %+v", r.host.specs)
	}
	ds := architectDirectives(t, b)
	if len(ds) != 1 {
		t.Fatalf("directives %+v", ds)
	}
	top := strings.TrimSpace(gitAt(t, dir, "rev-parse", "--show-toplevel"))
	want := "onboarding " + p + ": mode greenfield, repo " + top + ", base main, branch onboard/" + p + ", active plan v1@3f9c2ab; follow the agent-bus-onboard skill"
	if e := ds[0]; e.Message != want || !e.Human || e.Typed || e.From != "person" {
		t.Fatalf("directive %+v\nwant %q", e, want)
	}
	// The architect running: not started again.
	r.host.specs = nil
	if _, err := r.host.Host.Start(ctx, termhost.Spec{Project: p, Name: "architect"}); err != nil {
		t.Fatal(err)
	}
	if code, out, errw := r.run("--existing"); code != 0 || len(r.host.specs) != 0 || strings.Contains(out, "started") || !strings.Contains(out, "mode existing") {
		t.Fatalf("architect running: %d %q %q %v", code, out, errw, r.host.specs)
	}
}

// Step 4: an onboarding (its branch, locally or on origin) or a draft
// refuses init without --resume or --replace, naming the phase and the
// draft; a wrapped onboarding starts the next cycle.
func TestInitRefusesAnOnboardingOrADraft(t *testing.T) {
	b, rdb := bustest.Open(t)
	ctx := context.Background()
	p := b.Project()
	knownProject(t, b)
	st := strings.ReplaceAll(initStateJSON, "demo", p) // cycle 2, phase interview
	dir := initRepo(t, p, st, "")
	r := newInitRun(t, b, dir)
	code, _, errw := r.run()
	if code != 1 {
		t.Fatalf("an onboarding: %d %q", code, errw)
	}
	for _, w := range []string{"phase interview", "agentbus init --resume", "agentbus init --replace", "agentbus init status"} {
		if !strings.Contains(errw, w) {
			t.Fatalf("lacks %q: %q", w, errw)
		}
	}
	// A draft alone (no onboarding branch) refuses too, and names it.
	rec := `{"plan":"v0","path":"docs/plans/v0.json","commit":"3f9c2ab0","file":"{}","build":"","qid":"plan-a","ask":"9-0","by":"architect"}`
	if err := rdb.Set(ctx, bus.PlanDraftKey(p), rec, 0).Err(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { rdb.Del(ctx, bus.PlanDraftKey(p)) })
	r2 := newInitRun(t, b, initRepo(t, p, "", ""))
	if code, _, errw := r2.run(); code != 1 || !strings.Contains(errw, "draft v0 (ask 9-0)") {
		t.Fatalf("a draft: %d %q", code, errw)
	}
	rdb.Del(ctx, bus.PlanDraftKey(p))
	// Wrapped: the next cycle, in the same file.
	wrapped := strings.Replace(st, `"phase":"interview"`, `"phase":"wrapped"`, 1)
	r3 := newInitRun(t, b, initRepo(t, p, wrapped, ""))
	if code, _, errw := r3.run(); code != 0 {
		t.Fatalf("wrapped: %d %q", code, errw)
	}
	ds := architectDirectives(t, b)
	if len(ds) != 1 || !strings.Contains(ds[0].Message, ", cycle 3;") {
		t.Fatalf("cycle: %+v", ds)
	}
	// --resume is refused on a wrapped onboarding, and with none.
	if code, _, errw := r3.run("--resume"); code != 1 || !strings.Contains(errw, "wrapped") {
		t.Fatalf("--resume wrapped: %d %q", code, errw)
	}
	if code, _, errw := newInitRun(t, b, initRepo(t, p, "", "")).run("--resume"); code != 1 || !strings.Contains(errw, "no onboarding") {
		t.Fatalf("--resume none: %d %q", code, errw)
	}
	if code, _, errw := r.run("--resume", "--replace"); code != 2 || !strings.Contains(errw, "usage") {
		t.Fatalf("both: %d %q", code, errw)
	}
	if code, _, errw := r.run("--bogus"); code != 2 || !strings.Contains(errw, "usage") {
		t.Fatalf("unknown flag: %d %q", code, errw)
	}
	// --resume continues from state.json: its mode, not the detected one.
	if code, _, errw := r.run("--resume"); code != 0 {
		t.Fatalf("--resume: %d %q", code, errw)
	}
	ds = architectDirectives(t, b)
	if m := ds[len(ds)-1].Message; !strings.HasSuffix(m, "; follow the agent-bus-onboard skill, resume from state.json") || !strings.Contains(m, "mode existing") {
		t.Fatalf("--resume directive %q", m)
	}
}

// The branch only on origin (not fetched, no local branch) is an onboarding
// too, read with git ls-remote; an origin that cannot be read is a warning,
// and the local answer stands.
func TestInitReadsTheRemoteBranch(t *testing.T) {
	b, _ := bustest.Open(t)
	p := b.Project()
	knownProject(t, b)
	origin := t.TempDir()
	gitAt(t, origin, "init", "-q", "--bare", "-b", "main")
	src := initRepo(t, p, strings.ReplaceAll(initStateJSON, "demo", p), "")
	gitAt(t, src, "push", "-q", origin, "main", "onboard/"+p)
	dir := t.TempDir()
	gitAt(t, dir, "clone", "-q", "--single-branch", "-b", "main", origin, ".")
	r := newInitRun(t, b, dir)
	if code, _, errw := r.run(); code != 1 || !strings.Contains(errw, "on origin") {
		t.Fatalf("remote onboarding: %d %q", code, errw)
	}
	gitAt(t, dir, "remote", "set-url", "origin", filepath.Join(t.TempDir(), "gone"))
	code, _, errw := r.run()
	if code != 0 || !strings.Contains(errw, "warning") || !strings.Contains(errw, "origin") {
		t.Fatalf("unreadable origin: %d %q", code, errw)
	}
}

// --replace without a terminal: the flag is the confirmation; the replace
// directive goes, and init writes no draft key. On a terminal it asks, and
// anything but y sends nothing.
func TestInitReplace(t *testing.T) {
	b, rdb := bustest.Open(t)
	ctx := context.Background()
	p := b.Project()
	knownProject(t, b)
	rec := `{"plan":"v0","path":"docs/plans/v0.json","commit":"3f9c2ab0","file":"{}","build":"","qid":"plan-a","ask":"9-0","by":"architect"}`
	if err := rdb.Set(ctx, bus.PlanDraftKey(p), rec, 0).Err(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { rdb.Del(ctx, bus.PlanDraftKey(p)) })
	dir := initRepo(t, p, strings.ReplaceAll(initStateJSON, "demo", p), "")
	r := newInitRun(t, b, dir)
	r.terminal, r.in = true, "n\n"
	if code, out, errw := r.run("--replace"); code != 1 || !strings.Contains(out, "replace draft v0 (ask 9-0)? [y/N]") || len(architectDirectives(t, b)) != 0 {
		t.Fatalf("declined: %d %q %q", code, out, errw)
	}
	r.terminal = false
	if code, _, errw := r.run("--replace"); code != 0 {
		t.Fatalf("--replace: %d %q", code, errw)
	}
	ds := architectDirectives(t, b)
	if len(ds) != 1 || !strings.HasSuffix(ds[0].Message, "; follow the agent-bus-onboard skill, replace the draft") {
		t.Fatalf("directive %+v", ds)
	}
	if got, err := rdb.Get(ctx, bus.PlanDraftKey(p)).Result(); err != nil || got != rec {
		t.Fatalf("the draft key was written: %q %v", got, err)
	}
	// Nothing to replace: refused.
	rdb.Del(ctx, bus.PlanDraftKey(p))
	if code, _, errw := newInitRun(t, b, initRepo(t, p, "", "")).run("--replace"); code != 1 || !strings.Contains(errw, "nothing to replace") {
		t.Fatalf("nothing: %d %q", code, errw)
	}
}

// A failed start of the architect sends nothing (exit 1).
func TestInitArchitectStartFails(t *testing.T) {
	b, _ := bustest.Open(t)
	knownProject(t, b)
	r := newInitRun(t, b, initRepo(t, b.Project(), "", ""))
	r.host = nil
	if code, _, errw := r.run(); code != 1 || !strings.Contains(errw, "architect") {
		t.Fatalf("%d %q", code, errw)
	}
	if ds := architectDirectives(t, b); len(ds) != 0 {
		t.Fatalf("sent %+v", ds)
	}
}

// Step 5: existing when the base holds a commit with a file other than
// README*, LICENSE*, .gitignore and .gitattributes; greenfield otherwise.
func TestInitMode(t *testing.T) {
	ctx := context.Background()
	empty := t.TempDir()
	gitAt(t, empty, "init", "-q", "-b", "main")
	readme := t.TempDir()
	gitAt(t, readme, "init", "-q", "-b", "main")
	for _, f := range []string{"README.md", "LICENSE", ".gitignore", ".gitattributes", "README"} {
		writeAt(t, readme, f, "x\n")
	}
	gitAt(t, readme, "add", ".")
	gitAt(t, readme, "commit", "-q", "-m", "one")
	code := t.TempDir()
	gitAt(t, code, "init", "-q", "-b", "main")
	writeAt(t, code, "README.md", "x\n")
	gitAt(t, code, "add", ".")
	gitAt(t, code, "commit", "-q", "-m", "one")
	writeAt(t, code, "main.go", "package main\n")
	gitAt(t, code, "add", ".")
	gitAt(t, code, "commit", "-q", "-m", "two")
	gitAt(t, code, "rm", "-q", "main.go") // still held by a commit of the base
	gitAt(t, code, "commit", "-q", "-m", "three")
	nested := t.TempDir()
	gitAt(t, nested, "init", "-q", "-b", "main")
	writeAt(t, nested, "docs/README.md", "x\n")
	writeAt(t, nested, "README.md", "x\n")
	under := t.TempDir() // a file under a LICENSE*-named directory is not LICENSE*
	gitAt(t, under, "init", "-q", "-b", "main")
	writeAt(t, under, "LICENSES/MIT.txt", "x\n")
	gitAt(t, under, "add", ".")
	gitAt(t, under, "commit", "-q", "-m", "one")
	gitAt(t, nested, "add", ".")
	gitAt(t, nested, "commit", "-q", "-m", "one")
	other := t.TempDir() // code on another branch only
	gitAt(t, other, "init", "-q", "-b", "main")
	writeAt(t, other, "README.md", "x\n")
	gitAt(t, other, "add", ".")
	gitAt(t, other, "commit", "-q", "-m", "one")
	gitAt(t, other, "checkout", "-q", "-b", "feature")
	writeAt(t, other, "main.go", "package main\n")
	gitAt(t, other, "add", ".")
	gitAt(t, other, "commit", "-q", "-m", "two")
	for _, c := range []struct {
		dir      string
		existing bool
		want     string
	}{
		{empty, false, "greenfield"}, {readme, false, "greenfield"}, {code, false, "existing"},
		{nested, false, "existing"}, {under, false, "existing"}, {other, false, "greenfield"}, {empty, true, "existing"}, {readme, true, "existing"},
	} {
		got, err := detectMode(ctx, c.dir, "main", c.existing)
		if err != nil || got != c.want {
			t.Errorf("%s (--existing %v): %q %v, want %q", c.dir, c.existing, got, err, c.want)
		}
	}
	if _, err := detectMode(ctx, t.TempDir(), "main", false); err == nil {
		t.Fatal("not a repository read as greenfield")
	}
}

// wrap-up re-sends the wrap-up directive after a passing grade; without an
// onboarding, or without an approve verdict on the grade, it is refused.
func TestInitWrapUp(t *testing.T) {
	b, _ := bustest.Open(t)
	ctx := context.Background()
	p := b.Project()
	knownProject(t, b)
	if code, _, errw := newInitRun(t, b, initRepo(t, p, "", "")).run("wrap-up"); code != 1 || !strings.Contains(errw, "no onboarding") {
		t.Fatalf("none: %d %q", code, errw)
	}
	st := strings.Replace(strings.ReplaceAll(initStateJSON, "demo", p), `"phase":"interview"`, `"phase":"graded","grade":{"subject":"grade:`+p+`-v0","verdict":"","result":"","items":[],"next":""}`, 1)
	r := newInitRun(t, b, initRepo(t, p, st, ""))
	if code, _, errw := r.run("wrap-up"); code != 1 || !strings.Contains(errw, "grade:"+p+"-v0") {
		t.Fatalf("no verdict: %d %q", code, errw)
	}
	if _, err := b.AppendVerdict(ctx, bus.Verdict{Subject: "grade:" + p + "-v0", Reviewer: "foureyes", Author: "architect", Decision: "reject", Message: "dod-2 fails"}); err != nil {
		t.Fatal(err)
	}
	if code, _, errw := r.run("wrap-up"); code != 1 || !strings.Contains(errw, "reject") {
		t.Fatalf("a reject: %d %q", code, errw)
	}
	id, err := b.AppendVerdict(ctx, bus.Verdict{Subject: "grade:" + p + "-v0", Reviewer: "foureyes", Author: "architect", Decision: "approve", Message: "all pass"})
	if err != nil {
		t.Fatal(err)
	}
	if code, _, errw := r.run("wrap-up", "extra"); code != 2 || !strings.Contains(errw, "usage") {
		t.Fatalf("extra arg: %d %q", code, errw)
	}
	if code, _, errw := r.run("wrap-up"); code != 0 {
		t.Fatalf("wrap-up: %d %q", code, errw)
	}
	ds := architectDirectives(t, b)
	want := "onboarding " + p + ": wrap-up, grade " + id + "; follow the agent-bus-onboard skill"
	if len(ds) != 1 || ds[0].Message != want || !ds[0].Human || ds[0].Typed {
		t.Fatalf("directive %+v, want %q", ds, want)
	}
	if len(r.host.specs) != 1 || r.host.specs[0].Name != "architect" {
		t.Fatalf("architect not started: %v", r.host.specs)
	}
}
