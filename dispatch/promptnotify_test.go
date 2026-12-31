package dispatch

import (
	"context"
	"errors"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/netbja/agent-bus-monitor/bus"
)

// promptLoop is a dispatcher holding the lease whose last observation shows
// coder (pid 10, pane w2:pA) blocked on its client's prompt since `since`,
// read at `at`.
func promptLoop(t *testing.T, b *bus.Bus, token string, desk *fakeDesktop, since, at int64) *loop {
	t.Helper()
	ok, err := b.AcquireDispatch(context.Background(), token, time.Minute)
	if err == nil && !ok { // a second loop of the same holder
		ok, err = b.RenewDispatch(context.Background(), token, time.Minute)
	}
	if err != nil || !ok {
		t.Fatalf("lease %s = %v, %v", token, ok, err)
	}
	l := &loop{b: b, token: token, last: map[string]string{}, cfg: Config{EscalateTo: "master", Log: io.Discard,
		Prompt: PromptConfig{Grace: 30 * time.Second, Notify: desk.Notify}}}
	l.observeAt("coder", bus.Observation{State: "blocked", PID: 10, Since: since, At: at})
	return l
}

// observeAt replaces the last observation of agent, as a pass would.
func (l *loop) observeAt(agent string, o bus.Observation) {
	if l.obs == nil {
		l.obs = map[string]Observation{}
	}
	l.obs[agent] = o
	l.obsFresh = true
}

var coderSnap = map[string]bus.AgentSnapshot{"coder": {State: "working", PID: 10, Pane: "w2:pA"}}

// One desktop notification per episode (the observation's pid and since);
// the same episode read again is silent, a new since rings again, and the
// notification names project, agent and pane. Nothing is written to a stream.
func TestPromptNotifyOncePerEpisode(t *testing.T) {
	b, r := dialRun(t)
	ctx := context.Background()
	desk := &fakeDesktop{}
	l := promptLoop(t, b, "prompt-holder", desk, 1000, 1000+31_000)
	if err := l.promptNotices(ctx, coderSnap); err != nil {
		t.Fatal(err)
	}
	want := "agentbus " + b.Project() + ": " + b.Project() + ": coder waits on a prompt in its pane (w2:pA)"
	if s := desk.Sent(); len(s) != 1 || s[0] != want {
		t.Fatalf("desktop: %q, want %q", s, want)
	}
	l.observeAt("coder", bus.Observation{State: "blocked", PID: 10, Since: 1000, At: 1000 + 46_000})
	if err := l.promptNotices(ctx, coderSnap); err != nil {
		t.Fatal(err)
	}
	if s := desk.Sent(); len(s) != 1 {
		t.Fatalf("same episode rang again: %q", s)
	}
	// Answered, then a new prompt: a new since is a new episode.
	l.observeAt("coder", bus.Observation{State: "working", PID: 10, Since: 50_000, At: 50_000})
	if err := l.promptNotices(ctx, coderSnap); err != nil {
		t.Fatal(err)
	}
	if marks, _ := b.QuotaMarks(ctx); marks[promptMark("coder")] != "" {
		t.Fatalf("an ended episode keeps its mark: %v", marks)
	}
	l.observeAt("coder", bus.Observation{State: "blocked", PID: 10, Since: 90_000, At: 125_000})
	if err := l.promptNotices(ctx, coderSnap); err != nil {
		t.Fatal(err)
	}
	if s := desk.Sent(); len(s) != 2 {
		t.Fatalf("a new episode did not ring: %q", s)
	}
	for _, k := range []string{"cmd", "notify"} {
		if n := len(entries(t, r, b, k)); n != 0 {
			t.Fatalf("%d %s entries written: the notification is desktop only", n, k)
		}
	}
	// A dispatcher that lost the lease rings nothing.
	l2 := &loop{b: b, token: "not-the-holder", last: map[string]string{}, cfg: l.cfg}
	l2.observeAt("coder", bus.Observation{State: "blocked", PID: 10, Since: 200_000, At: 240_000})
	if err := l2.promptNotices(ctx, coderSnap); !errors.Is(err, bus.ErrNotHolder) {
		t.Fatalf("a non-holder: %v", err)
	}
	if s := desk.Sent(); len(s) != 2 {
		t.Fatalf("a non-holder rang: %q", s)
	}
}

