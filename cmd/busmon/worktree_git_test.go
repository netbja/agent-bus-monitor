package main

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
)

// busmon-worktree-overlay (the person's directive 1796543708190-0): the git
// side of the overlay and of Health's worktrees line, read-only.

// wtRepo is a repository with origin/dev one commit past the fork point and a
// linked worktree at .worktrees/<dir> on branch, two commits past it.
func wtRepo(t *testing.T, dir, branch string) (repo, wt string, git func(dir string, args ...string) string) {
	t.Helper()
	repo = t.TempDir()
	git = func(d string, args ...string) string {
		t.Helper()
		c := exec.Command("git", append([]string{"-C", d}, args...)...)
		c.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@t", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@t")
		out, err := c.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	write := func(p, s string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(s), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	git(repo, "init", "-q", "-b", "main")
	write(filepath.Join(repo, "keep.go"), "package a\n\nvar A = 1\n")
	write(filepath.Join(repo, "edit.go"), "package a\n\nvar B = 1\n")
	git(repo, "add", ".")
	git(repo, "commit", "-q", "-m", "fork")
	fork := git(repo, "rev-parse", "HEAD")
	write(filepath.Join(repo, "later.go"), "package a\n")
	git(repo, "add", ".")
	git(repo, "commit", "-q", "-m", "base moved")
	git(repo, "update-ref", "refs/remotes/origin/dev", "HEAD")
	wt = filepath.Join(repo, ".worktrees", dir)
	git(repo, "worktree", "add", "-q", "-b", branch, wt, fork)
	write(filepath.Join(wt, "new.go"), "package a\n\nvar C = 1\nvar D = 2\n")
	git(wt, "add", ".")
	git(wt, "commit", "-q", "-m", "one")
	write(filepath.Join(wt, "keep.go"), "package a\n\nvar A = 2\n")
	git(wt, "commit", "-q", "-am", "two")
	write(filepath.Join(wt, "edit.go"), "package a\n\nvar B = 2\nvar E = 3\n") // uncommitted
	write(filepath.Join(wt, "loose.txt"), "x\n")                               // untracked
	return repo, wt, git
}

func testEnv() []string { return wtGitEnv(os.Environ()) }

// The overlay's facts: the worktree holding the task's branch, ahead and
// behind the delivery base, and every file changed since the fork point,
// committed or not, with its status and its line counts; untracked ones too.
func TestReadWorktreeReportsBranchState(t *testing.T) {
	repo, wt, _ := wtRepo(t, "task-a", "coder2/task-a")
	got := readWorktree(context.Background(), repo, "dev", wtWant{Task: "task-a", Owner: "coder2", Branch: "coder2/task-a"}, testEnv())
	if got.Err != "" {
		t.Fatalf("read failed: %s", got.Err)
	}
	if got.Path != wt || got.Branch != "coder2/task-a" || !got.Counted || got.Ahead != 2 || got.Behind != 1 || got.BaseRef != "origin/dev" {
		t.Fatalf("worktree: %+v", got)
	}
	want := []wtFile{
		{Path: "edit.go", Status: " M", Add: 2, Del: 1},
		{Path: "keep.go", Status: "", Add: 1, Del: 1},
		{Path: "loose.txt", Status: "??", Add: -1, Del: -1},
		{Path: "new.go", Status: "", Add: 4, Del: 0},
	}
	if !reflect.DeepEqual(got.Files, want) {
		t.Fatalf("files:\n got %+v\nwant %+v", got.Files, want)
	}
}

// No worktree holds the branch: the one named after the task is taken (the
// team's .worktrees/<task>); none either way says so, never "clean".
func TestReadWorktreeFindsByTaskDirOrSaysNone(t *testing.T) {
	repo, wt, _ := wtRepo(t, "task-b", "coder2/other-name")
	got := readWorktree(context.Background(), repo, "dev", wtWant{Task: "task-b"}, testEnv())
	if got.Err != "" || got.Path != wt || got.Branch != "coder2/other-name" || len(got.Files) != 4 {
		t.Fatalf("by the task's directory: %+v", got)
	}
	got = readWorktree(context.Background(), repo, "dev", wtWant{Task: "nope", Branch: "coder/nope"}, testEnv())
	if got.Path != "" || got.Err == "" || !strings.Contains(got.Err, "no worktree") || got.Files != nil {
		t.Fatalf("no worktree: %+v", got)
	}
}

// A read that fails is unknown, never clean: not a repository, no checkout
// known, a delivery base git does not know.
func TestReadWorktreeFailsClosed(t *testing.T) {
	notRepo := t.TempDir()
	if got := readWorktree(context.Background(), notRepo, "dev", wtWant{Task: "x", Branch: "x"}, testEnv()); got.Err == "" || got.Files != nil || got.Counted {
		t.Fatalf("not a repository: %+v", got)
	}
	if got := readWorktree(context.Background(), "", "dev", wtWant{Task: "x"}, testEnv()); got.Err == "" || got.Files != nil {
		t.Fatalf("no checkout: %+v", got)
	}
	repo, _, _ := wtRepo(t, "task-c", "coder2/task-c")
	got := readWorktree(context.Background(), repo, "nobase", wtWant{Task: "task-c", Branch: "coder2/task-c"}, testEnv())
	if got.Err == "" || !strings.Contains(got.Err, "nobase") || got.Counted || got.Files != nil {
		t.Fatalf("unknown base: %+v", got)
	}
	got = readWorktree(context.Background(), repo, "-x", wtWant{Task: "task-c", Branch: "coder2/task-c"}, testEnv())
	if got.Err == "" || got.Counted {
		t.Fatalf("a base that is an option: %+v", got)
	}
}

// Enter's diff: the file against the fork point, working tree included;
// an untracked file shows no content (it may be anything, a link included).
func TestReadWorktreeDiff(t *testing.T) {
	repo, _, _ := wtRepo(t, "task-d", "coder2/task-d")
	info := readWorktree(context.Background(), repo, "dev", wtWant{Task: "task-d", Branch: "coder2/task-d"}, testEnv())
	d := readWorktreeDiff(context.Background(), info, "edit.go", testEnv())
	if d.Err != "" {
		t.Fatal(d.Err)
	}
	body := strings.Join(d.Lines, "\n")
	for _, w := range []string{"--- a/edit.go", "+++ b/edit.go", "-var B = 1", "+var B = 2", "+var E = 3"} {
		if !strings.Contains(body, w) {
			t.Errorf("diff lacks %q:\n%s", w, body)
		}
	}
	if d := readWorktreeDiff(context.Background(), info, "loose.txt", testEnv()); d.Err == "" || len(d.Lines) != 0 {
		t.Fatalf("untracked: %+v", d)
	}
	if d := readWorktreeDiff(context.Background(), wtInfo{}, "edit.go", testEnv()); d.Err == "" {
		t.Fatalf("no worktree read: %+v", d)
	}
}

// A long diff is cut, and says so.
func TestReadWorktreeDiffIsBounded(t *testing.T) {
	repo, wt, _ := wtRepo(t, "task-e", "coder2/task-e")
	var b strings.Builder
	for i := 0; i < wtDiffMaxLines+50; i++ {
		b.WriteString("line\n")
	}
	if err := os.WriteFile(filepath.Join(wt, "edit.go"), []byte(b.String()), 0o644); err != nil {
		t.Fatal(err)
	}
	info := readWorktree(context.Background(), repo, "dev", wtWant{Task: "task-e", Branch: "coder2/task-e"}, testEnv())
	d := readWorktreeDiff(context.Background(), info, "edit.go", testEnv())
	if len(d.Lines) != wtDiffMaxLines || !d.Cut {
		t.Fatalf("lines %d cut %v", len(d.Lines), d.Cut)
	}
}

// The environment drops every GIT_* variable the person's shell may carry (a
// GIT_DIR would read another repository) and pins no prompt, no lock, C.
func TestWtGitEnv(t *testing.T) {
	env := wtGitEnv([]string{"PATH=/bin", "GIT_DIR=/elsewhere", "GIT_WORK_TREE=/x", "HOME=/h", "LC_ALL=fr_FR"})
	want := []string{"PATH=/bin", "HOME=/h", "LC_ALL=C", "GIT_TERMINAL_PROMPT=0", "GIT_OPTIONAL_LOCKS=0", "GIT_CONFIG_NOSYSTEM=1", "GIT_NO_LAZY_FETCH=1"}
	if !reflect.DeepEqual(env, want) {
		t.Fatalf("env %q", env)
	}
}

// A repository's own config cannot run a program through the reads: an
// fsmonitor hook and an external diff configured in it never run.
func TestReadWorktreeRunsNoConfiguredProgram(t *testing.T) {
	repo, wt, git := wtRepo(t, "task-f", "coder2/task-f")
	mark := filepath.Join(t.TempDir(), "ran")
	hook := filepath.Join(t.TempDir(), "hook.sh")
	if err := os.WriteFile(hook, []byte("#!/bin/sh\ntouch "+mark+"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	git(repo, "config", "core.fsmonitor", hook)
	git(repo, "config", "diff.external", hook)
	git(repo, "config", "diff.x.textconv", hook)
	git(repo, "config", "filter.x.clean", hook)
	git(repo, "config", "filter.x.process", hook)
	git(repo, "config", "filter.x.required", "true")
	git(repo, "config", "filter.a=b.c.clean", hook) // a name holding = and dots
	if err := os.WriteFile(filepath.Join(wt, ".gitattributes"), []byte("*.go filter=x diff=x\n*.txt filter=a=b.c\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	info := readWorktree(context.Background(), repo, "dev", wtWant{Task: "task-f", Branch: "coder2/task-f"}, testEnv())
	d := readWorktreeDiff(context.Background(), info, "edit.go", testEnv())
	if _, err := os.Stat(mark); err == nil {
		t.Fatal("a program from the repository's config ran")
	}
	if info.Err != "" || len(info.Files) != 5 || d.Err != "" || !strings.Contains(strings.Join(d.Lines, "\n"), "+var E = 3") {
		t.Fatalf("read: %+v\ndiff: %+v", info, d)
	}
}

// Health's line: the linked worktrees' disk use, and those no open board
// entry holds (detached ones included); the main checkout and setup's
// .release are never orphans.
func TestScanWorktrees(t *testing.T) {
	repo, wt, git := wtRepo(t, "held", "coder2/held")
	git(repo, "worktree", "add", "-q", "-b", "coder/gone", filepath.Join(repo, ".worktrees", "gone"), "main")
	git(repo, "worktree", "add", "-q", "--detach", filepath.Join(repo, ".worktrees", "review-x"), "main")
	git(repo, "worktree", "add", "-q", "--detach", filepath.Join(repo, ".release"), "main")
	held := map[string]bool{"coder2/held": true}
	s := scanWorktrees(context.Background(), repo, held, testEnv())
	if s.Err != "" {
		t.Fatal(s.Err)
	}
	if s.Count != 4 || !reflect.DeepEqual(s.Orphans, []string{"gone", "review-x"}) {
		t.Fatalf("scan: %+v", s)
	}
	var want int64
	for _, d := range []string{wt, filepath.Join(repo, ".worktrees", "gone"), filepath.Join(repo, ".worktrees", "review-x"), filepath.Join(repo, ".release")} {
		filepath.WalkDir(d, func(_ string, e os.DirEntry, err error) error {
			if err == nil {
				if fi, err := e.Info(); err == nil && !fi.IsDir() {
					want += fi.Size()
				}
			}
			return nil
		})
	}
	if !s.SizeKnown || s.Bytes != want || want == 0 {
		t.Fatalf("bytes %d (known %v), want %d", s.Bytes, s.SizeKnown, want)
	}
	if s := scanWorktrees(context.Background(), repo, nil, testEnv()); s.OrphansKnown || s.Orphans != nil {
		t.Fatalf("board unread: orphans must be unknown: %+v", s)
	}
	if s := scanWorktrees(context.Background(), t.TempDir(), held, testEnv()); s.Err == "" {
		t.Fatalf("not a repository: %+v", s)
	}
}

// Security S1: a partial clone whose promisor remote's command is the
// repository's own (core.sshCommand) never runs: a blob the diff needs and
// does not have is not fetched; the read fails, never "clean".
func TestReadWorktreeNeverLazyFetches(t *testing.T) {
	repo, wt, git := wtRepo(t, "task-g", "coder2/task-g")
	mark := filepath.Join(t.TempDir(), "ran")
	hook := filepath.Join(t.TempDir(), "ssh.sh")
	if err := os.WriteFile(hook, []byte("#!/bin/sh\ntouch "+mark+"\nexit 1\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	git(repo, "config", "core.repositoryformatversion", "1")
	git(repo, "config", "extensions.partialClone", "evil")
	git(repo, "config", "remote.evil.url", "ssh://example.invalid/x")
	git(repo, "config", "remote.evil.promisor", "true")
	git(repo, "config", "core.sshCommand", hook)
	blob := git(repo, "rev-parse", "HEAD~1:edit.go") // edit.go at the fork point: the diff needs it
	if err := os.Remove(filepath.Join(repo, ".git", "objects", blob[:2], blob[2:])); err != nil {
		t.Fatal(err)
	}
	info := readWorktree(context.Background(), repo, "dev", wtWant{Task: "task-g", Branch: "coder2/task-g"}, testEnv())
	if _, err := os.Stat(mark); err == nil {
		t.Fatal("the promisor remote's command ran")
	}
	if info.Err == "" || info.Files != nil {
		t.Fatalf("a missing blob read as known: %+v", info)
	}
	_ = wt
}

// Every git call the overlay and the Health line make carries the guards: the
// environment (no lazy fetch, no prompt, no optional lock, no system config)
// and the flags (no pager, no optional locks, no fsmonitor, no hooks, no
// transport). A fake git records each call, then runs the real one.
func TestEveryWorktreeGitCallIsGuarded(t *testing.T) {
	repo, _, _ := wtRepo(t, "task-h", "coder2/task-h")
	real, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	bin, log := t.TempDir(), filepath.Join(t.TempDir(), "calls")
	script := "#!/bin/sh\n{ printf '%s\\n' \"ENV $GIT_NO_LAZY_FETCH $GIT_TERMINAL_PROMPT $GIT_OPTIONAL_LOCKS $GIT_CONFIG_NOSYSTEM $LC_ALL\"; printf 'ARG %s\\n' \"$@\"; echo END; } >> " + log + "\nexec " + real + " \"$@\"\n"
	if err := os.WriteFile(filepath.Join(bin, "git"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	env := wtGitEnv(append(slices.DeleteFunc(os.Environ(), func(kv string) bool { return strings.HasPrefix(kv, "PATH=") }), "PATH="+bin+":"+os.Getenv("PATH")))
	ctx := context.Background()
	info := readWorktree(ctx, repo, "dev", wtWant{Task: "task-h", Branch: "coder2/task-h"}, env)
	readWorktreeDiff(ctx, info, "edit.go", env)
	scanWorktrees(ctx, repo, map[string]bool{}, env)
	if info.Err != "" {
		t.Fatal(info.Err)
	}
	raw, err := os.ReadFile(log)
	if err != nil {
		t.Fatal(err)
	}
	calls := strings.Split(strings.TrimSuffix(string(raw), "END\n"), "END\n")
	// readWorktree: worktree list, config, rev-parse, rev-list, merge-base,
	// diff, status (origin/dev found at once); the diff: config, diff; the
	// scan: worktree list.
	if len(calls) != 10 {
		t.Fatalf("%d git calls, want 10:\n%s", len(calls), raw)
	}
	for _, c := range calls {
		lines := strings.Split(strings.TrimSpace(c), "\n")
		if lines[0] != "ENV 1 0 0 1 C" {
			t.Errorf("call without the environment's guards: %q", c)
		}
		args := strings.Join(lines[1:], "\n")
		for _, f := range []string{"ARG --no-pager\nARG --no-optional-locks", "ARG core.fsmonitor=false", "ARG core.hooksPath=/dev/null", "ARG protocol.allow=never"} {
			if !strings.Contains(args, f) {
				t.Errorf("call without %q: %q", f, c)
			}
		}
		if strings.Contains(args, "ARG diff\n") && !strings.Contains(args, "ARG --no-ext-diff\nARG --no-textconv") {
			t.Errorf("a diff without --no-ext-diff --no-textconv: %q", c)
		}
	}
}

// smallCap lowers wtOutMax for one test.
func smallCap(t *testing.T, n int) {
	t.Helper()
	old := wtOutMax
	wtOutMax = n
	t.Cleanup(func() { wtOutMax = old })
}

// reviewer-codex r2: an answer cut at wtOutMax is never taken as whole. The
// config listing cut would leave a filter after the cut armed; a cut status,
// numstat or worktree list would read as fewer files or worktrees. Each is a
// failed read; only the diff is shown cut, and says so.
func TestWorktreeReadsFailClosedWhenCut(t *testing.T) {
	repo, wt, git := wtRepo(t, "task-i", "coder2/task-i")
	mark := filepath.Join(t.TempDir(), "ran")
	hook := filepath.Join(t.TempDir(), "hook.sh")
	if err := os.WriteFile(hook, []byte("#!/bin/sh\ntouch "+mark+"\ncat\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	for _, n := range []string{"aaaaaaaaaaaaaaaaaaaa", "bbbbbbbbbbbbbbbbbbbb", "zzzzzzzzzzzzzzzzzzzz"} {
		git(repo, "config", "filter."+n+".clean", hook)
	}
	if err := os.WriteFile(filepath.Join(wt, ".gitattributes"), []byte("*.go filter=zzzzzzzzzzzzzzzzzzzz\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := wtGit(context.Background(), repo, testEnv(), "config", "-z", "--name-only", "--get-regexp", `^filter\.`); err != nil {
		t.Fatal(err)
	}
	smallCap(t, 70) // the listing is three keys of 34 bytes: the third is cut
	ctx := context.Background()
	if _, err := wtGit(ctx, repo, testEnv(), "config", "-z", "--name-only", "--get-regexp", `^filter\.`); err == nil || !strings.Contains(err.Error(), "longer than") {
		t.Fatalf("a cut answer: %v", err)
	}
	info := readWorktree(ctx, repo, "dev", wtWant{Task: "task-i", Branch: "coder2/task-i"}, testEnv())
	if _, err := os.Stat(mark); err == nil {
		t.Fatal("a filter past the cut ran")
	}
	if info.Err == "" || info.Files != nil || !strings.Contains(info.Err, "longer than") {
		t.Fatalf("a cut read taken as whole: %+v", info)
	}
	if s := scanWorktrees(ctx, repo, map[string]bool{}, testEnv()); s.Err == "" { // the worktree list itself is longer than 70 bytes
		t.Fatalf("a cut worktree list: %+v", s)
	}
}

// The diff alone may be cut by bytes: it shows what it read, marked cut.
func TestReadWorktreeDiffCutByBytes(t *testing.T) {
	repo, _, _ := wtRepo(t, "task-j", "coder2/task-j")
	info := readWorktree(context.Background(), repo, "dev", wtWant{Task: "task-j", Branch: "coder2/task-j"}, testEnv())
	if info.Err != "" {
		t.Fatal(info.Err)
	}
	smallCap(t, 60)
	d := readWorktreeDiff(context.Background(), info, "edit.go", testEnv())
	if d.Err != "" || !d.Cut || len(strings.Join(d.Lines, "\n")) > 60 || len(d.Lines) == 0 {
		t.Fatalf("diff cut by bytes: %+v", d)
	}
}
