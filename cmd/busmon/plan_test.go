package main

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/plan"
)

const busmonPlan = `{"plan":"v0.22","goal":"one batch","tasks":[
 {"id":"roles","title":"Specialist roles","owner":"coder","board":"t"},
 {"id":"reload","title":"Client reload","owner":"coder","board":"reload-impl"},
 {"id":"deploy","title":"Deploy change","owner":"coder","mission":"v22/deploy"},
 {"id":"release","title":"Tag and install","owner":"person","after":["roles","reload"]}]}`

// planFake adds the plan reads to fakeReader, counted like the others.
type planFake struct {
	*fakeReader
	rec      *bus.PlanRecord
	facts    map[string]bus.PlanFact
	ledger   []bus.Verdict
	afters   []string // the cursor of each VerdictsAfter call
	missions map[string]string
	failPlan bool
}

func (f *planFake) Plan(context.Context) (bus.PlanRecord, bool, error) {
	f.n("Plan")
	if f.failPlan {
		return bus.PlanRecord{}, false, errors.New("timeout")
	}
	if f.rec == nil {
		return bus.PlanRecord{}, false, nil
	}
	return *f.rec, true, nil
}
func (f *planFake) PlanFacts(context.Context) (map[string]bus.PlanFact, error) {
	f.n("PlanFacts")
	if f.failPlan {
		return nil, errors.New("timeout")
	}
	return f.facts, nil
}
func (f *planFake) VerdictsAfter(_ context.Context, after string, count int64) ([]bus.Verdict, error) {
	f.n("VerdictsAfter")
	f.afters = append(f.afters, after)
	var out []bus.Verdict
	for _, v := range f.ledger {
		if (after == "" || plan.IDLess(after, v.ID)) && int64(len(out)) < count {
			out = append(out, v)
		}
	}
	return out, nil
}
func (f *planFake) ReadMissionHash(_ context.Context, key string) (map[string]string, error) {
	f.n("ReadMissionHash")
	return f.missions, nil
}

func newPlanFake(withPlan bool) *planFake {
	f := &planFake{fakeReader: &fakeReader{calls: map[string]int{}}, facts: map[string]bus.PlanFact{},
		missions: map[string]string{"deploy": `{"id":"deploy","state":"checking"}`}}
	if withPlan {
		f.rec = &bus.PlanRecord{Path: "docs/plans/v0.22.json", Commit: "abcdef0123", LoadedAt: time.Now().Add(-3 * time.Hour).UnixMilli(),
			Tasks: []string{"roles", "reload", "deploy", "release"}, File: busmonPlan}
	}
	return f
}

func newPlanShared() *shared {
	return &shared{agents: map[string]*agentState{}, budgets: map[string]bus.BudgetSnapshot{}, board: map[string]bus.BoardEntry{}, health: health{ok: true}}
}

func TestPlanReadsOnlyOnRequestTicks(t *testing.T) {
	f := newPlanFake(false)
	st := newPlanShared()
	pollOnce(context.Background(), f, st, 1)
	if f.calls["Plan"] != 1 || f.calls["PlanFacts"] != 0 || f.calls["VerdictsAfter"] != 0 {
		t.Fatalf("no plan loaded: one GET only, got %v", f.calls)
	}
	f.calls = map[string]int{}
	pollOnce(context.Background(), f, st, 2)
	if f.calls["Plan"] != 0 {
		t.Fatalf("a light tick read the plan: %v", f.calls)
	}
	if st.plan.loaded {
		t.Fatal("no plan, yet loaded")
	}

	f = newPlanFake(true)
	f.facts["roles"] = bus.PlanFact{PR: 101} // approved with its PR: the person's to merge
	st = newPlanShared()
	f.ledger = []bus.Verdict{{ID: "5-0", Subject: "t", Author: "coder", Reviewer: "foureyes", Decision: "approve"}}
	pollOnce(context.Background(), f, st, 1)
	if f.calls["Plan"] != 1 || f.calls["PlanFacts"] != 1 || f.calls["VerdictsAfter"] != 1 || f.calls["ReadMissionHash"] != 1 {
		t.Fatalf("a plan tick: %v", f.calls)
	}
	f.ledger = append(f.ledger, bus.Verdict{ID: "6-0", Subject: "reload-impl", Author: "coder", Reviewer: "foureyes", Decision: "reject"})
	pollOnce(context.Background(), f, st, 6)
	if got := f.afters; len(got) != 2 || got[0] != "" || got[1] != "5-0" {
		t.Fatalf("the ledger is read from the last seen id: %v", got)
	}
	rows := st.plan.rows
	if len(rows) != 4 {
		t.Fatalf("rows %+v", rows)
	}
	want := map[string]plan.State{"roles": plan.Waiting, "reload": plan.InReview, "deploy": plan.InProgress, "release": plan.Upcoming}
	for _, r := range rows {
		if r.State != want[r.Task.ID] {
			t.Errorf("%s: %s want %s", r.Task.ID, r.State, want[r.Task.ID])
		}
	}
}

