package plan

import (
	"strings"
	"testing"

	"github.com/netbja/agent-bus-monitor/bus"
)

// kinds is a timeline as its kinds and who, for compact comparisons.
func kinds(evs []Event) string {
	var out []string
	for _, e := range evs {
		s := string(e.Kind)
		if e.Who != "" {
			s += "(" + e.Who + ")"
		}
		out = append(out, s)
	}
	return strings.Join(out, " ")
}

// TestTimeline (plan-lifecycle §B7, the mini timeline): a task's events from
// the facts derive already reads, oldest first, the wait on the person last.
func TestTimeline(t *testing.T) {
	const at = int64(1_800_000_000_000)
	task := Task{ID: "t", Title: "T", Owner: "coder"}
	t.Run("a request's life, oldest first", func(t *testing.T) {
		e := bus.BoardEntry{Owner: "coder", State: "review", Updated: (at + 3000) / 1000, Request: &bus.RequestInfo{
			Provenance: "plan:t", From: "master", Target: "coder", CreatedAt: at, AcceptedAt: at + 1000,
			Delivered: &bus.DeliveredLink{PR: 12, At: at + 5000}}}
		in := linkedIn(map[string]bus.BoardEntry{"t-impl": e},
			bus.Verdict{Subject: "t-impl", Reviewer: "foureyes", Decision: "reject", TS: at + 4000},
			bus.Verdict{Subject: "t-impl", Reviewer: "foureyes", Decision: "approve", TS: at + 6000})
		task := task
		task.Board = "t-impl"
		got := Timeline(Row{Task: task, State: InReview}, in)
		if want := "requested(master) accepted(coder) review(coder) rejected(foureyes) pr(coder) approved(foureyes)"; kinds(got) != want {
			t.Fatalf("got %q, want %q", kinds(got), want)
		}
		if got[0].At != at || got[len(got)-1].At != at+6000 {
			t.Fatalf("times: %+v", got)
		}
		if got[4].Text != "#12" {
			t.Fatalf("the PR event names its PR: %+v", got[4])
		}
	})
	t.Run("merged, then done", func(t *testing.T) {
		in := linkedIn(map[string]bus.BoardEntry{"t-impl": mergedReq(at, lkH)})
		got := Timeline(Row{Task: task, State: Done, DoneAt: at + 30}, in)
		if want := "requested merged done"; kinds(got) != want {
			t.Fatalf("got %q", kinds(got))
		}
		if last := got[len(got)-1]; last.Kind != EventDone || last.At != at+30 {
			t.Fatalf("done last: %+v", last)
		}
	})
	t.Run("the wait on the person is last, from the ask", func(t *testing.T) {
		in := linkedIn(map[string]bus.BoardEntry{})
		in.Asks = []bus.Ask{{ID: "a1", Task: "t", State: "open", CreatedAt: at + 100}}
		in.Verdicts["t"] = []bus.Verdict{{ID: "1-0", Subject: "t", Reviewer: "foureyes", Decision: "approve", TS: at + 900}}
		got := Timeline(Row{Task: task, State: Waiting, LastFact: at + 900}, in)
		last := got[len(got)-1]
		if last.Kind != EventWaiting || last.At != at+100 {
			t.Fatalf("the wait is last, from the ask's time: %+v", got)
		}
	})
	t.Run("the wait with no ask starts at the last fact", func(t *testing.T) {
		in := linkedIn(map[string]bus.BoardEntry{})
		got := Timeline(Row{Task: task, State: Waiting, LastFact: at + 7}, in)
		if len(got) != 1 || got[0].Kind != EventWaiting || got[0].At != at+7 {
			t.Fatalf("got %+v", got)
		}
	})
	t.Run("CI in words from the merge queue", func(t *testing.T) {
		in := linkedIn(map[string]bus.BoardEntry{})
		task := task
		task.Board = "t"
		in.Merge = map[string]bus.MergeItem{"t": {CI: "red", CIRed: []string{"test", "lint"}, ApprovedAt: at + 50}}
		got := Timeline(Row{Task: task, State: InReview}, in)
		if len(got) != 1 || got[0].Kind != EventCIRed || got[0].Text != "CI red: test, lint" || got[0].At != at+50 {
			t.Fatalf("got %+v", got)
		}
		in.Merge = map[string]bus.MergeItem{"t": {CI: "green", ApprovedAt: at + 50}}
		if got := Timeline(Row{Task: task, State: InReview}, in); len(got) != 1 || got[0].Kind != EventCIGreen || got[0].Text != "CI green" {
			t.Fatalf("got %+v", got)
		}
		in.Merge = map[string]bus.MergeItem{"t": {CI: "unread", ApprovedAt: at + 50}}
		if got := Timeline(Row{Task: task, State: InReview}, in); len(got) != 0 {
			t.Fatalf("CI not read is no event: %+v", got)
		}
	})
	t.Run("a PR linked by plan link, with no delivery", func(t *testing.T) {
		in := linkedIn(map[string]bus.BoardEntry{})
		in.Facts["t"] = Fact{PR: 7, Linked: at + 3}
		got := Timeline(Row{Task: task, State: InReview}, in)
		if len(got) != 1 || got[0].Kind != EventPR || got[0].Text != "#7" || got[0].At != at+3 {
			t.Fatalf("got %+v", got)
		}
	})
	t.Run("a delivered PR also linked by hand is one event", func(t *testing.T) {
		e := bus.BoardEntry{Owner: "coder", State: "working", Request: &bus.RequestInfo{Provenance: "plan:t", CreatedAt: at,
			Delivered: &bus.DeliveredLink{PR: 7, At: at + 5}}}
		in := linkedIn(map[string]bus.BoardEntry{"t-impl": e})
		in.Facts["t"] = Fact{PR: 7, Linked: at + 9}
		if got := kinds(Timeline(Row{Task: task, State: InReview}, in)); got != "requested pr(coder)" {
			t.Fatalf("got %q", got)
		}
	})
	t.Run("a tie in time goes by the spec's order of kinds", func(t *testing.T) {
		// Merged is added from the link before the PR linked by hand: at the
		// same time, the PR still comes first.
		in := linkedIn(map[string]bus.BoardEntry{"t-impl": mergedReq(at, lkH)})
		in.Facts["t"] = Fact{PR: 7, Linked: at + 20}
		if got := kinds(Timeline(Row{Task: task, State: InReview}, in)); got != "requested pr merged" {
			t.Fatalf("got %q", got)
		}
	})
	t.Run("none", func(t *testing.T) {
		if got := Timeline(Row{Task: task, State: Upcoming}, linkedIn(map[string]bus.BoardEntry{})); len(got) != 0 {
			t.Fatalf("got %+v", got)
		}
	})
}
