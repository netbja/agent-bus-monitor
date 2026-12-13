package main

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/plan"
)

// board-plan-refinements §6.2 and plan-lifecycle r7 step 7 (PR D): the
// Plan matrix's model: planStage, stable steps, the graph, Impact, counts.

// pmTask is a plan task of group g waiting for after, in file order.
func pmTask(id, g string, after ...string) plan.Task {
	return plan.Task{ID: id, Title: "t " + id, Owner: "coder", Group: g, After: after}
}

// pmPlan is a loaded plan of tasks, each row upcoming and waiting on its
// After entries that are not done; done names the done ones.
func pmPlan(groups []plan.Group, tasks []plan.Task, done ...string) planState {
	p := planState{loaded: true, file: plan.File{Groups: groups, Tasks: tasks}}
	p.in.Board, p.in.Facts = map[string]bus.BoardEntry{}, map[string]plan.Fact{}
	for _, t := range tasks {
		r := plan.Row{Task: t, State: plan.Upcoming}
		if slices.Contains(done, t.ID) {
			r.State = plan.Done
		}
		for _, a := range t.After {
			if !slices.Contains(done, a) {
				r.WaitingOn = append(r.WaitingOn, a)
			}
		}
		p.rows = append(p.rows, r)
	}
	return p
}

// pmBoard is the board of in with p as its plan, and p's board entries
// mirroring in's requests (plan.Links reads them).
func pmBoard(in nowInput, p *planState) boardModel {
	for _, r := range in.requests {
		if _, ok := p.in.Board[r.Task]; !ok {
			p.in.Board[r.Task] = bus.BoardEntry{Owner: r.Owner, State: r.State}
		}
	}
	in.plan = *p
	return boardFor(in, false)
}

func pmRow(p planState, id string) plan.Row {
	for _, r := range p.rows {
		if r.Task.ID == id {
			return r
		}
	}
	panic("no row " + id)
}

// TestPlanStageTable is r7 §B10.5's table, amended by §6.1: For you is an
// overlay on a workflow stage, never a stage.
func TestPlanStageTable(t *testing.T) {
	now := shellNow
	ago := func(d time.Duration) time.Time { return now.Add(-d) }
	head := func(c string) string { return c + strings.Repeat("0", 39) }
	cases := []struct {
		name   string
		build  func(in *nowInput, p *planState)
		state  plan.State
		wait   []string
		want   planStageOf
		forYou bool
	}{
		{"a request accepted is working", func(in *nowInput, p *planState) {
			in.requests = []request{tracked("x", "accepted", "coder", ago(time.Hour))}
			in.requests[0].Accepted = ago(time.Minute)
		}, plan.InProgress, nil, stageWorking, false},
		{"a request in review", func(in *nowInput, p *planState) {
			in.requests = []request{tracked("x", "review", "coder", ago(time.Hour))}
			in.agents["foureyes"].gates = map[string]string{msID(ago(time.Minute)): bus.FormatGateMeta("coder", "x", "review")}
		}, plan.InReview, nil, stageReview, false},
		{"a request blocked", func(in *nowInput, p *planState) {
			in.requests = []request{tracked("x", "blocked", "coder", ago(time.Hour))}
		}, plan.InProgress, nil, stageBlocked, false},
		{"an approved PR not mergeable (rebase pending) is merge", func(in *nowInput, p *planState) {
			in.requests = []request{tracked("x", "review", "coder", ago(time.Hour))}
			in.merge = bus.MergeQueueRecord{Items: []bus.MergeItem{{Head: head("a"), Subjects: []string{"x"}, Reasons: []string{"rebase pending"}}}}
		}, plan.InReview, nil, stageMerge, false},
		{"a mergeable approved PR is merge, with the For you overlay", func(in *nowInput, p *planState) {
			in.requests = []request{tracked("x", "review", "coder", ago(time.Hour))}
			in.merge = bus.MergeQueueRecord{Items: []bus.MergeItem{{Head: head("b"), Subjects: []string{"x"}, Mergeable: true}}}
		}, plan.InReview, nil, stageMerge, true},
		{"an open ask on a working task: working, with the overlay", func(in *nowInput, p *planState) {
			in.requests = []request{tracked("x", "accepted", "coder", ago(time.Hour))}
			in.requests[0].Accepted = ago(time.Minute)
			in.asks = []bus.Ask{{ID: "a1", From: "master", Title: "go?", Task: "x", State: "open", Questions: []bus.AskQuestionState{{}}}}
		}, plan.InProgress, nil, stageWorking, true},
		{"a board-done request is merged", func(in *nowInput, p *planState) {
			in.requests = []request{tracked("x", "done", "coder", ago(time.Hour))}
		}, plan.Done, nil, stageMerged, false},
		{"a request done on the board, the plan row free: merged", func(in *nowInput, p *planState) {
			in.requests = []request{tracked("x", "done", "coder", ago(time.Hour))}
		}, plan.Upcoming, nil, stageMerged, false},
		{"a queued request: from the plan row, waits", func(in *nowInput, p *planState) {
			in.requests = []request{tracked("x", "requested", "coder", ago(time.Minute))}
		}, plan.Upcoming, []string{"w"}, stageWaits, false},
		{"no row, plan done: merged", func(in *nowInput, p *planState) {}, plan.Done, nil, stageMerged, false},
		{"no row, no open dependency: ready", func(in *nowInput, p *planState) {}, plan.Upcoming, nil, stageReady, false},
		{"no row, an open dependency: waits", func(in *nowInput, p *planState) {}, plan.Upcoming, []string{"w"}, stageWaits, false},
		{"the person's task to decide: ready, with the overlay", func(in *nowInput, p *planState) {
			p.rows[0].Task.Owner = plan.Person
		}, plan.Waiting, nil, stageReady, true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			in := nowIn(now)
			p := pmPlan(nil, []plan.Task{{ID: "x", Title: "t x", Owner: "coder", Board: "x"}, {ID: "w", Title: "t w", Owner: "coder"}})
			p.rows[0].State, p.rows[0].WaitingOn = c.state, c.wait
			c.build(&in, &p)
			b := pmBoard(in, &p)
			got := planStage(p.rows[0], p, boardCardsOf(b))
			if got.Stage != c.want {
				t.Fatalf("stage %v, want %v", got.Stage, c.want)
			}
			if (len(got.Attn) > 0) != c.forYou {
				t.Errorf("For you overlay %v (%d items), want %v", len(got.Attn) > 0, len(got.Attn), c.forYou)
			}
		})
	}
}

