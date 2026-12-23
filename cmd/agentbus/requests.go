package main

import (
	"context"
	"encoding/json"
	"fmt"
	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/config"
	"github.com/netbja/agent-bus-monitor/forge"
	"github.com/netbja/agent-bus-monitor/internal/busarchive"
	"io"
	"github.com/netbja/agent-bus-monitor/rolecfg"
	"os"
	"regexp"
	"slices"
	"sort"
	"strings"
	"time"
)

// requestSendUsage is request send's usage: one source, exactly.
const requestSendUsage = "usage: request send <task> <target> (--ref <id> | --plan <task> | --own \"<reason>\") [--ttl 5m] [--paths <glob,...>] <body>\n" +
	"  --ref: the entry it comes from (the person's directive; never a question or a note), --plan: a task of the loaded plan, --own: your own initiative, with its reason\n" +
	"  --paths: the files it touches, repository globs (cmd/busmon/**, bus/requests.go); an accept is refused while another accepted request's paths may overlap"

func runRequest(ctx context.Context, b *bus.Bus, self string, args []string, out io.Writer) error {
	args, asJSON := extractBool(args, "--json")
	if b != nil { // nil: a usage error's test
		readArchive(b) // the list, next, accept and reopen: a body the archive holds is not lost
	}
	if len(args) == 0 || (len(args) == 1 && args[0] == "--all") {
		// The bare list is every boot's "what is waiting": open requests only,
		// so a reader can take it as printed (security's exact allow has no
		// filter after it); --all adds the closed ones.
		all := len(args) == 1
		board, err := b.Board(ctx)
		if err != nil {
			return err
		}
		requests := make(map[string]bus.BoardEntry)
		for task, e := range board {
			if e.Request != nil && (all || e.State != "done") {
				requests[task] = e
			}
		}
		if asJSON { // the whole record (context-economy §9.1: the rest behind a flag)
			return json.NewEncoder(out).Encode(requests)
		}
		_, err = io.WriteString(out, requestTable(requests, self, time.Now()))
		return err
	}
	switch args[0] {
	case "priority":
		return requestPriority(ctx, b, args[1:], out)
	case "parallel": // sibling-enforce §3: the sender's or the person's exception
		return requestParallelCmd(ctx, b, self, args[1:], out)
	case "step": // sibling-enforce §3 rule 2: an abandoned step
		return requestStepCmd(ctx, b, self, args[1:], out)
	case "reopen": // cleaning-up-agents §8.5: a close on merge undone
		return requestReopenCmd(ctx, b, self, args[1:], out)
	case "next":
		return requestNext(ctx, b, self, args[1:], asJSON, out)
	case "send":
		args, ref := extractFlag(args[1:], "--ref")
		args, plan := extractFlag(args, "--plan")
		args, own := extractFlag(args, "--own")
		args, ttlArg := extractFlag(args, "--ttl")
		hasPaths := slices.Contains(args, "--paths")
		args, pathsArg := extractFlag(args, "--paths")
		var paths []string
		if hasPaths {
			if slices.Contains(args, "--paths") {
				return fmt.Errorf("%s", requestSendUsage)
			}
			// claude-bp §5: the declared files, comma-separated; an empty one refuses.
			paths = strings.Split(pathsArg, ",")
		}
		var ttl time.Duration
		if ttlArg != "" {
			var err error
			ttl, err = time.ParseDuration(ttlArg)
			if err != nil {
				return err
			}
		}
		// status-summary §4.3: every request names its source, exactly one.
		n := 0
		for _, v := range []string{ref, plan, own} {
			if v != "" {
				n++
			}
		}
		if len(args) < 3 || n != 1 {
			return fmt.Errorf("%s", requestSendUsage)
		}
		// The person (no AGENT_BUS_AGENT, as deliver recognises them) may
		// send a task while the run drains; an agent may not (run-budget §3).
		person := requestGetenv("AGENT_BUS_AGENT") == ""
		b.SetEntryArchive(requestArchive(b))
		id, err := b.RequestPaths(ctx, args[0], self, args[1], strings.Join(args[2:], " "), ttl, person, bus.Provenance{Ref: ref, Plan: plan, Own: own}, paths)
		if err != nil {
			return err
		}
		if _, err = fmt.Fprintln(out, id); err != nil {
			return err
		}
		atLimitLine(ctx, b, args[1])
		return nil
	case "accept":
		args, branch := extractFlag(args, "--branch")
		if len(args) != 2 {
			return fmt.Errorf("usage: request accept <task> [--branch <b>]")
		}
		// The project's work-in-progress limit (wip-limit §3.3): a first accept
		// at it is refused by the bus, naming what the agent holds. --branch
		// declares the work branch (code-intel §7), one owner per branch.
		// claude-bp §5: the coder cap over the check-gated roles, and the
		// declared paths, in the same script.
		return b.AcceptRequestOpts(ctx, args[1], self, bus.AcceptOpts{Limit: wipLimit(b.Project()), Branch: branch,
			CoderCap: coderCap(b.Project()), Gated: gatedRoles()})
	case "branch":
		if len(args) != 3 {
			return fmt.Errorf("usage: request branch <task> <branch>")
		}
		// The work branch declared later, while accepted (code-intel §7).
		return b.SetWorkBranch(ctx, args[1], self, args[2])
	case "review":
		args, branch := extractFlag(args, "--branch")
		args, commit := extractFlag(args, "--commit")
		args, more := extractBool(args, "--more")
		if commit != "" && !commitRE.MatchString(commit) {
			return fmt.Errorf("request review: --commit wants 7 to 40 lowercase hex digits, got %q", commit)
		}
		if len(args) < 2 {
			return fmt.Errorf("usage: request review <task> [--branch <b>] [--commit <sha>] [--more] [<note>]")
		}
		// A step or a PR waits on its reviewers: not in flight (wip-limit
		// §3.2); request accept resumes it. The bus checks the branch. The
		// head and the base tip read here let its merge close it
		// (board-drift §3.2); --more: a step that is not the last (§3.4).
		o := bus.ReviewOpts{Branch: branch, Note: strings.Join(args[2:], " "), More: more}
		var dir string
		if wd, err := os.Getwd(); err == nil {
			dir = wd
		}
		if dir != "" {
			base, _, berr := forge.ProjectDeliveryBase(os.Getenv, b.Project())
			if berr != nil {
				base = "" // no base anybody chose: nothing recorded, nothing refused
			}
			head, rb, err := reviewFacts(reviewGitIn(dir), config.Machine(os.Getenv).String("delivery.forge"), base, branch, commit)
			if err != nil {
				return fmt.Errorf("request review: %w", err)
			}
			o.Commit, o.ReviewBase = head, rb
		}
		// One open step per request (sibling-enforce §3.1): the open steps
		// of the request are judged in this checkout; the board refuses the
		// review while one is not delivered.
		steps, err := judgeTask(ctx, b, realStepJudger(dir, b.Project()), args[1], branch, false)
		if err != nil {
			return fmt.Errorf("request review: %w", err)
		}
		o.Steps = steps
		if err := b.ReviewRequestOpts(ctx, args[1], self, o); err != nil {
			return err
		}
		auditStepsMerged(ctx, b, self, args[1], steps)
		return nil
	case "block":
		if len(args) < 3 {
			return fmt.Errorf("usage: request block <task> <reason>")
		}
		return b.BlockRequest(ctx, args[1], self, strings.Join(args[2:], " "))
	case "done":
		args, commit := extractFlag(args, "--commit")
		args, branch := extractFlag(args, "--branch")
		args, noCode := extractFlag(args, "--no-code")
		if commit != "" && !commitRE.MatchString(commit) {
			return fmt.Errorf("request done: --commit wants 7 to 40 lowercase hex digits, got %q", commit)
		}
		if branch != "" && !validBranch(branch) {
			return fmt.Errorf("request done: --branch %q is not a valid branch name", branch)
		}
		if len(args) < 3 {
			return fmt.Errorf("usage: request done <task> [--commit <sha> | --no-code <why>] [--branch <b>] <reply>")
		}
		suffix, err := checkDone(ctx, b, self, commit, noCode)
		if err != nil {
			return fmt.Errorf("request done %s: %w", args[1], err)
		}
		steps, _, _, err := judgeDone(ctx, b, self, args[1])
		if err != nil {
			return fmt.Errorf("request done: %w", err)
		}
		id, err := b.CompleteRequestSteps(ctx, args[1], self, strings.Join(args[2:], " ")+suffix, commit, branch, steps)
		if err != nil {
			return err
		}
		auditStepsMerged(ctx, b, self, args[1], steps)
		if _, err := fmt.Fprintln(out, id); err != nil {
			return err
		}
		return retroDueLine(ctx, b.RetroDue, args[1], out, os.Stderr)
	default:
		return fmt.Errorf("request: want send|accept|review|block|done|priority|parallel|step|reopen|next or [--json]")
	}
}

