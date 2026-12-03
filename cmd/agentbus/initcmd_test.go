package main

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/internal/bustest"
	"github.com/netbja/agent-bus-monitor/onboard"
)

// agentbus init status (onboarding §4.2, step d1, spec
// docs/superpowers/specs/2026-11-27-project-onboarding-design.md): read
// only; state.json from branch onboard/<project>, held to the live facts,
// the live fact the truth.

const initMAC = "hmac-sha256:9f2c000000000000000000000000000000000000000000000000000000000001"

func initState(phase string) *onboard.State {
	return &onboard.State{Version: 1, Cycle: 1, Project: "demo", Mode: onboard.ModeGreenfield, Branch: "onboard/demo", Base: "dev", Phase: phase,
		Topics: map[string]onboard.Topic{"goal": {State: onboard.TopicAnswered, TypedRef: "1-0", MAC: initMAC}, "risks": {State: onboard.TopicOpen}}}
}

func hasDisagree(r initStatus, what, live string) bool {
	for _, d := range r.Disagreements {
		if d.What == what && strings.Contains(d.Live, live) {
			return true
		}
	}
	return false
}

func hasWait(r initStatus, on, what string) bool {
	for _, w := range r.Waits {
		if w.On == on && strings.Contains(w.What, what) {
			return true
		}
	}
	return false
}

// Each disagreement of §4.2 and §6.3, and none when they agree.
func TestInitReportDisagreements(t *testing.T) {
	draft := &bus.PlanDraft{Plan: "v0", Path: "docs/plans/v0.json", Commit: "3f9c2ab0", QID: "plan-a", Ask: "9-0"}
	for _, c := range []struct {
		name      string
		f         initFacts
		what, sub string // "" none expected
	}{
		{"drafted, the record gone", initFacts{State: initState(onboard.PhaseDrafted)}, "draft", "no draft record"},
		{"interview, a draft recorded", initFacts{State: initState(onboard.PhaseInterview), Draft: draft, NotApproved: "open"}, "draft", "draft v0 recorded"},
		{"another qid", func() initFacts {
			s := initState(onboard.PhaseDrafted)
			s.Draft = &onboard.StateDraft{Plan: "v0", QID: "plan-old", Ask: "9-0"}
			return initFacts{State: s, Draft: draft, NotApproved: "open"}
		}(), "draft", "qid plan-a"},
		{"approved, not approved live", initFacts{State: initState(onboard.PhaseApproved), Draft: draft, NotApproved: "no typed yes"}, "approval", "not approved: no typed yes"},
		{"drafted, approved live", initFacts{State: initState(onboard.PhaseDrafted), Draft: draft, Approved: "77-0"}, "approval", "approved by the person's yes 77-0"},
		{"v0, no plan", initFacts{State: initState(onboard.PhaseV0)}, "plan", "no plan loaded"},
		{"v0, another plan", func() initFacts {
			s := initState(onboard.PhaseV0)
			s.Loaded = &onboard.StateLoaded{Plan: "v0"}
			return initFacts{State: s, Plan: &initPlan{Name: "v0.34", Total: 3}}
		}(), "plan", "plan v0.34 loaded"},
		{"a round answered, its ask open", func() initFacts {
			s := initState(onboard.PhaseInterview)
			s.Rounds = []onboard.Round{{N: 1, File: "r/1.json", Ask: "5-0", Answered: true}}
			return initFacts{State: s, Asks: []bus.Ask{{ID: "5-0", State: "open", Task: onboardTask}}}
		}(), "round 1", "still open"},
		{"a round open, its ask answered", func() initFacts {
			s := initState(onboard.PhaseInterview)
			s.Rounds = []onboard.Round{{N: 1, File: "r/1.json", Ask: "5-0"}}
			return initFacts{State: s, Asks: []bus.Ask{{ID: "5-0", State: "answered", Task: onboardTask}}}
		}(), "round 1", "ask 5-0 answered"},
		{"a round open, its ask gone", func() initFacts {
			s := initState(onboard.PhaseInterview)
			s.Rounds = []onboard.Round{{N: 1, File: "r/1.json", Ask: "5-0"}}
			return initFacts{State: s}
		}(), "round 1", "not on the broker"},
		{"graded, no verdict", initFacts{State: initState(onboard.PhaseGraded), Plan: &initPlan{Name: "v0", Done: 2, Total: 2}, GradeSubject: "grade:demo-v0"}, "grade", "no verdict on grade:demo-v0"},
		{"graded, rejected", initFacts{State: initState(onboard.PhaseGraded), Plan: &initPlan{Name: "v0", Done: 2, Total: 2}, Grade: &bus.Verdict{ID: "8-0", Decision: "reject"},
			Graded: &onboard.GradeResult{Verdict: "8-0", Decision: "reject", Items: []onboard.ItemResult{{ID: "dod-1", Result: onboard.GradePass}}}}, "grade", "verdict 8-0 is reject"},
		{"graded, an approve with an item failing", initFacts{State: initState(onboard.PhaseGraded), Plan: &initPlan{Name: "v0", Done: 2, Total: 2}, Grade: &bus.Verdict{ID: "8-0", Decision: "approve"},
			Graded: &onboard.GradeResult{Verdict: "8-0", Decision: "approve", Items: []onboard.ItemResult{{ID: "dod-1", Result: onboard.GradePass}, {ID: "dod-2", Result: onboard.GradeMissing}}}}, "grade", "dod-2 missing"},
		{"graded, not gradable", initFacts{State: initState(onboard.PhaseGraded), Plan: &initPlan{Name: "v0", Done: 2, Total: 2}, Grade: &bus.Verdict{ID: "8-0", Decision: "approve"}, GradeErr: "no head"}, "grade", "not graded: no head"},
		// Agreements: none.
		{"drafted with its record", func() initFacts {
			s := initState(onboard.PhaseDrafted)
			s.Draft = &onboard.StateDraft{Plan: "v0", QID: "plan-a", Ask: "9-0"}
			return initFacts{State: s, Draft: draft, NotApproved: "open", Asks: []bus.Ask{{ID: "9-0", State: "open", Task: onboardTask}}}
		}(), "", ""},
		{"approved, then loaded (the record deleted)", func() initFacts {
			s := initState(onboard.PhaseApproved)
			s.Draft = &onboard.StateDraft{Plan: "v0", QID: "plan-a", Ask: "9-0"}
			return initFacts{State: s, Plan: &initPlan{Name: "v0", Total: 3}}
		}(), "", ""},
		{"a round answered, its ask expired since", func() initFacts {
			s := initState(onboard.PhaseInterview)
			s.Rounds = []onboard.Round{{N: 1, File: "r/1.json", Ask: "5-0", Answered: true}}
			return initFacts{State: s}
		}(), "", ""},
		{"graded, passed", initFacts{State: initState(onboard.PhaseGraded), Plan: &initPlan{Name: "v0", Done: 2, Total: 2}, Grade: &bus.Verdict{ID: "8-0", Decision: "approve"},
			Graded: &onboard.GradeResult{Verdict: "8-0", Decision: "approve", Pass: true, Items: []onboard.ItemResult{{ID: "dod-1", Result: onboard.GradePass}}}}, "", ""},
	} {
		r := initReport(c.f)
		if c.what == "" {
			if len(r.Disagreements) != 0 {
				t.Errorf("%s: disagreements %+v", c.name, r.Disagreements)
			}
			continue
		}
		if !hasDisagree(r, c.what, c.sub) {
			t.Errorf("%s: want %s %q in %+v", c.name, c.what, c.sub, r.Disagreements)
		}
	}
}

