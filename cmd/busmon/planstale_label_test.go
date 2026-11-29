package main

import (
	"strings"
	"testing"
	"time"

	"github.com/netbja/agent-bus-monitor/bus"
	guardian "github.com/netbja/agent-bus-monitor/health"
	"github.com/netbja/agent-bus-monitor/plan"
)

// The plan's "stale" in the header item and the Plan tab follows the
// dispatcher's plan-stale record (plan-lifecycle §A5), never the load's age:
// a load a month old reads fresh without a warn, a fresh one stale with one,
// and a warn not measured lately (unknown) is not stale.
func TestPlanStaleLabelFollowsTheRecord(t *testing.T) {
	now := shellNow
	snap := func(loadedAgo time.Duration, recs map[string]guardian.Record) snapshot {
		p := boardPlan(boardRow("a", plan.Done, "coder"), boardRow("u", plan.Upcoming, "coder"))
		p.rec.LoadedAt = now.Add(-loadedAgo).UnixMilli()
		st := &shared{agents: map[string]*agentState{}, budgets: map[string]bus.BudgetSnapshot{}, board: map[string]bus.BoardEntry{},
			plan: p, guardianHealth: recs, guardianNow: now, guardianNowAt: now}
		return takeSnapshot(st, now)
	}
	warn := func(observed time.Duration) map[string]guardian.Record {
		return map[string]guardian.Record{"plan-stale": {ID: "plan-stale", Status: guardian.Warn, Detail: "plan-stale: x",
			Since: now.Add(-time.Hour).UnixMilli(), ObservedAt: now.Add(-observed).UnixMilli()}}
	}
	for name, c := range map[string]struct {
		s     snapshot
		stale bool
	}{
		"a month old, no record":   {snap(30*24*time.Hour, nil), false},
		"a fresh load, a warn":     {snap(time.Minute, warn(time.Minute)), true},
		"a warn not measured long": {snap(time.Minute, warn(24*time.Hour)), false},
	} {
		if c.s.plan == nil || c.s.plan.stale != c.stale || c.s.planState.stale != c.stale {
			t.Errorf("%s: header item %+v, tab %v, want %v", name, c.s.plan, c.s.planState.stale, c.stale)
		}
		if h := planHeader(c.s.planState, now, 140, TierWide).text(); strings.Contains(h, "stale") != c.stale {
			t.Errorf("%s: tab header %q", name, h)
		}
		if l := planSeg(*c.s.plan, now); strings.Contains(Line(l).text(), "stale") != c.stale {
			t.Errorf("%s: header item %q", name, Line(l).text())
		}
	}
}
