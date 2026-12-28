package bus

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/redis/go-redis/v9"
)

// reviewer-acl-user §3 (PR 2a): the relay applies what a reviewer wrote to
// its outbox, under the dispatcher's lease, with the owner as its author.

const relayOwner = "reviewer-codex"

// relayWorld: a bus holding the lease "tok", a challenge from coder to
// reviewer-codex on subject s1 (its ref returned).
func relayWorld(t *testing.T) (*Bus, string) {
	t.Helper()
	b := dialDispatch(t)
	ctx := context.Background()
	if ok, err := b.AcquireDispatch(ctx, "tok", 15*time.Second); err != nil || !ok {
		t.Fatalf("AcquireDispatch = %v, %v", ok, err)
	}
	ref, err := b.Cmd(ctx, "coder", relayOwner, CmdChallenge, "", "review s1")
	if err != nil {
		t.Fatal(err)
	}
	if err := b.OpenChallenge(ctx, relayOwner, ref, FormatGateMeta("coder", "s1", "review s1")); err != nil {
		t.Fatal(err)
	}
	return b, ref
}

// outbox writes a raw entry to owner's outbox, as the reviewer's CLI will.
func outbox(t *testing.T, b *Bus, owner, verb string, args map[string]string, extra ...string) string {
	t.Helper()
	raw, _ := json.Marshal(args)
	v := map[string]any{"verb": verb, "args": string(raw)}
	for i := 0; i+1 < len(extra); i += 2 {
		v[extra[i]] = extra[i+1]
	}
	id, err := b.r.XAdd(context.Background(), &redis.XAddArgs{Stream: OutboxKey(b.project, owner), Values: v}).Result()
	if err != nil {
		t.Fatal(err)
	}
	return id
}

// relayOne reads owner's outbox from the start and relays its entry id.
func relayOne(t *testing.T, b *Bus, owner, id, token string) (RelayResult, error) {
	t.Helper()
	ctx := context.Background()
	es, _, err := b.OutboxAfter(ctx, owner, "0-0", 100)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range es {
		if e.ID == id {
			return b.Relay(ctx, token, e, nil)
		}
	}
	t.Fatalf("entry %s not read", id)
	return RelayResult{}, nil
}

func ledger(t *testing.T, b *Bus) []Verdict {
	t.Helper()
	vs, err := b.Verdicts(context.Background(), "")
	if err != nil {
		t.Fatal(err)
	}
	return vs
}

func auditLines(t *testing.T, b *Bus) []AuditEntry {
	t.Helper()
	es, err := b.r.XRange(context.Background(), AuditKey(b.project), "-", "+").Result()
	if err != nil {
		t.Fatal(err)
	}
	var out []AuditEntry
	for _, e := range es {
		s := func(k string) string { v, _ := e.Values[k].(string); return v }
		out = append(out, AuditEntry{Action: s("action"), Actor: s("actor"), Target: s("target"), Ref: s("ref"), Outcome: s("outcome"), Detail: s("detail")})
	}
	return out
}

func cmdEntries(t *testing.T, b *Bus) []map[string]any {
	t.Helper()
	es, err := b.r.XRange(context.Background(), StreamKey(b.project, "cmd"), "-", "+").Result()
	if err != nil {
		t.Fatal(err)
	}
	var out []map[string]any
	for _, e := range es {
		e.Values["id"] = e.ID
		out = append(out, e.Values)
	}
	return out
}

const relayHead = "0123456789abcdef0123456789abcdef01234567"

