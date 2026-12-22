package bus

import (
	"context"
	"errors"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/redis/go-redis/v9"
)

// auto-pop step 1 (spec docs/superpowers/specs/2026-12-08-auto-pop-design.md §4, §5.2, §7):
// the dispatcher's start of a retired pop role is one fenced begin that
// reads the person's hold ({p}:pophold, person-only), the role's auto_pop,
// the live-pop count and the budget ({p}:autopop, dispatcher-only); any
// refusal is recorded there for Needs you.

func apBegin(role string) AutoPopBegin {
	return AutoPopBegin{Role: role, Profile: "claude-opus", AutoPop: "any", LiveMax: 3,
		TriggerID: "1796000000000-0", TriggerType: "directive", Sender: "coder", Waiting: 1}
}

func apLease(t *testing.T, b *Bus) string {
	t.Helper()
	ok, err := b.AcquireDispatch(context.Background(), "ap", time.Minute)
	if err != nil || !ok {
		t.Fatalf("lease %v %v", ok, err)
	}
	return "ap"
}

func TestBeginAutoPop(t *testing.T) {
	b := dialTest(t)
	ctx := context.Background()
	tok := apLease(t, b)
	// A malformed begin is refused before the script: an entry's text never
	// reaches the audit line.
	for _, bad := range []func(*AutoPopBegin){
		func(a *AutoPopBegin) { a.TriggerID = "see https://x" },
		func(a *AutoPopBegin) { a.TriggerType = "directive: token=abc" },
		func(a *AutoPopBegin) { a.Profile = "" },
		func(a *AutoPopBegin) { a.LiveMax = 0 },
	} {
		x := apBegin("architect")
		bad(&x)
		if err := b.BeginAutoPop(ctx, tok, "n0", x); err == nil || errors.Is(err, ErrAutoPopDeclined) {
			t.Fatalf("malformed %+v: %v", x, err)
		}
	}
	if b.r.Exists(ctx, AutoPopKey(b.project)).Val() != 0 {
		t.Fatal("a malformed begin wrote")
	}
	// A stale lease: refused, nothing written.
	if err := b.BeginAutoPop(ctx, "other", "n1", apBegin("architect")); !errors.Is(err, ErrNotHolder) {
		t.Fatalf("stale lease: %v", err)
	}
	if st, _ := b.AutoPop(ctx, "architect"); st.Record.State != "" || len(st.Starts) != 0 {
		t.Fatalf("a stale lease wrote %+v", st)
	}
	// Started: the intent, the ledger's begin (kind auto-pop, the trigger's id
	// and type, never its text), the start counted, the record.
	if err := b.BeginAutoPop(ctx, tok, "n1", apBegin("architect")); err != nil {
		t.Fatal(err)
	}
	if v := b.r.Get(ctx, SwapKey(b.project, "architect")).Val(); !strings.Contains(v, `"kind":"auto-pop"`) || !strings.Contains(v, `"nonce":"n1"`) {
		t.Fatalf("intent %q", v)
	}
	evs, err := b.SwapLog(ctx, "architect", 10)
	if err != nil || len(evs) == 0 || evs[0].Kind != SwapKindAutoPop || evs[0].Event != SwapBegin || evs[0].ToProfile != "claude-opus" ||
		!strings.Contains(evs[0].Reason, "1796000000000-0") || !strings.Contains(evs[0].Reason, "directive") || !strings.Contains(evs[0].Reason, "coder, unverified") {
		t.Fatalf("ledger %+v %v", evs, err)
	}
	st, err := b.AutoPop(ctx, "architect")
	if err != nil || len(st.Starts) != 1 || st.Record.State != AutoPopStarted || st.Record.Trigger != "1796000000000-0" {
		t.Fatalf("state %+v %v", st, err)
	}
	// The audit line, in the same step: action auto-pop, the trigger's id as
	// its ref, the sender marked unverified.
	if es, err := b.AuditLast(ctx, 10); err != nil || len(es) == 0 || es[0].Action != "auto-pop" || es[0].Target != "architect" ||
		es[0].Ref != "1796000000000-0" || es[0].Outcome != "started" || !strings.Contains(es[0].Detail, "coder (unverified)") {
		t.Fatalf("audit %+v %v", es, err)
	}
	// While its intent holds: another begin is refused (a swap in progress),
	// whatever the budget says.
	b.r.HDel(ctx, AutoPopKey(b.project), "starts:architect")
	if err := b.BeginAutoPop(ctx, tok, "n2", apBegin("architect")); !errors.Is(err, ErrAutoPopDeclined) || !strings.Contains(err.Error(), "an intent holds") {
		t.Fatalf("intent held: %v", err)
	}
}

