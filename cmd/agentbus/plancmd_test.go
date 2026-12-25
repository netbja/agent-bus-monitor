package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/forge"
	"github.com/netbja/agent-bus-monitor/health"
	"github.com/netbja/agent-bus-monitor/mission"
	"github.com/netbja/agent-bus-monitor/plan"
)

const testPlan = `{"plan":"v0.22","goal":"one batch","tasks":[
 {"id":"roles","title":"Specialist roles","owner":"coder","board":"roles-impl"},
 {"id":"release","title":"Tag and install","owner":"person","after":["roles"],"priority":"low"}]}`

// planRepo commits docs/plans/v0.22.json in a fresh repository; it returns
// the repository and the commit.
func planRepo(t *testing.T, body string) (string, string) {
	t.Helper()
	dir := t.TempDir()
	git := func(args ...string) string {
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		cmd.Env = append(os.Environ(), "GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@t", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@t")
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	git("init", "-q")
	os.MkdirAll(filepath.Join(dir, "docs/plans"), 0o755)
	os.WriteFile(filepath.Join(dir, "docs/plans/v0.22.json"), []byte(body), 0o644)
	git("add", ".")
	git("commit", "-qm", "plan")
	return dir, git("rev-parse", "HEAD")
}

func runPlanT(t *testing.T, b *bus.Bus, repo string, args ...string) (int, string, string) {
	t.Helper()
	var out, errw bytes.Buffer
	code := runPlan(context.Background(), b, repo, func(string) string { return "" }, args, &out, &errw) // the person
	return code, out.String(), errw.String()
}

// ACL answer b (the person's yes): the plan's writes are master's. An agent's
// environment is refused before any write; master and the person may; show
// stays open to all (defence in depth, as run reset: the ACL users enforce it).
func TestPlanWritesAreMasters(t *testing.T) {
	b, r := dialMain(t)
	ctx := context.Background()
	t.Cleanup(func() {
		r.Del(ctx, bus.PlanKey(b.Project()), bus.PlanFactsKey(b.Project()), bus.PlanIgnoreKey(b.Project()))
	})
	t.Setenv("HERDR_ENV", "")
	repo, sha := planRepo(t, testPlan)
	b.Status(ctx, "master", "idle", "x", bus.AgentIdent{}) // load wants the project on the broker
	as := func(agent string, args ...string) (int, string) {
		var out, errw bytes.Buffer
		code := runPlan(ctx, b, repo, func(k string) string {
			if k == "AGENT_BUS_AGENT" {
				return agent
			}
			return ""
		}, args, &out, &errw)
		return code, errw.String()
	}
	for _, args := range [][]string{{"load", "docs/plans/v0.22.json@" + sha}, {"link", "roles", "--pr", "4"}, {"done", "roles"},
		{"note", "roles", "x"}, {"ignore", "12"}, {"attach", "roles", "pr:5"}, {"clear"}} {
		if code, errw := as("coder", args...); code == 0 || !strings.Contains(errw, "master's") {
			t.Errorf("coder %v: %d %q", args, code, errw)
		}
	}
	if _, ok, _ := b.Plan(ctx); ok {
		t.Fatal("an agent's refused load wrote the plan")
	}
	if code, errw := loadPlanAs(t, b, repo, "docs/plans/v0.22.json@"+sha); code != 0 {
		t.Fatalf("master load: %d %s", code, errw)
	}
	if code, errw := as("coder", "show"); code != 0 {
		t.Fatalf("coder show: %d %s", code, errw)
	}
	if code, errw := as("", "note", "roles", "the person's"); code != 0 {
		t.Fatalf("the person's note: %d %s", code, errw)
	}
}

// An agent that clears AGENT_BUS_AGENT, or sets master's, is still under its own
// registered process: every write of the plan is refused before it writes. The
// person's shell and master's own tree pass; an ancestry that cannot be read
// refuses, and a host with none leaves the environment's rule alone.
func TestPlanWritesFollowTheAncestry(t *testing.T) {
	b, repo := planSortFixture(t)
	ctx := context.Background()
	note := func() string {
		facts, err := b.PlanFacts(ctx)
		if err != nil {
			t.Fatal(err)
		}
		return facts["roles"].Note
	}
	writes := [][]string{{"load"}, {"link", "roles", "--pr", "4"}, {"done", "roles"}, {"note", "roles", "x"}, {"ignore", "12"},
		{"attach", "roles", "pr:5"}, {"next", "add", "pr:901"}, {"next", "drop", "pr:901"}, {"clear"}}
	for _, env := range []string{"", "master"} {
		for _, args := range writes {
			if code, _, errw := runPlanAs(t, b, repo, env, "demo/coder", args...); code != 2 || !strings.Contains(errw, "under the agent demo/coder") {
				t.Errorf("under coder, as %q, %v: %d %q", env, args, code, errw)
			}
		}
		if code, _, errw := runPlanAs(t, b, repo, env, "demo/coder", "show"); code != 0 {
			t.Errorf("show under coder, as %q: %d %q", env, code, errw)
		}
	}
	if _, ok, err := b.Plan(ctx); err != nil || !ok || note() != "" {
		t.Fatalf("a refused write changed the plan: %v %v %q", ok, err, note())
	}
	old := requestDeps
	defer func() { requestDeps = old }()
	for _, c := range []struct {
		env, caller string
		err         error
		code        int
	}{
		{"", "", nil, 0}, {"master", "", nil, 0}, {"master", "demo/master", nil, 0}, {"", "demo/master", nil, 0},
		{"", "", errNoAncestry, 0}, {"master", "", errNoAncestry, 0}, {"", "", errors.New("no broker"), 2}, {"master", "", errors.New("no broker"), 2},
		{"coder", "", errNoAncestry, 2}, {"coder", "demo/master", nil, 2}, {"", "demo/webmaster", nil, 2},
	} {
		requestDeps.AgentCaller = func(context.Context) (string, error) { return c.caller, c.err }
		text := fmt.Sprintf("as %q under %q, %v", c.env, c.caller, c.err)
		if code, _, errw := planAs(t, b, repo, c.env, "note", "roles", text); code != c.code || (note() == text) != (c.code == 0) {
			t.Errorf("%s: %d %q, note %q", text, code, errw, note())
		}
	}
}

func TestPlanCLI(t *testing.T) {
	b, r := dialMain(t)
	ctx := context.Background()
	t.Cleanup(func() {
		r.Del(ctx, bus.PlanKey(b.Project()), bus.PlanFactsKey(b.Project()), bus.PlanIgnoreKey(b.Project()))
	})
	t.Setenv("HERDR_ENV", "")
	repo, sha := planRepo(t, testPlan)

	if code, _, errw := runPlanT(t, b, repo, "show"); code == 0 || !strings.Contains(errw, "no plan") {
		t.Fatalf("show with no plan: %d %s", code, errw)
	}
	if code, _, errw := loadPlanT(t, b, repo, "docs/plans/v0.22.json@"+sha); code == 0 || !strings.Contains(errw, "no such project") {
		t.Fatalf("load for an unknown project: %d %s", code, errw)
	}
	b.Status(ctx, "master", "idle", "x", bus.AgentIdent{})
	if code, _, errw := loadPlanT(t, b, repo, "docs/plans/missing.json@"+sha); code == 0 {
		t.Fatalf("a missing file was loaded: %s", errw)
	}
	if code, out, errw := loadPlanT(t, b, repo, "docs/plans/v0.22.json@HEAD"); code != 0 || !strings.Contains(out, sha[:7]) {
		t.Fatalf("load: %d %s %s", code, out, errw)
	}
	if code, _, errw := runPlanT(t, b, repo, "link", "roles", "--pr", "102"); code != 0 {
		t.Fatalf("link: %s", errw)
	}
	if code, _, _ := runPlanT(t, b, repo, "link", "nope", "--pr", "1"); code == 0 {
		t.Fatal("a fact for an unknown task was accepted")
	}
	// plan ignore <pr> (plan-drift): a merge no task links, said on purpose.
	if code, out, errw := runPlanAs(t, b, repo, "", "", "ignore", "#458", "--as", "charlie"); code != 0 || !strings.Contains(out, "#458 ignored") {
		t.Fatalf("ignore: %d %s %s", code, out, errw)
	}
	if got, _ := b.PlanIgnored(ctx); !got[458] {
		t.Fatalf("ignored %v", got)
	}
	for _, bad := range [][]string{{"ignore"}, {"ignore", "x"}, {"ignore", "0"}, {"ignore", "1", "2"}, {"ignore", "1"}} {
		if code, _, _ := runPlanT(t, b, repo, bad...); code == 0 {
			t.Errorf("%v accepted", bad)
		}
	}
	if code, _, errw := runPlanT(t, b, repo, "note", "roles", "rebased", "on", "main"); code != 0 {
		t.Fatalf("note: %s", errw)
	}

	b.BoardClaim(ctx, "roles-impl", "coder", "feat/roles")
	b.AppendVerdict(ctx, bus.Verdict{Subject: "roles-impl", Author: "coder", Reviewer: "foureyes", Decision: "approve"})
	code, out, errw := runPlanT(t, b, repo, "show")
	if code != 0 {
		t.Fatalf("show: %d %s", code, errw)
	}
	for _, want := range []string{"v0.22", "one batch", sha[:7], "waiting for you", "roles", "#102", "approved", "rebased on main", "release", "waiting on roles"} {
		if !strings.Contains(out, want) {
			t.Errorf("show lacks %q:\n%s", want, out)
		}
	}

	// forge-delivery: --ref replaces the PR link, and show names it short.
	ref := "coder/roles@" + strings.Repeat("e5", 20)
	if code, _, errw := runPlanT(t, b, repo, "link", "roles", "--ref", ref); code != 0 {
		t.Fatalf("link --ref: %s", errw)
	}
	if code, out, _ := runPlanT(t, b, repo, "show"); code != 0 || !strings.Contains(out, "ref coder/roles@e5e5e5e") || strings.Contains(out, "#102") {
		t.Fatalf("show after --ref:\n%s", out)
	}
	if code, _, _ := runPlanT(t, b, repo, "link", "roles", "--ref", "coder/roles@abc"); code == 0 {
		t.Fatal("a short sha was accepted as a ref")
	}
	if code, _, errw := runPlanT(t, b, repo, "done", "roles"); code != 0 {
		t.Fatalf("done: %s", errw)
	}
	code, out, _ = runPlanT(t, b, repo, "show", "--json")
	var js struct {
		Plan, Commit string
		Done, Total  int
		Tasks        []struct{ ID, State, Label string }
	}
	if code != 0 || json.Unmarshal([]byte(out), &js) != nil {
		t.Fatalf("show --json: %d %s", code, out)
	}
	if js.Plan != "v0.22" || js.Commit != sha || js.Done != 1 || js.Total != 2 || js.Tasks[0].State != "done" ||
		!strings.HasPrefix(js.Tasks[0].Label, "merged (recorded") || js.Tasks[1].State != "waiting" {
		t.Fatalf("json: %+v", js)
	}

	if code, _, _ := runPlanT(t, b, repo, "clear"); code != 0 {
		t.Fatal("clear")
	}
	if _, ok, _ := b.Plan(ctx); ok {
		t.Fatal("still loaded after clear")
	}
}

func TestPlanShowFailsOnAFailedRead(t *testing.T) {
	b, r := dialMain(t)
	ctx := context.Background()
	t.Cleanup(func() { r.Del(ctx, bus.PlanKey(b.Project()), bus.PlanFactsKey(b.Project()), bus.BoardKey(b.Project())) })
	t.Setenv("HERDR_ENV", "")
	repo, sha := planRepo(t, testPlan)
	b.Status(ctx, "master", "idle", "x", bus.AgentIdent{})
	if code, _, errw := loadPlanT(t, b, repo, "docs/plans/v0.22.json@"+sha); code != 0 {
		t.Fatal(errw)
	}
	r.Set(ctx, bus.BoardKey(b.Project()), "not a hash", 0) // WRONGTYPE on every board read
	code, out, errw := runPlanT(t, b, repo, "show")
	if code == 0 || !strings.Contains(errw, "board") || !strings.Contains(out, "?") {
		t.Fatalf("a failed board read: %d\n%s\n%s", code, out, errw)
	}
}

// plan show's "stale" follows the dispatcher's plan-stale record
// (plan-lifecycle §A5), never the load's age: a fresh load is stale while
// plan-stale warns, and stale no longer once it reads ok.
func TestPlanShowStaleFollowsPlanStale(t *testing.T) {
	b, r := dialMain(t)
	ctx := context.Background()
	t.Cleanup(func() {
		r.Del(ctx, bus.PlanKey(b.Project()), bus.PlanFactsKey(b.Project()), bus.HealthKey(b.Project()), bus.ServicesKey(b.Project()), bus.DispatchKey(b.Project()))
	})
	t.Setenv("HERDR_ENV", "")
	repo, sha := planRepo(t, testPlan)
	b.Status(ctx, "master", "idle", "x", bus.AgentIdent{})
	if code, _, errw := loadPlanT(t, b, repo, "docs/plans/v0.22.json@"+sha); code != 0 {
		t.Fatal(errw)
	}
	if code, out, errw := runPlanT(t, b, repo, "show"); code != 0 || strings.Contains(out, "stale") {
		t.Fatalf("no plan-stale record: %d\n%s\n%s", code, out, errw)
	}
	if err := b.MarkServicesInstalled(ctx, bus.ServicesInstall{Kinds: []string{"dispatch"}, Manager: "test"}); err != nil {
		t.Fatal(err)
	}
	if ok, err := b.AcquireDispatch(ctx, "h", time.Minute); err != nil || !ok {
		t.Fatalf("AcquireDispatch = %v, %v", ok, err)
	}
	put := func(st health.Status) {
		t.Helper()
		if err := b.FencedHealthPut(ctx, "h", "master", health.Record{ID: "plan-stale", Status: st, Detail: "plan-stale: x", Fingerprint: string(st)}); err != nil {
			t.Fatal(err)
		}
	}
	put(health.Warn)
	code, out, errw := runPlanT(t, b, repo, "show")
	if code != 0 || !strings.Contains(out, " · stale (master: ask the drafter for the next plan)") {
		t.Fatalf("plan-stale warns: %d\n%s\n%s", code, out, errw)
	}
	if _, js, _ := runPlanT(t, b, repo, "show", "--json"); !strings.Contains(js, `"stale": true`) {
		t.Fatalf("json: %s", js)
	}
	put(health.OK)
	if _, out, _ := runPlanT(t, b, repo, "show"); strings.Contains(out, "stale") {
		t.Fatalf("plan-stale ok: %s", out)
	}
	if _, js, _ := runPlanT(t, b, repo, "show", "--json"); strings.Contains(js, `"stale"`) {
		t.Fatalf("json ok: %s", js)
	}
}

// Another deliverer (docs) does not write the plan's facts: it asks master,
// with the command to run (ACL answer b).
func TestPlanLinkByMaster(t *testing.T) {
	b, r := dialMain(t)
	ctx := context.Background()
	t.Cleanup(func() { r.Del(ctx, bus.PlanFactsKey(b.Project()), bus.StreamKey(b.Project(), "cmd")) })
	pr, ref := planLinkByMaster(b, "docs")
	if err := pr(ctx, "roles", 42); err != nil {
		t.Fatal(err)
	}
	if err := ref(ctx, "release", "docs/x@abc123"); err != nil {
		t.Fatal(err)
	}
	if n, _ := r.Exists(ctx, bus.PlanFactsKey(b.Project())).Result(); n != 0 {
		t.Fatal("the plan's facts were written")
	}
	msgs, err := r.XRange(ctx, bus.StreamKey(b.Project(), "cmd"), "-", "+").Result()
	if err != nil || len(msgs) != 2 {
		t.Fatalf("%v %v", msgs, err)
	}
	for i, want := range []string{"agentbus plan link roles --pr 42", "agentbus plan link release --ref docs/x@abc123"} {
		if msgs[i].Values["target"] != "master" || msgs[i].Values["from"] != "docs" || !strings.Contains(msgs[i].Values["command"].(string), want) {
			t.Errorf("%d: %v, want %q", i, msgs[i].Values, want)
		}
	}
}

// deliver's deps: master links itself; another deliverer asks master.
func TestDeliverLinksThroughMaster(t *testing.T) {
	b, r := dialMain(t)
	ctx := context.Background()
	t.Cleanup(func() { r.Del(ctx, bus.PlanFactsKey(b.Project()), bus.StreamKey(b.Project(), "cmd")) })
	if err := realDeliverDeps(b, "docs", t.TempDir()).LinkPR(ctx, "roles", 7); err != nil {
		t.Fatal(err)
	}
	if n, _ := r.XLen(ctx, bus.StreamKey(b.Project(), "cmd")).Result(); n != 1 {
		t.Fatalf("docs' link: %d directives", n)
	}
	if n, _ := r.Exists(ctx, bus.PlanFactsKey(b.Project())).Result(); n != 0 {
		t.Fatal("docs wrote the plan's facts")
	}
}

// The guard's production wiring (foureyes): the built binary, in an agent's
// environment, refuses a plan write before writing anything.
func TestPlanWriteRefusedInMain(t *testing.T) {
	b, r := dialMain(t)
	ctx := context.Background()
	t.Cleanup(func() { r.Del(ctx, bus.PlanFactsKey(b.Project())) })
	bin := filepath.Join(t.TempDir(), "agentbus")
	if out, err := runOut("go", "build", "-o", bin, "."); err != nil {
		t.Fatalf("build: %v %s", err, out)
	}
	dir := t.TempDir()
	cmd := exec.Command(bin, "-p", b.Project(), "plan", "note", "roles", "x")
	cmd.Env = []string{"PATH=/usr/bin:/bin", "HOME=" + dir, "XDG_CONFIG_HOME=" + dir, "AGENT_BUS_AGENT=coder",
		"REDIS_URL=" + os.Getenv("AGENTBUS_TEST_REDIS_URL")}
	var stderr strings.Builder
	cmd.Stderr = &stderr
	err := cmd.Run()
	var ee *exec.ExitError
	if !errors.As(err, &ee) || ee.ExitCode() != 2 || !strings.Contains(stderr.String(), "the plan's writes are master's") {
		t.Fatalf("coder's plan note: %v, stderr %q", err, stderr.String())
	}
	if n, _ := r.Exists(ctx, bus.PlanFactsKey(b.Project())).Result(); n != 0 {
		t.Fatal("the refused note was written")
	}
}

// plan attach <task> <item> (plan-lifecycle §A1 rule 2): master ties a
// request (req:<task>) or a PR (pr:<n>) to a task; an item that is neither,
// or a missing argument, is refused.
func TestPlanAttachCommand(t *testing.T) {
	b, r := dialMain(t)
	ctx := context.Background()
	t.Cleanup(func() {
		r.Del(ctx, bus.PlanKey(b.Project()), bus.PlanFactsKey(b.Project()), bus.PlanIgnoreKey(b.Project()))
	})
	repo, sha := planRepo(t, testPlan)
	b.Status(ctx, "master", "idle", "x", bus.AgentIdent{})
	if code, _, errw := loadPlanT(t, b, repo, "docs/plans/v0.22.json@"+sha); code != 0 {
		t.Fatalf("load: %s", errw)
	}
	if code, out, errw := runPlanAs(t, b, repo, "", "", "attach", "roles", "pr:817", "--as", "charlie"); code != 0 || out != "roles: pr:817 attached\n" {
		t.Fatalf("attach: %d %q %q", code, out, errw)
	}
	if facts, _ := b.PlanFacts(ctx); len(facts["roles"].Attached) != 1 || facts["roles"].Attached[0].Item != "pr:817" {
		t.Fatalf("facts %+v", facts["roles"])
	}
	for _, args := range [][]string{{"attach", "roles", "#817", "--as", "charlie"}, {"attach", "roles", "--as", "charlie"}, {"attach"}, {"attach", "roles", "pr:818"}} {
		if code, _, _ := runPlanT(t, b, repo, args...); code == 0 {
			t.Errorf("%v accepted", args)
		}
	}
}

// loadPlanT loads <path>@<commit> of repo straight on the bus, a test's
// fixture: the CLI loads only an approved draft (plan-lifecycle §A4, Q2).
func loadPlanT(t *testing.T, b *bus.Bus, repo, ref string) (int, string, string) {
	t.Helper()
	ctx := context.Background()
	i := strings.LastIndex(ref, "@")
	g := mission.Git{Repo: repo}
	commit, err := g.ResolveCommit(ctx, ref[i+1:])
	if err != nil {
		return 1, "", err.Error()
	}
	data, err := g.Show(ctx, commit, ref[:i])
	if err != nil {
		return 1, "", err.Error()
	}
	f, err := plan.Parse(data)
	if err != nil {
		return 1, "", err.Error()
	}
	if err := planMissions(ctx, g, commit, f); err != nil { // the checks plan draft and plan load make
		return 1, "", err.Error()
	}
	ids := make([]string, len(f.Tasks))
	for i, t := range f.Tasks {
		ids[i] = t.ID
	}
	if err := b.LoadPlan(ctx, ref[:i], commit, data, ids); err != nil {
		return 1, "", err.Error()
	}
	return 0, fmt.Sprintf("loaded plan %s (%d tasks) from %s@%s\n", f.Plan, len(f.Tasks), ref[:i], commit[:7]), ""
}

// loadPlanAs is loadPlanT's code and error, as TestPlanWritesAreMasters' as.
func loadPlanAs(t *testing.T, b *bus.Bus, repo, ref string) (int, string) {
	t.Helper()
	code, _, errw := loadPlanT(t, b, repo, ref)
	return code, errw
}

// plan-lifecycle §A6: a person task waiting shows the command to run, the
// plan's own or one derived from the wait (plan.PersonCommand), as "Run:"
// under its row, and as run in --json; a task that waits on no one shows none.
func TestPlanShowCommand(t *testing.T) {
	b, r := dialMain(t)
	ctx := context.Background()
	t.Cleanup(func() { r.Del(ctx, bus.PlanKey(b.Project()), bus.PlanFactsKey(b.Project()), bus.BoardKey(b.Project())) })
	t.Setenv("HERDR_ENV", "")
	old := planForge
	planForge = func(context.Context) forge.Forge { return forge.Forge{Kind: forge.GitHub} }
	t.Cleanup(func() { planForge = old })
	repo, sha := planRepo(t, `{"plan":"v0.22","goal":"g","tasks":[
 {"id":"build","title":"Build","owner":"coder","board":"build-impl"},
 {"id":"migrate","title":"Migrate","owner":"person","command":"agentbus migrate solana"}]}`)
	b.Status(ctx, "master", "idle", "x", bus.AgentIdent{})
	if code, _, errw := loadPlanT(t, b, repo, "docs/plans/v0.22.json@"+sha); code != 0 {
		t.Fatal(errw)
	}
	code, out, errw := runPlanT(t, b, repo, "show")
	if code != 0 || !strings.Contains(out, "migrate") || !strings.Contains(out, "\n      Run: agentbus migrate solana\n") || strings.Count(out, "Run:") != 1 {
		t.Fatalf("plan show: %d\n%s\n%s", code, out, errw)
	}
	code, out, _ = runPlanT(t, b, repo, "show", "--json")
	var js struct {
		Tasks []struct {
			ID  string   `json:"id"`
			Run []string `json:"run"`
		} `json:"tasks"`
	}
	if err := json.Unmarshal([]byte(out), &js); code != 0 || err != nil {
		t.Fatalf("--json: %d %v\n%s", code, err, out)
	}
	for _, tk := range js.Tasks {
		if want := map[string]int{"migrate": 1}[tk.ID]; len(tk.Run) != want || want == 1 && tk.Run[0] != "agentbus migrate solana" {
			t.Errorf("%s: run %q", tk.ID, tk.Run)
		}
	}
}
