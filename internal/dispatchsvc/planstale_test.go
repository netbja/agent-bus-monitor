package dispatchsvc

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/health"
	"github.com/netbja/agent-bus-monitor/internal/bustest"
	"github.com/netbja/agent-bus-monitor/plan"
)

// plan-stale read from a live project (test Redis), git faked, the broker's
// clock moved forward: a plan whose every task is done warns past
// plan.stale_after and wakes master once; a recorded draft silences it; a
// release tag that closes the plan warns on its own; a failed read is
// unknown, never ok.
func TestPlanStaleReadsALiveProject(t *testing.T) {
	w := newStallWorld(t)
	ctx := context.Background()
	if err := w.b.ClearPlan(ctx); err != nil { // the stall world loads one of its own
		t.Fatal(err)
	}
	ahead := time.Duration(0)
	w.s.redisNow = func(ctx context.Context) (time.Time, error) {
		now, err := w.b.ServerTime(ctx)
		return now.Add(ahead), err
	}
	var tagArgs []string
	tags := ""
	w.s.planGit = func(_ context.Context, args ...string) (string, error) {
		tagArgs = args
		return tags, nil
	}
	if out := w.run(w.s.planStale); out.Status != health.OK || out.Detail != "no plan loaded" {
		t.Fatalf("no plan: %+v", out)
	}
	file := `{"plan":"v0.34","tasks":[{"id":"a","title":"A","owner":"coder"},{"id":"b","title":"B","owner":"coder"}]}`
	if err := w.b.LoadPlan(ctx, "docs/plans/v0.34.json", "abc1234", []byte(file), []string{"a", "b"}); err != nil {
		t.Fatal(err)
	}
	if err := w.b.PlanDone(ctx, "a"); err != nil {
		t.Fatal(err)
	}
	ahead = 30 * time.Hour
	if out := w.run(w.s.planStale); out.Status != health.OK || out.Detail != "plan v0.34: 1 open task" {
		t.Fatalf("one open: %+v", out)
	}
	if got := strings.Join(tagArgs, " "); got != "-c core.fsmonitor=false -c core.pager=cat for-each-ref --format=%(refname:short)%09%(creatordate:unix) refs/tags/" {
		t.Fatalf("git %q", got)
	}
	if err := w.b.PlanDone(ctx, "b"); err != nil {
		t.Fatal(err)
	}
	ahead = 23 * time.Hour
	if out := w.run(w.s.planStale); out.Status != health.OK || !strings.Contains(out.Detail, "no open task for 23h") {
		t.Fatalf("under the setting: %+v", out)
	}
	ahead = 25 * time.Hour
	out := w.run(w.s.planStale)
	if out.Status != health.Warn || !strings.Contains(out.Detail, "plan v0.34 has had no open task for 2") {
		t.Fatalf("stale: %+v", out)
	}
	for i := 0; i < 2; i++ {
		if err := w.s.stallWake(ctx, "stall-holder", "plan-stale"); err != nil {
			t.Fatal(err)
		}
	}
	if got := w.DispatchDirectives("master"); len(got) != 1 || !strings.Contains(got[0], "plan v0.34 has no open task: ask the drafter for the next plan") {
		t.Fatalf("master woken %q", got)
	}
	// The setting is read each pass: a longer one, not yet stale.
	cfg := filepath.Join(w.env["XDG_CONFIG_HOME"], "agentbus", "config.toml")
	if err := os.MkdirAll(filepath.Dir(cfg), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(cfg, []byte("[plan]\nstale_after = \"72h\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if out := w.run(w.s.planStale); out.Status != health.OK || !strings.Contains(out.Detail, "plan.stale_after 72h") {
		t.Fatalf("plan.stale_after 72h: %+v", out)
	}
	if err := os.Remove(cfg); err != nil {
		t.Fatal(err)
	}
	// A release tag that closes the plan, past the setting, warns too.
	now, err := w.b.ServerTime(ctx)
	if err != nil {
		t.Fatal(err)
	}
	tags = "v0.33.0\t1600000000\nv0.34.0\t" + strconv.FormatInt(now.Add(2*time.Second).Unix(), 10) + "\n"
	if out := w.run(w.s.planStale); out.Status != health.Warn || !strings.Contains(out.Detail, "release v0.34.0 closed plan v0.34 24h ago") {
		t.Fatalf("release: %+v", out)
	}
	// A draft of the next plan silences both.
	if err := w.b.SetPlanDraft(ctx, bus.PlanDraft{Plan: "v0.35", Path: "docs/plans/v0.35.json", Commit: "def5678", By: "architect"}, bus.PlanDraft{}); err != nil {
		t.Fatal(err)
	}
	if out := w.run(w.s.planStale); out.Status != health.OK || !strings.Contains(out.Detail, "a draft of the next plan is recorded") {
		t.Fatalf("draft: %+v", out)
	}
	d, _, err := w.b.PlanDraft(ctx)
	if err != nil || w.b.DropPlanDraft(ctx, d) != nil {
		t.Fatal("drop the draft")
	}
	// The tags unread: the release case is not judged, the open case still is.
	w.s.planGit = func(context.Context, ...string) (string, error) { return "", errors.New("not a git repository") }
	if out := w.run(w.s.planStale); out.Status != health.Warn || strings.Contains(out.Detail, "release") {
		t.Fatalf("tags unread, nothing open: %+v", out)
	}
	ahead = time.Hour
	if out := w.run(w.s.planStale); out.Status != health.Unknown || !strings.Contains(out.Detail, "release tags unread: git for-each-ref failed: not a git repository") {
		t.Fatalf("tags unread: %+v", out)
	}
	// The tasks unread (the facts key the wrong type): unknown, never a
	// count from a partial read.
	r, err := bustest.Connect("") // the test broker the stall world opened
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	if err := r.Del(ctx, bus.PlanFactsKey(w.b.Project())).Err(); err != nil {
		t.Fatal(err)
	}
	if err := r.Set(ctx, bus.PlanFactsKey(w.b.Project()), "x", 0).Err(); err != nil {
		t.Fatal(err)
	}
	ahead = 25 * time.Hour
	if out := w.run(w.s.planStale); out.Status != health.Unknown || out.Detail != "the plan's tasks unavailable" {
		t.Fatalf("tasks unread: %+v", out)
	}
	w.s.redisNow = func(context.Context) (time.Time, error) { return time.Time{}, errors.New("down") }
	if out := w.run(w.s.planStale); out.Status != health.Unknown || out.Detail != "broker time unavailable" {
		t.Fatalf("no clock: %+v", out)
	}
	if w := health.PlanStaleWakes(*w.s.lastStale, "master"); len(w) != 0 {
		t.Fatalf("a failed read kept a wake: %+v", w)
	}
}

// Every state but done is open, unknown included; the newest done time is
// kept whatever the rows' order, a done with no time read as none.
func TestOpenAndLastDone(t *testing.T) {
	ms := func(h int) int64 { return time.Date(2026, 11, 29, h, 0, 0, 0, time.UTC).UnixMilli() }
	rows := []plan.Row{{State: plan.Done, DoneAt: ms(9)}, {State: plan.Done, DoneAt: ms(11)}, {State: plan.Done, DoneAt: ms(10)}, {State: plan.Done}}
	if open, last := openAndLastDone(rows); open != 0 || !last.Equal(time.UnixMilli(ms(11))) {
		t.Fatalf("all done: %d %v", open, last)
	}
	for _, st := range []plan.State{plan.Waiting, plan.Answered, plan.Blocked, plan.InReview, plan.InProgress, plan.Upcoming, plan.Unknown} {
		if open, _ := openAndLastDone(append(rows, plan.Row{State: st})); open != 1 {
			t.Errorf("%s: %d open", st, open)
		}
	}
	if open, last := openAndLastDone([]plan.Row{{State: plan.Done}}); open != 0 || !last.IsZero() {
		t.Fatalf("a done with no time: %d %v", open, last)
	}
	if open, last := openAndLastDone(nil); open != 0 || !last.IsZero() {
		t.Fatalf("no rows: %d %v", open, last)
	}
}

// The real git read, on a throwaway repository: the tags and their times as
// the check reads them, and the output cap.
func TestPlanStaleRealGit(t *testing.T) {
	dir := t.TempDir()
	git := func(args ...string) string {
		t.Helper()
		out, err := gitRead(context.Background(), dir, append([]string{"-c", "user.name=t", "-c", "user.email=t@example.invalid"}, args...)...)
		if err != nil {
			t.Fatalf("git %v: %v", args, err)
		}
		return strings.TrimSpace(out)
	}
	git("init", "-q")
	git("commit", "-q", "--allow-empty", "-m", "start")
	git("tag", "-a", "-m", "release", "v0.34.0")
	git("tag", "v0.34.1")
	out, err := gitRead(context.Background(), dir, planTagArgs()...)
	if err != nil {
		t.Fatal(err)
	}
	tags := health.ParseReleaseTags(out)
	if len(tags) != 2 || tags[0].Name != "v0.34.0" || tags[1].Name != "v0.34.1" || time.Since(tags[0].At) > time.Minute || time.Since(tags[1].At) > time.Minute {
		t.Fatalf("tags %+v from %q", tags, out)
	}
	// The output is capped: more than the cap is an error, never a partial read.
	big := strings.Repeat("x", planGitOutMax+10)
	if err := os.WriteFile(filepath.Join(dir, "big"), []byte(big), 0o644); err != nil {
		t.Fatal(err)
	}
	git("add", "big")
	git("commit", "-q", "-m", "big")
	if _, err := gitRead(context.Background(), dir, "show", "HEAD:big"); err == nil || !strings.Contains(err.Error(), "past") {
		t.Fatalf("an output past the cap: %v", err)
	}
	// reviewer-codex (plan-drift): the cap stops git while it writes, never
	// after buffering everything.
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	start := time.Now()
	_, err = gitRead(ctx, dir, "-c", "alias.flood=!yes", "flood")
	if err == nil || !strings.Contains(err.Error(), "past") || time.Since(start) > 5*time.Second {
		t.Fatalf("an endless output: %v after %v", err, time.Since(start))
	}
}
