package main

import (
	"context"
	"encoding/json"
	"errors"
	"os/exec"
	"strings"
	"testing"

	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/internal/bustest"
	"github.com/netbja/agent-bus-monitor/onboard"
)

// onboarding §4.3, §11.1 (step f): init grade reads the newest verdict on
// grade:<project>-<plan>, BUILD.md at the graded commit and the person's
// typed replies; init status shows it; init wrap-up refuses unless every
// item passes.

const gradeSheet = `# demo: build sheet (v0)

## Goal
A notes app.

## Users
The person.

## Constraints
None.

## Stack
Go.

## Definition of done
- [dod-1] a note survives a restart — check: go test ./store/...
- [dod-2] the app works on the phone — check: person: open the app on the phone, add a note, see it after a restart

## Out of scope
Sync.

## How to run
go run .

## How to verify
go test ./...

## Risks
None.

## Decisions
None.
`

func TestInitGrade(t *testing.T) {
	b, rdb := bustest.Open(t)
	ctx := context.Background()
	p := b.Project()
	knownProject(t, b)
	state := strings.Replace(strings.ReplaceAll(initStateJSON, "demo", p), `"phase":"interview"`, `"phase":"v0"`, 1)
	dir := initRepo(t, p, state, strings.ReplaceAll(gradeSheet, "demo", p))
	out, err := exec.Command("git", "-C", dir, "rev-parse", "onboard/"+p).Output()
	if err != nil {
		t.Fatal(err)
	}
	head := strings.TrimSpace(string(out))
	r := newInitRun(t, b, dir)
	if code, _, errw := r.run("grade"); code != 1 || !strings.Contains(errw, "no plan loaded") {
		t.Fatalf("no plan: %d %q", code, errw)
	}
	if err := b.LoadPlan(ctx, "docs/plans/v0.json", "3f9c2ab0", []byte(`{"plan":"v0","tasks":[{"id":"a","title":"A","owner":"coder"}]}`), []string{"a"}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { rdb.Del(ctx, bus.PlanKey(p)) })
	subject := "grade:" + p + "-v0"
	if code, _, errw := r.run("grade"); code != 1 || !strings.Contains(errw, "no verdict on "+subject) {
		t.Fatalf("no verdict: %d %q", code, errw)
	}
	verdict := func(decision, line string) string {
		t.Helper()
		id, err := b.AppendVerdict(ctx, bus.Verdict{Subject: subject, Reviewer: "foureyes", Author: "architect", Decision: decision, Head: head,
			Message: "dod-1 " + line + "\n| dod-1 | PASS |"})
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	qid := onboard.GradeQID(p, "v0", head, onboard.DoDItem{ID: "dod-2", Item: "the app works on the phone",
		Check: "person: open the app on the phone, add a note, see it after a restart"})
	// Before the verdict, --at the graded commit prints the manual item's
	// question id (the architect asks it first).
	if code, outs, _ := r.run("grade", "--at", head[:12]); code != 1 || !strings.Contains(outs, "no verdict yet") || !strings.Contains(outs, "dod-2 asks question "+qid) {
		t.Fatalf("--at: %d %q", code, outs)
	}
	if code, _, errw := r.run("grade", "--at", "not-a-sha"); code != 2 || !strings.Contains(errw, "usage") {
		t.Fatalf("--at garbage: %d %q", code, errw)
	}
	if code, _, errw := r.run("grade", "--at", "abcdef0"); code != 2 || !strings.Contains(errw, "--at abcdef0") {
		t.Fatalf("--at an unknown commit: %d %q", code, errw)
	}
	pass := "check: go test ./store/... => exit 0 at " + head
	first := verdict("approve", pass)
	// The manual item unanswered: missing, the grade fails; wrap-up refused.
	code, outs, _ := r.run("grade")
	if code != 1 || !strings.Contains(outs, "dod-1 pass") || !strings.Contains(outs, "dod-2 missing") || !strings.Contains(outs, "grade "+subject) {
		t.Fatalf("manual unanswered: %d %q", code, outs)
	}
	if code, _, errw := r.run("wrap-up"); code != 1 || !strings.Contains(errw, "dod-2 missing") {
		t.Fatalf("wrap-up with an item missing: %d %q", code, errw)
	}
	// The person answers passes to the item's current question: the grade
	// passes, status shows it, the wrap-up goes.
	askGrade := func(id, choice string) {
		t.Helper()
		a, _, err := b.Ask(ctx, bus.AskDef{From: "architect", Title: "Grade v0", Task: "onboarding", Questions: []bus.AskQuestion{
			{ID: id, Header: "dod-2", Question: "the app works on the phone: does it pass?", Options: []bus.AskOption{{Label: "passes"}, {Label: "fails"}, {Label: "criterion is wrong"}}}}}, "")
		if err != nil {
			t.Fatal(err)
		}
		if _, _, err := b.Answer(ctx, a, id, "charlie", choice, ""); err != nil {
			t.Fatal(err)
		}
	}
	askGrade("grade-0000000000000000", "passes") // an earlier grade's question: not this one
	if code, outs, _ := r.run("grade"); code != 1 || !strings.Contains(outs, "dod-2 missing") {
		t.Fatalf("a pass to another id: %d %q", code, outs)
	}
	askGrade(qid, "passes")
	// --at the graded commit, once a verdict names it, grades that verdict.
	if code, outs, _ := r.run("grade", "--at", head); code != 0 || !strings.Contains(outs, "verdict "+first) {
		t.Fatalf("--at with its verdict: %d %q", code, outs)
	}
	code, outs, errs := r.run("grade")
	if code != 0 || !strings.Contains(outs, "dod-2 pass") || !strings.Contains(outs, "PASS") {
		t.Fatalf("all pass: %d %q %q", code, outs, errs)
	}
	code, js, _ := r.run("grade", "--json")
	var g onboard.GradeResult
	if code != 0 || json.Unmarshal([]byte(js), &g) != nil || !g.Pass || g.Head != head || len(g.Items) != 2 || g.Items[1].QID != qid || g.Items[1].Evidence == "" {
		t.Fatalf("--json: %d %q", code, js)
	}
	if code, st, _ := r.run("status"); code != 0 || !strings.Contains(st, "grade "+subject) || !strings.Contains(st, "PASS") {
		t.Fatalf("status: %d %q", code, st)
	}
	// verdict-inconclusive §3: an inconclusive newer than the grade's
	// approve, at its head or with none, does not fail the grade: grade,
	// --at, status and the wrap-up all read the approve.
	for _, h := range []string{head, ""} {
		if _, err := b.AppendVerdict(ctx, bus.Verdict{Subject: subject, Reviewer: "foureyes", Author: "architect", Decision: bus.Inconclusive, Head: h,
			Message: "bus-refused: the sandbox denied the disposable socket"}); err != nil {
			t.Fatal(err)
		}
	}
	if code, outs, errs := r.run("grade"); code != 0 || !strings.Contains(outs, "verdict "+first) || !strings.Contains(outs, "PASS") {
		t.Fatalf("an inconclusive after the pass: %d %q %q", code, outs, errs)
	}
	if code, outs, _ := r.run("grade", "--at", head); code != 0 || !strings.Contains(outs, "verdict "+first) {
		t.Fatalf("--at, an inconclusive naming the head: %d %q", code, outs)
	}
	if code, st, _ := r.run("status"); code != 0 || !strings.Contains(st, "PASS") || strings.Contains(st, "inconclusive") {
		t.Fatalf("status, an inconclusive after the pass: %d %q", code, st)
	}
	if code, _, errw := r.run("wrap-up"); code != 0 {
		t.Fatalf("wrap-up after a pass: %d %q", code, errw)
	}
	// Later the person answers fails: its newest answer decides.
	askGrade(qid, "fails")
	if code, outs, _ := r.run("grade"); code != 1 || !strings.Contains(outs, "dod-2 fail") {
		t.Fatalf("fails: %d %q", code, outs)
	}
	askGrade(qid, "criterion is wrong")
	if code, outs, _ := r.run("grade"); code != 1 || !strings.Contains(outs, "dod-2 criterion-wrong") {
		t.Fatalf("criterion is wrong: %d %q", code, outs)
	}
	askGrade(qid, "passes")
	// A newer verdict whose line failed: FAIL, wrap-up refused.
	verdict("approve", "check: go test ./store/... => exit 1 at "+head)
	if code, outs, _ := r.run("grade"); code != 1 || !strings.Contains(outs, "dod-1 fail") {
		t.Fatalf("exit 1: %d %q", code, outs)
	}
	if code, _, errw := r.run("wrap-up"); code != 1 || !strings.Contains(errw, "dod-1 fail") {
		t.Fatalf("wrap-up on a FAIL: %d %q", code, errw)
	}
	// A verdict whose head holds no BUILD.md: a read error, exit 2.
	if _, err := b.AppendVerdict(ctx, bus.Verdict{Subject: subject, Reviewer: "foureyes", Author: "architect", Decision: "approve",
		Head: "0123456789012345678901234567890123456789", Message: "dod-1 " + pass}); err != nil {
		t.Fatal(err)
	}
	if code, _, errw := r.run("grade"); code != 2 || !strings.Contains(errw, "BUILD.md") {
		t.Fatalf("no BUILD.md at the head: %d %q", code, errw)
	}
	// A verdict without a head: nothing to read the sheet at, not a pass.
	if _, err := b.AppendVerdict(ctx, bus.Verdict{Subject: subject, Reviewer: "foureyes", Author: "architect", Decision: "approve", Message: "dod-1 " + pass}); err != nil {
		t.Fatal(err)
	}
	if code, _, errw := r.run("grade"); code != 1 || !strings.Contains(errw, "names no head") {
		t.Fatalf("no head: %d %q", code, errw)
	}
	if code, _, errw := r.run("grade", "extra"); code != 2 || !strings.Contains(errw, "usage") {
		t.Fatalf("extra: %d %q", code, errw)
	}
}

// A failed read of the person's replies (the history archive) is an error,
// never "not answered" (gradePerson).
func TestGradePersonArchiveFails(t *testing.T) {
	b, _ := bustest.Open(t)
	ctx := context.Background()
	a, _, err := b.Ask(ctx, bus.AskDef{From: "architect", Title: "Grade v0", Task: "onboarding", Questions: []bus.AskQuestion{
		{ID: "grade-0123456789abcdef", Header: "dod-2", Question: "does it pass?", Options: []bus.AskOption{{Label: "passes"}, {Label: "fails"}}}}}, "")
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := b.Answer(ctx, a, "grade-0123456789abcdef", "charlie", "passes", ""); err != nil {
		t.Fatal(err)
	}
	if c, e, err := gradePerson(ctx, b)("grade-0123456789abcdef"); err != nil || c != onboard.ChoicePasses || e == "" {
		t.Fatalf("read: %q %q %v", c, e, err)
	}
	b.SetApprovalArchive(func(context.Context, string) ([]bus.Event, error) { return nil, errors.New("disk") })
	if c, _, err := gradePerson(ctx, b)("grade-0123456789abcdef"); err == nil || c != "" {
		t.Fatalf("a failed archive read: %q %v", c, err)
	}
}