// Across a task's rows the most urgent placement wins (§B10.5): a Done
// row beside a Queued one reads from the plan row; a done request beside an
// in-review plan record reads review (the v0.37 case).
func TestPlanStageAcrossRows(t *testing.T) {
	now := shellNow
	t.Run("a done row beside a queued one reads waits", func(t *testing.T) {
		in := nowIn(now)
		p := pmPlan(nil, []plan.Task{{ID: "x", Title: "t x", Owner: "coder"}, {ID: "w", Title: "t w", Owner: "coder"}})
		p.rows[0].WaitingOn = []string{"w"}
		in.requests = []request{tracked("old", "done", "coder", now.Add(-2*time.Hour)), tracked("new", "requested", "coder", now.Add(-time.Minute))}
		p.in.Board["old"] = bus.BoardEntry{Owner: "coder", State: "done", Request: &bus.RequestInfo{Provenance: "plan:x", CreatedAt: 1}}
		p.in.Board["new"] = bus.BoardEntry{Owner: "coder", State: "requested", Request: &bus.RequestInfo{Provenance: "plan:x", CreatedAt: 2}}
		b := pmBoard(in, &p)
		if got := planStage(p.rows[0], p, boardCardsOf(b)).Stage; got != stageWaits {
			t.Fatalf("stage %v, want waits", got)
		}
	})
	t.Run("a done request beside an in-review plan record reads review", func(t *testing.T) {
		in := nowIn(now)
		p := pmPlan(nil, []plan.Task{{ID: "x", Title: "t x", Owner: "coder", Board: "x"}})
		p.rows[0].State = plan.InReview
		in.requests = []request{tracked("x", "done", "coder", now.Add(-time.Hour))}
		b := pmBoard(in, &p)
		if got := planStage(p.rows[0], p, boardCardsOf(b)).Stage; got != stageReview {
			t.Fatalf("stage %v, want review", got)
		}
	})
	t.Run("a --plan request under another name gives its stage", func(t *testing.T) {
		in := nowIn(now)
		p := pmPlan(nil, []plan.Task{{ID: "x", Title: "t x", Owner: "coder"}})
		in.requests = []request{tracked("other-name", "blocked", "coder", now.Add(-time.Hour))}
		p.in.Board["other-name"] = bus.BoardEntry{Owner: "coder", State: "blocked", Request: &bus.RequestInfo{Provenance: "plan:x"}}
		b := pmBoard(in, &p)
		if got := planStage(p.rows[0], p, boardCardsOf(b)).Stage; got != stageBlocked {
			t.Fatalf("stage %v, want blocked", got)
		}
	})
	t.Run("its own row beside a --plan request: the most urgent of both", func(t *testing.T) {
		in := nowIn(now)
		p := pmPlan(nil, []plan.Task{{ID: "x", Title: "t x", Owner: "coder", Board: "x"}})
		p.rows[0].State = plan.InReview
		in.requests = []request{tracked("x", "review", "coder", now.Add(-time.Hour)), tracked("again", "requested", "coder", now.Add(-time.Minute))}
		in.agents["foureyes"].gates = map[string]string{msID(now.Add(-time.Minute)): bus.FormatGateMeta("coder", "x", "review")}
		p.in.Board["again"] = bus.BoardEntry{Owner: "coder", State: "requested", Request: &bus.RequestInfo{Provenance: "plan:x"}}
		b := pmBoard(in, &p)
		if got := planStage(p.rows[0], p, boardCardsOf(b)).Stage; got != stageReview {
			t.Fatalf("stage %v, want review: task:x holds the review", got)
		}
	})
	t.Run("a plan row done beside a queued --plan request reads merged", func(t *testing.T) {
		in := nowIn(now)
		p := pmPlan(nil, []plan.Task{{ID: "x", Title: "t x", Owner: "coder"}}, "x")
		in.requests = []request{tracked("again", "requested", "coder", now.Add(-time.Minute))}
		p.in.Board["again"] = bus.BoardEntry{Owner: "coder", State: "requested", Request: &bus.RequestInfo{Provenance: "plan:x"}}
		b := pmBoard(in, &p)
		if got := planStage(p.rows[0], p, boardCardsOf(b)).Stage; got != stageMerged {
			t.Fatalf("stage %v, want merged", got)
		}
	})
	t.Run("a link to its own row counts its items once", func(t *testing.T) {
		in := nowIn(now)
		p := pmPlan(nil, []plan.Task{{ID: "x", Title: "t x", Owner: "coder", Board: "x"}})
		p.rows[0].State = plan.InProgress
		in.requests = []request{tracked("x", "accepted", "coder", now.Add(-time.Hour))}
		in.requests[0].Accepted = now.Add(-time.Minute)
		in.asks = []bus.Ask{{ID: "a1", From: "master", Title: "go?", Task: "x", State: "open", Questions: []bus.AskQuestionState{{}}}}
		b := pmBoard(in, &p)
		if got := planStage(p.rows[0], p, boardCardsOf(b)).Attn; len(got) != 1 {
			t.Fatalf("%d items, want 1 (task:x found by its board field and by plan.Links)", len(got))
		}
	})
	t.Run("an unlinked request names nothing", func(t *testing.T) {
		in := nowIn(now)
		p := pmPlan(nil, []plan.Task{{ID: "x", Title: "t x", Owner: "coder"}})
		in.requests = []request{tracked("unrelated", "blocked", "coder", now.Add(-time.Hour))}
		b := pmBoard(in, &p)
		if got := planStage(p.rows[0], p, boardCardsOf(b)).Stage; got != stageReady {
			t.Fatalf("stage %v, want ready", got)
		}
	})
}

