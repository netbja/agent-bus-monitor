package main

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/internal/finedraw"
)

// board-plan-chat-r3 §3 C13, §3.1, §5 "PR 5": a tracked card's 8 steps,
// each read from one field, never inferred from another.

const progHead = "0123456789abcdef0123456789abcdef01234567"

// progTask is an accepted request of coder's, edited by edit.
func progTask(s *snapshot, task string, edit func(q *bus.RequestInfo, e *bus.BoardEntry)) {
	at := shellNow.Add(-2 * time.Hour)
	e := bus.BoardEntry{Owner: "coder", State: "accepted", Updated: at.Unix(),
		Request: &bus.RequestInfo{ID: msID(at), From: "master", Target: "coder", CreatedAt: at.UnixMilli(), AcceptedAt: at.UnixMilli()}}
	if edit != nil {
		edit(e.Request, &e)
	}
	s.board[task] = e
}

// stepsShown are the inspector's step lines for key: step → its mark, read
// from the drawn pane (one step a line, its mark before it).
func stepsShown(t *testing.T, m Model, key string) map[string]string {
	t.Helper()
	if !m.selectCardKey(key) {
		t.Fatalf("no card %s:\n%s", key, m.grid().plain())
	}
	out := map[string]string{}
	for _, l := range lineTexts(m.boardPane(60, 58)) {
		s := strings.TrimSpace(strings.Trim(strings.TrimSpace(l), "│"))
		s = strings.TrimSpace(strings.TrimPrefix(s, GlyphCardFocus))
		for _, st := range progressSteps {
			for _, mk := range []string{stepGlyph[stepYes], stepGlyph[stepNone], stepGlyph[stepUnknown], stepGlyph[stepRed]} {
				if s == mk+" "+st {
					if _, seen := out[st]; !seen {
						out[st] = mk
					}
				}
			}
		}
	}
	return out
}

// wantSteps checks every step's mark: those not in want read ·.
func wantSteps(t *testing.T, got map[string]string, want map[string]stepMark) {
	t.Helper()
	for _, st := range progressSteps {
		w, ok := want[st]
		if !ok {
			w = stepNone
		}
		if got[st] != stepGlyph[w] {
			t.Errorf("step %q: %q, want %q (all %v)", st, got[st], stepGlyph[w], got)
		}
	}
}