// Each refusal: nothing started, its reason recorded for Needs you.
func TestBeginAutoPopRefusals(t *testing.T) {
	b := dialTest(t)
	ctx := context.Background()
	tok := apLease(t, b)
	declined := func(role, want string, a AutoPopBegin) {
		t.Helper()
		err := b.BeginAutoPop(ctx, tok, "n", a)
		if !errors.Is(err, ErrAutoPopDeclined) || !strings.Contains(err.Error(), want) {
			t.Fatalf("%s: %v, want %q", role, err, want)
		}
		if b.r.Exists(ctx, SwapKey(b.project, role)).Val() != 0 {
			t.Fatalf("%s: an intent was set", role)
		}
		st, _ := b.AutoPop(ctx, role)
		if st.Record.State != AutoPopDeclined || !strings.Contains(st.Record.Reason, want) || st.Record.Waiting != a.Waiting {
			t.Fatalf("%s: record %+v", role, st.Record)
		}
	}
	// auto_pop off (deploy): never started.
	off := apBegin("deploy")
	off.AutoPop = "off"
	declined("deploy", "auto_pop is off", off)
	// Held by the person: the hold written between the decision and the begin
	// still wins, since the begin reads it.
	a := apBegin("docs")
	b.r.HSet(ctx, PopHoldKey(b.project), "docs", `{"at":"1","note":"not now"}`)
	declined("docs", "held by the person", a)
	// The live-pop limit.
	l := apBegin("security")
	l.Live, l.LiveMax = []string{"architect", "docs", "coder2"}, 3
	declined("security", "3 pops live", l)
	// Two failed starts in a row stop it until a verified registration.
	f := apBegin("ui-grok")
	b.r.HSet(ctx, AutoPopKey(b.project), "fails:ui-grok", "2")
	declined("ui-grok", "did not start twice", f)
	f.Registered = true // a verified registration resets the streak
	if err := b.BeginAutoPop(ctx, tok, "n", f); err != nil {
		t.Fatalf("after a registration: %v", err)
	}
}

// The budget: one start per 10 minutes and 8 per 24 h per role, counted by
// Redis TIME in the dispatcher-only hash.
func TestBeginAutoPopBudget(t *testing.T) {
	b := dialTest(t)
	ctx := context.Background()
	tok := apLease(t, b)
	release := func(role string) { b.r.Del(ctx, SwapKey(b.project, role)) }
	if err := b.BeginAutoPop(ctx, tok, "n", apBegin("coder2")); err != nil {
		t.Fatal(err)
	}
	release("coder2")
	if err := b.BeginAutoPop(ctx, tok, "n", apBegin("coder2")); !errors.Is(err, ErrAutoPopDeclined) || !strings.Contains(err.Error(), "within 10 minutes") {
		t.Fatalf("second within 10 min: %v", err)
	}
	// Eight starts in the last day, each older than 10 minutes: the ninth is refused.
	now := b.r.Time(ctx).Val().UnixMilli()
	var starts []string
	for i := 1; i <= 8; i++ {
		starts = append(starts, strconv.FormatInt(now-int64(i)*(11*60*1000), 10))
	}
	b.r.HSet(ctx, AutoPopKey(b.project), "starts:reviewer-codex", strings.Join(starts, ","))
	if err := b.BeginAutoPop(ctx, tok, "n", apBegin("reviewer-codex")); !errors.Is(err, ErrAutoPopDeclined) || !strings.Contains(err.Error(), "8 starts in 24 h") {
		t.Fatalf("ninth in a day: %v", err)
	}
	// Seven in the day and one older than a day: allowed, the old one dropped.
	starts[7] = strconv.FormatInt(now-25*60*60*1000, 10)
	b.r.HSet(ctx, AutoPopKey(b.project), "starts:reviewer-codex", strings.Join(starts, ","))
	if err := b.BeginAutoPop(ctx, tok, "n", apBegin("reviewer-codex")); err != nil {
		t.Fatalf("seven in a day: %v", err)
	}
	if st, _ := b.AutoPop(ctx, "reviewer-codex"); len(st.Starts) != 8 {
		t.Fatalf("starts %v", st.Starts)
	}
}

