package main

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"

	"github.com/netbja/agent-bus-monitor/bus"
)

// resolveVerdictHead is verdict --head's value (forge-delivery): a full SHA
// that names a commit in the reviewer's checkout dir, returned as git prints
// it. A short SHA, a ref name or one the checkout does not hold is refused:
// the head binds a delivery to exactly what the reviewer read.
func resolveVerdictHead(dir, sha string) (string, error) {
	if !bus.ValidHead(sha) {
		return "", fmt.Errorf("--head must be the full commit SHA you read (git rev-parse HEAD), not %q", sha)
	}
	c := exec.Command("git", "rev-parse", "--verify", "--quiet", sha+"^{commit}")
	c.Dir = dir
	// The checkout in dir, never one an inherited GIT_DIR or GIT_WORK_TREE names.
	for _, kv := range os.Environ() {
		if !strings.HasPrefix(kv, "GIT_DIR=") && !strings.HasPrefix(kv, "GIT_WORK_TREE=") {
			c.Env = append(c.Env, kv)
		}
	}
	out, err := c.Output()
	if err != nil {
		return "", fmt.Errorf("--head %s is not a commit in this checkout", sha)
	}
	if got := strings.TrimSpace(string(out)); got != sha {
		return "", fmt.Errorf("--head %s resolves to %s here", sha, got)
	}
	return sha, nil
}

// missionSubjectSHA is the full sha a mission subject names
// (mission:<change>/<id>@<sha>), "" for any other subject.
func missionSubjectSHA(subject string) string {
	if !strings.HasPrefix(subject, "mission:") {
		return ""
	}
	_, sha, ok := strings.Cut(subject, "@")
	if !ok || !bus.ValidHead(sha) {
		return ""
	}
	return sha
}

// verdictHeadFor is the head a verdict records (plan-lifecycle §A2): an
// approval names the head it read, so approve with no --head is refused;
// a reject may omit it. A mission subject names its full sha: with no
// --head that sha is the head (a challenge text sent before the rule is
// still answered), and a --head that differs is refused. resolve checks a
// given --head (resolveVerdictHead in the reviewer's checkout).
func verdictHeadFor(subject, decision, flag string, resolve func(string) (string, error)) (string, error) {
	sha := missionSubjectSHA(subject)
	if flag == "" {
		if sha != "" {
			return sha, nil
		}
		if decision == "approve" {
			return "", errors.New("an approval names the head it read: --head $(git rev-parse HEAD)")
		}
		return "", nil
	}
	head, err := resolve(flag)
	if err != nil {
		return "", err
	}
	if sha != "" && head != sha {
		return "", fmt.Errorf("the subject names %s: --head must match it", sha)
	}
	return head, nil
}
