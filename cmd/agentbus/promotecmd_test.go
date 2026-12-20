package main

import (
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/netbja/agent-bus-monitor/bus"
)

const pcSha = "4aa07cdd0123456789abcdef0123456789abcdef"

type fakePromoter struct {
	proposed, approved int
	sha                string
	count              int
	check              []string
	actor, ref         string
	err                error
}

func (f *fakePromoter) ProposePromotion(_ context.Context, sha string, count int, check []string) (string, error) {
	f.proposed++
	f.sha, f.count, f.check = sha, count, check
	return "1796800000000-0", f.err
}

func (f *fakePromoter) PromotionApproved(_ context.Context, actor, sha, ref string) (bus.PromoteRecord, error) {
	f.approved++
	f.actor, f.sha, f.ref = actor, sha, ref
	return bus.PromoteRecord{Ask: ref, Sha: sha, Count: 122}, f.err
}

// pcCount is the git reader: 122 commits ahead of origin/main, or err.
func pcCount(err error) func(context.Context, string) (int, error) {
	return func(_ context.Context, sha string) (int, error) {
		if err != nil {
			return 0, err
		}
		return 122, nil
	}
}

func pcCheckFile(t *testing.T, body string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "check.txt")
	if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

// Any caller but master is refused before anything is read or written.
func TestPromoteRefusesAnAgentCaller(t *testing.T) {
	file := pcCheckFile(t, "62 packages ok\n")
	for _, agent := range []string{"coder", "foureyes", "docs", ""} {
		for _, args := range [][]string{{"propose", pcSha, "--check", file}, {"approved", pcSha, "1796800000000-0"}} {
			f := &fakePromoter{}
			var out, errw bytes.Buffer
			if code := runPromote(context.Background(), f, mcEnv(agent), pcCount(nil), args, &out, &errw); code != 1 || f.proposed+f.approved != 0 {
				t.Fatalf("%q %v: exit %d, %d calls; %s", agent, args, code, f.proposed+f.approved, errw.String())
			}
			if !strings.Contains(errw.String(), "master's") {
				t.Fatalf("%q: %s", agent, errw.String())
			}
		}
	}
}

func TestPromoteUsage(t *testing.T) {
	file := pcCheckFile(t, "ok\n")
	for _, args := range [][]string{nil, {"propose"}, {"propose", pcSha}, {"propose", pcSha, "--check"}, {"propose", pcSha[:12], "--check", file},
		{"propose", strings.ToUpper(pcSha), "--check", file}, {"propose", pcSha, "--check", file, "extra"}, {"approved", pcSha}, {"approved", pcSha[:12], "r"},
		{"approved", pcSha, "r", "extra"}, {"approve", pcSha, "r"}, {"withdraw"}} {
		f := &fakePromoter{}
		var out, errw bytes.Buffer
		if code := runPromote(context.Background(), f, mcEnv("master"), pcCount(nil), args, &out, &errw); code != 2 || f.proposed+f.approved != 0 {
			t.Fatalf("%v: exit %d, %d calls", args, code, f.proposed+f.approved)
		}
	}
}

// propose reads the check's lines from the file (the trailing newline and
// blank lines dropped), counts the commits ahead of origin/main, and says
// what master does next.
func TestPromoteProposeMaster(t *testing.T) {
	f := &fakePromoter{}
	var out, errw bytes.Buffer
	file := pcCheckFile(t, "check green: 62 packages\r\n\nrelease gate ok\nupdate from v0.35 ok\n\n")
	if code := runPromote(context.Background(), f, mcEnv("master"), pcCount(nil), []string{"propose", pcSha, "--check", file}, &out, &errw); code != 0 {
		t.Fatalf("exit %d: %s", code, errw.String())
	}
	if f.sha != pcSha || f.count != 122 || strings.Join(f.check, "|") != "check green: 62 packages|release gate ok|update from v0.35 ok" {
		t.Fatalf("proposed %q %d %q", f.sha, f.count, f.check)
	}
	for _, w := range []string{"1796800000000-0", "promote approved " + pcSha + " 1796800000000-0", "busmon"} {
		if !strings.Contains(out.String(), w) {
			t.Errorf("output lacks %q: %s", w, out.String())
		}
	}
}