// A verdict on an open challenge of the owner's gate is applied as the
// owner's: a payload's from is ignored; the ledger, the author's verdict
// entry, the gate closed, the audit line and the result in one step.
func TestRelayVerdictApplied(t *testing.T) {
	b, ref := relayWorld(t)
	id := outbox(t, b, relayOwner, "verdict", map[string]string{"subject": "s1", "author": "coder", "decision": "approve", "ref": ref, "head": relayHead, "message": "lgtm", "reviewer": "foureyes"},
		"from", "foureyes", "agent", "foureyes", "by", "foureyes")
	res, err := relayOne(t, b, relayOwner, id, "tok")
	if err != nil || res.State != RelayApplied {
		t.Fatalf("relay = %+v, %v", res, err)
	}
	vs := ledger(t, b)
	if len(vs) != 1 || vs[0].Reviewer != relayOwner || vs[0].Author != "coder" || vs[0].Decision != "approve" || vs[0].Subject != "s1" || vs[0].Ref != ref || vs[0].Head != relayHead || vs[0].Message != "lgtm" {
		t.Fatalf("ledger %+v", vs)
	}
	var verdictCmd map[string]any
	for _, c := range cmdEntries(t, b) {
		if c["type"] == CmdVerdict {
			verdictCmd = c
		}
	}
	if verdictCmd == nil || verdictCmd["from"] != relayOwner || verdictCmd["target"] != "coder" || verdictCmd["ref"] != ref || verdictCmd["command"] != "approve: lgtm" {
		t.Fatalf("verdict cmd %v", verdictCmd)
	}
	if open, _ := b.OpenChallenges(context.Background(), relayOwner); len(open) != 0 {
		t.Errorf("gate still open: %v", open)
	}
	got, ok, err := b.RelayResultOf(context.Background(), relayOwner, id)
	if err != nil || !ok || got.State != RelayApplied {
		t.Errorf("result %+v %v %v", got, ok, err)
	}
	al := auditLines(t, b)
	if len(al) != 1 || al[0].Action != "approve" || al[0].Actor != relayOwner || al[0].Target != "s1" || al[0].Ref == "" || al[0].Ref != vsID(t, b) {
		t.Errorf("audit %+v", al)
	}
	// Relayed again (a crash before the cursor moved): applied once.
	if res, err := relayOne(t, b, relayOwner, id, "tok"); err != nil || res.State != RelayApplied {
		t.Fatalf("again = %+v, %v", res, err)
	}
	if len(ledger(t, b)) != 1 || len(auditLines(t, b)) != 1 {
		t.Error("applied twice")
	}
	// Two dispatchers' plans of one entry (each read before the other
	// wrote): the script answers the second with the first's answer.
	es, _, _ := b.OutboxAfter(context.Background(), relayOwner, "0-0", 10)
	plan := relayPlan{Text: "a second apply"}
	plan.write(appendActivity(verdictsKey, map[string]string{"subject": "s1"}))
	if res, err := b.applyRelay(context.Background(), "tok", es[0], plan); err != nil || res.Text != "verdict recorded: approve s1 on coder" {
		t.Fatalf("the script's once: %+v %v", res, err)
	}
	if len(ledger(t, b)) != 1 {
		t.Error("the script applied an answered entry")
	}
}

func vsID(t *testing.T, b *Bus) string {
	es, _ := b.r.XRange(context.Background(), VerdictsKey(b.project), "-", "+").Result()
	if len(es) == 0 {
		return "none"
	}
	return es[len(es)-1].ID
}

// The refusals: each records its reason in the result and the audit, and
// writes nothing else.
func TestRelayVerdictRefused(t *testing.T) {
	for name, c := range map[string]struct {
		args func(ref string) map[string]string
		why  string
	}{
		"no such challenge": {func(string) map[string]string {
			return map[string]string{"subject": "s1", "author": "coder", "decision": "approve", "ref": "1-1", "head": relayHead}
		}, "no open challenge"},
		"no ref": {func(string) map[string]string {
			return map[string]string{"subject": "s1", "author": "coder", "decision": "approve", "head": relayHead}
		}, "no open challenge"},
		"another subject": {func(ref string) map[string]string {
			return map[string]string{"subject": "s2", "author": "coder", "decision": "approve", "ref": ref, "head": relayHead}
		}, "subject"},
		"another author": {func(ref string) map[string]string {
			return map[string]string{"subject": "s1", "author": "master", "decision": "reject", "ref": ref, "head": relayHead, "findings": `["logic"]`}
		}, "challenger"},
		"a bad decision": {func(ref string) map[string]string {
			return map[string]string{"subject": "s1", "author": "coder", "decision": "maybe", "ref": ref}
		}, "decision"},
		"an approve with no head": {func(ref string) map[string]string {
			return map[string]string{"subject": "s1", "author": "coder", "decision": "approve", "ref": ref}
		}, "names the head it read"},
		"a short head": {func(ref string) map[string]string {
			return map[string]string{"subject": "s1", "author": "coder", "decision": "approve", "ref": ref, "head": "abc123"}
		}, "head"},
		"another decision": {func(ref string) map[string]string {
			return map[string]string{"subject": "s1", "author": "coder", "decision": "maybe", "ref": ref, "message": "x"}
		}, "approve, reject or inconclusive"},
	} {
		t.Run(name, func(t *testing.T) {
			b, ref := relayWorld(t)
			id := outbox(t, b, relayOwner, "verdict", c.args(ref))
			before := len(cmdEntries(t, b))
			res, err := relayOne(t, b, relayOwner, id, "tok")
			if err != nil || res.State != RelayRefused || !strings.Contains(res.Text, c.why) {
				t.Fatalf("relay = %+v, %v", res, err)
			}
			if len(ledger(t, b)) != 0 || len(cmdEntries(t, b)) != before {
				t.Error("something written")
			}
			if open, _ := b.OpenChallenges(context.Background(), relayOwner); len(open) != 1 {
				t.Error("the gate closed")
			}
			al := auditLines(t, b)
			if len(al) != 1 || al[0].Action != "relay" || al[0].Outcome != AuditRefused || al[0].Actor != relayOwner || al[0].Target != "verdict" || al[0].Ref != id {
				t.Errorf("audit %+v", al)
			}
		})
	}
}

