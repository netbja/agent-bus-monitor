package mergequeue

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

// cleaning-up-agents §4.2 check 3: the worktrees and their branches, and a
// working tree's uncommitted changes (untracked files included), read as
// the merge queue reads git.
func TestWorktreesAndPorcelain(t *testing.T) {
	w := newGitWorld(t)
	ctx := context.Background()
	wt := filepath.Join(t.TempDir(), "wt")
	git(t, w.env, w.work, "worktree", "add", "-q", "-b", "coder/x", wt)
	got, err := Worktrees(ctx, w.work, w.env)
	if err != nil {
		t.Fatal(err)
	}
	real := func(p string) string { r, _ := filepath.EvalSymlinks(p); return r }
	var seen []string
	for _, x := range got {
		seen = append(seen, real(x.Path)+"@"+x.Branch)
	}
	if want := []string{real(w.work) + "@main", real(wt) + "@coder/x"}; !slices.Equal(seen, want) {
		t.Fatalf("worktrees %v, want %v", seen, want)
	}
	git(t, w.env, wt, "switch", "-q", "--detach")
	if got, _ := Worktrees(ctx, w.work, w.env); len(got) != 2 || got[1].Branch != "" {
		t.Fatalf("a detached worktree holds no branch: %+v", got)
	}
	for _, dir := range []string{w.work, wt} {
		if out, err := Porcelain(ctx, dir, w.env); err != nil || out != "" {
			t.Fatalf("%s clean: %q %v", dir, out, err)
		}
	}
	os.WriteFile(filepath.Join(wt, "new"), []byte("x\n"), 0o644)
	if out, err := Porcelain(ctx, wt, w.env); err != nil || out != "?? new" {
		t.Fatalf("untracked: %q %v", out, err)
	}
	os.WriteFile(filepath.Join(w.work, "f"), []byte("2\n"), 0o644)
	if out, err := Porcelain(ctx, w.work, w.env); err != nil || out != "M f" {
		t.Fatalf("modified: %q %v", out, err)
	}
	if _, err := Porcelain(ctx, t.TempDir(), w.env); err == nil {
		t.Fatal("not a repository: no error")
	}
}

// Only git's own "not a git repository" answers "outside a repository"
// (reviewer-codex on 5b2): git missing, a directory that cannot be read or
// is gone, or any other failure is an error, never "no repository".
func TestInWorkTree(t *testing.T) {
	w := newGitWorld(t)
	ctx := context.Background()
	if in, err := InWorkTree(ctx, w.work, w.env); err != nil || !in {
		t.Fatalf("a clone: %v %v", in, err)
	}
	plain := t.TempDir()
	if in, err := InWorkTree(ctx, plain, w.env); err != nil || in {
		t.Fatalf("a plain folder: %v %v", in, err)
	}
	noGit := []string{"PATH=" + t.TempDir(), "HOME=" + t.TempDir(), "LC_ALL=C"}
	if _, err := InWorkTree(ctx, plain, noGit); err == nil {
		t.Fatal("git missing: no error")
	}
	if _, err := InWorkTree(ctx, filepath.Join(plain, "gone"), w.env); err == nil {
		t.Fatal("a missing folder: no error")
	}
	locked := filepath.Join(t.TempDir(), "locked")
	os.Mkdir(locked, 0o000)
	defer os.Chmod(locked, 0o700)
	if os.Geteuid() != 0 {
		if _, err := InWorkTree(ctx, locked, w.env); err == nil {
			t.Fatal("an unreadable folder: no error")
		}
	}
	broken := t.TempDir() // a worktree whose gitdir is gone: git says "not a git repository: <gitdir>"
	os.WriteFile(filepath.Join(broken, ".git"), []byte("gitdir: "+filepath.Join(plain, "gone")+"\n"), 0o644)
	os.WriteFile(filepath.Join(broken, "work"), []byte("uncommitted\n"), 0o644)
	if _, err := InWorkTree(ctx, broken, w.env); err == nil {
		t.Fatal("a broken worktree: no error")
	}
	// GIT_DIR naming a folder that is gone: "not a git repository: '<dir>'",
	// a misconfiguration, never "no repository".
	if _, err := InWorkTree(ctx, plain, append(append([]string(nil), w.env...), "GIT_DIR="+filepath.Join(plain, "gone"))); err == nil {
		t.Fatal("GIT_DIR gone: no error")
	}
	cctx, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := InWorkTree(cctx, plain, w.env); err == nil {
		t.Fatal("a cancelled call: no error")
	}
}