// propose refuses, writing nothing, when git cannot count (main is not an
// ancestor: no fast-forward), the file cannot be read, or the bus refuses.
func TestPromoteProposeRefusals(t *testing.T) {
	file := pcCheckFile(t, "ok\n")
	for _, c := range []struct {
		name  string
		count func(context.Context, string) (int, error)
		file  string
		err   error
	}{
		{"git", pcCount(errors.New("origin/main is not an ancestor of it: not a fast-forward")), file, nil},
		{"file", pcCount(nil), filepath.Join(t.TempDir(), "none"), nil},
		{"bus", pcCount(nil), file, errors.New("the check has 1 to 12 lines, not 13")},
	} {
		f := &fakePromoter{err: c.err}
		var out, errw bytes.Buffer
		code := runPromote(context.Background(), f, mcEnv("master"), c.count, []string{"propose", pcSha, "--check", c.file}, &out, &errw)
		if code != 1 || errw.Len() == 0 {
			t.Errorf("%s: exit %d: %s", c.name, code, errw.String())
		}
		if c.name != "bus" && f.proposed != 0 {
			t.Errorf("%s: proposed", c.name)
		}
	}
}

// approved: exit 0 on a pass (push that sha and nothing newer), 1 with the
// reason on a refusal.
func TestPromoteApprovedMaster(t *testing.T) {
	f := &fakePromoter{}
	var out, errw bytes.Buffer
	if code := runPromote(context.Background(), f, mcEnv("master"), pcCount(nil), []string{"approved", pcSha, "1796800000000-0"}, &out, &errw); code != 0 {
		t.Fatalf("exit %d: %s", code, errw.String())
	}
	if f.actor != "master" || f.sha != pcSha || f.ref != "1796800000000-0" || !strings.Contains(out.String(), pcSha) || !strings.Contains(out.String(), "nothing newer") {
		t.Fatalf("%+v: %s", f, out.String())
	}
	f = &fakePromoter{err: bus.ErrPromoteNoApproval}
	out.Reset()
	if code := runPromote(context.Background(), f, mcEnv("master"), pcCount(nil), []string{"approved", pcSha, "1796800000000-0"}, &out, &errw); code != 1 ||
		!strings.Contains(errw.String(), "push nothing") {
		t.Fatalf("exit %d: %s", code, errw.String())
	}
}

// promoteCount on a real repository: dev two commits ahead of origin/main
// counts 2; a sha that diverged from main is refused as no fast-forward.
func TestPromoteCountGit(t *testing.T) {
	dir := t.TempDir()
	git := func(args ...string) string {
		t.Helper()
		c := exec.Command("git", append([]string{"-C", dir, "-c", "user.name=t", "-c", "user.email=t@t", "-c", "commit.gpgsign=false"}, args...)...)
		c.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_NOSYSTEM=1")
		out, err := c.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	git("init", "-q", "-b", "dev")
	git("commit", "-q", "--allow-empty", "-m", "base")
	git("update-ref", "refs/remotes/origin/main", "HEAD")
	git("commit", "-q", "--allow-empty", "-m", "one")
	git("commit", "-q", "--allow-empty", "-m", "two")
	ahead := git("rev-parse", "HEAD")
	git("checkout", "-q", "-b", "side", "origin/main")
	git("commit", "-q", "--allow-empty", "-m", "side")
	git("update-ref", "refs/remotes/origin/main", "HEAD")
	side := ahead // now diverged: main moved to side's commit
	t.Chdir(dir)
	if _, err := promoteCount(context.Background(), side); err == nil || !strings.Contains(err.Error(), "not a fast-forward") {
		t.Fatalf("diverged: %v", err)
	}
	git("update-ref", "refs/remotes/origin/main", git("rev-parse", "dev~2"))
	n, err := promoteCount(context.Background(), ahead)
	if err != nil || n != 2 {
		t.Fatalf("ahead: %d %v", n, err)
	}
}