func TestProgressEachStepFromItsOwnFact(t *testing.T) {
	ledger := func(s *snapshot, task string, reviewers ...string) {
		if s.planState.ledger == nil {
			s.planState.ledger = map[string][]bus.Verdict{}
		}
		for i, r := range reviewers {
			s.planState.ledger[task] = append(s.planState.ledger[task], bus.Verdict{ID: msID(shellNow.Add(time.Duration(i-9) * time.Minute)),
				Subject: task, Author: "coder", Reviewer: r, Decision: "approve", Head: progHead})
		}
		s.planState.in.VerdictsOK = true // read with no plan loaded (the step reads the ledger alone)
	}
	cases := []struct {
		name string
		edit func(s *snapshot)
		want map[string]stepMark
	}{
		{"accepted", func(s *snapshot) { progTask(s, "p-accepted", nil) },
			map[string]stepMark{"accepted": stepYes, "CI green": stepUnknown}},
		{"branch", func(s *snapshot) {
			progTask(s, "p-branch", func(q *bus.RequestInfo, _ *bus.BoardEntry) { q.Branch = "coder/p-branch" })
		}, map[string]stepMark{"accepted": stepYes, "branch": stepYes, "CI green": stepUnknown}},
		{"branch-of-the-entry", func(s *snapshot) {
			progTask(s, "p-ebranch", func(_ *bus.RequestInfo, e *bus.BoardEntry) { e.Branch = "coder/p-ebranch" })
		}, map[string]stepMark{"accepted": stepYes, "branch": stepYes, "CI green": stepUnknown}},
		{"branch-declared-at-the-accept", func(s *snapshot) {
			progTask(s, "p-wbranch", func(q *bus.RequestInfo, _ *bus.BoardEntry) { q.WorkBranch = "coder/p-wbranch" })
		}, map[string]stepMark{"accepted": stepYes, "branch": stepYes, "CI green": stepUnknown}},
		{"commits", func(s *snapshot) {
			progTask(s, "p-commits", func(q *bus.RequestInfo, _ *bus.BoardEntry) { q.Commit = progHead })
		}, map[string]stepMark{"accepted": stepYes, "commits": stepYes, "CI green": stepUnknown}},
		{"pr-opened", func(s *snapshot) {
			progTask(s, "p-pr", func(q *bus.RequestInfo, _ *bus.BoardEntry) { q.Branch = "coder/p-pr" })
			s.mergeQ.Items = append(s.mergeQ.Items, bus.MergeItem{Number: 12, Branch: "coder/p-pr", Head: progHead, Subjects: []string{"p-pr"}})
		}, map[string]stepMark{"accepted": stepYes, "branch": stepYes, "PR opened": stepYes, "CI green": stepUnknown}},
		{"pr-git-fallback", func(s *snapshot) {
			progTask(s, "p-git", func(q *bus.RequestInfo, _ *bus.BoardEntry) { q.Branch = "coder/p-git" })
			s.mergeQ.Items = append(s.mergeQ.Items, bus.MergeItem{Number: 0, Branch: "coder/p-git", Head: progHead, Subjects: []string{"p-git"}})
		}, map[string]stepMark{"accepted": stepYes, "branch": stepYes, "PR opened": stepUnknown, "CI green": stepUnknown}},
		{"ci-green-from-history", func(s *snapshot) {
			progTask(s, "p-ci", func(q *bus.RequestInfo, _ *bus.BoardEntry) { q.Commit = progHead })
			s.ciHist = map[string]bus.CIHistEntry{progHead: {Head: progHead, PR: 12, Author: "coder", Result: "green"}}
		}, map[string]stepMark{"accepted": stepYes, "commits": stepYes, "CI green": stepYes}},
		{"ci-from-the-merge-item", func(s *snapshot) {
			progTask(s, "p-ciq", func(q *bus.RequestInfo, _ *bus.BoardEntry) { q.Branch = "coder/p-ciq" })
			s.mergeQ.Items = append(s.mergeQ.Items, bus.MergeItem{Number: 13, Branch: "coder/p-ciq", Head: progHead, Subjects: []string{"p-ciq"}, CI: "red"})
		}, map[string]stepMark{"accepted": stepYes, "branch": stepYes, "PR opened": stepYes, "CI green": stepRed}},
		{"review", func(s *snapshot) {
			progTask(s, "p-review", nil)
			s.agents["foureyes"].gates = map[string]string{msID(shellNow.Add(-time.Minute)): bus.FormatGateMeta("coder", "p-review", "review p-review at "+progHead[:8])}
		}, map[string]stepMark{"accepted": stepYes, "review": stepYes, "CI green": stepUnknown}},
		{"approved", func(s *snapshot) {
			progTask(s, "p-approved", func(q *bus.RequestInfo, _ *bus.BoardEntry) { q.Commit = progHead })
			ledger(s, "p-approved", "foureyes", "reviewer-codex")
		}, map[string]stepMark{"accepted": stepYes, "commits": stepYes, "review": stepYes, "approved": stepYes, "CI green": stepUnknown}},
		{"one-approval-of-two", func(s *snapshot) {
			progTask(s, "p-half", func(q *bus.RequestInfo, _ *bus.BoardEntry) { q.Commit = progHead })
			ledger(s, "p-half", "foureyes")
		}, map[string]stepMark{"accepted": stepYes, "commits": stepYes, "review": stepYes, "CI green": stepUnknown}},
		{"merged", func(s *snapshot) {
			progTask(s, "p-merged", func(q *bus.RequestInfo, _ *bus.BoardEntry) {
				q.ClosedOnMerge = &bus.MergeClose{Head: progHead, Base: "dev"}
			})
		}, map[string]stepMark{"accepted": stepYes, "merged": stepYes, "CI green": stepUnknown}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			m, _ := selKeyShell(t, c.edit)
			key := ""
			for k := range m.snap.board {
				if strings.HasPrefix(k, "p-") {
					key = "task:" + k
				}
			}
			wantSteps(t, stepsShown(t, m, key), c.want)
		})
	}
}

