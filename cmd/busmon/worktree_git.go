package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/codeintel"
	"github.com/netbja/agent-bus-monitor/mergequeue"
)

// The worktree overlay's git reads (busmon-worktree-overlay, the person's
// directive 1796543708190-0): read-only, each bounded in time and size, in an
// environment of no GIT_* variable, no prompt and no optional lock, with no
// program a repository's own config names (fsmonitor, an external diff, a
// textconv) ever run. A read that fails is unknown, never clean: its Err says
// what, and nothing else it would have said is kept.

const (
	wtReadTimeout  = 5 * time.Second
	wtScanTimeout  = 10 * time.Second
	wtDiffMaxLines = 5000
	wtFilesMax     = 2000
)

// wtOutMax is a git answer's bytes; an answer longer is a failed read
// (wtGit), or a diff marked cut (wtGitCut). A var: tests lower it.
var wtOutMax = 4 << 20

// wtWant is the task whose worktree is asked for: its branch as the board
// records it ("" unknown), else the worktree named after the task.
type wtWant struct{ Task, Owner, Branch string }

// wtFile is a file changed since the fork point. Status is git status's XY
// ("" committed on the branch, nothing uncommitted); Add and Del are -1 when
// git counts none (untracked, binary).
type wtFile struct {
	Path     string
	Status   string
	Add, Del int
}

// wtInfo is what the overlay shows of one task's worktree.
type wtInfo struct {
	Task, Owner   string
	Path, Branch  string
	Base, BaseRef string // the delivery base, and the ref counted against
	MergeBase     string
	Ahead, Behind int
	Counted       bool
	Files         []wtFile
	FilesCut      bool
	Err           string
}

// wtDiff is one file's diff, cut at wtDiffMaxLines.
type wtDiff struct {
	Path  string
	Lines []string
	Cut   bool
	Err   string
}

// wtGitEnv is environ without any GIT_* variable (a GIT_DIR would read another
// repository), in the C locale, with no prompt, no optional lock and no system
// config, and no lazy fetch of a partial clone's missing object (a promisor
// remote would run the repository's core.sshCommand; security S1).
func wtGitEnv(environ []string) []string {
	out := slices.DeleteFunc(slices.Clone(environ), func(kv string) bool {
		k, _, _ := strings.Cut(kv, "=")
		return strings.HasPrefix(k, "GIT_") || k == "LC_ALL"
	})
	return append(out, "LC_ALL=C", "GIT_TERMINAL_PROMPT=0", "GIT_OPTIONAL_LOCKS=0", "GIT_CONFIG_NOSYSTEM=1", "GIT_NO_LAZY_FETCH=1")
}

// wtGitFlags come before every subcommand: no fsmonitor hook, no pager, no
// colour, no optional lock, no hook, and no transport at all (the backstop
// for a git older than GIT_NO_LAZY_FETCH, 2.45).
var wtGitFlags = []string{"--no-pager", "--no-optional-locks", "-c", "core.fsmonitor=false", "-c", "core.hooksPath=/dev/null",
	"-c", "protocol.allow=never", "-c", "color.ui=never", "-c", "core.quotePath=false"}

// wtList is repo's worktrees (git worktree list --porcelain -z, through
// wtGit's guards), the main one first; a bare or prunable entry is none.
func wtList(ctx context.Context, repo string, env []string) ([]codeintel.Worktree, error) {
	out, err := wtGit(ctx, repo, env, "worktree", "list", "--porcelain", "-z")
	if err != nil {
		return nil, err
	}
	return codeintel.ParseWorktrees(string(out)), nil
}

// wtGit runs git in dir, bounded by ctx; an answer longer than wtOutMax is an
// error, never taken as whole (a cut config listing would leave a filter
// armed; reviewer-codex). Its error never quotes the output.
func wtGit(ctx context.Context, dir string, env []string, args ...string) ([]byte, error) {
	out, cut, err := wtGitCut(ctx, dir, env, args...)
	if err == nil && cut {
		return nil, fmt.Errorf("git %s: the answer is longer than %d bytes", args[0], wtOutMax)
	}
	return out, err
}