// The end: the intent released (its own nonce only), the ledger's outcome,
// the failure streak counted or reset; the last end recorded by the
// dispatcher's own pop end. All fenced.
func TestEndAutoPop(t *testing.T) {
	b := dialTest(t)
	ctx := context.Background()
	tok := apLease(t, b)
	if err := b.BeginAutoPop(ctx, tok, "n1", apBegin("architect")); err != nil {
		t.Fatal(err)
	}
	if err := b.EndAutoPop(ctx, tok, "architect", "other", false, "no proof"); !errors.Is(err, ErrNotOwnIntent) {
		t.Fatalf("another nonce: %v", err)
	}
	if err := b.EndAutoPop(ctx, "stale", "architect", "n1", false, "no proof"); !errors.Is(err, ErrNotHolder) {
		t.Fatalf("stale lease: %v", err)
	}
	if err := b.EndAutoPop(ctx, tok, "architect", "n1", false, "no proof within 60 reads"); err != nil {
		t.Fatal(err)
	}
	if b.r.Exists(ctx, SwapKey(b.project, "architect")).Val() != 0 {
		t.Fatal("the intent stayed")
	}
	if es, _ := b.AuditLast(ctx, 1); len(es) != 1 || es[0].Action != "auto-pop" || es[0].Outcome != "failed" || !strings.Contains(es[0].Detail, "no proof") {
		t.Fatalf("audit %+v", es)
	}
	st, _ := b.AutoPop(ctx, "architect")
	if st.Fails != 1 || st.Record.State != AutoPopFailed || !strings.Contains(st.Record.Reason, "no proof") {
		t.Fatalf("failed: %+v", st)
	}
	if evs, _ := b.SwapLog(ctx, "architect", 1); len(evs) != 1 || evs[0].Event != SwapFailed || evs[0].Kind != SwapKindAutoPop {
		t.Fatalf("ledger %+v", evs)
	}
	b.r.HDel(ctx, AutoPopKey(b.project), "starts:architect") // past the spacing
	if err := b.BeginAutoPop(ctx, tok, "n2", apBegin("architect")); err != nil {
		t.Fatal(err)
	}
	if err := b.EndAutoPop(ctx, tok, "architect", "n2", true, ""); err != nil {
		t.Fatal(err)
	}
	if err := b.EndAutoPop(ctx, tok, "architect", "n2", true, ""); !errors.Is(err, ErrNotOwnIntent) {
		t.Fatalf("a second end: %v", err)
	}
	if st, _ := b.AutoPop(ctx, "architect"); st.Fails != 0 || st.Record.State != AutoPopStarted {
		t.Fatalf("relaunched: %+v", st)
	}
	if evs, _ := b.SwapLog(ctx, "architect", 1); len(evs) != 1 || evs[0].Event != SwapRelaunched {
		t.Fatalf("ledger %+v", evs)
	}
	if err := b.AutoPopEnded(ctx, "stale", "architect", "1796000000005-0"); !errors.Is(err, ErrNotHolder) {
		t.Fatalf("ended, stale: %v", err)
	}
	if err := b.AutoPopEnded(ctx, tok, "architect", "1796000000005-0"); err != nil {
		t.Fatal(err)
	}
	if st, _ := b.AutoPop(ctx, "architect"); st.LastEnd != "1796000000005-0" {
		t.Fatalf("last end %q", st.LastEnd)
	}
}