// A task closed done with no merge record: merged ?, never ✓ nor ·; a red
// history entry for its head decides CI alone.
func TestProgressDoneAndRedHistory(t *testing.T) {
	m, _ := selKeyShell(t, func(s *snapshot) {
		progTask(s, "p-done", func(q *bus.RequestInfo, e *bus.BoardEntry) { e.State = "done" })
		progTask(s, "p-red", func(q *bus.RequestInfo, _ *bus.BoardEntry) {
			q.Commit, q.ClosedOnMerge = progHead, &bus.MergeClose{Head: progHead, Base: "dev"}
		})
		s.ciHist = map[string]bus.CIHistEntry{progHead: {Head: progHead, PR: 12, Author: "coder", Result: "red", Red: true, Failing: []string{"test"}}}
	})
	m = keys(t, m, 'd') // Done shows on d
	if got := stepsShown(t, m, "task:p-done"); got["merged"] != stepGlyph[stepUnknown] {
		t.Errorf("done with no merge record: merged %q, want ?", got["merged"])
	}
	if got := stepsShown(t, m, "task:p-red"); got["CI green"] != stepGlyph[stepRed] || got["merged"] != stepGlyph[stepYes] {
		t.Errorf("red history at the head: CI %q merged %q, want ✗ and ✓", got["CI green"], got["merged"])
	}
}

// An In progress card's second line: owner, the 8-cell bar filled to the
// last ✓, the next step's name; ASCII without UTF-8. A card with no request
// keeps its words.
func TestProgressBarOnTheCard(t *testing.T) {
	edit := func(s *snapshot) {
		progTask(s, "p-bar", func(q *bus.RequestInfo, _ *bus.BoardEntry) { q.Branch, q.Commit = "coder/p-bar", progHead })
	}
	m, _ := selKeyShell(t, edit)
	want := "coder " + GlyphNone + " " + strings.Repeat(GlyphProgFull, 3) + strings.Repeat(GlyphProgEmpty, 5) + " PR opened"
	if !strings.Contains(m.grid().plain(), want) {
		t.Errorf("no %q on the card:\n%s", want, m.grid().plain())
	}
	withRendering(t, finedraw.ModeASCII)
	m, _ = selKeyShell(t, edit)
	if want := "coder " + GlyphNone + " ###----- PR opened"; !strings.Contains(m.grid().plain(), want) {
		t.Errorf("ASCII: no %q on the card", want)
	}
}

// The branch declared at the accept is the card's branch step too: no review asked yet.
func TestProgressBarOfADeclaredBranch(t *testing.T) {
	m, _ := selKeyShell(t, func(s *snapshot) {
		progTask(s, "p-bar", func(q *bus.RequestInfo, _ *bus.BoardEntry) { q.WorkBranch = "coder/p-bar" })
	})
	if want := "coder " + GlyphNone + " " + strings.Repeat(GlyphProgFull, 2) + strings.Repeat(GlyphProgEmpty, 6) + " commits"; !strings.Contains(m.grid().plain(), want) {
		t.Errorf("no %q on the card:\n%s", want, m.grid().plain())
	}
}

// The bar stands still (dev-review §A.1 rule 6): a working card's bar drawn
// with animations on arms no frame, and its cells are the same a second later.
func TestProgressBarStandsStill(t *testing.T) {
	withPalette(t, "dark", false, 1<<24)
	edit := func(s *snapshot) {
		progTask(s, "p-still", func(q *bus.RequestInfo, _ *bus.BoardEntry) { q.Branch = "coder/p-still" })
	}
	m, poll := selKeyShell(t, edit)
	m.cfg.settings.Animations = true
	m = poll(m, edit)
	clock := shellNow
	m.motion.clock = func() time.Time { return clock }
	before := barInks(t, m, "task:p-still")
	if m.motion.alive(clock) || m.motion.cmd(clock, motionFrame) != nil {
		t.Error("a frame is armed with no card moving")
	}
	for range 10 {
		clock = clock.Add(110 * time.Millisecond)
		if now := barInks(t, m, "task:p-still"); !slices.Equal(now, before) {
			t.Fatalf("the bar changed at %v: %v, was %v", clock.Sub(shellNow), now, before)
		}
	}
}