// The gate changed between the plan and the apply (another verdict closed
// it): the script's own check refuses.
func TestRelayVerdictGateGoneAtApply(t *testing.T) {
	b, ref := relayWorld(t)
	ctx := context.Background()
	id := outbox(t, b, relayOwner, "verdict", map[string]string{"subject": "s1", "author": "coder", "decision": "approve", "ref": ref, "head": relayHead})
	es, _, _ := b.OutboxAfter(ctx, relayOwner, "0-0", 10)
	plan, err := b.relayPlan(ctx, es[0], nil)
	if err != nil {
		t.Fatal(err)
	}
	b.r.HDel(ctx, GateKey(b.project, relayOwner), ref)
	res, err := b.applyRelay(ctx, "tok", es[0], plan)
	if err != nil || res.State != RelayRefused {
		t.Fatalf("apply = %+v, %v", res, err)
	}
	if len(ledger(t, b)) != 0 {
		t.Error("written")
	}
	_ = id
}

// Without the lease nothing is written, not even the result.
func TestRelayFenced(t *testing.T) {
	b, ref := relayWorld(t)
	id := outbox(t, b, relayOwner, "verdict", map[string]string{"subject": "s1", "author": "coder", "decision": "approve", "ref": ref, "head": relayHead})
	if _, err := relayOne(t, b, relayOwner, id, "stale"); !errors.Is(err, ErrNotHolder) {
		t.Fatalf("err %v", err)
	}
	unknown := outbox(t, b, relayOwner, "request", map[string]string{"task": "x"})
	if _, err := relayOne(t, b, relayOwner, unknown, "stale"); !errors.Is(err, ErrNotHolder) {
		t.Fatalf("refusal without the lease: %v", err)
	}
	if _, ok, _ := b.RelayResultOf(context.Background(), relayOwner, id); ok || len(ledger(t, b)) != 0 || len(auditLines(t, b)) != 0 {
		t.Error("written without the lease")
	}
}

// Verbs the relay never applies, unknown ones and malformed entries are
// refused and audited.
func TestRelayNeverVerbs(t *testing.T) {
	b, _ := relayWorld(t)
	ctx := context.Background()
	for _, verb := range []string{"request", "ask", "plan", "deliver", "merge-queue", "board", "nope", ""} {
		id := outbox(t, b, relayOwner, verb, map[string]string{})
		res, err := relayOne(t, b, relayOwner, id, "tok")
		if err != nil || res.State != RelayRefused || !strings.Contains(res.Text, "not relayed") {
			t.Errorf("%q: %+v %v", verb, res, err)
		}
	}
	bad, _ := b.r.XAdd(ctx, &redis.XAddArgs{Stream: OutboxKey(b.project, relayOwner), Values: map[string]any{"verb": "report", "args": "{not json"}}).Result()
	if res, err := relayOne(t, b, relayOwner, bad, "tok"); err != nil || res.State != RelayRefused {
		t.Errorf("bad args: %+v %v", res, err)
	}
	if n := len(auditLines(t, b)); n != 9 {
		t.Errorf("%d audit lines", n)
	}
}

