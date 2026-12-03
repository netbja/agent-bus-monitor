package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/netbja/agent-bus-monitor/bus"
)

// planSortFixture: the test plan loaded, and a pass's unplanned hash with
// an off-bus PR and a request merged with its PR.
func planSortFixture(t *testing.T) (*bus.Bus, string) {
	t.Helper()
	b, r := dialMain(t)
	ctx := context.Background()
	p := b.Project()
	t.Cleanup(func() {
		r.Del(ctx, bus.PlanKey(p), bus.PlanFactsKey(p), bus.PlanIgnoreKey(p), bus.PlanNextKey(p), bus.PlanUnplannedKey(p), bus.DispatchKey(p))
	})
	t.Setenv("HERDR_ENV", "")
	repo, sha := planRepo(t, testPlan)
	b.Status(ctx, "master", "idle", "x", bus.AgentIdent{})
	if code, _, errw := runPlanT(t, b, repo, "load", "docs/plans/v0.22.json@"+sha); code != 0 {
		t.Fatalf("load: %s", errw)
	}
	if ok, err := b.AcquireDispatch(ctx, "mq", time.Minute); err != nil || !ok {
		t.Fatalf("AcquireDispatch %v %v", ok, err)
	}
	rec, _, _ := b.Plan(ctx)
	items := []bus.UnplannedItem{
		{Key: "pr:901", Source: bus.UnplannedOffBus, PR: 901, Title: "a hotfix", MergedAt: 5},
		{Key: "req:other", Source: bus.UnplannedRequest, Task: "other", PR: 902, MergedAt: 6},
	}
	if err := b.FencedPutUnplanned(ctx, "mq", rec.LoadedAt, items, true, ""); err != nil {
		t.Fatal(err)
	}
	return b, repo
}

// runPlanAs runs plan as an agent's environment (agent "" the person's
// shell, with no agent among its ancestors unless caller says one).
func runPlanAs(t *testing.T, b *bus.Bus, repo, agent, caller string, args ...string) (int, string, string) {
	t.Helper()
	old := requestDeps
	requestDeps.AgentCaller = func(context.Context) (string, error) { return caller, nil }
	defer func() { requestDeps = old }()
	var out, errw bytes.Buffer
	code := runPlan(context.Background(), b, repo, func(k string) string {
		if k == "AGENT_BUS_AGENT" {
			return agent
		}
		return ""
	}, args, &out, &errw)
	return code, out.String(), errw.String()
}

