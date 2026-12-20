package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// claude-bp-guardrails-plan §4 (item 3): acceptance tests before code. The
// architect's role says what the spec carries and who writes and changes the
// tests, the master skill the order (no coder request before the tests are
// on the base, the task's check naming them), the onboarding skill that the
// Verify block names the acceptance runner. Each rule is held in the one
// paragraph that states it, so a phrase elsewhere in the file does not pass.
func TestSkillsCarryAcceptanceTestsBeforeCode(t *testing.T) {
	paragraph := func(t *testing.T, file, start string) string {
		t.Helper()
		b, err := os.ReadFile(filepath.Join("..", "..", file))
		if err != nil {
			t.Fatal(err)
		}
		s := string(b)
		i := strings.Index(s, "\n"+start)
		if i < 0 {
			t.Fatalf("%s has no paragraph starting %q", file, start)
		}
		s = s[i+1:]
		if j := strings.Index(s, "\n\n"); j >= 0 {
			s = s[:j]
		}
		return s
	}
	for _, c := range []struct {
		file, start string
		want        []string
	}{
		{"roles/architect.md", "**Acceptance tests before code.**", []string{
			"`## Acceptance tests`", "outside-in", "public entry point", "property-based", "differential",
			"tests/acceptance/", "write them first", "spec's branch", "one reviewer", "merge before any coder starts",
			"goes back to the architect", "guardrail", "small task", "needs no acceptance tests",
		}},
		{"skills/agent-bus-master/SKILL.md", "**Acceptance tests come first.**", []string{
			"`## Acceptance tests`", "tests/acceptance/", "on the base", "git merge-base --is-ancestor",
			"`check`", "goes back to the architect", "guardrail", "small task",
		}},
		{"skills/agent-bus-onboard/SKILL.md", "`## How to verify` holds one fenced `sh` block", []string{
			"acceptance runner", "tests/acceptance/", "`./tests/acceptance/...`",
		}},
	} {
		got := paragraph(t, c.file, c.start)
		for _, w := range c.want {
			if !strings.Contains(got, w) {
				t.Errorf("%s, paragraph %q: no %q", c.file, c.start, w)
			}
		}
	}
}
