package main

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/netbja/agent-bus-monitor/internal/bustest"
)

// gitRepo is a throwaway local repository with one commit; no remote.
func gitRepo(t *testing.T) (dir, head string) {
	t.Helper()
	dir = t.TempDir()
	run := func(args ...string) string {
		c := exec.Command("git", args...)
		c.Dir = dir
		c.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_SYSTEM=/dev/null",
			"GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@t", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@t")
		out, err := c.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	run("init", "-q", "-b", "main")
	if err := os.WriteFile(filepath.Join(dir, "f"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	run("add", "f")
	run("commit", "-q", "-m", "one")
	return dir, run("rev-parse", "HEAD")
}

// verdict --head (forge-delivery): the full SHA of a commit the reviewer's
// checkout holds; a short, unknown or malformed one is refused.
func TestResolveVerdictHead(t *testing.T) {
	dir, head := gitRepo(t)
	if got, err := resolveVerdictHead(dir, head); err != nil || got != head {
		t.Fatalf("full head = %q, %v", got, err)
	}
	for name, h := range map[string]string{
		"short":   head[:7],
		"unknown": strings.Repeat("ab", 20),
		"ref":     "main",
		"upper":   strings.ToUpper(head),
		"empty":   "",
	} {
		if _, err := resolveVerdictHead(dir, h); err == nil {
			t.Errorf("%s %q accepted", name, h)
		}
	}
}

// An inherited GIT_DIR or GIT_WORK_TREE never redirects the check to another
// repository (foureyes): the head is read in the checkout named.
func TestResolveVerdictHeadIgnoresInheritedGitDir(t *testing.T) {
	dir, head := gitRepo(t)
	other, _ := gitRepo(t)
	t.Setenv("GIT_DIR", filepath.Join(other, ".git"))
	t.Setenv("GIT_WORK_TREE", other)
	if got, err := resolveVerdictHead(dir, head); err != nil || got != head {
		t.Fatalf("with another GIT_DIR inherited = %q, %v", got, err)
	}
}

// An approval names the head it read (plan-lifecycle §A2): approve with no
// --head is refused, a reject with none recorded. A mission subject names
// its sha: no --head takes it, a differing --head is refused, the same one
// accepted.
func TestVerdictHeadFor(t *testing.T) {
	sha := strings.Repeat("a", 40)
	other := strings.Repeat("b", 40)
	resolve := func(s string) (string, error) { return s, nil }
	mission := "mission:chg/t1@" + sha
	for _, c := range []struct {
		name, subject, decision, flag, want, err string
	}{
		{"approve, no head", "pr-7", "approve", "", "", "an approval names the head it read: --head $(git rev-parse HEAD)"},
		{"approve, head", "pr-7", "approve", other, other, ""},
		{"reject, no head", "pr-7", "reject", "", "", ""},
		{"reject, head", "pr-7", "reject", other, other, ""},
		{"mission approve, no head", mission, "approve", "", sha, ""},
		{"mission reject, no head", mission, "reject", "", sha, ""},
		{"mission, same head", mission, "approve", sha, sha, ""},
		{"mission, other head", mission, "approve", other, "", "the subject names " + sha + ": --head must match it"},
		{"mission skipped, no head", "mission:chg/t1@skipped", "approve", "", "", "an approval names the head it read"},
		{"mission short sha, no head", "mission:chg/t1@abc123", "approve", "", "", "an approval names the head it read"},
		{"not a mission, a sha after @", "pr-7@" + sha, "approve", "", "", "an approval names the head it read"},
	} {
		got, err := verdictHeadFor(c.subject, c.decision, c.flag, resolve)
		if c.err != "" {
			if err == nil || !strings.Contains(err.Error(), c.err) {
				t.Errorf("%s: %q %v, want the refusal %q", c.name, got, err, c.err)
			}
			continue
		}
		if err != nil || got != c.want {
			t.Errorf("%s: %q %v, want %q", c.name, got, err, c.want)
		}
	}
	// A --head that does not resolve is refused as before.
	if _, err := verdictHeadFor("pr-7", "approve", other, func(string) (string, error) { return "", errors.New("not a commit") }); err == nil {
		t.Error("an unresolved --head accepted")
	}
}

// The built binary on a real broker (plan-lifecycle §A2): approve with no
// --head is refused and nothing is recorded; a reject with none is; a
// mission subject's approve records the subject's sha.
func TestVerdictCommandHeadRule(t *testing.T) {
	b, _ := bustest.Open(t)
	bin := filepath.Join(t.TempDir(), "agentbus")
	if out, err := runOut("go", "build", "-o", bin, "."); err != nil {
		t.Fatalf("build: %v %s", err, out)
	}
	home := t.TempDir()
	run := func(args ...string) (string, error) {
		cmd := exec.Command(bin, append([]string{"-p", b.Project()}, args...)...)
		cmd.Dir = home
		cmd.Env = []string{"PATH=/usr/bin:/bin", "HOME=" + home, "XDG_CONFIG_HOME=" + home, "REDIS_URL=" + os.Getenv("REDIS_URL"), "AGENT_BUS_AGENT=foureyes"}
		out, err := cmd.CombinedOutput()
		return string(out), err
	}
	ctx := context.Background()
	if out, err := run("verdict", "--subject", "s1", "coder", "approve", "looks", "fine"); err == nil || !strings.Contains(out, "an approval names the head it read") {
		t.Fatalf("a headless approve: %v %s", err, out)
	}
	if vs, err := b.Verdicts(ctx, "s1"); err != nil || len(vs) != 0 {
		t.Fatalf("recorded anyway: %+v %v", vs, err)
	}
	if out, err := run("verdict", "--subject", "s1", "--finding", "logic", "coder", "reject", "no"); err != nil {
		t.Fatalf("a headless reject: %v %s", err, out)
	}
	if vs, _ := b.Verdicts(ctx, "s1"); len(vs) != 1 || vs[0].Decision != "reject" || vs[0].Head != "" {
		t.Fatalf("the reject: %+v", vs)
	}
	sha := strings.Repeat("c", 40)
	subj := "mission:chg/t1@" + sha
	if out, err := run("verdict", "--subject", subj, "--ref", "chg-t1-1", "coder", "approve", "ok"); err != nil {
		t.Fatalf("a mission approve with no --head: %v %s", err, out)
	}
	if vs, _ := b.Verdicts(ctx, subj); len(vs) != 1 || vs[0].Head != sha {
		t.Fatalf("the mission approve: %+v", vs)
	}
}