// p3 is §6.2's test P3 in one group g: 3 → 5, 6, 7; 7 → 9; 5 → 9; and a
// cross-group task o1 of group o waiting on 9.
func p3() planState {
	return pmPlan([]plan.Group{{ID: "g", Title: "G"}, {ID: "o", Title: "O"}}, []plan.Task{
		pmTask("t1", "g"), pmTask("t2", "g"), pmTask("t3", "g"), pmTask("t4", "g"),
		pmTask("t5", "g", "t3"), pmTask("t6", "g", "t3"), pmTask("t7", "g", "t3"), pmTask("t8", "g"),
		pmTask("t9", "g", "t5", "t7"), pmTask("o1", "o", "t9"),
	})
}

func pmMatrix(t *testing.T, p planState) planMatrix {
	t.Helper()
	return planMatrixOf(p, boardCardsOf(pmBoard(nowIn(shellNow), &p)))
}

// TestPlanMatrixP3: Impact of 3 is its distinct unfinished descendants
// across groups, self excluded (5, 6, 7, 9, o1); task 9 is drawn once,
// under its first in-group parent, and its strip lists both parents.
func TestPlanMatrixP3(t *testing.T) {
	m := pmMatrix(t, p3())
	if got := m.Tasks["t3"].Impact; got != 5 {
		t.Errorf("Impact of t3 = %d, want 5 (t5 t6 t7 t9 o1)", got)
	}
	if got := m.Tasks["t7"].Impact; got != 2 {
		t.Errorf("Impact of t7 = %d, want 2 (t9 o1)", got)
	}
	if got := m.Tasks["o1"].Impact; got != 0 {
		t.Errorf("Impact of o1 = %d, want 0", got)
	}
	n := 0
	for _, id := range m.Order {
		if id == "t9" {
			n++
		}
	}
	if n != 1 {
		t.Errorf("t9 drawn %d times, want once: %v", n, m.Order)
	}
	if got := m.Tasks["t9"].Parent; got != "t5" {
		t.Errorf("t9 hangs under %q, want t5 (first in file order)", got)
	}
	if got := m.Tasks["t9"].Unresolved; !slices.Equal(got, []string{"t5", "t7"}) {
		t.Errorf("t9's unresolved prerequisites %v, want [t5 t7]", got)
	}
	if got := m.Tasks["o1"].Unresolved; !slices.Equal(got, []string{"t9"}) {
		t.Errorf("o1's unresolved prerequisites %v, want [t9] (across groups)", got)
	}
	if len(m.Issues) != 0 {
		t.Errorf("issues %v, want none", m.Issues)
	}
}

