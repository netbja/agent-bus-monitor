package main

import (
	"slices"
	"testing"
	"time"

	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/plan"
)

// board-v3-plan §3.3 and §6.1, the plan fields master moved from step N1
// into B3 (master's B3 directive: "the plan-fields item left to N1 per B2"):
// the inspector names the plan task, its group and the release of a card a
// plan task claims, through the reverse of planStage's keys, and nothing
// for a card no plan task claims.

// planFieldsPlan is a loaded plan "v0.40" whose task k2 claims the
// busmon-charm-b card through its board key, in group "bv3".
func planFieldsPlan(tasks ...plan.Task) planState {
	p := planState{loaded: true, file: plan.File{Plan: "v0.40", Groups: []plan.Group{{ID: "bv3", Title: "Board v3"}}}}
	for _, t := range tasks {
		p.file.Tasks = append(p.file.Tasks, t)
		p.rows = append(p.rows, plan.Row{Task: t, State: plan.InProgress})
	}
	return p
}

// A card a plan task claims: Plan task is "#<id> <title>", Group the
// group's title, Release the plan's name.
func TestInspectorNamesTheClaimingPlanTask(t *testing.T) {
	pinLocal(t)
	m, _ := boardShell(t, 160, 60, func(s *snapshot) { // 60 rows: a card in progress starts with its steps (dev-review §A.1 rule 4)
		s.planState = planFieldsPlan(plan.Task{ID: "k2", Title: "the charm card", Owner: "coder", Board: "busmon-charm-b", Group: "bv3"})
	})
	if !m.selectCardKey("task:busmon-charm-b") {
		t.Fatal("no busmon-charm-b card")
	}
	for label, want := range map[string]string{"Plan task": "#k2 the charm card", "Group": "Board v3", "Release": "v0.40"} {
		if got, ok := inspectorField(m, label); !ok || got != want {
			t.Errorf("%s: %q (shown %v), want %q", label, got, ok, want)
		}
	}
}

// A card no plan task claims draws none of the three; neither does a
// claimed task with no group draw a Group line.
func TestInspectorPlanFieldsAbsentWithNoClaim(t *testing.T) {
	pinLocal(t)
	m, _ := boardShell(t, 160, 45, func(s *snapshot) {
		s.planState = planFieldsPlan(plan.Task{ID: "k2", Title: "the charm card", Owner: "coder", Board: "busmon-charm-b"})
	})
	if !m.selectCardKey("task:" + hostileTask) {
		t.Fatal("no hostile card")
	}
	for _, label := range []string{"Plan task", "Other tasks", "Group", "Release"} {
		if got, ok := inspectorField(m, label); ok {
			t.Errorf("a card no plan task claims shows %s: %q", label, got)
		}
	}
	if !m.selectCardKey("task:busmon-charm-b") {
		t.Fatal("no busmon-charm-b card")
	}
	if got, ok := inspectorField(m, "Plan task"); !ok || got != "#k2 the charm card" {
		t.Errorf("Plan task: %q (shown %v), want #k2", got, ok)
	}
	if got, ok := inspectorField(m, "Group"); ok {
		t.Errorf("a task with no group shows Group: %q", got)
	}
}

// Several plan tasks claim one card: the first in plan order is named, its
// group drawn, and the others are named on their own line (§6.1).
func TestInspectorNamesEveryClaimingTask(t *testing.T) {
	pinLocal(t)
	m, _ := boardShell(t, 160, 60, func(s *snapshot) {
		s.planState = planFieldsPlan(
			plan.Task{ID: "k5", Title: "first", Owner: "coder", Board: "busmon-charm-b", Group: "bv3"},
			plan.Task{ID: "k2", Title: "second", Owner: "coder", Board: "busmon-charm-b"})
	})
	if !m.selectCardKey("task:busmon-charm-b") {
		t.Fatal("no busmon-charm-b card")
	}
	if got, ok := inspectorField(m, "Plan task"); !ok || got != "#k5 first" {
		t.Errorf("Plan task: %q (shown %v), want the first in plan order", got, ok)
	}
	if got, ok := inspectorField(m, "Other tasks"); !ok || got != "#k2" {
		t.Errorf("Other tasks: %q (shown %v), want #k2", got, ok)
	}
	if got, _ := inspectorField(m, "Group"); got != "Board v3" {
		t.Errorf("Group: %q, want the first task's", got)
	}
}

// The reverse index holds every path of planCardKeys, one task id each:
// the task's own plan:<id> row, its board key, a board entry whose request
// came from the task (plan.Links' provenance), each claim once per task
// even when two paths name the same key, in plan order.
func TestPlanCardIndexHoldsEveryKeyPath(t *testing.T) {
	p := planFieldsPlan(
		plan.Task{ID: "a", Title: "a", Owner: "coder", Board: "own-row"},
		plan.Task{ID: "b", Title: "b", Owner: "coder", Board: "own-row"},
		plan.Task{ID: "c", Title: "c", Owner: "coder", Board: "linked"})
	p.in.Board = map[string]bus.BoardEntry{
		"spawned": {Owner: "coder", Request: &bus.RequestInfo{Provenance: "plan:a", CreatedAt: time.Unix(1, 0).UnixMilli()}},
		"linked":  {Owner: "coder", Request: &bus.RequestInfo{Provenance: "plan:c", CreatedAt: time.Unix(2, 0).UnixMilli()}},
	}
	ix := planCardIndex(p)
	for key, want := range map[string][]string{
		"plan:a":       {"a"},
		"plan:b":       {"b"},
		"task:own-row": {"a", "b"},
		"task:spawned": {"a"},
		"task:linked":  {"c"}, // its board key and its provenance link: once
	} {
		if got := ix[key]; !slices.Equal(got, want) {
			t.Errorf("%s: %v, want %v", key, got, want)
		}
	}
	if got := planCardIndex(planState{rows: p.rows}); len(got) != 0 {
		t.Errorf("a plan not loaded claims cards: %v", got)
	}
}