// The grace: a prompt answered within it never rings; one still there once it
// has passed does; a grace of 0 turns the notification off.
func TestPromptNotifyGrace(t *testing.T) {
	b, _ := dialRun(t)
	ctx := context.Background()
	desk := &fakeDesktop{}
	l := promptLoop(t, b, "grace-holder", desk, 1000, 1000+15_000)
	if err := l.promptNotices(ctx, coderSnap); err != nil {
		t.Fatal(err)
	}
	if s := desk.Sent(); len(s) != 0 {
		t.Fatalf("rang within the grace: %q", s)
	}
	l.observeAt("coder", bus.Observation{State: "blocked", PID: 10, Since: 1000, At: 1000 + 30_000})
	if err := l.promptNotices(ctx, coderSnap); err != nil {
		t.Fatal(err)
	}
	if s := desk.Sent(); len(s) != 1 {
		t.Fatalf("did not ring once the grace passed: %q", s)
	}
	off := promptLoop(t, b, "grace-holder", desk, 5000, 5000+600_000)
	off.cfg.Prompt.Grace = 0
	if err := off.promptNotices(ctx, coderSnap); err != nil {
		t.Fatal(err)
	}
	if s := desk.Sent(); len(s) != 1 {
		t.Fatalf("rang with the notification off: %q", s)
	}
}

// The prompt flag's suppressions, plus a swap: an agent that declares blocked,
// has an open ask, is being swapped, or whose observation is of
// another process, or another state, is not rung for.
func TestPromptNotifySuppressions(t *testing.T) {
	b, r := dialRun(t)
	ctx := context.Background()
	if _, _, err := b.Ask(ctx, bus.AskDef{From: "asker", Title: "T", Questions: []bus.AskQuestion{
		{ID: "d", Header: "Date", Question: "When?", Options: []bus.AskOption{{Label: "Mon"}}}}}, ""); err != nil {
		t.Fatal(err)
	}
	if err := r.Set(ctx, bus.SwapKey(b.Project(), "swapped"), "intent", time.Minute).Err(); err != nil {
		t.Fatal(err)
	}
	desk := &fakeDesktop{}
	l := promptLoop(t, b, "supp-holder", desk, 1000, 60_000)
	snaps := map[string]bus.AgentSnapshot{}
	for name, s := range map[string]bus.AgentSnapshot{
		"blocker": {State: "blocked"}, "asker": {State: "waiting"},
		"swapped": {State: "working"}, "replaced": {State: "working", PID: 11}, "idle": {State: "idle"},
	} {
		if s.PID == 0 {
			s.PID = 10
		}
		s.Pane = "w2:p" + name
		snaps[name] = s
		state := "blocked"
		if name == "idle" {
			state = "idle"
		}
		l.observeAt(name, bus.Observation{State: state, PID: 10, Since: 1000, At: 60_000})
	}
	delete(l.obs, "coder")
	if err := l.promptNotices(ctx, snaps); err != nil {
		t.Fatal(err)
	}
	if s := desk.Sent(); len(s) != 0 {
		t.Fatalf("rang for a suppressed agent: %q", s)
	}
}