// Without the 5 → 9 edge t9 is still 3's descendant once; with t3 done its
// descendants still count, and a done descendant does not.
func TestPlanMatrixImpactUnfinishedOnly(t *testing.T) {
	p := p3()
	p.rows[5].State = plan.Done // t6
	m := pmMatrix(t, p)
	if got := m.Tasks["t3"].Impact; got != 4 {
		t.Errorf("Impact of t3 with t6 merged = %d, want 4", got)
	}
}

// unlocks now names only the tasks whose last unresolved prerequisite is
// this one (§6.2): with t5 done, t9 waits only on t7.
func TestPlanMatrixUnlocksNow(t *testing.T) {
	m := pmMatrix(t, p3())
	if got := m.Tasks["t3"].UnlocksNow; !slices.Equal(got, []string{"t5", "t6", "t7"}) {
		t.Errorf("t3 unlocks now %v, want [t5 t6 t7]", got)
	}
	if got := m.Tasks["t7"].UnlocksNow; len(got) != 0 {
		t.Errorf("t7 unlocks now %v, want none (t9 also waits on t5)", got)
	}
	p := pmPlan(p3().file.Groups, p3().file.Tasks, "t3", "t5")
	m = pmMatrix(t, p)
	if got := m.Tasks["t7"].UnlocksNow; !slices.Equal(got, []string{"t9"}) {
		t.Errorf("t7 unlocks now %v, want [t9]", got)
	}
	if got := m.Tasks["t9"].UnlocksNow; !slices.Equal(got, []string{"o1"}) {
		t.Errorf("t9 unlocks now %v, want [o1] (across groups)", got)
	}
}

// Tree order (r7 §B10.2): roots by §B2.3's order, each followed by its
// in-group dependents depth first; group after group.
func TestPlanMatrixTreeOrder(t *testing.T) {
	m := pmMatrix(t, p3())
	want := []string{"t1", "t2", "t3", "t5", "t9", "t6", "t7", "t4", "t8", "o1"}
	if !slices.Equal(m.Order, want) {
		t.Fatalf("order %v, want %v", m.Order, want)
	}
	depth := map[string]int{"t1": 0, "t3": 0, "t5": 1, "t9": 2, "t6": 1, "t7": 1, "o1": 0}
	for id, d := range depth {
		if got := m.Tasks[id].Depth; got != d {
			t.Errorf("%s depth %d, want %d", id, got, d)
		}
	}
	if len(m.Groups) != 2 || m.Groups[0].ID != "g" || m.Groups[1].ID != "o" {
		t.Fatalf("groups %+v", m.Groups)
	}
	if !slices.Equal(m.Groups[1].Tasks, []string{"o1"}) {
		t.Errorf("group o's tasks %v", m.Groups[1].Tasks)
	}
}

