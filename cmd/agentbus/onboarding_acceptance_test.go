package main

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/config"
	"github.com/netbja/agent-bus-monitor/onboard"
	"github.com/redis/go-redis/v9"
)

// The onboarding's acceptance (spec
// docs/superpowers/specs/2026-11-27-project-onboarding-design.md §14,
// directive §6.4), steps 1-4 (onboarding f2a; steps 5-6 and the resume test
// are f2b): one walk on a scratch repository and a disposable broker. The
// agents' acts are their commands, run as they run them (their
// AGENT_BUS_AGENT, through the same entry points: ask, plan draft, plan
// load, reply); the person's are hers (agentbus init, agentbus answer, with
// no agent identity). No model: what the architect writes is the test's.

// asAgent is a getenv of agent's shell ("" the person's).
func asAgent(agent string) func(string) string {
	return func(k string) string {
		if k == "AGENT_BUS_AGENT" {
			return agent
		}
		return ""
	}
}

// acceptanceRound1 is round 1's questions, as the architect writes them.
const acceptanceRound1 = `{"title":"onboarding round 1","questions":[
 {"id":"goal","header":"Goal","question":"What should the notes app do first?","options":[{"label":"Keep notes across restarts"},{"label":"Sync notes"}]}]}`

// acceptanceWalk is the walk's state after the load (steps 1-4).
type acceptanceWalk struct {
	b          *bus.Bus
	rdb        *redis.Client
	p, dir     string
	init       *initRun
	sha, askID string
	person     func(string) string
}

func TestOnboardingAcceptanceToTheLoad(t *testing.T) { walkToTheLoad(t) }

