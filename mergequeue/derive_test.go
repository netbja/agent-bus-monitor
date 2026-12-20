package mergequeue

import (
	"reflect"
	"testing"

	"github.com/netbja/agent-bus-monitor/bus"
)

const (
	hA = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	hB = "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
	hC = "cccccccccccccccccccccccccccccccccccccccc"
	hD = "eeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeee"
)

func v(id, subject, reviewer, decision, head string) bus.Verdict {
	return bus.Verdict{ID: id, Subject: subject, Author: "coder", Reviewer: reviewer, Decision: decision, Head: head, Message: reviewer + " checked " + head[:7], TS: 1000}
}

func heads(items []bus.MergeItem) []string {
	var out []string
	for _, it := range items {
		out = append(out, it.Head)
	}
	return out
}

func TestDeriveForge(t *testing.T) {
	ledger := []bus.Verdict{
		v("1-0", "feat-a", "foureyes", "approve", hA),
		v("2-0", "feat-a", "reviewer-codex", "approve", hA),
		v("3-0", "feat-b", "foureyes", "approve", hB), // B then pushed past: the PR's head is C
		v("4-0", "feat-r", "foureyes", "approve", hC),
		v("5-0", "feat-r", "reviewer-codex", "reject", hC), // rejected after the approve
		v("6-0", "feat-d", "foureyes", "approve", hD),      // the draft's own approved head
	}
	prs := []PR{
		{Number: 1, Title: "A", URL: "https://x/1", Branch: "feat/a", Head: hA},
		{Number: 2, Title: "B", URL: "https://x/2", Branch: "feat/b", Head: hC}, // newer push, and C is rejected
		{Number: 3, Title: "draft", Branch: "feat/d", Head: hD, Draft: true},    // approved, still a draft: neither queued nor counted
		{Number: 4, Title: "unreviewed", Branch: "feat/u", Head: "dddddddddddddddddddddddddddddddddddddddd"},
	}
	got := Derive(Input{Verdicts: ledger, PRs: prs})
	if len(got.Items) != 1 {
		t.Fatalf("items %+v", got.Items)
	}
	it := got.Items[0]
	if it.Number != 1 || it.Head != hA || it.Branch != "feat/a" || it.Title != "A" || it.URL != "https://x/1" {
		t.Fatalf("item %+v", it)
	}
	if len(it.Subjects) != 1 || it.Subjects[0] != "feat-a" || len(it.Approvals) != 2 ||
		it.Approvals[0].Reviewer != "foureyes" || it.Approvals[1].Reviewer != "reviewer-codex" {
		t.Fatalf("subjects %v approvals %+v", it.Subjects, it.Approvals)
	}
	if !reflect.DeepEqual(it.Approvers, []string{"foureyes", "reviewer-codex"}) {
		t.Fatalf("approvers %v", it.Approvers)
	}
	if got.Unapproved != 2 { // #2 (newer push onto a rejected head) and #4 (no review); the draft is not counted
		t.Fatalf("unapproved %d", got.Unapproved)
	}
}

func TestDeriveTwoSubjectsOneHead(t *testing.T) {
	got := Derive(Input{
		Verdicts: []bus.Verdict{v("1-0", "spec", "foureyes", "approve", hA), v("2-0", "impl", "reviewer-codex", "approve", hA)},
		PRs:      []PR{{Number: 7, Branch: "feat/x", Head: hA}},
	})
	if len(got.Items) != 1 || len(got.Items[0].Subjects) != 2 || got.Items[0].Subjects[0] != "impl" || got.Items[0].Subjects[1] != "spec" {
		t.Fatalf("%+v", got.Items)
	}
}

func TestDeriveNoHeadMatchesNothing(t *testing.T) {
	got := Derive(Input{
		Verdicts: []bus.Verdict{{ID: "1-0", Subject: "s", Author: "coder", Reviewer: "foureyes", Decision: "approve"}},
		PRs:      []PR{{Number: 7, Branch: "feat/x", Head: ""}, {Number: 8, Branch: "feat/y", Head: hA}},
	})
	if len(got.Items) != 0 {
		t.Fatalf("%+v", got.Items)
	}
}

