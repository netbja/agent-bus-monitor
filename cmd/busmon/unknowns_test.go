package main

import (
	"strings"
	"testing"
	"time"

	"github.com/netbja/agent-bus-monitor/bus"
)

// project-switch-ux item 2: what is unknown because the dispatcher does not
// run says so (it computes health, the quota readings and the merge queue),
// instead of a bare "?" or "not computed yet".
func TestUnknownWhy(t *testing.T) {
	for state, want := range map[string]string{
		"stopped": "project stopped", "down": "dispatch down", "failed": "dispatch failed", "gave-up": "dispatch gave-up",
		"up": "", "ready": "", "": "", "standby": "",
	} {
		if got := unknownWhy(state); got != want {
			t.Errorf("%q: %q, want %q", state, got, want)
		}
	}
}

func TestMergeUnknownSaysWhy(t *testing.T) {
	s := snapshot{dispatch: "stopped", mergeQRead: true}
	items := mergeItems(s)
	if len(items) != 1 || items[0].Text != "merge queue unknown: project stopped" {
		t.Fatalf("stopped: %+v", items)
	}
	s.dispatch = "up"
	if items := mergeItems(s); len(items) != 1 || !strings.Contains(items[0].Text, "not computed yet") {
		t.Fatalf("running: %+v", items)
	}
}

// The state line names the dispatcher's own state beside the "?" it causes;
// Health's label says why in words.
func TestHealthUnknownSaysWhy(t *testing.T) {
	d := headerData{guardian: guardianSummary{Total: 5, ToDo: 2, Unmeasured: 3}}
	for state, want := range map[string]string{"stopped": "not measured (project stopped)", "down": "not measured (dispatch down)", "ready": "2 checks to do"} {
		d.dispatch = state
		if got := hoverLabel(hitHealth, d); !strings.Contains(got, want) {
			t.Errorf("%s: %q lacks %q", state, got, want)
		}
	}
}

func lineTexts(ls []Line) []string {
	out := make([]string, len(ls))
	for i, l := range ls {
		out[i] = l.text()
	}
	return out
}

// A provider with a reading is not unknown.
func TestQuotaReasonOnlyForUnknown(t *testing.T) {
	now := time.Now()
	read := bus.BudgetSnapshot{Windows: []bus.BudgetWindow{{Name: "5h", UsedPct: 40, ObservedAt: now.Unix(), ResetsAt: now.Add(time.Hour).Unix()}}}
	for name, c := range map[string]struct {
		b    bus.BudgetSnapshot
		want bool
	}{
		"read":       {read, false},
		"unknown":    {bus.BudgetSnapshot{Unknown: true}, true},
		"no windows": {bus.BudgetSnapshot{}, true},
		"unobserved": {bus.BudgetSnapshot{Windows: []bus.BudgetWindow{{Name: "5h", ResetsAt: now.Add(time.Hour).Unix()}}}, true},
		"unlimited":  {bus.BudgetSnapshot{Unlimited: true}, false},
	} {
		if got := quotaAllUnknown(c.b, now); got != c.want {
			t.Errorf("%s: %v, want %v", name, got, c.want)
		}
	}
}
