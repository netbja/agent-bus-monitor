package dispatch

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/redis/go-redis/v9"

	"github.com/netbja/agent-bus-monitor/bus"
	"github.com/netbja/agent-bus-monitor/termhost"
)

// The Runtime takes a termhost.Line, never text (herdr exit 4.2, step 1):
// Prompt's parameters are the context, the pane and the line, and nothing
// else crosses the seam.
func TestRuntimePromptTakesALine(t *testing.T) {
	m, _ := reflect.TypeOf((*Runtime)(nil)).Elem().MethodByName("Prompt")
	ft := m.Type
	if ft.NumIn() != 3 || ft.In(1).Kind() != reflect.String || ft.In(2) != reflect.TypeOf(termhost.Line{}) {
		t.Fatalf("Prompt %v, want (ctx, pane, termhost.Line)", ft)
	}
}

func TestDefaultConfigPinnedValues(t *testing.T) {
	c := DefaultConfig()
	if c.Horizon != 24*time.Hour || c.Retry != 60*time.Second || c.EscalateAfter != 10*time.Minute ||
		c.Tick != 5*time.Second || c.Lease != 15*time.Second || c.Renew != 5*time.Second ||
		c.MinPTTL != 5*time.Second || c.MaxTries != 3 || c.EscalateTo != "master" || c.Log == nil {
		t.Fatalf("DefaultConfig = %+v", c)
	}
}

var nonceRE = regexp.MustCompile(`^\[agentbus#([0-9a-f]{6})\] `)

func TestRunWakesUnarmedIdleAgent(t *testing.T) {
	b, _ := dialRun(t)
	register(t, b, "coder", "p-coder")
	send(t, b, "coder", "build it")
	rt := newFakeRT(alwaysReady)
	start(t, b, rt, fastConfig())

	waitFor(t, 3*time.Second, "a prompt", func() bool { return len(rt.Prompts()) == 1 })
	p := rt.Prompts()[0]
	m := nonceRE.FindStringSubmatch(p.Text)
	if p.Pane != "p-coder" || m == nil || m[1] != p.Nonce {
		t.Fatalf("prompt = %+v, want pane p-coder with its nonce marker", p)
	}
	if want, _ := termhost.WakeLine(b.Project(), "coder", 1, p.Nonce); p.Text != want.Text() {
		t.Fatalf("text = %q, want %q", p.Text, want.Text())
	}
	waitFor(t, 2*time.Second, "prompted record", func() bool {
		w, ok := wakeOf(t, b, "coder")
		return ok && w.State == "prompted" && w.Tries == 1 && w.At != 0 && w.PID == testPID
	})
}

func TestRunSkipsArmedAgent(t *testing.T) {
	b, r := dialRun(t)
	register(t, b, "coder", "p-coder")
	r.Set(context.Background(), bus.ReceiverKey(b.Project(), "coder"), "someone", 0)
	send(t, b, "coder", "build it")
	rt := newFakeRT(alwaysReady)
	start(t, b, rt, fastConfig())

	time.Sleep(300 * time.Millisecond)
	if n := len(rt.Prompts()); n != 0 {
		t.Fatalf("prompts = %d, want 0 for an armed agent", n)
	}
	if n := rt.Inspections("p-coder"); n != 0 {
		t.Fatalf("inspections = %d, want 0 (armed agents are not inspected)", n)
	}
}

func TestRunBurstOnePrompt(t *testing.T) {
	b, _ := dialRun(t)
	register(t, b, "coder", "p-coder")
	rt := newFakeRT(alwaysReady)
	start(t, b, rt, fastConfig())
	for i := 0; i < 10; i++ {
		send(t, b, "coder", fmt.Sprintf("msg %d", i))
	}
	waitFor(t, 3*time.Second, "a prompt", func() bool { return len(rt.Prompts()) >= 1 })
	for i := 0; i < 5; i++ {
		send(t, b, "coder", "late")
	}
	time.Sleep(300 * time.Millisecond)
	if n := len(rt.Prompts()); n != 1 {
		t.Fatalf("prompts = %d, want exactly 1 per window", n)
	}
}

func TestRunCrashAfterPromptNoSecondPromptInWindow(t *testing.T) {
	b, _ := dialRun(t)
	register(t, b, "coder", "p-coder")
	send(t, b, "coder", "build it")
	rt := newFakeRT(alwaysReady)
	cfg := fastConfig()
	// Wider than a Run's shutdown (its cmd tail blocks up to 1 s).
	cfg.Retry = 2500 * time.Millisecond

	ctx, cancel := context.WithCancel(context.Background())
	withHooks(t, hooks{afterPrompt: cancel})
	first := startWith(t, ctx, cancel, b, rt, cfg)
	first.wait(t, 30*time.Second)
	if n := len(rt.Prompts()); n != 1 {
		t.Fatalf("prompts after crash = %d, want 1", n)
	}
	crashed, _ := wakeOf(t, b, "coder")
	if crashed.State != "prompting" {
		t.Fatalf("state = %q, want prompting (crashed before PutWake)", crashed.State)
	}

	testHooks = hooks{}
	start(t, b, rt, cfg)
	waitFor(t, 30*time.Second, "the next window's prompt", func() bool { return len(rt.Prompts()) == 2 })
	// The two reservations, on the server's clock: a prompt inside the window
	// would come with less between them, however slow this machine is.
	w, _ := wakeOf(t, b, "coder")
	if gap := time.Duration(w.At-crashed.At) * time.Millisecond; gap < cfg.Retry {
		t.Fatalf("second prompt reserved %v after the first, want ≥ the retry window %v", gap, cfg.Retry)
	}
	if w.Tries != 2 {
		t.Fatalf("tries = %d, want 2", w.Tries)
	}
}