// Approvers are the head's current approvers (single-approval §4.5's
// example): A approves H, then H2; B approves H. Approvals keeps both of
// H's approves, Approvers B alone; two subjects on one head count a
// reviewer once.
func TestDeriveCurrentApprovers(t *testing.T) {
	got := Derive(Input{
		Verdicts: []bus.Verdict{v("1-0", "s", "a", "approve", hA), v("2-0", "s", "a", "approve", hB), v("3-0", "s", "b", "approve", hA)},
		PRs:      []PR{{Number: 7, Branch: "feat/s", Head: hA}},
	})
	if len(got.Items) != 1 || len(got.Items[0].Approvals) != 2 || !reflect.DeepEqual(got.Items[0].Approvers, []string{"b"}) {
		t.Fatalf("%+v", got.Items)
	}
	two := Derive(Input{
		Verdicts: []bus.Verdict{v("1-0", "s", "b", "approve", hA), v("2-0", "pr-s", "b", "approve", hA), v("3-0", "pr-s", "c", "approve", hA)},
		PRs:      []PR{{Number: 8, Branch: "feat/s", Head: hA}},
	})
	if len(two.Items) != 1 || !reflect.DeepEqual(two.Items[0].Approvers, []string{"b", "c"}) {
		t.Fatalf("%+v", two.Items)
	}
}

// Rejecters are the reviewers whose latest verdict on a subject of the head
// is a reject (claude-bp-4 F1): a reject then another's approve on H, the
// row carries the reject; the rejecter's own later approve lifts it.
func TestDeriveRejecters(t *testing.T) {
	got := Derive(Input{
		Verdicts: []bus.Verdict{v("1-0", "s", "reviewer-codex", "reject", hA), v("2-0", "s", "foureyes", "approve", hA)},
		PRs:      []PR{{Number: 7, Branch: "feat/s", Head: hA}},
	})
	if len(got.Items) != 1 || !reflect.DeepEqual(got.Items[0].Rejecters, []string{"reviewer-codex"}) || !reflect.DeepEqual(got.Items[0].Approvers, []string{"foureyes"}) {
		t.Fatalf("%+v", got.Items)
	}
	lifted := Derive(Input{
		Verdicts: []bus.Verdict{v("1-0", "s", "reviewer-codex", "reject", hB), v("2-0", "s", "reviewer-codex", "approve", hA), v("3-0", "s", "foureyes", "approve", hA)},
		PRs:      []PR{{Number: 7, Branch: "feat/s", Head: hA}},
	})
	if len(lifted.Items) != 1 || lifted.Items[0].Rejecters != nil {
		t.Fatalf("%+v", lifted.Items)
	}
}

// The queue's path end to end (claude-bp-4 F1): the row Derive writes from
// a reject then another's approve on H is not ready as a normal change.
func TestDeriveThenReadinessRefusesWhileARejectStands(t *testing.T) {
	got := Derive(Input{
		Verdicts: []bus.Verdict{v("1-0", "s", "reviewer-codex", "reject", hA), v("2-0", "s", "foureyes", "approve", hA)},
		PRs:      []PR{{Number: 7, Branch: "feat/s", Head: hA}},
	})
	if len(got.Items) != 1 {
		t.Fatalf("%+v", got.Items)
	}
	it := got.Items[0]
	it.Class, it.CI, it.Conflict = "normal", CIGreen, ConflictClean
	if r := Readiness(it, "dev"); r.Ready || !reflect.DeepEqual(r.Reasons, []string{"normal needs 1 approval while no reject stands: reviewer-codex's latest verdict is a reject"}) {
		t.Fatalf("%+v", r)
	}
}

// A late approve on an older head becomes the decider: the delivered PR leaves
// the queue, and is counted (never silent).
func TestDeriveLateApproveOnOlderHead(t *testing.T) {
	got := Derive(Input{
		Verdicts: []bus.Verdict{v("1-0", "s", "foureyes", "approve", hB), v("2-0", "s", "reviewer-codex", "approve", hA)},
		PRs:      []PR{{Number: 9, Branch: "feat/s", Head: hB}},
	})
	if len(got.Items) != 0 || got.Unapproved != 1 {
		t.Fatalf("%+v", got)
	}
}

// git fallback: a branch tip at an approved head, not merged; a branch moved
// past it, a merged one and an approved head with no branch are no items.
func TestDeriveTips(t *testing.T) {
	merged := map[string]bool{hC: true}
	got := Derive(Input{
		Verdicts: []bus.Verdict{v("1-0", "a", "foureyes", "approve", hA), v("2-0", "b", "foureyes", "approve", hB),
			v("3-0", "c", "foureyes", "approve", hC)},
		Tips:   []Tip{{Branch: "feat/a", Head: hA}, {Branch: "feat/b", Head: "eeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeee"}, {Branch: "feat/c", Head: hC}},
		Merged: func(h string) bool { return merged[h] },
	})
	if hs := heads(got.Items); len(hs) != 1 || hs[0] != hA || got.Items[0].Branch != "feat/a" || got.Items[0].Number != 0 {
		t.Fatalf("%+v", got.Items)
	}
	if got.Unapproved != 0 {
		t.Fatalf("tips count no unapproved: %d", got.Unapproved)
	}
}

