package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/netbja/agent-bus-monitor/bus"
)

// The check gate (claude-bp §1.1): before a gated agent's turn ends, the
// base's scripts/check.sh runs on its worktree. The base is the commit the
// dispatcher recorded (MergeQueueRecord.BaseTip), never the worktree's
// origin/<base>, which the agent can move; with no verified tip nothing
// runs and the result is unverified, never a pass. A failure keeps the
// agent going (exit 2), at most check.max_tries times an episode; then the
// stop goes through and master is told. Everything here is self-reported:
// a guard against mistakes, not a barrier (§1.2).

// The gate's exit codes, as a Claude Code Stop hook reads them.
const (
	gateLetStop = 0 // the stop goes through
	gateKeepOn  = 2 // the stop is blocked: stderr goes back to the model
)

// gateTailLines and gateTailBytes bound the failure fed back to the model.
const (
	gateTailLines = 40
	gateTailBytes = 4 << 10
)

var shaRe = regexp.MustCompile(`^[0-9a-f]{40}$`)

// checkRun is one run of the base's check.sh: its combined output, its exit
// code, and whether the time cap killed it.
type checkRun struct {
	out      string
	code     int
	timedOut bool
}

// gateDeps are what the gate reads and runs; tests swap the runner.
type gateDeps struct {
	b        *bus.Bus
	agent    string
	dir      string // the worktree
	maxTries int
	timeout  time.Duration
	task     string // the request the cap's report names, "" none
	// run runs script (a file outside the worktree) in dir under the time cap.
	// hold is the run slot's lock, which the script inherits (nil: none).
	run func(ctx context.Context, dir, script string, timeout time.Duration, hold *os.File) checkRun
	// slot takes a run slot before the time cap starts; nil takes none.
	slot func(ctx context.Context) (heldSlot, error)
}

// gateResult is what the gate decided: the hook's exit code, what it says on
// stderr, and the record's result.
type gateResult struct {
	code   int
	text   string
	result string
}

// gateGit runs git in dir.
func gateGit(ctx context.Context, dir string, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, "git", args...)
	cmd.Dir = dir
	var errb bytes.Buffer
	cmd.Stderr = &errb
	out, err := cmd.Output()
	if err != nil {
		return out, fmt.Errorf("git %s: %w: %s", args[0], err, strings.TrimSpace(errb.String()))
	}
	return out, nil
}

// worktreeState is the worktree's HEAD, a hash of HEAD with its status, its
// tracked diff and its untracked files' content (two runs on an unchanged
// tree share it: status alone says "? a" whatever a holds), and whether it
// has nothing to commit.
func worktreeState(ctx context.Context, dir string) (head, tree string, clean bool, err error) {
	h, err := gateGit(ctx, dir, "rev-parse", "HEAD")
	if err != nil {
		return "", "", false, err
	}
	head = strings.TrimSpace(string(h))
	status, err := gateGit(ctx, dir, "status", "--porcelain=v2", "-z")
	if err != nil {
		return "", "", false, err
	}
	diff, err := gateGit(ctx, dir, "diff", "HEAD", "--binary")
	if err != nil {
		return "", "", false, err
	}
	others, err := gateGit(ctx, dir, "ls-files", "--others", "--exclude-standard", "-z")
	if err != nil {
		return "", "", false, err
	}
	sum := sha256.New()
	for _, part := range [][]byte{[]byte(head), status, diff} {
		fmt.Fprintf(sum, "%d\n", len(part))
		sum.Write(part)
	}
	top, err := gateGit(ctx, dir, "rev-parse", "--show-toplevel")
	if err != nil {
		return "", "", false, err
	}
	root := strings.TrimSpace(string(top))
	for _, name := range strings.Split(strings.TrimRight(string(others), "\x00"), "\x00") {
		if name == "" {
			continue
		}
		fmt.Fprintf(sum, "%s\x00", name)
		p := filepath.Join(root, name)
		if fi, err := os.Lstat(p); err == nil && fi.Mode()&os.ModeSymlink != 0 {
			target, _ := os.Readlink(p)
			fmt.Fprintf(sum, "->%s\x00", target)
			continue
		}
		f, err := os.Open(p)
		if err != nil {
			fmt.Fprintf(sum, "unreadable\x00")
			continue
		}
		_, _ = io.Copy(sum, f)
		f.Close()
	}
	return head, hex.EncodeToString(sum.Sum(nil)), len(status) == 0, nil
}