func TestRunLeaseLostAfterReserveNoPrompt(t *testing.T) {
	b, r := dialRun(t)
	register(t, b, "coder", "p-coder")
	send(t, b, "coder", "build it")
	rt := newFakeRT(alwaysReady)
	withHooks(t, hooks{afterReserve: func() {
		r.Del(context.Background(), bus.DispatchKey(b.Project()))
	}})
	run := start(t, b, rt, fastConfig())
	if err := run.wait(t, 3*time.Second); !errors.Is(err, ErrLeaseLost) {
		t.Fatalf("Run = %v, want ErrLeaseLost", err)
	}
	if n := len(rt.Prompts()); n != 0 {
		t.Fatalf("prompts = %d, want 0 after losing the lease", n)
	}
}

func TestRunReadinessChangedAtRecheckDefers(t *testing.T) {
	b, _ := dialRun(t)
	register(t, b, "coder", "p-coder")
	send(t, b, "coder", "build it")
	rt := newFakeRT(func(_ string, n int) Inspection {
		in := readyIn()
		in.Focused = n >= 2
		return in
	})
	start(t, b, rt, fastConfig())
	waitFor(t, 3*time.Second, "deferred record", func() bool {
		w, ok := wakeOf(t, b, "coder")
		return ok && w.State == "deferred" && strings.Contains(w.Reason, "focused")
	})
	time.Sleep(100 * time.Millisecond)
	if n := len(rt.Prompts()); n != 0 {
		t.Fatalf("prompts = %d, want 0 (focused at the re-check)", n)
	}
	if w, _ := wakeOf(t, b, "coder"); w.At != 0 || w.Tries != 0 {
		t.Fatalf("record = %+v, want no reservation", w)
	}
}

func errIn(string, int) Inspection {
	return Inspection{Err: errors.New("herdr socket absent")}
}

func TestRunCrashDuringEscalationResendsOnce(t *testing.T) {
	b, r := dialRun(t)
	register(t, b, "coder", "p-coder")
	send(t, b, "coder", "build it")
	rt := newFakeRT(errIn)
	cfg := fastConfig()
	cfg.EscalateAfter = 100 * time.Millisecond

	ctx, cancel := context.WithCancel(context.Background())
	withHooks(t, hooks{afterEscalatePending: cancel})
	first := startWith(t, ctx, cancel, b, rt, cfg)
	first.wait(t, 3*time.Second)
	if w, _ := wakeOf(t, b, "coder"); w.Escalated != "pending" {
		t.Fatalf("escalated = %q, want pending", w.Escalated)
	}
	if n := len(escalations(t, r, b, "coder")); n != 0 {
		t.Fatalf("escalations before restart = %d, want 0", n)
	}

	testHooks = hooks{}
	start(t, b, rt, cfg)
	waitFor(t, 3*time.Second, "escalated=true", func() bool {
		w, _ := wakeOf(t, b, "coder")
		return w.Escalated == "true"
	})
	time.Sleep(300 * time.Millisecond)
	if n := len(escalations(t, r, b, "coder")); n != 1 {
		t.Fatalf("escalations = %d, want exactly 1", n)
	}
	if n := len(notifies(t, r, b, "coder")); n != 1 {
		t.Fatalf("notifies = %d, want exactly 1", n)
	}
}

func TestRunSecondDispatcherExits(t *testing.T) {
	b, _ := dialRun(t)
	rt := newFakeRT(alwaysReady)
	start(t, b, rt, fastConfig())
	waitFor(t, 2*time.Second, "lease", func() bool {
		ok, _ := b.DispatchAlive(context.Background())
		return ok
	})
	second := start(t, b, rt, fastConfig())
	if err := second.wait(t, 2*time.Second); !errors.Is(err, ErrAlreadyRunning) {
		t.Fatalf("second Run = %v, want ErrAlreadyRunning", err)
	}
}

func TestRunLeaseLapseWakes(t *testing.T) {
	b, r := dialRun(t)
	register(t, b, "coder", "p-coder")
	r.Set(context.Background(), bus.ReceiverKey(b.Project(), "coder"), "someone", 400*time.Millisecond)
	send(t, b, "coder", "build it")
	rt := newFakeRT(alwaysReady)
	start(t, b, rt, fastConfig())
	time.Sleep(200 * time.Millisecond)
	if n := len(rt.Prompts()); n != 0 {
		t.Fatalf("prompts while armed = %d, want 0", n)
	}
	waitFor(t, 3*time.Second, "prompt after the receiver lease lapsed", func() bool { return len(rt.Prompts()) == 1 })
}

// requesterPrompts waits for exactly one prompt, to master.
func requesterPrompted(t *testing.T, rt *fakeRT) {
	t.Helper()
	waitFor(t, 3*time.Second, "requester prompt", func() bool { return len(rt.Prompts()) >= 1 })
	time.Sleep(100 * time.Millisecond)
	ps := rt.Prompts()
	if len(ps) != 1 || ps[0].Pane != "p-master" || !strings.Contains(ps[0].Text, "waiting for master.") {
		t.Fatalf("prompts = %+v, want one for master", ps)
	}
}

