package onboard

import (
	"errors"
	"strings"
	"testing"

	"github.com/netbja/agent-bus-monitor/bus"
)

// onboarding §11.1 (step f): the grade, read by Go from the reviewer's
// verdict and the person's typed replies, item by item.

const (
	gHead  = "1111111111111111111111111111111111111111"
	gOther = "2222222222222222222222222222222222222222"
)

func gradeBuild() Build {
	return Build{Project: "notes", Version: "v0", DoD: []DoDItem{
		{ID: "dod-1", Item: "the store keeps notes", Check: "go test ./store/..."},
		{ID: "dod-2", Item: "the API keeps notes", Check: "go test ./store/..."}, // the same check: told apart by id
		{ID: "dod-3", Item: "it builds", Check: "go build ./..."},
		{ID: "dod-4", Item: "a note survives a restart", Check: "person: open the app, add a note, restart, see it"},
	}}
}

func gradeVerdict(lines ...string) bus.Verdict {
	return bus.Verdict{ID: "1795-0", Subject: "grade:notes-v0", Decision: "approve", Head: gHead, Message: strings.Join(lines, "\n")}
}

func results(g GradeResult) map[string]string {
	out := map[string]string{}
	for _, it := range g.Items {
		out[it.ID] = it.Result
	}
	return out
}