// A finished in-group prerequisite is no parent (r7 §B10.2: a root has no
// open dependency inside the group).
func TestPlanMatrixDoneParentIsNoParent(t *testing.T) {
	m := pmMatrix(t, pmPlan([]plan.Group{{ID: "g", Title: "G"}}, []plan.Task{pmTask("a", "g"), pmTask("b", "g", "a")}, "a"))
	if b := m.Tasks["b"]; b.Parent != "" || b.Depth != 0 {
		t.Fatalf("b: parent %q depth %d, want a root", b.Parent, b.Depth)
	}
	if got := m.Order; !slices.Equal(got, []string{"b", "a"}) {
		t.Errorf("order %v, want [b a]: ready before done", got)
	}
}

// A dependent the board already shows merged is unlocked by nothing, even
// while derive still lists the prerequisite (the Part A gap, r7 §B10.10).
func TestPlanMatrixUnlocksNowSkipsMerged(t *testing.T) {
	p := pmPlan([]plan.Group{{ID: "g", Title: "G"}}, []plan.Task{pmTask("a", "g"), pmTask("w", "g", "a"), pmTask("v", "g", "a")})
	p.rows[1].State = plan.Done // w: merged, WaitingOn still [a]
	m := pmMatrix(t, p)
	if m.Tasks["w"].Stage != stageMerged || len(m.Tasks["w"].Row.WaitingOn) != 1 {
		t.Fatalf("fixture: w %v waiting on %v", m.Tasks["w"].Stage, m.Tasks["w"].Row.WaitingOn)
	}
	if got := m.Tasks["a"].UnlocksNow; !slices.Equal(got, []string{"v"}) {
		t.Fatalf("a unlocks now %v, want [v]", got)
	}
}

// Siblings sort by §B2.3 too: a dependent in hand before a waiting one
// listed earlier.
func TestPlanMatrixSiblingOrder(t *testing.T) {
	p := pmPlan([]plan.Group{{ID: "g", Title: "G"}}, []plan.Task{pmTask("p", "g"), pmTask("w", "g", "p"), pmTask("h", "g", "p")})
	p.rows[2].State = plan.InProgress
	m := pmMatrix(t, p)
	if got := m.Order; !slices.Equal(got, []string{"p", "h", "w"}) {
		t.Fatalf("order %v, want [p h w]", got)
	}
}

// A ready root sorts before a waiting one, a high priority first (§B2.3).
func TestPlanMatrixRootOrder(t *testing.T) {
	tasks := []plan.Task{pmTask("a", "g", "z"), pmTask("b", "g"), pmTask("c", "g"), pmTask("z", "o")}
	tasks[2].Priority = "high"
	m := pmMatrix(t, pmPlan([]plan.Group{{ID: "g", Title: "G"}, {ID: "o", Title: "O"}}, tasks))
	if got := m.Groups[0].Tasks; !slices.Equal(got, []string{"c", "b", "a"}) {
		t.Fatalf("roots %v, want [c b a]: ready by priority, then the one waiting across groups", got)
	}
}

// Stable steps (r7 §B10.4): a topological order of the group's in-group
// after edges, ties by file order, from 1; a state change never moves one.
func TestPlanMatrixStableSteps(t *testing.T) {
	tasks := []plan.Task{pmTask("late", "g", "first"), pmTask("first", "g"), pmTask("mid", "g"), pmTask("x", "o", "late")}
	groups := []plan.Group{{ID: "g", Title: "G"}, {ID: "o", Title: "O"}}
	want := map[string]int{"first": 1, "late": 2, "mid": 3, "x": 1}
	for _, done := range [][]string{nil, {"first"}, {"first", "late"}} {
		p := pmPlan(groups, tasks, done...)
		if len(done) == 1 {
			p.rows[0].State, p.rows[0].Verdict = plan.InReview, plan.Approved // an approve
		}
		m := pmMatrix(t, p)
		for id, s := range want {
			if got := m.Tasks[id].Step; got != s {
				t.Errorf("done %v: step of %s = %d, want %d", done, id, got, s)
			}
		}
	}
}

