package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The person's typed yes 1797238655356-0 (ask 1797238571157-0): for a
// review challenge addressed to it, reviewer-codex's review flow authorised
// in advance also covers creating its own review worktree, starting its
// disposable test broker and running the tests, and removing them after.
// Every other step still asks the person, and a test never touches the
// project's broker.
func TestReviewerCodexPreauthorisesItsTestRun(t *testing.T) {
	b, err := os.ReadFile(filepath.Join("..", "..", "roles", "reviewer-codex.md"))
	if err != nil {
		t.Fatal(err)
	}
	text := strings.Join(strings.Fields(string(b)), " ") // a rule may wrap anywhere
	for _, w := range []string{
		"A challenge addressed to you also authorises, for that review only, creating your own review worktree",
		"starting your own disposable test broker (`agentbus run --cap --test-broker`)",
		"running the tests there, then removing the worktree and the broker",
		"Every other step still asks the person first, as before",
		"Never point a test at the project's broker",
		// foureyes r1: the still-asks list never sweeps in the read-only
		// git reads the review itself runs.
		"any other command that writes outside your review worktree",
		"(the read-only reads a review needs, such as `git log`, `git diff` and `git show`, do not ask)",
	} {
		if !strings.Contains(text, w) {
			t.Errorf("roles/reviewer-codex.md lacks %q", w)
		}
	}
	// What used to ask is no longer listed as asking: the three steps left
	// the "still asks" list, nothing else did.
	if strings.Contains(text, "as before: a review worktree, a test broker, a test run,") {
		t.Error("roles/reviewer-codex.md still lists the review worktree, test broker and test run as asking the person")
	}
	if !strings.Contains(text, "as before: any other `agentbus` call") {
		t.Error("roles/reviewer-codex.md no longer says any other agentbus call asks the person")
	}
}