func TestGrade(t *testing.T) {
	build := gradeBuild()
	qid4 := GradeQID("notes", "v0", gHead, build.DoD[3])
	person := func(choice string) func(string) (string, string, error) {
		return func(qid string) (string, string, error) {
			if qid == qid4 {
				return choice, "1795-9", nil
			}
			return "", "", nil
		}
	}
	all := gradeVerdict(
		"dod-1 check: go test ./store/... => exit 0 at "+gHead,
		"dod-2 check: go   test ./store/... => exit 0 at "+gHead, // whitespace collapsed
		"dod-3 check: go build ./... => exit 0 at "+gHead,
		"| dod-1 | PASS |")
	g := Grade("notes", "v0", build, all, person(ChoicePasses))
	if !g.Pass || g.Head != gHead || g.Verdict != "1795-0" {
		t.Fatalf("all pass: %+v", g)
	}
	if it := g.Items[3]; it.Result != GradePass || it.Evidence != "1795-9" || !it.Manual || it.QID != qid4 {
		t.Fatalf("manual item %+v", it)
	}
	if it := g.Items[0]; it.Evidence != "1795-0" {
		t.Fatalf("an agent item's evidence is the verdict: %+v", it)
	}
	for name, c := range map[string]struct {
		v      bus.Verdict
		choice string
		want   map[string]string
	}{
		"dod-2's line missing: missing, though dod-1 has the same check": {gradeVerdict(
			"dod-1 check: go test ./store/... => exit 0 at "+gHead, "dod-3 check: go build ./... => exit 0 at "+gHead), ChoicePasses,
			map[string]string{"dod-1": GradePass, "dod-2": GradeMissing, "dod-3": GradePass, "dod-4": GradePass}},
		"exit 1": {gradeVerdict("dod-1 check: go test ./store/... => exit 0 at "+gHead, "dod-2 check: go test ./store/... => exit 1 at "+gHead,
			"dod-3 check: go build ./... => exit 0 at "+gHead), ChoicePasses,
			map[string]string{"dod-1": GradePass, "dod-2": GradeFail, "dod-3": GradePass, "dod-4": GradePass}},
		"another head than the verdict's": {gradeVerdict("dod-1 check: go test ./store/... => exit 0 at "+gOther,
			"dod-2 check: go test ./store/... => exit 0 at "+gHead, "dod-3 check: go build ./... => exit 0 at "+gHead), ChoicePasses,
			map[string]string{"dod-1": GradeFail, "dod-2": GradePass, "dod-3": GradePass, "dod-4": GradePass}},
		"another check under the id": {gradeVerdict("dod-1 check: go test ./... => exit 0 at "+gHead,
			"dod-2 check: go test ./store/... => exit 0 at "+gHead, "dod-3 check: go build ./... => exit 0 at "+gHead), ChoicePasses,
			map[string]string{"dod-1": GradeFail, "dod-2": GradePass, "dod-3": GradePass, "dod-4": GradePass}},
		"an untagged line counts for no item": {gradeVerdict("check: go test ./store/... => exit 0 at "+gHead,
			"dod-3 check: go build ./... => exit 0 at "+gHead), ChoicePasses,
			map[string]string{"dod-1": GradeMissing, "dod-2": GradeMissing, "dod-3": GradePass, "dod-4": GradePass}},
		"manual fails":              {all, ChoiceFails, map[string]string{"dod-1": GradePass, "dod-2": GradePass, "dod-3": GradePass, "dod-4": GradeFail}},
		"manual criterion is wrong": {all, ChoiceCriterionWrong, map[string]string{"dod-1": GradePass, "dod-2": GradePass, "dod-3": GradePass, "dod-4": GradeCriterionWrong}},
		"manual unanswered":         {all, "", map[string]string{"dod-1": GradePass, "dod-2": GradePass, "dod-3": GradePass, "dod-4": GradeMissing}},
	} {
		g := Grade("notes", "v0", build, c.v, person(c.choice))
		got := results(g)
		for id, w := range c.want {
			if got[id] != w {
				t.Errorf("%s: %s is %s, want %s", name, id, got[id], w)
			}
		}
		if g.Pass {
			t.Errorf("%s: the grade passes", name)
		}
	}
	// A rejecting verdict never passes, every line passing or not; nor one
	// without a head.
	rej := all
	rej.Decision = "reject"
	if g := Grade("notes", "v0", build, rej, person(ChoicePasses)); g.Pass {
		t.Fatal("a reject passed")
	}
	nohead := all
	nohead.Head = ""
	if g := Grade("notes", "v0", build, nohead, person(ChoicePasses)); g.Pass || results(g)["dod-1"] != GradeFail {
		t.Fatalf("no head: %+v", g)
	}
	// Only manual items, no head, the person's passes to their question at
	// no commit: still no pass (the graded commit is the verdict's head).
	manual := Build{DoD: build.DoD[3:]}
	headless := func(qid string) (string, string, error) {
		if qid == GradeQID("notes", "v0", "", build.DoD[3]) {
			return ChoicePasses, "1795-9", nil
		}
		return "", "", nil
	}
	if g := Grade("notes", "v0", manual, nohead, headless); g.Pass {
		t.Fatalf("manual only, no head: passed %+v", g)
	}
	// An empty definition of done is no pass.
	if g := Grade("notes", "v0", Build{}, all, person(ChoicePasses)); g.Pass {
		t.Fatal("no item: passed")
	}
	// BUILD.md's check with its own whitespace runs: collapsed on both sides.
	spaced := Build{DoD: []DoDItem{{ID: "dod-1", Item: "x", Check: "go  test   ./store/..."}}}
	if g := Grade("notes", "v0", spaced, all, nil); !g.Pass {
		t.Fatalf("whitespace in the sheet's check: %+v", g.Items)
	}
	// A failed read of the person's replies: not a pass, and said.
	g = Grade("notes", "v0", build, all, func(string) (string, string, error) { return "", "", errors.New("broker down") })
	if g.Pass || g.Items[3].Result != GradeMissing || !strings.Contains(g.Items[3].Why, "broker down") {
		t.Fatalf("read failed: %+v", g.Items[3])
	}
}