// walkToTheLoad is the acceptance's steps 1-4: init, round 1, the draft,
// the adoption rules, the load.
func walkToTheLoad(t *testing.T) acceptanceWalk {
	t.Helper()
	b, rdb := dialMain(t)
	ctx := context.Background()
	p := b.Project()
	// The agents' asks declare them waiting with this process's identity
	// (statusIdent): the project goes with the test, so no later test on
	// this broker finds an agent registered against it (foureyes).
	t.Cleanup(func() { _, _ = bus.DeleteProject(context.Background(), bus.OnRedis(rdb), p) })
	t.Setenv("HERDR_ENV", "")
	// Run from an agent's session, the asks below would register the architect
	// on this process, and the plan's guard would then refuse the person's load.
	t.Setenv("AGENT_BUS_AGENT", "")
	if _, err := b.Status(ctx, "master", "idle", "x", bus.AgentIdent{}); err != nil {
		t.Fatal(err)
	}

	// 1. init: the architect started, its directive sent.
	dir := initRepo(t, p, "", "")
	r := newInitRun(t, b, dir)
	if code, out, errw := r.run(); code != 0 || !strings.Contains(out, "architect: started") {
		t.Fatalf("init: %d %q %q", code, out, errw)
	}
	if ds := architectDirectives(t, b); len(ds) != 1 || !strings.Contains(ds[0].Message, "onboarding "+p+": mode greenfield") {
		t.Fatalf("the architect's directive: %+v", ds)
	}

	// Round 1, asked by the architect (agentbus ask architect --task onboarding).
	qfile := filepath.Join(t.TempDir(), "round1.json")
	if err := os.WriteFile(qfile, []byte(acceptanceRound1), 0o600); err != nil {
		t.Fatal(err)
	}
	var out, errw bytes.Buffer
	if code := runAsk(ctx, b, []string{"architect", "--file", qfile, "--task", "onboarding"}, nil, asAgent("architect"), &out, &errw); code != 0 {
		t.Fatalf("ask: %d %s", code, errw.String())
	}
	askID := strings.Fields(out.String())[0]

	// The person answers by agentbus answer, in her own shell; an agent's
	// answer is refused.
	out.Reset()
	errw.Reset()
	if code := runAnswer(ctx, b, []string{askID, "goal", "--choice", "Keep notes across restarts"}, asAgent("architect"), nil, &out, &errw); code == 0 {
		t.Fatal("the architect answered in the person's name")
	}
	errw.Reset()
	person := func(k string) string { return map[string]string{config.EnvName("identity.as"): "charlie"}[k] }
	if code := runAnswer(ctx, b, []string{askID, "goal", "--choice", "Keep notes across restarts"}, person, nil, &out, &errw); code != 0 {
		t.Fatalf("the person's answer: %d %s", code, errw.String())
	}
	if a := askState(t, b, askID); a.State != "answered" {
		t.Fatalf("round 1: %+v", a)
	}

	// The architect commits BUILD.md and state.json on the onboarding branch,
	// with the plan file it will draft.
	branch := "onboard/" + p
	gitAt(t, dir, "checkout", "-q", "-b", branch)
	state := `{"version":1,"cycle":1,"project":"` + p + `","mode":"greenfield","branch":"` + branch + `","base":"main","phase":"interview",
 "rounds":[{"n":1,"file":"docs/onboarding/rounds/1.json","ask":"` + askID + `","answered":true}],
 "topics":{"goal":{"state":"open"},"stack":{"state":"open"}}}`
	// Written before it records the answer, state.json disagrees with the
	// broker, and init status says so.
	writeAt(t, dir, "docs/onboarding/state.json", strings.Replace(state, `,"answered":true`, "", 1))
	gitAt(t, dir, "add", ".")
	gitAt(t, dir, "commit", "-q", "-m", "onboarding state")
	if _, sout, _ := runInitIn(t, b, dir, "status"); !strings.Contains(sout, "round 1: state.json says not answered; live: ask "+askID+" answered") {
		t.Fatalf("init status does not see round 1's disagreement:\n%s", sout)
	}
	writeAt(t, dir, "docs/onboarding/state.json", state)
	writeAt(t, dir, "docs/onboarding/rounds/1.json", acceptanceRound1)
	writeAt(t, dir, "BUILD.md", strings.Replace(draftBuildMD, "notes:", p+":", 1))
	writeAt(t, dir, "docs/plans/v0.json", draftPlanV0)
	gitAt(t, dir, "add", ".")
	gitAt(t, dir, "commit", "-q", "-m", "onboarding round 1")
	sha := strings.TrimSpace(gitAt(t, dir, "rev-parse", "HEAD"))
	for _, f := range []string{"BUILD.md", "docs/onboarding/state.json"} {
		if got := strings.TrimSpace(gitAt(t, dir, "ls-tree", "--name-only", sha, f)); got != f {
			t.Fatalf("%s not committed: %q", f, got)
		}
	}
	code, sout, serr := runInitIn(t, b, dir, "status")
	// state.json and the broker agree on round 1 (init status names only a
	// disagreement).
	if code != 0 || !strings.Contains(sout, "phase interview") || strings.Contains(sout, "round 1:") {
		t.Fatalf("init status after round 1: %d %q %q", code, sout, serr)
	}

	// 2. plan draft: visible to plan draft show and to busmon's poller (the
	// draft record it reads).
	ref := "docs/plans/v0.json@" + sha
	d := mustDraft(t, b, dir, "architect", ref)
	if code, out, _ := planAs(t, b, dir, "", "draft", "show"); code != 0 || !strings.Contains(out, "not approved") || !strings.Contains(out, d.QID) {
		t.Fatalf("draft show: %d %s", code, out)
	}
	if rec, ok, err := b.PlanDraft(ctx); err != nil || !ok || rec.Commit != sha || rec.Ask != d.Ask {
		t.Fatalf("the draft busmon reads: %+v %v %v", rec, ok, err)
	}

	// 3. Adoption. An agent's yes written as a plain reply on the ask does not adopt.
	if _, err := b.Cmd(ctx, "coder", "architect", bus.CmdReply, d.Ask, "yes"); err != nil {
		t.Fatal(err)
	}
	if code, _, errw := planAs(t, b, dir, "master", "load"); code == 0 || !strings.Contains(errw, "awaits the person's yes") {
		t.Fatalf("an agent's plain yes adopted: %d %q", code, errw)
	}
	// An edit: the architect re-drafts at a new commit, a new question id;
	// the person's yes to the older one does not adopt.
	writeAt(t, dir, "docs/plans/v0.json", strings.Replace(draftPlanV0, "Store", "Storage", 1))
	gitAt(t, dir, "commit", "-qam", "edit the plan")
	sha2 := strings.TrimSpace(gitAt(t, dir, "rev-parse", "HEAD"))
	ref2 := "docs/plans/v0.json@" + sha2
	d2 := mustDraft(t, b, dir, "architect", ref2)
	if d2.QID == d.QID {
		t.Fatalf("the edit kept the question id %s", d.QID)
	}
	errw.Reset()
	if code := runAnswer(ctx, b, []string{d.Ask, d.QID, "--choice", "yes"}, person, nil, &out, &errw); code == 0 {
		if code, _, lerr := planAs(t, b, dir, "master", "load"); code == 0 {
			t.Fatalf("a yes to the older question adopted the edit: %s", lerr)
		}
	}
	if code, _, errw := planAs(t, b, dir, "master", "load"); code == 0 {
		t.Fatalf("the older draft loaded after the edit: %s", errw)
	}
	// The person's yes to the current question adopts.
	errw.Reset()
	a2 := askState(t, b, d2.Ask)
	yes := ""
	for _, o := range a2.Questions[0].Options {
		if strings.EqualFold(o.Label, "yes") || strings.HasPrefix(strings.ToLower(o.Label), "yes") {
			yes = o.Label
		}
	}
	if yes == "" {
		t.Fatalf("no yes option: %+v", a2.Questions[0].Options)
	}
	if code := runAnswer(ctx, b, []string{d2.Ask, d2.QID, "--choice", yes}, person, nil, &out, &errw); code != 0 {
		t.Fatalf("the person's yes: %d %s", code, errw.String())
	}
	if code, out, _ := planAs(t, b, dir, "", "draft", "show", "--json"); code != 0 || !strings.Contains(out, `"approved":"`) {
		t.Fatalf("draft show after the yes: %d %s", code, out)
	}

	// 4. plan load succeeds, and the draft is gone.
	if code, out, errw := planAs(t, b, dir, "master", "load"); code != 0 || !strings.Contains(out, "the draft the person approved") {
		t.Fatalf("load: %d %s %s", code, out, errw)
	}
	rec, ok, _ := b.Plan(ctx)
	if !ok || rec.Approved == "" || rec.Commit != sha2 {
		t.Fatalf("the plan %+v", rec)
	}
	if _, ok, _ := b.PlanDraft(ctx); ok {
		t.Fatal("the draft is kept after its load")
	}
	var plan struct {
		Tasks []struct{ Title string } `json:"tasks"`
	}
	if err := json.Unmarshal([]byte(rec.File), &plan); err != nil || len(plan.Tasks) != 1 || plan.Tasks[0].Title != "Storage" {
		t.Fatalf("the loaded file is not the edit: %+v %v", plan, err)
	}
	return acceptanceWalk{b: b, rdb: rdb, p: p, dir: dir, init: r, sha: sha2, askID: askID, person: person}
}