func TestRunRequestDoneWakesRequester(t *testing.T) {
	b, _ := dialRun(t)
	ctx := context.Background()
	register(t, b, "master", "p-master")
	if _, err := b.Request(ctx, "t1", "master", "coder", "", "do it", 0); err != nil {
		t.Fatal(err)
	}
	if err := b.AcceptRequest(ctx, "t1", "coder"); err != nil {
		t.Fatal(err)
	}
	if _, err := b.CompleteRequest(ctx, "t1", "coder", "done it"); err != nil {
		t.Fatal(err)
	}
	rt := newFakeRT(alwaysReady)
	start(t, b, rt, fastConfig())
	requesterPrompted(t, rt)
}

func TestRunRequestBlockWakesRequester(t *testing.T) {
	b, _ := dialRun(t)
	ctx := context.Background()
	register(t, b, "master", "p-master")
	if _, err := b.Request(ctx, "t1", "master", "coder", "", "do it", 0); err != nil {
		t.Fatal(err)
	}
	if err := b.BlockRequest(ctx, "t1", "coder", "need credentials"); err != nil {
		t.Fatal(err)
	}
	rt := newFakeRT(alwaysReady)
	start(t, b, rt, fastConfig())
	requesterPrompted(t, rt)
}

func TestRunStaleOnlyNoWake(t *testing.T) {
	b, _ := dialRun(t)
	register(t, b, "coder", "p-coder")
	send(t, b, "coder", "old news")
	time.Sleep(150 * time.Millisecond)
	rt := newFakeRT(alwaysReady)
	cfg := fastConfig()
	cfg.Horizon = 100 * time.Millisecond
	start(t, b, rt, cfg)
	time.Sleep(300 * time.Millisecond)
	if n := len(rt.Prompts()); n != 0 {
		t.Fatalf("prompts = %d, want 0 for a stale-only obligation", n)
	}
	if _, ok := wakeOf(t, b, "coder"); ok {
		t.Fatal("a stale-only obligation wrote a wake record")
	}
}

func TestRunNoWakeEntryNoPrompt(t *testing.T) {
	b, _ := dialRun(t)
	register(t, b, "coder", "p-coder")
	if _, err := b.CmdNoWake(context.Background(), "peer", "coder", bus.CmdDirective, "", "fyi"); err != nil {
		t.Fatal(err)
	}
	rt := newFakeRT(alwaysReady)
	start(t, b, rt, fastConfig())
	time.Sleep(300 * time.Millisecond)
	if n := len(rt.Prompts()); n != 0 {
		t.Fatalf("prompts = %d, want 0 for wake=no", n)
	}
}