// Items come oldest approved first.
func TestDeriveOrder(t *testing.T) {
	a, b := v("5-0", "a", "foureyes", "approve", hA), v("3-0", "b", "foureyes", "approve", hB)
	a.TS, b.TS = 5000, 3000
	got := Derive(Input{Verdicts: []bus.Verdict{b, a}, PRs: []PR{{Number: 1, Head: hA}, {Number: 2, Head: hB}}})
	if len(got.Items) != 2 || got.Items[0].Number != 2 || got.Items[0].ApprovedAt != 3000 {
		t.Fatalf("%+v", got.Items)
	}
}

// The person: a PR that conflicts with its base cannot be merged, so it is
// no "merge PR" row; it is listed apart, for master's rebase. A closed or
// merged PR is not in the forge's open list (ReadGitHub asks --state open),
// so it is never an item. GitHub's UNKNOWN (not computed yet) stays an item.
func TestDeriveConflictingPR(t *testing.T) {
	ledger := []bus.Verdict{
		v("1-0", "feat-a", "foureyes", "approve", hA),
		v("2-0", "feat-b", "foureyes", "approve", hB),
		v("3-0", "feat-c", "foureyes", "approve", hC),
	}
	prs := []PR{
		{Number: 500, Branch: "feat/a", Head: hA, Base: "release", Conflicting: true}, // its own base, not delivery.base (reviewer-codex)
		{Number: 501, Branch: "feat/b", Head: hB},
		{Number: 502, Branch: "feat/c", Head: hC},                    // mergeable not known yet
		{Number: 503, Branch: "feat/u", Head: hD, Conflicting: true}, // unapproved: counted there, not here
	}
	got := Derive(Input{Verdicts: ledger, PRs: prs})
	if len(got.Items) != 2 || got.Items[0].Number != 501 || got.Items[1].Number != 502 {
		t.Fatalf("items %+v", got.Items)
	}
	if len(got.Conflicting) != 1 || !reflect.DeepEqual(got.Conflicting[0], bus.MergeConflict{Number: 500, Base: "release", Branch: "feat/a", Head: hA}) || got.Unapproved != 1 {
		t.Fatalf("conflicting %v unapproved %d", got.Conflicting, got.Unapproved)
	}
	// The flagged PR as its item, for the conflict check (conflict-owner §2).
	if len(got.Flagged) != 1 || got.Flagged[0].Number != 500 || got.Flagged[0].Head != hA || got.Flagged[0].ApprovedAt == 0 || len(got.Flagged[0].Subjects) != 1 {
		t.Fatalf("flagged %+v", got.Flagged)
	}
}

// verdict-inconclusive §1 as a regression: both reviewers approve h, then
// reviewer-codex's re-run is refused by its sandbox and records
// inconclusive. h keeps both current approvers and stays a queue item.
func TestDeriveInconclusiveKeepsTheApprovers(t *testing.T) {
	inc := v("3-0", "s", "reviewer-codex", bus.Inconclusive, hA)
	inc.Message = "bus-refused: the sandbox denied the disposable socket"
	got := Derive(Input{
		Verdicts: []bus.Verdict{v("1-0", "s", "foureyes", "approve", hA), v("2-0", "s", "reviewer-codex", "approve", hA), inc},
		PRs:      []PR{{Number: 7, Branch: "feat/s", Head: hA}},
	})
	if len(got.Items) != 1 || len(got.Blocked) != 0 || !reflect.DeepEqual(got.Items[0].Approvers, []string{"foureyes", "reviewer-codex"}) ||
		len(got.Items[0].Approvals) != 2 {
		t.Fatalf("items %+v, blocked %+v", got.Items, got.Blocked)
	}
}