func TestPlanFailedReadKeepsRowsAndMarksThem(t *testing.T) {
	f := newPlanFake(true)
	st := newPlanShared()
	pollOnce(context.Background(), f, st, 1)
	if len(st.plan.rows) != 4 || st.plan.partial {
		t.Fatalf("first read: %+v", st.plan)
	}
	f.failPlan = true
	pollOnce(context.Background(), f, st, 6)
	if len(st.plan.rows) != 4 || !st.plan.partial {
		t.Fatalf("a failed read keeps the rows and marks them: %+v", st.plan)
	}

	// A plan never read successfully shows nothing, never an empty plan.
	f = newPlanFake(true)
	f.failPlan = true
	st = newPlanShared()
	pollOnce(context.Background(), f, st, 1)
	if st.plan.loaded {
		t.Fatal("a failed first read showed a plan")
	}
}

func TestPlanHeaderItem(t *testing.T) {
	now := time.Now()
	sum := planSummary{name: "v0.22", done: 3, total: 9, person: 1}
	got := planSeg(sum, now).text()
	if got != "plan v0.22 3/9 "+GlyphHuman+" 1" {
		t.Fatalf("header %q", got)
	}
	sum.partial = true
	sum.person = 0
	if got := planSeg(sum, now).text(); got != "plan v0.22 3/9?" {
		t.Fatalf("partial header %q", got)
	}
}

func TestPlanOverlayGroupsInOrder(t *testing.T) {
	f := newPlanFake(true)
	f.facts = map[string]bus.PlanFact{"roles": {PR: 102, Done: time.Now().Add(-2 * time.Hour).UnixMilli()}}
	f.ledger = []bus.Verdict{{ID: "6-0", Subject: "reload-impl", Author: "coder", Reviewer: "foureyes", Decision: "reject"}}
	f.fakeReader.asks = []bus.Ask{{ID: "9-0", From: "master", Title: "Tag now?", Task: "release", State: "open"}}
	st := newPlanShared()
	pollOnce(context.Background(), f, st, 1)
	v := planBoard(st.plan, -1, false, time.Now(), 100, TierWide, false, nil)
	body, plain := v.lines, v.plain
	order := []string{GlyphDown + " NOW  ", GlyphSelect + " DONE " + GlyphNone + " 1 task"}
	last := -1
	for _, w := range order {
		i := strings.Index(plain, w)
		if i < 0 || i < last {
			t.Fatalf("group %q missing or out of order:\n%s", w, plain)
		}
		last = i
	}
	if strings.Contains(plain, "merged (recorded") {
		t.Fatalf("done is collapsed to a count:\n%s", plain)
	}
	// A done task's row says done; how it ended is its strip's (views-redesign §4.2).
	shown := planBoard(st.plan, -1, true, time.Now(), 100, TierWide, false, nil)
	found := false
	for i, it := range shown.items {
		if it.task == "roles" {
			found = true
			strip := linesText(planBoard(st.plan, i, true, time.Now(), 100, TierWide, true, nil).detail)
			if !strings.Contains(strip, "merged (recorded 2h ago)") || !strings.Contains(strip, "PR 102") {
				t.Fatalf("a done task's strip:\n%s", strip)
			}
		}
	}
	if !found {
		t.Fatalf("no done row roles:\n%s", shown.plain)
	}
	if !strings.Contains(plainOf(body), GlyphHuman) {
		t.Fatalf("glyphs:\n%s", plainOf(body))
	}
}

