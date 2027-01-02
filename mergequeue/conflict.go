package mergequeue

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/guardrail"
	"github.com/netbja/agent-bus-monitor/review"
)

// The conflict check (spec 2026-11-21-conflict-owner-design r5, §2): an
// approved head is merged with the base's tip by git merge-tree in an
// isolated repository, so no merge driver, hook or attribute of the
// repository runs (the dispatcher never runs repository code), and no ref
// is written.

// Candidate is an approved head to check: Key names it in the result (the
// PR's number, or the branch in the git fallback).
type Candidate struct {
	Key, Branch, Head string
}

// Judged is a candidate's outcome: Why says it was not judged this pass
// (absent, git failed, out of time); otherwise Conflict, with the
// conflicting files (the first conflictFiles).
//
// Guardrail and Classified (claude-bp-guardrails-plan §2.3) are the head's
// changed paths that the base's guardrail list matches, sorted, and whether
// both the paths and the list were read without error: false is never
// "no guardrail path" (the queue treats it as a guardrail change). CheckOnBase
// says scripts/check.sh is at the base's tip, or could not be told (§1.5).
type Judged struct {
	Conflict    bool
	Files       []string
	Why         string
	Guardrail   []string
	Classified  bool
	CheckOnBase bool
	// Class is the change's review class (claude-bp §3.2, review.Classify)
	// from the same paths and list, risky when either was not read.
	Class review.Class
	// The two facts of the merge row (merge-box §3), which change no verdict:
	// AddsNothing, a clean merge whose tree is the base tip's own; Size, what
	// the head changes since its merge base, nil when it was not read.
	AddsNothing bool
	Size        *bus.MergeSize
}

// ConflictCheck is where the check runs: Dir, the services' repository
// (its object store is the isolated one's alternate), Scratch, a directory
// the isolated repository is made in and removed from, Env the chore's
// hardened environment (only its PATH reaches the isolated git), Fetch
// whether absent heads are fetched from origin (every mode that pushes; not
// local), and Call each git call's bound (0: none beyond ctx).
type ConflictCheck struct {
	Dir, Scratch string
	Env          []string
	Fetch        bool
	Call         time.Duration
}

const (
	conflictFiles = 10
	// gitTooOld is the reason when merge-tree lacks --write-tree (2.38) or
	// git lacks --attr-source (2.42): nothing is judged, nothing sent.
	gitTooOld = "git too old for the conflict check (merge-tree --write-tree and --attr-source need git 2.42)"
	// notReached marks a candidate the pass's budget did not reach.
	notReached = "not checked this pass (time): next pass"
	// factsShare is the part of the time left, once every candidate is judged,
	// that the two facts may take (a quarter): the rest of the pass has the same
	// deadline, and fails whole without it.
	factsShare = 4
)