// review-diversity §2: a row whose current approvers are all of the author's
// family carries same-model review, from the verdicts' AuthorProvider and
// ReviewerProvider at the head (no new record). An unknown provider is never
// another family (deliver's rule), an approve of an older head or a later
// reject is no current approver, and a flagged (conflicting) PR's item
// carries it too. Only an approver that reviews code clears it (the person,
// 1797237803355-0): a security or design approve of another family does not,
// and with no reader of the reviews kinds (CodeReviewer nil) none does.
func TestDeriveSameModel(t *testing.T) {
	code := func(r string) bool { return r == "foureyes" || r == "reviewer-codex" || r == "x" }
	pv := func(id, subject, reviewer, decision, head, author, rev string) bus.Verdict {
		x := v(id, subject, reviewer, decision, head)
		x.AuthorProvider, x.ReviewerProvider = author, rev
		return x
	}
	for _, c := range []struct {
		name string
		vs   []bus.Verdict
		want bool
	}{
		{"another family approves", []bus.Verdict{pv("1-0", "s", "foureyes", "approve", hA, "anthropic", "anthropic"), pv("2-0", "s", "reviewer-codex", "approve", hA, "anthropic", "openai")}, false},
		{"all of the author's family", []bus.Verdict{pv("1-0", "s", "foureyes", "approve", hA, "anthropic", "anthropic"), pv("2-0", "s", "security", "approve", hA, "anthropic", "anthropic")}, true},
		{"an unknown provider is never another", []bus.Verdict{pv("1-0", "s", "foureyes", "approve", hA, "anthropic", "anthropic"), pv("2-0", "s", "x", "approve", hA, "anthropic", "")}, true},
		{"an unknown author provider is never another", []bus.Verdict{pv("1-0", "s", "reviewer-codex", "approve", hA, "", "openai")}, true},
		{"another family's approve of an older head does not count", []bus.Verdict{pv("1-0", "s", "reviewer-codex", "approve", hB, "anthropic", "openai"), pv("2-0", "s", "foureyes", "approve", hA, "anthropic", "anthropic")}, true},
		{"the approver's older head under another provider (before a swap) does not count", []bus.Verdict{pv("1-0", "s", "reviewer-codex", "approve", hB, "anthropic", "openai"), pv("2-0", "s", "reviewer-codex", "approve", hA, "anthropic", "anthropic")}, true},
		{"another family on a second subject of the head", []bus.Verdict{pv("1-0", "s", "foureyes", "approve", hA, "anthropic", "anthropic"), pv("2-0", "pr-s", "reviewer-codex", "approve", hA, "anthropic", "openai")}, false},
		{"a security approve of another family does not clear it", []bus.Verdict{pv("1-0", "s", "foureyes", "approve", hA, "anthropic", "anthropic"), pv("2-0", "s", "security", "approve", hA, "anthropic", "openai")}, true},
		{"a design approve of another family does not clear it", []bus.Verdict{pv("1-0", "s", "foureyes", "approve", hA, "anthropic", "anthropic"), pv("2-0", "s", "ui-kimi", "approve", hA, "anthropic", "moonshot")}, true},
		{"a code approve of another family beside a design one clears it", []bus.Verdict{pv("1-0", "s", "ui-kimi", "approve", hA, "anthropic", "moonshot"), pv("2-0", "s", "reviewer-codex", "approve", hA, "anthropic", "openai")}, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			got := Derive(Input{Verdicts: c.vs, PRs: []PR{{Number: 7, Branch: "coder/s", Head: hA}}, CodeReviewer: code})
			if len(got.Items) != 1 || got.Items[0].SameModel != c.want {
				t.Fatalf("items %+v, want same-model %v", got.Items, c.want)
			}
			flagged := Derive(Input{Verdicts: c.vs, PRs: []PR{{Number: 7, Branch: "coder/s", Head: hA, Conflicting: true}}, CodeReviewer: code})
			if len(flagged.Flagged) != 1 || flagged.Flagged[0].SameModel != c.want {
				t.Fatalf("flagged %+v, want same-model %v", flagged.Flagged, c.want)
			}
		})
	}
}

// With no reader of the reviews kinds (the manifest unread), no approver
// clears the mark: an unknown kind is never a code reviewer, as an unknown
// provider is never another family.
func TestDeriveSameModelNoReviewsReader(t *testing.T) {
	x := v("1-0", "s", "reviewer-codex", "approve", hA)
	x.AuthorProvider, x.ReviewerProvider = "anthropic", "openai"
	got := Derive(Input{Verdicts: []bus.Verdict{x}, PRs: []PR{{Number: 7, Branch: "coder/s", Head: hA}}})
	if len(got.Items) != 1 || !got.Items[0].SameModel {
		t.Fatalf("items %+v, want same-model with no reviews reader", got.Items)
	}
}