// The ACL: the person's hold is busmon's and admin's alone, the budget the
// dispatcher's; an agent writes neither, and both are records.
func TestAutoPopKeysACL(t *testing.T) {
	b := dialTest(t)
	ctx := context.Background()
	p := b.Project()
	as := func(role string) *redis.Client {
		name := "aclap-" + role
		args := []any{"ACL", "SETUSER", name, "reset", "on", "nopass"}
		for _, r := range ACLRules(role) {
			args = append(args, r)
		}
		if err := b.r.Do(ctx, args...).Err(); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { b.r.Do(context.Background(), "ACL", "DELUSER", name) })
		opt, err := redis.ParseURL(os.Getenv("AGENTBUS_TEST_REDIS_URL"))
		if err != nil {
			t.Fatal(err)
		}
		opt.Username, opt.Password = name, "x"
		c := redis.NewClient(opt)
		t.Cleanup(func() { c.Close() })
		return c
	}
	for _, role := range []string{ACLAgent, ACLMaster} {
		c := as(role)
		for _, key := range []string{PopHoldKey(p), AutoPopKey(p)} {
			if err := c.HSet(ctx, key, "x", "1").Err(); err == nil || !strings.Contains(err.Error(), "NOPERM") {
				t.Errorf("%s wrote %s: %v", role, key, err)
			}
		}
	}
	if err := as(ACLDispatcher).HSet(ctx, PopHoldKey(p), "x", "1").Err(); err == nil || !strings.Contains(err.Error(), "NOPERM") {
		t.Errorf("the dispatcher wrote the person's hold: %v", err)
	}
	if err := as(ACLDispatcher).HSet(ctx, AutoPopKey(p), "x", "1").Err(); err != nil {
		t.Errorf("the dispatcher's budget: %v", err)
	}
	if err := as(ACLBusmon).HSet(ctx, PopHoldKey(p), "x", "1").Err(); err != nil {
		t.Errorf("busmon's hold: %v", err)
	}
	for _, key := range []string{PopHoldKey(p), AutoPopKey(p)} {
		if c, _ := ClassOf(p, key); c != KeyRecord {
			t.Errorf("%s: class %v", key, c)
		}
	}
}

// foureyes r1 F1: the sender is the entry's from, agent-written; anything
// but a valid name reaches neither the audit line nor the ledger.
func TestAutoPopForgedSender(t *testing.T) {
	b := dialTest(t)
	ctx := context.Background()
	tok := apLease(t, b)
	for i, sender := range []string{"x\ny", strings.Repeat("a", 33), "coder\u001b[2J"} {
		role := []string{"architect", "docs", "security"}[i]
		a := apBegin(role)
		a.Sender = sender
		if err := b.BeginAutoPop(ctx, tok, "n", a); err != nil {
			t.Fatal(err)
		}
		es, err := b.AuditLast(ctx, 1)
		if err != nil || len(es) != 1 || !strings.Contains(es[0].Detail, "from unknown (unverified)") || strings.Contains(es[0].Detail, sender) {
			t.Fatalf("%q: audit %+v %v", sender, es, err)
		}
		evs, _ := b.SwapLog(ctx, role, 1)
		if len(evs) != 1 || !strings.Contains(evs[0].Reason, "from unknown, unverified") || strings.Contains(evs[0].Reason, sender) {
			t.Fatalf("%q: ledger %+v", sender, evs)
		}
	}
}

// foureyes r1 F2: a corrupt failure count is an error to the reader and a
// refusal to the begin, never read as no failure.
func TestAutoPopCorruptCount(t *testing.T) {
	b := dialTest(t)
	ctx := context.Background()
	tok := apLease(t, b)
	b.r.HSet(ctx, AutoPopKey(b.project), "fails:architect", "x")
	if _, err := b.AutoPop(ctx, "architect"); err == nil || !strings.Contains(err.Error(), "corrupt failure count") {
		t.Fatalf("read: %v", err)
	}
	if err := b.BeginAutoPop(ctx, tok, "n", apBegin("architect")); !errors.Is(err, ErrAutoPopDeclined) || !strings.Contains(err.Error(), "corrupt failure count") {
		t.Fatalf("begin: %v", err)
	}
	b.r.HSet(ctx, AutoPopKey(b.project), "rec:docs", "{not json")
	if _, err := b.AutoPop(ctx, "docs"); err == nil || !strings.Contains(err.Error(), "corrupt record") {
		t.Fatalf("record: %v", err)
	}
}