// hostilePlan is a plan with a task in every state, hostile titles and notes
// at the length limits, for the alignment suite.
func hostilePlan(now time.Time) planState {
	long := strings.Repeat("w", 31)
	tasks := []string{}
	var specs []string
	for i, s := range []string{"wait", "block", "rev", "prog", "up", "unk", "done", "done2", "answ"} {
		id := fmt.Sprintf("%s%s", s, long)[:32]
		tasks = append(tasks, id)
		owner := "coder"
		if i == 0 || s == "answ" {
			owner = "person"
		}
		extra := fmt.Sprintf(`,"board":"%s"`, id)
		if s == "unk" {
			extra = `,"mission":"c/unk"`
		}
		if owner == "person" {
			extra = ""
		}
		specs = append(specs, fmt.Sprintf(`{"id":%q,"title":%q,"owner":%q%s}`, id, strings.Repeat("Ti[red]tle ", 11)[:120], owner, extra))
	}
	file := `{"plan":"v0.22-` + strings.Repeat("x", 20) + `","goal":` + fmt.Sprintf("%q", strings.Repeat("goal [x] ", 23)[:200]) + `,"tasks":[` + strings.Join(specs, ",") + `]}`
	f, err := plan.Parse([]byte(file))
	if err != nil {
		panic(err)
	}
	note := strings.Repeat("n[o]te ", 40)[:200]
	board := map[string]bus.BoardEntry{
		tasks[1]: {Owner: "coder", State: "blocked", Request: &bus.RequestInfo{ID: "1-0", BlockedReason: hostileText}},
		tasks[2]: {Owner: "coder", State: "done", Updated: now.Unix()},
		tasks[3]: {Owner: "coder", State: "working", Updated: now.Add(-50 * time.Hour).Unix()},
	}
	facts := map[string]bus.PlanFact{
		tasks[2]: {PR: 99999, Note: note},
		tasks[6]: {Done: now.Add(-time.Hour).UnixMilli(), PR: 1, Note: note},
		tasks[7]: {Done: now.Add(-30 * time.Hour).UnixMilli()},
	}
	p := planState{loaded: true, file: f, rec: bus.PlanRecord{Commit: strings.Repeat("ab", 20), LoadedAt: now.Add(-8 * 24 * time.Hour).UnixMilli()},
		ledger: map[string][]bus.Verdict{tasks[2]: {{ID: "5-0", Subject: tasks[2], Author: "coder", Reviewer: "foureyes", Decision: "reject"}}},
		failed: map[string]bool{"missions": true}, partial: true, stale: true} // stale: plan-stale warns
	p.in = plan.Inputs{Board: board, Facts: facts, Verdicts: p.ledger, BoardOK: true, FactsOK: true, VerdictsOK: true, AsksOK: true,
		Asks: []bus.Ask{{ID: "9-0", From: "master", Task: tasks[0], State: "open"}, {ID: "9-1", From: "master", Task: tasks[8], State: "answered"}}}
	p.rows = plan.Derive(f, p.in)
	return p
}

func TestHostilePlanHasEveryState(t *testing.T) {
	seen := map[plan.State]bool{}
	for _, r := range hostilePlan(time.Now()).rows {
		seen[r.State] = true
	}
	for _, s := range plan.Order {
		if !seen[s] {
			t.Errorf("the fixture lacks %s", s)
		}
	}
}

func recapTitles(m recapModel, section string) []string {
	var out []string
	for _, r := range m.Rows {
		if r.Section == section && r.Title != section {
			out = append(out, r.Title+" | "+r.Detail)
		}
	}
	return out
}

func TestRecapPlanSection(t *testing.T) {
	now := time.Now()
	since := now.Add(-2 * time.Hour)
	p := hostilePlan(now)
	// Facts newer than the last visit prove a change; older ones do not.
	for i := range p.rows {
		p.rows[i].LastFact = 0
	}
	p.rows[2].LastFact = now.Add(-time.Hour).UnixMilli()      // in review, changed since
	p.rows[3].LastFact = now.Add(-50 * time.Hour).UnixMilli() // in progress, before the visit
	m := buildRecap(recapInput{Now: now, Since: since, Plan: &p, Errors: map[string]error{}})
	planRows := strings.Join(recapTitles(m, "Plan"), "\n")
	if !strings.Contains(planRows, p.rows[2].Task.ID) || strings.Contains(planRows, p.rows[3].Task.ID) {
		t.Fatalf("only a change proven by a fact after the visit is listed:\n%s", planRows)
	}
	if !strings.Contains(planRows, "2/9?") {
		t.Fatalf("the plan line with its count and the kept-value mark:\n%s", planRows)
	}
	expected := strings.Join(recapTitles(m, "For you"), "\n")
	if !strings.Contains(expected, p.rows[0].Task.ID) {
		t.Fatalf("a plan task waiting for the person is expected from them:\n%s", expected)
	}

	// No previous visit: no transition is guessed.
	m = buildRecap(recapInput{Now: now, Plan: &p, Errors: map[string]error{}})
	if rows := recapTitles(m, "Plan"); len(rows) != 2 || !strings.Contains(rows[1], "no previous visit") {
		t.Fatalf("no visit: %v", rows)
	}
	// No plan: no section.
	m = buildRecap(recapInput{Now: now, Since: since, Errors: map[string]error{}})
	for _, r := range m.Rows {
		if r.Section == "Plan" {
			t.Fatal("a Plan section with no plan loaded")
		}
	}
}