// barInks are the colours of key's bar cells as drawn, each "glyph role ink".
func barInks(t *testing.T, m Model, key string) []string {
	t.Helper()
	g := m.grid()
	c := v3CardOf(t, m, g, key)
	var out []string
	for x := c.hx; x < c.hx+c.cv.w; x++ {
		cell := g.at(x, c.y(1))
		if cell.text == GlyphProgFull || cell.text == GlyphProgEmpty {
			out = append(out, fmt.Sprint(cell.text, " ", cell.st.Role, " ", cell.st.Ink))
		}
	}
	if len(out) != 8 {
		t.Fatalf("%s's bar has %d cells: %v", key, len(out), out)
	}
	return out
}

// The bar's shades (dev-review §A.1 rule 6): from the first step's light green
// to "merged"'s dark one, each filled cell its step's shade however far the
// bar is filled; one green below 256 colours, none without colour.
func TestProgressBarShades(t *testing.T) {
	full := cardProgress{stepYes, stepYes, stepYes, stepYes, stepYes, stepYes, stepYes, stepYes}
	cells := func(l Line) (out []Seg) {
		for _, s := range l {
			for _, r := range s.Text {
				c := s
				c.Text = string(r)
				out = append(out, c)
			}
		}
		return out
	}
	for _, name := range []string{"dark", "light"} {
		withPalette(t, name, false, 1<<24)
		all := cells(stepsBar(full))
		for i := range all {
			if all[i].Ink == colorDefault {
				t.Fatalf("%s: cell %d has no shade", name, i+1)
			}
			if i > 0 && luminance(all[i].Ink) >= luminance(all[i-1].Ink) {
				t.Errorf("%s: cell %d is not darker than cell %d", name, i+1, i)
			}
			for where, bg := range map[string]Color{"the background": map[string]Color{"dark": getColor("#0D1117"), "light": lightBG}[name], "the selection": th.selection} {
				if got := contrast(all[i].Ink, bg); got < 3 {
					t.Errorf("%s: cell %d on %s: contrast %.2f, want 3", name, i+1, where, got)
				}
			}
		}
		for n := range len(full) {
			var p cardProgress
			for i := range n {
				p[i] = stepYes
			}
			for i, c := range cells(stepsBar(p)) {
				switch {
				case i < n && c.Ink != all[i].Ink:
					t.Errorf("%s: %d filled, cell %d is not its step's shade", name, n, i+1)
				case i >= n && (c.Ink != colorDefault || c.Role != RoleDim || c.Text != GlyphProgEmpty):
					t.Errorf("%s: %d filled, empty cell %d is %+v", name, n, i+1, c)
				}
			}
		}
	}
	for _, c := range []struct {
		name    string
		noColor bool
		colors  int
	}{{"16 colours", false, 16}, {"no colour", true, 1 << 24}} {
		withPalette(t, "dark", c.noColor, c.colors)
		for i, s := range cells(stepsBar(full)) {
			if s.Ink != colorDefault || s.Role != RoleOK {
				t.Errorf("%s: cell %d is %+v, want OK's own colour", c.name, i+1, s)
			}
		}
	}
}

// With no plan loaded the ledger is still kept and read on: its verdicts
// add up, VerdictsOK holds once caught up and stays through a later tick
// (board-plan-chat-r3 §3.1: approved reads the ledger alone).
func TestLedgerFoldsWithoutAPlan(t *testing.T) {
	var p planState
	v := bus.Verdict{ID: "5-0", Subject: "t", Author: "coder", Reviewer: "foureyes", Decision: "approve", Head: progHead}
	p.fold(planReads{polled: true, verdicts: []bus.Verdict{v}, caughtUp: true}, nil, nil, nil, nil)
	if len(p.ledger["t"]) != 1 || !p.in.VerdictsOK || p.cursor != "5-0" || p.loaded {
		t.Fatalf("no plan: ledger %v ok %v cursor %q loaded %v", p.ledger, p.in.VerdictsOK, p.cursor, p.loaded)
	}
	p.fold(planReads{polled: true}, nil, nil, nil, nil) // a later tick: nothing new, not caught up again
	if len(p.ledger["t"]) != 1 || !p.in.VerdictsOK {
		t.Fatalf("a later tick lost the ledger: %v ok %v", p.ledger, p.in.VerdictsOK)
	}
}