// CheckConflicts judges each candidate against baseTip, oldest first as
// given, until ctx ends (the rest: notReached). why is a reason the whole
// check could not run (no scratch, git too old), with no candidate judged.
func CheckConflicts(ctx context.Context, c ConflictCheck, baseTip string, cands []Candidate) (map[string]Judged, string) {
	out := map[string]Judged{}
	if len(cands) == 0 {
		return out, ""
	}
	if !bus.ValidHead(baseTip) {
		return out, "no base tip to judge against"
	}
	if ctx.Err() != nil { // the pass's budget already spent: all for the next pass
		for _, cd := range cands {
			out[cd.Key] = Judged{Why: notReached}
		}
		return out, ""
	}
	if err := os.MkdirAll(c.Scratch, 0o700); err != nil {
		return out, "no scratch directory for the conflict check"
	}
	iso, err := os.MkdirTemp(c.Scratch, "conflict-check-")
	if err != nil {
		return out, "no scratch directory for the conflict check"
	}
	defer os.RemoveAll(iso)
	isoEnv := isolatedEnv(c.Env, iso)
	gitDir := filepath.Join(iso, "repo.git")
	g := func(env []string, dir string, args ...string) ([]byte, int, error) {
		cctx, cancel := ctx, context.CancelFunc(func() {})
		if c.Call > 0 {
			cctx, cancel = context.WithTimeout(ctx, c.Call)
		}
		defer cancel()
		return gitCode(cctx, dir, env, args...)
	}
	if _, code, err := g(isoEnv, iso, "init", "-q", "--bare", "--template=", gitDir); err != nil || code != 0 {
		return out, "the conflict check's scratch repository failed"
	}
	empty, code, err := g(isoEnv, iso, "--git-dir="+gitDir, "hash-object", "-w", "-t", "tree", "/dev/null")
	tree := strings.TrimSpace(string(empty))
	if err != nil || code != 0 || !bus.ValidHead(tree) {
		return out, "the conflict check's scratch repository failed"
	}
	usage, _, err := g(isoEnv, iso, "--git-dir="+gitDir, "--attr-source="+tree, "merge-tree", "-h")
	if err != nil || !mergeTreeUsable(string(usage)) {
		return out, gitTooOld
	}
	objects, code, err := g(c.Env, c.Dir, "rev-parse", "--path-format=absolute", "--git-common-dir")
	if err != nil || code != 0 {
		return out, "the services' repository cannot be read"
	}
	alt := filepath.Join(strings.TrimSpace(string(objects)), "objects") + "\n"
	if err := os.WriteFile(filepath.Join(gitDir, "objects", "info", "alternates"), []byte(alt), 0o600); err != nil {
		return out, "the conflict check's scratch repository failed"
	}
	has := func(head string) bool {
		_, code, err := g(isoEnv, iso, "--git-dir="+gitDir, "cat-file", "-e", head+"^{commit}")
		return err == nil && code == 0
	}
	if !has(baseTip) {
		return out, "the base tip is absent here"
	}
	// The base's guardrail list and check.sh, read once from baseTip's tree
	// (never from a head): listOK false leaves every head unclassified.
	// iso reads the isolated repository's standard output only: a warning on
	// the error output is never a path or a glob.
	isoOut := func(args ...string) ([]byte, int, error) {
		cctx, cancel := ctx, context.CancelFunc(func() {})
		if c.Call > 0 {
			cctx, cancel = context.WithTimeout(ctx, c.Call)
		}
		defer cancel()
		out, _, code, err := gitStreams(cctx, iso, isoEnv, append([]string{"--git-dir=" + gitDir}, args...)...)
		return out, code, err
	}
	globs, listOK := baseGuardrails(isoOut, baseTip)
	checkOnBase := baseHasCheck(isoOut, baseTip)
	classify := func(j Judged, head string) Judged {
		j.CheckOnBase = checkOnBase
		j.Class = review.Risky // the list or the paths not read: risky (§3.2, fail-closed)
		if !listOK {
			return j
		}
		paths, ok := changedPaths(isoOut, baseTip, head)
		if !ok {
			return j
		}
		j.Guardrail, j.Classified = guardrail.Cap(cleanAll(guardrail.Match(globs, paths))), true
		j.Class = review.Classify(paths, true, append(append([]string{}, globs...), review.NeverSmall...))
		return j
	}
	// Absent heads, fetched once for all from origin (no ref written), in
	// every mode that pushes.
	var missing []string
	for _, cd := range cands {
		if bus.ValidHead(cd.Head) && validBranchName(cd.Branch) && !has(cd.Head) {
			missing = append(missing, cd.Branch)
		}
	}
	if c.Fetch && len(missing) > 0 {
		// Runs in the services' checkout, whose config an agent can write:
		// no fsmonitor program and no hook of it runs (claude-bp §2.6).
		g(c.Env, c.Dir, append([]string{"-c", "core.fsmonitor=false", "-c", "core.hooksPath=/dev/null", "fetch", "--quiet", "--no-write-fetch-head", "--no-tags", "--refmap=", "origin"}, missing...)...)
	}
	merged := map[string]string{} // the tree of each clean merge, by key
	for i, cd := range cands {
		if ctx.Err() != nil {
			for _, rest := range cands[i:] {
				out[rest.Key] = Judged{Why: notReached}
			}
			break
		}
		if !bus.ValidHead(cd.Head) {
			out[cd.Key] = Judged{Why: "an invalid head"}
			continue
		}
		if !has(cd.Head) {
			out[cd.Key] = Judged{Why: "the head is absent here, even after a fetch"}
			continue
		}
		cctx, cancel := ctx, context.CancelFunc(func() {})
		if c.Call > 0 {
			cctx, cancel = context.WithTimeout(ctx, c.Call)
		}
		res, _, code, err := gitStreams(cctx, iso, isoEnv, "--git-dir="+gitDir, "--attr-source="+tree, "merge-tree", "--write-tree", "--name-only", "--no-messages", baseTip, cd.Head)
		cancel()
		switch {
		case err != nil:
			out[cd.Key] = Judged{Why: "git merge-tree did not finish: " + err.Error()}
		case code == 0:
			out[cd.Key] = classify(Judged{}, cd.Head)
			merged[cd.Key], _, _ = strings.Cut(string(res), "\n")
		case code == 1:
			out[cd.Key] = classify(Judged{Conflict: true, Files: conflictNames(string(res))}, cd.Head)
		default:
			out[cd.Key] = Judged{Why: fmt.Sprintf("git merge-tree exited %d", code)}
		}
	}
	// The two facts (merge-box §3), last and in a share of the time left: a slow
	// read costs a fact, never a judgement nor the rest of the pass.
	fctx, cancel := ctx, context.CancelFunc(func() {})
	if end, ok := ctx.Deadline(); ok {
		fctx, cancel = context.WithTimeout(ctx, time.Until(end)/factsShare)
	}
	defer cancel()
	factOut := func(args ...string) ([]byte, int, error) {
		cctx, cancel := fctx, context.CancelFunc(func() {})
		if c.Call > 0 {
			cctx, cancel = context.WithTimeout(fctx, c.Call)
		}
		defer cancel()
		out, _, code, err := gitStreams(cctx, iso, isoEnv, append([]string{"--git-dir=" + gitDir, "--attr-source=" + tree}, args...)...)
		return out, code, err
	}
	baseTree := treeOf(factOut, baseTip)
	for _, cd := range cands {
		j := out[cd.Key]
		if j.Why != "" {
			continue
		}
		j.AddsNothing = baseTree != "" && merged[cd.Key] == baseTree
		j.Size = changeSize(factOut, baseTip, cd.Head)
		out[cd.Key] = j
	}
	return out, ""
}