// The acceptance's steps 5-6 (onboarding f2b), after the load: plan done's
// refusals until an approval quotes the check at the merged head, then the
// grade, its verdict and the wrap-up, the architect's report, two ideas and
// state.json wrapped.
func TestOnboardingAcceptanceToTheWrapUp(t *testing.T) {
	w := walkToTheLoad(t)
	b, dir, p := w.b, w.dir, w.p
	ctx := context.Background()

	// 5. plan done on the agent task with a check (store, its PR #7).
	if code, _, errw := planAs(t, b, dir, "master", "link", "store", "--pr", "7"); code != 0 {
		t.Fatalf("link: %s", errw)
	}
	merged := h2 // the PR merged at H2
	old := planMergedPR
	planMergedPR = func(_ context.Context, _ string, _ func(string) string, pr int) (string, error) {
		if pr != 7 {
			t.Errorf("read PR %d", pr)
		}
		return merged, nil
	}
	t.Cleanup(func() { planMergedPR = old })
	approve := func(head, text string) {
		t.Helper()
		if _, err := b.AppendVerdict(ctx, bus.Verdict{Subject: "pr:7", Author: "coder", Reviewer: "foureyes", Decision: "approve", Head: head, Message: text}); err != nil {
			t.Fatal(err)
		}
	}
	refused := func(why, want string) {
		t.Helper()
		if code, _, errw := planAs(t, b, dir, "master", "done", "store"); code == 0 || !strings.Contains(errw, want) {
			t.Fatalf("%s: %d %q, want %q", why, code, errw, want)
		}
		if f, _ := b.PlanFacts(ctx); f["store"].Done != 0 {
			t.Fatalf("%s: recorded done", why)
		}
	}
	refused("no verdict", "was not approved with the check (approved: none)")
	approve(h1, "approve: looks right")
	refused("a verdict lacking the evidence line", "(approved: none)")
	approve(h1, "check: go test ./store/... => exit 0 at "+h1)
	refused("approved at H1, merged at H2", "ask a reviewer to run the check at "+h2[:7])
	approve(h2, "check: go test ./store/... => exit 0 at "+h2)
	if code, out, errw := planAs(t, b, dir, "master", "done", "store"); code != 0 || !strings.Contains(out, "store recorded done at "+h2[:7]) {
		t.Fatalf("re-reviewed at H2: %d %q %q", code, out, errw)
	}

	// 6. Every task done: the architect commits v0 and challenges the grade;
	// the reviewer's verdict quotes each item at the graded commit.
	subject := "grade:" + p + "-v0"
	gitAt(t, dir, "checkout", "-q", "onboard/"+p)
	// st is state.json at phase with grade (the empty record before the
	// grade's verdict).
	st := func(phase, grade string) string {
		return `{"version":1,"cycle":1,"project":"` + p + `","mode":"greenfield","branch":"onboard/` + p + `","base":"main","phase":"` + phase + `",
 "rounds":[{"n":1,"file":"docs/onboarding/rounds/1.json","ask":"` + w.askID + `","answered":true}],
 "topics":{"goal":{"state":"open"},"stack":{"state":"open"}},
 "grade":` + grade + `}`
	}
	noGrade := `{"subject":"` + subject + `","verdict":"","result":"","items":[],"next":""}`
	writeAt(t, dir, "docs/onboarding/state.json", st("v0", noGrade))
	gitAt(t, dir, "commit", "-qam", "v0")
	graded := strings.TrimSpace(gitAt(t, dir, "rev-parse", "HEAD"))
	ref := "grade-" + p
	if err := b.OpenChallenge(ctx, "foureyes", ref, bus.FormatGateMeta("architect", subject, "grade v0 at "+graded)); err != nil {
		t.Fatal(err)
	}
	if _, err := b.Cmd(ctx, "architect", "foureyes", bus.CmdChallenge, ref, "subject "+subject+": grade v0 at "+graded); err != nil {
		t.Fatal(err)
	}
	if code, _, errw := w.init.run("wrap-up"); code == 0 {
		t.Fatal("wrap-up before the grade's verdict")
	} else if !strings.Contains(errw, "no verdict on "+subject) {
		t.Fatalf("wrap-up before the verdict: %q", errw)
	}
	gradeID, err := b.AppendVerdict(ctx, bus.Verdict{Subject: subject, Reviewer: "foureyes", Author: "architect", Decision: "approve", Head: graded, Ref: ref,
		Message: "dod-1 check: go test ./store/... => exit 0 at " + graded})
	if err != nil {
		t.Fatal(err)
	}
	code, gout, gerr := runInitIn(t, b, dir, "grade", "--json")
	if code != 0 {
		t.Fatalf("init grade: %d %q %q", code, gout, gerr)
	}
	var graded0 onboard.GradeResult
	if err := json.Unmarshal([]byte(gout), &graded0); err != nil || !graded0.Pass || graded0.Verdict != gradeID {
		t.Fatalf("init grade --json: %+v %v (%s)", graded0, err, gout)
	}
	if code, _, errw := w.init.run("wrap-up"); code != 0 {
		t.Fatalf("wrap-up: %d %q", code, errw)
	}
	ds := architectDirectives(t, b)
	if last := ds[len(ds)-1]; !strings.Contains(last.Message, "wrap-up, grade "+gradeID) || !last.Human || last.Typed {
		t.Fatalf("the wrap-up directive: %+v", last)
	}

	// The architect's wrap-up: its report, two ideas, state.json wrapped.
	if _, err := b.Report(ctx, "architect", "report", "onboarding "+p+": v0 passed (1/1, grade "+gradeID+")"); err != nil {
		t.Fatal(err)
	}
	for _, title := range []string{"sync notes between devices", "export notes as Markdown"} {
		if _, err := b.AddIdea(ctx, bus.IdeaDef{Title: title, By: "architect", Source: "onboarding " + p}); err != nil {
			t.Fatal(err)
		}
	}
	// state.json wrapped keeps the grade's record: its verdict, result, each
	// item's result and evidence, and next (§6.3, §14(f); reviewer-codex).
	rec, err := json.Marshal(graded0.Record("v1: sync and export, from the ideas"))
	if err != nil {
		t.Fatal(err)
	}
	writeAt(t, dir, "docs/onboarding/state.json", st("wrapped", string(rec)))
	gitAt(t, dir, "commit", "-qam", "wrapped")
	if code, out, errw := runInitIn(t, b, dir, "status"); code != 0 || !strings.Contains(out, "phase wrapped") {
		t.Fatalf("init status after the wrap-up: %d %q %q", code, out, errw)
	}
	var committed struct {
		Phase string             `json:"phase"`
		Grade onboard.StateGrade `json:"grade"`
	}
	if err := json.Unmarshal([]byte(gitAt(t, dir, "show", "HEAD:docs/onboarding/state.json")), &committed); err != nil {
		t.Fatal(err)
	}
	g := committed.Grade
	if committed.Phase != "wrapped" || g.Subject != subject || g.Verdict != gradeID || g.Result != onboard.GradePass || g.Next == "" ||
		len(g.Items) != 1 || g.Items[0].ID != "dod-1" || g.Items[0].Result != onboard.GradePass || !strings.Contains(g.Items[0].Evidence, gradeID) {
		t.Fatalf("the wrapped grade record: %+v", committed)
	}
	ideas, err := b.Ideas(ctx)
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	for _, i := range ideas {
		if i.By == "architect" {
			n++
		}
	}
	if n != 2 {
		t.Fatalf("%d ideas from the architect, want 2: %+v", n, ideas)
	}
	evs, _, err := b.Recent(ctx, []string{"report"}, 20)
	if err != nil || !slices.ContainsFunc(evs, func(e bus.Event) bool { return e.Agent == "architect" && strings.Contains(e.Message, "v0 passed") }) {
		t.Fatalf("no wrap-up report: %v %+v", err, evs)
	}
}

