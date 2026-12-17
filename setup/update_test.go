package setup

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

func updateWorld(t *testing.T) (*Installer, *bytes.Buffer, *bytes.Buffer, *fakeRunner, *[]string) {
	t.Helper()
	in, _, f, _ := installWorld(t)
	var out, errw bytes.Buffer
	in.O = NewOutput(&out, &errw, false)
	g := "git -C " + in.Repo + " "
	f.cmds = map[string]fakeCmd{
		g + "diff --quiet":             {},
		g + "diff --cached --quiet":    {},
		g + "describe --tags --always": {out: "v1.0.0\n"},
		g + "rev-parse HEAD":           {out: "aaa\n"},
		g + "rev-parse --abbrev-ref --symbolic-full-name @{upstream}": {out: "origin/dev\n"},
		g + "fetch --quiet":                       {},
		g + "merge --ff-only --quiet @{upstream}": {},
	}
	var exec []string
	in.Exec = func(argv0 string, argv, env []string) error {
		exec = append([]string{argv0}, argv...)
		for _, e := range env {
			if strings.HasPrefix(e, "AGENTBUS_SETUP_FROM=") {
				exec = append(exec, e)
			}
		}
		return nil
	}
	return in, &out, &errw, f, &exec
}

func TestUpdateFastForwards(t *testing.T) {
	in, out, _, f, exec := updateWorld(t)
	g := "git -C " + in.Repo + " "
	f.outs = map[string][]string{g + "rev-parse HEAD": {"aaa\n", "bbb\n"}, g + "describe --tags --always": {"v1.0.0\n", "v1.1.0\n"}}
	f.cmds[g+"tag --merged HEAD --no-merged aaa --sort=v:refname"] = fakeCmd{out: "v1.0.1\nv1.1.0\n"}
	f.cmds[g+"diff --name-only aaa HEAD -- skills/"] = fakeCmd{out: "skills/agent-bus/SKILL.md\nskills/tdd/x.md\nskills/agent-bus/y\n"}
	_ = os.MkdirAll(in.Repo+"/docs/releases", 0o755)
	_ = os.WriteFile(in.Repo+"/docs/releases/v1.1.0.md", nil, 0o644)
	in.Opt.Yes, in.Opt.StartDocker, in.Opt.InstallSkills = true, false, true
	in.Script = "/r/setup.sh"
	if code := in.Update(context.Background()); code != 0 {
		t.Fatalf("exit %d", code)
	}
	want := "\n==> Agent Bus Monitor — update\n" +
		"    ✓ updated v1.0.0 -> v1.1.0 (see CHANGELOG.md)\n" +
		"    • v1.1.0: docs/releases/v1.1.0.md\n" +
		"    • skills changed: agent-bus tdd\n" +
		"    • agents to tell: agentbus roles skill-users agent-bus tdd (then a wake=no directive to re-invoke them)\n"
	if out.String() != want {
		t.Fatalf("got\n%s\nwant\n%s", out.String(), want)
	}
	if w := []string{"/r/setup.sh", "install", "--bin-dir", in.Opt.BinDir, "--no-docker", "--yes", "AGENTBUS_SETUP_FROM=v1.0.0"}; !reflect.DeepEqual(*exec, w) {
		t.Fatalf("exec %q", *exec)
	}
}

func TestUpdateUpToDateReinstalls(t *testing.T) {
	in, out, _, _, exec := updateWorld(t)
	in.Opt.InstallSkills, in.Opt.StartDocker, in.Opt.Force = false, true, true
	if code := in.Update(context.Background()); code != 0 {
		t.Fatalf("exit %d", code)
	}
	if out.String() != "\n==> Agent Bus Monitor — update\n    ✓ already up to date (v1.0.0); reinstalling\n" {
		t.Fatalf("%q", out.String())
	}
	if w := []string{in.Repo + "/setup.sh", "install", "--bin-dir", in.Opt.BinDir, "--force", "--no-skills", "AGENTBUS_SETUP_FROM=v1.0.0"}; !reflect.DeepEqual(*exec, w) {
		t.Fatalf("exec %q", *exec)
	}
}