// What waits for whom (§4.2, §5.1).
func TestInitReportWaits(t *testing.T) {
	s := initState(onboard.PhaseInterview)
	s.Rounds = []onboard.Round{{N: 1, File: "r/1.json", Ask: "5-0", Answered: true}}
	f := initFacts{State: s, Asks: []bus.Ask{{ID: "5-0", State: "answered", Task: onboardTask},
		{ID: "6-0", State: "open", From: "architect", Task: "spec-x", Title: "other"}}}
	if r := initReport(f); !hasWait(r, "the architect", "round 2 waits: architect has ask 6-0 open") {
		t.Fatalf("waits %+v", r.Waits)
	}
	f.Asks = append(f.Asks, bus.Ask{ID: "7-0", State: "open", From: "architect", Task: onboardTask, Title: "Onboarding demo: round 2/3"})
	if r := initReport(f); !hasWait(r, "the person", "ask 7-0: Onboarding demo: round 2/3") || hasWait(r, "the architect", "round 2 waits") {
		t.Fatalf("waits with round 2 open %+v", r.Waits)
	}
	d := &bus.PlanDraft{Plan: "v0", Path: "docs/plans/v0.json", Commit: "3f9c2ab0", Ask: "9-0"}
	if r := initReport(initFacts{State: initState(onboard.PhaseDrafted), Draft: d, NotApproved: "no reply"}); !hasWait(r, "the person", "draft v0 awaits your typed yes (ask 9-0): no reply") {
		t.Fatalf("draft waits %+v", r.Waits)
	}
	if r := initReport(initFacts{State: initState(onboard.PhaseApproved), Draft: d, Approved: "77-0"}); !hasWait(r, "master", "plan load (docs/plans/v0.json@3f9c2ab)") {
		t.Fatalf("approved waits %+v", r.Waits)
	}
	if r := initReport(initFacts{State: initState(onboard.PhaseV0), Plan: &initPlan{Name: "v0", Done: 1, InHand: 1, Total: 3}}); !hasWait(r, "the team", "plan v0: 1 of 3 done, 1 in hand") {
		t.Fatalf("plan waits %+v", r.Waits)
	}
	if r := initReport(initFacts{State: initState(onboard.PhaseV0), Plan: &initPlan{Name: "v0", Done: 3, Total: 3}, GradeSubject: "grade:demo-v0"}); !hasWait(r, "a reviewer", "the grade on grade:demo-v0") {
		t.Fatalf("grade waits %+v", r.Waits)
	}
	if r := initReport(initFacts{State: initState(onboard.PhaseV0), Plan: &initPlan{Name: "v0", Done: 3, Total: 3}, GradeSubject: "grade:demo-v0", Grade: &bus.Verdict{ID: "8-0", Decision: "reject"}}); hasWait(r, "a reviewer", "the grade") {
		t.Fatalf("a grade verdict given, still waited for: %+v", r.Waits)
	}
}

