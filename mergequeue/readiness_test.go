package mergequeue

import (
	"reflect"
	"testing"
	"time"

	"github.com/netbja/agent-bus-monitor/bus"
)

// readyItem is a PR every rule passes: two current approvers, CI green,
// git judged it clean.
func readyItem() bus.MergeItem {
	return bus.MergeItem{Number: 7, Title: "a fix", Branch: "coder/x", Head: "abc", Approvers: []string{"foureyes", "reviewer-codex"},
		CI: CIGreen, Conflict: ConflictClean}
}

// The verdict (merge-ready §3, the person's answers): ready only on every
// proof; each amber reason in its fixed order; m allowed on ready, and on an
// amber whose only reason is CI not read; no CI at all is no blocker.
func TestReadiness(t *testing.T) {
	cases := []struct {
		name      string
		change    func(*bus.MergeItem)
		ready     bool
		mergeable bool
		reasons   []string
		note      string
	}{
		{"every proof", func(*bus.MergeItem) {}, true, true, nil, ""},
		{"no CI configured", func(it *bus.MergeItem) { it.CI = CINone }, true, true, nil, "no CI"},
		// claude-bp §1.5 (Q2 = A): check.sh on the base, no CI on the head
		{"check.sh never ran", func(it *bus.MergeItem) { it.CI, it.NoCheckRun = CINone, true }, false, true,
			[]string{"check.sh never ran on this head"}, ""},
		{"check.sh on the base, CI green", func(it *bus.MergeItem) { it.NoCheckRun = true }, true, true, nil, ""},
		{"check.sh on the base, CI red", func(it *bus.MergeItem) { it.CI, it.CIRed, it.NoCheckRun = CIRed, []string{"test"}, true }, false, false,
			[]string{"CI red: `test`"}, ""},
		// a guardrail change is a label, never a reason (§2.3)
		{"a guardrail change", func(it *bus.MergeItem) { it.Guardrail, it.Classified = []string{"scripts/check.sh"}, true }, true, true, nil, ""},
		{"CI red", func(it *bus.MergeItem) { it.CI, it.CIRed = CIRed, []string{"test", "lint"} }, false, false,
			[]string{"CI red: `test`, `lint`"}, ""},
		{"CI not read", func(it *bus.MergeItem) { it.CI, it.CIWhy = CIUnread, "ci.loop off" }, false, true,
			[]string{"CI not read: ci.loop off"}, ""},
		{"CI never judged (an older record)", func(it *bus.MergeItem) { it.CI = "" }, false, true, []string{"CI not read"}, ""},
		{"a conflict", func(it *bus.MergeItem) { it.Conflict = ConflictFound }, false, false, []string{"conflict with dev"}, ""},
		{"conflict not checked", func(it *bus.MergeItem) { it.Conflict, it.ConflictWhy = ConflictUnknown, "git too old" }, false, false,
			[]string{"conflict not checked: git too old"}, ""},
		{"conflict never judged", func(it *bus.MergeItem) { it.Conflict = "" }, false, false, []string{"conflict not checked"}, ""},
		{"one approval", func(it *bus.MergeItem) { it.Approvers = it.Approvers[:1] }, false, false, []string{"1 approval"}, ""},
		{"no current approver", func(it *bus.MergeItem) { it.Approvers = nil }, false, false, []string{"0 approvals"}, ""},
		// claude-bp §3.2: the approvals follow the row's class (review.Needed)
		{"normal, one approval", func(it *bus.MergeItem) { it.Class, it.Approvers = "normal", []string{"reviewer-codex"} }, true, true, nil, ""},
		{"docs-only, one approval", func(it *bus.MergeItem) { it.Class, it.Approvers = "docs-only", []string{"reviewer-codex"} }, true, true, nil, ""},
		{"normal, no approval", func(it *bus.MergeItem) { it.Class, it.Approvers = "normal", nil }, false, false,
			[]string{"normal needs 1 approval, it has none"}, ""},
		{"risky, one approval", func(it *bus.MergeItem) { it.Class, it.Approvers = "risky", []string{"foureyes"} }, false, false,
			[]string{"risky needs 2 approvals, one of them foureyes, it has 1 (foureyes)"}, ""},
		{"risky, two approvals without foureyes", func(it *bus.MergeItem) { it.Class, it.Approvers = "risky", []string{"reviewer-codex", "security"} }, false, false,
			[]string{"risky needs 2 approvals, one of them foureyes, it has 2 (reviewer-codex, security)"}, ""},
		{"risky, foureyes and another", func(it *bus.MergeItem) { it.Class = "risky" }, true, true, nil, ""},
		// claude-bp-4 F1: one approval is not enough while a reject stands
		{"normal, one approval, a reject stands", func(it *bus.MergeItem) {
			it.Class, it.Approvers, it.Rejecters = "normal", []string{"foureyes"}, []string{"reviewer-codex"}
		}, false, false, []string{"normal needs 1 approval while no reject stands: reviewer-codex's latest verdict is a reject"}, ""},
		{"risky, two approvals, a reject stands", func(it *bus.MergeItem) { it.Class, it.Rejecters = "risky", []string{"security"} }, true, true, nil, ""},
		{"[wip] in any case", func(it *bus.MergeItem) { it.Title = "[WIP] a fix" }, false, false, []string{"[wip] in the title"}, ""},
		{"every reason, in order", func(it *bus.MergeItem) {
			it.Conflict, it.CI, it.CIWhy, it.Approvers, it.Title = ConflictFound, CIUnread, "checks pending", it.Approvers[:1], "x [wip]"
		}, false, false, []string{"conflict with dev", "CI not read: checks pending", "1 approval", "[wip] in the title"}, ""},
		// No CI on an amber row: the note is green's only, never beside reasons.
		{"no CI and one approval", func(it *bus.MergeItem) { it.CI, it.Approvers = CINone, it.Approvers[:1] }, false, false, []string{"1 approval"}, ""},
		// CI not read beside a blocker: the blocker decides.
		{"CI not read and one approval", func(it *bus.MergeItem) { it.CI, it.CIWhy, it.Approvers = CIUnread, "x", it.Approvers[:1] }, false, false,
			[]string{"CI not read: x", "1 approval"}, ""},
	}
	for _, c := range cases {
		it := readyItem()
		c.change(&it)
		v := Readiness(it, "dev")
		if v.Ready != c.ready || v.Mergeable != c.mergeable || !reflect.DeepEqual(v.Reasons, c.reasons) || v.Note != c.note {
			t.Errorf("%s: %+v, want ready %v mergeable %v %q note %q", c.name, v, c.ready, c.mergeable, c.reasons, c.note)
		}
	}
}

