package bus

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"
)

// reviewer-acl-user §3 (PR 2b): the owner's own keys. Each verb writes the
// owner's field or key only, by the CLI's rule; a payload naming another
// agent is ignored.

func TestRelayHandoff(t *testing.T) {
	b, _ := relayWorld(t)
	ctx := context.Background()
	sess := "0199d2b4-1c2e-7a00-9a1b-0123456789ab"
	relayOn(t, b, "status", statusArgs("working", "x", "4242", "99", "boot-1"))
	relayOn(t, b, "prove-session", map[string]string{"pid": "4242", "pid_start": "99", "session": sess, "at": "5"})
	mine, _ := b.ReportActions(ctx, relayOwner, ReportNote, "done, handing off", nil, "", "", nil)
	theirs, _ := b.ReportActions(ctx, "coder", ReportNote, "coder's", nil, "", "", nil)
	args := func(report, pid string) map[string]string {
		return map[string]string{"report": report, "pid": pid, "pid_start": "99", "session": sess}
	}
	for _, a := range []map[string]string{args(theirs, "4242"), args(mine, "5000"), args("nope", "4242")} {
		if res := relayOn(t, b, "handoff", a); res.State != RelayRefused {
			t.Errorf("%v: %+v", a, res)
		}
	}
	res := relayOn(t, b, "handoff", args(mine, "4242"), "agent", "master")
	if res.State != RelayApplied {
		t.Fatalf("%+v", res)
	}
	hs, _ := b.Handoffs(ctx)
	h, ok := hs[relayOwner]
	if !ok || h.Report != mine || h.PID != 4242 || h.Session != sess || len(hs) != 1 {
		t.Fatalf("handoffs %+v", hs)
	}
	s := snapshotOf(t, b, relayOwner)
	if s.State != "idle" || s.TS != h.At || s.Message != handoffIdleMessage(mine) {
		t.Errorf("snapshot %+v, record at %d", s, h.At)
	}
	if void, why := h.VoidFor(*s, true); void {
		t.Errorf("void at once: %s", why)
	}
}

func TestRelayCheckback(t *testing.T) {
	b, _ := relayWorld(t)
	ctx := context.Background()
	set := func(what, d string) RelayResult {
		return relayOn(t, b, "checkback", map[string]string{"what": what, "for": d}, "agent", "master")
	}
	if res := set("waiting on CI", "10m"); res.State != RelayApplied {
		t.Fatalf("%+v", res)
	}
	set("Waiting on CI ", "10m")
	cbs, err := b.Checkbacks(ctx)
	c := cbs[relayOwner]
	if err != nil || len(cbs) != 1 || c.Count != 2 || c.What != "Waiting on CI" || c.DueMs-c.SetID != (10*time.Minute).Milliseconds() {
		t.Fatalf("checkbacks %+v %v", cbs, err)
	}
	// Another thing in flight starts over.
	set("rebasing", "5m")
	if c2 := mustCheckback(t, b); c2.Count != 1 || c2.What != "rebasing" {
		t.Errorf("another what kept the count: %+v", c2)
	}
	for _, bad := range [][2]string{{"", "1m"}, {"x", "0s"}, {"x", "soon"}, {strings.Repeat("x", CheckbackTextMax+1), "1m"}, {"a\tb", "1m"}} {
		if res := set(bad[0], bad[1]); res.State != RelayRefused {
			t.Errorf("%q: %+v", bad, res)
		}
	}
	if res := relayOn(t, b, "checkback", map[string]string{"clear": "yes"}); res.State != RelayApplied {
		t.Fatalf("clear %+v", res)
	}
	if cbs, _ := b.Checkbacks(ctx); len(cbs) != 0 {
		t.Errorf("after clear %+v", cbs)
	}
}

func TestRelayBackground(t *testing.T) {
	b, _ := relayWorld(t)
	ctx := context.Background()
	if res := relayOn(t, b, "background", map[string]string{"text": "running the suite", "for": "30m"}); res.State != RelayApplied {
		t.Fatalf("%+v", res)
	}
	key := BackgroundKey(b.project, relayOwner)
	h, _ := b.r.HGetAll(ctx, key).Result()
	ttl, _ := b.r.PTTL(ctx, key).Result()
	if h["text"] != "running the suite" || h["by"] != relayOwner || h["since"] == "" || ttl <= 29*time.Minute || ttl > 30*time.Minute {
		t.Fatalf("%v ttl %v", h, ttl)
	}
	for _, a := range []map[string]string{{"text": "x", "for": "25h"}, {"text": "", "for": "1m"}, {"text": "a\nb", "for": "1m"}} {
		if res := relayOn(t, b, "background", a); res.State != RelayRefused {
			t.Errorf("%v: %+v", a, res)
		}
	}
	relayOn(t, b, "background", map[string]string{"clear": "yes"})
	if n, _ := b.r.Exists(ctx, key).Result(); n != 0 {
		t.Error("not cleared")
	}
}