// verifiedTip is the dispatcher's recorded base tip when its commit is in
// the worktree's repository, fetched from origin if it is not; "" and why
// when there is none to trust.
func verifiedTip(ctx context.Context, g gateDeps) (string, string) {
	rec, err := g.b.MergeQueue(ctx)
	if err != nil {
		return "", "the merge queue's record is unreadable: " + err.Error()
	}
	tip := rec.BaseTip
	if !shaRe.MatchString(tip) {
		return "", "the dispatcher has recorded no base tip"
	}
	has := func() bool { _, err := gateGit(ctx, g.dir, "cat-file", "-e", tip+"^{commit}"); return err == nil }
	if has() {
		return tip, ""
	}
	if _, err := gateGit(ctx, g.dir, "fetch", "--quiet", "origin", tip); err != nil || !has() {
		return "", "the recorded base tip " + tip[:12] + " cannot be fetched"
	}
	return tip, ""
}

// checkGate runs the gate once for g.agent's worktree. An error of the gate
// itself (git, the broker) lets the stop go through with a warning: exit 1
// would end the turn with no retry, and a broken gate must not trap the agent.
func checkGate(ctx context.Context, g gateDeps) gateResult {
	warn := func(why string) gateResult {
		return gateResult{code: gateLetStop, text: "check gate: " + why + ": no check run"}
	}
	head, tree, clean, err := worktreeState(ctx, g.dir)
	if err != nil {
		return warn(err.Error())
	}
	prev, had, err := g.b.Check(ctx, g.agent)
	if err != nil {
		return warn(err.Error())
	}
	expect := bus.NoCheckRecord
	next := bus.CheckRecord{Head: head, Tree: tree, Clean: clean}
	if had {
		expect = prev.Tries
		next.Tries, next.EpisodeAt = prev.Tries, prev.EpisodeAt
	}
	put := func(r gateResult) gateResult {
		next.Result = r.result
		if _, err := g.b.PutCheck(ctx, g.agent, expect, next); err != nil {
			r.text += "\ncheck gate: the record was not written: " + err.Error()
		}
		return r
	}
	tip, why := verifiedTip(ctx, g)
	if tip == "" { // fail closed (reviewer-codex r4): nothing runs, never a pass
		return put(gateResult{code: gateLetStop, result: bus.CheckUnverified,
			text: "check gate: base tip unavailable (" + why + "), no check run; request done will refuse until agentbus check passes"})
	}
	next.BaseTip = tip
	// Absent only when the base's tree has no such path; any other failed
	// read is unknown, never absent, which request done accepts
	// (reviewer-codex r1).
	blob, has, err := readAt(ctx, g.dir, tip, "scripts/check.sh")
	if err != nil {
		return put(gateResult{code: gateLetStop, result: bus.CheckUnverified,
			text: "check gate: the base's scripts/check.sh is unreadable (" + err.Error() + "), no check run; request done will refuse until agentbus check passes"})
	}
	if !has {
		return put(gateResult{code: gateLetStop, result: bus.CheckAbsent, text: "check gate: no scripts/check.sh on the base: run agentbus doctor setup"})
	}
	if had && prev.Result == bus.CheckStopped && prev.Tries >= g.maxTries {
		return gateResult{code: gateLetStop, result: bus.CheckStopped, text: "check gate: this episode's tries are spent; it starts again at your next prompt"}
	}
	var run checkRun
	if had && prev.Tree == tree && prev.BaseTip == tip && (prev.Result == bus.CheckPass || prev.Result == bus.CheckFail) {
		run = checkRun{code: 0, out: "check.sh: all checks passed (unchanged tree)"} // a reused result
		if prev.Result == bus.CheckFail {
			run = checkRun{code: 1, out: "check.sh: FAILED at: " + prev.Step + "\n(an unchanged tree: nothing ran again)"}
		}
	} else {
		var slot heldSlot
		if g.slot != nil {
			// No slot is no failure of the agent's: no try is counted, and
			// request done refuses until a check has run (remote-nodes §3).
			if slot, err = g.slot(ctx); err != nil {
				return put(gateResult{code: gateLetStop, result: bus.CheckUnverified,
					text: "check gate: no check run: " + err.Error() + "; request done will refuse until agentbus check passes"})
			}
			defer slot.release()
		}
		f, err := os.CreateTemp("", "agentbus-check-*.sh")
		if err != nil {
			return warn(err.Error())
		}
		defer os.Remove(f.Name())
		if _, err := f.Write(blob); err != nil {
			f.Close()
			return warn(err.Error())
		}
		f.Close()
		run = g.run(ctx, g.dir, f.Name(), g.timeout, slot.file())
	}
	if run.code == 0 && !run.timedOut {
		next.Tries, next.EpisodeAt, next.Step = 0, 0, "" // a pass ends the episode
		return put(gateResult{code: gateLetStop, result: bus.CheckPass, text: lastOutLine(run.out)})
	}
	next.Step = failedStep(run)
	next.Tries++
	if next.Tries >= g.maxTries {
		r := put(gateResult{code: gateLetStop, result: bus.CheckStopped,
			text: fmt.Sprintf("check gate: %d failures on %s: the stop goes through, master is told", next.Tries, head[:12])})
		msg := fmt.Sprintf("check gate: %d failures on %s: %s", next.Tries, head, next.Step)
		if _, err := g.b.ReportTask(ctx, g.agent, bus.ReportNote, msg, []string{"master"}, "", g.task); err != nil {
			r.text += "\ncheck gate: the report to master failed: " + err.Error()
		}
		return r
	}
	return put(gateResult{code: gateKeepOn, result: bus.CheckFail, text: distill(run, next.Tries, g.maxTries)})
}