// The view reads the ledger as caught up only through takeSnapshot: the
// poller's VerdictsOK reaches the snapshot, with or without a plan, and the
// approved step follows it (board-plan-chat-r3 §3.1).
func TestSnapshotCarriesTheLedgerCaughtUp(t *testing.T) {
	st := newPlanShared()
	v := func(r string) bus.Verdict {
		return bus.Verdict{ID: msID(shellNow.Add(-time.Minute)), Subject: "p-snap", Author: "coder", Reviewer: r, Decision: "approve", Head: progHead}
	}
	st.plan.fold(planReads{polled: true, verdicts: []bus.Verdict{v("foureyes"), v("reviewer-codex")}, caughtUp: true}, nil, nil, nil, nil)
	s := takeSnapshot(st, shellNow)
	if !s.planState.in.VerdictsOK || len(s.planState.ledger["p-snap"]) != 2 {
		t.Fatalf("the snapshot: VerdictsOK %v, ledger %v", s.planState.in.VerdictsOK, s.planState.ledger)
	}
	m, _ := selKeyShell(t, func(sn *snapshot) {
		progTask(sn, "p-snap", func(q *bus.RequestInfo, _ *bus.BoardEntry) { q.Commit = progHead })
		sn.planState = s.planState
	})
	if got := stepsShown(t, m, "task:p-snap"); got["approved"] != stepGlyph[stepYes] {
		t.Errorf("approved %q through the snapshot, want ✓ (%v)", got["approved"], got)
	}
}

// A recorded commit may be short (request done --commit takes 7-64 hex) while
// {p}:cihist is keyed by full heads: the head is the item's, else the merge
// record's, else the commit, found by prefix when short, one match only
// (foureyes r1 F1).
func TestProgressCIOfAShortCommit(t *testing.T) {
	other := "0123456789abcdef" + strings.Repeat("f", 24) // shares progHead's first 16 digits
	cases := []struct {
		name string
		edit func(q *bus.RequestInfo)
		hist map[string]bus.CIHistEntry
		want stepMark
	}{
		{"short-red-merged", func(q *bus.RequestInfo) {
			q.Commit, q.ClosedOnMerge = progHead[:8], &bus.MergeClose{Head: progHead, Base: "dev"}
		}, map[string]bus.CIHistEntry{progHead: {Head: progHead, Result: "red", Red: true}}, stepRed},
		{"short-red-not-merged", func(q *bus.RequestInfo) { q.Commit = progHead[:8] },
			map[string]bus.CIHistEntry{progHead: {Head: progHead, Result: "red", Red: true}}, stepRed},
		{"short-green", func(q *bus.RequestInfo) { q.Commit = progHead[:10] },
			map[string]bus.CIHistEntry{progHead: {Head: progHead, Result: "green"}}, stepYes},
		{"merged-no-commit", func(q *bus.RequestInfo) { q.ClosedOnMerge = &bus.MergeClose{Head: progHead, Base: "dev"} },
			map[string]bus.CIHistEntry{progHead: {Head: progHead, Result: "red", Red: true}}, stepRed},
		{"short-two-heads", func(q *bus.RequestInfo) { q.Commit = progHead[:8] },
			map[string]bus.CIHistEntry{progHead: {Head: progHead, Result: "green"}, other: {Head: other, Result: "red", Red: true}}, stepUnknown},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			m, _ := selKeyShell(t, func(s *snapshot) {
				progTask(s, "p-short", func(q *bus.RequestInfo, _ *bus.BoardEntry) { c.edit(q) })
				s.ciHist = c.hist
			})
			if got := stepsShown(t, m, "task:p-short"); got["CI green"] != stepGlyph[c.want] {
				t.Errorf("CI %q, want %q", got["CI green"], stepGlyph[c.want])
			}
		})
	}
}