// Judge stores the verdict on every row, the queue's and the blocked ones.
// A record whose CI loop failed this pass makes a green or no-CI head
// "CI not read" first (an old rollup must not stand).
func TestJudge(t *testing.T) {
	blocked := readyItem()
	blocked.Number, blocked.Conflict = 8, ConflictFound
	rec := bus.MergeQueueRecord{Base: "dev", Items: []bus.MergeItem{readyItem()}, Blocked: []bus.MergeItem{blocked}}
	Judge(&rec)
	if it := rec.Items[0]; !it.Ready || !it.Mergeable || len(it.Reasons) != 0 {
		t.Fatalf("ready row: %+v", it)
	}
	if it := rec.Blocked[0]; it.Ready || it.Mergeable || !reflect.DeepEqual(it.Reasons, []string{"conflict with dev"}) {
		t.Fatalf("blocked row: %+v", it)
	}
	for _, ci := range []string{CIGreen, CINone} {
		it := readyItem()
		it.CI = ci
		failed := bus.MergeQueueRecord{Base: "dev", CI: "ci: write failed: x", Items: []bus.MergeItem{it}}
		Judge(&failed)
		if got := failed.Items[0]; got.Ready || !got.Mergeable || got.CI != CIUnread || got.CIWhy != "CI read failed" ||
			!reflect.DeepEqual(got.Reasons, []string{"CI not read: CI read failed"}) {
			t.Errorf("%s under a failed CI loop: %+v", ci, got)
		}
	}
	red := readyItem()
	red.CI, red.CIRed = CIRed, []string{"t"}
	failed := bus.MergeQueueRecord{Base: "dev", CI: "ci: write failed: x", Items: []bus.MergeItem{red}}
	Judge(&failed)
	if got := failed.Items[0]; got.CI != CIRed || got.Mergeable {
		t.Errorf("red stays red under a failed CI loop: %+v", got)
	}
}