// The resume test (§14): the architect killed after round 1 is asked; init
// --resume starts it again with a directive to resume from state.json, and
// round 1 is not asked again: its ask stays the one open ask, and state.json
// agrees with the broker.
func TestOnboardingAcceptanceResume(t *testing.T) {
	b, rdb := dialMain(t)
	ctx := context.Background()
	p := b.Project()
	t.Cleanup(func() { _, _ = bus.DeleteProject(context.Background(), bus.OnRedis(rdb), p) })
	t.Setenv("HERDR_ENV", "")
	if _, err := b.Status(ctx, "master", "idle", "x", bus.AgentIdent{}); err != nil {
		t.Fatal(err)
	}
	dir := initRepo(t, p, "", "")
	r := newInitRun(t, b, dir)
	if code, _, errw := r.run(); code != 0 {
		t.Fatalf("init: %d %q", code, errw)
	}
	qfile := filepath.Join(t.TempDir(), "round1.json")
	if err := os.WriteFile(qfile, []byte(acceptanceRound1), 0o600); err != nil {
		t.Fatal(err)
	}
	var out, errw bytes.Buffer
	if code := runAsk(ctx, b, []string{"architect", "--file", qfile, "--task", "onboarding"}, nil, asAgent("architect"), &out, &errw); code != 0 {
		t.Fatalf("ask: %d %s", code, errw.String())
	}
	askID := strings.Fields(out.String())[0]
	branch := "onboard/" + p
	gitAt(t, dir, "checkout", "-q", "-b", branch)
	writeAt(t, dir, "docs/onboarding/state.json", `{"version":1,"cycle":1,"project":"`+p+`","mode":"greenfield","branch":"`+branch+`","base":"main","phase":"interview",
 "rounds":[{"n":1,"file":"docs/onboarding/rounds/1.json","ask":"`+askID+`"}],
 "topics":{"goal":{"state":"open"},"stack":{"state":"open"}}}`)
	writeAt(t, dir, "docs/onboarding/rounds/1.json", acceptanceRound1)
	gitAt(t, dir, "add", ".")
	gitAt(t, dir, "commit", "-q", "-m", "round 1 asked")
	gitAt(t, dir, "checkout", "-q", "main")

	// The architect is killed.
	terms, err := r.host.List(ctx, p)
	if err != nil || len(terms) != 1 {
		t.Fatalf("terms %+v %v", terms, err)
	}
	if err := r.host.Close(ctx, terms[0].ID); err != nil {
		t.Fatal(err)
	}
	// init without --resume refuses; --resume starts the architect again.
	if code, _, errw := r.run(); code == 0 || !strings.Contains(errw, "--resume") {
		t.Fatalf("init over an onboarding: %d %q", code, errw)
	}
	code, sout, serr := r.run("--resume")
	if code != 0 || !strings.Contains(sout, "architect: started") || len(r.host.specs) != 2 {
		t.Fatalf("init --resume: %d %q %q %+v", code, sout, serr, r.host.specs)
	}
	ds := architectDirectives(t, b)
	if last := ds[len(ds)-1]; !strings.Contains(last.Message, "resume from state.json") || !strings.Contains(last.Message, "branch "+branch) {
		t.Fatalf("the resume directive: %+v", last)
	}
	// Round 1 is not asked again: its ask is the architect's one onboarding
	// ask, still open, and state.json agrees with the broker.
	asks, err := b.Asks(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var mine []bus.Ask
	for _, a := range asks {
		if a.From == "architect" && a.Task == "onboarding" {
			mine = append(mine, a)
		}
	}
	if len(mine) != 1 || mine[0].ID != askID || mine[0].State != "open" {
		t.Fatalf("the architect's asks: %+v", mine)
	}
	if code, sout, serr := runInitIn(t, b, dir, "status"); code != 0 || strings.Contains(sout, "round 1:") || !strings.Contains(sout, "phase interview") {
		t.Fatalf("init status after the resume: %d %q %q", code, sout, serr)
	}
}