// A cycle or a missing parent (§6.2): traversal ends, each task drawn once,
// listed in the strip and counted in plan issues; the fallback is file order.
func TestPlanMatrixCycleAndMissing(t *testing.T) {
	tasks := []plan.Task{pmTask("a", "g", "b"), pmTask("b", "g", "a"), pmTask("c", "g", "gone"), pmTask("d", "g", "c")}
	p := pmPlan([]plan.Group{{ID: "g", Title: "G"}}, tasks)
	done := make(chan planMatrix, 1)
	go func() { done <- pmMatrix(t, p) }()
	var m planMatrix
	select {
	case m = <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("planMatrixOf did not return: unbounded traversal")
	}
	if !slices.Equal(m.Order, []string{"a", "b", "c", "d"}) {
		t.Errorf("order %v, want file order [a b c d]", m.Order)
	}
	steps := map[string]int{"a": 1, "b": 2, "c": 3, "d": 4}
	for id, s := range steps {
		if got := m.Tasks[id].Step; got != s {
			t.Errorf("step of %s = %d, want %d", id, got, s)
		}
	}
	want := []planIssue{{Task: "a", Kind: "cycle", On: "b"}, {Task: "b", Kind: "cycle", On: "a"}, {Task: "c", Kind: "missing", On: "gone"}}
	if !slices.Equal(m.Issues, want) {
		t.Errorf("issues %+v, want %+v", m.Issues, want)
	}
	if got := m.Tasks["c"].Unresolved; !slices.Equal(got, []string{"gone"}) {
		t.Errorf("c's unresolved %v, want [gone]", got)
	}
	if got := m.Tasks["a"].Impact; got != 1 {
		t.Errorf("Impact of a = %d, want 1 (b; itself excluded)", got)
	}
}

// The counts are the rows' stages, counted once (r7 §B10.1, §6.1): per
// group and for the plan, For you an overlay counted beside its stage.
func TestPlanMatrixCounts(t *testing.T) {
	now := shellNow
	in := nowIn(now)
	p := pmPlan([]plan.Group{{ID: "g", Title: "G"}, {ID: "o", Title: "O"}}, []plan.Task{
		{ID: "a", Title: "t a", Owner: "coder", Group: "g", Board: "a"},
		{ID: "b", Title: "t b", Owner: "coder", Group: "g", Board: "b"},
		pmTask("c", "g"), pmTask("d", "g", "c"), pmTask("e", "o"),
		{ID: "f", Title: "t f", Owner: "coder", Group: "o", Board: "f"},
	}, "e")
	in.requests = []request{tracked("a", "blocked", "coder", now.Add(-time.Hour)), tracked("b", "accepted", "coder", now.Add(-time.Hour)), tracked("f", "accepted", "coder", now.Add(-time.Hour))}
	in.requests[1].Accepted, in.requests[2].Accepted = now.Add(-time.Minute), now.Add(-time.Minute)
	in.asks = []bus.Ask{
		{ID: "q1", From: "master", Title: "go?", Task: "b", State: "open", Questions: []bus.AskQuestionState{{}}},
		{ID: "q2", From: "master", Title: "and?", Task: "b", State: "open", Questions: []bus.AskQuestionState{{}}},
	}
	m := planMatrixOf(p, boardCardsOf(pmBoard(in, &p)))
	g := planStageCounts{ForYou: 1, Items: 2}
	g.N[stageBlocked], g.N[stageWorking], g.N[stageReady], g.N[stageWaits] = 1, 1, 1, 1
	o := planStageCounts{}
	o.N[stageMerged], o.N[stageWorking] = 1, 1
	if m.Groups[0].Counts != g {
		t.Errorf("group g counts %+v, want %+v", m.Groups[0].Counts, g)
	}
	if m.Groups[1].Counts != o {
		t.Errorf("group o counts %+v, want %+v", m.Groups[1].Counts, o)
	}
	all := planStageCounts{ForYou: 1, Items: 2}
	all.N[stageBlocked], all.N[stageWorking], all.N[stageReady], all.N[stageWaits], all.N[stageMerged] = 1, 2, 1, 1, 1
	if m.Counts != all {
		t.Errorf("plan counts %+v, want %+v", m.Counts, all)
	}
	sum := 0
	for _, n := range m.Counts.N {
		sum += n
	}
	if sum != len(p.rows) {
		t.Errorf("stages sum to %d, want the task count %d", sum, len(p.rows))
	}
	for id, want := range map[string]planStageOf{"a": stageBlocked, "b": stageWorking, "c": stageReady, "d": stageWaits, "e": stageMerged, "f": stageWorking} {
		if got := m.Tasks[id].Stage; got != want {
			t.Errorf("%s: stage %v, want %v", id, got, want)
		}
	}
}

// An unloaded plan is an empty matrix, never a panic.
func TestPlanMatrixUnloaded(t *testing.T) {
	m := planMatrixOf(planState{}, nil)
	if len(m.Order) != 0 || len(m.Groups) != 0 || len(m.Tasks) != 0 {
		t.Fatalf("unloaded plan gives %+v", m)
	}
}