// retroDueLine runs the friction check after a done (self-improving loop
// §3.2): when it sends a retro it says so in one line. The done itself is
// already recorded: a failed check is told on errOut, never turned into the
// done's failure.
func retroDueLine(ctx context.Context, due func(context.Context, string) (bus.Retro, error), task string, out, errOut io.Writer) error {
	r, err := due(ctx, task)
	if err != nil {
		fmt.Fprintf(errOut, "retro check of %s failed: %v\n", task, err)
		return nil
	}
	if !r.Sent {
		return nil
	}
	_, err = fmt.Fprintf(out, "retro due: %s (%s)\n", r.Task, bus.FrictionSummary(r.Signals))
	return err
}

var commitRE = regexp.MustCompile(`^[0-9a-f]{7,40}$`)

// validBranch applies git check-ref-format --branch: no whitespace or control
// characters, none of ~^:?*[\, no "..", no "@{", no leading "-", no trailing
// ".", and no empty component, component starting with "." or ending in
// ".lock" (which also rules out "//" and a trailing "/").
func validBranch(s string) bool {
	if s == "" || s == "@" || strings.HasPrefix(s, "-") || strings.HasSuffix(s, ".") ||
		strings.Contains(s, "..") || strings.Contains(s, "@{") || strings.ContainsAny(s, "~^:?*[\\ \t") {
		return false
	}
	for _, part := range strings.Split(s, "/") {
		if part == "" || strings.HasPrefix(part, ".") || strings.HasSuffix(part, ".lock") {
			return false
		}
	}
	for _, r := range s {
		if r < 0x20 || r == 0x7f {
			return false
		}
	}
	return true
}

