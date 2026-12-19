package guardrail

import (
	"reflect"
	"strings"
	"testing"
)

func TestFloorCannotBeDropped(t *testing.T) {
	// A list that names none of the floor, and one that tries to negate it.
	for _, content := range []string{"", "docs/**\n", "!.claude/**\n!scripts/check.sh\n"} {
		got := Match(List([]byte(content)), []string{".agentbus/guardrails", ".claude/hooks/x", "scripts/check.sh", "x/REVIEW.md", "docs/a.md"})
		want := []string{".agentbus/guardrails", ".claude/hooks/x", "scripts/check.sh", "x/REVIEW.md"}
		if content == "docs/**\n" {
			want = append(want, "docs/a.md")
		}
		if !reflect.DeepEqual(got, sorted(want)) {
			t.Errorf("list %q: matched %q, want %q", content, got, sorted(want))
		}
	}
}

func TestListAddsAndSkipsComments(t *testing.T) {
	got := List([]byte("# a comment\n\n.github/**\n  BUILD.md  \n.github/**\n"))
	want := append(append([]string{}, Floor...), ".github/**", "BUILD.md")
	if !reflect.DeepEqual(got, want) {
		t.Errorf("List = %q, want %q", got, want)
	}
}

func TestMatchSortedAndOnlyMatching(t *testing.T) {
	got := Match([]string{".github/**", "go.mod"}, []string{"z/go.mod", ".github/workflows/ci.yml", "docs/a.md", "go.sum"})
	want := []string{".github/workflows/ci.yml", "z/go.mod"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("Match = %q, want %q", got, want)
	}
	if got := Match(List(nil), nil); len(got) != 0 {
		t.Errorf("no paths: %q", got)
	}
}

func TestCapShowsTwentyThenCount(t *testing.T) {
	var paths []string
	for i := 0; i < 23; i++ {
		paths = append(paths, strings.Repeat("a", i+1))
	}
	got := Cap(paths)
	if len(got) != 21 || got[20] != "+3" || got[19] != paths[19] {
		t.Errorf("Cap(23) = %d entries, last %q", len(got), got[len(got)-1])
	}
	if got := Cap(paths[:20]); len(got) != 20 {
		t.Errorf("Cap(20) = %d entries", len(got))
	}
}

func TestDefaultFileHoldsDefaultsAndExtras(t *testing.T) {
	f := string(DefaultFile([]string{"go.mod", "go.sum", "REVIEW.md"}))
	got := List([]byte(f))
	for _, want := range append(append([]string{}, Default...), "go.mod", "go.sum") {
		found := false
		for _, g := range got {
			found = found || g == want
		}
		if !found {
			t.Errorf("default file lacks %q:\n%s", want, f)
		}
	}
	if strings.Count(f, "\nREVIEW.md\n") != 1 {
		t.Errorf("REVIEW.md listed other than once:\n%s", f)
	}
}

func sorted(s []string) []string {
	out := append([]string{}, s...)
	for i := range out {
		for j := i + 1; j < len(out); j++ {
			if out[j] < out[i] {
				out[i], out[j] = out[j], out[i]
			}
		}
	}
	return out
}
