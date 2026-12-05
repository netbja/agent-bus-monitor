package plan

import (
	"encoding/json"
	"strings"
	"testing"
)

// TestTaskSpec (plan-lifecycle §B4): a task's spec is an additive path to a
// spec file in the checkout: relative, plain characters, no "..".
func TestTaskSpec(t *testing.T) {
	file := func(spec string) File {
		return File{Plan: "v0.36", Goal: "g", Tasks: []Task{{ID: "a", Title: "A", Owner: "coder", Spec: spec}}}
	}
	for _, ok := range []string{"", "docs/superpowers/specs/2026-11-27-plan-lifecycle-design.md", "SPEC.md", "a/b_c-d.1/e.md"} {
		if err := Validate(file(ok)); err != nil {
			t.Errorf("%q refused: %v", ok, err)
		}
	}
	for _, bad := range []string{"/etc/passwd", "../x.md", "docs/../../x.md", "docs/./x.md", "docs//x.md", "docs/x.md/", "a b.md",
		"x\u202e.md", "x\x1b[31m.md", "x\n.md", "C:\\x.md", "~/x.md", "-rf.md", strings.Repeat("a", 201)} {
		if err := Validate(file(bad)); err == nil || !strings.Contains(err.Error(), "spec") {
			t.Errorf("%q accepted (or the error does not name the spec): %v", bad, err)
		}
	}
	b, _ := json.Marshal(Task{ID: "a", Title: "A", Owner: "coder"})
	if strings.Contains(string(b), "spec") {
		t.Fatalf("an empty spec is written: %s", b)
	}
	f, err := Parse([]byte(`{"plan":"v0.36","goal":"g","tasks":[{"id":"a","title":"A","owner":"coder","spec":"docs/s.md"}]}`))
	if err != nil || f.Tasks[0].Spec != "docs/s.md" {
		t.Fatalf("parse: %+v %v", f, err)
	}
}
