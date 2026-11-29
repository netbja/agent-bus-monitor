package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Onboarding step e2 (spec 2026-11-27 §10.1 to §10.3): the roles carry an
// onboarded project's rules. The coders run the check first and never
// weaken it; the reviewers run it themselves and quote its evidence line
// with --head; master loads only after the person's yes and stops what a
// load stopped.
func TestRolesCarryTheOnboardingRules(t *testing.T) {
	for _, c := range []struct {
		file string
		want []string
	}{
		{"roles/coder.md", coderOnboardRules},
		{"roles/coder2.md", coderOnboardRules},
		{"roles/foureyes.md", reviewerOnboardRules},
		{"roles/reviewer-codex.md", reviewerOnboardRules},
		{"skills/agent-bus-master/SKILL.md", []string{
			"An onboarded project's plan", "only with `plan load` after the person's typed yes",
			"never work around it", "tell the architect `grade <plan>`", "deliver the branch `onboard/<project>`",
			"its PR closed as superseded"}},
	} {
		b, err := os.ReadFile(filepath.Join("..", "..", c.file))
		if err != nil {
			t.Fatal(err)
		}
		text := strings.Join(strings.Fields(string(b)), " ") // a rule may wrap anywhere
		for _, w := range c.want {
			if !strings.Contains(text, w) {
				t.Errorf("%s lacks %q", c.file, w)
			}
		}
	}
}

var coderOnboardRules = []string{
	"**Onboarded projects.**", "`docs/onboarding/state.json` on the base branch", `"How to verify"`,
	"check red on <base>@<sha>", "never edit, weaken or delete it, or a file it runs",
	"agentbus challenge architect --subject check:<task>", "quotes the check and its result",
	"agentbus request done <task> --commit <sha>",
}

var reviewerOnboardRules = []string{
	"**Tasks with a check**", "Never take the coder's word for it", "Approve only on `exit 0`",
	"`check: <check verbatim> => exit <n> at <head sha>`", "`--head <head sha>`",
	"A new push after your verdict needs a new run", "a unit test alone is a reject",
	"A diff of `scripts/check.sh`, or of a file the check runs, is a reject",
}