// initRepo is a scratch repository on main; with state, branch
// onboard/<project> holds state.json and BUILD.md.
func initRepo(t *testing.T, project, state, build string) string {
	t.Helper()
	dir := t.TempDir()
	run := func(args ...string) {
		t.Helper()
		c := exec.Command("git", args...)
		c.Dir = dir
		c.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_SYSTEM=/dev/null",
			"GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@t", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@t")
		if out, err := c.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
	}
	write := func(path, body string) {
		t.Helper()
		p := filepath.Join(dir, path)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	run("init", "-q", "-b", "main")
	write("README.md", "demo\n")
	run("add", ".")
	run("commit", "-q", "-m", "one")
	if state != "" {
		run("checkout", "-q", "-b", "onboard/"+project)
		write(onboard.StatePath, state)
		if build != "" {
			write("BUILD.md", build)
		}
		run("add", ".")
		run("commit", "-q", "-m", "onboarding demo: round 1 asked")
		run("checkout", "-q", "main")
	}
	return dir
}

func runInitIn(t *testing.T, b *bus.Bus, dir string, args ...string) (int, string, string) {
	t.Helper()
	var out, errw bytes.Buffer
	home := t.TempDir()
	getenv := func(k string) string {
		if k == "HOME" || k == "XDG_STATE_HOME" {
			return home
		}
		return ""
	}
	code := runInit(context.Background(), b, initDeps{Repo: dir, Getenv: getenv}, args, &out, &errw)
	return code, out.String(), errw.String()
}

const initStateJSON = `{"version":1,"cycle":2,"project":"demo","mode":"existing","branch":"onboard/demo","base":"dev","phase":"interview",
 "rounds":[{"n":1,"file":"docs/onboarding/rounds/1.json","ask":"1-1"}],
 "topics":{"goal":{"state":"open"},"stack":{"state":"repo","evidence":"go.mod"}}}`

func TestInitStatusOnABroker(t *testing.T) {
	b, rdb := bustest.Open(t)
	p := b.Project()
	st := strings.ReplaceAll(initStateJSON, "demo", p)
	// No onboarding: said, exit 1.
	if code, out, errw := runInitIn(t, b, initRepo(t, p, "", ""), "status"); code != 1 || !strings.Contains(out, "no onboarding") {
		t.Fatalf("none: %d %q %q", code, out, errw)
	}
	// One: its phase, mode and topics, and round 1's ask missing from the broker.
	dir := initRepo(t, p, st, "# demo: build sheet (v0)\n")
	code, out, errw := runInitIn(t, b, dir, "bogus")
	if code != 2 || !strings.Contains(errw, "usage") {
		t.Fatalf("an unknown verb: %d %q", code, errw)
	}
	code, out, errw = runInitIn(t, b, dir, "status")
	if code != 0 {
		t.Fatalf("exit %d: %s", code, errw)
	}
	for _, w := range []string{"cycle 2, phase interview, mode existing, base dev (state.json on refs/heads/onboard/" + p + ")",
		"goal           open", "stack          repo", "round 1: state.json says ask 1-1 not answered; live: ask not on the broker"} {
		if !strings.Contains(out, w) {
			t.Fatalf("lacks %q:\n%s", w, out)
		}
	}
	// --json: the same facts.
	code, out, _ = runInitIn(t, b, dir, "status", "--json")
	var r initStatus
	if err := json.Unmarshal([]byte(out), &r); err != nil || code != 0 || !r.Exists || r.Phase != "interview" || r.Topics["stack"] != "repo" || len(r.Disagreements) != 1 {
		t.Fatalf("json %d %v %+v", code, err, r)
	}
	// --build: the branch's BUILD.md, with no draft record.
	if code, out, _ := runInitIn(t, b, dir, "status", "--build"); code != 0 || out != "# demo: build sheet (v0)\n" {
		t.Fatalf("--build %d %q", code, out)
	}
	// A draft recorded (the phase still interview): the record's BUILD.md is
	// what --build prints (the bytes the person's yes binds), the draft waits
	// for the person, and the phase disagrees with it.
	rec := `{"plan":"v0","path":"docs/plans/v0.json","commit":"3f9c2ab0","file":"{\"plan\":\"v0\",\"tasks\":[{\"id\":\"a\",\"title\":\"A\",\"owner\":\"coder\"}]}","build":"# demo: build sheet (v0)\n## from the record\n","qid":"plan-a","ask":"9-0","by":"architect"}`
	if err := rdb.Set(context.Background(), bus.PlanDraftKey(p), rec, 0).Err(); err != nil {
		t.Fatal(err)
	}
	if code, out, _ := runInitIn(t, b, dir, "status", "--build"); code != 0 || !strings.Contains(out, "## from the record") {
		t.Fatalf("--build with a draft %d %q", code, out)
	}
	code, out, errw = runInitIn(t, b, dir, "status")
	if code != 0 || !strings.Contains(out, "the person: draft v0 awaits your typed yes (ask 9-0)") || !strings.Contains(out, "draft: state.json says phase interview; live: draft v0 recorded (ask 9-0)") {
		t.Fatalf("with a draft %d %q %q", code, out, errw)
	}
	rdb.Del(context.Background(), bus.PlanDraftKey(p))
	// A state.json this build cannot read: a read error, exit 2.
	bad := initRepo(t, p, strings.Replace(st, `"version":1`, `"version":2`, 1), "")
	if code, _, errw := runInitIn(t, b, bad, "status"); code != 2 || !strings.Contains(errw, "upgrade agentbus") {
		t.Fatalf("version 2: %d %q", code, errw)
	}
	unknown := initRepo(t, p, strings.Replace(st, `"cycle":2`, `"cycle":2,"x":1`, 1), "")
	if code, _, errw := runInitIn(t, b, unknown, "status"); code != 2 || !strings.Contains(errw, "unknown field") {
		t.Fatalf("unknown field: %d %q", code, errw)
	}
	// Origin's copy, as last fetched, when no local branch exists.
	fetched := initRepo(t, p, st, "")
	gitIn(t, fetched, "update-ref", "refs/remotes/origin/onboard/"+p, "refs/heads/onboard/"+p)
	gitIn(t, fetched, "branch", "-q", "-D", "onboard/"+p)
	if code, out, errw := runInitIn(t, b, fetched, "status"); code != 0 || !strings.Contains(out, "on refs/remotes/origin/onboard/"+p) {
		t.Fatalf("origin's copy: %d %q %q", code, out, errw)
	}
}

// Read errors are exit 2, never "no onboarding" or a progress guessed
// (both reviewers on d1): git failing (not a repository), and a broker
// read of the plan's inputs failing.
func TestInitStatusReadErrors(t *testing.T) {
	b, rdb := bustest.Open(t)
	p := b.Project()
	if code, out, errw := runInitIn(t, b, t.TempDir(), "status"); code != 2 || strings.Contains(out, "no onboarding") || !strings.Contains(errw, "init status: git:") || strings.Contains(errw, "holds no") {
		t.Fatalf("not a repository: %d %q %q", code, out, errw)
	}
	ctx := context.Background()
	if _, err := b.Status(ctx, "coder", "idle", "x", bus.AgentIdent{}); err != nil { // the project exists on the broker
		t.Fatal(err)
	}
	if err := b.LoadPlan(ctx, "docs/plans/v0.json", "3f9c2ab0", []byte(`{"plan":"v0","tasks":[{"id":"a","title":"A","owner":"coder","board":"a"}]}`), []string{"a"}); err != nil {
		t.Fatal(err)
	}
	if err := rdb.Set(ctx, bus.BoardKey(p), "not a hash", 0).Err(); err != nil { // the board's read fails: WRONGTYPE
		t.Fatal(err)
	}
	t.Cleanup(func() { rdb.Del(ctx, bus.BoardKey(p), bus.PlanKey(p)) })
	dir := initRepo(t, p, strings.ReplaceAll(initStateJSON, "demo", p), "")
	if code, out, errw := runInitIn(t, b, dir, "status"); code != 2 || !strings.Contains(errw, "plan") {
		t.Fatalf("a failed plan read: %d %q %q", code, out, errw)
	}
}