// A stale manual pass: given for an earlier graded commit, or before the
// item's text or check changed, it answers another id, and does not count.
func TestGradeQIDStale(t *testing.T) {
	it := gradeBuild().DoD[3]
	cur := GradeQID("notes", "v0", gHead, it)
	if !strings.HasPrefix(cur, "grade-") || len(cur) != len("grade-")+16 {
		t.Fatalf("qid %q", cur)
	}
	text, check := it, it
	text.Item += "!"
	check.Check += " again"
	other := it
	other.ID = "dod-5"
	for name, q := range map[string]string{
		"another commit": GradeQID("notes", "v0", gOther, it), "another text": GradeQID("notes", "v0", gHead, text),
		"another check": GradeQID("notes", "v0", gHead, check), "another item": GradeQID("notes", "v0", gHead, other),
		"another plan": GradeQID("notes", "v0.1", gHead, it), "another project": GradeQID("todo", "v0", gHead, it),
		"fields shifted": GradeQID("note", "sv0", gHead, it),
	} {
		if q == cur {
			t.Errorf("%s: same qid", name)
		}
	}
	stale := func(qid string) (string, string, error) {
		if qid == GradeQID("notes", "v0", gOther, it) { // passed at the earlier grade's commit
			return ChoicePasses, "1795-8", nil
		}
		return "", "", nil
	}
	g := Grade("notes", "v0", Build{DoD: []DoDItem{it}}, gradeVerdict(), stale)
	if g.Pass || g.Items[0].Result != GradeMissing {
		t.Fatalf("a stale pass counted: %+v", g.Items[0])
	}
}

// The record state.json keeps (§11.1): each item, its result, its
// evidence, and next.
func TestGradeRecord(t *testing.T) {
	build := gradeBuild()
	g := Grade("notes", "v0", build, gradeVerdict("dod-1 check: go test ./store/... => exit 1 at "+gHead), func(string) (string, string, error) { return ChoiceFails, "1795-7", nil })
	r := g.Record("plan/v0.1.json")
	if r.Subject != "grade:notes-v0" || r.Verdict != "1795-0" || r.Result != GradeFail || r.Next != "plan/v0.1.json" || len(r.Items) != 4 {
		t.Fatalf("%+v", r)
	}
	// state.json's results are pass, fail and criterion-wrong: a missing
	// item is recorded a fail with no evidence.
	if r.Items[0] != (GradeItem{ID: "dod-1", Result: GradeFail, Evidence: "1795-0"}) || r.Items[1] != (GradeItem{ID: "dod-2", Result: GradeFail}) ||
		r.Items[3] != (GradeItem{ID: "dod-4", Result: GradeFail, Evidence: "1795-7"}) {
		t.Fatalf("items %+v", r.Items)
	}
	all := Grade("notes", "v0", Build{DoD: build.DoD[2:3]}, gradeVerdict("dod-3 check: go build ./... => exit 0 at "+gHead), nil)
	if rec := all.Record(""); rec.Result != GradePass {
		t.Fatalf("a passing record %+v", rec)
	}
}

// A verdict as the ledger stores it (foureyes' probe on f1): Message is the
// text sanitized to one line, Full the text as written. The grade reads
// Full when set, else Message, as plan's evidence does; reading the one
// line first graded dod-1 FAIL on a correct verdict.
func TestGradeReadsTheFullText(t *testing.T) {
	text := "dod-1 check: go test ./store/... => exit 0 at " + gHead + "\ndod-3 check: go build ./... => exit 0 at " + gHead
	v := bus.Verdict{ID: "1795-0", Decision: "approve", Head: gHead, Message: bus.SanitizeReportMessage(text), Full: text}
	build := Build{DoD: []DoDItem{gradeBuild().DoD[0], gradeBuild().DoD[2]}}
	if g := Grade("notes", "v0", build, v, nil); !g.Pass {
		t.Fatalf("a stored verdict: %+v", g.Items)
	}
	// Full alone counts: a failing line in Message does not shadow it.
	v.Message = "dod-1 check: go test ./store/... => exit 1 at " + gHead
	if g := Grade("notes", "v0", build, v, nil); !g.Pass {
		t.Fatalf("Message read over Full: %+v", g.Items)
	}
	// No Full (a short verdict): Message.
	short := bus.Verdict{ID: "1795-1", Decision: "approve", Head: gHead, Message: "dod-1 check: go test ./store/... => exit 0 at " + gHead}
	if g := Grade("notes", "v0", Build{DoD: build.DoD[:1]}, short, nil); !g.Pass {
		t.Fatalf("Message alone: %+v", g.Items)
	}
}