// A PR's CI state from its rollup (Q1): green on finished checks none of
// which failed; red on a failure; not read when the rollup was not read, is
// cut, or still runs; none when the forge lists no check at all.
func TestCIState(t *testing.T) {
	at := time.Date(2026, 11, 29, 12, 0, 0, 0, time.UTC)
	ok := Check{Name: "test", At: at}
	cases := []struct {
		name  string
		pr    PR
		read  bool
		state string
		why   string
	}{
		{"finished, none failed", PR{Checks: []Check{ok}}, true, CIGreen, ""},
		{"a failure", PR{Checks: []Check{ok, {Name: "lint", Failed: true, At: at}}}, true, CIRed, ""},
		{"a failure while another runs", PR{Checks: []Check{{Name: "lint", Failed: true, At: at}, {Name: "test", Running: true}}}, true, CIRed, ""},
		{"still running", PR{Checks: []Check{ok, {Name: "lint", Running: true}}}, true, CIUnread, "checks pending"},
		{"cut", PR{Checks: []Check{ok}, ChecksCut: true}, true, CIUnread, "checks list cut"},
		{"not read (ci.loop off)", PR{Checks: []Check{ok}}, false, CIUnread, "ci.loop off"},
		{"no check at all", PR{}, true, CINone, ""},
	}
	for _, c := range cases {
		if s, why := ciState(c.pr, c.read); s != c.state || why != c.why {
			t.Errorf("%s: %q %q, want %q %q", c.name, s, why, c.state, c.why)
		}
	}
}

// Derive gives each row its CI state: a PR's from its rollup when the
// checks were read, a git-fallback branch "no CI reader".
func TestDeriveCIState(t *testing.T) {
	vs := []bus.Verdict{
		{ID: "1-0", Subject: "s1", Author: "coder", Reviewer: "foureyes", Decision: "approve", Head: "h1", TS: 1},
		{ID: "2-0", Subject: "s2", Author: "coder", Reviewer: "foureyes", Decision: "approve", Head: "h2", TS: 2},
	}
	prs := []PR{{Number: 1, Head: "h1", Checks: []Check{{Name: "t"}}}, {Number: 2, Head: "h2", Checks: []Check{{Name: "t", Failed: true}}}}
	res := Derive(Input{Verdicts: vs, PRs: prs, ChecksRead: true})
	if len(res.Items) != 2 || res.Items[0].CI != CIGreen || res.Items[1].CI != CIRed {
		t.Fatalf("checks read: %+v", res.Items)
	}
	if res := Derive(Input{Verdicts: vs, PRs: prs}); res.Items[0].CI != CIUnread || res.Items[0].CIWhy != "ci.loop off" {
		t.Fatalf("checks not read: %+v", res.Items)
	}
	res = Derive(Input{Verdicts: vs, Tips: []Tip{{Branch: "b", Head: "h1"}}})
	if len(res.Items) != 1 || res.Items[0].CI != CIUnread || res.Items[0].CIWhy != "no CI reader" {
		t.Fatalf("a branch tip: %+v", res.Items)
	}
}
