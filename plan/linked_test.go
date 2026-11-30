package plan

import (
	"fmt"
	"testing"
	"time"

	"github.com/netbja/agent-bus-monitor/bus"
)

const (
	lkH  = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	lkH2 = "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
)

// linkedIn is Inputs for one merge task "t" with board entries and verdicts.
func linkedIn(board map[string]bus.BoardEntry, vs ...bus.Verdict) Inputs {
	in := Inputs{Board: board, Facts: map[string]Fact{}, Verdicts: map[string][]bus.Verdict{}, BoardOK: true, FactsOK: true, VerdictsOK: true, AsksOK: true}
	for i, v := range vs {
		v.ID = fmt.Sprintf("1795%09d-0", i+1)
		in.Verdicts[v.Subject] = append(in.Verdicts[v.Subject], v)
	}
	return in
}

func mergedReq(at int64, head string) bus.BoardEntry {
	return bus.BoardEntry{State: "done", Request: &bus.RequestInfo{Provenance: "plan:t", CreatedAt: at, Commit: head, RespondedAt: at + 10,
		Merged: &bus.Merged{Head: head, Base: "dev", At: at + 20}}}
}

func approveAt(subject, head string) bus.Verdict {
	return bus.Verdict{Subject: subject, Author: "coder", Reviewer: "foureyes", Decision: "approve", Head: head}
}

func rowOf(in Inputs, fact Fact) Row {
	f := File{Tasks: []Task{{ID: "t", Title: "T", Owner: "coder"}}}
	in.Facts["t"] = fact
	return Derive(f, in)[0]
}

// A merge task's done is derived from its linked request (plan-lifecycle
// §A2 as built): nothing open, the newest request merged (Merged or
// closed_on_merge), and approved at its merged head on any subject, the
// newest verdicts there deciding; no fact needed.
func TestDeriveLinkedMergeTask(t *testing.T) {
	for _, c := range []struct {
		name    string
		board   map[string]bus.BoardEntry
		vs      []bus.Verdict
		state   State
		verdict string
		reason  string
	}{
		{"approved at the merged head, another subject", map[string]bus.BoardEntry{"t-1": mergedReq(100, lkH)},
			[]bus.Verdict{approveAt("t-step-a", lkH)}, Done, Approved, ""},
		{"a reject at the merged head wins", map[string]bus.BoardEntry{"t-1": mergedReq(100, lkH)},
			[]bus.Verdict{approveAt("t-step-a", lkH), {Subject: "t-step-a", Author: "coder", Reviewer: "foureyes", Decision: "reject", Head: lkH}}, InReview, ChangesAsked, ""},
		{"a verdict at another head on another subject does not count", map[string]bus.BoardEntry{"t-1": mergedReq(100, lkH)},
			[]bus.Verdict{approveAt("t-step-a", lkH2)}, InReview, NoVerdict, "not approved at its merged head aaaaaaa"},
		{"an approval at another head on its own subject: head changed", map[string]bus.BoardEntry{"t-1": mergedReq(100, lkH)},
			[]bus.Verdict{approveAt("t-1", lkH2)}, InReview, HeadChanged, "not approved at its merged head aaaaaaa"},
		{"a headless approval on its own name counts once merged, labelled", map[string]bus.BoardEntry{"t-1": mergedReq(100, lkH)},
			[]bus.Verdict{approveAt("t-1", "")}, Done, Approved, "approval names no head"},
		{"a headless approval on its PR counts once merged", map[string]bus.BoardEntry{"t-1": func() bus.BoardEntry { e := mergedReq(100, lkH); e.Request.Merged.PR = 7; return e }()},
			[]bus.Verdict{approveAt("pr-7", "")}, Done, Approved, "approval names no head"},
		{"a headless approval on another subject does not count", map[string]bus.BoardEntry{"t-1": mergedReq(100, lkH)},
			[]bus.Verdict{approveAt("t-step-a", "")}, InReview, NoVerdict, "not approved at its merged head aaaaaaa"},
		{"not merged: a headless approval does not count", map[string]bus.BoardEntry{"t-1": {State: "done", Request: &bus.RequestInfo{Provenance: "plan:t", CreatedAt: 100, Commit: lkH}}},
			[]bus.Verdict{approveAt("t-1", "")}, InReview, "", "done, its merge not seen"},
		{"closed on merge counts as merged", map[string]bus.BoardEntry{"t-1": {State: "done", Request: &bus.RequestInfo{Provenance: "plan:t", CreatedAt: 100,
			ClosedOnMerge: &bus.MergeClose{Head: lkH, Base: "dev"}}}}, []bus.Verdict{approveAt("x", lkH)}, Done, Approved, ""},
		{"a rework open: not done", map[string]bus.BoardEntry{"t-1": mergedReq(100, lkH), "t-2": {State: "accepted", Request: &bus.RequestInfo{Provenance: "plan:t", CreatedAt: 200}}},
			[]bus.Verdict{approveAt("t-step-a", lkH)}, InProgress, "", ""},
		{"the rework merged and approved: done", map[string]bus.BoardEntry{"t-1": mergedReq(100, lkH), "t-2": mergedReq(200, lkH2)},
			[]bus.Verdict{approveAt("t-step-a", lkH), approveAt("t-step-b", lkH2)}, Done, Approved, ""},
		{"the rework merged, approved only at the first head: not done", map[string]bus.BoardEntry{"t-1": mergedReq(100, lkH), "t-2": mergedReq(200, lkH2)},
			[]bus.Verdict{approveAt("t-step-a", lkH)}, InReview, NoVerdict, "not approved at its merged head bbbbbbb"},
		{"in review", map[string]bus.BoardEntry{"t-1": {State: "review", Request: &bus.RequestInfo{Provenance: "plan:t", CreatedAt: 100}}}, nil, InReview, "", ""},
	} {
		r := rowOf(linkedIn(c.board, c.vs...), Fact{})
		if r.State != c.state || r.Verdict != c.verdict || r.Reason != c.reason || r.Recorded {
			t.Errorf("%s: %s %q %q recorded %v, want %s %q %q", c.name, r.State, r.Verdict, r.Reason, r.Recorded, c.state, c.verdict, c.reason)
		}
	}
}

