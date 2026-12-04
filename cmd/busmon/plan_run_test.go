package main

import (
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/netbja/agent-bus-monitor/forge"
	"github.com/netbja/agent-bus-monitor/plan"
)

// plan-lifecycle §A6: the task page shows what the person runs, "Run:",
// when the task waits on them: the plan's command, or one derived from the
// wait with the checkout's forge; none otherwise.
func TestPlanTaskPageRun(t *testing.T) {
	p := planState{forge: forge.Forge{Kind: forge.GitHub}, rows: []plan.Row{
		{Task: plan.Task{ID: "migrate", Title: "x", Owner: plan.Person, Command: "agentbus migrate solana"}, State: plan.Waiting},
		{Task: plan.Task{ID: "merge-me", Title: "y", Owner: "coder"}, State: plan.Waiting, PR: 7},
		{Task: plan.Task{ID: "busy", Title: "z", Owner: "coder"}, State: plan.InProgress, PR: 8},
	}}
	for id, want := range map[string]string{"migrate": "Run: agentbus migrate solana", "merge-me": "Run: gh pr merge 7"} {
		_, body, copied := planTaskDetail(p, id, time.Now())
		collapse := func(s string) string { return strings.Join(strings.Fields(s), " ") } // the rows pad their labels
		if !strings.Contains(collapse(plainOf(body)), want) || !strings.Contains(collapse(copied), want) {
			t.Errorf("%s: no %q:\n%s", id, want, plainOf(body))
		}
	}
	if _, body, _ := planTaskDetail(p, "busy", time.Now()); strings.Contains(plainOf(body), "Run:") {
		t.Errorf("a task in progress shows a command:\n%s", plainOf(body))
	}
	p.forge = forge.Forge{} // no checkout here: no forge, no merge command
	if _, body, _ := planTaskDetail(p, "merge-me", time.Now()); strings.Contains(plainOf(body), "Run:") {
		t.Errorf("a merge with no forge shows a command:\n%s", plainOf(body))
	}
}

// The person reads a proposed task's command before the yes that loads it:
// the draft's task page shows it, as it shows the check, and says so when
// it is drawn with characters changed.
func TestDraftTaskPageRun(t *testing.T) {
	d := draftView{has: true, fileOK: true, file: plan.File{Plan: "v2", Tasks: []plan.Task{
		{ID: "migrate", Title: "x", Owner: plan.Person, Command: "agentbus migrate solana"},
		{ID: "odd", Title: "y", Owner: plan.Person, Command: "agentbus \u202emigrate"}, // Validate refuses it; the page never draws it silently
		{ID: "build", Title: "z", Owner: "coder"},
	}}}
	collapse := func(s string) string { return strings.Join(strings.Fields(s), " ") }
	if _, body, _ := draftTaskDetail(d, "migrate"); !strings.Contains(collapse(plainOf(body)), "Run: agentbus migrate solana") {
		t.Errorf("the draft's task page lacks its command:\n%s", plainOf(body))
	}
	if _, body, _ := draftTaskDetail(d, "odd"); !strings.Contains(plainOf(body), checkAlteredNote) {
		t.Errorf("a command drawn changed is not said:\n%s", plainOf(body))
	}
	if _, body, _ := draftTaskDetail(d, "build"); strings.Contains(plainOf(body), "Run:") {
		t.Errorf("a task with no command shows one:\n%s", plainOf(body))
	}
}

// The forge a merge's command names comes from the project's checkout
// (delivery.forge, its origin), into every snapshot's plan state; none
// without a checkout.
func TestPlanForgeFromTheCheckout(t *testing.T) {
	dir := t.TempDir()
	for _, args := range [][]string{{"init", "-q"}, {"remote", "add", "origin", "git@github.com:o/r.git"}} {
		if out, err := exec.Command("git", append([]string{"-C", dir}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
	}
	none := func(string) string { return "" }
	if f := forgeOfCheckout(dir, none); f.Kind != forge.GitHub || f.Owner != "o" || f.Repo != "r" {
		t.Fatalf("a GitHub origin: %+v", f)
	}
	if f := forgeOfCheckout("", none); f.Kind != "" {
		t.Fatalf("no checkout: %+v", f)
	}
	st := newShared("charlie", loadBusmonSettings(none, settingsFlags{}))
	st.forge = forge.Forge{Kind: forge.GitLab}
	if got := takeSnapshot(st, shellNow).planState.forge.Kind; got != forge.GitLab {
		t.Fatalf("the snapshot's plan state names forge %q", got)
	}
}
