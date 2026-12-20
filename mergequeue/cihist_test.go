package mergequeue

import (
	"context"
	"strings"
	"testing"

	"github.com/netbja/agent-bus-monitor/bus"
)

// claude-bp §6: the CI loop's pass writes {p}:cihist, one entry per head
// whose checks finished, red or green, under the dispatch lease.

func TestCIPassWritesTheHistoryOfFinishedHeads(t *testing.T) {
	w := newCIWorld(t)
	w.authored(hA, "coder")
	w.authored(hB, "coder2")
	hE := strings.Repeat("1", 40)
	hF := strings.Repeat("2", 40)
	hG := strings.Repeat("3", 40)
	red := redPR(1, hA, failed("build"), passed("lint"), failed("test"))
	green := redPR(2, hB, passed("build"), passed("test"))
	run := redPR(3, hC, failed("build"), running("test")) // not finished: nothing
	cut := redPR(4, hD, failed("build"))                  // a cut rollup: unknown, nothing
	cut.ChecksCut = true
	draft := redPR(5, hE, failed("build")) // a draft: skipped, as by the loop
	draft.Draft = true
	none := redPR(6, hF) // no checks at all: nothing finished
	unowned := redPR(7, hG, passed("build"))
	prs := []PR{red, green, run, cut, draft, none, unowned}
	w.pass(prs...)
	w.pass(prs...) // the same pass again: one entry per head

	got, err := w.b.CIHist(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 3 {
		t.Fatalf("history = %+v, want exactly 3 entries (red, green, unowned)", got)
	}
	by := map[string]bus.CIHistEntry{}
	for _, e := range got {
		by[e.Head] = e
	}
	if e := by[hA]; e.PR != 1 || e.Author != "coder" || !e.Red || strings.Join(e.Failing, ",") != "build,test" {
		t.Fatalf("red entry = %+v", e)
	}
	if e := by[hB]; e.PR != 2 || e.Author != "coder2" || e.Red || len(e.Failing) != 0 {
		t.Fatalf("green entry = %+v", e)
	}
	if e := by[hG]; e.PR != 7 || e.Author != "master" || e.Red {
		t.Fatalf("an unowned head is master's (CIOwner): %+v", e)
	}
}

// A history that cannot be written is named in the pass's reason, never a
// lost lease, and the loop's hand-offs still go.
func TestCIPassNamesAHistoryWriteFailure(t *testing.T) {
	w := newCIWorld(t)
	w.authored(hA, "coder")
	if err := w.r.Set(context.Background(), bus.CIHistKey(w.b.Project()), "not a hash", 0).Err(); err != nil {
		t.Fatal(err)
	}
	reason := w.pass(redPR(1, hA, failed("build")))
	if !strings.Contains(reason, "ci: history not written") {
		t.Fatalf("reason = %q, want the history's failure named", reason)
	}
	if len(w.cmds()) != 2 {
		t.Fatalf("hand-off and master's copy = %d entries, want 2", len(w.cmds()))
	}
}