func sortOf(t *testing.T, b *bus.Bus, key string) *bus.UnplannedSort {
	t.Helper()
	u, err := b.PlanUnplanned(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	for _, it := range u.Items {
		if it.Key == key {
			return it.Sort
		}
	}
	t.Fatalf("%s not listed", key)
	return nil
}

// Master sorts by the CLI with a reason, recorded on the item; with none
// it is refused, as is --as from master (plan-lifecycle §A3, Q4).
func TestPlanSortMaster(t *testing.T) {
	b, repo := planSortFixture(t)
	for _, args := range [][]string{
		{"attach", "roles", "pr:901"}, {"ignore", "901"}, {"next", "add", "pr:901"},
		{"attach", "roles", "pr:901", "--reason", " "},
	} {
		if code, _, errw := runPlanAs(t, b, repo, "master", "", args...); code == 0 || !strings.Contains(errw, "master's sort needs a reason") {
			t.Errorf("%v with no reason: %d %q", args, code, errw)
		}
	}
	if code, _, errw := runPlanAs(t, b, repo, "master", "", "ignore", "901", "--as", "charlie", "--reason", "r"); code == 0 || !strings.Contains(errw, "--as is the person's") {
		t.Errorf("master's --as: %d %q", code, errw)
	}
	if s := sortOf(t, b, "pr:901"); s != nil {
		t.Fatalf("a refused sort recorded: %+v", s)
	}
	code, out, errw := runPlanAs(t, b, repo, "master", "", "next", "add", "pr:901", "--reason", "a follow-up")
	if code != 0 || out != "pr:901 added to the next plan (the release draft reads it)\n" {
		t.Fatalf("next add: %d %q %q", code, out, errw)
	}
	if s := sortOf(t, b, "pr:901"); s == nil || s.Action != bus.SortNext || s.By != "master" || s.Person || s.Reason != "a follow-up" || s.At == 0 {
		t.Fatalf("master's record: %+v", s)
	}
	if code, out, _ := runPlanAs(t, b, repo, "master", "", "next", "add", "pr:901", "--reason", "again"); code != 0 || out != "pr:901 already in the next plan\n" {
		t.Fatalf("next add again: %d %q", code, out)
	}
	code, out, _ = runPlanAs(t, b, repo, "coder", "", "next", "show", "--json")
	var next []bus.PlanNextItem
	if code != 0 || json.Unmarshal([]byte(out), &next) != nil || len(next) != 1 || next[0].Title != "a hotfix" || next[0].PR != 901 {
		t.Fatalf("next show --json by any agent: %d %q", code, out)
	}
	if code, out, _ := runPlanAs(t, b, repo, "coder", "", "next"); code != 0 || out != "pr:901  a hotfix  added by master: a follow-up\n" {
		t.Fatalf("next: %d %q", code, out)
	}
	// Another agent sorts nothing.
	for _, args := range [][]string{{"next", "add", "pr:901", "--reason", "r"}, {"next", "drop", "pr:901", "--reason", "r"}, {"attach", "roles", "pr:901", "--undo", "--reason", "r"}} {
		if code, _, errw := runPlanAs(t, b, repo, "coder", "", args...); code == 0 || !strings.Contains(errw, "master's") {
			t.Errorf("coder %v: %d %q", args, code, errw)
		}
	}
}

// The person sorts with --as, from a shell no agent runs; master never
// changes that sort, the person changes master's; every undo is a sort.
func TestPlanSortPerson(t *testing.T) {
	b, repo := planSortFixture(t)
	ctx := context.Background()
	if code, _, errw := runPlanAs(t, b, repo, "", "", "attach", "roles", "req:other"); code == 0 || !strings.Contains(errw, "--as <person>") {
		t.Fatalf("the person with no --as: %d %q", code, errw)
	}
	if code, _, errw := runPlanAs(t, b, repo, "", "coder", "attach", "roles", "req:other", "--as", "charlie"); code == 0 || !strings.Contains(errw, "runs under the agent coder") {
		t.Fatalf("--as under an agent: %d %q", code, errw)
	}
	if code, out, errw := runPlanAs(t, b, repo, "master", "", "attach", "roles", "req:other", "--reason", "roles' rework"); code != 0 || out != "roles: req:other attached\n" {
		t.Fatalf("master's attach: %d %q %q", code, out, errw)
	}
	// The person undoes master's sort.
	if code, out, errw := runPlanAs(t, b, repo, "", "", "attach", "roles", "req:other", "--undo", "--as", "charlie"); code != 0 || out != "roles: req:other detached\n" {
		t.Fatalf("the person's undo: %d %q %q", code, out, errw)
	}
	if facts, _ := b.PlanFacts(ctx); len(facts["roles"].Attached) != 0 {
		t.Fatalf("undo left %+v", facts["roles"].Attached)
	}
	if s := sortOf(t, b, "req:other"); s.Action != bus.SortUnattach || s.By != "charlie" || !s.Person || s.Task != "roles" {
		t.Fatalf("the undo's record: %+v", s)
	}
	// Master may no longer sort it.
	for _, args := range [][]string{{"attach", "roles", "req:other", "--reason", "r"}, {"ignore", "req:other", "--reason", "r"}, {"next", "add", "req:other", "--reason", "r"}} {
		if code, _, errw := runPlanAs(t, b, repo, "master", "", args...); code == 0 || !strings.Contains(errw, "the person sorted req:other: only busmon changes it") {
			t.Errorf("master %v over the person: %d %q", args, code, errw)
		}
	}
	// The person's ignore of a request is its PR's; undone, it is plan work again.
	if code, out, _ := runPlanAs(t, b, repo, "", "", "ignore", "req:other", "--as", "charlie"); code != 0 || out != "req:other ignored: not plan work\n" {
		t.Fatalf("ignore req: %d %q", code, out)
	}
	if ign, _ := b.PlanIgnored(ctx); !ign[902] {
		t.Fatalf("ignored %v", ign)
	}
	if code, out, _ := runPlanAs(t, b, repo, "", "", "ignore", "#902", "--undo", "--as", "charlie"); code != 0 || out != "#902 no longer ignored: plan work again\n" {
		t.Fatalf("ignore --undo: %d %q", code, out)
	}
	if code, _, errw := runPlanAs(t, b, repo, "", "", "ignore", "#902", "--undo", "--as", "charlie"); code == 0 || !strings.Contains(errw, "nothing to undo") {
		t.Fatalf("undo twice: %d %q", code, errw)
	}
	// next add then drop, by the person with no reason.
	if code, _, errw := runPlanAs(t, b, repo, "", "", "next", "add", "pr:901", "--as", "charlie"); code != 0 {
		t.Fatal(errw)
	}
	if code, out, _ := runPlanAs(t, b, repo, "", "", "next", "drop", "pr:901", "--as", "charlie"); code != 0 || out != "pr:901 dropped from the next plan\n" {
		t.Fatalf("next drop: %d %q", code, out)
	}
	if code, out, _ := runPlanAs(t, b, repo, "", "", "next"); code != 0 || out != "the next plan holds no item\n" {
		t.Fatalf("next empty: %d %q", code, out)
	}
	for _, args := range [][]string{{"next", "add"}, {"next", "rm", "pr:1", "--as", "c"}, {"next", "add", "pr:1", "--undo", "--as", "c"}, {"next", "show", "x"}, {"ignore", "issue:3", "--as", "c"}} {
		if code, _, errw := runPlanAs(t, b, repo, "", "", args...); code != 2 || !strings.Contains(errw, "usage: plan") {
			t.Errorf("%v: %d %q", args, code, errw)
		}
	}
	if _, err := b.SortUnplanned(ctx, bus.Sort{Action: bus.SortNext, Item: "req:other", By: "master", Reason: "r"}); !errors.Is(err, bus.ErrPersonSorted) {
		t.Fatalf("bus: %v", err)
	}
}