func TestPlanRowsFromKeptValuesAreMarked(t *testing.T) {
	f := newPlanFake(true)
	st := newPlanShared()
	pollOnce(context.Background(), f, st, 1)
	plain := planBoard(st.plan, -1, true, time.Now(), 120, TierWide, false, nil).plain
	if strings.Contains(plain, " ?\n") {
		t.Fatalf("a fresh read marks nothing:\n%s", plain)
	}
	st.plan.failed["missions"] = true // the missions read failed, values kept
	plain = planBoard(st.plan, -1, true, time.Now(), 120, TierWide, false, nil).plain
	for _, l := range strings.Split(plain, "\n") {
		if strings.Contains(l, "Deploy") != strings.HasSuffix(l, " ?") {
			t.Errorf("only the mission task is marked: %q", l)
		}
	}
}

func TestPlanVerdictsUnknownUntilTheLedgerCaughtUp(t *testing.T) {
	f := newPlanFake(true)
	f.facts["roles"] = bus.PlanFact{PR: 101}
	for i := 0; i < planLedgerPage*planLedgerPages+10; i++ { // more than one tick reads
		f.ledger = append(f.ledger, bus.Verdict{ID: fmt.Sprintf("%d-0", i+1), Subject: "other", Author: "a", Reviewer: "b", Decision: "approve"})
	}
	f.ledger = append(f.ledger, bus.Verdict{ID: "999999-0", Subject: "t", Author: "coder", Reviewer: "foureyes", Decision: "approve"})
	st := newPlanShared()
	pollOnce(context.Background(), f, st, 1)
	for _, r := range st.plan.rows {
		if r.Task.ID == "roles" && r.State != plan.Unknown {
			t.Fatalf("mid catch-up the review is not known yet: %+v", r)
		}
	}
	// The catch-up goes on at the very next tick, not 5 s later
	// (busmon-states-unknown: 4,553 verdicts took 10 s at startup).
	pollOnce(context.Background(), f, st, 2)
	for _, r := range st.plan.rows {
		if r.Task.ID == "roles" && r.State != plan.Waiting {
			t.Fatalf("caught up: approved, waiting for the person: %+v", r)
		}
	}
	// Caught up, the ledger is read at the requests' cadence again.
	f.ledger = append(f.ledger, bus.Verdict{ID: "9999999-0", Subject: "t", Author: "coder", Reviewer: "foureyes", Decision: "reject"})
	pollOnce(context.Background(), f, st, 3)
	if st.plan.cursor != "999999-0" {
		t.Fatalf("read off cadence once caught up: cursor %s", st.plan.cursor)
	}
}

// busmon-states-unknown: while the catch-up is the only cause of the '?'
// rows, the board says so; a read that failed is still said as such.
func TestPlanBoardCatchingUpIsNotAFailedRead(t *testing.T) {
	f := newPlanFake(true)
	for i := 0; i < planLedgerPage*planLedgerPages+10; i++ {
		f.ledger = append(f.ledger, bus.Verdict{ID: fmt.Sprintf("%d-0", i+1), Subject: "other", Author: "a", Reviewer: "b", Decision: "approve"})
	}
	st := newPlanShared()
	pollOnce(context.Background(), f, st, 1)
	plain := planBoard(st.plan, -1, true, time.Now(), 120, TierWide, false, nil).plain
	if !strings.Contains(plain, "reading the review ledger: states known in a moment") || strings.Contains(plain, "a read failed") {
		t.Fatalf("catching up:\n%s", plain)
	}
	// A failed read besides: never called a catch-up.
	st.plan.failed["board"] = true
	st.plan.catching = st.plan.catchingUp()
	plain = planBoard(st.plan, -1, true, time.Now(), 120, TierWide, false, nil).plain
	if strings.Contains(plain, "reading the review ledger") {
		t.Fatalf("a failed read said as a catch-up:\n%s", plain)
	}
	// Every row unknown and a read failed: the failure is what is said.
	all := boardPlan(boardRow("x", plan.Unknown, "coder"), boardRow("y", plan.Unknown, plan.Person))
	all.loaded, all.failed = true, map[string]bool{"facts": true}
	if v := planBoard(all, -1, true, time.Now(), 120, TierWide, false, nil).plain; !strings.Contains(v, "a read failed: states unknown") || strings.Contains(v, "reading the review ledger") {
		t.Fatalf("failed read, all unknown:\n%s", v)
	}
}