// wtGitCut is wtGit that keeps an answer cut at wtOutMax, and says so: for the
// diff shown, never for a read another decision rests on.
func wtGitCut(ctx context.Context, dir string, env []string, args ...string) ([]byte, bool, error) {
	path, err := mergequeue.LookIn(env, "git")
	if err != nil {
		return nil, false, err
	}
	cmd := exec.CommandContext(ctx, path, append(slices.Clone(wtGitFlags), args...)...)
	var out, errb bytes.Buffer
	stdout := &capped{b: &out, max: wtOutMax}
	cmd.Dir, cmd.Env, cmd.Stdout, cmd.Stderr, cmd.WaitDelay = dir, env, stdout, &capped{b: &errb, max: 4096}, time.Second
	if err := cmd.Run(); err != nil {
		if ctx.Err() != nil {
			return nil, false, fmt.Errorf("git %s timed out", args[0])
		}
		msg := strings.TrimSpace(errb.String())
		if i := strings.IndexByte(msg, '\n'); i >= 0 {
			msg = msg[:i]
		}
		return nil, false, fmt.Errorf("git %s: %w: %s", args[0], err, msg)
	}
	return out.Bytes(), stdout.over, nil
}

// capped keeps the first max bytes and drops the rest, never failing the
// write (git would die of a broken pipe); over says something was dropped.
type capped struct {
	b    *bytes.Buffer
	max  int
	over bool
}

func (c *capped) Write(p []byte) (int, error) {
	room := max(0, c.max-c.b.Len())
	c.b.Write(p[:min(len(p), room)])
	if len(p) > room {
		c.over = true
	}
	return len(p), nil
}

// wtBaseName is a delivery base git may be asked about: a branch name, never
// an option or a range.
func wtBaseName(base string) bool {
	return base != "" && !strings.HasPrefix(base, "-") && !strings.ContainsAny(base, " \t\n:^~?*[\\") && !strings.Contains(base, "..")
}

// wtSafeEnv is env for reads in dir with every filter driver dir's config
// defines made inert (clean, smudge and process empty, not required): git
// diff and status would run a clean filter .gitattributes assigns. The keys go
// through GIT_CONFIG_COUNT, exact whatever the driver's name holds. A config
// that cannot be read is an error: no read runs then.
func wtSafeEnv(ctx context.Context, dir string, env []string) ([]string, error) {
	out, err := wtGit(ctx, dir, env, "config", "-z", "--name-only", "--get-regexp", `^filter\.`)
	var ee *exec.ExitError
	if err != nil && !(errors.As(err, &ee) && ee.ExitCode() == 1) { // 1: no such key
		return nil, fmt.Errorf("the repository's config could not be read: %w", err)
	}
	seen := map[string]bool{}
	var kv []string
	for _, key := range strings.Split(string(out), "\x00") {
		i := strings.LastIndexByte(key, '.')
		if !strings.HasPrefix(key, "filter.") || i <= len("filter.") {
			continue
		}
		name := key[len("filter."):i]
		if seen[name] {
			continue
		}
		seen[name] = true
		for _, v := range [][2]string{{"clean", ""}, {"smudge", ""}, {"process", ""}, {"required", "false"}} {
			n := len(kv) / 2
			kv = append(kv, fmt.Sprintf("GIT_CONFIG_KEY_%d=filter.%s.%s", n, name, v[0]), fmt.Sprintf("GIT_CONFIG_VALUE_%d=%s", n, v[1]))
		}
	}
	if len(kv) == 0 {
		return env, nil
	}
	return append(slices.Concat(env, kv), fmt.Sprintf("GIT_CONFIG_COUNT=%d", len(kv)/2)), nil
}