func hasGroup(t *testing.T, b *bus.Bus, name string) bool {
	names, err := b.GroupNames(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	for _, n := range names {
		if n == name {
			return true
		}
	}
	return false
}

func TestRunCreatesGroupForUngroupedTarget(t *testing.T) {
	b, _ := dialRun(t)
	early := send(t, b, "ghost", "before registration")
	if hasGroup(t, b, "ghost") {
		t.Fatal("ghost already has a group")
	}
	rt := newFakeRT(alwaysReady)
	start(t, b, rt, fastConfig())
	waitFor(t, 3*time.Second, "ghost group", func() bool { return hasGroup(t, b, "ghost") })
	o, err := b.Obligation(context.Background(), "ghost", bus.DefaultHorizon)
	if err != nil || o.OldestID != early {
		t.Fatalf("obligation = %+v (%v), want the group to capture %s", o, err, early)
	}
	waitFor(t, 2*time.Second, "deferred record", func() bool {
		w, ok := wakeOf(t, b, "ghost")
		return ok && w.State == "deferred" && strings.Contains(w.Reason, "no snapshot")
	})
}

func TestRunGapNotifiedOnce(t *testing.T) {
	b, r := dialRun(t)
	ctx := context.Background()
	key := bus.StreamKey(b.Project(), "cmd")
	if err := r.XGroupCreateMkStream(ctx, key, "gapper", "0").Err(); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 20; i++ {
		r.XAdd(ctx, &redis.XAddArgs{Stream: key, MaxLen: 5, Values: map[string]interface{}{
			"from": "peer", "target": "other", "type": bus.CmdDirective, "ref": "", "command": "x"}})
	}
	rt := newFakeRT(alwaysReady)
	start(t, b, rt, fastConfig())
	waitFor(t, 3*time.Second, "gap flag", func() bool {
		w, ok := wakeOf(t, b, "gapper")
		return ok && w.GapNotified
	})
	time.Sleep(200 * time.Millisecond)
	ns := notifies(t, r, b, "gapper")
	if n := len(ns); n != 1 {
		t.Fatalf("gap notifies = %d, want 1", n)
	}
	if _, ok := ns[0].Values["for"]; ok {
		t.Fatalf("the trim-gap notice is marked for the person: %v", ns[0].Values)
	}
}

func TestRunEscalationTargetsRoleNotPilot(t *testing.T) {
	b, r := dialRun(t)
	ctx := context.Background()
	r.Set(ctx, bus.PilotKey(b.Project()), "captain", time.Minute)
	send(t, b, "ghost", "anyone home?")
	rt := newFakeRT(alwaysReady)
	cfg := fastConfig()
	cfg.EscalateAfter = 100 * time.Millisecond
	start(t, b, rt, cfg)
	waitFor(t, 3*time.Second, "escalation", func() bool { return len(escalations(t, r, b, "ghost")) == 1 })
	e := escalations(t, r, b, "ghost")[0]
	if e.Values["target"] != "master" || e.Values["from"] != "dispatch" {
		t.Fatalf("escalation = %v, want from dispatch to master", e.Values)
	}
	body, _ := e.Values["command"].(string)
	if !regexp.MustCompile(`^ghost: .+; 1 waiting, oldest \d+-\d+$`).MatchString(body) {
		t.Fatalf("escalation body = %q", body)
	}
}

func TestRunSelfEscalationNotifiesOnly(t *testing.T) {
	b, r := dialRun(t)
	send(t, b, "master", "wake up")
	rt := newFakeRT(alwaysReady)
	cfg := fastConfig()
	cfg.EscalateAfter = 100 * time.Millisecond
	start(t, b, rt, cfg)
	waitFor(t, 3*time.Second, "escalated", func() bool {
		w, _ := wakeOf(t, b, "master")
		return w.Escalated == "true"
	})
	time.Sleep(200 * time.Millisecond)
	if n := len(escalations(t, r, b, "master")); n != 0 {
		t.Fatalf("self-escalation cmds = %d, want 0", n)
	}
	if n := len(notifies(t, r, b, "master")); n != 1 {
		t.Fatalf("notifies = %d, want 1", n)
	}
}

func TestRunRuntimeErrorDefersAndEscalatesOnce(t *testing.T) {
	b, r := dialRun(t)
	register(t, b, "coder", "p-coder")
	send(t, b, "coder", "build it")
	rt := newFakeRT(errIn)
	cfg := fastConfig()
	cfg.EscalateAfter = 400 * time.Millisecond
	start(t, b, rt, cfg)
	// Escalated == "" tells the pre-escalation defer apart from the record
	// after escalation (State stays deferred, reason "…, escalating").
	waitFor(t, 2*time.Second, "deferred on inspection error", func() bool {
		w, ok := wakeOf(t, b, "coder")
		return ok && w.State == "deferred" && w.Escalated == "" && strings.Contains(w.Reason, "inspection error")
	})
	if n := len(escalations(t, r, b, "coder")); n != 0 {
		t.Fatalf("escalated before T: %d", n)
	}
	waitFor(t, 3*time.Second, "escalation", func() bool { return len(escalations(t, r, b, "coder")) >= 1 })
	time.Sleep(300 * time.Millisecond)
	if n := len(escalations(t, r, b, "coder")); n != 1 {
		t.Fatalf("escalations = %d, want 1", n)
	}
	if n := len(rt.Prompts()); n != 0 {
		t.Fatalf("prompts = %d, want 0", n)
	}
}

func TestRunUnregisteredTargetEscalatesOnce(t *testing.T) {
	b, r := dialRun(t)
	send(t, b, "ghost", "hello?")
	rt := newFakeRT(alwaysReady)
	cfg := fastConfig()
	cfg.EscalateAfter = 100 * time.Millisecond
	start(t, b, rt, cfg)
	waitFor(t, 3*time.Second, "escalation", func() bool { return len(escalations(t, r, b, "ghost")) >= 1 })
	time.Sleep(300 * time.Millisecond)
	if n := len(escalations(t, r, b, "ghost")); n != 1 {
		t.Fatalf("escalations = %d, want 1", n)
	}
	if n := len(notifies(t, r, b, "ghost")); n != 1 {
		t.Fatalf("notifies = %d, want 1", n)
	}
}

// escalate-agentbus-noise: a reply to a request agentbus itself sent (a
// retro's, a friction signal's) is addressed to "agentbus", and a retro's
// to "retro": names no agent holds (rolecfg refuses them as roles). The loop
// never wakes, groups or escalates them, even with a group already made for
// one by an older dispatcher; a real unregistered target still escalates.
func TestRunNeverWakesTheSystemSenders(t *testing.T) {
	b, r := dialRun(t)
	ctx := context.Background()
	key := bus.StreamKey(b.Project(), "cmd")
	if err := r.XGroupCreateMkStream(ctx, key, bus.SystemSender, "0").Err(); err != nil { // an older dispatcher's
		t.Fatal(err)
	}
	if _, err := b.RequestBy(ctx, "retro-x", bus.SystemSender, "coder", "", "retro due", 0, false); err != nil {
		t.Fatal(err)
	}
	if err := b.AcceptRequest(ctx, "retro-x", "coder"); err != nil {
		t.Fatal(err)
	}
	if _, err := b.CompleteRequest(ctx, "retro-x", "coder", "no lasting lesson"); err != nil {
		t.Fatal(err)
	}
	if o, err := b.Obligation(ctx, bus.SystemSender, bus.DefaultHorizon); err != nil || !o.Wakes() {
		t.Fatalf("the reply to agentbus is not on the stream as a wake-eligible entry: %+v %v", o, err)
	}
	send(t, b, bus.RetroSender, "a reply to a retro's ask")
	send(t, b, "ghost", "hello?")
	rt := newFakeRT(alwaysReady)
	cfg := fastConfig()
	cfg.EscalateAfter = 100 * time.Millisecond
	start(t, b, rt, cfg)
	waitFor(t, 3*time.Second, "the ghost's escalation", func() bool { return len(escalations(t, r, b, "ghost")) >= 1 })
	time.Sleep(300 * time.Millisecond)
	for _, name := range []string{bus.SystemSender, bus.RetroSender} {
		if got := escalations(t, r, b, name); len(got) != 0 {
			t.Errorf("%s escalated: %+v", name, got)
		}
		if got := notifies(t, r, b, name); len(got) != 0 {
			t.Errorf("%s notified: %+v", name, got)
		}
		if _, ok := wakeOf(t, b, name); ok {
			t.Errorf("%s got a wake record", name)
		}
	}
	if hasGroup(t, b, bus.RetroSender) {
		t.Error("a group was made for retro")
	}
	if n := len(rt.Prompts()); n != 0 {
		t.Errorf("prompts = %d, want 0", n)
	}
}

func TestRunDoesNotEscalateToHumanSender(t *testing.T) {
	b, r := dialRun(t)
	ctx := context.Background()
	register(t, b, "coder", "p-coder")
	if _, err := b.HumanCmd(ctx, "charlie", "coder", "please check this"); err != nil {
		t.Fatal(err)
	}
	send(t, b, "charlie", "this target is a person")
	rt := newFakeRT(alwaysReady)
	cfg := fastConfig()
	cfg.EscalateAfter = 100 * time.Millisecond
	start(t, b, rt, cfg)
	time.Sleep(500 * time.Millisecond)
	if got := escalations(t, r, b, "charlie"); len(got) != 0 {
		t.Fatalf("human identity got escalated: %+v", got)
	}
	if got := notifies(t, r, b, "charlie"); len(got) != 0 {
		t.Fatalf("human identity got dispatcher notify: %+v", got)
	}
	if _, ok := wakeOf(t, b, "charlie"); ok {
		t.Fatal("human identity got an agent wake record")
	}
}

// human-not-an-agent: a status written under the person's name from another
// agent's terminal (agentbus ask <person> run in master's pane) gives the
// person an entry in {p}:agents. That entry borrows master's terminal: it is
// no agent, so the person is still never woken, retried or escalated.
func TestRunDoesNotWakeAPersonWithABorrowedEntry(t *testing.T) {
	b, r := dialRun(t)
	ctx := context.Background()
	register(t, b, "master", "p-master")
	if _, err := b.HumanCmd(ctx, "charlie", "master", "please check this"); err != nil {
		t.Fatal(err)
	}
	register(t, b, "charlie", "p-master") // written from master's terminal
	send(t, b, "charlie", "a report for the person")
	rt := newFakeRT(alwaysReady)
	cfg := fastConfig()
	cfg.EscalateAfter = 100 * time.Millisecond
	start(t, b, rt, cfg)
	time.Sleep(500 * time.Millisecond)
	if got := escalations(t, r, b, "charlie"); len(got) != 0 {
		t.Fatalf("the person got escalated: %+v", got)
	}
	for _, p := range rt.Prompts() {
		if strings.Contains(p.Text, "for charlie") {
			t.Fatalf("a wake typed for the person: %+v", p)
		}
	}
	if _, ok := wakeOf(t, b, "charlie"); ok {
		t.Fatal("the person got an agent wake record")
	}
}

// reviewer-codex on 6cd737c6: the human senders come from the capped cmd
// stream; once the person's own entries are trimmed, the person's recorded
// name (Config.Person, identity.as) still marks them, so a borrowed entry is
// still no agent and the person is still never woken.
func TestRunDoesNotWakeTheConfiguredPersonWithABorrowedEntry(t *testing.T) {
	b, r := dialRun(t)
	register(t, b, "master", "p-master")
	register(t, b, "charlie", "p-master") // no human=yes entry left in the stream
	send(t, b, "charlie", "a report for the person")
	rt := newFakeRT(alwaysReady)
	cfg := fastConfig()
	cfg.EscalateAfter = 100 * time.Millisecond
	cfg.Person = "charlie"
	start(t, b, rt, cfg)
	time.Sleep(500 * time.Millisecond)
	if got := escalations(t, r, b, "charlie"); len(got) != 0 {
		t.Fatalf("the person got escalated: %+v", got)
	}
	for _, p := range rt.Prompts() {
		if strings.Contains(p.Text, "for charlie") {
			t.Fatalf("a wake typed for the person: %+v", p)
		}
	}
	if _, ok := wakeOf(t, b, "charlie"); ok {
		t.Fatal("the person got an agent wake record")
	}
}

// foureyes on 8a3f3f7c: the person's own shell has no terminal, so an entry
// under the person's recorded name with no terminal (agentbus status <person>
// typed there) is the person's, not an agent's: never woken or escalated.
func TestRunDoesNotWakeTheConfiguredPersonWithNoTerminal(t *testing.T) {
	b, r := dialRun(t)
	register(t, b, "master", "p-master")
	if _, err := b.Status(context.Background(), "charlie", "working", "from the person's shell", bus.AgentIdent{}); err != nil {
		t.Fatal(err)
	}
	send(t, b, "charlie", "a report for the person")
	rt := newFakeRT(alwaysReady)
	cfg := fastConfig()
	cfg.EscalateAfter = 100 * time.Millisecond
	cfg.Person = "charlie"
	start(t, b, rt, cfg)
	time.Sleep(500 * time.Millisecond)
	if got := escalations(t, r, b, "charlie"); len(got) != 0 {
		t.Fatalf("the person got escalated: %+v", got)
	}
	if _, ok := wakeOf(t, b, "charlie"); ok {
		t.Fatal("the person got an agent wake record")
	}
}

// The person's recorded name with no entry at all is no wake target either,
// whatever the stream still holds.
func TestRunDoesNotWakeTheConfiguredPerson(t *testing.T) {
	b, r := dialRun(t)
	register(t, b, "master", "p-master")
	send(t, b, "charlie", "a report for the person")
	rt := newFakeRT(alwaysReady)
	cfg := fastConfig()
	cfg.EscalateAfter = 100 * time.Millisecond
	cfg.Person = "charlie"
	start(t, b, rt, cfg)
	time.Sleep(500 * time.Millisecond)
	if got := escalations(t, r, b, "charlie"); len(got) != 0 {
		t.Fatalf("the person got escalated: %+v", got)
	}
	if got := notifies(t, r, b, "charlie"); len(got) != 0 {
		t.Fatalf("the person got a dispatcher notify: %+v", got)
	}
}

// Controller ruling 2: after progress the escalation that follows refreshes the
// progress marks, so the next tick is quiet instead of re-escalating forever.
func TestRunProgressThenEscalateOnceMore(t *testing.T) {
	b, r := dialRun(t)
	ctx := context.Background()
	register(t, b, "coder", "p-coder")
	first := send(t, b, "coder", "one")
	send(t, b, "coder", "two")
	rt := newFakeRT(errIn)
	cfg := fastConfig()
	cfg.EscalateAfter = 100 * time.Millisecond
	start(t, b, rt, cfg)
	waitFor(t, 3*time.Second, "first escalation", func() bool {
		w, _ := wakeOf(t, b, "coder")
		return w.Escalated == "true"
	})

	// Progress: the group's cursor moves past the first entry in one step (a
	// read+ack seen half-done by a tick would count as two progress events).
	if err := r.XGroupSetID(ctx, bus.StreamKey(b.Project(), "cmd"), "coder", first).Err(); err != nil {
		t.Fatal(err)
	}

	waitFor(t, 3*time.Second, "second escalation", func() bool { return len(escalations(t, r, b, "coder")) == 2 })
	time.Sleep(300 * time.Millisecond)
	if n := len(escalations(t, r, b, "coder")); n != 2 {
		t.Fatalf("escalations = %d, want 2 (one per stall, not one per tick)", n)
	}
}

// Controller ruling 1: rule 1 clears the record but keeps At, so a new message
// right after a drained one cannot bypass the retry window.
func TestRunClearedRecordKeepsWindow(t *testing.T) {
	b, r := dialRun(t)
	ctx := context.Background()
	register(t, b, "coder", "p-coder")
	one := send(t, b, "coder", "one")
	rt := newFakeRT(alwaysReady)
	start(t, b, rt, fastConfig())
	waitFor(t, 3*time.Second, "prompt", func() bool { return len(rt.Prompts()) == 1 })
	waitFor(t, 2*time.Second, "prompted", func() bool {
		w, _ := wakeOf(t, b, "coder")
		return w.State == "prompted"
	})
	before, _ := wakeOf(t, b, "coder")

	if err := r.XGroupSetID(ctx, bus.StreamKey(b.Project(), "cmd"), "coder", one).Err(); err != nil {
		t.Fatal(err)
	}
	waitFor(t, 2*time.Second, "cleared record", func() bool {
		w, ok := wakeOf(t, b, "coder")
		return ok && w.State == "clear"
	})
	w, _ := wakeOf(t, b, "coder")
	if w.At != before.At || w.Tries != 0 || w.PID != testPID {
		t.Fatalf("cleared = %+v, want At %d kept, tries 0, pid kept", w, before.At)
	}
	send(t, b, "coder", "two")
	time.Sleep(300 * time.Millisecond)
	if n := len(rt.Prompts()); n != 1 {
		t.Fatalf("prompts = %d, want 1 (still inside the retry window)", n)
	}
}

func TestRunProjectDeletedStops(t *testing.T) {
	b, r := dialRun(t)
	ctx := context.Background()
	register(t, b, "coder", "p-coder")
	send(t, b, "coder", "build it")
	send(t, b, "ghost", "hello?")
	rt := newFakeRT(errIn)
	run := start(t, b, rt, fastConfig())
	// Both agents' first writes must have landed: DeleteProject is SCAN then
	// DEL, so a write in that gap would survive the delete.
	waitFor(t, 3*time.Second, "both wake records", func() bool {
		_, okc := wakeOf(t, b, "coder")
		_, okg := wakeOf(t, b, "ghost")
		return okc && okg
	})
	time.Sleep(100 * time.Millisecond) // steady: defers no longer rewrite
	if _, err := bus.DeleteProject(ctx, bus.OnRedis(r), b.Project()); err != nil {
		t.Fatal(err)
	}
	if err := run.wait(t, 3*time.Second); !errors.Is(err, ErrLeaseLost) {
		t.Fatalf("Run = %v, want ErrLeaseLost", err)
	}
	time.Sleep(100 * time.Millisecond)
	keys, err := bus.ProjectKeys(ctx, bus.OnRedis(r), b.Project())
	if err != nil || len(keys) != 0 {
		t.Fatalf("keys after delete = %v (%v), want none", keys, err)
	}
}

func TestRunLargeBacklogOnePromptThenDrainInOrder(t *testing.T) {
	b, _ := dialRun(t)
	ctx := context.Background()
	register(t, b, "coder", "p-coder")
	sent := make([]string, 0, 1000)
	for i := 0; i < 1000; i++ {
		sent = append(sent, send(t, b, "coder", fmt.Sprintf("job %d", i)))
	}
	rt := newFakeRT(alwaysReady)
	run := start(t, b, rt, fastConfig())
	waitFor(t, 5*time.Second, "a prompt", func() bool { return len(rt.Prompts()) >= 1 })
	time.Sleep(200 * time.Millisecond)
	run.stop(t)
	ps := rt.Prompts()
	// herdr exit 4.2: a count above 999 reads 999+ (capped, never refused).
	if len(ps) != 1 || !strings.Contains(ps[0].Text, " 999+ message(s) waiting for coder.") {
		t.Fatalf("prompts = %+v, want one announcing 999+ messages", ps)
	}
	var got []string
	n, err := b.DrainCmd(ctx, "coder", "c", bus.DefaultHorizon, func(e bus.Event) error {
		got = append(got, e.ID)
		return nil
	})
	if err != nil || n != 1000 || len(got) != 1000 {
		t.Fatalf("DrainCmd = %d, %v (got %d ids), want 1000", n, err, len(got))
	}
	for i := range got {
		if got[i] != sent[i] {
			t.Fatalf("drain[%d] = %s, want %s (ascending, nothing lost)", i, got[i], sent[i])
		}
	}
}

// OnLease tells a supervisor (agentbus service run) when this dispatcher holds
// the lease, so it can say "ready" rather than merely "running".
func TestRunReportsTheLease(t *testing.T) {
	b, _ := dialRun(t)
	var mu sync.Mutex
	var seen []bool
	cfg := fastConfig()
	cfg.OnLease = func(held bool) { mu.Lock(); seen = append(seen, held); mu.Unlock() }
	r := start(t, b, newFakeRT(alwaysReady), cfg)
	waitFor(t, 2*time.Second, "lease reported", func() bool { mu.Lock(); defer mu.Unlock(); return len(seen) == 1 && seen[0] })
	r.stop(t)
	mu.Lock()
	defer mu.Unlock()
	if len(seen) != 2 || seen[1] {
		t.Fatalf("OnLease calls = %v, want [true false]", seen)
	}
}

// A paused project wakes nobody; when the pause is due the dispatcher ends it
// with one resume directive, which then wakes its target like any directive.
func TestRunPauseHoldsWakesThenResumes(t *testing.T) {
	b, r := dialRun(t)
	ctx := context.Background()
	t.Cleanup(func() { r.Del(ctx, bus.PauseKey(b.Project())) })
	register(t, b, "coder", "p-coder")
	register(t, b, "master", "p-master")
	if _, err := b.SetPause(ctx, "master", "master", "quota", time.Now().Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	send(t, b, "coder", "build it")
	rt := newFakeRT(alwaysReady)
	start(t, b, rt, fastConfig())
	time.Sleep(400 * time.Millisecond)
	if n := len(rt.Prompts()); n != 0 {
		t.Fatalf("%d prompts while paused", n)
	}
	r.Set(ctx, bus.PauseKey(b.Project()), `{"until":1,"reason":"quota","by":"master","notify":"master","at":1}`, 0)
	waitFor(t, 3*time.Second, "the resume and the wakes", func() bool {
		panes := map[string]bool{}
		for _, p := range rt.Prompts() {
			panes[p.Pane] = true
		}
		return panes["p-master"] && panes["p-coder"]
	})
	if p, _ := b.Pause(ctx); p != nil {
		t.Fatal("pause kept")
	}
}

// v0.15 §14, the incident of 2026-10-16: master's tab blocked by its client's
// menu, escalated to itself (a notify for the person, naming the tab), then,
// once the menu is closed, woken without any delivery in between.
func TestRunBlockedSelfEscalationReArmsWhenTheTabIsBack(t *testing.T) {
	b, r := dialRun(t)
	register(t, b, "master", "p-master")
	send(t, b, "master", "resume the team's work")
	var back atomic.Bool
	rt := newFakeRT(func(string, int) Inspection {
		in := readyIn()
		if !back.Load() {
			in.State, in.Ready = "blocked", false
		}
		return in
	})
	cfg := fastConfig()
	cfg.EscalateAfter = 100 * time.Millisecond
	start(t, b, rt, cfg)
	waitFor(t, 3*time.Second, "escalated", func() bool {
		w, _ := wakeOf(t, b, "master")
		return w.Escalated == "true" && w.EscCause == "agent blocked"
	})
	ns := notifies(t, r, b, "master")
	if len(ns) != 1 {
		t.Fatalf("notifies = %d, want 1", len(ns))
	}
	if msg, _ := ns[0].Values["message"].(string); !strings.Contains(msg, "pane p-master") || !strings.Contains(msg, "answer it there") {
		t.Fatalf("notify = %q, want the tab named", msg)
	}
	if ns[0].Values["for"] != bus.ForPerson {
		t.Fatalf("a notice nobody else can act on lacks for=person: %v", ns[0].Values)
	}
	if n := len(rt.Prompts()); n != 0 {
		t.Fatalf("prompted a blocked pane: %d", n)
	}
	back.Store(true)
	waitFor(t, 3*time.Second, "a wake once the tab is back", func() bool { return len(rt.Prompts()) == 1 })
	time.Sleep(200 * time.Millisecond)
	if n := len(rt.Prompts()); n != 1 {
		t.Fatalf("prompts = %d, want 1 (retry window)", n)
	}
}

// v0.15 §6.2: a pane under a swap intent is never prompted; once the intent
// goes, the agent is woken as usual.
func TestRunSwapIntentBlocksPrompting(t *testing.T) {
	b, _ := dialRun(t)
	ctx := context.Background()
	register(t, b, "coder", "p-coder")
	if err := b.BeginSwap(ctx, "coder", bus.SwapIntent{ToProfile: "opus", By: "master"}); err != nil {
		t.Fatal(err)
	}
	send(t, b, "coder", "build it")
	rt := newFakeRT(alwaysReady)
	cfg := fastConfig()
	cfg.EscalateAfter = 50 * time.Millisecond
	start(t, b, rt, cfg)
	time.Sleep(300 * time.Millisecond)
	if n := len(rt.Prompts()); n != 0 {
		t.Fatalf("prompted under a swap intent: %d", n)
	}
	if w, _ := wakeOf(t, b, "coder"); w.Escalated != "" {
		t.Fatalf("escalated under a swap intent: %+v", w)
	}
	if err := b.EndSwap(ctx, "coder"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, 3*time.Second, "a wake once the swap is over", func() bool { return len(rt.Prompts()) == 1 })
}

func TestRunStillWakesARegisteredAgentNamedLikeAHuman(t *testing.T) {
	b, _ := dialRun(t)
	ctx := context.Background()
	register(t, b, "coder", "p-coder")
	if _, err := b.HumanCmd(ctx, "coder", "master", "a person once typed as coder"); err != nil {
		t.Fatal(err)
	}
	send(t, b, "coder", "real work for the agent")
	rt := newFakeRT(alwaysReady)
	start(t, b, rt, fastConfig())
	waitFor(t, 3*time.Second, "a prompt to coder", func() bool { return len(rt.Prompts()) >= 1 })
}

// The escalation latch (chain-reliability): the escalation records the high id
// it was for; a new message for the agent, with no progress, re-opens the wake
// instead of "already escalated" forever, and is escalated once in its turn.
func TestRunNewMessageAfterEscalationReopens(t *testing.T) {
	b, r := dialRun(t)
	register(t, b, "coder", "p-coder")
	first := send(t, b, "coder", "one")
	rt := newFakeRT(errIn)
	cfg := fastConfig()
	cfg.EscalateAfter = 100 * time.Millisecond
	start(t, b, rt, cfg)
	waitFor(t, 3*time.Second, "first escalation", func() bool {
		w, _ := wakeOf(t, b, "coder")
		return w.Escalated == "true"
	})
	if w, _ := wakeOf(t, b, "coder"); w.HighID != first {
		t.Fatalf("escalation recorded high id %q, want %q", w.HighID, first)
	}
	time.Sleep(300 * time.Millisecond)
	if n := len(escalations(t, r, b, "coder")); n != 1 {
		t.Fatalf("escalations = %d before the new message, want 1", n)
	}
	second := send(t, b, "coder", "two")
	waitFor(t, 3*time.Second, "second escalation", func() bool { return len(escalations(t, r, b, "coder")) == 2 })
	time.Sleep(300 * time.Millisecond)
	if n := len(escalations(t, r, b, "coder")); n != 2 {
		t.Fatalf("escalations = %d, want 2 (one per high id)", n)
	}
	if w, _ := wakeOf(t, b, "coder"); w.HighID != second {
		t.Fatalf("second escalation recorded high id %q, want %q", w.HighID, second)
	}
}

// retire-forget-roster: a pop retire --forget unregistered keeps its group;
// a message that lands in it later is no stall to defer or escalate.
func TestRunQuietForARetiredAndForgottenPop(t *testing.T) {
	b, _ := dialRun(t)
	if err := b.RetireSwap(context.Background(), bus.SwapEvent{Role: "gone", By: "master", Forgot: "true", Kind: bus.SwapKindRetire}); err != nil {
		t.Fatal(err)
	}
	send(t, b, "gone", "after its retire")
	rt := newFakeRT(alwaysReady)
	start(t, b, rt, fastConfig())
	waitFor(t, 3*time.Second, "gone group", func() bool { return hasGroup(t, b, "gone") })
	time.Sleep(500 * time.Millisecond) // a few passes
	if w, ok := wakeOf(t, b, "gone"); ok && (w.State == "deferred" || w.Escalated == "true") {
		t.Fatalf("a retired and forgotten pop was judged a stall: %+v", w)
	}
	// Registered again (a respawn): judged as any agent.
	send(t, b, "ghost2", "x")
	waitFor(t, 3*time.Second, "an unretired ghost deferred", func() bool {
		w, ok := wakeOf(t, b, "ghost2")
		return ok && w.State == "deferred" && strings.Contains(w.Reason, "no snapshot")
	})
}

// person-never-agent: an entry under the person's recorded name is never an
// agent, whatever terminal it names. A pre-#590 record written as the person
// from an agent's terminal of an old holder names a pane no current agent
// shares (not borrowed) and is not empty: the dispatcher once inspected it,
// found it gone, and escalated "pane gone" for every report to the person.
func TestRunDoesNotWakeTheConfiguredPersonOnAGonePane(t *testing.T) {
	b, r := dialRun(t)
	register(t, b, "master", "p-master")
	register(t, b, "charlie", "p-old-holder")
	send(t, b, "charlie", "a report for the person")
	rt := newFakeRT(func(pane string, n int) Inspection {
		if pane == "p-old-holder" {
			return Inspection{Gone: true}
		}
		return readyIn()
	})
	cfg := fastConfig()
	cfg.EscalateAfter = 100 * time.Millisecond
	cfg.Person = "charlie"
	start(t, b, rt, cfg)
	time.Sleep(500 * time.Millisecond)
	if got := escalations(t, r, b, "charlie"); len(got) != 0 {
		t.Fatalf("the person got escalated: %+v", got)
	}
	if _, ok := wakeOf(t, b, "charlie"); ok {
		t.Fatal("the person got an agent wake record")
	}
}
