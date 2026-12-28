// Package cli holds the acceptance tests of agentbus's and busmon's command
// lines (docs/superpowers/specs/2026-12-22-project-admin-design.md §7). They
// run the two built binaries on a disposable broker. TestToday… hold on every
// build: what C1 must not change. The others wait for their step.
package cli

import (
	"bufio"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The tests of a step not built yet would fail on the base, so each names its
// step and runs only when that step has landed, or when the run asks for it, as
// tests/acceptance/busmon does:
//
//   - landedFile lists the steps merged, one per line. The PR that builds a
//     step adds its line, with the code; a coder never edits this package.
//   - requireEnv makes the named steps' tests run whatever the file says
//     ("cliC1", or "all"): a step's check sets it, so it cannot
//     pass by skipping. Names of other packages' steps are not this one's.
//
// A test that runs needs the disposable broker (AGENTBUS_TEST_REDIS_URL);
// without one it skips, unless its step is required, where it fails.
const (
	landedFile = "cli/testdata/acceptance-landed"
	requireEnv = "AGENTBUS_ACCEPTANCE"
	stepPrefix = "cli"
)

// knownSteps are the design's steps on the command lines (§8, rows C), and the
// PRs be4 to be8 of 2026-12-28-bus-ease-design.md (§2).
var knownSteps = map[string]bool{"cliC1": true, "cliC2": true,
	"cliBe4": true, "cliBe5": true, "cliBe6": true, "cliBe7": true, "cliBe8": true}

func landed(t testing.TB) map[string]bool {
	t.Helper()
	out := map[string]bool{}
	f, err := os.Open(filepath.Join(repoRoot(t), landedFile))
	if os.IsNotExist(err) {
		return out
	}
	if err != nil {
		t.Fatalf("%s: %v", landedFile, err)
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		l := strings.TrimSpace(sc.Text())
		if l == "" || strings.HasPrefix(l, "#") {
			continue
		}
		if !knownSteps[l] {
			t.Fatalf("%s: %q is not a step of the command lines (knownSteps)", landedFile, l)
		}
		out[l] = true
	}
	if err := sc.Err(); err != nil {
		t.Fatalf("%s: %v", landedFile, err)
	}
	return out
}

// required is the steps requireEnv names; all is true for "all".
func required(t testing.TB) (set map[string]bool, all bool) {
	t.Helper()
	set = map[string]bool{}
	for _, p := range strings.Split(os.Getenv(requireEnv), ",") {
		p = strings.TrimSpace(p)
		switch {
		case p == "all":
			all = true
		case knownSteps[p]:
			set[p] = true
		case strings.HasPrefix(p, stepPrefix):
			t.Fatalf("%s: %q is not a step of the command lines (knownSteps)", requireEnv, p)
		}
	}
	return set, all
}

// forStep skips the test when its step has neither landed nor been required,
// and returns whether it is required (a missing broker is then a failure).
func forStep(t *testing.T, step string) (isRequired bool) {
	t.Helper()
	if !knownSteps[step] {
		t.Fatalf("forStep(%q): not a step of the command lines", step)
	}
	req, all := required(t)
	if all || req[step] {
		return true
	}
	if !landed(t)[step] {
		t.Skipf("%s has not landed (%s) and %s does not require it", step, landedFile, requireEnv)
	}
	return false
}

// TestLandedFileNamesKnownSteps: a typo cannot silently keep a step's tests
// skipped.
func TestLandedFileNamesKnownSteps(t *testing.T) {
	landed(t)
	required(t)
}
