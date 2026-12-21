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

// The entry keeps within the record's bounds, so one odd rollup never
// refuses the pass's whole batch: an unnamed status is named, a name given
// twice once, at most 20 names of at most 200 runes.
func TestCIHistEntryBounds(t *testing.T) {
	var fs []Check
	fs = append(fs, failed(""), failed("test"), failed("test"), failed(strings.Repeat("é", 250)))
	for i := 0; i < 30; i++ {
		fs = append(fs, failed("c"+strings.Repeat("x", i)))
	}
	e := histEntry(PR{Number: 3, Head: hA}, "coder", fs)
	if len(e.Failing) != 20 || e.Failing[0] != "(unnamed)" || e.Failing[1] != "test" || e.Failing[2] != strings.Repeat("é", 200) || !e.Red {
		t.Fatalf("entry = %d names %q", len(e.Failing), e.Failing[:3])
	}
	if g := histEntry(PR{Number: 3, Head: hA}, "coder", nil); g.Red || len(g.Failing) != 0 {
		t.Fatalf("green entry = %+v", g)
	}
}

// foureyes r1 F1: a check name with a control character (a tab in a status
// context or a job name) is mapped to a space, so it never refuses the
// pass's batch: the odd PR and the good one are both written.
func TestCIHistOddNameNeverRefusesTheBatch(t *testing.T) {
	w := newCIWorld(t)
	w.authored(hA, "coder")
	w.authored(hB, "coder2")
	e := histEntry(PR{Number: 2, Head: hB}, "coder2", []Check{failed("build\tlinux\n\x7f")})
	if len(e.Failing) != 1 || e.Failing[0] != "build linux" {
		t.Fatalf("mapped name = %q, want %q", e.Failing, "build linux")
	}
	w.pass(redPR(1, hA, failed("lint")), redPR(2, hB, Check{Name: "build\tlinux", Failed: true}))
	got, err := w.b.CIHist(context.Background())
	if err != nil || len(got) != 2 {
		t.Fatalf("history = %+v, %v; want both PRs written", got, err)
	}
}