// requestGetenv reads the caller's environment for request send (a seam for
// the tests).
var requestGetenv = os.Getenv

// requestStderr is where request send says an agent is at its limit (a seam
// for tests).
var requestStderr io.Writer = os.Stderr

// wipLimit is board.wip_limit for project: config.toml's
// [project.<project>.board], then [board], then 2 (wip-limit §3.3). No env
// variable is read.
func wipLimit(project string) int {
	f := config.Load(config.Path(requestGetenv), "config.toml")
	if n, ok := config.ProjectValue(f, nil, project, "board.wip_limit").Value.(int); ok {
		return n
	}
	return 0
}

// coderCap is board.coder_cap for project (claude-bp §5): config.toml's
// [project.<project>.board], then [board], then 3; a value that is not a
// whole number is the default (the cap stays on). No env variable is read.
func coderCap(project string) int {
	f := config.Load(config.Path(requestGetenv), "config.toml")
	if n, ok := config.ProjectValue(f, nil, project, "board.coder_cap").Value.(int); ok && n >= 0 {
		return n
	}
	if k, ok := config.Lookup("board.coder_cap"); ok {
		if n, ok := k.Default.(int); ok {
			return n
		}
	}
	return 3
}

// gatedRoles are roles.toml's roles whose check_gate is on (claude-bp §1.1),
// the ones board.coder_cap counts. A manifest that cannot be read gives the
// built-in default (coder, coder2), named on stderr: the cap stays on.
func gatedRoles() []string {
	path, err := rolecfg.ManifestPath(requestGetenv)
	var m *rolecfg.Manifest
	if err == nil {
		m, err = rolecfg.Load(path)
	}
	if err != nil {
		def := rolecfg.DefaultGated()
		fmt.Fprintf(requestStderr, "board.coder_cap: roles.toml unreadable (%v): counting %s\n", err, strings.Join(def, ", "))
		return def
	}
	var out []string
	for _, r := range m.RoleNames() {
		if m.CheckGate(r) {
			out = append(out, r)
		}
	}
	return out
}

// atLimitLine is request send's line when its target is at its limit
// (wip-limit §3.4, the person's Q5: queued, never refused): what the target
// holds, and the other agents under their limit that hold a request of this
// project, so master can route. Nothing when under the limit, no limit, or
// the board cannot be read.
func atLimitLine(ctx context.Context, b *bus.Bus, target string) {
	limit := wipLimit(b.Project())
	if limit <= 0 {
		return
	}
	board, err := b.Board(ctx)
	if err != nil {
		return
	}
	held := map[string][]string{}
	for task, e := range board {
		if r := e.Request; r != nil {
			if _, ok := held[r.Target]; !ok {
				held[r.Target] = nil
			}
			if e.State == "accepted" {
				held[r.Target] = append(held[r.Target], task)
			}
		}
	}
	mine := held[target]
	if len(mine) < limit {
		return
	}
	sort.Strings(mine)
	var others []string
	for agent, tasks := range held {
		if agent != target && len(tasks) < limit {
			others = append(others, fmt.Sprintf("%s %d/%d", agent, len(tasks), limit))
		}
	}
	sort.Strings(others)
	line := fmt.Sprintf("%s is at its wip limit (%d/%d: %s): queued", target, len(mine), limit, strings.Join(mine, ", "))
	if len(others) > 0 {
		line += "; " + strings.Join(others, ", ")
	}
	fmt.Fprintln(requestStderr, line)
}

// readArchive lets b's board reads ask the history archive for a request
// body the stream trimmed: archived, not missing (body-lost-fix). Each id is
// read once per process.
func readArchive(b *bus.Bus) {
	b.SetEntryArchive(busarchive.Memo(b.ProjectID, requestArchive(b)))
}

// requestArchive is request send's archive of cmd entries (a seam for tests).
var requestArchive = func(b *bus.Bus) bus.EntryArchive {
	return busarchive.Entry(b.Project(), projectArchive(b, os.Getenv))
}