// failedStep is the run's first failing step, as check.sh names it, else
// what killed it, else its exit code.
func failedStep(r checkRun) string {
	if r.timedOut {
		return "timed out"
	}
	for _, l := range strings.Split(r.out, "\n") {
		if s, ok := strings.CutPrefix(strings.TrimSpace(l), "check.sh: FAILED at: "); ok {
			return s
		}
	}
	return fmt.Sprintf("check.sh exited %d", r.code)
}

// distill is what goes back to the model: the failing step, the run's last
// lines, at most gateTailBytes.
func distill(r checkRun, tries, max int) string {
	head := fmt.Sprintf("check gate: the base's scripts/check.sh failed (try %d of %d): %s", tries, max, failedStep(r))
	if r.timedOut {
		head = fmt.Sprintf("check gate: the base's scripts/check.sh timed out (try %d of %d)", tries, max)
	}
	lines := strings.Split(strings.TrimRight(r.out, "\n"), "\n")
	if len(lines) > gateTailLines {
		lines = lines[len(lines)-gateTailLines:]
	}
	tail := strings.Join(lines, "\n")
	text := head + "\nfix it, then stop again; the last lines:\n" + tail
	if len(text) > gateTailBytes {
		text = text[len(text)-gateTailBytes:]
	}
	return text
}

// lastOutLine is out's last non-empty line.
func lastOutLine(out string) string {
	lines := strings.Split(strings.TrimRight(out, "\n"), "\n")
	return lines[len(lines)-1]
}
