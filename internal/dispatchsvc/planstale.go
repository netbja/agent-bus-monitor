package dispatchsvc

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"syscall"
	"time"

	"github.com/netbja/agent-bus-monitor/config"
	"github.com/netbja/agent-bus-monitor/health"
	"github.com/netbja/agent-bus-monitor/plan"
)

// planGitOutMax bounds what one git read of plan-stale returns.
const planGitOutMax = 256 << 10

// gitRead runs a read-only git command in root, as trackedPaths does: its
// own process group, killed on the context's end, its output capped. Every
// call passes -c core.fsmonitor=false -c core.pager=cat (the architect's
// plan-drift design, kept by plan-stale): a configured program never runs.
func gitRead(ctx context.Context, root string, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, "git", args...)
	cmd.Dir = root
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error {
		if cmd.Process == nil {
			return os.ErrProcessDone
		}
		return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
	}
	cmd.WaitDelay = time.Second
	// The cap stops git while it writes (reviewer-codex): a writer that
	// keeps at most the cap, and past it kills the group, so an endless or
	// huge output is never buffered whole.
	out := &capWriter{max: planGitOutMax, over: func() {
		if cmd.Process != nil {
			_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		}
	}}
	cmd.Stdout = out
	err := cmd.Run()
	if out.past {
		return "", fmt.Errorf("git output past %d bytes", planGitOutMax)
	}
	if err != nil {
		return "", err
	}
	return out.buf.String(), nil
}

// capWriter keeps up to max bytes; the first write past it calls over once
// and fails, so the command's copy stops.
type capWriter struct {
	buf  strings.Builder
	max  int
	past bool
	over func()
}

func (w *capWriter) Write(p []byte) (int, error) {
	if w.past {
		return 0, errCapPast
	}
	if w.buf.Len()+len(p) > w.max {
		w.past = true
		w.over()
		return 0, errCapPast
	}
	w.buf.Write(p)
	return len(p), nil
}

var errCapPast = errors.New("output past the cap")

var gitSafe = []string{"-c", "core.fsmonitor=false", "-c", "core.pager=cat"}

// planTagArgs is plan-stale's one git read: the checkout's tags and their
// creation times (busmon's Releases reads them the same way).
func planTagArgs() []string {
	return append(append([]string{}, gitSafe...), "for-each-ref", "--format=%(refname:short)%09%(creatordate:unix)", "refs/tags/")
}

// openAndLastDone counts the rows not done (unknown counts as open: never
// a warning on a guess) and gives the newest done time, zero when none has one.
func openAndLastDone(rows []plan.Row) (open int, last time.Time) {
	for _, r := range rows {
		if r.State != plan.Done {
			open++
		} else if at := time.UnixMilli(r.DoneAt); r.DoneAt > 0 && at.After(last) {
			last = at
		}
	}
	return open, last
}

// realPlanGit reads the repository the dispatch service runs in (its working
// directory, as tracked-secrets reads it). Nothing fetches: the dispatcher
// never touches the network for this.
func realPlanGit(ctx context.Context, args ...string) (string, error) {
	root, err := os.Getwd()
	if err != nil {
		return "", err
	}
	return gitRead(ctx, root, args...)
}

// planStale is the check plan-stale (plan-lifecycle §A5): the loaded plan,
// its tasks' derived states, the recorded draft and the checkout's tags,
// judged at the broker's time against plan.stale_after, read each pass.
// Warn, never fail; unknown when a read fails.
func (s *stallReader) planStale(ctx context.Context) (health.Outcome, error) {
	in := s.planStaleInput(ctx)
	s.keep(func() { s.lastStale = &in }) // every return: never a stale wake
	return health.EvaluatePlanStale(in), nil
}

func (s *stallReader) planStaleInput(ctx context.Context) health.PlanStaleInput {
	in := health.PlanStaleInput{After: config.Machine(s.getenv).Duration("plan.stale_after")}
	fail := func(phrase string) health.PlanStaleInput {
		in.ReadErr = phrase
		return in
	}
	clock := s.redisNow
	if clock == nil {
		clock = s.b.ServerTime
	}
	now, err := clock(ctx)
	if err != nil {
		return fail("broker time unavailable")
	}
	in.Now = now
	rec, ok, err := s.b.Plan(ctx)
	if err != nil {
		return fail("the plan unavailable")
	}
	if !ok {
		return in
	}
	f, err := plan.Parse([]byte(rec.File))
	if err != nil {
		return fail("the loaded plan does not parse")
	}
	in.Planned, in.Plan, in.LoadedAt = true, f.Plan, time.UnixMilli(rec.LoadedAt)
	verdicts, err := s.readVerdicts(ctx)
	if err != nil {
		return fail("the verdict ledger unavailable")
	}
	pin, errs := plan.ReadWithVerdicts(ctx, s.b, f, verdicts, true)
	if len(errs) > 0 {
		return fail("the plan's tasks unavailable")
	}
	in.Open, in.LastDone = openAndLastDone(plan.Derive(f, pin))
	_, draft, err := s.b.PlanDraft(ctx)
	if err != nil {
		return fail("the plan draft unavailable")
	}
	in.Draft = draft
	readGit := s.planGit
	if readGit == nil {
		readGit = realPlanGit
	}
	out, err := readGit(ctx, planTagArgs()...)
	if err != nil {
		in.TagsErr = "git for-each-ref failed: " + err.Error()
		return in
	}
	in.Tags = health.ParseReleaseTags(out)
	return in
}