// A manual done stands, unless newer linked work shows the task unfinished
// (§A2): a request open, or sent after the fact, overrides it.
func TestDeriveLinkedManualDone(t *testing.T) {
	old := bus.BoardEntry{State: "done", Request: &bus.RequestInfo{Provenance: "plan:t", CreatedAt: 100, Commit: lkH}}
	r := rowOf(linkedIn(map[string]bus.BoardEntry{"t-1": old}), Fact{Done: 500})
	if r.State != Done || !r.Recorded {
		t.Fatalf("today's shape: done, recorded: %+v", r)
	}
	open := bus.BoardEntry{State: "accepted", Request: &bus.RequestInfo{Provenance: "plan:t", CreatedAt: 600}}
	r = rowOf(linkedIn(map[string]bus.BoardEntry{"t-1": old, "t-2": open}), Fact{Done: 500})
	if r.State != InProgress || r.Recorded || r.Reason != "recorded done overridden: newer work t-2 is open" {
		t.Fatalf("a newer rework open: %+v", r)
	}
	newer := mergedReq(600, lkH2)
	r = rowOf(linkedIn(map[string]bus.BoardEntry{"t-1": old, "t-2": newer}), Fact{Done: 500})
	if r.State != InReview || r.Recorded {
		t.Fatalf("newer work sent after the fact, not yet approved: %+v", r)
	}
	attached := linkedIn(map[string]bus.BoardEntry{})
	r = rowOf(attached, Fact{Done: 500, Attached: []bus.PlanAttachment{{Item: "pr:9", At: 700}}})
	if r.State == Done {
		t.Fatalf("a PR attached after the fact: %+v", r)
	}
}

// Eleven tasks, each with its --plan request merged and approved at its
// head: 11/11 done, with no fact recorded (§A2's example).
func TestDeriveElevenLinkedTasks(t *testing.T) {
	var f File
	board := map[string]bus.BoardEntry{}
	var vs []bus.Verdict
	for i := 1; i <= 11; i++ {
		id := fmt.Sprintf("task-%d", i)
		head := fmt.Sprintf("%040d", i)
		f.Tasks = append(f.Tasks, Task{ID: id, Title: id, Owner: "coder"})
		e := mergedReq(int64(i), head)
		e.Request.Provenance = "plan:" + id
		board[id+"-build"] = e
		vs = append(vs, approveAt(id+"-review", head))
	}
	in := linkedIn(board, vs...)
	done := 0
	for _, r := range Derive(f, in) {
		if r.State == Done && !r.Recorded {
			done++
		}
	}
	if done != 11 {
		t.Fatalf("%d/11 done", done)
	}
}

// The row's newest fact is its linked work's (reviewer-codex): an old done
// overridden by a request just sent is not quiet.
func TestDeriveLinkedLastFact(t *testing.T) {
	now := time.UnixMilli(10 * 24 * 3600 * 1000)
	old := now.Add(-5 * 24 * time.Hour).UnixMilli()
	recent := now.Add(-time.Minute).UnixMilli()
	board := map[string]bus.BoardEntry{
		"t-1": {State: "done", Request: &bus.RequestInfo{Provenance: "plan:t", CreatedAt: old - 10, Commit: lkH}},
		"t-2": {State: "accepted", Request: &bus.RequestInfo{Provenance: "plan:t", CreatedAt: recent, AcceptedAt: recent}},
	}
	r := rowOf(linkedIn(board), Fact{Done: old, At: old})
	if r.State != InProgress || r.LastFact != recent || Quiet(r, now) {
		t.Fatalf("a request just sent over an old done: %s last %d (want %d), quiet %v", r.State, r.LastFact, recent, Quiet(r, now))
	}
	// A verdict on the request's own subject and an attachment advance it too.
	board["t-2"] = bus.BoardEntry{State: "review", Request: &bus.RequestInfo{Provenance: "plan:t", CreatedAt: old}}
	in := linkedIn(board)
	in.Verdicts["t-2"] = []bus.Verdict{{ID: "1795000000001-0", Subject: "t-2", Decision: "approve", TS: recent}}
	if r = rowOf(in, Fact{}); r.LastFact != recent {
		t.Fatalf("a verdict: last %d, want %d", r.LastFact, recent)
	}
	if r = rowOf(linkedIn(map[string]bus.BoardEntry{}), Fact{Attached: []bus.PlanAttachment{{Item: "pr:3", At: recent}}}); r.LastFact != recent {
		t.Fatalf("an attachment: last %d, want %d", r.LastFact, recent)
	}
}