// During a project pause nobody is rung for; the episode rings once it ends.
func TestPromptNotifyWaitsForThePause(t *testing.T) {
	b, _ := dialRun(t)
	ctx := context.Background()
	desk := &fakeDesktop{}
	l := promptLoop(t, b, "pause-prompt", desk, 1000, 60_000)
	l.rt = newFakeRT(alwaysReady)
	l.cfg.Horizon = bus.DefaultHorizon
	registerSession(t, b, "coder", "w2:pA", "")
	if _, err := b.SetPause(ctx, "pilot", "master", "lunch", time.Now().Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	l.obs["coder"] = bus.Observation{State: "blocked", PID: testPID, Since: 1000, At: 60_000}
	if err := l.reconcile(ctx); err != nil {
		t.Fatal(err)
	}
	if s := desk.Sent(); len(s) != 0 {
		t.Fatalf("rang during the pause: %q", s)
	}
	if _, err := b.Resume(ctx, "pilot", ""); err != nil {
		t.Fatal(err)
	}
	if err := l.reconcile(ctx); err != nil {
		t.Fatal(err)
	}
	if s := desk.Sent(); len(s) != 1 || !strings.Contains(s[0], "coder waits on a prompt in its pane (w2:pA)") {
		t.Fatalf("after the pause: %q", s)
	}
}

// A runner that fails, or none (no notify-send), is a logged note: the pass
// goes on, and the episode is marked, so it is not retried every pass.
func TestPromptNotifyRunnerFailure(t *testing.T) {
	b, _ := dialRun(t)
	ctx := context.Background()
	desk := &fakeDesktop{}
	logs := &syncBuf{}
	l := promptLoop(t, b, "fail-holder", desk, 1000, 60_000)
	l.cfg.Log = logs
	calls := 0
	l.cfg.Prompt.Notify = func(context.Context, string, string) error { calls++; return errors.New("no display") }
	if err := l.promptNotices(ctx, coderSnap); err != nil {
		t.Fatalf("a failed runner failed the pass: %v", err)
	}
	if calls != 1 || !strings.Contains(logs.String(), "no display") {
		t.Fatalf("calls %d, log %q", calls, logs.String())
	}
	l.observeAt("coder", bus.Observation{State: "blocked", PID: 10, Since: 1000, At: 75_000})
	if err := l.promptNotices(ctx, coderSnap); err != nil || calls != 1 {
		t.Fatalf("retried the same episode: calls %d, %v", calls, err)
	}

	none := promptLoop(t, b, "fail-holder", desk, 2000, 60_000)
	none.cfg.Log = logs
	none.cfg.Prompt.Notify = nil
	if err := none.promptNotices(ctx, coderSnap); err != nil {
		t.Fatalf("no runner failed the pass: %v", err)
	}
	if !strings.Contains(logs.String(), "notify-send") {
		t.Fatalf("no note for a missing runner: %q", logs.String())
	}
}

// An agent that leaves the observation while blocked (forgotten, its
// identity lost) loses its mark at the next pass; the marks of others stay.
func TestPromptNotifyDropsTheMarkOfAnAgentNoLongerObserved(t *testing.T) {
	b, _ := dialRun(t)
	ctx := context.Background()
	desk := &fakeDesktop{}
	l := promptLoop(t, b, "gone-holder", desk, 1000, 60_000)
	if err := b.FencedQuotaSet(ctx, "gone-holder", "hold:anthropic", "x"); err != nil {
		t.Fatal(err)
	}
	if err := l.promptNotices(ctx, coderSnap); err != nil {
		t.Fatal(err)
	}
	if marks, _ := b.QuotaMarks(ctx); marks[promptMark("coder")] != "10:1000" {
		t.Fatalf("no mark: %v", marks)
	}
	// Still observed and still blocked: the sweep keeps its mark, so no pass
	// rings the same episode again.
	for _, at := range []int64{75_000, 90_000} {
		l.observeAt("coder", bus.Observation{State: "blocked", PID: 10, Since: 1000, At: at})
		if err := l.promptNotices(ctx, coderSnap); err != nil {
			t.Fatal(err)
		}
		if marks, _ := b.QuotaMarks(ctx); marks[promptMark("coder")] != "10:1000" || len(desk.Sent()) != 1 {
			t.Fatalf("at %d: marks %v, rang %q", at, marks, desk.Sent())
		}
	}
	delete(l.obs, "coder")
	l.observeAt("other", bus.Observation{State: "idle", PID: 3, Since: 1, At: 60_000})
	if err := l.promptNotices(ctx, coderSnap); err != nil {
		t.Fatal(err)
	}
	marks, _ := b.QuotaMarks(ctx)
	if _, ok := marks[promptMark("coder")]; ok || marks["hold:anthropic"] != "x" {
		t.Fatalf("marks after coder left the observation: %v", marks)
	}
}

// Each observation is judged once: until the next pass, nothing is read
// again, so a mark deleted in between does not ring the same episode twice.
func TestPromptNotifyJudgesEachObservationOnce(t *testing.T) {
	b, _ := dialRun(t)
	ctx := context.Background()
	desk := &fakeDesktop{}
	l := promptLoop(t, b, "once-holder", desk, 1000, 60_000)
	if err := l.promptNotices(ctx, coderSnap); err != nil {
		t.Fatal(err)
	}
	if err := b.FencedQuotaDel(ctx, "once-holder", promptMark("coder")); err != nil {
		t.Fatal(err)
	}
	if err := l.promptNotices(ctx, coderSnap); err != nil { // the same pass's observation
		t.Fatal(err)
	}
	if s := desk.Sent(); len(s) != 1 {
		t.Fatalf("one observation rang %d times: %q", len(s), s)
	}
}

// A10: a just-launched agent is bound (pid, pane) before its client shows a
// pre-session dialog, and has declared no state yet; its blocked pane rings
// like any prompt, so a pop stuck on a trust or hooks dialog is not silent.
func TestPromptNotifyBeforeTheFirstStatus(t *testing.T) {
	b, _ := dialRun(t)
	desk := &fakeDesktop{}
	l := promptLoop(t, b, "first-status-holder", desk, 1000, 1000+31_000)
	bound := map[string]bus.AgentSnapshot{"coder": {PID: 10, Pane: "w2:pA"}} // bind only: no state
	if err := l.promptNotices(context.Background(), bound); err != nil {
		t.Fatal(err)
	}
	if s := desk.Sent(); len(s) != 1 {
		t.Fatalf("a bound agent with no status yet did not ring: %q", s)
	}
}

// While notifications' own desktop target rings for prompts (the person's
// answer 6), the dispatcher marks the episode and does not ring a second
// time; once the target is gone it rings again for a new episode.
func TestPromptNotifySkippedForTheDesktopTarget(t *testing.T) {
	b, _ := dialRun(t)
	ctx := context.Background()
	desk := &fakeDesktop{}
	l := promptLoop(t, b, "prompt-skip", desk, 1000, 1000+31_000)
	skip := true
	var asked int64
	l.cfg.Prompt.Skip = func(_ context.Context, since int64) bool { asked = since; return skip }
	if err := l.promptNotices(ctx, coderSnap); err != nil {
		t.Fatal(err)
	}
	if s := desk.Sent(); len(s) != 0 {
		t.Fatalf("rang twice with a desktop target: %q", s)
	}
	if marks, _ := b.QuotaMarks(ctx); marks[promptMark("coder")] == "" || asked != 1000 {
		t.Fatalf("the episode is not marked, or Skip was not asked with its since (%d)", asked)
	}
	skip = false
	l.observeAt("coder", bus.Observation{State: "blocked", PID: 10, Since: 90_000, At: 125_000})
	if err := l.promptNotices(ctx, coderSnap); err != nil {
		t.Fatal(err)
	}
	if s := desk.Sent(); len(s) != 1 {
		t.Fatalf("no ring once the target is gone: %q", s)
	}
}

// false-waiting: an agent that declares waiting with no open ask is rung for:
// its declaration asks nobody anything.
func TestNotifyRingsForADeclaredWait(t *testing.T) {
	b, _ := dialRun(t)
	ctx := context.Background()
	snaps := map[string]bus.AgentSnapshot{"waiter": {State: "waiting", PID: 10, Pane: "w2:pW"}}
	desk := &fakeDesktop{}
	l := promptLoop(t, b, "wait-prompt", desk, 1000, 60_000)
	delete(l.obs, "coder")
	l.observeAt("waiter", bus.Observation{State: "blocked", PID: 10, Since: 1000, At: 60_000})
	if err := l.promptNotices(ctx, snaps); err != nil {
		t.Fatal(err)
	}
	if s := desk.Sent(); len(s) != 1 {
		t.Errorf("a prompt: rang %q, want once", s)
	}
}

func TestStuckRingsForADeclaredWait(t *testing.T) {
	b, _ := dialRun(t)
	desk := &fakeDesktop{}
	l := stuckLoop(t, b, "wait-stuck", desk)
	l.observeAt("waiter", unknownScreen("h1", 1000, 1000+600_000))
	if err := l.promptNotices(context.Background(), map[string]bus.AgentSnapshot{"waiter": {State: "waiting", PID: 10, Pane: "w2:pW"}}); err != nil {
		t.Fatal(err)
	}
	if s := desk.Sent(); len(s) != 1 {
		t.Errorf("a stuck screen: rang %q, want once", s)
	}
}