// A relayed agent's record goes on its process's key (holder-drain-auto
// §3.1 B, start passed as digits) and keeps BgTasksRelayTTL, its mono and
// session kept; a drop names the process too.
func TestRelayBgTasks(t *testing.T) {
	b, _ := relayWorld(t)
	ctx := context.Background()
	hash := strings.Repeat("a", 16)
	me := ProcID{PID: 4242, Start: 1797000000000123}
	rec := func(pid int) string {
		raw, _ := json.Marshal(map[string]any{"event": "Stop", "pid": pid, "mono": 99, "session": "0199d2b4-1c2e-7a00-9a1b-0123456789ab",
			"tasks": []map[string]any{{"id_hash": hash, "type": "shell", "status": "running"}}})
		return string(raw)
	}
	start := "1797000000000123"
	if res := relayOn(t, b, "bgtasks", map[string]string{"record": rec(4242), "start": start}); res.State != RelayApplied {
		t.Fatalf("%+v", res)
	}
	got, ok, err := b.BgTasks(ctx, relayOwner, me)
	if err != nil || !ok || got.PID != 4242 || len(got.Tasks) != 1 || got.Tasks[0].FirstSeen == 0 || got.At == 0 || got.Mono != 99 || got.Session == "" {
		t.Fatalf("%+v %v %v", got, ok, err)
	}
	if ttl := b.r.PTTL(ctx, BgTasksKey(b.project, relayOwner, me)).Val(); ttl <= 6*24*time.Hour || ttl > BgTasksRelayTTL {
		t.Errorf("a relayed record's ttl %v", ttl)
	}
	first := got.Tasks[0].FirstSeen
	time.Sleep(5 * time.Millisecond)
	relayOn(t, b, "bgtasks", map[string]string{"record": rec(4242), "start": start})
	if again, _, _ := b.BgTasks(ctx, relayOwner, me); again.Tasks[0].FirstSeen != first {
		t.Errorf("first_seen moved: %d → %d", first, again.Tasks[0].FirstSeen)
	}
	for _, bad := range []map[string]string{
		{"record": `{"event":"Start","pid":1,"tasks":[]}`, "start": "1"},
		{"record": `{"event":"Stop","pid":1,"session":"../x","tasks":[]}`, "start": "1"},
		{"record": rec(4242)},
		{"record": rec(4242), "start": "1.79e+15"},
		{"record": rec(4242), "start": "0"},
		{"drop": "yes", "start": start},
		// digits only, no sign, no leading zero (§3.1 B; reviewer-codex)
		{"record": rec(4242), "start": "+" + start},
		{"record": rec(4242), "start": "0" + start},
		{"drop": "yes", "pid": "+4242", "start": start},
		{"drop": "yes", "pid": "04242", "start": start},
		{"drop": "yes", "pid": "4242", "start": "+" + start},
	} {
		if res := relayOn(t, b, "bgtasks", bad); res.State != RelayRefused {
			t.Errorf("%v: %+v", bad, res)
		}
	}
	relayOn(t, b, "bgtasks", map[string]string{"drop": "yes", "pid": "4242", "start": start})
	if _, ok, _ := b.BgTasks(ctx, relayOwner, me); ok {
		t.Error("not dropped")
	}
}

func TestRelayHelpersUsageResume(t *testing.T) {
	b, _ := relayWorld(t)
	ctx := context.Background()
	if res := relayOn(t, b, "helpers", map[string]string{"record": `{"state":"refused","backends":[],"error":"no pin","at":123}`}); res.State != RelayApplied {
		t.Fatalf("helpers %+v", res)
	}
	raw, _ := b.r.HGet(ctx, HelpersKey(b.project), relayOwner).Result()
	var h HelperRecord
	if json.Unmarshal([]byte(raw), &h) != nil || h.State != HelperRefused || h.At == 123 || h.At == 0 {
		t.Errorf("helpers %s", raw)
	}
	if res := relayOn(t, b, "helpers", map[string]string{"record": `{"state":"dancing"}`}); res.State != RelayRefused {
		t.Errorf("bad helper %+v", res)
	}
	if res := relayOn(t, b, "usage", map[string]string{"snapshot": `{"model":"gpt-5","ts":1}`}); res.State != RelayApplied {
		t.Fatalf("usage %+v", res)
	}
	if v, _ := b.r.HGet(ctx, UsageKey(b.project), relayOwner).Result(); v == "" {
		t.Error("usage not written")
	}
	if res := relayOn(t, b, "usage", map[string]string{"snapshot": `not json`}); res.State != RelayRefused {
		t.Errorf("bad usage %+v", res)
	}
	// resume: only from under the stored verified process.
	sess := "0199d2b4-1c2e-7a00-9a1b-0123456789ab"
	relayOn(t, b, "status", statusArgs("working", "x", "4242", "99", "boot-1"))
	if res := relayOn(t, b, "resume", map[string]string{"session": sess, "chain": "77:1,5000:7"}); res.State != RelayRefused {
		t.Errorf("not under it: %+v", res)
	}
	if res := relayOn(t, b, "resume", map[string]string{"session": sess, "profile": "max", "chain": "77:1,4242:99"}); res.State != RelayApplied {
		t.Fatalf("resume %+v", res)
	}
	raw, _ = b.r.HGet(ctx, ResumeKey(b.project), relayOwner).Result()
	var r ResumeRecord
	if json.Unmarshal([]byte(raw), &r) != nil || r.Session != sess || r.Profile != "max" || r.At == 0 {
		t.Errorf("resume %s", raw)
	}
}

