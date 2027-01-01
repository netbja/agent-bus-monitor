// Package holderdrain holds the acceptance tests of the holder drain and of the
// rule under it, never two live processes for one agent
// (docs/superpowers/specs/2026-12-22-dev-review-design.md §D). They run the
// built agentbus, from two builds, on real holders and a disposable broker.
package holderdrain

import (
	"bufio"
	"os"
	"path/filepath"
	"slices"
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
//     ("drD1", "drD1,drD2", or "all"): a step's check sets it, so it cannot
//     pass by skipping. Names of other packages' steps are not this one's.
//
// A test that runs needs the disposable broker (AGENTBUS_TEST_REDIS_URL);
// without one it skips, unless its step is required, where it fails.
const (
	landedFile = "holderdrain/testdata/acceptance-landed"
	requireEnv = "AGENTBUS_ACCEPTANCE"
)

// stepPrefixes are those of this package's steps: the drain's, and the row's
// that busmon draws of it (2027-01-01-drain-line-design.md §6).
var stepPrefixes = []string{"drD", "dl"}

// knownSteps are the spec's steps (§D.10), then drain-line's. dl2 and dl3 are
// busmon's (tests/acceptance/busmon): a test here asks whether they are in force.
var knownSteps = map[string]bool{"drD1": true, "drD2": true, "drD3": true, "dl1": true, "dl2": true, "dl3": true}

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
			t.Fatalf("%s: %q is not a step of the holder drain (knownSteps)", landedFile, l)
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
		case slices.ContainsFunc(stepPrefixes, func(pre string) bool { return strings.HasPrefix(p, pre) }):
			t.Fatalf("%s: %q is not a step of the holder drain (knownSteps)", requireEnv, p)
		}
	}
	return set, all
}

// forStep skips the test when its step has neither landed nor been required,
// and returns whether it is required (a missing broker is then a failure).
func forStep(t *testing.T, step string) (isRequired bool) {
	t.Helper()
	if !knownSteps[step] {
		t.Fatalf("forStep(%q): not a step of the holder drain", step)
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

// inForce reports whether step's rules hold in this run: it has landed, or the
// run requires it. A landed test whose rule a later step changes asks it.
func inForce(t testing.TB, step string) bool {
	t.Helper()
	if !knownSteps[step] {
		t.Fatalf("inForce(%q): not a step of the holder drain", step)
	}
	req, all := required(t)
	return all || req[step] || landed(t)[step]
}

// TestLandedFileNamesKnownSteps: a typo cannot silently keep a step's tests
// skipped.
func TestLandedFileNamesKnownSteps(t *testing.T) {
	landed(t)
	required(t)
}
