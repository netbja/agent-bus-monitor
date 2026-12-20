package guardrail

import (
	"errors"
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

// claude-bp §4: a coder's PR touching an acceptance test is a guardrail
// change. tests/acceptance/** is in doctor setup's file (§2.1), not in the
// floor: the default file flags it, a negation added to that file does not
// lift it, and a list without it (a project that removed the line) does not.
func TestAcceptanceTestsAreGuarded(t *testing.T) {
	paths := []string{"tests/acceptance/login_test.go", "tests/acceptance/api/x.spec.ts", "tests/unit/a_test.go", "src/tests/acceptance/b.go"}
	want := []string{"tests/acceptance/api/x.spec.ts", "tests/acceptance/login_test.go"}
	def := string(DefaultFile(nil))
	for _, c := range []struct {
		name, content string
		want          []string
	}{
		{"default file", def, want},
		{"default file with a negation", def + "!tests/acceptance/**\n", want},
		{"a list without the line", "BUILD.md\n", nil},
	} {
		if got := Match(List([]byte(c.content)), paths); !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s: matched %q, want %q", c.name, got, c.want)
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

// A directory line, written as in a .gitignore, flags a file under it
// (foureyes on claude-bp-2, F1).
func TestMatchDirectoryLines(t *testing.T) {
	paths := []string{"ci/deploy.sh", ".github/workflows/ci.yml", "docs/x/y.md", "src/a.go"}
	for glob, want := range map[string]string{"ci/": "ci/deploy.sh", ".github": ".github/workflows/ci.yml", "docs/": "docs/x/y.md"} {
		if got := Match([]string{glob}, paths); !reflect.DeepEqual(got, []string{want}) {
			t.Errorf("Match(%q) = %q, want [%q]", glob, got, want)
		}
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

// Read takes the list from a revision's tree: the floor alone when the file
// is absent; an error when the entry is not a regular file or git fails.
func TestReadAtRevision(t *testing.T) {
	blob := "1111111111111111111111111111111111111111"
	for name, c := range map[string]struct {
		lsTree  string
		lsErr   error
		body    string
		bodyErr error
		want    []string
		err     bool
	}{
		"absent":       {want: Floor},
		"a list":       {lsTree: "100644 blob " + blob + "\t.agentbus/guardrails\n", body: "docs/**\n", want: append(append([]string{}, Floor...), "docs/**")},
		"executable":   {lsTree: "100755 blob " + blob + "\t.agentbus/guardrails\n", body: "", want: Floor},
		"a directory":  {lsTree: "040000 tree " + blob + "\t.agentbus/guardrails\n", err: true},
		"a link":       {lsTree: "120000 blob " + blob + "\t.agentbus/guardrails\n", err: true},
		"ls-tree fail": {lsErr: errors.New("exit 128"), err: true},
		"blob fail":    {lsTree: "100644 blob " + blob + "\t.agentbus/guardrails\n", bodyErr: errors.New("exit 128"), err: true},
		"garbled":      {lsTree: "100644 blob\n", err: true},
	} {
		t.Run(name, func(t *testing.T) {
			var calls []string
			run := func(args ...string) (string, error) {
				calls = append(calls, strings.Join(args, " "))
				switch args[0] {
				case "ls-tree":
					return c.lsTree, c.lsErr
				case "cat-file":
					return c.body, c.bodyErr
				}
				t.Fatalf("unexpected git %v", args)
				return "", nil
			}
			got, err := Read(run, "origin/dev")
			if (err != nil) != c.err || (!c.err && !reflect.DeepEqual(got, c.want)) {
				t.Fatalf("Read = %q, %v; want %q, err %v", got, err, c.want, c.err)
			}
			if calls[0] != "ls-tree origin/dev -- "+Path {
				t.Fatalf("first call %q", calls[0])
			}
		})
	}
}