// readWorktree reads want's worktree in repo against base.
func readWorktree(ctx context.Context, repo, base string, want wtWant, env []string) wtInfo {
	info := wtInfo{Task: want.Task, Owner: want.Owner, Branch: want.Branch, Base: base}
	fail := func(format string, a ...any) wtInfo {
		return wtInfo{Task: info.Task, Owner: info.Owner, Path: info.Path, Branch: info.Branch, Base: base, Err: fmt.Sprintf(format, a...)}
	}
	if repo == "" {
		return fail("no checkout of this project on this machine (its template's working_dir)")
	}
	ctx, cancel := context.WithTimeout(ctx, wtReadTimeout)
	defer cancel()
	wts, err := wtList(ctx, repo, env)
	if err != nil {
		return fail("the worktrees could not be read: %v", err)
	}
	found := false
	for _, w := range wts {
		if want.Branch != "" && w.Branch == want.Branch {
			info.Path, found = w.Path, true
			break
		}
	}
	for _, w := range wts[min(1, len(wts)):] { // the main checkout is never a task's
		if !found && want.Task != "" && filepath.Base(w.Path) == want.Task {
			info.Path, info.Branch, found = w.Path, w.Branch, true
		}
	}
	if !found {
		if want.Branch == "" {
			return fail("no worktree named %s, and the board records no branch for it", want.Task)
		}
		return fail("no worktree on this machine holds %s", want.Branch)
	}
	if !wtBaseName(base) {
		return fail("the delivery base %q is not a branch name", base)
	}
	if env, err = wtSafeEnv(ctx, info.Path, env); err != nil {
		return fail("%v", err)
	}
	for _, ref := range []string{"refs/remotes/origin/" + base, "refs/heads/" + base} {
		if _, err := wtGit(ctx, info.Path, env, "rev-parse", "--verify", "--quiet", ref+"^{commit}"); err == nil {
			info.BaseRef = strings.TrimPrefix(strings.TrimPrefix(ref, "refs/remotes/"), "refs/heads/")
			break
		}
	}
	if info.BaseRef == "" {
		return fail("the delivery base %s is neither origin/%s nor a local branch here", base, base)
	}
	out, err := wtGit(ctx, info.Path, env, "rev-list", "--left-right", "--count", info.BaseRef+"...HEAD")
	if err != nil {
		return fail("ahead and behind %s could not be read: %v", info.BaseRef, err)
	}
	f := strings.Fields(string(out))
	if len(f) != 2 {
		return fail("ahead and behind %s: unexpected answer", info.BaseRef)
	}
	behind, e1 := strconv.Atoi(f[0])
	ahead, e2 := strconv.Atoi(f[1])
	if e1 != nil || e2 != nil {
		return fail("ahead and behind %s: unexpected answer", info.BaseRef)
	}
	info.Ahead, info.Behind, info.Counted = ahead, behind, true
	if out, err = wtGit(ctx, info.Path, env, "merge-base", info.BaseRef, "HEAD"); err != nil {
		return fail("the fork point from %s could not be read: %v", info.BaseRef, err)
	}
	info.MergeBase = strings.TrimSpace(string(out))
	if out, err = wtGit(ctx, info.Path, env, "diff", "--no-ext-diff", "--no-textconv", "--no-renames", "--ignore-submodules=all", "--numstat", "-z", info.MergeBase, "--"); err != nil {
		return fail("the changed files could not be read: %v", err)
	}
	idx := map[string]int{} // a path's index in files
	var files []wtFile
	for _, rec := range strings.Split(string(out), "\x00") {
		parts := strings.SplitN(rec, "\t", 3)
		if len(parts) != 3 {
			continue
		}
		a, errA := strconv.Atoi(parts[0])
		d, errD := strconv.Atoi(parts[1])
		if errA != nil || errD != nil { // "-": binary
			a, d = -1, -1
		}
		idx[parts[2]] = len(files)
		files = append(files, wtFile{Path: parts[2], Add: a, Del: d})
	}
	if out, err = wtGit(ctx, info.Path, env, "status", "--porcelain=v1", "-z", "--no-renames", "--ignore-submodules=all", "--untracked-files=normal"); err != nil {
		return fail("git status could not be read: %v", err)
	}
	for _, rec := range strings.Split(string(out), "\x00") {
		if len(rec) < 4 || rec[2] != ' ' {
			continue
		}
		st, p := rec[:2], rec[3:]
		if i, ok := idx[p]; ok {
			files[i].Status = st
			continue
		}
		idx[p] = len(files)
		files = append(files, wtFile{Path: p, Status: st, Add: -1, Del: -1}) // untracked, or a change git diff counts nowhere
	}
	slices.SortFunc(files, func(a, b wtFile) int { return strings.Compare(a.Path, b.Path) })
	if len(files) > wtFilesMax {
		files, info.FilesCut = files[:wtFilesMax], true
	}
	info.Files = files
	return info
}

