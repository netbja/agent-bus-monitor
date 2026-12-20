package plan

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"
)

// claude-bp §5: a task's paths are the files it touches, the globs master
// passes as request send --paths; additive, each a path request send takes.
func TestTaskPaths(t *testing.T) {
	file := func(paths ...string) File {
		return File{Plan: "v0.37", Goal: "g", Tasks: []Task{{ID: "a", Title: "A", Owner: "coder", Paths: paths}}}
	}
	for _, ok := range [][]string{nil, {"cmd/busmon/**"}, {"bus/requests.go", "**/*.md"}} {
		if err := Validate(file(ok...)); err != nil {
			t.Errorf("%q refused: %v", ok, err)
		}
	}
	for _, bad := range [][]string{{""}, {"/etc/passwd"}, {"../x"}, {"a,b"}, {"a b"}, {"a/[b"}, slices.Repeat([]string{"a"}, 33)} {
		if err := Validate(file(bad...)); err == nil || !strings.Contains(err.Error(), "paths") {
			t.Errorf("%q accepted (or the error does not name the paths): %v", bad, err)
		}
	}
	b, _ := json.Marshal(Task{ID: "a", Title: "A", Owner: "coder"})
	if strings.Contains(string(b), "paths") {
		t.Fatalf("no paths are written: %s", b)
	}
	f, err := Parse([]byte(`{"plan":"v0.37","goal":"g","tasks":[{"id":"a","title":"A","owner":"coder","paths":["cmd/busmon/**","bus/requests.go"]}]}`))
	if err != nil || !slices.Equal(f.Tasks[0].Paths, []string{"cmd/busmon/**", "bus/requests.go"}) {
		t.Fatalf("parse: %+v %v", f, err)
	}
}