// The title is cut with … and always one space or more from the owner, at
// every width the panel takes (plan-view: "Grokcoder", "deliverycoder").
func TestPlanTitleNeverTouchesTheOwner(t *testing.T) {
	p := hostilePlan(time.Now())
	for width := 60; width <= 200; width++ {
		plain := planBoard(p, -1, true, time.Now(), width, TierWide, false, nil).plain
		for _, l := range strings.Split(plain, "\n") {
			if strings.Contains(l, "wTi[red]") || strings.Contains(l, "…Ti[red]") {
				t.Fatalf("width %d: the id touches the title: %q", width, l)
			}
			for _, owner := range []string{"coder", GlyphHuman + " person"} {
				i := strings.Index(l, owner)
				if i <= 0 || strings.HasPrefix(strings.TrimLeft(l, " "), owner) {
					continue
				}
				if l[i-1] != ' ' {
					t.Fatalf("width %d: the owner touches the title: %q", width, l)
				}
			}
		}
	}
}

// The catch-up line only while the ledger's first read is pending and a row
// reads '?' (mutants noverdok, noanyunk).
func TestPlanBoardCatchUpLineOnlyWhileCatchingUp(t *testing.T) {
	const line = "reading the review ledger"
	ok := func(verdicts bool, rows ...plan.Row) planState {
		p := boardPlan(rows...)
		p.loaded, p.failed = true, map[string]bool{}
		p.in.FactsOK, p.in.BoardOK, p.in.AsksOK, p.in.VerdictsOK = true, true, true, verdicts
		p.catching = p.catchingUp() // as the poller's fold decides it
		return p
	}
	if v := planBoard(ok(false, boardRow("x", plan.Unknown, "coder")), -1, true, time.Now(), 120, TierWide, false, nil).plain; !strings.Contains(v, line) {
		t.Errorf("catching up with a '?' row:\n%s", v)
	}
	if v := planBoard(ok(true, boardRow("x", plan.Unknown, "coder")), -1, true, time.Now(), 120, TierWide, false, nil).plain; strings.Contains(v, line) {
		t.Errorf("caught up, a '?' row from elsewhere:\n%s", v)
	}
	if v := planBoard(ok(false, boardRow("x", plan.InProgress, "coder"), boardRow("d", plan.Done, "coder")), -1, true, time.Now(), 120, TierWide, false, nil).plain; strings.Contains(v, line) {
		t.Errorf("catching up, no '?' row:\n%s", v)
	}
}

// foureyes on busmon-states-unknown r1: the tab draws the snapshot's copy of
// the plan, not st.plan; the catch-up line must survive it.
func TestPlanCatchUpLineThroughTheSnapshot(t *testing.T) {
	f := newPlanFake(true)
	for i := 0; i < planLedgerPage*planLedgerPages+10; i++ {
		f.ledger = append(f.ledger, bus.Verdict{ID: fmt.Sprintf("%d-0", i+1), Subject: "other", Author: "a", Reviewer: "b", Decision: "approve"})
	}
	st := newPlanShared()
	pollOnce(context.Background(), f, st, 1)
	snap := takeSnapshot(st, time.Now())
	if v := planBoardOf(snap.planState, -1, true, false, time.Now(), 120, TierWide, false, nil).plain; !strings.Contains(v, "reading the review ledger: states known in a moment") || strings.Contains(v, "a read failed") {
		t.Fatalf("catching up, through the snapshot:\n%s", v)
	}
	pollOnce(context.Background(), f, st, 2) // caught up
	snap = takeSnapshot(st, time.Now())
	if v := planBoardOf(snap.planState, -1, true, false, time.Now(), 120, TierWide, false, nil).plain; strings.Contains(v, "reading the review ledger") {
		t.Fatalf("caught up, through the snapshot:\n%s", v)
	}
}