// readWorktreeDiff is path's diff in info's worktree against its fork point,
// the working tree included. An untracked file shows nothing: its content is
// not git's, and it may be a link to anything.
func readWorktreeDiff(ctx context.Context, info wtInfo, path string, env []string) wtDiff {
	d := wtDiff{Path: path}
	if info.Path == "" || info.MergeBase == "" || info.Err != "" {
		d.Err = "the worktree was not read"
		return d
	}
	for _, f := range info.Files {
		if f.Path == path && f.Status == "??" {
			d.Err = "untracked: not in git, no diff shown"
			return d
		}
	}
	ctx, cancel := context.WithTimeout(ctx, wtReadTimeout)
	defer cancel()
	env, err := wtSafeEnv(ctx, info.Path, env)
	if err != nil {
		d.Err = err.Error()
		return d
	}
	out, cut, err := wtGitCut(ctx, info.Path, env, "diff", "--no-ext-diff", "--no-textconv", "--no-renames", "--ignore-submodules=all", "--no-color", info.MergeBase, "--", ":(literal)"+path)
	if err != nil {
		d.Err = err.Error()
		return d
	}
	text := strings.TrimRight(string(out), "\n")
	if text == "" {
		d.Err = "no difference"
		return d
	}
	d.Lines = strings.Split(text, "\n")
	if cut { // the last line may be half a line: dropped
		d.Lines = d.Lines[:max(1, len(d.Lines)-1)]
	}
	if len(d.Lines) > wtDiffMaxLines || cut {
		d.Lines, d.Cut = d.Lines[:min(len(d.Lines), wtDiffMaxLines)], true
	}
	return d
}

// wtScan is Health's worktrees line: the linked worktrees, their disk use,
// and those no open board entry holds.
type wtScan struct {
	Count        int
	Bytes        int64
	SizeKnown    bool
	Orphans      []string // their directory names, sorted
	OrphansKnown bool
	Err          string
}

// scanWorktrees reads repo's linked worktrees. held is the board's open
// branches; nil when the board was not read: the orphans are then unknown.
func scanWorktrees(ctx context.Context, repo string, held map[string]bool, env []string) wtScan {
	var s wtScan
	if repo == "" {
		s.Err = "no checkout of this project on this machine"
		return s
	}
	ctx, cancel := context.WithTimeout(ctx, wtScanTimeout)
	defer cancel()
	wts, err := wtList(ctx, repo, env)
	if err != nil {
		s.Err = "the worktrees could not be read: " + err.Error()
		return s
	}
	if len(wts) == 0 {
		s.Err = "git listed no worktree"
		return s
	}
	release := filepath.Join(filepath.Clean(wts[0].Path), ".release")
	s.SizeKnown, s.OrphansKnown = true, held != nil
	for _, w := range wts[1:] {
		s.Count++
		if held != nil && filepath.Clean(w.Path) != release && (w.Branch == "" || !held[w.Branch]) {
			s.Orphans = append(s.Orphans, filepath.Base(w.Path))
		}
		if !s.SizeKnown {
			continue
		}
		n, err := dirBytes(ctx, w.Path)
		if err != nil {
			s.SizeKnown, s.Bytes = false, 0
			continue
		}
		s.Bytes += n
	}
	slices.Sort(s.Orphans)
	return s
}

// dirBytes sums the sizes of dir's files, links not followed; a walk cut by
// ctx or by an unreadable entry is an error, never a smaller total.
func dirBytes(ctx context.Context, dir string) (int64, error) {
	var n int64
	err := filepath.WalkDir(dir, func(_ string, e fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if e.IsDir() {
			return nil
		}
		fi, err := e.Info()
		if err != nil {
			return err
		}
		n += fi.Size()
		return nil
	})
	if err != nil {
		return 0, err
	}
	if ctx.Err() != nil {
		return 0, errors.New("timed out")
	}
	return n, nil
}

// heldBranchSet is the board's open branches (mergequeue.HeldBranches); nil
// when the board was not read.
func heldBranchSet(board map[string]bus.BoardEntry) map[string]bool {
	if board == nil {
		return nil
	}
	out := map[string]bool{}
	for _, h := range mergequeue.HeldBranches(board) {
		out[h.Branch] = true
	}
	return out
}
