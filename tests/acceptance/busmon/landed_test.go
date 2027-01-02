package busmon

import (
	"bufio"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The tests of a PR not built yet would fail on the base, so each test names
// the PR it holds (knownPRs: round 3's "pr2" … "pr10", "pr7b" PR 7's
// follow-up, and the later ones) and runs only when that PR has landed, or
// when the run asks for it:
//
//   - landedFile lists the PRs merged, one name per line. It is outside this
//     package on purpose: the PR that builds the behaviour adds its own line,
//     with the code (a coder never edits tests/acceptance/). From then on its
//     tests are in every `go test ./...`.
//   - requireEnv makes the named PRs' tests run whatever the file says
//     ("pr2", "pr2,pr3", or "all"): the plan task's check sets it, so a
//     coder's check cannot pass by skipping.
//
// A test that runs needs the disposable broker (AGENTBUS_TEST_REDIS_URL);
// without one it skips, unless its PR is required, where it fails.
const (
	landedFile = "cmd/busmon/testdata/acceptance-landed"
	requireEnv = "AGENTBUS_ACCEPTANCE"
)

// knownPRs are the names a line of landedFile or requireEnv may hold.
var knownPRs = map[string]bool{
	"pr2": true, "pr3": true, "pr4": true, "pr5": true, "pr6": true,
	"pr7": true, "pr7b": true, "pr8": true, "pr9": true, "pr10": true,
	// The person's review of dev (2026-12-22-dev-review-design.md): §A to §C.
	"drA": true, "drB": true, "drC": true,
	// Its §E, the lsp badge, and §F, the merge card that leaves at once.
	"drE1": true, "drE2": true, "drF1": true, "drF2": true,
	// An ordinary PR's merge is confirmed with y or a click, not a typed yes.
	"mergeY": true,
	// Then Enter answers it too, and the arrows choose Merge or Cancel.
	"mergeEnter": true,
	// A declared wait with no question open is the agent's words, no decision.
	"falseWaiting": true,
	// The chat, simpler to read (2026-12-31-busmon-chat-simple-design.md §6): the
	// messages, when a report is read, the card, the merge on it, its Details.
	"cs1": true, "cs2": true, "cs3": true, "cs4": true, "cs5": true,
	// The question of a merge (2027-01-01-merge-box-design.md §7): two facts in the
	// queue, its window, the same facts on the chat's card.
	"mb1": true, "mb2": true, "mb3": true,
	// The chat's marks (2027-01-02-chat-marks-design.md §6): the message in question
	// with Ctrl+T, then the arrow and the line of what is new.
	"cm1": true, "cm2": true,
	// The machine limits in the settings (2026-12-31-machine-limits-settings-design.md).
	"ml1": true,
	// The update of the agents on one line (2027-01-01-drain-line-design.md §6): its
	// record (tests/acceptance/holderdrain), the row, the window.
	"dl1": true, "dl2": true, "dl3": true,
	// The code of a card (2027-01-02-code-of-card-design.md): the steps of a card in
	// progress, the sign and the page, reading at ease, the merge and the editor.
	"cc1": true, "cc2": true, "cc3": true, "cc4": true,
	// busmon's redesign (2026-12-28-busmon-redesign-build-plan.md §4), the Board:
	// the For you line, the cards' window, the chat beside the page.
	"uxB1": true, "uxB2": true, "uxB3": true,
	// Its §5, the Plan: the groups against the states, then their unfolding.
	"uxP1": true, "uxP2": true,
	// Its §6, the rest: the agents' views, the look, the movements, commands and
	// projects, Activity with History, settings and system, the keys.
	"uxR1": true, "uxR2": true, "uxR3": true, "uxR4": true, "uxR5": true, "uxR6": true, "uxR7": true,
}

// landed reads landedFile: the PR names it lists, unknown names reported.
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
		if !knownPRs[l] {
			t.Fatalf("%s: %q is not a known PR (knownPRs)", landedFile, l)
		}
		out[l] = true
	}
	return out
}

// required is the set requireEnv names; all is true for "all".
func required(t testing.TB) (set map[string]bool, all bool) {
	t.Helper()
	set = map[string]bool{}
	for _, p := range strings.Split(os.Getenv(requireEnv), ",") {
		p = strings.TrimSpace(p)
		switch {
		case p == "":
		case p == "all":
			all = true
		case knownPRs[p]:
			set[p] = true
		default:
			t.Fatalf("%s: %q is not a known PR (knownPRs, or all)", requireEnv, p)
		}
	}
	return set, all
}

// forPR gates a test on its PR: it skips when the PR has neither landed nor
// been required, and returns whether the PR is required (a missing broker is
// then a failure, not a skip).
func forPR(t *testing.T, pr string) (isRequired bool) {
	t.Helper()
	if !knownPRs[pr] {
		t.Fatalf("forPR(%q): not a known PR", pr)
	}
	req, all := required(t)
	if all || req[pr] {
		return true
	}
	if landed(t)[pr] {
		return false
	}
	t.Skipf("%s has not landed (%s) and %s does not require it", pr, landedFile, requireEnv)
	return false
}

// inForce reports whether pr's rules hold in this run: it has landed, or the
// run requires it. A landed test whose rule a later PR changes asks it which
// rule to hold, so that PR's coder edits no test.
func inForce(t testing.TB, pr string) bool {
	t.Helper()
	if !knownPRs[pr] {
		t.Fatalf("inForce(%q): not a known PR", pr)
	}
	req, all := required(t)
	return all || req[pr] || landed(t)[pr]
}

// TestLandedFileNamesKnownPRs: the gate's inputs hold only PR names, so a
// typo cannot silently keep a PR's tests skipped.
func TestLandedFileNamesKnownPRs(t *testing.T) {
	landed(t)
	required(t)
}
