// Package servermode holds the acceptance tests of the service modes, in which a
// person is told from an agent by the account the kernel names
// (docs/superpowers/specs/2027-01-02-server-mode-design.md §9). They run the built
// agentbus under real accounts, in a mount and a process namespace of their own:
// this machine's /etc, /run and /var/lib are never touched.
package servermode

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
//     ("smBroker", or "all"): a step's check sets it, so it cannot
//     pass by skipping. Names of other packages' steps are not this one's.
const (
	landedFile = "cmd/agentbus/testdata/servermode-landed"
	requireEnv = "AGENTBUS_ACCEPTANCE"
	stepPrefix = "sm"
)

// knownSteps: smWait is step S1a, smBroker step S1b. S2 to S6 add theirs.
var knownSteps = map[string]bool{"smWait": true, "smBroker": true}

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
			t.Fatalf("%s: %q is not a step of the service modes (knownSteps)", landedFile, l)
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
			t.Fatalf("%s: %q is not a step of the service modes (knownSteps)", requireEnv, p)
		}
	}
	return set, all
}

// forStep skips the test when its step has neither landed nor been required.
func forStep(t *testing.T, step string) {
	t.Helper()
	req, all := required(t)
	if !all && !req[step] && !landed(t)[step] {
		t.Skipf("%s has not landed (%s) and %s does not require it", step, landedFile, requireEnv)
	}
}

// TestLandedFileNamesKnownSteps: a typo cannot silently keep a step's tests
// skipped.
func TestLandedFileNamesKnownSteps(t *testing.T) {
	landed(t)
	required(t)
}
