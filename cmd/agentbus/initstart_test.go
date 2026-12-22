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
	acl      func(context.Context) []string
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
		In:       strings.NewReader(r.in), ACL: r.acl}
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
	// acl-sync §2: the broker's ACL drift at init's end, once.
	acl := 0
	r.acl = func(context.Context) []string { acl++; return []string{"broker ACL: ACL in sync"} }
	code, out, errw := r.run()
	if code != 0 {
		t.Fatalf("exit %d: %s", code, errw)
	}
	if acl != 1 || !strings.HasSuffix(out, "(For you)\nbroker ACL: ACL in sync\n") {
		t.Fatalf("the ACL's line (%d):\n%s", acl, out)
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

// noHolder is a host whose look finds no holder of the project at all.
type noHolder struct{ *recHost }

func (noHolder) Look(context.Context) (termhost.Look, error) { return termhost.Look{}, nil }

// A holder whose terminals cannot be read leaves whether the architect runs
// unknown, never "not running" (foureyes on d2: a second architect was
// started beside the running one): refused, nothing started or sent. A
// silent holder beside one that answers is the same (dev-review D.6), and
// the way to end it is said.
func TestInitUnknownArchitect(t *testing.T) {
	b, _ := bustest.Open(t)
	knownProject(t, b)
	dir := initRepo(t, b.Project(), "", "")
	for _, c := range []struct {
		name  string
		host  func(*recHost) initHost
		wants []string
	}{
		{"a look that fails", func(h *recHost) initHost { h.lookErr = errors.New("permission denied"); return h }, []string{"permission denied"}},
		{"a silent holder", func(h *recHost) initHost {
			h.SetSilent(termhost.SilentHolder{Socket: "/run/h-0123.sock", Why: "no answer within 3s"})
			return h
		}, []string{"/run/h-0123.sock (no answer within 3s)", "the way out"}},
		{"no holder", func(h *recHost) initHost { return noHolder{h} }, []string{"no holder of the project answers"}},
	} {
		h := &recHost{Host: fake.New()}
		var out, errw bytes.Buffer
		d := initDeps{Repo: dir, Getenv: func(string) string { return "" }, Host: func() (initHost, error) { return c.host(h), nil },
			Roles: func() ([]string, error) { return []string{"master", "architect"}, nil }, Base: func() (string, error) { return "main", nil },
			WayOut:   func(error) string { return "the way out\n" },
			Terminal: func() bool { return false }, In: strings.NewReader("")}
		code := runInit(context.Background(), b, d, nil, &out, &errw)
		for _, w := range append(c.wants, "cannot tell whether the architect runs") {
			if code != 1 || !strings.Contains(errw.String(), w) {
				t.Errorf("%s: %d %q %q lacks %q", c.name, code, out.String(), errw.String(), w)
			}
		}
		if len(h.specs) != 0 {
			t.Errorf("%s: started %v", c.name, h.specs)
		}
	}
	if ds := architectDirectives(t, b); len(ds) != 0 {
		t.Fatalf("sent %+v", ds)
	}
}

// The architect started by another between init's look and its start is the
// one running architect: init goes on and sends it the directive.
func TestInitArchitectStartedMeanwhile(t *testing.T) {
	b, _ := bustest.Open(t)
	knownProject(t, b)
	r := newInitRun(t, b, initRepo(t, b.Project(), "", ""))
	r.host.before = func(s termhost.Spec) {
		if !s.Sole {
			t.Error("the architect started without sole")
		}
		_, _ = r.host.Host.Start(context.Background(), termhost.Spec{Project: b.Project(), Name: "architect"})
	}
	if code, out, errw := r.run(); code != 0 || strings.Contains(out, "architect: started") {
		t.Fatalf("%d %q %q", code, out, errw)
	}
	if l, _ := r.host.Host.Look(context.Background()); len(l.Terms) != 1 || len(architectDirectives(t, b)) != 1 {
		t.Fatalf("terminals %+v, directives %+v", l.Terms, architectDirectives(t, b))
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

// wrap-up re-sends the wrap-up directive after a passing grade: an approve
// as the newest verdict on grade:<project>-<active plan>, derived from the
// live plan, never state.json's subject (reviewer-codex on d2: an
// architect-written subject could name any approved one), with the
// onboarding at v0, graded or wrapped. Anything else is refused.
func TestInitWrapUp(t *testing.T) {
	b, rdb := bustest.Open(t)
	ctx := context.Background()
	p := b.Project()
	knownProject(t, b)
	if code, _, errw := newInitRun(t, b, initRepo(t, p, "", "")).run("wrap-up"); code != 1 || !strings.Contains(errw, "no onboarding") {
		t.Fatalf("none: %d %q", code, errw)
	}
	state := func(phase, subject string) string {
		return strings.Replace(strings.ReplaceAll(initStateJSON, "demo", p), `"phase":"interview"`,
			`"phase":"`+phase+`","grade":{"subject":"`+subject+`","verdict":"","result":"","items":[],"next":""}`, 1)
	}
	// A sheet of one agent item, and a grade's verdict at the repository's
	// graded commit with its evidence line: every item passes (§11.1).
	sheet := strings.Replace(strings.ReplaceAll(gradeSheet, "demo", p), "- [dod-2] the app works on the phone — check: person: open the app on the phone, add a note, see it after a restart\n", "", 1)
	repo := func(phase, subject string) (string, string) {
		t.Helper()
		dir := initRepo(t, p, state(phase, subject), sheet)
		out, err := exec.Command("git", "-C", dir, "rev-parse", "onboard/"+p).Output()
		if err != nil {
			t.Fatal(err)
		}
		return dir, strings.TrimSpace(string(out))
	}
	gradeOf := func(subject, decision, head string) string {
		t.Helper()
		v := bus.Verdict{Subject: subject, Reviewer: "foureyes", Author: "architect", Decision: decision, Head: head,
			Message: "dod-1 check: go test ./store/... => exit 0 at " + head}
		if decision == "reject" {
			v.Findings = []string{"test-failure"}
		}
		id, err := b.AppendVerdict(ctx, v)
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	subject := "grade:" + p + "-v0"
	dir, head := repo("graded", subject)
	approve := func(subject string) string { t.Helper(); return gradeOf(subject, "approve", head) }
	r := newInitRun(t, b, dir)
	// No plan loaded: no grade subject to read.
	approve(subject)
	if code, _, errw := r.run("wrap-up"); code != 1 || !strings.Contains(errw, "no plan loaded") {
		t.Fatalf("no plan: %d %q", code, errw)
	}
	if err := b.LoadPlan(ctx, "docs/plans/v0.json", "3f9c2ab0", []byte(`{"plan":"v0","tasks":[{"id":"a","title":"A","owner":"coder"}]}`), []string{"a"}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { rdb.Del(ctx, bus.PlanKey(p)) })
	// state.json names another, approved subject: never trusted.
	rdb.Del(ctx, bus.VerdictsKey(p))
	approve("pr-other")
	spoofDir, _ := repo("graded", "pr-other")
	spoof := newInitRun(t, b, spoofDir)
	if code, _, errw := spoof.run("wrap-up"); code != 1 || !strings.Contains(errw, "no verdict on "+subject) {
		t.Fatalf("a spoofed subject: %d %q", code, errw)
	}
	// A phase before v0: no grade yet, whatever the ledger says.
	approve(subject)
	early, _ := repo("interview", subject)
	if code, _, errw := newInitRun(t, b, early).run("wrap-up"); code != 1 || !strings.Contains(errw, "phase interview") {
		t.Fatalf("phase interview: %d %q", code, errw)
	}
	// The newest verdict a reject: refused.
	gradeOf(subject, "reject", head)
	if code, _, errw := r.run("wrap-up"); code != 1 || !strings.Contains(errw, "reject") {
		t.Fatalf("a reject: %d %q", code, errw)
	}
	// An approve whose line is missing: not a pass, though it approves.
	if _, err := b.AppendVerdict(ctx, bus.Verdict{Subject: subject, Reviewer: "foureyes", Author: "architect", Decision: "approve", Head: head, Message: "ok"}); err != nil {
		t.Fatal(err)
	}
	if code, _, errw := r.run("wrap-up"); code != 1 || !strings.Contains(errw, "dod-1 missing") {
		t.Fatalf("an approve without the evidence: %d %q", code, errw)
	}
	if code, _, errw := r.run("wrap-up", "extra"); code != 2 || !strings.Contains(errw, "usage") {
		t.Fatalf("extra arg: %d %q", code, errw)
	}
	// v0 with a passing grade: the grade passed while the architect was down (§4.4).
	var id string
	for _, phase := range []string{"v0", "graded"} {
		pdir, phead := repo(phase, subject)
		id = gradeOf(subject, "approve", phead)
		rr := newInitRun(t, b, pdir)
		if code, _, errw := rr.run("wrap-up"); code != 0 {
			t.Fatalf("wrap-up at %s: %d %q", phase, code, errw)
		}
		if len(rr.host.specs) != 1 || rr.host.specs[0].Name != "architect" {
			t.Fatalf("architect not started: %v", rr.host.specs)
		}
	}
	ds := architectDirectives(t, b)
	want := "onboarding " + p + ": wrap-up, grade " + id + "; follow the agent-bus-onboard skill"
	if len(ds) != 2 || ds[1].Message != want || !ds[1].Human || ds[1].Typed {
		t.Fatalf("directive %+v, want %q", ds, want)
	}
}

// The origin check never prompts (reviewer-codex on d2 r2, r3): ssh runs as
// the person's own command (core.sshCommand here) with -o BatchMode=yes
// right after the program, so it is ssh's first value and a BatchMode=no of
// theirs cannot win; no askpass program (SSH_ASKPASS_REQUIRE=never); git's
// credential helper and askpass off. A failure is the warning, and init goes
// on. A command whose program is not ssh, or that is shell syntax, cannot be
// proven to honour BatchMode: the check is skipped with a warning, as with
// GIT_SSH alone.
func TestInitOriginCheckIsNonInteractive(t *testing.T) {
	b, _ := bustest.Open(t)
	knownProject(t, b)
	dir := initRepo(t, b.Project(), "", "")
	rec := filepath.Join(t.TempDir(), "ssh.log")
	bin := t.TempDir()
	script := []byte("#!/bin/sh\necho \"argv: $*\" >>" + rec + "\necho \"askpass: ${SSH_ASKPASS:-none} require: ${SSH_ASKPASS_REQUIRE:-none}\" >>" + rec +
		"\necho \"sid: $(cut -d' ' -f6 /proc/$$/stat)\" >>" + rec + "\nexit 255\n")
	fake, wrap := filepath.Join(bin, "ssh"), filepath.Join(bin, "mywrap")
	for _, f := range []string{fake, wrap} {
		if err := os.WriteFile(f, script, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	gitAt(t, dir, "config", "core.sshCommand", fake+" -o BatchMode=no -o User=me")
	gitAt(t, dir, "remote", "add", "origin", "ssh://example.invalid/repo.git")
	t.Setenv("GIT_SSH_COMMAND", "")
	t.Setenv("SSH_ASKPASS", "/usr/bin/false")
	t.Setenv("GIT_ASKPASS", "/usr/bin/false")
	code, _, errw := newInitRun(t, b, dir).run()
	if code != 0 || !strings.Contains(errw, "warning: cannot read origin") {
		t.Fatalf("%d %q", code, errw)
	}
	got, err := os.ReadFile(rec)
	if err != nil {
		t.Fatalf("the person's ssh command did not run: %v", err)
	}
	if s := string(got); !strings.Contains(s, "argv: -o BatchMode=yes -o BatchMode=no -o User=me ") || !strings.Contains(s, "askpass: none require: never") {
		t.Fatalf("ssh ran as %q", s)
	}
	// Its own session (setsid): no controlling terminal to prompt on,
	// whatever the program is (reviewer-codex r4: a wrapper named ssh).
	if st, err := os.ReadFile("/proc/self/stat"); err == nil {
		_, rest, _ := strings.Cut(string(st), ") ") // the fields after "(comm)": state, ppid, pgrp, session
		if f := strings.Fields(rest); len(f) > 3 && strings.Contains(string(got), "sid: "+f[3]+"\n") {
			t.Fatalf("ssh ran in the test's session %s: %q", f[3], got)
		}
	}
	// A GIT_SSH_COMMAND of blanks is unset (foureyes on d2 r5: it panicked):
	// core.sshCommand is used.
	os.Remove(rec)
	t.Setenv("GIT_SSH_COMMAND", "  \t ")
	if code, _, errw := newInitRun(t, b, dir).run(); code != 0 || !strings.Contains(errw, "warning: cannot read origin") {
		t.Fatalf("blank GIT_SSH_COMMAND: %d %q", code, errw)
	}
	if got, err := os.ReadFile(rec); err != nil || !strings.Contains(string(got), "argv: -o BatchMode=yes -o BatchMode=no -o User=me ") {
		t.Fatalf("blank GIT_SSH_COMMAND: core.sshCommand not used: %q %v", got, err)
	}
	// Not provably ssh: skipped, said, and nothing runs.
	for _, c := range []struct{ env, config, want string }{
		{"", wrap + " -o User=me", "not ssh"},
		{"", "FOO=1 " + fake, "not ssh"},
		{"", fake + " $X", "shell syntax"},
		{fake + " -o User=me; " + fake, "", "shell syntax"}, // GIT_SSH_COMMAND, which wins
		{"", "", "GIT_SSH"},                                 // GIT_SSH alone
	} {
		os.Remove(rec)
		t.Setenv("GIT_SSH_COMMAND", c.env)
		t.Setenv("GIT_SSH", "")
		if c.config != "" {
			gitAt(t, dir, "config", "core.sshCommand", c.config)
		} else {
			exec.Command("git", "-C", dir, "config", "--unset", "core.sshCommand").Run()
		}
		if c.want == "GIT_SSH" {
			t.Setenv("GIT_SSH", fake)
		}
		code, _, errw := newInitRun(t, b, dir).run()
		if code != 0 || !strings.Contains(errw, "warning") || !strings.Contains(errw, c.want) {
			t.Fatalf("%+v: %d %q", c, code, errw)
		}
		if _, err := os.Stat(rec); err == nil {
			t.Fatalf("%+v: ssh ran", c)
		}
	}
}
