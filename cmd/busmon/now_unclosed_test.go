package main

import (
	"strings"
	"testing"
	"time"

	"github.com/netbja/agent-bus-monitor/bus"
)

// Item 2 of ui-agy's audit (the person's P0, busmon-agy-fixes-1): the Flow line
// said "review 0" above rows saying "in review". On one fixture the Flow line
// and the table now tell one truth:
//   - a review with an open gate reads review, In progress, counted review;
//   - the board's bare review with no gate open (no verdict count, no merge
//     ready) is an "unclosed review": Needs attention, counted blocked;
//   - a review the ledger counts (review a/n) with its gates closed stays
//     review, and is counted so;
//   - a merge-ready review with no gate is the merge's, not unclosed.
func TestNowUnclosedReview(t *testing.T) {
	now := shellNow
	head := "2222222bbbb" + strings.Repeat("0", 29)
	day := 24 * time.Hour
	in := nowIn(now)
	in.requests = []request{
		{Task: "gated", Owner: "coder", State: "review", Tracked: true, From: "master", Target: "coder", Created: now.Add(-3 * day), Updated: now.Add(-3 * day)},
		{Task: "stale", Owner: "coder", State: "review", Tracked: true, From: "master", Target: "coder", Created: now.Add(-9 * day), Updated: now.Add(-9 * day)},
		{Task: "fresh", Owner: "coder2", State: "review", Tracked: true, From: "master", Target: "coder2", Created: now.Add(-time.Hour), Updated: now.Add(-time.Hour)},
		{Task: "counted", Owner: "coder", State: "review", Tracked: true, From: "master", Target: "coder", Created: now.Add(-2 * day), Updated: now.Add(-2 * day), Commit: head},
		{Task: "ready", Owner: "coder2", State: "review", Tracked: true, From: "master", Target: "coder2", Created: now.Add(-time.Hour)},
	}
	in.agents["foureyes"].gates = map[string]string{msID(now.Add(-10 * time.Minute)): bus.FormatGateMeta("coder", "gated", "review")}
	in.plan = planState{loaded: true, failed: map[string]bool{}, ledger: map[string][]bus.Verdict{"counted": {
		{Subject: "counted", Reviewer: "foureyes", Author: "coder", Decision: "approve", Head: head},
		{Subject: "counted", Reviewer: "reviewer-codex", Author: "coder", Decision: "reject", Head: head},
	}}}
	in.plan.in.VerdictsOK = true
	in.merge = bus.MergeQueueRecord{Items: []bus.MergeItem{{Number: 3, Head: strings.Repeat("c", 40), Branch: "coder2/ready", Subjects: []string{"ready"}, Mergeable: true}}}
	m := nowOf(grouped(in))

	if r := nowRowOf(t, m, "task:gated"); r.State != "review" || r.Section != nowInProgress {
		t.Errorf("gated: state %q section %v, want review In progress", r.State, r.Section)
	}
	for _, k := range []string{"task:stale", "task:fresh"} {
		r := nowRowOf(t, m, k)
		if r.State != nowUnclosed || r.Section != nowAttention || !strings.Contains(r.Phrase, "unclosed review") || strings.Contains(r.Phrase, "in review") {
			t.Errorf("%s: state %q section %v phrase %q, want unclosed in Needs attention, 'unclosed review'", k, r.State, r.Section, r.Phrase)
		}
	}
	if r := nowRowOf(t, m, "task:counted"); r.State != "review 1/2" || r.Section != nowInProgress {
		t.Errorf("counted: state %q section %v, want review 1/2 In progress", r.State, r.Section)
	}
	r := nowRowOf(t, m, "task:ready")
	if r.State == nowUnclosed || r.Section == nowAttention {
		t.Errorf("ready: state %q section %v, a merge-ready review is no unclosed one", r.State, r.Section)
	}
	for _, rec := range r.Records {
		if rec.Word == nowUnclosed {
			t.Errorf("ready: a record reads unclosed: %+v", rec)
		}
	}

	review, attention := 0, 0
	for _, r := range m.Rows {
		if r.System || r.Section == nowDone {
			continue
		}
		if r.request != nil && (r.State == "review" || strings.HasPrefix(r.State, "review ")) {
			review++
		}
		if r.Section == nowAttention {
			attention++
		}
	}
	if m.Flow.Review != review || review != 2 {
		t.Errorf("Flow review %d, rows reading review %d, want both 2 (gated, counted)", m.Flow.Review, review)
	}
	if m.Flow.Blocked != attention || attention != 2 {
		t.Errorf("Flow blocked %d, Needs attention rows %d, want both 2 (stale, fresh)", m.Flow.Blocked, attention)
	}
}

// A review whose open gate is the person's (no gate record between agents,
// a reviewer in Waits) is no unclosed review: it waits on the person.
func TestNowUnclosedNotThePersonsGate(t *testing.T) {
	now := shellNow
	in := nowIn(now)
	in.requests = []request{{Task: "yours", Owner: "coder", State: "review", Tracked: true, From: "master", Target: "coder", Created: now.Add(-48 * time.Hour), Updated: now.Add(-48 * time.Hour)}}
	in.personGates = map[string]string{msID(now.Add(-time.Hour)): bus.FormatGateMeta("coder", "yours", "review yours")}
	r := nowRowOf(t, nowOf(grouped(in)), "task:yours")
	if r.State == nowUnclosed || r.Section == nowAttention {
		t.Fatalf("state %q section %v: the person holds its gate, it is no unclosed review", r.State, r.Section)
	}
	for _, rec := range r.Records {
		if rec.Word == nowUnclosed {
			t.Fatalf("a record reads unclosed: %+v", rec)
		}
	}
}

// The detail column does not repeat the state: "unclosed" then "no gate
// open; …", never "unclosed unclosed review".
func TestNowUnclosedDetail(t *testing.T) {
	d := nowDetail(nowUnclosed, nowUnclosedPhrase)
	if strings.Contains(d, "unclosed") || !strings.HasPrefix(d, "no gate open") {
		t.Fatalf("detail %q, want it from 'no gate open', the state said unclosed", d)
	}
}