// Apply is it with j's classification (claude-bp §2.3, §1.5, §3.2): Guardrail,
// Classified, Class, and NoCheckRun when check.sh is on the base and the forge lists
// no check on the head; and with the two facts of merge-box §3.
func (j Judged) Apply(it bus.MergeItem) bus.MergeItem {
	it.Guardrail, it.Classified, it.Class = j.Guardrail, j.Classified, string(j.Class)
	it.NoCheckRun = j.CheckOnBase && it.CI == CINone
	it.AddsNothing, it.Size = j.AddsNothing, j.Size
	return it
}

// isoGit runs one git call in the isolated repository.
type isoGit func(args ...string) ([]byte, int, error)

// treeEntry is ls-tree's line for path at rev: "" when the tree has no such
// entry; ok false when git failed.
func treeEntry(g isoGit, rev, path string) (string, bool) {
	out, code, err := g("ls-tree", rev, "--", path)
	if err != nil || code != 0 {
		return "", false
	}
	return strings.TrimSpace(string(out)), true
}

// baseGuardrails is the guardrail list at baseTip (guardrail.Read: the floor
// and the file's globs; the floor alone when the base has no file). ok false
// when the entry is not a regular file or a read failed.
func baseGuardrails(g isoGit, baseTip string) ([]string, bool) {
	list, err := guardrail.Read(func(args ...string) (string, error) {
		out, code, err := g(args...)
		if err == nil && code != 0 {
			err = fmt.Errorf("git %s exited %d", args[0], code)
		}
		return string(out), err
	}, baseTip)
	return list, err == nil
}

// baseHasCheck: scripts/check.sh is at baseTip, or the read failed (an amber
// note shown on doubt, never a block).
func baseHasCheck(g isoGit, baseTip string) bool {
	entry, ok := treeEntry(g, baseTip, "scripts/check.sh")
	return !ok || entry != ""
}

// mergeBase is where head left the base; ok false when git failed.
func mergeBase(g isoGit, baseTip, head string) (string, bool) {
	out, code, err := g("merge-base", baseTip, head)
	base := strings.TrimSpace(string(out))
	return base, err == nil && code == 0 && bus.ValidHead(base)
}

// treeOf is the tree of a commit, "" when it was not read.
func treeOf(g isoGit, commit string) string {
	out, code, err := g("rev-parse", commit+"^{tree}")
	tree := strings.TrimSpace(string(out))
	if err != nil || code != 0 || !bus.ValidHead(tree) {
		return ""
	}
	return tree
}

// changeSize is the size of what head changes since its merge base with
// baseTip, changedPaths' range; nil when it was not read whole.
func changeSize(g isoGit, baseTip, head string) *bus.MergeSize {
	base, ok := mergeBase(g, baseTip, head)
	if !ok {
		return nil
	}
	out, code, err := g("diff-tree", "-r", "--no-renames", "--numstat", "-z", base, head)
	if err != nil || code != 0 {
		return nil
	}
	size, ok := numstatSize(string(out))
	if !ok {
		return nil
	}
	return &size
}

// numstatSize adds up git's --numstat -z, one "added TAB deleted TAB path NUL"
// a path, "-" for both counts of a binary file (git's diff.c, show_numstat);
// ok false when a record is anything else.
func numstatSize(out string) (bus.MergeSize, bool) {
	var size bus.MergeSize
	for out != "" {
		rec, rest, whole := strings.Cut(out, "\x00")
		f := strings.SplitN(rec, "\t", 3)
		if !whole || len(f) != 3 || f[2] == "" {
			return bus.MergeSize{}, false
		}
		out = rest
		var added, deleted uint64
		if f[0] != "-" || f[1] != "-" {
			var aerr, derr error
			added, aerr = strconv.ParseUint(f[0], 10, 31)
			deleted, derr = strconv.ParseUint(f[1], 10, 31)
			if aerr != nil || derr != nil {
				return bus.MergeSize{}, false
			}
		}
		if folders := strings.Split(f[2], "/"); slices.Contains(folders[:len(folders)-1], "testdata") {
			size.TestData++
			continue
		}
		size.Files++
		size.Added += int(added)
		size.Deleted += int(deleted)
	}
	return size, true
}