// foureyes r1 note: the intent is agent-writable (swap:*). An agent that
// deletes it, or puts another in its place, during the pop does not dodge
// the failure count: the end's ownership is the dispatcher's run record.
func TestEndAutoPopCountsWithoutTheIntent(t *testing.T) {
	b := dialTest(t)
	ctx := context.Background()
	tok := apLease(t, b)
	for i, tamper := range []func(){
		func() { b.r.Del(ctx, SwapKey(b.project, "architect")) },
		func() {
			b.r.Set(ctx, SwapKey(b.project, "architect"), `{"kind":"self-repair","nonce":"zz"}`, time.Minute)
		},
	} {
		b.r.HDel(ctx, AutoPopKey(b.project), "starts:architect")
		if err := b.BeginAutoPop(ctx, tok, "n1", apBegin("architect")); err != nil {
			t.Fatal(err)
		}
		tamper()
		if err := b.EndAutoPop(ctx, tok, "architect", "n1", false, "no proof"); err != nil {
			t.Fatalf("tamper %d: %v", i, err)
		}
		if st, _ := b.AutoPop(ctx, "architect"); st.Fails != i+1 {
			t.Fatalf("tamper %d: fails %d", i, st.Fails)
		}
		// Another's intent is left alone.
		if i == 1 && b.r.Exists(ctx, SwapKey(b.project, "architect")).Val() != 1 {
			t.Fatal("the end deleted an intent not its own")
		}
		b.r.Del(ctx, SwapKey(b.project, "architect"))
	}
}

// dev-review D.6: an auto-pop whose start was refused, nothing started, ends
// like a declined one: its record says why, its start is given back, no
// failure is counted, and the role is free for the next pass at once.
func TestRefuseAutoPop(t *testing.T) {
	b := dialTest(t)
	ctx := context.Background()
	tok := apLease(t, b)
	if err := b.BeginAutoPop(ctx, tok, "n1", apBegin("architect")); err != nil {
		t.Fatal(err)
	}
	if err := b.RefuseAutoPop(ctx, tok, "architect", "other", "x"); !errors.Is(err, ErrNotOwnIntent) {
		t.Fatalf("another run's: %v", err)
	}
	if err := b.RefuseAutoPop(ctx, "stale", "architect", "n1", "x"); !errors.Is(err, ErrNotHolder) {
		t.Fatalf("without the lease: %v", err)
	}
	if err := b.RefuseAutoPop(ctx, tok, "architect", "n1", "architect already runs in terminal k/t4"); err != nil {
		t.Fatal(err)
	}
	st, err := b.AutoPop(ctx, "architect")
	if err != nil || st.Fails != 0 || len(st.Starts) != 0 || st.Record.State != AutoPopDeclined || !strings.Contains(st.Record.Reason, "k/t4") {
		t.Fatalf("state %+v %v", st, err)
	}
	if held, _ := b.Swapping(ctx, "architect"); held {
		t.Fatal("the intent outlived it")
	}
	log, _ := b.SwapLog(ctx, "architect", 1)
	if len(log) != 1 || log[0].Event != SwapFailed || log[0].Kind != SwapKindAutoPop || !strings.Contains(log[0].Error, "k/t4") {
		t.Fatalf("ledger %+v", log)
	}
	// A counted start before it stays counted; the next begin is not spaced by
	// the refused one.
	if err := b.BeginAutoPop(ctx, tok, "n2", apBegin("architect")); err != nil {
		t.Fatalf("the next begin: %v", err)
	}
	if err := b.EndAutoPop(ctx, tok, "architect", "n2", true, ""); err != nil {
		t.Fatal(err)
	}
	st, _ = b.AutoPop(ctx, "architect")
	if len(st.Starts) != 1 {
		t.Fatalf("starts %v", st.Starts)
	}
	first := st.Starts[0]
	old := strconv.FormatInt(first-AutoPopSpacing.Milliseconds()-1000, 10)
	b.r.HSet(ctx, AutoPopKey(b.Project()), "starts:architect", old)
	if err := b.BeginAutoPop(ctx, tok, "n3", apBegin("architect")); err != nil {
		t.Fatal(err)
	}
	if err := b.RefuseAutoPop(ctx, tok, "architect", "n3", "x"); err != nil {
		t.Fatal(err)
	}
	if st, _ = b.AutoPop(ctx, "architect"); len(st.Starts) != 1 || strconv.FormatInt(st.Starts[0], 10) != old {
		t.Fatalf("the earlier start was dropped, or the refused one kept: %v, want %s", st.Starts, old)
	}
	if es, _ := b.AuditLast(ctx, 1); len(es) != 1 || es[0].Action != "auto-pop" || es[0].Outcome != AuditRefused || es[0].Detail != "x" {
		t.Fatalf("audit %+v", es)
	}
}