// gate close: a gate the owner opened, with its trace; one it did not
// open is refused (the CLI's rule: an agent closes only its own).
func TestRelayGateClose(t *testing.T) {
	b, ref := relayWorld(t)
	ctx := context.Background()
	mine, _ := b.Cmd(ctx, relayOwner, "coder", CmdChallenge, "", "fix x")
	if err := b.OpenChallenge(ctx, "coder", mine, FormatGateMeta(relayOwner, "s1", "fix x")); err != nil {
		t.Fatal(err)
	}
	id := outbox(t, b, relayOwner, "gate-close", map[string]string{"agent": "coder", "ref": mine, "note": "stale"})
	if res, err := relayOne(t, b, relayOwner, id, "tok"); err != nil || res.State != RelayApplied {
		t.Fatalf("close own: %+v %v", res, err)
	}
	if open, _ := b.OpenChallenges(ctx, "coder"); len(open) != 0 {
		t.Error("not closed")
	}
	cs := cmdEntries(t, b)
	if last := cs[len(cs)-1]; last["type"] != CmdReply || last["from"] != relayOwner || last["target"] != "coder" || last["ref"] != mine || last["wake"] != "no" ||
		last["command"] != "gate "+mine+" closed without a verdict by "+relayOwner+": stale" {
		t.Errorf("trace %v", last)
	}
	// The gate on the owner itself was opened by coder: not the owner's to close.
	id = outbox(t, b, relayOwner, "gate-close", map[string]string{"agent": relayOwner, "ref": ref, "note": "x"})
	if res, err := relayOne(t, b, relayOwner, id, "tok"); err != nil || res.State != RelayRefused || !strings.Contains(res.Text, "opened by coder") {
		t.Fatalf("close another's: %+v %v", res, err)
	}
	if open, _ := b.OpenChallenges(ctx, relayOwner); len(open) != 1 {
		t.Error("closed")
	}
	id = outbox(t, b, relayOwner, "gate-close", map[string]string{"agent": "coder", "ref": mine})
	if res, _ := relayOne(t, b, relayOwner, id, "tok"); res.State != RelayRefused {
		t.Errorf("no note: %+v", res)
	}
}

// report: from the owner, its notices carrying its id, the owner's hand-off
// voided; anonymous and a bad name refused.
func TestRelayReport(t *testing.T) {
	b, _ := relayWorld(t)
	ctx := context.Background()
	b.r.HSet(ctx, HandoffKey(b.project), relayOwner, "x", "master", "y")
	id := outbox(t, b, relayOwner, "report", map[string]string{"message": "review done\nbody", "to": "master,coder", "needs": "read", "agent": "master"}, "from", "master")
	res, err := relayOne(t, b, relayOwner, id, "tok")
	if err != nil || res.State != RelayApplied {
		t.Fatalf("relay %+v %v", res, err)
	}
	reps, _ := b.r.XRange(ctx, StreamKey(b.project, "report"), "-", "+").Result()
	if len(reps) != 1 || reps[0].Values["agent"] != relayOwner || reps[0].Values["kind"] != ReportNote || reps[0].Values["to"] != "master,coder" || reps[0].Values["needs"] != "read" || reps[0].Values["full"] != "review done\nbody" {
		t.Fatalf("report %v", reps)
	}
	rid := reps[0].ID
	if res.Text != rid {
		t.Errorf("result text %q, want the report id %s", res.Text, rid)
	}
	var notices []map[string]any
	for _, c := range cmdEntries(t, b) {
		if c["type"] == CmdDirective && c["ref"] == rid {
			notices = append(notices, c)
		}
	}
	if len(notices) != 2 || notices[0]["target"] != "master" || notices[1]["target"] != "coder" || notices[0]["from"] != relayOwner || notices[0]["needs"] != "read" ||
		notices[0]["command"] != ReportNoticeText(rid, "review done\nbody") {
		t.Errorf("notices %v", notices)
	}
	h, _ := b.r.HGetAll(ctx, HandoffKey(b.project)).Result()
	if _, ok := h[relayOwner]; ok || h["master"] != "y" {
		t.Errorf("hand-off %v", h)
	}
	for _, args := range []map[string]string{{"message": "x", "to": "anonymous"}, {"message": "x", "to": "Bad Name"}, {"message": ""}, {"message": "x", "needs": "now"}, {"message": "x", "kind": "weird"}} {
		id := outbox(t, b, relayOwner, "report", args)
		if res, _ := relayOne(t, b, relayOwner, id, "tok"); res.State != RelayRefused {
			t.Errorf("%v: %+v", args, res)
		}
	}
	if reps, _ := b.r.XRange(ctx, StreamKey(b.project, "report"), "-", "+").Result(); len(reps) != 1 {
		t.Error("a refused report written")
	}
}

// OutboxAfter: entries after the cursor, in order, the owner from the key.
func TestRelayOutboxAfter(t *testing.T) {
	b, _ := relayWorld(t)
	a := outbox(t, b, relayOwner, "report", map[string]string{"message": "a"})
	c := outbox(t, b, relayOwner, "report", map[string]string{"message": "c"})
	es, last, err := b.OutboxAfter(context.Background(), relayOwner, a, 10)
	if err != nil || len(es) != 1 || es[0].ID != c || es[0].Owner != relayOwner || es[0].Args["message"] != "c" || last != c {
		t.Fatalf("%+v %q %v", es, last, err)
	}
	if _, _, err := b.OutboxAfter(context.Background(), "Bad", "0-0", 10); err == nil {
		t.Error("a bad role read")
	}
}