// What no agent writes itself is never relayed: the dispatcher's own keys,
// and the audit (its lines come with the verbs).
func TestRelayDispatcherKeysRefused(t *testing.T) {
	b, _ := relayWorld(t)
	for _, v := range []string{"context", "sessions", "tokens", "audit"} {
		res := relayOn(t, b, v, map[string]string{"x": "y"})
		if res.State != RelayRefused || !strings.Contains(res.Text, "not relayed") || !strings.Contains(res.Text, relayDispatcherOnly[v]) {
			t.Errorf("%s: %+v", v, res)
		}
	}
}

func mustCheckback(t *testing.T, b *Bus) Checkback {
	t.Helper()
	cbs, err := b.Checkbacks(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return cbs[relayOwner]
}

// movedMeanwhile plans verb's entry, runs change, then applies the plan:
// refused, what change wrote kept.
func movedMeanwhile(t *testing.T, b *Bus, verb string, args map[string]string, change func(), read func() string) {
	t.Helper()
	ctx := context.Background()
	id := outbox(t, b, relayOwner, verb, args)
	es, _, _ := b.OutboxAfter(ctx, relayOwner, "0-0", 1000)
	e := es[len(es)-1]
	if e.ID != id {
		t.Fatal("entry")
	}
	plan, err := b.relayPlan(ctx, e, relayHost)
	if err != nil || plan.Refuse != "" {
		t.Fatalf("plan %+v %v", plan, err)
	}
	change()
	want := read()
	res, err := b.applyRelay(ctx, "tok", e, plan)
	if err != nil || res.State != RelayRefused {
		t.Fatalf("%s: %+v %v", verb, res, err)
	}
	if got := read(); got != want {
		t.Errorf("%s overwritten: %s", verb, got)
	}
}

func TestRelayOwnKeysMovedMeanwhile(t *testing.T) {
	b, _ := relayWorld(t)
	ctx := context.Background()
	cbKey, bgKey := CheckbackKey(b.project), BgTasksKey(b.project, relayOwner, ProcID{PID: 4242, Start: 99})
	// Set meanwhile, then changed meanwhile: each refused.
	readCB := func() string { v, _ := b.r.HGet(ctx, cbKey, relayOwner).Result(); return v }
	movedMeanwhile(t, b, "checkback", map[string]string{"what": "ci", "for": "1m"},
		func() { b.r.HSet(ctx, cbKey, relayOwner, `{"what":"other"}`) }, readCB)
	movedMeanwhile(t, b, "checkback", map[string]string{"what": "ci", "for": "1m"},
		func() { b.r.HSet(ctx, cbKey, relayOwner, `{"what":"third"}`) }, readCB)
	rec := `{"event":"Stop","pid":4242,"tasks":[]}`
	readBG := func() string { v, _ := b.r.Get(ctx, bgKey).Result(); return v }
	movedMeanwhile(t, b, "bgtasks", map[string]string{"record": rec, "start": "99"},
		func() { b.r.Set(ctx, bgKey, `{"pid":1}`, time.Hour) }, readBG)
	movedMeanwhile(t, b, "bgtasks", map[string]string{"record": rec, "start": "99"},
		func() { b.r.Set(ctx, bgKey, `{"pid":2}`, time.Hour) }, readBG)
	// resume: the stored process replaced meanwhile.
	relayOn(t, b, "status", statusArgs("working", "x", "4242", "99", "boot-1"))
	readResume := func() string { v, _ := b.r.HGet(ctx, ResumeKey(b.project), relayOwner).Result(); return v }
	movedMeanwhile(t, b, "resume", map[string]string{"session": "0199d2b4-1c2e-7a00-9a1b-0123456789ab", "chain": "4242:99"},
		func() { putSnap(t, b, relayOwner, AgentSnapshot{State: "working", PID: 5000, PIDStart: 7, BootID: "boot-1"}) }, readResume)
}