// changedPaths are the paths head changes since its merge base with baseTip:
// added, modified, deleted, a mode change, and both sides of a rename
// (--no-renames). ok false when either git call failed.
func changedPaths(g isoGit, baseTip, head string) ([]string, bool) {
	base, ok := mergeBase(g, baseTip, head)
	if !ok {
		return nil, false
	}
	out, code, err := g("diff-tree", "-r", "--no-renames", "--name-only", "-z", base, head)
	if err != nil || code != 0 {
		return nil, false
	}
	var paths []string
	for _, p := range strings.Split(string(out), "\x00") {
		if p != "" {
			paths = append(paths, p)
		}
	}
	return paths, true
}

// cleanAll is cleanText on each path, for a row a terminal shows.
func cleanAll(paths []string) []string {
	out := make([]string, len(paths))
	for i, p := range paths {
		out[i] = cleanText(p)
	}
	return out
}

// mergeTreeUsable judges the probe's usage text: an unknown option is a git
// older than --attr-source; otherwise merge-tree must offer --write-tree.
func mergeTreeUsable(usage string) bool {
	return !strings.Contains(usage, "unknown option") && strings.Contains(usage, "--write-tree")
}

// conflictNames are the files after the tree id, the first conflictFiles.
func conflictNames(out string) []string {
	lines := strings.Split(strings.TrimSpace(out), "\n")
	var files []string
	for _, l := range lines[1:] {
		if l = strings.TrimSpace(l); l != "" {
			files = append(files, cleanText(l))
		}
		if len(files) == conflictFiles {
			break
		}
	}
	return files
}

// isolatedEnv is the isolated git's whole environment: env's PATH and
// nothing of the person's or the system's configuration or attributes.
func isolatedEnv(env []string, home string) []string {
	out := []string{"HOME=" + home, "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=/dev/null", "GIT_ATTR_NOSYSTEM=1", "LC_ALL=C", "GIT_TERMINAL_PROMPT=0"}
	for _, kv := range env {
		if strings.HasPrefix(kv, "PATH=") {
			out = append(out, kv)
		}
	}
	return out
}

// gitCode runs git (on env's PATH) in dir with exactly env: its output
// (stdout, then stderr), its exit code, and an error only when it did not
// run or did not finish.
func gitCode(ctx context.Context, dir string, env []string, args ...string) ([]byte, int, error) {
	out, errOut, code, err := gitStreams(ctx, dir, env, args...)
	return append(out, errOut...), code, err
}

// gitStreams is gitCode with the two outputs apart: what merge-tree names
// is on its standard output only, never a warning on its error output
// (foureyes).
func gitStreams(ctx context.Context, dir string, env []string, args ...string) (stdout, stderr []byte, code int, err error) {
	path, err := lookIn(env, "git")
	if err != nil {
		return nil, nil, -1, err
	}
	cmd := exec.CommandContext(ctx, path, args...)
	cmd.Dir, cmd.Env, cmd.WaitDelay = dir, env, time.Second
	var out, errb bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errb
	err = cmd.Run()
	var ee *exec.ExitError
	switch {
	case ctx.Err() != nil:
		return nil, nil, -1, errors.New("git timed out")
	case errors.As(err, &ee):
		return out.Bytes(), errb.Bytes(), ee.ExitCode(), nil
	case err != nil:
		return nil, nil, -1, err
	}
	return out.Bytes(), errb.Bytes(), 0, nil
}

// ConflictOwner is who a conflicting branch goes back to (§3): the one owner
// every board entry naming it (claim or request branch) agrees on, when a
// known agent; with no entry, the branch's <role>/ prefix when a known
// agent; master otherwise.
func ConflictOwner(board map[string]bus.BoardEntry, agents map[string]bool, branch, master string) string {
	known := func(n string) bool { return bus.ValidName(n) && agents[n] }
	owners := map[string]bool{}
	for _, e := range board {
		if e.Branch == branch || (e.Request != nil && e.Request.Branch == branch) {
			owners[e.Owner] = true
		}
	}
	if len(owners) > 0 {
		if len(owners) == 1 {
			for o := range owners {
				if known(o) {
					return o
				}
			}
		}
		return master
	}
	if role, _, ok := strings.Cut(branch, "/"); ok && known(role) {
		return role
	}
	return master
}