func TestUpdateRefuses(t *testing.T) {
	// A dirty tree, staged or not.
	for _, k := range []string{"diff --quiet", "diff --cached --quiet"} {
		in, _, errw, f, exec := updateWorld(t)
		f.cmds["git -C "+in.Repo+" "+k] = fakeCmd{err: errors.New("1")}
		if code := in.Update(context.Background()); code != 1 || errw.String() != "\nerror: the repository has uncommitted changes; commit or stash them first\n" || len(*exec) != 0 {
			t.Fatalf("%d %q %q", code, errw.String(), *exec)
		}
	}
	// A failed fast-forward: its log, then the error.
	in, _, errw, f, exec := updateWorld(t)
	f.cmds["git -C "+in.Repo+" merge --ff-only --quiet @{upstream}"] = fakeCmd{err: errors.New("1"), out: "fatal: Not possible to fast-forward\n"}
	if code := in.Update(context.Background()); code != 1 || len(*exec) != 0 ||
		errw.String() != "      fatal: Not possible to fast-forward\n\nerror: git merge --ff-only @{upstream} failed (a diverged branch is never merged by setup)\n" {
		t.Fatalf("%d %q", code, errw.String())
	}
	// A branch with no upstream: nothing fetched, and the error says so.
	in, _, errw, f, exec = updateWorld(t)
	f.cmds["git -C "+in.Repo+" rev-parse --abbrev-ref --symbolic-full-name @{upstream}"] = fakeCmd{err: errors.New("128"), out: "fatal: no upstream configured for branch 'master'\n"}
	if code := in.Update(context.Background()); code != 1 || len(*exec) != 0 ||
		errw.String() != "\nerror: the branch has no upstream to fast-forward to; set one with git branch -u <remote>/<branch>\n" {
		t.Fatalf("no upstream: %d %q", code, errw.String())
	}
	for _, c := range f.ran {
		if strings.Contains(c, " fetch") || strings.Contains(c, " merge") {
			t.Fatalf("no upstream, yet ran %q", c)
		}
	}
	// A dry run fetches nothing.
	in, out, _, f, exec := updateWorld(t)
	delete(f.cmds, "git -C "+in.Repo+" fetch --quiet")
	delete(f.cmds, "git -C "+in.Repo+" merge --ff-only --quiet @{upstream}")
	in.Opt.DryRun = true
	if code := in.Update(context.Background()); code != 0 || len(*exec) != 0 || !strings.HasSuffix(out.String(), "    • [dry-run] would run git fetch, then git merge --ff-only @{upstream}, in "+in.Repo+", then install\n") {
		t.Fatalf("%d %q", code, out.String())
	}
}

// setup-update-fetch-race: git pull merges what FETCH_HEAD marks for merge,
// and an agent's git fetch in the same checkout rewrites FETCH_HEAD between
// pull's fetch and its merge ("fatal: Cannot fast-forward to multiple
// branches"). Update fetches, then fast-forwards to the branch's upstream
// ref, never FETCH_HEAD; no pull.
func TestUpdateMergesTheUpstreamRefNotFetchHead(t *testing.T) {
	in, _, _, f, exec := updateWorld(t)
	if code := in.Update(context.Background()); code != 0 || len(*exec) == 0 {
		t.Fatalf("exit %d, exec %q", code, *exec)
	}
	g := "git -C " + in.Repo + " "
	var net []string
	for _, c := range f.ran {
		if strings.HasPrefix(c, g+"fetch") || strings.HasPrefix(c, g+"merge") || strings.HasPrefix(c, g+"pull") {
			net = append(net, strings.TrimPrefix(c, g))
		}
	}
	if w := []string{"fetch --quiet", "merge --ff-only --quiet @{upstream}"}; !reflect.DeepEqual(net, w) {
		t.Fatalf("ran %q, want %q", net, w)
	}
}

