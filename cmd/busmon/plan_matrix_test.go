package main

import (
	"slices"
	"testing"
	"time"

	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/plan"
)

// The Plan matrix drawn (board-plan PR E: board-plan-refinements §6.1, §6.3,
// plan-lifecycle r7 steps 8-9, §B10.1-§B10.3).

// A task in review names its reviewers and the oldest open gate's time: the
// review cell's age and the row's word (r7 §B10.2).
func TestPlanStageReviewers(t *testing.T) {
	now := shellNow
	in := nowIn(now)
	p := pmPlan(nil, []plan.Task{{ID: "x", Title: "t x", Owner: "coder", Board: "x"}})
	p.rows[0].State = plan.InReview
	in.requests = []request{tracked("x", "review", "coder", now.Add(-time.Hour))}
	in.agents["foureyes"].gates = map[string]string{msID(now.Add(-11 * time.Hour)): bus.FormatGateMeta("coder", "x", "review")}
	got := planStage(p.rows[0], p, boardCardsOf(pmBoard(in, &p)))
	if got.Stage != stageReview || !slices.Equal(got.Reviewers, []string{"foureyes"}) || got.ReviewSince.UnixMilli() != now.Add(-11*time.Hour).UnixMilli() {
		t.Fatalf("got %+v", got)
	}
}