// The prune drops the entries and results older than keep that were
// answered, never an unanswered one.
func TestRelayPrune(t *testing.T) {
	b, _ := relayWorld(t)
	ctx := context.Background()
	done := outbox(t, b, relayOwner, "nope", nil)
	if res, _ := relayOne(t, b, relayOwner, done, "tok"); res.State != RelayRefused {
		t.Fatal(res)
	}
	open := outbox(t, b, relayOwner, "report", map[string]string{"message": "x"})
	time.Sleep(5 * time.Millisecond)
	if _, err := b.FencedPruneOutbox(ctx, "stale", relayOwner, time.Millisecond); !errors.Is(err, ErrNotHolder) {
		t.Fatalf("without the lease: %v", err)
	}
	n, err := b.FencedPruneOutbox(ctx, "tok", relayOwner, time.Millisecond)
	if err != nil || n != 1 {
		t.Fatalf("pruned %d %v", n, err)
	}
	es, _, _ := b.OutboxAfter(ctx, relayOwner, "0-0", 10)
	if len(es) != 1 || es[0].ID != open {
		t.Errorf("left %+v", es)
	}
	if _, ok, _ := b.RelayResultOf(ctx, relayOwner, done); ok {
		t.Error("result kept")
	}
}

// A mission subject names its sha: the relay records it as the head when
// none is given, and refuses another (security r1 F1, the CLI's rule).
func TestRelayVerdictMissionHead(t *testing.T) {
	b := dialDispatch(t)
	ctx := context.Background()
	if ok, err := b.AcquireDispatch(ctx, "tok", 15*time.Second); err != nil || !ok {
		t.Fatal(ok, err)
	}
	subject := "mission:c1/t1@" + relayHead
	for i, head := range []string{"", strings.Repeat("b", 40)} {
		ref, _ := b.Cmd(ctx, "coder", relayOwner, CmdChallenge, "", "m")
		if err := b.OpenChallenge(ctx, relayOwner, ref, FormatGateMeta("coder", subject, "m")); err != nil {
			t.Fatal(err)
		}
		id := outbox(t, b, relayOwner, "verdict", map[string]string{"subject": subject, "author": "coder", "decision": "approve", "ref": ref, "head": head})
		res, err := relayOne(t, b, relayOwner, id, "tok")
		if err != nil {
			t.Fatal(err)
		}
		if i == 0 && (res.State != RelayApplied || ledger(t, b)[0].Head != relayHead) {
			t.Errorf("no head: %+v %+v", res, ledger(t, b))
		}
		if i == 1 && (res.State != RelayRefused || !strings.Contains(res.Text, "must match")) {
			t.Errorf("another head: %+v", res)
		}
	}
}

// The relay takes the CLI's author rule (one bus function, ChallengeAuthorOK,
// after #1016): master challenges on another agent's behalf, so a verdict on
// a challenge master opened may name the change's author; another agent's
// challenge only its own.
func TestRelayVerdictOnMastersChallenge(t *testing.T) {
	b, _ := relayWorld(t)
	ctx := context.Background()
	ref, err := b.Cmd(ctx, "master", relayOwner, CmdChallenge, "", "review s2 for coder")
	if err != nil {
		t.Fatal(err)
	}
	if err := b.OpenChallenge(ctx, relayOwner, ref, FormatGateMeta("master", "s2", "review s2")); err != nil {
		t.Fatal(err)
	}
	id := outbox(t, b, relayOwner, "verdict", map[string]string{"subject": "s2", "author": "coder", "decision": "approve", "ref": ref, "head": relayHead})
	if res, err := relayOne(t, b, relayOwner, id, "tok"); err != nil || res.State != RelayApplied {
		t.Fatalf("relay = %+v, %v", res, err)
	}
	if l := ledger(t, b); len(l) != 1 || l[0].Author != "coder" || l[0].Subject != "s2" {
		t.Fatalf("ledger %+v", l)
	}
	for _, c := range []struct {
		challenger, author string
		ok                 bool
	}{
		{"master", "coder", true}, {ConductorAgent, "coder", true}, {"coder", "coder", true},
		{"coder", "coder2", false}, {"coder", "master", false}, {"foureyes", "coder", false},
	} {
		if got := ChallengeAuthorOK(c.challenger, c.author); got != c.ok {
			t.Errorf("ChallengeAuthorOK(%s, %s) = %v", c.challenger, c.author, got)
		}
	}
}