// A fetch that loses a ref lock to a concurrent fetch is tried again, three
// times in all; a fetch failing every time stops the update before any merge.
func TestUpdateRetriesAFailedFetch(t *testing.T) {
	defer func(p time.Duration) { fetchRetryPause = p }(fetchRetryPause)
	fetchRetryPause = 0
	g := func(in *Installer) string { return "git -C " + in.Repo + " " }
	count := func(f *fakeRunner, cmd string) int {
		n := 0
		for _, c := range f.ran {
			if c == cmd {
				n++
			}
		}
		return n
	}
	lock := errors.New("1")
	in, _, _, f, exec := updateWorld(t)
	f.errs = map[string][]error{g(in) + "fetch --quiet": {lock, lock, nil}}
	if code := in.Update(context.Background()); code != 0 || len(*exec) == 0 {
		t.Fatalf("two lost fetches then one: exit %d, exec %q", code, *exec)
	}
	if n, m := count(f, g(in)+"fetch --quiet"), count(f, g(in)+"merge --ff-only --quiet @{upstream}"); n != 3 || m != 1 {
		t.Fatalf("%d fetches, %d merges, want 3 and 1", n, m)
	}
	in, _, errw, f, exec := updateWorld(t)
	f.cmds[g(in)+"fetch --quiet"] = fakeCmd{err: lock, out: "error: cannot lock ref 'refs/remotes/origin/dev'\n"}
	if code := in.Update(context.Background()); code != 1 || len(*exec) != 0 ||
		errw.String() != "      error: cannot lock ref 'refs/remotes/origin/dev'\n\nerror: git fetch failed 3 times; nothing was merged\n" {
		t.Fatalf("%d %q", code, errw.String())
	}
	if n, m := count(f, g(in)+"fetch --quiet"), count(f, g(in)+"merge --ff-only --quiet @{upstream}"); n != 3 || m != 0 {
		t.Fatalf("%d fetches, %d merges, want 3 and 0", n, m)
	}
}

// The race itself, with git: another process fetches two branches in the
// same checkout while Update runs, each time with a new commit upstream.
// git pull failed here ("Cannot fast-forward to multiple branches", 83 of
// 200 on git 2.56); Update fast-forwards every time.
func TestUpdateSurvivesAConcurrentFetch(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("no git")
	}
	defer func(p time.Duration) { fetchRetryPause = p }(fetchRetryPause)
	fetchRetryPause = 50 * time.Millisecond
	root := t.TempDir()
	git := func(dir string, args ...string) string {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", dir, "-c", "user.name=t", "-c", "user.email=t@t", "-c", "commit.gpgsign=false"}, args...)...)
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	origin, seed, co := filepath.Join(root, "origin.git"), filepath.Join(root, "seed"), filepath.Join(root, "co")
	git(root, "init", "-q", "--bare", "-b", "dev", origin)
	git(root, "init", "-q", "-b", "dev", seed)
	git(seed, "remote", "add", "origin", origin)
	git(seed, "commit", "-q", "--allow-empty", "-m", "a")
	git(seed, "push", "-q", "origin", "dev")
	git(seed, "push", "-q", "origin", "dev:other")
	git(root, "clone", "-q", "-b", "dev", origin, co)

	stop := make(chan struct{})
	done := make(chan struct{})
	go func() { // an agent's fetch in the person's checkout
		defer close(done)
		for {
			select {
			case <-stop:
				return
			default:
				_ = exec.Command("git", "-C", co, "fetch", "-q", "origin", "dev", "other").Run()
			}
		}
	}()
	defer func() { close(stop); <-done }()

	for i := range 40 {
		git(seed, "commit", "-q", "--allow-empty", "-m", fmt.Sprintf("c%d", i))
		git(seed, "push", "-q", "origin", "dev")
		var out, errw bytes.Buffer
		in := &Installer{R: gitRunner{}, O: NewOutput(&out, &errw, false), Repo: co, Opt: Options{BinDir: t.TempDir()},
			Exec: func(string, []string, []string) error { return nil }}
		if code := in.Update(context.Background()); code != 0 {
			t.Fatalf("update %d: exit %d\n%s%s", i, code, out.String(), errw.String())
		}
		if got, want := git(co, "rev-parse", "HEAD"), git(seed, "rev-parse", "HEAD"); got != want {
			t.Fatalf("update %d: HEAD %s, want upstream's %s", i, got, want)
		}
	}
}
